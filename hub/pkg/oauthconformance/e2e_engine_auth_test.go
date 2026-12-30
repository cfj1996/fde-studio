package oauthconformance_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

type employeeTokenProvider struct {
	mu     sync.RWMutex
	tokens map[string]string // FDEUserID -> active access token
}

func newEmployeeTokenProvider() *employeeTokenProvider {
	return &employeeTokenProvider{tokens: make(map[string]string)}
}

func (p *employeeTokenProvider) setToken(fdeUserID, accessToken string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens[fdeUserID] = accessToken
}

func (p *employeeTokenProvider) AccessToken(_ context.Context, principal engine.Principal, _ string) (string, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	tok, ok := p.tokens[principal.FDEUserID]
	if !ok || tok == "" {
		return "", fmt.Errorf("no access token bound for user %q", principal.FDEUserID)
	}
	return tok, nil
}

type mockAuthorizedKPMall struct {
	mockAuth *mockauth.Server
	server   *httptest.Server
	issuer   string
	client   mockauth.Client

	mu            sync.Mutex
	nextSnowflake int64
	products      map[string]map[string]any
	writeHits     atomic.Int32
}

func newMockAuthorizedKPMall(t *testing.T) *mockAuthorizedKPMall {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	issuer := "http://" + srv.Listener.Addr().String()

	authCfg := mockauth.DefaultKPConfig(issuer)
	authCfg.AutoApproveUser = "op_alice"
	mockSrv, err := mockauth.NewServer(authCfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}

	kp := &mockAuthorizedKPMall{
		mockAuth:      mockSrv,
		server:        srv,
		issuer:        issuer,
		client:        authCfg.Clients[0],
		nextSnowflake: 1874938291047281664,
		products:      make(map[string]map[string]any),
	}

	mux := http.NewServeMux()
	mux.Handle("/.well-known/", mockSrv)
	mux.Handle("/oauth/", mockSrv)
	mux.Handle("/api/permission-keys", mockSrv)
	mux.HandleFunc("/admin/auth/permission-keys", kp.handleAdminPermissionKeys)
	mux.HandleFunc("/admin/product/save", kp.handleProductSave)
	mux.HandleFunc("/admin/product/", kp.handleProductDetail)

	srv.Config.Handler = mux
	srv.Start()
	t.Cleanup(srv.Close)
	return kp
}

func (k *mockAuthorizedKPMall) authenticate(w http.ResponseWriter, r *http.Request) (*mockauth.AccessTokenInfo, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	parts := strings.SplitN(auth, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "missing bearer token"})
		return nil, false
	}
	info, err := k.mockAuth.ValidateAccessToken(strings.TrimSpace(parts[1]))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "invalid, revoked, or disabled token"})
		return nil, false
	}
	return info, true
}

func (k *mockAuthorizedKPMall) handleAdminPermissionKeys(w http.ResponseWriter, r *http.Request) {
	info, ok := k.authenticate(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 0,
		"data": map[string]any{
			"user_id":         info.UserID,
			"permission_keys": info.PermissionKeys,
		},
	})
}

func (k *mockAuthorizedKPMall) handleProductDetail(w http.ResponseWriter, r *http.Request) {
	info, ok := k.authenticate(w, r)
	if !ok {
		return
	}
	if !slices.Contains(info.PermissionKeys, "product:view") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 403, "msg": "missing product:view"})
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/admin/product/")
	k.mu.Lock()
	rec, exists := k.products[id]
	var cp map[string]any
	if exists {
		cp = cloneMap(rec)
	}
	k.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "product not found"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": cp})
}

