package bizruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
)

type runtimeTestKPServer struct {
	server    *httptest.Server
	oauthSrv  *mockauth.Server
	mu        sync.Mutex
	nextID    int64
	products  map[string]map[string]any
	saveHits  atomic.Int32
	force401  atomic.Bool
}

func (m *runtimeTestKPServer) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if m.force401.Load() {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "unauthorized"})
		return
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authz, "Bearer ") || strings.TrimSpace(strings.TrimPrefix(authz, "Bearer ")) == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "missing bearer token"})
		return
	}
	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/admin/auth/permission-keys" || r.URL.Path == "/api/permission-keys"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"user_id":         "op_alice",
				"permission_keys": []string{"product:create", "price:set", "product:edit", "product:read"},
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

func (m *runtimeTestKPServer) handleSave(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 400, "msg": "bad json"})
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saveHits.Add(1)
	prodID, _ := payload["prod_id"].(string)
	if strings.TrimSpace(prodID) == "" {
		prodID = fmt.Sprintf("%d", m.nextID)
		m.nextID++
		stored, _ := jsonClone(payload)
		stored["prod_id"] = prodID
		stored["spu_cd"] = "SPU-" + prodID[len(prodID)-4:]
		stored["sale_sts"] = float64(1)
		stored["cost_prc"] = float64(5000)
		if _, ok := stored["detail_html"]; !ok {
			stored["detail_html"] = "<p>detail</p>"
		}
		if _, ok := stored["img_list"]; !ok {
			stored["img_list"] = []any{}
		}
		stored["ver"] = float64(1)
		m.products[prodID] = stored
	} else {
		replaced, _ := jsonClone(payload)
		replaced["prod_id"] = prodID
		if v, ok := replaced["ver"].(float64); ok {
			replaced["ver"] = v + 1
		} else {
			replaced["ver"] = float64(1)
		}
		m.products[prodID] = replaced
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": prodID}})
}

func (m *runtimeTestKPServer) handleDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/admin/product/")
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.products[id]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
		return
	}
	cp, _ := jsonClone(rec)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": cp})
}

type runtimeHarness struct {
	stores  *Stores
	packs   *PackService
	oauth   *OAuthService
	runtime *RuntimeService
	kp      *runtimeTestKPServer
	authSrv *mockauth.Server
	priv    ed25519.PrivateKey
}

