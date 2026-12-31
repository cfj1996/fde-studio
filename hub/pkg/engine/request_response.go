package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func (r *RequestExecutor) processResponse(ctx context.Context, req *bizpack.Request, status int, headers http.Header, rawBody []byte) (*RequestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	decodedBody, isJSON := decodeJSONBody(rawBody, headers.Get("Content-Type"))
	data, err := r.evaluateEnvelope(ctx, req, status, headers, decodedBody, isJSON)
	if err != nil {
		return nil, err
	}
	res := &RequestResult{}
	if req.Response != nil && req.Response.KeepRaw {
		if m, ok := data.(map[string]any); ok {
			res.Raw = deepCloneMap(m)
		}
	}
	if req.Pagination != "" {
		pg, ok := r.paginations[req.Pagination]
		if !ok {
			return nil, fmt.Errorf("engine: unknown pagination %q", req.Pagination)
		}
		origData := data
		if pg.TotalExpr != "" {
			tv, err := r.eval.Eval(ctx, pg.TotalExpr, map[string]any{"data": origData})
			if err != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err == nil {
				if total, ok := asInt64(tv); ok {
					res.Total = &total
				}
			}
		}
		if pg.ItemsExpr != "" {
			itemsVal, err := r.eval.Eval(ctx, pg.ItemsExpr, map[string]any{"data": origData})
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: fmt.Sprintf("pagination items_expr failed: %v", err)}
			}
			data = itemsVal
		}
	}
	decoded, targetObjID, err := r.decodeResponseData(req, status, data)
	if err != nil {
		return nil, err
	}
	res.Data = decoded
	var extraSchema *bizpack.SchemaDef
	if req.Response != nil {
		extraSchema = req.Response.DataSchema
	}
	policy := buildDLPPolicy(r.pack, targetObjID, extraSchema)
	res.LLMPreview = sanitizeForLLM(res.Data, policy, r.llmMaxRows, r.llmMaxBytes)
	return res, nil
}

func (r *RequestExecutor) evaluateEnvelope(ctx context.Context, req *bizpack.Request, status int, headers http.Header, decodedBody any, isJSON bool) (any, error) {
	envID := req.Envelope
	if envID == "" {
		envID = r.pack.Manifest.Defaults.Envelope
	}
	if envID == "" {
		if status >= 200 && status < 300 {
			return decodedBody, nil
		}
		return nil, defaultStatusError(status, fmt.Sprintf("HTTP %d", status))
	}
	envDef, ok := r.envelopes[envID]
	if !ok {
		return nil, fmt.Errorf("engine: unknown envelope %q", envID)
	}
	respMap := map[string]any{
		"status":       int64(status),
		"headers":      headersToAnyMap(headers),
		"content_type": headers.Get("Content-Type"),
		"is_json":      isJSON,
		"body":         decodedBody,
	}
	vars := map[string]any{"resp": respMap}
	okSuccess, successErr := r.eval.EvalBool(ctx, envDef.Success, vars)
	if successErr != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if successErr == nil && okSuccess {
		if strings.TrimSpace(envDef.Data) == "" {
			return decodedBody, nil
		}
		dataVal, err := r.eval.Eval(ctx, envDef.Data, vars)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: fmt.Sprintf("envelope data expr failed: %v", err)}
		}
		return dataVal, nil
	}
	msg := r.extractEnvelopeErrorMessage(ctx, envDef.Error, vars, status, successErr)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, rule := range envDef.Errors {
		matched, err := r.eval.EvalBool(ctx, rule.When, vars)
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && matched {
			return nil, &UpstreamError{
				Category:  ErrorCategory(rule.Category),
				Retryable: rule.Retryable,
				Status:    status,
				Message:   msg,
			}
		}
	}
	if successErr != nil || (status >= 200 && status < 300 && (!isJSON || msg == "" || msg == "null" || msg == fmt.Sprintf("HTTP %d", status))) {
		return nil, &UpstreamError{Category: ErrSchemaDrift, Retryable: false, Status: status, Message: msg}
	}
	return nil, defaultStatusError(status, msg)
}

func (r *RequestExecutor) extractEnvelopeErrorMessage(ctx context.Context, expr string, vars map[string]any, status int, fallbackErr error) string {
	if strings.TrimSpace(expr) != "" {
		if val, err := r.eval.Eval(ctx, expr, vars); err == nil && val != nil {
			if s := strings.TrimSpace(fmt.Sprint(val)); s != "" && s != "null" {
				return s
			}
		}
	}
	if fallbackErr != nil {
		return fallbackErr.Error()
	}
	return fmt.Sprintf("HTTP %d", status)
}

