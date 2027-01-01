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
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

type countingPackStore struct {
	PackStore
	getMetaCalls    atomic.Int32
	getVersionCalls atomic.Int32
	failGetVersion  atomic.Bool
}

func (c *countingPackStore) GetVersionMeta(ctx context.Context, tenantID, packID, version string) (*PackVersionMeta, error) {
	c.getMetaCalls.Add(1)
	return c.PackStore.GetVersionMeta(ctx, tenantID, packID, version)
}

func (c *countingPackStore) GetVersion(ctx context.Context, tenantID, packID, version string) (*PackVersionRecord, error) {
	c.getVersionCalls.Add(1)
	if c.failGetVersion.Load() {
		return nil, errors.New("simulated storage read error")
	}
	return c.PackStore.GetVersion(ctx, tenantID, packID, version)
}

func newApprovalTestHarness(t *testing.T) (*http.ServeMux, *Stores, *PackService, *ReleaseService, *ReleaseApprovalService, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kek := bytes.Repeat([]byte{0x44}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatal(err)
	}
	stores := NewMemoryStores()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	packs := NewPackService(stores, map[string]ed25519.PublicKey{"dev-k1": pub}, 1, nowFn)
	oauth := NewOAuthService(stores, cipher, OAuthServiceOptions{Now: nowFn})
	relSvc := NewReleaseService(stores, packs, cipher, true, nowFn)
	auth := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		"tok-dev":      {UserID: "dev_alice", TenantID: "t_gov", Role: control.RolePackSubmitter},
		"tok-admin-a":  {UserID: "admin_bob", TenantID: "t_gov", Role: control.RolePlatformAdmin},
		"tok-admin-b":  {UserID: "admin_carol", TenantID: "t_gov", Role: control.RolePlatformAdmin},
		"tok-auditor":  {UserID: "aud_dave", TenantID: "t_gov", Role: control.RoleAuditor},
		"tok-dev-same": {UserID: "admin_bob", TenantID: "t_gov", Role: control.RolePlatformAdmin},
	})
	h := NewControlHandler(packs, oauth, stores, auth)
	h.SetReleaseService(relSvc)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	return mux, stores, packs, relSvc, h.approvals, priv
}

