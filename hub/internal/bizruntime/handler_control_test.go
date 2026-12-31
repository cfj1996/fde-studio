package bizruntime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

type controlHandlerHarness struct {
	t           *testing.T
	mux         *http.ServeMux
	stores      *Stores
	packs       *PackService
	oauth       *OAuthService
	pub         ed25519.PublicKey
	priv        ed25519.PrivateKey
	mockSrv     *mockauth.Server
	mockHTTP    *httptest.Server
	issuer      string
	redirectURI string
}

const (
	tokAdminT1     = "tok-admin-t1"
	tokOperatorT1  = "tok-op-t1"
	tokAuditorT1   = "tok-audit-t1"
	tokSubmitterT1 = "tok-submit-t1"
	tokMemberT1    = "tok-member-t1"
	tokAdminT2     = "tok-admin-t2"
)

func newControlHandlerHarness(t *testing.T) *controlHandlerHarness {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	mockHTTP := httptest.NewUnstartedServer(nil)
	issuer := "http://" + mockHTTP.Listener.Addr().String()
	mcfg := mockauth.DefaultKPConfig(issuer)
	mcfg.AutoApproveUser = "op_alice"
	mcfg.Clients[0].ClientSecret = "ctrl-client-secret-777"
	mockSrv, err := mockauth.NewServer(mcfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}
	mockHTTP.Config.Handler = mockSrv
	mockHTTP.Start()
	t.Cleanup(mockHTTP.Close)

	stores := NewMemoryStores()
	kek := bytes.Repeat([]byte{0x55}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	nowFn := func() time.Time { return time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC) }
	packs := NewPackService(stores, map[string]ed25519.PublicKey{"key-1": pub}, 1, nowFn)
	oauth := NewOAuthService(stores, cipher, OAuthServiceOptions{
		Now:                nowFn,
		DefaultRedirectURI: mcfg.Clients[0].RedirectURIs[0],
	})
	auth := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		tokAdminT1:     {UserID: "admin_t1", TenantID: "t1", Role: control.RolePlatformAdmin},
		tokOperatorT1:  {UserID: "op_t1", TenantID: "t1", Role: control.RoleOperator},
		tokAuditorT1:   {UserID: "aud_t1", TenantID: "t1", Role: control.RoleAuditor},
		tokSubmitterT1: {UserID: "dev_t1", TenantID: "t1", Role: control.RolePackSubmitter},
		tokMemberT1:    {UserID: "mem_t1", TenantID: "t1", Role: control.RoleMember},
		tokAdminT2:     {UserID: "admin_t2", TenantID: "t2", Role: control.RolePlatformAdmin},
	})

	h := NewControlHandler(packs, oauth, stores, auth)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	return &controlHandlerHarness{
		t:           t,
		mux:         mux,
		stores:      stores,
		packs:       packs,
		oauth:       oauth,
		pub:         pub,
		priv:        priv,
		mockSrv:     mockSrv,
		mockHTTP:    mockHTTP,
		issuer:      issuer,
		redirectURI: mcfg.Clients[0].RedirectURIs[0],
	}
}

func (h *controlHandlerHarness) buildSignedArchive(version string, securityEpoch int, addExtraReadOp bool) []byte {
	h.t.Helper()
	var mutate func(*bizpack.Pack)
	if addExtraReadOp {
		mutate = func(p *bizpack.Pack) {
			if len(p.Operations) > 0 {
				extra := p.Operations[0]
				extra.ID = "member.list_tiers_v2"
				p.Operations = append(p.Operations, extra)
			}
		}
	}
	return buildSignedKpMallArchive(h.t, h.priv, "key-1", version, securityEpoch, mutate)
}

func (h *controlHandlerHarness) doJSON(method, path, token string, body any) *httptest.ResponseRecorder {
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

func (h *controlHandlerHarness) doMultipartUpload(token string, filename string, content []byte) *httptest.ResponseRecorder {
	h.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		h.t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		h.t.Fatalf("write multipart file: %v", err)
	}
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func (h *controlHandlerHarness) doRawUpload(token string, content []byte) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload", bytes.NewReader(content))
	req.Header.Set("Content-Type", "application/octet-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func decodeErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope (%s): %v", rec.Body.String(), err)
	}
	return env.Error.Code
}

