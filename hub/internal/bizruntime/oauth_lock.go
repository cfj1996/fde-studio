package bizruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	defaultRedisOAuthLockTTL     = 30 * time.Second
	defaultRedisOAuthLockBackoff = 25 * time.Millisecond
)

// DistributedLocker serializes per-binding OAuth token refresh and revocation operations
// across one or more Hub replicas so rotating refresh tokens are never replayed concurrently.
type DistributedLocker interface {
	Lock(ctx context.Context, key string) (func(), error)
}

type keyedLockEntry struct {
	mu   sync.Mutex
	refs int
}

// LocalKeyedLocker is an in-process per-key mutex locker for single-node dev and unit tests.
type LocalKeyedLocker struct {
	mu      sync.Mutex
	entries map[string]*keyedLockEntry
}

// NewLocalKeyedLocker constructs an initialized LocalKeyedLocker.
func NewLocalKeyedLocker() *LocalKeyedLocker {
	return &LocalKeyedLocker{entries: make(map[string]*keyedLockEntry)}
}

// Lock acquires an exclusive in-process lock for key and returns its release function.
func (l *LocalKeyedLocker) Lock(ctx context.Context, key string) (func(), error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[string]*keyedLockEntry)
	}
	entry, ok := l.entries[key]
	if !ok {
		entry = &keyedLockEntry{}
		l.entries[key] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.entries, key)
		}
		l.mu.Unlock()
	}, nil
}

// PGAdvisoryLocker uses PostgreSQL session advisory locks on a dedicated pooled connection
// so concurrent token refreshes across multiple Hub replicas serialize cleanly.
type PGAdvisoryLocker struct {
	pool *pgxpool.Pool
}

// NewPGAdvisoryLocker constructs a DistributedLocker backed by pg_advisory_lock on pool.
func NewPGAdvisoryLocker(pool *pgxpool.Pool) *PGAdvisoryLocker {
	return &PGAdvisoryLocker{pool: pool}
}

// Lock acquires a dedicated PostgreSQL connection and blocks on pg_advisory_lock(hash(key)).
// The returned unlock closure releases the advisory lock and returns the connection to the pool.
func (l *PGAdvisoryLocker) Lock(ctx context.Context, key string) (func(), error) {
	if l == nil || l.pool == nil {
		return nil, errors.New("bizruntime: pg advisory locker pool is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: acquire pg connection for oauth lock: %w", err)
	}
	lockID := advisoryLockID(key)
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockID); err != nil {
		conn.Release()
		return nil, fmt.Errorf("bizruntime: acquire pg advisory lock: %w", err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, lockID)
			conn.Release()
		})
	}, nil
}

func advisoryLockID(key string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("fde:oauth_refresh:"))
	_, _ = h.Write([]byte(key))
	return int64(h.Sum64())
}

var redisUnlockScript = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

// RedisDistributedLocker coordinates OAuth token refreshes across replicas via Redis SET NX PX
// with owner-checked Lua release.
type RedisDistributedLocker struct {
	client  redis.UniversalClient
	prefix  string
	ttl     time.Duration
	backoff time.Duration
}

// NewRedisDistributedLocker constructs a Redis-backed DistributedLocker.
func NewRedisDistributedLocker(client redis.UniversalClient, prefix string, ttl time.Duration) *RedisDistributedLocker {
	if prefix == "" {
		prefix = "fde:oauth:lock"
	}
	if ttl <= 0 {
		ttl = defaultRedisOAuthLockTTL
	}
	return &RedisDistributedLocker{
		client:  client,
		prefix:  prefix,
		ttl:     ttl,
		backoff: defaultRedisOAuthLockBackoff,
	}
}

// Lock acquires a Redis lease for key until unlocked or ttl elapses, retrying until ctx expires.
func (l *RedisDistributedLocker) Lock(ctx context.Context, key string) (func(), error) {
	if l == nil || l.client == nil {
		return nil, errors.New("bizruntime: redis locker client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	redisKey := l.prefix + ":" + key
	token := randomLockToken()
	for {
		acquired, err := l.client.SetNX(ctx, redisKey, token, l.ttl).Result()
		if err != nil {
			return nil, fmt.Errorf("bizruntime: acquire redis oauth lock: %w", err)
		}
		if acquired {
			var once sync.Once
			return func() {
				once.Do(func() {
					unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_ = redisUnlockScript.Run(unlockCtx, l.client, []string{redisKey}, token).Err()
				})
			}, nil
		}
		timer := time.NewTimer(l.backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func randomLockToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
