package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store defines the persistence contract for agent_db, cleanly isolated from Enterprise Hub's hub_db.
type Store interface {
	// Threads: 1 rolling global thread per user + per-workspace isolated sub-threads keyed by (user_id, workspace_id).
	GetOrCreateGlobalThread(ctx context.Context, userID string) (*Thread, error)
	GetOrCreateWorkspaceThread(ctx context.Context, userID, workspaceID, domain, title string) (*Thread, error)
	GetThread(ctx context.Context, threadID string) (*Thread, error)
	ListThreads(ctx context.Context, userID string, scopeKind ThreadScopeKind) ([]*Thread, error)
	ArchiveWorkspaceThread(ctx context.Context, userID, workspaceID, summary string) (*Thread, error)

	// Messages persisted chronologically within a thread.
	AppendMessage(ctx context.Context, msg *Message) (*Message, error)
	ListMessages(ctx context.Context, threadID string, limit int) ([]*Message, error)

	// StreamEvents persisted with monotonic per-run IDs for SSE Last-Event-ID reconnect catch-up.
	AppendStreamEvent(ctx context.Context, evt *StreamEvent) (*StreamEvent, error)
	ListStreamEvents(ctx context.Context, runID string, afterEventID int64) ([]*StreamEvent, error)

	// UserMemories injected into a user's rolling global thread.
	SaveUserMemory(ctx context.Context, mem *UserMemory) (*UserMemory, error)
	ListUserMemories(ctx context.Context, userID string, limit int) ([]*UserMemory, error)
	DeleteUserMemory(ctx context.Context, userID, memoryID string) error

	// Cloud Scheduled Automations and execution runs.
	SaveAutomation(ctx context.Context, auto *Automation) (*Automation, error)
	GetAutomation(ctx context.Context, automationID string) (*Automation, error)
	ListAutomations(ctx context.Context, userID string) ([]*Automation, error)
	ListActiveAutomations(ctx context.Context) ([]*Automation, error)
	UpdateAutomationStatus(ctx context.Context, automationID string, status AutomationStatus, pauseReason string) (*Automation, error)
	SaveAutomationRun(ctx context.Context, run *AutomationRun) (*AutomationRun, error)
	ListAutomationRuns(ctx context.Context, automationID string, limit int) ([]*AutomationRun, error)

	// Triage Inbox items (drafts, approvals, automation briefings, anomaly alerts).
	CreateInboxItem(ctx context.Context, item *InboxItem) (*InboxItem, error)
	GetInboxItem(ctx context.Context, itemID string) (*InboxItem, error)
	ListInboxItems(ctx context.Context, userID string, status InboxItemStatus) ([]*InboxItem, error)
	UpdateInboxItemStatus(ctx context.Context, userID, itemID string, status InboxItemStatus) (*InboxItem, error)

	// Two-way long-connection IM channel configs (strictly wecom_ws | dingtalk_stream | feishu_ws).
	SaveIMChannelConfig(ctx context.Context, cfg *IMChannelConfig) (*IMChannelConfig, error)
	GetIMChannelConfig(ctx context.Context, configID string) (*IMChannelConfig, error)
	ListIMChannelConfigs(ctx context.Context, channelType IMChannelType, enabledOnly bool) ([]*IMChannelConfig, error)
	DeleteIMChannelConfig(ctx context.Context, configID string) error
}

// InMemoryStore is a concurrency-safe in-memory implementation of Store for tests and local dev.
type InMemoryStore struct {
	mu  sync.RWMutex
	now func() time.Time

	threads      map[string]*Thread
	globalIndex  map[string]string // userID -> threadID
	wsIndex      map[string]string // userID + "\x00" + workspaceID -> threadID
	messages     map[string][]*Message
	streamEvents map[string][]*StreamEvent
	streamSeq    map[string]int64
	memories     map[string]*UserMemory
	automations  map[string]*Automation
	runs         map[string][]*AutomationRun
	runSlots     map[string]string // automationID + "\x00" + timeSlot -> runID
	inbox        map[string]*InboxItem
	imConfigs    map[string]*IMChannelConfig
}

