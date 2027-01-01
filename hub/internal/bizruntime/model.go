package bizruntime

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// Domain sentinel errors for BizPack v0.2 runtime and control plane.
var (
	ErrNotFound               = errors.New("bizruntime: not found")
	ErrVersionImmutable       = errors.New("bizruntime: pack version is immutable")
	ErrNoActiveVersion        = errors.New("bizruntime: no active pack version")
	ErrNoPreviousVersion      = errors.New("bizruntime: no previous production version")
	ErrStateConsumed          = errors.New("bizruntime: oauth state already consumed")
	ErrStateExpired           = errors.New("bizruntime: oauth state expired")
	ErrDraftRevisionConflict  = errors.New("bizruntime: draft revision conflict")
	ErrManualTokenForbidden   = errors.New("bizruntime: manual employee token is forbidden in production")
	ErrOAuthReconnectRequired = errors.New("bizruntime: oauth reconnect required")
	ErrIssuerMismatch         = errors.New("bizruntime: oauth issuer mismatch")
	ErrCSRFStateMismatch      = errors.New("bizruntime: oauth csrf state mismatch")
	ErrInvalidInput           = errors.New("bizruntime: invalid input")
)

const (
	SlotProd      = "prod"
	SlotCandidate = "candidate"

	BindingStatusActive  = "active"
	BindingStatusRevoked = "revoked"
	BindingStatusExpired = "expired"

	KillSwitchSourceManual    = "manual"
	KillSwitchSourceDriftAuto = "drift_auto"
)

var forbiddenManualTokenKeys = map[string]struct{}{
	"manual_token":  {},
	"access_token":  {},
	"bearer_token":  {},
	"refresh_token": {},
	"static_token":  {},
	"api_token":     {},
	"auth_header":   {},
	"authorization": {},
	"token":         {},
}

// PackVersionRecord stores an immutable verified .fdepack archive for a tenant.
type PackVersionRecord struct {
	TenantID      string                     `json:"tenant_id"`
	PackID        string                     `json:"pack_id"`
	Version       string                     `json:"version"`
	ArchiveBytes  []byte                     `json:"-"`
	BundleSHA256  string                     `json:"bundle_sha256"`
	SecurityEpoch int                        `json:"security_epoch"`
	Manifest      bizpack.ArchiveManifest    `json:"manifest"`
	Attestation   bizpack.ArchiveAttestation `json:"attestation"`
	ReleaseNotes  string                     `json:"release_notes,omitempty"`
	Prerelease    bool                       `json:"prerelease"`
	Status        string                     `json:"status"`
	RevokedAt     *time.Time                 `json:"revoked_at,omitempty"`
	RevokedBy     string                     `json:"revoked_by,omitempty"`
	RevokedReason string                     `json:"revoked_reason,omitempty"`
	UploadedBy    string                     `json:"uploaded_by"`
	UploadedAt    time.Time                  `json:"uploaded_at"`
}

