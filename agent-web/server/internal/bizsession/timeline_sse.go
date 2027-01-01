package bizsession

import (
	"context"
	"strings"
	"sync"
	"time"
)

const (
	defaultTimelineRunTTL    = 15 * time.Minute
	maxTimelineRunsInMemory  = 2048
	maxRunRingEvents         = 256
	thinkingCoalesceInterval = 200 * time.Millisecond
	idempotencyKeyTTL        = 10 * time.Minute
)

type timelineRunRecord struct {
	mu           sync.Mutex
	runID        string
	timelineID   string
	tenantID     string
	userID       string
	userMsgSeq   int64
	status       string // "running" | "completed" | "canceled" | "failed"
	cancelable   bool
	cancelFn     context.CancelFunc
	nextEventID  int64
	events       []TimelineSSEEvent
	pendingThink strings.Builder
	notifyCh     chan struct{}
	done         bool
	finishedAt   time.Time
}

type idempotencyEntry struct {
	resp      StartTimelineRunResponse
	expiresAt time.Time
}

// TimelineRunHub coordinates distributed-ready SSE streaming runs with:
// - strict (tenant_id, user_id) Fail-Closed ownership checks
// - 200ms thinking delta aggregation strictly off PostgreSQL
// - bounded ring buffer for Last-Event-ID replay
// - cancellation with commit-phase refusal
// - Idempotency-Key deduplication and TTL eviction
type TimelineRunHub struct {
	mu          sync.RWMutex
	runs        map[string]*timelineRunRecord
	idempotency map[string]idempotencyEntry
	ttl         time.Duration
	now         func() time.Time
}

// NewTimelineRunHub creates a TimelineRunHub with bounded TTL eviction.
func NewTimelineRunHub(now func() time.Time) *TimelineRunHub {
	if now == nil {
		now = time.Now
	}
	return &TimelineRunHub{
		runs:        make(map[string]*timelineRunRecord),
		idempotency: make(map[string]idempotencyEntry),
		ttl:         defaultTimelineRunTTL,
		now:         now,
	}
}

func (h *TimelineRunHub) CheckIdempotency(tenantID, userID, key string) (StartTimelineRunResponse, bool) {
	k := strings.TrimSpace(key)
	if k == "" {
		return StartTimelineRunResponse{}, false
	}
	full := timelineOwnerKey(tenantID, userID) + "\x00" + k
	now := h.now().UTC()
	h.mu.RLock()
	entry, ok := h.idempotency[full]
	h.mu.RUnlock()
	if !ok || !now.Before(entry.expiresAt) {
		return StartTimelineRunResponse{}, false
	}
	return entry.resp, true
}

func (h *TimelineRunHub) RecordIdempotency(tenantID, userID, key string, resp StartTimelineRunResponse) {
	k := strings.TrimSpace(key)
	if k == "" {
		return
	}
	full := timelineOwnerKey(tenantID, userID) + "\x00" + k
	now := h.now().UTC()
	h.mu.Lock()
	if len(h.idempotency) > 4096 {
		for ek, ev := range h.idempotency {
			if !now.Before(ev.expiresAt) {
				delete(h.idempotency, ek)
			}
		}
	}
	h.idempotency[full] = idempotencyEntry{resp: resp, expiresAt: now.Add(idempotencyKeyTTL)}
	h.mu.Unlock()
}

func (h *TimelineRunHub) Register(timelineID, tenantID, userID string, userMsgSeq int64, cancelFn context.CancelFunc) *timelineRunRecord {
	rec := &timelineRunRecord{
		runID:      newID("trun"),
		timelineID: timelineID,
		tenantID:   strings.TrimSpace(tenantID),
		userID:     strings.TrimSpace(userID),
		userMsgSeq: userMsgSeq,
		status:     "running",
		cancelable: true,
		cancelFn:   cancelFn,
		notifyCh:   make(chan struct{}),
	}
	h.mu.Lock()
	h.cleanupExpiredLocked(h.now().UTC())
	h.runs[rec.runID] = rec
	h.mu.Unlock()
	return rec
}

func (h *TimelineRunHub) SetCancelable(runID string, cancelable bool) {
	h.mu.RLock()
	rec, ok := h.runs[runID]
	h.mu.RUnlock()
	if !ok {
		return
	}
	rec.mu.Lock()
	rec.cancelable = cancelable
	rec.mu.Unlock()
}

// Cancel aborts an active run if owned by caller and currently cancelable.
// Returns ErrCancelForbiddenDuringCommit if final write confirmation is executing.
func (h *TimelineRunHub) Cancel(caller CallerIdentity, runID string) (string, error) {
	rec, err := h.lookupOwned(caller, runID)
	if err != nil {
		return "", err
	}
	rec.mu.Lock()
	if rec.done {
		st := rec.status
		rec.mu.Unlock()
		return st, nil
	}
	if !rec.cancelable {
		rec.mu.Unlock()
		return "", ErrCancelForbiddenDuringCommit
	}
	cancelFn := rec.cancelFn
	rec.status = "canceled"
	rec.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	return "canceled", nil
}

