package pipeline

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

var (
	// ErrQueryMutationForbidden is returned when a mutation endpoint is invoked inside a read-only query_pipeline.
	ErrQueryMutationForbidden = errors.New("pipeline: NON_RETRYABLE_BUSINESS: QUERY_MUTATION_FORBIDDEN: mutation endpoint forbidden in read-only query_pipeline")
	// ErrRedirectBlocked is returned when an upstream responds with a 3xx redirect blocked by SSRF policy.
	ErrRedirectBlocked = errors.New("pipeline: NON_RETRYABLE_BUSINESS: SSRF_REDIRECT_BLOCKED: upstream HTTP redirect is forbidden")
)

// UpstreamBusinessError represents an HTTP 2xx upstream response whose JSON payload indicates a business failure.
type UpstreamBusinessError struct {
	ConnectorID  string `json:"connector_id"`
	EndpointID   string `json:"endpoint_id"`
	BizCode      string `json:"biz_code"`
	Message      string `json:"message,omitempty"`
	SemanticCode string `json:"semantic_code"`
	Retryable    bool   `json:"retryable"`
}

func (e *UpstreamBusinessError) Error() string {
	code := e.SemanticCode
	if code == "" {
		code = SemanticCodeNonRetryableBusiness
	}
	if e.Message != "" {
		return fmt.Sprintf("pipeline: %s: connector=%s endpoint=%s biz_code=%s msg=%s",
			code, e.ConnectorID, e.EndpointID, e.BizCode, e.Message)
	}
	return fmt.Sprintf("pipeline: %s: connector=%s endpoint=%s biz_code=%s",
		code, e.ConnectorID, e.EndpointID, e.BizCode)
}

// evaluateBusinessResponse enforces EndpointSpec HTTP 200 business error normalization
// (success_expr, success_codes, biz_code_expr, biz_msg_expr, error_catalog).
func evaluateBusinessResponse(
	cel *celengine.Engine,
	conn pack.SystemConnector,
	ep pack.EndpointSpec,
	decoded any,
) error {
	hasExpr := strings.TrimSpace(ep.SuccessExpr) != ""
	hasCodes := len(ep.SuccessCodes) > 0
	if !hasExpr && !hasCodes {
		return nil
	}

	evalCtx := celengine.EvalContext{Resp: decoded}

	if hasExpr {
		if cel == nil {
			return &UpstreamBusinessError{
				ConnectorID:  conn.ID,
				EndpointID:   ep.ID,
				BizCode:      "CEL_UNAVAILABLE",
				Message:      "cel engine unavailable for success_expr evaluation",
				SemanticCode: SemanticCodeNonRetryableBusiness,
			}
		}
		ok, err := cel.EvalBool(ep.SuccessExpr, evalCtx)
		if err != nil {
			return &UpstreamBusinessError{
				ConnectorID:  conn.ID,
				EndpointID:   ep.ID,
				BizCode:      "SUCCESS_EXPR_ERROR",
				Message:      err.Error(),
				SemanticCode: SemanticCodeNonRetryableBusiness,
			}
		}
		if ok {
			return nil
		}
		return buildBusinessError(cel, conn, ep, evalCtx, decoded)
	}

	bizCode := extractBizCode(cel, ep, evalCtx, decoded)
	if bizCodeMatchesAny(bizCode, ep.SuccessCodes) {
		return nil
	}
	return buildBusinessErrorWithCode(cel, conn, ep, evalCtx, decoded, bizCode)
}

func buildBusinessError(
	cel *celengine.Engine,
	conn pack.SystemConnector,
	ep pack.EndpointSpec,
	evalCtx celengine.EvalContext,
	decoded any,
) *UpstreamBusinessError {
	code := extractBizCode(cel, ep, evalCtx, decoded)
	return buildBusinessErrorWithCode(cel, conn, ep, evalCtx, decoded, code)
}

func buildBusinessErrorWithCode(
	cel *celengine.Engine,
	conn pack.SystemConnector,
	ep pack.EndpointSpec,
	evalCtx celengine.EvalContext,
	decoded any,
	bizCode string,
) *UpstreamBusinessError {
	msg := extractBizMsg(cel, ep, evalCtx, decoded)
	semCode := SemanticCodeNonRetryableBusiness
	retryable := false

	if len(ep.ErrorCatalog) > 0 && bizCode != "" {
		if entry, ok := ep.ErrorCatalog[bizCode]; ok {
			if strings.TrimSpace(entry.SemanticCode) != "" {
				semCode = strings.TrimSpace(entry.SemanticCode)
			}
			if strings.TrimSpace(entry.Message) != "" {
				msg = strings.TrimSpace(entry.Message)
			}
			retryable = entry.Retryable || semCode == SemanticCodeRetryable
		}
	}
	if bizCode == "" {
		bizCode = "UNKNOWN_BIZ_ERROR"
	}
	return &UpstreamBusinessError{
		ConnectorID:  conn.ID,
		EndpointID:   ep.ID,
		BizCode:      bizCode,
		Message:      msg,
		SemanticCode: semCode,
		Retryable:    retryable,
	}
}

func extractBizCode(cel *celengine.Engine, ep pack.EndpointSpec, evalCtx celengine.EvalContext, decoded any) string {
	if strings.TrimSpace(ep.BizCodeExpr) != "" && cel != nil {
		if val, err := cel.Eval(ep.BizCodeExpr, evalCtx); err == nil && val != nil {
			return normalizeCodeString(val)
		}
	}
	if m, ok := decoded.(map[string]any); ok {
		for _, k := range []string{"code", "errCode", "err_code", "error_code", "status"} {
			if v, exists := m[k]; exists && v != nil {
				return normalizeCodeString(v)
			}
		}
	}
	return ""
}

func extractBizMsg(cel *celengine.Engine, ep pack.EndpointSpec, evalCtx celengine.EvalContext, decoded any) string {
	if strings.TrimSpace(ep.BizMsgExpr) != "" && cel != nil {
		if val, err := cel.Eval(ep.BizMsgExpr, evalCtx); err == nil && val != nil {
			return strings.TrimSpace(fmt.Sprint(val))
		}
	}
	if m, ok := decoded.(map[string]any); ok {
		for _, k := range []string{"msg", "message", "errMsg", "err_msg", "error"} {
			if v, exists := m[k]; exists && v != nil {
				return strings.TrimSpace(fmt.Sprint(v))
			}
		}
	}
	return ""
}

func bizCodeMatchesAny(got string, allowed []any) bool {
	if got == "" {
		return false
	}
	for _, a := range allowed {
		if got == normalizeCodeString(a) {
			return true
		}
	}
	return false
}

func normalizeCodeString(v any) string {
	switch n := v.(type) {
	case float64:
		if n == float64(int64(n)) {
			return fmt.Sprintf("%d", int64(n))
		}
		return fmt.Sprintf("%v", n)
	case int:
		return fmt.Sprintf("%d", n)
	case int64:
		return fmt.Sprintf("%d", n)
	case string:
		return strings.TrimSpace(n)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}
