package bizruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

type testOAuthHarness struct {
	t            *testing.T
	stores       *Stores
	mem          *MemoryStore
	cipher       *security.EnvelopeCipher
	svc          *OAuthService
	mockSrv      *mockauth.Server
	httpSrv      *httptest.Server
	issuer       string
	redirectURI  string
	clientSecret string

	clockMu       sync.Mutex
	currentTime   time.Time
	refreshCalls  atomic.Int64
	revokeCalls   atomic.Int64
	exchangeCalls atomic.Int64
}

func newTestOAuthHarness(t *testing.T, clientSecret string) *testOAuthHarness {
	t.Helper()
	baseNow := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	h := &testOAuthHarness{
		t:            t,
		currentTime:  baseNow,
		clientSecret: clientSecret,
	}
	nowFn := func() time.Time {
		h.clockMu.Lock()
		defer h.clockMu.Unlock()
		return h.currentTime
	}

	httpSrv := httptest.NewUnstartedServer(nil)
	h.issuer = "http://" + httpSrv.Listener.Addr().String()
	cfg := mockauth.DefaultKPConfig(h.issuer)
	cfg.AutoApproveUser = "op_alice"
	cfg.Now = nowFn
	cfg.AccessTokenTTL = 10 * time.Minute
	cfg.RefreshTokenTTL = 24 * time.Hour
	if clientSecret != "" {
		cfg.Clients[0].ClientSecret = clientSecret
	}
	h.redirectURI = cfg.Clients[0].RedirectURIs[0]

	mockSrv, err := mockauth.NewServer(cfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}
	h.mockSrv = mockSrv
	httpSrv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" && r.Method == http.MethodPost {
			_ = r.ParseForm()
			switch r.PostFormValue("grant_type") {
			case "refresh_token":
				h.refreshCalls.Add(1)
			case "authorization_code":
				h.exchangeCalls.Add(1)
			}
		} else if r.URL.Path == "/oauth/revoke" && r.Method == http.MethodPost {
			h.revokeCalls.Add(1)
		}
		mockSrv.ServeHTTP(w, r)
	})
	httpSrv.Start()
	h.httpSrv = httpSrv
	t.Cleanup(httpSrv.Close)

	mem := NewMemoryStore()
	h.mem = mem
	h.stores = &Stores{
		Packs:        mem,
		EnvConfigs:   mem,
		OAuth:        mem,
		KillSwitches: mem,
		Confirm:      mem,
		Drafts:       mem,
		Audits:       mem,
	}

	kek := bytes.Repeat([]byte{0x42}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	h.cipher = cipher
	h.svc = NewOAuthService(h.stores, cipher, OAuthServiceOptions{
		Now:                nowFn,
		DefaultRedirectURI: h.redirectURI,
		RefreshSkew:        60 * time.Second,
	})
	return h
}

func (h *testOAuthHarness) advance(d time.Duration) {
	h.clockMu.Lock()
	h.currentTime = h.currentTime.Add(d)
	h.clockMu.Unlock()
}

func (h *testOAuthHarness) saveMockProdEnv(tenantID, packID string) *ProdEnvConfigView {
	h.t.Helper()
	view, err := h.svc.SaveProdEnvConfig(context.Background(), tenantID, packID, SaveProdEnvRequest{
		BaseURL:            h.issuer,
		AllowedHosts:       []string{strings.TrimPrefix(h.issuer, "http://")},
		OAuthDiscoveryURL:  h.issuer + "/.well-known/oauth-authorization-server",
		OAuthClientID:      "fde-hub",
		OAuthClientSecret:  h.clientSecret,
		PermissionKeysPath: "/api/permission-keys",
		ContextDefaults:    map[string]string{"shop_id": "S001"},
		AllowPrivateNet:    true,
	}, "admin_alice")
	if err != nil {
		h.t.Fatalf("SaveProdEnvConfig: %v", err)
	}
	return view
}

