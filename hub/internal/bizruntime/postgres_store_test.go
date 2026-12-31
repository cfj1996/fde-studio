package bizruntime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSchemaContainsAllBizRuntimeTables(t *testing.T) {
	schemaPath := filepath.Join("..", "storage", "postgres_schema.sql")
	schemaBytes, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read postgres_schema.sql: %v", err)
	}
	schema := string(schemaBytes)
	required := []string{
		"CREATE TABLE IF NOT EXISTS biz_pack_versions",
		"CREATE TABLE IF NOT EXISTS biz_pack_slots",
		"CREATE TABLE IF NOT EXISTS biz_prod_env_configs",
		"CREATE TABLE IF NOT EXISTS biz_oauth_states",
		"CREATE TABLE IF NOT EXISTS biz_employee_oauth_bindings",
		"CREATE TABLE IF NOT EXISTS biz_kill_switches",
		"CREATE TABLE IF NOT EXISTS biz_confirm_tokens",
		"CREATE TABLE IF NOT EXISTS biz_session_drafts",
		"CREATE TABLE IF NOT EXISTS biz_audit_events",
		"trg_biz_audit_events_immutable",
	}
	for _, snippet := range required {
		if !strings.Contains(schema, snippet) {
			t.Fatalf("postgres_schema.sql missing required DDL snippet: %q", snippet)
		}
	}
}

func TestPostgresStoresAndAuditImmutability(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set; skipping live PostgreSQL verification")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping: %v", err)
	}

	// 1. Verify idempotent double-apply of 005_bizpack_v02_runtime.sql.
	migrationPath := filepath.Join("..", "..", "..", "infra", "db", "migrations", "005_bizpack_v02_runtime.sql")
	migrationSQL, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read migration SQL: %v", err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := pool.Exec(ctx, string(migrationSQL)); err != nil {
			t.Fatalf("apply 005_bizpack_v02_runtime.sql (attempt %d): %v", attempt, err)
		}
	}

	// 2. Run the full 9-table repository contract suite including 10-goroutine ClaimForExecution & CAS.
	prefix := fmt.Sprintf("pg-%d", time.Now().UTC().UnixNano())
	stores := NewPostgresStores(pool)
	runStoreContractSuite(t, stores, prefix)

	// 3. Verify database trigger trg_biz_audit_events_immutable blocks UPDATE and DELETE.
	auditID := prefix + "-immutable-check"
	if err := stores.Audits.AppendAudit(ctx, BizAuditRecord{
		AuditID:        auditID,
		Kind:           engine.AuditWriteIntent,
		CreatedAt:      time.Now().UTC(),
		TenantID:       prefix + "-ten-imm",
		FDEUserID:      "fde_alice",
		UpstreamUserID: "op_alice",
		PackID:         "kp-mall",
		PackVersion:    "0.2.0",
		OpID:           "product.create",
		Status:         "intent",
	}); err != nil {
		t.Fatalf("AppendAudit for immutability check: %v", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE biz_audit_events SET status = 'tampered' WHERE audit_id = $1`, auditID); err == nil {
		t.Fatalf("expected UPDATE on biz_audit_events to be blocked by trigger, but succeeded")
	} else if !strings.Contains(strings.ToLower(err.Error()), "append-only") {
		t.Fatalf("expected append-only trigger error on UPDATE, got: %v", err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM biz_audit_events WHERE audit_id = $1`, auditID); err == nil {
		t.Fatalf("expected DELETE on biz_audit_events to be blocked by trigger, but succeeded")
	} else if !strings.Contains(strings.ToLower(err.Error()), "append-only") {
		t.Fatalf("expected append-only trigger error on DELETE, got: %v", err)
	}

	// Confirm the row remains intact after blocked UPDATE/DELETE attempts.
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM biz_audit_events WHERE audit_id = $1`, auditID).Scan(&status); err != nil {
		t.Fatalf("SELECT untouched audit row: %v", err)
	}
	if status != "intent" {
		t.Fatalf("expected untouched status 'intent', got %q", status)
	}
}
