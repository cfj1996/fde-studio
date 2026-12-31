package automation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresLockStore implements AutomationLockStore and generic distributed leases
// via atomic PostgreSQL upserts on the distributed_locks table.
type PostgresLockStore struct {
	pool    *pgxpool.Pool
	ownerID string
	now     func() time.Time
}

var _ AutomationLockStore = (*PostgresLockStore)(nil)

// NewPostgresLockStore constructs a multi-replica PostgreSQL lock store.
func NewPostgresLockStore(pool *pgxpool.Pool, ownerID string, now func() time.Time) *PostgresLockStore {
	if pool == nil {
		return nil
	}
	if strings.TrimSpace(ownerID) == "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		ownerID = "node-" + hex.EncodeToString(b[:])
	}
	if now == nil {
		now = time.Now
	}
	return &PostgresLockStore{pool: pool, ownerID: strings.TrimSpace(ownerID), now: now}
}

// Acquire atomically claims (automationID, timeSlot) across all agent-web replicas.
func (s *PostgresLockStore) Acquire(ctx context.Context, automationID, timeSlot string, ttl time.Duration) (bool, error) {
	return s.AcquireKey(ctx, LockKey(automationID, timeSlot), ttl)
}

// AcquireKey atomically claims an arbitrary distributed lock key if absent or expired.
func (s *PostgresLockStore) AcquireKey(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, fmt.Errorf("automation: lock key is required")
	}
	if ttl <= 0 {
		ttl = DefaultLockTTL
	}
	now := s.now().UTC()
	exp := now.Add(ttl)

	tag, err := s.pool.Exec(ctx, `
		INSERT INTO distributed_locks (lock_key, owner_id, expires_at, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (lock_key) DO UPDATE
		SET owner_id = EXCLUDED.owner_id,
		    expires_at = EXCLUDED.expires_at,
		    updated_at = EXCLUDED.updated_at
		WHERE distributed_locks.expires_at <= $4
		   OR distributed_locks.owner_id = $2`,
		key, s.ownerID, exp, now,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseKey releases a distributed lock owned by this replica.
func (s *PostgresLockStore) ReleaseKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM distributed_locks WHERE lock_key = $1 AND owner_id = $2`, key, s.ownerID)
	return err
}
