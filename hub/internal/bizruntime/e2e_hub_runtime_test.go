package bizruntime

import (
	"bytes"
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

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

type staticEmployeeAuth struct {
	tokens map[string]EmployeePrincipal
}

func (a *staticEmployeeAuth) AuthenticateEmployee(r *http.Request) (*EmployeePrincipal, error) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(raw, "Bearer ") {
		return nil, errors.New("missing bearer token")
	}
	tok := strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
	p, ok := a.tokens[tok]
	if !ok {
		return nil, errors.New("invalid employee token")
	}
	cp := p
	return &cp, nil
}

type e2eKPMallServer struct {
	mockSrv  *mockauth.Server
	mu       sync.Mutex
	nextID   int64
	products map[string]map[string]any
	saveHits atomic.Int32
}

func (s *e2eKPMallServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/admin/") {
		s.mockSrv.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(raw, "Bearer ") {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "missing bearer"})
		return
	}
	info, err := s.mockSrv.ValidateAccessToken(strings.TrimSpace(strings.TrimPrefix(raw, "Bearer ")))
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "token invalid or user disabled"})
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/admin/auth/permission-keys":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"user_id": info.UserID, "permission_keys": info.PermissionKeys},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/admin/product/save":
		s.handleSave(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/"):
		s.handleDetail(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
	}
}

func (s *e2eKPMallServer) handleSave(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 400, "msg": "bad json"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveHits.Add(1)
	prodID, _ := payload["prod_id"].(string)
	if strings.TrimSpace(prodID) == "" {
		prodID = fmt.Sprintf("%d", s.nextID)
		s.nextID++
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
		s.products[prodID] = stored
	} else {
		replaced, _ := jsonClone(payload)
		replaced["prod_id"] = prodID
		if v, ok := replaced["ver"].(float64); ok {
			replaced["ver"] = v + 1
		} else {
			replaced["ver"] = float64(1)
		}
		s.products[prodID] = replaced
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": prodID}})
}

func (s *e2eKPMallServer) handleDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/admin/product/")
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.products[id]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
		return
	}
	cp, _ := jsonClone(rec)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": cp})
}

type e2eHubHarness struct {
	t           *testing.T
	mux         *http.ServeMux
	mockSrv     *mockauth.Server
	kp          *e2eKPMallServer
	issuer      string
	redirectURI string
	priv        ed25519.PrivateKey
}

const (
	e2eAdminTok     = "e2e-admin-t1"
	e2eSubmitterTok = "e2e-dev-t1"
	e2eAuditorTok   = "e2e-aud-t1"
	e2eAliceTok     = "e2e-emp-alice"
	e2eBobTok       = "e2e-emp-bob"
)

func newE2EHubHarness(t *testing.T) *e2eHubHarness {
	t.Helper()
	upstream := httptest.NewUnstartedServer(nil)
	issuer := "http://" + upstream.Listener.Addr().String()
	mcfg := mockauth.DefaultKPConfig(issuer)
	mcfg.AutoApproveUser = "op_alice"
	mcfg.Clients[0].ClientSecret = "e2e-secret-kp-mall"
	mockSrv, err := mockauth.NewServer(mcfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}
	kp := &e2eKPMallServer{
		mockSrv:  mockSrv,
		nextID:   1874938291047281664,
		products: make(map[string]map[string]any),
	}
	upstream.Config.Handler = kp
	upstream.Start()
	t.Cleanup(upstream.Close)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	kek := bytes.Repeat([]byte{0x77}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	stores := NewMemoryStores()
	packs := NewPackService(stores, map[string]ed25519.PublicKey{"studio-k1": pub}, 1, nil)
	oauth := NewOAuthService(stores, cipher, OAuthServiceOptions{DefaultRedirectURI: mcfg.Clients[0].RedirectURIs[0]})
	confirmSecret := bytes.Repeat([]byte{0x33}, 32)
	rt, err := NewRuntimeService(stores, packs, oauth, confirmSecret, nil)
	if err != nil {
		t.Fatalf("NewRuntimeService: %v", err)
	}

	ctrlAuth := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		e2eAdminTok:     {UserID: "admin_t1", TenantID: "t1", Role: control.RolePlatformAdmin},
		e2eSubmitterTok: {UserID: "dev_t1", TenantID: "t1", Role: control.RolePackSubmitter},
		e2eAuditorTok:   {UserID: "aud_t1", TenantID: "t1", Role: control.RoleAuditor},
	})
	empAuth := &staticEmployeeAuth{tokens: map[string]EmployeePrincipal{
		e2eAliceTok: {TenantID: "t1", UserID: "fde_alice", PolicyEpoch: 1},
		e2eBobTok:   {TenantID: "t1", UserID: "fde_bob", PolicyEpoch: 1},
	}}

	mux := http.NewServeMux()
	NewControlHandler(packs, oauth, stores, ctrlAuth).RegisterRoutes(mux)
	NewRuntimeHandler(rt, oauth, empAuth).RegisterRoutes(mux)

	return &e2eHubHarness{
		t:           t,
		mux:         mux,
		mockSrv:     mockSrv,
		kp:          kp,
		issuer:      issuer,
		redirectURI: mcfg.Clients[0].RedirectURIs[0],
		priv:        priv,
	}
}

