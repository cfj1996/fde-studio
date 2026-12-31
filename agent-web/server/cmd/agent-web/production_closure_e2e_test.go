package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
)

func TestBuildApp_HubLoginForwardsServerSideTokenToAgentPacks(t *testing.T) {
	const empHubJWT = "hub-emp-secret-jwt-999"
	var seenPacksAuth string

	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": empHubJWT,
				"user": map[string]any{
					"user_id":      "emp_zhao",
					"tenant_id":    "ten_prod",
					"display_name": "赵运营",
					"role":         "operator",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/bizruntime/packs":
			seenPacksAuth = r.Header.Get("Authorization")
			if seenPacksAuth != "Bearer "+empHubJWT {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "unauthorized", "message": "bad token"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"packs": []bizsession.AccessiblePackItem{
					{PackID: "kp-mall", Title: "商城运营", Version: "0.2.0", Slot: "prod", OAuthConnected: true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockHub.Close()

	app, err := BuildApp(Config{
		HubBaseURL: mockHub.URL,
		HubToken:   "fallback-service-token-must-not-override-user",
	}, nil)
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}
	defer app.Close()

	ts := httptest.NewServer(app.HTTPAPI)
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// 1. Employee logs in with email + password via Agent BFF -> Hub.
	loginBody, _ := json.Marshal(map[string]string{
		"email":    "zhao@prod.example",
		"password": "StrongPassword!1",
	})
	resp, err := client.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST /api/v1/auth/login: %v", err)
	}
	rawLogin, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %s", resp.StatusCode, string(rawLogin))
	}
	if strings.Contains(string(rawLogin), empHubJWT) {
		t.Fatalf("HubToken leaked into browser login JSON: %s", string(rawLogin))
	}

	// 2. Employee requests GET /api/v2/agent/packs with ONLY the HttpOnly cookie.
	packsResp, err := client.Get(ts.URL + "/api/v2/agent/packs")
	if err != nil {
		t.Fatalf("GET /api/v2/agent/packs: %v", err)
	}
	rawPacks, _ := io.ReadAll(packsResp.Body)
	packsResp.Body.Close()
	if packsResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 packs, got %d: %s", packsResp.StatusCode, string(rawPacks))
	}
	if seenPacksAuth != "Bearer "+empHubJWT {
		t.Fatalf("expected employee HubToken forwarded to Hub, got %q", seenPacksAuth)
	}
	var out struct {
		Packs []bizsession.AccessiblePackItem `json:"packs"`
	}
	if err := json.Unmarshal(rawPacks, &out); err != nil {
		t.Fatalf("decode packs: %v", err)
	}
	if len(out.Packs) != 1 || out.Packs[0].PackID != "kp-mall" {
		t.Fatalf("unexpected packs response: %+v", out.Packs)
	}
}
