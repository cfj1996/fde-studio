package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types/ref"
	"golang.org/x/sync/errgroup"
)

const defaultMaxCrossPackDepth = 4

// StepOverride configures local response/fault/delay simulation for a single step ID or "save_endpoint".
type StepOverride struct {
	ResponseJSON    json.RawMessage `json:"response_json,omitempty"`
	StatusCode      int             `json:"status_code,omitempty"`
	DelayMs         int             `json:"delay_ms,omitempty"`
	SimulateTimeout bool            `json:"simulate_timeout,omitempty"`
}

// LocalOverrides mirrors the `.fde-local.json` file schema (strictly gitignored & excluded from packaging).
type LocalOverrides struct {
	ConnectorURLs           map[string]string            `json:"connector_urls,omitempty"`
	ConnectorHeaders        map[string]map[string]string `json:"connector_headers,omitempty"`
	ProdDomainBlocklist     []string                     `json:"prod_domain_blocklist,omitempty"`
	PackMounts              map[string]string            `json:"pack_mounts,omitempty"`
	StepOverrides           map[string]StepOverride      `json:"step_overrides,omitempty"`
	SimulatedPermissions    []string                     `json:"simulated_permissions,omitempty"`
	SimulatedDataScopes     map[string]any               `json:"simulated_data_scopes,omitempty"`
	SimulateApproverConfirm bool                         `json:"simulate_approver_confirm,omitempty"`
}

// EnrichedStepTrace extends pipeline.StepTrace with X-Ray Step Inspector telemetry and nested cross-pack children.
type EnrichedStepTrace struct {
	StepID                string              `json:"step_id"`
	Op                    string              `json:"op"`
	Input                 any                 `json:"input,omitempty"`
	Output                any                 `json:"output,omitempty"`
	Error                 string              `json:"error,omitempty"`
	DurationMs            int64               `json:"duration_ms"`
	FallbackUsed          bool                `json:"fallback_used,omitempty"`
	NullFields            []string            `json:"null_fields,omitempty"`
	RequestURL            string              `json:"request_url,omitempty"`
	SanitizedHeaders      map[string]string   `json:"sanitized_headers,omitempty"`
	AuthorizationStripped bool                `json:"authorization_stripped,omitempty"`
	Children              []EnrichedStepTrace `json:"children,omitempty"`
}

// GuardrailEvalResult records the outcome of a deterministic CEL business hard guardrail.
type GuardrailEvalResult struct {
	RuleID       string `json:"rule_id"`
	Expr         string `json:"expr"`
	Passed       bool   `json:"passed"`
	Message      string `json:"message"`
	SourceDocRef string `json:"source_doc_ref,omitempty"`
	Error        string `json:"error,omitempty"`
}

// HandoffCandidate represents an authorized, parameter-mapped next capability suggested after execution.
type HandoffCandidate struct {
	ID               string         `json:"id,omitempty"`
	Target           string         `json:"target"`
	CapabilityID     string         `json:"capability_id,omitempty"`
	PackID           string         `json:"pack_id,omitempty"`
	Title            string         `json:"title,omitempty"`
	MappedParams     map[string]any `json:"mapped_params,omitempty"`
	IntentHints      []string       `json:"intent_hints,omitempty"`
	PreferenceWeight float64        `json:"preference_weight,omitempty"`
}

// ManualReviewLock is populated when a non-idempotent mutation times out (retry=0, locked for manual review).
type ManualReviewLock struct {
	Locked            bool   `json:"locked"`
	Status            string `json:"status"`
	BusinessObjectKey string `json:"business_object_key,omitempty"`
	RetryCount        int    `json:"retry_count"`
	Reason            string `json:"reason"`
}

// RunPipelineReport is the structured JSON output of `fde-cli run-pipeline`.
// Its top-level output/steps/traces/trace_id fields remain backward compatible with pipeline.ExecutionResult.
type RunPipelineReport struct {
	OK                bool                  `json:"ok"`
	ErrorCode         string                `json:"error_code,omitempty"`
	ErrorMessage      string                `json:"error_message,omitempty"`
	Output            map[string]any        `json:"output"`
	Steps             map[string]any        `json:"steps"`
	Traces            []EnrichedStepTrace   `json:"traces"`
	TraceID           string                `json:"trace_id,omitempty"`
	GuardrailResults  []GuardrailEvalResult `json:"guardrail_results"`
	HandoffCandidates []HandoffCandidate    `json:"handoff_candidates"`
	ManualReviewLock  *ManualReviewLock     `json:"manual_review_lock,omitempty"`
}

func loadLocalOverrides(path string) (*LocalOverrides, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ov LocalOverrides
	if err := json.Unmarshal(raw, &ov); err != nil {
		return nil, fmt.Errorf("parse local overrides %s: %w", path, err)
	}
	return &ov, nil
}

func isProdBlocklistedURL(rawURL string, blocklist []string) bool {
	if len(blocklist) == 0 || strings.TrimSpace(rawURL) == "" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	for _, entry := range blocklist {
		pat := strings.ToLower(strings.TrimSpace(entry))
		if pat == "" {
			continue
		}
		if strings.HasPrefix(pat, "*.") {
			suffix := strings.TrimPrefix(pat, "*.")
			if host == suffix || strings.HasSuffix(host, "."+suffix) {
				return true
			}
		} else if host == pat || strings.HasSuffix(host, "."+pat) {
			return true
		}
	}
	return false
}

