package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

const (
	// HeaderTraceparent carries the W3C Trace Context traceparent header on every outbound HTTP request.
	HeaderTraceparent = "traceparent"
	// HeaderHubTraceID carries the Hub's 32-hex trace identifier for downstream log correlation.
	HeaderHubTraceID = "X-Hub-Trace-Id"

	maxResponseBodyBytes = 10 << 20 // 10 MiB safety cap per upstream response
)

var (
	// ErrEndpointNotAllowed is returned when a pipeline references an undeclared connector/endpoint or raw URL.
	ErrEndpointNotAllowed = errors.New("pipeline: NON_RETRYABLE_BUSINESS: endpoint is not declared in pack allowlist")
	// ErrMaxItemsExceeded is returned when a runtime for_each list exceeds max_items.
	ErrMaxItemsExceeded = errors.New("pipeline: NON_RETRYABLE_BUSINESS: for_each items exceed max_items limit")
	// ErrInvalidPipeline is returned when a pipeline spec cannot be executed safely.
	ErrInvalidPipeline = errors.New("pipeline: NON_RETRYABLE_BUSINESS: invalid pipeline specification")
	// ErrMutationForbiddenInLoopOrRetry is returned when a mutation endpoint is invoked inside a loop or with retries.
	ErrMutationForbiddenInLoopOrRetry = errors.New("pipeline: NON_RETRYABLE_BUSINESS: mutation endpoint forbidden in loop or retry")
)

// UpstreamHTTPError represents a non-2xx HTTP response from a downstream connector.
type UpstreamHTTPError struct {
	ConnectorID  string `json:"connector_id"`
	EndpointID   string `json:"endpoint_id"`
	StatusCode   int    `json:"status_code"`
	SemanticCode string `json:"semantic_code"`
	Body         string `json:"body,omitempty"`
}

func (e *UpstreamHTTPError) Error() string {
	return fmt.Sprintf("pipeline: %s: connector=%s endpoint=%s http=%d", e.SemanticCode, e.ConnectorID, e.EndpointID, e.StatusCode)
}

type traceCtxKey struct{}

type traceContextData struct {
	TraceID     string
	Traceparent string
}

