package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/mcp"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

func TestValidateHubStartupConfig_ProdFailFast(t *testing.T) {
	err := ValidateHubStartupConfig(AppConfig{Env: "prod"}, false)
	if err == nil {
		t.Fatal("expected prod startup without DatabaseURL/RedisURL to fail fast")
	}

	if err := ValidateHubStartupConfig(AppConfig{Env: "prod"}, true); err != nil {
		t.Fatalf("expected explicit demoMode=true to pass, got %v", err)
	}

	if err := ValidateHubStartupConfig(AppConfig{
		Env:           "prod",
		DatabaseURL:   "postgres://fde:fde@localhost:5432/fde_hub",
		RedisURL:      "redis://localhost:6379/0",
		SigningSecret: "prod-signing-secret-32bytes!",
	}, false); err != nil {
		t.Fatalf("expected prod with PG+Redis+SigningSecret to pass, got %v", err)
	}
}

func TestCAPv1Runtime_LiveHTTPFlowTenantIsolationAndGuards(t *testing.T) {
	rt, err := NewCAPv1Runtime(CAPv1RuntimeConfig{
		Env:           "staging",
		BaseURL:       "http://127.0.0.1:8090",
		SigningSecret: "test-cap-v1-signing-secret-32bytes!",
	})
	if err != nil {
		t.Fatalf("NewCAPv1Runtime: %v", err)
	}

	scopeA := auth.TenantEnvScope{TenantID: "tenant_a", Env: "staging"}
	scopeB := auth.TenantEnvScope{TenantID: "tenant_b", Env: "staging"}

	rt.Registry.Register(scopeA, mcp.RegisteredCAPCapability{
		CapabilityID:  "wms.inventory.adjust",
		Description:   "Adjust staging inventory",
		SystemID:      "wms",
		ObjectID:      "obj.inventory",
		Domain:        "inventory",
		ApprovalPhase: "prepare",
		ExecutionMode: pack.ExecutionModeDeclarative,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		PackDigest:    "sha256:packA",
		SpecHash:      "sha256:specA",
	})
	rt.Registry.Register(scopeA, mcp.RegisteredCAPCapability{
		CapabilityID:  "wms.wasm.custom",
		Description:   "Future WASM extension",
		SystemID:      "wms",
		ObjectID:      "obj.inventory",
		Domain:        "inventory",
		ApprovalPhase: "prepare",
		ExecutionMode: pack.ExecutionModeWasmExtension,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		PackDigest:    "sha256:packA",
		SpecHash:      "sha256:specWasm",
	})
	rt.Registry.Register(scopeB, mcp.RegisteredCAPCapability{
		CapabilityID:  "erp.invoice.void",
		Description:   "Tenant B invoice void",
		SystemID:      "erp",
		ObjectID:      "obj.invoice",
		Domain:        "finance",
		ApprovalPhase: "prepare",
		ExecutionMode: pack.ExecutionModeDeclarative,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		PackDigest:    "sha256:packB",
		SpecHash:      "sha256:specB",
	})

	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fallback:" + r.URL.Path))
	})
	srv := httptest.NewServer(rt.WrapHandler(fallback))
	defer srv.Close()

	// 1. Discover tools for tenant_a: MUST NOT see tenant_b's capability.
	reqTools, _ := http.NewRequest(http.MethodGet, srv.URL+"/hub/api/v1/cap/tools", nil)
	reqTools.Header.Set("X-FDE-Tenant-ID", "tenant_a")
	reqTools.Header.Set("X-FDE-Env", "staging")
	reqTools.Header.Set("X-FDE-User-ID", "alice")
	respTools, err := http.DefaultClient.Do(reqTools)
	if err != nil {
		t.Fatalf("GET /cap/tools: %v", err)
	}
	defer respTools.Body.Close()
	if respTools.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /cap/tools, got %d", respTools.StatusCode)
	}
	var toolsPayload struct {
		Tools []mcp.CAPv1ToolDescriptor `json:"tools"`
	}
	if err := json.NewDecoder(respTools.Body).Decode(&toolsPayload); err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	rawTools, _ := json.Marshal(toolsPayload)
	if !strings.Contains(string(rawTools), "wms.inventory.adjust.stage") || !strings.Contains(string(rawTools), "hub.change.get") {
		t.Fatalf("expected tenant_a stage tool + hub.change.get, got %s", string(rawTools))
	}
	if strings.Contains(string(rawTools), "erp.invoice.void") {
		t.Fatalf("cross-tenant leak in /cap/tools: %s", string(rawTools))
	}

	// 2. Prepare wasm_extension returns deterministic HTTP 501.
	wasmBody := `{"capability_id":"wms.wasm.custom","business_object_key":"sku:1","proposed":{"delta":-1}}`
	reqWasm, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/cap/prepare", bytes.NewBufferString(wasmBody))
	reqWasm.Header.Set("Content-Type", "application/json")
	reqWasm.Header.Set("X-FDE-Tenant-ID", "tenant_a")
	reqWasm.Header.Set("X-FDE-Env", "staging")
	reqWasm.Header.Set("X-FDE-User-ID", "alice")
	respWasm, err := http.DefaultClient.Do(reqWasm)
	if err != nil {
		t.Fatalf("POST /cap/prepare wasm: %v", err)
	}
	_ = respWasm.Body.Close()
	if respWasm.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501 for wasm_extension, got %d", respWasm.StatusCode)
	}

	// 3. Prepare declarative capability for tenant_a -> returns change_id, review_digest, signed approval_token.
	prepBody := `{"capability_id":"wms.inventory.adjust","business_object_key":"sku:1001","before":{"qty":100},"proposed":{"qty":95},"snapshot_hash":"snap-1001"}`
	reqPrep, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/cap/prepare", bytes.NewBufferString(prepBody))
	reqPrep.Header.Set("Content-Type", "application/json")
	reqPrep.Header.Set("X-FDE-Tenant-ID", "tenant_a")
	reqPrep.Header.Set("X-FDE-Env", "staging")
	reqPrep.Header.Set("X-FDE-User-ID", "alice")
	respPrep, err := http.DefaultClient.Do(reqPrep)
	if err != nil {
		t.Fatalf("POST /cap/prepare: %v", err)
	}
	defer respPrep.Body.Close()
	if respPrep.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /cap/prepare, got %d", respPrep.StatusCode)
	}
	var prepResp CAPv1PrepareHTTPResponse
	if err := json.NewDecoder(respPrep.Body).Decode(&prepResp); err != nil {
		t.Fatalf("decode prepare response: %v", err)
	}
	if prepResp.Plan == nil || prepResp.Plan.ChangeID == "" || prepResp.ApprovalToken == "" {
		t.Fatalf("expected non-empty plan and signed approval_token, got %+v", prepResp)
	}

	// 4. hub.change.get: tenant_b MUST receive 404; tenant_a receives 200.
	reqGetB, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/cap/change/get", bytes.NewBufferString(`{"change_id":"`+prepResp.Plan.ChangeID+`"}`))
	reqGetB.Header.Set("Content-Type", "application/json")
	reqGetB.Header.Set("X-FDE-Tenant-ID", "tenant_b")
	reqGetB.Header.Set("X-FDE-Env", "staging")
	reqGetB.Header.Set("X-FDE-User-ID", "bob")
	respGetB, err := http.DefaultClient.Do(reqGetB)
	if err != nil {
		t.Fatalf("POST /cap/change/get tenant_b: %v", err)
	}
	_ = respGetB.Body.Close()
	if respGetB.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant hub.change.get, got %d", respGetB.StatusCode)
	}

	// 5. Confirm with tampered digest -> 409; valid digest -> 200; replay same token -> 401.
	confirmURL := srv.URL + "/hub/api/v1/approvals/" + prepResp.Plan.ChangeID + "/confirm"
	badConfirm, _ := http.NewRequest(http.MethodPost, confirmURL, bytes.NewBufferString(`{"decision":"allow_once","action_digest":"sha256:tampered"}`))
	badConfirm.Header.Set("Content-Type", "application/json")
	badConfirm.Header.Set("Authorization", "Bearer "+prepResp.ApprovalToken)
	respBad, _ := http.DefaultClient.Do(badConfirm)
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on tampered digest, got %d", respBad.StatusCode)
	}

	// Re-prepare a fresh signed token (first attempt consumed JTI if checked before digest, or check fresh confirm flow).
	reqPrep2, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/cap/prepare", bytes.NewBufferString(prepBody))
	reqPrep2.Header.Set("Content-Type", "application/json")
	reqPrep2.Header.Set("X-FDE-Tenant-ID", "tenant_a")
	reqPrep2.Header.Set("X-FDE-Env", "staging")
	reqPrep2.Header.Set("X-FDE-User-ID", "alice")
	respPrep2, _ := http.DefaultClient.Do(reqPrep2)
	var prepResp2 CAPv1PrepareHTTPResponse
	_ = json.NewDecoder(respPrep2.Body).Decode(&prepResp2)
	_ = respPrep2.Body.Close()

	confirmURL2 := srv.URL + "/hub/api/v1/approvals/" + prepResp2.Plan.ChangeID + "/confirm"
	okBody := `{"decision":"allow_once","action_digest":"` + prepResp2.Plan.Review.Digest + `"}`
	reqOK, _ := http.NewRequest(http.MethodPost, confirmURL2, bytes.NewBufferString(okBody))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("Authorization", "Bearer "+prepResp2.ApprovalToken)
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("POST confirm: %v", err)
	}
	_ = respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid confirm, got %d", respOK.StatusCode)
	}

	reqReplay, _ := http.NewRequest(http.MethodPost, confirmURL2, bytes.NewBufferString(okBody))
	reqReplay.Header.Set("Content-Type", "application/json")
	reqReplay.Header.Set("Authorization", "Bearer "+prepResp2.ApprovalToken)
	respReplay, _ := http.DefaultClient.Do(reqReplay)
	_ = respReplay.Body.Close()
	if respReplay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed approval_token jti, got %d", respReplay.StatusCode)
	}

	// 6. Reject approval_session token on /mcp with 403.
	reqMCP, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewBufferString(`{}`))
	reqMCP.Header.Set("X-FDE-Token-Use", "approval_session")
	respMCP, _ := http.DefaultClient.Do(reqMCP)
	_ = respMCP.Body.Close()
	if respMCP.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when approval_session hits /mcp, got %d", respMCP.StatusCode)
	}

	// 7. Non-CAP paths delegate to fallback untouched.
	respHealth, err := http.Get(srv.URL + "/healthz")
	if err != nil || respHealth.StatusCode != http.StatusOK {
		t.Fatalf("expected fallback /healthz 200, got resp=%v err=%v", respHealth, err)
	}
	_ = respHealth.Body.Close()
}
