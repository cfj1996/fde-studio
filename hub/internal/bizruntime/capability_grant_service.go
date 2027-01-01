package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
)

// CapabilityGrantService manages zero-source contract stubs, cross-pack capability
// grants, and safe non-production preview proxy execution.
type CapabilityGrantService struct {
	stores *Stores
	packs  *PackService
	cipher *security.EnvelopeCipher
	now    func() time.Time
}

// NewCapabilityGrantService constructs a CapabilityGrantService.
func NewCapabilityGrantService(stores *Stores, packs *PackService, cipher *security.EnvelopeCipher, now func() time.Time) *CapabilityGrantService {
	if now == nil {
		now = time.Now
	}
	return &CapabilityGrantService{
		stores: stores,
		packs:  packs,
		cipher: cipher,
		now:    now,
	}
}

// GetContractStub loads a verified non-revoked pack version and returns its zero-source contract stub.
func (s *CapabilityGrantService) GetContractStub(ctx context.Context, tenantID, packID, version string) (*flowlang.CapabilityPackageStub, error) {
	if s == nil || s.packs == nil {
		return nil, fmt.Errorf("%w: pack service not configured", ErrInvalidInput)
	}
	if anyBlank(tenantID, packID, version) {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	resolved, err := s.packs.GetVerifiedVersion(ctx, tenantID, packID, version)
	if err != nil {
		return nil, err
	}
	stub, err := bizpack.BuildPackContractStub(resolved.Pack, resolved.BundleSHA256)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return stub, nil
}

// ListGrants lists capability grants matching filter.
func (s *CapabilityGrantService) ListGrants(ctx context.Context, filter CapabilityGrantFilter) ([]CapabilityGrant, error) {
	if s == nil || s.stores == nil || s.stores.CapabilityGrants == nil {
		return []CapabilityGrant{}, nil
	}
	if anyBlank(filter.TenantID) {
		return nil, fmt.Errorf("%w: tenant_id is required", ErrInvalidInput)
	}
	items, err := s.stores.CapabilityGrants.ListGrants(ctx, filter)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []CapabilityGrant{}
	}
	return items, nil
}

// CreateGrant validates explicit export allowlists (forbidding wildcards), verifies the
// provider pack exists and is not revoked, persists the grant, and writes a governance audit event.
func (s *CapabilityGrantService) CreateGrant(ctx context.Context, tenantID string, in CreateCapabilityGrantInput, actor string) (*CapabilityGrant, error) {
	if s == nil || s.stores == nil || s.stores.CapabilityGrants == nil || s.stores.Packs == nil {
		return nil, fmt.Errorf("%w: capability grant store not configured", ErrInvalidInput)
	}
	consumerID := strings.TrimSpace(in.ConsumerPackID)
	providerID := strings.TrimSpace(in.ProviderPackID)
	providerVer := strings.TrimSpace(in.ProviderVersion)
	actor = strings.TrimSpace(actor)
	if anyBlank(tenantID, consumerID, providerID, actor) {
		return nil, fmt.Errorf("%w: tenant_id, consumer_pack_id, provider_pack_id, and actor are required", ErrInvalidInput)
	}

	allowed := NormalizeStringSlice(in.AllowedExports)
	if len(allowed) == 0 {
		return nil, fmt.Errorf("%w: allowed_exports must contain at least one explicit export key", ErrInvalidInput)
	}
	for _, exp := range allowed {
		if exp == "*" || strings.Contains(exp, "*") {
			return nil, fmt.Errorf("%w: wildcard export %q is forbidden; list explicit export keys", ErrInvalidInput, exp)
		}
	}

	if err := s.verifyProviderPackAvailable(ctx, tenantID, providerID, providerVer); err != nil {
		return nil, err
	}

	now := s.now().UTC()
	grant := CapabilityGrant{
		ID:              newCapabilityGrantID(),
		TenantID:        tenantID,
		ConsumerPackID:  consumerID,
		ProviderPackID:  providerID,
		ProviderVersion: providerVer,
		AllowedExports:  allowed,
		GrantedBy:       actor,
		GrantedAt:       now,
	}
	if err := s.stores.CapabilityGrants.CreateGrant(ctx, grant); err != nil {
		return nil, err
	}
	s.appendGovernanceAudit(ctx, ReleaseAuditEvent{
		TenantID: tenantID,
		PackID:   providerID,
		Version:  providerVer,
		Action:   ReleaseAuditCapabilityGrant,
		Actor:    actor,
		Detail: map[string]any{
			"grant_id":         grant.ID,
			"consumer_pack_id": consumerID,
			"provider_pack_id": providerID,
			"allowed_exports":  allowed,
		},
		CreatedAt: now,
	})
	return &grant, nil
}

