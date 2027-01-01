package bizruntime

import (
	"errors"
	"net/http"
	"strings"
)

// SetApprovalService configures the CAP v1.5 multi-actor ApprovalService on RuntimeHandler.
func (h *RuntimeHandler) SetApprovalService(svc *ApprovalService) {
	if h != nil {
		h.approvals = svc
	}
}

func (h *RuntimeHandler) registerApprovalRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/v2/bizruntime/approvals", h.withEmployee(h.handleStageApproval))
	mux.Handle("GET /api/v2/bizruntime/approvals", h.withEmployee(h.handleListApprovals))
	mux.Handle("GET /api/v2/bizruntime/approvals/{approvalId}", h.withEmployee(h.handleGetApproval))
	mux.Handle("POST /api/v2/bizruntime/approvals/{approvalId}/approve", h.withEmployee(h.handleApprovePlan))
	mux.Handle("POST /api/v2/bizruntime/approvals/{approvalId}/reject", h.withEmployee(h.handleRejectPlan))
	mux.Handle("POST /api/v2/bizruntime/approvals/{approvalId}/revise", h.withEmployee(h.handleRevisePlan))
	mux.Handle("POST /api/v2/bizruntime/approvals/{approvalId}/reconcile", h.withEmployee(h.handleReconcilePlan))
	mux.Handle("POST /api/v2/bizruntime/approvals/{approvalId}/withdraw", h.withEmployee(h.handleWithdrawPlan))
	mux.Handle("POST /api/v2/bizruntime/approvals/{approvalId}/resume-after-oauth", h.withEmployee(h.handleResumeAfterOAuth))
}

func (h *RuntimeHandler) requireApprovalService(w http.ResponseWriter) *ApprovalService {
	if h == nil || h.approvals == nil {
		writeControlError(w, http.StatusServiceUnavailable, "approval_service_unavailable", "approval service is not configured")
		return nil
	}
	return h.approvals
}

func (h *RuntimeHandler) handleStageApproval(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	var req StageApprovalRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	view, err := svc.StagePlan(r.Context(), tenantID, userID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusCreated, map[string]any{"approval": view})
}

func (h *RuntimeHandler) handleListApprovals(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	res, err := svc.ListPlans(r.Context(), tenantID, userID, role, status)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func (h *RuntimeHandler) handleGetApproval(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	view, err := svc.GetPlan(r.Context(), tenantID, userID, approvalID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"approval": view})
}

func (h *RuntimeHandler) handleApprovePlan(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	var req ApprovePlanRequest
	if err := decodeControlJSON(w, r, &req, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	res, err := svc.ApprovePlan(r.Context(), tenantID, userID, approvalID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func (h *RuntimeHandler) handleRejectPlan(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	var req RejectPlanRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	view, err := svc.RejectPlan(r.Context(), tenantID, userID, approvalID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"approval": view})
}

func (h *RuntimeHandler) handleRevisePlan(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	var req RevisePlanRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	view, err := svc.RevisePlan(r.Context(), tenantID, userID, approvalID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"approval": view})
}

func (h *RuntimeHandler) handleReconcilePlan(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	res, err := svc.ReconcilePlan(r.Context(), tenantID, userID, approvalID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func (h *RuntimeHandler) handleWithdrawPlan(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	var req WithdrawPlanRequest
	if err := decodeControlJSON(w, r, &req, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	view, err := svc.WithdrawPlan(r.Context(), tenantID, userID, approvalID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"approval": view})
}

func (h *RuntimeHandler) handleResumeAfterOAuth(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	svc := h.requireApprovalService(w)
	if svc == nil {
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	res, err := svc.ResumeAfterOAuth(r.Context(), tenantID, userID, approvalID)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, res)
}

func writeApprovalDomainError(w http.ResponseWriter, err error) bool {
	msg := err.Error()
	switch {
	case errors.Is(err, ErrApprovalSelfForbidden):
		writeControlError(w, http.StatusForbidden, "approval_self_forbidden", msg)
	case errors.Is(err, ErrApprovalReplay):
		writeControlError(w, http.StatusConflict, "approval_replay", msg)
	case errors.Is(err, ErrApprovalDigestMismatch):
		writeControlError(w, http.StatusConflict, "approval_digest_mismatch", msg)
	case errors.Is(err, ErrApprovalPackUpgraded):
		writeControlError(w, http.StatusConflict, "expired_by_upgrade", msg)
	case errors.Is(err, ErrApprovalPolicyEpochChanged):
		writeControlError(w, http.StatusConflict, "policy_epoch_changed", msg)
	case errors.Is(err, ErrApprovalInvalidState):
		writeControlError(w, http.StatusConflict, "approval_invalid_state", msg)
	case errors.Is(err, ErrApprovalExpired):
		writeControlError(w, http.StatusGone, "approval_expired", msg)
	case errors.Is(err, ErrApprovalFieldNotEditable):
		writeControlError(w, http.StatusBadRequest, "field_not_editable", msg)
	default:
		return false
	}
	return true
}
