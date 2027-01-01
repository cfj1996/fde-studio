package bizruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const (
	ReleaseAuditCapabilityGrant   = "capability_grant"
	ReleaseAuditCapabilityRevoke  = "capability_revoke"
	ReleaseAuditCapabilityPreview = "capability_preview"
)

var (
	ErrCapabilityNotGranted        = errors.New("bizruntime: capability is not granted")
	ErrProdPreviewForbidden        = errors.New("bizruntime: capability preview is forbidden in prod environment")
	ErrCapabilityDepUnsatisfied    = errors.New("bizruntime: capability dependency is unsatisfied for prod release")
	ErrCapabilityExportNotReadOnly = errors.New("bizruntime: capability export must be a read-only flow")
)

// CapabilityGrant authorizes a consumer pack to invoke specific exported read-only
// capability flows from a provider pack within the same tenant.
type CapabilityGrant struct {
	ID              string     `json:"id"`
	TenantID        string     `json:"tenant_id"`
	ConsumerPackID  string     `json:"consumer_pack_id"`
	ProviderPackID  string     `json:"provider_pack_id"`
	ProviderVersion string     `json:"provider_version,omitempty"`
	AllowedExports  []string   `json:"allowed_exports"`
	GrantedBy       string     `json:"granted_by"`
	GrantedAt       time.Time  `json:"granted_at"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	RevokedBy       string     `json:"revoked_by,omitempty"`
	RevokedReason   string     `json:"revoked_reason,omitempty"`
}

// CapabilityGrantFilter filters capability grants for a tenant.
type CapabilityGrantFilter struct {
	TenantID       string
	ConsumerPackID string
	ProviderPackID string
	IncludeRevoked bool
}

// CreateCapabilityGrantInput is the request payload for POST /control/v2/bizruntime/capability-grants.
type CreateCapabilityGrantInput struct {
	ConsumerPackID  string   `json:"consumer_pack_id"`
	ProviderPackID  string   `json:"provider_pack_id"`
	ProviderVersion string   `json:"provider_version,omitempty"`
	AllowedExports  []string `json:"allowed_exports"`
}

// RevokeCapabilityGrantInput is the optional payload for DELETE /control/v2/bizruntime/capability-grants/{id}.
type RevokeCapabilityGrantInput struct {
	Reason string `json:"reason,omitempty"`
}

// CapabilityPreviewRequest is the payload for POST /api/v2/bizruntime/capability-preview.
type CapabilityPreviewRequest struct {
	ConsumerPackID string         `json:"consumer_pack_id"`
	ProviderPackID string         `json:"provider_pack_id"`
	ExportKey      string         `json:"export_key"`
	EnvID          string         `json:"env_id"`
	Inputs         map[string]any `json:"inputs"`
}

// CapabilityPreviewResponse is the response returned by POST /api/v2/bizruntime/capability-preview.
type CapabilityPreviewResponse struct {
	OK              bool   `json:"ok"`
	ProviderPackID  string `json:"provider_pack_id"`
	ProviderVersion string `json:"provider_version"`
	ExportKey       string `json:"export_key"`
	EnvID           string `json:"env_id"`
	Output          any    `json:"output"`
}

// CapabilityGrantStore persists tenant-scoped cross-pack capability authorization grants.
type CapabilityGrantStore interface {
	CreateGrant(ctx context.Context, grant CapabilityGrant) error
	GetGrant(ctx context.Context, tenantID, id string) (*CapabilityGrant, error)
	ListGrants(ctx context.Context, filter CapabilityGrantFilter) ([]CapabilityGrant, error)
	RevokeGrant(ctx context.Context, tenantID, id, actor, reason string, revokedAt time.Time) error
}

func newCapabilityGrantID() string {
	var buf [12]byte
	_, _ = rand.Read(buf[:])
	return "cgrant_" + hex.EncodeToString(buf[:])
}

func grantAllowsExport(grant CapabilityGrant, exportKey string) bool {
	if grant.RevokedAt != nil || len(grant.AllowedExports) == 0 {
		return false
	}
	target := strings.TrimSpace(exportKey)
	if target == "" {
		return true
	}
	for _, allowed := range grant.AllowedExports {
		exp := strings.TrimSpace(allowed)
		if exp == "" || strings.Contains(exp, "*") {
			continue
		}
		if exp == target {
			return true
		}
	}
	return false
}

func normalizeSHA256Digest(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.TrimPrefix(s, "sha256:")
}
