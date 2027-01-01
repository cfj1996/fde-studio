package flowlang

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// RunRequest carries caller identity, input parameters, and opaque metadata for CommitGate.
type RunRequest struct {
	Principal Principal
	Inputs    map[string]any
	Meta      map[string]any
}

// RuleViolation captures a single failed declarative rule from the rules block.
type RuleViolation struct {
	RuleID  string `json:"rule_id"`
	Message string `json:"message"`
}

// PlannedCommit previews the write endpoint and computed payload in DryRun mode.
type PlannedCommit struct {
	EndpointID string           `json:"endpoint_id"`
	Payload    map[string]Value `json:"payload"`
}

// CommitOutcome records the execution result of a top-level commit block.
type CommitOutcome struct {
	EndpointID string `json:"endpoint_id"`
	Executed   bool   `json:"executed"`
	Output     Value  `json:"output"`
}

// ExecutionTrace captures runtime timing, truncation/degradation markers, and budget usage.
type ExecutionTrace struct {
	DurationMS       int64           `json:"duration_ms"`
	Budget           BudgetSnapshot  `json:"budget"`
	TruncatedFetches []string        `json:"truncated_fetches,omitempty"`
	DegradedFetches  []DegradedFetch `json:"degraded_fetches,omitempty"`
}

func (r *Runtime) buildTrace(start time.Time, budget *ExecutionBudget) ExecutionTrace {
	budget.FreezeTrace()
	return ExecutionTrace{
		DurationMS:       r.now().Sub(start).Milliseconds(),
		Budget:           budget.Snapshot(),
		TruncatedFetches: budget.TruncatedFetches(),
		DegradedFetches:  budget.DegradedFetches(),
	}
}

// RunResult is returned by Runtime.Run.
type RunResult struct {
	Status         RunStatus       `json:"status"`
	EarlyExit      bool            `json:"early_exit,omitempty"`
	StoppedAt      string          `json:"stopped_at,omitempty"`
	Output         Value           `json:"output"`
	RuleViolations []RuleViolation `json:"rule_violations,omitempty"`
	CommitOutcome  *CommitOutcome  `json:"commit_outcome,omitempty"`
	Error          *FlowError      `json:"error,omitempty"`
	Trace          ExecutionTrace  `json:"trace"`
}

// DryRunResult is returned by Runtime.DryRun with guaranteed zero write invocations.
type DryRunResult struct {
	Status         RunStatus       `json:"status"`
	EarlyExit      bool            `json:"early_exit,omitempty"`
	StoppedAt      string          `json:"stopped_at,omitempty"`
	Output         Value           `json:"output"`
	RuleViolations []RuleViolation `json:"rule_violations,omitempty"`
	PlannedCommit  *PlannedCommit  `json:"planned_commit,omitempty"`
	Error          *FlowError      `json:"error,omitempty"`
	Trace          ExecutionTrace  `json:"trace"`
}

// Runtime executes CompiledFlow and CompiledExpr under bounded resources and host SPIs.
type Runtime struct {
	transport    Transport
	capabilities CapabilityInvoker
	commitGate   CommitGate
	auditSink    AuditSink
	builtins     BuiltinRegistry
	limits       RuntimeLimits
	now          func() time.Time
}

