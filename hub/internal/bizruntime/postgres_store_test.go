package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
		"CREATE TABLE IF NOT EXISTS biz_approval_plans",
		"idx_biz_approval_plans_used_jti",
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

func TestPostgresApprovalPlansAndAdvisoryLock(t *testing.T) {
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

	schemaBytes, err := os.ReadFile(filepath.Join("..", "storage", "postgres_schema.sql"))
	if err != nil {
		t.Fatalf("read postgres_schema.sql: %v", err)
	}
	if _, err := pool.Exec(ctx, string(schemaBytes)); err != nil {
		t.Fatalf("apply postgres_schema.sql: %v", err)
	}

	pg := NewPostgresStore(pool)
	prefix := fmt.Sprintf("pg-apr-%d", time.Now().UTC().UnixNano())
	tid := prefix + "-ten"
	aid1 := prefix + "-1"
	aid2 := prefix + "-2"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM biz_approval_plans WHERE tenant_id = $1`, tid)
	})

	now := time.Now().UTC()
	p1 := ApprovalPlan{
		ApprovalID: aid1, TenantID: tid, Env: "prod", PackID: "kp-mall", PackVersion: "0.2.0",
		PackDigest: "sha256:pack1", SessionID: "sess-1", DraftID: "draft-1", DraftRevision: 1,
		OperationID: "mall.product.create_basic", InitiatorUserID: "u-init",
		ApproverRoute: []string{"u-mgr"}, Status: ApprovalStatusPending, PlanDigest: "sha256:plan1",
		Before: map[string]any{}, Proposed: map[string]any{"price": "199.00"},
		EditableFields: []string{"price"}, PolicyEpoch: 1, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	if err := pg.CreateApprovalPlan(ctx, p1); err != nil {
		t.Fatalf("CreateApprovalPlan(p1): %v", err)
	}
	got, err := pg.GetApprovalPlan(ctx, tid, aid1)
	if err != nil || got.ApprovalID != aid1 || got.Status != ApprovalStatusPending {
		t.Fatalf("GetApprovalPlan: got=%+v err=%v", got, err)
	}

	// Verify role-scoped inbox query.
	mgrPlans, counts, err := pg.ListApprovalPlans(ctx, tid, "u-mgr", "approver", "pending_approval")
	if err != nil || len(mgrPlans) != 1 || counts.PendingApproval != 1 {
		t.Fatalf("ListApprovalPlans(approver): len=%d counts=%+v err=%v", len(mgrPlans), counts, err)
	}
	strangerPlans, _, err := pg.ListApprovalPlans(ctx, tid, "u-stranger", "approver", "")
	if err != nil || len(strangerPlans) != 0 {
		t.Fatalf("ListApprovalPlans(stranger): len=%d err=%v", len(strangerPlans), err)
	}

	// Atomic CAS + unique used_jti anti-replay enforcement at PostgreSQL index level.
	p1Next := p1
	p1Next.Status = ApprovalStatusDispatching
	p1Next.DecidedBy = "u-mgr"
	p1Next.UsedJTI = prefix + "-jti-once"
	if err := pg.CompareAndSwapApproval(ctx, tid, aid1, ApprovalStatusPending, p1Next); err != nil {
		t.Fatalf("CompareAndSwapApproval(p1): %v", err)
	}
	if err := pg.CompareAndSwapApproval(ctx, tid, aid1, ApprovalStatusPending, p1Next); !errors.Is(err, ErrApprovalInvalidState) {
		t.Fatalf("expected ErrApprovalInvalidState on stale CAS, got %v", err)
	}

	p2 := p1
	p2.ApprovalID = aid2
	if err := pg.CreateApprovalPlan(ctx, p2); err != nil {
		t.Fatalf("CreateApprovalPlan(p2): %v", err)
	}
	p2Replay := p2
	p2Replay.Status = ApprovalStatusDispatching
	p2Replay.UsedJTI = prefix + "-jti-once"
	if err := pg.CompareAndSwapApproval(ctx, tid, aid2, ApprovalStatusPending, p2Replay); !errors.Is(err, ErrApprovalReplay) {
		t.Fatalf("expected ErrApprovalReplay from PG unique used_jti index, got %v", err)
	}

	// Verify PGAdvisoryLocker strictly serializes concurrent holders on the same key.
	locker := NewPGAdvisoryLocker(pool)
	var inCritical atomic.Int32
	var maxOverlap atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, lErr := locker.Lock(ctx, prefix+":lock-key")
			if lErr != nil {
				t.Errorf("PGAdvisoryLocker.Lock: %v", lErr)
				return
			}
			cur := inCritical.Add(1)
			for {
				prev := maxOverlap.Load()
				if cur <= prev || maxOverlap.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(25 * time.Millisecond)
			inCritical.Add(-1)
			unlock()
		}()
	}
	wg.Wait()
	if maxOverlap.Load() != 1 {
		t.Fatalf("PGAdvisoryLocker allowed concurrent overlap=%d, want 1", maxOverlap.Load())
	}
}

