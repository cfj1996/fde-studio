package mcp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
)

func TestTenantPackRegistry_HardIsolationAndProductionFailFast(t *testing.T) {
	reg := NewTenantPackRegistry()
	scopeA, _ := storage.NewTenantEnvScope("tenant-a", "prod")
	scopeB, _ := storage.NewTenantEnvScope("tenant-b", "prod")
	scopeAStaging, _ := storage.NewTenantEnvScope("tenant-a", "staging")

	reg.Register(scopeA, RegisteredCAPCapability{
		CapabilityID:  "wms.inventory.adjust",
		SystemID:      "wms-api",
		ObjectID:      "wms.inventory",
		Domain:        "inventory",
		ApprovalPhase: "prepare",
		ExecutionMode: pack.ExecutionModeDeclarative,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		PackDigest:    "sha256:aaa",
	})

	if _, err := reg.Get(scopeA, "wms.inventory.adjust"); err != nil {
		t.Fatalf("tenant A prod should see own capability: %v", err)
	}
	// Cross-tenant IDOR must return not found
	if _, err := reg.Get(scopeB, "wms.inventory.adjust"); !errors.Is(err, ErrTenantCapabilityNotFound) {
		t.Fatalf("tenant B must NOT see tenant A capability, got %v", err)
	}
	// Cross-env isolation must return not found
	if _, err := reg.Get(scopeAStaging, "wms.inventory.adjust"); !errors.Is(err, ErrTenantCapabilityNotFound) {
		t.Fatalf("tenant A staging must NOT see prod capability, got %v", err)
	}

	// Production Fail-Fast: missing PG/Redis/signing key MUST error, never silently fall back to memory.
	err := storage.ValidateProductionStorageConfig(storage.ProductionStorageConfig{Mode: "prod"})
	if !errors.Is(err, storage.ErrProductionConfigMissing) {
		t.Fatalf("expected ErrProductionConfigMissing in prod mode, got %v", err)
	}

	// Signed JWT with `:approve` scope on `/mcp` MUST return HTTP 403 (never trusting raw spoofable headers).
	handler := approval.RejectApproveScopeOnMCP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claimsBytes, _ := json.Marshal(map[string]any{"sub": "u1", "scope": "tool:read wms:inventory:approve"})
	payload := base64.RawURLEncoding.EncodeToString(claimsBytes)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+hdr+"."+payload+".sig")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for :approve JWT on /mcp, got %d", rr.Code)
	}
}
