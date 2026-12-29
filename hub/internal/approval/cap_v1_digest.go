package approval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

// ApprovalSessionToken represents a verified out-of-band human confirmation token (CAP v1 §3.3).
type ApprovalSessionToken struct {
	Principal       *auth.Principal
	TokenUse        string // MUST be "approval_session"
	BoundChangeID   string
	JTI             string
	ExpiresAt       time.Time
	HasApproveScope bool
}

// ConfirmRequest is the payload sent to POST /hub/api/v1/approvals/{change_id}/confirm.
type ConfirmRequest struct {
	Decision     string         `json:"decision"` // "allow_once" | "reject"
	ActionDigest string         `json:"action_digest"`
	Revision     map[string]any `json:"revision,omitempty"`
}

// ConfirmResult reports the terminal or manual_review state after confirmation.
type ConfirmResult struct {
	ChangeID      string         `json:"change_id"`
	Status        string         `json:"status"`
	ReviewDigest  string         `json:"review_digest"`
	RevisionCnt   int            `json:"revision_count"`
	Data          map[string]any `json:"data,omitempty"`
	Readback      map[string]any `json:"readback,omitempty"`
	ReadbackError string         `json:"readback_error,omitempty"`
	Locked        bool           `json:"locked"`
}

// CapabilityStateProvider returns live pack/capability digests & evidence tier to detect drift before execution (E2).
type CapabilityStateProvider interface {
	CapabilitySnapshot(ctx context.Context, scope auth.TenantEnvScope, capID string) (packDigest, specHash string, tier pack.EvidenceTier, err error)
}

// LiveConfirmSecurityHooks enforces real-time cache-bypass permission & policy epoch verification on Confirm.
type LiveConfirmSecurityHooks interface {
	CurrentPolicyEpoch(ctx context.Context, tenantID, userID string) (int64, error)
	VerifyLivePermissions(ctx context.Context, tenantID, env, userID string, required []string) (bool, error)
	CurrentSnapshotHash(ctx context.Context, scope auth.TenantEnvScope, plan *CAPv1Plan) (string, error)
}

// CAPv1Service implements Stage 1–4 of the open host-agnostic approval protocol (fde.cap.v1 · T040).
type CAPv1Service struct {
	Store    TenantApprovalStore
	Invoker  pipeline.CapabilityInvoker
	CapState CapabilityStateProvider
	SecHooks LiveConfirmSecurityHooks
	CEL      *celengine.Engine
	Now      func() time.Time
}

func NewCAPv1Service(
	store TenantApprovalStore,
	invoker pipeline.CapabilityInvoker,
	capState CapabilityStateProvider,
	secHooks LiveConfirmSecurityHooks,
) (*CAPv1Service, error) {
	celEng, err := celengine.NewEngine()
	if err != nil {
		return nil, fmt.Errorf("init CAP v1 CEL: %w", err)
	}
	return &CAPv1Service{
		Store:    store,
		Invoker:  invoker,
		CapState: capState,
		SecHooks: secHooks,
		CEL:      celEng,
		Now:      time.Now,
	}, nil
}