// Subscribe streams events with ID > lastEventID strictly for the owning (tenant_id, user_id).
// Fail-Closed: returns ErrNotFound if runID is unknown, ErrForbidden if owned by another user/tenant.
func (h *TimelineRunHub) Subscribe(ctx context.Context, caller CallerIdentity, runID string, lastEventID int64) (<-chan TimelineSSEEvent, error) {
	rec, err := h.lookupOwned(caller, runID)
	if err != nil {
		return nil, err
	}
	out := make(chan TimelineSSEEvent, 32)
	go func() {
		defer close(out)
		cursor := lastEventID
		for {
			rec.mu.Lock()
			var batch []TimelineSSEEvent
			for _, evt := range rec.events {
				if evt.ID > cursor {
					batch = append(batch, evt)
				}
			}
			done := rec.done
			waitCh := rec.notifyCh
			rec.mu.Unlock()

			for _, evt := range batch {
				select {
				case out <- evt:
					cursor = evt.ID
				case <-ctx.Done():
					return
				}
			}
			if done {
				return
			}
			select {
			case <-waitCh:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func (h *TimelineRunHub) lookupOwned(caller CallerIdentity, runID string) (*timelineRunRecord, error) {
	uid, tid := strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	if uid == "" || tid == "" {
		return nil, ErrUnauthorized
	}
	h.mu.RLock()
	rec, ok := h.runs[strings.TrimSpace(runID)]
	h.mu.RUnlock()
	if !ok || rec == nil {
		return nil, ErrNotFound
	}
	if rec.userID != uid || rec.tenantID != tid {
		return nil, ErrForbidden
	}
	return rec, nil
}

func (h *TimelineRunHub) cleanupExpiredLocked(now time.Time) {
	for id, rec := range h.runs {
		rec.mu.Lock()
		expired := rec.done && !rec.finishedAt.IsZero() && now.Sub(rec.finishedAt) >= h.ttl
		rec.mu.Unlock()
		if expired {
			delete(h.runs, id)
		}
	}
	if len(h.runs) < maxTimelineRunsInMemory {
		return
	}
	for id, rec := range h.runs {
		rec.mu.Lock()
		done := rec.done
		rec.mu.Unlock()
		if done {
			delete(h.runs, id)
			if len(h.runs) < maxTimelineRunsInMemory/2 {
				break
			}
		}
	}
}

func (r *timelineRunRecord) appendThinking(delta string) {
	if delta == "" {
		return
	}
	r.mu.Lock()
	r.pendingThink.WriteString(delta)
	r.mu.Unlock()
}

func (r *timelineRunRecord) flushThinking(now time.Time) {
	r.mu.Lock()
	if r.pendingThink.Len() == 0 {
		r.mu.Unlock()
		return
	}
	chunk := r.pendingThink.String()
	r.pendingThink.Reset()
	r.emitLocked(TimelineSSEEvent{
		RunID: r.runID,
		Type:  "thinking",
		Delta: chunk,
		TS:    now.UTC().Format(time.RFC3339),
	})
	r.mu.Unlock()
}

func (r *timelineRunRecord) emit(evt TimelineSSEEvent, now time.Time) {
	r.mu.Lock()
	if r.pendingThink.Len() > 0 && evt.Type != "thinking" {
		chunk := r.pendingThink.String()
		r.pendingThink.Reset()
		r.emitLocked(TimelineSSEEvent{
			RunID: r.runID,
			Type:  "thinking",
			Delta: chunk,
			TS:    now.UTC().Format(time.RFC3339),
		})
	}
	if evt.TS == "" {
		evt.TS = now.UTC().Format(time.RFC3339)
	}
	evt.RunID = r.runID
	r.emitLocked(evt)
	r.mu.Unlock()
}

func (r *timelineRunRecord) emitLocked(evt TimelineSSEEvent) {
	r.nextEventID++
	evt.ID = r.nextEventID
	r.events = append(r.events, evt)
	if len(r.events) > maxRunRingEvents {
		r.events = r.events[len(r.events)-maxRunRingEvents:]
	}
	close(r.notifyCh)
	r.notifyCh = make(chan struct{})
}

func (r *timelineRunRecord) finish(status string, now time.Time) {
	r.mu.Lock()
	if !r.done {
		if r.pendingThink.Len() > 0 {
			chunk := r.pendingThink.String()
			r.pendingThink.Reset()
			r.emitLocked(TimelineSSEEvent{
				RunID: r.runID,
				Type:  "thinking",
				Delta: chunk,
				TS:    now.UTC().Format(time.RFC3339),
			})
		}
		r.done = true
		r.status = status
		r.finishedAt = now.UTC()
		close(r.notifyCh)
	}
	r.mu.Unlock()
}