func newRuntimeTestHarness(t *testing.T, customAudit AuditStore) *runtimeHarness {
	t.Helper()
	ctx := context.Background()
	stores := NewMemoryStores()
	if customAudit != nil {
		stores.Audits = customAudit
	}

	httpAuthSrv := httptest.NewUnstartedServer(nil)
	issuer := "http://" + httpAuthSrv.Listener.Addr().String()
	authCfg := mockauth.DefaultKPConfig(issuer)
	authCfg.AutoApproveUser = "op_alice"
	authSrv, err := mockauth.NewServer(authCfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}
	kp := &runtimeTestKPServer{
		oauthSrv: authSrv,
		nextID:   1874938291047281664,
		products: make(map[string]map[string]any),
	}
	httpAuthSrv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/") {
			kp.handle(w, r)
			return
		}
		authSrv.ServeHTTP(w, r)
	})
	httpAuthSrv.Start()
	kp.server = httpAuthSrv
	t.Cleanup(httpAuthSrv.Close)

	kek := make([]byte, 32)
	_, _ = rand.Read(kek)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	packs := NewPackService(stores, map[string]ed25519.PublicKey{"k1": pub}, 1, nil)

	// Build signed kp-mall pack with fast readback backoff and a read operation mall.product.get_detail.
	archive := buildSignedKpMallArchive(t, priv, "k1", "0.2.0", 1, func(p *bizpack.Pack) {
		for i := range p.Operations {
			if p.Operations[i].Readback != nil && p.Operations[i].Readback.Retry != nil {
				p.Operations[i].Readback.Retry.BackoffMS = []int{2, 2}
			}
		}
		p.Operations = append(p.Operations, bizpack.Operation{
			APIVersion:     "bizpack.fde.dev/v0.2",
			Kind:           "operation",
			ID:             "mall.product.get_detail",
			Object:         "mall.product",
			Role:           "get",
			Aspect:         "detail",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "查询商品详情",
			WhenToUse:      "按商品ID查询详情",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:read"}},
			Input: &bizpack.SchemaDef{
				Type:     "object",
				Required: []string{"product_id"},
				Properties: map[string]bizpack.SchemaDef{
					"product_id": {Type: "string", Title: "商品ID"},
				},
			},
			Prepare: &bizpack.PrepareSpec{
				Steps: []bizpack.PrepareStep{
					{ID: "product", Call: "mall.product.raw_detail", With: map[string]string{"id": "input.product_id"}},
				},
			},
			OutputExpr: "prepare.product",
			Evidence:   []string{"mall.ev.product_save_ctrl"},
		})
	})

	if _, err := packs.UploadAndVerifyPack(ctx, "ten-1", archive, "admin"); err != nil {
		t.Fatalf("UploadAndVerifyPack: %v", err)
	}
	if _, err := packs.AssignCandidate(ctx, "ten-1", "kp-mall", "0.2.0", []string{"fde_alice"}, "admin"); err != nil {
		t.Fatalf("AssignCandidate: %v", err)
	}
	if _, err := packs.PromoteCandidate(ctx, "ten-1", "kp-mall", "admin"); err != nil {
		t.Fatalf("PromoteCandidate: %v", err)
	}

	redirectURI := authCfg.Clients[0].RedirectURIs[0]
	oauth := NewOAuthService(stores, cipher, OAuthServiceOptions{DefaultRedirectURI: redirectURI})
	if _, err := oauth.SaveProdEnvConfig(ctx, "ten-1", "kp-mall", SaveProdEnvRequest{
		BaseURL:            issuer,
		AllowedHosts:       []string{strings.TrimPrefix(issuer, "http://")},
		OAuthDiscoveryURL:  issuer + "/.well-known/oauth-authorization-server",
		OAuthClientID:      authCfg.Clients[0].ClientID,
		OAuthClientSecret:  authCfg.Clients[0].ClientSecret,
		PermissionKeysPath: "/api/permission-keys",
		ContextDefaults:    map[string]string{"shop_id": "shop-01"},
		AllowPrivateNet:    true,
	}, "admin"); err != nil {
		t.Fatalf("SaveProdEnvConfig: %v", err)
	}

	// Complete real PKCE authorization for fde_alice against mockauth.
	startRes, err := oauth.StartAuthorize(ctx, "ten-1", "fde_alice", "kp-mall", redirectURI)
	if err != nil {
		t.Fatalf("StartAuthorize: %v", err)
	}
	code, gotState, gotIss := approveMockAuthorize(t, startRes.AuthorizeURL, "op_alice")
	if _, err := oauth.CompleteCallback(ctx, "ten-1", "fde_alice", "kp-mall", code, gotState, gotIss); err != nil {
		t.Fatalf("CompleteCallback: %v", err)
	}

	secret := []byte("0123456789abcdef0123456789abcdef")
	rt, err := NewRuntimeService(stores, packs, oauth, secret, nil)
	if err != nil {
		t.Fatalf("NewRuntimeService: %v", err)
	}
	return &runtimeHarness{stores: stores, packs: packs, oauth: oauth, runtime: rt, kp: kp, authSrv: authSrv, priv: priv}
}

func approveMockAuthorize(t *testing.T, authURL, username string) (code, state, iss string) {
	t.Helper()
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequest(http.MethodGet, authURL, nil)
	if err != nil {
		t.Fatalf("new authorize req: %v", err)
	}
	req.Header.Set("X-Mock-User", username)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do authorize req: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 from mockauth, got %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	q := loc.Query()
	return q.Get("code"), q.Get("state"), q.Get("iss")
}

