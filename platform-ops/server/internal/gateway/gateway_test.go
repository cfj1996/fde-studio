package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func setupTestGateway(t *testing.T) (*store.InMemoryStore, *tenant.Service, *crypto.EnvelopeCipher, *Gateway) {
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
	gw := New(st, tSvc, cipher, &http.Client{Timeout: 5 * time.Second})
	return st, tSvc, cipher, gw
}

func TestGatewayTierRoutingFailoverMeteringAndBudgetCutoff(t *testing.T) {
	ctx := context.Background()
	st, tSvc, cipher, gw := setupTestGateway(t)

	// Primary returns 429; backup returns 200 with usage.
	var primaryHits atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		if r.Header.Get("X-Tenant-ID") != "" {
			t.Errorf("X-Tenant-ID leaked to upstream!")
		}
		if r.Header.Get("Authorization") != "Bearer sk-primary-secret-1111" {
			t.Errorf("unexpected upstream auth: %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limit"}`))
	}))
	defer primarySrv.Close()

	var backupHits atomic.Int32
	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		if r.Header.Get("Authorization") != "Bearer sk-backup-secret-2222" {
			t.Errorf("unexpected backup auth: %q", r.Header.Get("Authorization"))
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["model"] != "qwen-max" {
			t.Errorf("expected rewritten model qwen-max, got %v", req["model"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-1",
			"object":"chat.completion",
			"model":"qwen-max",
			"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1000,"completion_tokens":1000,"total_tokens":2000}
		}`))
	}))
	defer backupSrv.Close()

	ct1, v1, _ := cipher.Encrypt("sk-primary-secret-1111")
	ct2, v2, _ := cipher.Encrypt("sk-backup-secret-2222")
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-primary", Name: "OpenAI Strong", Vendor: store.VendorOpenAI, BaseURL: primarySrv.URL + "/v1",
		Model: "gpt-4o", Tier: store.TierStrong, Priority: 1,
		EncryptedAPIKey: ct1, MaskedAPIKey: crypto.MaskSecret("sk-primary-secret-1111"), KeyVersion: v1,
		InputCostPer1K: 0.5, OutputCostPer1K: 0.5, Enabled: true,
	})
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-backup", Name: "Qwen Strong Backup", Vendor: store.VendorQwen, BaseURL: backupSrv.URL + "/v1",
		Model: "qwen-max", Tier: store.TierStrong, Priority: 2,
		EncryptedAPIKey: ct2, MaskedAPIKey: crypto.MaskSecret("sk-backup-secret-2222"), KeyVersion: v2,
		InputCostPer1K: 0.5, OutputCostPer1K: 0.5, Enabled: true, // 1k prompt + 1k completion = $1.00
	})
	_ = st.UpsertRoutingPolicy(ctx, store.RoutingPolicy{
		ID: "policy-strong", Tier: store.TierStrong,
		ProviderOrder: []string{"prov-primary", "prov-backup"},
		TimeoutMs:     5000, FailoverOn429: true, FailoverOn5xx: true,
	})

	// Provision tenant with $1.00 daily budget so 1 call hits the daily cutoff.
	provRes, err := tSvc.ProvisionTenant(ctx, tenant.ProvisionRequest{
		ID: "ten-1", Name: "Tenant One", Plan: store.PlanPro,
		DailyBudgetUSD: 1.00, MonthlyBudgetUSD: 100.0, DailyTokenLimit: 100_000,
	})
	if err != nil {
		t.Fatalf("ProvisionTenant: %v", err)
	}

	// Call 1: should hit primary (429) -> failover to backup (200) -> spend $1.00.
	body := `{"model":"tier:strong","messages":[{"role":"user","content":"confidential customer prompt"}]}`
	req1 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req1.Header.Set("X-Tenant-ID", "ten-1")
	req1.Header.Set("Authorization", "Bearer "+provRes.GatewayKey)
	rec1 := httptest.NewRecorder()
	gw.HandleChatCompletions(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 after failover, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if rec1.Header().Get("X-Gateway-Provider") != "prov-backup" || rec1.Header().Get("X-Gateway-Failover") != "true" {
		t.Fatalf("unexpected gateway headers: provider=%q failover=%q", rec1.Header().Get("X-Gateway-Provider"), rec1.Header().Get("X-Gateway-Failover"))
	}
	if primaryHits.Load() != 1 || backupHits.Load() != 1 {
		t.Fatalf("expected 1 primary hit and 1 backup hit, got %d / %d", primaryHits.Load(), backupHits.Load())
	}

	// Verify UsageRecord has tokens & USD cost and ZERO prompt text.
	usageRecs, _ := st.ListUsageRecords(ctx, "ten-1")
	if len(usageRecs) != 1 || usageRecs[0].TotalTokens != 2000 || usageRecs[0].CostUSD != 1.0 || !usageRecs[0].FailoverUsed {
		t.Fatalf("unexpected usage record: %+v", usageRecs)
	}
	usageJSON, _ := json.Marshal(usageRecs)
	if strings.Contains(string(usageJSON), "confidential") {
		t.Fatalf("usage record leaked raw customer prompt!")
	}

	// Call 2: daily budget $1.00 reached -> hard cutoff 402 BUDGET_EXCEEDED without touching upstream!
	req2 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req2.Header.Set("X-Tenant-ID", "ten-1")
	req2.Header.Set("Authorization", "Bearer "+provRes.GatewayKey)
	rec2 := httptest.NewRecorder()
	gw.HandleChatCompletions(rec2, req2)

	if rec2.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402 BUDGET_EXCEEDED, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if !strings.Contains(rec2.Body.String(), "BUDGET_EXCEEDED") {
		t.Fatalf("expected BUDGET_EXCEEDED in body, got %s", rec2.Body.String())
	}
	if primaryHits.Load() != 1 || backupHits.Load() != 1 {
		t.Fatalf("upstream should NOT be called after budget cutoff")
	}
}

