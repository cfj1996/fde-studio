package flowlang

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

const maxSubflowNestingDepth = 4

// UseDecl declares a read-only sub-flow invocation step inside a flow body.
type UseDecl struct {
	ID          string
	SubflowRef  string
	With        *ObjectLitExpr
	When        Expr
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// PlanSubflow summarizes one read-only sub-flow or cross-pack capability invoked via `use` in ExecutionPlan.
type PlanSubflow struct {
	NodeID             string   `json:"node_id"`
	SubflowRef         string   `json:"subflow_ref"`
	FlowName           string   `json:"flow_name"`
	Package            string   `json:"package,omitempty"`
	ExportKey          string   `json:"export_key,omitempty"`
	Mode               string   `json:"mode,omitempty"`
	WorstCaseReadCalls int      `json:"worst_case_read_calls"`
	Endpoints          []string `json:"endpoints,omitempty"`
	IRDigest           string   `json:"ir_digest,omitempty"`
}

type loadedSubflow struct {
	path          string
	checked       *CheckedFlow
	compiled      *CompiledFlow
	isCapability  bool
	pkgName       string
	exportKey     string
	capPkg        *CapabilityPackageStub
	capStub       *CapabilityExportStub
	capInputType  *ObjectType
	capOutputType *Type
	deprecated    string
}

func (s *loadedSubflow) worstCaseReadCalls() int {
	if s == nil {
		return 0
	}
	if s.isCapability && s.capStub != nil {
		if s.capStub.WorstCaseReadCalls > 0 {
			return s.capStub.WorstCaseReadCalls
		}
		return 0
	}
	if s.compiled != nil && s.compiled.plan != nil {
		return s.compiled.plan.WorstCaseReadCalls
	}
	return 0
}

func (s *loadedSubflow) capDigest() string {
	if s == nil || !s.isCapability {
		return ""
	}
	if s.capPkg != nil && s.capPkg.ExportedContractSHA256 != "" {
		return s.capPkg.ExportedContractSHA256
	}
	if s.capStub != nil {
		return computeExportStubDigest(s.pkgName, s.exportKey, *s.capStub)
	}
	return ""
}

func (st *moduleLoaderState) loadSubflowModule(modKey, fname, src string, res *ResolvedImport, span Span) *loadedSubflow {
	nextDepth := st.subflowDepth + 1
	if nextDepth > maxSubflowNestingDepth {
		st.diags = append(st.diags, newErrorDiag(
			CodeBudgetExceeded, span,
			fmt.Sprintf("sub-flow nesting depth %d exceeds maximum allowed depth %d", nextDepth, maxSubflowNestingDepth),
			"flatten nested sub-flow composition to at most 4 levels",
		))
		return nil
	}
	if res.Effect != "" && res.Effect != "read" {
		st.diags = append(st.diags, newErrorDiag(
			CodeSubflowWriteForbidden, span,
			fmt.Sprintf("sub-flow %q declares forbidden effect %q (only read-only sub-flows may be imported)", res.RawPath, res.Effect),
			"sub-flows must be read-only without commit blocks",
		))
		return nil
	}

	subFF, pDiags := ParseFlow(fname, src)
	st.diags = append(st.diags, pDiags...)
	if HasErrors(pDiags) || subFF == nil || subFF.Flow == nil {
		return nil
	}
	if subFF.Flow.Commit != nil {
		st.diags = append(st.diags, newErrorDiag(
			CodeSubflowWriteForbidden, span,
			fmt.Sprintf("sub-flow %q contains a commit block; write sub-flows are strictly forbidden", subFF.Flow.Name),
			"remove commit from the sub-flow and keep writes exclusively in the top-level flow",
		))
		return nil
	}

	nextVisiting := append(append([]string(nil), st.visiting...), modKey)
	subChecked, cDiags := checkFlowInternal(subFF, st.opts, nextVisiting, nextDepth, true)
	st.diags = append(st.diags, cDiags...)
	if HasErrors(cDiags) || subChecked == nil {
		return nil
	}

	plan, err := BuildExecutionPlan(subChecked)
	if err != nil {
		st.diags = append(st.diags, newErrorDiag(CodePolicyInvalid, span, err.Error(), ""))
		return nil
	}
	irBytes, digest, err := buildCanonicalClosureIR(subChecked, plan)
	if err != nil {
		st.diags = append(st.diags, newErrorDiag(CodePolicyInvalid, span, err.Error(), ""))
		return nil
	}
	plan.IRDigest = digest

	compiled := &CompiledFlow{
		file:         subChecked.file,
		catalog:      subChecked.catalog,
		policy:       subChecked.policy,
		stages:       subChecked.stages,
		inputType:    subChecked.inputType,
		outputType:   subChecked.outputType,
		fnParamTypes: subChecked.fnParamTypes,
		callTargets:  subChecked.callTargets,
		subflows:     subChecked.compiledSubflows(),
		capabilities: subChecked.compiledCapabilities(),
		plan:         plan,
		irJSON:       irBytes,
		digest:       digest,
	}
	return &loadedSubflow{
		path:       modKey,
		checked:    subChecked,
		compiled:   compiled,
		deprecated: res.Deprecated,
	}
}

func (fc *flowChecker) checkUse(ud UseDecl) {
	fc.usedFeatures["flow.use"] = true
	fc.diags = append(fc.diags, validateAnnotations(ud.Annotations, AnnTargetField, nil, fc.annotations)...)
	if ReservedNamespaces[ud.ID] {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolShadowing, ud.Span, fmt.Sprintf("use %q shadows reserved namespace", ud.ID), "choose a non-reserved identifier"))
		return
	}
	if fc.isFlowSymbolTaken(ud.ID) {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, ud.Span, fmt.Sprintf("duplicate symbol %q in use declaration", ud.ID), ""))
		return
	}

	var sub *loadedSubflow
	if fc.modGraph != nil {
		sub = fc.modGraph.subflows[ud.SubflowRef]
	}
	if sub != nil && sub.isCapability {
		fc.checkCapabilityUse(ud, sub)
		return
	}
	if sub == nil || sub.compiled == nil || sub.checked == nil {
		// If the import itself already failed (e.g. cycle or write-forbidden), avoid noisy duplicate errors.
		if fc.modGraph == nil || fc.modGraph.bindings[ud.SubflowRef] == nil {
			fc.diags = append(fc.diags, newErrorDiag(
				CodeSymbolUndefined, ud.Span,
				fmt.Sprintf("unknown sub-flow %q in use %q", ud.SubflowRef, ud.ID),
				fmt.Sprintf("import the sub-flow with: import %s from \"flow/...\"", ud.SubflowRef),
			))
		}
		fc.useTypes[ud.ID] = AnyType()
		return
	}
	if sub.compiled.file.Flow.Commit != nil {
		fc.diags = append(fc.diags, newErrorDiag(
			CodeSubflowWriteForbidden, ud.Span,
			fmt.Sprintf("sub-flow %q contains a commit block; write sub-flows are forbidden", ud.SubflowRef),
			"",
		))
		fc.useTypes[ud.ID] = AnyType()
		return
	}

	scope := newExprScope(fc.baseFlowVars(), nil, nil)
	if ud.When != nil {
		wt := fc.inferExpr(ud.When, scope)
		fc.requireBool(ud.When.GetSpan(), wt, "use.when")
		scope = scope.withNarrowed(extractNonNullWhenTrue(ud.When))
	}
	fc.checkWithAgainstObjectInput(ud.With, sub.checked.inputType, "sub-flow "+ud.SubflowRef, scope, ud.Span)

	fc.usedSubflows[ud.ID] = sub
	for id, ep := range sub.checked.usedEndpoints {
		fc.usedEndpoints[id] = ep
	}
	for _, tr := range sub.checked.taintTraces {
		if tr.Disposition != "exposed" {
			fc.taintTraces = append(fc.taintTraces, TaintTrace{
				FieldPath:   ud.ID + "." + tr.FieldPath,
				Sensitivity: tr.Sensitivity,
				Disposition: tr.Disposition,
			})
		}
	}

	outType := sub.checked.outputType.Clone()
	if ud.When != nil {
		outType = outType.AsNullable()
	}
	fc.useTypes[ud.ID] = outType
}

