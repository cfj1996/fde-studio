package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInMemoryStoreCRUDAndDeepCopySafety(t *testing.T) {
	ctx := context.Background()
	st := NewInMemoryStore()
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	tenant := Tenant{
		ID:               "ten-acme",
		Name:             "Acme Manufacturing",
		Status:           TenantStatusActive,
		Plan:             PlanEnterprise,
		SeatLimit:        200,
		KeyMode:          KeyModePlatformManaged,
		DailyBudgetUSD:   50.0,
		MonthlyBudgetUSD: 1000.0,
		DailyTokenLimit:  5_000_000,
		GatewayKeyHash:   "sha256-secret-hash",
		GatewayKeyMasked: "tgw_...9a2f",
		ExpiresAt:        now.Add(30 * 24 * time.Hour),
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := st.CreateTenant(ctx, tenant); err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	if err := st.CreateTenant(ctx, tenant); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}

	// Verify JSON serialization omits GatewayKeyHash and EncryptedAPIKey.
	tb, err := json.Marshal(tenant)
	if err != nil {
		t.Fatalf("marshal tenant: %v", err)
	}
	if strings.Contains(string(tb), "sha256-secret-hash") {
		t.Fatalf("tenant JSON leaked GatewayKeyHash: %s", string(tb))
	}

	prov := LLMProvider{
		ID:              "prov-openai-1",
		Name:            "OpenAI Primary",
		Vendor:          VendorOpenAI,
		BaseURL:         "https://api.openai.com/v1",
		Model:           "gpt-4o",
		Tier:            TierStrong,
		Priority:        1,
		EncryptedAPIKey: "env:v1:secretblob:ctblob",
		MaskedAPIKey:    "sk-...9a2f",
		KeyVersion:      1,
		InputCostPer1K:  0.005,
		OutputCostPer1K: 0.015,
		Enabled:         true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := st.UpsertProvider(ctx, prov); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	pb, _ := json.Marshal(prov)
	if strings.Contains(string(pb), "env:v1:secretblob") {
		t.Fatalf("provider JSON leaked EncryptedAPIKey: %s", string(pb))
	}

	// Routing policy deep copy check.
	if err := st.UpsertRoutingPolicy(ctx, RoutingPolicy{
		ID:            "policy-strong",
		Tier:          TierStrong,
		ProviderOrder: []string{"prov-openai-1", "prov-qwen-1"},
		TimeoutMs:     25000,
		FailoverOn429: true,
		FailoverOn5xx: true,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("UpsertRoutingPolicy: %v", err)
	}
	rp, err := st.GetRoutingPolicyByTier(ctx, TierStrong)
	if err != nil {
		t.Fatalf("GetRoutingPolicyByTier: %v", err)
	}
	rp.ProviderOrder[0] = "mutated"
	rp2, _ := st.GetRoutingPolicyByTier(ctx, TierStrong)
	if rp2.ProviderOrder[0] != "prov-openai-1" {
		t.Fatalf("routing policy slice was mutated through caller reference")
	}

	// Usage aggregation across day and month windows.
	dayStart := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.Add(24 * time.Hour)
	monthStart := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	monthEnd := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	_ = st.AppendUsageRecord(ctx, UsageRecord{
		ID: "u1", TenantID: "ten-acme", ProviderID: "prov-openai-1",
		PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500,
		CostUSD: 1.25, StatusCode: 200, FailoverUsed: false, CreatedAt: now,
	})
	_ = st.AppendUsageRecord(ctx, UsageRecord{
		ID: "u2", TenantID: "ten-acme", ProviderID: "prov-qwen-1",
		PromptTokens: 2000, CompletionTokens: 1000, TotalTokens: 3000,
		CostUSD: 2.50, StatusCode: 200, FailoverUsed: true, CreatedAt: now.Add(-48 * time.Hour),
	})

	dt, dc, mt, mc, reqs, failovers, err := st.AggregateTenantUsage(ctx, "ten-acme", dayStart, dayEnd, monthStart, monthEnd)
	if err != nil {
		t.Fatalf("AggregateTenantUsage: %v", err)
	}
	if dt != 1500 || dc != 1.25 || mt != 4500 || mc != 3.75 || reqs != 2 || failovers != 1 {
		t.Fatalf("unexpected usage aggregate: dt=%d dc=%v mt=%d mc=%v reqs=%d fo=%d", dt, dc, mt, mc, reqs, failovers)
	}

	// Provider health & audit logs.
	_ = st.RecordProviderHealth(ctx, ProviderHealthEvent{
		ProviderID: "prov-openai-1", Success: false, StatusCode: 429, LatencyMs: 120, FailoverOut: true, ErrorMessage: "rate limited", At: now,
	})
	_ = st.RecordProviderHealth(ctx, ProviderHealthEvent{
		ProviderID: "prov-openai-1", Success: true, StatusCode: 200, LatencyMs: 280, At: now.Add(time.Second),
	})
	healths, err := st.ListProviderHealth(ctx)
	if err != nil || len(healths) != 1 {
		t.Fatalf("ListProviderHealth: len=%d err=%v", len(healths), err)
	}
	if healths[0].RateLimit429Count != 1 || healths[0].FailoverCount != 1 || healths[0].SuccessCount != 1 || healths[0].AvgLatencyMs != 200 {
		t.Fatalf("unexpected health metrics: %+v", healths[0])
	}

	_ = st.AppendAuditLog(ctx, VendorAuditLog{
		ID: "aud-1", Actor: "ops@vendor", Role: "vendor_ops", Action: "tenant.create",
		ResourceType: "tenant", ResourceID: "ten-acme", Summary: "Provisioned Acme", CreatedAt: now,
	})
	logs, err := st.ListAuditLogs(ctx, 10)
	if err != nil || len(logs) != 1 || logs[0].ID != "aud-1" {
		t.Fatalf("ListAuditLogs: %+v err=%v", logs, err)
	}
}

func TestInMemoryStoreConcurrentAccess(t *testing.T) {
	ctx := context.Background()
	st := NewInMemoryStore()
	now := time.Now().UTC()
	_ = st.CreateTenant(ctx, Tenant{ID: "ten-1", Name: "T1", Status: TenantStatusActive, Plan: PlanPro, SeatLimit: 10, KeyMode: KeyModePlatformManaged, CreatedAt: now})
	_ = st.UpsertProvider(ctx, LLMProvider{ID: "p1", Name: "P1", Vendor: VendorOpenAI, Tier: TierStrong, Enabled: true})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = st.AppendUsageRecord(ctx, UsageRecord{TenantID: "ten-1", ProviderID: "p1", TotalTokens: 100, CostUSD: 0.01, StatusCode: 200, CreatedAt: now})
			_ = st.RecordProviderHealth(ctx, ProviderHealthEvent{ProviderID: "p1", Success: true, StatusCode: 200, LatencyMs: 50, At: now})
			_, _ = st.ListProviderHealth(ctx)
		}()
	}
	wg.Wait()
	recs, _ := st.ListUsageRecords(ctx, "ten-1")
	if len(recs) != 20 {
		t.Fatalf("expected 20 usage records, got %d", len(recs))
	}
}