func TestGatewayBYOKeyOverrideAndIsolationAndSSE(t *testing.T) {
	ctx := context.Background()
	st, tSvc, cipher, gw := setupTestGateway(t)

	var platformHits, byoHits atomic.Int32
	platformSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		platformHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"platform"}}],"usage":{"prompt_tokens":10,"completion_tokens":10,"total_tokens":20}}`))
	}))
	defer platformSrv.Close()

	byoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		byoHits.Add(1)
		if r.Header.Get("Authorization") != "Bearer sk-enterprise-byo-9999" {
			t.Errorf("expected BYO-Key auth header, got %q", r.Header.Get("Authorization"))
		}
		// Return SSE stream matching OpenAICompatProvider expectations.
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":50,\"total_tokens\":150}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer byoSrv.Close()

	ctPlat, vPlat, _ := cipher.Encrypt("sk-platform-pool-1234")
	ctBYO, vBYO, _ := cipher.Encrypt("sk-enterprise-byo-9999")
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-plat", Name: "Platform Strong", Vendor: store.VendorOpenAI, BaseURL: platformSrv.URL + "/v1",
		Model: "gpt-4o", Tier: store.TierStrong, Priority: 1,
		EncryptedAPIKey: ctPlat, MaskedAPIKey: crypto.MaskSecret("sk-platform-pool-1234"), KeyVersion: vPlat,
		InputCostPer1K: 0.01, OutputCostPer1K: 0.02, Enabled: true,
	})
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-byo-ent", Name: "Enterprise BYO", Vendor: store.VendorOpenAI, BaseURL: byoSrv.URL + "/v1",
		Model: "gpt-4o-enterprise", Tier: store.TierStrong, Priority: 1,
		EncryptedAPIKey: ctBYO, MaskedAPIKey: crypto.MaskSecret("sk-enterprise-byo-9999"), KeyVersion: vBYO,
		InputCostPer1K: 0.01, OutputCostPer1K: 0.02, Enabled: true, TenantOwnerID: "ten-byo",
	})

	tenBYO, _ := tSvc.ProvisionTenant(ctx, tenant.ProvisionRequest{
		ID: "ten-byo", Name: "BYO Enterprise", Plan: store.PlanEnterprise, KeyMode: store.KeyModeBYOKey,
		DailyBudgetUSD: 50, MonthlyBudgetUSD: 500,
	})
	tenStd, _ := tSvc.ProvisionTenant(ctx, tenant.ProvisionRequest{
		ID: "ten-std", Name: "Standard Tenant", Plan: store.PlanPro, KeyMode: store.KeyModePlatformManaged,
		DailyBudgetUSD: 50, MonthlyBudgetUSD: 500,
	})

	// BYO tenant calls tier:strong with stream=true -> routes to BYO provider and meters SSE usage.
	reqBYO := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"tier:strong","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	reqBYO.Header.Set("X-Tenant-ID", "ten-byo")
	reqBYO.Header.Set("Authorization", "Bearer "+tenBYO.GatewayKey)
	recBYO := httptest.NewRecorder()
	gw.HandleChatCompletions(recBYO, reqBYO)
	if recBYO.Code != http.StatusOK || recBYO.Header().Get("X-Gateway-Provider") != "prov-byo-ent" {
		t.Fatalf("expected BYO provider 200, got %d provider=%q", recBYO.Code, recBYO.Header().Get("X-Gateway-Provider"))
	}
	if !strings.Contains(recBYO.Body.String(), "data: [DONE]") {
		t.Fatalf("expected SSE stream body, got %q", recBYO.Body.String())
	}
	recsBYO, _ := st.ListUsageRecords(ctx, "ten-byo")
	if len(recsBYO) != 1 || recsBYO[0].TotalTokens != 150 {
		t.Fatalf("expected SSE usage 150 tokens, got %+v", recsBYO)
	}

	// Standard tenant calls tier:strong -> MUST NOT access ten-byo's BYO-Key provider; goes to platform pool.
	reqStd := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"tier:strong","messages":[{"role":"user","content":"hi"}]}`))
	reqStd.Header.Set("X-Tenant-ID", "ten-std")
	reqStd.Header.Set("Authorization", "Bearer "+tenStd.GatewayKey)
	recStd := httptest.NewRecorder()
	gw.HandleChatCompletions(recStd, reqStd)
	if recStd.Code != http.StatusOK || recStd.Header().Get("X-Gateway-Provider") != "prov-plat" {
		t.Fatalf("expected platform provider for standard tenant, got %d provider=%q", recStd.Code, recStd.Header().Get("X-Gateway-Provider"))
	}
	if byoHits.Load() != 1 || platformHits.Load() != 1 {
		t.Fatalf("unexpected hit counts: byo=%d platform=%d", byoHits.Load(), platformHits.Load())
	}
}

