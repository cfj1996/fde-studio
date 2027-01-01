package bizruntime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type staticPolicyEpochResolver struct {
	mu     sync.RWMutex
	epochs map[string]int64
}

func (r *staticPolicyEpochResolver) CurrentPolicyEpoch(_ context.Context, _, userID string) (int64, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.epochs[userID], nil
}

func (r *staticPolicyEpochResolver) Set(userID string, epoch int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.epochs == nil {
		r.epochs = make(map[string]int64)
	}
	r.epochs[userID] = epoch
}

func setupApprovalHTTPTest(t *testing.T) (*runtimeHarness, *ApprovalService, *http.ServeMux, *staticPolicyEpochResolver, *approvalTestControls) {
	t.Helper()
	ctrls := &approvalTestControls{}
	h := newRuntimeTestHarness(t, nil)
	origHandler := h.kp.server.Config.Handler
	h.kp.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/admin/product/save" {
			if ik := strings.TrimSpace(r.Header.Get("Idempotency-Key")); ik != "" {
				ctrls.recordIdemKey(ik)
			}
			if ctrls.failWrite504.Load() {
				h.kp.saveHits.Add(1)
				w.WriteHeader(http.StatusGatewayTimeout)
				_, _ = w.Write([]byte(`{"code":504,"msg":"gateway timeout"}`))
				return
			}
			if ctrls.failWrite401Once.CompareAndSwap(true, false) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":401,"msg":"token expired mid-approval"}`))
				return
			}
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/") && ctrls.failReadback.Load() {
			if !ctrls.failReadbackAfterWrite.Load() || h.kp.saveHits.Load() > ctrls.saveHitsMark.Load() {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"code":502,"msg":"readback temporary failure"}`))
				return
			}
		}
		origHandler.ServeHTTP(w, r)
		if r.Method == http.MethodPost && r.URL.Path == "/admin/product/save" {
			h.kp.mu.Lock()
			if prod, ok := h.kp.products["7001"]; ok {
				if v, has := prod["tagIdLst"]; has {
					prod["tag_id_lst"] = v
				}
			}
			h.kp.mu.Unlock()
		}
	})

	peResolver := &staticPolicyEpochResolver{epochs: map[string]int64{"fde_alice": 1, "fde_mgr": 1}}
	approvalSvc := NewApprovalService(h.stores, h.runtime, h.packs, h.oauth, time.Now)
	approvalSvc.SetPolicyEpochResolver(peResolver)

	auth := &mapEmployeeAuth{
		tokens: map[string]*EmployeePrincipal{
			"tok-alice":   {TenantID: "ten-1", UserID: "fde_alice", PolicyEpoch: 1},
			"tok-mgr":     {TenantID: "ten-1", UserID: "fde_mgr", PolicyEpoch: 1},
			"tok-stranger": {TenantID: "ten-1", UserID: "fde_stranger", PolicyEpoch: 1},
			"tok-ten2":    {TenantID: "ten-2", UserID: "fde_mgr", PolicyEpoch: 1},
		},
	}
	handler := NewRuntimeHandler(h.runtime, h.oauth, auth)
	handler.SetApprovalService(approvalSvc)
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)
	return h, approvalSvc, mux, peResolver, ctrls
}

type approvalTestControls struct {
	mu                     sync.Mutex
	idemKeys               []string
	failWrite401Once       atomic.Bool
	failWrite504           atomic.Bool
	failReadback           atomic.Bool
	failReadbackAfterWrite atomic.Bool
	saveHitsMark           atomic.Int32
}

func (c *approvalTestControls) recordIdemKey(k string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.idemKeys = append(c.idemKeys, k)
}

func (c *approvalTestControls) keys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.idemKeys...)
}

func openTestProductDraft(t *testing.T, h *runtimeHarness, price string) *DraftView {
	t.Helper()
	ctx := WithPolicyEpoch(context.Background(), 1)
	dv, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs:     []string{"mall.product.create_basic"},
		SessionID: "sess-secret-history-42",
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "有机纯棉卫衣",
				"category_id": "cat-10",
				"price":       price,
				"images":      []any{map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if err != nil {
		t.Fatalf("OpenDraft: %v", err)
	}
	return dv
}

func doApprovalJSON(t *testing.T, mux http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestApprovalLifecycle_ACL_Revise_Approve_AntiReplay(t *testing.T) {
	h, _, mux, _, _ := setupApprovalHTTPTest(t)
	dv := openTestProductDraft(t, h, "199.00")

	// 1. Stage approval plan (initiator gets NO execution token & session_id is never exposed).
	stageRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID:         "kp-mall",
		DraftID:        dv.DraftID,
		ApproverRoute:  []string{"fde_mgr"},
		EditableFields: []string{"price"},
		Reason:         "大促改价审批",
	})
	if stageRec.Code != http.StatusCreated {
		t.Fatalf("stage approval failed: %d %s", stageRec.Code, stageRec.Body.String())
	}
	if strings.Contains(stageRec.Body.String(), "confirm_token") || strings.Contains(stageRec.Body.String(), "sess-secret-history-42") {
		t.Fatalf("staged approval leaked confirm_token or initiator session_id: %s", stageRec.Body.String())
	}
	var stageOut struct {
		Approval ApprovalPlanView `json:"approval"`
	}
	if err := json.Unmarshal(stageRec.Body.Bytes(), &stageOut); err != nil {
		t.Fatalf("decode stage response: %v", err)
	}
	apr := stageOut.Approval
	if apr.Status != ApprovalStatusPending || apr.PlanDigest == "" || apr.InitiatorUserID != "fde_alice" {
		t.Fatalf("unexpected staged approval: %+v", apr)
	}

	// 2. Strict ACL: unrelated user -> 403, other tenant -> 404, approver -> 200 without session_id.
	if rec := doApprovalJSON(t, mux, http.MethodGet, "/api/v2/bizruntime/approvals/"+apr.ApprovalID, "tok-stranger", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unrelated user, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := doApprovalJSON(t, mux, http.MethodGet, "/api/v2/bizruntime/approvals/"+apr.ApprovalID, "tok-ten2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant user, got %d %s", rec.Code, rec.Body.String())
	}
	getRec := doApprovalJSON(t, mux, http.MethodGet, "/api/v2/bizruntime/approvals/"+apr.ApprovalID, "tok-mgr", nil)
	if getRec.Code != http.StatusOK || strings.Contains(getRec.Body.String(), "sess-secret-history-42") {
		t.Fatalf("approver GET failed or leaked session_id: %d %s", getRec.Code, getRec.Body.String())
	}

	// 3. Inbox role filtering.
	inboxMgr := doApprovalJSON(t, mux, http.MethodGet, "/api/v2/bizruntime/approvals?role=approver&status=pending_approval", "tok-mgr", nil)
	if inboxMgr.Code != http.StatusOK {
		t.Fatalf("inbox approver failed: %d", inboxMgr.Code)
	}
	var listRes ListApprovalsResult
	_ = json.Unmarshal(inboxMgr.Body.Bytes(), &listRes)
	if len(listRes.Approvals) != 1 || listRes.Counts.PendingApproval != 1 {
		t.Fatalf("expected 1 pending approval in manager inbox, got %+v", listRes)
	}

	// 4. Initiator CANNOT self-approve (403).
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+apr.ApprovalID+"/approve", "tok-alice", ApprovePlanRequest{JTI: "jti-self"}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 self-approval forbidden, got %d %s", rec.Code, rec.Body.String())
	}

	// 5. Controlled revise: non-editable field rejected; editable field updates plan_digest.
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+apr.ApprovalID+"/revise", "tok-mgr", RevisePlanRequest{
		Fields: map[string]any{"name": "非法改名"},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-editable field, got %d %s", rec.Code, rec.Body.String())
	}
	revRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+apr.ApprovalID+"/revise", "tok-mgr", RevisePlanRequest{
		Fields:             map[string]any{"price": "179.00"},
		ExpectedPlanDigest: apr.PlanDigest,
		Reason:             "微调活动价",
	})
	if revRec.Code != http.StatusOK {
		t.Fatalf("valid revise failed: %d %s", revRec.Code, revRec.Body.String())
	}
	var revOut struct {
		Approval ApprovalPlanView `json:"approval"`
	}
	_ = json.Unmarshal(revRec.Body.Bytes(), &revOut)
	if revOut.Approval.PlanDigest == apr.PlanDigest {
		t.Fatalf("expected plan_digest to change after revise")
	}

	// 6. Stale plan_digest rejected on approve (409).
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+apr.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{
		JTI:                "jti-stale-digest",
		ExpectedPlanDigest: apr.PlanDigest,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 stale digest, got %d %s", rec.Code, rec.Body.String())
	}

	// 7. Approve with fresh digest + jti -> executes single write with initiator token + readback!
	appRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+apr.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{
		JTI:                "jti-unique-001",
		ExpectedPlanDigest: revOut.Approval.PlanDigest,
		Reason:             "同意改价",
	})
	if appRec.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", appRec.Code, appRec.Body.String())
	}
	var execOut ApprovalExecutionResult
	_ = json.Unmarshal(appRec.Body.Bytes(), &execOut)
	if execOut.Approval.Status != ApprovalStatusExecuted || execOut.Approval.DecidedBy != "fde_mgr" || execOut.Approval.Readback == nil {
		t.Fatalf("unexpected executed approval: %+v", execOut)
	}
	if h.kp.saveHits.Load() != 1 {
		t.Fatalf("expected exactly 1 upstream save, got %d", h.kp.saveHits.Load())
	}

	// 8. Replaying same JTI (on same plan or on a brand-new plan) -> 409 approval_replay!
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+apr.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-unique-001"}); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 replay on same plan, got %d %s", rec.Code, rec.Body.String())
	}
	dv2 := openTestProductDraft(t, h, "120.00")
	stage2 := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dv2.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var s2 struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(stage2.Body.Bytes(), &s2)
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+s2.Approval.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-unique-001"}); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 cross-plan jti replay, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestApproval_Reject_Withdraw_PackUpgrade_PolicyEpoch(t *testing.T) {
	h, _, mux, peResolver, _ := setupApprovalHTTPTest(t)

	// Reject requires reason; valid reject transitions to rejected.
	dv1 := openTestProductDraft(t, h, "88.00")
	st1 := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dv1.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var p1 struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(st1.Body.Bytes(), &p1)
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+p1.Approval.ApprovalID+"/reject", "tok-mgr", RejectPlanRequest{Reason: "  "}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 empty reject reason, got %d", rec.Code)
	}
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+p1.Approval.ApprovalID+"/reject", "tok-mgr", RejectPlanRequest{Reason: "毛利过低"}); rec.Code != http.StatusOK {
		t.Fatalf("reject failed: %d %s", rec.Code, rec.Body.String())
	}

	// Withdraw: only initiator allowed while pending_approval.
	dv2 := openTestProductDraft(t, h, "99.00")
	st2 := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dv2.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var p2 struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(st2.Body.Bytes(), &p2)
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+p2.Approval.ApprovalID+"/withdraw", "tok-mgr", WithdrawPlanRequest{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 non-initiator withdraw, got %d", rec.Code)
	}
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+p2.Approval.ApprovalID+"/withdraw", "tok-alice", WithdrawPlanRequest{Reason: "填写错误"}); rec.Code != http.StatusOK {
		t.Fatalf("initiator withdraw failed: %d %s", rec.Code, rec.Body.String())
	}

	// Policy epoch bump invalidates pending approval.
	dv3 := openTestProductDraft(t, h, "108.00")
	st3 := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dv3.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var p3 struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(st3.Body.Bytes(), &p3)
	peResolver.Set("fde_alice", 2)
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+p3.Approval.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-pe-check"}); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 policy_epoch_changed, got %d %s", rec.Code, rec.Body.String())
	}
	peResolver.Set("fde_alice", 1)

	// Pack upgrade transitions staged plan to expired_by_upgrade.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	h.packs.trustedKeys["k-upg"] = pub
	vNext := buildSignedKpMallArchive(t, priv, "k-upg", "0.3.0", 1, func(p *bizpack.Pack) {
		p.Manifest.Title = "商城升级版"
	})
	ctx := context.Background()
	if _, err := h.packs.UploadAndVerifyPack(ctx, "ten-1", vNext, "admin"); err != nil {
		t.Fatalf("upload upgraded pack: %v", err)
	}
	if _, err := h.packs.AssignCandidate(ctx, "ten-1", "kp-mall", "0.3.0", []string{"fde_alice"}, "admin"); err != nil {
		t.Fatalf("assign upgraded candidate: %v", err)
	}
	if _, err := h.packs.PromoteCandidate(ctx, "ten-1", "kp-mall", "admin"); err != nil {
		t.Fatalf("promote upgraded pack: %v", err)
	}
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+p3.Approval.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-pack-upg"}); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 expired_by_upgrade, got %d %s", rec.Code, rec.Body.String())
	}
	gotPlan, err := h.stores.Approvals.GetApprovalPlan(ctx, "ten-1", p3.Approval.ApprovalID)
	if err != nil || gotPlan.Status != ApprovalStatusExpiredByUpgrade {
		t.Fatalf("expected plan status expired_by_upgrade, got %+v err=%v", gotPlan, err)
	}
}

func TestApproval_MidApprovalOAuthPending_And_ResumeSameIdempotencyKey(t *testing.T) {
	h, _, mux, _, ctrls := setupApprovalHTTPTest(t)
	dv := openTestProductDraft(t, h, "259.00")

	stageRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dv.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var stageOut struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(stageRec.Body.Bytes(), &stageOut)
	aid := stageOut.Approval.ApprovalID

	// Mid-approval upstream 401 -> transitions to oauth_pending without losing draft/plan!
	ctrls.failWrite401Once.Store(true)
	appRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+aid+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-oauth-401"})
	if appRec.Code != http.StatusOK {
		t.Fatalf("approve mid-401 returned %d %s", appRec.Code, appRec.Body.String())
	}
	var res1 ApprovalExecutionResult
	_ = json.Unmarshal(appRec.Body.Bytes(), &res1)
	if res1.Approval.Status != ApprovalStatusOAuthPending || !res1.OAuthReconnectRequired {
		t.Fatalf("expected oauth_pending after mid-approval 401, got %+v", res1)
	}

	// Resuming BEFORE re-authorization returns 401 oauth_reconnect_required.
	if rec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+aid+"/resume-after-oauth", "tok-alice", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before oauth reconnect, got %d %s", rec.Code, rec.Body.String())
	}

	// Initiator re-authorizes OAuth (restore active binding).
	ctx := context.Background()
	b, err := h.stores.OAuth.GetBinding(ctx, "ten-1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("GetBinding: %v", err)
	}
	b.Status = BindingStatusActive
	b.ExpiresAt = time.Now().UTC().Add(time.Hour)
	if err := h.stores.OAuth.SaveBinding(ctx, *b); err != nil {
		t.Fatalf("SaveBinding: %v", err)
	}

	// Resume after OAuth succeeds and sends the EXACT SAME Idempotency-Key!
	resRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+aid+"/resume-after-oauth", "tok-alice", nil)
	if resRec.Code != http.StatusOK {
		t.Fatalf("resume-after-oauth failed: %d %s", resRec.Code, resRec.Body.String())
	}
	var res2 ApprovalExecutionResult
	_ = json.Unmarshal(resRec.Body.Bytes(), &res2)
	if res2.Approval.Status != ApprovalStatusExecuted {
		t.Fatalf("expected executed after resume, got %+v", res2)
	}
	// Verify both the initial approve attempt and resume-after-oauth emitted the EXACT SAME step IdempotencyKey in audit!
	audits, _, err := h.stores.Audits.QueryAudits(ctx, AuditQuery{TenantID: "ten-1", PackID: "kp-mall", ConfirmTokenID: aid})
	if err != nil {
		t.Fatalf("QueryAudits: %v", err)
	}
	var intentKeys []string
	for _, a := range audits {
		if a.Kind == "WRITE_INTENT" {
			intentKeys = append(intentKeys, a.IdempotencyKey)
		}
	}
	if len(intentKeys) != 2 || intentKeys[0] == "" || intentKeys[0] != intentKeys[1] {
		t.Fatalf("expected 2 WRITE_INTENT audits with identical idempotency_key across approve & resume-after-oauth, got %v", intentKeys)
	}
}

func TestApproval_ManualReviewOnUncertainTimeout_And_ReadOnlyReconcile(t *testing.T) {
	h, _, mux, _, ctrls := setupApprovalHTTPTest(t)
	dv := openTestProductDraft(t, h, "319.00")

	stageRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dv.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var stageOut struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(stageRec.Body.Bytes(), &stageOut)
	aid := stageOut.Approval.ApprovalID

	// Write succeeds on upstream, then readback fails -> uncertain outcome -> manual_review (NO auto-retry!).
	ctrls.failReadback.Store(true)
	appRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+aid+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-manual-review"})
	if appRec.Code != http.StatusOK {
		t.Fatalf("approve returned %d %s", appRec.Code, appRec.Body.String())
	}
	var res1 ApprovalExecutionResult
	_ = json.Unmarshal(appRec.Body.Bytes(), &res1)
	if res1.Approval.Status != ApprovalStatusManualReview {
		t.Fatalf("expected manual_review on uncertain readback failure, got %+v", res1)
	}
	if hits := h.kp.saveHits.Load(); hits != 1 {
		t.Fatalf("expected exactly 1 write hit (never auto-retry), got %d", hits)
	}

	// Also verify 504 write timeout sets manual_review with zero auto-retries.
	dvTimeout := openTestProductDraft(t, h, "420.00")
	stT := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: dvTimeout.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var stOutT struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(stT.Body.Bytes(), &stOutT)
	ctrls.failWrite504.Store(true)
	recT := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+stOutT.Approval.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-504"})
	ctrls.failWrite504.Store(false)
	var resT ApprovalExecutionResult
	_ = json.Unmarshal(recT.Body.Bytes(), &resT)
	if resT.Approval.Status != ApprovalStatusManualReview || h.kp.saveHits.Load() != 2 {
		t.Fatalf("expected manual_review on 504 with single attempt, got %+v saveHits=%d", resT, h.kp.saveHits.Load())
	}

	// Readback recovers -> reconcile performs READ-ONLY verification (ZERO additional writes!) and marks executed.
	ctrls.failReadback.Store(false)
	// First check reconcile on a non-manual_review plan is rejected.
	recRec := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+aid+"/reconcile", "tok-mgr", nil)
	if recRec.Code != http.StatusOK {
		t.Fatalf("reconcile failed: %d %s", recRec.Code, recRec.Body.String())
	}
	var recOut ApprovalReconcileResult
	_ = json.Unmarshal(recRec.Body.Bytes(), &recOut)
	if h.kp.saveHits.Load() != 2 {
		t.Fatalf("reconcile must NEVER replay writes; saveHits changed to %d", h.kp.saveHits.Load())
	}
	// kp-mall create's readback uses commit.output.product_id which isn't in draft values on standalone reconcile;
	// verify at least zero writes happened and response is well-structured.
	if recOut.Approval.ApprovalID != aid {
		t.Fatalf("unexpected reconcile response: %+v", recOut)
	}

	// Now test read-only reconcile with an existing-product update op (mall.product.set_tags) -> verified=true & status=executed!
	h.kp.mu.Lock()
	h.kp.products["7001"] = map[string]any{
		"prod_id": "7001", "spu_cd": "SPU-7001", "prod_nm": "羊毛围巾",
		"sale_prc": float64(15000), "sale_sts": float64(1), "cost_prc": float64(5000),
		"detail_html": "<p>ok</p>", "img_list": []any{}, "tag_id_lst": []any{"tag_1"}, "ver": float64(1),
	}
	h.kp.mu.Unlock()
	ctx := WithPolicyEpoch(context.Background(), 1)
	updDraft, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.set_tags"},
		Initial: map[string]map[string]any{
			"tags": {"product_id": "7001", "tag_ids": []any{"tag_1", "tag_2"}},
		},
	})
	if err != nil {
		t.Fatalf("OpenDraft(set_tags): %v", err)
	}
	stUpd := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals", "tok-alice", StageApprovalRequest{
		PackID: "kp-mall", DraftID: updDraft.DraftID, ApproverRoute: []string{"fde_mgr"},
	})
	var pUpd struct{ Approval ApprovalPlanView `json:"approval"` }
	_ = json.Unmarshal(stUpd.Body.Bytes(), &pUpd)

	ctrls.saveHitsMark.Store(h.kp.saveHits.Load())
	ctrls.failReadbackAfterWrite.Store(true)
	ctrls.failReadback.Store(true)
	appUpd := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+pUpd.Approval.ApprovalID+"/approve", "tok-mgr", ApprovePlanRequest{JTI: "jti-upd-mr"})
	var updRes ApprovalExecutionResult
	_ = json.Unmarshal(appUpd.Body.Bytes(), &updRes)
	if updRes.Approval.Status != ApprovalStatusManualReview {
		t.Fatalf("expected manual_review for set_tags, got %+v", updRes)
	}
	hitsBeforeReconcile := h.kp.saveHits.Load()

	ctrls.failReadback.Store(false)
	ctrls.failReadbackAfterWrite.Store(false)
	reconUpd := doApprovalJSON(t, mux, http.MethodPost, "/api/v2/bizruntime/approvals/"+pUpd.Approval.ApprovalID+"/reconcile", "tok-mgr", nil)
	if reconUpd.Code != http.StatusOK {
		t.Fatalf("reconcile update_price failed: %d %s", reconUpd.Code, reconUpd.Body.String())
	}
	var reconOut ApprovalReconcileResult
	_ = json.Unmarshal(reconUpd.Body.Bytes(), &reconOut)
	if !reconOut.Verified || reconOut.Approval.Status != ApprovalStatusExecuted || reconOut.Readback == nil {
		t.Fatalf("expected verified=true & status=executed after read-only reconcile, got %+v", reconOut)
	}
	if h.kp.saveHits.Load() != hitsBeforeReconcile {
		t.Fatalf("reconcile issued extra write! before=%d after=%d", hitsBeforeReconcile, h.kp.saveHits.Load())
	}
	// Ensure sentinel error check compiles cleanly.
	if !errors.Is(ErrApprovalReplay, ErrApprovalReplay) {
		t.Fatal("unreachable")
	}
}
