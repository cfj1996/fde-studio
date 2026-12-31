package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func TestGatewayBillingPrecheck402DebitAndNoVendorLeak(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()
	key, _ := crypto.GenerateMasterKey()
	cipher, _ := crypto.NewEnvelopeCipher(key)
	tenSvc := tenant.NewService(st)
	billSvc := billing.NewService(billing.NewMemoryRepository())

	provSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":10000,"completion_tokens":5000,"total_tokens":15000}}`))
	}))
	defer provSrv.Close()

	provRes, err := tenSvc.ProvisionTenant(ctx, tenant.ProvisionRequest{
		ID: "ten-bill", Name: "BillCo", Plan: store.PlanPro, KeyMode: store.KeyModePlatformManaged,
		DailyBudgetUSD: 100, MonthlyBudgetUSD: 2000, DailyTokenLimit: 10_000_000,
	})
	if err != nil {
		t.Fatalf("ProvisionTenant: %v", err)
	}
	ten := provRes.Tenant
	rawKey := provRes.GatewayKey
	encKey, kv, _ := cipher.Encrypt("up-secret")
	_ = st.UpsertProvider(ctx, store.LLMProvider{
		ID: "prov-1", Name: "Mock", Vendor: store.VendorOpenAI, Model: "gpt-4o",
		Tier: store.TierStrong, BaseURL: provSrv.URL, EncryptedAPIKey: encKey, KeyVersion: kv,
		InputCostPer1K: 0.002, OutputCostPer1K: 0.006, Enabled: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	gw := New(st, tenSvc, cipher, provSrv.Client())
	gw.SetBilling(billSvc)

	send := func(reqID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"tier:strong","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("X-Tenant-ID", ten.ID)
		req.Header.Set("Authorization", "Bearer "+rawKey)
		req.Header.Set("X-FDE-User-ID", "u_alice")
		req.Header.Set("X-FDE-Actor-Name", "Alice")
		req.Header.Set("X-Pack-ID", "kp-mall")
		req.Header.Set("X-Request-ID", reqID)
		rec := httptest.NewRecorder()
		gw.HandleChatCompletions(rec, req)
		return rec
	}

	// 1. Zero balance -> 402 INSUFFICIENT_BALANCE before touching upstream
	r402 := send("req_zero_1")
	if r402.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402 for zero balance, got %d body=%s", r402.Code, r402.Body.String())
	}

	// 2. Grant ¥50 onboarding gift -> 200 OK, debits retail CNY, no vendor/model headers leaked
	if _, err := billSvc.EnsureOnboardingGift(ctx, ten.ID, "ops@fde"); err != nil {
		t.Fatalf("EnsureOnboardingGift: %v", err)
	}
	r200 := send("req_ok_1")
	if r200.Code != http.StatusOK {
		t.Fatalf("expected 200 after gift, got %d body=%s", r200.Code, r200.Body.String())
	}
	if r200.Header().Get("X-Gateway-Vendor") != "" || r200.Header().Get("X-Gateway-Model") != "" {
		t.Fatalf("vendor/model headers must not leak: vendor=%q model=%q", r200.Header().Get("X-Gateway-Vendor"), r200.Header().Get("X-Gateway-Model"))
	}
	analytics, err := billSvc.GetTenantUsageAnalytics(ctx, ten.ID, 7)
	if err != nil || analytics.TotalRequests != 1 || analytics.TotalRetailMicros <= 0 {
		t.Fatalf("expected metered billing usage event, got %+v err=%v", analytics, err)
	}
	if len(analytics.ByActor) != 1 || analytics.ByActor[0].Key != "u_alice" {
		t.Fatalf("expected actor attribution u_alice, got %+v", analytics.ByActor)
	}
}
