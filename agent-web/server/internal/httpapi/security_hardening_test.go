package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

func TestTokenCipherAESGCMRoundTripAndTamperRejection(t *testing.T) {
	key := bytes.Repeat([]byte{0x7a}, 32)
	c, err := NewTokenCipherFromBase64(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatalf("NewTokenCipherFromBase64 failed: %v", err)
	}
	secret := "eyJhbGciOiJFZERTQSJ9.hub-jwt-secret"
	enc, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if !strings.HasPrefix(enc, "enc:v1:") || strings.Contains(enc, secret) {
		t.Fatalf("expected enc:v1 ciphertext without plaintext, got %q", enc)
	}
	dec, err := c.Decrypt(enc)
	if err != nil || dec != secret {
		t.Fatalf("Decrypt mismatch: dec=%q err=%v", dec, err)
	}
	// Plaintext stored in DB must fail closed when cipher is active
	if _, err := c.Decrypt("raw-plaintext-token"); err == nil {
		t.Fatalf("expected plaintext rejection when cipher is active")
	}
	// Wrong key length must be rejected
	if _, err := NewTokenCipher([]byte("short")); err == nil {
		t.Fatalf("expected short key error")
	}
}

func TestDisableDevLoginBlocksPasswordlessLoginInProduction(t *testing.T) {
	st := store.NewInMemoryStore()
	mcp, err := mcpclient.NewHTTPClient(mcpclient.HTTPClientConfig{
		HubBaseURL:     "http://127.0.0.1:8090",
		TokenExchanger: &mcpclient.StaticTokenExchanger{Token: "test-tok", Scopes: mcpclient.DefaultScopes()},
	})
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   mcp,
		LLM:   brain.NewMockLLMProviderFunc(func(_ context.Context, _ brain.ChatRequest, _ func(brain.StreamDelta)) (*brain.ChatResponse, error) {
			return &brain.ChatResponse{Content: "ok"}, nil
		}),
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}

	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: hubRefreshCookieName, Value: "rt_cookie_1", HttpOnly: true})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "hub_jwt_1",
				"expires_in":   900,
				"user": map[string]any{
					"user_id": "emp_prod", "tenant_id": "t_prod", "display_name": "Prod User", "role": "operator",
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer hubSrv.Close()

	sessStore := NewSessionStore(time.Hour, time.Now)
	srv, err := NewServer(ServerConfig{
		Store:           st,
		Assistant:       asst,
		Sessions:        sessStore,
		HubAuth:         NewHubAuthClient(hubSrv.URL, hubSrv.Client()),
		DisableDevLogin: true,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1. Passwordless dev login must be rejected with 401 ERR_DEV_LOGIN_DISABLED
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"user_id":"admin","tenant_id":"t_prod"}`))
	rec1 := httptest.NewRecorder()
	srv.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusUnauthorized || !strings.Contains(rec1.Body.String(), "ERR_DEV_LOGIN_DISABLED") {
		t.Fatalf("expected 401 ERR_DEV_LOGIN_DISABLED, got %d body=%s", rec1.Code, rec1.Body.String())
	}

	// 2. Real email+password login succeeds and captures refresh_token from Hub Set-Cookie
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"email":"emp@co.com","password":"secret"}`))
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on password login, got %d body=%s", rec2.Code, rec2.Body.String())
	}
	var sid string
	for _, ck := range rec2.Result().Cookies() {
		if ck.Name == SessionCookieName {
			sid = ck.Value
		}
	}
	u, ok := sessStore.Get(sid)
	if !ok || u.HubToken != "hub_jwt_1" || u.HubRefreshToken != "rt_cookie_1" {
		t.Fatalf("expected captured HubToken + HubRefreshToken, got ok=%v user=%+v", ok, u)
	}
}

func TestEnsureFreshHubTokenSerializesConcurrentRefreshRotation(t *testing.T) {
	var refreshCalls atomic.Int32
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/refresh" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			RefreshToken string `json:"refresh_token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.RefreshToken != "rt_initial" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		refreshCalls.Add(1)
		time.Sleep(25 * time.Millisecond)
		http.SetCookie(w, &http.Cookie{Name: hubRefreshCookieName, Value: "rt_rotated_2", HttpOnly: true})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "hub_jwt_rotated_2",
			"expires_in":   900,
		})
	}))
	defer hubSrv.Close()

	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	sessStore := NewSessionStore(12*time.Hour, func() time.Time { return now })
	sid, _ := sessStore.Create(SessionUser{
		UserID:            "emp_1",
		TenantID:          "t1",
		HubToken:          "hub_jwt_expiring",
		HubRefreshToken:   "rt_initial",
		HubTokenExpiresAt: now.Add(20 * time.Second), // within 60s leeway -> triggers refresh
	})

	hubAuth := NewHubAuthClient(hubSrv.URL, hubSrv.Client())
	var wg sync.WaitGroup
	results := make([]string, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			u, ok := sessStore.EnsureFreshHubToken(context.Background(), sid, hubAuth, false)
			if ok {
				results[idx] = u.HubToken
			}
		}(i)
	}
	wg.Wait()

	if calls := refreshCalls.Load(); calls != 1 {
		t.Fatalf("expected exactly 1 serialized Hub refresh call across 16 concurrent requests, got %d", calls)
	}
	for i, tok := range results {
		if tok != "hub_jwt_rotated_2" {
			t.Fatalf("goroutine %d got unexpected token %q", i, tok)
		}
	}
	finalUser, _ := sessStore.Get(sid)
	if finalUser.HubRefreshToken != "rt_rotated_2" {
		t.Fatalf("expected rotated refresh token rt_rotated_2, got %q", finalUser.HubRefreshToken)
	}
}
