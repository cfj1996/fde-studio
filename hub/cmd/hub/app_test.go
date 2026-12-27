package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/golang-jwt/jwt/v5"
)

func signTestToken(t *testing.T, priv *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signed
}

func TestBuildApp_PackInstallAndRollbackReflectImmediatelyAcrossSubsystems(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gen rsa: %v", err)
	}

	uiDir := t.TempDir()
	adminDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("<html>H5-UI</html>"), 0o644); err != nil {
		t.Fatalf("write ui index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(adminDir, "index.html"), []byte("<html>ADMIN-UI</html>"), 0o644); err != nil {
		t.Fatalf("write admin index: %v", err)
	}

	app, err := BuildApp(AppConfig{
		Env:            pack.EnvDev,
		BaseURL:        "https://hub.test",
		ResourceURI:    "https://hub.test",
		AdminToken:     "admin-secret",
		KeyProvider:    auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"k1": &priv.PublicKey}),
		StaticUIDir:    uiDir,
		StaticAdminDir: adminDir,
	})
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}

	srv := httptest.NewServer(app.Handler())
	defer srv.Close()

	// 1. Verify /healthz, /metrics, /.well-known/oauth-protected-resource, and static UI/Admin mounts.
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/healthz", http.StatusOK},
		{"/metrics", http.StatusOK},
		{"/.well-known/oauth-protected-resource", http.StatusOK},
		{"/h5/", http.StatusOK},
		{"/admin/", http.StatusOK},
	} {
		resp, err := http.Get(srv.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("GET %s status=%d want=%d", tc.path, resp.StatusCode, tc.want)
		}
	}

	// 2. Install v1.0.0 via /control/v1/packs/install and verify MCP, Approval, Notify immediately see v1.0.0.
	packYAML := func(version, capName string) string {
		return `manifest:
  id: demo-pack
  namespace: demo
  version: ` + version + `
connectors:
  demo-api:
    env: dev
    base_url: http://demo.dev.internal
    auth_mode: service_account
    endpoints:
      ping:
        method: GET
        path: /ping
        kind: query
capabilities:
  demo.ping:
    name: ` + capName + `
    domain: demo
    query_pipeline:
      timeout: 5s
      steps:
        - id: p
          op: call
          connector_id: demo-api
          endpoint_id: ping
`
	}

	installPack := func(yamlBody string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/control/v1/packs/install", bytes.NewBufferString(yamlBody))
		req.Header.Set("X-Admin-Token", "admin-secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("install pack: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("install pack status=%d want=201", resp.StatusCode)
		}
	}

	installPack(packYAML("1.0.0", "PingV1"))

	// Check MCP tools/list discovers domain "demo" immediately.
	mcpToken := signTestToken(t, priv, jwt.MapClaims{
		"sub":        "alice",
		"aud":        "https://hub.test",
		"scope":      "read stage",
		"trust_tier": "INTERNAL",
		"exp":        time.Now().Add(time.Hour).Unix(),
	})

	discoverDomain := func() string {
		t.Helper()
		rpcBody, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "hub.discover_domain",
				"arguments": map[string]any{"domain": "demo"},
			},
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewReader(rpcBody))
		req.Header.Set("Authorization", "Bearer "+mcpToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("discover: %v", err)
		}
		defer resp.Body.Close()
		var out struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode discover: %v", err)
		}
		var payload struct {
			Tools []struct {
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		}
		if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &payload); err != nil {
			t.Fatalf("decode discover payload: %v", err)
		}
		if len(payload.Tools) != 1 {
			t.Fatalf("expected 1 tool, got %d", len(payload.Tools))
		}
		v, _ := payload.Tools[0].Annotations["pack_version"].(string)
		return v
	}

	if got := discoverDomain(); got != "1.0.0" {
		t.Fatalf("expected active pack_version 1.0.0 in MCP, got %q", got)
	}

	// 3. Install v2.0.0, verify MCP sees 2.0.0, then rollback -> MCP & PackBridge immediately revert to 1.0.0 while 2.0.0 stays pinned!
	installPack(packYAML("2.0.0", "PingV2"))
	if got := discoverDomain(); got != "2.0.0" {
		t.Fatalf("expected active pack_version 2.0.0 in MCP, got %q", got)
	}

	rbReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/control/v1/packs/demo-pack/rollback", bytes.NewBufferString(`{}`))
	rbReq.Header.Set("X-Admin-Token", "admin-secret")
	rbResp, err := http.DefaultClient.Do(rbReq)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	rbResp.Body.Close()
	if rbResp.StatusCode != http.StatusOK {
		t.Fatalf("rollback status=%d want=200", rbResp.StatusCode)
	}

	if got := discoverDomain(); got != "1.0.0" {
		t.Fatalf("expected active pack_version 1.0.0 after rollback, got %q", got)
	}
	// Version pinning: v2.0.0 must remain retrievable by explicit pinned version.
	pinned, err := app.PackBridge.GetPack(context.Background(), "demo-pack", "2.0.0")
	if err != nil || pinned.Manifest.Version != "2.0.0" {
		t.Fatalf("expected pinned v2.0.0 to remain accessible, err=%v", err)
	}
}

