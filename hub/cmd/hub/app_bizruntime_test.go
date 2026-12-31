package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
)

func TestBuildApp_ExposesBizRuntimeControlAndEmployeeRoutes(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	app, err := BuildApp(AppConfig{
		Env:                     "dev",
		BaseURL:                 "http://127.0.0.1:8090",
		AdminToken:              "admin-secret-token",
		BizPackTrustedKeys:      map[string]ed25519.PublicKey{"studio-k1": pub},
		BizPackMinSecurityEpoch: 1,
	})
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}
	defer app.Close()

	if app.BizRuntime == nil {
		t.Fatalf("expected App.BizRuntime to be wired")
	}

	// 1. Unauthenticated control request -> 401.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/control/v2/bizruntime/packs", nil)
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Authenticated admin via CompositeAuthenticator -> 200 {"items": []}.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/control/v2/bizruntime/packs", nil)
	req.Header.Set("Authorization", "Bearer admin-secret-token")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with admin token, got %d (%s)", rec.Code, rec.Body.String())
	}
	var packResp struct {
		Items []any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &packResp); err != nil {
		t.Fatalf("decode packs response: %v", err)
	}

	// 3. Unauthenticated employee request -> 401.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/oauth/kp-mall/status", nil)
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without employee JWT, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Real SessionManager employee JWT -> 200 disconnected status.
	ctx := context.Background()
	pair, err := app.SessionManager.CreateSession(ctx, auth.UserAccount{
		UserID:      "fde_alice",
		TenantID:    "default",
		Email:       "alice@example.com",
		DisplayName: "Alice",
		Role:        auth.RoleMember,
	}, auth.DeviceMeta{UserAgent: "test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/oauth/kp-mall/status", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with employee JWT, got %d (%s)", rec.Code, rec.Body.String())
	}
	var statusResp struct {
		PackID    string `json:"pack_id"`
		Connected bool   `json:"connected"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("decode oauth status: %v", err)
	}
	if statusResp.PackID != "kp-mall" || statusResp.Connected {
		t.Fatalf("unexpected oauth status: %+v", statusResp)
	}
}
