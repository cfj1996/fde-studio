package bizruntime

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// ApprovalStatus enumerates the persisted CAP v1.5 multi-actor approval lifecycle states.
type ApprovalStatus string

const (
	ApprovalStatusPending          ApprovalStatus = "pending_approval"
	ApprovalStatusDispatching      ApprovalStatus = "dispatching"
	ApprovalStatusExecuted         ApprovalStatus = "executed"
	ApprovalStatusRejected         ApprovalStatus = "rejected"
	ApprovalStatusManualReview     ApprovalStatus = "manual_review"
	ApprovalStatusExpiredByUpgrade ApprovalStatus = "expired_by_upgrade"
	ApprovalStatusWithdrawn        ApprovalStatus = "withdrawn"
	ApprovalStatusOAuthPending     ApprovalStatus = "oauth_pending"
)

// DefaultApprovalTTL is the default expiration window for a staged multi-actor approval plan.
const DefaultApprovalTTL = 24 * time.Hour

// Sentinel errors for CAP v1.5 approval verification and state transitions.
var (
	ErrApprovalSelfForbidden      = errors.New("bizruntime: approver cannot approve their own staged plan")
	ErrApprovalReplay             = errors.New("bizruntime: approval decision token (jti) already used or plan already decided")
	ErrApprovalDigestMismatch     = errors.New("bizruntime: approval plan_digest mismatch")
	ErrApprovalPackUpgraded       = errors.New("bizruntime: pack version upgraded since plan was staged")
	ErrApprovalPolicyEpochChanged = errors.New("bizruntime: policy epoch changed since plan was staged")
	ErrApprovalInvalidState       = errors.New("bizruntime: approval plan is not in a valid state for this action")
	ErrApprovalExpired            = errors.New("bizruntime: approval plan has expired")
	ErrApprovalFieldNotEditable   = errors.New("bizruntime: requested field is not in editable_fields")
)

// ApprovalPlan is the persisted immutable/versioned record stored in biz_approval_plans.
type ApprovalPlan struct {
	ApprovalID      string           `json:"approval_id"`
	TenantID        string           `json:"tenant_id"`
	Env             string           `json:"env"`
	PackID          string           `json:"pack_id"`
	PackVersion     string           `json:"pack_version"`
	PackDigest      string           `json:"pack_digest"`
	SessionID       string           `json:"session_id"`
	DraftID         string           `json:"draft_id"`
	DraftRevision   int64            `json:"draft_revision"`
	OperationID     string           `json:"operation_id"`
	InitiatorUserID string           `json:"initiator_user_id"`
	ApproverRoute   []string         `json:"approver_route"`
	Status          ApprovalStatus   `json:"status"`
	PlanDigest      string           `json:"plan_digest"`
	Before          map[string]any   `json:"before"`
	Proposed        map[string]any   `json:"proposed"`
	Diff            []engine.DiffRow `json:"diff"`
	EditableFields  []string         `json:"editable_fields"`
	DecidedBy       string           `json:"decided_by"`
	DecisionReason  string           `json:"decision_reason"`
	AuditID         string           `json:"audit_id"`
	Readback        any              `json:"readback,omitempty"`
	PolicyEpoch     int64            `json:"policy_epoch"`
	UsedJTI         string           `json:"used_jti,omitempty"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
	ExpiresAt       time.Time        `json:"expires_at"`
}

// ApprovalPlanView is the API-safe projection returned over HTTP. It strips SessionID and UsedJTI
// so initiator conversation context and internal anti-replay state are never leaked to approvers.
type ApprovalPlanView struct {
	ApprovalID      string           `json:"approval_id"`
	TenantID        string           `json:"tenant_id"`
	Env             string           `json:"env"`
	PackID          string           `json:"pack_id"`
	PackVersion     string           `json:"pack_version"`
	PackDigest      string           `json:"pack_digest"`
	DraftID         string           `json:"draft_id"`
	DraftRevision   int64            `json:"draft_revision"`
	OperationID     string           `json:"operation_id"`
	InitiatorUserID string           `json:"initiator_user_id"`
	ApproverRoute   []string         `json:"approver_route"`
	Status          ApprovalStatus   `json:"status"`
	PlanDigest      string           `json:"plan_digest"`
	Before          map[string]any   `json:"before"`
	Proposed        map[string]any   `json:"proposed"`
	Diff            []engine.DiffRow `json:"diff"`
	EditableFields  []string         `json:"editable_fields"`
	DecidedBy       string           `json:"decided_by"`
	DecisionReason  string           `json:"decision_reason"`
	AuditID         string           `json:"audit_id"`
	Readback        any              `json:"readback,omitempty"`
	PolicyEpoch     int64            `json:"policy_epoch"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
	ExpiresAt       time.Time        `json:"expires_at"`
}

// View returns an API-safe ApprovalPlanView without SessionID or UsedJTI.
func (p ApprovalPlan) View() ApprovalPlanView {
	route := append([]string(nil), p.ApproverRoute...)
	if route == nil {
		route = []string{}
	}
	editable := append([]string(nil), p.EditableFields...)
	if editable == nil {
		editable = []string{}
	}
	diff := append([]engine.DiffRow(nil), p.Diff...)
	if diff == nil {
		diff = []engine.DiffRow{}
	}
	before := p.Before
	if before == nil {
		before = map[string]any{}
	}
	proposed := p.Proposed
	if proposed == nil {
		proposed = map[string]any{}
	}
	return ApprovalPlanView{
		ApprovalID:      p.ApprovalID,
		TenantID:        p.TenantID,
		Env:             p.Env,
		PackID:          p.PackID,
		PackVersion:     p.PackVersion,
		PackDigest:      p.PackDigest,
		DraftID:         p.DraftID,
		DraftRevision:   p.DraftRevision,
		OperationID:     p.OperationID,
		InitiatorUserID: p.InitiatorUserID,
		ApproverRoute:   route,
		Status:          p.Status,
		PlanDigest:      p.PlanDigest,
		Before:          before,
		Proposed:        proposed,
		Diff:            diff,
		EditableFields:  editable,
		DecidedBy:       p.DecidedBy,
		DecisionReason:  p.DecisionReason,
		AuditID:         p.AuditID,
		Readback:        p.Readback,
		PolicyEpoch:     p.PolicyEpoch,
		CreatedAt:       p.CreatedAt,
		UpdatedAt:       p.UpdatedAt,
		ExpiresAt:       p.ExpiresAt,
	}
}