// RevokeGrant marks a grant revoked and writes an append-only capability_revoke audit event.
func (s *CapabilityGrantService) RevokeGrant(ctx context.Context, tenantID, id, reason, actor string) (*CapabilityGrant, error) {
	if s == nil || s.stores == nil || s.stores.CapabilityGrants == nil {
		return nil, fmt.Errorf("%w: capability grant store not configured", ErrInvalidInput)
	}
	id = strings.TrimSpace(id)
	actor = strings.TrimSpace(actor)
	if anyBlank(tenantID, id, actor) {
		return nil, fmt.Errorf("%w: tenant_id, id, and actor are required", ErrInvalidInput)
	}
	existing, err := s.stores.CapabilityGrants.GetGrant(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	reason = strings.TrimSpace(reason)
	if err := s.stores.CapabilityGrants.RevokeGrant(ctx, tenantID, id, actor, reason, now); err != nil {
		return nil, err
	}
	s.appendGovernanceAudit(ctx, ReleaseAuditEvent{
		TenantID: tenantID,
		PackID:   existing.ProviderPackID,
		Version:  existing.ProviderVersion,
		Action:   ReleaseAuditCapabilityRevoke,
		Actor:    actor,
		Detail: map[string]any{
			"grant_id":         existing.ID,
			"consumer_pack_id": existing.ConsumerPackID,
			"provider_pack_id": existing.ProviderPackID,
			"reason":           reason,
		},
		CreatedAt: now,
	})
	return s.stores.CapabilityGrants.GetGrant(ctx, tenantID, id)
}

// CheckGrant verifies an active non-revoked capability grant authorizes (consumer, provider, exportKey).
func (s *CapabilityGrantService) CheckGrant(ctx context.Context, tenantID, consumerPackID, providerPackID, exportKey string) (*CapabilityGrant, error) {
	if s == nil || s.stores == nil || s.stores.CapabilityGrants == nil {
		return nil, fmt.Errorf("%w: capability grant store unavailable", ErrCapabilityNotGranted)
	}
	consumerPackID = strings.TrimSpace(consumerPackID)
	providerPackID = strings.TrimSpace(providerPackID)
	if anyBlank(tenantID, consumerPackID, providerPackID) {
		return nil, fmt.Errorf("%w: consumer_pack_id and provider_pack_id are required", ErrCapabilityNotGranted)
	}
	grants, err := s.stores.CapabilityGrants.ListGrants(ctx, CapabilityGrantFilter{
		TenantID:       tenantID,
		ConsumerPackID: consumerPackID,
		ProviderPackID: providerPackID,
		IncludeRevoked: false,
	})
	if err != nil {
		return nil, err
	}
	for i := range grants {
		if grantAllowsExport(grants[i], exportKey) {
			g := grants[i]
			return &g, nil
		}
	}
	return nil, fmt.Errorf("%w: consumer %q lacks active grant for %s/%s", ErrCapabilityNotGranted, consumerPackID, providerPackID, strings.TrimSpace(exportKey))
}

// PreviewCapability executes an authorized read-only provider capability flow server-side
// in test or staging environments only (strictly forbidding prod) using the provider's own env config.
func (s *CapabilityGrantService) PreviewCapability(ctx context.Context, tenantID, fdeUserID string, req CapabilityPreviewRequest) (*CapabilityPreviewResponse, error) {
	if s == nil || s.stores == nil || s.packs == nil {
		return nil, fmt.Errorf("%w: capability service not configured", ErrInvalidInput)
	}
	// Hard Guard 1: ONLY "test" or "staging" are permitted; prod or any other env is rejected 403.
	envID := strings.ToLower(strings.TrimSpace(req.EnvID))
	if envID != EnvClassTest && envID != EnvClassStaging {
		return nil, fmt.Errorf("%w: env_id %q is forbidden (only test or staging allowed)", ErrProdPreviewForbidden, req.EnvID)
	}
	consumerID := strings.TrimSpace(req.ConsumerPackID)
	providerID := strings.TrimSpace(req.ProviderPackID)
	exportKey := strings.TrimSpace(req.ExportKey)
	if anyBlank(tenantID, fdeUserID, consumerID, providerID, exportKey) {
		return nil, fmt.Errorf("%w: consumer_pack_id, provider_pack_id, export_key, and env_id are required", ErrInvalidInput)
	}

	// Hard Guard 2: Verify active non-revoked capability grant.
	grant, err := s.CheckGrant(ctx, tenantID, consumerID, providerID, exportKey)
	if err != nil {
		return nil, err
	}

	// Hard Guard 3: Resolve active provider version in env_id (falling back to grant.ProviderVersion).
	providerVer, err := s.resolveProviderVersionForEnv(ctx, tenantID, providerID, envID, grant.ProviderVersion, false)
	if err != nil {
		return nil, err
	}
	resolved, err := s.packs.GetVerifiedVersion(ctx, tenantID, providerID, providerVer)
	if err != nil {
		return nil, err
	}
	if err := s.checkProviderKillSwitch(ctx, tenantID, providerID, exportKey); err != nil {
		return nil, err
	}

	// Hard Guard 4: Verify exportKey exists and points to a strictly read-only .flow (zero commit).
	flowRelPath, err := resolveReadOnlyCapabilityExport(resolved.Pack, exportKey)
	if err != nil {
		return nil, err
	}

	// Hard Guard 5: Execute server-side with provider's OWN non-prod env config and audit.
	baseURL, headers, envVars, err := s.resolveProviderEnvTransport(ctx, tenantID, providerID, envID, false)
	if err != nil {
		return nil, err
	}
	principal := flowlang.Principal{TenantID: tenantID, UserID: fdeUserID}
	runOut, err := s.executeVerifiedProviderFlow(ctx, resolved, flowRelPath, baseURL, headers, envVars, principal, envID, consumerID, exportKey, req.Inputs, 0)
	if err != nil {
		return nil, err
	}
	s.appendGovernanceAudit(ctx, ReleaseAuditEvent{
		TenantID:     tenantID,
		PackID:       providerID,
		Version:      providerVer,
		EnvID:        envID,
		Action:       ReleaseAuditCapabilityPreview,
		Actor:        fdeUserID,
		BundleSHA256: resolved.BundleSHA256,
		Detail: map[string]any{
			"grant_id":         grant.ID,
			"consumer_pack_id": consumerID,
			"provider_pack_id": providerID,
			"export_key":       exportKey,
			"env_id":           envID,
		},
		CreatedAt: s.now().UTC(),
	})
	return &CapabilityPreviewResponse{
		OK:              true,
		ProviderPackID:  providerID,
		ProviderVersion: providerVer,
		ExportKey:       exportKey,
		EnvID:           envID,
		Output:          runOut,
	}, nil
}

func (s *CapabilityGrantService) verifyProviderPackAvailable(ctx context.Context, tenantID, providerID, providerVer string) error {
	if providerVer != "" {
		meta, err := s.stores.Packs.GetVersionMeta(ctx, tenantID, providerID, providerVer)
		if err != nil {
			return err
		}
		if meta.Status == VersionStatusRevoked {
			return fmt.Errorf("%w: %s@%s", ErrVersionRevoked, providerID, providerVer)
		}
		return nil
	}
	summaries, err := s.stores.Packs.ListVersionSummaries(ctx, tenantID, providerID)
	if err != nil {
		return err
	}
	if len(summaries) == 0 {
		return fmt.Errorf("%w: provider pack %q has no uploaded versions", ErrNotFound, providerID)
	}
	for _, sum := range summaries {
		if normalizeVersionStatus(sum.Status) != VersionStatusRevoked {
			return nil
		}
	}
	return fmt.Errorf("%w: all versions of provider pack %q are revoked", ErrVersionRevoked, providerID)
}

func (s *CapabilityGrantService) resolveProviderVersionForEnv(
	ctx context.Context, tenantID, providerID, envID, fallbackVer string, allowLegacyProdSlot bool,
) (string, error) {
	if s.stores.MultiEnv != nil {
		rel, err := s.stores.MultiEnv.GetPackEnvRelease(ctx, tenantID, providerID, envID)
		if err == nil && rel != nil && strings.TrimSpace(rel.ActiveVersion) != "" {
			return strings.TrimSpace(rel.ActiveVersion), nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", err
		}
	}
	if allowLegacyProdSlot && envID == EnvClassProd && s.stores.Packs != nil {
		slot, err := s.stores.Packs.GetSlot(ctx, tenantID, providerID)
		if err == nil && slot != nil && strings.TrimSpace(slot.ProdVersion) != "" {
			return strings.TrimSpace(slot.ProdVersion), nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", err
		}
	}
	if ver := strings.TrimSpace(fallbackVer); ver != "" {
		return ver, nil
	}
	return "", fmt.Errorf("%w: provider %q has no active version in env %q", ErrNoActiveVersion, providerID, envID)
}

func (s *CapabilityGrantService) checkProviderKillSwitch(ctx context.Context, tenantID, providerID, exportKey string) error {
	if s.stores.KillSwitches == nil {
		return nil
	}
	rules, err := s.stores.KillSwitches.ListRules(ctx, tenantID, providerID)
	if err != nil {
		return fmt.Errorf("%w: failed to check kill-switch for %s: %v", ErrForbidden, providerID, err)
	}
	if ResolveKillSwitchMode(rules, exportKey) == engine.KillSwitchDisabled {
		return fmt.Errorf("%w: provider capability %s/%s is kill-switched", ErrForbidden, providerID, exportKey)
	}
	return nil
}

func (s *CapabilityGrantService) resolveProviderEnvTransport(
	ctx context.Context, tenantID, providerID, envID string, allowLegacyProd bool,
) (string, map[string]string, map[string]string, error) {
	headers := map[string]string{}
	envVars := map[string]string{}
	if s.stores.MultiEnv != nil {
		cfg, err := s.stores.MultiEnv.GetPackEnvConfig(ctx, tenantID, providerID, envID)
		if err == nil && cfg != nil {
			baseURL := strings.TrimSpace(cfg.BaseURL)
			if baseURL != "" {
				envVars["base_url"] = baseURL
			}
			for k, v := range cfg.ContextDefaults {
				envVars[k] = v
			}
			if cfg.TenantSecretEnv != nil && s.cipher != nil {
				aad := []byte(tenantID + "|" + providerID + "|" + envID + "|tenant_secret")
				if plain, decErr := s.cipher.Decrypt(cfg.TenantSecretEnv, aad); decErr == nil && len(plain) > 0 {
					hdrName := strings.TrimSpace(cfg.AuthHeaderName)
					if hdrName == "" {
						hdrName = "Authorization"
					}
					val := string(plain)
					if pfx := strings.TrimSpace(cfg.AuthPrefix); pfx != "" {
						val = pfx + " " + val
					}
					headers[hdrName] = val
				}
			}
			return baseURL, headers, envVars, nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", nil, nil, err
		}
	}
	if allowLegacyProd && envID == EnvClassProd && s.stores.EnvConfigs != nil {
		legacy, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, providerID)
		if err == nil && legacy != nil {
			baseURL := strings.TrimSpace(legacy.BaseURL)
			if baseURL != "" {
				envVars["base_url"] = baseURL
			}
			for k, v := range legacy.ContextDefaults {
				envVars[k] = v
			}
			return baseURL, headers, envVars, nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", nil, nil, err
		}
	}
	return "", headers, envVars, nil
}

