package bizsession

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// TimelineRepo persists the stateless single-session timeline header and append-only message log.
type TimelineRepo interface {
	GetOrCreateTimeline(ctx context.Context, tenantID, userID string) (*EmployeeTimeline, error)
	UpdateTimelineCAS(ctx context.Context, tl *EmployeeTimeline) error
	AppendMessage(ctx context.Context, msg *TimelineMessage) (*TimelineMessage, error)
	ListMessages(ctx context.Context, timelineID string, beforeSeq, afterSeq int64, limit int) (msgs []TimelineMessage, hasMore bool, latestSeq int64, err error)
	ListContextMessages(ctx context.Context, timelineID string, afterSeq int64, maxTurns int) ([]TimelineMessage, error)
}

// MemoryTimelineRepo is a concurrency-safe in-memory TimelineRepo for unit tests and local dev.
type MemoryTimelineRepo struct {
	mu           sync.RWMutex
	timelines    map[string]*EmployeeTimeline // timeline_id -> header
	byTenantUser map[string]string            // tenant\x00user -> timeline_id
	messages     map[string][]TimelineMessage // timeline_id -> append-only ordered by seq
	now          func() time.Time
}

var _ TimelineRepo = (*MemoryTimelineRepo)(nil)

// NewMemoryTimelineRepo constructs an in-memory TimelineRepo.
func NewMemoryTimelineRepo(now func() time.Time) *MemoryTimelineRepo {
	if now == nil {
		now = time.Now
	}
	return &MemoryTimelineRepo{
		timelines:    make(map[string]*EmployeeTimeline),
		byTenantUser: make(map[string]string),
		messages:     make(map[string][]TimelineMessage),
		now:          now,
	}
}

func timelineOwnerKey(tenantID, userID string) string {
	return strings.TrimSpace(tenantID) + "\x00" + strings.TrimSpace(userID)
}

func (m *MemoryTimelineRepo) GetOrCreateTimeline(_ context.Context, tenantID, userID string) (*EmployeeTimeline, error) {
	tid, uid := strings.TrimSpace(tenantID), strings.TrimSpace(userID)
	if tid == "" || uid == "" {
		return nil, ErrUnauthorized
	}
	key := timelineOwnerKey(tid, uid)

	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.byTenantUser[key]; ok {
		if tl, exists := m.timelines[id]; exists {
			return cloneTimeline(tl), nil
		}
	}
	tl := &EmployeeTimeline{
		TimelineID:  newID("tl"),
		TenantID:    tid,
		UserID:      uid,
		FocusByPack: map[string]*FocusItem{},
		Version:     1,
		UpdatedAt:   m.now().UTC(),
	}
	m.timelines[tl.TimelineID] = tl
	m.byTenantUser[key] = tl.TimelineID
	return cloneTimeline(tl), nil
}

func (m *MemoryTimelineRepo) UpdateTimelineCAS(_ context.Context, tl *EmployeeTimeline) error {
	if tl == nil || strings.TrimSpace(tl.TimelineID) == "" {
		return fmt.Errorf("%w: timeline_id is required", ErrBadRequest)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.timelines[tl.TimelineID]
	if !ok {
		return ErrNotFound
	}
	if cur.Version != tl.Version {
		return ErrSessionConflict
	}
	next := cloneTimeline(tl)
	next.Version = cur.Version + 1
	next.UpdatedAt = m.now().UTC()
	m.timelines[tl.TimelineID] = next
	tl.Version = next.Version
	tl.UpdatedAt = next.UpdatedAt
	return nil
}

func (m *MemoryTimelineRepo) AppendMessage(_ context.Context, msg *TimelineMessage) (*TimelineMessage, error) {
	if msg == nil || strings.TrimSpace(msg.TimelineID) == "" {
		return nil, fmt.Errorf("%w: timeline_id is required", ErrBadRequest)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.timelines[msg.TimelineID]; !ok {
		return nil, ErrNotFound
	}
	list := m.messages[msg.TimelineID]
	nextSeq := int64(len(list)) + 1
	if len(list) > 0 && list[len(list)-1].Seq >= nextSeq {
		nextSeq = list[len(list)-1].Seq + 1
	}
	cp := cloneTimelineMessage(*msg)
	cp.Seq = nextSeq
	if strings.TrimSpace(cp.MsgID) == "" {
		cp.MsgID = newID("msg")
	}
	if strings.TrimSpace(cp.OriginChannel) == "" {
		cp.OriginChannel = "web"
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = m.now().UTC()
	}
	if cp.Payload == nil {
		cp.Payload = map[string]any{}
	}
	m.messages[msg.TimelineID] = append(list, cp)
	saved := cloneTimelineMessage(cp)
	return &saved, nil
}

func (m *MemoryTimelineRepo) ListMessages(_ context.Context, timelineID string, beforeSeq, afterSeq int64, limit int) ([]TimelineMessage, bool, int64, error) {
	limit = normalizeTimelineLimit(limit)
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.messages[strings.TrimSpace(timelineID)]
	var latestSeq int64
	if len(list) > 0 {
		latestSeq = list[len(list)-1].Seq
	}
	if afterSeq > 0 {
		var out []TimelineMessage
		for _, item := range list {
			if item.Seq > afterSeq {
				out = append(out, cloneTimelineMessage(item))
				if len(out) > limit {
					return out[:limit], true, latestSeq, nil
				}
			}
		}
		if out == nil {
			out = []TimelineMessage{}
		}
		return out, false, latestSeq, nil
	}

	var filtered []TimelineMessage
	for _, item := range list {
		if beforeSeq > 0 && item.Seq >= beforeSeq {
			continue
		}
		filtered = append(filtered, item)
	}
	hasMore := false
	if len(filtered) > limit {
		hasMore = true
		filtered = filtered[len(filtered)-limit:]
	}
	out := make([]TimelineMessage, len(filtered))
	for i, item := range filtered {
		out[i] = cloneTimelineMessage(item)
	}
	return out, hasMore, latestSeq, nil
}

func (m *MemoryTimelineRepo) ListContextMessages(_ context.Context, timelineID string, afterSeq int64, maxTurns int) ([]TimelineMessage, error) {
	if maxTurns <= 0 || maxTurns > MaxLLMContextTurns {
		maxTurns = MaxLLMContextTurns
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.messages[strings.TrimSpace(timelineID)]
	var filtered []TimelineMessage
	for _, item := range list {
		if item.Seq > afterSeq && item.Kind != KindTopicBoundary {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) > maxTurns {
		filtered = filtered[len(filtered)-maxTurns:]
	}
	out := make([]TimelineMessage, len(filtered))
	for i, item := range filtered {
		out[i] = cloneTimelineMessage(item)
	}
	return out, nil
}

func normalizeTimelineLimit(limit int) int {
	if limit <= 0 {
		return DefaultTimelinePageLimit
	}
	if limit > MaxTimelinePageLimit {
		return MaxTimelinePageLimit
	}
	return limit
}
