package oauthconformance

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubFaults struct {
	overrideMetaIssuer        string
	overrideCallbackIss       string
	omitCallbackIss           bool
	allowMissingChallenge     bool
	allowPlainPKCE            bool
	redirectTamperedURI       bool
	allowCodeReplay           bool
	skipRefreshRotation       bool
	skipFamilyRevokeOnReplay  bool
	skipRevokeInvalidation    bool
	permKeysAllowUnauth       bool
	permKeysNullArray         bool
}

type stubCode struct {
	challenge string
	method    string
	redirect  string
	resource  string
	used      bool
	familyID  string
}

type stubToken struct {
	familyID string
	resource string
	rotated  bool
	revoked  bool
}

type stubOAuthServer struct {
	mu       sync.Mutex
	srv      *httptest.Server
	faults   stubFaults
	clientID string
	redirect string
	hits     atomic.Int64
	seq      int64
	codes    map[string]*stubCode
	access   map[string]*stubToken
	refresh  map[string]*stubToken
	revokedF map[string]bool
}

func newStubOAuthServer(t *testing.T, faults stubFaults) *stubOAuthServer {
	t.Helper()
	st := &stubOAuthServer{
		faults:   faults,
		clientID: "fde-test-client",
		redirect: "https://hub.example.test/oauth/callback",
		codes:    make(map[string]*stubCode),
		access:   make(map[string]*stubToken),
		refresh:  make(map[string]*stubToken),
		revokedF: make(map[string]bool),
	}
	st.srv = httptest.NewServer(http.HandlerFunc(st.serveHTTP))
	t.Cleanup(st.srv.Close)
	return st
}

func (s *stubOAuthServer) targetConfig() TargetConfig {
	return TargetConfig{
		Issuer:             s.srv.URL,
		Resource:           s.srv.URL,
		ClientID:           s.clientID,
		RedirectURI:        s.redirect,
		Scopes:             []string{"openid", "mall.product"},
		PermissionKeysPath: "/api/permission-keys",
		AllowPrivateNet:    true,
		HTTPTimeout:        5 * time.Second,
	}
}

func (s *stubOAuthServer) nextID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s_%d", prefix, s.seq)
}

func (s *stubOAuthServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	s.hits.Add(1)
	switch r.URL.Path {
	case "/.well-known/oauth-authorization-server":
		s.handleDiscovery(w)
	case "/.well-known/oauth-protected-resource":
		s.handlePRM(w)
	case "/oauth/authorize":
		s.handleAuthorize(w, r)
	case "/oauth/token":
		s.handleToken(w, r)
	case "/oauth/revoke":
		s.handleRevoke(w, r)
	case "/api/permission-keys":
		s.handlePermissionKeys(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *stubOAuthServer) handleDiscovery(w http.ResponseWriter) {
	iss := s.srv.URL
	if s.faults.overrideMetaIssuer != "" {
		iss = s.faults.overrideMetaIssuer
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                     iss,
		"authorization_endpoint":                     s.srv.URL + "/oauth/authorize",
		"token_endpoint":                             s.srv.URL + "/oauth/token",
		"revocation_endpoint":                        s.srv.URL + "/oauth/revoke",
		"response_types_supported":                   []string{"code"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":           []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *stubOAuthServer) handlePRM(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":              s.srv.URL,
		"authorization_servers": []string{s.srv.URL},
		"scopes_supported":      []string{"openid", "mall.product"},
	})
}

func (s *stubOAuthServer) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	state := q.Get("state")
	challenge := q.Get("code_challenge")
	method := q.Get("code_challenge_method")
	resource := q.Get("resource")

	if clientID != s.clientID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_client"})
		return
	}
	if redirectURI != s.redirect {
		if s.faults.redirectTamperedURI {
			u, _ := url.Parse(redirectURI)
			if u != nil {
				vq := u.Query()
				vq.Set("code", "leaked_code")
				vq.Set("state", state)
				u.RawQuery = vq.Encode()
				http.Redirect(w, r, u.String(), http.StatusFound)
				return
			}
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_redirect_uri"})
		return
	}
	if challenge == "" && !s.faults.allowMissingChallenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if method != "S256" {
		if !(method == "plain" && s.faults.allowPlainPKCE) && !(challenge == "" && s.faults.allowMissingChallenge) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
			return
		}
	}

	s.mu.Lock()
	code := s.nextID("code")
	s.codes[code] = &stubCode{
		challenge: challenge,
		method:    method,
		redirect:  redirectURI,
		resource:  resource,
	}
	s.mu.Unlock()

	cb, _ := url.Parse(redirectURI)
	cbq := cb.Query()
	cbq.Set("code", code)
	if state != "" {
		cbq.Set("state", state)
	}
	if !s.faults.omitCallbackIss {
		iss := s.srv.URL
		if s.faults.overrideCallbackIss != "" {
			iss = s.faults.overrideCallbackIss
		}
		cbq.Set("iss", iss)
	}
	cb.RawQuery = cbq.Encode()
	http.Redirect(w, r, cb.String(), http.StatusFound)
}