// PackVersionSummary is the public control-plane summary of an uploaded pack version.
type PackVersionSummary struct {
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

// Summary projects a PackVersionRecord into its public metadata summary.
func (r PackVersionRecord) Summary() PackVersionSummary {
	return PackVersionSummary{
		PackID:        r.PackID,
		Version:       r.Version,
		BundleSHA256:  r.BundleSHA256,
		SecurityEpoch: r.SecurityEpoch,
		ReleaseNotes:  r.ReleaseNotes,
		Prerelease:    r.Prerelease || IsPrerelease(r.Version),
		Status:        normalizeVersionStatus(r.Status),
		RevokedAt:     r.RevokedAt,
		RevokedBy:     r.RevokedBy,
		RevokedReason: r.RevokedReason,
		UploadedBy:    r.UploadedBy,
		UploadedAt:    r.UploadedAt,
	}
}

// TenantPackSlot holds the prod/candidate version routing pointers for one (tenant, pack).
type TenantPackSlot struct {
	TenantID         string    `json:"tenant_id,omitempty"`
	PackID           string    `json:"pack_id"`
	ProdVersion      string    `json:"prod_version"`
	PrevProdVersion  string    `json:"prev_prod_version"`
	CandidateVersion string    `json:"candidate_version"`
	CandidateTesters []string  `json:"candidate_testers"`
	UpdatedBy        string    `json:"updated_by"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ProdEnvConfig stores per-tenant production upstream & OAuth 2.1 configuration.
// Client secrets are stored exclusively as AES-256-GCM EncryptedEnvelope values.
type ProdEnvConfig struct {
	TenantID             string                      `json:"tenant_id"`
	PackID               string                      `json:"pack_id"`
	BaseURL              string                      `json:"base_url"`
	AllowedHosts         []string                    `json:"allowed_hosts"`
	OAuthDiscoveryURL    string                      `json:"oauth_discovery_url"`
	OAuthClientID        string                      `json:"oauth_client_id"`
	OAuthClientSecretEnv *security.EncryptedEnvelope `json:"oauth_client_secret_env,omitempty"`
	PermissionKeysPath   string                      `json:"permission_keys_path"`
	ContextDefaults      map[string]string           `json:"context_defaults"`
	AllowPrivateNet      bool                        `json:"allow_private_net"`
	UpdatedBy            string                      `json:"updated_by"`
	UpdatedAt            time.Time                   `json:"updated_at"`
}

// ProdEnvConfigView is the masked control-plane response for production environment settings.
type ProdEnvConfigView struct {
	PackID             string            `json:"pack_id"`
	BaseURL            string            `json:"base_url"`
	AllowedHosts       []string          `json:"allowed_hosts"`
	OAuthDiscoveryURL  string            `json:"oauth_discovery_url"`
	OAuthClientID      string            `json:"oauth_client_id"`
	HasClientSecret    bool              `json:"has_client_secret"`
	PermissionKeysPath string            `json:"permission_keys_path"`
	ContextDefaults    map[string]string `json:"context_defaults"`
	AllowPrivateNet    bool              `json:"allow_private_net"`
	UpdatedBy          string            `json:"updated_by"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

// View returns a secret-free projection of ProdEnvConfig.
func (c ProdEnvConfig) View() ProdEnvConfigView {
	hosts := append([]string(nil), c.AllowedHosts...)
	if hosts == nil {
		hosts = []string{}
	}
	defaults := make(map[string]string, len(c.ContextDefaults))
	for k, v := range c.ContextDefaults {
		defaults[k] = v
	}
	return ProdEnvConfigView{
		PackID:             c.PackID,
		BaseURL:            c.BaseURL,
		AllowedHosts:       hosts,
		OAuthDiscoveryURL:  c.OAuthDiscoveryURL,
		OAuthClientID:      c.OAuthClientID,
		HasClientSecret:    c.OAuthClientSecretEnv != nil && c.OAuthClientSecretEnv.Ciphertext != "",
		PermissionKeysPath: c.PermissionKeysPath,
		ContextDefaults:    defaults,
		AllowPrivateNet:    c.AllowPrivateNet,
		UpdatedBy:          c.UpdatedBy,
		UpdatedAt:          c.UpdatedAt,
	}
}

// ProdEnvConfigInput is the request payload for updating production environment settings.
type ProdEnvConfigInput struct {
	BaseURL            string            `json:"base_url"`
	AllowedHosts       []string          `json:"allowed_hosts"`
	OAuthDiscoveryURL  string            `json:"oauth_discovery_url"`
	OAuthClientID      string            `json:"oauth_client_id"`
	OAuthClientSecret  string            `json:"oauth_client_secret,omitempty"`
	PermissionKeysPath string            `json:"permission_keys_path"`
	ContextDefaults    map[string]string `json:"context_defaults,omitempty"`
	AllowPrivateNet    bool              `json:"allow_private_net,omitempty"`

	// Explicit trap fields so JSON decoding rejects forbidden manual employee tokens.
	ManualToken string `json:"manual_token,omitempty"`
	AccessToken string `json:"access_token,omitempty"`
	BearerToken string `json:"bearer_token,omitempty"`
	Token       string `json:"token,omitempty"`
	AuthHeader  string `json:"auth_header,omitempty"`
}

// OAuthStateRecord tracks a single-use OAuth 2.1 PKCE authorization state.
type OAuthStateRecord struct {
	StateHash       string                     `json:"state_hash"`
	TenantID        string                     `json:"tenant_id"`
	FDEUserID       string                     `json:"fde_user_id"`
	PackID          string                     `json:"pack_id"`
	CodeVerifierEnv security.EncryptedEnvelope `json:"code_verifier_env"`
	RedirectURI     string                     `json:"redirect_uri"`
	Issuer          string                     `json:"issuer"`
	Resource        string                     `json:"resource"`
	ExpiresAt       time.Time                  `json:"expires_at"`
	ConsumedAt      *time.Time                 `json:"consumed_at,omitempty"`
}

// EmployeeOAuthBinding stores an employee's encrypted OAuth 2.1 tokens for one pack.
type EmployeeOAuthBinding struct {
	TenantID        string                      `json:"tenant_id"`
	FDEUserID       string                      `json:"fde_user_id"`
	PackID          string                      `json:"pack_id"`
	UpstreamUserID  string                      `json:"upstream_user_id"`
	Issuer          string                      `json:"issuer"`
	Resource        string                      `json:"resource"`
	AccessTokenEnv  *security.EncryptedEnvelope `json:"access_token_env,omitempty"`
	RefreshTokenEnv *security.EncryptedEnvelope `json:"refresh_token_env,omitempty"`
	ExpiresAt       time.Time                   `json:"expires_at"`
	Status          string                      `json:"status"`
	UpdatedAt       time.Time                   `json:"updated_at"`
}

// EmployeeOAuthBindingView is the secret-free status view of an employee OAuth binding.
type EmployeeOAuthBindingView struct {
	PackID         string    `json:"pack_id"`
	FDEUserID      string    `json:"fde_user_id"`
	UpstreamUserID string    `json:"upstream_user_id"`
	Issuer         string    `json:"issuer"`
	Resource       string    `json:"resource"`
	ExpiresAt      time.Time `json:"expires_at"`
	Status         string    `json:"status"`
	Connected      bool      `json:"connected"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// View returns a token-free status projection of EmployeeOAuthBinding.
func (b EmployeeOAuthBinding) View() EmployeeOAuthBindingView {
	return EmployeeOAuthBindingView{
		PackID:         b.PackID,
		FDEUserID:      b.FDEUserID,
		UpstreamUserID: b.UpstreamUserID,
		Issuer:         b.Issuer,
		Resource:       b.Resource,
		ExpiresAt:      b.ExpiresAt,
		Status:         b.Status,
		Connected:      b.Status == BindingStatusActive && b.AccessTokenEnv != nil,
		UpdatedAt:      b.UpdatedAt,
	}
}

// KillSwitchRule controls runtime availability at pack level (op_id == "") or operation level.
type KillSwitchRule struct {
	TenantID  string                `json:"tenant_id,omitempty"`
	PackID    string                `json:"pack_id"`
	OpID      string                `json:"op_id"`
	Mode      engine.KillSwitchMode `json:"mode"`
	Source    string                `json:"source"`
	Reason    string                `json:"reason"`
	UpdatedBy string                `json:"updated_by"`
	UpdatedAt time.Time             `json:"updated_at"`
}

// SessionDraftRecord persists an engine.SessionPlanDraft with optimistic revision control.
type SessionDraftRecord struct {
	TenantID    string                  `json:"tenant_id"`
	DraftID     string                  `json:"draft_id"`
	FDEUserID   string                  `json:"fde_user_id"`
	PackID      string                  `json:"pack_id"`
	PackVersion string                  `json:"pack_version"`
	Revision    int64                   `json:"revision"`
	Draft       engine.SessionPlanDraft `json:"draft"`
	UpdatedAt   time.Time               `json:"updated_at"`
}

// BizAuditRecord represents one immutable row in biz_audit_events.
type BizAuditRecord struct {
	AuditID          string                `json:"audit_id"`
	Kind             engine.AuditEventKind `json:"kind"`
	CreatedAt        time.Time             `json:"created_at"`
	TenantID         string                `json:"tenant_id"`
	FDEUserID        string                `json:"fde_user_id"`
	UpstreamUserID   string                `json:"upstream_user_id"`
	SessionID        string                `json:"session_id"`
	PackID           string                `json:"pack_id"`
	PackVersion      string                `json:"pack_version"`
	PackDigest       string                `json:"pack_digest"`
	PolicyEpoch      int64                 `json:"policy_epoch"`
	DraftID          string                `json:"draft_id"`
	ConfirmTokenID   string                `json:"confirm_token_id"`
	OpID             string                `json:"op_id"`
	StepID           string                `json:"step_id"`
	IdempotencyKey   string                `json:"idempotency_key"`
	SanitizedInput   map[string]any        `json:"sanitized_input"`
	Status           string                `json:"status"`
	ReadbackVerified *bool                 `json:"readback_verified,omitempty"`
	ErrorMessage     string                `json:"error_message,omitempty"`
}

// AuditQuery filters immutable audit records for a single tenant.
type AuditQuery struct {
	TenantID       string
	PackID         string
	FDEUserID      string
	OpID           string
	Kind           engine.AuditEventKind
	ConfirmTokenID string
	Limit          int
	Offset         int
}

// AuditRecordFromEngine converts an engine.AuditEvent into a persistable BizAuditRecord.
func AuditRecordFromEngine(auditID string, ev engine.AuditEvent) BizAuditRecord {
	if strings.TrimSpace(auditID) == "" {
		auditID = NewAuditID()
	}
	ts := ev.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	var rb *bool
	if ev.ReadbackVerified != nil {
		v := *ev.ReadbackVerified
		rb = &v
	}
	return BizAuditRecord{
		AuditID:          auditID,
		Kind:             ev.Kind,
		CreatedAt:        ts,
		TenantID:         ev.TenantID,
		FDEUserID:        ev.FDEUserID,
		UpstreamUserID:   ev.UpstreamUserID,
		SessionID:        ev.SessionID,
		PackID:           ev.PackID,
		PackVersion:      ev.PackVersion,
		PackDigest:       ev.PackDigest,
		PolicyEpoch:      ev.PolicyEpoch,
		DraftID:          ev.DraftID,
		ConfirmTokenID:   ev.ConfirmTokenID,
		OpID:             ev.OpID,
		StepID:           ev.StepID,
		IdempotencyKey:   ev.IdempotencyKey,
		SanitizedInput:   ev.SanitizedInput,
		Status:           ev.Status,
		ReadbackVerified: rb,
		ErrorMessage:     ev.ErrorMessage,
	}
}

// NewAuditID generates a unique random identifier for a biz_audit_events row.
func NewAuditID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	return "aud_" + hex.EncodeToString(buf[:])
}

// ResolveRoute selects candidate vs prod version for fdeUserID using slot.
func ResolveRoute(slot *TenantPackSlot, fdeUserID string) (version string, slotName string, err error) {
	if slot == nil {
		return "", "", ErrNoActiveVersion
	}
	uid := strings.TrimSpace(fdeUserID)
	candVer := strings.TrimSpace(slot.CandidateVersion)
	if uid != "" && candVer != "" {
		for _, tester := range slot.CandidateTesters {
			if strings.TrimSpace(tester) == uid {
				return candVer, SlotCandidate, nil
			}
		}
	}
	if prodVer := strings.TrimSpace(slot.ProdVersion); prodVer != "" {
		return prodVer, SlotProd, nil
	}
	return "", "", ErrNoActiveVersion
}

// ResolveKillSwitchMode evaluates kill-switch precedence:
// pack-wide disabled > op-level disabled > pack-wide readonly > op-level readonly > none.
func ResolveKillSwitchMode(rules []KillSwitchRule, opID string) engine.KillSwitchMode {
	var packMode, opMode engine.KillSwitchMode
	for _, r := range rules {
		switch r.OpID {
		case "":
			packMode = r.Mode
		case opID:
			opMode = r.Mode
		}
	}
	if packMode == engine.KillSwitchDisabled || opMode == engine.KillSwitchDisabled {
		return engine.KillSwitchDisabled
	}
	if packMode == engine.KillSwitchReadOnly || opMode == engine.KillSwitchReadOnly {
		return engine.KillSwitchReadOnly
	}
	return engine.KillSwitchNone
}

// RejectManualTokenKeys rejects raw JSON payload maps containing manual employee token keys.
func RejectManualTokenKeys(raw map[string]any) error {
	for k, v := range raw {
		norm := strings.ToLower(strings.TrimSpace(k))
		if _, forbidden := forbiddenManualTokenKeys[norm]; forbidden {
			if s, ok := v.(string); !ok || strings.TrimSpace(s) != "" {
				return fmt.Errorf("%w: field %q is not allowed", ErrManualTokenForbidden, k)
			}
		}
	}
	return nil
}

// ValidateProdEnvInput validates production environment config and rejects manual tokens or unsafe URLs.
func ValidateProdEnvInput(in ProdEnvConfigInput) error {
	if hasManualTokenField(in) {
		return ErrManualTokenForbidden
	}
	for k := range in.ContextDefaults {
		if _, forbidden := forbiddenManualTokenKeys[strings.ToLower(strings.TrimSpace(k))]; forbidden {
			return fmt.Errorf("%w: context_defaults key %q", ErrManualTokenForbidden, k)
		}
	}
	if err := validateEndpointURL(in.BaseURL, in.AllowPrivateNet, "base_url"); err != nil {
		return err
	}
	if strings.TrimSpace(in.OAuthDiscoveryURL) != "" {
		if err := validateEndpointURL(in.OAuthDiscoveryURL, in.AllowPrivateNet, "oauth_discovery_url"); err != nil {
			return err
		}
	}
	if p := strings.TrimSpace(in.PermissionKeysPath); p != "" {
		if !strings.HasPrefix(p, "/") || strings.Contains(p, "://") || strings.Contains(p, "..") || strings.ContainsAny(p, " \t\r\n") {
			return fmt.Errorf("%w: invalid permission_keys_path %q", ErrInvalidInput, p)
		}
	}
	for _, h := range in.AllowedHosts {
		trimmed := strings.TrimSpace(h)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "://") || strings.ContainsAny(trimmed, "/ \t\r\n") {
			return fmt.Errorf("%w: invalid allowed_host %q", ErrInvalidInput, h)
		}
	}
	return nil
}

func hasManualTokenField(in ProdEnvConfigInput) bool {
	return strings.TrimSpace(in.ManualToken) != "" ||
		strings.TrimSpace(in.AccessToken) != "" ||
		strings.TrimSpace(in.BearerToken) != "" ||
		strings.TrimSpace(in.Token) != "" ||
		strings.TrimSpace(in.AuthHeader) != ""
}

func validateEndpointURL(rawURL string, allowPrivate bool, field string) error {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: %s must be a valid URL without credentials", ErrInvalidInput, field)
	}
	scheme := strings.ToLower(u.Scheme)
	if allowPrivate {
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("%w: %s scheme must be http or https", ErrInvalidInput, field)
		}
		return nil
	}
	if scheme != "https" {
		return fmt.Errorf("%w: %s must use https in production", ErrInvalidInput, field)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("%w: %s host %q is forbidden in production", ErrInvalidInput, field, host)
	}
	if ip := net.ParseIP(host); ip != nil && security.IsBlockedIP(ip) {
		return fmt.Errorf("%w: %s private ip %q is forbidden in production", ErrInvalidInput, field, host)
	}
	return nil
}