func (h *testOAuthHarness) approveAuthorizeURL(authorizeURL, autoApproveUser string) (code, state, iss string) {
	h.t.Helper()
	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodGet, authorizeURL, nil)
	if err != nil {
		h.t.Fatalf("new authorize request: %v", err)
	}
	if autoApproveUser != "" {
		req.Header.Set("X-Mock-Auto-Approve-User", autoApproveUser)
	}
	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatalf("GET authorizeURL: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		h.t.Fatalf("expected 302 redirect from mockauth, got %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		h.t.Fatalf("parse Location header: %v", err)
	}
	q := loc.Query()
	return q.Get("code"), q.Get("state"), q.Get("iss")
}

func (h *testOAuthHarness) bindEmployee(tenantID, fdeUserID, packID, upstreamUser string) *EmployeeOAuthStatus {
	h.t.Helper()
	ctx := context.Background()
	startRes, err := h.svc.StartAuthorize(ctx, tenantID, fdeUserID, packID, "")
	if err != nil {
		h.t.Fatalf("StartAuthorize: %v", err)
	}
	code, state, iss := h.approveAuthorizeURL(startRes.AuthorizeURL, upstreamUser)
	status, err := h.svc.CompleteCallback(ctx, tenantID, fdeUserID, packID, code, state, iss)
	if err != nil {
		h.t.Fatalf("CompleteCallback: %v", err)
	}
	return status
}

func TestOAuthService_B3_ProdEnvValidationEncryptionAndConformance(t *testing.T) {
	secret := "kp-super-secret-client-credential-999"
	h := newTestOAuthHarness(t, secret)
	ctx := context.Background()

	// 1. Reject manual tokens in any form.
	manualInputs := []SaveProdEnvRequest{
		{BaseURL: "https://mall.example.com", ManualToken: "tok_123"},
		{BaseURL: "https://mall.example.com", AccessToken: "tok_123"},
		{BaseURL: "https://mall.example.com", BearerToken: "tok_123"},
		{BaseURL: "https://mall.example.com", Token: "tok_123"},
		{BaseURL: "https://mall.example.com", AuthHeader: "Bearer tok_123"},
		{BaseURL: "https://mall.example.com", ContextDefaults: map[string]string{"access_token": "tok_123"}},
	}
	for i, tc := range manualInputs {
		if _, err := h.svc.SaveProdEnvConfig(ctx, "t1", "kp-mall", tc, "admin"); !errors.Is(err, ErrManualTokenForbidden) {
			t.Fatalf("manual token case %d: expected ErrManualTokenForbidden, got %v", i, err)
		}
	}

	// 2. Reject non-HTTPS or private/loopback URLs when AllowPrivateNet is false.
	unsafeURLs := []string{
		"http://mall.example.com",
		"https://127.0.0.1:8443",
		"https://10.0.0.8",
		"https://169.254.169.254/latest",
		"https://localhost:8443",
	}
	for _, u := range unsafeURLs {
		_, err := h.svc.SaveProdEnvConfig(ctx, "t1", "kp-mall", SaveProdEnvRequest{
			BaseURL:           u,
			OAuthDiscoveryURL: "https://auth.example.com/.well-known/oauth-authorization-server",
			OAuthClientID:     "fde-hub",
			AllowPrivateNet:   false,
		}, "admin")
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("unsafe base_url %q: expected ErrInvalidInput, got %v", u, err)
		}
	}

	// 3. Save valid config with client_secret and verify secret is encrypted at rest and never exposed in View.
	view := h.saveMockProdEnv("t1", "kp-mall")
	if !view.HasClientSecret {
		t.Fatalf("expected HasClientSecret=true")
	}
	viewJSON, _ := json.Marshal(view)
	if strings.Contains(string(viewJSON), secret) {
		t.Fatalf("ProdEnvConfigView leaked plaintext client_secret!")
	}

	stored, err := h.stores.EnvConfigs.GetEnvConfig(ctx, "t1", "kp-mall")
	if err != nil {
		t.Fatalf("GetEnvConfig: %v", err)
	}
	if stored.OAuthClientSecretEnv == nil || stored.OAuthClientSecretEnv.Ciphertext == "" {
		t.Fatalf("expected encrypted envelope for oauth_client_secret")
	}
	storedJSON, _ := json.Marshal(stored)
	if strings.Contains(string(storedJSON), secret) {
		t.Fatalf("stored ProdEnvConfig leaked plaintext client_secret!")
	}

	// Verify AAD binding: wrong tenant/pack AAD must fail decryption.
	if _, err := h.cipher.Decrypt(stored.OAuthClientSecretEnv, []byte("t2|kp-mall|oauth_client_secret")); err == nil {
		t.Fatalf("expected AAD mismatch to fail client_secret decryption")
	}

	// 4. Updating config without OAuthClientSecret preserves existing encrypted secret.
	updated, err := h.svc.SaveProdEnvConfig(ctx, "t1", "kp-mall", SaveProdEnvRequest{
		BaseURL:            h.issuer,
		AllowedHosts:       []string{strings.TrimPrefix(h.issuer, "http://")},
		OAuthDiscoveryURL:  h.issuer + "/.well-known/oauth-authorization-server",
		OAuthClientID:      "fde-hub",
		OAuthClientSecret:  "",
		PermissionKeysPath: "/api/permission-keys",
		AllowPrivateNet:    true,
	}, "admin_bob")
	if err != nil {
		t.Fatalf("SaveProdEnvConfig update: %v", err)
	}
	if !updated.HasClientSecret {
		t.Fatalf("expected existing encrypted client_secret to be preserved when omitted")
	}
	gotView, err := h.svc.GetProdEnvConfigView(ctx, "t1", "kp-mall")
	if err != nil || !gotView.HasClientSecret || gotView.UpdatedBy != "admin_bob" {
		t.Fatalf("GetProdEnvConfigView unexpected result: %+v err=%v", gotView, err)
	}

	// 5. RunConformanceCheck decrypts client_secret in memory and passes 6/6 against mockauth.
	report, err := h.svc.RunConformanceCheck(ctx, "t1", "kp-mall", ConformanceCheckRequest{
		RedirectURI:  h.redirectURI,
		TestUsername: "op_alice",
	})
	if err != nil {
		t.Fatalf("RunConformanceCheck: %v", err)
	}
	if !report.Passed || len(report.Checks) != 6 {
		t.Fatalf("expected 6/6 conformance PASS, got passed=%v checks=%+v", report.Passed, report.Checks)
	}
	for _, c := range report.Checks {
		if c.Status != oauthconformance.StatusPassed {
			t.Errorf("check %s failed: status=%s detail=%s", c.ID, c.Status, c.Detail)
		}
	}
}