// NewInMemoryStore constructs a thread-safe InMemoryStore using time.Now.
func NewInMemoryStore() *InMemoryStore {
	return NewInMemoryStoreWithClock(time.Now)
}

// NewInMemoryStoreWithClock constructs a thread-safe InMemoryStore with a custom clock.
func NewInMemoryStoreWithClock(now func() time.Time) *InMemoryStore {
	if now == nil {
		now = time.Now
	}
	return &InMemoryStore{
		now:          now,
		threads:      make(map[string]*Thread),
		globalIndex:  make(map[string]string),
		wsIndex:      make(map[string]string),
		messages:     make(map[string][]*Message),
		streamEvents: make(map[string][]*StreamEvent),
		streamSeq:    make(map[string]int64),
		memories:     make(map[string]*UserMemory),
		automations:  make(map[string]*Automation),
		runs:         make(map[string][]*AutomationRun),
		runSlots:     make(map[string]string),
		inbox:        make(map[string]*InboxItem),
		imConfigs:    make(map[string]*IMChannelConfig),
	}
}

func workspaceThreadKey(userID, workspaceID string) string {
	return userID + "\x00" + workspaceID
}

func runSlotKey(automationID, timeSlot string) string {
	return automationID + "\x00" + timeSlot
}

// GetOrCreateGlobalThread returns the user's single rolling global assistant thread, creating it if absent.
func (s *InMemoryStore) GetOrCreateGlobalThread(_ context.Context, userID string) (*Thread, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if id, ok := s.globalIndex[userID]; ok {
		if t, exists := s.threads[id]; exists {
			return cloneThread(t), nil
		}
	}

	now := s.now().UTC()
	t := &Thread{
		ID:        newID("thr_global"),
		UserID:    userID,
		ScopeKind: ScopeGlobal,
		Title:     "Assistant",
		Status:    ThreadStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.threads[t.ID] = t
	s.globalIndex[userID] = t.ID
	return cloneThread(t), nil
}

// GetOrCreateWorkspaceThread returns the isolated sub-thread bound to (userID, workspaceID).
func (s *InMemoryStore) GetOrCreateWorkspaceThread(_ context.Context, userID, workspaceID, domain, title string) (*Thread, error) {
	userID = strings.TrimSpace(userID)
	workspaceID = strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" {
		return nil, fmt.Errorf("%w: user_id and workspace_id are required for workspace thread", ErrInvalidThreadScope)
	}

	key := workspaceThreadKey(userID, workspaceID)
	s.mu.Lock()
	defer s.mu.Unlock()

	if id, ok := s.wsIndex[key]; ok {
		if t, exists := s.threads[id]; exists {
			updated := false
			if strings.TrimSpace(domain) != "" && t.Domain == "" {
				t.Domain = strings.TrimSpace(domain)
				updated = true
			}
			if strings.TrimSpace(title) != "" && t.Title == "" {
				t.Title = strings.TrimSpace(title)
				updated = true
			}
			if updated {
				t.UpdatedAt = s.now().UTC()
			}
			return cloneThread(t), nil
		}
	}

	now := s.now().UTC()
	t := &Thread{
		ID:          newID("thr_ws"),
		UserID:      userID,
		ScopeKind:   ScopeWorkspace,
		WorkspaceID: workspaceID,
		Domain:      strings.TrimSpace(domain),
		Title:       strings.TrimSpace(title),
		Status:      ThreadStatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	s.threads[t.ID] = t
	s.wsIndex[key] = t.ID
	return cloneThread(t), nil
}

// GetThread fetches a thread by its ID.
func (s *InMemoryStore) GetThread(_ context.Context, threadID string) (*Thread, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	t, ok := s.threads[strings.TrimSpace(threadID)]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneThread(t), nil
}

// ListThreads lists threads belonging to userID, optionally filtered by scopeKind.
func (s *InMemoryStore) ListThreads(_ context.Context, userID string, scopeKind ThreadScopeKind) ([]*Thread, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*Thread, 0)
	for _, t := range s.threads {
		if t.UserID != userID {
			continue
		}
		if scopeKind != "" && t.ScopeKind != scopeKind {
			continue
		}
		out = append(out, cloneThread(t))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

// ArchiveWorkspaceThread marks a workspace sub-thread archived alongside its finalized business document.
func (s *InMemoryStore) ArchiveWorkspaceThread(_ context.Context, userID, workspaceID, summary string) (*Thread, error) {
	key := workspaceThreadKey(strings.TrimSpace(userID), strings.TrimSpace(workspaceID))
	s.mu.Lock()
	defer s.mu.Unlock()

	id, ok := s.wsIndex[key]
	if !ok {
		return nil, ErrNotFound
	}
	t, exists := s.threads[id]
	if !exists {
		return nil, ErrNotFound
	}
	t.Status = ThreadStatusArchived
	if strings.TrimSpace(summary) != "" {
		t.Summary = strings.TrimSpace(summary)
	}
	t.UpdatedAt = s.now().UTC()
	return cloneThread(t), nil
}

// AppendMessage appends a message to an existing thread and updates the thread's UpdatedAt timestamp.
func (s *InMemoryStore) AppendMessage(_ context.Context, msg *Message) (*Message, error) {
	if msg == nil || strings.TrimSpace(msg.ThreadID) == "" {
		return nil, fmt.Errorf("%w: thread_id is required", ErrInvalidArgument)
	}
	if msg.Role == "" {
		return nil, fmt.Errorf("%w: message role is required", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	t, ok := s.threads[msg.ThreadID]
	if !ok {
		return nil, ErrNotFound
	}

	cp := cloneMessage(msg)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("msg")
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = s.now().UTC()
	}
	if cp.Channel == "" {
		cp.Channel = "web"
	}

	s.messages[cp.ThreadID] = append(s.messages[cp.ThreadID], cp)
	t.UpdatedAt = cp.CreatedAt
	return cloneMessage(cp), nil
}

// ListMessages returns messages in chronological order (oldest first).
// If limit > 0, returns only the most recent `limit` messages in chronological order.
func (s *InMemoryStore) ListMessages(_ context.Context, threadID string, limit int) ([]*Message, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, fmt.Errorf("%w: thread_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.threads[threadID]; !ok {
		return nil, ErrNotFound
	}
	msgs := s.messages[threadID]
	start := 0
	if limit > 0 && len(msgs) > limit {
		start = len(msgs) - limit
	}
	out := make([]*Message, 0, len(msgs)-start)
	for _, m := range msgs[start:] {
		out = append(out, cloneMessage(m))
	}
	return out, nil
}

// AppendStreamEvent appends an event with a strictly monotonic per-run sequence ID starting at 1.
func (s *InMemoryStore) AppendStreamEvent(_ context.Context, evt *StreamEvent) (*StreamEvent, error) {
	if evt == nil || strings.TrimSpace(evt.RunID) == "" || evt.Type == "" {
		return nil, fmt.Errorf("%w: run_id and type are required", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cp := cloneStreamEvent(evt)
	nextID := s.streamSeq[cp.RunID] + 1
	if cp.ID > nextID {
		nextID = cp.ID
	}
	cp.ID = nextID
	s.streamSeq[cp.RunID] = nextID
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = s.now().UTC()
	}

	s.streamEvents[cp.RunID] = append(s.streamEvents[cp.RunID], cp)
	return cloneStreamEvent(cp), nil
}

// ListStreamEvents returns all persisted stream events for runID with ID > afterEventID in sequence order.
func (s *InMemoryStore) ListStreamEvents(_ context.Context, runID string, afterEventID int64) ([]*StreamEvent, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, fmt.Errorf("%w: run_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	evts := s.streamEvents[runID]
	out := make([]*StreamEvent, 0, len(evts))
	for _, e := range evts {
		if e.ID > afterEventID {
			out = append(out, cloneStreamEvent(e))
		}
	}
	return out, nil
}

// SaveUserMemory inserts or updates a long-term memory record for a user.
func (s *InMemoryStore) SaveUserMemory(_ context.Context, mem *UserMemory) (*UserMemory, error) {
	if mem == nil || strings.TrimSpace(mem.UserID) == "" || strings.TrimSpace(mem.Content) == "" {
		return nil, fmt.Errorf("%w: user_id and content are required", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cp := *mem
	now := s.now().UTC()
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("mem")
	}
	if strings.TrimSpace(cp.Category) == "" {
		cp.Category = "preference"
	}
	if cp.Confidence == 0 {
		cp.Confidence = 1.0
	}
	if existing, ok := s.memories[cp.ID]; ok {
		cp.CreatedAt = existing.CreatedAt
	} else if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	s.memories[cp.ID] = &cp
	res := cp
	return &res, nil
}

// ListUserMemories lists a user's long-term memories ordered by most recently updated first.
func (s *InMemoryStore) ListUserMemories(_ context.Context, userID string, limit int) ([]*UserMemory, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*UserMemory, 0)
	for _, m := range s.memories {
		if m.UserID != userID {
			continue
		}
		cp := *m
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// DeleteUserMemory deletes a memory owned by userID.
func (s *InMemoryStore) DeleteUserMemory(_ context.Context, userID, memoryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	m, ok := s.memories[strings.TrimSpace(memoryID)]
	if !ok || m.UserID != strings.TrimSpace(userID) {
		return ErrNotFound
	}
	delete(s.memories, m.ID)
	return nil
}

// SaveAutomation creates or updates a cloud scheduled automation.
func (s *InMemoryStore) SaveAutomation(_ context.Context, auto *Automation) (*Automation, error) {
	if auto == nil || strings.TrimSpace(auto.UserID) == "" || strings.TrimSpace(auto.Name) == "" ||
		strings.TrimSpace(auto.CronExpr) == "" || strings.TrimSpace(auto.Prompt) == "" {
		return nil, fmt.Errorf("%w: user_id, name, cron_expr, and prompt are required", ErrInvalidArgument)
	}
	if auto.NotifyChannel != "" && !ValidIMChannelType(auto.NotifyChannel) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidIMChannelType, auto.NotifyChannel)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cp := cloneAutomation(auto)
	now := s.now().UTC()
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("auto")
	}
	if strings.TrimSpace(cp.Timezone) == "" {
		cp.Timezone = "UTC"
	}
	if cp.Status == "" {
		cp.Status = AutomationStatusActive
	}
	if existing, ok := s.automations[cp.ID]; ok {
		cp.CreatedAt = existing.CreatedAt
	} else if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	s.automations[cp.ID] = cp
	return cloneAutomation(cp), nil
}

// GetAutomation retrieves an automation by ID.
func (s *InMemoryStore) GetAutomation(_ context.Context, automationID string) (*Automation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	a, ok := s.automations[strings.TrimSpace(automationID)]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneAutomation(a), nil
}

// ListAutomations returns all automations owned by userID.
func (s *InMemoryStore) ListAutomations(_ context.Context, userID string) ([]*Automation, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*Automation, 0)
	for _, a := range s.automations {
		if a.UserID == userID {
			out = append(out, cloneAutomation(a))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ListActiveAutomations returns all automations currently in active status across all users.
func (s *InMemoryStore) ListActiveAutomations(_ context.Context) ([]*Automation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*Automation, 0)
	for _, a := range s.automations {
		if a.Status == AutomationStatusActive {
			out = append(out, cloneAutomation(a))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// UpdateAutomationStatus updates an automation's status and pause_reason (e.g. paused_revoked).
func (s *InMemoryStore) UpdateAutomationStatus(_ context.Context, automationID string, status AutomationStatus, pauseReason string) (*Automation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	a, ok := s.automations[strings.TrimSpace(automationID)]
	if !ok {
		return nil, ErrNotFound
	}
	a.Status = status
	a.PauseReason = strings.TrimSpace(pauseReason)
	a.UpdatedAt = s.now().UTC()
	return cloneAutomation(a), nil
}

// SaveAutomationRun persists or updates an execution run for (automation_id, time_slot).
func (s *InMemoryStore) SaveAutomationRun(_ context.Context, run *AutomationRun) (*AutomationRun, error) {
	if run == nil || strings.TrimSpace(run.AutomationID) == "" || strings.TrimSpace(run.TimeSlot) == "" {
		return nil, fmt.Errorf("%w: automation_id and time_slot are required", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	auto, ok := s.automations[run.AutomationID]
	if !ok {
		return nil, ErrNotFound
	}

	cp := cloneAutomationRun(run)
	if cp.UserID == "" {
		cp.UserID = auto.UserID
	}
	if cp.StartedAt.IsZero() {
		cp.StartedAt = s.now().UTC()
	}

	slotKey := runSlotKey(cp.AutomationID, cp.TimeSlot)
	if existingID, exists := s.runSlots[slotKey]; exists {
		if cp.ID != "" && cp.ID != existingID {
			return nil, fmt.Errorf("%w: run already recorded for slot %s", ErrConflict, cp.TimeSlot)
		}
		cp.ID = existingID
		list := s.runs[cp.AutomationID]
		for i, item := range list {
			if item.ID == existingID {
				list[i] = cp
				break
			}
		}
	} else {
		if strings.TrimSpace(cp.ID) == "" {
			cp.ID = newID("arun")
		}
		s.runSlots[slotKey] = cp.ID
		s.runs[cp.AutomationID] = append(s.runs[cp.AutomationID], cp)
	}

	lastRun := cp.StartedAt
	auto.LastRunAt = &lastRun
	auto.UpdatedAt = s.now().UTC()
	return cloneAutomationRun(cp), nil
}

// ListAutomationRuns lists runs for an automation ordered newest-first.
func (s *InMemoryStore) ListAutomationRuns(_ context.Context, automationID string, limit int) ([]*AutomationRun, error) {
	automationID = strings.TrimSpace(automationID)
	if automationID == "" {
		return nil, fmt.Errorf("%w: automation_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.automations[automationID]; !ok {
		return nil, ErrNotFound
	}
	list := s.runs[automationID]
	out := make([]*AutomationRun, 0, len(list))
	for _, r := range list {
		out = append(out, cloneAutomationRun(r))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// CreateInboxItem creates a new Triage Inbox item for a user.
func (s *InMemoryStore) CreateInboxItem(_ context.Context, item *InboxItem) (*InboxItem, error) {
	if item == nil || strings.TrimSpace(item.UserID) == "" || strings.TrimSpace(item.Title) == "" || item.Kind == "" {
		return nil, fmt.Errorf("%w: user_id, kind, and title are required", ErrInvalidArgument)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cp := cloneInboxItem(item)
	now := s.now().UTC()
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("inbox")
	}
	if cp.Status == "" {
		cp.Status = InboxStatusUnread
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	s.inbox[cp.ID] = cp
	return cloneInboxItem(cp), nil
}

// GetInboxItem retrieves an inbox item by ID.
func (s *InMemoryStore) GetInboxItem(_ context.Context, itemID string) (*InboxItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	it, ok := s.inbox[strings.TrimSpace(itemID)]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneInboxItem(it), nil
}

// ListInboxItems lists a user's inbox items newest-first, optionally filtered by status.
func (s *InMemoryStore) ListInboxItems(_ context.Context, userID string, status InboxItemStatus) ([]*InboxItem, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*InboxItem, 0)
	for _, it := range s.inbox {
		if it.UserID != userID {
			continue
		}
		if status != "" && it.Status != status {
			continue
		}
		out = append(out, cloneInboxItem(it))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// UpdateInboxItemStatus transitions the status of a user's inbox item.
func (s *InMemoryStore) UpdateInboxItemStatus(_ context.Context, userID, itemID string, status InboxItemStatus) (*InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	it, ok := s.inbox[strings.TrimSpace(itemID)]
	if !ok || it.UserID != strings.TrimSpace(userID) {
		return nil, ErrNotFound
	}
	it.Status = status
	it.UpdatedAt = s.now().UTC()
	return cloneInboxItem(it), nil
}

// SaveIMChannelConfig stores a two-way long-connection IM channel configuration.
// Rejects any non-long-connection or one-way webhook bot channel type with ErrInvalidIMChannelType.
func (s *InMemoryStore) SaveIMChannelConfig(_ context.Context, cfg *IMChannelConfig) (*IMChannelConfig, error) {
	if cfg == nil || strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.Name) == "" {
		return nil, fmt.Errorf("%w: name and app_id are required", ErrInvalidArgument)
	}
	if !ValidIMChannelType(cfg.ChannelType) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidIMChannelType, cfg.ChannelType)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cp := cloneIMChannelConfig(cfg)
	now := s.now().UTC()
	if strings.TrimSpace(cp.TenantID) == "" {
		cp.TenantID = "default"
	}
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("imcfg")
	}
	if existing, ok := s.imConfigs[cp.ID]; ok {
		cp.CreatedAt = existing.CreatedAt
	} else if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	s.imConfigs[cp.ID] = cp
	return cloneIMChannelConfig(cp), nil
}

// GetIMChannelConfig retrieves an IM channel configuration by ID.
func (s *InMemoryStore) GetIMChannelConfig(_ context.Context, configID string) (*IMChannelConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cfg, ok := s.imConfigs[strings.TrimSpace(configID)]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneIMChannelConfig(cfg), nil
}

// ListIMChannelConfigs returns IM channel configs optionally filtered by channelType and enabled status.
func (s *InMemoryStore) ListIMChannelConfigs(_ context.Context, channelType IMChannelType, enabledOnly bool) ([]*IMChannelConfig, error) {
	if channelType != "" && !ValidIMChannelType(channelType) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidIMChannelType, channelType)
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*IMChannelConfig, 0)
	for _, cfg := range s.imConfigs {
		if channelType != "" && cfg.ChannelType != channelType {
			continue
		}
		if enabledOnly && !cfg.Enabled {
			continue
		}
		out = append(out, cloneIMChannelConfig(cfg))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// DeleteIMChannelConfig deletes an IM channel configuration by ID.
func (s *InMemoryStore) DeleteIMChannelConfig(_ context.Context, configID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := strings.TrimSpace(configID)
	if _, ok := s.imConfigs[id]; !ok {
		return ErrNotFound
	}
	delete(s.imConfigs, id)
	return nil
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = cloneValue(elem)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	default:
		return v
	}
}

func cloneThread(t *Thread) *Thread {
	if t == nil {
		return nil
	}
	cp := *t
	cp.Metadata = cloneMap(t.Metadata)
	return &cp
}

func cloneMessage(m *Message) *Message {
	if m == nil {
		return nil
	}
	cp := *m
	if m.ToolCalls != nil {
		cp.ToolCalls = make([]ToolCallRecord, len(m.ToolCalls))
		for i, tc := range m.ToolCalls {
			cp.ToolCalls[i] = ToolCallRecord{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: cloneMap(tc.Arguments),
			}
		}
	}
	if m.AssetRefs != nil {
		cp.AssetRefs = append([]AssetRef(nil), m.AssetRefs...)
	}
	if m.WorkspaceRefs != nil {
		cp.WorkspaceRefs = append([]WorkspaceSummaryRef(nil), m.WorkspaceRefs...)
	}
	return &cp
}

func cloneStreamEvent(e *StreamEvent) *StreamEvent {
	if e == nil {
		return nil
	}
	cp := *e
	if e.ToolCall != nil {
		tc := ToolCallRecord{
			ID:        e.ToolCall.ID,
			Name:      e.ToolCall.Name,
			Arguments: cloneMap(e.ToolCall.Arguments),
		}
		cp.ToolCall = &tc
	}
	cp.Metadata = cloneMap(e.Metadata)
	return &cp
}

func cloneAutomation(a *Automation) *Automation {
	if a == nil {
		return nil
	}
	cp := *a
	if a.LastRunAt != nil {
		t := *a.LastRunAt
		cp.LastRunAt = &t
	}
	if a.NextRunAt != nil {
		t := *a.NextRunAt
		cp.NextRunAt = &t
	}
	return &cp
}

func cloneAutomationRun(r *AutomationRun) *AutomationRun {
	if r == nil {
		return nil
	}
	cp := *r
	if r.FinishedAt != nil {
		t := *r.FinishedAt
		cp.FinishedAt = &t
	}
	return &cp
}

func cloneInboxItem(i *InboxItem) *InboxItem {
	if i == nil {
		return nil
	}
	cp := *i
	cp.Payload = cloneMap(i.Payload)
	return &cp
}

func cloneIMChannelConfig(c *IMChannelConfig) *IMChannelConfig {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Options = cloneMap(c.Options)
	return &cp
}
