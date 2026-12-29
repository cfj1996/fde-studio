package approval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

type stubInvoker struct {
	writeErr     error
	writeCalls   int
	readbackData map[string]any
	readbackErr  error
}

func (s *stubInvoker) InvokeQuery(_ context.Context, _ pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	return &pipeline.InvokeResult{Status: "ok"}, nil
}
func (s *stubInvoker) InvokePrepare(_ context.Context, _ pipeline.InvokeRequest) (*pipeline.PrepareResult, error) {
	return &pipeline.PrepareResult{}, nil
}
func (s *stubInvoker) InvokeWrite(_ context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	s.writeCalls++
	if s.writeErr != nil {
		return nil, s.writeErr
	}
	return &pipeline.InvokeResult{Status: "applied", Data: req.Input}, nil
}
func (s *stubInvoker) InvokeReadback(_ context.Context, _ pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	if s.readbackErr != nil {
		return nil, s.readbackErr
	}
	return &pipeline.InvokeResult{Status: "ok", Data: s.readbackData}, nil
}

type stubCapState struct {
	packDigest string
	specHash   string
	tier       pack.EvidenceTier
}

func (s *stubCapState) CapabilitySnapshot(_ context.Context, _ auth.TenantEnvScope, _ string) (string, string, pack.EvidenceTier, error) {
	return s.packDigest, s.specHash, s.tier, nil
}

type stubSecHooks struct {
	epoch     int64
	allowPerm bool
	snapHash  string
}

func (s *stubSecHooks) CurrentPolicyEpoch(_ context.Context, _, _ string) (int64, error) { return s.epoch, nil }
func (s *stubSecHooks) VerifyLivePermissions(_ context.Context, _, _, _ string, _ []string) (bool, error) {
	return s.allowPerm, nil
}
func (s *stubSecHooks) CurrentSnapshotHash(_ context.Context, _ auth.TenantEnvScope, _ *CAPv1Plan) (string, error) {
	return s.snapHash, nil
}

func floatPtr(v float64) *float64 { return &v }

func makeSamplePlan(id string) *CAPv1Plan {
	return &CAPv1Plan{
		ChangeID:            id,
		Kind:                "wms.inventory.adjust",
		Target:              map[string]any{"warehouse_id": "wh_01", "sku_id": "sku_100"},
		Before:              map[string]any{"available_qty": 120},
		Proposed:            map[string]any{"delta": -20},
		SnapshotHash:        "sha256:snap_v1",
		Warnings:            []string{"扣减库存"},
		Steps:               []string{"核验快照", "写入", "回读"},
		ExpiresAt:           "2026-12-30T08:00:00Z",
		ApprovalURL:         "https://hub.example/h5/approve/" + id,
		BoundPackDigest:     "sha256:pack_v1",
		BoundSpecHash:       "sha256:spec_v1",
		BusinessObjectKey:   "wms.inventory:sku_100",
		RequiredPermissions: []string{"wms:inventory:adjust"},
		GuardrailExprs:      []string{"input.delta >= -50 && input.delta <= 50"},
		Review: pack.ApprovalReviewSpec{
			Version: 1,
			Mode:    "confirm",
			Highlights: []pack.ApprovalHighlight{
				{Label: "SKU", Value: "sku_100", Emphasis: "neutral"},
			},
			EditableFields: []pack.ApprovalEditableField{
				{ID: "delta", Label: "调账数量", Type: "number", Min: floatPtr(-50), Max: floatPtr(50), Value: -20},
			},
		},
	}
}

