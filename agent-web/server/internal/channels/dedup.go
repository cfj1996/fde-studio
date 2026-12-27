package channels

import (
	"strings"
	"sync"
	"time"
)

// DedupCache is a concurrency-safe TTL deduplication cache preventing duplicate inbound IM
// message processing across WebSocket reconnects and platform retries.
type DedupCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]time.Time
}

// NewDedupCache creates a thread-safe TTL deduplication cache.
func NewDedupCache(ttl time.Duration, now func() time.Time) *DedupCache {
	if ttl <= 0 {
		ttl = DefaultDedupTTL
	}
	if now == nil {
		now = time.Now
	}
	return &DedupCache{
		ttl:     ttl,
		now:     now,
		entries: make(map[string]time.Time),
	}
}

// SeenOrAdd returns true if key was already recorded and has not yet expired.
// Otherwise it stores key with the configured TTL and returns false.
// Empty keys are never deduplicated (returns false).
func (c *DedupCache) SeenOrAdd(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()

	if exp, ok := c.entries[key]; ok {
		if now.Before(exp) {
			return true
		}
		delete(c.entries, key)
	}

	// Opportunistically prune expired entries when the cache grows.
	if len(c.entries) >= 256 {
		for k, exp := range c.entries {
			if !now.Before(exp) {
				delete(c.entries, k)
			}
		}
	}

	c.entries[key] = now.Add(c.ttl)
	return false
}

// Contains reports whether key is currently present and unexpired.
func (c *DedupCache) Contains(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()

	exp, ok := c.entries[key]
	if !ok {
		return false
	}
	if !now.Before(exp) {
		delete(c.entries, key)
		return false
	}
	return true
}

// Len returns the number of unexpired entries currently tracked.
func (c *DedupCache) Len() int {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for k, exp := range c.entries {
		if now.Before(exp) {
			count++
		} else {
			delete(c.entries, k)
		}
	}
	return count
}

// Clear removes all cached keys.
func (c *DedupCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}
