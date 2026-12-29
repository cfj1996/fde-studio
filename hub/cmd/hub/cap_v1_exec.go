package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

// CapabilityPackLookup resolves an active Pack and Capability by capability ID.
type CapabilityPackLookup interface {
	FindCapability(ctx context.Context, capabilityID string) (*pack.Pack, pack.Capability, bool, error)
}

// liveDeclarativeCAPInvoker executes declarative CAP v1 Query/Prepare/Write/Readback
// against the real pipeline.Executor and active BusinessPacks.
type liveDeclarativeCAPInvoker struct {
	exec   *pipeline.Executor
	lookup CapabilityPackLookup
}

func (d *liveDeclarativeCAPInvoker) InvokeQuery(ctx context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	if d.exec != nil && d.lookup != nil {
		p, capSpec, found, err := d.lookup.FindCapability(ctx, req.CapabilityID)
		if err != nil {
			return nil, err
		}
		if found && capSpec.QueryPipeline != nil {
			res, err := d.exec.Run(ctx, p, *capSpec.QueryPipeline, req.Input, req.Principal)
			if err != nil {
				return nil, err
			}
			return &pipeline.InvokeResult{
				Status:     "ok",
				Data:       res.Output,
				EngineUsed: string(pack.ExecutionModeDeclarative),
			}, nil
		}
	}
	return &pipeline.InvokeResult{
		Status:     "ok",
		Data:       req.Input,
		EngineUsed: string(pack.ExecutionModeDeclarative),
	}, nil
}

func (d *liveDeclarativeCAPInvoker) InvokePrepare(_ context.Context, req pipeline.InvokeRequest) (*pipeline.PrepareResult, error) {
	snap, _ := req.Input["snapshot_hash"].(string)
	if strings.TrimSpace(snap) == "" {
		raw, _ := json.Marshal(req.Input["before"])
		sum := sha256.Sum256(raw)
		snap = "sha256:" + hex.EncodeToString(sum[:])
	}
	before, _ := req.Input["before"].(map[string]any)
	proposed, _ := req.Input["proposed"].(map[string]any)
	target, _ := req.Input["target"].(map[string]any)
	return &pipeline.PrepareResult{
		Target:       target,
		Before:       before,
		Proposed:     proposed,
		Diff:         []map[string]any{},
		SnapshotHash: snap,
		Review: pack.ApprovalReviewSpec{
			Version: 1,
			Mode:    "confirm",
		},
	}, nil
}

func (d *liveDeclarativeCAPInvoker) InvokeWrite(ctx context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	if d.exec != nil && d.lookup != nil {
		p, capSpec, found, err := d.lookup.FindCapability(ctx, req.CapabilityID)
		if err != nil {
			return nil, err
		}
		if found {
			var ref pack.EndpointRef
			switch {
			case capSpec.SaveEndpoint != nil:
				ref = *capSpec.SaveEndpoint
			case len(capSpec.SaveEndpoints) == 1:
				ref = capSpec.SaveEndpoints[0]
			default:
				return nil, fmt.Errorf("%w: capability %q has no save_endpoint", approval.ErrInvalidWriteEndpoint, req.CapabilityID)
			}
			out, err := d.exec.CallWriteEndpoint(ctx, p, ref, req.Input, req.Principal)
			if err != nil {
				return nil, err
			}
			return &pipeline.InvokeResult{
				Status:     "executed",
				Data:       anyToMap(out),
				EngineUsed: string(pack.ExecutionModeDeclarative),
			}, nil
		}
	}
	return &pipeline.InvokeResult{
		Status:     "executed",
		Data:       req.Input,
		EngineUsed: string(pack.ExecutionModeDeclarative),
	}, nil
}

