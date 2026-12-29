package approval

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

// ApprovalTokenExtractor parses out-of-band approval_session credentials from an HTTP request.
type ApprovalTokenExtractor func(r *http.Request) (ApprovalSessionToken, error)

// CAPv1HTTPHandler exposes `/hub/api/v1/approvals/{change_id}/confirm` and `/reconcile` as a thin adapter (T041).
type CAPv1HTTPHandler struct {
	Service      *CAPv1Service
	ExtractToken ApprovalTokenExtractor
}

func NewCAPv1HTTPHandler(svc *CAPv1Service, extract ApprovalTokenExtractor) *CAPv1HTTPHandler {
	return &CAPv1HTTPHandler{Service: svc, ExtractToken: extract}
}

// RejectApproveScopeOnMCP blocks any `:approve` scope or `approval_session` token on `/mcp` with HTTP 403.
func RejectApproveScopeOnMCP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-FDE-Token-Use")), "approval_session") ||
			strings.Contains(r.Header.Get("X-FDE-Scopes"), ":approve") {
			writeCAPJSON(w, http.StatusForbidden, map[string]any{
				"error": "APPROVE_SCOPE_FORBIDDEN_ON_MCP",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *CAPv1HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeCAPJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "METHOD_NOT_ALLOWED"})
		return
	}
	const prefix = "/hub/api/v1/approvals/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		writeCAPJSON(w, http.StatusNotFound, map[string]any{"error": "NOT_FOUND"})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[0] == "" {
		writeCAPJSON(w, http.StatusNotFound, map[string]any{"error": "NOT_FOUND"})
		return
	}
	changeID, action := parts[0], parts[1]

	tok, err := h.ExtractToken(r)
	if err != nil {
		writeCAPError(w, err)
		return
	}

	switch action {
	case "confirm":
		var req ConfirmRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeCAPJSON(w, http.StatusBadRequest, map[string]any{"error": "INVALID_JSON"})
			return
		}
		res, err := h.Service.ConfirmPlan(r.Context(), tok, changeID, req)
		if err != nil {
			writeCAPError(w, err)
			return
		}
		writeCAPJSON(w, http.StatusOK, res)
	case "reconcile":
		res, err := h.Service.ReconcilePlan(r.Context(), tok.Principal, changeID)
		if err != nil {
			writeCAPError(w, err)
			return
		}
		writeCAPJSON(w, http.StatusOK, res)
	default:
		writeCAPJSON(w, http.StatusNotFound, map[string]any{"error": "NOT_FOUND"})
	}
}

func writeCAPError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, auth.ErrMissingToken),
		errors.Is(err, auth.ErrMissingTenantOrEnv),
		errors.Is(err, ErrCAPTokenExpired),
		errors.Is(err, ErrCAPTokenRevoked),
		errors.Is(err, ErrCAPTokenReplayed),
		errors.Is(err, pipeline.ErrPolicyEpochRevoked):
		status = http.StatusUnauthorized
	case errors.Is(err, ErrCAPPermissionDenied),
		errors.Is(err, ErrCAPChangeIDMismatch),
		errors.Is(err, pipeline.ErrPermissionDenied):
		status = http.StatusForbidden
	case errors.Is(err, ErrCAPPlanNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrCAPDigestMismatch),
		errors.Is(err, ErrCAPSnapshotStale),
		errors.Is(err, ErrCAPCapabilityStale),
		errors.Is(err, ErrCAPObjectLocked),
		errors.Is(err, ErrCAPInvalidStatus):
		status = http.StatusConflict
	case errors.Is(err, ErrCAPGuardrailViolated),
		errors.Is(err, ErrCAPInvalidRevision),
		errors.Is(err, pipeline.ErrGuardrailViolation):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, pipeline.ErrExecutionModeNotImplemented):
		status = http.StatusNotImplemented
	}
	writeCAPJSON(w, status, map[string]any{"error": err.Error()})
}

func writeCAPJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
