package billing

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/pricing"
)

func TestStrictMicroPricingAndFXGuard(t *testing.T) {
	pvUSD := pricing.PricingVersion{
		Currency:    "USD",
		BillingUnit: pricing.UnitToken,
		InputPer1M:  2.0,
		OutputPer1M: 8.0,
	}
	usage := pricing.NormalizedUsage{PromptTokens: 500_000, CompletionTokens: 250_000}

	// Missing FX rate for USD must fail closed (never fall back to 1.0)
	if _, err := pricing.CalculateStrictMicros(pvUSD, usage, 0); err == nil {
		t.Fatal("expected error for non-CNY with zero FX rate")
	}

	// 0.5M * $2 + 0.25M * $8 = $3.00 * 7.20 = ¥21.60 = 21,600,000 micros
	got, err := pricing.CalculateStrictMicros(pvUSD, usage, 7_200_000)
	if err != nil {
		t.Fatalf("CalculateStrictMicros: %v", err)
	}
	if got.CostCNYMicros != 21_600_000 || got.FxRateSnapshotMicros != 7_200_000 {
		t.Fatalf("unexpected breakdown: %+v", got)
	}

	// Markup rule (1.30x): 21.60 * 1.30 = 28.08 CNY = 28,080,000 micros
	retail := pricing.CalculateRetailMicros(pricing.RetailPriceRule{MarkupBps: 13_000}, got.CostCNYMicros, usage)
	if retail != 28_080_000 {
		t.Fatalf("expected 28080000 micros, got %d", retail)
	}
}

func TestBucketPriorityIdempotencyAndConcurrency(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	svc := NewService(NewMemoryRepository()).WithNow(func() time.Time { return now })

	// 1. Grant 7-day expiring gift ¥10 + permanent purchased ¥100 via corporate order
	if _, _, err := svc.GrantManualCredits(ctx, "ten_1", 10*MicrosPerCNY, 7, "ops@fde", "临期活动赠金"); err != nil {
		t.Fatalf("GrantManualCredits: %v", err)
	}
	ord, err := svc.CreateCorporateOrder(ctx, "ten_1", "pkg_starter_99", "VOUCHER-001", "对公回单", "星辰科技", "admin@ten1", "idem-1")
	if err != nil {
		t.Fatalf("CreateCorporateOrder: %v", err)
	}
	// Before approval, balance is still only ¥10 gift
	bal0, _ := svc.GetTenantBalanceSummary(ctx, "ten_1")
	if bal0.TotalAvailableMicros != 10*MicrosPerCNY {
		t.Fatalf("pending order must not credit balance, got %d", bal0.TotalAvailableMicros)
	}
	if _, err := svc.ApproveOrder(ctx, ord.OrderID, "finance@ops"); err != nil {
		t.Fatalf("ApproveOrder: %v", err)
	}
	// Idempotent second approval must not double-credit
	if _, err := svc.ApproveOrder(ctx, ord.OrderID, "finance@ops"); err != nil {
		t.Fatalf("ApproveOrder replay: %v", err)
	}

	// Total available = ¥10 (7d gift) + ¥99 (purchased) + ¥10 (90d bonus) = ¥119
	bal1, _ := svc.GetTenantBalanceSummary(ctx, "ten_1")
	if bal1.TotalAvailableMicros != 119*MicrosPerCNY || bal1.ExpiringSoonMicros != 10*MicrosPerCNY {
		t.Fatalf("unexpected balance after order approval: %+v", bal1)
	}

	// 2. Consume ¥15 -> must drain ¥10 expiring gift first, then ¥5 from 90d bonus gift
	res, err := svc.RecordAndDebitUsage(ctx, "platform_managed", DebitRequest{
		TenantID: "ten_1", RequestID: "req_consume_1", SceneCode: "studio_map_plan",
		FDEUserID: "u_alice", ActorName: "Alice", PackID: "kp-mall",
		PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500,
		CostCNYMicros: 10 * MicrosPerCNY, RetailCostMicros: 15 * MicrosPerCNY,
		FxRateSnapshotMicros: MicrosPerCNY,
	})
	if err != nil {
		t.Fatalf("RecordAndDebitUsage: %v", err)
	}
	if res.GrantPool != "gift" || res.BalanceAfterMicros != 104*MicrosPerCNY {
		t.Fatalf("expected gift pool & 104 CNY remaining, got %+v", res)
	}
	// Idempotent replay of same request_id must not double-debit
	replay, err := svc.RecordAndDebitUsage(ctx, "platform_managed", DebitRequest{
		TenantID: "ten_1", RequestID: "req_consume_1", SceneCode: "studio_map_plan",
		RetailCostMicros: 15 * MicrosPerCNY,
	})
	if err != nil || !replay.IdempotentReplay || replay.BalanceAfterMicros != 104*MicrosPerCNY {
		t.Fatalf("expected idempotent replay with unchanged balance, got %+v err=%v", replay, err)
	}

	// 3. Concurrent 20 debits of ¥1 each -> exact ¥20 total deduction
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _ = svc.RecordAndDebitUsage(ctx, "platform_managed", DebitRequest{
				TenantID: "ten_1", RequestID: "conc_" + string(rune('a'+idx)),
				SceneCode: "agent_reasoning", FDEUserID: "u_bob", ActorName: "Bob",
				RetailCostMicros: 1 * MicrosPerCNY,
			})
		}(i)
	}
	wg.Wait()
	bal2, _ := svc.GetTenantBalanceSummary(ctx, "ten_1")
	if bal2.TotalAvailableMicros != 84*MicrosPerCNY {
		t.Fatalf("expected exact 84 CNY after 20 concurrent debits, got %d", bal2.TotalAvailableMicros)
	}
}