func (s *stubOAuthServer) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	switch r.FormValue("grant_type") {
	case "authorization_code":
		s.handleAuthCodeGrant(w, r)
	case "refresh_token":
		s.handleRefreshGrant(w, r)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
	}
}

func (s *stubOAuthServer) handleAuthCodeGrant(w http.ResponseWriter, r *http.Request) {
	code := r.FormValue("code")
	verifier := r.FormValue("code_verifier")
	redirectURI := r.FormValue("redirect_uri")
	resource := r.FormValue("resource")

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.codes[code]
	if !ok || rec.redirect != redirectURI {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	if rec.used {
		if !s.faults.allowCodeReplay {
			if rec.familyID != "" {
				s.revokedF[rec.familyID] = true
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	if rec.challenge != "" && computed != rec.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	if rec.resource != "" && resource != rec.resource {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_target"})
		return
	}

	fam := s.nextID("fam")
	rec.used = true
	rec.familyID = fam
	at := s.nextID("at")
	rt := s.nextID("rt")
	s.access[at] = &stubToken{familyID: fam, resource: resource}
	s.refresh[rt] = &stubToken{familyID: fam, resource: resource}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  at,
		"refresh_token": rt,
		"token_type":    "Bearer",
		"expires_in":    600,
	})
}

func (s *stubOAuthServer) handleRefreshGrant(w http.ResponseWriter, r *http.Request) {
	rt := r.FormValue("refresh_token")

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.refresh[rt]
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	if rec.rotated || rec.revoked || s.revokedF[rec.familyID] {
		if !s.faults.skipFamilyRevokeOnReplay {
			s.revokedF[rec.familyID] = true
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}

	newAT := s.nextID("at")
	newRT := rt
	if !s.faults.skipRefreshRotation {
		rec.rotated = true
		newRT = s.nextID("rt")
		s.refresh[newRT] = &stubToken{familyID: rec.familyID, resource: rec.resource}
	}
	s.access[newAT] = &stubToken{familyID: rec.familyID, resource: rec.resource}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  newAT,
		"refresh_token": newRT,
		"token_type":    "Bearer",
		"expires_in":    600,
	})
}

func (s *stubOAuthServer) handleRevoke(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	tok := r.FormValue("token")
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.faults.skipRevokeInvalidation {
		if rec, ok := s.access[tok]; ok {
			rec.revoked = true
		}
		if rec, ok := s.refresh[tok]; ok {
			rec.revoked = true
			s.revokedF[rec.familyID] = true
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (s *stubOAuthServer) handlePermissionKeys(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		if s.faults.permKeysAllowUnauth {
			writeJSON(w, http.StatusOK, map[string]any{
				"user_id":         "anon",
				"permission_keys": []string{},
			})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	tok := strings.TrimPrefix(auth, "Bearer ")
	s.mu.Lock()
	rec, ok := s.access[tok]
	valid := ok && !rec.revoked && !s.revokedF[rec.familyID]
	s.mu.Unlock()
	if !valid {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if s.faults.permKeysNullArray {
		writeJSON(w, http.StatusOK, map[string]any{
			"user_id":         "op_alice",
			"permission_keys": nil,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":         "op_alice",
		"permission_keys": []string{"product:view", "product:create"},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func findCheck(t *testing.T, rep *Report, id string) CheckResult {
	t.Helper()
	if rep == nil {
		t.Fatalf("report is nil")
	}
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("check %q not found in report: %+v", id, rep.Checks)
	return CheckResult{}
}

func TestConformanceDetectsIssuerMixUp(t *testing.T) {
	t.Run("discovery_issuer_mismatch", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{
			overrideMetaIssuer: "https://evil-as.example.com",
		})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		if rep.Passed {
			t.Fatalf("expected Report.Passed == false on issuer mix-up")
		}
		c1 := findCheck(t, rep, CheckDiscoveryRFC8414)
		if c1.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckDiscoveryRFC8414, c1.Status, c1.Detail)
		}
		c2 := findCheck(t, rep, CheckAuthorizePKCERedirect)
		if c2.Status != StatusSkipped {
			t.Fatalf("expected dependent check %s skipped, got %s", CheckAuthorizePKCERedirect, c2.Status)
		}
	})

	t.Run("authorize_callback_wrong_iss", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{
			overrideCallbackIss: "https://other-as.example.com",
		})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		if rep.Passed {
			t.Fatalf("expected Report.Passed == false when callback iss mismatches")
		}
		c1 := findCheck(t, rep, CheckDiscoveryRFC8414)
		if c1.Status != StatusPassed {
			t.Fatalf("expected %s passed, got %s (%s)", CheckDiscoveryRFC8414, c1.Status, c1.Detail)
		}
		c2 := findCheck(t, rep, CheckAuthorizePKCERedirect)
		if c2.Status != StatusFailed {
			t.Fatalf("expected %s failed on wrong callback iss, got %s (%s)", CheckAuthorizePKCERedirect, c2.Status, c2.Detail)
		}
	})
}

func TestConformanceDetectsBrokenPKCEAndRedirect(t *testing.T) {
	cases := []struct {
		name   string
		faults stubFaults
	}{
		{name: "allows_missing_code_challenge", faults: stubFaults{allowMissingChallenge: true}},
		{name: "allows_plain_pkce", faults: stubFaults{allowPlainPKCE: true}},
		{name: "redirects_tampered_redirect_uri", faults: stubFaults{redirectTamperedURI: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := newStubOAuthServer(t, tc.faults)
			rep, err := Run(context.Background(), stub.targetConfig())
			if err != nil {
				t.Fatalf("Run returned unexpected error: %v", err)
			}
			if rep.Passed {
				t.Fatalf("expected Report.Passed == false for %s", tc.name)
			}
			c := findCheck(t, rep, CheckAuthorizePKCERedirect)
			if c.Status != StatusFailed {
				t.Fatalf("expected %s failed for %s, got %s (%s)", CheckAuthorizePKCERedirect, tc.name, c.Status, c.Detail)
			}
		})
	}
}

func TestConformanceVerifiesRefreshRotationAndReplayRevocation(t *testing.T) {
	t.Run("replay_without_family_revocation_fails", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{skipFamilyRevokeOnReplay: true})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		if rep.Passed {
			t.Fatalf("expected Report.Passed == false when family revocation is missing")
		}
		c := findCheck(t, rep, CheckRefreshRotationReplay)
		if c.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckRefreshRotationReplay, c.Status, c.Detail)
		}
	})

	t.Run("missing_refresh_rotation_fails", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{skipRefreshRotation: true})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		if rep.Passed {
			t.Fatalf("expected Report.Passed == false when refresh token is not rotated")
		}
		c := findCheck(t, rep, CheckRefreshRotationReplay)
		if c.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckRefreshRotationReplay, c.Status, c.Detail)
		}
	})

	t.Run("compliant_stub_passes_all_six_checks", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		if !rep.Passed {
			t.Fatalf("expected compliant server to pass all checks, got report: %+v", rep)
		}
		if len(rep.Checks) != 6 {
			t.Fatalf("expected 6 checks, got %d", len(rep.Checks))
		}
		for _, c := range rep.Checks {
			if c.Status != StatusPassed {
				t.Fatalf("expected check %s passed, got %s (%s)", c.ID, c.Status, c.Detail)
			}
		}
	})
}

