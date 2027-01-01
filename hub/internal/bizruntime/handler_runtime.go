package bizruntime

import (
	"errors"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/control"
)

// EmployeePrincipal identifies an authenticated Hub employee caller.
type EmployeePrincipal struct {
	TenantID    string
	UserID      string
	PolicyEpoch int64
}

// EmployeeAuthenticator extracts and verifies an employee identity from an HTTP request.
type EmployeeAuthenticator interface {
	AuthenticateEmployee(r *http.Request) (*EmployeePrincipal, error)
}

// RuntimeHandler serves the /api/v2/bizruntime/* employee OAuth and runtime HTTP endpoints.
type RuntimeHandler struct {
	runtime      *RuntimeService
	oauth        *OAuthService
	capabilities *CapabilityGrantService
	approvals    *ApprovalService
	auth         EmployeeAuthenticator
}

type runtimeAuthedFunc func(w http.ResponseWriter, r *http.Request, tenantID, userID string)

// NewRuntimeHandler constructs a RuntimeHandler wired to RuntimeService, OAuthService, and employee auth.
func NewRuntimeHandler(runtime *RuntimeService, oauth *OAuthService, auth EmployeeAuthenticator) *RuntimeHandler {
	var capSvc *CapabilityGrantService
	if runtime != nil {
		capSvc = runtime.CapabilityService()
	}
	return &RuntimeHandler{
		runtime:      runtime,
		oauth:        oauth,
		capabilities: capSvc,
		auth:         auth,
	}
}

// SetCapabilityService overrides the CapabilityGrantService used by capability-preview.
func (h *RuntimeHandler) SetCapabilityService(capSvc *CapabilityGrantService) {
	h.capabilities = capSvc
}

// RegisterRoutes mounts all /api/v2/bizruntime/* endpoints onto mux.
func (h *RuntimeHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v2/bizruntime/oauth/{packId}/start", h.withEmployee(h.handleOAuthStart))
	mux.Handle("POST /api/v2/bizruntime/oauth/{packId}/exchange", h.withEmployee(h.handleOAuthExchange))
	mux.Handle("GET /api/v2/bizruntime/oauth/{packId}/status", h.withEmployee(h.handleOAuthStatus))
	mux.Handle("POST /api/v2/bizruntime/oauth/{packId}/disconnect", h.withEmployee(h.handleOAuthDisconnect))
	mux.Handle("GET /api/v2/bizruntime/packs", h.withEmployee(h.handleListPacks))
	mux.Handle("GET /api/v2/bizruntime/packs/{packId}/capabilities", h.withEmployee(h.handleCapabilities))
	mux.Handle("POST /api/v2/bizruntime/packs/{packId}/read", h.withEmployee(h.handleReadOp))
	mux.Handle("POST /api/v2/bizruntime/packs/{packId}/drafts", h.withEmployee(h.handleOpenDraft))
	mux.Handle("PATCH /api/v2/bizruntime/packs/{packId}/drafts/{draftId}", h.withEmployee(h.handlePatchDraft))
	mux.Handle("POST /api/v2/bizruntime/packs/{packId}/drafts/{draftId}/confirm-request", h.withEmployee(h.handleConfirmRequest))
	mux.Handle("POST /api/v2/bizruntime/packs/{packId}/drafts/{draftId}/execute", h.withEmployee(h.handleExecuteDraft))
	mux.Handle("GET /api/v2/bizruntime/packs/{packId}/value-sets/{valueSetId}", h.withEmployee(h.handleQueryValueSet))
	mux.Handle("POST /api/v2/bizruntime/packs/{packId}/uploads/{channelId}", h.withEmployee(h.handleUploadAsset))
	mux.Handle("POST /api/v2/bizruntime/packs/{packId}/flows/{flowName}/run", h.withEmployee(h.handleRunPackFlow))
	h.registerApprovalRoutes(mux)
	h.registerCapabilityPreviewRoute(mux)
}

func (h *RuntimeHandler) withEmployee(next runtimeAuthedFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.auth == nil {
			writeControlError(w, http.StatusUnauthorized, "unauthorized", "employee authenticator not configured")
			return
		}
		principal, err := h.auth.AuthenticateEmployee(r)
		if err != nil || principal == nil || strings.TrimSpace(principal.UserID) == "" {
			writeControlError(w, http.StatusUnauthorized, "unauthorized", "employee authentication required")
			return
		}
		tenantID := strings.TrimSpace(principal.TenantID)
		if tenantID == "" {
			tenantID = control.DefaultTenantID
		}
		ctx := WithPolicyEpoch(r.Context(), principal.PolicyEpoch)
		next(w, r.WithContext(ctx), tenantID, strings.TrimSpace(principal.UserID))
	})
}

func (h *RuntimeHandler) handleOAuthStart(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	var req struct {
		RedirectURI string `json:"redirect_uri"`
	}
	if err := decodeControlJSON(w, r, &req, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := h.oauth.StartAuthorize(r.Context(), tenantID, userID, packID, req.RedirectURI)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func (h *RuntimeHandler) handleOAuthExchange(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	var req struct {
		Code  string `json:"code"`
		State string `json:"state"`
		Iss   string `json:"iss"`
	}
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	status, err := h.oauth.CompleteCallback(r.Context(), tenantID, userID, packID, req.Code, req.State, req.Iss)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, status)
}

func (h *RuntimeHandler) handleOAuthStatus(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	status, err := h.oauth.GetStatus(r.Context(), tenantID, userID, packID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, status)
}

func (h *RuntimeHandler) handleOAuthDisconnect(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	if err := h.oauth.Disconnect(r.Context(), tenantID, userID, packID); err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"disconnected": true})
}

