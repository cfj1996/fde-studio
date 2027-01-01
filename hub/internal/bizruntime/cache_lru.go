package bizruntime

import (
	"container/list"
	"sync"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	defaultPackCacheMaxEntries = 128
	defaultPackCacheMaxBytes   = 256 * 1024 * 1024 // 256 MiB
)

type packCacheEntry struct {
	key       packCacheKey
	val       *cachedVerifiedPack
	sizeBytes int64
}

// packLRUCache is a concurrency-safe bounded LRU cache preventing unbounded OOM growth.
type packLRUCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	curBytes   int64
	ll         *list.List
	items      map[packCacheKey]*list.Element
}

func newPackLRUCache(maxEntries int, maxBytes int64) *packLRUCache {
	if maxEntries <= 0 {
		maxEntries = defaultPackCacheMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = defaultPackCacheMaxBytes
	}
	return &packLRUCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ll:         list.New(),
		items:      make(map[packCacheKey]*list.Element, maxEntries),
	}
}

func (c *packLRUCache) Get(key packCacheKey) (*cachedVerifiedPack, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*packCacheEntry).val, true
	}
	return nil, false
}

func (c *packLRUCache) Put(key packCacheKey, pack *bizpack.Pack, digests bizpack.Digests, sizeBytes int64) {
	if sizeBytes <= 0 {
		sizeBytes = 64 * 1024
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		ent := elem.Value.(*packCacheEntry)
		c.curBytes -= ent.sizeBytes
		ent.val = &cachedVerifiedPack{pack: pack, digests: digests}
		ent.sizeBytes = sizeBytes
		c.curBytes += sizeBytes
		c.evictLocked()
		return
	}
	ent := &packCacheEntry{
		key:       key,
		val:       &cachedVerifiedPack{pack: pack, digests: digests},
		sizeBytes: sizeBytes,
	}
	elem := c.ll.PushFront(ent)
	c.items[key] = elem
	c.curBytes += sizeBytes
	c.evictLocked()
}

func (c *packLRUCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Delete removes one exact cache entry if present.
func (c *packLRUCache) Delete(key packCacheKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		ent := elem.Value.(*packCacheEntry)
		delete(c.items, key)
		c.curBytes -= ent.sizeBytes
		c.ll.Remove(elem)
	}
}

// EvictVersion removes all cached entries matching (tenantID, packID, version) or matching bundleSHA256.
func (c *packLRUCache) EvictVersion(tenantID, packID, version, bundleSHA256 string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for k, elem := range c.items {
		if k.tenantID != tenantID || k.packID != packID {
			continue
		}
		if version != "" && k.version != version && (bundleSHA256 == "" || k.bundleSHA256 != bundleSHA256) {
			continue
		}
		ent := elem.Value.(*packCacheEntry)
		delete(c.items, k)
		c.curBytes -= ent.sizeBytes
		c.ll.Remove(elem)
		removed++
	}
	return removed
}

func (c *packLRUCache) evictLocked() {
	for c.ll.Len() > c.maxEntries || (c.curBytes > c.maxBytes && c.ll.Len() > 1) {
		back := c.ll.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*packCacheEntry)
		delete(c.items, ent.key)
		c.curBytes -= ent.sizeBytes
		c.ll.Remove(back)
	}
}

