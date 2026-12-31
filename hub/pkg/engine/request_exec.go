package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// ErrorCategory classifies upstream business or transport contract errors.
type ErrorCategory string

const (
	ErrAuthExpired      ErrorCategory = "auth_expired"
	ErrPermissionDenied ErrorCategory = "permission_denied"
	ErrConflict         ErrorCategory = "conflict"
	ErrValidationFailed ErrorCategory = "validation_failed"
	ErrRateLimited      ErrorCategory = "rate_limited"
	ErrUpstream         ErrorCategory = "retryable_upstream"
	ErrSchemaDrift      ErrorCategory = "schema_drift"
)

// UpstreamError represents a classified error returned by an upstream BizPack HTTP call.
type UpstreamError struct {
	Category  ErrorCategory
	Retryable bool
	Status    int
	Message   string
}

func (e *UpstreamError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("upstream error [%s] (status=%d, retryable=%t): %s", e.Category, e.Status, e.Retryable, e.Message)
}

// RequestResult holds the decoded domain payload, optional raw wire JSON, pagination total,
// and DLP-sanitized LLM preview for an executed BizPack request.
type RequestResult struct {
	Data       any
	Raw        map[string]any
	Total      *int64
	LLMPreview any
}

type contextParamEntry struct {
	shortKey    string
	canonicalID string
	def         bizpack.ContextParamDef
}

// RequestExecutor executes BizPack Layer-2 requests through the outbound HTTP sandbox,
// bidirectional Codec/Mapping registry, envelope classifier, and recursive DLP sanitizer.
type RequestExecutor struct {
	pack            *bizpack.Pack
	cfg             RuntimeConfig
	baseURL         *url.URL
	httpClient      *http.Client
	eval            *CELEvaluator
	registry        *bizpack.Registry
	requests        map[string]*bizpack.Request
	envelopes       map[string]bizpack.EnvelopeDef
	headersProfiles map[string]map[string]string
	paginations     map[string]bizpack.PaginationDef
	contextParams   []contextParamEntry
	mappingObjects  map[string]string
	maxRespBytes    int64
	queryPageMax    int
	llmMaxBytes     int
	llmMaxRows      int
}

// NewRequestExecutor constructs a sandboxed RequestExecutor bound to pack p and RuntimeConfig cfg.
func NewRequestExecutor(p *bizpack.Pack, cfg RuntimeConfig, eval *CELEvaluator) (*RequestExecutor, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	cfg = cfg.withDefaults()
	baseURL, err := parseBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if eval == nil {
		eval, err = NewCELEvaluator(p, cfg.CELTimeout, cfg.CELCostLimit)
		if err != nil {
			return nil, err
		}
	}
	reg, err := bizpack.NewRegistry(p)
	if err != nil {
		return nil, fmt.Errorf("engine: init bizpack registry: %w", err)
	}
	r := &RequestExecutor{
		pack:            p,
		cfg:             cfg,
		baseURL:         baseURL,
		httpClient:      newSandboxedHTTPClient(cfg),
		eval:            eval,
		registry:        reg,
		requests:        make(map[string]*bizpack.Request, len(p.Requests)),
		envelopes:       make(map[string]bizpack.EnvelopeDef),
		headersProfiles: make(map[string]map[string]string),
		paginations:     make(map[string]bizpack.PaginationDef),
		mappingObjects:  make(map[string]string, len(p.Mappings)),
		maxRespBytes:    resolvePositiveInt64(int64(p.Manifest.Limits.MaxResponseBytes), DefaultMaxResponseBytes),
		queryPageMax:    resolvePositiveInt(p.Manifest.Limits.QueryPageMax, DefaultQueryPageMax),
		llmMaxBytes:     resolvePositiveInt(p.Manifest.Limits.LLMMaxBytes, DefaultLLMMaxBytes),
		llmMaxRows:      resolvePositiveInt(p.Manifest.Limits.LLMMaxRows, DefaultLLMMaxRows),
	}
	r.indexPack(p)
	return r, nil
}

