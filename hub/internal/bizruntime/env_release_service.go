package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

var defaultEnvOrder = []struct{ id, cls string }{
	{id: EnvClassTest, cls: EnvClassTest},
	{id: EnvClassStaging, cls: EnvClassStaging},
	{id: EnvClassProd, cls: EnvClassProd},
}

// ReleaseService manages per-(tenant, pack, env) configurations, SemVer/Breaking gates, and deployments.
type ReleaseService struct {
	stores              *Stores
	packs               *PackService
	cipher              *security.EnvelopeCipher
	allowPrivateNonProd bool
	now                 func() time.Time
}

func NewReleaseService(stores *Stores, packs *PackService, cipher *security.EnvelopeCipher, allowPrivateNonProd bool, now func() time.Time) *ReleaseService {
	if now == nil {
		now = time.Now
	}
	return &ReleaseService{
		stores:              stores,
		packs:               packs,
		cipher:              cipher,
		allowPrivateNonProd: allowPrivateNonProd,
		now:                 now,
	}
}

// ListPackEnvs returns test/staging/prod (plus any custom env) configs & active releases for one pack.
func (s *ReleaseService) ListPackEnvs(ctx context.Context, tenantID, packID string) ([]PackEnvOverview, error) {
	if anyBlank(tenantID, packID) {
		return nil, fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	cfgs, err := s.stores.MultiEnv.ListPackEnvConfigs(ctx, tenantID, packID)
	if err != nil {
		return nil, err
	}
	rels, err := s.stores.MultiEnv.ListPackEnvReleases(ctx, tenantID, packID)
	if err != nil {
		return nil, err
	}

	cfgByEnv := make(map[string]PackEnvConfig, len(cfgs))
	for _, c := range cfgs {
		cfgByEnv[c.EnvID] = c
	}
	relByEnv := make(map[string]PackEnvRelease, len(rels))
	for _, r := range rels {
		relByEnv[r.EnvID] = r
	}

	// Fallback hydrate prod from legacy stores if not yet backfilled
	if _, ok := cfgByEnv[EnvClassProd]; !ok && s.stores.EnvConfigs != nil {
		if legacy, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, packID); err == nil && legacy != nil {
			cfgByEnv[EnvClassProd] = PackEnvConfig{
				TenantID: tenantID, PackID: packID, EnvID: EnvClassProd, EnvClass: EnvClassProd,
				BaseURL: legacy.BaseURL, AllowedHosts: legacy.AllowedHosts, AuthMode: AuthModeOAuth21,
				OAuthDiscoveryURL: legacy.OAuthDiscoveryURL, OAuthClientID: legacy.OAuthClientID,
				OAuthClientSecretEnv: legacy.OAuthClientSecretEnv, PermissionKeysPath: legacy.PermissionKeysPath,
				ContextDefaults: legacy.ContextDefaults, UpdatedBy: legacy.UpdatedBy, UpdatedAt: legacy.UpdatedAt,
			}
		}
	}
	if _, ok := relByEnv[EnvClassProd]; !ok && s.stores.Packs != nil {
		if sl, err := s.stores.Packs.GetSlot(ctx, tenantID, packID); err == nil && sl != nil {
			relByEnv[EnvClassProd] = PackEnvRelease{
				TenantID: tenantID, PackID: packID, EnvID: EnvClassProd, EnvClass: EnvClassProd,
				ActiveVersion: sl.ProdVersion, PrevVersion: sl.PrevProdVersion,
				CandidateVersion: sl.CandidateVersion, CandidateTesters: sl.CandidateTesters,
				UpdatedBy: sl.UpdatedBy, UpdatedAt: sl.UpdatedAt,
			}
		}
	}

	seen := map[string]bool{}
	out := make([]PackEnvOverview, 0, len(defaultEnvOrder)+len(cfgByEnv))
	appendEnv := func(envID, fallbackClass string) {
		if seen[envID] {
			return
		}
		seen[envID] = true
		cfg, okC := cfgByEnv[envID]
		if !okC {
			cfg = PackEnvConfig{PackID: packID, EnvID: envID, EnvClass: fallbackClass, AuthMode: AuthModeOAuth21}
		}
		rel, okR := relByEnv[envID]
		if !okR {
			rel = PackEnvRelease{PackID: packID, EnvID: envID, EnvClass: cfg.EnvClass, CandidateTesters: []string{}}
		}
		out = append(out, PackEnvOverview{
			EnvID:    envID,
			EnvClass: cfg.EnvClass,
			Config:   cfg.View(),
			Release:  rel,
		})
	}
	for _, d := range defaultEnvOrder {
		appendEnv(d.id, d.cls)
	}
	for id, c := range cfgByEnv {
		appendEnv(id, c.EnvClass)
	}
	for id, r := range relByEnv {
		appendEnv(id, r.EnvClass)
	}
	return out, nil
}

