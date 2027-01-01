package bizruntime

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

type uploadPackResponse struct {
	PackVersionSummary
	ReleaseRequestID string `json:"release_request_id,omitempty"`
	ApprovalStatus   string `json:"approval_status,omitempty"`
	RiskLevel        string `json:"risk_level,omitempty"`
	StagingVerified  *bool  `json:"staging_verified,omitempty"`
}

func (h *ControlHandler) registerReleaseApprovalRoutes(mux *http.ServeMux) {
	mux.Handle("GET /control/v2/bizruntime/release-requests", h.withRoles(rolesPackRead, h.handleListReleaseRequests))
	mux.Handle("POST /control/v2/bizruntime/release-requests", h.withRoles(rolesPackUpload, h.handleSubmitReleaseRequest))
	mux.Handle("POST /control/v2/bizruntime/release-requests/{id}/approve", h.withRoles(rolesAdminMutate, h.handleApproveReleaseRequest))
	mux.Handle("POST /control/v2/bizruntime/release-requests/{id}/reject", h.withRoles(rolesAdminMutate, h.handleRejectReleaseRequest))
	mux.Handle("POST /control/v2/bizruntime/packs/{packId}/versions/{version}/revoke", h.withRoles(rolesAdminMutate, h.handleRevokePackVersion))
	mux.Handle("GET /control/v2/bizruntime/release-audit", h.withRoles(rolesAdminRead, h.handleListReleaseAudits))
}

func (h *ControlHandler) handleProdUploadApproval(w http.ResponseWriter, r *http.Request, tenantID, actor, targetEnv, releaseNotes string, summary *PackVersionSummary) {
	if h.approvals != nil {
		h.approvals.RecordUploadAudit(r.Context(), tenantID, summary, actor)
	}
	resp := uploadPackResponse{PackVersionSummary: *summary}
	if targetEnv != "" && h.approvals != nil {
		_, envClass, err := NormalizeEnvIDAndClass(targetEnv, "")
		if err == nil && envClass == EnvClassProd {
			req, subErr := h.approvals.SubmitReleaseRequest(r.Context(), tenantID, SubmitReleaseRequestInput{
				PackID:       summary.PackID,
				Version:      summary.Version,
				EnvID:        targetEnv,
				ReleaseNotes: releaseNotes,
			}, actor)
			if subErr != nil {
				writeReleaseDomainError(w, subErr)
				return
			}
			resp.ReleaseRequestID = req.ID
			resp.ApprovalStatus = req.Status
			resp.RiskLevel = req.RiskLevel
			sv := req.StagingVerified
			resp.StagingVerified = &sv
		}
	}
	writeControlJSON(w, http.StatusCreated, resp)
}

func (h *ControlHandler) handleListReleaseRequests(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	if h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_approval_unavailable", "release approval service not configured")
		return
	}
	q := r.URL.Query()
	items, err := h.approvals.ListReleaseRequests(r.Context(), ReleaseRequestFilter{
		TenantID: tenantID,
		Status:   strings.TrimSpace(q.Get("status")),
		PackID:   strings.TrimSpace(q.Get("pack_id")),
		EnvID:    strings.TrimSpace(q.Get("env_id")),
	})
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	if items == nil {
		items = []ReleaseRequest{}
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *ControlHandler) handleSubmitReleaseRequest(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_approval_unavailable", "release approval service not configured")
		return
	}
	var in SubmitReleaseRequestInput
	if err := decodeControlJSON(w, r, &in, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	req, err := h.approvals.SubmitReleaseRequest(r.Context(), tenantID, in, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusCreated, map[string]any{"release_request": req})
}

func (h *ControlHandler) handleApproveReleaseRequest(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_approval_unavailable", "release approval service not configured")
		return
	}
	reqID := strings.TrimSpace(r.PathValue("id"))
	var in ApproveReleaseInput
	if err := decodeControlJSON(w, r, &in, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	req, rel, err := h.approvals.ApproveReleaseRequest(r.Context(), tenantID, reqID, in, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"release_request": req, "release": rel})
}

func (h *ControlHandler) handleRejectReleaseRequest(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_approval_unavailable", "release approval service not configured")
		return
	}
	reqID := strings.TrimSpace(r.PathValue("id"))
	var in RejectReleaseInput
	if err := decodeControlJSON(w, r, &in, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	req, err := h.approvals.RejectReleaseRequest(r.Context(), tenantID, reqID, in, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"release_request": req})
}

func (h *ControlHandler) handleRevokePackVersion(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_approval_unavailable", "release approval service not configured")
		return
	}
	packID := strings.TrimSpace(r.PathValue("packId"))
	version := strings.TrimSpace(r.PathValue("version"))
	var in RevokeVersionInput
	if err := decodeControlJSON(w, r, &in, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	meta, err := h.approvals.RevokeVersion(r.Context(), tenantID, packID, version, in, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"version": meta})
}

func (h *ControlHandler) handleListReleaseAudits(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	if h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_approval_unavailable", "release approval service not configured")
		return
	}
	q := r.URL.Query()
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := h.approvals.ListReleaseAudits(r.Context(), ReleaseAuditFilter{
		TenantID: tenantID,
		PackID:   strings.TrimSpace(q.Get("pack_id")),
		Limit:    limit,
	})
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	if items == nil {
		items = []ReleaseAuditEvent{}
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"items": items})
}

func writeReleaseApprovalError(w http.ResponseWriter, err error) bool {
	var highRiskErr *HighRiskConfirmError
	if errors.As(err, &highRiskErr) {
		writeControlJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]any{
				"code":            "high_risk_confirm_required",
				"message":         highRiskErr.Error(),
				"from_version":    highRiskErr.FromVersion,
				"to_version":      highRiskErr.ToVersion,
				"highest_risk":    highRiskErr.Report.HighestRisk,
				"high_risk_count": highRiskErr.Report.HighRiskCount,
				"diff_summary":    highRiskErr.Report,
			},
		})
		return true
	}
	if writeCapabilityDomainError(w, err) {
		return true
	}
	switch {
	case errors.Is(err, ErrSoDViolation):
		writeControlError(w, http.StatusForbidden, "sod_violation", err.Error())
		return true
	case errors.Is(err, ErrVersionRevoked):
		writeControlError(w, http.StatusConflict, "version_revoked", err.Error())
		return true
	case errors.Is(err, ErrStagingVerificationNeeded):
		writeControlError(w, http.StatusConflict, "staging_verification_required", err.Error())
		return true
	case errors.Is(err, ErrHighRiskConfirmRequired):
		writeControlError(w, http.StatusConflict, "high_risk_confirm_required", err.Error())
		return true
	case errors.Is(err, ErrReleaseStateInvalid):
		writeControlError(w, http.StatusConflict, "invalid_release_state", err.Error())
		return true
	default:
		return false
	}
}
