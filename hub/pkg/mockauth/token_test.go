package mockauth

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func obtainCode(t *testing.T, tsURL, clientID, redirectURI, challenge, resource, userHeader string) string {
	t.Helper()
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "openid product:read offline_access")
	q.Set("state", "st-1")
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("resource", resource)

	req, err := http.NewRequest(http.MethodGet, tsURL+"/oauth/authorize?"+q.Encode(), nil)
	if err != nil {
		t.Fatalf("new authorize req: %v", err)
	}
	if userHeader != "" {
		req.Header.Set(headerAutoApproveUser, userHeader)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatalf("GET authorize: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want 302", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("empty code in Location=%q", loc.String())
	}
	return code
}

func postTokenForm(t *testing.T, tsURL string, form url.Values, basicUser, basicPass string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, tsURL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("new token req: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if basicUser != "" {
		req.SetBasicAuth(basicUser, basicPass)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatalf("POST /oauth/token: %v", err)
	}
	defer resp.Body.Close()
	var buf strings.Builder
	b := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(b)
		if n > 0 {
			buf.Write(b[:n])
		}
		if rerr != nil {
			break
		}
	}
	return resp, []byte(buf.String())
}

func callPermissionKeys(t *testing.T, tsURL, bearer string) (*http.Response, PermissionKeysResponse) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, tsURL+"/api/permission-keys", nil)
	if err != nil {
		t.Fatalf("new perm req: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatalf("GET /api/permission-keys: %v", err)
	}
	defer resp.Body.Close()
	var out PermissionKeysResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode permission keys: %v", err)
		}
	}
	return resp, out
}

