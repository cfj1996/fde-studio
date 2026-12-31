package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type memorySessionBackend struct {
	mu   sync.RWMutex
	rows map[string]SessionUser
}

func newMemorySessionBackend() *memorySessionBackend {
	return &memorySessionBackend{rows: make(map[string]SessionUser)}
}

func (m *memorySessionBackend) SaveSession(_ context.Context, sid string, user SessionUser) error {
	m.mu.Lock()
	m.rows[hashSessionID(sid)] = user
	m.mu.Unlock()
	return nil
}

func (m *memorySessionBackend) GetSession(_ context.Context, sid string) (SessionUser, bool, error) {
	m.mu.RLock()
	u, ok := m.rows[hashSessionID(sid)]
	m.mu.RUnlock()
	return u, ok, nil
}

func (m *memorySessionBackend) DeleteSession(_ context.Context, sid string) error {
	m.mu.Lock()
	delete(m.rows, hashSessionID(sid))
	m.mu.Unlock()
	return nil
}

func TestHubAuthProxy_ServerSideHubTokenNeverSerialized(t *testing.T) {
	const hubSecretToken = "hub-jwt-top-secret-token-xyz"

	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/login" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
			TenantID string `json:"tenant_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if req.Email != "alice@acme.com" || req.Password != "CorrectPass!1" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{"code": "invalid_credentials", "message": "invalid email or password"},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": hubSecretToken,
			"user": map[string]any{
				"user_id":      "usr_alice_01",
				"tenant_id":    "ten_acme",
				"display_name": "Alice Chen",
				"role":         "operator",
				"email":        "alice@acme.com",
			},
		})
	}))
	defer hubSrv.Close()

	st := store.NewInMemoryStore()
	asst, err := brain.NewAssistant(brain.AssistantConfig{Store: st, MCP: stubMCP{}, LLM: brain.NewMockLLMProvider()})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}
	backend := newMemorySessionBackend()
	sessStore := NewSessionStoreWithBackend(time.Hour, nil, backend)
	srv, err := NewServer(ServerConfig{
		Store:     st,
		Assistant: asst,
		Sessions:  sessStore,
		HubAuth:   NewHubAuthClient(hubSrv.URL, hubSrv.Client()),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. Invalid password returns 401 from Hub.
	badBody, _ := json.Marshal(map[string]string{"email": "alice@acme.com", "password": "wrong"})
	badResp, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(badBody))
	if err != nil {
		t.Fatalf("bad login POST: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", badResp.StatusCode)
	}

	// 2. Valid Hub login establishes HttpOnly cookie, stores HubToken server-side, and NEVER leaks token to browser JSON.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	goodBody, _ := json.Marshal(map[string]string{"email": "alice@acme.com", "password": "CorrectPass!1"})
	resp, err := client.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(goodBody))
	if err != nil {
		t.Fatalf("good login POST: %v", err)
	}
	rawLogin, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %s", resp.StatusCode, string(rawLogin))
	}
	if strings.Contains(string(rawLogin), hubSecretToken) || strings.Contains(string(rawLogin), "hub_token") || strings.Contains(string(rawLogin), "access_token") {
		t.Fatalf("HubToken MUST NEVER appear in login JSON response: %s", string(rawLogin))
	}

	var sid string
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookieName {
			sid = c.Value
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("expected HttpOnly+SameSite=Lax cookie, got %+v", c)
			}
		}
	}
	if sid == "" {
		t.Fatalf("missing %s cookie", SessionCookieName)
	}

	// 3. GET /api/v1/me returns user profile and NEVER leaks HubToken.
	meResp, err := client.Get(ts.URL + "/api/v1/me")
	if err != nil {
		t.Fatalf("GET /api/v1/me: %v", err)
	}
	rawMe, _ := io.ReadAll(meResp.Body)
	meResp.Body.Close()
	if meResp.StatusCode != http.StatusOK || !strings.Contains(string(rawMe), "usr_alice_01") || !strings.Contains(string(rawMe), "ten_acme") {
		t.Fatalf("unexpected /api/v1/me: %d %s", meResp.StatusCode, string(rawMe))
	}
	if strings.Contains(string(rawMe), hubSecretToken) || strings.Contains(string(rawMe), "hub_token") {
		t.Fatalf("HubToken MUST NEVER appear in /api/v1/me response: %s", string(rawMe))
	}

	// 4. Verify SessionUser JSON marshaling explicitly omits HubToken (`json:"-"`).
	storedUser, ok := sessStore.Get(sid)
	if !ok || storedUser.HubToken != hubSecretToken || storedUser.TenantID != "ten_acme" {
		t.Fatalf("expected server-side HubToken in SessionStore, got ok=%v user=%+v", ok, storedUser)
	}
	marshaled, _ := json.Marshal(storedUser)
	if strings.Contains(string(marshaled), hubSecretToken) {
		t.Fatalf("SessionUser json.Marshal leaked HubToken: %s", string(marshaled))
	}

	// 5. Simulate server restart (fresh SessionStore pointing to same SessionBackend).
	restartedStore := NewSessionStoreWithBackend(time.Hour, nil, backend)
	reloaded, ok := restartedStore.Get(sid)
	if !ok || reloaded.UserID != "usr_alice_01" || reloaded.TenantID != "ten_acme" || reloaded.HubToken != hubSecretToken {
		t.Fatalf("expected session + HubToken to survive restart via SessionBackend, got ok=%v user=%+v", ok, reloaded)
	}
}