func (h *e2eHubHarness) buildPackArchive(version string, epoch int) []byte {
	h.t.Helper()
	return buildSignedKpMallArchive(h.t, h.priv, "studio-k1", version, epoch, func(p *bizpack.Pack) {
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
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:view"}},
			Input: &bizpack.SchemaDef{
				Type:       "object",
				Required:   []string{"product_id"},
				Properties: map[string]bizpack.SchemaDef{"product_id": {Type: "string", Title: "商品ID"}},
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
}

func (h *e2eHubHarness) doJSON(method, path, token string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func (h *e2eHubHarness) doUpload(token string, data []byte) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/octet-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func (h *e2eHubHarness) bindEmployeeViaHTTP(empTok, upstreamUser string) EmployeeOAuthStatus {
	h.t.Helper()
	startRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/oauth/kp-mall/start", empTok, map[string]any{
		"redirect_uri": h.redirectURI,
	})
	if startRec.Code != http.StatusOK {
		h.t.Fatalf("oauth start (%s): want 200, got %d (%s)", upstreamUser, startRec.Code, startRec.Body.String())
	}
	var startRes AuthorizeStartResult
	if err := json.Unmarshal(startRec.Body.Bytes(), &startRes); err != nil {
		h.t.Fatalf("decode startRes: %v", err)
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	authReq, err := http.NewRequest(http.MethodGet, startRes.AuthorizeURL, nil)
	if err != nil {
		h.t.Fatalf("new authorize req: %v", err)
	}
	authReq.Header.Set("X-Mock-Auto-Approve-User", upstreamUser)
	authResp, err := client.Do(authReq)
	if err != nil {
		h.t.Fatalf("GET authorize: %v", err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusFound {
		h.t.Fatalf("mockauth authorize: want 302, got %d", authResp.StatusCode)
	}
	cb, err := url.Parse(authResp.Header.Get("Location"))
	if err != nil {
		h.t.Fatalf("parse callback Location: %v", err)
	}
	q := cb.Query()
	exRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/oauth/kp-mall/exchange", empTok, map[string]any{
		"code":  q.Get("code"),
		"state": q.Get("state"),
		"iss":   q.Get("iss"),
	})
	if exRec.Code != http.StatusOK {
		h.t.Fatalf("oauth exchange (%s): want 200, got %d (%s)", upstreamUser, exRec.Code, exRec.Body.String())
	}
	stRec := h.doJSON(http.MethodGet, "/api/v2/bizruntime/oauth/kp-mall/status", empTok, nil)
	if stRec.Code != http.StatusOK {
		h.t.Fatalf("oauth status (%s): want 200, got %d (%s)", upstreamUser, stRec.Code, stRec.Body.String())
	}
	var st EmployeeOAuthStatus
	if err := json.Unmarshal(stRec.Body.Bytes(), &st); err != nil {
		h.t.Fatalf("decode oauth status: %v", err)
	}
	return st
}

func (h *e2eHubHarness) getCapabilities(empTok string) (*httptest.ResponseRecorder, CapabilitiesView) {
	h.t.Helper()
	rec := h.doJSON(http.MethodGet, "/api/v2/bizruntime/packs/kp-mall/capabilities", empTok, nil)
	var view CapabilitiesView
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
			h.t.Fatalf("decode capabilities: %v", err)
		}
	}
	return rec, view
}

func TestE2EHubBizRuntimeFullFlow(t *testing.T) {
	h := newE2EHubHarness(t)

	// Step 1: Upload Ed25519-signed kp-mall v0.1.0 & v0.2.0 (verify tampered 400, duplicate 409, unauth 401/403).
	v010 := h.buildPackArchive("0.1.0", 1)
	v020 := h.buildPackArchive("0.2.0", 2)

	if rec := h.doUpload("", v010); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth upload: want 401, got %d", rec.Code)
	}
	if rec := h.doUpload(e2eAuditorTok, v010); rec.Code != http.StatusForbidden {
		t.Fatalf("auditor upload: want 403, got %d", rec.Code)
	}
	tampered := append([]byte(nil), v010...)
	tampered[len(tampered)-4] ^= 0xff
	if rec := h.doUpload(e2eSubmitterTok, tampered); rec.Code != http.StatusBadRequest {
		t.Fatalf("tampered upload: want 400, got %d", rec.Code)
	}
	if rec := h.doUpload(e2eSubmitterTok, v010); rec.Code != http.StatusCreated {
		t.Fatalf("upload v0.1.0: want 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doUpload(e2eSubmitterTok, v010); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate v0.1.0: want 409, got %d", rec.Code)
	}
	if rec := h.doUpload(e2eSubmitterTok, v020); rec.Code != http.StatusCreated {
		t.Fatalf("upload v0.2.0: want 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Step 2: Set v0.1.0 as prod (candidate -> promote) and v0.2.0 as candidate for fde_alice only.
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/candidate", e2eAdminTok, map[string]any{
		"version": "0.1.0", "testers": []string{"fde_alice"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("stage v0.1.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/promote", e2eAdminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("promote v0.1.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/candidate", e2eAdminTok, map[string]any{
		"version": "0.2.0", "testers": []string{"fde_alice"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("stage v0.2.0 for fde_alice: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Step 3: Configure prod env (manual token -> 400 manual_token_forbidden, GET masks secret) -> 6/6 conformance PASS.
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/env", e2eAdminTok, map[string]any{
		"base_url":            h.issuer,
		"oauth_discovery_url": h.issuer + "/.well-known/oauth-authorization-server",
		"oauth_client_id":     "fde-hub",
		"manual_token":        "forbidden-static-token",
		"allow_private_net":   true,
	}); rec.Code != http.StatusBadRequest || decodeErrorCode(t, rec) != "manual_token_forbidden" {
		t.Fatalf("manual token env: want 400 manual_token_forbidden, got %d (%s)", rec.Code, rec.Body.String())
	}
	secret := "e2e-secret-kp-mall"
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/env", e2eAdminTok, map[string]any{
		"base_url":             h.issuer,
		"allowed_hosts":        []string{strings.TrimPrefix(h.issuer, "http://")},
		"oauth_discovery_url":  h.issuer + "/.well-known/oauth-authorization-server",
		"oauth_client_id":      "fde-hub",
		"oauth_client_secret":  secret,
		"permission_keys_path": "/api/permission-keys",
		"allow_private_net":    true,
	}); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("save prod env failed or leaked secret: %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/packs/kp-mall/env", e2eAuditorTok, nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("get prod env failed or leaked secret: %d (%s)", rec.Code, rec.Body.String())
	}
	confRec := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/conformance", e2eAdminTok, map[string]any{
		"test_username": "op_alice",
		"redirect_uri":  h.redirectURI,
	})
	var report oauthconformance.Report
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &report) != nil || !report.Passed || len(report.Checks) != 6 {
		t.Fatalf("conformance check: code=%d report=%+v body=%s", confRec.Code, report, confRec.Body.String())
	}

	// Step 4: fde_alice binds op_alice, fde_bob binds mgr_bob -> verify candidate vs prod routing & capability pruning.
	aliceSt := h.bindEmployeeViaHTTP(e2eAliceTok, "op_alice")
	if !aliceSt.Connected || aliceSt.UpstreamUserID != "op_alice" {
		t.Fatalf("unexpected alice oauth status: %+v", aliceSt)
	}
	bobSt := h.bindEmployeeViaHTTP(e2eBobTok, "mgr_bob")
	if !bobSt.Connected || bobSt.UpstreamUserID != "mgr_bob" {
		t.Fatalf("unexpected bob oauth status: %+v", bobSt)
	}
	aliceCapsRec, aliceCaps := h.getCapabilities(e2eAliceTok)
	if aliceCapsRec.Code != http.StatusOK || aliceCaps.Version != "0.2.0" || aliceCaps.Slot != SlotCandidate || len(aliceCaps.Operations) != 4 {
		t.Fatalf("alice capabilities: code=%d view=%+v", aliceCapsRec.Code, aliceCaps)
	}
	bobCapsRec, bobCaps := h.getCapabilities(e2eBobTok)
	if bobCapsRec.Code != http.StatusOK || bobCaps.Version != "0.1.0" || bobCaps.Slot != SlotProd || len(bobCaps.Operations) != 1 || bobCaps.Operations[0].ID != "mall.product.get_detail" {
		t.Fatalf("bob capabilities: code=%d view=%+v", bobCapsRec.Code, bobCaps)
	}

	// Step 5: fde_alice executes Scenario 1/2 multi-section write (draft -> patch -> confirm -> execute) + read + audit verification.
	createdID := runE2EAliceWriteAndAuditChecks(t, h)

	// Step 6: fde_bob (mgr_bob) write draft attempt is denied with 0 additional upstream write hits.
	hitsBeforeBob := h.kp.saveHits.Load()
	bobWriteRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/drafts", e2eBobTok, OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
	})
	if bobWriteRec.Code != http.StatusForbidden {
		t.Fatalf("bob write draft: want 403, got %d (%s)", bobWriteRec.Code, bobWriteRec.Body.String())
	}
	if h.kp.saveHits.Load() != hitsBeforeBob {
		t.Fatalf("bob denied write must produce 0 upstream write hits")
	}

	// Step 7: Kill-switch readonly (blocks write, allows read) -> disabled (blocks all) -> delete restores access.
	runE2EKillSwitchChecks(t, h, createdID)

	// Step 8: mockSrv.DisableUser("op_alice") -> next HTTP call immediately returns 401 oauth_reconnect_required & status disconnected.
	h.mockSrv.DisableUser("op_alice")
	afterDisableRec, _ := h.getCapabilities(e2eAliceTok)
	if afterDisableRec.Code != http.StatusUnauthorized || decodeErrorCode(t, afterDisableRec) != "oauth_reconnect_required" {
		t.Fatalf("after DisableUser: want 401 oauth_reconnect_required, got %d (%s)", afterDisableRec.Code, afterDisableRec.Body.String())
	}
	aliceAfterRec := h.doJSON(http.MethodGet, "/api/v2/bizruntime/oauth/kp-mall/status", e2eAliceTok, nil)
	var aliceAfter EmployeeOAuthStatus
	_ = json.Unmarshal(aliceAfterRec.Body.Bytes(), &aliceAfter)
	if aliceAfter.Connected {
		t.Fatalf("expected alice oauth status disconnected after DisableUser, got %+v", aliceAfter)
	}

	// Step 9: Promote v0.2.0 -> fde_bob routes to v0.2.0 (prod); Rollback -> fde_bob reverts to v0.1.0 (prod).
	if rec := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/promote", e2eAdminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("promote v0.2.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	_, bobPromCaps := h.getCapabilities(e2eBobTok)
	if bobPromCaps.Version != "0.2.0" || bobPromCaps.Slot != SlotProd {
		t.Fatalf("after promote: expected bob on v0.2.0 prod, got %+v", bobPromCaps)
	}
	if rec := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/rollback", e2eAdminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("rollback to v0.1.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	_, bobRBCaps := h.getCapabilities(e2eBobTok)
	if bobRBCaps.Version != "0.1.0" || bobRBCaps.Slot != SlotProd {
		t.Fatalf("after rollback: expected bob back on v0.1.0 prod, got %+v", bobRBCaps)
	}

	// Verify OAuth disconnect endpoint revokes fde_bob cleanly.
	discRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/oauth/kp-mall/disconnect", e2eBobTok, nil)
	if discRec.Code != http.StatusOK {
		t.Fatalf("bob disconnect: want 200, got %d (%s)", discRec.Code, discRec.Body.String())
	}
	bobAfterDisc, _ := h.getCapabilities(e2eBobTok)
	if bobAfterDisc.Code != http.StatusUnauthorized || decodeErrorCode(t, bobAfterDisc) != "oauth_reconnect_required" {
		t.Fatalf("bob capabilities after disconnect: want 401 oauth_reconnect_required, got %d (%s)", bobAfterDisc.Code, bobAfterDisc.Body.String())
	}
}

