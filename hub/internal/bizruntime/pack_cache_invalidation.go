package bizruntime

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	DefaultPackInvalidationChannel = "fde:bizruntime:pack_invalidation"

	InvalidationActionActivate = "activate"
	InvalidationActionRollback = "rollback"
	InvalidationActionRevoke   = "revoke"
)

// PackCacheInvalidationEvent is published across Hub pods when pack routing or revocation changes.
type PackCacheInvalidationEvent struct {
	TenantID     string    `json:"tenant_id"`
	PackID       string    `json:"pack_id"`
	Version      string    `json:"version"`
	BundleSHA256 string    `json:"bundle_sha256,omitempty"`
	Action       string    `json:"action"` // activate | rollback | revoke
	EmittedAt    time.Time `json:"emitted_at"`
}

// PackCacheInvalidator coordinates local LRU eviction and optional Redis Pub/Sub multi-pod fanout.
type PackCacheInvalidator struct {
	client  redis.UniversalClient
	channel string

	mu        sync.RWMutex
	callbacks []func(PackCacheInvalidationEvent)
}

// NewPackCacheInvalidator creates an invalidator backed by an optional Redis client.
// Passing nil client operates purely in local in-process mode.
func NewPackCacheInvalidator(client redis.UniversalClient, channel string) *PackCacheInvalidator {
	if channel == "" {
		channel = DefaultPackInvalidationChannel
	}
	return &PackCacheInvalidator{
		client:  client,
		channel: channel,
	}
}

// OnInvalidate registers a local eviction callback invoked on published and received events.
func (p *PackCacheInvalidator) OnInvalidate(fn func(PackCacheInvalidationEvent)) {
	if p == nil || fn == nil {
		return
	}
	p.mu.Lock()
	p.callbacks = append(p.callbacks, fn)
	p.mu.Unlock()
}

// Publish evicts locally registered caches and broadcasts the invalidation event over Redis Pub/Sub.
func (p *PackCacheInvalidator) Publish(ctx context.Context, ev PackCacheInvalidationEvent) error {
	if p == nil {
		return nil
	}
	if ev.EmittedAt.IsZero() {
		ev.EmittedAt = time.Now().UTC()
	}
	p.dispatchLocal(ev)
	if p.client == nil {
		return nil
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return p.client.Publish(ctx, p.channel, raw).Err()
}

// StartSubscriber subscribes to Redis Pub/Sub invalidation events until ctx is cancelled.
// Returns immediately when no Redis client is configured.
func (p *PackCacheInvalidator) StartSubscriber(ctx context.Context) error {
	if p == nil || p.client == nil {
		return nil
	}
	sub := p.client.Subscribe(ctx, p.channel)
	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		return err
	}
	ch := sub.Channel()
	go func() {
		defer sub.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				var ev PackCacheInvalidationEvent
				if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
					continue
				}
				p.dispatchLocal(ev)
			}
		}
	}()
	return nil
}

func (p *PackCacheInvalidator) dispatchLocal(ev PackCacheInvalidationEvent) {
	p.mu.RLock()
	cbs := append([]func(PackCacheInvalidationEvent){}, p.callbacks...)
	p.mu.RUnlock()
	for _, fn := range cbs {
		fn(ev)
	}
}
