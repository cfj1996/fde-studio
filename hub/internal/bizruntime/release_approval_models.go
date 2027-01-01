package bizruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	VersionStatusUploaded = "uploaded"
	VersionStatusRevoked  = "revoked"

	ReleaseStatusPendingReview = "pending_review"
	ReleaseStatusApproved      = "approved"
	ReleaseStatusRejected      = "rejected"
	ReleaseStatusActive        = "active"
	ReleaseStatusSuperseded    = "superseded"
	ReleaseStatusCancelled     = "cancelled"

	ReleaseAuditUpload       = "upload"
	ReleaseAuditSubmitReview = "submit_review"
	ReleaseAuditApprove      = "approve"
	ReleaseAuditReject       = "reject"
	ReleaseAuditDeploy       = "deploy"
	ReleaseAuditRollback     = "rollback"
	ReleaseAuditRevoke       = "revoke"
)

var (
	ErrVersionRevoked            = errors.New("bizruntime: pack version has been revoked")
	ErrSoDViolation              = errors.New("bizruntime: separation of duties violation: reviewer cannot approve own release request")
	ErrStagingVerificationNeeded = errors.New("bizruntime: prod release requires staging verification or emergency override with reason")
	ErrHighRiskConfirmRequired   = errors.New("bizruntime: high-risk diff changes require explicit confirm_high_risk acknowledgement")
	ErrReleaseStateInvalid       = errors.New("bizruntime: release request is not in pending_review state")
)

// HighRiskConfirmError carries structured diff metadata when a release has high-risk changes.
type HighRiskConfirmError struct {
	FromVersion string
	ToVersion   string
	Report      bizpack.DiffReport
}

func (e *HighRiskConfirmError) Error() string {
	return fmt.Sprintf("%s: %s -> %s (%d high-risk changes, highest=%s)",
		ErrHighRiskConfirmRequired, e.FromVersion, e.ToVersion, e.Report.HighRiskCount, e.Report.HighestRisk)
}

func (e *HighRiskConfirmError) Unwrap() error { return ErrHighRiskConfirmRequired }

// PackVersionMeta holds lightweight version metadata without archive_bytes BYTEA payload.
type PackVersionMeta struct {
	TenantID      string     `json:"tenant_id,omitempty"`
	PackID        string     `json:"pack_id"`
	Version       string     `json:"version"`
	BundleSHA256  string     `json:"bundle_sha256"`
	SecurityEpoch int        `json:"security_epoch"`
	ReleaseNotes  string     `json:"release_notes,omitempty"`
	Prerelease    bool       `json:"prerelease"`
	Status        string     `json:"status"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	RevokedBy     string     `json:"revoked_by,omitempty"`
	RevokedReason string     `json:"revoked_reason,omitempty"`
	UploadedBy    string     `json:"uploaded_by"`
	UploadedAt    time.Time  `json:"uploaded_at"`
}

// ReleaseRequest represents one governed release approval record in biz_release_requests.
type ReleaseRequest struct {
	ID                string             `json:"id"`
	TenantID          string             `json:"tenant_id"`
	PackID            string             `json:"pack_id"`
	Version           string             `json:"version"`
	EnvID             string             `json:"env_id"`
	BundleSHA256      string             `json:"bundle_sha256"`
	Status            string             `json:"status"`
	CandidateOnly     bool               `json:"candidate_only"`
	CandidateTesters  []string           `json:"candidate_testers"`
	ReleaseNotes      string             `json:"release_notes"`
	RiskLevel         string             `json:"risk_level"`
	DiffSummary       bizpack.DiffReport `json:"diff_summary"`
	StagingVerified   bool               `json:"staging_verified"`
	EmergencyOverride bool               `json:"emergency_override"`
	OverrideReason    string             `json:"override_reason,omitempty"`
	RequestedBy       string             `json:"requested_by"`
	RequestedAt       time.Time          `json:"requested_at"`
	ReviewedBy        string             `json:"reviewed_by,omitempty"`
	ReviewedAt        *time.Time         `json:"reviewed_at,omitempty"`
	DecisionNote      string             `json:"decision_note,omitempty"`
}

// ReleaseAuditEvent represents one immutable governance event in biz_release_audit_events.
type ReleaseAuditEvent struct {
	EventID      string         `json:"event_id"`
	TenantID     string         `json:"tenant_id"`
	PackID       string         `json:"pack_id"`
	Version      string         `json:"version,omitempty"`
	EnvID        string         `json:"env_id,omitempty"`
	RequestID    string         `json:"request_id,omitempty"`
	Action       string         `json:"action"`
	Actor        string         `json:"actor"`
	BundleSHA256 string         `json:"bundle_sha256,omitempty"`
	RiskLevel    string         `json:"risk_level,omitempty"`
	Detail       map[string]any `json:"detail,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
}

