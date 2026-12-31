package mockauth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func testPKCEPair(verifier string) (string, string) {
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func noRedirectClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func startTestServer(t *testing.T, mutate func(*Config)) (*httptest.Server, *Server) {
	t.Helper()
	var srv *Server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	cfg := DefaultKPConfig(ts.URL)
	cfg.AutoApproveUser = "op_alice"
	if mutate != nil {
		mutate(&cfg)
	}
	var err error
	srv, err = NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return ts, srv
}

func TestMockAuthDiscoveryMetadata(t *testing.T) {
	ts, _ := startTestServer(t, nil)
	client := noRedirectClient()

	resp, err := client.Get(ts.URL + "/.well-known/oauth-authorization-server")
	if err != nil {
		t.Fatalf("GET AS metadata failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("AS metadata status = %d, want 200", resp.StatusCode)
	}

	var asMeta AuthorizationServerMetadata
	if err := json.NewDecoder(resp.Body).Decode(&asMeta); err != nil {
		t.Fatalf("decode AS metadata: %v", err)
	}
	if asMeta.Issuer != ts.URL {
		t.Errorf("issuer = %q, want %q", asMeta.Issuer, ts.URL)
	}
	if asMeta.AuthorizationEndpoint != ts.URL+"/oauth/authorize" {
		t.Errorf("authorization_endpoint = %q", asMeta.AuthorizationEndpoint)
	}
	if asMeta.TokenEndpoint != ts.URL+"/oauth/token" {
		t.Errorf("token_endpoint = %q", asMeta.TokenEndpoint)
	}
	if asMeta.RevocationEndpoint != ts.URL+"/oauth/revoke" {
		t.Errorf("revocation_endpoint = %q", asMeta.RevocationEndpoint)
	}
	if len(asMeta.CodeChallengeMethodsSupported) != 1 || asMeta.CodeChallengeMethodsSupported[0] != "S256" {
		t.Errorf("code_challenge_methods_supported = %v, want [S256]", asMeta.CodeChallengeMethodsSupported)
	}
	if !asMeta.AuthorizationResponseIssParameterSupported {
		t.Errorf("authorization_response_iss_parameter_supported = false, want true")
	}
	if len(asMeta.ResponseTypesSupported) != 1 || asMeta.ResponseTypesSupported[0] != "code" {
		t.Errorf("response_types_supported = %v, want [code]", asMeta.ResponseTypesSupported)
	}
	if len(asMeta.GrantTypesSupported) != 2 {
		t.Errorf("grant_types_supported = %v, want authorization_code & refresh_token", asMeta.GrantTypesSupported)
	}
	if len(asMeta.TokenEndpointAuthMethodsSupported) != 3 {
		t.Errorf("token_endpoint_auth_methods_supported = %v, want 3 methods", asMeta.TokenEndpointAuthMethodsSupported)
	}

	prmResp, err := client.Get(ts.URL + "/.well-known/oauth-protected-resource")
	if err != nil {
		t.Fatalf("GET PRM failed: %v", err)
	}
	defer prmResp.Body.Close()
	if prmResp.StatusCode != http.StatusOK {
		t.Fatalf("PRM status = %d, want 200", prmResp.StatusCode)
	}

	var prm ProtectedResourceMetadata
	if err := json.NewDecoder(prmResp.Body).Decode(&prm); err != nil {
		t.Fatalf("decode PRM: %v", err)
	}
	if prm.Resource != ts.URL {
		t.Errorf("resource = %q, want %q", prm.Resource, ts.URL)
	}
	if len(prm.AuthorizationServers) != 1 || prm.AuthorizationServers[0] != ts.URL {
		t.Errorf("authorization_servers = %v, want [%q]", prm.AuthorizationServers, ts.URL)
	}
	if len(prm.ScopesSupported) == 0 {
		t.Errorf("scopes_supported should not be empty")
	}
	if len(prm.BearerMethodsSupported) != 1 || prm.BearerMethodsSupported[0] != "header" {
		t.Errorf("bearer_methods_supported = %v, want [header]", prm.BearerMethodsSupported)
	}
}

func TestMockAuthAuthorizePKCEAndRedirectURI(t *testing.T) {
	ts, srv := startTestServer(t, nil)
	client := noRedirectClient()
	_, challenge := testPKCEPair("test-verifier-0123456789abcdef0123456789abcdef")
	validRedirect := "http://127.0.0.1:8090/hub/api/oauth/callback"

	baseParams := func() url.Values {
		q := url.Values{}
		q.Set("response_type", "code")
		q.Set("client_id", "fde-hub")
		q.Set("redirect_uri", validRedirect)
		q.Set("scope", "openid product:read")
		q.Set("state", "st-xyz-123")
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
		q.Set("resource", ts.URL)
		return q
	}

	badCases := []struct {
		name   string
		mutate func(q url.Values)
	}{
		{"missing code_challenge", func(q url.Values) { q.Del("code_challenge") }},
		{"plain code_challenge_method", func(q url.Values) { q.Set("code_challenge_method", "plain") }},
		{"missing code_challenge_method", func(q url.Values) { q.Del("code_challenge_method") }},
		{"redirect localhost vs 127.0.0.1", func(q url.Values) { q.Set("redirect_uri", "http://localhost:8090/hub/api/oauth/callback") }},
		{"redirect path suffix", func(q url.Values) { q.Set("redirect_uri", validRedirect+"/evil") }},
		{"unknown client_id", func(q url.Values) { q.Set("client_id", "unknown-client") }},
		{"disallowed scope", func(q url.Values) { q.Set("scope", "admin:super") }},
		{"wrong resource", func(q url.Values) { q.Set("resource", "https://other.example.com") }},
		{"wrong response_type", func(q url.Values) { q.Set("response_type", "token") }},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			q := baseParams()
			tc.mutate(q)
			resp, err := client.Get(ts.URL + "/oauth/authorize?" + q.Encode())
			if err != nil {
				t.Fatalf("GET authorize failed: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			if loc := resp.Header.Get("Location"); loc != "" {
				t.Fatalf("must not redirect on invalid authorize request, got Location=%q", loc)
			}
		})
	}

	t.Run("valid auto-approve returns 302 with code, state, iss and stores only hash", func(t *testing.T) {
		q := baseParams()
		resp, err := client.Get(ts.URL + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatalf("GET authorize failed: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("status = %d, want 302; body=%s", resp.StatusCode, string(body))
		}
		loc, err := url.Parse(resp.Header.Get("Location"))
		if err != nil {
			t.Fatalf("parse Location: %v", err)
		}
		if loc.Scheme+"://"+loc.Host+loc.Path != validRedirect {
			t.Fatalf("redirect base = %q, want %q", loc.Scheme+"://"+loc.Host+loc.Path, validRedirect)
		}
		code := loc.Query().Get("code")
		if code == "" {
			t.Fatalf("missing code in redirect query")
		}
		if gotState := loc.Query().Get("state"); gotState != "st-xyz-123" {
			t.Errorf("state = %q, want st-xyz-123", gotState)
		}
		if gotIss := loc.Query().Get("iss"); gotIss != ts.URL {
			t.Errorf("iss = %q, want %q", gotIss, ts.URL)
		}

		// Ensure plaintext code is NOT present in store map keys.
		srv.store.mu.Lock()
		_, hasPlain := srv.store.authCodes[code]
		_, hasHash := srv.store.authCodes[hashSecret(code)]
		srv.store.mu.Unlock()
		if hasPlain {
			t.Fatalf("store must NOT store plaintext auth code")
		}
		if !hasHash {
			t.Fatalf("store must index auth code by SHA-256 hex digest")
		}
	})

	t.Run("disabled user rejected on auto-approve header", func(t *testing.T) {
		q := baseParams()
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/oauth/authorize?"+q.Encode(), nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("X-Mock-Auto-Approve-User", "disabled_eve")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusFound || resp.StatusCode < 400 {
			t.Fatalf("disabled user should be rejected (>=400, not 302), got %d", resp.StatusCode)
		}
	})

	t.Run("interactive HTML form GET and POST login", func(t *testing.T) {
		tsForm, _ := startTestServer(t, func(cfg *Config) {
			cfg.AutoApproveUser = ""
		})
		q := baseParams()
		q.Set("resource", tsForm.URL)
		getResp, err := client.Get(tsForm.URL + "/oauth/authorize?" + q.Encode())
		if err != nil {
			t.Fatalf("GET form: %v", err)
		}
		defer getResp.Body.Close()
		if getResp.StatusCode != http.StatusOK {
			t.Fatalf("GET form status = %d, want 200", getResp.StatusCode)
		}
		bodyBytes, _ := io.ReadAll(getResp.Body)
		if !strings.Contains(string(bodyBytes), "<form") {
			t.Fatalf("expected HTML form in response body")
		}

		// POST wrong password -> rejected
		form := baseParams()
		form.Set("resource", tsForm.URL)
		form.Set("username", "op_alice")
		form.Set("password", "wrong-pass")
		badResp, err := client.PostForm(tsForm.URL+"/oauth/authorize", form)
		if err != nil {
			t.Fatalf("POST bad password: %v", err)
		}
		badResp.Body.Close()
		if badResp.StatusCode != http.StatusForbidden {
			t.Fatalf("POST wrong password status = %d, want 403", badResp.StatusCode)
		}

		// POST valid credentials -> 302 with code, state, iss
		form.Set("password", "alice123")
		okResp, err := client.PostForm(tsForm.URL+"/oauth/authorize", form)
		if err != nil {
			t.Fatalf("POST valid login: %v", err)
		}
		defer okResp.Body.Close()
		if okResp.StatusCode != http.StatusFound {
			t.Fatalf("POST valid login status = %d, want 302", okResp.StatusCode)
		}
		loc, _ := url.Parse(okResp.Header.Get("Location"))
		if loc.Query().Get("code") == "" || loc.Query().Get("iss") != tsForm.URL || loc.Query().Get("state") != "st-xyz-123" {
			t.Fatalf("unexpected callback URL: %s", loc.String())
		}
	})
}
