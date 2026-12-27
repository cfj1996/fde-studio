package approval

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
)

const (
	defaultPlanTTL      = 24 * time.Hour
	defaultTokenJTITTL  = 1 * time.Hour
	defaultApproveRoute = "SELF_CONFIRM"
)

// WriteExecutor decouples approval execution from internal/pipeline so Wave 3 wires pipeline.Executor directly.
type WriteExecutor interface {
	ExecuteWrite(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error)
	ExecuteReadback(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error)
}

// PackProvider resolves pinned packs by (packID, packVersion) for in-flight Version Pinning (spec §6.3).
type PackProvider interface {
	GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error)
}

// StaticPackProvider is an in-memory PackProvider keyed by packID and packID@version.
type StaticPackProvider struct {
	mu    sync.RWMutex
	packs map[string]*pack.Pack
}

// NewStaticPackProvider creates a StaticPackProvider preloaded with packs.
func NewStaticPackProvider(packs ...*pack.Pack) *StaticPackProvider {
	sp := &StaticPackProvider{packs: make(map[string]*pack.Pack)}
	for _, p := range packs {
		sp.Register(p)
	}
	return sp
}

// Register stores p under both "packID@version" (for pinned lookups) and "packID" (latest fallback).
func (sp *StaticPackProvider) Register(p *pack.Pack) {
	if p == nil || p.Manifest.ID == "" {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if p.Manifest.Version != "" {
		sp.packs[p.Manifest.ID+"@"+p.Manifest.Version] = p
	}
	sp.packs[p.Manifest.ID] = p
}

func (sp *StaticPackProvider) GetPack(_ context.Context, packID, packVersion string) (*pack.Pack, error) {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	if packVersion != "" {
		if p, ok := sp.packs[packID+"@"+packVersion]; ok {
			return p, nil
		}
	}
	if p, ok := sp.packs[packID]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("approval: pack %q (version %q) not found", packID, packVersion)
}

// EngineConfig configures the two-phase human Approval Engine.
type EngineConfig struct {
	Store           ApprovalStore
	WorkspaceBus    *workspace.StateBus
	CEL             *celengine.Engine
	Verifier        *auth.Verifier
	Permissions     *auth.PermissionClient
	Executor        WriteExecutor
	Packs           PackProvider
	Sanitizer       *security.Sanitizer
	ApprovalBaseURL string
	DefaultPlanTTL  time.Duration
	TokenJTITTL     time.Duration
}

// StageRequest requests staging a workspace draft into a version-pinned ChangePlan.
type StageRequest struct {
	Pack              *pack.Pack
	WorkspaceID       string
	CapabilityID      string
	Actor             *auth.Principal
	BusinessObjectKey string
	TraceID           string
	TTL               time.Duration
}

// Engine orchestrates deterministic CEL guardrails, frozen snapshot Diff, out-of-band human confirmation,
// mandatory bypass-cache permission re-checks, at-most-once single-endpoint writes, readback reconciliation,
// non-idempotent manual_review object locks, and PII-sanitized immutable audit logging.
type Engine struct {
	store           ApprovalStore
	wsBus           *workspace.StateBus
	cel             *celengine.Engine
	verifier        *auth.Verifier
	permissions     *auth.PermissionClient
	executor        WriteExecutor
	packs           PackProvider
	sanitizer       *security.Sanitizer
	approvalBaseURL string
	defaultPlanTTL  time.Duration
	tokenJTITTL     time.Duration
	now             func() time.Time
}

// NewEngine constructs an Approval Engine.
func NewEngine(cfg EngineConfig) (*Engine, error) {
	if cfg.WorkspaceBus == nil {
		return nil, errors.New("approval: WorkspaceBus is required")
	}
	if cfg.CEL == nil {
		eng, err := celengine.NewEngine()
		if err != nil {
			return nil, err
		}
		cfg.CEL = eng
	}
	if cfg.Store == nil {
		cfg.Store = NewInMemoryApprovalStore()
	}
	if cfg.Sanitizer == nil {
		cfg.Sanitizer = security.NewSanitizer()
	}
	if cfg.DefaultPlanTTL <= 0 {
		cfg.DefaultPlanTTL = defaultPlanTTL
	}
	if cfg.TokenJTITTL <= 0 {
		cfg.TokenJTITTL = defaultTokenJTITTL
	}
	if cfg.ApprovalBaseURL == "" {
		cfg.ApprovalBaseURL = "/approvals"
	}
	return &Engine{
		store:           cfg.Store,
		wsBus:           cfg.WorkspaceBus,
		cel:             cfg.CEL,
		verifier:        cfg.Verifier,
		permissions:     cfg.Permissions,
		executor:        cfg.Executor,
		packs:           cfg.Packs,
		sanitizer:       cfg.Sanitizer,
		approvalBaseURL: strings.TrimRight(cfg.ApprovalBaseURL, "/"),
		defaultPlanTTL:  cfg.DefaultPlanTTL,
		tokenJTITTL:     cfg.TokenJTITTL,
		now:             time.Now,
	}, nil
}

// StageFromWorkspace validates workspace ownership & namespace, checks business_object_key locks,
// enforces the single-write-endpoint rule, runs deterministic CEL business hard guardrails FIRST,
// computes BaseSnapshot vs DataModel Diff, evaluates ApprovalRouteExpr, pins PackVersion + SurfaceVersion,
// and persists a frozen read-only ChangePlan.
func (e *Engine) StageFromWorkspace(ctx context.Context, req StageRequest) (*ChangePlan, error) {
	if req.Actor == nil || strings.TrimSpace(req.Actor.Sub) == "" {
		return nil, fmt.Errorf("%w: actor principal is required", ErrForbidden)
	}
	if strings.TrimSpace(req.WorkspaceID) == "" || strings.TrimSpace(req.CapabilityID) == "" {
		return nil, fmt.Errorf("%w: workspace_id and capability_id are required", ErrInvalidRequest)
	}

	var expectedNS string
	if req.Pack != nil {
		expectedNS = req.Pack.Manifest.Namespace
	}
	ws, err := e.wsBus.Get(ctx, req.WorkspaceID, req.Actor.Sub, expectedNS)
	if err != nil {
		return nil, err
	}
	if ws.Status == workspace.StatusArchived {
		return nil, workspace.ErrWorkspaceArchived
	}

	p := req.Pack
	if p == nil {
		if e.packs == nil {
			return nil, fmt.Errorf("%w: pack provider not configured", ErrInvalidRequest)
		}
		p, err = e.packs.GetPack(ctx, ws.PackID, ws.PackVersion)
		if err != nil {
			return nil, err
		}
		if ws.Namespace != p.Manifest.Namespace {
			return nil, fmt.Errorf("%w: workspace namespace %q != pack namespace %q", workspace.ErrNamespaceViolation, ws.Namespace, p.Manifest.Namespace)
		}
	}

	cap, ok := p.Capabilities[req.CapabilityID]
	if !ok {
		return nil, fmt.Errorf("%w: capability %q not found in pack %q", ErrInvalidRequest, req.CapabilityID, p.Manifest.ID)
	}
	if cap.ID == "" {
		cap.ID = req.CapabilityID
	}

	// Enforce active kill-switches on staging (write path).
	if e.verifier != nil {
		if err := e.verifier.CheckKillSwitch(ctx, p.Manifest.ID, cap.ID, true); err != nil {
			return nil, err
		}
	}

	// Enforce Single-Write-Endpoint Rule (spec §6.3: zero distributed transactions / Saga in Hub).
	writeEp, err := resolveSingleWriteEndpoint(p, cap)
	if err != nil {
		return nil, err
	}

	evalCtx := celengine.EvalContext{
		Draft: deepCopyMap(ws.DataModel),
		Base:  deepCopyMap(ws.BaseSnapshot),
		User:  principalToEvalMap(req.Actor),
	}

	// Compute business_object_key and fail fast if locked by an unresolved manual_review.
	objKey := strings.TrimSpace(req.BusinessObjectKey)
	if objKey == "" && strings.TrimSpace(cap.BusinessObjectKeyExpr) != "" {
		objKey, err = e.cel.EvalString(cap.BusinessObjectKeyExpr, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("approval: eval business_object_key_expr: %w", err)
		}
		objKey = strings.TrimSpace(objKey)
	}
	if objKey != "" {
		lock, err := e.store.GetBusinessObjectLock(ctx, objKey)
		if err != nil {
			return nil, err
		}
		if lock != nil {
			return nil, fmt.Errorf("%w: key=%q change_id=%q", ErrBusinessObjectLocked, objKey, lock.ChangeID)
		}
	}

	traceID := strings.TrimSpace(req.TraceID)
	if traceID == "" {
		traceID = generateID("trc")
	}

	packVersion := ws.PackVersion
	if packVersion == "" {
		packVersion = p.Manifest.Version
	}
	surfaceVersion := ws.SurfaceVersion
	if surfaceVersion == "" && ws.SurfaceID != "" {
		if surf, ok := p.Surfaces[ws.SurfaceID]; ok {
			surfaceVersion = surf.Version
		}
	}

	// Run deterministic CEL business hard guardrails FIRST (block before creating any ChangePlan).
	for _, rule := range cap.Guardrails {
		passed, err := e.cel.EvalBool(rule.Expr, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("approval: guardrail %q eval error: %w", rule.ID, err)
		}
		if !passed {
			_ = e.appendSanitizedAudit(ctx, AuditRecord{
				AuditID:           generateID("aud"),
				CreatedAt:         e.now().UTC(),
				TraceID:           traceID,
				Namespace:         ws.Namespace,
				PackID:            p.Manifest.ID,
				PackVersion:       packVersion,
				CapabilityID:      cap.ID,
				WorkspaceID:       ws.ID,
				ActorID:           req.Actor.Sub,
				Action:            "stage_guardrail_blocked",
				Outcome:           "blocked",
				BusinessObjectKey: objKey,
				SanitizedPayload: map[string]any{
					"rule_id": rule.ID,
					"message": rule.Message,
					"draft":   ws.DataModel,
				},
			})
			return nil, &GuardrailBlockedError{
				RuleID:  rule.ID,
				Expr:    rule.Expr,
				Message: rule.Message,
			}
		}
	}

	// Evaluate approval routing via CEL.
	route := defaultApproveRoute
	if strings.TrimSpace(cap.ApprovalRouteExpr) != "" {
		route, err = e.cel.EvalString(cap.ApprovalRouteExpr, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("approval: eval approval_route_expr: %w", err)
		}
		if strings.TrimSpace(route) == "" {
			route = defaultApproveRoute
		}
	}

	diff := ComputeDiff(ws.BaseSnapshot, ws.DataModel)
	now := e.now().UTC()
	ttl := req.TTL
	if ttl <= 0 {
		ttl = e.defaultPlanTTL
	}
	changeID := generateID("chg")
	siteID := ws.SiteID
	if siteID == "" {
		siteID = req.Actor.SiteID
	}

	plan := &ChangePlan{
		ChangeID:          changeID,
		WorkspaceID:       ws.ID,
		Namespace:         ws.Namespace,
		PackID:            p.Manifest.ID,
		PackVersion:       packVersion,
		SurfaceID:         ws.SurfaceID,
		SurfaceVersion:    surfaceVersion,
		CapabilityID:      cap.ID,
		ActorID:           req.Actor.Sub,
		ApproverRoute:     route,
		SiteID:            siteID,
		BusinessObjectKey: objKey,
		Status:            StatusPendingApproval,
		Idempotent:        cap.Idempotent || writeEp.Idempotent,
		FrozenSnapshot:    deepCopyMap(ws.DataModel),
		Diff:              diff,
		ApprovalURL:       fmt.Sprintf("%s/%s", e.approvalBaseURL, changeID),
		TraceID:           traceID,
		CreatedAt:         now,
		UpdatedAt:         now,
		ExpiresAt:         now.Add(ttl),
	}

	if err := e.store.SavePlan(ctx, plan); err != nil {
		return nil, err
	}

	_ = e.appendSanitizedAudit(ctx, AuditRecord{
		AuditID:           generateID("aud"),
		CreatedAt:         now,
		TraceID:           traceID,
		Namespace:         plan.Namespace,
		PackID:            plan.PackID,
		PackVersion:       plan.PackVersion,
		CapabilityID:      plan.CapabilityID,
		ChangeID:          plan.ChangeID,
		WorkspaceID:       plan.WorkspaceID,
		ActorID:           plan.ActorID,
		Action:            "stage",
		Outcome:           StatusPendingApproval,
		BusinessObjectKey: plan.BusinessObjectKey,
		SanitizedPayload: map[string]any{
			"approver_route": plan.ApproverRoute,
			"diff":           plan.Diff,
		},
	})

	return cloneChangePlan(plan), nil
}

// Confirm verifies the out-of-band human approvalToken (RS256, change_id, site, approve scope, pe, kill-switch)
// plus single-use JTI replay protection, executes MANDATORY live bypass-cache federated permission-key re-check
// (Fail-Closed), persists the at-most-once dispatch flag BEFORE calling WriteExecutor.ExecuteWrite, runs readback,
// transitions non-idempotent inconclusive timeouts to manual_review + business_object_key lock without retrying,
// writes PII-sanitized immutable audit records, and archives the workspace on success.
func (e *Engine) Confirm(ctx context.Context, changeID, approvalToken string, approver *auth.Principal) (*ChangePlan, error) {
	plan, err := e.store.GetPlan(ctx, changeID)
	if err != nil {
		return nil, err
	}
	if plan.Dispatched {
		return nil, ErrAlreadyDispatched
	}
	if plan.Status != StatusPendingApproval {
		return nil, fmt.Errorf("%w: plan %q is in status %q", ErrInvalidStateTransition, changeID, plan.Status)
	}
	if !plan.ExpiresAt.IsZero() && e.now().UTC().After(plan.ExpiresAt) {
		plan.Status = StatusExpired
		plan.UpdatedAt = e.now().UTC()
		_ = e.store.SavePlan(ctx, plan)
		return nil, ErrPlanExpired
	}

	// 1. Verify human approvalToken (RS256 + approval_session + change_id + site + approve scope + pe + kill-switch).
	effectiveApprover := approver
	if e.verifier != nil {
		verified, err := e.verifier.VerifyApprovalToken(ctx, approvalToken, plan.CapabilityID, plan.SiteID, plan.ChangeID)
		if err != nil {
			return nil, err
		}
		if approver != nil && approver.Sub != "" && approver.Sub != verified.Sub {
			return nil, fmt.Errorf("%w: approver principal %q does not match token subject %q", ErrForbidden, approver.Sub, verified.Sub)
		}
		effectiveApprover = verified
	}
	if effectiveApprover == nil || strings.TrimSpace(effectiveApprover.Sub) == "" {
		return nil, fmt.Errorf("%w: verified approver principal is required", ErrForbidden)
	}

	// 2. Single-use JTI replay protection.
	jti := effectiveApprover.JTI
	if jti == "" {
		return nil, fmt.Errorf("%w: approval token must carry jti for replay protection", ErrInvalidRequest)
	}
	if err := e.store.ConsumeTokenJTI(ctx, jti, e.tokenJTITTL); err != nil {
		return nil, err
	}

	// 3. Resolve pinned Pack + Capability.
	if e.packs == nil {
		return nil, fmt.Errorf("%w: pack provider not configured", ErrInvalidRequest)
	}
	p, err := e.packs.GetPack(ctx, plan.PackID, plan.PackVersion)
	if err != nil {
		return nil, err
	}
	cap, ok := p.Capabilities[plan.CapabilityID]
	if !ok {
		return nil, fmt.Errorf("%w: capability %q not found in pinned pack %q@%q", ErrInvalidRequest, plan.CapabilityID, plan.PackID, plan.PackVersion)
	}
	if cap.ID == "" {
		cap.ID = plan.CapabilityID
	}

	// 4. Re-check kill-switch explicitly (covers deployments where verifier wasn't used or packID != namespace).
	if e.verifier != nil {
		if err := e.verifier.CheckKillSwitch(ctx, p.Manifest.ID, cap.ID, true); err != nil {
			return nil, err
		}
	}

	// 5. MANDATORY live bypass-cache federated permission-key re-check (Fail-Closed per spec §3.5).
	if e.permissions != nil {
		if _, err := e.permissions.CheckCapabilityAccess(ctx, p, cap.ID, effectiveApprover, true, true); err != nil {
			_ = e.appendSanitizedAudit(ctx, AuditRecord{
				AuditID:           generateID("aud"),
				CreatedAt:         e.now().UTC(),
				TraceID:           plan.TraceID,
				Namespace:         plan.Namespace,
				PackID:            plan.PackID,
				PackVersion:       plan.PackVersion,
				CapabilityID:      plan.CapabilityID,
				ChangeID:          plan.ChangeID,
				WorkspaceID:       plan.WorkspaceID,
				ActorID:           plan.ActorID,
				ApproverID:        effectiveApprover.Sub,
				Action:            "confirm_permission_denied",
				Outcome:           "denied",
				BusinessObjectKey: plan.BusinessObjectKey,
				SanitizedPayload: map[string]any{
					"error": e.sanitizer.SanitizeError(err),
				},
			})
			return nil, err
		}
	}

	// 6. Re-verify business_object_key is not locked.
	if plan.BusinessObjectKey != "" {
		lock, err := e.store.GetBusinessObjectLock(ctx, plan.BusinessObjectKey)
		if err != nil {
			return nil, err
		}
		if lock != nil && lock.ChangeID != plan.ChangeID {
			return nil, fmt.Errorf("%w: key=%q locked by change %q", ErrBusinessObjectLocked, plan.BusinessObjectKey, lock.ChangeID)
		}
	}

	if e.executor == nil {
		return nil, fmt.Errorf("%w: WriteExecutor is not configured", ErrInvalidRequest)
	}

	// 7. Persist at-most-once dispatch flag BEFORE calling downstream WriteExecutor.ExecuteWrite.
	plan, err = e.store.MarkDispatched(ctx, plan.ChangeID, effectiveApprover.Sub)
	if err != nil {
		return nil, err
	}

	// 8. Execute single atomic write endpoint ONCE.
	payload := deepCopyMap(plan.FrozenSnapshot)
	writeResp, writeErr := e.executor.ExecuteWrite(ctx, p, cap, payload, effectiveApprover)
	now := e.now().UTC()

	if writeErr == nil {
		plan.WriteResult = deepCopyMap(writeResp)
		if cap.ReadbackEndpoint != nil {
			if rb, rbErr := e.executor.ExecuteReadback(ctx, p, cap, deepCopyMap(plan.FrozenSnapshot), effectiveApprover); rbErr == nil {
				plan.Readback = deepCopyMap(rb)
			}
		}
		plan.Status = StatusExecuted
		plan.DecidedBy = effectiveApprover.Sub
		plan.DecidedAt = &now
		plan.UpdatedAt = now
		if err := e.store.SavePlan(ctx, plan); err != nil {
			return nil, err
		}

		// Archive workspace on successful execution.
		_, _ = e.wsBus.Archive(ctx, plan.WorkspaceID, plan.ActorID, plan.Namespace)

		_ = e.appendSanitizedAudit(ctx, AuditRecord{
			AuditID:           generateID("aud"),
			CreatedAt:         now,
			TraceID:           plan.TraceID,
			Namespace:         plan.Namespace,
			PackID:            plan.PackID,
			PackVersion:       plan.PackVersion,
			CapabilityID:      plan.CapabilityID,
			ChangeID:          plan.ChangeID,
			WorkspaceID:       plan.WorkspaceID,
			ActorID:           plan.ActorID,
			ApproverID:        effectiveApprover.Sub,
			Action:            "confirm_execute",
			Outcome:           StatusExecuted,
			BusinessObjectKey: plan.BusinessObjectKey,
			SanitizedPayload: map[string]any{
				"frozen_snapshot": plan.FrozenSnapshot,
				"diff":            plan.Diff,
				"write_result":    plan.WriteResult,
				"readback":        plan.Readback,
			},
		})
		return cloneChangePlan(plan), nil
	}

	// 9. Timeout / ambiguous write error handling: attempt readback reconciliation; NEVER retry non-idempotent writes!
	if isTimeoutError(writeErr) {
		if cap.ReadbackEndpoint != nil {
			rb, rbErr := e.executor.ExecuteReadback(ctx, p, cap, deepCopyMap(plan.FrozenSnapshot), effectiveApprover)
			if rbErr == nil && isConclusiveReadback(rb) {
				plan.Readback = deepCopyMap(rb)
				plan.Status = StatusExecuted
				plan.DecidedBy = effectiveApprover.Sub
				plan.DecisionReason = "reconciled_via_readback_after_timeout"
				plan.DecidedAt = &now
				plan.UpdatedAt = now
				if err := e.store.SavePlan(ctx, plan); err != nil {
					return nil, err
				}
				_, _ = e.wsBus.Archive(ctx, plan.WorkspaceID, plan.ActorID, plan.Namespace)
				_ = e.appendSanitizedAudit(ctx, AuditRecord{
					AuditID:           generateID("aud"),
					CreatedAt:         now,
					TraceID:           plan.TraceID,
					Namespace:         plan.Namespace,
					PackID:            plan.PackID,
					PackVersion:       plan.PackVersion,
					CapabilityID:      plan.CapabilityID,
					ChangeID:          plan.ChangeID,
					WorkspaceID:       plan.WorkspaceID,
					ActorID:           plan.ActorID,
					ApproverID:        effectiveApprover.Sub,
					Action:            "confirm_reconciled_readback",
					Outcome:           StatusExecuted,
					BusinessObjectKey: plan.BusinessObjectKey,
					SanitizedPayload: map[string]any{
						"readback": plan.Readback,
					},
				})
				return cloneChangePlan(plan), nil
			}
		}

		if !plan.Idempotent {
			// Non-idempotent timeout + inconclusive readback -> transition to manual_review & lock business_object_key.
			plan.Status = StatusManualReview
			plan.DecidedBy = effectiveApprover.Sub
			plan.DecisionReason = "non_idempotent_timeout_inconclusive_readback: " + e.sanitizer.SanitizeError(writeErr)
			plan.DecidedAt = &now
			plan.UpdatedAt = now
			if err := e.store.SavePlan(ctx, plan); err != nil {
				return nil, err
			}
			if plan.BusinessObjectKey != "" {
				lockErr := e.store.LockBusinessObject(ctx, BusinessObjectLock{
					BusinessObjectKey: plan.BusinessObjectKey,
					ChangeID:          plan.ChangeID,
					Namespace:         plan.Namespace,
					CapabilityID:      plan.CapabilityID,
					Reason:            plan.DecisionReason,
					LockedBy:          effectiveApprover.Sub,
					LockedAt:          now,
					LockToken:         generateID("lck"),
				})
				if lockErr != nil {
					return nil, lockErr
				}
			}
			_ = e.appendSanitizedAudit(ctx, AuditRecord{
				AuditID:           generateID("aud"),
				CreatedAt:         now,
				TraceID:           plan.TraceID,
				Namespace:         plan.Namespace,
				PackID:            plan.PackID,
				PackVersion:       plan.PackVersion,
				CapabilityID:      plan.CapabilityID,
				ChangeID:          plan.ChangeID,
				WorkspaceID:       plan.WorkspaceID,
				ActorID:           plan.ActorID,
				ApproverID:        effectiveApprover.Sub,
				Action:            "confirm_manual_review",
				Outcome:           StatusManualReview,
				BusinessObjectKey: plan.BusinessObjectKey,
				SanitizedPayload: map[string]any{
					"frozen_snapshot": plan.FrozenSnapshot,
					"error":           e.sanitizer.SanitizeError(writeErr),
					"locked":          plan.BusinessObjectKey != "",
				},
			})
			return cloneChangePlan(plan), nil
		}
	}

	// Deterministic write failure (or idempotent timeout).
	plan.Status = StatusFailed
	plan.DecidedBy = effectiveApprover.Sub
	plan.DecisionReason = e.sanitizer.SanitizeError(writeErr)
	plan.DecidedAt = &now
	plan.UpdatedAt = now
	_ = e.store.SavePlan(ctx, plan)
	_ = e.appendSanitizedAudit(ctx, AuditRecord{
		AuditID:           generateID("aud"),
		CreatedAt:         now,
		TraceID:           plan.TraceID,
		Namespace:         plan.Namespace,
		PackID:            plan.PackID,
		PackVersion:       plan.PackVersion,
		CapabilityID:      plan.CapabilityID,
		ChangeID:          plan.ChangeID,
		WorkspaceID:       plan.WorkspaceID,
		ActorID:           plan.ActorID,
		ApproverID:        effectiveApprover.Sub,
		Action:            "confirm_failed",
		Outcome:           StatusFailed,
		BusinessObjectKey: plan.BusinessObjectKey,
		SanitizedPayload: map[string]any{
			"error": e.sanitizer.SanitizeError(writeErr),
		},
	})
	return cloneChangePlan(plan), writeErr
}

// Reject declines a pending_approval ChangePlan and appends an immutable audit record.
func (e *Engine) Reject(ctx context.Context, changeID, reason string, approver *auth.Principal) (*ChangePlan, error) {
	if approver == nil || strings.TrimSpace(approver.Sub) == "" {
		return nil, ErrForbidden
	}
	plan, err := e.store.GetPlan(ctx, changeID)
	if err != nil {
		return nil, err
	}
	if plan.Status != StatusPendingApproval {
		return nil, fmt.Errorf("%w: cannot reject plan in status %q", ErrInvalidStateTransition, plan.Status)
	}
	if !e.canReviewPlan(ctx, plan, approver) {
		return nil, ErrForbidden
	}

	now := e.now().UTC()
	plan.Status = StatusRejected
	plan.DecidedBy = approver.Sub
	plan.DecisionReason = strings.TrimSpace(reason)
	plan.DecidedAt = &now
	plan.UpdatedAt = now

	if err := e.store.SavePlan(ctx, plan); err != nil {
		return nil, err
	}
	_ = e.appendSanitizedAudit(ctx, AuditRecord{
		AuditID:           generateID("aud"),
		CreatedAt:         now,
		TraceID:           plan.TraceID,
		Namespace:         plan.Namespace,
		PackID:            plan.PackID,
		PackVersion:       plan.PackVersion,
		CapabilityID:      plan.CapabilityID,
		ChangeID:          plan.ChangeID,
		WorkspaceID:       plan.WorkspaceID,
		ActorID:           plan.ActorID,
		ApproverID:        approver.Sub,
		Action:            "reject",
		Outcome:           StatusRejected,
		BusinessObjectKey: plan.BusinessObjectKey,
		SanitizedPayload: map[string]any{
			"reason": plan.DecisionReason,
		},
	})
	return cloneChangePlan(plan), nil
}

// ResolveManualReview unlocks a manual_review ChangePlan's business_object_key after IT/operator reconciliation
// and appends an immutable audit record.
func (e *Engine) ResolveManualReview(ctx context.Context, changeID, resolution, operatorID, reason string, readback map[string]any) (*ChangePlan, error) {
	if strings.TrimSpace(operatorID) == "" || strings.TrimSpace(resolution) == "" {
		return nil, fmt.Errorf("%w: operator_id and resolution are required", ErrInvalidRequest)
	}
	plan, err := e.store.GetPlan(ctx, changeID)
	if err != nil {
		return nil, err
	}
	if plan.Status != StatusManualReview {
		return nil, fmt.Errorf("%w: plan %q is in status %q, expected manual_review", ErrInvalidStateTransition, changeID, plan.Status)
	}

	if plan.BusinessObjectKey != "" {
		lock, err := e.store.GetBusinessObjectLock(ctx, plan.BusinessObjectKey)
		if err != nil {
			return nil, err
		}
		lockToken := ""
		if lock != nil && lock.ChangeID == plan.ChangeID {
			lockToken = lock.LockToken
		}
		if err := e.store.UnlockBusinessObject(ctx, plan.BusinessObjectKey, lockToken); err != nil {
			return nil, err
		}
	}

	now := e.now().UTC()
	plan.Status = StatusResolved
	plan.DecidedBy = operatorID
	plan.DecisionReason = strings.TrimSpace(resolution + ": " + reason)
	plan.Readback = deepCopyMap(readback)
	plan.DecidedAt = &now
	plan.UpdatedAt = now

	if err := e.store.SavePlan(ctx, plan); err != nil {
		return nil, err
	}
	if strings.EqualFold(resolution, "confirmed_executed") || strings.EqualFold(resolution, "executed") {
		_, _ = e.wsBus.Archive(ctx, plan.WorkspaceID, plan.ActorID, plan.Namespace)
	}

	_ = e.appendSanitizedAudit(ctx, AuditRecord{
		AuditID:           generateID("aud"),
		CreatedAt:         now,
		TraceID:           plan.TraceID,
		Namespace:         plan.Namespace,
		PackID:            plan.PackID,
		PackVersion:       plan.PackVersion,
		CapabilityID:      plan.CapabilityID,
		ChangeID:          plan.ChangeID,
		WorkspaceID:       plan.WorkspaceID,
		ActorID:           plan.ActorID,
		ApproverID:        operatorID,
		Action:            "resolve_manual_review",
		Outcome:           resolution,
		BusinessObjectKey: plan.BusinessObjectKey,
		SanitizedPayload: map[string]any{
			"resolution": resolution,
			"reason":     reason,
			"readback":   readback,
		},
	})
	return cloneChangePlan(plan), nil
}

// GetFrozenSnapshot returns a read-only copy of the ChangePlan's frozen visual review snapshot.
// Access is strictly limited to the plan owner (ActorID) or an authorized approver.
func (e *Engine) GetFrozenSnapshot(ctx context.Context, changeID string, viewer *auth.Principal) (map[string]any, error) {
	if viewer == nil || strings.TrimSpace(viewer.Sub) == "" {
		return nil, ErrForbidden
	}
	plan, err := e.store.GetPlan(ctx, changeID)
	if err != nil {
		return nil, err
	}
	if !e.canReviewPlan(ctx, plan, viewer) {
		return nil, ErrForbidden
	}
	return deepCopyMap(plan.FrozenSnapshot), nil
}

// GetPlan retrieves a ChangePlan by changeID.
func (e *Engine) GetPlan(ctx context.Context, changeID string) (*ChangePlan, error) {
	return e.store.GetPlan(ctx, changeID)
}

// ListPendingForApprover returns active pending_approval plans matching the given routes (powers Actionable Inbox).
func (e *Engine) ListPendingForApprover(ctx context.Context, routes []string) ([]*ChangePlan, error) {
	return e.store.ListPendingForApprover(ctx, routes)
}

// ListHistoryByActor returns change plans initiated by actorID newest-first (powers Execution History).
func (e *Engine) ListHistoryByActor(ctx context.Context, actorID string, limit int) ([]*ChangePlan, error) {
	return e.store.ListHistoryByActor(ctx, actorID, limit)
}

// ListAudit queries immutable compliance audit records matching filter.
func (e *Engine) ListAudit(ctx context.Context, filter AuditFilter) ([]AuditRecord, error) {
	return e.store.ListAudit(ctx, filter)
}

func (e *Engine) canReviewPlan(ctx context.Context, plan *ChangePlan, viewer *auth.Principal) bool {
	if viewer == nil || strings.TrimSpace(viewer.Sub) == "" {
		return false
	}
	if viewer.Sub == plan.ActorID {
		return true
	}
	if viewer.Sub == plan.ApproverRoute {
		return true
	}
	// If federated PermissionClient is wired and the pinned capability declares ApprovalPermissions,
	// verify the viewer holds the required approval permission keys (read-only view allows lazy cache).
	if e.permissions != nil && e.packs != nil {
		if p, err := e.packs.GetPack(ctx, plan.PackID, plan.PackVersion); err == nil {
			if cap, ok := p.Capabilities[plan.CapabilityID]; ok && len(cap.ApprovalPermissions.Keys) > 0 {
				if _, err := e.permissions.CheckCapabilityAccess(ctx, p, plan.CapabilityID, viewer, true, false); err == nil {
					return true
				}
				return false
			}
		}
	}
	// Fallback when no federated approval keys are configured: check explicit approve scopes or matching route scope.
	for _, sc := range viewer.Scopes {
		s := strings.TrimSpace(sc)
		if s == "approve" || s == "*:approve" ||
			s == "mod:"+plan.CapabilityID+":approve" ||
			s == plan.CapabilityID+":approve" ||
			(plan.ApproverRoute != "" && s == plan.ApproverRoute) {
			return true
		}
	}
	return false
}

func (e *Engine) appendSanitizedAudit(ctx context.Context, rec AuditRecord) error {
	if e.sanitizer != nil && rec.SanitizedPayload != nil {
		rec.SanitizedPayload = e.sanitizer.SanitizeMap(rec.SanitizedPayload)
	}
	return e.store.AppendAudit(ctx, rec)
}

func resolveSingleWriteEndpoint(p *pack.Pack, cap pack.Capability) (pack.EndpointSpec, error) {
	if len(cap.SaveEndpoints) > 1 {
		return pack.EndpointSpec{}, ErrMultipleWriteEndpoints
	}
	var ref *pack.EndpointRef
	if cap.SaveEndpoint != nil && len(cap.SaveEndpoints) == 1 {
		a := *cap.SaveEndpoint
		b := cap.SaveEndpoints[0]
		if a.ConnectorID != b.ConnectorID || a.EndpointID != b.EndpointID || a.Call != b.Call {
			return pack.EndpointSpec{}, ErrMultipleWriteEndpoints
		}
		ref = cap.SaveEndpoint
	} else if cap.SaveEndpoint != nil {
		ref = cap.SaveEndpoint
	} else if len(cap.SaveEndpoints) == 1 {
		ref = &cap.SaveEndpoints[0]
	} else {
		return pack.EndpointSpec{}, fmt.Errorf("%w: capability %q declares no save_endpoint", ErrInvalidWriteEndpoint, cap.ID)
	}

	_, ep, ok := p.ResolveEndpoint(ref.ConnectorID, ref.EndpointID, ref.Call)
	if !ok {
		return pack.EndpointSpec{}, fmt.Errorf("%w: undeclared save_endpoint on capability %q", ErrInvalidWriteEndpoint, cap.ID)
	}
	if ep.Kind != pack.EndpointKindMutation {
		return pack.EndpointSpec{}, fmt.Errorf("%w: save_endpoint %q must have kind=mutation, got %q", ErrInvalidWriteEndpoint, ep.ID, ep.Kind)
	}
	return ep, nil
}

// ComputeDiff calculates a structured, human-readable diff between BaseSnapshot and DataModel.
func ComputeDiff(base, draft map[string]any) map[string]any {
	added := make(map[string]any)
	removed := make(map[string]any)
	changed := make(map[string]any)

	for k, dv := range draft {
		bv, exists := base[k]
		if !exists {
			added[k] = deepCopyValue(dv)
			continue
		}
		if !reflect.DeepEqual(bv, dv) {
			changed[k] = map[string]any{
				"before": deepCopyValue(bv),
				"after":  deepCopyValue(dv),
			}
		}
	}
	for k, bv := range base {
		if _, exists := draft[k]; !exists {
			removed[k] = deepCopyValue(bv)
		}
	}

	return map[string]any{
		"added":   added,
		"removed": removed,
		"changed": changed,
	}
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrWriteTimeout) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func isConclusiveReadback(rb map[string]any) bool {
	if len(rb) == 0 {
		return false
	}
	if found, ok := rb["found"].(bool); ok && !found {
		return false
	}
	if exists, ok := rb["exists"].(bool); ok && !exists {
		return false
	}
	return true
}

func principalToEvalMap(p *auth.Principal) map[string]any {
	if p == nil {
		return map[string]any{}
	}
	out := map[string]any{
		"sub":        p.Sub,
		"client_id":  p.ClientID,
		"trust_tier": p.TrustTier,
		"site_id":    p.SiteID,
		"scopes":     p.Scopes,
	}
	if p.DataScopes != nil {
		ds := make(map[string]any, len(p.DataScopes))
		for k, v := range p.DataScopes {
			ds[k] = v
		}
		out["data_scopes"] = ds
	}
	return out
}

func generateID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}
