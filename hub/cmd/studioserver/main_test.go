package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/studioserver"
)

func newTestRootHandler(t *testing.T) http.Handler {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate test signing key: %v", err)
	}
	svc, err := studioserver.NewService(studioserver.Config{
		SigningKeyID: "studio-test-v1",
		SigningKey:   priv,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return newRootHandler(svc)
}

func TestHealthzEndpoint(t *testing.T) {
	h := newTestRootHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /healthz JSON: %v", err)
	}
	if body["status"] != "ok" || body["service"] != "fde-studioserver" {
		t.Fatalf("GET /healthz body = %v, want status=ok service=fde-studioserver", body)
	}
}

func TestCORSPreflightAllowedOrigins(t *testing.T) {
	h := newTestRootHandler(t)
	allowedOrigins := []string{
		"http://localhost:1420",
		"http://127.0.0.1:1420",
		"tauri://localhost",
		"http://tauri.localhost",
	}

	for _, origin := range allowedOrigins {
		t.Run(origin, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodOptions, "/studio/v2/validate", nil)
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusNoContent {
				t.Fatalf("OPTIONS status = %d, want 204", rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, origin)
			}
			if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, OPTIONS" {
				t.Fatalf("Access-Control-Allow-Methods = %q, want %q", got, "GET, POST, OPTIONS")
			}
			wantHeaders := "Content-Type, X-Studio-Local-Token, Authorization"
			if got := rec.Header().Get("Access-Control-Allow-Headers"); got != wantHeaders {
				t.Fatalf("Access-Control-Allow-Headers = %q, want %q", got, wantHeaders)
			}
		})
	}
}

func TestCORSRejectsNonLocalOrigins(t *testing.T) {
	h := newTestRootHandler(t)
	disallowedOrigins := []string{
		"https://evil.example.com",
		"http://localhost.evil.com:1420",
		"http://127.0.0.1.evil.com:1420",
		"http://192.168.1.10:1420",
		"https://localhost:1420",
		"http://localhost:notaport",
	}

	for _, origin := range disallowedOrigins {
		t.Run(origin, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodOptions, "/studio/v2/validate", nil)
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusNoContent {
				t.Fatalf("OPTIONS status = %d, want 204", rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("Access-Control-Allow-Origin = %q for disallowed origin %q, want empty", got, origin)
			}

			getReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			getReq.Header.Set("Origin", origin)
			getRec := httptest.NewRecorder()
			h.ServeHTTP(getRec, getReq)
			if got := getRec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("GET Access-Control-Allow-Origin = %q for disallowed origin %q, want empty", got, origin)
			}
		})
	}
}

func TestValidateKpMallFixture(t *testing.T) {
	h := newTestRootHandler(t)
	packDir, err := filepath.Abs(filepath.Join("..", "..", "pkg", "bizpack", "testdata", "kp-mall"))
	if err != nil {
		t.Fatalf("resolve kp-mall fixture path: %v", err)
	}
	payload, err := json.Marshal(map[string]string{"pack_dir": packDir})
	if err != nil {
		t.Fatalf("marshal validate payload: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/studio/v2/validate", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:1420")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("POST /studio/v2/validate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:1420" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want http://localhost:1420", got)
	}
	var resp studioserver.ValidateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode validate response: %v", err)
	}
	if !resp.Valid {
		t.Fatalf("kp-mall validate Valid = false, issues = %+v", resp.Issues)
	}
	if resp.PackID != "kp-mall" {
		t.Fatalf("kp-mall validate PackID = %q, want kp-mall", resp.PackID)
	}
}

func TestLoadSigningKeyHex(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	seedHex := hex.EncodeToString(priv.Seed())
	fullHex := hex.EncodeToString(priv)

	keyFromSeed, ephemeral, err := loadSigningKey(seedHex)
	if err != nil || ephemeral || !bytes.Equal(keyFromSeed, priv) {
		t.Fatalf("32-byte seed hex failed: ephemeral=%v err=%v", ephemeral, err)
	}

	keyFromFull, ephemeral, err := loadSigningKey(fullHex)
	if err != nil || ephemeral || !bytes.Equal(keyFromFull, priv) {
		t.Fatalf("64-byte full hex failed: ephemeral=%v err=%v", ephemeral, err)
	}

	ephemeralKey, ephemeral, err := loadSigningKey("")
	if err != nil || !ephemeral || len(ephemeralKey) != ed25519.PrivateKeySize {
		t.Fatalf("ephemeral key generation failed: len=%d ephemeral=%v err=%v", len(ephemeralKey), ephemeral, err)
	}

	if _, _, err := loadSigningKey("not-hex"); err == nil {
		t.Fatalf("expected error for invalid hex")
	}
	if _, _, err := loadSigningKey("deadbeef"); err == nil {
		t.Fatalf("expected error for wrong key length")
	}
}
