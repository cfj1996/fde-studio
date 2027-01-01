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
		"ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS release_notes",
		"ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS status",
		"ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS revoked_at",
		"CREATE TABLE IF NOT EXISTS biz_pack_env_configs",
		"CREATE TABLE IF NOT EXISTS biz_pack_env_releases",
		"CREATE TABLE IF NOT EXISTS biz_release_requests",
		"CREATE TABLE IF NOT EXISTS biz_release_audit_events",
		"trg_biz_release_audit_events_immutable",
		"CREATE TABLE IF NOT EXISTS biz_pack_capability_grants",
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

	// 4. Verify idempotent double-apply of postgres_schema.sql and Module A PG stores + immutable release audit trigger.
	schemaPath := filepath.Join("..", "storage", "postgres_schema.sql")
	schemaSQL, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read postgres_schema.sql: %v", err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := pool.Exec(ctx, string(schemaSQL)); err != nil {
			t.Fatalf("apply postgres_schema.sql (attempt %d): %v", attempt, err)
		}
	}

	tenModA := prefix + "-mod-a"
	if err := stores.Packs.PutVersion(ctx, PackVersionRecord{
		TenantID: tenModA, PackID: "kp-mall", Version: "1.0.0",
		ArchiveBytes: []byte("dummy-bytes"), BundleSHA256: "sha256:abc",
		SecurityEpoch: 1, ReleaseNotes: "init", Status: VersionStatusUploaded, UploadedBy: "dev_pg",
	}); err != nil {
		t.Fatalf("PutVersion: %v", err)
	}
	meta, err := stores.Packs.GetVersionMeta(ctx, tenModA, "kp-mall", "1.0.0")
	if err != nil || meta.BundleSHA256 != "sha256:abc" || meta.Status != VersionStatusUploaded {
		t.Fatalf("GetVersionMeta: meta=%+v err=%v", meta, err)
	}
	if err := stores.Packs.RevokeVersion(ctx, tenModA, "kp-mall", "1.0.0", "admin_pg", "recall", time.Now().UTC()); err != nil {
		t.Fatalf("RevokeVersion: %v", err)
	}
	metaRev, err := stores.Packs.GetVersionMeta(ctx, tenModA, "kp-mall", "1.0.0")
	if err != nil || metaRev.Status != VersionStatusRevoked || metaRev.RevokedReason != "recall" {
		t.Fatalf("GetVersionMeta after revoke: meta=%+v err=%v", metaRev, err)
	}
	reqID := prefix + "-rel-1"
	if err := stores.ReleaseApprovals.CreateReleaseRequest(ctx, ReleaseRequest{
		ID: reqID, TenantID: tenModA, PackID: "kp-mall", Version: "1.0.0", EnvID: "prod",
		BundleSHA256: "sha256:abc", Status: ReleaseStatusPendingReview, RiskLevel: "low", RequestedBy: "dev_pg",
	}); err != nil {
		t.Fatalf("CreateReleaseRequest: %v", err)
	}
	gotReq, err := stores.ReleaseApprovals.GetReleaseRequest(ctx, tenModA, reqID)
	if err != nil || gotReq.ID != reqID {
		t.Fatalf("GetReleaseRequest: req=%+v err=%v", gotReq, err)
	}
	relAudID := prefix + "-raud-1"
	if err := stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
		EventID: relAudID, TenantID: tenModA, PackID: "kp-mall", Version: "1.0.0",
		EnvID: "prod", RequestID: reqID, Action: ReleaseAuditSubmitReview, Actor: "dev_pg",
	}); err != nil {
		t.Fatalf("AppendReleaseAudit: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE biz_release_audit_events SET actor = 'hacker' WHERE event_id = $1`, relAudID); err == nil {
		t.Fatalf("expected UPDATE on biz_release_audit_events to be blocked by trigger")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM biz_release_audit_events WHERE event_id = $1`, relAudID); err == nil {
		t.Fatalf("expected DELETE on biz_release_audit_events to be blocked by trigger")
	}
}