func (r *RequestExecutor) indexPack(p *bizpack.Pack) {
	for i := range p.Requests {
		cp := p.Requests[i]
		r.requests[cp.ID] = &cp
	}
	for _, m := range p.Mappings {
		r.mappingObjects[m.ID] = m.Object
	}
	for _, s := range p.Shared {
		for k, v := range s.Envelopes {
			r.envelopes[bizpack.SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.HeadersProfiles {
			r.headersProfiles[bizpack.SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.Paginations {
			r.paginations[bizpack.SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.ContextParams {
			r.contextParams = append(r.contextParams, contextParamEntry{
				shortKey:    k,
				canonicalID: bizpack.SharedCanonicalID(s.ID, k),
				def:         v,
			})
		}
	}
	sort.Slice(r.contextParams, func(i, j int) bool {
		return r.contextParams[i].canonicalID < r.contextParams[j].canonicalID
	})
}

// Execute invokes the declared request reqID through kill-switch checks, outbound sandboxing,
// envelope classification, mapping decode, and recursive DLP preview generation.
func (r *RequestExecutor) Execute(ctx context.Context, p Principal, reqID string, params map[string]any, envCtx map[string]any, idempotencyKey string) (*RequestResult, error) {
	if r == nil {
		return nil, errors.New("engine: request executor is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req, ok := r.requests[reqID]
	if !ok {
		return nil, fmt.Errorf("engine: unknown request %q", reqID)
	}
	if err := r.checkKillSwitch(ctx, p, req); err != nil {
		return nil, err
	}
	evalParams, err := prepareRequestParams(req, params)
	if err != nil {
		return nil, err
	}
	normEnv := nonNilMap(envCtx)
	evalVars := map[string]any{
		"params": evalParams,
		"env":    normEnv,
		"ctx":    normEnv,
	}
	httpReq, secrets, err := r.buildHTTPRequest(ctx, p, req, params, evalVars, envCtx, idempotencyKey)
	if err != nil {
		return nil, redactSecretsInError(err, secrets...)
	}
	resp, err := r.httpClient.Do(httpReq)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, redactSecretsInError(fmt.Errorf("engine: execute request %q: %w", reqID, err), secrets...)
	}
	rawBody, err := readBoundedBody(resp.Body, r.maxRespBytes)
	if err != nil {
		return nil, fmt.Errorf("engine: request %q: %w", reqID, err)
	}
	return r.processResponse(ctx, req, resp.StatusCode, resp.Header, rawBody)
}

// FetchPermissionKeys invokes Manifest.Auth.PermissionKeysRequest using the principal's upstream
// access token and extracts upstreamUserID and permission keys via configured CEL expressions.
func (r *RequestExecutor) FetchPermissionKeys(ctx context.Context, p Principal) (string, []string, error) {
	if r == nil || r.pack == nil {
		return "", nil, errors.New("engine: request executor is nil")
	}
	authCfg := r.pack.Manifest.Auth
	if strings.TrimSpace(authCfg.PermissionKeysRequest) == "" {
		return "", nil, errors.New("engine: manifest.auth.permission_keys_request is not configured")
	}
	req, ok := r.requests[authCfg.PermissionKeysRequest]
	if !ok {
		return "", nil, fmt.Errorf("engine: unknown permission_keys_request %q", authCfg.PermissionKeysRequest)
	}
	if req.Effect != "read" {
		return "", nil, fmt.Errorf("engine: permission_keys_request %q must have effect: read", req.ID)
	}
	res, err := r.Execute(ctx, p, req.ID, nil, nil, "")
	if err != nil {
		return "", nil, err
	}
	vars := map[string]any{"data": res.Data}
	userExpr := authCfg.UserIDExpr
	if strings.TrimSpace(userExpr) == "" {
		userExpr = "data.user_id"
	}
	keysExpr := authCfg.KeysExpr
	if strings.TrimSpace(keysExpr) == "" {
		keysExpr = "data.permission_keys"
	}
	uidVal, err := r.eval.Eval(ctx, userExpr, vars)
	if err != nil {
		return "", nil, fmt.Errorf("engine: evaluate user_id_expr: %w", err)
	}
	uid, ok := uidVal.(string)
	if !ok || strings.TrimSpace(uid) == "" {
		return "", nil, fmt.Errorf("engine: user_id_expr returned invalid user id %T", uidVal)
	}
	keysVal, err := r.eval.Eval(ctx, keysExpr, vars)
	if err != nil {
		return "", nil, fmt.Errorf("engine: evaluate keys_expr: %w", err)
	}
	keys, err := toStringSlice(keysVal)
	if err != nil {
		return "", nil, fmt.Errorf("engine: keys_expr: %w", err)
	}
	return uid, keys, nil
}

func (r *RequestExecutor) checkKillSwitch(ctx context.Context, p Principal, req *bizpack.Request) error {
	if r.cfg.KillSwitch == nil {
		return nil
	}
	mode := r.cfg.KillSwitch.Check(ctx, p.TenantID, r.pack.Manifest.ID, req.ID)
	switch mode {
	case KillSwitchNone:
		return nil
	case KillSwitchReadOnly:
		if req.Effect != "read" {
			return fmt.Errorf("engine: request %q (effect=%s) blocked by readonly kill-switch", req.ID, req.Effect)
		}
		return nil
	default:
		return fmt.Errorf("engine: request %q blocked by kill-switch mode %q", req.ID, mode)
	}
}

func (r *RequestExecutor) buildHTTPRequest(ctx context.Context, p Principal, req *bizpack.Request, rawParams, evalVars, envCtx map[string]any, idempotencyKey string) (*http.Request, []string, error) {
	conn, effectiveBaseURL, err := r.resolveRequestConnector(req)
	if err != nil {
		return nil, nil, err
	}
	pathVals, err := r.evalStringMap(ctx, req.PathParams, evalVars)
	if err != nil {
		return nil, nil, fmt.Errorf("engine: eval path_params for %q: %w", req.ID, err)
	}
	targetURL, err := buildRequestURL(effectiveBaseURL, req.Path, pathVals)
	if err != nil {
		return nil, nil, err
	}
	hdr := make(http.Header)
	qVals := url.Values{}
	authBinding := r.resolveEffectiveAuthBinding(req, conn)
	rawSecret, formattedSecret, err := r.resolveAuthCredential(ctx, p, req, authBinding)
	if err != nil {
		return nil, nil, err
	}
	secrets := []string{rawSecret, formattedSecret}
	if err := r.applyHeadersAndContextInternal(ctx, req, conn, evalVars, envCtx, idempotencyKey, hdr, qVals); err != nil {
		return nil, secrets, err
	}
	if err := r.applyQueryExprs(ctx, req, evalVars, qVals); err != nil {
		return nil, secrets, err
	}
	if err := injectAuthIntoHeaderOrQuery(authBinding, formattedSecret, hdr, qVals); err != nil {
		return nil, secrets, err
	}
	bodyBytes, contentType, err := r.buildRequestBody(ctx, req, rawParams, evalVars, idempotencyKey, qVals)
	if err != nil {
		return nil, secrets, err
	}
	bodyBytes, contentType, err = injectAuthIntoBody(authBinding, formattedSecret, bodyBytes, contentType)
	if err != nil {
		return nil, secrets, err
	}
	targetURL.RawQuery = qVals.Encode()

	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	httpReq, err := http.NewRequestWithContext(ctx, strings.ToUpper(strings.TrimSpace(req.Method)), targetURL.String(), bodyReader)
	if err != nil {
		return nil, secrets, fmt.Errorf("engine: construct http request %q: %w", req.ID, err)
	}
	httpReq.Header = hdr
	if contentType != "" {
		httpReq.Header.Set("Content-Type", contentType)
	}
	return httpReq, secrets, nil
}

func (r *RequestExecutor) applyHeadersAndContext(ctx context.Context, p Principal, req *bizpack.Request, evalVars, envCtx map[string]any, idempotencyKey string, hdr http.Header, qVals url.Values) error {
	conn, _, err := r.resolveRequestConnector(req)
	if err != nil {
		return err
	}
	if err := r.applyHeadersAndContextInternal(ctx, req, conn, evalVars, envCtx, idempotencyKey, hdr, qVals); err != nil {
		return err
	}
	binding := r.resolveEffectiveAuthBinding(req, conn)
	_, formatted, err := r.resolveAuthCredential(ctx, p, req, binding)
	if err != nil {
		return err
	}
	return injectAuthIntoHeaderOrQuery(binding, formatted, hdr, qVals)
}

func (r *RequestExecutor) applyHeadersAndContextInternal(ctx context.Context, req *bizpack.Request, conn *bizpack.ConnectorDef, evalVars, envCtx map[string]any, idempotencyKey string, hdr http.Header, qVals url.Values) error {
	profileID := req.HeadersProfile
	if profileID == "" && conn != nil && conn.HeadersProfile != "" {
		profileID = conn.HeadersProfile
	}
	if profileID == "" {
		profileID = r.pack.Manifest.Defaults.HeadersProfile
	}
	if profileID != "" {
		profile, ok := r.headersProfiles[profileID]
		if !ok {
			return fmt.Errorf("engine: unknown headers_profile %q", profileID)
		}
		if err := r.evalHeadersInto(ctx, profile, evalVars, hdr); err != nil {
			return err
		}
	}
	if conn != nil && len(conn.Headers) > 0 {
		if err := r.evalHeadersInto(ctx, conn.Headers, evalVars, hdr); err != nil {
			return err
		}
	}
	for _, cp := range r.contextParams {
		val, found := lookupContextParam(envCtx, cp)
		if !found || val == nil || fmt.Sprint(val) == "" {
			if cp.def.Required {
				return fmt.Errorf("engine: missing required context_param %q", cp.shortKey)
			}
			continue
		}
		strVal := fmt.Sprint(val)
		if cp.def.Header != "" {
			if err := setDeclaredHeader(hdr, cp.def.Header, strVal); err != nil {
				return err
			}
		}
		if cp.def.Query != "" {
			qVals.Set(cp.def.Query, strVal)
		}
	}
	if err := r.evalHeadersInto(ctx, req.Headers, evalVars, hdr); err != nil {
		return err
	}
	if req.Idempotency != nil && strings.EqualFold(strings.TrimSpace(req.Idempotency.Mode), "header") && idempotencyKey != "" && req.Idempotency.Key != "" {
		if err := setDeclaredHeader(hdr, req.Idempotency.Key, idempotencyKey); err != nil {
			return err
		}
	}
	return nil
}

func (r *RequestExecutor) evalHeadersInto(ctx context.Context, exprs map[string]string, evalVars map[string]any, hdr http.Header) error {
	for _, k := range sortedStringKeys(exprs) {
		if isForbiddenHeader(k) {
			return fmt.Errorf("engine: business declaration must not override forbidden header %q", k)
		}
		val, err := r.eval.Eval(ctx, exprs[k], evalVars)
		if err != nil {
			return fmt.Errorf("engine: eval header %q: %w", k, err)
		}
		if val == nil {
			continue
		}
		if err := setDeclaredHeader(hdr, k, fmt.Sprint(val)); err != nil {
			return err
		}
	}
	return nil
}

func setDeclaredHeader(hdr http.Header, name, val string) error {
	if isForbiddenHeader(name) {
		return fmt.Errorf("engine: business declaration must not override forbidden header %q", name)
	}
	if err := validateHeaderKV(name, val); err != nil {
		return err
	}
	hdr.Set(name, val)
	return nil
}

func (r *RequestExecutor) applyQueryExprs(ctx context.Context, req *bizpack.Request, evalVars map[string]any, qVals url.Values) error {
	for _, k := range sortedStringKeys(req.Query) {
		val, err := r.eval.Eval(ctx, req.Query[k], evalVars)
		if err != nil {
			return fmt.Errorf("engine: eval query %q: %w", k, err)
		}
		if val == nil {
			continue
		}
		qVals.Set(k, formatScalarString(val))
	}
	return nil
}
