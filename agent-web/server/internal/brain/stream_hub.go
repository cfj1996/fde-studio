package brain

import (
	"context"
	"sync"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// RunResult holds the final output of a detached assistant run.
type RunResult struct {
	RunID            string                 `json:"run_id"`
	ThreadID         string                 `json:"thread_id"`
	ScopeKind        store.ThreadScopeKind  `json:"scope_kind"`
	WorkspaceID      string                 `json:"workspace_id,omitempty"`
	AssistantMessage *store.Message         `json:"assistant_message,omitempty"`
	ToolCalls        []store.ToolCallRecord `json:"tool_calls,omitempty"`
	Events           []store.StreamEvent    `json:"events,omitempty"`
}

// RunHandle represents a detached background assistant run that survives caller/browser disconnects.
type RunHandle struct {
	RunID       string
	ThreadID    string
	ScopeKind   store.ThreadScopeKind
	WorkspaceID string

	state *runState
	hub   *runHub
}

// Wait blocks until the detached run completes or caller ctx expires.
// Canceling ctx stops waiting WITHOUT canceling the underlying background generation.
func (h *RunHandle) Wait(ctx context.Context) (*RunResult, error) {
	if h == nil || h.state == nil {
		return nil, nil
	}
	select {
	case <-h.state.doneCh:
		h.state.mu.Lock()
		defer h.state.mu.Unlock()
		return h.state.result, h.state.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Subscribe replays missed events with ID > lastEventID and streams live events until completion.
// Canceling ctx unsubscribes WITHOUT canceling the underlying detached run.
func (h *RunHandle) Subscribe(ctx context.Context, lastEventID int64) (<-chan store.StreamEvent, error) {
	return h.hub.subscribe(ctx, h.RunID, lastEventID)
}

type runState struct {
	mu       sync.Mutex
	runID    string
	threadID string
	events   []store.StreamEvent
	notifyCh chan struct{}
	done     bool
	doneCh   chan struct{}
	result   *RunResult
	err      error
}

func newRunState(runID, threadID string) *runState {
	return &runState{
		runID:    runID,
		threadID: threadID,
		notifyCh: make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
}

func (r *runState) publish(evt store.StreamEvent) {
	r.mu.Lock()
	r.events = append(r.events, evt)
	close(r.notifyCh)
	r.notifyCh = make(chan struct{})
	r.mu.Unlock()
}

func (r *runState) finish(res *RunResult, err error) {
	r.mu.Lock()
	if !r.done {
		r.done = true
		r.result = res
		r.err = err
		close(r.notifyCh)
		close(r.doneCh)
	}
	r.mu.Unlock()
}

// runHub manages active and recently completed detached runs so SSE/IM clients can reconnect
// with Last-Event-ID without missing or duplicating events.
type runHub struct {
	mu    sync.RWMutex
	store store.Store
	runs  map[string]*runState
}

func newRunHub(st store.Store) *runHub {
	return &runHub{
		store: st,
		runs:  make(map[string]*runState),
	}
}

func (h *runHub) register(runID, threadID string) *runState {
	rs := newRunState(runID, threadID)
	h.mu.Lock()
	h.runs[runID] = rs
	h.mu.Unlock()
	return rs
}

func (h *runHub) get(runID string) (*runState, bool) {
	h.mu.RLock()
	rs, ok := h.runs[runID]
	h.mu.RUnlock()
	return rs, ok
}

func (h *runHub) subscribe(ctx context.Context, runID string, lastEventID int64) (<-chan store.StreamEvent, error) {
	rs, ok := h.get(runID)
	if !ok {
		// Fall back to persisted stream events in Store (e.g. after server restart).
		persisted, err := h.store.ListStreamEvents(ctx, runID, lastEventID)
		if err != nil {
			return nil, err
		}
		if len(persisted) == 0 {
			return nil, store.ErrNotFound
		}
		ch := make(chan store.StreamEvent, len(persisted))
		for _, e := range persisted {
			ch <- *e
		}
		close(ch)
		return ch, nil
	}

	out := make(chan store.StreamEvent, 32)
	go func() {
		defer close(out)
		cursorID := lastEventID
		for {
			rs.mu.Lock()
			var batch []store.StreamEvent
			for _, e := range rs.events {
				if e.ID > cursorID {
					batch = append(batch, e)
				}
			}
			done := rs.done
			waitCh := rs.notifyCh
			rs.mu.Unlock()

			for _, e := range batch {
				select {
				case out <- e:
					cursorID = e.ID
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
