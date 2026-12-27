package tenant

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

func TestTenantProvisionInviteAuthAndBudgetEnforcement(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()
	svc := NewService(st)
	fixedNow := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	svc.SetClock(func() time.Time { return fixedNow })

	res, err := svc.ProvisionTenant(ctx, ProvisionRequest{
		ID:               "ten-alpha",
		Name:             "Alpha Corp",
		Plan:             store.PlanEnterprise,
		SeatLimit:        250,
		KeyMode:          store.KeyModePlatformManaged,
		DailyBudgetUSD:   10.0,
		MonthlyBudgetUSD: 100.0,
		DailyTokenLimit:  100_000,
		ExpiresAt:        fixedNow.Add(30 * 24 * time.Hour),
		AdminEmail:       "cio@alpha.example.com",
	})
	if err != nil {
		t.Fatalf("ProvisionTenant: %v", err)
	}
	if !strings.HasPrefix(res.GatewayKey, "tgw_") {
		t.Fatalf("expected tgw_ gateway key, got %q", res.GatewayKey)
	}
	if res.Tenant.GatewayKeyHash == res.GatewayKey || len(res.Tenant.GatewayKeyHash) != 64 {
		t.Fatalf("expected SHA-256 gateway key hash, got %q", res.Tenant.GatewayKeyHash)
	}
	if res.AdminInvite == nil || !strings.HasPrefix(res.AdminInvite.InviteToken, "invtok_") {
		t.Fatalf("expected initial admin invite token, got %+v", res.AdminInvite)
	}

	// Authenticate with valid and invalid gateway keys.
	if _, err := svc.AuthenticateGatewayKey(ctx, "ten-alpha", res.GatewayKey); err != nil {
		t.Fatalf("AuthenticateGatewayKey valid: %v", err)
	}
	if _, err := svc.AuthenticateGatewayKey(ctx, "ten-alpha", res.GatewayKey+"bad"); !errors.Is(err, ErrInvalidGatewayKey) {
		t.Fatalf("expected ErrInvalidGatewayKey, got %v", err)
	}

	// Active & within budget -> authorized.
	if _, err := svc.AuthorizeTenantForLLM(ctx, "ten-alpha", fixedNow); err != nil {
		t.Fatalf("AuthorizeTenantForLLM active: %v", err)
	}

	// Suspend -> ErrTenantSuspended.
	if _, err := svc.SuspendTenant(ctx, "ten-alpha"); err != nil {
		t.Fatalf("SuspendTenant: %v", err)
	}
	if _, err := svc.AuthorizeTenantForLLM(ctx, "ten-alpha", fixedNow); !errors.Is(err, ErrTenantSuspended) {
		t.Fatalf("expected ErrTenantSuspended, got %v", err)
	}

	// Resume -> active again.
	if _, err := svc.ResumeTenant(ctx, "ten-alpha"); err != nil {
		t.Fatalf("ResumeTenant: %v", err)
	}

	// Expiry check -> ErrTenantExpired.
	if _, err := svc.AuthorizeTenantForLLM(ctx, "ten-alpha", fixedNow.Add(31*24*time.Hour)); !errors.Is(err, ErrTenantExpired) {
		t.Fatalf("expected ErrTenantExpired, got %v", err)
	}

	// Daily USD budget exceeded -> ErrDailyBudgetExceeded.
	_ = st.AppendUsageRecord(ctx, store.UsageRecord{
		ID: "u1", TenantID: "ten-alpha", ProviderID: "p1",
		TotalTokens: 1000, CostUSD: 10.0, StatusCode: 200, CreatedAt: fixedNow,
	})
	if _, err := svc.AuthorizeTenantForLLM(ctx, "ten-alpha", fixedNow); !errors.Is(err, ErrDailyBudgetExceeded) {
		t.Fatalf("expected ErrDailyBudgetExceeded, got %v", err)
	}

	// Raise daily budget, exceed monthly budget -> ErrMonthlyBudgetExceeded.
	newDaily := 200.0
	if _, err := svc.UpdateTenant(ctx, "ten-alpha", UpdateRequest{DailyBudgetUSD: &newDaily}); err != nil {
		t.Fatalf("UpdateTenant: %v", err)
	}
	_ = st.AppendUsageRecord(ctx, store.UsageRecord{
		ID: "u2", TenantID: "ten-alpha", ProviderID: "p1",
		TotalTokens: 5000, CostUSD: 95.0, StatusCode: 200, CreatedAt: fixedNow.Add(-48 * time.Hour),
	})
	if _, err := svc.AuthorizeTenantForLLM(ctx, "ten-alpha", fixedNow); !errors.Is(err, ErrMonthlyBudgetExceeded) {
		t.Fatalf("expected ErrMonthlyBudgetExceeded, got %v", err)
	}

	// Verify usage summary shows TRIPPED_HARD_CUTOFF.
	summaries, err := svc.GetUsageSummaries(ctx, fixedNow)
	if err != nil || len(summaries) != 1 {
		t.Fatalf("GetUsageSummaries: len=%d err=%v", len(summaries), err)
	}
	if summaries[0].BudgetStatus != store.BudgetStatusTrippedHardCutoff {
		t.Fatalf("expected TRIPPED_HARD_CUTOFF, got %q", summaries[0].BudgetStatus)
	}
}