func TestConformanceBlocksPrivateNetByDefault(t *testing.T) {
	stub := newStubOAuthServer(t, stubFaults{})
	cfg := stub.targetConfig()
	cfg.AllowPrivateNet = false

	rep, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Run returned unexpected error: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected Report.Passed == false when AllowPrivateNet is false against 127.0.0.1")
	}
	c1 := findCheck(t, rep, CheckDiscoveryRFC8414)
	if c1.Status != StatusFailed {
		t.Fatalf("expected %s failed under SSRF sandbox, got %s (%s)", CheckDiscoveryRFC8414, c1.Status, c1.Detail)
	}
	if !strings.Contains(strings.ToLower(c1.Detail), "blocked") {
		t.Fatalf("expected detail to mention blocked IP, got %q", c1.Detail)
	}
	if hits := stub.hits.Load(); hits != 0 {
		t.Fatalf("expected 0 requests to reach 127.0.0.1 server under SSRF sandbox, got %d", hits)
	}

	blockedSamples := []string{
		"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "fe80::1", "100.64.0.1", "fc00::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254",
	}
	for _, raw := range blockedSamples {
		if !isBlockedIP(net.ParseIP(raw)) {
			t.Errorf("expected IP %s to be blocked by SSRF sandbox", raw)
		}
	}
	if isBlockedIP(net.ParseIP("8.8.8.8")) {
		t.Errorf("expected public IP 8.8.8.8 to be allowed")
	}
}

func TestConformanceDetectsTokenReplayRevokeAndPermContract(t *testing.T) {
	t.Run("code_replay_accepted_fails", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{allowCodeReplay: true})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		c := findCheck(t, rep, CheckTokenExchangeReplay)
		if c.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckTokenExchangeReplay, c.Status, c.Detail)
		}
	})

	t.Run("revoke_not_invalidating_access_token_fails", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{skipRevokeInvalidation: true})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		c := findCheck(t, rep, CheckRevokeRFC7009)
		if c.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckRevokeRFC7009, c.Status, c.Detail)
		}
	})

	t.Run("permission_keys_unauth_200_fails", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{permKeysAllowUnauth: true})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		c := findCheck(t, rep, CheckPermissionKeysContract)
		if c.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckPermissionKeysContract, c.Status, c.Detail)
		}
	})

	t.Run("permission_keys_null_array_fails", func(t *testing.T) {
		stub := newStubOAuthServer(t, stubFaults{permKeysNullArray: true})
		rep, err := Run(context.Background(), stub.targetConfig())
		if err != nil {
			t.Fatalf("Run returned unexpected error: %v", err)
		}
		c := findCheck(t, rep, CheckPermissionKeysContract)
		if c.Status != StatusFailed {
			t.Fatalf("expected %s failed, got %s (%s)", CheckPermissionKeysContract, c.Status, c.Detail)
		}
	})
}