type httpCallCapture struct {
	mu                    sync.Mutex
	RequestURL            string
	SanitizedHeaders      map[string]string
	AuthorizationStripped bool
}

type httpMetaKey struct{}

type stepHTTPMeta struct {
	connectorID string
	isMutation  bool
	capture     *httpCallCapture
}

func withStepHTTPMeta(ctx context.Context, meta stepHTTPMeta) context.Context {
	return context.WithValue(ctx, httpMetaKey{}, meta)
}

func stepHTTPMetaFromContext(ctx context.Context) (stepHTTPMeta, bool) {
	if ctx == nil {
		return stepHTTPMeta{}, false
	}
	m, ok := ctx.Value(httpMetaKey{}).(stepHTTPMeta)
	return m, ok
}

// overrideRoundTripper enforces prod_domain_blocklist on mutations, strips inbound Authorization
// (No Token Passthrough), injects dev test headers from LocalOverrides, and captures sanitized telemetry.
type overrideRoundTripper struct {
	base      http.RoundTripper
	overrides *LocalOverrides
}

func (rt *overrideRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	meta, hasMeta := stepHTTPMetaFromContext(req.Context())

	// Defense-in-depth physical lock: block any mutation whose target host matches prod_domain_blocklist.
	if rt.overrides != nil && isProdBlocklistedURL(req.URL.String(), rt.overrides.ProdDomainBlocklist) {
		isMut := meta.isMutation
		if !hasMeta {
			m := strings.ToUpper(req.Method)
			isMut = m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
		}
		if isMut {
			return nil, fmt.Errorf("%w: target url %q matches prod_domain_blocklist", pack.ErrProdWriteForbiddenInLocalMode, req.URL.String())
		}
	}

	outReq := req.Clone(req.Context())
	// Enforce No Token Passthrough: always strip Authorization header before outbound call.
	outReq.Header.Del("Authorization")

	if rt.overrides != nil && meta.connectorID != "" {
		if hdrs, ok := rt.overrides.ConnectorHeaders[meta.connectorID]; ok {
			keys := make([]string, 0, len(hdrs))
			for k := range hdrs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				// Preserve strict Authorization stripping even if present in connector_headers.
				if strings.EqualFold(strings.TrimSpace(k), "Authorization") {
					continue
				}
				outReq.Header.Set(k, hdrs[k])
			}
		}
	}

	if hasMeta && meta.capture != nil {
		meta.capture.mu.Lock()
		meta.capture.RequestURL = outReq.URL.String()
		meta.capture.SanitizedHeaders = sanitizeHeaders(outReq.Header)
		meta.capture.AuthorizationStripped = true
		meta.capture.mu.Unlock()
	}

	return base.RoundTrip(outReq)
}

func sanitizeHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vals := range h {
		lower := strings.ToLower(k)
		if lower == "authorization" ||
			lower == "cookie" ||
			lower == "set-cookie" ||
			strings.Contains(lower, "token") ||
			strings.Contains(lower, "secret") ||
			strings.Contains(lower, "key") ||
			strings.Contains(lower, "password") ||
			strings.Contains(lower, "auth") {
			out[k] = "***REDACTED***"
			continue
		}
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

func collectNullFields(val any) []string {
	var nulls []string
	var walk func(v any, prefix string)
	walk = func(v any, prefix string) {
		switch typed := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for k := range typed {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				if typed[k] == nil {
					nulls = append(nulls, p)
				} else {
					walk(typed[k], p)
				}
			}
		case []any:
			for i, elem := range typed {
				p := fmt.Sprintf("%s[%d]", prefix, i)
				if elem == nil {
					nulls = append(nulls, p)
				} else {
					walk(elem, p)
				}
			}
		}
	}
	walk(val, "")
	return nulls
}

func decodeStepOverrideResponse(raw json.RawMessage) (any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var out any
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, err
	}
	if s, ok := out.(string); ok {
		var nested any
		if err := json.Unmarshal([]byte(s), &nested); err == nil {
			return nested, nil
		}
	}
	return out, nil
}

// applyConnectorOverrides clones p and rewrites connector BaseURLs according to overrides.ConnectorURLs.
func applyConnectorOverrides(p *pack.Pack, overrides *LocalOverrides) *pack.Pack {
	if p == nil || overrides == nil || len(overrides.ConnectorURLs) == 0 {
		return p
	}
	cloned := *p
	cloned.Connectors = make(map[string]pack.SystemConnector, len(p.Connectors))
	for id, conn := range p.Connectors {
		if ovURL, ok := overrides.ConnectorURLs[id]; ok && strings.TrimSpace(ovURL) != "" {
			conn.BaseURL = strings.TrimSpace(ovURL)
		}
		cloned.Connectors[id] = conn
	}
	return &cloned
}

// localPipelineRunner executes pipelines locally with LocalOverrides, HTTP X-Ray capture,
// and recursive cross-pack sibling mount execution + Fail-Closed joint permissions.
type localPipelineRunner struct {
	cel               *celengine.Engine
	handoffEnv        *cel.Env
	exec              *pipeline.Executor
	overrides         *LocalOverrides
	depsLock          *pack.PackDepsLock
	callerPerms       map[string]bool
	enforcePerms      bool
	allowProdReadonly bool
	maxDepth          int
}

