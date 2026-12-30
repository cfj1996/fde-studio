package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type mockKPMallServer struct {
	server *httptest.Server

	mu              sync.Mutex
	nextSnowflake   int64
	products        map[string]map[string]any
	staleReadback   map[string]map[string]any
	saveHits        atomic.Int32
	idempotencyKeys []string
	defaultDetail   string
}

func newMockKPMallServer(t *testing.T, defaultDetail string) *mockKPMallServer {
	t.Helper()
	m := &mockKPMallServer{
		nextSnowflake: 1874938291047281664,
		products:      make(map[string]map[string]any),
		staleReadback: make(map[string]map[string]any),
		defaultDetail: defaultDetail,
	}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockKPMallServer) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/admin/auth/permission-keys":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"user_id":         "kp-admin-1",
				"permission_keys": []string{"product:create", "price:set", "product:edit"},
			},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/admin/product/save":
		m.handleSave(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/"):
		m.handleDetail(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
	}
}

func (m *mockKPMallServer) handleSave(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 400, "msg": "invalid json"})
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveHits.Add(1)
	m.idempotencyKeys = append(m.idempotencyKeys, r.Header.Get("X-Request-Id"))

	prodID, _ := payload["prod_id"].(string)
	isCreate := strings.TrimSpace(prodID) == ""
	if isCreate {
		prodID = fmt.Sprintf("%d", m.nextSnowflake)
		m.nextSnowflake++
		// New product initialized with legacy server fields (cost_prc, detail_html, ver=1).
		stored := deepCloneMap(payload)
		stored["prod_id"] = prodID
		stored["spu_cd"] = "SPU-" + prodID[len(prodID)-4:]
		stored["sale_sts"] = int64(1)
		stored["cost_prc"] = int64(6500)
		if _, ok := stored["detail_html"]; !ok {
			stored["detail_html"] = m.defaultDetail
		}
		if _, ok := stored["img_list"]; !ok {
			stored["img_list"] = []any{}
		}
		stored["ver"] = int64(1)
		m.products[prodID] = stored
		// Simulate 1-poll replica lag: first readback returns stale name before converging.
		lagged := deepCloneMap(stored)
		lagged["prod_nm"] = "replica-lag-stale"
		m.staleReadback[prodID] = lagged
	} else {
		// Legacy full-replace backend: completely replaces stored record with incoming payload
		// (omitted fields would be wiped!).
		prev := m.products[prodID]
		if prev != nil {
			m.staleReadback[prodID] = deepCloneMap(prev)
		}
		replaced := deepCloneMap(payload)
		replaced["prod_id"] = prodID
		if v, ok := asInt64(replaced["ver"]); ok {
			replaced["ver"] = v + 1
		} else {
			replaced["ver"] = int64(1)
		}
		m.products[prodID] = replaced
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 0,
		"data": map[string]any{"id": prodID},
	})
}

func (m *mockKPMallServer) handleDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/admin/product/")
	m.mu.Lock()
	defer m.mu.Unlock()
	if stale, hasLag := m.staleReadback[id]; hasLag {
		delete(m.staleReadback, id)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": stale})
		return
	}
	rec, ok := m.products[id]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "product not found"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": deepCloneMap(rec)})
}

func (m *mockKPMallServer) getProduct(id string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return deepCloneMap(m.products[id])
}

func (m *mockKPMallServer) copyIdemKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.idempotencyKeys...)
}

