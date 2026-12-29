package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// encodedHTTPRequest describes an explicitly separated path/query/body/headers HTTP call.
type encodedHTTPRequest struct {
	PathParams    map[string]any
	QueryParams   map[string]any
	QueryEncoding string // "" | "form" | "uri_component"
	Body          any
	Encoding      pack.WriteEncoding
	ExtraHeaders  map[string]string
}

// CallWriteEndpoint executes a mutation endpoint using WriteCallSpec (explicit path_params,
// query_params with uri_component encoding, body_expr, headers_expr, and encoding json|form|multipart|query).
// It NEVER blindly dumps the write payload into both query AND body, and NEVER forces JSON body on pure-query POST.
func (e *Executor) CallWriteEndpoint(
	ctx context.Context,
	p *pack.Pack,
	ref pack.EndpointRef,
	payload map[string]any,
	principal *auth.Principal,
) (any, error) {
	conn, ep, ok := e.resolveEndpoint(ctx, p, ref.ConnectorID, ref.EndpointID, ref.Call)
	if !ok {
		return nil, fmt.Errorf("%w: connector=%q endpoint=%q call=%q", ErrEndpointNotAllowed, ref.ConnectorID, ref.EndpointID, ref.Call)
	}
	if e.cfg.LocalDevMode && conn.Env == pack.EnvProd && ep.Kind == pack.EndpointKindMutation {
		return nil, fmt.Errorf("%w: connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID)
	}

	effectivePayload := shallowCopyMap(payload)
	evalCtx := celengine.EvalContext{
		Input: effectivePayload,
		User:  principalToMap(principal),
	}

	if len(ref.FieldMappings) > 0 {
		mapped, err := ApplyFieldMappings(e.cel, effectivePayload, ref.FieldMappings, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("pipeline: write field_mappings: %w", err)
		}
		if mm, ok := mapped.(map[string]any); ok {
			effectivePayload = mm
			evalCtx.Input = effectivePayload
		}
	}

	reqSpec, err := e.buildWriteRequestSpec(ep, ref, effectivePayload, evalCtx)
	if err != nil {
		return nil, err
	}

	traceID := resolveOrGenerateTraceID(ctx)
	callCtx := ctx
	var cancel context.CancelFunc
	if ep.Timeout != "" {
		if d, dErr := time.ParseDuration(ep.Timeout); dErr == nil && d > 0 {
			if d > pack.MaxPipelineTimeout {
				d = pack.MaxPipelineTimeout
			}
			callCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}

	resp, _, err := e.doEncodedHTTPRequestWithMeta(callCtx, conn, ep, reqSpec, principal, traceID)
	return resp, err
}

func (e *Executor) buildWriteRequestSpec(
	ep pack.EndpointSpec,
	ref pack.EndpointRef,
	payload map[string]any,
	evalCtx celengine.EvalContext,
) (encodedHTTPRequest, error) {
	encoding := pack.WriteEncoding(strings.ToLower(strings.TrimSpace(string(ref.Encoding))))
	if encoding == "" {
		encoding = pack.WriteEncodingJSON
	}

	consumed := make(map[string]bool)
	pathParams := make(map[string]any)
	if len(ref.PathParams) > 0 {
		evaluated, err := e.evalParams(ref.PathParams, evalCtx)
		if err != nil {
			return encodedHTTPRequest{}, fmt.Errorf("pipeline: write path_params: %w", err)
		}
		for k, v := range evaluated {
			pathParams[k] = v
			consumed[k] = true
		}
	} else {
		// Automatically bind explicit {param} path placeholders from payload without duplicating into body/query.
		for _, m := range pathParamRe.FindAllStringSubmatch(ep.Path, -1) {
			if len(m) == 2 {
				if val, exists := payload[m[1]]; exists {
					pathParams[m[1]] = val
					consumed[m[1]] = true
				}
			}
		}
	}

	queryParams := make(map[string]any)
	if len(ref.QueryParams) > 0 {
		evaluated, err := e.evalParams(ref.QueryParams, evalCtx)
		if err != nil {
			return encodedHTTPRequest{}, fmt.Errorf("pipeline: write query_params: %w", err)
		}
		for k, v := range evaluated {
			queryParams[k] = v
			consumed[k] = true
		}
	}

	extraHeaders := make(map[string]string)
	if len(ref.HeadersExpr) > 0 {
		evaluated, err := e.evalParams(ref.HeadersExpr, evalCtx)
		if err != nil {
			return encodedHTTPRequest{}, fmt.Errorf("pipeline: write headers_expr: %w", err)
		}
		for k, v := range evaluated {
			if v == nil || strings.EqualFold(k, "Authorization") {
				continue
			}
			extraHeaders[k] = fmt.Sprint(v)
		}
	}

	remaining := make(map[string]any)
	for k, v := range payload {
		if !consumed[k] {
			remaining[k] = v
		}
	}

	qEnc := strings.ToLower(strings.TrimSpace(ref.QueryEncoding))
	var body any
	switch encoding {
	case pack.WriteEncodingQuery:
		// Pure-query write: NEVER attach a JSON body; place explicit query_params (or remaining payload) in URL query ONLY.
		if len(queryParams) == 0 {
			for k, v := range remaining {
				queryParams[k] = v
			}
		}
		if qEnc == "" {
			qEnc = "uri_component"
		}
		body = nil

	case pack.WriteEncodingJSON, pack.WriteEncodingForm, pack.WriteEncodingMultipart:
		if strings.TrimSpace(ref.BodyExpr) != "" {
			val, err := e.cel.Eval(ref.BodyExpr, evalCtx)
			if err != nil {
				return encodedHTTPRequest{}, fmt.Errorf("pipeline: write body_expr: %w", err)
			}
			body = val
		} else if len(remaining) > 0 {
			body = remaining
		}
	default:
		return encodedHTTPRequest{}, fmt.Errorf("%w: unsupported write encoding %q", ErrInvalidPipeline, ref.Encoding)
	}

	return encodedHTTPRequest{
		PathParams:    pathParams,
		QueryParams:   queryParams,
		QueryEncoding: qEnc,
		Body:          body,
		Encoding:      encoding,
		ExtraHeaders:  extraHeaders,
	}, nil
}

// encodeURIComponent percent-encodes s using %20 for spaces (matching RFC 3986 / JS encodeURIComponent).
func encodeURIComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// buildQueryString serializes params deterministically in sorted key order using "uri_component" (%20) or standard form encoding.
func buildQueryString(params map[string]any, encoding string) string {
	if len(params) == 0 {
		return ""
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	useURI := strings.EqualFold(strings.TrimSpace(encoding), "uri_component")
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := params[k]
		if v == nil {
			continue
		}
		valStr := fmt.Sprint(v)
		if useURI {
			parts = append(parts, encodeURIComponent(k)+"="+encodeURIComponent(valStr))
		} else {
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(valStr))
		}
	}
	return strings.Join(parts, "&")
}

func serializeRequestBody(body any, encoding pack.WriteEncoding) (io.Reader, string, error) {
	if body == nil || encoding == pack.WriteEncodingQuery {
		return nil, "", nil
	}
	switch encoding {
	case "", pack.WriteEncodingJSON:
		b, err := json.Marshal(body)
		if err != nil {
			return nil, "", fmt.Errorf("pipeline: marshal json body: %w", err)
		}
		return bytes.NewReader(b), "application/json", nil

	case pack.WriteEncodingForm:
		m, ok := body.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("%w: form encoding requires map body, got %T", ErrInvalidPipeline, body)
		}
		form := buildQueryString(m, "form")
		return strings.NewReader(form), "application/x-www-form-urlencoded", nil

	case pack.WriteEncodingMultipart:
		m, ok := body.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("%w: multipart encoding requires map body, got %T", ErrInvalidPipeline, body)
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if m[k] == nil {
				continue
			}
			if err := mw.WriteField(k, fmt.Sprint(m[k])); err != nil {
				return nil, "", fmt.Errorf("pipeline: write multipart field %q: %w", k, err)
			}
		}
		if err := mw.Close(); err != nil {
			return nil, "", fmt.Errorf("pipeline: close multipart writer: %w", err)
		}
		return bytes.NewReader(buf.Bytes()), mw.FormDataContentType(), nil

	default:
		return nil, "", fmt.Errorf("%w: unsupported body encoding %q", ErrInvalidPipeline, encoding)
	}
}

func applyExtraHeaders(req *http.Request, headers map[string]string) {
	for hk, hv := range headers {
		if strings.EqualFold(hk, "Authorization") ||
			strings.EqualFold(hk, auth.HeaderHubSig) ||
			strings.EqualFold(hk, auth.HeaderHubTimestamp) {
			continue
		}
		req.Header.Set(hk, hv)
	}
}
