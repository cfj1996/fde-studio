package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// PostgresTenantApprovalStore implements approval.TenantApprovalStore backed by PostgreSQL + Redis.
// It uses TenantScopedPostgresStore for hard (tenant_id, env) isolation and Redis SETNX for JTI replay defense.
type PostgresTenantApprovalStore struct {
	pool   *pgxpool.Pool
	scoped *TenantScopedPostgresStore
	redis  redis.UniversalClient

	// Fallback in-process JTI guard ONLY if caller passes nil redis (never used when Redis is configured).
	jtiMu   sync.Mutex
	usedJTI map[string]time.Time
}

var _ approval.TenantApprovalStore = (*PostgresTenantApprovalStore)(nil)

// NewPostgresTenantApprovalStore constructs a production TenantApprovalStore backed by PostgreSQL (and optional Redis).
func NewPostgresTenantApprovalStore(pool *pgxpool.Pool, rc redis.UniversalClient) (*PostgresTenantApprovalStore, error) {
	scoped, err := NewTenantScopedPostgresStore(pool)
	if err != nil {
		return nil, err
	}
	return &PostgresTenantApprovalStore{
		pool:    pool,
		scoped:  scoped,
		redis:   rc,
		usedJTI: make(map[string]time.Time),
	}, nil
}

func (s *PostgresTenantApprovalStore) PutPlan(ctx context.Context, scope auth.TenantEnvScope, plan *approval.CAPv1Plan) error {
	if plan == nil || strings.TrimSpace(plan.ChangeID) == "" {
		return fmt.Errorf("storage: plan and change_id are required")
	}
	cp := *plan
	cp.TenantID = scope.TenantID
	cp.Env = scope.Env
	planJSON, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	reviewJSON, _ := json.Marshal(cp.Review)
	diffJSON, _ := json.Marshal(cp.Diff)
	if len(diffJSON) == 0 || string(diffJSON) == "null" {
		diffJSON = []byte("[]")
	}
	expiresAt := time.Now().UTC().Add(15 * time.Minute)
	if parsed, err := time.Parse(time.RFC3339, cp.ExpiresAt); err == nil {
		expiresAt = parsed
	}
	pgStatus := mapCAPStatusToPG(cp.Status)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO change_plans (
			change_id, workspace_id, namespace, pack_id, pack_version, capability_id,
			actor_id, approver_route, business_object_key, status,
			frozen_snapshot, diff, approval_url, expires_at,
			tenant_id, env, snapshot_hash, review_digest, review_json,
			revision_count, bound_pack_digest, bound_spec_hash
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11::jsonb, $12::jsonb, $13, $14,
			$15, $16, $17, $18, $19::jsonb,
			$20, $21, $22
		)
		ON CONFLICT (change_id) DO UPDATE SET
			status = EXCLUDED.status,
			frozen_snapshot = EXCLUDED.frozen_snapshot,
			diff = EXCLUDED.diff,
			snapshot_hash = EXCLUDED.snapshot_hash,
			review_digest = EXCLUDED.review_digest,
			review_json = EXCLUDED.review_json,
			revision_count = EXCLUDED.revision_count,
			updated_at = NOW()
		WHERE change_plans.tenant_id = EXCLUDED.tenant_id AND change_plans.env = EXCLUDED.env
	`, cp.ChangeID, "cap_v1", "cap_v1", "cap_v1", "1.0.0", cp.Kind,
		"cap_v1", "SELF_CONFIRM", cp.BusinessObjectKey, pgStatus,
		string(planJSON), string(diffJSON), cp.ApprovalURL, expiresAt,
		scope.TenantID, scope.Env, cp.SnapshotHash, cp.Review.Digest, string(reviewJSON),
		cp.RevisionCount, cp.BoundPackDigest, cp.BoundSpecHash)
	return err
}

func (s *PostgresTenantApprovalStore) GetPlan(ctx context.Context, scope auth.TenantEnvScope, changeID string) (*approval.CAPv1Plan, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT frozen_snapshot
		  FROM change_plans
		 WHERE tenant_id = $1 AND env = $2 AND change_id = $3
	`, scope.TenantID, scope.Env, strings.TrimSpace(changeID)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", approval.ErrCAPPlanNotFound, changeID)
	}
	if err != nil {
		return nil, err
	}
	var plan approval.CAPv1Plan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return nil, fmt.Errorf("decode cap v1 plan: %w", err)
	}
	return &plan, nil
}

func (s *PostgresTenantApprovalStore) AcquireObjectLock(ctx context.Context, scope auth.TenantEnvScope, objectKey, changeID string) error {
	if err := s.scoped.AcquireScopedObjectLock(ctx, scope, objectKey, changeID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			return fmt.Errorf("%w: %s", approval.ErrCAPObjectLocked, objectKey)
		}
		return err
	}
	return nil
}

func (s *PostgresTenantApprovalStore) ReleaseObjectLock(ctx context.Context, scope auth.TenantEnvScope, objectKey, changeID string) error {
	return s.scoped.ReleaseScopedObjectLock(ctx, scope, objectKey, changeID)
}

func (s *PostgresTenantApprovalStore) IsObjectLocked(ctx context.Context, scope auth.TenantEnvScope, objectKey string) (string, bool) {
	var holder string
	err := s.pool.QueryRow(ctx, `
		SELECT change_id FROM business_object_locks
		 WHERE tenant_id = $1 AND env = $2 AND business_object_key = $3
	`, scope.TenantID, scope.Env, scope.ScopedLockKey(objectKey)).Scan(&holder)
	if err != nil || holder == "" {
		return "", false
	}
	return holder, true
}

func (s *PostgresTenantApprovalStore) ConsumeJTI(ctx context.Context, scope auth.TenantEnvScope, jti string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	key := scope.RedisKey("jti", jti)
	if s.redis != nil {
		ok, err := s.redis.SetNX(ctx, key, "1", ttl).Result()
		if err != nil {
			return fmt.Errorf("storage: redis consume jti: %w", err)
		}
		if !ok {
			return fmt.Errorf("%w: jti %q already consumed", approval.ErrCAPTokenReplayed, jti)
		}
		return nil
	}
	s.jtiMu.Lock()
	defer s.jtiMu.Unlock()
	now := time.Now()
	if exp, exists := s.usedJTI[key]; exists && now.Before(exp) {
		return fmt.Errorf("%w: jti %q already consumed", approval.ErrCAPTokenReplayed, jti)
	}
	s.usedJTI[key] = now.Add(ttl)
	return nil
}

func mapCAPStatusToPG(capStatus string) string {
	switch capStatus {
	case "staged":
		return "pending_approval"
	case "dispatched":
		return "dispatching"
	case "applied", "applied_reconciled":
		return "executed"
	case "rejected":
		return "rejected"
	case "manual_review":
		return "manual_review"
	case "stale_invalidated":
		return "expired"
	default:
		return "failed"
	}
}