func newLocalPipelineRunner(
	celEng *celengine.Engine,
	overrides *LocalOverrides,
	depsLock *pack.PackDepsLock,
	cliPerms []string,
	hasPermsFlag bool,
	allowProdReadonly bool,
) (*localPipelineRunner, error) {
	dynMap := cel.MapType(cel.StringType, cel.DynType)
	handoffEnv, err := cel.NewEnv(
		cel.Variable("output", dynMap),
		cel.Variable("input", dynMap),
		cel.Variable("draft", dynMap),
		cel.Variable("base", dynMap),
		cel.Variable("steps", dynMap),
		cel.Variable("user", dynMap),
		cel.Variable("host", dynMap),
		cel.Variable("item", cel.DynType),
		cel.Variable("resp", cel.DynType),
	)
	if err != nil {
		return nil, err
	}

	httpClient := &http.Client{
		Timeout:   pack.MaxPipelineTimeout,
		Transport: &overrideRoundTripper{base: http.DefaultTransport, overrides: overrides},
	}
	exec := pipeline.NewExecutorWithConfig(
		celEng,
		httpClient,
		localDownstreamAuth{},
		pipeline.ExecutorConfig{LocalDevMode: true},
	)

	permSet := make(map[string]bool)
	enforce := hasPermsFlag
	if overrides != nil && len(overrides.SimulatedPermissions) > 0 {
		enforce = true
		for _, k := range overrides.SimulatedPermissions {
			if tk := strings.TrimSpace(k); tk != "" {
				permSet[tk] = true
			}
		}
	}
	for _, k := range cliPerms {
		if tk := strings.TrimSpace(k); tk != "" {
			permSet[tk] = true
		}
	}

	return &localPipelineRunner{
		cel:               celEng,
		handoffEnv:        handoffEnv,
		exec:              exec,
		overrides:         overrides,
		depsLock:          depsLock,
		callerPerms:       permSet,
		enforcePerms:      enforce,
		allowProdReadonly: allowProdReadonly,
		maxDepth:          defaultMaxCrossPackDepth,
	}, nil
}

func (r *localPipelineRunner) hasPermission(req pack.PermissionRequirement) (bool, string) {
	qKeys := req.QualifiedKeys()
	if len(qKeys) == 0 || !r.enforcePerms {
		return true, ""
	}
	matchAny := strings.EqualFold(strings.TrimSpace(req.Match), "ANY")

	matchesKey := func(qKey string) bool {
		if r.callerPerms[qKey] {
			return true
		}
		if idx := strings.Index(qKey, "::"); idx >= 0 {
			bare := qKey[idx+2:]
			if r.callerPerms[bare] {
				return true
			}
		}
		return false
	}

	var missing []string
	for _, qk := range qKeys {
		if matchesKey(qk) {
			if matchAny {
				return true, ""
			}
		} else {
			missing = append(missing, qk)
		}
	}
	if matchAny {
		return false, strings.Join(missing, " | ")
	}
	if len(missing) > 0 {
		return false, strings.Join(missing, ", ")
	}
	return true, ""
}

type localExecState struct {
	pack      *pack.Pack
	packDir   string
	principal *auth.Principal
	userMap   map[string]any
	visited   map[string]bool
	depth     int

	mu     sync.RWMutex
	steps  map[string]any
	traces []EnrichedStepTrace
}

func (s *localExecState) setStep(id string, val any) {
	if id == "" {
		return
	}
	s.mu.Lock()
	s.steps[id] = val
	s.mu.Unlock()
}

func (s *localExecState) snapshotSteps() map[string]any {
	s.mu.RLock()
	out := make(map[string]any, len(s.steps))
	for k, v := range s.steps {
		out[k] = v
	}
	s.mu.RUnlock()
	return out
}

func (s *localExecState) appendTrace(tr EnrichedStepTrace) {
	s.mu.Lock()
	s.traces = append(s.traces, tr)
	s.mu.Unlock()
}

func (s *localExecState) snapshotTraces() []EnrichedStepTrace {
	s.mu.RLock()
	out := make([]EnrichedStepTrace, len(s.traces))
	copy(out, s.traces)
	s.mu.RUnlock()
	return out
}

type localExecScope struct {
	state      *localExecState
	input      map[string]any
	localSteps map[string]any
	item       any
}

func (sc *localExecScope) setStep(id string, val any) {
	if id == "" {
		return
	}
	if sc.localSteps != nil {
		sc.localSteps[id] = val
		return
	}
	sc.state.setStep(id, val)
}

