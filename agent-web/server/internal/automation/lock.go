package automation

import (
	"context"
	"sync"
	"time"
)

// DefaultLockTTL is the default distributed lock duration preventing duplicate multi-replica runs.
const DefaultLockTTL = 10 * time.Minute

// AutomationLockStore coordinates multi-replica agent-web instances so only one replica executes
// a given (automation_id, time_slot).
type AutomationLockStore interface {
	Acquire(ctx context.Context, automationID, timeSlot string, ttl time.Duration) (bool, error)
}

// LockKey returns the canonical deduplication lock key for (automationID, timeSlot).
func LockKey(automationID, timeSlot string) string {
	return "agent:auto:lock:" + automationID + ":" + timeSlot
}

// InMemoryLockStore is a concurrency-safe AutomationLockStore for tests and single-node dev deployments.
type InMemoryLockStore struct {
	mu    sync.Mutex
	locks map[string]time.Time
	now   func() time.Time
}

// NewInMemoryLockStore creates an InMemoryLockStore using time.Now.
func NewInMemoryLockStore() *InMemoryLockStore {
	return NewInMemoryLockStoreWithClock(time.Now)
}

// NewInMemoryLockStoreWithClock creates an InMemoryLockStore with a custom clock for deterministic tests.
func NewInMemoryLockStoreWithClock(now func() time.Time) *InMemoryLockStore {
	if now == nil {
		now = time.Now
	}
	return &InMemoryLockStore{
		locks: make(map[string]time.Time),
		now:   now,
	}
}

// Acquire atomically claims (automationID, timeSlot) if not already held by another replica.
func (s *InMemoryLockStore) Acquire(_ context.Context, automationID, timeSlot string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = DefaultLockTTL
	}
	key := LockKey(automationID, timeSlot)
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if exp, ok := s.locks[key]; ok && now.Before(exp) {
		return false, nil
	}
	s.locks[key] = now.Add(ttl)

	if len(s.locks) > 1024 {
		for k, exp := range s.locks {
			if !now.Before(exp) {
				delete(s.locks, k)
			}
		}
	}
	return true, nil
}