func TestPrecheck402CreditLineByoKeyAndOnboardingGift(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	svc := NewService(NewMemoryRepository()).WithNow(func() time.Time { return now })

	// Zero balance commercial tenant -> ErrInsufficientBalance (402)
	if err := svc.CheckCanConsume(ctx, "ten_empty", "platform_managed", "u1"); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("expected ErrInsufficientBalance, got %v", err)
	}
	// byo_key tenant is exempt from platform balance checks
	if err := svc.CheckCanConsume(ctx, "ten_empty", "byo_key", "u1"); err != nil {
		t.Fatalf("expected byo_key bypass, got %v", err)
	}

	// Enable temporary credit line ¥200 valid for 7 days -> allowed
	exp := now.AddDate(0, 0, 7)
	if _, err := svc.UpdateTenantAccountControl(ctx, "ten_empty", BillingModeCommercial, 200*MicrosPerCNY, &exp, 0, 0); err != nil {
		t.Fatalf("UpdateTenantAccountControl: %v", err)
	}
	if err := svc.CheckCanConsume(ctx, "ten_empty", "platform_managed", "u1"); err != nil {
		t.Fatalf("expected active credit line to allow consumption, got %v", err)
	}

	// Consume ¥30 on credit line -> records ¥30 overdraft; onboarding gift ¥50 auto-recovers ¥30 leaving ¥20
	if _, err := svc.RecordAndDebitUsage(ctx, "platform_managed", DebitRequest{
		TenantID: "ten_empty", RequestID: "req_od_1", SceneCode: "studio_map_plan",
		RetailCostMicros: 30 * MicrosPerCNY,
	}); err != nil {
		t.Fatalf("RecordAndDebitUsage: %v", err)
	}
	if _, err := svc.EnsureOnboardingGift(ctx, "ten_empty", "ops@fde"); err != nil {
		t.Fatalf("EnsureOnboardingGift: %v", err)
	}
	bal, _ := svc.GetTenantBalanceSummary(ctx, "ten_empty")
	if bal.OverdraftMicros != 0 || bal.TotalAvailableMicros != 20*MicrosPerCNY {
		t.Fatalf("expected overdraft recovered and ¥20 remaining, got %+v", bal)
	}
}