func (fc *flowChecker) checkCapabilityUse(ud UseDecl, sub *loadedSubflow) {
	fc.usedFeatures["flow.capability"] = true
	scope := newExprScope(fc.baseFlowVars(), nil, nil)
	if ud.When != nil {
		wt := fc.inferExpr(ud.When, scope)
		fc.requireBool(ud.When.GetSpan(), wt, "use.when")
		scope = scope.withNarrowed(extractNonNullWhenTrue(ud.When))
	}
	fc.checkWithAgainstObjectInput(ud.With, sub.capInputType, "capability "+sub.path, scope, ud.Span)
	fc.usedSubflows[ud.ID] = sub
	outType := sub.capOutputType.Clone()
	if ud.When != nil {
		outType = outType.AsNullable()
	}
	fc.useTypes[ud.ID] = outType
}

func (fc *flowChecker) checkWithAgainstObjectInput(with *ObjectLitExpr, inputSchema *ObjectType, targetLabel string, scope *exprScope, fallback Span) {
	provided := make(map[string]*Type)
	spans := make(map[string]Span)
	if with != nil {
		for _, f := range with.Fields {
			provided[f.Key] = fc.inferExpr(f.Val, scope)
			spans[f.Key] = f.Span
		}
	}
	if inputSchema == nil {
		return
	}
	for k, spec := range inputSchema.Fields {
		pt, ok := provided[k]
		if !ok {
			if !spec.Optional && !spec.HasDefault && !spec.Type.Nullable {
				fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fallback, fmt.Sprintf("missing required parameter %q for %s", k, targetLabel), ""))
			}
			continue
		}
		switch CheckAssignable(pt, spec.Type) {
		case AssignNullableViolation:
			fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, spans[k], fmt.Sprintf("cannot pass nullable '%s' to required field '%s: %s' of %s", pt.String(), k, spec.Type.String(), targetLabel), "use '??' fallback or guard with 'when: ... != null'"))
		case AssignMismatch:
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, spans[k], fmt.Sprintf("parameter %q of %s expects %s, got %s", k, targetLabel, spec.Type.String(), pt.String()), ""))
		case AssignDynamicWarning:
			fc.diags = append(fc.diags, newWarnDiag(CodeWarnDynamicAny, spans[k], fmt.Sprintf("dynamic 'any' passed to parameter %q of %s", k, targetLabel), ""))
		}
	}
	for k, sp := range spans {
		if _, exists := inputSchema.Fields[k]; !exists {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, sp, fmt.Sprintf("unknown parameter %q for %s", k, targetLabel), ""))
		}
	}
}