func (h *RuntimeHandler) handleListPacks(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packs, err := h.runtime.ListAccessiblePacks(r.Context(), tenantID, userID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"packs": packs})
}

func (h *RuntimeHandler) handleCapabilities(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	caps, err := h.runtime.ListVisibleOperations(r.Context(), tenantID, userID, packID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, caps)
}

func (h *RuntimeHandler) handleReadOp(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	var req struct {
		OpID      string            `json:"op_id"`
		Input     map[string]any    `json:"input"`
		EnvParams map[string]string `json:"env_params"`
	}
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := h.runtime.RunReadOperation(r.Context(), tenantID, userID, packID, req.OpID, req.Input, req.EnvParams)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func (h *RuntimeHandler) handleOpenDraft(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	var req OpenDraftRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	dv, err := h.runtime.OpenDraft(r.Context(), tenantID, userID, packID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusCreated, dv)
}

func (h *RuntimeHandler) handlePatchDraft(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	draftID := strings.TrimSpace(r.PathValue("draftId"))
	var req PatchDraftRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	dv, err := h.runtime.PatchDraft(r.Context(), tenantID, userID, packID, draftID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, dv)
}

func (h *RuntimeHandler) handleConfirmRequest(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	draftID := strings.TrimSpace(r.PathValue("draftId"))
	cv, err := h.runtime.RequestConfirmation(r.Context(), tenantID, userID, packID, draftID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, cv)
}

func (h *RuntimeHandler) handleExecuteDraft(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	draftID := strings.TrimSpace(r.PathValue("draftId"))
	var req struct {
		ConfirmToken string `json:"confirm_token"`
	}
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(req.ConfirmToken) == "" {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "confirm_token is required")
		return
	}
	ev, err := h.runtime.ConfirmAndExecute(r.Context(), tenantID, userID, packID, draftID, req.ConfirmToken)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, ev)
}

func (h *RuntimeHandler) handleRunPackFlow(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	flowName := strings.TrimSpace(r.PathValue("flowName"))
	var req struct {
		Inputs       map[string]any `json:"inputs"`
		DryRun       bool           `json:"dry_run"`
		ConfirmToken string         `json:"confirm_token,omitempty"`
		ApprovalID   string         `json:"approval_id,omitempty"`
		PlanDigest   string         `json:"plan_digest,omitempty"`
	}
	if err := decodeControlJSON(w, r, &req, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := h.runtime.RunPackFlowWithOptions(r.Context(), tenantID, userID, packID, flowName, req.Inputs, req.DryRun, FlowRunOptions{
		ConfirmToken: req.ConfirmToken,
		ApprovalID:   req.ApprovalID,
		PlanDigest:   req.PlanDigest,
	})
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func writeRuntimeDomainError(w http.ResponseWriter, err error) {
	if writeCapabilityDomainError(w, err) || writeApprovalDomainError(w, err) {
		return
	}
	msg := err.Error()
	switch {
	case errors.Is(err, ErrFlowCommitApprovalRequired):
		writeControlError(w, http.StatusForbidden, "commit_approval_required", msg)
	case errors.Is(err, ErrOAuthReconnectRequired):
		writeControlError(w, http.StatusUnauthorized, "oauth_reconnect_required", msg)
	case errors.Is(err, ErrVersionRevoked):
		writeControlError(w, http.StatusConflict, "version_revoked", msg)
	case errors.Is(err, ErrDraftRevisionConflict):
		writeControlError(w, http.StatusConflict, "draft_revision_conflict", msg)
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrOperationBlocked), isEnginePermissionOrKillSwitchErr(msg):
		writeControlError(w, http.StatusForbidden, "forbidden", msg)
	case errors.Is(err, ErrNotFound):
		writeControlError(w, http.StatusNotFound, "not_found", msg)
	case errors.Is(err, ErrNoActiveVersion):
		writeControlError(w, http.StatusNotFound, "no_active_version", msg)
	case errors.Is(err, ErrStateConsumed):
		writeControlError(w, http.StatusBadRequest, "oauth_state_consumed", msg)
	case errors.Is(err, ErrStateExpired):
		writeControlError(w, http.StatusBadRequest, "oauth_state_expired", msg)
	case errors.Is(err, ErrIssuerMismatch):
		writeControlError(w, http.StatusBadRequest, "issuer_mismatch", msg)
	case errors.Is(err, ErrCSRFStateMismatch):
		writeControlError(w, http.StatusBadRequest, "csrf_state_mismatch", msg)
	case errors.Is(err, ErrInvalidInput):
		writeControlError(w, http.StatusBadRequest, "invalid_input", msg)
	case strings.Contains(msg, "already claimed") || strings.Contains(msg, "not found or already claimed"):
		writeControlError(w, http.StatusConflict, "confirm_token_replayed", msg)
	case strings.Contains(msg, "confirm_token") || strings.Contains(msg, "confirm token") || strings.Contains(msg, "engine: draft"):
		writeControlError(w, http.StatusBadRequest, "invalid_input", msg)
	default:
		writeControlError(w, http.StatusInternalServerError, "internal_error", msg)
	}
}

func isEnginePermissionOrKillSwitchErr(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "lacks permission") ||
		strings.Contains(lower, "not permitted") ||
		strings.Contains(lower, "kill-switched") ||
		strings.Contains(lower, "auto-disabled due to schema drift")
}
