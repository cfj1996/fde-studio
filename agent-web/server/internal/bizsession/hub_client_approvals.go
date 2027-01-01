package bizsession

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ApprovalPlanView matches Hub CAP v1.5 GET/POST /api/v2/bizruntime/approvals* DTOs 1:1.
type ApprovalPlanView struct {
	ApprovalID      string         `json:"approval_id"`
	TenantID        string         `json:"tenant_id"`
	Env             string         `json:"env,omitempty"`
	PackID          string         `json:"pack_id"`
	PackVersion     string         `json:"pack_version,omitempty"`
	PackDigest      string         `json:"pack_digest,omitempty"`
	DraftID         string         `json:"draft_id,omitempty"`
	DraftRevision   int64          `json:"draft_revision,omitempty"`
	OperationID     string         `json:"operation_id,omitempty"`
	InitiatorUserID string         `json:"initiator_user_id"`
	ApproverRoute   []string       `json:"approver_route,omitempty"`
	Status          string         `json:"status"`
	PlanDigest      string         `json:"plan_digest,omitempty"`
	Before          any            `json:"before,omitempty"`
	Proposed        any            `json:"proposed,omitempty"`
	Diff            any            `json:"diff,omitempty"`
	EditableFields  []string       `json:"editable_fields,omitempty"`
	DecidedBy       string         `json:"decided_by,omitempty"`
	DecisionReason  string         `json:"decision_reason,omitempty"`
	AuditID         string         `json:"audit_id,omitempty"`
	Readback        any            `json:"readback,omitempty"`
	PolicyEpoch     int64          `json:"policy_epoch,omitempty"`
	CreatedAt       string         `json:"created_at,omitempty"`
	UpdatedAt       string         `json:"updated_at,omitempty"`
	ExpiresAt       string         `json:"expires_at,omitempty"`
}

// ApprovalCounts summarizes Inbox badge counts for the sticky topbar capsule.
type ApprovalCounts struct {
	PendingApproval int `json:"pending_approval"`
	OAuthPending    int `json:"oauth_pending"`
	ManualReview    int `json:"manual_review"`
	ActiveDrafts    int `json:"active_drafts,omitempty"`
}

// ApprovalListResponse is returned by GET /api/v2/agent/approvals.
type ApprovalListResponse struct {
	Approvals []ApprovalPlanView `json:"approvals"`
	Counts    ApprovalCounts     `json:"counts"`
}

