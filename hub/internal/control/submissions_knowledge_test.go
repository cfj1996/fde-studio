package control_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

func buildTestPackTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("write tar body %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func makeMultipartSubmissionReq(t *testing.T, archive []byte, changeNotes string, token string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("bundle", "draft.fdepack.tar.gz")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(archive); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	if changeNotes != "" {
		_ = mw.WriteField("change_notes", changeNotes)
	}
	_ = mw.WriteField("simulation_summary", `{"passed":4,"failed":0}`)
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/control/v1/submissions", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func setupSubmissionsAPI(t *testing.T, allowBYO bool) (*control.API, http.Handler, string) {
	t.Helper()
	kek := bytes.Repeat([]byte{0x42}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("new cipher: %v", err)
	}
	auth := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		"admin-tok":     {UserID: "admin-1", Role: control.RolePlatformAdmin},
		"operator-tok":  {UserID: "ops-1", Role: control.RoleOperator},
		"auditor-tok":   {UserID: "aud-1", Role: control.RoleAuditor},
		"submitter-tok": {UserID: "fde-1", Role: control.RolePackSubmitter},
	})
	signingSecret := "test-studio-policy-secret"
	api, err := control.NewAPI(control.Config{
		HubEnv:              pack.EnvDev,
		Authenticator:       auth,
		ApprovalStore:       approval.NewInMemoryApprovalStore(),
		EnvelopeCipher:      cipher,
		SigningSecret:       signingSecret,
		AllowPersonalBYOKey: &allowBYO,
	})
	if err != nil {
		t.Fatalf("new api: %v", err)
	}
	return api, api.Handler(), signingSecret
}

func baseRefundPackFiles(ruleBaseRev int, ruleThreshold int, widgetJS []byte) map[string][]byte {
	files := map[string][]byte{
		"pack.yaml": []byte(`manifest:
  id: order-refund-pack
  name: Order Refund Pack
  namespace: order
connectors:
  order-api:
    env: dev
    base_url: https://dev-orders.internal
    auth_mode: service_account
    endpoints:
      get_order:
        method: GET
        path: /orders/{id}
        kind: query
      create_refund:
        method: POST
        path: /orders/{id}/refund
        kind: mutation
capabilities:
  order.refund:
    name: Order Refund
    entities: ["order"]
    required_permissions:
      connector_id: order-api
      keys: ["refund:create"]
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch_order
          op: call
          connector_id: order-api
          endpoint_id: get_order
          params:
            id: input.order_id
    save_endpoint:
      connector_id: order-api
      endpoint_id: create_refund
`),
		"knowledge/rule-refund-2026.md": []byte(fmt.Sprintf(`---
doc_id: rule-refund-2026
title: 2026 Refund Policy
base_revision: %d
required_permissions:
  connector_id: order-api
  keys: ["refund:policy"]
linked_entities: ["order"]
linked_capabilities: ["order.refund"]
anchors: ["section-2"]
---
# 2026 Refund Policy

## Section 2 {#section-2}
Refund amounts above ¥%d require finance director approval.
`, ruleBaseRev, ruleThreshold)),
	}

	if len(widgetJS) > 0 {
		sum := sha256.Sum256(widgetJS)
		sri := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
		files["surfaces/refund_form.yaml"] = []byte(fmt.Sprintf(`id: refund_form
version: "1.0.0"
title: Refund Form
custom_widget:
  url: widget://refund_heatmap/bundle.js
  sri_hash: %s
`, sri))
		files["widgets/refund_heatmap/dist/bundle.js"] = widgetJS
	}
	return files
}