func runE2EAliceWriteAndAuditChecks(t *testing.T, h *e2eHubHarness) string {
	t.Helper()
	openRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/drafts", e2eAliceTok, OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic", "mall.product.set_level_price"},
		Initial: map[string]map[string]any{
			"basic": {
				"name":        "E2E 有机龙井礼盒",
				"category_id": "cat-tea",
				"price":       "288.00",
				"images":      []any{map[string]any{"url": "https://cdn.example.com/tea.png", "is_cover": true, "sort": 1}},
			},
		},
	})
	if openRec.Code != http.StatusCreated {
		t.Fatalf("open multi-section draft: want 201, got %d (%s)", openRec.Code, openRec.Body.String())
	}
	var dv DraftView
	_ = json.Unmarshal(openRec.Body.Bytes(), &dv)

	// Stale revision patch -> 409 draft_revision_conflict.
	staleRec := h.doJSON(http.MethodPatch, "/api/v2/bizruntime/packs/kp-mall/drafts/"+dv.DraftID, e2eAliceTok, PatchDraftRequest{
		ExpectedRevision: 99,
		Patches:          []engine.DraftPatch{{SectionAspect: "level_price", Field: "items", CellKey: "default:vip", Value: "228.00"}},
	})
	if staleRec.Code != http.StatusConflict || decodeErrorCode(t, staleRec) != "draft_revision_conflict" {
		t.Fatalf("stale patch: want 409 draft_revision_conflict, got %d (%s)", staleRec.Code, staleRec.Body.String())
	}

	// Valid patch -> 200 ready.
	patchRec := h.doJSON(http.MethodPatch, "/api/v2/bizruntime/packs/kp-mall/drafts/"+dv.DraftID, e2eAliceTok, PatchDraftRequest{
		ExpectedRevision: dv.Revision,
		Patches:          []engine.DraftPatch{{SectionAspect: "level_price", Field: "items", CellKey: "default:vip", Value: "228.00"}},
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch draft: want 200, got %d (%s)", patchRec.Code, patchRec.Body.String())
	}

	// Request confirmation -> Execute -> Verify replay rejected with 409 confirm_token_replayed.
	confRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/drafts/"+dv.DraftID+"/confirm-request", e2eAliceTok, nil)
	if confRec.Code != http.StatusOK {
		t.Fatalf("confirm-request: want 200, got %d (%s)", confRec.Code, confRec.Body.String())
	}
	var cv ConfirmView
	_ = json.Unmarshal(confRec.Body.Bytes(), &cv)
	if cv.Confirm == nil || cv.Confirm.ConfirmToken == "" {
		t.Fatalf("expected non-empty confirm_token: %+v", cv)
	}

	execRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/drafts/"+dv.DraftID+"/execute", e2eAliceTok, map[string]any{
		"confirm_token": cv.Confirm.ConfirmToken,
	})
	if execRec.Code != http.StatusOK {
		t.Fatalf("execute draft: want 200, got %d (%s)", execRec.Code, execRec.Body.String())
	}
	var ev ExecuteView
	_ = json.Unmarshal(execRec.Body.Bytes(), &ev)
	if ev.Report == nil || ev.Report.Status != engine.DraftCompleted || len(ev.Report.Steps) != 2 || !ev.Report.Steps[0].ReadbackVerified {
		t.Fatalf("unexpected execution report: %+v", ev.Report)
	}
	createdID, _ := ev.Report.Steps[0].Output["product_id"].(string)
	if createdID == "" {
		t.Fatalf("missing created product_id in step 0 output")
	}

	// Replaying confirm_token fails (400 completed-draft or 409 token-replayed) with 0 upstream writes.
	hitsBeforeReplay := h.kp.saveHits.Load()
	replayRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/drafts/"+dv.DraftID+"/execute", e2eAliceTok, map[string]any{
		"confirm_token": cv.Confirm.ConfirmToken,
	})
	if (replayRec.Code != http.StatusConflict && replayRec.Code != http.StatusBadRequest) || h.kp.saveHits.Load() != hitsBeforeReplay {
		t.Fatalf("replayed confirm_token: want 400/409 and 0 extra writes, got %d (%s)", replayRec.Code, replayRec.Body.String())
	}

	// Read back created product via HTTP read endpoint.
	readRec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/read", e2eAliceTok, map[string]any{
		"op_id": "mall.product.get_detail",
		"input": map[string]any{"product_id": createdID},
	})
	if readRec.Code != http.StatusOK {
		t.Fatalf("read product detail: want 200, got %d (%s)", readRec.Code, readRec.Body.String())
	}

	// Verify immutable audit log via control plane API (dual identity, confirm_token_id, sanitized_input without secrets).
	audRec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/audit?pack_id=kp-mall&fde_user_id=fde_alice", e2eAuditorTok, nil)
	if audRec.Code != http.StatusOK {
		t.Fatalf("query audit: want 200, got %d (%s)", audRec.Code, audRec.Body.String())
	}
	if strings.Contains(audRec.Body.String(), "e2e-secret-kp-mall") || strings.Contains(audRec.Body.String(), "Bearer ") {
		t.Fatalf("audit response leaked secret or bearer token")
	}
	var audResp struct {
		Items []BizAuditRecord `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal(audRec.Body.Bytes(), &audResp)
	seenKinds := map[engine.AuditEventKind]bool{}
	hasSanitizedInput := false
	for _, rec := range audResp.Items {
		seenKinds[rec.Kind] = true
		if len(rec.SanitizedInput) > 0 {
			hasSanitizedInput = true
		}
		if rec.FDEUserID != "fde_alice" || rec.UpstreamUserID != "op_alice" || rec.ConfirmTokenID == "" {
			t.Fatalf("audit record missing dual identity or confirm_token_id: %+v", rec)
		}
	}
	if !seenKinds[engine.AuditWriteIntent] || !seenKinds[engine.AuditWriteResult] || !seenKinds[engine.AuditReadback] || !hasSanitizedInput {
		t.Fatalf("expected WRITE_INTENT, WRITE_RESULT, READBACK and sanitized_input, got kinds=%+v sanitized=%v", seenKinds, hasSanitizedInput)
	}
	return createdID
}

func runE2EKillSwitchChecks(t *testing.T, h *e2eHubHarness, productID string) {
	t.Helper()
	// Readonly: blocks write draft, allows read op.
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/kill-switches", e2eAdminTok, map[string]any{
		"pack_id": "kp-mall", "mode": "readonly", "reason": "e2e readonly drill",
	}); rec.Code != http.StatusOK {
		t.Fatalf("upsert readonly: want 200, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/drafts", e2eAliceTok, OpenDraftRequest{
		OpIDs: []string{"mall.product.create_basic"},
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("write under readonly: want 403, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/read", e2eAliceTok, map[string]any{
		"op_id": "mall.product.get_detail", "input": map[string]any{"product_id": productID},
	}); rec.Code != http.StatusOK {
		t.Fatalf("read under readonly: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Disabled: blocks reads too.
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/kill-switches", e2eAdminTok, map[string]any{
		"pack_id": "kp-mall", "mode": "disabled", "reason": "e2e full stop",
	}); rec.Code != http.StatusOK {
		t.Fatalf("upsert disabled: want 200, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/read", e2eAliceTok, map[string]any{
		"op_id": "mall.product.get_detail", "input": map[string]any{"product_id": productID},
	}); rec.Code == http.StatusOK {
		t.Fatalf("read under disabled must fail, got 200")
	}

	// Delete kill-switch restores access.
	if rec := h.doJSON(http.MethodDelete, "/control/v2/bizruntime/kill-switches?pack_id=kp-mall&op_id=", e2eAdminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete kill-switch: want 200, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/read", e2eAliceTok, map[string]any{
		"op_id": "mall.product.get_detail", "input": map[string]any{"product_id": productID},
	}); rec.Code != http.StatusOK {
		t.Fatalf("read after kill-switch delete: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
}
