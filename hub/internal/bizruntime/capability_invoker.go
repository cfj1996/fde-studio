package bizruntime

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/flowlang"
)

const maxCapabilityCallDepth = 4

// HubCapabilityInvoker implements flowlang.CapabilityInvoker for server-side cross-pack
// capability execution inside Hub with grant, revocation, kill-switch, and read-only enforcement.
type HubCapabilityInvoker struct {
	grants         *CapabilityGrantService
	stores         *Stores
	packs          *PackService
	cipher         *security.EnvelopeCipher
	tenantID       string
	consumerPackID string
	envID          string
	principal      flowlang.Principal
	now            func() time.Time
	depth          int
}

var _ flowlang.CapabilityInvoker = (*HubCapabilityInvoker)(nil)

// NewHubCapabilityInvoker constructs a server-side CapabilityInvoker scoped to one consumer pack run.
func NewHubCapabilityInvoker(
	grants *CapabilityGrantService,
	stores *Stores,
	packs *PackService,
	cipher *security.EnvelopeCipher,
	tenantID, consumerPackID, envID string,
	principal flowlang.Principal,
	now func() time.Time,
) *HubCapabilityInvoker {
	return newHubCapabilityInvokerWithDepth(grants, stores, packs, cipher, tenantID, consumerPackID, envID, principal, now, 0)
}

func newHubCapabilityInvokerWithDepth(
	grants *CapabilityGrantService,
	stores *Stores,
	packs *PackService,
	cipher *security.EnvelopeCipher,
	tenantID, consumerPackID, envID string,
	principal flowlang.Principal,
	now func() time.Time,
	depth int,
) *HubCapabilityInvoker {
	if now == nil {
		now = time.Now
	}
	if grants == nil && stores != nil && packs != nil {
		grants = NewCapabilityGrantService(stores, packs, cipher, now)
	}
	if strings.TrimSpace(envID) == "" {
		envID = EnvClassProd
	}
	return &HubCapabilityInvoker{
		grants:         grants,
		stores:         stores,
		packs:          packs,
		cipher:         cipher,
		tenantID:       strings.TrimSpace(tenantID),
		consumerPackID: strings.TrimSpace(consumerPackID),
		envID:          strings.ToLower(strings.TrimSpace(envID)),
		principal:      principal,
		now:            now,
		depth:          depth,
	}
}

// InvokeCapability executes an authorized read-only provider capability flow server-side
// in an isolated FlowLangExecutor using the provider pack's own environment configuration.
func (inv *HubCapabilityInvoker) InvokeCapability(ctx context.Context, pkg, exportKey string, inputs map[string]any) (any, error) {
	if inv == nil || inv.grants == nil || inv.packs == nil || inv.stores == nil {
		return nil, fmt.Errorf("%w: hub capability invoker not configured", ErrCapabilityNotGranted)
	}
	if inv.depth >= maxCapabilityCallDepth {
		return nil, fmt.Errorf("%w: cross-pack capability call depth exceeds %d", ErrForbidden, maxCapabilityCallDepth)
	}
	providerID := strings.TrimSpace(pkg)
	exportKey = strings.TrimSpace(exportKey)

	// 1. Check active non-revoked capability grant.
	grant, err := inv.grants.CheckGrant(ctx, inv.tenantID, inv.consumerPackID, providerID, exportKey)
	if err != nil {
		return nil, err
	}

	// 2. Resolve active verified provider pack in the same environment.
	fallbackVer := ""
	if inv.envID != EnvClassProd {
		fallbackVer = grant.ProviderVersion
	}
	providerVer, err := inv.grants.resolveProviderVersionForEnv(ctx, inv.tenantID, providerID, inv.envID, fallbackVer, true)
	if err != nil {
		return nil, err
	}
	resolved, err := inv.packs.GetVerifiedVersion(ctx, inv.tenantID, providerID, providerVer)
	if err != nil {
		return nil, err
	}

	// 3. Reject kill-switched providers.
	if err := inv.grants.checkProviderKillSwitch(ctx, inv.tenantID, providerID, exportKey); err != nil {
		return nil, err
	}

	// 4. Enforce read-only exported flow contract (zero commit).
	flowRelPath, err := resolveReadOnlyCapabilityExport(resolved.Pack, exportKey)
	if err != nil {
		return nil, err
	}

	// 5. Execute in isolated FlowLangExecutor using provider's OWN env config (BaseURL + credentials).
	baseURL, headers, envVars, err := inv.grants.resolveProviderEnvTransport(ctx, inv.tenantID, providerID, inv.envID, true)
	if err != nil {
		return nil, err
	}
	return inv.grants.executeVerifiedProviderFlow(
		ctx, resolved, flowRelPath, baseURL, headers, envVars,
		inv.principal, inv.envID, inv.consumerPackID, exportKey, inputs, inv.depth,
	)
}

