package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/mcp"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/golang-jwt/jwt/v5"
)

func signTestRS256(t *testing.T, priv *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "cap-test-k1"
	s, err := tok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign RS256 JWT: %v", err)
	}
	return s
}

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

	// Non-demo prod CAPv1Runtime MUST fail fast when SigningSecret, Verifier, or persistent ApprovalStore is missing.
	if _, err := NewCAPv1Runtime(CAPv1RuntimeConfig{Env: "prod", DemoMode: false}); err == nil {
		t.Fatal("expected NewCAPv1Runtime in non-demo prod without signing secret/store/verifier to fail fast")
	}
}

func TestCAPv1Runtime_LiveHTTPFlowTenantIsolationAndGuards(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	const resourceURI = "http://127.0.0.1:8090"
	verifier, err := auth.NewVerifier(auth.VerifierConfig{
		CanonicalResourceURI:   resourceURI,
		Issuer:                 "https://idp.example",
		Keys:                   auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"cap-test-k1": &priv.PublicKey}),
		EnforceTenantEnvClaims: true,
	})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}

	now := time.Now()
	mcpTokenA := signTestRS256(t, priv, jwt.MapClaims{
		"iss": "https://idp.example", "aud": resourceURI, "sub": "alice",
		"tid": "tenant_a", "env": "staging", "scope": "mcp read stage",
		"exp": now.Add(10 * time.Minute).Unix(),
	})
	mcpTokenB := signTestRS256(t, priv, jwt.MapClaims{
		"iss": "https://idp.example", "aud": resourceURI, "sub": "bob",
		"tid": "tenant_b", "env": "staging", "scope": "mcp read stage",
		"exp": now.Add(10 * time.Minute).Unix(),
	})
	approveJWT := signTestRS256(t, priv, jwt.MapClaims{
		"iss": "https://idp.example", "aud": resourceURI, "sub": "alice-approver",
		"tid": "tenant_a", "env": "staging", "token_use": "approval_session",
		"scope": "wms.inventory.adjust:approve",
		"exp":   now.Add(10 * time.Minute).Unix(),
	})

	rt, err := NewCAPv1Runtime(CAPv1RuntimeConfig{
		Env:           "staging",
		BaseURL:       resourceURI,
		SigningSecret: "test-cap-v1-signing-secret-32bytes!",
		DemoMode:      true,
		Verifier:      verifier,
		HumanAuth: HumanApprovalAuthenticatorFunc(func(r *http.Request) (*auth.Principal, error) {
			if r.Header.Get("X-Test-Human-Session") == "human-alice-ok" {
				return &auth.Principal{Sub: "alice", TenantID: "tenant_a", Env: "staging", Scopes: []string{"approve"}}, nil
			}
			return nil, auth.ErrMissingToken
		}),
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

	// 0. Unauthenticated X-FDE-* header spoofing MUST be rejected with 401!
	reqSpoof, _ := http.NewRequest(http.MethodGet, srv.URL+"/hub/api/v1/cap/tools", nil)
	reqSpoof.Header.Set("X-FDE-Tenant-ID", "tenant_a")
	reqSpoof.Header.Set("X-FDE-Env", "staging")
	reqSpoof.Header.Set("X-FDE-User-ID", "alice")
	respSpoof, err := http.DefaultClient.Do(reqSpoof)
	if err != nil {
		t.Fatalf("spoof GET /cap/tools: %v", err)
	}
	_ = respSpoof.Body.Close()
	if respSpoof.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when X-FDE-* headers are sent without Bearer JWT, got %d", respSpoof.StatusCode)
	}

	// 1. Discover tools for tenant_a with verified Bearer JWT: MUST NOT see tenant_b's capability.
	reqTools, _ := http.NewRequest(http.MethodGet, srv.URL+"/hub/api/v1/cap/tools", nil)
	reqTools.Header.Set("Authorization", "Bearer "+mcpTokenA)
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
	reqWasm.Header.Set("Authorization", "Bearer "+mcpTokenA)
	respWasm, err := http.DefaultClient.Do(reqWasm)
	if err != nil {
		t.Fatalf("POST /cap/prepare wasm: %v", err)
	}
	_ = respWasm.Body.Close()
	if respWasm.StatusCode != http.StatusNotImplemented {
		t.Fatalf("expected 501 for wasm_extension, got %d", respWasm.StatusCode)
	}

	// 3. Prepare declarative capability for tenant_a -> MUST NOT return approval_token!
	prepBody := `{"capability_id":"wms.inventory.adjust","business_object_key":"sku:1001","before":{"qty":100},"proposed":{"qty":95},"snapshot_hash":"snap-1001"}`
	reqPrep, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/cap/prepare", bytes.NewBufferString(prepBody))
	reqPrep.Header.Set("Content-Type", "application/json")
	reqPrep.Header.Set("Authorization", "Bearer "+mcpTokenA)
	respPrep, err := http.DefaultClient.Do(reqPrep)
	if err != nil {
		t.Fatalf("POST /cap/prepare: %v", err)
	}
	defer respPrep.Body.Close()
	if respPrep.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /cap/prepare, got %d", respPrep.StatusCode)
	}
	var rawPrepMap map[string]any
	if err := json.NewDecoder(respPrep.Body).Decode(&rawPrepMap); err != nil {
		t.Fatalf("decode prepare response: %v", err)
	}
	if _, leaked := rawPrepMap["approval_token"]; leaked {
		t.Fatalf("SECURITY VIOLATION: /cap/prepare MUST NEVER return approval_token to calling Agent: %+v", rawPrepMap)
	}
	rawPrepBytes, _ := json.Marshal(rawPrepMap)
	var prepResp CAPv1PrepareHTTPResponse
	_ = json.Unmarshal(rawPrepBytes, &prepResp)
	if prepResp.Plan == nil || prepResp.Plan.ChangeID == "" || prepResp.SessionURL == "" {
		t.Fatalf("expected non-empty plan and session_url, got %+v", prepResp)
	}

	// 4. hub.change.get: tenant_b MUST receive 404; tenant_a receives 200.
	reqGetB, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/cap/change/get", bytes.NewBufferString(`{"change_id":"`+prepResp.Plan.ChangeID+`"}`))
	reqGetB.Header.Set("Content-Type", "application/json")
	reqGetB.Header.Set("Authorization", "Bearer "+mcpTokenB)
	respGetB, err := http.DefaultClient.Do(reqGetB)
	if err != nil {
		t.Fatalf("POST /cap/change/get tenant_b: %v", err)
	}
	_ = respGetB.Body.Close()
	if respGetB.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-tenant hub.change.get, got %d", respGetB.StatusCode)
	}

	// 5. Calling Agent with MCP token CANNOT mint an approval_session token (401)!
	sessionURL := srv.URL + "/hub/api/v1/approvals/" + prepResp.Plan.ChangeID + "/session"
	reqAgentSession, _ := http.NewRequest(http.MethodPost, sessionURL, nil)
	reqAgentSession.Header.Set("Authorization", "Bearer "+mcpTokenA)
	respAgentSession, err := http.DefaultClient.Do(reqAgentSession)
	if err != nil {
		t.Fatalf("POST /approvals/session with agent token: %v", err)
	}
	_ = respAgentSession.Body.Close()
	if respAgentSession.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when MCP agent token tries to mint approval_session, got %d", respAgentSession.StatusCode)
	}

	// Authenticated human approver mints out-of-band approval_session token.
	mintHumanToken := func(changeID string) string {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/hub/api/v1/approvals/"+changeID+"/session", nil)
		req.Header.Set("X-Test-Human-Session", "human-alice-ok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /approvals/session human: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 minting human approval_session, got %d", resp.StatusCode)
		}
		var out struct {
			ApprovalToken string `json:"approval_token"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ApprovalToken == "" {
			t.Fatalf("expected non-empty approval_token, got %+v err=%v", out, err)
		}
		return out.ApprovalToken
	}

	// 6. Confirm with tampered digest -> 409; valid digest -> 200; replay same token -> 401.
	tok1 := mintHumanToken(prepResp.Plan.ChangeID)
	confirmURL := srv.URL + "/hub/api/v1/approvals/" + prepResp.Plan.ChangeID + "/confirm"
	badConfirm, _ := http.NewRequest(http.MethodPost, confirmURL, bytes.NewBufferString(`{"decision":"allow_once","action_digest":"sha256:tampered"}`))
	badConfirm.Header.Set("Content-Type", "application/json")
	badConfirm.Header.Set("Authorization", "Bearer "+tok1)
	respBad, _ := http.DefaultClient.Do(badConfirm)
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on tampered digest, got %d", respBad.StatusCode)
	}

	tok2 := mintHumanToken(prepResp.Plan.ChangeID)
	okBody := `{"decision":"allow_once","action_digest":"` + prepResp.Plan.Review.Digest + `"}`
	reqOK, _ := http.NewRequest(http.MethodPost, confirmURL, bytes.NewBufferString(okBody))
	reqOK.Header.Set("Content-Type", "application/json")
	reqOK.Header.Set("Authorization", "Bearer "+tok2)
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("POST confirm: %v", err)
	}
	_ = respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid confirm, got %d", respOK.StatusCode)
	}

	reqReplay, _ := http.NewRequest(http.MethodPost, confirmURL, bytes.NewBufferString(okBody))
	reqReplay.Header.Set("Content-Type", "application/json")
	reqReplay.Header.Set("Authorization", "Bearer "+tok2)
	respReplay, _ := http.DefaultClient.Do(reqReplay)
	_ = respReplay.Body.Close()
	if respReplay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed approval_token jti, got %d", respReplay.StatusCode)
	}

	// 7. Reject signed approval_session token AND signed RS256 :approve JWT on /mcp with 403!
	for _, tc := range []struct {
		name string
		tok  string
	}{
		{"signed_hmac_approval_session", tok2},
		{"signed_rs256_approve_jwt", approveJWT},
	} {
		reqMCP, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewBufferString(`{}`))
		reqMCP.Header.Set("Authorization", "Bearer "+tc.tok)
		respMCP, _ := http.DefaultClient.Do(reqMCP)
		_ = respMCP.Body.Close()
		if respMCP.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: expected 403 when approval credential hits /mcp, got %d", tc.name, respMCP.StatusCode)
		}
	}

	// 8. Non-CAP paths delegate to fallback untouched.
	respHealth, err := http.Get(srv.URL + "/healthz")
	if err != nil || respHealth.StatusCode != http.StatusOK {
		t.Fatalf("expected fallback /healthz 200, got resp=%v err=%v", respHealth, err)
	}
	_ = respHealth.Body.Close()
}