// NewRuntime constructs a Runtime after validating RuntimeLimits.
func NewRuntime(cfg RuntimeConfig) (*Runtime, error) {
	limits, err := resolveRuntimeLimits(cfg.Limits)
	if err != nil {
		return nil, err
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Runtime{
		transport:    cfg.Transport,
		capabilities: cfg.Capabilities,
		commitGate:   cfg.CommitGate,
		auditSink:    cfg.AuditSink,
		builtins:     cfg.Builtins,
		limits:       limits,
		now:          nowFn,
	}, nil
}

// Run executes a compiled flow end-to-end (including authorized top-level commit if present).
func (r *Runtime) Run(ctx context.Context, flow *CompiledFlow, req RunRequest) (*RunResult, error) {
	if flow == nil || flow.file == nil || flow.file.Flow == nil {
		return nil, errors.New("flowlang: nil compiled flow")
	}
	if r.transport == nil && flowHasTransportCalls(flow) {
		return nil, errors.New("flowlang: runtime transport is required for flow execution")
	}
	start := r.now()
	runCtx, cancel := context.WithTimeout(ensureCtx(ctx), r.limits.MaxWallTime)
	defer cancel()

	env, budget, out, err := r.prepareFlowState(runCtx, flow, req)
	if err != nil {
		fe := classifyFlowError(runCtx, err)
		return &RunResult{Status: StatusFailed, Error: fe, Trace: r.buildTrace(start, budget)}, fe
	}
	if len(out.violations) > 0 {
		return &RunResult{
			Status: StatusBlocked, StoppedAt: out.stoppedAt,
			RuleViolations: out.violations, Trace: r.buildTrace(start, budget),
		}, nil
	}
	if out.earlyExit {
		return &RunResult{
			Status: StatusOK, EarlyExit: true, StoppedAt: out.stoppedAt,
			Output: out.output, Trace: r.buildTrace(start, budget),
		}, nil
	}

	res := &RunResult{Status: StatusOK}
	fl := flow.file.Flow
	if fl.Commit != nil {
		outcome, err := r.execCommit(runCtx, env, flow, req, fl.Commit)
		if err != nil {
			fe := classifyFlowError(runCtx, err)
			res.Status, res.Error, res.Trace = StatusFailed, fe, r.buildTrace(start, budget)
			return res, fe
		}
		res.CommitOutcome = outcome
		if outcome != nil {
			env.globals["commit"] = MapValue(map[string]Value{"output": outcome.Output})
		}
	}
	if fl.Output != nil {
		outVal, err := r.execOutput(env, fl.Output)
		if err != nil {
			fe := classifyFlowError(runCtx, err)
			res.Status, res.Error, res.Trace = StatusFailed, fe, r.buildTrace(start, budget)
			return res, fe
		}
		res.Output = outVal
	} else if res.CommitOutcome != nil {
		res.Output = res.CommitOutcome.Output
	}
	res.Trace = r.buildTrace(start, budget)
	return res, nil
}

// DryRun executes only read-only fetches, rules, and commit payload preview (hard zero writes).
func (r *Runtime) DryRun(ctx context.Context, flow *CompiledFlow, req RunRequest) (*DryRunResult, error) {
	if flow == nil || flow.file == nil || flow.file.Flow == nil {
		return nil, errors.New("flowlang: nil compiled flow")
	}
	if r.transport == nil && flowHasTransportCalls(flow) {
		return nil, errors.New("flowlang: runtime transport is required for dry-run")
	}
	start := r.now()
	runCtx, cancel := context.WithTimeout(ensureCtx(ctx), r.limits.MaxWallTime)
	defer cancel()

	env, budget, out, err := r.prepareFlowState(runCtx, flow, req)
	if err != nil {
		fe := classifyFlowError(runCtx, err)
		return &DryRunResult{Status: StatusFailed, Error: fe, Trace: r.buildTrace(start, budget)}, fe
	}
	if len(out.violations) > 0 {
		return &DryRunResult{
			Status: StatusBlocked, StoppedAt: out.stoppedAt,
			RuleViolations: out.violations, Trace: r.buildTrace(start, budget),
		}, nil
	}
	if out.earlyExit {
		return &DryRunResult{
			Status: StatusOK, EarlyExit: true, StoppedAt: out.stoppedAt,
			Output: out.output, Trace: r.buildTrace(start, budget),
		}, nil
	}

	res := &DryRunResult{Status: StatusOK}
	fl := flow.file.Flow
	if fl.Commit != nil {
		shouldCommit, err := evalOptionalBool(env, fl.Commit.When, true)
		if err != nil {
			fe := classifyFlowError(runCtx, err)
			res.Status, res.Error, res.Trace = StatusFailed, fe, r.buildTrace(start, budget)
			return res, fe
		}
		if shouldCommit {
			payload, err := evalWithParams(env, fl.Commit.With)
			if err != nil {
				fe := classifyFlowError(runCtx, err)
				res.Status, res.Error, res.Trace = StatusFailed, fe, r.buildTrace(start, budget)
				return res, fe
			}
			res.PlannedCommit = &PlannedCommit{EndpointID: fl.Commit.EndpointID, Payload: payload}
		}
	}
	if fl.Output != nil && fl.Commit == nil {
		outVal, err := r.execOutput(env, fl.Output)
		if err != nil {
			fe := classifyFlowError(runCtx, err)
			res.Status, res.Error, res.Trace = StatusFailed, fe, r.buildTrace(start, budget)
			return res, fe
		}
		res.Output = outVal
	}
	res.Trace = r.buildTrace(start, budget)
	return res, nil
}

// EvalExpr evaluates a standalone CompiledExpr concurrently under MaxExprWallTime and StepBudget.
func (r *Runtime) EvalExpr(ctx context.Context, expr *CompiledExpr, vars map[string]any) (Value, error) {
	if expr == nil || expr.expr == nil {
		return NullValue(), errors.New("flowlang: nil compiled expression")
	}
	evalCtx, cancel := context.WithTimeout(ensureCtx(ctx), r.limits.MaxExprWallTime)
	defer cancel()

	globals := make(map[string]Value, len(vars))
	for k, raw := range vars {
		v, err := FromGo(raw)
		if err != nil {
			return NullValue(), err
		}
		if expectedType, ok := expr.env[k]; ok && expectedType != nil {
			if !RuntimeValueMatchesType(v, expectedType) {
				return NullValue(), fmt.Errorf("flowlang: variable %q runtime value does not match %s", k, expectedType.String())
			}
		}
		globals[k] = v
	}
	budget := NewExecutionBudget(1, 1, r.limits)
	env := &evalEnv{
		ctx:      evalCtx,
		budget:   budget,
		divScale: expr.policy.DecimalDivScale,
		rounding: expr.policy.DecimalRounding,
		maxFnDep: expr.policy.MaxFnCallDepth,
		builtins: r.builtins,
		globals:  globals,
	}
	return env.eval(expr.expr)
}

func (r *Runtime) prepareFlowState(ctx context.Context, flow *CompiledFlow, req RunRequest) (*evalEnv, *ExecutionBudget, stepOutcome, error) {
	budget := NewExecutionBudget(flow.policy.MaxReadCalls, flow.policy.MaxWriteCalls, r.limits)
	env := &evalEnv{
		ctx:         ctx,
		budget:      budget,
		divScale:    flow.policy.DecimalDivScale,
		rounding:    flow.policy.DecimalRounding,
		maxFnDep:    flow.policy.MaxFnCallDepth,
		builtins:    r.builtins,
		funcs:       indexFnDecls(flow.file.Functions),
		fnTypes:     flow.fnParamTypes,
		callTargets: flow.callTargets,
		globals:     make(map[string]Value),
	}
	inputMap, err := r.bindAndValidateInputs(env, flow, req.Inputs)
	if err != nil {
		return nil, budget, stepOutcome{}, err
	}
	env.globals["input"] = MapValue(inputMap)
	fetchBag := make(map[string]Value, len(flow.file.Flow.Fetches))
	env.globals["fetch"] = MapValue(fetchBag)

	out, err := r.execFlowSteps(ctx, env, req.Principal, flow, fetchBag)
	if err != nil {
		return nil, budget, stepOutcome{}, err
	}
	return env, budget, out, nil
}

func (r *Runtime) execOutput(env *evalEnv, out *OutputDecl) (Value, error) {
	if out.Object != nil {
		return env.eval(out.Object)
	}
	srcVal, ok := env.globals[out.Source]
	if !ok {
		return NullValue(), fmt.Errorf("flowlang: output source %q not found", out.Source)
	}
	rows, err := extractRowsFromGlobal(srcVal)
	if err != nil {
		return NullValue(), err
	}
	resRows, err := execClauses(env, rows, out.Clauses)
	if err != nil {
		return NullValue(), err
	}
	return ListValue(resRows), nil
}

func evalWithParams(env *evalEnv, obj *ObjectLitExpr) (map[string]Value, error) {
	out := make(map[string]Value)
	if obj == nil {
		return out, nil
	}
	for _, f := range obj.Fields {
		v, err := env.eval(f.Val)
		if err != nil {
			return nil, err
		}
		out[f.Key] = v
	}
	return out, nil
}
