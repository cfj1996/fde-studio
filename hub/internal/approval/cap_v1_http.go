package approval

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

// ApprovalTokenExtractor parses and cryptographically verifies out-of-band approval_session credentials.
type ApprovalTokenExtractor func(r *http.Request) (ApprovalSessionToken, error)

// ApproveScopeInspector checks verified signed JWT/session credentials on an HTTP request
// and returns true if the credential carries approval_session or :approve scope.
type ApproveScopeInspector func(r *http.Request) bool

// CAPv1HTTPHandler exposes `/hub/api/v1/approvals/{change_id}/confirm` and `/reconcile` as a thin adapter (T041).
type CAPv1HTTPHandler struct {
	Service      *CAPv1Service
	ExtractToken ApprovalTokenExtractor
}

func NewCAPv1HTTPHandler(svc *CAPv1Service, extract ApprovalTokenExtractor) *CAPv1HTTPHandler {
	return &CAPv1HTTPHandler{Service: svc, ExtractToken: extract}
}

// RejectApproveScopeOnMCP blocks any signed JWT or approval_session Bearer token carrying
// `:approve` scope or `token_use == "approval_session"` on `/mcp` with HTTP 403.
// It inspects verified/signed Bearer credentials and NEVER trusts raw spoofable X-FDE-* headers.
func RejectApproveScopeOnMCP(next http.Handler) http.Handler {
	return RejectApproveScopeOnMCPWithInspector(nil, next)
}

// RejectApproveScopeOnMCPWithInspector wraps next and rejects `/mcp` requests whose signed Bearer token
// is identified by inspector (verified signature/session) or carries approval_session/:approve JWT claims.
func RejectApproveScopeOnMCPWithInspector(inspector ApproveScopeInspector, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if inspector != nil && inspector(r) {
			writeCAPJSON(w, http.StatusForbidden, map[string]any{
				"error": "APPROVE_SCOPE_FORBIDDEN_ON_MCP",
			})
			return
		}
		if bearerHasApproveClaims(r) {
			writeCAPJSON(w, http.StatusForbidden, map[string]any{
				"error": "APPROVE_SCOPE_FORBIDDEN_ON_MCP",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerHasApproveClaims(r *http.Request) bool {
	bearer, err := auth.ExtractBearer(r)
	if err != nil || bearer == "" {
		return false
	}
	parts := strings.Split(bearer, ".")
	var payloadPart string
	switch len(parts) {
	case 3:
		// Standard JWS (RS256/EdDSA JWT): header.payload.signature
		payloadPart = parts[1]
	case 2:
		// Signed HMAC approval_session token: payload.sig
		payloadPart = parts[0]
	default:
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payloadPart)
	if err != nil {
		return false
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		return false
	}
	if tu, _ := claims["token_use"].(string); strings.EqualFold(strings.TrimSpace(tu), "approval_session") {
		return true
	}
	if sc, ok := claims["scope"].(string); ok {
		for _, tok := range strings.Fields(sc) {
			if hasApproveScopeString(tok) {
				return true
			}
		}
	}
	for _, key := range []string{"scopes", "scp"} {
		if arr, ok := claims[key].([]any); ok {
			for _, item := range arr {
				if s, ok := item.(string); ok && hasApproveScopeString(s) {
					return true
				}
			}
		}
	}
	return false
}

func hasApproveScopeString(s string) bool {
	norm := strings.ToLower(strings.TrimSpace(s))
	return norm == "approve" || strings.HasSuffix(norm, ":approve")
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
		errors.Is(err, auth.ErrInvalidToken),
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