func TestCAPv1_SecurityChecksRevisionDriftTimeoutAndReconcile(t *testing.T) {
	store := NewMemoryTenantApprovalStore()
	inv := &stubInvoker{readbackData: map[string]any{"delta": -30}}
	capState := &stubCapState{packDigest: "sha256:pack_v1", specHash: "sha256:spec_v1", tier: pack.EvidenceTierRuntimeValidated}
	sec := &stubSecHooks{epoch: 1, allowPerm: true, snapHash: "sha256:snap_v1"}
	svc, err := NewCAPv1Service(store, inv, capState, sec)
	if err != nil {
		t.Fatalf("new svc: %v", err)
	}

	pA := &auth.Principal{Sub: "u_a", TenantID: "tenant-a", Env: "prod", PolicyEpoch: 1}
	pB := &auth.Principal{Sub: "u_b", TenantID: "tenant-b", Env: "prod", PolicyEpoch: 1}

	staged, err := svc.StagePlan(context.Background(), pA, makeSamplePlan("chg_001"))
	if err != nil {
		t.Fatalf("stage: %v", err)
	}

	// Cross-tenant hub.change.get MUST return 404 ErrCAPPlanNotFound
	if _, err := svc.GetPlan(context.Background(), pB, "chg_001"); !errors.Is(err, ErrCAPPlanNotFound) {
		t.Fatalf("expected 404 across tenants, got %v", err)
	}

	// Expired approval_session -> 401
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_exp",
		ExpiresAt: time.Now().Add(-1 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: staged.Review.Digest})
	if !errors.Is(err, ErrCAPTokenExpired) {
		t.Fatalf("expected ErrCAPTokenExpired, got %v", err)
	}

	// Wrong bound change_id -> 403
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_other", JTI: "jti_cid",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: staged.Review.Digest})
	if !errors.Is(err, ErrCAPChangeIDMismatch) {
		t.Fatalf("expected ErrCAPChangeIDMismatch, got %v", err)
	}

	// Permission revoked between Stage 1 and Stage 3 -> 403
	sec.allowPerm = false
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_perm",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: staged.Review.Digest})
	if !errors.Is(err, ErrCAPPermissionDenied) {
		t.Fatalf("expected ErrCAPPermissionDenied, got %v", err)
	}
	sec.allowPerm = true

	// JTI replay -> 401 TOKEN_REPLAYED
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_perm",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: staged.Review.Digest})
	if !errors.Is(err, ErrCAPTokenReplayed) {
		t.Fatalf("expected ErrCAPTokenReplayed on reused jti, got %v", err)
	}

	// PolicyEpoch bumped between Stage 1 and Stage 3 -> 401 TOKEN_REVOKED
	sec.epoch = 2
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_pe",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: staged.Review.Digest})
	if !errors.Is(err, ErrCAPTokenRevoked) {
		t.Fatalf("expected ErrCAPTokenRevoked, got %v", err)
	}
	sec.epoch = 1

	// Tampered action_digest -> 409 DIGEST_MISMATCH
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_dig",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: "sha256:tampered"})
	if !errors.Is(err, ErrCAPDigestMismatch) {
		t.Fatalf("expected ErrCAPDigestMismatch, got %v", err)
	}

	// Controlled revision exceeding CEL / bounds -> 422 GUARDRAIL_VIOLATION
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_rev_bad",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{
		Decision:     "allow_once",
		ActionDigest: staged.Review.Digest,
		Revision:     map[string]any{"delta": -80},
	})
	if !errors.Is(err, ErrCAPGuardrailViolated) {
		t.Fatalf("expected ErrCAPGuardrailViolated, got %v", err)
	}

	// Stale snapshot_hash -> 409 SNAPSHOT_STALE
	sec.snapHash = "sha256:snap_v2"
	_, err = svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_snap",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{Decision: "allow_once", ActionDigest: staged.Review.Digest})
	if !errors.Is(err, ErrCAPSnapshotStale) {
		t.Fatalf("expected ErrCAPSnapshotStale, got %v", err)
	}
	sec.snapHash = "sha256:snap_v1"

	// Valid controlled revision + downstream timeout -> ZERO retry, locked manual_review, then /reconcile!
	inv.writeErr = context.DeadlineExceeded
	resTimeout, err := svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_001", JTI: "jti_ok_timeout",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_001", ConfirmRequest{
		Decision:     "allow_once",
		ActionDigest: staged.Review.Digest,
		Revision:     map[string]any{"delta": -30},
	})
	if err != nil {
		t.Fatalf("timeout should transition to manual_review, got err=%v", err)
	}
	if resTimeout.Status != "manual_review" || !resTimeout.Locked || inv.writeCalls != 1 {
		t.Fatalf("expected single-dispatch manual_review lock, got %+v writes=%d", resTimeout, inv.writeCalls)
	}

	// Read-only /reconcile confirms proposed delta=-30 landed -> applied_reconciled + unlocked (still 1 write call!)
	recRes, err := svc.ReconcilePlan(context.Background(), pA, "chg_001")
	if err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	if recRes.Status != "applied_reconciled" || recRes.Locked || inv.writeCalls != 1 {
		t.Fatalf("expected applied_reconciled unlocked with zero extra writes, got %+v writes=%d", recRes, inv.writeCalls)
	}

	// Capability drift / stale invalidation -> 409 PLAN_CAPABILITY_STALE via HTTP handler!
	staged2, _ := svc.StagePlan(context.Background(), pA, makeSamplePlan("chg_002"))
	capState.tier = pack.EvidenceTierStale
	httpH := NewCAPv1HTTPHandler(svc, func(r *http.Request) (ApprovalSessionToken, error) {
		return ApprovalSessionToken{
			Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_002", JTI: "jti_http_stale",
			ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
		}, nil
	})
	body, _ := json.Marshal(ConfirmRequest{Decision: "allow_once", ActionDigest: staged2.Review.Digest})
	rr := httptest.NewRecorder()
	httpH.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/hub/api/v1/approvals/chg_002/confirm", bytes.NewReader(body)))
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 PLAN_CAPABILITY_STALE, got %d body=%s", rr.Code, rr.Body.String())
	}
}

