package auth

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// DefaultLoginMaxFailures is the failed attempt limit per window before temporary lock.
const DefaultLoginMaxFailures = 10

// DefaultLoginWindow is the sliding window duration for brute-force login protection.
const DefaultLoginWindow = 15 * time.Minute

// LoginRateLimiter guards POST /api/v1/auth/login across IP and tenant:email dimensions.
type LoginRateLimiter interface {
	IsBlocked(ctx context.Context, ip, tenantID, email string) (bool, error)
	RecordFailure(ctx context.Context, ip, tenantID, email string) error
	Reset(ctx context.Context, ip, tenantID, email string) error
}

// InMemoryLoginRateLimiter is a thread-safe sliding-window limiter for tests and dev mode.
type InMemoryLoginRateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	now         func() time.Time
	buckets     map[string][]time.Time
}

// NewInMemoryLoginRateLimiter creates an InMemoryLoginRateLimiter.
func NewInMemoryLoginRateLimiter(maxFailures int, window time.Duration) *InMemoryLoginRateLimiter {
	if maxFailures <= 0 {
		maxFailures = DefaultLoginMaxFailures
	}
	if window <= 0 {
		window = DefaultLoginWindow
	}
	return &InMemoryLoginRateLimiter{
		maxFailures: maxFailures,
		window:      window,
		now:         func() time.Time { return time.Now().UTC() },
		buckets:     make(map[string][]time.Time),
	}
}

func rateLimitKeys(ip, tenantID, email string) []string {
	var keys []string
	if cleanIP := strings.TrimSpace(ip); cleanIP != "" {
		keys = append(keys, "fde:rl:login:ip:"+cleanIP)
	}
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if cleanEmail != "" {
		tid := strings.TrimSpace(tenantID)
		if tid == "" {
			tid = "default"
		}
		keys = append(keys, "fde:rl:login:acct:"+tid+":"+cleanEmail)
	}
	return keys
}

func (l *InMemoryLoginRateLimiter) IsBlocked(_ context.Context, ip, tenantID, email string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.now().Add(-l.window)
	for _, k := range rateLimitKeys(ip, tenantID, email) {
		valid := filterTimesAfter(l.buckets[k], cutoff)
		l.buckets[k] = valid
		if len(valid) >= l.maxFailures {
			return true, nil
		}
	}
	return false, nil
}

func (l *InMemoryLoginRateLimiter) RecordFailure(_ context.Context, ip, tenantID, email string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	for _, k := range rateLimitKeys(ip, tenantID, email) {
		l.buckets[k] = append(filterTimesAfter(l.buckets[k], cutoff), now)
	}
	return nil
}

func (l *InMemoryLoginRateLimiter) Reset(_ context.Context, ip, tenantID, email string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range rateLimitKeys(ip, tenantID, email) {
		delete(l.buckets, k)
	}
	return nil
}

func filterTimesAfter(ts []time.Time, cutoff time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

// RedisLoginRateLimiter tracks failed login counts in Redis with automatic TTL expiration.
type RedisLoginRateLimiter struct {
	client      redis.UniversalClient
	maxFailures int64
	window      time.Duration
}

// NewRedisLoginRateLimiter constructs a Redis-backed LoginRateLimiter.
func NewRedisLoginRateLimiter(client redis.UniversalClient, maxFailures int, window time.Duration) *RedisLoginRateLimiter {
	if maxFailures <= 0 {
		maxFailures = DefaultLoginMaxFailures
	}
	if window <= 0 {
		window = DefaultLoginWindow
	}
	return &RedisLoginRateLimiter{
		client:      client,
		maxFailures: int64(maxFailures),
		window:      window,
	}
}

func (l *RedisLoginRateLimiter) IsBlocked(ctx context.Context, ip, tenantID, email string) (bool, error) {
	for _, k := range rateLimitKeys(ip, tenantID, email) {
		n, err := l.client.Get(ctx, k).Int64()
		if err == redis.Nil {
			continue
		}
		if err != nil {
			return false, err
		}
		if n >= l.maxFailures {
			return true, nil
		}
	}
	return false, nil
}

func (l *RedisLoginRateLimiter) RecordFailure(ctx context.Context, ip, tenantID, email string) error {
	for _, k := range rateLimitKeys(ip, tenantID, email) {
		n, err := l.client.Incr(ctx, k).Result()
		if err != nil {
			return err
		}
		if n == 1 {
			_ = l.client.Expire(ctx, k, l.window).Err()
		}
	}
	return nil
}

func (l *RedisLoginRateLimiter) Reset(ctx context.Context, ip, tenantID, email string) error {
	keys := rateLimitKeys(ip, tenantID, email)
	if len(keys) == 0 {
		return nil
	}
	return l.client.Del(ctx, keys...).Err()
}