func doJSONReq(mux *http.ServeMux, method, path, token, body string) *httptest.ResponseRecorder {
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestReleaseApprovalWorkflow_SoDStagingGateHighRiskAndReject(t *testing.T) {
	mux, _, _, _, _, priv := newApprovalTestHarness(t)

	// 1. Non-semver upload must be rejected with 400.
	badVer := buildSignedKpMallArchive(t, priv, "dev-k1", "invalid_ver", 1, nil)
	reqBad := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload", bytes.NewReader(badVer))
	reqBad.Header.Set("Authorization", "Bearer tok-dev")
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("non-semver upload status = %d, want 400: %s", recBad.Code, recBad.Body.String())
	}

	// 2. Upload v1.0.0 with target_env=prod -> auto-creates pending_review release request!
	v100 := buildSignedTestPack(t, priv, "kp-mall", "1.0.0", false)
	reqUp := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload?target_env=prod", bytes.NewReader(v100))
	reqUp.Header.Set("Authorization", "Bearer tok-admin-a")
	recUp := httptest.NewRecorder()
	mux.ServeHTTP(recUp, reqUp)
	if recUp.Code != http.StatusCreated {
		t.Fatalf("upload target_env=prod status = %d, want 201: %s", recUp.Code, recUp.Body.String())
	}
	var upResp struct {
		PackID           string `json:"pack_id"`
		Version          string `json:"version"`
		ReleaseRequestID string `json:"release_request_id"`
		ApprovalStatus   string `json:"approval_status"`
		StagingVerified  bool   `json:"staging_verified"`
	}
	if err := json.Unmarshal(recUp.Body.Bytes(), &upResp); err != nil {
		t.Fatal(err)
	}
	if upResp.PackID != "kp-mall" || upResp.Version != "1.0.0" || upResp.ReleaseRequestID == "" || upResp.ApprovalStatus != ReleaseStatusPendingReview || upResp.StagingVerified {
		t.Fatalf("unexpected prod upload response: %+v", upResp)
	}

	// 3. Strict SoD: admin_bob cannot approve their own release request -> 403 sod_violation.
	recSoD := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+upResp.ReleaseRequestID+"/approve", "tok-admin-a", `{"decision_note":"lgtm","emergency_override":true,"override_reason":"hotfix"}`)
	if recSoD.Code != http.StatusForbidden || !strings.Contains(recSoD.Body.String(), "sod_violation") {
		t.Fatalf("SoD violation status = %d body = %s", recSoD.Code, recSoD.Body.String())
	}

	// 4. Empty release_notes & decision_note -> 400 invalid_input.
	recNoNote := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+upResp.ReleaseRequestID+"/approve", "tok-admin-b", `{}`)
	if recNoNote.Code != http.StatusBadRequest {
		t.Fatalf("missing notes status = %d, want 400: %s", recNoNote.Code, recNoNote.Body.String())
	}

	// 5. Staging promotion gate: unverified in staging without emergency override -> 409 staging_verification_required.
	recNoStage := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+upResp.ReleaseRequestID+"/approve", "tok-admin-b", `{"decision_note":"ship it"}`)
	if recNoStage.Code != http.StatusConflict || !strings.Contains(recNoStage.Body.String(), "staging_verification_required") {
		t.Fatalf("staging gate status = %d body = %s", recNoStage.Code, recNoStage.Body.String())
	}
	// Emergency override without reason still blocked.
	recNoReason := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+upResp.ReleaseRequestID+"/approve", "tok-admin-b", `{"decision_note":"ship","emergency_override":true}`)
	if recNoReason.Code != http.StatusConflict || !strings.Contains(recNoReason.Body.String(), "staging_verification_required") {
		t.Fatalf("override without reason status = %d body = %s", recNoReason.Code, recNoReason.Body.String())
	}
	// Emergency override WITH reason succeeds and activates v1.0.0 in prod!
	recOverrideOK := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+upResp.ReleaseRequestID+"/approve", "tok-admin-b", `{"decision_note":"approved hotfix","emergency_override":true,"override_reason":"P0 incident SEV-1"}`)
	if recOverrideOK.Code != http.StatusOK {
		t.Fatalf("emergency override approve status = %d body = %s", recOverrideOK.Code, recOverrideOK.Body.String())
	}

	// 6. Upload v1.1.0 with modified guardrail rule expr (high-risk!), deploy to staging first, then submit for prod review.
	v110 := buildSignedKpMallArchive(t, priv, "dev-k1", "1.1.0", 1, func(p *bizpack.Pack) {
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.set_level_price" && len(p.Operations[i].Rules) > 0 {
				p.Operations[i].Rules[0].Expr = "true"
			}
		}
	})
	reqUp2 := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload?target_env=staging&auto_deploy=true&release_notes=rule+update", bytes.NewReader(v110))
	reqUp2.Header.Set("Authorization", "Bearer tok-admin-a")
	recUp2 := httptest.NewRecorder()
	mux.ServeHTTP(recUp2, reqUp2)
	if recUp2.Code != http.StatusCreated {
		t.Fatalf("upload staging v1.1.0 status = %d body = %s", recUp2.Code, recUp2.Body.String())
	}

	// Submit two pending requests for v1.1.0 to verify superseding on approve.
	recSub1 := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests", "tok-dev", `{"pack_id":"kp-mall","version":"1.1.0","env_id":"prod","release_notes":"first req"}`)
	if recSub1.Code != http.StatusCreated {
		t.Fatalf("submit req1 status = %d body = %s", recSub1.Code, recSub1.Body.String())
	}
	var sub1 struct {
		ReleaseRequest ReleaseRequest `json:"release_request"`
	}
	_ = json.Unmarshal(recSub1.Body.Bytes(), &sub1)
	if !sub1.ReleaseRequest.StagingVerified || sub1.ReleaseRequest.RiskLevel != bizpack.RiskLevelHigh || sub1.ReleaseRequest.DiffSummary.HighRiskCount == 0 {
		t.Fatalf("expected staging_verified=true and high-risk diff, got %+v", sub1.ReleaseRequest)
	}

	recSub2 := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests", "tok-dev", `{"pack_id":"kp-mall","version":"1.1.0","env_id":"prod","release_notes":"second req"}`)
	var sub2 struct {
		ReleaseRequest ReleaseRequest `json:"release_request"`
	}
	_ = json.Unmarshal(recSub2.Body.Bytes(), &sub2)

	// Approve without confirm_high_risk -> 409 high_risk_confirm_required.
	recHighBlock := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+sub2.ReleaseRequest.ID+"/approve", "tok-admin-b", `{"decision_note":"looks ok"}`)
	if recHighBlock.Code != http.StatusConflict || !strings.Contains(recHighBlock.Body.String(), "high_risk_confirm_required") {
		t.Fatalf("high risk block status = %d body = %s", recHighBlock.Code, recHighBlock.Body.String())
	}

	// Approve WITH confirm_high_risk: true -> 200 OK, activates v1.1.0, supersedes sub1!
	recHighOK := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+sub2.ReleaseRequest.ID+"/approve", "tok-admin-b", `{"decision_note":"reviewed guardrail change","confirm_high_risk":true}`)
	if recHighOK.Code != http.StatusOK {
		t.Fatalf("high risk approve status = %d body = %s", recHighOK.Code, recHighOK.Body.String())
	}

	// Verify list requests shows sub1 superseded and sub2 active.
	recList := doJSONReq(mux, http.MethodGet, "/control/v2/bizruntime/release-requests?pack_id=kp-mall&env_id=prod", "tok-auditor", "")
	if recList.Code != http.StatusOK {
		t.Fatalf("list release requests status = %d", recList.Code)
	}
	var listResp struct {
		Items []ReleaseRequest `json:"items"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &listResp)
	statusByID := map[string]string{}
	for _, it := range listResp.Items {
		statusByID[it.ID] = it.Status
	}
	if statusByID[sub1.ReleaseRequest.ID] != ReleaseStatusSuperseded || statusByID[sub2.ReleaseRequest.ID] != ReleaseStatusActive {
		t.Fatalf("expected sub1=superseded sub2=active, got %+v", statusByID)
	}

	// 7. Reject workflow: empty decision_note -> 400; non-empty -> rejected + audit event.
	v120 := buildSignedTestPack(t, priv, "kp-mall", "1.2.0", false)
	reqUp3 := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload?target_env=prod&release_notes=v1.2", bytes.NewReader(v120))
	reqUp3.Header.Set("Authorization", "Bearer tok-dev")
	recUp3 := httptest.NewRecorder()
	mux.ServeHTTP(recUp3, reqUp3)
	var up3 struct {
		ReleaseRequestID string `json:"release_request_id"`
	}
	_ = json.Unmarshal(recUp3.Body.Bytes(), &up3)

	recRejEmpty := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+up3.ReleaseRequestID+"/reject", "tok-admin-b", `{"decision_note":""}`)
	if recRejEmpty.Code != http.StatusBadRequest {
		t.Fatalf("reject without note status = %d, want 400", recRejEmpty.Code)
	}
	recRejOK := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+up3.ReleaseRequestID+"/reject", "tok-admin-b", `{"decision_note":"missing perf benchmark"}`)
	if recRejOK.Code != http.StatusOK || !strings.Contains(recRejOK.Body.String(), `"rejected"`) {
		t.Fatalf("reject status = %d body = %s", recRejOK.Code, recRejOK.Body.String())
	}

	// 8. Release audit trail contains upload, submit_review, approve, deploy, reject.
	recAud := doJSONReq(mux, http.MethodGet, "/control/v2/bizruntime/release-audit?pack_id=kp-mall", "tok-auditor", "")
	if recAud.Code != http.StatusOK {
		t.Fatalf("release audit status = %d body = %s", recAud.Code, recAud.Body.String())
	}
	var audResp struct {
		Items []ReleaseAuditEvent `json:"items"`
	}
	_ = json.Unmarshal(recAud.Body.Bytes(), &audResp)
	actions := map[string]bool{}
	for _, ev := range audResp.Items {
		actions[ev.Action] = true
	}
	for _, want := range []string{ReleaseAuditUpload, ReleaseAuditSubmitReview, ReleaseAuditApprove, ReleaseAuditDeploy, ReleaseAuditReject} {
		if !actions[want] {
			t.Fatalf("missing audit action %q in %+v", want, actions)
		}
	}
}

func TestVersionRevocationRollbackTargetAndFailClosedDeploy(t *testing.T) {
	mux, stores, packs, relSvc, _, priv := newApprovalTestHarness(t)
	ctx := context.Background()

	for _, ver := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		raw := buildSignedTestPack(t, priv, "kp-mall", ver, false)
		if _, err := packs.UploadAndVerifyPack(ctx, "t_gov", raw, "dev_alice"); err != nil {
			t.Fatal(err)
		}
		if _, err := relSvc.DeployToEnv(ctx, "t_gov", "kp-mall", "prod", DeployEnvRequest{Version: ver}, "admin_bob"); err != nil {
			t.Fatal(err)
		}
	}

	// Roll back directly to arbitrary historical version 1.0.0 (even though prev_version is 1.1.0).
	recRB := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/envs/prod/rollback", "tok-admin-a", `{"target_version":"1.0.0"}`)
	if recRB.Code != http.StatusOK || !strings.Contains(recRB.Body.String(), `"active_version":"1.0.0"`) {
		t.Fatalf("arbitrary target_version rollback status = %d body = %s", recRB.Code, recRB.Body.String())
	}

	// Revoke 1.1.0 -> blocks both deploy and rollback to 1.1.0!
	recRev := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/versions/1.1.0/revoke", "tok-admin-a", `{"reason":"CVE-2026-9999"}`)
	if recRev.Code != http.StatusOK || !strings.Contains(recRev.Body.String(), `"status":"revoked"`) {
		t.Fatalf("revoke status = %d body = %s", recRev.Code, recRev.Body.String())
	}
	recDepRev := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/envs/prod/deploy", "tok-admin-a", `{"version":"1.1.0"}`)
	if recDepRev.Code != http.StatusConflict || !strings.Contains(recDepRev.Body.String(), "version_revoked") {
		t.Fatalf("deploy revoked version status = %d body = %s", recDepRev.Code, recDepRev.Body.String())
	}
	recRBRev := doJSONReq(mux, http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/envs/prod/rollback", "tok-admin-a", `{"target_version":"1.1.0"}`)
	if recRBRev.Code != http.StatusConflict || !strings.Contains(recRBRev.Body.String(), "version_revoked") {
		t.Fatalf("rollback to revoked version status = %d body = %s", recRBRev.Code, recRBRev.Body.String())
	}

	// Fail-closed DeployToEnv: if DiffVersions errors, DeployToEnv must NOT silently succeed.
	mem := stores.Packs.(*MemoryStore)
	counting := &countingPackStore{PackStore: mem}
	failStores := *stores
	failStores.Packs = counting
	failPacks := NewPackService(&failStores, packs.trustedKeys, 1, nil)
	failRel := NewReleaseService(&failStores, failPacks, nil, true, nil)
	counting.failGetVersion.Store(true)
	if _, err := failRel.DeployToEnv(ctx, "t_gov", "kp-mall", "prod", DeployEnvRequest{Version: "1.2.0"}, "admin_bob"); err == nil {
		t.Fatal("expected DeployToEnv to fail closed when DiffVersions errors, but got nil")
	}
}

func TestCacheMetaSplitAndInvalidatorEviction(t *testing.T) {
	ctx := context.Background()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	baseStores := NewMemoryStores()
	counting := &countingPackStore{PackStore: baseStores.Packs}
	stores := *baseStores
	stores.Packs = counting

	// Upload with one service, then read with a cold-cache service to test cold miss -> warm hits -> eviction.
	uploader := NewPackService(&stores, map[string]ed25519.PublicKey{"dev-k1": pub}, 1, nil)
	raw := buildSignedTestPack(t, priv, "kp-mall", "1.0.0", false)
	sum, err := uploader.UploadAndVerifyPack(ctx, "ten-cache", raw, "dev")
	if err != nil {
		t.Fatal(err)
	}

	reader := NewPackService(&stores, map[string]ed25519.PublicKey{"dev-k1": pub}, 1, nil)
	inv := NewPackCacheInvalidator(nil, "")
	reader.SetInvalidator(inv)

	// 1st call: cache miss -> GetVersionMeta (1) + GetVersion (1).
	if _, err := reader.GetVerifiedVersion(ctx, "ten-cache", "kp-mall", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if counting.getMetaCalls.Load() != 1 || counting.getVersionCalls.Load() != 1 {
		t.Fatalf("cold miss counts: meta=%d getVersion=%d, want 1/1", counting.getMetaCalls.Load(), counting.getVersionCalls.Load())
	}

	// 2nd & 3rd calls: cache hit -> GetVersionMeta increments, GetVersion stays 1 (ZERO BYTEA read)!
	for i := 0; i < 2; i++ {
		if _, err := reader.GetVerifiedVersion(ctx, "ten-cache", "kp-mall", "1.0.0"); err != nil {
			t.Fatal(err)
		}
	}
	if counting.getMetaCalls.Load() != 3 || counting.getVersionCalls.Load() != 1 {
		t.Fatalf("warm hit counts: meta=%d getVersion=%d, want 3/1", counting.getMetaCalls.Load(), counting.getVersionCalls.Load())
	}

	// Publish invalidation event -> evicts local LRU -> next load reads GetVersion again (2).
	if err := inv.Publish(ctx, PackCacheInvalidationEvent{
		TenantID: "ten-cache", PackID: "kp-mall", Version: "1.0.0", BundleSHA256: sum.BundleSHA256, Action: InvalidationActionActivate,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.GetVerifiedVersion(ctx, "ten-cache", "kp-mall", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if counting.getVersionCalls.Load() != 2 {
		t.Fatalf("after invalidation getVersionCalls = %d, want 2", counting.getVersionCalls.Load())
	}
}

func TestInFlightSessionVersionPinningAndRevocationAbort(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeTestHarness(t, nil) // prod starts at 0.2.0

	// 1. Open draft pinned to 0.2.0 (missing price initially so PatchDraft completes it).
	dv, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "手冲咖啡豆",
				"category_id": "cat-1",
				"images":      []any{map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if err != nil {
		t.Fatalf("OpenDraft: %v", err)
	}
	if dv.PackVersion != "0.2.0" {
		t.Fatalf("expected draft pinned to 0.2.0, got %q", dv.PackVersion)
	}

	// 2. Upload 0.3.0 that adds a NEW required field "sku_code" to mall.product.create_basic (would reject 0.2.0 draft) and promote 0.3.0 to prod!
	v030 := buildSignedKpMallArchive(t, h.priv, "k1", "0.3.0", 1, func(p *bizpack.Pack) {
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				p.Operations[i].Input.Properties["sku_code"] = bizpack.SchemaDef{Type: "string", Title: "SKU"}
				p.Operations[i].Input.Required = append(p.Operations[i].Input.Required, "sku_code")
			}
		}
	})
	if _, err := h.packs.UploadAndVerifyPack(ctx, "ten-1", v030, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.packs.AssignCandidate(ctx, "ten-1", "kp-mall", "0.3.0", []string{"fde_qa"}, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.packs.PromoteCandidate(ctx, "ten-1", "kp-mall", "admin"); err != nil {
		t.Fatal(err)
	}

	// 3. In-flight draft MUST survive prod cutover to 0.3.0 by executing against pinned 0.2.0!
	dv2, err := h.runtime.PatchDraft(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, PatchDraftRequest{
		ExpectedRevision: dv.Revision,
		Patches:          []engine.DraftPatch{{SectionAspect: "basic", Field: "price", Value: "92.00"}},
	})
	if err != nil {
		t.Fatalf("PatchDraft after prod cutover failed: %v", err)
	}
	if dv2.PackVersion != "0.2.0" {
		t.Fatalf("expected patched draft version 0.2.0, got %q", dv2.PackVersion)
	}
	cv, err := h.runtime.RequestConfirmation(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID)
	if err != nil {
		t.Fatalf("RequestConfirmation after prod cutover failed: %v", err)
	}
	if cv.PackVersion != "0.2.0" {
		t.Fatalf("expected confirm version 0.2.0, got %q", cv.PackVersion)
	}
	ev, err := h.runtime.ConfirmAndExecute(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, cv.Confirm.ConfirmToken)
	if err != nil {
		t.Fatalf("ConfirmAndExecute after prod cutover failed: %v", err)
	}
	if ev.PackVersion != "0.2.0" || ev.Report.Status != engine.DraftCompleted {
		t.Fatalf("expected completed execution on 0.2.0, got ver=%q status=%s", ev.PackVersion, ev.Report.Status)
	}

	// 4. Rollback prod to 0.2.0, open a second draft, then REVOKE 0.2.0 -> pinned draft must abort with ErrVersionRevoked!
	if _, err := h.packs.RollbackProd(ctx, "ten-1", "kp-mall", "admin"); err != nil {
		t.Fatal(err)
	}
	dvRev, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "拿铁",
				"category_id": "cat-1",
				"images":      []any{map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if err != nil {
		t.Fatalf("OpenDraft second: %v", err)
	}
	apprSvc := NewReleaseApprovalService(h.stores, h.packs, nil, nil)
	if _, err := apprSvc.RevokeVersion(ctx, "ten-1", "kp-mall", "0.2.0", RevokeVersionInput{Reason: "security recall"}, "sec_admin"); err != nil {
		t.Fatalf("RevokeVersion: %v", err)
	}
	if _, err := h.runtime.PatchDraft(ctx, "ten-1", "fde_alice", "kp-mall", dvRev.DraftID, PatchDraftRequest{
		ExpectedRevision: dvRev.Revision,
		Patches:          []engine.DraftPatch{{SectionAspect: "basic", Field: "price", Value: "30.00"}},
	}); !errors.Is(err, ErrVersionRevoked) {
		t.Fatalf("expected ErrVersionRevoked on revoked pinned draft, got %v", err)
	}
}

