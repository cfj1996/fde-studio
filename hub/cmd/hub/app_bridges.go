package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/mcp"
	"github.com/cfj1996/fde-studio/hub/internal/notify"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

// pipelineWriteExecutor bridges pipeline.Executor to approval.WriteExecutor,
// invoking cap.SaveEndpoint via WriteCallSpec (never blindly dumping payload into both query and body)
// and cap.ReadbackEndpoint through the allowlisted, resilient, No-Token-Passthrough pipeline executor.
type pipelineWriteExecutor struct {
	exec *pipeline.Executor
}

func (w *pipelineWriteExecutor) ExecuteWrite(
	ctx context.Context,
	p *pack.Pack,
	cap pack.Capability,
	payload map[string]any,
	principal *auth.Principal,
) (map[string]any, error) {
	var ref pack.EndpointRef
	switch {
	case cap.SaveEndpoint != nil:
		ref = *cap.SaveEndpoint
	case len(cap.SaveEndpoints) == 1:
		ref = cap.SaveEndpoints[0]
	default:
		return nil, fmt.Errorf("%w: capability %q has no single save_endpoint", approval.ErrInvalidWriteEndpoint, cap.ID)
	}
	res, err := w.exec.CallWriteEndpoint(ctx, p, ref, payload, principal)
	if err != nil {
		return nil, err
	}
	return anyToMap(res), nil
}

func (w *pipelineWriteExecutor) ExecuteReadback(
	ctx context.Context,
	p *pack.Pack,
	cap pack.Capability,
	payload map[string]any,
	principal *auth.Principal,
) (map[string]any, error) {
	if cap.ReadbackEndpoint == nil {
		return nil, nil
	}
	res, err := w.exec.CallEndpoint(ctx, p, *cap.ReadbackEndpoint, payload, nil, principal)
	if err != nil {
		return nil, err
	}
	return anyToMap(res), nil
}

func anyToMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"result": v}
}

// packStoreRegistryBridge unifies control.PackStore, mcp.PackRegistry, approval.PackProvider,
// and notify.PackLookup so pack installs and rollbacks immediately reflect across all subsystems.
type packStoreRegistryBridge struct {
	store control.PackStore
}

func newPackStoreRegistryBridge(store control.PackStore) *packStoreRegistryBridge {
	if store == nil {
		store = control.NewInMemoryPackStore()
	}
	return &packStoreRegistryBridge{store: store}
}

func (b *packStoreRegistryBridge) InstallPack(ctx context.Context, p *pack.Pack, installedBy string, activate bool) (*control.InstalledPackRecord, error) {
	return b.store.InstallPack(ctx, p, installedBy, activate)
}

func (b *packStoreRegistryBridge) RollbackPack(ctx context.Context, packID, targetVersion string) (*control.InstalledPackRecord, error) {
	return b.store.RollbackPack(ctx, packID, targetVersion)
}

func (b *packStoreRegistryBridge) GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error) {
	p, err := b.store.GetPack(ctx, packID, packVersion)
	if err != nil {
		if errors.Is(err, control.ErrPackNotFound) || errors.Is(err, control.ErrPackVersionNotFound) {
			return nil, fmt.Errorf("%w: %v", mcp.ErrPackNotFound, err)
		}
		return nil, err
	}
	return p, nil
}

func (b *packStoreRegistryBridge) GetActivePack(ctx context.Context, packID string) (*pack.Pack, error) {
	p, err := b.store.GetActivePack(ctx, packID)
	if err != nil {
		if errors.Is(err, control.ErrPackNotFound) || errors.Is(err, control.ErrPackVersionNotFound) {
			return nil, fmt.Errorf("%w: %v", mcp.ErrPackNotFound, err)
		}
		return nil, err
	}
	return p, nil
}

func (b *packStoreRegistryBridge) ListPacks(ctx context.Context) ([]control.PackSummary, error) {
	return b.store.ListPacks(ctx)
}

func (b *packStoreRegistryBridge) ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error) {
	p, err := b.store.ResolvePackVersion(ctx, packID, semverRange)
	if err != nil {
		if errors.Is(err, control.ErrPackNotFound) || errors.Is(err, control.ErrPackVersionNotFound) {
			return nil, fmt.Errorf("%w: %v", mcp.ErrPackNotFound, err)
		}
		return nil, err
	}
	return p, nil
}

func (b *packStoreRegistryBridge) ValidateDependencyGraph(ctx context.Context, candidate *pack.Pack) error {
	return b.store.ValidateDependencyGraph(ctx, candidate)
}

func (b *packStoreRegistryBridge) ListActivePacks(ctx context.Context) ([]*pack.Pack, error) {
	summaries, err := b.store.ListPacks(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].PackID < summaries[j].PackID
	})
	out := make([]*pack.Pack, 0, len(summaries))
	for _, s := range summaries {
		p, err := b.store.GetActivePack(ctx, s.PackID)
		if err != nil || p == nil {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func (b *packStoreRegistryBridge) FindCapability(ctx context.Context, capabilityID string) (*pack.Pack, pack.Capability, bool, error) {
	activePacks, err := b.ListActivePacks(ctx)
	if err != nil {
		return nil, pack.Capability{}, false, err
	}
	for _, p := range activePacks {
		if capSpec, ok := p.Capabilities[capabilityID]; ok {
			if capSpec.ID == "" {
				capSpec.ID = capabilityID
			}
			return p, capSpec, true, nil
		}
	}
	return nil, pack.Capability{}, false, nil
}

// chainSecretResolver checks the live KMS-backed EncryptedSecretResolver first and falls back
// to an optional StaticSecretResolver (implementing both legacy and tenant+env ScopedSecretResolver).
type chainSecretResolver struct {
	primary  auth.SecretResolver
	fallback auth.SecretResolver
}

func (c *chainSecretResolver) ResolveSecret(ctx context.Context, connectorID string) (string, error) {
	if c.primary != nil {
		if s, err := c.primary.ResolveSecret(ctx, connectorID); err == nil {
			return s, nil
		}
	}
	if c.fallback != nil {
		return c.fallback.ResolveSecret(ctx, connectorID)
	}
	return "", fmt.Errorf("%w: %s", auth.ErrSecretNotFound, connectorID)
}

func (c *chainSecretResolver) ResolveScopedSecret(ctx context.Context, tenantID, env, connectorID string) (string, error) {
	if sp, ok := c.primary.(auth.ScopedSecretResolver); ok {
		if s, err := sp.ResolveScopedSecret(ctx, tenantID, env, connectorID); err == nil {
			return s, nil
		} else if !errors.Is(err, auth.ErrSecretNotFound) {
			return "", err
		}
	}
	if sf, ok := c.fallback.(auth.ScopedSecretResolver); ok {
		return sf.ResolveScopedSecret(ctx, tenantID, env, connectorID)
	}
	return c.ResolveSecret(ctx, connectorID)
}

// loggingChannelDispatcher logs proactive notification cards via the PII-sanitized logger when no external channel is wired.
type loggingChannelDispatcher struct {
	logger *slog.Logger
}

func (d loggingChannelDispatcher) SendCard(_ context.Context, msg notify.NotificationCard) error {
	if d.logger != nil {
		d.logger.Info("proactive notification card dispatched",
			"trigger_id", msg.TriggerID,
			"pack_id", msg.PackID,
			"channel", msg.Channel,
			"workspace_id", msg.WorkspaceID,
			"title", msg.Title,
		)
	}
	return nil
}