func TestMockAuthCodeReplayAndResourceBinding(t *testing.T) {
	const redirectURI = "http://127.0.0.1:8090/hub/api/oauth/callback"
	const resourceB = "https://resource-b.example"

	ts, srv := startTestServer(t, func(cfg *Config) {
		cfg.AllowedResources = []string{resourceB}
		cfg.Clients = append(cfg.Clients, Client{
			ClientID:      "conf-client",
			ClientSecret:  "top-secret-xyz",
			RedirectURIs:  []string{redirectURI},
			AllowedScopes: []string{"openid", "product:read", "offline_access"},
		})
	})

	verifier, challenge := testPKCEPair("verifier-code-replay-0123456789abcdef0123456789")
	code := obtainCode(t, ts.URL, "fde-hub", redirectURI, challenge, ts.URL, "")

	// 1) Wrong code_verifier rejected
	badForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"fde-hub"},
		"redirect_uri":  {redirectURI},
		"code":          {code},
		"code_verifier": {"wrong-verifier"},
		"resource":      {ts.URL},
	}
	resp, _ := postTokenForm(t, ts.URL, badForm, "", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong verifier status = %d, want 400", resp.StatusCode)
	}

	// 2) Mismatched resource rejected
	wrongResForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"fde-hub"},
		"redirect_uri":  {redirectURI},
		"code":          {code},
		"code_verifier": {verifier},
		"resource":      {resourceB},
	}
	resp, _ = postTokenForm(t, ts.URL, wrongResForm, "", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong resource status = %d, want 400", resp.StatusCode)
	}

	// 3) Valid exchange succeeds and stores only hashes
	okForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"fde-hub"},
		"redirect_uri":  {redirectURI},
		"code":          {code},
		"code_verifier": {verifier},
		"resource":      {ts.URL},
	}
	resp, body := postTokenForm(t, ts.URL, okForm, "", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid exchange status = %d, want 200; body=%s", resp.StatusCode, string(body))
	}
	var tok TokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		t.Fatalf("unmarshal token: %v", err)
	}
	if tok.AccessToken == "" || tok.RefreshToken == "" || tok.TokenType != "Bearer" || tok.ExpiresIn <= 0 {
		t.Fatalf("unexpected token response: %+v", tok)
	}

	// Verify no plaintext tokens in store
	srv.store.mu.Lock()
	_, plainAcc := srv.store.accessTokens[tok.AccessToken]
	_, plainRef := srv.store.refreshTokens[tok.RefreshToken]
	_, hashAcc := srv.store.accessTokens[hashSecret(tok.AccessToken)]
	_, hashRef := srv.store.refreshTokens[hashSecret(tok.RefreshToken)]
	srv.store.mu.Unlock()
	if plainAcc || plainRef {
		t.Fatalf("store must NEVER store plaintext access or refresh tokens")
	}
	if !hashAcc || !hashRef {
		t.Fatalf("store must index tokens by SHA-256 hex digest")
	}

	// Access token works before replay
	permResp, permBody := callPermissionKeys(t, ts.URL, tok.AccessToken)
	if permResp.StatusCode != http.StatusOK || permBody.UserID != "op_alice" {
		t.Fatalf("permission keys before replay = %d / %+v", permResp.StatusCode, permBody)
	}
	info, err := srv.ValidateAccessToken(tok.AccessToken)
	if err != nil || info.UserID != "op_alice" || info.Resource != ts.URL {
		t.Fatalf("ValidateAccessToken = (%+v, %v)", info, err)
	}

	// 4) Replay used code -> 400 AND revokes previously issued access + refresh tokens
	resp, _ = postTokenForm(t, ts.URL, okForm, "", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("code replay status = %d, want 400", resp.StatusCode)
	}
	permResp, _ = callPermissionKeys(t, ts.URL, tok.AccessToken)
	if permResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("access token after code replay status = %d, want 401", permResp.StatusCode)
	}
	if www := permResp.Header.Get("WWW-Authenticate"); !strings.Contains(www, "/.well-known/oauth-protected-resource") {
		t.Errorf("WWW-Authenticate = %q, want PRM metadata link", www)
	}
	refResp, _ := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"fde-hub"},
		"refresh_token": {tok.RefreshToken},
	}, "", "")
	if refResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("refresh token after code replay status = %d, want 400", refResp.StatusCode)
	}

	// 5) Cross-resource token binding: token minted for resourceB rejected (401) by resource A (/api/permission-keys)
	codeB := obtainCode(t, ts.URL, "fde-hub", redirectURI, challenge, resourceB, "")
	respB, bodyB := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"fde-hub"},
		"redirect_uri":  {redirectURI},
		"code":          {codeB},
		"code_verifier": {verifier},
		"resource":      {resourceB},
	}, "", "")
	if respB.StatusCode != http.StatusOK {
		t.Fatalf("exchange for resourceB status = %d, body=%s", respB.StatusCode, string(bodyB))
	}
	var tokB TokenResponse
	_ = json.Unmarshal(bodyB, &tokB)
	permB, _ := callPermissionKeys(t, ts.URL, tokB.AccessToken)
	if permB.StatusCode != http.StatusUnauthorized {
		t.Fatalf("cross-resource token on resource A status = %d, want 401", permB.StatusCode)
	}
	if _, err := srv.ValidateAccessToken(tokB.AccessToken); err == nil {
		t.Fatalf("ValidateAccessToken should fail for cross-resource token")
	}

	// 6) Confidential client auth: basic + post + wrong secret rejected
	codeConf := obtainCode(t, ts.URL, "conf-client", redirectURI, challenge, ts.URL, "")
	badConf, _ := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"conf-client"},
		"client_secret": {"wrong"},
		"redirect_uri":  {redirectURI},
		"code":          {codeConf},
		"code_verifier": {verifier},
		"resource":      {ts.URL},
	}, "", "")
	if badConf.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad client_secret status = %d, want 401", badConf.StatusCode)
	}
	okConf, _ := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirectURI},
		"code":          {codeConf},
		"code_verifier": {verifier},
		"resource":      {ts.URL},
	}, "conf-client", "top-secret-xyz")
	if okConf.StatusCode != http.StatusOK {
		t.Fatalf("valid client_secret_basic status = %d, want 200", okConf.StatusCode)
	}
}