var w3cTraceparentRe = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$`)
var pathParamRe = regexp.MustCompile(`\{([a-zA-Z0-9_.-]+)\}`)

// WithTraceContext attaches an inbound trace ID and/or W3C traceparent to ctx for outbound propagation.
func WithTraceContext(ctx context.Context, traceID, traceparent string) context.Context {
	tid := strings.TrimSpace(traceID)
	tp := strings.TrimSpace(traceparent)
	if tid == "" && tp != "" {
		if m := w3cTraceparentRe.FindStringSubmatch(tp); len(m) == 3 {
			tid = m[1]
		}
	}
	return context.WithValue(ctx, traceCtxKey{}, traceContextData{
		TraceID:     tid,
		Traceparent: tp,
	})
}

// TraceIDFromContext returns the active trace ID on ctx, if any.
func TraceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if tc, ok := ctx.Value(traceCtxKey{}).(traceContextData); ok {
		return tc.TraceID
	}
	return ""
}

// StepTrace records deterministic execution telemetry for FDE Studio's Step Inspector.
type StepTrace struct {
	StepID                string            `json:"step_id"`
	Op                    string            `json:"op"`
	Input                 any               `json:"input,omitempty"`
	Output                any               `json:"output,omitempty"`
	Error                 string            `json:"error,omitempty"`
	DurationMs            int64             `json:"duration_ms"`
	FallbackUsed          bool              `json:"fallback_used,omitempty"`
	Children              []StepTrace       `json:"children,omitempty"`
	NullFields            []string          `json:"null_fields,omitempty"`
	RequestURL            string            `json:"request_url,omitempty"`
	SanitizedHeaders      map[string]string `json:"sanitized_headers,omitempty"`
	AuthorizationStripped bool              `json:"authorization_stripped,omitempty"`
}

// ExecutionResult holds the merged CEL output, per-step results, and Step Inspector traces.
type ExecutionResult struct {
	Output  map[string]any `json:"output"`
	Steps   map[string]any `json:"steps"`
	Traces  []StepTrace    `json:"traces"`
	TraceID string         `json:"trace_id,omitempty"`
}

// ExecutorConfig configures optional Executor runtime policies such as LocalDevMode,
// dynamic ConnectorStore resolution, and cross-pack read-only execution.
type ExecutorConfig struct {
	// LocalDevMode physically blocks any mutation endpoint on a connector with Env == pack.EnvProd.
	LocalDevMode bool
	// Now overrides the clock used by resilience controls and trace durations (defaults to time.Now).
	Now func() time.Time
	// Resilience optionally shares an externally managed ResilienceManager across executors.
	Resilience *ResilienceManager
	// PackResolver resolves target BusinessPacks by (packID, semverRange) for cross-pack read-only execution.
	PackResolver PackVersionResolver
	// PermissionAuthorizer enforces Fail-Closed joint federated permissions on cross-pack ExportedNodes.
	PermissionAuthorizer PermissionAuthorizer
	// ConnectorResolver resolves live SystemConnectors from Hub ConnectorStore dynamically at runtime.
	ConnectorResolver ConnectorResolver
	// MaxCrossPackDepth caps cross-pack recursion depth (defaults to DefaultMaxCrossPackDepth = 4).
	MaxCrossPackDepth int
}

// Executor is the bounded Rx-style deterministic Go pipeline runtime (zero LLM loop).
type Executor struct {
	cel            *celengine.Engine
	httpClient     *http.Client
	downstreamAuth auth.DownstreamAuthProvider
	resilience     *ResilienceManager
	cfg            ExecutorConfig
}

// NewExecutor creates an Executor with default production SSRF-hardened configuration.
func NewExecutor(cel *celengine.Engine, httpClient *http.Client, downstreamAuth auth.DownstreamAuthProvider) *Executor {
	return NewExecutorWithConfig(cel, httpClient, downstreamAuth, ExecutorConfig{})
}

// NewExecutorWithConfig creates an Executor with explicit ExecutorConfig (e.g., LocalDevMode for fde-cli).
func NewExecutorWithConfig(cel *celengine.Engine, httpClient *http.Client, downstreamAuth auth.DownstreamAuthProvider, cfg ExecutorConfig) *Executor {
	if httpClient == nil {
		httpClient = security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
			Timeout: pack.MaxPipelineTimeout,
		})
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxCrossPackDepth <= 0 {
		cfg.MaxCrossPackDepth = DefaultMaxCrossPackDepth
	}
	res := cfg.Resilience
	if res == nil {
		res = NewResilienceManager(cfg.Now)
	}
	return &Executor{
		cel:            cel,
		httpClient:     httpClient,
		downstreamAuth: downstreamAuth,
		resilience:     res,
		cfg:            cfg,
	}
}

// Resilience returns the underlying per-connector ResilienceManager.
func (e *Executor) Resilience() *ResilienceManager {
	return e.resilience
}

// MetricsSnapshot returns Prometheus-style operational counters for every connector exercised by this Executor.
func (e *Executor) MetricsSnapshot() map[string]ConnectorMetricsSnapshot {
	return e.resilience.MetricsSnapshot()
}

// Run executes a bounded read-only query PipelineSpec against p's allowlisted connectors and returns
// merged CEL output (optionally pruned via OutputPick) along with complete Step Inspector traces.
// Enforces readOnly=true so mutation endpoints CANNOT sneak into query_pipeline and bypass approval.
func (e *Executor) Run(ctx context.Context, p *pack.Pack, spec pack.PipelineSpec, input map[string]any, principal *auth.Principal) (*ExecutionResult, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil pack", ErrInvalidPipeline)
	}
	traceID := resolveOrGenerateTraceID(ctx)
	visitedPacks := map[string]bool{}
	if strings.TrimSpace(p.Manifest.ID) != "" {
		visitedPacks[strings.TrimSpace(p.Manifest.ID)] = true
	}
	return e.runInternal(ctx, p, spec, input, principal, traceID, visitedPacks, map[string]bool{}, 0, true)
}

func (e *Executor) runInternal(
	ctx context.Context,
	p *pack.Pack,
	spec pack.PipelineSpec,
	input map[string]any,
	principal *auth.Principal,
	traceID string,
	visitedPacks map[string]bool,
	visitedExports map[string]bool,
	depth int,
	readOnly bool,
) (*ExecutionResult, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil pack", ErrInvalidPipeline)
	}
	if e.cel == nil {
		return nil, fmt.Errorf("%w: nil celengine", ErrInvalidPipeline)
	}

	timeout := pack.MaxPipelineTimeout
	if strings.TrimSpace(spec.Timeout) != "" {
		d, err := time.ParseDuration(spec.Timeout)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("%w: invalid pipeline timeout %q", ErrInvalidPipeline, spec.Timeout)
		}
		if d > pack.MaxPipelineTimeout {
			d = pack.MaxPipelineTimeout
		}
		timeout = d
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	state := &execState{
		pack:           p,
		principal:      principal,
		userMap:        principalToMap(principal),
		traceID:        traceID,
		visitedPacks:   visitedPacks,
		visitedExports: visitedExports,
		depth:          depth,
		readOnly:       readOnly,
		steps:          make(map[string]any),
	}
	scope := &execScope{
		state: state,
		input: shallowCopyMap(input),
	}

	for _, step := range spec.Steps {
		if _, err := e.execStep(runCtx, scope, step, false); err != nil {
			return &ExecutionResult{
				Steps:   state.snapshotSteps(),
				Traces:  state.snapshotTraces(),
				TraceID: traceID,
			}, err
		}
	}

	stepsSnap := state.snapshotSteps()
	var output map[string]any
	if len(spec.Output) == 0 {
		output = stepsSnap
	} else {
		output = make(map[string]any, len(spec.Output))
		evalCtx := celengine.EvalContext{
			Input: scope.input,
			Steps: stepsSnap,
			User:  state.userMap,
		}
		for k, expr := range spec.Output {
			val, err := e.cel.Eval(expr, evalCtx)
			if err != nil {
				return &ExecutionResult{
					Steps:   stepsSnap,
					Traces:  state.snapshotTraces(),
					TraceID: traceID,
				}, fmt.Errorf("pipeline: output[%q] cel eval: %w", k, err)
			}
			output[k] = val
		}
	}

	if len(spec.OutputPick) > 0 {
		if pruned, ok := PruneOutputPick(output, spec.OutputPick).(map[string]any); ok {
			output = pruned
		}
	}

	return &ExecutionResult{
		Output:  output,
		Steps:   stepsSnap,
		Traces:  state.snapshotTraces(),
		TraceID: traceID,
	}, nil
}

// CallEndpoint directly invokes a single allowlisted connector endpoint with full SSRF allowlist,
// dynamic ConnectorStore resolution, LocalDevMode prod-mutation lock, per-connector resilience,
// downstream auth, and W3C traceparent propagation.
func (e *Executor) CallEndpoint(ctx context.Context, p *pack.Pack, ref pack.EndpointRef, params map[string]any, body any, principal *auth.Principal) (any, error) {
	conn, ep, ok := e.resolveEndpoint(ctx, p, ref.ConnectorID, ref.EndpointID, ref.Call)
	if !ok {
		return nil, fmt.Errorf("%w: connector=%q endpoint=%q call=%q", ErrEndpointNotAllowed, ref.ConnectorID, ref.EndpointID, ref.Call)
	}
	if e.cfg.LocalDevMode && conn.Env == pack.EnvProd && ep.Kind == pack.EndpointKindMutation {
		return nil, fmt.Errorf("%w: connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID)
	}

	traceID := resolveOrGenerateTraceID(ctx)
	callCtx := ctx
	var cancel context.CancelFunc
	if ep.Timeout != "" {
		if d, err := time.ParseDuration(ep.Timeout); err == nil && d > 0 {
			if d > pack.MaxPipelineTimeout {
				d = pack.MaxPipelineTimeout
			}
			callCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}

	resp, _, err := e.doHTTPRequestWithMeta(callCtx, conn, ep, params, body, principal, traceID)
	return resp, err
}

type execState struct {
	pack           *pack.Pack
	principal      *auth.Principal
	userMap        map[string]any
	traceID        string
	visitedPacks   map[string]bool
	visitedExports map[string]bool
	depth          int
	readOnly       bool

	mu     sync.RWMutex
	steps  map[string]any
	traces []StepTrace
}

func (s *execState) setStepOutput(id string, val any) {
	if id == "" {
		return
	}
	s.mu.Lock()
	s.steps[id] = val
	s.mu.Unlock()
}

func (s *execState) snapshotSteps() map[string]any {
	s.mu.RLock()
	out := make(map[string]any, len(s.steps))
	for k, v := range s.steps {
		out[k] = v
	}
	s.mu.RUnlock()
	return out
}

func (s *execState) appendTrace(tr StepTrace) {
	s.mu.Lock()
	s.traces = append(s.traces, tr)
	s.mu.Unlock()
}

func (s *execState) snapshotTraces() []StepTrace {
	s.mu.RLock()
	out := make([]StepTrace, len(s.traces))
	copy(out, s.traces)
	s.mu.RUnlock()
	return out
}

type execScope struct {
	state      *execState
	input      map[string]any
	localSteps map[string]any
	item       any
}

func (sc *execScope) setStepOutput(id string, val any) {
	if id == "" {
		return
	}
	if sc.localSteps != nil {
		sc.localSteps[id] = val
		return
	}
	sc.state.setStepOutput(id, val)
}

func (sc *execScope) evalContext(resp any) celengine.EvalContext {
	var stepsSnap map[string]any
	if sc.localSteps != nil {
		stepsSnap = make(map[string]any, len(sc.localSteps))
		for k, v := range sc.localSteps {
			stepsSnap[k] = v
		}
	} else {
		stepsSnap = sc.state.snapshotSteps()
	}
	return celengine.EvalContext{
		Input: sc.input,
		Steps: stepsSnap,
		User:  sc.state.userMap,
		Item:  sc.item,
		Resp:  resp,
	}
}
