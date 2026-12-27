package pipeline

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"golang.org/x/sync/errgroup"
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

// Executor is the 6-operator bounded Rx-style deterministic Go pipeline runtime (zero LLM loop).
type Executor struct {
	cel            *celengine.Engine
	httpClient     *http.Client
	downstreamAuth auth.DownstreamAuthProvider
	resilience     *ResilienceManager
	cfg            ExecutorConfig
}

// NewExecutor creates an Executor with default production configuration.
func NewExecutor(cel *celengine.Engine, httpClient *http.Client, downstreamAuth auth.DownstreamAuthProvider) *Executor {
	return NewExecutorWithConfig(cel, httpClient, downstreamAuth, ExecutorConfig{})
}

// NewExecutorWithConfig creates an Executor with explicit ExecutorConfig (e.g., LocalDevMode for fde-cli).
func NewExecutorWithConfig(cel *celengine.Engine, httpClient *http.Client, downstreamAuth auth.DownstreamAuthProvider, cfg ExecutorConfig) *Executor {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: pack.MaxPipelineTimeout}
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

// Run executes a bounded 6-operator PipelineSpec against p's allowlisted connectors and returns
// merged CEL output along with complete Step Inspector traces.
func (e *Executor) Run(ctx context.Context, p *pack.Pack, spec pack.PipelineSpec, input map[string]any, principal *auth.Principal) (*ExecutionResult, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil pack", ErrInvalidPipeline)
	}
	traceID := resolveOrGenerateTraceID(ctx)
	visitedPacks := map[string]bool{}
	if strings.TrimSpace(p.Manifest.ID) != "" {
		visitedPacks[strings.TrimSpace(p.Manifest.ID)] = true
	}
	return e.runInternal(ctx, p, spec, input, principal, traceID, visitedPacks, map[string]bool{}, 0, false)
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
	localSteps map[string]any // non-nil inside for_each item iterations for isolated per-item state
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

func (e *Executor) execStep(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, error) {
	start := e.cfg.Now()
	stepCtx := ctx
	var cancel context.CancelFunc
	if strings.TrimSpace(step.Timeout) != "" {
		d, err := time.ParseDuration(step.Timeout)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("%w: step %q invalid timeout %q", ErrInvalidPipeline, step.ID, step.Timeout)
		}
		if d > pack.MaxPipelineTimeout {
			d = pack.MaxPipelineTimeout
		}
		stepCtx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}

	var (
		traceInput any
		output     any
		details    stepTraceDetails
		err        error
	)

	switch step.Op {
	case pack.OpSequence:
		ids := make([]string, 0, len(step.Steps))
		for _, ch := range step.Steps {
			ids = append(ids, ch.ID)
		}
		traceInput = map[string]any{"steps": ids}
		for _, child := range step.Steps {
			output, err = e.execStep(stepCtx, scope, child, inLoop)
			if err != nil {
				break
			}
		}

	case pack.OpParallel:
		ids := make([]string, 0, len(step.Steps))
		for _, ch := range step.Steps {
			ids = append(ids, ch.ID)
		}
		traceInput = map[string]any{"steps": ids}
		output, err = e.execParallel(stepCtx, scope, step, inLoop)

	case pack.OpForEach:
		output, traceInput, err = e.execForEach(stepCtx, scope, step)

	case pack.OpPaginate:
		output, traceInput, details, err = e.execPaginate(stepCtx, scope, step)

	case pack.OpSwitch:
		output, traceInput, err = e.execSwitch(stepCtx, scope, step, inLoop)

	case pack.OpCall:
		output, traceInput, details, err = e.execCall(stepCtx, scope, step, inLoop)

	default:
		err = fmt.Errorf("%w: unsupported step op %q", ErrInvalidPipeline, step.Op)
	}

	durationMs := e.cfg.Now().Sub(start).Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}

	if err != nil {
		// Security boundaries MUST NEVER be bypassed via on_error: fallback.
		if strings.EqualFold(strings.TrimSpace(step.OnError), "fallback") && !isHardSecurityError(err) {
			scope.setStepOutput(step.ID, step.Fallback)
			scope.state.appendTrace(StepTrace{
				StepID:                step.ID,
				Op:                    string(step.Op),
				Input:                 traceInput,
				Output:                step.Fallback,
				Error:                 err.Error(),
				DurationMs:            durationMs,
				FallbackUsed:          true,
				Children:              details.Children,
				NullFields:            collectNullFields(step.Fallback),
				RequestURL:            details.RequestURL,
				SanitizedHeaders:      details.SanitizedHeaders,
				AuthorizationStripped: details.AuthorizationStripped,
			})
			return step.Fallback, nil
		}

		scope.state.appendTrace(StepTrace{
			StepID:                step.ID,
			Op:                    string(step.Op),
			Input:                 traceInput,
			Error:                 err.Error(),
			DurationMs:            durationMs,
			Children:              details.Children,
			RequestURL:            details.RequestURL,
			SanitizedHeaders:      details.SanitizedHeaders,
			AuthorizationStripped: details.AuthorizationStripped,
		})
		return nil, err
	}

	scope.setStepOutput(step.ID, output)
	scope.state.appendTrace(StepTrace{
		StepID:                step.ID,
		Op:                    string(step.Op),
		Input:                 traceInput,
		Output:                output,
		DurationMs:            durationMs,
		Children:              details.Children,
		NullFields:            collectNullFields(output),
		RequestURL:            details.RequestURL,
		SanitizedHeaders:      details.SanitizedHeaders,
		AuthorizationStripped: details.AuthorizationStripped,
	})
	return output, nil
}

