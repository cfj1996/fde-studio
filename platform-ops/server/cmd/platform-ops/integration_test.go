package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/api"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func httpCall(t *testing.T, client *http.Client, method, url string, headers map[string]string, body string) (int, http.Header, []byte) {
	t.Helper()
	var bodyReader io.Reader
	if body != "" {
		bodyReader = bytes.NewBufferString(body)
	}
	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		t.Fatalf("NewRequest %s %s: %v", method, url, err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll %s %s: %v", method, url, err)
	}
	return resp.StatusCode, resp.Header, data
}

func TestPlatformOpsEndToEnd(t *testing.T) {
	// 1. Setup full platform-ops stack with deterministic clock.
	fixedNow := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	masterKey, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatalf("GenerateMasterKey: %v", err)
	}
	cipher, err := crypto.NewEnvelopeCipher(masterKey)
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	st := store.NewInMemoryStore()
	tenantSvc := tenant.NewService(st)
	tenantSvc.SetClock(func() time.Time { return fixedNow })
	catalogSvc := catalog.NewService(st)
	gw := gateway.New(st, tenantSvc, cipher, &http.Client{Timeout: 5 * time.Second})
	gw.SetClock(func() time.Time { return fixedNow })

	srv, err := api.NewServer(api.Config{
		Store:   st,
		Cipher:  cipher,
		Tenants: tenantSvc,
		Catalog: catalogSvc,
		Gateway: gw,
		Now:     func() time.Time { return fixedNow },
		VendorTokens: map[string]api.VendorPrincipal{
			"super-tok":   {Actor: "root@vendor.io", Role: api.RoleVendorSuperAdmin},
			"ops-tok":     {Actor: "ops@vendor.io", Role: api.RoleVendorOps},
			"billing-tok": {Actor: "billing@vendor.io", Role: api.RoleVendorBilling},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	platformSrv := httptest.NewServer(srv.Handler())
	defer platformSrv.Close()

	// 2. Spin up mock upstream LLM endpoints (primary 429, backup 200, enterprise BYO-Key 200).
	const (
		primarySecret = "sk-openai-primary-secret-11119a2f"
		backupSecret  = "sk-qwen-backup-secret-22228b3e"
		byoSecret     = "sk-enterprise-byo-secret-33337c4d"
	)

	var primaryCalls, backupCalls, byoCalls atomic.Int32
	primaryUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+primarySecret {
			t.Errorf("primary expected decrypted key, got %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("X-Tenant-ID") != "" {
			t.Errorf("X-Tenant-ID must be stripped before upstream")
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate_limit_exceeded"}`))
	}))
	defer primaryUpstream.Close()

	backupUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+backupSecret {
			t.Errorf("backup expected decrypted key, got %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-backup-1",
			"object":"chat.completion",
			"model":"qwen-max",
			"choices":[{"index":0,"message":{"role":"assistant","content":"handled by backup"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1000,"completion_tokens":1000,"total_tokens":2000}
		}`))
	}))
	defer backupUpstream.Close()

	byoUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		byoCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+byoSecret {
			t.Errorf("BYO upstream expected tenant decrypted key, got %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-byo-1",
			"object":"chat.completion",
			"model":"gpt-4o-byo",
			"choices":[{"index":0,"message":{"role":"assistant","content":"handled by enterprise BYO"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":500,"completion_tokens":500,"total_tokens":1000}
		}`))
	}))
	defer byoUpstream.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	superHdr := map[string]string{"Authorization": "Bearer super-tok"}
	opsHdr := map[string]string{"Authorization": "Bearer ops-tok"}
	billingHdr := map[string]string{"Authorization": "Bearer billing-tok"}

	// Health check
	status, _, healthBody := httpCall(t, client, http.MethodGet, platformSrv.URL+"/healthz", nil, "")
	if status != http.StatusOK || !strings.Contains(string(healthBody), `"key_version":1`) {
		t.Fatalf("healthz failed: %d %s", status, healthBody)
	}

	// 3. Provision Tenant 1 (platform_managed, $1.00 daily budget) & Tenant 2 (byo_key).
	status, _, t1Body := httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/tenants", opsHdr, `{
		"id":"ten-acme",
		"name":"Acme Industrial",
		"plan":"pro",
		"seat_limit":100,
		"key_mode":"platform_managed",
		"daily_budget_usd":1.00,
		"monthly_budget_usd":50.00,
		"daily_token_limit":100000,
		"admin_email":"admin@acme.example"
	}`)
	if status != http.StatusCreated {
		t.Fatalf("provision ten-acme: %d %s", status, t1Body)
	}
	var t1Resp tenant.ProvisionResult
	_ = json.Unmarshal(t1Body, &t1Resp)
	if !strings.HasPrefix(t1Resp.GatewayKey, "tgw_") || t1Resp.AdminInvite == nil {
		t.Fatalf("expected gateway key + admin invite for ten-acme, got %+v", t1Resp)
	}

	status, _, t2Body := httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/tenants", opsHdr, `{
		"id":"ten-bank",
		"name":"MegaBank BYO",
		"plan":"enterprise",
		"seat_limit":500,
		"key_mode":"byo_key",
		"daily_budget_usd":100.00,
		"monthly_budget_usd":3000.00
	}`)
	if status != http.StatusCreated {
		t.Fatalf("provision ten-bank: %d %s", status, t2Body)
	}
	var t2Resp tenant.ProvisionResult
	_ = json.Unmarshal(t2Body, &t2Resp)

	// 4. Add encrypted LLM providers (platform pool + enterprise BYO-Key) and configure tier:strong failover policy.
	status, _, p1Body := httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/providers", opsHdr, `{
		"id":"prov-openai-strong",
		"name":"OpenAI Strong Primary",
		"vendor":"openai",
		"base_url":"`+primaryUpstream.URL+`/v1",
		"model":"gpt-4o",
		"tier":"strong",
		"priority":1,
		"api_key":"`+primarySecret+`",
		"input_cost_per_1k":0.50,
		"output_cost_per_1k":0.50
	}`)
	if status != http.StatusCreated || strings.Contains(string(p1Body), primarySecret) || !strings.Contains(string(p1Body), "sk-...9a2f") {
		t.Fatalf("create primary provider failed or leaked secret: %d %s", status, p1Body)
	}

	status, _, _ = httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/providers", opsHdr, `{
		"id":"prov-qwen-strong",
		"name":"Qwen Strong Backup",
		"vendor":"qwen",
		"base_url":"`+backupUpstream.URL+`/v1",
		"model":"qwen-max",
		"tier":"strong",
		"priority":2,
		"api_key":"`+backupSecret+`",
		"input_cost_per_1k":0.50,
		"output_cost_per_1k":0.50
	}`)
	if status != http.StatusCreated {
		t.Fatalf("create backup provider: %d", status)
	}

	status, _, _ = httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/providers", opsHdr, `{
		"id":"prov-bank-byo",
		"name":"MegaBank Dedicated OpenAI",
		"vendor":"openai",
		"base_url":"`+byoUpstream.URL+`/v1",
		"model":"gpt-4o-byo",
		"tier":"strong",
		"priority":1,
		"api_key":"`+byoSecret+`",
		"input_cost_per_1k":0.01,
		"output_cost_per_1k":0.02,
		"tenant_owner_id":"ten-bank"
	}`)
	if status != http.StatusCreated {
		t.Fatalf("create BYO provider: %d", status)
	}

	status, _, _ = httpCall(t, client, http.MethodPut, platformSrv.URL+"/platform/v1/routing-policies", opsHdr, `{
		"tier":"strong",
		"provider_order":["prov-openai-strong","prov-qwen-strong"],
		"timeout_ms":5000,
		"failover_on_429":true,
		"failover_on_5xx":true
	}`)
	if status != http.StatusOK {
		t.Fatalf("update routing policy: %d", status)
	}

	// 5. Vendor RBAC isolation: vendor_billing MUST be blocked (403) from rotating KMS keys and suspending tenants.
	if stCode, _, _ := httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/providers/rotate-key", billingHdr, `{}`); stCode != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing rotate-key, got %d", stCode)
	}
	if stCode, _, _ := httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/tenants/ten-acme/suspend", billingHdr, `{}`); stCode != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing suspend, got %d", stCode)
	}

	// 6. KMS master key rotation by vendor_super_admin -> rewraps all 3 providers to key_version 2.
	status, _, rotBody := httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/providers/rotate-key", superHdr, `{}`)
	if status != http.StatusOK || !strings.Contains(string(rotBody), `"new_key_version":2`) || !strings.Contains(string(rotBody), `"rewrapped_count":3`) {
		t.Fatalf("KMS rotation failed: %d %s", status, rotBody)
	}

	// GET /platform/v1/providers must NEVER leak any plaintext API key.
	status, _, listProvBody := httpCall(t, client, http.MethodGet, platformSrv.URL+"/platform/v1/providers", billingHdr, "")
	if status != http.StatusOK {
		t.Fatalf("GET providers: %d", status)
	}
	for _, secret := range []string{primarySecret, backupSecret, byoSecret} {
		if strings.Contains(string(listProvBody), secret) {
			t.Fatalf("GET /platform/v1/providers leaked plaintext key %q!", secret)
		}
	}

	// 7. Tenant 1 calls /v1/chat/completions with tier:strong -> primary 429 -> automatic failover to backup (after KMS rotation!).
	gwReqBody := `{"model":"tier:strong","messages":[{"role":"user","content":"SECRET_CUSTOMER_PAYROLL_DATA_DO_NOT_STORE"}]}`
	t1GwHdr := map[string]string{
		"X-Tenant-ID":   "ten-acme",
		"Authorization": "Bearer " + t1Resp.GatewayKey,
	}
	status, hdrs, gwBody := httpCall(t, client, http.MethodPost, platformSrv.URL+"/v1/chat/completions", t1GwHdr, gwReqBody)
	if status != http.StatusOK {
		t.Fatalf("gateway call 1 failed: %d %s", status, gwBody)
	}
	if hdrs.Get("X-Gateway-Provider") != "prov-qwen-strong" || hdrs.Get("X-Gateway-Failover") != "true" {
		t.Fatalf("expected failover to prov-qwen-strong, got provider=%q failover=%q", hdrs.Get("X-Gateway-Provider"), hdrs.Get("X-Gateway-Failover"))
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 1 {
		t.Fatalf("expected primary=1 backup=1, got %d/%d", primaryCalls.Load(), backupCalls.Load())
	}

	// Verify provider health recorded the 429 & failover count.
	status, _, healthProvBody := httpCall(t, client, http.MethodGet, platformSrv.URL+"/platform/v1/providers/health", billingHdr, "")
	if status != http.StatusOK || !strings.Contains(string(healthProvBody), `"rate_limit_429_count":1`) || !strings.Contains(string(healthProvBody), `"failover_count":1`) {
		t.Fatalf("unexpected provider health: %d %s", status, healthProvBody)
	}

	// 8. Real-time token metering & hard daily budget cutoff ($1.00 spent on $1.00 daily limit).
	status, _, usageBody := httpCall(t, client, http.MethodGet, platformSrv.URL+"/platform/v1/usage/summary", billingHdr, "")
	if status != http.StatusOK || !strings.Contains(string(usageBody), `"budget_status":"TRIPPED_HARD_CUTOFF"`) {
		t.Fatalf("expected TRIPPED_HARD_CUTOFF in usage summary: %d %s", status, usageBody)
	}
	if strings.Contains(string(usageBody), "SECRET_CUSTOMER_PAYROLL_DATA") {
		t.Fatal("usage summary leaked raw customer prompt!")
	}

	// Second request from ten-acme MUST be blocked with 402 BUDGET_EXCEEDED without calling upstream!
	status, _, cutoffBody := httpCall(t, client, http.MethodPost, platformSrv.URL+"/v1/chat/completions", t1GwHdr, gwReqBody)
	if status != http.StatusPaymentRequired || !strings.Contains(string(cutoffBody), "BUDGET_EXCEEDED") {
		t.Fatalf("expected 402 BUDGET_EXCEEDED, got %d %s", status, cutoffBody)
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 1 {
		t.Fatal("upstream must not be called after daily budget hard cutoff")
	}

	// 9. Enterprise BYO-Key override for ten-bank (after KMS rotation to v2).
	t2GwHdr := map[string]string{
		"X-Tenant-ID":   "ten-bank",
		"Authorization": "Bearer " + t2Resp.GatewayKey,
	}
	status, hdrs2, _ := httpCall(t, client, http.MethodPost, platformSrv.URL+"/v1/chat/completions", t2GwHdr, gwReqBody)
	if status != http.StatusOK || hdrs2.Get("X-Gateway-Provider") != "prov-bank-byo" {
		t.Fatalf("expected ten-bank BYO provider override, got %d provider=%q", status, hdrs2.Get("X-Gateway-Provider"))
	}
	if byoCalls.Load() != 1 {
		t.Fatalf("expected 1 BYO upstream call, got %d", byoCalls.Load())
	}

	// 10. Official Pack publishing & per-tenant entitlement gating.
	sha := strings.Repeat("e", 64)
	status, _, _ = httpCall(t, client, http.MethodPost, platformSrv.URL+"/platform/v1/packs", opsHdr, `{
		"pack_id":"pack-finance-audit",
		"version":"1.2.0",
		"name":"Finance Audit Pack",
		"sha256":"`+sha+`",
		"min_hub_version":"1.0.0",
		"release_notes":"Official finance workflows"
	}`)
	if status != http.StatusCreated {
		t.Fatalf("publish pack: %d", status)
	}
	status, _, _ = httpCall(t, client, http.MethodPut, platformSrv.URL+"/platform/v1/tenants/ten-acme/entitlements", opsHdr, `{
		"pack_id":"pack-finance-audit",
		"enabled":true
	}`)
	if status != http.StatusOK {
		t.Fatalf("grant entitlement: %d", status)
	}

	// ten-acme sees pack-finance-audit; ten-bank does NOT; ten-acme cannot query ten-bank's catalog!
	status, _, cat1 := httpCall(t, client, http.MethodGet, platformSrv.URL+"/catalog/v1/tenants/ten-acme/packs", map[string]string{"Authorization": "Bearer " + t1Resp.GatewayKey}, "")
	if status != http.StatusOK || !strings.Contains(string(cat1), "pack-finance-audit") {
		t.Fatalf("expected ten-acme entitled pack, got %d %s", status, cat1)
	}
	status, _, cat2 := httpCall(t, client, http.MethodGet, platformSrv.URL+"/catalog/v1/tenants/ten-bank/packs", map[string]string{"Authorization": "Bearer " + t2Resp.GatewayKey}, "")
	if status != http.StatusOK || strings.Contains(string(cat2), "pack-finance-audit") {
		t.Fatalf("expected empty packs for unentitled ten-bank, got %d %s", status, cat2)
	}
	status, _, _ = httpCall(t, client, http.MethodGet, platformSrv.URL+"/catalog/v1/tenants/ten-bank/packs", map[string]string{"Authorization": "Bearer " + t1Resp.GatewayKey}, "")
	if status != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-tenant catalog access, got %d", status)
	}

	// 11. Verify append-only Vendor Audit Log recorded key operations without leaking any secret.
	status, _, auditBody := httpCall(t, client, http.MethodGet, platformSrv.URL+"/platform/v1/audit", superHdr, "")
	if status != http.StatusOK {
		t.Fatalf("GET audit: %d", status)
	}
	for _, mustContain := range []string{"tenant.provision", "provider.create", "kms.rotate_key", "routing_policy.update", "pack.publish", "entitlement.set"} {
		if !strings.Contains(string(auditBody), mustContain) {
			t.Errorf("audit log missing expected action %q", mustContain)
		}
	}
	for _, mustNeverContain := range []string{primarySecret, backupSecret, byoSecret, t1Resp.GatewayKey, t2Resp.GatewayKey, "SECRET_CUSTOMER_PAYROLL_DATA"} {
		if strings.Contains(string(auditBody), mustNeverContain) {
			t.Fatalf("audit log leaked sensitive value %q!", mustNeverContain)
		}
	}
}