func TestOAuthService_B4_PKCEFlowCSRFAndMixUpDefense(t *testing.T) {
	h := newTestOAuthHarness(t, "confidential-secret-b4")
	h.saveMockProdEnv("t1", "kp-mall")
	ctx := context.Background()

	// Disconnected status before binding.
	preStatus, err := h.svc.GetStatus(ctx, "t1", "fde_alice", "kp-mall")
	if err != nil || preStatus.Connected {
		t.Fatalf("expected disconnected status before bind, got %+v err=%v", preStatus, err)
	}

	// 1. Mix-Up attack: wrong iss in callback must return ErrIssuerMismatch.
	start1, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "kp-mall", "")
	if err != nil {
		t.Fatalf("StartAuthorize: %v", err)
	}
	authU, err := url.Parse(start1.AuthorizeURL)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if authU.Query().Get("code_challenge_method") != "S256" ||
		authU.Query().Get("response_type") != "code" ||
		authU.Query().Get("resource") != h.issuer ||
		authU.Query().Get("code_challenge") == "" {
		t.Fatalf("authorize URL missing required OAuth 2.1 params: %s", start1.AuthorizeURL)
	}
	code1, state1, _ := h.approveAuthorizeURL(start1.AuthorizeURL, "op_alice")
	if _, err := h.svc.CompleteCallback(ctx, "t1", "fde_alice", "kp-mall", code1, state1, "https://evil-as.example.com"); !errors.Is(err, ErrIssuerMismatch) {
		t.Fatalf("wrong iss: expected ErrIssuerMismatch, got %v", err)
	}

	// 2. Replayed state must be rejected with ErrStateConsumed.
	if _, err := h.svc.CompleteCallback(ctx, "t1", "fde_alice", "kp-mall", code1, state1, h.issuer); !errors.Is(err, ErrStateConsumed) {
		t.Fatalf("replayed state: expected ErrStateConsumed, got %v", err)
	}

	// 3. Expired state must be rejected with ErrStateExpired.
	startExp, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "kp-mall", "")
	if err != nil {
		t.Fatalf("StartAuthorize expired: %v", err)
	}
	codeExp, stateExp, issExp := h.approveAuthorizeURL(startExp.AuthorizeURL, "op_alice")
	h.advance(11 * time.Minute)
	if _, err := h.svc.CompleteCallback(ctx, "t1", "fde_alice", "kp-mall", codeExp, stateExp, issExp); !errors.Is(err, ErrStateExpired) {
		t.Fatalf("expired state: expected ErrStateExpired, got %v", err)
	}

	// 4. CSRF attack: state created for fde_alice submitted by fde_bob -> ErrCSRFStateMismatch.
	startCSRF, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "kp-mall", "")
	if err != nil {
		t.Fatalf("StartAuthorize csrf: %v", err)
	}
	codeCSRF, stateCSRF, issCSRF := h.approveAuthorizeURL(startCSRF.AuthorizeURL, "op_alice")
	if _, err := h.svc.CompleteCallback(ctx, "t1", "fde_bob", "kp-mall", codeCSRF, stateCSRF, issCSRF); !errors.Is(err, ErrCSRFStateMismatch) {
		t.Fatalf("wrong user state: expected ErrCSRFStateMismatch, got %v", err)
	}

	// 5. Unknown/forged state -> ErrCSRFStateMismatch.
	if _, err := h.svc.CompleteCallback(ctx, "t1", "fde_alice", "kp-mall", "any-code", "forged-state", h.issuer); !errors.Is(err, ErrCSRFStateMismatch) {
		t.Fatalf("unknown state: expected ErrCSRFStateMismatch, got %v", err)
	}

	// 6. Valid PKCE flow binds upstream_user_id and encrypts access & refresh tokens at rest.
	status := h.bindEmployee("t1", "fde_alice", "kp-mall", "op_alice")
	if !status.Connected || status.Status != BindingStatusActive || status.UpstreamUserID != "op_alice" {
		t.Fatalf("unexpected bound status: %+v", status)
	}

	// Verify decrypted access token works with mockauth, and raw stored record has zero plaintext tokens.
	principal := engine.Principal{TenantID: "t1", FDEUserID: "fde_alice"}
	at, err := h.svc.AccessToken(ctx, principal, "kp-mall")
	if err != nil || at == "" {
		t.Fatalf("AccessToken: token=%q err=%v", at, err)
	}
	info, err := h.mockSrv.ValidateAccessToken(at)
	if err != nil || info.UserID != "op_alice" {
		t.Fatalf("ValidateAccessToken: info=%+v err=%v", info, err)
	}

	rawBinding, err := h.stores.OAuth.GetBinding(ctx, "t1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("GetBinding: %v", err)
	}
	if rawBinding.AccessTokenEnv == nil || rawBinding.RefreshTokenEnv == nil {
		t.Fatalf("expected both access and refresh token envelopes stored")
	}
	plainRT, err := h.cipher.Decrypt(rawBinding.RefreshTokenEnv, []byte("t1|fde_alice|kp-mall|oauth_token"))
	if err != nil || len(plainRT) == 0 {
		t.Fatalf("decrypt stored refresh token: %v", err)
	}
	rawJSON, _ := json.Marshal(rawBinding)
	if strings.Contains(string(rawJSON), at) || strings.Contains(string(rawJSON), string(plainRT)) {
		t.Fatalf("stored binding contains plaintext access or refresh token!")
	}
	statusJSON, _ := json.Marshal(status)
	if strings.Contains(string(statusJSON), at) || strings.Contains(string(statusJSON), string(plainRT)) {
		t.Fatalf("EmployeeOAuthStatus leaked plaintext token!")
	}
	// Verify cross-user AAD tampering fails decryption.
	if _, err := h.cipher.Decrypt(rawBinding.AccessTokenEnv, []byte("t1|fde_bob|kp-mall|oauth_token")); err == nil {
		t.Fatalf("expected cross-user AAD decryption to fail")
	}
}