func (e *Executor) execParallel(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, error) {
	g, gCtx := errgroup.WithContext(ctx)
	var mu sync.Mutex
	results := make(map[string]any, len(step.Steps))

	for i, child := range step.Steps {
		idx := i
		ch := child
		g.Go(func() error {
			// If we are inside an isolated for_each item scope, give each parallel branch
			// its own shallow snapshot of localSteps to prevent concurrent map read/write.
			branchScope := scope
			if scope.localSteps != nil {
				copied := make(map[string]any, len(scope.localSteps))
				for k, v := range scope.localSteps {
					copied[k] = v
				}
				branchScope = &execScope{
					state:      scope.state,
					input:      scope.input,
					localSteps: copied,
					item:       scope.item,
				}
			}
			out, err := e.execStep(gCtx, branchScope, ch, inLoop)
			if err != nil {
				return err
			}
			key := ch.ID
			if key == "" {
				key = fmt.Sprintf("step_%d", idx)
			}
			mu.Lock()
			results[key] = out
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return results, nil
}

func (e *Executor) execForEach(ctx context.Context, scope *execScope, step pack.StepSpec) (any, any, error) {
	if strings.TrimSpace(step.ItemsExpr) == "" {
		return nil, nil, fmt.Errorf("%w: for_each step %q requires items_expr", ErrInvalidPipeline, step.ID)
	}
	rawItems, err := e.cel.Eval(step.ItemsExpr, scope.evalContext(nil))
	if err != nil {
		return nil, nil, fmt.Errorf("pipeline: for_each %q items_expr: %w", step.ID, err)
	}
	items, err := toAnySlice(rawItems)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: for_each %q items_expr did not return list: %v", ErrInvalidPipeline, step.ID, err)
	}

	maxItems := step.MaxItems
	if maxItems <= 0 || maxItems > pack.MaxForEachItems {
		maxItems = pack.MaxForEachItems
	}
	if len(items) > maxItems {
		return nil, map[string]any{"count": len(items), "max_items": maxItems},
			fmt.Errorf("%w: for_each %q got %d items (max %d)", ErrMaxItemsExceeded, step.ID, len(items), maxItems)
	}

	concurrency := step.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > pack.MaxForEachConcurrency {
		concurrency = pack.MaxForEachConcurrency
	}

	traceInput := map[string]any{
		"count":       len(items),
		"max_items":   maxItems,
		"concurrency": concurrency,
	}

	results := make([]any, len(items))
	baseSteps := scope.state.snapshotSteps()
	if scope.localSteps != nil {
		for k, v := range scope.localSteps {
			baseSteps[k] = v
		}
	}

	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)

	for i, elem := range items {
		idx := i
		itemVal := elem
		g.Go(func() error {
			itemInput := shallowCopyMap(scope.input)
			if step.ItemVar != "" {
				itemInput[step.ItemVar] = itemVal
			}
			itemSteps := make(map[string]any, len(baseSteps))
			for k, v := range baseSteps {
				itemSteps[k] = v
			}
			itemScope := &execScope{
				state:      scope.state,
				input:      itemInput,
				localSteps: itemSteps,
				item:       itemVal,
			}

			if len(step.Steps) > 0 {
				var lastOut any
				for _, child := range step.Steps {
					out, err := e.execStep(gCtx, itemScope, child, true)
					if err != nil {
						return err
					}
					lastOut = out
				}
				results[idx] = lastOut
				return nil
			}

			// Allow direct call shorthand on for_each when no nested steps are specified.
			if step.ConnectorID != "" || step.EndpointID != "" || step.Call != "" || step.PackRef != "" || step.ExportID != "" {
				callStep := pack.StepSpec{
					ID:          fmt.Sprintf("%s[%d]", step.ID, idx),
					Op:          pack.OpCall,
					ConnectorID: step.ConnectorID,
					EndpointID:  step.EndpointID,
					Call:        step.Call,
					PackRef:     step.PackRef,
					ExportID:    step.ExportID,
					Params:      step.Params,
					BodyExpr:    step.BodyExpr,
					Retry:       step.Retry,
					OnError:     step.OnError,
					Fallback:    step.Fallback,
				}
				out, err := e.execStep(gCtx, itemScope, callStep, true)
				if err != nil {
					return err
				}
				results[idx] = out
				return nil
			}

			results[idx] = itemVal
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, traceInput, err
	}
	return results, traceInput, nil
}

func (e *Executor) execPaginate(ctx context.Context, scope *execScope, step pack.StepSpec) (any, any, stepTraceDetails, error) {
	conn, ep, ok := e.resolveEndpoint(ctx, scope.state.pack, step.ConnectorID, step.EndpointID, step.Call)
	if !ok {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("%w: step %q connector=%q endpoint=%q call=%q", ErrEndpointNotAllowed, step.ID, step.ConnectorID, step.EndpointID, step.Call)
	}
	if e.cfg.LocalDevMode && conn.Env == pack.EnvProd && ep.Kind == pack.EndpointKindMutation {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("%w: connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID)
	}
	if ep.Kind == pack.EndpointKindMutation {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("%w: paginate step %q references mutation endpoint %q", ErrMutationForbiddenInLoopOrRetry, step.ID, ep.ID)
	}

	maxPages := step.MaxPages
	if maxPages <= 0 || maxPages > pack.MaxPaginatePages {
		maxPages = pack.MaxPaginatePages
	}
	cursorParam := strings.TrimSpace(step.CursorParam)
	if cursorParam == "" {
		cursorParam = "cursor"
	}
	itemsPath := strings.TrimSpace(step.ItemsPath)
	if itemsPath == "" {
		itemsPath = "items"
	}

	traceInput := map[string]any{
		"connector_id": conn.ID,
		"endpoint_id":  ep.ID,
		"max_pages":    maxPages,
		"cursor_param": cursorParam,
	}

	allItems := make([]any, 0)
	cursor := ""
	pagesFetched := 0
	truncated := false
	var lastMeta httpCallMeta

	for page := 0; page < maxPages; page++ {
		params, err := e.evalParams(step.Params, scope.evalContext(nil))
		if err != nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("pipeline: paginate %q params: %w", step.ID, err)
		}
		if cursor != "" {
			params[cursorParam] = cursor
		}

		var body any
		if strings.TrimSpace(step.BodyExpr) != "" {
			body, err = e.cel.Eval(step.BodyExpr, scope.evalContext(nil))
			if err != nil {
				return nil, traceInput, stepTraceDetails{}, fmt.Errorf("pipeline: paginate %q body_expr: %w", step.ID, err)
			}
		}

		respObj, meta, err := e.callWithRetry(ctx, conn, ep, params, body, scope.state.principal, scope.state.traceID, step.Retry)
		lastMeta = meta
		if err != nil {
			return nil, traceInput, stepTraceDetails{
				RequestURL:            lastMeta.RequestURL,
				SanitizedHeaders:      lastMeta.SanitizedHeaders,
				AuthorizationStripped: lastMeta.AuthorizationStripped,
			}, err
		}
		pagesFetched++

		pageItems := extractItemsByPath(respObj, itemsPath)
		allItems = append(allItems, pageItems...)

		nextCursor, err := e.extractNextCursor(step.CursorExpr, scope.evalContext(respObj), respObj)
		if err != nil {
			return nil, traceInput, stepTraceDetails{
				RequestURL:            lastMeta.RequestURL,
				SanitizedHeaders:      lastMeta.SanitizedHeaders,
				AuthorizationStripped: lastMeta.AuthorizationStripped,
			}, fmt.Errorf("pipeline: paginate %q cursor_expr: %w", step.ID, err)
		}
		if nextCursor == "" {
			cursor = ""
			truncated = false
			break
		}
		cursor = nextCursor
		if page == maxPages-1 {
			truncated = true
		}
	}

	result := map[string]any{
		"items":       allItems,
		"pages":       pagesFetched,
		"truncated":   truncated,
		"next_cursor": cursor,
	}
	return result, traceInput, stepTraceDetails{
		RequestURL:            lastMeta.RequestURL,
		SanitizedHeaders:      lastMeta.SanitizedHeaders,
		AuthorizationStripped: lastMeta.AuthorizationStripped,
	}, nil
}

func (e *Executor) execSwitch(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, any, error) {
	evalCtx := scope.evalContext(nil)
	for i, c := range step.Cases {
		matched, err := e.cel.EvalBool(c.When, evalCtx)
		if err != nil {
			return nil, map[string]any{"case_index": i, "when": c.When}, fmt.Errorf("pipeline: switch %q case[%d]: %w", step.ID, i, err)
		}
		if matched {
			var lastOut any
			for _, child := range c.Steps {
				out, err := e.execStep(ctx, scope, child, inLoop)
				if err != nil {
					return nil, map[string]any{"matched_case": i, "when": c.When}, err
				}
				lastOut = out
			}
			return lastOut, map[string]any{"matched_case": i, "when": c.When}, nil
		}
	}

	var lastOut any
	for _, child := range step.Default {
		out, err := e.execStep(ctx, scope, child, inLoop)
		if err != nil {
			return nil, map[string]any{"matched_case": "default"}, err
		}
		lastOut = out
	}
	return lastOut, map[string]any{"matched_case": "default"}, nil
}

func (e *Executor) execCall(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, any, stepTraceDetails, error) {
	// Dispatch cross-pack read-only ExportedNode calls recursively with joint Fail-Closed permissions.
	if packRef, exportID, isCross := pack.ParseCrossPackCall(step); isCross {
		return e.executeExportCall(ctx, scope, step, packRef, exportID)
	}

	conn, ep, ok := e.resolveEndpoint(ctx, scope.state.pack, step.ConnectorID, step.EndpointID, step.Call)
	if !ok {
		return nil, map[string]any{"call": step.Call, "connector_id": step.ConnectorID, "endpoint_id": step.EndpointID},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q connector=%q endpoint=%q call=%q", ErrEndpointNotAllowed, step.ID, step.ConnectorID, step.EndpointID, step.Call)
	}

	// Read-only cross-pack execution context strictly forbids any mutation endpoint.
	if scope.state.readOnly && ep.Kind == pack.EndpointKindMutation {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q endpoint %q", ErrCrossPackMutationForbidden, step.ID, ep.ID)
	}

	// Local-mode environment physical lock: reject prod mutations BEFORE any HTTP call.
	if e.cfg.LocalDevMode && conn.Env == pack.EnvProd && ep.Kind == pack.EndpointKindMutation {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID, "env": conn.Env},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, step.ID, conn.ID, ep.ID)
	}

	// Runtime enforcement: mutation endpoints are strictly forbidden in loops or with retry > 0.
	if ep.Kind == pack.EndpointKindMutation && (inLoop || step.Retry > 0) {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q endpoint %q", ErrMutationForbiddenInLoopOrRetry, step.ID, ep.ID)
	}

	evalCtx := scope.evalContext(nil)
	params, err := e.evalParams(step.Params, evalCtx)
	if err != nil {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("pipeline: call %q params: %w", step.ID, err)
	}

	var body any
	if strings.TrimSpace(step.BodyExpr) != "" {
		body, err = e.cel.Eval(step.BodyExpr, evalCtx)
		if err != nil {
			return nil, params, stepTraceDetails{}, fmt.Errorf("pipeline: call %q body_expr: %w", step.ID, err)
		}
	}

	traceInput := map[string]any{
		"connector_id": conn.ID,
		"endpoint_id":  ep.ID,
		"params":       params,
	}
	if body != nil {
		traceInput["body"] = body
	}

	callCtx := ctx
	var cancel context.CancelFunc
	if strings.TrimSpace(step.Timeout) == "" && strings.TrimSpace(ep.Timeout) != "" {
		if d, dErr := time.ParseDuration(ep.Timeout); dErr == nil && d > 0 {
			if d > pack.MaxPipelineTimeout {
				d = pack.MaxPipelineTimeout
			}
			callCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}

	retries := step.Retry
	if ep.Kind != pack.EndpointKindQuery {
		retries = 0
	} else if retries > pack.MaxReadOnlyRetries {
		retries = pack.MaxReadOnlyRetries
	}

	resp, meta, err := e.callWithRetry(callCtx, conn, ep, params, body, scope.state.principal, scope.state.traceID, retries)
	return resp, traceInput, stepTraceDetails{
		RequestURL:            meta.RequestURL,
		SanitizedHeaders:      meta.SanitizedHeaders,
		AuthorizationStripped: meta.AuthorizationStripped,
	}, err
}

func (e *Executor) callWithRetry(
	ctx context.Context,
	conn pack.SystemConnector,
	ep pack.EndpointSpec,
	params map[string]any,
	body any,
	principal *auth.Principal,
	traceID string,
	retries int,
) (any, httpCallMeta, error) {
	if ep.Kind != pack.EndpointKindQuery || retries < 0 {
		retries = 0
	}
	if retries > pack.MaxReadOnlyRetries {
		retries = pack.MaxReadOnlyRetries
	}

	var lastErr error
	var lastMeta httpCallMeta
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * 20 * time.Millisecond
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, lastMeta, ctx.Err()
			case <-timer.C:
			}
		}

		res, meta, err := e.doHTTPRequestWithMeta(ctx, conn, ep, params, body, principal, traceID)
		lastMeta = meta
		if err == nil {
			return res, meta, nil
		}
		lastErr = err
		if !isRetryableCallError(err) || ctx.Err() != nil {
			return nil, meta, err
		}
	}
	return nil, lastMeta, lastErr
}