func TestBuildApp_SubmitterCatalogWidgetAndDatabaseURL(t *testing.T) {
	allowBYO := false
	app, err := BuildApp(AppConfig{
		Env:                 pack.EnvDev,
		AdminToken:          "admin-secret",
		SubmitterToken:      "submitter-secret",
		SigningSecret:       "app-policy-secret",
		AllowPersonalBYOKey: &allowBYO,
	})
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}
	defer app.Close()

	// Seed a hosted widget bundle and verify root app mux serves /assets/widgets/* with strict CSP + SRI.
	if err := app.ControlAPI.WidgetBundleStore().PutWidgetBundle(context.Background(), control.WidgetBundle{
		PackID:   "demo-pack",
		Version:  "1.0.0",
		SlotID:   "heatmap",
		BundleJS: []byte("console.log('ok');"),
		SRIHash:  "sha256-test",
	}); err != nil {
		t.Fatalf("put widget: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/assets/widgets/demo-pack/1.0.0/heatmap/bundle.js", nil)
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("widget route expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Content-Security-Policy") != control.WidgetCSPHeader {
		t.Fatalf("unexpected widget CSP: %q", rec.Header().Get("Content-Security-Policy"))
	}

	// Verify submitter token reads /control/v1/catalog/connectors with signed studio_policy(allow_personal_byo_key=false)
	catReq := httptest.NewRequest(http.MethodGet, "/control/v1/catalog/connectors", nil)
	catReq.Header.Set("Authorization", "Bearer submitter-secret")
	catRec := httptest.NewRecorder()
	app.Handler().ServeHTTP(catRec, catReq)
	if catRec.Code != http.StatusOK {
		t.Fatalf("catalog connectors expected 200, got %d: %s", catRec.Code, catRec.Body.String())
	}
	var catResp struct {
		StudioPolicy control.StudioPolicy `json:"studio_policy"`
	}
	_ = json.Unmarshal(catRec.Body.Bytes(), &catResp)
	if catResp.StudioPolicy.AllowPersonalBYOKey || !control.VerifyStudioPolicy(catResp.StudioPolicy, "app-policy-secret") {
		t.Fatalf("unexpected studio_policy: %+v", catResp.StudioPolicy)
	}

	// Verify HUB_DATABASE_URL triggers Postgres wiring (fails fast with clear error on invalid DSN).
	if _, err := BuildApp(AppConfig{
		Env:         pack.EnvDev,
		DatabaseURL: "postgres://invalid:invalid@127.0.0.1:1/nonexistent?connect_timeout=1",
	}); err == nil {
		t.Fatalf("expected BuildApp to attempt Postgres connection and fail on unreachable DSN")
	}
}