// SubmitReleaseRequestInput is the payload for POST /control/v2/bizruntime/release-requests.
type SubmitReleaseRequestInput struct {
	PackID           string   `json:"pack_id"`
	Version          string   `json:"version"`
	EnvID            string   `json:"env_id,omitempty"`
	CandidateOnly    bool     `json:"candidate_only,omitempty"`
	CandidateTesters []string `json:"candidate_testers,omitempty"`
	ReleaseNotes     string   `json:"release_notes,omitempty"`
}

// ApproveReleaseInput is the payload for POST /control/v2/bizruntime/release-requests/{id}/approve.
type ApproveReleaseInput struct {
	DecisionNote      string   `json:"decision_note,omitempty"`
	ReleaseNotes      string   `json:"release_notes,omitempty"`
	ConfirmHighRisk   bool     `json:"confirm_high_risk,omitempty"`
	ConfirmBreaking   bool     `json:"confirm_breaking,omitempty"`
	EmergencyOverride bool     `json:"emergency_override,omitempty"`
	OverrideReason    string   `json:"override_reason,omitempty"`
	CandidateOnly     *bool    `json:"candidate_only,omitempty"`
	CandidateTesters  []string `json:"candidate_testers,omitempty"`
}

// RejectReleaseInput is the payload for POST /control/v2/bizruntime/release-requests/{id}/reject.
type RejectReleaseInput struct {
	DecisionNote string `json:"decision_note"`
}

// RevokeVersionInput is the payload for POST /control/v2/bizruntime/packs/{packId}/versions/{version}/revoke.
type RevokeVersionInput struct {
	Reason string `json:"reason"`
}

// RollbackEnvRequest is the optional payload for POST /control/v2/bizruntime/packs/{packId}/envs/{envId}/rollback.
type RollbackEnvRequest struct {
	TargetVersion string `json:"target_version,omitempty"`
}

// ReleaseRequestFilter filters release requests for a tenant.
type ReleaseRequestFilter struct {
	TenantID string
	Status   string
	PackID   string
	EnvID    string
}

// ReleaseAuditFilter filters append-only release audit events for a tenant.
type ReleaseAuditFilter struct {
	TenantID string
	PackID   string
	Limit    int
}

// ReleaseApprovalStore persists biz_release_requests and append-only biz_release_audit_events.
type ReleaseApprovalStore interface {
	CreateReleaseRequest(ctx context.Context, req ReleaseRequest) error
	GetReleaseRequest(ctx context.Context, tenantID, id string) (*ReleaseRequest, error)
	UpdateReleaseRequest(ctx context.Context, req ReleaseRequest) error
	ListReleaseRequests(ctx context.Context, filter ReleaseRequestFilter) ([]ReleaseRequest, error)
	SupersedePendingRequests(ctx context.Context, tenantID, packID, envID, exceptID string, reviewedAt time.Time) error
	CancelPendingRequestsForVersion(ctx context.Context, tenantID, packID, version, reason string, reviewedAt time.Time) error
	AppendReleaseAudit(ctx context.Context, ev ReleaseAuditEvent) error
	ListReleaseAudits(ctx context.Context, filter ReleaseAuditFilter) ([]ReleaseAuditEvent, error)
}

func newReleaseRequestID() string {
	var buf [12]byte
	_, _ = rand.Read(buf[:])
	return "rel_" + hex.EncodeToString(buf[:])
}

func newReleaseAuditID() string {
	var buf [12]byte
	_, _ = rand.Read(buf[:])
	return "raud_" + hex.EncodeToString(buf[:])
}

func normalizeVersionStatus(s string) string {
	if s == "" {
		return VersionStatusUploaded
	}
	return s
}