func (fc *flowChecker) subflowWorstCaseReadCalls() int {
	total := 0
	for _, st := range normalizeFlowSteps(fc.file.Flow) {
		if st.Kind == "use" && st.Use != nil {
			if sub, ok := fc.usedSubflows[st.Use.ID]; ok && sub != nil {
				total += sub.worstCaseReadCalls()
			}
		}
	}
	return total
}

func (cf *CheckedFlow) compiledSubflows() map[string]*CompiledFlow {
	if cf == nil || len(cf.usedSubflows) == 0 {
		return nil
	}
	out := make(map[string]*CompiledFlow)
	for _, st := range normalizeFlowSteps(cf.file.Flow) {
		if st.Kind == "use" && st.Use != nil {
			if sub, ok := cf.usedSubflows[st.Use.ID]; ok && sub != nil && !sub.isCapability && sub.compiled != nil {
				out[st.Use.SubflowRef] = sub.compiled
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func buildUsePlanStageAndInfo(cf *CheckedFlow, ud UseDecl) (PlanCall, PlanSubflow, int) {
	sub := cf.usedSubflows[ud.ID]
	flowName := ud.SubflowRef
	proto := "subflow"
	pkgName := ""
	exportKey := ""
	mode := ""
	worst := 0
	digest := ""
	var eps []string
	if sub != nil && sub.isCapability {
		flowName = sub.pkgName + "/" + sub.exportKey
		proto = "capability"
		pkgName = sub.pkgName
		exportKey = sub.exportKey
		mode = "capability"
		worst = sub.worstCaseReadCalls()
		digest = sub.capDigest()
	} else if sub != nil && sub.compiled != nil && sub.compiled.plan != nil {
		flowName = sub.compiled.file.Flow.Name
		worst = sub.compiled.plan.WorstCaseReadCalls
		digest = sub.compiled.digest
		eps = append(eps, sub.compiled.plan.Dependencies.Endpoints...)
	}
	sort.Strings(eps)
	call := PlanCall{
		NodeID:         ud.ID,
		Kind:           "use",
		EndpointID:     flowName,
		Protocol:       proto,
		Effect:         EffectRead,
		WorstCaseCalls: worst,
		Concurrency:    1,
		Doc:            ud.Doc,
	}
	info := PlanSubflow{
		NodeID:             ud.ID,
		SubflowRef:         ud.SubflowRef,
		FlowName:           flowName,
		Package:            pkgName,
		ExportKey:          exportKey,
		Mode:               mode,
		WorstCaseReadCalls: worst,
		Endpoints:          eps,
		IRDigest:           digest,
	}
	return call, info, worst
}

func flowHasTransportCalls(flow *CompiledFlow) bool {
	if flow == nil || flow.file == nil || flow.file.Flow == nil {
		return false
	}
	if len(flow.file.Flow.Fetches) > 0 || flow.file.Flow.Commit != nil {
		return true
	}
	for _, sub := range flow.subflows {
		if flowHasTransportCalls(sub) {
			return true
		}
	}
	return false
}

func (r *Runtime) execUseStep(flowCtx context.Context, env *evalEnv, principal Principal, parentFlow *CompiledFlow, ud UseDecl) (stepOutcome, error) {
	shouldRun, err := evalOptionalBool(env, ud.When, true)
	if err != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
	}
	if !shouldRun {
		env.globals[ud.ID] = NullValue()
		return stepOutcome{}, nil
	}
	if capTarget, isCap := parentFlow.capabilities[ud.SubflowRef]; isCap && capTarget != nil {
		return r.execCapabilityUseStep(flowCtx, env, ud, capTarget)
	}
	subFlow := parentFlow.subflows[ud.SubflowRef]
	if subFlow == nil || subFlow.file == nil || subFlow.file.Flow == nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, fmt.Errorf("flowlang: compiled sub-flow %q not found", ud.SubflowRef))
	}
	if subFlow.file.Flow.Commit != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, fmt.Errorf("flowlang: sub-flow %q cannot contain commit", ud.SubflowRef))
	}
	passed, err := evalWithParams(env, ud.With)
	if err != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
	}

	subEnv := &evalEnv{
		ctx:         flowCtx,
		budget:      env.budget, // shared atomic budget prevents read-call / step / memory bypass
		divScale:    subFlow.policy.DecimalDivScale,
		rounding:    subFlow.policy.DecimalRounding,
		maxFnDep:    subFlow.policy.MaxFnCallDepth,
		builtins:    r.builtins,
		funcs:       indexFnDecls(subFlow.file.Functions),
		fnTypes:     subFlow.fnParamTypes,
		callTargets: subFlow.callTargets,
		globals:     make(map[string]Value),
	}
	subInputs, err := bindSubflowInputs(subEnv, subFlow, passed)
	if err != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
	}
	subEnv.globals["input"] = MapValue(subInputs)
	subFetchBag := make(map[string]Value, len(subFlow.file.Flow.Fetches))
	subEnv.globals["fetch"] = MapValue(subFetchBag)

	subOut, err := r.execFlowSteps(flowCtx, subEnv, principal, subFlow, subFetchBag)
	if err != nil {
		return stepOutcome{}, err
	}
	if len(subOut.violations) > 0 {
		return stepOutcome{
			violations: subOut.violations,
			stoppedAt:  "use:" + ud.ID + ":" + subOut.stoppedAt,
		}, nil
	}

	var result Value
	switch {
	case subOut.earlyExit:
		result = subOut.output
	case subFlow.file.Flow.Output != nil:
		result, err = r.execOutput(subEnv, subFlow.file.Flow.Output)
		if err != nil {
			return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
		}
	default:
		result = NullValue()
	}
	if env.budget != nil {
		if err := env.budget.ChargeMemory(result.EstimateBytes()); err != nil {
			return stepOutcome{}, err
		}
	}
	env.globals[ud.ID] = result
	return stepOutcome{}, nil
}

func bindSubflowInputs(env *evalEnv, subFlow *CompiledFlow, provided map[string]Value) (map[string]Value, error) {
	out := make(map[string]Value, len(subFlow.file.Flow.Inputs))
	for _, fd := range subFlow.file.Flow.Inputs {
		if v, ok := provided[fd.Name]; ok {
			out[fd.Name] = v
			continue
		}
		if fd.Default != nil {
			dv, err := env.eval(fd.Default)
			if err != nil {
				return nil, fmt.Errorf("flowlang: sub-flow %q input %q default eval failed: %w", subFlow.file.Flow.Name, fd.Name, err)
			}
			out[fd.Name] = dv
			continue
		}
		if fd.Optional || fd.Type.Nullable {
			out[fd.Name] = NullValue()
			continue
		}
		return nil, fmt.Errorf("flowlang: missing required input %q for sub-flow %q", fd.Name, subFlow.file.Flow.Name)
	}
	// Preserve any extra keys only if schema allows (already checked statically).
	for k, v := range provided {
		if _, exists := out[k]; !exists && !strings.HasPrefix(k, "__") {
			out[k] = v
		}
	}
	return out, nil
}