func TestMockAuthRefreshReplayRevokesFamily(t *testing.T) {
	const redirectURI = "http://127.0.0.1:8090/hub/api/oauth/callback"
	ts, _ := startTestServer(t, nil)

	verifier, challenge := testPKCEPair("verifier-refresh-replay-0123456789abcdef012345")
	code := obtainCode(t, ts.URL, "fde-hub", redirectURI, challenge, ts.URL, "")
	resp1, body1 := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"fde-hub"},
		"redirect_uri":  {redirectURI},
		"code":          {code},
		"code_verifier": {verifier},
		"resource":      {ts.URL},
	}, "", "")
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("initial token exchange failed: %d %s", resp1.StatusCode, string(body1))
	}
	var tok1 TokenResponse
	_ = json.Unmarshal(body1, &tok1)

	// 1) Rotate refresh1 -> tok2
	resp2, body2 := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"fde-hub"},
		"refresh_token": {tok1.RefreshToken},
		"resource":      {ts.URL},
	}, "", "")
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("refresh rotation failed: %d %s", resp2.StatusCode, string(body2))
	}
	var tok2 TokenResponse
	_ = json.Unmarshal(body2, &tok2)
	if tok2.RefreshToken == "" || tok2.RefreshToken == tok1.RefreshToken {
		t.Fatalf("expected rotated refresh token distinct from old refresh token")
	}
	perm2, permBody := callPermissionKeys(t, ts.URL, tok2.AccessToken)
	if perm2.StatusCode != http.StatusOK || permBody.UserID != "op_alice" {
		t.Fatalf("tok2 permission keys = %d / %+v, want 200", perm2.StatusCode, permBody)
	}

	// 2) Replay stale refresh1 -> 400 AND revokes ENTIRE family (tok2.AccessToken -> 401, tok2.RefreshToken -> 400)
	replayResp, _ := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"fde-hub"},
		"refresh_token": {tok1.RefreshToken},
	}, "", "")
	if replayResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("refresh replay status = %d, want 400", replayResp.StatusCode)
	}

	permAfter, _ := callPermissionKeys(t, ts.URL, tok2.AccessToken)
	if permAfter.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tok2.AccessToken after replay status = %d, want 401", permAfter.StatusCode)
	}
	perm1After, _ := callPermissionKeys(t, ts.URL, tok1.AccessToken)
	if perm1After.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tok1.AccessToken after replay status = %d, want 401", perm1After.StatusCode)
	}
	ref2After, _ := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"fde-hub"},
		"refresh_token": {tok2.RefreshToken},
	}, "", "")
	if ref2After.StatusCode != http.StatusBadRequest {
		t.Fatalf("tok2.RefreshToken after replay status = %d, want 400", ref2After.StatusCode)
	}
}

