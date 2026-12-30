package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func resolvePositiveInt(v, fallback int) int {
	if v > 0 {
		return v
	}
	return fallback
}

func resolvePositiveInt64(v, fallback int64) int64 {
	if v > 0 {
		return v
	}
	return fallback
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func sortedStringKeys[V any](m map[string]V) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func prepareRequestParams(req *bizpack.Request, params map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = v
	}
	if req == nil || req.Params == nil {
		return out, nil
	}
	for k, prop := range req.Params.Properties {
		if _, exists := out[k]; !exists {
			if prop.Default != nil {
				out[k] = deepCloneValue(prop.Default)
			} else {
				out[k] = nil
			}
		}
	}
	for _, reqKey := range req.Params.Required {
		val, exists := out[reqKey]
		if !exists || val == nil {
			return nil, fmt.Errorf("engine: request %q missing required param %q", req.ID, reqKey)
		}
	}
	return out, nil
}

func (r *RequestExecutor) evalStringMap(ctx context.Context, exprs map[string]string, evalVars map[string]any) (map[string]string, error) {
	if len(exprs) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(exprs))
	for _, k := range sortedStringKeys(exprs) {
		val, err := r.eval.Eval(ctx, exprs[k], evalVars)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", k, err)
		}
		if val == nil {
			out[k] = ""
			continue
		}
		out[k] = formatScalarString(val)
	}
	return out, nil
}

func (r *RequestExecutor) buildRequestBody(ctx context.Context, req *bizpack.Request, rawParams, evalVars map[string]any, idempotencyKey string, qVals url.Values) ([]byte, string, error) {
	pg, hasPG := r.paginations[req.Pagination]
	if hasPG && strings.EqualFold(pg.In, "query") {
		for k, v := range r.computePaginationFields(pg, rawParams) {
			qVals.Set(k, formatScalarString(v))
		}
	}
	pgInBody := hasPG && strings.EqualFold(pg.In, "body")
	if req.Body == nil && !pgInBody {
		return nil, "", nil
	}
	ct := strings.ToLower(strings.TrimSpace(req.ContentType))
	if ct == "" {
		ct = "json"
	}
	if req.Body != nil && strings.TrimSpace(req.Body.RawExpr) != "" {
		val, err := r.eval.Eval(ctx, req.Body.RawExpr, evalVars)
		if err != nil {
			return nil, "", fmt.Errorf("engine: eval body.raw_expr: %w", err)
		}
		if m, ok := val.(map[string]any); ok {
			m = deepCloneMap(m)
			r.injectBodyIdempotency(req, m, idempotencyKey)
			val = m
		}
		raw, err := json.Marshal(val)
		return raw, "application/json", err
	}
	bodyMap := make(map[string]any)
	if req.Body != nil {
		for _, k := range sortedStringKeys(req.Body.Fields) {
			val, err := r.eval.Eval(ctx, req.Body.Fields[k], evalVars)
			if err != nil {
				return nil, "", fmt.Errorf("engine: eval body field %q: %w", k, err)
			}
			if val == nil && req.Body.OmitIfNull {
				continue
			}
			if dec, ok := val.(bizpack.Decimal); ok {
				val = dec.String()
			}
			bodyMap[k] = val
		}
	}
	if pgInBody {
		for k, v := range r.computePaginationFields(pg, rawParams) {
			bodyMap[k] = v
		}
	}
	r.injectBodyIdempotency(req, bodyMap, idempotencyKey)
	if ct == "form" {
		form := url.Values{}
		for _, k := range sortedStringKeys(bodyMap) {
			if bodyMap[k] != nil {
				form.Set(k, formatScalarString(bodyMap[k]))
			}
		}
		return []byte(form.Encode()), "application/x-www-form-urlencoded", nil
	}
	raw, err := json.Marshal(bodyMap)
	return raw, "application/json", err
}