func TestGateway5xxFailoverSuspendedAndExplicitModel(t *testing.T) {
	ctx := context.Background()
	st, tSvc, cipher, gw := setupTestGateway(t)

	srv5xx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv5xx.Close()

	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":20,"completion_tokens":10,"total_tokens":30}}`))
	}))
	defer srvOK.Close()

	ct1, v1, _ := cipher.Encrypt("sk-fast-1-12345678abcd")
	ct2, v2, _ := cipher.Encrypt("sk-fast-2-12345678efgh")
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-fast-1", Name: "Gemini Fast", Vendor: store.VendorGemini, BaseURL: srv5xx.URL + "/v1",
		Model: "gemini-2.5-flash", Tier: store.TierFast, Priority: 1,
		EncryptedAPIKey: ct1, MaskedAPIKey: crypto.MaskSecret("sk-fast-1-12345678abcd"), KeyVersion: v1, Enabled: true,
	})
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-fast-2", Name: "DeepSeek Fast", Vendor: store.VendorDeepSeek, BaseURL: srvOK.URL + "/v1",
		Model: "deepseek-chat", Tier: store.TierFast, Priority: 2,
		EncryptedAPIKey: ct2, MaskedAPIKey: crypto.MaskSecret("sk-fast-2-12345678efgh"), KeyVersion: v2, Enabled: true,
	})
	_ = st.UpsertRoutingPolicy(ctx, store.RoutingPolicy{
		ID: "policy-fast", Tier: store.TierFast,
		ProviderOrder: []string{"prov-fast-1", "prov-fast-2"},
		TimeoutMs:     5000, FailoverOn429: true, FailoverOn5xx: true,
	})

	ten, _ := tSvc.ProvisionTenant(ctx, tenant.ProvisionRequest{
		ID: "ten-fast", Name: "Fast Tenant", Plan: store.PlanStarter, DailyBudgetUSD: 10, MonthlyBudgetUSD: 100,
	})

	// 503 on prov-fast-1 fails over to prov-fast-2.
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"tier:fast","messages":[{"role":"user","content":"ping"}]}`))
	req.Header.Set("X-Tenant-ID", "ten-fast")
	req.Header.Set("Authorization", "Bearer "+ten.GatewayKey)
	rec := httptest.NewRecorder()
	gw.HandleChatCompletions(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Gateway-Provider") != "prov-fast-2" {
		t.Fatalf("expected 5xx failover to prov-fast-2, got %d provider=%q", rec.Code, rec.Header().Get("X-Gateway-Provider"))
	}

	// Explicit model routing directly targets deepseek-chat without failover.
	reqExp := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"deepseek-chat","messages":[{"role":"user","content":"ping"}]}`))
	reqExp.Header.Set("X-Tenant-ID", "ten-fast")
	reqExp.Header.Set("Authorization", "Bearer "+ten.GatewayKey)
	recExp := httptest.NewRecorder()
	gw.HandleChatCompletions(recExp, reqExp)
	if recExp.Code != http.StatusOK || recExp.Header().Get("X-Gateway-Provider") != "prov-fast-2" || recExp.Header().Get("X-Gateway-Failover") != "false" {
		t.Fatalf("expected explicit model hit on prov-fast-2 without failover, got %d", recExp.Code)
	}

	// Suspend tenant -> 403 TENANT_SUSPENDED.
	_, _ = tSvc.SuspendTenant(ctx, "ten-fast")
	reqSusp := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"tier:fast","messages":[{"role":"user","content":"ping"}]}`))
	reqSusp.Header.Set("X-Tenant-ID", "ten-fast")
	reqSusp.Header.Set("Authorization", "Bearer "+ten.GatewayKey)
	recSusp := httptest.NewRecorder()
	gw.HandleChatCompletions(recSusp, reqSusp)
	if recSusp.Code != http.StatusForbidden || !strings.Contains(recSusp.Body.String(), "TENANT_SUSPENDED") {
		t.Fatalf("expected 403 TENANT_SUSPENDED, got %d %s", recSusp.Code, recSusp.Body.String())
	}
}