func TestMockAuthRevokeAndDisableUserImmediateEffect(t *testing.T) {
	const redirectURI = "http://127.0.0.1:8090/hub/api/oauth/callback"

	nowMu := sync.Mutex{}
	nowVal := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	ts, srv := startTestServer(t, func(cfg *Config) {
		cfg.Now = func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return nowVal
		}
	})

	mintPair := func(userHdr string) TokenResponse {
		verifier, challenge := testPKCEPair("verifier-revoke-" + userHdr + "-0123456789abcdef012345")
		code := obtainCode(t, ts.URL, "fde-hub", redirectURI, challenge, ts.URL, userHdr)
		resp, body := postTokenForm(t, ts.URL, url.Values{
			"grant_type":    {"authorization_code"},
			"client_id":     {"fde-hub"},
			"redirect_uri":  {redirectURI},
			"code":          {code},
			"code_verifier": {verifier},
			"resource":      {ts.URL},
		}, "", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("mintPair failed: %d %s", resp.StatusCode, string(body))
		}
		var tok TokenResponse
		_ = json.Unmarshal(body, &tok)
		return tok
	}

	// 1) Unauthenticated /api/permission-keys returns 401 with PRM WWW-Authenticate
	unauth, _ := callPermissionKeys(t, ts.URL, "")
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauth.StatusCode)
	}
	if !strings.Contains(unauth.Header.Get("WWW-Authenticate"), ts.URL+"/.well-known/oauth-protected-resource") {
		t.Errorf("unexpected WWW-Authenticate: %q", unauth.Header.Get("WWW-Authenticate"))
	}

	// 2) RFC 7009 revoke refresh token revokes family (access + refresh), unknown token returns 200
	tokA := mintPair("op_alice")
	revResp, err := noRedirectClient().PostForm(ts.URL+"/oauth/revoke", url.Values{
		"token":           {tokA.RefreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {"fde-hub"},
	})
	if err != nil {
		t.Fatalf("POST /oauth/revoke: %v", err)
	}
	revResp.Body.Close()
	if revResp.StatusCode != http.StatusOK {
		t.Fatalf("revoke status = %d, want 200", revResp.StatusCode)
	}
	permA, _ := callPermissionKeys(t, ts.URL, tokA.AccessToken)
	if permA.StatusCode != http.StatusUnauthorized {
		t.Fatalf("access token after refresh revoke = %d, want 401", permA.StatusCode)
	}
	unkResp, err := noRedirectClient().PostForm(ts.URL+"/oauth/revoke", url.Values{
		"token":     {"nonexistent-token"},
		"client_id": {"fde-hub"},
	})
	if err != nil {
		t.Fatalf("POST unknown revoke: %v", err)
	}
	unkResp.Body.Close()
	if unkResp.StatusCode != http.StatusOK {
		t.Fatalf("unknown token revoke status = %d, want 200", unkResp.StatusCode)
	}

	// 2b) RFC 7009 revoke access token directly immediately returns 401
	tokAcc := mintPair("op_alice")
	revAccResp, err := noRedirectClient().PostForm(ts.URL+"/oauth/revoke", url.Values{
		"token":     {tokAcc.AccessToken},
		"client_id": {"fde-hub"},
	})
	if err != nil {
		t.Fatalf("POST access revoke: %v", err)
	}
	revAccResp.Body.Close()
	if revAccResp.StatusCode != http.StatusOK {
		t.Fatalf("access revoke status = %d, want 200", revAccResp.StatusCode)
	}
	permAccAfter, _ := callPermissionKeys(t, ts.URL, tokAcc.AccessToken)
	if permAccAfter.StatusCode != http.StatusUnauthorized {
		t.Fatalf("access token after direct revoke = %d, want 401", permAccAfter.StatusCode)
	}

	// 3) SetUserPermissions immediately reflected
	tokB := mintPair("op_alice")
	srv.SetUserPermissions("op_alice", []string{"product:view", "price:set"})
	permB, bodyB := callPermissionKeys(t, ts.URL, tokB.AccessToken)
	if permB.StatusCode != http.StatusOK || !slices.Equal(bodyB.PermissionKeys, []string{"product:view", "price:set"}) {
		t.Fatalf("updated permissions = %d / %v", permB.StatusCode, bodyB.PermissionKeys)
	}

	// 4) DisableUser immediately invalidates access & refresh; EnableUser restores future login only
	srv.DisableUser("op_alice")
	permDisabled, _ := callPermissionKeys(t, ts.URL, tokB.AccessToken)
	if permDisabled.StatusCode != http.StatusUnauthorized {
		t.Fatalf("access token after DisableUser = %d, want 401", permDisabled.StatusCode)
	}
	refDisabled, _ := postTokenForm(t, ts.URL, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {"fde-hub"},
		"refresh_token": {tokB.RefreshToken},
	}, "", "")
	if refDisabled.StatusCode != http.StatusBadRequest {
		t.Fatalf("refresh token after DisableUser = %d, want 400", refDisabled.StatusCode)
	}
	srv.EnableUser("op_alice")
	// Previously revoked token stays invalid even after re-enable
	permStillRevoked, _ := callPermissionKeys(t, ts.URL, tokB.AccessToken)
	if permStillRevoked.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old token after EnableUser should remain 401, got %d", permStillRevoked.StatusCode)
	}

	// 5) Concurrent -race refresh rotation: strictly 1 succeeds, others fail
	tokRace := mintPair("mgr_bob")
	const workers = 12
	var successes atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, _ := postTokenForm(t, ts.URL, url.Values{
				"grant_type":    {"refresh_token"},
				"client_id":     {"fde-hub"},
				"refresh_token": {tokRace.RefreshToken},
			}, "", "")
			if resp.StatusCode == http.StatusOK {
				successes.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("concurrent refresh rotation successes = %d, want exactly 1", got)
	}

	// 6) Token expiry immediately returns 401
	tokExp := mintPair("op_alice")
	nowMu.Lock()
	nowVal = nowVal.Add(11 * time.Minute)
	nowMu.Unlock()
	permExp, _ := callPermissionKeys(t, ts.URL, tokExp.AccessToken)
	if permExp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired access token status = %d, want 401", permExp.StatusCode)
	}
}