func TestCAPv1_ConfirmCapturesReadbackAndSurfacesReadbackErrors(t *testing.T) {
	store := NewMemoryTenantApprovalStore()
	inv := &stubInvoker{readbackData: map[string]any{"available_qty": 100}}
	capState := &stubCapState{packDigest: "sha256:pack_v1", specHash: "sha256:spec_v1", tier: pack.EvidenceTierRuntimeValidated}
	sec := &stubSecHooks{epoch: 1, allowPerm: true, snapHash: "sha256:snap_v1"}
	svc, err := NewCAPv1Service(store, inv, capState, sec)
	if err != nil {
		t.Fatalf("new svc: %v", err)
	}
	pA := &auth.Principal{Sub: "u_a", TenantID: "tenant-a", Env: "prod", PolicyEpoch: 1}

	// 1. Successful readback is captured in ConfirmResult.Readback and plan.Readback.
	staged1, _ := svc.StagePlan(context.Background(), pA, makeSamplePlan("chg_rb_ok"))
	res1, err := svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_rb_ok", JTI: "jti_rb_ok",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_rb_ok", ConfirmRequest{Decision: "allow_once", ActionDigest: staged1.Review.Digest})
	if err != nil {
		t.Fatalf("confirm ok: %v", err)
	}
	if res1.Status != "applied" || res1.Readback["available_qty"] != 100 || res1.ReadbackError != "" {
		t.Fatalf("expected captured readback data, got %+v", res1)
	}

	// 2. Readback error MUST NOT be discarded: transitions to manual_review with lock held and ReadbackError set.
	inv.readbackErr = errors.New("upstream readback 503")
	staged2, _ := svc.StagePlan(context.Background(), pA, makeSamplePlan("chg_rb_err"))
	res2, err := svc.ConfirmPlan(context.Background(), ApprovalSessionToken{
		Principal: pA, TokenUse: "approval_session", BoundChangeID: "chg_rb_err", JTI: "jti_rb_err",
		ExpiresAt: time.Now().Add(5 * time.Minute), HasApproveScope: true,
	}, "chg_rb_err", ConfirmRequest{Decision: "allow_once", ActionDigest: staged2.Review.Digest})
	if err != nil {
		t.Fatalf("readback failure should transition to manual_review, got err=%v", err)
	}
	if res2.Status != "manual_review" || !res2.Locked || res2.ReadbackError == "" {
		t.Fatalf("expected manual_review with ReadbackError and lock held, got %+v", res2)
	}
}