func (e *Executor) doHTTPRequestWithMeta(
	ctx context.Context,
	conn pack.SystemConnector,
	ep pack.EndpointSpec,
	params map[string]any,
	body any,
	principal *auth.Principal,
	traceID string,
) (any, httpCallMeta, error) {
	var meta httpCallMeta
	if !strings.HasPrefix(ep.Path, "/") || strings.Contains(ep.Path, "://") {
		return nil, meta, fmt.Errorf("%w: unsafe endpoint path %q", ErrEndpointNotAllowed, ep.Path)
	}

	// Acquire per-connector resilience slot (rate-limit, circuit-breaker, bulkhead).
	release, err := e.resilience.Acquire(conn.ID, conn.Resilience)
	if err != nil {
		return nil, meta, err
	}

	start := e.cfg.Now()
	upstreamFailed := false
	defer func() {
		release(e.cfg.Now().Sub(start), upstreamFailed)
	}()

	reqURL, remainingParams, err := buildEndpointURL(conn.BaseURL, ep.Path, params)
	if err != nil {
		return nil, meta, err
	}

	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	hasBody := false
	if body != nil {
		b, mErr := json.Marshal(body)
		if mErr != nil {
			return nil, meta, fmt.Errorf("pipeline: marshal request body: %w", mErr)
		}
		bodyReader = bytes.NewReader(b)
		hasBody = true
	} else if len(remainingParams) > 0 && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		b, mErr := json.Marshal(remainingParams)
		if mErr != nil {
			return nil, meta, fmt.Errorf("pipeline: marshal params body: %w", mErr)
		}
		bodyReader = bytes.NewReader(b)
		hasBody = true
		remainingParams = nil
	}

	if len(remainingParams) > 0 {
		parsed, pErr := url.Parse(reqURL)
		if pErr != nil {
			return nil, meta, fmt.Errorf("pipeline: parse endpoint url: %w", pErr)
		}
		q := parsed.Query()
		keys := make([]string, 0, len(remainingParams))
		for k := range remainingParams {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if remainingParams[k] == nil {
				continue
			}
			q.Set(k, fmt.Sprint(remainingParams[k]))
		}
		parsed.RawQuery = q.Encode()
		reqURL = parsed.String()
	}

	meta.RequestURL = reqURL

	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, meta, fmt.Errorf("pipeline: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	for hk, hv := range ep.Headers {
		// Never allow static endpoint headers to override Authorization or spoof hub auth headers.
		if strings.EqualFold(hk, "Authorization") {
			continue
		}
		req.Header.Set(hk, hv)
	}

	// Apply downstream connector auth (strictly strips inbound token / No Token Passthrough).
	if e.downstreamAuth != nil {
		if err := e.downstreamAuth.Apply(ctx, req, conn, principal); err != nil {
			return nil, meta, fmt.Errorf("pipeline: downstream auth for %q: %w", conn.ID, err)
		}
	} else {
		req.Header.Del("Authorization")
	}
	meta.AuthorizationStripped = true

	// Inject W3C traceparent + X-Hub-Trace-Id on every outbound HTTP request (spec §6.8).
	spanID := randomHex(8)
	req.Header.Set(HeaderTraceparent, fmt.Sprintf("00-%s-%s-01", traceID, spanID))
	req.Header.Set(HeaderHubTraceID, traceID)
	meta.SanitizedHeaders = sanitizeRequestHeaders(req.Header)

	resp, err := e.httpClient.Do(req)
	if err != nil {
		upstreamFailed = true
		return nil, meta, fmt.Errorf("pipeline: %s: connector=%s endpoint=%s: %w", SemanticCodeRetryable, conn.ID, ep.ID, err)
	}
	defer resp.Body.Close()

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		upstreamFailed = true
		return nil, meta, fmt.Errorf("pipeline: %s: read response body: %w", SemanticCodeRetryable, err)
	}
	if len(rawBody) > maxResponseBodyBytes {
		upstreamFailed = true
		return nil, meta, fmt.Errorf("pipeline: %s: upstream response exceeds %d bytes", SemanticCodeUpstreamDown, maxResponseBodyBytes)
	}

	if resp.StatusCode >= 500 {
		upstreamFailed = true
		return nil, meta, &UpstreamHTTPError{
			ConnectorID:  conn.ID,
			EndpointID:   ep.ID,
			StatusCode:   resp.StatusCode,
			SemanticCode: SemanticCodeRetryable,
			Body:         truncateSnippet(string(rawBody), 512),
		}
	}
	if resp.StatusCode >= 400 {
		code := SemanticCodeNonRetryableBusiness
		if resp.StatusCode == http.StatusTooManyRequests {
			code = SemanticCodeRetryable
		}
		return nil, meta, &UpstreamHTTPError{
			ConnectorID:  conn.ID,
			EndpointID:   ep.ID,
			StatusCode:   resp.StatusCode,
			SemanticCode: code,
			Body:         truncateSnippet(string(rawBody), 512),
		}
	}

	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) == 0 {
		return map[string]any{}, meta, nil
	}
	var decoded any
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return map[string]any{"raw": string(rawBody)}, meta, nil
	}
	return decoded, meta, nil
}

