package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// MemoryAuditSink is an in-memory concurrency-safe AuditSink for unit tests and local Studio runs.
type MemoryAuditSink struct {
	mu     sync.Mutex
	events []AuditEvent
}

// NewMemoryAuditSink constructs an empty concurrency-safe MemoryAuditSink.
func NewMemoryAuditSink() *MemoryAuditSink {
	return &MemoryAuditSink{}
}

// Record stores a deep-cloned copy of ev so later caller mutations cannot alter recorded history.
func (s *MemoryAuditSink) Record(ctx context.Context, ev AuditEvent) error {
	if s == nil {
		return errors.New("engine: memory audit sink is nil")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, cloneAuditEvent(ev))
	return nil
}

// Events returns a deep-cloned snapshot of all recorded audit events in insertion order.
func (s *MemoryAuditSink) Events() []AuditEvent {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AuditEvent, len(s.events))
	for i, ev := range s.events {
		out[i] = cloneAuditEvent(ev)
	}
	return out
}

func cloneAuditEvent(ev AuditEvent) AuditEvent {
	cp := ev
	if ev.SanitizedInput != nil {
		cp.SanitizedInput = deepCloneMap(ev.SanitizedInput)
	}
	if ev.ReadbackVerified != nil {
		v := *ev.ReadbackVerified
		cp.ReadbackVerified = &v
	}
	return cp
}

// sanitizeAuditInput redacts confidential/pii fields (both domain and wire keys) as "***"
// and folds opaque_to_llm fields as "[opaque: N bytes]" without mutating input.
func sanitizeAuditInput(p *bizpack.Pack, input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	pol := buildDLPPolicy(p, "", nil)
	return redactMap(input, pol, 0, make(map[uintptr]bool))
}

// recordWriteIntent enforces two-phase fail-closed auditing before any write request is issued.
func recordWriteIntent(ctx context.Context, sink AuditSink, ev AuditEvent) error {
	if sink == nil {
		return errors.New("engine: audit sink is required for write operations")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev.Kind = AuditWriteIntent
	ev.Status = "intent"
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if err := sink.Record(ctx, ev); err != nil {
		return fmt.Errorf("engine: write_intent audit failed (fail-closed): %w", err)
	}
	return nil
}

func recordWriteResult(ctx context.Context, sink AuditSink, ev AuditEvent) error {
	if sink == nil {
		return errors.New("engine: audit sink is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev.Kind = AuditWriteResult
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	return sink.Record(ctx, ev)
}

func recordReadback(ctx context.Context, sink AuditSink, ev AuditEvent) error {
	if sink == nil {
		return errors.New("engine: audit sink is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev.Kind = AuditReadback
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	return sink.Record(ctx, ev)
}