func TestOAuthService_B5_ConcurrentSingleFlightRefreshDisableAndDisconnect(t *testing.T) {
	h := newTestOAuthHarness(t, "")
	h.saveMockProdEnv("t1", "kp-mall")
	ctx := context.Background()

	h.bindEmployee("t1", "fde_alice", "kp-mall", "op_alice")
	principal := engine.Principal{TenantID: "t1", FDEUserID: "fde_alice"}

	initialAT, err := h.svc.AccessToken(ctx, principal, "kp-mall")
	if err != nil {
		t.Fatalf("initial AccessToken: %v", err)
	}
	initialBinding, err := h.stores.OAuth.GetBinding(ctx, "t1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("GetBinding: %v", err)
	}
	initialRT, err := h.cipher.Decrypt(initialBinding.RefreshTokenEnv, []byte("t1|fde_alice|kp-mall|oauth_token"))
	if err != nil {
		t.Fatalf("decrypt initial refresh token: %v", err)
	}

	// Expire access token (TTL is 10m; advance 11m while refresh token TTL is 24h).
	h.advance(11 * time.Minute)
	h.refreshCalls.Store(0)

	// Launch 8 concurrent goroutines calling AccessToken simultaneously.
	const workers = 8
	startCh := make(chan struct{})
	results := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-startCh
			results[idx], errs[idx] = h.svc.AccessToken(ctx, principal, "kp-mall")
		}(i)
	}
	close(startCh)
	wg.Wait()

	if got := h.refreshCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 single-flight refresh_token call, got %d", got)
	}
	rotatedAT := results[0]
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d returned error: %v", i, errs[i])
		}
		if results[i] != rotatedAT {
			t.Fatalf("worker %d got inconsistent token %q != %q", i, results[i], rotatedAT)
		}
	}
	if rotatedAT == "" || rotatedAT == initialAT {
		t.Fatalf("expected rotated access token to differ from initial token")
	}
	if _, err := h.mockSrv.ValidateAccessToken(rotatedAT); err != nil {
		t.Fatalf("rotated access token invalid on mockauth: %v", err)
	}

	// Verify stored refresh token was rotated & re-encrypted.
	afterBinding, err := h.stores.OAuth.GetBinding(ctx, "t1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("GetBinding after rotation: %v", err)
	}
	rotatedRT, err := h.cipher.Decrypt(afterBinding.RefreshTokenEnv, []byte("t1|fde_alice|kp-mall|oauth_token"))
	if err != nil {
		t.Fatalf("decrypt rotated refresh token: %v", err)
	}
	if string(rotatedRT) == string(initialRT) {
		t.Fatalf("expected refresh_token to rotate in storage")
	}

	// MarkBindingExpired forces immediate reconnect on next AccessToken call.
	if err := h.svc.MarkBindingExpired(ctx, "t1", "fde_alice", "kp-mall"); err != nil {
		t.Fatalf("MarkBindingExpired: %v", err)
	}
	if _, err := h.svc.AccessToken(ctx, principal, "kp-mall"); !errors.Is(err, ErrOAuthReconnectRequired) {
		t.Fatalf("after MarkBindingExpired: expected ErrOAuthReconnectRequired, got %v", err)
	}

	// Rebind, then disable user upstream -> forced refresh returns 400 -> revokes locally & returns ErrOAuthReconnectRequired.
	h.bindEmployee("t1", "fde_alice", "kp-mall", "op_alice")
	h.mockSrv.DisableUser("op_alice")
	h.advance(11 * time.Minute)
	if _, err := h.svc.AccessToken(ctx, principal, "kp-mall"); !errors.Is(err, ErrOAuthReconnectRequired) {
		t.Fatalf("after DisableUser + refresh: expected ErrOAuthReconnectRequired, got %v", err)
	}
	revokedBinding, err := h.stores.OAuth.GetBinding(ctx, "t1", "fde_alice", "kp-mall")
	if err != nil {
		t.Fatalf("GetBinding after DisableUser: %v", err)
	}
	if revokedBinding.Status != BindingStatusRevoked || revokedBinding.AccessTokenEnv != nil || revokedBinding.RefreshTokenEnv != nil {
		t.Fatalf("expected revoked status and wiped token envelopes, got %+v", revokedBinding)
	}

	// Re-enable user, rebind, and test Disconnect (RFC 7009 revoke upstream + wipe local).
	h.mockSrv.EnableUser("op_alice")
	h.bindEmployee("t1", "fde_alice", "kp-mall", "op_alice")
	activeAT, err := h.svc.AccessToken(ctx, principal, "kp-mall")
	if err != nil {
		t.Fatalf("AccessToken before disconnect: %v", err)
	}
	if _, err := h.mockSrv.ValidateAccessToken(activeAT); err != nil {
		t.Fatalf("expected active token valid before disconnect: %v", err)
	}
	h.revokeCalls.Store(0)

	if err := h.svc.Disconnect(ctx, "t1", "fde_alice", "kp-mall"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if h.revokeCalls.Load() == 0 {
		t.Fatalf("expected Disconnect to invoke upstream RFC 7009 /oauth/revoke")
	}
	if _, err := h.mockSrv.ValidateAccessToken(activeAT); err == nil {
		t.Fatalf("expected access token to be revoked upstream after Disconnect")
	}
	stAfter, err := h.svc.GetStatus(ctx, "t1", "fde_alice", "kp-mall")
	if err != nil || stAfter.Connected || stAfter.Status != BindingStatusRevoked {
		t.Fatalf("unexpected status after Disconnect: %+v err=%v", stAfter, err)
	}
	if _, err := h.svc.AccessToken(ctx, principal, "kp-mall"); !errors.Is(err, ErrOAuthReconnectRequired) {
		t.Fatalf("AccessToken after Disconnect: expected ErrOAuthReconnectRequired, got %v", err)
	}
}