func (k *mockAuthorizedKPMall) handleProductSave(w http.ResponseWriter, r *http.Request) {
	k.writeHits.Add(1)
	info, ok := k.authenticate(w, r)
	if !ok {
		return
	}
	body, _ := io.ReadAll(r.Body)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 400, "msg": "invalid json"})
		return
	}

	prodID, _ := payload["prod_id"].(string)
	isCreate := strings.TrimSpace(prodID) == ""
	reqPerm := "price:set"
	if isCreate {
		reqPerm = "product:create"
	}
	if !slices.Contains(info.PermissionKeys, reqPerm) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 403, "msg": "missing " + reqPerm})
		return
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	if isCreate {
		prodID = fmt.Sprintf("%d", k.nextSnowflake)
		k.nextSnowflake++
		stored := cloneMap(payload)
		stored["prod_id"] = prodID
		stored["spu_cd"] = "SPU-" + prodID[len(prodID)-4:]
		stored["sale_sts"] = int64(1)
		stored["cost_prc"] = int64(6500)
		stored["detail_html"] = "<p>KP商品详情</p>"
		if _, hasImgs := stored["img_list"]; !hasImgs {
			stored["img_list"] = []any{}
		}
		stored["ver"] = int64(1)
		k.products[prodID] = stored
	} else {
		replaced := cloneMap(payload)
		replaced["prod_id"] = prodID
		replaced["ver"] = int64(2)
		k.products[prodID] = replaced
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 0,
		"data": map[string]any{"id": prodID},
	})
}

func cloneMap(in map[string]any) map[string]any {
	raw, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func performPKCEOAuthFlow(
	t *testing.T,
	issuer string,
	client mockauth.Client,
	userID string,
) (accessToken string, refreshToken string) {
	t.Helper()
	httpClient := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := "st_" + userID

	authURL, _ := url.Parse(issuer + "/oauth/authorize")
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", client.ClientID)
	q.Set("redirect_uri", client.RedirectURIs[0])
	q.Set("scope", "openid product:read product:write permission:read")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("resource", issuer)
	authURL.RawQuery = q.Encode()

	req, err := http.NewRequest(http.MethodGet, authURL.String(), nil)
	if err != nil {
		t.Fatalf("NewRequest authorize: %v", err)
	}
	req.Header.Set("X-Mock-Auto-Approve-User", userID)
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("authorize GET for %s: %v", userID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("authorize for %s returned HTTP %d: %s", userID, resp.StatusCode, string(body))
	}

	cb, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse callback location: %v", err)
	}
	if cb.Query().Get("state") != state || cb.Query().Get("iss") != issuer {
		t.Fatalf("callback state/iss mismatch: %s", cb.String())
	}
	code := cb.Query().Get("code")
	if code == "" {
		t.Fatalf("callback missing authorization code: %s", cb.String())
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {client.RedirectURIs[0]},
		"client_id":     {client.ClientID},
		"code_verifier": {verifier},
		"resource":      {issuer},
	}
	tokResp, err := httpClient.PostForm(issuer+"/oauth/token", form)
	if err != nil {
		t.Fatalf("token POST for %s: %v", userID, err)
	}
	defer tokResp.Body.Close()
	if tokResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(tokResp.Body)
		t.Fatalf("token exchange for %s returned HTTP %d: %s", userID, tokResp.StatusCode, string(body))
	}
	var tok mockauth.TokenResponse
	if err := json.NewDecoder(tokResp.Body).Decode(&tok); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tok.AccessToken == "" || tok.RefreshToken == "" {
		t.Fatalf("empty access/refresh token in response: %+v", tok)
	}
	return tok.AccessToken, tok.RefreshToken
}

