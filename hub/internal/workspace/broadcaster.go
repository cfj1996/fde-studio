package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// EventTypeSnapshot delivers a full workspace snapshot (initial open or reconnect catch-up).
	EventTypeSnapshot = "snapshot"
	// EventTypeStateUpdated delivers an atomic state transition or undo update.
	EventTypeStateUpdated = "state_updated"
	// EventTypeFocusChanged delivers a multi-tab isActive focus update.
	EventTypeFocusChanged = "focus_changed"
	// EventTypeArchived notifies clients that the workspace was archived.
	EventTypeArchived = "archived"

	defaultSubscriberBuffer = 32
	defaultPubSubPrefix     = "fde:ws:events"
)

// StateEvent is broadcast over WebSocket / SSE and cross-replica Pub/Sub on every workspace state transition.
type StateEvent struct {
	Type        string     `json:"type"`
	WorkspaceID string     `json:"workspace_id"`
	Namespace   string     `json:"namespace,omitempty"`
	Version     int64      `json:"version"`
	ActorKind   string     `json:"actor_kind,omitempty"`
	ActionID    string     `json:"action_id,omitempty"`
	Workspace   *Workspace `json:"workspace,omitempty"`
	Timestamp   time.Time  `json:"timestamp"`
}

// EventBroadcaster fans out StateEvents to live WebSocket/SSE subscribers (single-node or multi-replica HA).
type EventBroadcaster interface {
	Publish(ctx context.Context, event StateEvent) error
	Subscribe(workspaceID string) (<-chan StateEvent, func())
	Close() error
}

// InMemoryBroadcaster fans out StateEvents within a single process using non-blocking buffered channels.
type InMemoryBroadcaster struct {
	mu     sync.RWMutex
	nextID uint64
	subs   map[string]map[uint64]chan StateEvent
	closed bool
}

// NewInMemoryBroadcaster creates an InMemoryBroadcaster.
func NewInMemoryBroadcaster() *InMemoryBroadcaster {
	return &InMemoryBroadcaster{
		subs: make(map[string]map[uint64]chan StateEvent),
	}
}

func (b *InMemoryBroadcaster) Publish(_ context.Context, event StateEvent) error {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return nil
	}
	wsSubs := b.subs[event.WorkspaceID]
	for _, ch := range wsSubs {
		evCopy := cloneStateEvent(event)
		select {
		case ch <- evCopy:
		default:
			// Slow consumer: drop oldest buffered event to avoid blocking writers.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- evCopy:
			default:
			}
		}
	}
	return nil
}

func (b *InMemoryBroadcaster) Subscribe(workspaceID string) (<-chan StateEvent, func()) {
	ch := make(chan StateEvent, defaultSubscriberBuffer)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	b.nextID++
	id := b.nextID
	if b.subs[workspaceID] == nil {
		b.subs[workspaceID] = make(map[uint64]chan StateEvent)
	}
	b.subs[workspaceID][id] = ch
	b.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			b.mu.Lock()
			if wsSubs, ok := b.subs[workspaceID]; ok {
				if c, exists := wsSubs[id]; exists {
					delete(wsSubs, id)
					close(c)
				}
				if len(wsSubs) == 0 {
					delete(b.subs, workspaceID)
				}
			}
			b.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

func (b *InMemoryBroadcaster) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	for wsID, wsSubs := range b.subs {
		for id, ch := range wsSubs {
			close(ch)
			delete(wsSubs, id)
		}
		delete(b.subs, wsID)
	}
	return nil
}

// PubSubTransport abstracts Redis Pub/Sub operations for production Redis and deterministic unit testing.
type PubSubTransport interface {
	Publish(ctx context.Context, channel string, payload []byte) error
	Subscribe(ctx context.Context, channel string) (<-chan []byte, func() error, error)
}

type goRedisPubSubTransport struct {
	client redis.UniversalClient
}

func (t *goRedisPubSubTransport) Publish(ctx context.Context, channel string, payload []byte) error {
	return t.client.Publish(ctx, channel, payload).Err()
}

func (t *goRedisPubSubTransport) Subscribe(ctx context.Context, channel string) (<-chan []byte, func() error, error) {
	ps := t.client.Subscribe(ctx, channel)
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, nil, err
	}
	out := make(chan []byte, defaultSubscriberBuffer)
	go func() {
		defer close(out)
		for msg := range ps.Channel() {
			if msg == nil {
				continue
			}
			out <- []byte(msg.Payload)
		}
	}()
	return out, ps.Close, nil
}