// ResolveConsumerCapabilities returns zero-source capability stubs for all mode: capability
// dependencies of consumerPack, preferring embedded verified stubs and resolving any
// remaining stubs from active provider packs in inv.envID.
func (inv *HubCapabilityInvoker) ResolveConsumerCapabilities(
	ctx context.Context, consumerPack *bizpack.Pack,
) (map[string]flowlang.CapabilityPackageStub, error) {
	if consumerPack == nil {
		return nil, nil
	}
	out := make(map[string]flowlang.CapabilityPackageStub)
	if len(consumerPack.CapabilityStubs) > 0 {
		maps.Copy(out, consumerPack.CapabilityStubs)
	}
	if inv == nil || inv.grants == nil || inv.packs == nil {
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}
	for pkgName, dep := range consumerPack.Manifest.Dependencies {
		if dep.Mode != bizpack.DependencyModeCapability {
			continue
		}
		if _, exists := out[pkgName]; exists {
			continue
		}
		ver, err := inv.grants.resolveProviderVersionForEnv(ctx, inv.tenantID, pkgName, inv.envID, dep.Version, true)
		if err != nil {
			continue
		}
		stub, err := inv.grants.GetContractStub(ctx, inv.tenantID, pkgName, ver)
		if err != nil || stub == nil {
			continue
		}
		out[pkgName] = *stub
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// verifyProdCapabilityDependencies enforces that every mode: capability dependency of a
// consumer pack targeting prod has:
//  1. An active non-revoked provider version in prod matching pack.lock bundle_sha256 (when locked);
//  2. An active non-revoked capability grant for (consumer, provider) in the tenant.
func (s *ReleaseApprovalService) verifyProdCapabilityDependencies(ctx context.Context, tenantID, consumerPackID, version string) error {
	if s == nil || s.packs == nil || s.stores == nil {
		return nil
	}
	resolved, err := s.packs.GetVerifiedVersion(ctx, tenantID, consumerPackID, version)
	if err != nil {
		return err
	}
	var capDeps []string
	for pkgName, dep := range resolved.Pack.Manifest.Dependencies {
		if dep.Mode == bizpack.DependencyModeCapability {
			capDeps = append(capDeps, pkgName)
		}
	}
	if len(capDeps) == 0 {
		return nil
	}
	sort.Strings(capDeps)

	for _, providerID := range capDeps {
		prodVer := s.currentActiveVersion(ctx, tenantID, providerID, EnvClassProd)
		if prodVer == "" {
			return fmt.Errorf("%w: provider %q has no active version in prod", ErrCapabilityDepUnsatisfied, providerID)
		}
		meta, err := s.stores.Packs.GetVersionMeta(ctx, tenantID, providerID, prodVer)
		if err != nil {
			return fmt.Errorf("%w: provider %s@%s metadata lookup failed: %v", ErrCapabilityDepUnsatisfied, providerID, prodVer, err)
		}
		if normalizeVersionStatus(meta.Status) == VersionStatusRevoked {
			return fmt.Errorf("%w: provider %s@%s in prod is revoked", ErrCapabilityDepUnsatisfied, providerID, prodVer)
		}
		if resolved.Pack.Lock != nil {
			if locked, ok := resolved.Pack.Lock.Packages[providerID]; ok && strings.TrimSpace(locked.BundleSHA256) != "" {
				if normalizeSHA256Digest(meta.BundleSHA256) != normalizeSHA256Digest(locked.BundleSHA256) {
					return fmt.Errorf("%w: provider %s@%s prod bundle_sha256 %s does not match pack.lock %s",
						ErrCapabilityDepUnsatisfied, providerID, prodVer, meta.BundleSHA256, locked.BundleSHA256)
				}
			}
		}
		if s.stores.CapabilityGrants == nil {
			return fmt.Errorf("%w: capability grant store unavailable for %s -> %s", ErrCapabilityDepUnsatisfied, consumerPackID, providerID)
		}
		grants, err := s.stores.CapabilityGrants.ListGrants(ctx, CapabilityGrantFilter{
			TenantID:       tenantID,
			ConsumerPackID: consumerPackID,
			ProviderPackID: providerID,
			IncludeRevoked: false,
		})
		if err != nil {
			return fmt.Errorf("%w: check capability grant for %s -> %s: %v", ErrCapabilityDepUnsatisfied, consumerPackID, providerID, err)
		}
		hasActiveGrant := false
		for _, g := range grants {
			if grantAllowsExport(g, "") {
				hasActiveGrant = true
				break
			}
		}
		if !hasActiveGrant {
			return fmt.Errorf("%w: tenant lacks active capability grant from %q to %q", ErrCapabilityDepUnsatisfied, consumerPackID, providerID)
		}
	}
	return nil
}