func (s *CapabilityGrantService) executeVerifiedProviderFlow(
	ctx context.Context,
	resolved *ResolvedPack,
	flowRelPath, baseURL string,
	headers, envVars map[string]string,
	principal flowlang.Principal,
	envID, consumerID, exportKey string,
	inputs map[string]any,
	depth int,
) (any, error) {
	warnPol := flowlang.DefaultCheckPolicy()
	warnPol.TaintPolicy = flowlang.TaintWarn

	childInvoker := newHubCapabilityInvokerWithDepth(s, s.stores, s.packs, s.cipher, principal.TenantID, resolved.Pack.Manifest.ID, envID, principal, s.now, depth+1)
	childCaps, err := childInvoker.ResolveConsumerCapabilities(ctx, resolved.Pack)
	if err != nil {
		return nil, err
	}
	exec, err := NewFlowLangExecutor(resolved.Pack, FlowLangExecConfig{
		BaseURL:           baseURL,
		Headers:           headers,
		AuditStore:        s.stores.Audits,
		Principal:         principal,
		Capabilities:      childCaps,
		CapabilityInvoker: childInvoker,
		CheckPolicy:       &warnPol,
		Meta: map[string]any{
			"pack_id":          resolved.Pack.Manifest.ID,
			"pack_version":     resolved.Version,
			"env_id":           envID,
			"consumer_pack_id": consumerID,
			"export_key":       exportKey,
		},
		Now: s.now,
	})
	if err != nil {
		return nil, err
	}
	compiled, err := exec.CompileFlow(flowRelPath)
	if err != nil {
		return nil, err
	}
	if compiled.Plan() != nil && compiled.Plan().HasCommit {
		return nil, fmt.Errorf("%w: %s/%s contains a commit block", ErrCapabilityExportNotReadOnly, resolved.Pack.Manifest.ID, exportKey)
	}
	runRes, err := exec.ExecuteFlow(ctx, flowRelPath, inputs, envVars)
	if err != nil {
		return nil, err
	}
	return runRes.Output.ToWireAny(), nil
}