func (r *RequestExecutor) decodeResponseData(req *bizpack.Request, status int, data any) (any, string, error) {
	if req.Response == nil {
		return data, "", nil
	}
	var targetObjID string
	outData := data
	if req.Response.ItemMapping != "" {
		items, ok := data.([]any)
		if !ok {
			return nil, "", &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: fmt.Sprintf("expected list for item_mapping %q, got %T", req.Response.ItemMapping, data)}
		}
		out := make([]any, len(items))
		for i, elem := range items {
			m, ok := elem.(map[string]any)
			if !ok {
				return nil, "", &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: fmt.Sprintf("item_mapping %q[%d]: expected object, got %T", req.Response.ItemMapping, i, elem)}
			}
			dec, err := r.registry.DecodeObject(req.Response.ItemMapping, m)
			if err != nil {
				return nil, "", &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: err.Error()}
			}
			out[i] = dec
		}
		outData = out
		targetObjID = r.mappingObjects[req.Response.ItemMapping]
	} else if req.Response.Mapping != "" {
		m, ok := data.(map[string]any)
		if !ok {
			return nil, "", &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: fmt.Sprintf("expected object for mapping %q, got %T", req.Response.Mapping, data)}
		}
		dec, err := r.registry.DecodeObject(req.Response.Mapping, m)
		if err != nil {
			return nil, "", &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: err.Error()}
		}
		outData = dec
		targetObjID = r.mappingObjects[req.Response.Mapping]
	}
	if req.Response.DataSchema != nil {
		if err := validateDataSchema(req.Response.DataSchema, outData); err != nil {
			return nil, "", &UpstreamError{Category: ErrSchemaDrift, Status: status, Message: err.Error()}
		}
	}
	return outData, targetObjID, nil
}

func headersToAnyMap(h http.Header) map[string]any {
	out := make(map[string]any, len(h))
	for k, vals := range h {
		if len(vals) == 1 {
			out[k] = vals[0]
		} else {
			cp := make([]any, len(vals))
			for i, v := range vals {
				cp[i] = v
			}
			out[k] = cp
		}
	}
	return out
}

// decodeJSONPreservingNumbers parses raw JSON using json.Number and converts exact integer
// literals to int64/uint64 (or preserves json.Number on overflow) without float64 degradation.
func decodeJSONPreservingNumbers(raw []byte) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, io.EOF
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("engine: unexpected trailing data after JSON value")
	}
	return normalizeJSONValue(val), nil
}

func decodeJSONBody(raw []byte, contentType string) (any, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false
	}
	val, err := decodeJSONPreservingNumbers(raw)
	if err != nil {
		return string(raw), false
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if ct != "" && !strings.Contains(ct, "json") {
		switch val.(type) {
		case map[string]any, []any:
			return val, true
		default:
			return string(raw), false
		}
	}
	return val, true
}

func normalizeJSONValue(v any) any {
	switch tv := v.(type) {
	case json.Number:
		raw := string(tv)
		if !strings.ContainsAny(raw, ".eE") {
			if i, err := tv.Int64(); err == nil {
				return i
			}
			if u, err := strconv.ParseUint(raw, 10, 64); err == nil {
				return u
			}
			return tv
		}
		if f, err := tv.Float64(); err == nil {
			return f
		}
		return tv
	case map[string]any:
		for k, elem := range tv {
			tv[k] = normalizeJSONValue(elem)
		}
		return tv
	case []any:
		for i, elem := range tv {
			tv[i] = normalizeJSONValue(elem)
		}
		return tv
	default:
		return v
	}
}

func defaultStatusError(status int, msg string) *UpstreamError {
	switch {
	case status == http.StatusUnauthorized:
		return &UpstreamError{Category: ErrAuthExpired, Retryable: false, Status: status, Message: msg}
	case status == http.StatusForbidden:
		return &UpstreamError{Category: ErrPermissionDenied, Retryable: false, Status: status, Message: msg}
	case status == http.StatusNotFound:
		return &UpstreamError{Category: ErrSchemaDrift, Retryable: false, Status: status, Message: msg}
	case status == http.StatusConflict:
		return &UpstreamError{Category: ErrConflict, Retryable: false, Status: status, Message: msg}
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		return &UpstreamError{Category: ErrValidationFailed, Retryable: false, Status: status, Message: msg}
	case status == http.StatusTooManyRequests:
		return &UpstreamError{Category: ErrRateLimited, Retryable: true, Status: status, Message: msg}
	case status >= 500:
		return &UpstreamError{Category: ErrUpstream, Retryable: true, Status: status, Message: msg}
	default:
		return &UpstreamError{Category: ErrUpstream, Retryable: false, Status: status, Message: msg}
	}
}

func validateDataSchema(schema *bizpack.SchemaDef, data any) error {
	if schema == nil {
		return nil
	}
	switch schema.Type {
	case "object":
		m, ok := data.(map[string]any)
		if !ok {
			return fmt.Errorf("expected object response, got %T", data)
		}
		for _, reqKey := range schema.Required {
			val, exists := m[reqKey]
			if !exists || val == nil {
				return fmt.Errorf("missing required response field %q", reqKey)
			}
		}
	case "array":
		arr, ok := data.([]any)
		if !ok {
			return fmt.Errorf("expected array response, got %T", data)
		}
		if schema.Items != nil {
			for i, elem := range arr {
				if err := validateDataSchema(schema.Items, elem); err != nil {
					return fmt.Errorf("item[%d]: %w", i, err)
				}
			}
		}
	}
	return nil
}
