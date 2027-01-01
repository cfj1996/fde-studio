package bizsession

import (
	"fmt"
	"net/http"
	"strings"
)

func (h *Handler) approvalClient() (ApprovalClient, bool) {
	if h.approvals != nil {
		return h.approvals, true
	}
	if ac, ok := h.client.(ApprovalClient); ok && ac != nil {
		return ac, true
	}
	return nil, false
}

func (h *Handler) handleStageApproval(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	var req StageApprovalRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	plan, err := ac.StageApproval(r.Context(), caller.HubToken, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil && plan != nil {
		_, _ = h.timeline.AppendApprovalReceipt(
			r.Context(), caller.TenantID, caller.UserID, KindApprovalCard, plan.PackID,
			fmt.Sprintf("已提交审批单 %s，等待审批人处理。", plan.ApprovalID), plan, nil,
		)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"approval": plan})
}

func (h *Handler) handleListApprovals(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	res, err := ac.ListApprovals(r.Context(), caller.HubToken, role, status)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil {
		if page, err := h.timeline.GetTimeline(r.Context(), caller, 0, 0, 1); err == nil && page.Timeline != nil && page.Timeline.ActiveDraftRef != nil {
			res.Counts.ActiveDrafts = 1
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// handleGetApproval proxies sanitized ApprovalPlanView from Hub and NEVER exposes initiator timeline history.
func (h *Handler) handleGetApproval(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	plan, err := ac.GetApproval(r.Context(), caller.HubToken, approvalID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": plan})
}

func (h *Handler) handleApprovePlan(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	var req ApprovePlanRequest
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	res, err := ac.ApprovePlan(r.Context(), caller.HubToken, approvalID, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil && res != nil && res.Approval != nil {
		summary := formatApprovalOutcomeText(res.Approval, res.Report)
		kind := KindExecutionReport
		if res.Approval.Status == "oauth_pending" {
			kind = KindOAuthPrompt
		}
		_, _ = h.timeline.AppendApprovalReceipt(
			r.Context(), firstNonBlank(res.Approval.TenantID, caller.TenantID),
			res.Approval.InitiatorUserID, kind, res.Approval.PackID, summary, res.Approval, res.Report,
		)
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleRejectPlan(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	var req RejectPlanRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	plan, err := ac.RejectPlan(r.Context(), caller.HubToken, approvalID, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil && plan != nil {
		summary := fmt.Sprintf("审批单 %s 已被驳回：%s", plan.ApprovalID, firstNonBlank(plan.DecisionReason, req.Reason, "未提供原因"))
		_, _ = h.timeline.AppendApprovalReceipt(
			r.Context(), firstNonBlank(plan.TenantID, caller.TenantID),
			plan.InitiatorUserID, KindApprovalCard, plan.PackID, summary, plan, nil,
		)
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": plan})
}

func (h *Handler) handleRevisePlan(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	var req RevisePlanRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	plan, err := ac.RevisePlan(r.Context(), caller.HubToken, approvalID, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": plan})
}

func (h *Handler) handleReconcilePlan(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	res, err := ac.ReconcilePlan(r.Context(), caller.HubToken, approvalID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil && res != nil && res.Approval != nil {
		summary := fmt.Sprintf("审批单 %s 只读对账完成（核验通过：%v，审计编号：%s）。", res.Approval.ApprovalID, res.Verified, firstNonBlank(res.Approval.AuditID, "-"))
		_, _ = h.timeline.AppendApprovalReceipt(
			r.Context(), firstNonBlank(res.Approval.TenantID, caller.TenantID),
			res.Approval.InitiatorUserID, KindExecutionReport, res.Approval.PackID, summary, res.Approval, nil,
		)
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleWithdrawPlan(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	var req WithdrawPlanRequest
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	plan, err := ac.WithdrawPlan(r.Context(), caller.HubToken, approvalID, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil && plan != nil {
		_, _ = h.timeline.AppendApprovalReceipt(
			r.Context(), firstNonBlank(plan.TenantID, caller.TenantID),
			plan.InitiatorUserID, KindApprovalCard, plan.PackID,
			fmt.Sprintf("审批单 %s 已撤回。", plan.ApprovalID), plan, nil,
		)
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": plan})
}

func (h *Handler) handleResumeApprovalAfterOAuth(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	ac, ok := h.approvalClient()
	if !ok {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "approval proxy is not configured")
		return
	}
	approvalID := strings.TrimSpace(r.PathValue("approvalId"))
	res, err := ac.ResumeApprovalAfterOAuth(r.Context(), caller.HubToken, approvalID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if h.timeline != nil && res != nil && res.Approval != nil {
		summary := formatApprovalOutcomeText(res.Approval, res.Report)
		_, _ = h.timeline.AppendApprovalReceipt(
			r.Context(), firstNonBlank(res.Approval.TenantID, caller.TenantID),
			res.Approval.InitiatorUserID, KindExecutionReport, res.Approval.PackID, summary, res.Approval, res.Report,
		)
	}
	writeJSON(w, http.StatusOK, res)
}

func formatApprovalOutcomeText(plan *ApprovalPlanView, report *ExecutionReport) string {
	if plan == nil {
		return "审批单已处理。"
	}
	switch plan.Status {
	case "executed":
		return fmt.Sprintf("审批单 %s 已批准并执行完成（审计编号：%s）。", plan.ApprovalID, firstNonBlank(plan.AuditID, "-"))
	case "oauth_pending":
		return fmt.Sprintf("审批单 %s 已批准，但业务包 %s 的 OAuth 授权已过期，请一键续权后自动续跑。", plan.ApprovalID, plan.PackID)
	case "manual_review":
		return fmt.Sprintf("审批单 %s 写入结果不确定，已转入人工复核，请点击「只读对账」核实。", plan.ApprovalID)
	default:
		if report != nil {
			return formatExecutionSummary(report)
		}
		return fmt.Sprintf("审批单 %s 状态更新为：%s。", plan.ApprovalID, plan.Status)
	}
}
