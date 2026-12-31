package bizruntime

import (
	"context"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
)

// PackEnvConfig stores per-(tenant_id, pack_id, env_id) upstream endpoint and encrypted auth credentials.
type PackEnvConfig struct {
	TenantID             string                      `json:"tenant_id"`
	PackID               string                      `json:"pack_id"`
	EnvID                string                      `json:"env_id"`
	EnvClass             string                      `json:"env_class"`
	BaseURL              string                      `json:"base_url"`
	AllowedHosts         []string                    `json:"allowed_hosts"`
	AuthMode             string                      `json:"auth_mode"`
	OAuthDiscoveryURL    string                      `json:"oauth_discovery_url"`
	OAuthClientID        string                      `json:"oauth_client_id"`
	OAuthClientSecretEnv *security.EncryptedEnvelope `json:"oauth_client_secret_env,omitempty"`
	AuthHeaderName       string                      `json:"auth_header_name"`
	AuthPrefix           string                      `json:"auth_prefix"`
	TenantSecretEnv      *security.EncryptedEnvelope `json:"tenant_secret_env,omitempty"`
	PermissionKeysPath   string                      `json:"permission_keys_path"`
	ContextDefaults      map[string]string           `json:"context_defaults"`
	UpdatedBy            string                      `json:"updated_by"`
	UpdatedAt            time.Time                   `json:"updated_at"`
}

// PackEnvConfigView is the secret-free control-plane DTO for a single pack environment.
type PackEnvConfigView struct {
	PackID             string            `json:"pack_id"`
	EnvID              string            `json:"env_id"`
	EnvClass           string            `json:"env_class"`
	BaseURL            string            `json:"base_url"`
	AllowedHosts       []string          `json:"allowed_hosts"`
	AuthMode           string            `json:"auth_mode"`
	OAuthDiscoveryURL  string            `json:"oauth_discovery_url"`
	OAuthClientID      string            `json:"oauth_client_id"`
	HasClientSecret    bool              `json:"has_client_secret"`
	AuthHeaderName     string            `json:"auth_header_name"`
	AuthPrefix         string            `json:"auth_prefix"`
	HasTenantSecret    bool              `json:"has_tenant_secret"`
	PermissionKeysPath string            `json:"permission_keys_path"`
	ContextDefaults    map[string]string `json:"context_defaults"`
	UpdatedBy          string            `json:"updated_by"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

// View returns a secret-free projection of PackEnvConfig.
func (c PackEnvConfig) View() PackEnvConfigView {
	hosts := append([]string(nil), c.AllowedHosts...)
	if hosts == nil {
		hosts = []string{}
	}
	defaults := make(map[string]string, len(c.ContextDefaults))
	for k, v := range c.ContextDefaults {
		defaults[k] = v
	}
	mode := c.AuthMode
	if mode == "" {
		mode = AuthModeOAuth21
	}
	return PackEnvConfigView{
		PackID:             c.PackID,
		EnvID:              c.EnvID,
		EnvClass:           c.EnvClass,
		BaseURL:            c.BaseURL,
		AllowedHosts:       hosts,
		AuthMode:           mode,
		OAuthDiscoveryURL:  c.OAuthDiscoveryURL,
		OAuthClientID:      c.OAuthClientID,
		HasClientSecret:    c.OAuthClientSecretEnv != nil && c.OAuthClientSecretEnv.Ciphertext != "",
		AuthHeaderName:     c.AuthHeaderName,
		AuthPrefix:         c.AuthPrefix,
		HasTenantSecret:    c.TenantSecretEnv != nil && c.TenantSecretEnv.Ciphertext != "",
		PermissionKeysPath: c.PermissionKeysPath,
		ContextDefaults:    defaults,
		UpdatedBy:          c.UpdatedBy,
		UpdatedAt:          c.UpdatedAt,
	}
}

// SavePackEnvRequest is the HTTP payload for PUT /control/v2/bizruntime/packs/{packId}/envs/{envId}.
type SavePackEnvRequest struct {
	EnvClass           string            `json:"env_class,omitempty"`
	BaseURL            string            `json:"base_url"`
	AllowedHosts       []string          `json:"allowed_hosts,omitempty"`
	AuthMode           string            `json:"auth_mode,omitempty"`
	OAuthDiscoveryURL  string            `json:"oauth_discovery_url,omitempty"`
	OAuthClientID      string            `json:"oauth_client_id,omitempty"`
	OAuthClientSecret  string            `json:"oauth_client_secret,omitempty"`
	AuthHeaderName     string            `json:"auth_header_name,omitempty"`
	AuthPrefix         string            `json:"auth_prefix,omitempty"`
	TenantSecret       string            `json:"tenant_secret,omitempty"`
	PermissionKeysPath string            `json:"permission_keys_path,omitempty"`
	ContextDefaults    map[string]string `json:"context_defaults,omitempty"`
	// Trap field: tenants must never enable allow_private_net in prod.
	AllowPrivateNet bool `json:"allow_private_net,omitempty"`
}

// PackEnvRelease tracks the active, previous, and optional candidate versions for one (tenant, pack, env).
type PackEnvRelease struct {
	TenantID             string    `json:"tenant_id,omitempty"`
	PackID               string    `json:"pack_id"`
	EnvID                string    `json:"env_id"`
	EnvClass             string    `json:"env_class"`
	ActiveVersion        string    `json:"active_version"`
	PrevVersion          string    `json:"prev_version"`
	CandidateVersion     string    `json:"candidate_version"`
	CandidateTesters     []string  `json:"candidate_testers"`
	ReleaseNotes         string    `json:"release_notes"`
	BreakingAcknowledged bool      `json:"breaking_acknowledged"`
	UpdatedBy            string    `json:"updated_by"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// DeployEnvRequest triggers a version release to a specific environment slot.
type DeployEnvRequest struct {
	Version          string   `json:"version"`
	EnvClass         string   `json:"env_class,omitempty"`
	CandidateOnly    bool     `json:"candidate_only,omitempty"`
	CandidateTesters []string `json:"candidate_testers,omitempty"`
	ReleaseNotes     string   `json:"release_notes,omitempty"`
	ConfirmBreaking  bool     `json:"confirm_breaking,omitempty"`
}

// PackEnvOverview combines environment configuration and active release state for one environment.
type PackEnvOverview struct {
	EnvID    string            `json:"env_id"`
	EnvClass string            `json:"env_class"`
	Config   PackEnvConfigView `json:"config"`
	Release  PackEnvRelease    `json:"release"`
}

// MultiEnvStore persists per-(tenant_id, pack_id, env_id) configurations and release slots.
type MultiEnvStore interface {
	GetPackEnvConfig(ctx context.Context, tenantID, packID, envID string) (*PackEnvConfig, error)
	SavePackEnvConfig(ctx context.Context, cfg PackEnvConfig) error
	ListPackEnvConfigs(ctx context.Context, tenantID, packID string) ([]PackEnvConfig, error)

	GetPackEnvRelease(ctx context.Context, tenantID, packID, envID string) (*PackEnvRelease, error)
	SavePackEnvRelease(ctx context.Context, rel PackEnvRelease) error
	ListPackEnvReleases(ctx context.Context, tenantID, packID string) ([]PackEnvRelease, error)
}