func (r *RequestExecutor) injectBodyIdempotency(req *bizpack.Request, bodyMap map[string]any, idempotencyKey string) {
	if req.Idempotency != nil && strings.EqualFold(strings.TrimSpace(req.Idempotency.Mode), "body_field") && idempotencyKey != "" && req.Idempotency.Key != "" {
		bodyMap[req.Idempotency.Key] = idempotencyKey
	}
}

func (r *RequestExecutor) computePaginationFields(pg bizpack.PaginationDef, rawParams map[string]any) map[string]any {
	out := make(map[string]any, 2)
	maxSize := r.queryPageMax
	if pg.MaxSize > 0 && pg.MaxSize < maxSize {
		maxSize = pg.MaxSize
	}
	if pg.SizeParam != "" {
		size := int64(min(DefaultPageSize, maxSize))
		if v, ok := lookupIntParam(rawParams, pg.SizeParam, "page_size", "size"); ok {
			if v < 1 {
				size = 1
			} else if v > int64(maxSize) {
				size = int64(maxSize)
			} else {
				size = v
			}
		}
		out[pg.SizeParam] = size
	}
	switch strings.ToLower(strings.TrimSpace(pg.Style)) {
	case "page":
		if pg.PageParam != "" {
			base := int64(1)
			if pg.Base != nil {
				base = int64(*pg.Base)
			}
			page := base
			if v, ok := lookupIntParam(rawParams, pg.PageParam, "page"); ok && v >= base {
				page = v
			}
			out[pg.PageParam] = page
		}
	case "offset":
		if pg.OffsetParam != "" {
			offset := int64(0)
			if v, ok := lookupIntParam(rawParams, pg.OffsetParam, "offset"); ok && v >= 0 {
				offset = v
			}
			out[pg.OffsetParam] = offset
		}
	case "cursor":
		if pg.CursorParam != "" {
			if v, ok := lookupStringParam(rawParams, pg.CursorParam, "cursor"); ok && v != "" {
				out[pg.CursorParam] = v
			}
		}
	}
	return out
}

func lookupContextParam(envCtx map[string]any, cp contextParamEntry) (any, bool) {
	if envCtx == nil {
		return nil, false
	}
	if v, ok := envCtx[cp.shortKey]; ok {
		return v, true
	}
	if v, ok := envCtx[cp.canonicalID]; ok {
		return v, true
	}
	return nil, false
}

func lookupIntParam(m map[string]any, keys ...string) (int64, bool) {
	if len(m) == 0 {
		return 0, false
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		if n, ok := asInt64(v); ok {
			return n, true
		}
	}
	return 0, false
}

func lookupStringParam(m map[string]any, keys ...string) (string, bool) {
	if len(m) == 0 {
		return "", false
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		return formatScalarString(v), true
	}
	return "", false
}

func asInt64(v any) (int64, bool) {
	switch tv := v.(type) {
	case int:
		return int64(tv), true
	case int64:
		return tv, true
	case int32:
		return int64(tv), true
	case uint:
		return int64(tv), true
	case uint64:
		return int64(tv), true
	case uint32:
		return int64(tv), true
	case float64:
		if float64(int64(tv)) == tv {
			return int64(tv), true
		}
		return 0, false
	case json.Number:
		if n, err := tv.Int64(); err == nil {
			return n, true
		}
		return 0, false
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(tv), 10, 64); err == nil {
			return n, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func formatScalarString(v any) string {
	switch tv := v.(type) {
	case string:
		return tv
	case bizpack.Decimal:
		return tv.String()
	case json.Number:
		return tv.String()
	default:
		return fmt.Sprint(v)
	}
}

func toStringSlice(v any) ([]string, error) {
	switch tv := v.(type) {
	case []string:
		cp := make([]string, len(tv))
		copy(cp, tv)
		return cp, nil
	case []any:
		out := make([]string, len(tv))
		for i, elem := range tv {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("element[%d] is %T, want string", i, elem)
			}
			out[i] = s
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected string list, got %T", v)
	}
}
