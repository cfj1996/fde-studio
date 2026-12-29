package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrProductionConfigMissing = errors.New("storage: production requires PostgreSQL DSN, Redis URL, and signing key (no in-memory fallback)")
	ErrScopedRecordNotFound    = errors.New("storage: scoped record not found")
)

// ProductionStorageConfig validates Fail-Fast persistence invariants (Constitution Principle II).
type ProductionStorageConfig struct {
	Mode           string // "prod" | "staging" | "dev" | "demo"
	PostgresDSN    string
	RedisAddr      string
	SigningKeyPath string
}

// ValidateProductionStorageConfig refuses silent fallback to InMemory stores in non-demo production mode.
func ValidateProductionStorageConfig(cfg ProductionStorageConfig) error {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "demo" || mode == "test" {
		return nil
	}
	var missing []string
	if strings.TrimSpace(cfg.PostgresDSN) == "" {
		missing = append(missing, "POSTGRES_DSN")
	}
	if strings.TrimSpace(cfg.RedisAddr) == "" {
		missing = append(missing, "REDIS_ADDR")
	}
	if strings.TrimSpace(cfg.SigningKeyPath) == "" {
		missing = append(missing, "SIGNING_KEY")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: missing %s", ErrProductionConfigMissing, strings.Join(missing, ", "))
	}
	return nil
}

// TenantScopedPostgresStore provides hard-isolated (tenant_id, env) SQL queries (Spec Kit 006 · T037).
// Extracted into a dedicated file to obey Constitution VI (<= 500 lines) without bloating postgres_store.go.
type TenantScopedPostgresStore struct {
	pool *pgxpool.Pool
}

func NewTenantScopedPostgresStore(pool *pgxpool.Pool) (*TenantScopedPostgresStore, error) {
	if pool == nil {
		return nil, ErrProductionConfigMissing
	}
	return &TenantScopedPostgresStore{pool: pool}, nil
}

// ScopedPlanRow holds CAP v1 change_plans fields scoped to (tenant_id, env).
type ScopedPlanRow struct {
	ChangeID        string
	TenantID        string
	Env             string
	Status          string
	SnapshotHash    string
	ReviewDigest    string
	ReviewJSON      []byte
	RevisionCount   int
	BoundPackDigest string
	BoundSpecHash   string
}

// GetScopedChangePlan fetches a change plan strictly within (tenant_id, env).
// Returns ErrScopedRecordNotFound across tenant or env boundaries (maps to HTTP 404).
func (s *TenantScopedPostgresStore) GetScopedChangePlan(
	ctx context.Context,
	scope TenantEnvScope,
	changeID string,
) (*ScopedPlanRow, error) {
	const q = `
		SELECT change_id, tenant_id, env, status, snapshot_hash, review_digest,
		       review_json, revision_count, bound_pack_digest, bound_spec_hash
		  FROM change_plans
		 WHERE tenant_id = $1 AND env = $2 AND change_id = $3
	`
	row := s.pool.QueryRow(ctx, q, scope.TenantID, scope.Env, strings.TrimSpace(changeID))
	var out ScopedPlanRow
	if err := row.Scan(
		&out.ChangeID,
		&out.TenantID,
		&out.Env,
		&out.Status,
		&out.SnapshotHash,
		&out.ReviewDigest,
		&out.ReviewJSON,
		&out.RevisionCount,
		&out.BoundPackDigest,
		&out.BoundSpecHash,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrScopedRecordNotFound
		}
		return nil, fmt.Errorf("query scoped change_plan: %w", err)
	}
	return &out, nil
}

// ListScopedInstalledPackIDs returns pack IDs installed strictly within (tenant_id, env).
func (s *TenantScopedPostgresStore) ListScopedInstalledPackIDs(
	ctx context.Context,
	scope TenantEnvScope,
) ([]string, error) {
	const q = `
		SELECT pack_id
		  FROM installed_packs
		 WHERE tenant_id = $1 AND env = $2
		 ORDER BY pack_id ASC, version DESC
	`
	rows, err := s.pool.Query(ctx, q, scope.TenantID, scope.Env)
	if err != nil {
		return nil, fmt.Errorf("list scoped installed_packs: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ScopedObjectLockMeta carries all NOT NULL columns required by business_object_locks.
type ScopedObjectLockMeta struct {
	ObjectKey    string
	ChangeID     string
	Namespace    string
	CapabilityID string
	Reason       string
	LockedBy     string
	LockToken    string
}

// AcquireScopedObjectLock inserts a tenant+env isolated business object lock row with all NOT NULL columns populated.
func (s *TenantScopedPostgresStore) AcquireScopedObjectLock(
	ctx context.Context,
	scope TenantEnvScope,
	objectKey, changeID string,
) error {
	return s.AcquireScopedObjectLockWithMeta(ctx, scope, ScopedObjectLockMeta{
		ObjectKey: objectKey,
		ChangeID:  changeID,
	})
}

// AcquireScopedObjectLockWithMeta inserts a tenant+env isolated business object lock row including
// namespace, capability_id, reason, locked_by, and lock_token (all NOT NULL in business_object_locks).
func (s *TenantScopedPostgresStore) AcquireScopedObjectLockWithMeta(
	ctx context.Context,
	scope TenantEnvScope,
	meta ScopedObjectLockMeta,
) error {
	const q = `
		INSERT INTO business_object_locks (
			business_object_key, change_id, tenant_id, env,
			namespace, capability_id, reason, locked_by, lock_token
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	ns := strings.TrimSpace(meta.Namespace)
	if ns == "" {
		ns = "default"
	}
	capID := strings.TrimSpace(meta.CapabilityID)
	if capID == "" {
		capID = "cap_v1"
	}
	reason := strings.TrimSpace(meta.Reason)
	if reason == "" {
		reason = "cap_v1_single_dispatch_lock"
	}
	lockedBy := strings.TrimSpace(meta.LockedBy)
	if lockedBy == "" {
		lockedBy = "hub"
	}
	lockToken := strings.TrimSpace(meta.LockToken)
	if lockToken == "" {
		buf := make([]byte, 16)
		_, _ = rand.Read(buf)
		lockToken = hex.EncodeToString(buf)
	}
	scopedKey := scope.ScopedLockKey(meta.ObjectKey)
	if _, err := s.pool.Exec(ctx, q,
		scopedKey, meta.ChangeID, scope.TenantID, scope.Env,
		ns, capID, reason, lockedBy, lockToken,
	); err != nil {
		return fmt.Errorf("acquire scoped object lock: %w", err)
	}
	return nil
}

// ReleaseScopedObjectLock removes a tenant+env isolated business object lock row.
func (s *TenantScopedPostgresStore) ReleaseScopedObjectLock(
	ctx context.Context,
	scope TenantEnvScope,
	objectKey, changeID string,
) error {
	const q = `
		DELETE FROM business_object_locks
		 WHERE tenant_id = $1 AND env = $2 AND business_object_key = $3 AND change_id = $4
	`
	scopedKey := scope.ScopedLockKey(objectKey)
	_, err := s.pool.Exec(ctx, q, scope.TenantID, scope.Env, scopedKey, changeID)
	return err
}