// RedisPubSubBroadcaster enables multi-replica HA WS/SSE fan-out via Redis Pub/Sub (spec §6.8).
// Events written on Hub instance A are published to fde:ws:events:<workspaceID> and fanned out
// to subscribers connected on Hub instance B.
type RedisPubSubBroadcaster struct {
	transport PubSubTransport
	prefix    string
	local     *InMemoryBroadcaster

	mu          sync.Mutex
	activeChans map[string]*redisChannelSub
	closed      bool
}

type redisChannelSub struct {
	refCount int
	cancel   context.CancelFunc
	closeSub func() error
	done     chan struct{}
}

// NewRedisPubSubBroadcaster constructs a production Redis Pub/Sub broadcaster backed by go-redis.
func NewRedisPubSubBroadcaster(client redis.UniversalClient, prefix string) *RedisPubSubBroadcaster {
	return NewRedisPubSubBroadcasterWithTransport(&goRedisPubSubTransport{client: client}, prefix)
}

// NewRedisPubSubBroadcasterWithTransport constructs a RedisPubSubBroadcaster with a custom PubSubTransport
// (useful for multi-replica contract tests without an external Redis server).
func NewRedisPubSubBroadcasterWithTransport(transport PubSubTransport, prefix string) *RedisPubSubBroadcaster {
	if prefix == "" {
		prefix = defaultPubSubPrefix
	}
	return &RedisPubSubBroadcaster{
		transport:   transport,
		prefix:      prefix,
		local:       NewInMemoryBroadcaster(),
		activeChans: make(map[string]*redisChannelSub),
	}
}

// EventChannel returns the Redis Pub/Sub channel name for a workspace.
func (b *RedisPubSubBroadcaster) EventChannel(workspaceID string) string {
	return b.prefix + ":" + workspaceID
}

func (b *RedisPubSubBroadcaster) Publish(ctx context.Context, event StateEvent) error {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("workspace: marshal pubsub event: %w", err)
	}
	if err := b.transport.Publish(ctx, b.EventChannel(event.WorkspaceID), payload); err != nil {
		return fmt.Errorf("workspace: redis publish: %w", err)
	}
	return nil
}

func (b *RedisPubSubBroadcaster) Subscribe(workspaceID string) (<-chan StateEvent, func()) {
	ch, localUnsub := b.local.Subscribe(workspaceID)

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		localUnsub()
		return ch, func() {}
	}
	entry, exists := b.activeChans[workspaceID]
	if exists {
		entry.refCount++
		b.mu.Unlock()
	} else {
		subCtx, cancel := context.WithCancel(context.Background())
		msgCh, closeSub, err := b.transport.Subscribe(subCtx, b.EventChannel(workspaceID))
		if err != nil {
			cancel()
			b.mu.Unlock()
			localUnsub()
			return ch, func() {}
		}
		entry = &redisChannelSub{
			refCount: 1,
			cancel:   cancel,
			closeSub: closeSub,
			done:     make(chan struct{}),
		}
		b.activeChans[workspaceID] = entry
		b.mu.Unlock()

		go func() {
			defer close(entry.done)
			for {
				select {
				case <-subCtx.Done():
					return
				case raw, ok := <-msgCh:
					if !ok {
						return
					}
					var ev StateEvent
					if err := json.Unmarshal(raw, &ev); err != nil {
						continue
					}
					_ = b.local.Publish(context.Background(), ev)
				}
			}
		}()
	}

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			localUnsub()
			b.mu.Lock()
			e, ok := b.activeChans[workspaceID]
			if !ok {
				b.mu.Unlock()
				return
			}
			e.refCount--
			if e.refCount > 0 {
				b.mu.Unlock()
				return
			}
			delete(b.activeChans, workspaceID)
			b.mu.Unlock()

			e.cancel()
			if e.closeSub != nil {
				_ = e.closeSub()
			}
			<-e.done
		})
	}
	return ch, unsubscribe
}

func (b *RedisPubSubBroadcaster) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	entries := make([]*redisChannelSub, 0, len(b.activeChans))
	for k, e := range b.activeChans {
		entries = append(entries, e)
		delete(b.activeChans, k)
	}
	b.mu.Unlock()

	for _, e := range entries {
		e.cancel()
		if e.closeSub != nil {
			_ = e.closeSub()
		}
		<-e.done
	}
	return b.local.Close()
}

func cloneStateEvent(ev StateEvent) StateEvent {
	cp := ev
	cp.Workspace = cloneWorkspace(ev.Workspace)
	return cp
}