func resolveReadOnlyCapabilityExport(p *bizpack.Pack, exportKey string) (string, error) {
	if p == nil {
		return "", fmt.Errorf("%w: provider pack is nil", ErrNotFound)
	}
	exp, ok := p.Manifest.Exports[exportKey]
	if !ok {
		return "", fmt.Errorf("%w: export %q not declared on provider pack %q", ErrNotFound, exportKey, p.Manifest.ID)
	}
	from := strings.TrimSpace(exp.From)
	if !strings.HasSuffix(from, ".flow") {
		return "", fmt.Errorf("%w: export %q (%s) is not a .flow capability", ErrCapabilityExportNotReadOnly, exportKey, from)
	}
	if eff := strings.ToLower(strings.TrimSpace(exp.Effect)); eff != "" && eff != "read" {
		return "", fmt.Errorf("%w: export %q declares effect %q", ErrCapabilityExportNotReadOnly, exportKey, exp.Effect)
	}
	src, exists := p.FlowFiles[from]
	if !exists {
		return "", fmt.Errorf("%w: exported flow file %q missing from provider pack", ErrNotFound, from)
	}
	if ff, diags := flowlang.ParseFlow(from, src); !flowlang.HasErrors(diags) && ff != nil && ff.Flow != nil && ff.Flow.Commit != nil {
		return "", fmt.Errorf("%w: exported flow %q contains a commit block", ErrCapabilityExportNotReadOnly, exportKey)
	}
	return from, nil
}

func (s *CapabilityGrantService) appendGovernanceAudit(ctx context.Context, ev ReleaseAuditEvent) {
	if s == nil || s.stores == nil || s.stores.ReleaseApprovals == nil {
		return
	}
	_ = s.stores.ReleaseApprovals.AppendReleaseAudit(ctx, ev)
}