func TestRuntimeService_KillSwitchAndDriftAutoDisable(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeTestHarness(t, nil)

	// Baseline: all 4 ops (3 write + 1 read) visible.
	caps, err := h.runtime.ListVisibleOperations(ctx, "ten-1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("ListVisibleOperations baseline: %v", err)
	}
	if len(caps.Operations) != 4 || caps.UpstreamUserID != "op_alice" || caps.Version != "0.2.0" {
		t.Fatalf("unexpected baseline capabilities: %+v", caps)
	}

	// Pack-wide readonly: read op stays visible, write ops pruned and OpenDraft rejected.
	if err := h.stores.KillSwitches.UpsertRule(ctx, KillSwitchRule{
		TenantID: "ten-1", PackID: "kp-mall", OpID: "",
		Mode: engine.KillSwitchReadOnly, Source: KillSwitchSourceManual, Reason: "readonly drill",
	}); err != nil {
		t.Fatalf("UpsertRule readonly: %v", err)
	}
	capsRO, err := h.runtime.ListVisibleOperations(ctx, "ten-1", "fde_alice", "kp-mall")
	if err != nil || len(capsRO.Operations) != 1 || capsRO.Operations[0].ID != "mall.product.get_detail" {
		t.Fatalf("expected only read op visible under readonly, got %+v err=%v", capsRO, err)
	}
	if _, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
	}); err == nil {
		t.Fatalf("expected OpenDraft on write op to fail under readonly kill-switch")
	}
	_ = h.stores.KillSwitches.DeleteRule(ctx, "ten-1", "kp-mall", "")

	// DriftReporterAdapter.ReportDrift persists drift_auto disabled rule and immediately prunes the op.
	h.runtime.DriftReporter().ReportDrift(ctx, "ten-1", "kp-mall", "mall.product.set_tags", "response schema drift")
	rules, err := h.stores.KillSwitches.ListRules(ctx, "ten-1", "kp-mall")
	if err != nil || len(rules) != 1 || rules[0].Source != KillSwitchSourceDriftAuto || rules[0].Mode != engine.KillSwitchDisabled {
		t.Fatalf("expected drift_auto disabled rule, got %+v err=%v", rules, err)
	}
	capsDrift, err := h.runtime.ListVisibleOperations(ctx, "ten-1", "fde_alice", "kp-mall")
	if err != nil || len(capsDrift.Operations) != 3 {
		t.Fatalf("expected 3 ops after drift auto-disable, got %d err=%v", len(capsDrift.Operations), err)
	}
	for _, op := range capsDrift.Operations {
		if op.ID == "mall.product.set_tags" {
			t.Fatalf("drifted op mall.product.set_tags must be pruned")
		}
	}
}

type failingWriteIntentAuditStore struct {
	AuditStore
}

func (f failingWriteIntentAuditStore) AppendAudit(ctx context.Context, rec BizAuditRecord) error {
	if rec.Kind == engine.AuditWriteIntent {
		return errors.New("simulated audit DB unavailable")
	}
	return f.AuditStore.AppendAudit(ctx, rec)
}