func (e *Executor) evalParams(paramExprs map[string]string, evalCtx celengine.EvalContext) (map[string]any, error) {
	out := make(map[string]any, len(paramExprs))
	for k, expr := range paramExprs {
		val, err := e.cel.Eval(expr, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("param %q (%q): %w", k, expr, err)
		}
		out[k] = val
	}
	return out, nil
}

func (e *Executor) extractNextCursor(cursorExpr string, evalCtx celengine.EvalContext, respObj any) (string, error) {
	if strings.TrimSpace(cursorExpr) != "" {
		val, err := e.cel.Eval(cursorExpr, evalCtx)
		if err != nil {
			return "", err
		}
		if val == nil {
			return "", nil
		}
		s := strings.TrimSpace(fmt.Sprint(val))
		if s == "<nil>" {
			return "", nil
		}
		return s, nil
	}
	if m, ok := respObj.(map[string]any); ok {
		if nc, exists := m["next_cursor"]; exists && nc != nil {
			return strings.TrimSpace(fmt.Sprint(nc)), nil
		}
	}
	return "", nil
}

func extractItemsByPath(respObj any, path string) []any {
	if respObj == nil {
		return nil
	}
	curr := respObj
	if path != "" {
		for _, seg := range strings.Split(path, ".") {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			m, ok := curr.(map[string]any)
			if !ok {
				curr = nil
				break
			}
			curr = m[seg]
		}
	}
	if curr == nil {
		return nil
	}
	if slice, err := toAnySlice(curr); err == nil {
		return slice
	}
	return []any{curr}
}

