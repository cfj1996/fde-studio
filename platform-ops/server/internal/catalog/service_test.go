package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

func TestCatalogPublishEntitlementAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()
	svc := NewService(st)
	now := time.Now().UTC()

	_ = st.CreateTenant(ctx, store.Tenant{ID: "ten-a", Name: "Tenant A", Status: store.TenantStatusActive, Plan: store.PlanEnterprise, SeatLimit: 100, KeyMode: store.KeyModePlatformManaged, CreatedAt: now})
	_ = st.CreateTenant(ctx, store.Tenant{ID: "ten-b", Name: "Tenant B", Status: store.TenantStatusActive, Plan: store.PlanPro, SeatLimit: 50, KeyMode: store.KeyModePlatformManaged, CreatedAt: now})

	shaA := strings.Repeat("a", 64)
	shaB := strings.Repeat("b", 64)

	// Invalid SHA256 rejected.
	if _, err := svc.PublishPack(ctx, store.OfficialPackRelease{
		PackID: "pack-erp", Version: "1.0.0", SHA256: "not-hex", MinHubVersion: "0.9.0",
	}); !errors.Is(err, ErrInvalidPack) {
		t.Fatalf("expected ErrInvalidPack, got %v", err)
	}

	if _, err := svc.PublishPack(ctx, store.OfficialPackRelease{
		PackID: "pack-erp", Version: "1.0.0", SHA256: shaA, MinHubVersion: "0.9.0", ReleaseNotes: "ERP starter pack",
	}); err != nil {
		t.Fatalf("PublishPack pack-erp: %v", err)
	}
	if _, err := svc.PublishPack(ctx, store.OfficialPackRelease{
		PackID: "pack-mes", Version: "2.1.0", SHA256: shaB, MinHubVersion: "1.0.0", ReleaseNotes: "MES quality pack",
	}); err != nil {
		t.Fatalf("PublishPack pack-mes: %v", err)
	}

	// Grant pack-erp to ten-a ONLY.
	if _, err := svc.SetTenantEntitlement(ctx, "ten-a", "pack-erp", true, "ops@vendor"); err != nil {
		t.Fatalf("SetTenantEntitlement: %v", err)
	}

	packsA, err := svc.ListEntitledPacks(ctx, "ten-a")
	if err != nil {
		t.Fatalf("ListEntitledPacks ten-a: %v", err)
	}
	if len(packsA) != 1 || packsA[0].PackID != "pack-erp" {
		t.Fatalf("expected only pack-erp for ten-a, got %+v", packsA)
	}

	// Strict tenant isolation: ten-b sees zero entitled packs.
	packsB, err := svc.ListEntitledPacks(ctx, "ten-b")
	if err != nil {
		t.Fatalf("ListEntitledPacks ten-b: %v", err)
	}
	if len(packsB) != 0 {
		t.Fatalf("expected 0 entitled packs for ten-b, got %+v", packsB)
	}

	// Revoke pack-erp from ten-a.
	if _, err := svc.SetTenantEntitlement(ctx, "ten-a", "pack-erp", false, "ops@vendor"); err != nil {
		t.Fatalf("revoke entitlement: %v", err)
	}
	packsAAfter, _ := svc.ListEntitledPacks(ctx, "ten-a")
	if len(packsAAfter) != 0 {
		t.Fatalf("expected 0 entitled packs after revoke, got %+v", packsAAfter)
	}
}
