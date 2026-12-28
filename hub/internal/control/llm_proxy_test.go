package control

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestLLMProxyAPI(t *testing.T, gatewayURL, gatewayKey string) *API {
	t.Helper()
	authenticator := NewStaticTokenAuthenticator(map[string]AdminPrincipal{
		"tok-dev":     {UserID: "u-dev", TenantID: "ten-alpha", Role: RolePackSubmitter, DisplayName: "Dev"},
		"tok-admin":   {UserID: "u-admin", TenantID: "ten-alpha", Role: RolePlatformAdmin, DisplayName: "Admin"},
		"tok-auditor": {UserID: "u-aud", TenantID: "ten-alpha", Role: RoleAuditor, DisplayName: "Auditor"},
		"tok-member":  {UserID: "u-mem", TenantID: "ten-alpha", Role: RoleMember, DisplayName: "Member"},
	})
	api, err := NewAPI(Config{
		HubEnv:        "dev",
		Authenticator: authenticator,
		LLMGatewayURL: gatewayURL,
		LLMGatewayKey: gatewayKey,
		Now:           func() time.Time { return time.Date(2026, 12, 28, 17, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("NewAPI: %v", err)
	}
	return api
}

func TestLLMProxy_AuthAndRoleBoundaries(t *testing.T) {
	api := newTestLLMProxyAPI(t, "http://127.0.0.1:9999", "tgw_secret_company_key")
	h := api.Handler()
	body := `{"scene":"studio_map_plan","thinking_level":"medium","messages":[{"role":"user","content":"hi"}]}`

	// 1. Unauthenticated -> 401
	req := httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth, got %d", rec.Code)
	}

	// 2. Invalid/revoked token -> 401
	req = httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok-revoked")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid token, got %d", rec.Code)
	}

	// 3. Member & Auditor -> 403
	for _, tok := range []string{"tok-member", "tok-auditor"} {
		req = httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d", tok, rec.Code)
		}
	}
}

func TestLLMProxy_ForwardsSceneAndThinkingLevelWithTenantKey(t *testing.T) {
	var capturedTenant string
	var capturedAuth string
	var capturedPayload map[string]any

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		capturedTenant = r.Header.Get("X-Tenant-ID")
		capturedAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &capturedPayload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"{\"domains\":[]}"}}]}`)
	}))
	defer upstream.Close()

	api := newTestLLMProxyAPI(t, upstream.URL, "tgw_company_key_123")
	h := api.Handler()

	reqBody := map[string]any{
		"scene":          "studio_edge_verify",
		"thinking_level": "low",
		"messages": []map[string]string{
			{"role": "user", "content": "verify edge A->B"},
		},
		"temperature": 0.1,
	}
	raw, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer tok-dev")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if capturedTenant != "ten-alpha" {
		t.Fatalf("expected X-Tenant-ID=ten-alpha, got %q", capturedTenant)
	}
	if capturedAuth != "Bearer tgw_company_key_123" {
		t.Fatalf("expected company gateway key header, got %q", capturedAuth)
	}
	if capturedPayload["model"] != "scene:studio_edge_verify" {
		t.Fatalf("expected model=scene:studio_edge_verify, got %v", capturedPayload["model"])
	}
	if capturedPayload["thinking_level"] != "low" {
		t.Fatalf("expected thinking_level=low, got %v", capturedPayload["thinking_level"])
	}
}

func TestLLMProxy_RejectsDisallowedSceneAndBadThinkingLevel(t *testing.T) {
	api := newTestLLMProxyAPI(t, "http://127.0.0.1:9999", "tgw_key")
	h := api.Handler()

	// Disallowed scene (attempt to bypass scene routing with raw vendor model)
	req := httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat",
		strings.NewReader(`{"scene":"gpt-5-raw","thinking_level":"low","messages":[{"role":"user","content":"x"}]}`))
	req.Header.Set("Authorization", "Bearer tok-dev")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid scene, got %d", rec.Code)
	}

	// Invalid thinking level
	req = httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat",
		strings.NewReader(`{"scene":"studio_map_plan","thinking_level":"ultra","messages":[{"role":"user","content":"x"}]}`))
	req.Header.Set("Authorization", "Bearer tok-dev")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid thinking_level, got %d", rec.Code)
	}
}

func TestLLMProxy_FailFastWhenNotConfiguredAndListScenes(t *testing.T) {
	api := newTestLLMProxyAPI(t, "", "")
	h := api.Handler()

	// Chat fails fast with 503
	req := httptest.NewRequest(http.MethodPost, "/control/v1/llm/chat",
		strings.NewReader(`{"scene":"studio_map_plan","thinking_level":"medium","messages":[{"role":"user","content":"x"}]}`))
	req.Header.Set("Authorization", "Bearer tok-dev")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when gateway unconfigured, got %d", rec.Code)
	}

	// GET /control/v1/llm/scenes returns metadata with configured=false and never exposes secrets
	req = httptest.NewRequest(http.MethodGet, "/control/v1/llm/scenes", nil)
	req.Header.Set("Authorization", "Bearer tok-dev")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for scenes, got %d", rec.Code)
	}
	var out struct {
		Configured bool                   `json:"configured"`
		Scenes     []StudioLLMSceneOption `json:"scenes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode scenes: %v", err)
	}
	if out.Configured || len(out.Scenes) < 2 {
		t.Fatalf("unexpected scenes output: %+v", out)
	}
}