// ComputeCanonicalReviewDigest computes SHA-256 over canonical key-sorted CAP v1 payload (cap-v1-protocol.md §3.1).
func ComputeCanonicalReviewDigest(plan *CAPv1Plan) string {
	canon := map[string]any{
		"before":        nonNilMap(plan.Before),
		"change_id":     plan.ChangeID,
		"expires_at":    plan.ExpiresAt,
		"kind":          plan.Kind,
		"proposed":      nonNilMap(plan.Proposed),
		"snapshot_hash": plan.SnapshotHash,
		"steps":         nonNilSlice(plan.Steps),
		"target":        nonNilMap(plan.Target),
		"warnings":      nonNilSlice(plan.Warnings),
		"review": map[string]any{
			"editable_fields": plan.Review.EditableFields,
			"highlights":      plan.Review.Highlights,
			"mode":            plan.Review.Mode,
			"version":         plan.Review.Version,
		},
	}
	raw, _ := json.Marshal(canon)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// StagePlan seals a CAP v1 plan with canonical review.digest and stores it under (tenant_id, env).
func (s *CAPv1Service) StagePlan(ctx context.Context, principal *auth.Principal, plan *CAPv1Plan) (*CAPv1Plan, error) {
	scope, err := auth.ScopeFromPrincipal(principal)
	if err != nil {
		return nil, err
	}
	if plan.Protocol == "" {
		plan.Protocol = "fde.cap.v1"
	}
	if plan.Status == "" {
		plan.Status = "staged"
	}
	if plan.Review.Version == 0 {
		plan.Review.Version = 1
	}
	if plan.Review.Mode == "" {
		plan.Review.Mode = "confirm"
	}
	plan.TenantID = scope.TenantID
	plan.Env = scope.Env
	plan.Review.Digest = ComputeCanonicalReviewDigest(plan)
	if err := s.Store.PutPlan(ctx, scope, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// GetPlan implements read-only `hub.change.get` strictly scoped to caller's (tenant_id, env).
func (s *CAPv1Service) GetPlan(ctx context.Context, principal *auth.Principal, changeID string) (*CAPv1Plan, error) {
	scope, err := auth.ScopeFromPrincipal(principal)
	if err != nil {
		return nil, err
	}
	return s.Store.GetPlan(ctx, scope, changeID)
}

func validateRevisionBounds(editable []pack.ApprovalEditableField, revision map[string]any) error {
	allowed := make(map[string]pack.ApprovalEditableField, len(editable))
	for _, f := range editable {
		allowed[f.ID] = f
	}
	for k, val := range revision {
		spec, ok := allowed[k]
		if !ok {
			return fmt.Errorf("%w: field %q is not editable", ErrCAPInvalidRevision, k)
		}
		if spec.Type == "number" {
			num, ok := toFloat64(val)
			if !ok {
				return fmt.Errorf("%w: field %q must be numeric", ErrCAPInvalidRevision, k)
			}
			if spec.Min != nil && num < *spec.Min {
				return fmt.Errorf("%w: field %q=%v < min %v", ErrCAPGuardrailViolated, k, num, *spec.Min)
			}
			if spec.Max != nil && num > *spec.Max {
				return fmt.Errorf("%w: field %q=%v > max %v", ErrCAPGuardrailViolated, k, num, *spec.Max)
			}
		}
		if len(spec.Options) > 0 {
			sval := fmt.Sprintf("%v", val)
			matched := false
			for _, opt := range spec.Options {
				if opt == sval {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("%w: field %q=%q not in options", ErrCAPGuardrailViolated, k, sval)
			}
		}
	}
	return nil
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func isCAPTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "timeout")
}

// ConfirmPlan executes Stage 3: token/jti/pe/live-perm verification, capability drift invalidation,
// digest check, controlled revision + CEL re-evaluation, snapshot check, single-dispatch lock, and write+readback.
func (s *CAPv1Service) ConfirmPlan(
	ctx context.Context,
	tok ApprovalSessionToken,
	changeID string,
	req ConfirmRequest,
) (*ConfirmResult, error) {
	scope, err := auth.ScopeFromPrincipal(tok.Principal)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	if tok.TokenUse != "approval_session" || !tok.HasApproveScope {
		return nil, fmt.Errorf("%w: approval_session token with :approve scope required", ErrCAPPermissionDenied)
	}
	if !tok.ExpiresAt.IsZero() && now.After(tok.ExpiresAt) {
		return nil, fmt.Errorf("%w: approval_session expired", ErrCAPTokenExpired)
	}
	if strings.TrimSpace(tok.BoundChangeID) != strings.TrimSpace(changeID) {
		return nil, fmt.Errorf("%w: token bound to %q, requested %q", ErrCAPChangeIDMismatch, tok.BoundChangeID, changeID)
	}
	if s.SecHooks != nil {
		curEpoch, err := s.SecHooks.CurrentPolicyEpoch(ctx, scope.TenantID, tok.Principal.Sub)
		if err != nil || tok.Principal.PolicyEpoch < curEpoch {
			return nil, fmt.Errorf("%w: policy_epoch revoked before confirm", ErrCAPTokenRevoked)
		}
	}
	if strings.TrimSpace(tok.JTI) == "" {
		return nil, fmt.Errorf("%w: missing jti", ErrCAPTokenReplayed)
	}
	if err := s.Store.ConsumeJTI(ctx, scope, tok.JTI, 30*time.Minute); err != nil {
		return nil, err
	}

	plan, err := s.Store.GetPlan(ctx, scope, changeID)
	if err != nil {
		return nil, err
	}
	if plan.Status != "staged" {
		return nil, fmt.Errorf("%w: plan status is %q, expected staged", ErrCAPInvalidStatus, plan.Status)
	}

	// Real-time cache-bypass permission verification between Stage 1 and Stage 3.
	if s.SecHooks != nil && len(plan.RequiredPermissions) > 0 {
		ok, err := s.SecHooks.VerifyLivePermissions(ctx, scope.TenantID, scope.Env, tok.Principal.Sub, plan.RequiredPermissions)
		if err != nil || !ok {
			return nil, fmt.Errorf("%w: permissions revoked prior to confirm", ErrCAPPermissionDenied)
		}
	}

	if strings.EqualFold(strings.TrimSpace(req.Decision), "reject") {
		plan.Status = "rejected"
		_ = s.Store.PutPlan(ctx, scope, plan)
		return &ConfirmResult{ChangeID: plan.ChangeID, Status: plan.Status, ReviewDigest: plan.Review.Digest}, nil
	}

	// Capability drift / stale invalidation check (Edge Case 2 / E2).
	if s.CapState != nil && (plan.BoundPackDigest != "" || plan.BoundSpecHash != "") {
		packDig, specHash, tier, err := s.CapState.CapabilitySnapshot(ctx, scope, plan.Kind)
		drifted := err != nil ||
			(plan.BoundPackDigest != "" && packDig != plan.BoundPackDigest) ||
			(plan.BoundSpecHash != "" && specHash != plan.BoundSpecHash) ||
			(scope.Env == pack.EnvProd && tier != pack.EvidenceTierRuntimeValidated) ||
			tier == pack.EvidenceTierStale
		if drifted {
			plan.Status = "stale_invalidated"
			_ = s.Store.PutPlan(ctx, scope, plan)
			return nil, fmt.Errorf("%w: capability %q drifted or became stale", ErrCAPCapabilityStale, plan.Kind)
		}
	}

	if strings.TrimSpace(req.ActionDigest) != strings.TrimSpace(plan.Review.Digest) {
		return nil, fmt.Errorf("%w: action_digest does not match canonical review.digest", ErrCAPDigestMismatch)
	}

	// Controlled revision: bounds check + deterministic Google CEL re-evaluation + atomic re-stage.
	if len(req.Revision) > 0 {
		if err := validateRevisionBounds(plan.Review.EditableFields, req.Revision); err != nil {
			return nil, err
		}
		if plan.Proposed == nil {
			plan.Proposed = make(map[string]any)
		}
		for k, v := range req.Revision {
			plan.Proposed[k] = v
		}
		if s.CEL != nil && len(plan.GuardrailExprs) > 0 {
			vars := celengine.EvalContext{Input: plan.Proposed}
			for _, expr := range plan.GuardrailExprs {
				ok, err := s.CEL.EvalBool(expr, vars)
				if err != nil || !ok {
					return nil, fmt.Errorf("%w: revised payload failed CEL guardrail %q", ErrCAPGuardrailViolated, expr)
				}
			}
		}
		plan.RevisionCount++
		plan.Review.Digest = ComputeCanonicalReviewDigest(plan)
		if err := s.Store.PutPlan(ctx, scope, plan); err != nil {
			return nil, err
		}
	}

	if s.SecHooks != nil && plan.SnapshotHash != "" {
		curSnap, err := s.SecHooks.CurrentSnapshotHash(ctx, scope, plan)
		if err != nil || curSnap != plan.SnapshotHash {
			return nil, fmt.Errorf("%w: upstream object changed since prepare", ErrCAPSnapshotStale)
		}
	}

	objKey := plan.BusinessObjectKey
	if objKey == "" {
		objKey = plan.Kind + ":" + plan.ChangeID
	}
	if err := s.Store.AcquireObjectLock(ctx, scope, objKey, plan.ChangeID); err != nil {
		return nil, err
	}
	plan.Status = "dispatched"
	_ = s.Store.PutPlan(ctx, scope, plan)

	writeReq := pipeline.InvokeRequest{
		Principal:           tok.Principal,
		CapabilityID:        plan.Kind,
		EvidenceTier:        pack.EvidenceTierRuntimeValidated,
		RequiredPermissions: plan.RequiredPermissions,
		Input:               plan.Proposed,
	}
	writeRes, err := s.Invoker.InvokeWrite(ctx, writeReq)
	if err != nil {
		if isCAPTimeoutError(err) {
			plan.Status = "manual_review"
			_ = s.Store.PutPlan(ctx, scope, plan)
			return &ConfirmResult{
				ChangeID:     plan.ChangeID,
				Status:       "manual_review",
				ReviewDigest: plan.Review.Digest,
				RevisionCnt:  plan.RevisionCount,
				Locked:       true,
			}, nil
		}
		plan.Status = "failed_confirmed"
		_ = s.Store.PutPlan(ctx, scope, plan)
		_ = s.Store.ReleaseObjectLock(ctx, scope, objKey, plan.ChangeID)
		return nil, err
	}

	var data map[string]any
	if writeRes != nil {
		data = writeRes.Data
	}

	rbRes, rbErr := s.Invoker.InvokeReadback(ctx, writeReq)
	if rbErr != nil {
		plan.Status = "manual_review"
		plan.ReadbackError = rbErr.Error()
		_ = s.Store.PutPlan(ctx, scope, plan)
		return &ConfirmResult{
			ChangeID:      plan.ChangeID,
			Status:        "manual_review",
			ReviewDigest:  plan.Review.Digest,
			RevisionCnt:   plan.RevisionCount,
			Data:          data,
			ReadbackError: rbErr.Error(),
			Locked:        true,
		}, nil
	}

	var rbData map[string]any
	if rbRes != nil {
		rbData = rbRes.Data
		plan.Readback = rbData
	}
	plan.ReadbackError = ""
	plan.Status = "applied"
	_ = s.Store.PutPlan(ctx, scope, plan)
	_ = s.Store.ReleaseObjectLock(ctx, scope, objKey, plan.ChangeID)

	return &ConfirmResult{
		ChangeID:     plan.ChangeID,
		Status:       "applied",
		ReviewDigest: plan.Review.Digest,
		RevisionCnt:  plan.RevisionCount,
		Data:         data,
		Readback:     rbData,
		Locked:       false,
	}, nil
}

// ReconcilePlan executes Stage 4: read-only InvokeReadback for `manual_review` plans (NEVER replays writes).
func (s *CAPv1Service) ReconcilePlan(
	ctx context.Context,
	principal *auth.Principal,
	changeID string,
) (*ConfirmResult, error) {
	scope, err := auth.ScopeFromPrincipal(principal)
	if err != nil {
		return nil, err
	}
	plan, err := s.Store.GetPlan(ctx, scope, changeID)
	if err != nil {
		return nil, err
	}
	if plan.Status != "manual_review" {
		return nil, fmt.Errorf("%w: reconcile requires manual_review status, got %q", ErrCAPInvalidStatus, plan.Status)
	}
	objKey := plan.BusinessObjectKey
	if objKey == "" {
		objKey = plan.Kind + ":" + plan.ChangeID
	}

	rbRes, err := s.Invoker.InvokeReadback(ctx, pipeline.InvokeRequest{
		Principal:           principal,
		CapabilityID:        plan.Kind,
		EvidenceTier:        pack.EvidenceTierRuntimeValidated,
		RequiredPermissions: plan.RequiredPermissions,
		Input:               plan.Target,
	})
	if err != nil || rbRes == nil {
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
			plan.ReadbackError = errMsg
			_ = s.Store.PutPlan(ctx, scope, plan)
		}
		return &ConfirmResult{
			ChangeID:      plan.ChangeID,
			Status:        "manual_review",
			ReviewDigest:  plan.Review.Digest,
			ReadbackError: errMsg,
			Locked:        true,
		}, nil
	}

	matched := true
	for k, want := range plan.Proposed {
		got, ok := rbRes.Data[k]
		if !ok || !reflect.DeepEqual(fmt.Sprintf("%v", got), fmt.Sprintf("%v", want)) {
			matched = false
			break
		}
	}
	if matched {
		plan.Status = "applied_reconciled"
	} else {
		plan.Status = "failed_confirmed"
	}
	plan.Readback = rbRes.Data
	plan.ReadbackError = ""
	_ = s.Store.PutPlan(ctx, scope, plan)
	_ = s.Store.ReleaseObjectLock(ctx, scope, objKey, plan.ChangeID)
	return &ConfirmResult{
		ChangeID:     plan.ChangeID,
		Status:       plan.Status,
		ReviewDigest: plan.Review.Digest,
		Data:         rbRes.Data,
		Readback:     rbRes.Data,
		Locked:       false,
	}, nil
}