func TestRuntimeService_AuditFailClosedOnWriteIntent(t *testing.T) {
	ctx := context.Background()
	memAudit := NewMemoryStore()
	h := newRuntimeTestHarness(t, failingWriteIntentAuditStore{AuditStore: memAudit})

	dv, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "防篡改测试商品",
				"category_id": "cat-1",
				"price":       "88.00",
				"images":      []any{map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if err != nil {
		t.Fatalf("OpenDraft: %v", err)
	}
	cv, err := h.runtime.RequestConfirmation(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID)
	if err != nil {
		t.Fatalf("RequestConfirmation: %v", err)
	}
	ev, err := h.runtime.ConfirmAndExecute(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, cv.Confirm.ConfirmToken)
	if err != nil {
		t.Fatalf("ConfirmAndExecute returned unexpected error: %v", err)
	}
	if ev.Report.Status != engine.DraftPartialFailed || h.kp.saveHits.Load() != 0 {
		t.Fatalf("expected fail-closed with 0 upstream writes, got status=%s saveHits=%d", ev.Report.Status, h.kp.saveHits.Load())
	}
}

func TestRuntimeService_Scenario1And2FullWriteFlowAndReplayRejection(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeTestHarness(t, nil)

	// Scenario 1: OpenDraft (incomplete) -> PatchDraft (with revision conflict check) -> RequestConfirmation -> ConfirmAndExecute -> Replay rejected.
	dv, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "羊绒围巾",
				"category_id": "cat-10",
				"images":      []any{map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if err != nil || dv.Revision != 1 || dv.Draft.Ready {
		t.Fatalf("OpenDraft incomplete: dv=%+v err=%v", dv, err)
	}

	// Wrong expected_revision -> ErrDraftRevisionConflict.
	if _, err := h.runtime.PatchDraft(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, PatchDraftRequest{
		ExpectedRevision: 99,
		Patches:          []engine.DraftPatch{{SectionAspect: "basic", Field: "price", Value: "199.00"}},
	}); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("expected ErrDraftRevisionConflict, got %v", err)
	}

	// Cross-user patch rejected.
	if _, err := h.runtime.PatchDraft(ctx, "ten-1", "fde_other", "kp-mall", dv.DraftID, PatchDraftRequest{
		ExpectedRevision: 1,
		Patches:          []engine.DraftPatch{{SectionAspect: "basic", Field: "price", Value: "199.00"}},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for wrong user, got %v", err)
	}

	patched, err := h.runtime.PatchDraft(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, PatchDraftRequest{
		ExpectedRevision: 1,
		Patches:          []engine.DraftPatch{{SectionAspect: "basic", Field: "price", Value: "199.00"}},
	})
	if err != nil || patched.Revision != 2 || !patched.Draft.Ready {
		t.Fatalf("PatchDraft valid: patched=%+v err=%v", patched, err)
	}

	cv, err := h.runtime.RequestConfirmation(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID)
	if err != nil || cv.Confirm == nil || cv.Confirm.ConfirmToken == "" {
		t.Fatalf("RequestConfirmation: cv=%+v err=%v", cv, err)
	}

	execView, err := h.runtime.ConfirmAndExecute(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, cv.Confirm.ConfirmToken)
	if err != nil || execView.Report.Status != engine.DraftCompleted || !execView.Report.Steps[0].ReadbackVerified {
		t.Fatalf("ConfirmAndExecute: view=%+v err=%v", execView, err)
	}
	createdID, _ := execView.Report.Steps[0].Output["product_id"].(string)
	if createdID == "" {
		t.Fatalf("expected created product_id")
	}

	// Replaying the exact same confirm_token MUST be rejected.
	if _, err := h.runtime.ConfirmAndExecute(ctx, "ten-1", "fde_alice", "kp-mall", dv.DraftID, cv.Confirm.ConfirmToken); err == nil {
		t.Fatalf("expected replayed confirm_token to be rejected")
	}

	// Verify immutable audit log has WRITE_INTENT + WRITE_RESULT + READBACK with dual identity and tenant isolation.
	audits, total, err := h.stores.Audits.QueryAudits(ctx, AuditQuery{TenantID: "ten-1", PackID: "kp-mall"})
	if err != nil || total < 3 {
		t.Fatalf("expected >= 3 audit records, got total=%d err=%v", total, err)
	}
	kinds := map[engine.AuditEventKind]bool{}
	for _, a := range audits {
		kinds[a.Kind] = true
		if a.FDEUserID != "fde_alice" || a.UpstreamUserID != "op_alice" || a.ConfirmTokenID == "" {
			t.Fatalf("audit record missing dual identity or confirm_token_id: %+v", a)
		}
	}
	if !kinds[engine.AuditWriteIntent] || !kinds[engine.AuditWriteResult] || !kinds[engine.AuditReadback] {
		t.Fatalf("missing expected audit kinds: %+v", kinds)
	}
	otherTenantAudits, otherTotal, err := h.stores.Audits.QueryAudits(ctx, AuditQuery{TenantID: "ten-2"})
	if err != nil || otherTotal != 0 || len(otherTenantAudits) != 0 {
		t.Fatalf("expected tenant isolation on audit query, got total=%d", otherTotal)
	}

	// Read operation reads back the created product.
	readRes, err := h.runtime.RunReadOperation(ctx, "ten-1", "fde_alice", "kp-mall", "mall.product.get_detail", map[string]any{"product_id": createdID}, nil)
	if err != nil || readRes.Status != engine.PrepareStatusReady || readRes.Data == nil {
		t.Fatalf("RunReadOperation: res=%+v err=%v", readRes, err)
	}

	// Scenario 2: Multi-section draft (create_basic + set_level_price) with cell patch & confirm-execute.
	s2Draft, err := h.runtime.OpenDraft(ctx, "ten-1", "fde_alice", "kp-mall", OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic", "mall.product.set_level_price"},
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "羽绒服",
				"category_id": "cat-20",
				"price":       "399.00",
				"images":      []any{map[string]any{"url": "https://cdn.example.com/2.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if err != nil || len(s2Draft.Draft.Sections) != 2 {
		t.Fatalf("Scenario 2 OpenDraft: %+v err=%v", s2Draft, err)
	}
	s2Patched, err := h.runtime.PatchDraft(ctx, "ten-1", "fde_alice", "kp-mall", s2Draft.DraftID, PatchDraftRequest{
		ExpectedRevision: s2Draft.Revision,
		Patches: []engine.DraftPatch{
			{SectionAspect: "level_price", Field: "items", CellKey: "default:vip", Value: "299.00"},
		},
	})
	if err != nil || !s2Patched.Draft.Ready {
		t.Fatalf("Scenario 2 PatchDraft: %+v err=%v", s2Patched, err)
	}
	s2Conf, err := h.runtime.RequestConfirmation(ctx, "ten-1", "fde_alice", "kp-mall", s2Draft.DraftID)
	if err != nil {
		t.Fatalf("Scenario 2 RequestConfirmation: %v", err)
	}
	s2Exec, err := h.runtime.ConfirmAndExecute(ctx, "ten-1", "fde_alice", "kp-mall", s2Draft.DraftID, s2Conf.Confirm.ConfirmToken)
	if err != nil || s2Exec.Report.Status != engine.DraftCompleted || len(s2Exec.Report.Steps) != 2 {
		t.Fatalf("Scenario 2 ConfirmAndExecute: %+v err=%v", s2Exec, err)
	}
}

func TestRuntimeService_Upstream401AutoRevokesOAuthBinding(t *testing.T) {
	ctx := context.Background()
	h := newRuntimeTestHarness(t, nil)

	// Simulate upstream returning HTTP 401 on next call.
	h.kp.force401.Store(true)
	if _, err := h.runtime.ListVisibleOperations(ctx, "ten-1", "fde_alice", "kp-mall"); !errors.Is(err, ErrOAuthReconnectRequired) {
		t.Fatalf("expected ErrOAuthReconnectRequired on upstream 401, got %v", err)
	}
	binding, err := h.stores.OAuth.GetBinding(ctx, "ten-1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("GetBinding after 401: %v", err)
	}
	if binding.Status == BindingStatusActive {
		t.Fatalf("expected binding to be expired/revoked after upstream 401, still %q", binding.Status)
	}
}