func TestOAuthService_EdgeCases_DiscoverySkewAndCrossTenant(t *testing.T) {
	h := newTestOAuthHarness(t, "")
	ctx := context.Background()

	// 1. Unbound principal gets ErrOAuthReconnectRequired.
	if _, err := h.svc.AccessToken(ctx, engine.Principal{TenantID: "t1", FDEUserID: "fde_ghost"}, "kp-mall"); !errors.Is(err, ErrOAuthReconnectRequired) {
		t.Fatalf("unbound AccessToken: expected ErrOAuthReconnectRequired, got %v", err)
	}

	// 2. Discovery URL configured as bare issuer (without /.well-known/...) works for StartAuthorize & Conformance.
	if _, err := h.svc.SaveProdEnvConfig(ctx, "t1", "kp-mall", SaveProdEnvRequest{
		BaseURL:           h.issuer,
		OAuthDiscoveryURL: h.issuer,
		OAuthClientID:     "fde-hub",
		AllowPrivateNet:   true,
	}, "admin"); err != nil {
		t.Fatalf("SaveProdEnvConfig bare issuer: %v", err)
	}
	report, err := h.svc.RunConformanceCheck(ctx, "t1", "kp-mall", ConformanceCheckRequest{
		RedirectURI:  h.redirectURI,
		TestUsername: "op_alice",
	})
	if err != nil || !report.Passed {
		t.Fatalf("bare issuer conformance failed: report=%+v err=%v", report, err)
	}

	// 3. Empty iss -> ErrIssuerMismatch; cross-tenant state -> ErrCSRFStateMismatch.
	stEmptyIss, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "kp-mall", "")
	if err != nil {
		t.Fatalf("StartAuthorize: %v", err)
	}
	codeA, stateA, _ := h.approveAuthorizeURL(stEmptyIss.AuthorizeURL, "op_alice")
	if _, err := h.svc.CompleteCallback(ctx, "t1", "fde_alice", "kp-mall", codeA, stateA, ""); !errors.Is(err, ErrIssuerMismatch) {
		t.Fatalf("empty iss: expected ErrIssuerMismatch, got %v", err)
	}
	stCrossTenant, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "kp-mall", "")
	if err != nil {
		t.Fatalf("StartAuthorize cross-tenant: %v", err)
	}
	codeB, stateB, issB := h.approveAuthorizeURL(stCrossTenant.AuthorizeURL, "op_alice")
	if _, err := h.svc.CompleteCallback(ctx, "t2", "fde_alice", "kp-mall", codeB, stateB, issB); !errors.Is(err, ErrCSRFStateMismatch) {
		t.Fatalf("cross-tenant state: expected ErrCSRFStateMismatch, got %v", err)
	}

	// 4. Proactive refresh within RefreshSkew (9m30s into 10m TTL, skew=60s).
	h.bindEmployee("t1", "fde_alice", "kp-mall", "op_alice")
	p := engine.Principal{TenantID: "t1", FDEUserID: "fde_alice"}
	at1, err := h.svc.AccessToken(ctx, p, "kp-mall")
	if err != nil {
		t.Fatalf("AccessToken initial: %v", err)
	}
	h.refreshCalls.Store(0)
	h.advance(9*time.Minute + 30*time.Second)
	at2, err := h.svc.AccessToken(ctx, p, "kp-mall")
	if err != nil {
		t.Fatalf("AccessToken proactive refresh: %v", err)
	}
	if h.refreshCalls.Load() != 1 || at2 == at1 {
		t.Fatalf("expected proactive skew refresh (calls=%d, sameToken=%v)", h.refreshCalls.Load(), at2 == at1)
	}

	// 5. Discovery server with mismatched issuer or missing S256 is rejected.
	badAS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/.well-known/oauth-authorization-server/bad-iss" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                           "https://wrong.example.com",
				"authorization_endpoint":           "http://127.0.0.1/auth",
				"token_endpoint":                   "http://127.0.0.1/token",
				"code_challenge_methods_supported": []string{"S256"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                           "http://" + r.Host + "/no-s256",
			"authorization_endpoint":           "http://" + r.Host + "/auth",
			"token_endpoint":                   "http://" + r.Host + "/token",
			"code_challenge_methods_supported": []string{"plain"},
		})
	}))
	t.Cleanup(badAS.Close)

	_, err = h.svc.SaveProdEnvConfig(ctx, "t1", "bad-iss-pack", SaveProdEnvRequest{
		BaseURL:           badAS.URL,
		OAuthDiscoveryURL: badAS.URL + "/.well-known/oauth-authorization-server/bad-iss",
		OAuthClientID:     "fde-hub",
		AllowPrivateNet:   true,
	}, "admin")
	if err != nil {
		t.Fatalf("save bad-iss-pack: %v", err)
	}
	if _, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "bad-iss-pack", h.redirectURI); !errors.Is(err, ErrIssuerMismatch) {
		t.Fatalf("discovery issuer mismatch: expected ErrIssuerMismatch, got %v", err)
	}

	_, err = h.svc.SaveProdEnvConfig(ctx, "t1", "no-s256-pack", SaveProdEnvRequest{
		BaseURL:           badAS.URL,
		OAuthDiscoveryURL: badAS.URL + "/.well-known/oauth-authorization-server/no-s256",
		OAuthClientID:     "fde-hub",
		AllowPrivateNet:   true,
	}, "admin")
	if err != nil {
		t.Fatalf("save no-s256-pack: %v", err)
	}
	if _, err := h.svc.StartAuthorize(ctx, "t1", "fde_alice", "no-s256-pack", h.redirectURI); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("discovery missing S256: expected ErrInvalidInput, got %v", err)
	}
}
