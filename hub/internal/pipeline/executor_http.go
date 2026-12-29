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
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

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

func resiliencePartitionKey(conn pack.SystemConnector, principal *auth.Principal) string {
	if principal != nil && strings.TrimSpace(principal.TenantID) != "" {
		env := strings.ToLower(strings.TrimSpace(conn.Env))
		if env == "" {
			env = strings.ToLower(strings.TrimSpace(principal.Env))
		}
		if env != "" {
			return fmt.Sprintf("%s::%s::%s", strings.TrimSpace(principal.TenantID), env, conn.ID)
		}
	}
	return conn.ID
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
	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = http.MethodGet
	}

	pathParams := make(map[string]any)
	remaining := make(map[string]any, len(params))
	for k, v := range params {
		remaining[k] = v
	}
	for _, m := range pathParamRe.FindAllStringSubmatch(ep.Path, -1) {
		if len(m) == 2 {
			if val, exists := remaining[m[1]]; exists {
				pathParams[m[1]] = val
				delete(remaining, m[1])
			}
		}
	}

	reqSpec := encodedHTTPRequest{
		PathParams: pathParams,
		Body:       body,
		Encoding:   pack.WriteEncodingJSON,
	}
	if body == nil && len(remaining) > 0 && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) {
		reqSpec.Body = remaining
	} else {
		reqSpec.QueryParams = remaining
	}
	return e.doEncodedHTTPRequestWithMeta(ctx, conn, ep, reqSpec, principal, traceID)
}

func (e *Executor) doEncodedHTTPRequestWithMeta(
	ctx context.Context,
	conn pack.SystemConnector,
	ep pack.EndpointSpec,
	reqSpec encodedHTTPRequest,
	principal *auth.Principal,
	traceID string,
) (any, httpCallMeta, error) {
	var meta httpCallMeta
	if !strings.HasPrefix(ep.Path, "/") || strings.Contains(ep.Path, "://") {
		return nil, meta, fmt.Errorf("%w: unsafe endpoint path %q", ErrEndpointNotAllowed, ep.Path)
	}

	// Acquire per-(tenant, env, connector) resilience slot (rate-limit, circuit-breaker, bulkhead).
	release, err := e.resilience.Acquire(resiliencePartitionKey(conn, principal), conn.Resilience)
	if err != nil {
		return nil, meta, err
	}

	start := e.cfg.Now()
	upstreamFailed := false
	defer func() {
		release(e.cfg.Now().Sub(start), upstreamFailed)
	}()

	reqURL, _, err := buildEndpointURL(conn.BaseURL, ep.Path, reqSpec.PathParams)
	if err != nil {
		return nil, meta, err
	}

	if len(reqSpec.QueryParams) > 0 {
		parsed, pErr := url.Parse(reqURL)
		if pErr != nil {
			return nil, meta, fmt.Errorf("pipeline: parse endpoint url: %w", pErr)
		}
		rawQ := buildQueryString(reqSpec.QueryParams, reqSpec.QueryEncoding)
		if parsed.RawQuery != "" && rawQ != "" {
			parsed.RawQuery = parsed.RawQuery + "&" + rawQ
		} else if rawQ != "" {
			parsed.RawQuery = rawQ
		}
		reqURL = parsed.String()
	}

	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = http.MethodGet
	}

	bodyReader, contentType, err := serializeRequestBody(reqSpec.Body, reqSpec.Encoding)
	if err != nil {
		return nil, meta, err
	}

	meta.RequestURL = reqURL

	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, meta, fmt.Errorf("pipeline: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	applyExtraHeaders(req, ep.Headers)
	applyExtraHeaders(req, reqSpec.ExtraHeaders)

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
		if !errors.Is(err, security.ErrSSRFBlockedIP) && !errors.Is(err, security.ErrSSRFRedirectBlocked) {
			upstreamFailed = true
		}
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

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, meta, fmt.Errorf("%w: connector=%s endpoint=%s http=%d", ErrRedirectBlocked, conn.ID, ep.ID, resp.StatusCode)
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

	if bizErr := evaluateBusinessResponse(e.cel, conn, ep, decoded); bizErr != nil {
		return nil, meta, bizErr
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
		errors.Is(err, ErrQueryMutationForbidden) ||
		errors.Is(err, ErrRedirectBlocked) ||
		errors.Is(err, security.ErrSSRFBlockedIP) ||
		errors.Is(err, security.ErrSSRFRedirectBlocked) ||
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
	var bizErr *UpstreamBusinessError
	if errors.As(err, &bizErr) {
		return bizErr.Retryable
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
