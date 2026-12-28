package store

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPostgresStore_PersistenceAcrossReopen(t *testing.T) {
	dsn := os.Getenv("TEST_OPS_PG_DSN")
	if dsn == "" {
		t.Skip("TEST_OPS_PG_DSN not set; skipping live Postgres integration test")
	}
	ctx := context.Background()
	pool, err := OpenPool(ctx, dsn)
	if err != nil {
		t.Fatalf("OpenPool: %v", err)
	}
	if err := ApplySchema(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("ApplySchema: %v", err)
	}

	ps := NewPostgresStore(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	tenID := "ten_pgtest_" + now.Format("150405.000")

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenID)
		_, _ = pool.Exec(ctx, `DELETE FROM vendor_operators WHERE username = $1`, "pgtest_"+tenID)
		_, _ = pool.Exec(ctx, `DELETE FROM vendor_audit_logs WHERE resource_id = $1`, tenID)
		pool.Close()
	})

	ten := Tenant{
		ID:               tenID,
		Name:             "PG Persist Corp",
		Status:           TenantStatusActive,
		Plan:             PlanEnterprise,
		SeatLimit:        50,
		ActiveSeats:      0,
		KeyMode:          KeyModePlatformManaged,
		DailyBudgetUSD:   100,
		MonthlyBudgetUSD: 2500,
		DailyTokenLimit:  1_000_000,
		GatewayKeyHash:   "hash_" + tenID,
		GatewayKeyMasked: "tgw_...test",
		ExpiresAt:        now.AddDate(1, 0, 0),
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := ps.CreateTenant(ctx, ten); err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	inv := TenantAdminInvite{
		InviteID:  "inv_" + tenID,
		TenantID:  tenID,
		Email:     "admin@pgtest.local",
		Role:      "tenant_admin",
		TokenHash: "th_" + tenID,
		Status:    InviteStatusPending,
		ExpiresAt: now.Add(72 * time.Hour),
		CreatedAt: now,
	}
	if err := ps.CreateAdminInvite(ctx, inv); err != nil {
		t.Fatalf("CreateAdminInvite: %v", err)
	}

	op := VendorOperator{
		OperatorID:   "vop_" + tenID,
		Username:     "pgtest_" + tenID,
		Email:        "op@pgtest.local",
		DisplayName:  "PG Operator",
		PasswordHash: "$2a$10$dummyhashvaluefortestonly00000000000000000000000000",
		Role:         "vendor_super_admin",
		Status:       OperatorStatusActive,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := ps.CreateOperator(ctx, op); err != nil {
		t.Fatalf("CreateOperator: %v", err)
	}

	if err := ps.AppendAuditLog(ctx, VendorAuditLog{
		ID:           "aud_" + tenID,
		Actor:        op.Username,
		Role:         op.Role,
		Action:       "tenant.provision",
		ResourceType: "tenant",
		ResourceID:   tenID,
		Summary:      "PG test provision",
		Metadata:     map[string]string{"env": "test"},
		CreatedAt:    now,
	}); err != nil {
		t.Fatalf("AppendAuditLog: %v", err)
	}

	// Reopen a fresh pool to verify real DB durability.
	pool2, err := OpenPool(ctx, dsn)
	if err != nil {
		t.Fatalf("reopen OpenPool: %v", err)
	}
	defer pool2.Close()
	ps2 := NewPostgresStore(pool2)

	gotTen, err := ps2.GetTenant(ctx, tenID)
	if err != nil || gotTen.Name != ten.Name || gotTen.GatewayKeyHash != ten.GatewayKeyHash {
		t.Fatalf("GetTenant mismatch: err=%v got=%+v", err, gotTen)
	}
	invs, err := ps2.ListAdminInvites(ctx, tenID)
	if err != nil || len(invs) != 1 || invs[0].Email != inv.Email {
		t.Fatalf("ListAdminInvites mismatch: err=%v invs=%+v", err, invs)
	}
	gotOp, err := ps2.GetOperatorByUsername(ctx, op.Username)
	if err != nil || gotOp.OperatorID != op.OperatorID {
		t.Fatalf("GetOperatorByUsername mismatch: err=%v got=%+v", err, gotOp)
	}
}
