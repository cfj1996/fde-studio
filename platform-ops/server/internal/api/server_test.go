package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func newTestServer(t *testing.T) (*Server, *store.InMemoryStore, *crypto.EnvelopeCipher) {
	t.Helper()
	st := store.NewInMemoryStore()
	key, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}
	cipher, err := crypto.NewEnvelopeCipher(key)
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	tSvc := tenant.NewService(st)
	cSvc := catalog.NewService(st)
	gw := gateway.New(st, tSvc, cipher, nil)
	srv, err := NewServer(Config{
		Store:   st,
		Cipher:  cipher,
		Tenants: tSvc,
		Catalog: cSvc,
		Gateway: gw,
		VendorTokens: map[string]VendorPrincipal{
			"tok-super":   {Actor: "super@vendor.io", Role: RoleVendorSuperAdmin},
			"tok-ops":     {Actor: "ops@vendor.io", Role: RoleVendorOps},
			"tok-billing": {Actor: "billing@vendor.io", Role: RoleVendorBilling},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st, cipher
}

func doReq(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestVendorRBACAndSecretNonLeakage(t *testing.T) {
	srv, _, cipher := newTestServer(t)
	h := srv.Handler()

	// Unauthenticated / customer token rejected with 401.
	if rec := doReq(h, http.MethodGet, "/platform/v1/tenants", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/platform/v1/tenants", "customer-admin-token", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for customer token, got %d", rec.Code)
	}

	// vendor_ops provisions a tenant.
	rec := doReq(h, http.MethodPost, "/platform/v1/tenants", "tok-ops",
		`{"id":"ten-1","name":"Acme","plan":"enterprise","seat_limit":100,"daily_budget_usd":20,"monthly_budget_usd":500}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("provision tenant: %d %s", rec.Code, rec.Body.String())
	}
	var provOut struct {
		GatewayKey string `json:"gateway_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &provOut)
	if !strings.HasPrefix(provOut.GatewayKey, "tgw_") {
		t.Fatalf("expected one-time gateway_key, got %q", provOut.GatewayKey)
	}

	// GET /platform/v1/tenants must NEVER return raw gateway_key.
	listTen := doReq(h, http.MethodGet, "/platform/v1/tenants", "tok-billing", "")
	if listTen.Code != http.StatusOK {
		t.Fatalf("list tenants: %d", listTen.Code)
	}
	if strings.Contains(listTen.Body.String(), provOut.GatewayKey) {
		t.Fatal("GET /platform/v1/tenants leaked plaintext gateway key!")
	}

	// vendor_billing BLOCKED from suspending tenants, adding providers, and rotating KMS keys.
	if r := doReq(h, http.MethodPost, "/platform/v1/tenants/ten-1/suspend", "tok-billing", `{}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing suspend, got %d", r.Code)
	}
	if r := doReq(h, http.MethodPost, "/platform/v1/providers/rotate-key", "tok-billing", `{}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing rotate-key, got %d", r.Code)
	}
	if r := doReq(h, http.MethodPost, "/platform/v1/providers", "tok-billing", `{"name":"x"}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing create provider, got %d", r.Code)
	}
	// vendor_ops also blocked from KMS master key rotation (super_admin only).
	if r := doReq(h, http.MethodPost, "/platform/v1/providers/rotate-key", "tok-ops", `{}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_ops rotate-key, got %d", r.Code)
	}
	// vendor_billing CAN update tenant budgets, but NOT key_mode.
	if r := doReq(h, http.MethodPatch, "/platform/v1/tenants/ten-1", "tok-billing", `{"daily_budget_usd":45}`); r.Code != http.StatusOK {
		t.Fatalf("expected 200 for vendor_billing budget patch, got %d: %s", r.Code, r.Body.String())
	}
	if r := doReq(h, http.MethodPatch, "/platform/v1/tenants/ten-1", "tok-billing", `{"key_mode":"byo_key"}`); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing key_mode patch, got %d", r.Code)
	}

	// Add LLM provider with plaintext key -> verify GET /platform/v1/providers and /platform/v1/audit NEVER expose plaintext!
	rawSecret := "sk-live-secret-abcdef1234569a2f"
	provRec := doReq(h, http.MethodPost, "/platform/v1/providers", "tok-ops", `{
		"id":"prov-openai",
		"name":"OpenAI Strong",
		"vendor":"openai",
		"base_url":"https://api.openai.com/v1",
		"model":"gpt-4o",
		"tier":"strong",
		"priority":1,
		"api_key":"`+rawSecret+`",
		"input_cost_per_1k":0.005,
		"output_cost_per_1k":0.015
	}`)
	if provRec.Code != http.StatusCreated {
		t.Fatalf("create provider: %d %s", provRec.Code, provRec.Body.String())
	}
	if strings.Contains(provRec.Body.String(), rawSecret) {
		t.Fatal("POST /platform/v1/providers leaked plaintext api_key in response!")
	}
	if !strings.Contains(provRec.Body.String(), "sk-...9a2f") {
		t.Fatalf("expected masked api key sk-...9a2f, got %s", provRec.Body.String())
	}

	getProv := doReq(h, http.MethodGet, "/platform/v1/providers", "tok-billing", "")
	if getProv.Code != http.StatusOK || strings.Contains(getProv.Body.String(), rawSecret) || strings.Contains(getProv.Body.String(), "env:v1:") {
		t.Fatalf("GET /platform/v1/providers leaked secret or ciphertext: %s", getProv.Body.String())
	}

	// Super admin rotates KMS key -> key_version bumps to 2 and rewraps 1 provider.
	rot := doReq(h, http.MethodPost, "/platform/v1/providers/rotate-key", "tok-super", `{}`)
	if rot.Code != http.StatusOK {
		t.Fatalf("rotate-key: %d %s", rot.Code, rot.Body.String())
	}
	if cipher.CurrentVersion() != 2 || !strings.Contains(rot.Body.String(), `"rewrapped_count":1`) {
		t.Fatalf("unexpected rotate response: ver=%d body=%s", cipher.CurrentVersion(), rot.Body.String())
	}

	// Audit log contains recorded actions and NEVER leaks rawSecret.
	audit := doReq(h, http.MethodGet, "/platform/v1/audit", "tok-billing", "")
	if audit.Code != http.StatusOK || strings.Contains(audit.Body.String(), rawSecret) || !strings.Contains(audit.Body.String(), "kms.rotate_key") {
		t.Fatalf("unexpected audit response: %d %s", audit.Code, audit.Body.String())
	}
}

func TestProviderUpdatePreservesKeyAndTenantLifecycle(t *testing.T) {
	srv, st, cipher := newTestServer(t)
	h := srv.Handler()

	rec := doReq(h, http.MethodPost, "/platform/v1/tenants", "tok-ops",
		`{"id":"ten-life","name":"Lifecycle Inc","plan":"pro","seat_limit":50}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("provision: %d %s", rec.Code, rec.Body.String())
	}

	// Admin invite endpoint
	inv := doReq(h, http.MethodPost, "/platform/v1/tenants/ten-life/admin-invite", "tok-ops",
		`{"email":"cto@lifecycle.example","role":"enterprise_admin","ttl_hours":24}`)
	if inv.Code != http.StatusCreated || !strings.Contains(inv.Body.String(), `"invite_token":"invtok_`) {
		t.Fatalf("admin-invite failed: %d %s", inv.Code, inv.Body.String())
	}

	// Suspend and resume
	if s := doReq(h, http.MethodPost, "/platform/v1/tenants/ten-life/suspend", "tok-ops", `{"reason":"overdue"}`); s.Code != http.StatusOK || !strings.Contains(s.Body.String(), `"status":"suspended"`) {
		t.Fatalf("suspend failed: %d %s", s.Code, s.Body.String())
	}
	if r := doReq(h, http.MethodPost, "/platform/v1/tenants/ten-life/resume", "tok-ops", `{}`); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"status":"active"`) {
		t.Fatalf("resume failed: %d %s", r.Code, r.Body.String())
	}

	// Create provider, then PUT without api_key -> encrypted key must stay intact & decryptable.
	const secret = "sk-keep-me-intact-88776655abcd"
	if p := doReq(h, http.MethodPost, "/platform/v1/providers", "tok-ops", `{
		"id":"prov-keep","name":"Keep Provider","vendor":"openai","base_url":"https://api.openai.com/v1",
		"model":"gpt-4o","tier":"strong","priority":1,"api_key":"`+secret+`","input_cost_per_1k":0.005,"output_cost_per_1k":0.015
	}`); p.Code != http.StatusCreated {
		t.Fatalf("create provider: %d %s", p.Code, p.Body.String())
	}
	if u := doReq(h, http.MethodPut, "/platform/v1/providers", "tok-ops", `{
		"id":"prov-keep","priority":5,"enabled":true
	}`); u.Code != http.StatusOK || !strings.Contains(u.Body.String(), `"masked_api_key":"sk-...abcd"`) {
		t.Fatalf("update provider without api_key failed: %d %s", u.Code, u.Body.String())
	}

	stored, err := st.GetProvider(t.Context(), "prov-keep")
	if err != nil {
		t.Fatalf("GetProvider: %v", err)
	}
	plain, err := cipher.Decrypt(stored.EncryptedAPIKey, stored.KeyVersion)
	if err != nil || plain != secret {
		t.Fatalf("expected preserved encrypted key to decrypt to %q, got %q err=%v", secret, plain, err)
	}
	if stored.InputCostPer1K != 0.005 || stored.Priority != 5 {
		t.Fatalf("expected preserved cost=0.005 & updated priority=5, got %+v", stored)
	}
}