func TestControlHandler_RBACAndTenantIsolation(t *testing.T) {
	h := newControlHandlerHarness(t)

	// 1. Unauthenticated requests -> 401.
	if rec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/packs", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET packs: want 401, got %d", rec.Code)
	}

	// 2. Role matrix checks (403 on unauthorized role).
	cases := []struct {
		name   string
		method string
		path   string
		token  string
		body   any
		want   int
	}{
		{"member cannot list packs", http.MethodGet, "/control/v2/bizruntime/packs", tokMemberT1, nil, http.StatusForbidden},
		{"auditor cannot upload", http.MethodPost, "/control/v2/bizruntime/packs/upload", tokAuditorT1, nil, http.StatusForbidden},
		{"auditor cannot assign candidate", http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/candidate", tokAuditorT1, map[string]any{"version": "0.1.0", "testers": []string{"a"}}, http.StatusForbidden},
		{"submitter cannot promote", http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/promote", tokSubmitterT1, nil, http.StatusForbidden},
		{"submitter cannot read env", http.MethodGet, "/control/v2/bizruntime/packs/kp-mall/env", tokSubmitterT1, nil, http.StatusForbidden},
		{"submitter cannot read audit", http.MethodGet, "/control/v2/bizruntime/audit", tokSubmitterT1, nil, http.StatusForbidden},
		{"auditor cannot upsert kill-switch", http.MethodPut, "/control/v2/bizruntime/kill-switches", tokAuditorT1, map[string]any{"pack_id": "kp-mall", "mode": "readonly"}, http.StatusForbidden},
		{"auditor can list packs", http.MethodGet, "/control/v2/bizruntime/packs", tokAuditorT1, nil, http.StatusOK},
		{"submitter can list packs", http.MethodGet, "/control/v2/bizruntime/packs", tokSubmitterT1, nil, http.StatusOK},
		{"auditor can read audit", http.MethodGet, "/control/v2/bizruntime/audit", tokAuditorT1, nil, http.StatusOK},
	}
	for _, tc := range cases {
		rec := h.doJSON(tc.method, tc.path, tc.token, tc.body)
		if rec.Code != tc.want {
			t.Errorf("%s: got %d (%s), want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
	}

	// 3. Tenant isolation: t1 uploads pack, saves env, creates kill-switch & audit; t2 sees none of them.
	v1 := h.buildSignedArchive("0.1.0", 1, false)
	if rec := h.doRawUpload(tokSubmitterT1, v1); rec.Code != http.StatusCreated {
		t.Fatalf("t1 upload: want 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/env", tokAdminT1, map[string]any{
		"tenant_id":           "t2", // client-supplied tenant_id must be ignored
		"base_url":            h.issuer,
		"oauth_discovery_url": h.issuer + "/.well-known/oauth-authorization-server",
		"oauth_client_id":     "fde-hub",
		"allow_private_net":   true,
	}); rec.Code != http.StatusOK {
		t.Fatalf("t1 save env: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	// t2 tries to read t1's packs and env (even with ?tenant_id=t1).
	t2PacksRec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/packs?tenant_id=t1", tokAdminT2, nil)
	if t2PacksRec.Code != http.StatusOK {
		t.Fatalf("t2 list packs: want 200, got %d", t2PacksRec.Code)
	}
	var packResp struct {
		Items []PackSummaryItem `json:"items"`
	}
	_ = json.Unmarshal(t2PacksRec.Body.Bytes(), &packResp)
	if len(packResp.Items) != 0 {
		t.Fatalf("tenant isolation violated: t2 saw %d packs from t1", len(packResp.Items))
	}
	if rec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/packs/kp-mall/env", tokAdminT2, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("t2 get t1 env: want 404, got %d", rec.Code)
	}
}

func TestControlHandler_PackUploadDiffCandidatePromoteRollback(t *testing.T) {
	h := newControlHandlerHarness(t)
	v1 := h.buildSignedArchive("0.1.0", 1, false)
	v2 := h.buildSignedArchive("0.2.0", 2, true)

	// 1. Oversized (> 20 MiB) archive -> 413; tampered archive -> 400.
	oversized := bytes.Repeat([]byte{'a'}, MaxPackArchiveBytes+64)
	if rec := h.doRawUpload(tokSubmitterT1, oversized); rec.Code != http.StatusRequestEntityTooLarge || decodeErrorCode(t, rec) != "payload_too_large" {
		t.Fatalf("oversized upload: want 413 payload_too_large, got %d (%s)", rec.Code, rec.Body.String())
	}
	tampered := append([]byte(nil), v1...)
	tampered[len(tampered)-5] ^= 0xFF
	if rec := h.doRawUpload(tokSubmitterT1, tampered); rec.Code != http.StatusBadRequest {
		t.Fatalf("tampered upload: want 400, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Raw upload v1 -> 201; duplicate v1 -> 409.
	rec1 := h.doRawUpload(tokSubmitterT1, v1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("raw upload v1: want 201, got %d (%s)", rec1.Code, rec1.Body.String())
	}
	var sum1 PackVersionSummary
	if err := json.Unmarshal(rec1.Body.Bytes(), &sum1); err != nil || sum1.PackID != "kp-mall" || sum1.Version != "0.1.0" || sum1.UploadedBy != "dev_t1" {
		t.Fatalf("unexpected v1 summary: %+v err=%v", sum1, err)
	}
	if dupRec := h.doRawUpload(tokSubmitterT1, v1); dupRec.Code != http.StatusConflict || decodeErrorCode(t, dupRec) != "version_immutable" {
		t.Fatalf("duplicate upload: want 409 version_immutable, got %d (%s)", dupRec.Code, dupRec.Body.String())
	}

	// 3. Multipart upload v2 -> 201.
	rec2 := h.doMultipartUpload(tokOperatorT1, "kp-mall-0.2.0.fdepack", v2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("multipart upload v2: want 201, got %d (%s)", rec2.Code, rec2.Body.String())
	}

	// 4. Diff v1 -> v2 returns real added operation.
	diffRec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/packs/kp-mall/diff?from=0.1.0&to=0.2.0", tokAuditorT1, nil)
	if diffRec.Code != http.StatusOK {
		t.Fatalf("diff: want 200, got %d (%s)", diffRec.Code, diffRec.Body.String())
	}
	var diffResp struct {
		PackID      string               `json:"pack_id"`
		FromVersion string               `json:"from_version"`
		ToVersion   string               `json:"to_version"`
		Changes     []bizpack.DiffChange `json:"changes"`
	}
	if err := json.Unmarshal(diffRec.Body.Bytes(), &diffResp); err != nil || diffResp.PackID != "kp-mall" || len(diffResp.Changes) == 0 {
		t.Fatalf("unexpected diff response: %+v err=%v", diffResp, err)
	}

	// 5. Assign candidate v0.1.0 -> promote to prod -> assign candidate v0.2.0 -> promote -> rollback to v0.1.0 -> second rollback returns 400.
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/candidate", tokOperatorT1, map[string]any{
		"version": "0.1.0", "testers": []string{"fde_alice"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("assign candidate v0.1.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/promote", tokAdminT1, nil); rec.Code != http.StatusOK {
		t.Fatalf("promote v0.1.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/candidate", tokOperatorT1, map[string]any{
		"version": "0.2.0", "testers": []string{"fde_alice"},
	}); rec.Code != http.StatusOK {
		t.Fatalf("assign candidate v0.2.0: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	prom2 := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/promote", tokAdminT1, nil)
	if prom2.Code != http.StatusOK {
		t.Fatalf("promote v0.2.0: want 200, got %d (%s)", prom2.Code, prom2.Body.String())
	}
	var slotResp struct {
		Slot TenantPackSlot `json:"slot"`
	}
	_ = json.Unmarshal(prom2.Body.Bytes(), &slotResp)
	if slotResp.Slot.ProdVersion != "0.2.0" || slotResp.Slot.PrevProdVersion != "0.1.0" {
		t.Fatalf("unexpected promoted slot: %+v", slotResp.Slot)
	}

	rb1 := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/rollback", tokAdminT1, nil)
	if rb1.Code != http.StatusOK {
		t.Fatalf("rollback 1: want 200, got %d (%s)", rb1.Code, rb1.Body.String())
	}
	_ = json.Unmarshal(rb1.Body.Bytes(), &slotResp)
	if slotResp.Slot.ProdVersion != "0.1.0" {
		t.Fatalf("expected rollback to 0.1.0, got %+v", slotResp.Slot)
	}
	if rb2 := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/rollback", tokAdminT1, nil); rb2.Code != http.StatusBadRequest || decodeErrorCode(t, rb2) != "no_previous_version" {
		t.Fatalf("rollback 2: want 400 no_previous_version, got %d (%s)", rb2.Code, rb2.Body.String())
	}
}

func TestControlHandler_EnvManualTokenMaskingAndConformance(t *testing.T) {
	h := newControlHandlerHarness(t)

	// 1. Reject manual token keys (both struct trap field and raw JSON-only key like refresh_token).
	for _, key := range []string{"manual_token", "access_token", "bearer_token", "refresh_token", "static_token"} {
		rec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/env", tokAdminT1, map[string]any{
			"base_url":            "https://mall.example.com",
			"oauth_discovery_url": "https://auth.example.com/.well-known/oauth-authorization-server",
			"oauth_client_id":     "fde-hub",
			key:                   "leaked-employee-token",
		})
		if rec.Code != http.StatusBadRequest || decodeErrorCode(t, rec) != "manual_token_forbidden" {
			t.Fatalf("forbidden key %q: want 400 manual_token_forbidden, got %d (%s)", key, rec.Code, rec.Body.String())
		}
	}

	// 2. Save valid env with secret -> response masks secret, GET masks secret, conformance passes 6/6.
	secret := "ctrl-client-secret-777"
	saveRec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/packs/kp-mall/env", tokAdminT1, map[string]any{
		"base_url":             h.issuer,
		"allowed_hosts":        []string{strings.TrimPrefix(h.issuer, "http://")},
		"oauth_discovery_url":  h.issuer + "/.well-known/oauth-authorization-server",
		"oauth_client_id":      "fde-hub",
		"oauth_client_secret":  secret,
		"permission_keys_path": "/api/permission-keys",
		"allow_private_net":    true,
	})
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save env: want 200, got %d (%s)", saveRec.Code, saveRec.Body.String())
	}
	if strings.Contains(saveRec.Body.String(), secret) {
		t.Fatalf("PUT env leaked plaintext client_secret!")
	}
	var envView ProdEnvConfigView
	if err := json.Unmarshal(saveRec.Body.Bytes(), &envView); err != nil || !envView.HasClientSecret {
		t.Fatalf("expected has_client_secret=true, got %+v err=%v", envView, err)
	}

	getRec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/packs/kp-mall/env", tokAuditorT1, nil)
	if getRec.Code != http.StatusOK || strings.Contains(getRec.Body.String(), secret) {
		t.Fatalf("GET env failed or leaked secret: %d (%s)", getRec.Code, getRec.Body.String())
	}

	confRec := h.doJSON(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/conformance", tokOperatorT1, map[string]any{
		"test_username": "op_alice",
		"redirect_uri":  h.redirectURI,
	})
	if confRec.Code != http.StatusOK {
		t.Fatalf("conformance: want 200, got %d (%s)", confRec.Code, confRec.Body.String())
	}
	var report oauthconformance.Report
	if err := json.Unmarshal(confRec.Body.Bytes(), &report); err != nil || !report.Passed || len(report.Checks) != 6 {
		t.Fatalf("expected 6/6 conformance PASS, got %+v err=%v", report, err)
	}
}

func TestControlHandler_KillSwitchesAndAuditFiltering(t *testing.T) {
	h := newControlHandlerHarness(t)
	ctx := context.Background()

	// 1. Kill-switch CRUD.
	putRec := h.doJSON(http.MethodPut, "/control/v2/bizruntime/kill-switches", tokOperatorT1, map[string]any{
		"pack_id": "kp-mall",
		"op_id":   "set_member_tier_prices",
		"mode":    "readonly",
		"reason":  "promo freeze",
	})
	if putRec.Code != http.StatusOK {
		t.Fatalf("upsert kill-switch: want 200, got %d (%s)", putRec.Code, putRec.Body.String())
	}
	listRec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/kill-switches?pack_id=kp-mall", tokAuditorT1, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list kill-switches: want 200, got %d", listRec.Code)
	}
	var ksResp struct {
		Items []KillSwitchRule `json:"items"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &ksResp)
	if len(ksResp.Items) != 1 || ksResp.Items[0].UpdatedBy != "op_t1" || ksResp.Items[0].Source != KillSwitchSourceManual {
		t.Fatalf("unexpected kill-switch list: %+v", ksResp.Items)
	}
	delRec := h.doJSON(http.MethodDelete, "/control/v2/bizruntime/kill-switches?pack_id=kp-mall&op_id=set_member_tier_prices", tokAdminT1, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete kill-switch: want 200, got %d (%s)", delRec.Code, delRec.Body.String())
	}
	if delMissing := h.doJSON(http.MethodDelete, "/control/v2/bizruntime/kill-switches?pack_id=kp-mall&op_id=set_member_tier_prices", tokAdminT1, nil); delMissing.Code != http.StatusNotFound {
		t.Fatalf("delete missing kill-switch: want 404, got %d", delMissing.Code)
	}

	// 2. Audit filtering + tenant isolation.
	rbTrue := true
	_ = h.stores.Audits.AppendAudit(ctx, BizAuditRecord{
		AuditID: "aud_1", Kind: engine.AuditWriteIntent, TenantID: "t1", FDEUserID: "fde_alice",
		UpstreamUserID: "op_alice", PackID: "kp-mall", PackVersion: "0.2.0", OpID: "create_product", Status: "intent",
	})
	_ = h.stores.Audits.AppendAudit(ctx, BizAuditRecord{
		AuditID: "aud_2", Kind: engine.AuditReadback, TenantID: "t1", FDEUserID: "fde_bob",
		UpstreamUserID: "mgr_bob", PackID: "kp-mall", PackVersion: "0.1.0", OpID: "set_price", Status: "succeeded", ReadbackVerified: &rbTrue,
	})
	_ = h.stores.Audits.AppendAudit(ctx, BizAuditRecord{
		AuditID: "aud_3", Kind: engine.AuditWriteIntent, TenantID: "t2", FDEUserID: "fde_alice",
		UpstreamUserID: "op_alice", PackID: "kp-mall", PackVersion: "0.2.0", OpID: "create_product", Status: "intent",
	})

	audRec := h.doJSON(http.MethodGet, "/control/v2/bizruntime/audit?pack_id=kp-mall&fde_user_id=fde_alice&kind=WRITE_INTENT&limit=10&offset=0", tokAuditorT1, nil)
	if audRec.Code != http.StatusOK {
		t.Fatalf("query audit: want 200, got %d (%s)", audRec.Code, audRec.Body.String())
	}
	var audResp struct {
		Items []BizAuditRecord `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal(audRec.Body.Bytes(), &audResp)
	if audResp.Total != 1 || len(audResp.Items) != 1 || audResp.Items[0].AuditID != "aud_1" {
		t.Fatalf("unexpected filtered audit response: %+v", audResp)
	}
	if badKind := h.doJSON(http.MethodGet, "/control/v2/bizruntime/audit?kind=BOGUS", tokAuditorT1, nil); badKind.Code != http.StatusBadRequest {
		t.Fatalf("invalid audit kind: want 400, got %d", badKind.Code)
	}
}