func buildEndpointURL(baseURL, epPath string, params map[string]any) (string, map[string]any, error) {
	remaining := make(map[string]any, len(params))
	for k, v := range params {
		remaining[k] = v
	}

	resolvedPath := pathParamRe.ReplaceAllStringFunc(epPath, func(match string) string {
		key := match[1 : len(match)-1]
		if val, ok := remaining[key]; ok && val != nil {
			delete(remaining, key)
			return url.PathEscape(fmt.Sprint(val))
		}
		return match
	})

	full := strings.TrimRight(strings.TrimSpace(baseURL), "/") + resolvedPath
	return full, remaining, nil
}

func isHardSecurityError(err error) bool {
	return errors.Is(err, ErrEndpointNotAllowed) ||
		errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) ||
		errors.Is(err, ErrMutationForbiddenInLoopOrRetry) ||
		errors.Is(err, ErrMaxItemsExceeded) ||
		errors.Is(err, ErrCrossPackCycle) ||
		errors.Is(err, ErrCrossPackExportNotFound) ||
		errors.Is(err, ErrCrossPackMutationForbidden) ||
		errors.Is(err, ErrCrossPackPermissionDenied) ||
		errors.Is(err, auth.ErrPermissionDenied) ||
		errors.Is(err, auth.ErrPermissionProviderFailed)
}