// StageApprovalRequest is sent to POST /api/v2/bizruntime/approvals.
type StageApprovalRequest struct {
	PackID         string   `json:"pack_id"`
	DraftID        string   `json:"draft_id"`
	OperationID    string   `json:"operation_id,omitempty"`
	Env            string   `json:"env,omitempty"`
	ApproverRoute  []string `json:"approver_route"`
	EditableFields []string `json:"editable_fields,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	TTLSeconds     int64    `json:"ttl_seconds,omitempty"`
}

// ApprovePlanRequest is sent to POST /api/v2/bizruntime/approvals/{approvalId}/approve.
type ApprovePlanRequest struct {
	JTI                string `json:"jti,omitempty"`
	ExpectedPlanDigest string `json:"expected_plan_digest,omitempty"`
	Reason             string `json:"reason,omitempty"`
	Comment            string `json:"comment,omitempty"`
}

// ApprovePlanResponse is returned by approve / resume-after-oauth.
type ApprovePlanResponse struct {
	Approval               *ApprovalPlanView `json:"approval"`
	Report                 *ExecutionReport  `json:"report,omitempty"`
	OAuthReconnectRequired bool              `json:"oauth_reconnect_required,omitempty"`
}

// RejectPlanRequest is sent to POST .../reject.
type RejectPlanRequest struct {
	Reason string `json:"reason"`
}

// RevisePlanRequest is sent to POST .../revise.
type RevisePlanRequest struct {
	Fields             map[string]any `json:"fields"`
	ExpectedPlanDigest string         `json:"expected_plan_digest,omitempty"`
	Reason             string         `json:"reason,omitempty"`
	Comment            string         `json:"comment,omitempty"`
}

// ReconcilePlanResponse is returned by POST .../reconcile.
type ReconcilePlanResponse struct {
	Approval *ApprovalPlanView `json:"approval"`
	Verified bool              `json:"verified"`
	Readback any               `json:"readback,omitempty"`
	Error    string            `json:"error,omitempty"`
}

// WithdrawPlanRequest is sent to POST .../withdraw.
type WithdrawPlanRequest struct {
	Reason string `json:"reason,omitempty"`
}

// ApprovalClient proxies multi-actor CAP v1.5 approval operations to Hub /api/v2/bizruntime/approvals*.
type ApprovalClient interface {
	StageApproval(ctx context.Context, token string, req StageApprovalRequest) (*ApprovalPlanView, error)
	ListApprovals(ctx context.Context, token, role, status string) (*ApprovalListResponse, error)
	GetApproval(ctx context.Context, token, approvalID string) (*ApprovalPlanView, error)
	ApprovePlan(ctx context.Context, token, approvalID string, req ApprovePlanRequest) (*ApprovePlanResponse, error)
	RejectPlan(ctx context.Context, token, approvalID string, req RejectPlanRequest) (*ApprovalPlanView, error)
	RevisePlan(ctx context.Context, token, approvalID string, req RevisePlanRequest) (*ApprovalPlanView, error)
	ReconcilePlan(ctx context.Context, token, approvalID string) (*ReconcilePlanResponse, error)
	WithdrawPlan(ctx context.Context, token, approvalID string, req WithdrawPlanRequest) (*ApprovalPlanView, error)
	ResumeApprovalAfterOAuth(ctx context.Context, token, approvalID string) (*ApprovePlanResponse, error)
}

var _ ApprovalClient = (*HubClient)(nil)

func (c *HubClient) StageApproval(ctx context.Context, token string, req StageApprovalRequest) (*ApprovalPlanView, error) {
	var resp struct {
		Approval *ApprovalPlanView `json:"approval"`
	}
	if err := c.doJSON(ctx, http.MethodPost, bizRuntimeAPIBasePath+"/approvals", token, req, &resp); err != nil {
		return nil, err
	}
	return resp.Approval, nil
}

func (c *HubClient) ListApprovals(ctx context.Context, token, role, status string) (*ApprovalListResponse, error) {
	q := url.Values{}
	if r := strings.TrimSpace(role); r != "" {
		q.Set("role", r)
	}
	if st := strings.TrimSpace(status); st != "" {
		q.Set("status", st)
	}
	path := bizRuntimeAPIBasePath + "/approvals"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out ApprovalListResponse
	if err := c.doJSON(ctx, http.MethodGet, path, token, nil, &out); err != nil {
		return nil, err
	}
	if out.Approvals == nil {
		out.Approvals = []ApprovalPlanView{}
	}
	return &out, nil
}

func (c *HubClient) GetApproval(ctx context.Context, token, approvalID string) (*ApprovalPlanView, error) {
	var resp struct {
		Approval *ApprovalPlanView `json:"approval"`
	}
	path := fmt.Sprintf("%s/approvals/%s", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodGet, path, token, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Approval, nil
}

func (c *HubClient) ApprovePlan(ctx context.Context, token, approvalID string, req ApprovePlanRequest) (*ApprovePlanResponse, error) {
	if strings.TrimSpace(req.Reason) == "" && strings.TrimSpace(req.Comment) != "" {
		req.Reason = strings.TrimSpace(req.Comment)
	}
	var out ApprovePlanResponse
	path := fmt.Sprintf("%s/approvals/%s/approve", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodPost, path, token, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *HubClient) RejectPlan(ctx context.Context, token, approvalID string, req RejectPlanRequest) (*ApprovalPlanView, error) {
	var resp struct {
		Approval *ApprovalPlanView `json:"approval"`
	}
	path := fmt.Sprintf("%s/approvals/%s/reject", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodPost, path, token, req, &resp); err != nil {
		return nil, err
	}
	return resp.Approval, nil
}

func (c *HubClient) RevisePlan(ctx context.Context, token, approvalID string, req RevisePlanRequest) (*ApprovalPlanView, error) {
	if strings.TrimSpace(req.Reason) == "" && strings.TrimSpace(req.Comment) != "" {
		req.Reason = strings.TrimSpace(req.Comment)
	}
	var resp struct {
		Approval *ApprovalPlanView `json:"approval"`
	}
	path := fmt.Sprintf("%s/approvals/%s/revise", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodPost, path, token, req, &resp); err != nil {
		return nil, err
	}
	return resp.Approval, nil
}

func (c *HubClient) ReconcilePlan(ctx context.Context, token, approvalID string) (*ReconcilePlanResponse, error) {
	var out ReconcilePlanResponse
	path := fmt.Sprintf("%s/approvals/%s/reconcile", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodPost, path, token, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *HubClient) WithdrawPlan(ctx context.Context, token, approvalID string, req WithdrawPlanRequest) (*ApprovalPlanView, error) {
	var resp struct {
		Approval *ApprovalPlanView `json:"approval"`
	}
	path := fmt.Sprintf("%s/approvals/%s/withdraw", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodPost, path, token, req, &resp); err != nil {
		return nil, err
	}
	return resp.Approval, nil
}

func (c *HubClient) ResumeApprovalAfterOAuth(ctx context.Context, token, approvalID string) (*ApprovePlanResponse, error) {
	var out ApprovePlanResponse
	path := fmt.Sprintf("%s/approvals/%s/resume-after-oauth", bizRuntimeAPIBasePath, url.PathEscape(strings.TrimSpace(approvalID)))
	if err := c.doJSON(ctx, http.MethodPost, path, token, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