func TestEndToEndScenario1AndScenario2WithMockKP(t *testing.T) {
	ctx := context.Background()
	bigDetailHTML := strings.Repeat("<article><p>KP商城商品富文本详情段落</p></article>", 1200) // ~50KB

	packDir := filepath.Join("..", "bizpack", "testdata", "kp-mall")
	pack, err := bizpack.LoadDir(os.DirFS(packDir))
	if err != nil {
		t.Fatalf("bizpack.LoadDir(%s): %v", packDir, err)
	}
	// Shrink retry backoff for fast deterministic tests.
	for i := range pack.Operations {
		if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
			pack.Operations[i].Readback.Retry.BackoffMS = []int{2, 2, 2}
		}
	}

	mockKP := newMockKPMallServer(t, bigDetailHTML)
	auditSink := NewMemoryAuditSink()
	confirmStore := NewMemoryConfirmStore()
	exec, err := NewExecutor(pack, RuntimeConfig{
		BaseURL:         mockKP.server.URL,
		AllowPrivateNet: true,
		ConfirmSecret:   testConfirmSecret(),
		Tokens:          &staticTokenProvider{token: "kp-oauth-access-token"},
		Audit:           auditSink,
	}, confirmStore)
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}

	principal := Principal{TenantID: "tenant-kp", FDEUserID: "fde-u1", SessionID: "sess-e2e", PolicyEpoch: 1}
	upstreamUID, perms, err := exec.Requests().FetchPermissionKeys(ctx, principal)
	if err != nil {
		t.Fatalf("FetchPermissionKeys: %v", err)
	}
	principal.UpstreamUser = upstreamUID

	sess := &SessionContext{EnvParams: map[string]any{"shop_id": "shop-01"}}

	// =========================================================================
	// Scenario 1: Step-by-step create product -> focus switch -> set_level_price
	// =========================================================================
	threeImages := []any{
		map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1},
		map[string]any{"url": "https://cdn.example.com/2.png", "is_cover": false, "sort": 2},
		map[string]any{"url": "https://cdn.example.com/3.png", "is_cover": false, "sort": 3},
	}
	createDraft, err := exec.Drafts().OpenDraftWithPermissions(ctx, principal, perms, sess, []string{"mall.product.create_basic"}, map[string]map[string]any{
		"basic": {
			"name":        "冬季羊绒大衣",
			"category_id": "cat-10",
			"price":       "199.00",
			"images":      threeImages,
		},
	})
	if err != nil {
		t.Fatalf("Scenario 1 OpenDraft(create_basic): %v", err)
	}
	createConfirm, err := exec.Confirm().BuildConfirmMessage(ctx, principal, createDraft)
	if err != nil {
		t.Fatalf("Scenario 1 BuildConfirmMessage(create_basic): %v", err)
	}
	createReport, err := exec.ConfirmAndExecute(ctx, principal, sess, createDraft, createConfirm.ConfirmToken, perms)
	if err != nil {
		t.Fatalf("Scenario 1 ConfirmAndExecute(create_basic): %v", err)
	}
	if createReport.Status != DraftCompleted || !createReport.Steps[0].ReadbackVerified {
		t.Fatalf("Scenario 1 create_basic failed: %+v", createReport)
	}
	createdID, _ := createReport.Steps[0].Output["product_id"].(string)
	if createdID != "1874938291047281664" {
		t.Fatalf("created snowflake product_id = %q, want 1874938291047281664", createdID)
	}
	if len(createReport.Recommendations) < 2 || createReport.Recommendations[0].OpID != "mall.product.set_level_price" {
		t.Fatalf("expected set_level_price as top recommendation after create_basic, got %+v", createReport.Recommendations)
	}
	// ActiveFocus must automatically point to the newly created product.
	if focusID, ok := sess.ResolveFromContextForPack(pack.Manifest.ID, "mall.product.id"); !ok || focusID != createdID {
		t.Fatalf("ActiveFocus id = (%v, %v), want %q", focusID, ok, createdID)
	}

	// Step 1.2: User says "配等级价" without giving prices -> single-section A2UI table_editor.
	lpDraft, err := exec.Drafts().OpenDraftWithPermissions(ctx, principal, perms, sess, []string{"mall.product.set_level_price"}, nil)
	if err != nil {
		t.Fatalf("Scenario 1 OpenDraft(set_level_price): %v", err)
	}
	if lpDraft.Ready || lpDraft.Sections[0].Values["product_id"] != createdID {
		t.Fatalf("Scenario 1 set_level_price draft unexpected: ready=%v values=%+v", lpDraft.Ready, lpDraft.Sections[0].Values)
	}
	lpForm, err := exec.Drafts().ProjectA2UI(ctx, lpDraft)
	if err != nil {
		t.Fatalf("Scenario 1 ProjectA2UI: %v", err)
	}
	if lpForm.SubmitAction != A2UISubmitActionFinishDraft || lpForm.PreferredSurface != "side_panel" || len(lpForm.Sections) != 1 {
		t.Fatalf("Scenario 1 A2UIForm unexpected: %+v", lpForm)
	}
	// Hybrid UI hand-edit + chat dictation on same draft via CellKey.
	if err := exec.Drafts().PatchDraft(ctx, lpDraft, lpDraft.Revision, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "99.00"},
	}); err != nil {
		t.Fatalf("Scenario 1 PatchDraft(vip): %v", err)
	}
	if err := exec.Drafts().PatchDraft(ctx, lpDraft, lpDraft.Revision, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:svip", Value: "88.00"},
	}); err != nil {
		t.Fatalf("Scenario 1 PatchDraft(svip): %v", err)
	}
	lpConfirm1, err := exec.Confirm().BuildConfirmMessage(ctx, principal, lpDraft)
	if err != nil {
		t.Fatalf("Scenario 1 BuildConfirmMessage(1): %v", err)
	}
	if !lpConfirm1.HasHighRisk {
		t.Fatalf("expected HasHighRisk=true for 199.00 -> 99.00 (>30%% drop)")
	}
	foundUnknownBefore := false
	for _, r := range lpConfirm1.Rows {
		if r.Field == "items" && r.Before == UnknownValueLabel {
			foundUnknownBefore = true
		}
	}
	if !foundUnknownBefore {
		t.Fatalf("expected items diff row to show Before=%q, rows=%+v", UnknownValueLabel, lpConfirm1.Rows)
	}

	// Modify draft after confirm -> old confirm_token MUST fail with 0 save calls!
	if err := exec.Drafts().PatchDraft(ctx, lpDraft, lpDraft.Revision, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:svip", Value: "79.00"},
	}); err != nil {
		t.Fatalf("Scenario 1 PatchDraft(svip revise): %v", err)
	}
	savesBeforeStale := mockKP.saveHits.Load()
	if _, err := exec.ConfirmAndExecute(ctx, principal, sess, lpDraft, lpConfirm1.ConfirmToken, perms); err == nil {
		t.Fatalf("old confirm_token after PatchDraft MUST be rejected")
	}
	if mockKP.saveHits.Load() != savesBeforeStale {
		t.Fatalf("rejected stale confirm_token must emit 0 writes")
	}

	// Re-confirm on new revision -> execute read_modify_write preserving 50KB detail_html & 3 images.
	lpConfirm2, err := exec.Confirm().BuildConfirmMessage(ctx, principal, lpDraft)
	if err != nil {
		t.Fatalf("Scenario 1 BuildConfirmMessage(2): %v", err)
	}
	lpReport, err := exec.ConfirmAndExecute(ctx, principal, sess, lpDraft, lpConfirm2.ConfirmToken, perms)
	if err != nil {
		t.Fatalf("Scenario 1 ConfirmAndExecute(set_level_price): %v", err)
	}
	if lpReport.Status != DraftCompleted || !lpReport.Steps[0].ReadbackVerified {
		t.Fatalf("Scenario 1 set_level_price failed: %+v", lpReport)
	}
	stored1 := mockKP.getProduct(createdID)
	if stored1["detail_html"] != bigDetailHTML {
		t.Fatalf("Scenario 1 50KB detail_html was corrupted/wiped!")
	}
	if imgs, ok := stored1["img_list"].([]any); !ok || len(imgs) != 3 {
		t.Fatalf("Scenario 1 3 images were corrupted/wiped: %#v", stored1["img_list"])
	}
	if lp, ok := stored1["levelPrices"].([]any); !ok || len(lp) != 2 {
		t.Fatalf("Scenario 1 levelPrices not saved: %#v", stored1["levelPrices"])
	}
	if v, ok := asInt64(stored1["ver"]); !ok || v != 2 {
		t.Fatalf("Scenario 1 ver = %v, want 2 after RMW update", stored1["ver"])
	}
	// Replay of already-consumed confirm_token must fail.
	if _, err := exec.ConfirmAndExecute(ctx, principal, sess, lpDraft, lpConfirm2.ConfirmToken, perms); err == nil {
		t.Fatalf("replaying consumed confirm_token MUST fail")
	}

	// =========================================================================
	// Scenario 2: All-in-one create_basic + set_level_price composed A2UI form
	// =========================================================================
	// Pass in reverse order while ActiveFocus still holds Scenario 1's product!
	s2Draft, err := exec.Drafts().OpenDraftWithPermissions(ctx, principal, perms, sess, []string{
		"mall.product.set_level_price",
		"mall.product.create_basic",
	}, nil)
	if err != nil {
		t.Fatalf("Scenario 2 OpenDraft: %v", err)
	}
	if len(s2Draft.Sections) != 2 || s2Draft.Sections[0].Aspect != "basic" || s2Draft.Sections[1].Aspect != "level_price" {
		t.Fatalf("Scenario 2 topo order wrong: %+v", s2Draft.Sections)
	}
	if s2Draft.Sections[1].Values["product_id"] != PendingUpstreamSentinel {
		t.Fatalf("Scenario 2 product_id = %v, want %q", s2Draft.Sections[1].Values["product_id"], PendingUpstreamSentinel)
	}
	s2Form, err := exec.Drafts().ProjectA2UI(ctx, s2Draft)
	if err != nil {
		t.Fatalf("Scenario 2 ProjectA2UI: %v", err)
	}
	if s2Form.SubmitAction != A2UISubmitActionFinishDraft || len(s2Form.Sections) != 2 {
		t.Fatalf("Scenario 2 A2UIForm unexpected: %+v", s2Form)
	}
	var s2ProdHidden bool
	for _, f := range s2Form.Sections[1].Fields {
		if f.Name == "product_id" {
			s2ProdHidden = f.Hidden
		}
	}
	if !s2ProdHidden {
		t.Fatalf("Scenario 2 level_price.product_id must be hidden in composed A2UIForm")
	}

	// UI-degraded fallback question check before filling fields.
	if q := exec.Drafts().NextFallbackQuestion(s2Draft); q == nil || q.SectionAspect != "basic" || q.Field != "name" {
		t.Fatalf("Scenario 2 first fallback question unexpected: %+v", q)
	}

	// Fill basic.price=199.00 and level_price VIP=250.00 -> dual-source CEL blocks!
	twoImages := threeImages[:2]
	if err := exec.Drafts().PatchDraft(ctx, s2Draft, s2Draft.Revision, []DraftPatch{
		{SectionAspect: "basic", Field: "name", Value: "春季风衣"},
		{SectionAspect: "basic", Field: "category_id", Value: "cat-20"},
		{SectionAspect: "basic", Field: "price", Value: "199.00"},
		{SectionAspect: "basic", Field: "images", Value: twoImages},
		{SectionAspect: "level_price", Field: "items", Value: []any{
			map[string]any{"level": "vip", "price": "250.00"},
		}},
	}); err != nil {
		t.Fatalf("Scenario 2 PatchDraft(invalid vip): %v", err)
	}
	if s2Draft.Ready || !hasRuleError(s2Draft.Sections[1].RuleErrors, "r_not_exceed_base") {
		t.Fatalf("Scenario 2 dual-source CEL rule must catch VIP 250 > draft basic 199: ready=%v errs=%+v", s2Draft.Ready, s2Draft.Sections[1].RuleErrors)
	}
	if _, err := exec.Confirm().BuildConfirmMessage(ctx, principal, s2Draft); err == nil {
		t.Fatalf("BuildConfirmMessage must reject Scenario 2 draft with rule violation")
	}

	// Fix VIP price to 99.00 -> Ready=true, fallback question nil, execute both steps topologically!
	if err := exec.Drafts().PatchDraft(ctx, s2Draft, s2Draft.Revision, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", Value: []any{
			map[string]any{"level": "vip", "price": "99.00"},
			map[string]any{"level": "svip", "price": "89.00"},
		}},
	}); err != nil {
		t.Fatalf("Scenario 2 PatchDraft(fix): %v", err)
	}
	if !s2Draft.Ready || exec.Drafts().NextFallbackQuestion(s2Draft) != nil {
		t.Fatalf("Scenario 2 expected Ready=true and nil fallback question")
	}

	auditCountBeforeS2 := len(auditSink.Events())
	s2Confirm, err := exec.Confirm().BuildConfirmMessage(ctx, principal, s2Draft)
	if err != nil {
		t.Fatalf("Scenario 2 BuildConfirmMessage: %v", err)
	}
	s2Report, err := exec.ConfirmAndExecute(ctx, principal, sess, s2Draft, s2Confirm.ConfirmToken, perms)
	if err != nil {
		t.Fatalf("Scenario 2 ConfirmAndExecute: %v", err)
	}
	if s2Report.Status != DraftCompleted || len(s2Report.Steps) != 2 {
		t.Fatalf("Scenario 2 report unexpected: %+v", s2Report)
	}
	if s2Report.Steps[0].Status != StepSucceeded || !s2Report.Steps[0].ReadbackVerified ||
		s2Report.Steps[1].Status != StepSucceeded || !s2Report.Steps[1].ReadbackVerified {
		t.Fatalf("Scenario 2 steps did not both succeed with readback: %+v", s2Report.Steps)
	}
	s2ProdID, _ := s2Report.Steps[0].Output["product_id"].(string)
	if s2ProdID != "1874938291047281665" || s2Report.Steps[1].Output["product_id"] != s2ProdID {
		t.Fatalf("Scenario 2 upstream product_id propagation failed: steps=%+v", s2Report.Steps)
	}
	stored2 := mockKP.getProduct(s2ProdID)
	if stored2["detail_html"] != bigDetailHTML {
		t.Fatalf("Scenario 2 50KB detail_html was NOT preserved!")
	}
	if imgs, ok := stored2["img_list"].([]any); !ok || len(imgs) != 2 {
		t.Fatalf("Scenario 2 2 images were NOT preserved: %#v", stored2["img_list"])
	}
	if lp, ok := stored2["levelPrices"].([]any); !ok || len(lp) != 2 {
		t.Fatalf("Scenario 2 levelPrices not saved: %#v", stored2["levelPrices"])
	}
	if focusID, ok := sess.ResolveFromContextForPack(pack.Manifest.ID, "mall.product.id"); !ok || focusID != s2ProdID {
		t.Fatalf("Scenario 2 ActiveFocus id = (%v, %v), want %q", focusID, ok, s2ProdID)
	}
	// Verify all 6 audit events (WRITE_INTENT + WRITE_RESULT + READBACK for each of 2 steps).
	s2Audits := auditSink.Events()[auditCountBeforeS2:]
	if len(s2Audits) != 6 {
		t.Fatalf("Scenario 2 audit event count = %d, want 6 (2x INTENT/RESULT/READBACK)", len(s2Audits))
	}
	wantKinds := []AuditEventKind{
		AuditWriteIntent, AuditWriteResult, AuditReadback,
		AuditWriteIntent, AuditWriteResult, AuditReadback,
	}
	for i, wk := range wantKinds {
		if s2Audits[i].Kind != wk {
			t.Fatalf("s2Audits[%d].Kind = %q, want %q", i, s2Audits[i].Kind, wk)
		}
	}
	// All 4 writes across Scenario 1 & 2 must have distinct non-empty X-Request-Id keys.
	idemKeys := mockKP.copyIdemKeys()
	seenKey := make(map[string]bool, len(idemKeys))
	for _, k := range idemKeys {
		if k == "" || seenKey[k] {
			t.Fatalf("expected all write idempotency keys to be distinct non-empty, got %v", idemKeys)
		}
		seenKey[k] = true
	}
}