func (sc *localExecScope) evalContext(resp any) celengine.EvalContext {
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

func (r *localPipelineRunner) runSpec(
	ctx context.Context,
	p *pack.Pack,
	packDir string,
	spec pack.PipelineSpec,
	input map[string]any,
	principal *auth.Principal,
	visited map[string]bool,
	depth int,
) (map[string]any, map[string]any, []EnrichedStepTrace, error) {
	timeout := pack.MaxPipelineTimeout
	if strings.TrimSpace(spec.Timeout) != "" {
		if d, err := time.ParseDuration(spec.Timeout); err == nil && d > 0 {
			if d > pack.MaxPipelineTimeout {
				d = pack.MaxPipelineTimeout
			}
			timeout = d
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	userMap := map[string]any{}
	if principal != nil {
		userMap["sub"] = principal.Sub
		userMap["site_id"] = principal.SiteID
		userMap["trust_tier"] = principal.TrustTier
	}
	if r.overrides != nil && len(r.overrides.SimulatedDataScopes) > 0 {
		userMap["data_scopes"] = r.overrides.SimulatedDataScopes
	}

	if visited == nil {
		visited = make(map[string]bool)
	}
	state := &localExecState{
		pack:      p,
		packDir:   packDir,
		principal: principal,
		userMap:   userMap,
		visited:   visited,
		depth:     depth,
		steps:     make(map[string]any),
	}
	inCopy := make(map[string]any, len(input))
	for k, v := range input {
		inCopy[k] = v
	}
	scope := &localExecScope{state: state, input: inCopy}

	for _, step := range spec.Steps {
		if _, err := r.execStep(runCtx, scope, step, false); err != nil {
			return nil, state.snapshotSteps(), state.snapshotTraces(), err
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
			val, err := r.cel.Eval(expr, evalCtx)
			if err != nil {
				return nil, stepsSnap, state.snapshotTraces(), fmt.Errorf("pipeline: output[%q] cel eval: %w", k, err)
			}
			output[k] = val
		}
	}
	return output, stepsSnap, state.snapshotTraces(), nil
}

func (r *localPipelineRunner) execStep(ctx context.Context, scope *localExecScope, step pack.StepSpec, inLoop bool) (any, error) {
	start := time.Now()
	stepCtx := ctx
	var cancel context.CancelFunc
	if strings.TrimSpace(step.Timeout) != "" {
		if d, err := time.ParseDuration(step.Timeout); err == nil && d > 0 {
			if d > pack.MaxPipelineTimeout {
				d = pack.MaxPipelineTimeout
			}
			stepCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}

	var (
		traceInput any
		output     any
		children   []EnrichedStepTrace
		capture    *httpCallCapture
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
			output, err = r.execStep(stepCtx, scope, child, inLoop)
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
		output, err = r.execParallel(stepCtx, scope, step, inLoop)

	case pack.OpForEach:
		output, traceInput, err = r.execForEach(stepCtx, scope, step)

	case pack.OpPaginate:
		output, traceInput, capture, err = r.execPaginate(stepCtx, scope, step)

	case pack.OpSwitch:
		output, traceInput, err = r.execSwitch(stepCtx, scope, step, inLoop)

	case pack.OpCall:
		output, traceInput, children, capture, err = r.execCall(stepCtx, scope, step, inLoop)

	default:
		err = fmt.Errorf("pipeline: unsupported step op %q", step.Op)
	}

	durationMs := time.Since(start).Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}

	tr := EnrichedStepTrace{
		StepID:     step.ID,
		Op:         string(step.Op),
		Input:      traceInput,
		DurationMs: durationMs,
		Children:   children,
	}
	if capture != nil {
		capture.mu.Lock()
		tr.RequestURL = capture.RequestURL
		tr.SanitizedHeaders = capture.SanitizedHeaders
		tr.AuthorizationStripped = capture.AuthorizationStripped
		capture.mu.Unlock()
	}

	if err != nil {
		if strings.EqualFold(strings.TrimSpace(step.OnError), "fallback") && !isHardLocalSecurityError(err) {
			scope.setStep(step.ID, step.Fallback)
			tr.Output = step.Fallback
			tr.Error = err.Error()
			tr.FallbackUsed = true
			tr.NullFields = collectNullFields(step.Fallback)
			scope.state.appendTrace(tr)
			return step.Fallback, nil
		}
		tr.Error = err.Error()
		scope.state.appendTrace(tr)
		return nil, err
	}

	scope.setStep(step.ID, output)
	tr.Output = output
	tr.NullFields = collectNullFields(output)
	scope.state.appendTrace(tr)
	return output, nil
}

func (r *localPipelineRunner) execParallel(ctx context.Context, scope *localExecScope, step pack.StepSpec, inLoop bool) (any, error) {
	g, gCtx := errgroup.WithContext(ctx)
	var mu sync.Mutex
	results := make(map[string]any, len(step.Steps))
	for i, child := range step.Steps {
		idx := i
		ch := child
		g.Go(func() error {
			branchScope := scope
			if scope.localSteps != nil {
				copied := make(map[string]any, len(scope.localSteps))
				for k, v := range scope.localSteps {
					copied[k] = v
				}
				branchScope = &localExecScope{state: scope.state, input: scope.input, localSteps: copied, item: scope.item}
			}
			out, err := r.execStep(gCtx, branchScope, ch, inLoop)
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

func (r *localPipelineRunner) execForEach(ctx context.Context, scope *localExecScope, step pack.StepSpec) (any, any, error) {
	rawItems, err := r.cel.Eval(step.ItemsExpr, scope.evalContext(nil))
	if err != nil {
		return nil, nil, fmt.Errorf("pipeline: for_each %q items_expr: %w", step.ID, err)
	}
	items, ok := rawItems.([]any)
	if !ok {
		return nil, nil, fmt.Errorf("pipeline: for_each %q items_expr did not return list", step.ID)
	}
	maxItems := step.MaxItems
	if maxItems <= 0 || maxItems > pack.MaxForEachItems {
		maxItems = pack.MaxForEachItems
	}
	if len(items) > maxItems {
		return nil, map[string]any{"count": len(items), "max_items": maxItems},
			fmt.Errorf("%w: for_each %q got %d items (max %d)", pipeline.ErrMaxItemsExceeded, step.ID, len(items), maxItems)
	}
	concurrency := step.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > pack.MaxForEachConcurrency {
		concurrency = pack.MaxForEachConcurrency
	}
	traceInput := map[string]any{"count": len(items), "max_items": maxItems, "concurrency": concurrency}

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
			itemInput := make(map[string]any, len(scope.input)+1)
			for k, v := range scope.input {
				itemInput[k] = v
			}
			if step.ItemVar != "" {
				itemInput[step.ItemVar] = itemVal
			}
			itemSteps := make(map[string]any, len(baseSteps))
			for k, v := range baseSteps {
				itemSteps[k] = v
			}
			itemScope := &localExecScope{state: scope.state, input: itemInput, localSteps: itemSteps, item: itemVal}
			var lastOut any
			for _, ch := range step.Steps {
				out, err := r.execStep(gCtx, itemScope, ch, true)
				if err != nil {
					return err
				}
				lastOut = out
			}
			results[idx] = lastOut
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, traceInput, err
	}
	return results, traceInput, nil
}

func (r *localPipelineRunner) execPaginate(ctx context.Context, scope *localExecScope, step pack.StepSpec) (any, any, *httpCallCapture, error) {
	conn, ep, ok := scope.state.pack.ResolveEndpoint(step.ConnectorID, step.EndpointID, step.Call)
	if !ok {
		return nil, nil, nil, fmt.Errorf("%w: step %q", pipeline.ErrEndpointNotAllowed, step.ID)
	}
	if ep.Kind == pack.EndpointKindMutation {
		return nil, nil, nil, fmt.Errorf("%w: paginate step %q", pipeline.ErrMutationForbiddenInLoopOrRetry, step.ID)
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
	traceInput := map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID, "max_pages": maxPages}
	capture := &httpCallCapture{}

	allItems := make([]any, 0)
	cursor := ""
	pagesFetched := 0
	truncated := false
	for page := 0; page < maxPages; page++ {
		params, err := r.evalParams(step.Params, scope.evalContext(nil))
		if err != nil {
			return nil, traceInput, capture, err
		}
		if cursor != "" {
			params[cursorParam] = cursor
		}
		callCtx := withStepHTTPMeta(ctx, stepHTTPMeta{connectorID: conn.ID, isMutation: false, capture: capture})
		respObj, err := r.exec.CallEndpoint(callCtx, scope.state.pack, pack.EndpointRef{ConnectorID: conn.ID, EndpointID: ep.ID}, params, nil, scope.state.principal)
		if err != nil {
			return nil, traceInput, capture, err
		}
		pagesFetched++
		if m, ok := respObj.(map[string]any); ok {
			if rawItems, exists := m[itemsPath]; exists {
				if sl, ok := rawItems.([]any); ok {
					allItems = append(allItems, sl...)
				}
			}
			if step.CursorExpr != "" {
				ncVal, err := r.cel.Eval(step.CursorExpr, scope.evalContext(respObj))
				if err != nil {
					return nil, traceInput, capture, err
				}
				if ncVal == nil || strings.TrimSpace(fmt.Sprint(ncVal)) == "" {
					cursor = ""
					break
				}
				cursor = strings.TrimSpace(fmt.Sprint(ncVal))
			} else if nc, exists := m["next_cursor"]; exists && nc != nil && strings.TrimSpace(fmt.Sprint(nc)) != "" {
				cursor = strings.TrimSpace(fmt.Sprint(nc))
			} else {
				cursor = ""
				break
			}
		} else {
			break
		}
		if page == maxPages-1 && cursor != "" {
			truncated = true
		}
	}
	return map[string]any{"items": allItems, "pages": pagesFetched, "truncated": truncated, "next_cursor": cursor}, traceInput, capture, nil
}

func (r *localPipelineRunner) execSwitch(ctx context.Context, scope *localExecScope, step pack.StepSpec, inLoop bool) (any, any, error) {
	evalCtx := scope.evalContext(nil)
	for i, c := range step.Cases {
		matched, err := r.cel.EvalBool(c.When, evalCtx)
		if err != nil {
			return nil, map[string]any{"case_index": i, "when": c.When}, err
		}
		if matched {
			var lastOut any
			for _, child := range c.Steps {
				out, err := r.execStep(ctx, scope, child, inLoop)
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
		out, err := r.execStep(ctx, scope, child, inLoop)
		if err != nil {
			return nil, map[string]any{"matched_case": "default"}, err
		}
		lastOut = out
	}
	return lastOut, map[string]any{"matched_case": "default"}, nil
}

func (r *localPipelineRunner) execCall(ctx context.Context, scope *localExecScope, step pack.StepSpec, inLoop bool) (any, any, []EnrichedStepTrace, *httpCallCapture, error) {
	evalCtx := scope.evalContext(nil)
	params, err := r.evalParams(step.Params, evalCtx)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("pipeline: call %q params: %w", step.ID, err)
	}
	var body any
	if strings.TrimSpace(step.BodyExpr) != "" {
		body, err = r.cel.Eval(step.BodyExpr, evalCtx)
		if err != nil {
			return nil, params, nil, nil, fmt.Errorf("pipeline: call %q body_expr: %w", step.ID, err)
		}
	}

	// Check step_overrides for this step ID (if configured in .fde-local.json).
	if r.overrides != nil {
		if ov, ok := r.overrides.StepOverrides[step.ID]; ok {
			out, ovErr := r.applyStepOverride(ctx, step.ID, ov)
			return out, map[string]any{"override": true, "params": params}, nil, nil, ovErr
		}
	}

	// Cross-pack ExportedNode invocation
	if packRefName, exportID, isCrossPack := pack.ParseCrossPackCall(step); isCrossPack {
		return r.execCrossPackCall(ctx, scope, step, packRefName, exportID, params)
	}

	// Standard connector endpoint call
	conn, ep, ok := scope.state.pack.ResolveEndpoint(step.ConnectorID, step.EndpointID, step.Call)
	if !ok {
		return nil, map[string]any{"call": step.Call, "connector_id": step.ConnectorID, "endpoint_id": step.EndpointID},
			nil, nil, fmt.Errorf("%w: step %q", pipeline.ErrEndpointNotAllowed, step.ID)
	}
	if ep.Kind == pack.EndpointKindMutation && (conn.Env == pack.EnvProd || (r.overrides != nil && isProdBlocklistedURL(conn.BaseURL, r.overrides.ProdDomainBlocklist))) {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID, "env": conn.Env},
			nil, nil, fmt.Errorf("%w: step %q connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, step.ID, conn.ID, ep.ID)
	}
	if ep.Kind == pack.EndpointKindMutation && (inLoop || step.Retry > 0) {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
			nil, nil, fmt.Errorf("%w: step %q endpoint %q", pipeline.ErrMutationForbiddenInLoopOrRetry, step.ID, ep.ID)
	}

	traceInput := map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID, "params": params}
	if body != nil {
		traceInput["body"] = body
	}

	capture := &httpCallCapture{}
	callCtx := withStepHTTPMeta(ctx, stepHTTPMeta{
		connectorID: conn.ID,
		isMutation:  ep.Kind == pack.EndpointKindMutation,
		capture:     capture,
	})

	retries := step.Retry
	if ep.Kind != pack.EndpointKindQuery || retries < 0 {
		retries = 0
	}
	if retries > pack.MaxReadOnlyRetries {
		retries = pack.MaxReadOnlyRetries
	}

	var resp any
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		resp, lastErr = r.exec.CallEndpoint(callCtx, scope.state.pack, pack.EndpointRef{ConnectorID: conn.ID, EndpointID: ep.ID}, params, body, scope.state.principal)
		if lastErr == nil {
			break
		}
		if isHardLocalSecurityError(lastErr) || ctx.Err() != nil {
			break
		}
	}
	return resp, traceInput, nil, capture, lastErr
}

func (r *localPipelineRunner) execCrossPackCall(
	ctx context.Context,
	scope *localExecScope,
	step pack.StepSpec,
	packRefName, exportID string,
	params map[string]any,
) (any, any, []EnrichedStepTrace, *httpCallCapture, error) {
	traceInput := map[string]any{
		"pack_ref":  packRefName,
		"export_id": exportID,
		"params":    params,
	}

	ref, ok := scope.state.pack.ResolvePackRef(packRefName)
	if !ok {
		return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: undeclared pack_ref %q", pack.ErrCodeUndeclaredExport, packRefName)
	}
	targetPackID := ref.PackID

	if scope.state.depth >= r.maxDepth {
		return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: cross-pack max depth (%d) exceeded calling %s::%s", pack.ErrCodeCrossPackCycle, r.maxDepth, targetPackID, exportID)
	}
	visitKey := targetPackID + "::" + exportID
	if scope.state.visited[visitKey] {
		return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: runtime cross-pack cycle detected at %s", pack.ErrCodeCrossPackCycle, visitKey)
	}

	// Option 1: Mounted sibling pack directory in .fde-local.json (`pack_mounts`).
	if r.overrides != nil {
		mountPath, hasMount := r.overrides.PackMounts[targetPackID]
		if !hasMount {
			mountPath, hasMount = r.overrides.PackMounts[packRefName]
		}
		if hasMount && strings.TrimSpace(mountPath) != "" {
			siblingDir := mountPath
			if !filepath.IsAbs(siblingDir) {
				siblingDir = filepath.Join(scope.state.packDir, siblingDir)
			}
			siblingPack, err := pack.LoadPackFromDir(siblingDir)
			if err != nil {
				return nil, traceInput, nil, nil, fmt.Errorf("pipeline: load mounted sibling pack %q (%s): %w", targetPackID, siblingDir, err)
			}
			siblingPack = applyConnectorOverrides(siblingPack, r.overrides)

			exp, exists := siblingPack.Exports[exportID]
			if !exists {
				return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: export %q not found in mounted pack %q", pack.ErrCodeUndeclaredExport, exportID, targetPackID)
			}

			// Joint Fail-Closed permission check: caller MUST also satisfy the target ExportedNode's required_permissions.
			if allowed, missing := r.hasPermission(exp.RequiredPermissions); !allowed {
				return nil, traceInput, nil, nil, fmt.Errorf("pipeline: NON_RETRYABLE_BUSINESS: permission denied for cross-pack export %s::%s (missing: %s)", targetPackID, exportID, missing)
			}

			var targetSpec *pack.PipelineSpec
			if exp.Pipeline != nil {
				targetSpec = exp.Pipeline
			} else if exp.CapabilityID != "" {
				if capSpec, ok := siblingPack.Capabilities[exp.CapabilityID]; ok {
					if capSpec.SaveEndpoint != nil || len(capSpec.SaveEndpoints) > 0 {
						return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: export %s::%s wraps mutating capability", pack.ErrCodeExportMutationForbidden, targetPackID, exportID)
					}
					targetSpec = capSpec.QueryPipeline
				}
			}
			if targetSpec == nil {
				return nil, traceInput, nil, nil, fmt.Errorf("pipeline: export %s::%s has no executable pipeline", targetPackID, exportID)
			}

			// Verify target export is strictly read-only and obeys local prod env safety lock.
			if errs := pack.ValidatePackWithOptions(siblingPack, pack.ValidateOptions{DraftMode: true}); len(errs) > 0 {
				for _, ve := range errs {
					if ve.Code == pack.ErrCodeExportMutationForbidden {
						return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: %s", ve.Code, ve.Message)
					}
				}
			}
			if err := checkLocalModeEnvSafetyWithOverrides(siblingPack, pack.Capability{QueryPipeline: targetSpec}, false, r.allowProdReadonly, r.overrides); err != nil {
				return nil, traceInput, nil, nil, err
			}

			nextVisited := make(map[string]bool, len(scope.state.visited)+1)
			for k, v := range scope.state.visited {
				nextVisited[k] = v
			}
			nextVisited[visitKey] = true

			childOut, _, childTraces, err := r.runSpec(ctx, siblingPack, siblingDir, *targetSpec, params, scope.state.principal, nextVisited, scope.state.depth+1)
			return childOut, traceInput, childTraces, nil, err
		}
	}

	// Option 2: Fallback to pack-deps.lock.yaml sample_response.
	if r.depsLock != nil {
		if le, ok := r.depsLock.LookupExport(targetPackID, exportID); ok {
			if allowed, missing := r.hasPermission(le.RequiredPermissions); !allowed {
				return nil, traceInput, nil, nil, fmt.Errorf("pipeline: NON_RETRYABLE_BUSINESS: permission denied for locked export %s::%s (missing: %s)", targetPackID, exportID, missing)
			}
			sample := le.SampleResponse
			if sample == nil {
				sample = map[string]any{}
			}
			return sample, traceInput, nil, nil, nil
		}
	}

	return nil, traceInput, nil, nil, fmt.Errorf("pipeline: %s: cross-pack export %s::%s has neither pack_mounts entry nor pack-deps.lock.yaml sample", pack.ErrCodeUndeclaredExport, targetPackID, exportID)
}

func (r *localPipelineRunner) applyStepOverride(ctx context.Context, stepID string, ov StepOverride) (any, error) {
	if ov.DelayMs > 0 {
		timer := time.NewTimer(time.Duration(ov.DelayMs) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	if ov.SimulateTimeout {
		return nil, fmt.Errorf("step %q simulated timeout: %w", stepID, context.DeadlineExceeded)
	}
	if ov.StatusCode >= 400 {
		code := pipeline.SemanticCodeNonRetryableBusiness
		if ov.StatusCode >= 500 || ov.StatusCode == http.StatusTooManyRequests {
			code = pipeline.SemanticCodeRetryable
		}
		return nil, &pipeline.UpstreamHTTPError{
			ConnectorID:  "local-override",
			EndpointID:   stepID,
			StatusCode:   ov.StatusCode,
			SemanticCode: code,
			Body:         string(ov.ResponseJSON),
		}
	}
	return decodeStepOverrideResponse(ov.ResponseJSON)
}

func (r *localPipelineRunner) evalParams(paramExprs map[string]string, evalCtx celengine.EvalContext) (map[string]any, error) {
	out := make(map[string]any, len(paramExprs))
	for k, expr := range paramExprs {
		val, err := r.cel.Eval(expr, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("param %q (%q): %w", k, expr, err)
		}
		out[k] = val
	}
	return out, nil
}

func (r *localPipelineRunner) evaluateGuardrails(capSpec pack.Capability, input, output, steps map[string]any, principal *auth.Principal) []GuardrailEvalResult {
	results := make([]GuardrailEvalResult, 0, len(capSpec.Guardrails))
	if len(capSpec.Guardrails) == 0 {
		return results
	}
	draft := make(map[string]any, len(input)+len(output))
	for k, v := range output {
		draft[k] = v
	}
	for k, v := range input {
		draft[k] = v
	}
	if rawDraft, ok := input["draft"].(map[string]any); ok {
		for k, v := range rawDraft {
			draft[k] = v
		}
	}
	userMap := map[string]any{}
	if principal != nil {
		userMap["sub"] = principal.Sub
		userMap["site_id"] = principal.SiteID
	}
	evalCtx := celengine.EvalContext{
		Input: input,
		Draft: draft,
		Base:  output,
		Steps: steps,
		User:  userMap,
	}

	for _, g := range capSpec.Guardrails {
		passed, err := r.cel.EvalBool(g.Expr, evalCtx)
		gr := GuardrailEvalResult{
			RuleID:       g.ID,
			Expr:         g.Expr,
			Passed:       passed && err == nil,
			Message:      g.Message,
			SourceDocRef: g.SourceDocRef,
		}
		if err != nil {
			gr.Error = err.Error()
		}
		results = append(results, gr)
	}
	return results
}

func (r *localPipelineRunner) evaluateHandoffCandidates(p *pack.Pack, packDir string, capSpec pack.Capability, input, output, steps map[string]any, principal *auth.Principal) []HandoffCandidate {
	candidates := make([]HandoffCandidate, 0, len(capSpec.HandoffEdges))
	if len(capSpec.HandoffEdges) == 0 {
		return candidates
	}

	userMap := map[string]any{}
	if principal != nil {
		userMap["sub"] = principal.Sub
		userMap["site_id"] = principal.SiteID
	}
	draft := make(map[string]any, len(input)+len(output))
	for k, v := range output {
		draft[k] = v
	}
	for k, v := range input {
		draft[k] = v
	}
	activation := map[string]any{
		"output": nonNilMap(output),
		"input":  nonNilMap(input),
		"draft":  nonNilMap(draft),
		"base":   nonNilMap(output),
		"steps":  nonNilMap(steps),
		"user":   userMap,
		"host":   map[string]any{},
		"item":   nil,
		"resp":   nil,
	}

	for _, edge := range capSpec.HandoffEdges {
		if strings.TrimSpace(edge.WhenExpr) != "" {
			val, err := evalHandoffExpr(r.handoffEnv, edge.WhenExpr, activation)
			if err != nil {
				continue
			}
			matched, ok := val.(bool)
			if !ok || !matched {
				continue
			}
		}

		// Fail-Closed target permission filtering
		targetPackID, targetCapID, reqPerms := r.resolveHandoffTargetMeta(p, packDir, edge.Target)
		if allowed, _ := r.hasPermission(reqPerms); !allowed {
			continue
		}

		mapped := make(map[string]any, len(edge.ParamMapping))
		for k, expr := range edge.ParamMapping {
			val, err := evalHandoffExpr(r.handoffEnv, expr, activation)
			if err == nil {
				mapped[k] = val
			}
		}

		candidates = append(candidates, HandoffCandidate{
			ID:               edge.ID,
			Target:           edge.Target,
			CapabilityID:     targetCapID,
			PackID:           targetPackID,
			Title:            edge.Title,
			MappedParams:     mapped,
			IntentHints:      edge.IntentHints,
			PreferenceWeight: edge.PreferenceWeight,
		})
	}
	return candidates
}

func (r *localPipelineRunner) resolveHandoffTargetMeta(p *pack.Pack, packDir, target string) (packID, capID string, req pack.PermissionRequirement) {
	if strings.Contains(target, "::") {
		parts := strings.SplitN(target, "::", 2)
		refName := strings.TrimSpace(parts[0])
		exportID := strings.TrimSpace(parts[1])
		packID = refName
		if ref, ok := p.ResolvePackRef(refName); ok {
			packID = ref.PackID
		}
		capID = exportID
		if r.overrides != nil {
			if mountPath, ok := r.overrides.PackMounts[packID]; ok && mountPath != "" {
				sibDir := mountPath
				if !filepath.IsAbs(sibDir) {
					sibDir = filepath.Join(packDir, sibDir)
				}
				if sib, err := pack.LoadPackFromDir(sibDir); err == nil {
					if exp, exists := sib.Exports[exportID]; exists {
						return packID, exportID, exp.RequiredPermissions
					}
					if c, exists := sib.Capabilities[exportID]; exists {
						return packID, exportID, c.RequiredPermissions
					}
				}
			}
		}
		if r.depsLock != nil {
			if le, ok := r.depsLock.LookupExport(packID, exportID); ok {
				return packID, exportID, le.RequiredPermissions
			}
		}
		return packID, capID, pack.PermissionRequirement{}
	}

	if targetCap, ok := p.Capabilities[target]; ok {
		return p.Manifest.ID, target, targetCap.RequiredPermissions
	}
	// Also inspect mounted sibling packs for cross-pack capability IDs
	if r.overrides != nil {
		for pid, mountPath := range r.overrides.PackMounts {
			sibDir := mountPath
			if !filepath.IsAbs(sibDir) {
				sibDir = filepath.Join(packDir, sibDir)
			}
			if sib, err := pack.LoadPackFromDir(sibDir); err == nil {
				if targetCap, ok := sib.Capabilities[target]; ok {
					return pid, target, targetCap.RequiredPermissions
				}
			}
		}
	}
	return p.Manifest.ID, target, pack.PermissionRequirement{}
}

func evalHandoffExpr(env *cel.Env, expr string, activation map[string]any) (any, error) {
	ast, iss := env.Compile(strings.TrimSpace(expr))
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	prg, err := env.Program(ast, cel.CostLimit(celengine.DefaultCostLimit))
	if err != nil {
		return nil, err
	}
	out, _, err := prg.Eval(activation)
	if err != nil {
		return nil, err
	}
	return celValToGo(out), nil
}

func celValToGo(v ref.Val) any {
	if v == nil {
		return nil
	}
	native := v.Value()
	switch m := native.(type) {
	case map[ref.Val]ref.Val:
		res := make(map[string]any, len(m))
		for k, val := range m {
			res[fmt.Sprint(k.Value())] = celValToGo(val)
		}
		return res
	case []ref.Val:
		res := make([]any, len(m))
		for i, elem := range m {
			res[i] = celValToGo(elem)
		}
		return res
	default:
		return native
	}
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func isHardLocalSecurityError(err error) bool {
	return errors.Is(err, pipeline.ErrEndpointNotAllowed) ||
		errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) ||
		errors.Is(err, pipeline.ErrMutationForbiddenInLoopOrRetry) ||
		errors.Is(err, pipeline.ErrMaxItemsExceeded) ||
		strings.Contains(err.Error(), "NON_RETRYABLE_BUSINESS") ||
		strings.Contains(err.Error(), pack.ErrCodeCrossPackCycle) ||
		strings.Contains(err.Error(), pack.ErrCodeUndeclaredExport) ||
		strings.Contains(err.Error(), pack.ErrCodeExportMutationForbidden)
}