func TestEndToEndMockAuthConformanceAndEnginePermissionPruning(t *testing.T) {
	ctx := context.Background()
	kp := newMockAuthorizedKPMall(t)

	// 1. Run oauthconformance.Run against the live mockauth + kp-mall platform -> 6/6 PASS.
	confReport, err := oauthconformance.Run(ctx, oauthconformance.TargetConfig{
		Issuer:             kp.issuer,
		Resource:           kp.issuer,
		ClientID:           kp.client.ClientID,
		RedirectURI:        kp.client.RedirectURIs[0],
		Scopes:             []string{"openid", "product:read", "product:write", "permission:read"},
		PermissionKeysPath: "/api/permission-keys",
		AuthorizeHeaders:   map[string]string{"X-Mock-Auto-Approve-User": "op_alice"},
		AllowPrivateNet:    true,
		HTTPTimeout:        5 * time.Second,
	})
	if err != nil {
		t.Fatalf("oauthconformance.Run: %v", err)
	}
	if !confReport.Passed || len(confReport.Checks) != 6 {
		t.Fatalf("expected conformance 6/6 PASS, got %+v", confReport)
	}

	// 2. Load real kp-mall BizPack and wire engine.Executor with employee OAuth TokenProvider.
	packDir := filepath.Join("..", "bizpack", "testdata", "kp-mall")
	pack, err := bizpack.LoadDir(os.DirFS(packDir))
	if err != nil {
		t.Fatalf("bizpack.LoadDir: %v", err)
	}
	for i := range pack.Operations {
		if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
			pack.Operations[i].Readback.Retry.BackoffMS = []int{2, 2, 2}
		}
	}

	tokProvider := newEmployeeTokenProvider()
	auditSink := engine.NewMemoryAuditSink()
	confirmStore := engine.NewMemoryConfirmStore()
	exec, err := engine.NewExecutor(pack, engine.RuntimeConfig{
		BaseURL:         kp.issuer,
		AllowPrivateNet: true,
		ConfirmSecret:   []byte("0123456789abcdef0123456789abcdef"),
		Tokens:          tokProvider,
		Audit:           auditSink,
	}, confirmStore)
	if err != nil {
		t.Fatalf("engine.NewExecutor: %v", err)
	}

	// =========================================================================
	// Flow A: op_alice (full product perms) -> OAuth PKCE -> read + Scenario 1/2 writes + Audit
	// =========================================================================
	aliceAT, aliceRT := performPKCEOAuthFlow(t, kp.issuer, kp.client, "op_alice")
	alicePrincipal := engine.Principal{
		TenantID:    "tenant-kp",
		FDEUserID:   "fde-alice",
		SessionID:   "sess-alice",
		PolicyEpoch: 1,
	}
	tokProvider.setToken(alicePrincipal.FDEUserID, aliceAT)

	aliceUID, alicePerms, err := exec.Requests().FetchPermissionKeys(ctx, alicePrincipal)
	if err != nil {
		t.Fatalf("op_alice FetchPermissionKeys: %v", err)
	}
	if aliceUID != "op_alice" {
		t.Fatalf("aliceUID = %q, want op_alice", aliceUID)
	}
	alicePrincipal.UpstreamUser = aliceUID

	aliceVisible := exec.Catalog().VisibleOperations(ctx, alicePrincipal, alicePerms)
	visibleIDs := make([]string, 0, len(aliceVisible))
	for _, op := range aliceVisible {
		visibleIDs = append(visibleIDs, op.ID)
	}
	for _, wantOp := range []string{"mall.product.create_basic", "mall.product.set_level_price", "mall.product.set_tags"} {
		if !slices.Contains(visibleIDs, wantOp) {
			t.Fatalf("expected %s visible to op_alice, got %v", wantOp, visibleIDs)
		}
	}

	aliceSess := &engine.SessionContext{EnvParams: map[string]any{"shop_id": "shop-01"}}
	// Scenario 1 write: create_basic.
	s1Draft, err := exec.Drafts().OpenDraftWithPermissions(ctx, alicePrincipal, alicePerms, aliceSess, []string{"mall.product.create_basic"}, map[string]map[string]any{
		"basic": {
			"name":        "OAuth羊绒大衣",
			"category_id": "cat-10",
			"price":       "199.00",
			"images": []any{
				map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1},
			},
		},
	})
	if err != nil {
		t.Fatalf("op_alice Scenario 1 OpenDraft: %v", err)
	}
	s1Confirm, err := exec.Confirm().BuildConfirmMessage(ctx, alicePrincipal, s1Draft)
	if err != nil {
		t.Fatalf("op_alice Scenario 1 BuildConfirmMessage: %v", err)
	}
	s1Report, err := exec.ConfirmAndExecute(ctx, alicePrincipal, aliceSess, s1Draft, s1Confirm.ConfirmToken, alicePerms)
	if err != nil {
		t.Fatalf("op_alice Scenario 1 ConfirmAndExecute: %v", err)
	}
	if s1Report.Status != engine.DraftCompleted || !s1Report.Steps[0].ReadbackVerified {
		t.Fatalf("op_alice Scenario 1 failed: %+v", s1Report)
	}
	createdID, _ := s1Report.Steps[0].Output["product_id"].(string)
	if createdID == "" {
		t.Fatalf("expected non-empty created product_id")
	}

	// Direct read request with op_alice Bearer token.
	readRes, err := exec.Requests().Execute(ctx, alicePrincipal, "mall.product.raw_detail", map[string]any{"id": createdID}, nil, "")
	if err != nil {
		t.Fatalf("op_alice read mall.product.raw_detail: %v", err)
	}
	if readRes == nil || readRes.Data == nil {
		t.Fatalf("expected non-empty read result for %s", createdID)
	}

	// Scenario 2 composed write: create_basic + set_level_price in one draft.
	s2Draft, err := exec.Drafts().OpenDraftWithPermissions(ctx, alicePrincipal, alicePerms, aliceSess, []string{
		"mall.product.create_basic",
		"mall.product.set_level_price",
	}, map[string]map[string]any{
		"basic": {
			"name":        "OAuth组合风衣",
			"category_id": "cat-20",
			"price":       "299.00",
			"images": []any{
				map[string]any{"url": "https://cdn.example.com/2.png", "is_cover": true, "sort": 1},
			},
		},
		"level_price": {
			"items": []any{
				map[string]any{"level": "vip", "price": "199.00"},
			},
		},
	})
	if err != nil {
		t.Fatalf("op_alice Scenario 2 OpenDraft: %v", err)
	}
	s2Confirm, err := exec.Confirm().BuildConfirmMessage(ctx, alicePrincipal, s2Draft)
	if err != nil {
		t.Fatalf("op_alice Scenario 2 BuildConfirmMessage: %v", err)
	}
	s2Report, err := exec.ConfirmAndExecute(ctx, alicePrincipal, aliceSess, s2Draft, s2Confirm.ConfirmToken, alicePerms)
	if err != nil {
		t.Fatalf("op_alice Scenario 2 ConfirmAndExecute: %v", err)
	}
	if s2Report.Status != engine.DraftCompleted || len(s2Report.Steps) != 2 || !s2Report.Steps[1].ReadbackVerified {
		t.Fatalf("op_alice Scenario 2 failed: %+v", s2Report)
	}

	// Verify WRITE_INTENT + WRITE_RESULT(succeeded) + READBACK audit trail for op_alice.
	var sawIntent, sawSucceeded bool
	for _, ev := range auditSink.Events() {
		if ev.UpstreamUserID != "op_alice" {
			t.Errorf("audit event UpstreamUserID = %q, want op_alice", ev.UpstreamUserID)
		}
		if ev.Kind == engine.AuditWriteIntent && ev.Status == "intent" {
			sawIntent = true
		}
		if ev.Kind == engine.AuditWriteResult && ev.Status == "succeeded" {
			sawSucceeded = true
		}
	}
	if !sawIntent || !sawSucceeded {
		t.Fatalf("expected WRITE_INTENT and WRITE_RESULT(succeeded) audits, got %+v", auditSink.Events())
	}

	// =========================================================================
	// Flow B: mgr_bob (["product:view"] read-only) -> write ops pruned & 0 write requests
	// =========================================================================
	bobAT, _ := performPKCEOAuthFlow(t, kp.issuer, kp.client, "mgr_bob")
	bobPrincipal := engine.Principal{
		TenantID:    "tenant-kp",
		FDEUserID:   "fde-bob",
		SessionID:   "sess-bob",
		PolicyEpoch: 1,
	}
	tokProvider.setToken(bobPrincipal.FDEUserID, bobAT)

	bobUID, bobPerms, err := exec.Requests().FetchPermissionKeys(ctx, bobPrincipal)
	if err != nil {
		t.Fatalf("mgr_bob FetchPermissionKeys: %v", err)
	}
	if bobUID != "mgr_bob" || !slices.Equal(bobPerms, []string{"product:view"}) {
		t.Fatalf("mgr_bob perms = (%q, %v), want (mgr_bob, [product:view])", bobUID, bobPerms)
	}
	bobPrincipal.UpstreamUser = bobUID

	for _, op := range exec.Catalog().VisibleOperations(ctx, bobPrincipal, bobPerms) {
		if op.IsWrite {
			t.Fatalf("expected all write ops pruned for mgr_bob, found visible write op %s", op.ID)
		}
	}
	for _, writeOp := range []string{"mall.product.create_basic", "mall.product.set_level_price", "mall.product.set_tags"} {
		if exec.Catalog().CanExecute(ctx, bobPrincipal, bobPerms, writeOp) {
			t.Fatalf("expected CanExecute(%s) == false for mgr_bob", writeOp)
		}
	}

	// mgr_bob can still execute read requests.
	if _, err := exec.Requests().Execute(ctx, bobPrincipal, "mall.product.raw_detail", map[string]any{"id": createdID}, nil, ""); err != nil {
		t.Fatalf("expected mgr_bob read mall.product.raw_detail to succeed, got %v", err)
	}

	// Attempting write draft creation or commit with mgr_bob MUST fail with 0 write HTTP requests.
	writesBeforeBob := kp.writeHits.Load()
	bobSess := &engine.SessionContext{EnvParams: map[string]any{"shop_id": "shop-01"}}
	if _, err := exec.Drafts().OpenDraftWithPermissions(ctx, bobPrincipal, bobPerms, bobSess, []string{"mall.product.create_basic"}, map[string]map[string]any{
		"basic": {"name": "非法写", "category_id": "cat-1", "price": "10.00"},
	}); err == nil {
		t.Fatalf("expected OpenDraftWithPermissions(create_basic) to reject mgr_bob")
	}
	// Also attempt ConfirmAndExecute directly with bobPerms on a fresh write draft -> rejected with 0 writes.
	bobBypassDraft, err := exec.Drafts().OpenDraft(ctx, bobPrincipal, bobSess, []string{"mall.product.create_basic"}, map[string]map[string]any{
		"basic": {"name": "绕过测试", "category_id": "cat-1", "price": "10.00"},
	})
	if err != nil {
		t.Fatalf("OpenDraft for bypass check: %v", err)
	}
	bobBypassConfirm, err := exec.Confirm().BuildConfirmMessage(ctx, bobPrincipal, bobBypassDraft)
	if err != nil {
		t.Fatalf("BuildConfirmMessage for bypass check: %v", err)
	}
	if _, err := exec.ConfirmAndExecute(ctx, bobPrincipal, bobSess, bobBypassDraft, bobBypassConfirm.ConfirmToken, bobPerms); err == nil {
		t.Fatalf("expected ConfirmAndExecute to reject mgr_bob missing product:create")
	}
	if kp.writeHits.Load() != writesBeforeBob {
		t.Fatalf("expected 0 write HTTP hits from mgr_bob, got +%d", kp.writeHits.Load()-writesBeforeBob)
	}

	// =========================================================================
	// Flow C: DisableUser("op_alice") -> immediate engine.ErrAuthExpired (401) & refresh fails
	// =========================================================================
	kp.mockAuth.DisableUser("op_alice")

	_, _, err = exec.Requests().FetchPermissionKeys(ctx, alicePrincipal)
	assertUpstreamAuthExpired(t, "FetchPermissionKeys after DisableUser", err)

	_, err = exec.Requests().Execute(ctx, alicePrincipal, "mall.product.raw_detail", map[string]any{"id": createdID}, nil, "")
	assertUpstreamAuthExpired(t, "raw_detail after DisableUser", err)

	refResp, err := http.PostForm(kp.issuer+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {aliceRT},
		"client_id":     {kp.client.ClientID},
		"resource":      {kp.issuer},
	})
	if err != nil {
		t.Fatalf("refresh POST after DisableUser: %v", err)
	}
	defer refResp.Body.Close()
	if refResp.StatusCode != http.StatusBadRequest && refResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected refresh after DisableUser to fail with 400/401, got HTTP %d", refResp.StatusCode)
	}
}

func assertUpstreamAuthExpired(t *testing.T, label string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected ErrAuthExpired error, got nil", label)
	}
	var uerr *engine.UpstreamError
	if !errors.As(err, &uerr) {
		t.Fatalf("%s: expected *engine.UpstreamError, got %T (%v)", label, err, err)
	}
	if uerr.Category != engine.ErrAuthExpired || uerr.Status != http.StatusUnauthorized {
		t.Fatalf("%s: got category=%q status=%d, want (%q, 401)", label, uerr.Category, uerr.Status, engine.ErrAuthExpired)
	}
}