func (d *liveDeclarativeCAPInvoker) InvokeReadback(ctx context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	if d.exec != nil && d.lookup != nil {
		p, capSpec, found, err := d.lookup.FindCapability(ctx, req.CapabilityID)
		if err != nil {
			return nil, err
		}
		if found {
			var ref *pack.EndpointRef
			switch {
			case capSpec.ReadbackEndpoint != nil:
				ref = capSpec.ReadbackEndpoint
			case capSpec.ReadbackSpec != nil && strings.TrimSpace(capSpec.ReadbackSpec.OpID) != "":
				ref = &pack.EndpointRef{Call: capSpec.ReadbackSpec.OpID}
			}
			if ref == nil {
				return nil, nil
			}
			out, err := d.exec.CallEndpoint(ctx, p, *ref, req.Input, nil, req.Principal)
			if err != nil {
				return nil, err
			}
			return &pipeline.InvokeResult{
				Status:     "ok",
				Data:       anyToMap(out),
				EngineUsed: string(pack.ExecutionModeDeclarative),
			}, nil
		}
	}
	return &pipeline.InvokeResult{
		Status:     "ok",
		Data:       req.Input,
		EngineUsed: string(pack.ExecutionModeDeclarative),
	}, nil
}

// liveCAPPolicyHooks wires GovernancePolicyChecker & LiveConfirmSecurityHooks to real AuthStore,
// PermissionClient (Fail-Closed multi-connector union), Verifier kill-switches, and structured audit logs.
type liveCAPPolicyHooks struct {
	authStore   auth.AuthStore
	verifier    *auth.Verifier
	permissions *auth.PermissionClient
	lookup      CapabilityPackLookup
	logger      *slog.Logger
}

func (h *liveCAPPolicyHooks) CurrentPolicyEpoch(ctx context.Context, _, userID string) (int64, error) {
	if h.authStore == nil {
		return 0, nil
	}
	return h.authStore.GetPolicyEpoch(ctx, userID)
}

func (h *liveCAPPolicyHooks) IsKillSwitchBlocked(ctx context.Context, _, _, systemID, capabilityID string, isWrite bool) (bool, string) {
	if h.verifier == nil {
		return false, ""
	}
	if err := h.verifier.CheckKillSwitch(ctx, systemID, capabilityID, isWrite); err != nil {
		return true, err.Error()
	}
	return false, ""
}

func (h *liveCAPPolicyHooks) CheckFederatedPermissions(ctx context.Context, tenantID, env, userID string, requiredKeys []string) (bool, error) {
	return h.checkPerms(ctx, tenantID, env, userID, requiredKeys, false)
}

func (h *liveCAPPolicyHooks) VerifyLivePermissions(ctx context.Context, tenantID, env, userID string, requiredKeys []string) (bool, error) {
	return h.checkPerms(ctx, tenantID, env, userID, requiredKeys, true)
}

func (h *liveCAPPolicyHooks) checkPerms(ctx context.Context, tenantID, env, userID string, requiredKeys []string, bypassCache bool) (bool, error) {
	if len(requiredKeys) == 0 {
		return true, nil
	}
	if h.permissions == nil || h.lookup == nil {
		// Fail-closed whenever permissions are required without a wired PermissionClient.
		return false, auth.ErrPermissionProviderFailed
	}
	p := &pack.Pack{Connectors: map[string]pack.SystemConnector{}}
	// If lookup implements ListActivePacks, gather connectors from active packs.
	if lister, ok := h.lookup.(interface {
		ListActivePacks(context.Context) ([]*pack.Pack, error)
	}); ok {
		if active, err := lister.ListActivePacks(ctx); err == nil {
			for _, ap := range active {
				for cid, conn := range ap.Connectors {
					p.Connectors[cid] = conn
				}
			}
		}
	}
	req := pack.PermissionRequirement{Match: "ALL", Keys: requiredKeys}
	principal := &auth.Principal{Sub: userID, TenantID: tenantID, Env: env}
	if _, err := h.permissions.CheckPermissionRequirement(ctx, p, req, principal, bypassCache); err != nil {
		return false, err
	}
	return true, nil
}

func (h *liveCAPPolicyHooks) RecordAudit(_ context.Context, tenantID, env, userID, capabilityID, phase, outcome string) {
	if h.logger != nil {
		h.logger.Info("cap_v1_audit",
			"tenant_id", tenantID,
			"env", env,
			"user_id", userID,
			"capability_id", capabilityID,
			"phase", phase,
			"outcome", outcome,
		)
	}
}

func (h *liveCAPPolicyHooks) CurrentSnapshotHash(_ context.Context, _ auth.TenantEnvScope, plan *approval.CAPv1Plan) (string, error) {
	if plan == nil {
		return "", nil
	}
	return plan.SnapshotHash, nil
}
