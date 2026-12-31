package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
)

func TestMockAuthMainConfigAndDiscovery(t *testing.T) {
	if got := resolveAddr("", ""); got != defaultAddr {
		t.Fatalf("resolveAddr default = %q, want %q", got, defaultAddr)
	}
	if got := resolveAddr("", "127.0.0.1:9099"); got != "127.0.0.1:9099" {
		t.Fatalf("resolveAddr env = %q", got)
	}
	if got := resolveAddr("127.0.0.1:9100", "127.0.0.1:9099"); got != "127.0.0.1:9100" {
		t.Fatalf("resolveAddr flag = %q", got)
	}
	if got := resolveIssuer("", "", "127.0.0.1:8099"); got != "http://127.0.0.1:8099" {
		t.Fatalf("resolveIssuer default = %q", got)
	}

	h, err := newHandler("http://127.0.0.1:8099", "")
	if err != nil {
		t.Fatalf("newHandler failed: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var meta mockauth.AuthorizationServerMetadata
	if err := json.NewDecoder(rec.Body).Decode(&meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if meta.Issuer != "http://127.0.0.1:8099" {
		t.Fatalf("issuer = %q, want http://127.0.0.1:8099", meta.Issuer)
	}
}