func isRetryableCallError(err error) bool {
	if err == nil {
		return false
	}
	if isHardSecurityError(err) ||
		errors.Is(err, ErrUpstreamCircuitOpen) ||
		errors.Is(err, ErrBulkheadFull) ||
		errors.Is(err, ErrRateLimitExceeded) {
		return false
	}
	var httpErr *UpstreamHTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= 500 || httpErr.StatusCode == http.StatusTooManyRequests
	}
	return true
}

func toAnySlice(v any) ([]any, error) {
	if v == nil {
		return nil, nil
	}
	switch s := v.(type) {
	case []any:
		return s, nil
	case []string:
		out := make([]any, len(s))
		for i, elem := range s {
			out[i] = elem
		}
		return out, nil
	case []map[string]any:
		out := make([]any, len(s))
		for i, elem := range s {
			out[i] = elem
		}
		return out, nil
	case []int:
		out := make([]any, len(s))
		for i, elem := range s {
			out[i] = elem
		}
		return out, nil
	case []int64:
		out := make([]any, len(s))
		for i, elem := range s {
			out[i] = elem
		}
		return out, nil
	case []float64:
		out := make([]any, len(s))
		for i, elem := range s {
			out[i] = elem
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected list, got %T", v)
	}
}

func principalToMap(p *auth.Principal) map[string]any {
	if p == nil {
		return map[string]any{}
	}
	return map[string]any{
		"sub":        p.Sub,
		"client_id":  p.ClientID,
		"trust_tier": p.TrustTier,
		"site_id":    p.SiteID,
	}
}

func shallowCopyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func resolveOrGenerateTraceID(ctx context.Context) string {
	if tid := TraceIDFromContext(ctx); len(tid) == 32 && isHex(tid) {
		return tid
	}
	return randomHex(16)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return strings.Repeat("0", nBytes*2)
	}
	return hex.EncodeToString(b)
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func truncateSnippet(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