// SavePackEnvConfig validates SSRF & auth rules, encrypts secrets with AES-256-GCM, and saves per-(tenant, pack, env).
func (s *ReleaseService) SavePackEnvConfig(ctx context.Context, tenantID, packID, rawEnvID string, req SavePackEnvRequest, actor string) (*PackEnvConfigView, error) {
	if anyBlank(tenantID, packID) {
		return nil, fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	envID, envClass, err := NormalizeEnvIDAndClass(rawEnvID, req.EnvClass)
	if err != nil {
		return nil, err
	}
	// P0 SSRF Hardening: prod NEVER accepts allow_private_net from tenant payload.
	if envClass == EnvClassProd && req.AllowPrivateNet {
		return nil, ErrPrivateNetForbidden
	}
	allowPrivate := envClass != EnvClassProd && s.allowPrivateNonProd
	authMode, err := ValidateAuthMode(req.AuthMode)
	if err != nil {
		return nil, err
	}
	if envClass == EnvClassProd && authMode == AuthModeNone {
		return nil, fmt.Errorf("%w: prod environment requires authentication (oauth2_1, tenant_secret, or custom_header)", ErrInvalidInput)
	}
	if err := validateEndpointURL(req.BaseURL, allowPrivate, "base_url"); err != nil {
		return nil, err
	}
	if authMode == AuthModeOAuth21 {
		if strings.TrimSpace(req.OAuthDiscoveryURL) == "" || strings.TrimSpace(req.OAuthClientID) == "" {
			return nil, fmt.Errorf("%w: oauth_discovery_url and oauth_client_id are required for oauth2_1", ErrInvalidInput)
		}
		if err := validateEndpointURL(req.OAuthDiscoveryURL, allowPrivate, "oauth_discovery_url"); err != nil {
			return nil, err
		}
	}
	if (authMode == AuthModeTenantSecret || authMode == AuthModeCustomHeader) && strings.TrimSpace(req.AuthHeaderName) == "" {
		req.AuthHeaderName = "Authorization"
	}

	existing, _ := s.stores.MultiEnv.GetPackEnvConfig(ctx, tenantID, packID, envID)
	var oauthSecEnv, tenantSecEnv *security.EncryptedEnvelope
	if existing != nil {
		oauthSecEnv = existing.OAuthClientSecretEnv
		tenantSecEnv = existing.TenantSecretEnv
	}
	if sec := strings.TrimSpace(req.OAuthClientSecret); sec != "" && s.cipher != nil {
		env, err := s.cipher.Encrypt([]byte(sec), []byte(tenantID+"|"+packID+"|"+envID+"|oauth_client_secret"))
		if err != nil {
			return nil, fmt.Errorf("bizruntime: encrypt oauth_client_secret: %w", err)
		}
		oauthSecEnv = env
	}
	if sec := strings.TrimSpace(req.TenantSecret); sec != "" && s.cipher != nil {
		env, err := s.cipher.Encrypt([]byte(sec), []byte(tenantID+"|"+packID+"|"+envID+"|tenant_secret"))
		if err != nil {
			return nil, fmt.Errorf("bizruntime: encrypt tenant_secret: %w", err)
		}
		tenantSecEnv = env
	}

	cfg := PackEnvConfig{
		TenantID: tenantID, PackID: packID, EnvID: envID, EnvClass: envClass,
		BaseURL: strings.TrimSpace(req.BaseURL), AllowedHosts: nonNilSlice(req.AllowedHosts),
		AuthMode: authMode, OAuthDiscoveryURL: strings.TrimSpace(req.OAuthDiscoveryURL),
		OAuthClientID: strings.TrimSpace(req.OAuthClientID), OAuthClientSecretEnv: oauthSecEnv,
		AuthHeaderName: strings.TrimSpace(req.AuthHeaderName), AuthPrefix: strings.TrimSpace(req.AuthPrefix),
		TenantSecretEnv: tenantSecEnv, PermissionKeysPath: strings.TrimSpace(req.PermissionKeysPath),
		ContextDefaults: nonNilMap(req.ContextDefaults), UpdatedBy: actor, UpdatedAt: s.now().UTC(),
	}
	if err := s.stores.MultiEnv.SavePackEnvConfig(ctx, cfg); err != nil {
		return nil, err
	}
	// Keep legacy prod table in sync for existing runtime/OAuth flows
	if envID == EnvClassProd && s.stores.EnvConfigs != nil && authMode == AuthModeOAuth21 {
		_ = s.stores.EnvConfigs.SaveEnvConfig(ctx, ProdEnvConfig{
			TenantID: tenantID, PackID: packID, BaseURL: cfg.BaseURL, AllowedHosts: cfg.AllowedHosts,
			OAuthDiscoveryURL: cfg.OAuthDiscoveryURL, OAuthClientID: cfg.OAuthClientID,
			OAuthClientSecretEnv: cfg.OAuthClientSecretEnv, PermissionKeysPath: cfg.PermissionKeysPath,
			ContextDefaults: cfg.ContextDefaults, AllowPrivateNet: false, UpdatedBy: actor, UpdatedAt: cfg.UpdatedAt,
		})
	}
	view := cfg.View()
	return &view, nil
}

// DeployToEnv enforces SemVer & Breaking Change gates and updates the target environment release slot.
func (s *ReleaseService) DeployToEnv(ctx context.Context, tenantID, packID, rawEnvID string, req DeployEnvRequest, actor string) (*PackEnvRelease, error) {
	if anyBlank(tenantID, packID, req.Version) {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	envID, envClass, err := NormalizeEnvIDAndClass(rawEnvID, req.EnvClass)
	if err != nil {
		return nil, err
	}
	ver := strings.TrimSpace(req.Version)
	if _, err := ParseSemVer(ver); err != nil {
		return nil, err
	}
	if envClass == EnvClassProd && IsPrerelease(ver) {
		return nil, ErrPrereleaseForbiddenInProd
	}
	if _, err := s.stores.Packs.GetVersion(ctx, tenantID, packID, ver); err != nil {
		return nil, err
	}

	cur, err := s.stores.MultiEnv.GetPackEnvRelease(ctx, tenantID, packID, envID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if cur == nil {
		cur = &PackEnvRelease{TenantID: tenantID, PackID: packID, EnvID: envID, EnvClass: envClass, CandidateTesters: []string{}}
	}

	// Automatic Breaking Change gate against currently active version in this environment
	breakingAck := false
	if cur.ActiveVersion != "" && cur.ActiveVersion != ver && !req.CandidateOnly {
		changes, diffErr := s.packs.DiffVersions(ctx, tenantID, packID, cur.ActiveVersion, ver)
		if diffErr == nil {
			var breaking []bizpack.DiffChange
			for _, ch := range changes {
				if ch.Breaking {
					breaking = append(breaking, ch)
				}
			}
			if len(breaking) > 0 {
				if !req.ConfirmBreaking {
					return nil, &BreakingChangeGateError{
						FromVersion: cur.ActiveVersion, ToVersion: ver, Changes: breaking,
					}
				}
				breakingAck = true
			}
		}
	}

	now := s.now().UTC()
	cur.EnvClass = envClass
	cur.ReleaseNotes = strings.TrimSpace(req.ReleaseNotes)
	cur.UpdatedBy = actor
	cur.UpdatedAt = now
	if req.CandidateOnly {
		cur.CandidateVersion = ver
		cur.CandidateTesters = nonNilSlice(req.CandidateTesters)
	} else {
		if cur.ActiveVersion != "" && cur.ActiveVersion != ver {
			cur.PrevVersion = cur.ActiveVersion
		}
		cur.ActiveVersion = ver
		cur.BreakingAcknowledged = breakingAck
		if cur.CandidateVersion == ver {
			cur.CandidateVersion = ""
		}
	}
	if err := s.stores.MultiEnv.SavePackEnvRelease(ctx, *cur); err != nil {
		return nil, err
	}
	if envID == EnvClassProd && s.stores.Packs != nil {
		_ = s.stores.Packs.SaveSlot(ctx, TenantPackSlot{
			TenantID: tenantID, PackID: packID, ProdVersion: cur.ActiveVersion,
			PrevProdVersion: cur.PrevVersion, CandidateVersion: cur.CandidateVersion,
			CandidateTesters: cur.CandidateTesters, UpdatedBy: actor, UpdatedAt: now,
		})
	}
	return cur, nil
}

// RollbackEnv reverts envID back to its previous active version.
func (s *ReleaseService) RollbackEnv(ctx context.Context, tenantID, packID, rawEnvID, actor string) (*PackEnvRelease, error) {
	envID, _, err := NormalizeEnvIDAndClass(rawEnvID, "")
	if err != nil {
		return nil, err
	}
	cur, err := s.stores.MultiEnv.GetPackEnvRelease(ctx, tenantID, packID, envID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cur.PrevVersion) == "" {
		return nil, ErrNoPreviousVersion
	}
	now := s.now().UTC()
	cur.ActiveVersion, cur.PrevVersion = cur.PrevVersion, cur.ActiveVersion
	cur.UpdatedBy = actor
	cur.UpdatedAt = now
	if err := s.stores.MultiEnv.SavePackEnvRelease(ctx, *cur); err != nil {
		return nil, err
	}
	if envID == EnvClassProd && s.stores.Packs != nil {
		_ = s.stores.Packs.SaveSlot(ctx, TenantPackSlot{
			TenantID: tenantID, PackID: packID, ProdVersion: cur.ActiveVersion,
			PrevProdVersion: cur.PrevVersion, CandidateVersion: cur.CandidateVersion,
			CandidateTesters: cur.CandidateTesters, UpdatedBy: actor, UpdatedAt: now,
		})
	}
	return cur, nil
}