func TestPackSubmitterRoleIsolation(t *testing.T) {
	api, handler, signingSecret := setupSubmissionsAPI(t, false)

	// Seed a connector with a secret so we can confirm /catalog/connectors leaks ZERO secrets.
	putConnReq := httptest.NewRequest(http.MethodPut, "/control/v1/connectors", strings.NewReader(`{
		"connector": {
			"id": "order-api",
			"name": "Order System",
			"env": "dev",
			"base_url": "https://dev-orders.internal",
			"auth_mode": "service_account",
			"endpoints": {
				"get_order": {"method": "GET", "path": "/orders/{id}", "kind": "query"}
			}
		},
		"secret": "super-secret-api-key-999999"
	}`))
	putConnReq.Header.Set("Authorization", "Bearer admin-tok")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, putConnReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("seed connector failed: %d %s", rec.Code, rec.Body.String())
	}

	// 1. pack_submitter CAN read /control/v1/catalog/connectors, /exports, /knowledge (zero secrets + signed studio_policy).
	for _, path := range []string{"/control/v1/catalog/connectors", "/control/v1/catalog/exports", "/control/v1/catalog/knowledge"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer submitter-tok")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("pack_submitter GET %s expected 200, got %d: %s", path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "super-secret-api-key-999999") {
			t.Fatalf("catalog %s leaked connector secret!", path)
		}
		var payload struct {
			StudioPolicy control.StudioPolicy `json:"studio_policy"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if payload.StudioPolicy.AllowPersonalBYOKey != false {
			t.Fatalf("expected studio_policy.allow_personal_byo_key=false, got true")
		}
		if !control.VerifyStudioPolicy(payload.StudioPolicy, signingSecret) {
			t.Fatalf("studio_policy signature verification failed on %s", path)
		}
	}

	// 2. pack_submitter CAN POST /control/v1/submissions -> 201 Created.
	archive := buildTestPackTarGz(t, baseRefundPackFiles(0, 500, nil))
	subReq := makeMultipartSubmissionReq(t, archive, "initial draft", "submitter-tok")
	subRec := httptest.NewRecorder()
	handler.ServeHTTP(subRec, subReq)
	if subRec.Code != http.StatusCreated {
		t.Fatalf("pack_submitter POST /control/v1/submissions expected 201, got %d: %s", subRec.Code, subRec.Body.String())
	}
	var subResp struct {
		Submission control.PackSubmission `json:"submission"`
	}
	if err := json.Unmarshal(subRec.Body.Bytes(), &subResp); err != nil {
		t.Fatalf("decode submission response: %v", err)
	}
	subID := subResp.Submission.SubmissionID

	// 3. pack_submitter gets 403 FORBIDDEN on /control/v1/packs/install, PUT /control/v1/connectors, and /submissions/{id}/approve.
	forbiddenCalls := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/control/v1/packs/install", `{}`},
		{http.MethodPut, "/control/v1/connectors", `{}`},
		{http.MethodPost, "/control/v1/submissions/" + subID + "/approve", `{"formal_version":"1.0.0"}`},
		{http.MethodPost, "/control/v1/submissions/" + subID + "/reject", `{"reason":"nope"}`},
		{http.MethodPut, "/control/v1/knowledge/docs/rule-refund-2026", `{"content":"hack"}`},
	}
	for _, tc := range forbiddenCalls {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer submitter-tok")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("pack_submitter %s %s expected 403, got %d: %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	_ = api
}

func TestSubmissionApprovalRuleKBConflictAndRollbackIsolation(t *testing.T) {
	api, handler, _ := setupSubmissionsAPI(t, true)

	// Step 1: FDE submits draft v1 (rule-refund-2026 threshold ¥500) -> Admin approves as 1.0.0 -> Rule KB revision=1.
	archV1 := buildTestPackTarGz(t, baseRefundPackFiles(0, 500, nil))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, makeMultipartSubmissionReq(t, archV1, "v1 draft", "submitter-tok"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("submit v1 failed: %d %s", rec.Code, rec.Body.String())
	}
	var subV1 struct {
		Submission control.PackSubmission `json:"submission"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &subV1)

	approveReq := httptest.NewRequest(http.MethodPost, "/control/v1/submissions/"+subV1.Submission.SubmissionID+"/approve",
		strings.NewReader(`{"formal_version":"1.0.0","env":"dev"}`))
	approveReq.Header.Set("Authorization", "Bearer admin-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, approveReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve v1.0.0 failed: %d %s", rec.Code, rec.Body.String())
	}

	docRev1, err := api.KnowledgeStore().GetDoc(context.Background(), "rule-refund-2026")
	if err != nil || docRev1.Revision != 1 || !strings.Contains(docRev1.Content, "¥500") {
		t.Fatalf("expected rule-refund-2026 rev=1 with ¥500, got doc=%+v err=%v", docRev1, err)
	}

	// Step 2: Ops admin online hot-edits rule-refund-2026 via PUT /control/v1/knowledge/docs/rule-refund-2026 to ¥300 (revision=2).
	hotEditReq := httptest.NewRequest(http.MethodPut, "/control/v1/knowledge/docs/rule-refund-2026", strings.NewReader(`{
		"title": "2026 Refund Policy (Hot-Edited)",
		"content": "# 2026 Refund Policy\n\n## Section 2 {#section-2}\nRefund amounts above ¥300 require finance director approval.",
		"change_note": "tighten threshold for promo week"
	}`))
	hotEditReq.Header.Set("Authorization", "Bearer operator-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, hotEditReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("hot-edit failed: %d %s", rec.Code, rec.Body.String())
	}
	docRev2, _ := api.KnowledgeStore().GetDoc(context.Background(), "rule-refund-2026")
	if docRev2.Revision != 2 || !strings.Contains(docRev2.Content, "¥300") {
		t.Fatalf("expected revision=2 with ¥300 after hot-edit, got %+v", docRev2)
	}

	// Step 3: FDE submits a new pack whose knowledge/rule-refund-2026.md has stale base_revision=1 (¥500).
	archV2 := buildTestPackTarGz(t, baseRefundPackFiles(1, 500, nil))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, makeMultipartSubmissionReq(t, archV2, "v2 draft with stale rule", "submitter-tok"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("submit v2 failed: %d %s", rec.Code, rec.Body.String())
	}
	var subV2 struct {
		Submission control.PackSubmission `json:"submission"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &subV2)

	// Step 4: GET /control/v1/submissions/{id} reports knowledge_conflicts (base_revision=1 < live_revision=2, default keep_live).
	getSubReq := httptest.NewRequest(http.MethodGet, "/control/v1/submissions/"+subV2.Submission.SubmissionID, nil)
	getSubReq.Header.Set("Authorization", "Bearer admin-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, getSubReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("get submission v2 failed: %d %s", rec.Code, rec.Body.String())
	}
	var inspected control.PackSubmission
	_ = json.Unmarshal(rec.Body.Bytes(), &inspected)
	if len(inspected.KnowledgeConflicts) != 1 {
		t.Fatalf("expected 1 knowledge conflict, got %+v", inspected.KnowledgeConflicts)
	}
	cf := inspected.KnowledgeConflicts[0]
	if cf.DocID != "rule-refund-2026" || cf.BaseRevision != 1 || cf.LiveRevision != 2 || cf.DefaultResolution != control.KnowledgeResolutionKeepLive {
		t.Fatalf("unexpected conflict details: %+v", cf)
	}

	// Step 5a: Approving v1.1.0 with empty/default knowledge_resolutions MUST keep live revision=2 (¥300) (Review Focus #1).
	approveV11 := httptest.NewRequest(http.MethodPost, "/control/v1/submissions/"+subV2.Submission.SubmissionID+"/approve",
		strings.NewReader(`{"formal_version":"1.1.0","env":"dev"}`))
	approveV11.Header.Set("Authorization", "Bearer admin-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, approveV11)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve v1.1.0 failed: %d %s", rec.Code, rec.Body.String())
	}
	docAfterV11, _ := api.KnowledgeStore().GetDoc(context.Background(), "rule-refund-2026")
	if docAfterV11.Revision != 2 || !strings.Contains(docAfterV11.Content, "¥300") {
		t.Fatalf("Review Focus #1 violated: default approve overwrote live hot-edit! got %+v", docAfterV11)
	}

	// Step 5b: Submitting another stale pack and explicitly approving with "overwrite" creates revision=3.
	archV3 := buildTestPackTarGz(t, baseRefundPackFiles(1, 450, nil))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, makeMultipartSubmissionReq(t, archV3, "v3 overwrite test", "submitter-tok"))
	var subV3 struct {
		Submission control.PackSubmission `json:"submission"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &subV3)

	approveV12 := httptest.NewRequest(http.MethodPost, "/control/v1/submissions/"+subV3.Submission.SubmissionID+"/approve",
		strings.NewReader(`{"formal_version":"1.2.0","env":"dev","knowledge_resolutions":{"rule-refund-2026":"overwrite"}}`))
	approveV12.Header.Set("Authorization", "Bearer admin-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, approveV12)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve v1.2.0 with overwrite failed: %d %s", rec.Code, rec.Body.String())
	}
	docRev3, _ := api.KnowledgeStore().GetDoc(context.Background(), "rule-refund-2026")
	if docRev3.Revision != 3 || !strings.Contains(docRev3.Content, "¥450") {
		t.Fatalf("expected explicit overwrite to create revision=3 with ¥450, got %+v", docRev3)
	}

	// Step 6: Rolling back pack from v1.2.0 to v1.0.0 MUST leave rule-refund-2026 untouched at revision=3 (Review Focus #1).
	rollbackReq := httptest.NewRequest(http.MethodPost, "/control/v1/packs/order-refund-pack/rollback",
		strings.NewReader(`{"target_version":"1.0.0"}`))
	rollbackReq.Header.Set("Authorization", "Bearer admin-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, rollbackReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback to 1.0.0 failed: %d %s", rec.Code, rec.Body.String())
	}
	activePack, err := api.PackStore().GetActivePack(context.Background(), "order-refund-pack")
	if err != nil || activePack.Manifest.Version != "1.0.0" {
		t.Fatalf("expected active pack rolled back to 1.0.0, got %+v err=%v", activePack, err)
	}
	docAfterRollback, _ := api.KnowledgeStore().GetDoc(context.Background(), "rule-refund-2026")
	if docAfterRollback.Revision != 3 || !strings.Contains(docAfterRollback.Content, "¥450") {
		t.Fatalf("Review Focus #1 violated: pack rollback altered Rule KB doc! got %+v", docAfterRollback)
	}

	// Verify revision audit history endpoint returns all 3 revisions.
	revReq := httptest.NewRequest(http.MethodGet, "/control/v1/knowledge/docs/rule-refund-2026/revisions", nil)
	revReq.Header.Set("Authorization", "Bearer auditor-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, revReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("list revisions failed: %d %s", rec.Code, rec.Body.String())
	}
	var revResp struct {
		Revisions []control.RuleDocumentRevision `json:"revisions"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &revResp)
	if len(revResp.Revisions) != 3 {
		t.Fatalf("expected 3 revision records, got %d", len(revResp.Revisions))
	}
}

func TestWidgetHostingEndpointAndCSPHeaders(t *testing.T) {
	_, handler, _ := setupSubmissionsAPI(t, true)

	widgetCode := []byte(`export function renderWidget(root, sdk){ root.textContent = "Safe Heatmap"; }`)
	sum := sha256.Sum256(widgetCode)
	expectedSRI := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])

	archive := buildTestPackTarGz(t, baseRefundPackFiles(0, 500, widgetCode))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, makeMultipartSubmissionReq(t, archive, "with widget", "submitter-tok"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("submit with widget failed: %d %s", rec.Code, rec.Body.String())
	}
	var subResp struct {
		Submission control.PackSubmission `json:"submission"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &subResp)

	approveReq := httptest.NewRequest(http.MethodPost, "/control/v1/submissions/"+subResp.Submission.SubmissionID+"/approve",
		strings.NewReader(`{"formal_version":"1.0.0","env":"dev"}`))
	approveReq.Header.Set("Authorization", "Bearer admin-tok")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, approveReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve with widget failed: %d %s", rec.Code, rec.Body.String())
	}

	// Fetch hosted widget bundle and verify exact CSP, nosniff, and SHA-256 SRI headers.
	getWidgetReq := httptest.NewRequest(http.MethodGet, "/assets/widgets/order-refund-pack/1.0.0/refund_heatmap/bundle.js", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, getWidgetReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET hosted widget expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != control.WidgetCSPHeader {
		t.Fatalf("expected CSP %q, got %q", control.WidgetCSPHeader, got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options=nosniff, got %q", got)
	}
	if got := rec.Header().Get("X-Widget-SRI"); got != expectedSRI {
		t.Fatalf("expected X-Widget-SRI=%q, got %q", expectedSRI, got)
	}
	if !bytes.Equal(rec.Body.Bytes(), widgetCode) {
		t.Fatalf("widget bundle bytes mismatch")
	}
}