// ApprovalCounts summarizes actionable inbox counters for the authenticated caller.
type ApprovalCounts struct {
	PendingApproval int `json:"pending_approval"`
	OAuthPending    int `json:"oauth_pending"`
	ManualReview    int `json:"manual_review"`
}

// StageApprovalRequest stages an immutable multi-actor approval plan from an existing draft.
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

// ApprovePlanRequest carries optional anti-replay JTI, digest binding, and decision note.
type ApprovePlanRequest struct {
	JTI                string `json:"jti,omitempty"`
	ExpectedPlanDigest string `json:"expected_plan_digest,omitempty"`
	Reason             string `json:"reason,omitempty"`
}

// RejectPlanRequest requires an explicit non-empty rejection reason.
type RejectPlanRequest struct {
	Reason string `json:"reason"`
}

// RevisePlanRequest submits controlled edits strictly within the plan's editable_fields whitelist.
type RevisePlanRequest struct {
	Fields             map[string]any `json:"fields"`
	ExpectedPlanDigest string         `json:"expected_plan_digest,omitempty"`
	Reason             string         `json:"reason,omitempty"`
}

// WithdrawPlanRequest lets the initiator withdraw a pending_approval plan.
type WithdrawPlanRequest struct {
	Reason string `json:"reason,omitempty"`
}

// ApprovalExecutionResult wraps the updated approval view and optional execution report.
type ApprovalExecutionResult struct {
	Approval                ApprovalPlanView        `json:"approval"`
	Report                  *engine.ExecutionReport `json:"report,omitempty"`
	OAuthReconnectRequired  bool                    `json:"oauth_reconnect_required,omitempty"`
}

// ApprovalReconcileResult wraps the read-only readback reconciliation outcome.
type ApprovalReconcileResult struct {
	Approval ApprovalPlanView `json:"approval"`
	Verified bool             `json:"verified"`
	Readback any              `json:"readback,omitempty"`
	Error    string           `json:"error,omitempty"`
}

// ListApprovalsResult is returned by GET /api/v2/bizruntime/approvals.
type ListApprovalsResult struct {
	Approvals []ApprovalPlanView `json:"approvals"`
	Counts    ApprovalCounts     `json:"counts"`
}

// NewApprovalID returns a unique approval plan identifier.
func NewApprovalID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "apr_" + hex.EncodeToString(b[:])
}

func newApprovalJTI() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "jti_" + hex.EncodeToString(b[:])
}

// ComputeApprovalPlanDigest deterministically hashes the immutable decision-bearing fields of plan.
func ComputeApprovalPlanDigest(p ApprovalPlan) (string, error) {
	route := append([]string(nil), p.ApproverRoute...)
	sort.Strings(route)
	editable := append([]string(nil), p.EditableFields...)
	sort.Strings(editable)
	canonical := struct {
		TenantID        string         `json:"tenant_id"`
		Env             string         `json:"env"`
		PackID          string         `json:"pack_id"`
		PackVersion     string         `json:"pack_version"`
		PackDigest      string         `json:"pack_digest"`
		DraftID         string         `json:"draft_id"`
		DraftRevision   int64          `json:"draft_revision"`
		OperationID     string         `json:"operation_id"`
		InitiatorUserID string         `json:"initiator_user_id"`
		ApproverRoute   []string       `json:"approver_route"`
		Proposed        map[string]any `json:"proposed"`
		EditableFields  []string       `json:"editable_fields"`
	}{
		TenantID:        strings.TrimSpace(p.TenantID),
		Env:             strings.TrimSpace(p.Env),
		PackID:          strings.TrimSpace(p.PackID),
		PackVersion:     strings.TrimSpace(p.PackVersion),
		PackDigest:      strings.TrimSpace(p.PackDigest),
		DraftID:         strings.TrimSpace(p.DraftID),
		DraftRevision:   p.DraftRevision,
		OperationID:     strings.TrimSpace(p.OperationID),
		InitiatorUserID: strings.TrimSpace(p.InitiatorUserID),
		ApproverRoute:   route,
		Proposed:        p.Proposed,
		EditableFields:  editable,
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("bizruntime: compute approval plan digest: %w", err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func isValidApprovalStatus(st ApprovalStatus) bool {
	switch st {
	case ApprovalStatusPending,
		ApprovalStatusDispatching,
		ApprovalStatusExecuted,
		ApprovalStatusRejected,
		ApprovalStatusManualReview,
		ApprovalStatusExpiredByUpgrade,
		ApprovalStatusWithdrawn,
		ApprovalStatusOAuthPending:
		return true
	default:
		return false
	}
}

func sliceContainsString(items []string, target string) bool {
	t := strings.TrimSpace(target)
	if t == "" {
		return false
	}
	for _, item := range items {
		if strings.TrimSpace(item) == t {
			return true
		}
	}
	return false
}
