package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// StatusDraft indicates an active editable workspace draft.
	StatusDraft = "draft"
	// StatusStaged indicates a workspace draft that has been staged into a ChangePlan.
	StatusStaged = "staged"
	// StatusArchived indicates a completed or archived workspace (read-only).
	StatusArchived = "archived"

	// DefaultTTL is the default DLM expiration TTL for ephemeral workspaces.
	DefaultTTL = 24 * time.Hour
	// MaxUndoEntries caps the per-workspace undo history depth.
	MaxUndoEntries = 20
)

var (
	// ErrWorkspaceNotFound is returned when a workspace does not exist or has expired.
	ErrWorkspaceNotFound = errors.New("workspace: not found")
	// ErrForbiddenOwner is returned when a caller accesses another owner's workspace.
	ErrForbiddenOwner = errors.New("workspace: forbidden owner")
	// ErrNamespaceViolation is returned when a pack/caller crosses workspace namespace isolation.
	ErrNamespaceViolation = errors.New("workspace: namespace violation")
	// ErrVersionConflict is returned when optimistic version locking rejects a stale action.
	ErrVersionConflict = errors.New("workspace: version conflict")
	// ErrRawMediaBlobForbidden is returned when inline data:*;base64,... media blobs are injected into workspace state.
	ErrRawMediaBlobForbidden = errors.New("workspace: inline base64 media blobs are forbidden; use AssetRef")
	// ErrArrayIndexPatchForbidden is returned when raw array-index JSON Patch operations are attempted.
	ErrArrayIndexPatchForbidden = errors.New("workspace: raw array-index JSON patch is forbidden; use stable-ID semantic actions")
	// ErrInvalidAction is returned when an atomic action is missing required parameters or references an unknown target.
	ErrInvalidAction = errors.New("workspace: invalid atomic action")
	// ErrWorkspaceArchived is returned when attempting to mutate an archived workspace.
	ErrWorkspaceArchived = errors.New("workspace: workspace is archived")
	// ErrUndoStackEmpty is returned when Undo is called with no prior state in UndoStack.
	ErrUndoStackEmpty = errors.New("workspace: undo stack is empty")
	// ErrInvalidRequest is returned when required fields on OpenRequest or SetActive are missing.
	ErrInvalidRequest = errors.New("workspace: invalid request")
)

// VersionConflictError wraps ErrVersionConflict and embeds the latest authoritative workspace snapshot
// so HTTP/MCP callers can return 409 VERSION_CONFLICT with current state.
type VersionConflictError struct {
	WorkspaceID     string     `json:"workspace_id"`
	ExpectedVersion int64      `json:"expected_version"`
	CurrentVersion  int64      `json:"current_version"`
	Latest          *Workspace `json:"latest"`
}

func (e *VersionConflictError) Error() string {
	return fmt.Sprintf("%s: workspace %q base_version=%d current_version=%d",
		ErrVersionConflict.Error(), e.WorkspaceID, e.ExpectedVersion, e.CurrentVersion)
}

func (e *VersionConflictError) Unwrap() error {
	return ErrVersionConflict
}

// Workspace holds ephemeral collaborative draft state isolated by namespace and ownerId,
// pinned to the pack_version and surface_version active when opened (spec §6.3).
type Workspace struct {
	ID             string           `json:"id"`
	Namespace      string           `json:"namespace"`
	PackID         string           `json:"pack_id"`
	PackVersion    string           `json:"pack_version"`
	SurfaceID      string           `json:"surface_id"`
	SurfaceVersion string           `json:"surface_version"`
	CapabilityID   string           `json:"capability_id,omitempty"`
	Title          string           `json:"title,omitempty"`
	ConversationID string           `json:"conversation_id"`
	OwnerID        string           `json:"owner_id"`
	SiteID         string           `json:"site_id,omitempty"`
	Status         string           `json:"status"`
	IsActive       bool             `json:"is_active"`
	Version        int64            `json:"version"`
	BaseSnapshot   map[string]any   `json:"base_snapshot,omitempty"`
	DataModel      map[string]any   `json:"data_model"`
	Selection      map[string]any   `json:"selection,omitempty"`
	UndoStack      []map[string]any `json:"undo_stack,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	ExpiresAt      time.Time        `json:"expires_at"`
}

// WorkspaceSummary is a lightweight projection for multi-tab switchers and the End-User Actionable Inbox ("My Drafts").
type WorkspaceSummary struct {
	ID             string    `json:"id"`
	Namespace      string    `json:"namespace"`
	PackID         string    `json:"pack_id"`
	PackVersion    string    `json:"pack_version"`
	SurfaceID      string    `json:"surface_id"`
	SurfaceVersion string    `json:"surface_version"`
	CapabilityID   string    `json:"capability_id,omitempty"`
	Title          string    `json:"title,omitempty"`
	ConversationID string    `json:"conversation_id"`
	OwnerID        string    `json:"owner_id"`
	SiteID         string    `json:"site_id,omitempty"`
	Status         string    `json:"status"`
	IsActive       bool      `json:"is_active"`
	Version        int64     `json:"version"`
	UpdatedAt      time.Time `json:"updated_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// Summary projects a Workspace into a WorkspaceSummary.
func (w *Workspace) Summary() WorkspaceSummary {
	return WorkspaceSummary{
		ID:             w.ID,
		Namespace:      w.Namespace,
		PackID:         w.PackID,
		PackVersion:    w.PackVersion,
		SurfaceID:      w.SurfaceID,
		SurfaceVersion: w.SurfaceVersion,
		CapabilityID:   w.CapabilityID,
		Title:          w.Title,
		ConversationID: w.ConversationID,
		OwnerID:        w.OwnerID,
		SiteID:         w.SiteID,
		Status:         w.Status,
		IsActive:       w.IsActive,
		Version:        w.Version,
		UpdatedAt:      w.UpdatedAt,
		ExpiresAt:      w.ExpiresAt,
	}
}

// WorkspaceStore persists ephemeral workspaces with DLM TTL.
type WorkspaceStore interface {
	Save(ctx context.Context, ws *Workspace) error
	Get(ctx context.Context, workspaceID string) (*Workspace, error)
	ListByConversation(ctx context.Context, conversationID, ownerID string) ([]*Workspace, error)
	ListByOwner(ctx context.Context, ownerID string) ([]*Workspace, error)
	Delete(ctx context.Context, workspaceID string) error
}

// InMemoryWorkspaceStore is a thread-safe in-memory WorkspaceStore for tests and single-node dev mode.
type InMemoryWorkspaceStore struct {
	mu         sync.RWMutex
	workspaces map[string]*Workspace
	now        func() time.Time
}

// NewInMemoryWorkspaceStore creates an empty InMemoryWorkspaceStore.
func NewInMemoryWorkspaceStore() *InMemoryWorkspaceStore {
	return &InMemoryWorkspaceStore{
		workspaces: make(map[string]*Workspace),
		now:        time.Now,
	}
}

func (s *InMemoryWorkspaceStore) Save(_ context.Context, ws *Workspace) error {
	if ws == nil || ws.ID == "" {
		return fmt.Errorf("%w: workspace id is required", ErrInvalidRequest)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspaces[ws.ID] = cloneWorkspace(ws)
	return nil
}

func (s *InMemoryWorkspaceStore) Get(_ context.Context, workspaceID string) (*Workspace, error) {
	now := s.now()
	s.mu.RLock()
	ws, ok := s.workspaces[workspaceID]
	s.mu.RUnlock()
	if !ok {
		return nil, ErrWorkspaceNotFound
	}
	if !ws.ExpiresAt.IsZero() && now.After(ws.ExpiresAt) {
		s.mu.Lock()
		delete(s.workspaces, workspaceID)
		s.mu.Unlock()
		return nil, ErrWorkspaceNotFound
	}
	return cloneWorkspace(ws), nil
}

func (s *InMemoryWorkspaceStore) ListByConversation(_ context.Context, conversationID, ownerID string) ([]*Workspace, error) {
	now := s.now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Workspace, 0)
	for _, ws := range s.workspaces {
		if !ws.ExpiresAt.IsZero() && now.After(ws.ExpiresAt) {
			continue
		}
		if ws.ConversationID == conversationID && ws.OwnerID == ownerID {
			out = append(out, cloneWorkspace(ws))
		}
	}
	sortWorkspaces(out)
	return out, nil
}

func (s *InMemoryWorkspaceStore) ListByOwner(_ context.Context, ownerID string) ([]*Workspace, error) {
	now := s.now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Workspace, 0)
	for _, ws := range s.workspaces {
		if !ws.ExpiresAt.IsZero() && now.After(ws.ExpiresAt) {
			continue
		}
		if ws.OwnerID == ownerID {
			out = append(out, cloneWorkspace(ws))
		}
	}
	sortWorkspaces(out)
	return out, nil
}

func (s *InMemoryWorkspaceStore) Delete(_ context.Context, workspaceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.workspaces, workspaceID)
	return nil
}

// WorkspaceRedisKey returns the canonical Redis storage key: fde:ws:<namespace>:<workspaceID>.
func WorkspaceRedisKey(namespace, workspaceID string) string {
	return "fde:ws:" + namespace + ":" + workspaceID
}

// RedisWorkspaceStore stores ephemeral workspaces in Redis at fde:ws:<namespace>:<workspaceID> with DLM TTL.
type RedisWorkspaceStore struct {
	client redis.UniversalClient
	now    func() time.Time
}

// NewRedisWorkspaceStore constructs a Redis-backed WorkspaceStore.
func NewRedisWorkspaceStore(client redis.UniversalClient) *RedisWorkspaceStore {
	return &RedisWorkspaceStore{
		client: client,
		now:    time.Now,
	}
}

func redisIDIndexKey(workspaceID string) string {
	return "fde:ws:id:" + workspaceID
}

func redisConvIndexKey(ownerID, conversationID string) string {
	return "fde:ws:conv:" + ownerID + ":" + conversationID
}

func redisOwnerIndexKey(ownerID string) string {
	return "fde:ws:owner:" + ownerID
}

func (s *RedisWorkspaceStore) Save(ctx context.Context, ws *Workspace) error {
	if ws == nil || ws.ID == "" || ws.Namespace == "" {
		return fmt.Errorf("%w: workspace id and namespace are required", ErrInvalidRequest)
	}
	ttl := DefaultTTL
	if !ws.ExpiresAt.IsZero() {
		ttl = ws.ExpiresAt.Sub(s.now())
		if ttl <= 0 {
			return s.Delete(ctx, ws.ID)
		}
	}
	raw, err := json.Marshal(ws)
	if err != nil {
		return fmt.Errorf("workspace: marshal: %w", err)
	}

	pipe := s.client.TxPipeline()
	pipe.Set(ctx, WorkspaceRedisKey(ws.Namespace, ws.ID), string(raw), ttl)
	pipe.Set(ctx, redisIDIndexKey(ws.ID), ws.Namespace, ttl)
	if ws.OwnerID != "" {
		pipe.SAdd(ctx, redisOwnerIndexKey(ws.OwnerID), ws.ID)
		pipe.Expire(ctx, redisOwnerIndexKey(ws.OwnerID), ttl)
		if ws.ConversationID != "" {
			pipe.SAdd(ctx, redisConvIndexKey(ws.OwnerID, ws.ConversationID), ws.ID)
			pipe.Expire(ctx, redisConvIndexKey(ws.OwnerID, ws.ConversationID), ttl)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("workspace: redis save: %w", err)
	}
	return nil
}

func (s *RedisWorkspaceStore) Get(ctx context.Context, workspaceID string) (*Workspace, error) {
	ns, err := s.client.Get(ctx, redisIDIndexKey(workspaceID)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrWorkspaceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: redis get namespace index: %w", err)
	}
	raw, err := s.client.Get(ctx, WorkspaceRedisKey(ns, workspaceID)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrWorkspaceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: redis get: %w", err)
	}
	var ws Workspace
	if err := json.Unmarshal([]byte(raw), &ws); err != nil {
		return nil, fmt.Errorf("workspace: unmarshal: %w", err)
	}
	return &ws, nil
}

func (s *RedisWorkspaceStore) ListByConversation(ctx context.Context, conversationID, ownerID string) ([]*Workspace, error) {
	return s.listBySetKey(ctx, redisConvIndexKey(ownerID, conversationID))
}

func (s *RedisWorkspaceStore) ListByOwner(ctx context.Context, ownerID string) ([]*Workspace, error) {
	return s.listBySetKey(ctx, redisOwnerIndexKey(ownerID))
}

func (s *RedisWorkspaceStore) listBySetKey(ctx context.Context, setKey string) ([]*Workspace, error) {
	ids, err := s.client.SMembers(ctx, setKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("workspace: redis smembers: %w", err)
	}
	out := make([]*Workspace, 0, len(ids))
	for _, id := range ids {
		ws, err := s.Get(ctx, id)
		if errors.Is(err, ErrWorkspaceNotFound) {
			_ = s.client.SRem(ctx, setKey, id).Err()
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, ws)
	}
	sortWorkspaces(out)
	return out, nil
}

func (s *RedisWorkspaceStore) Delete(ctx context.Context, workspaceID string) error {
	ws, err := s.Get(ctx, workspaceID)
	if errors.Is(err, ErrWorkspaceNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	pipe := s.client.TxPipeline()
	pipe.Del(ctx, WorkspaceRedisKey(ws.Namespace, ws.ID), redisIDIndexKey(ws.ID))
	if ws.OwnerID != "" {
		pipe.SRem(ctx, redisOwnerIndexKey(ws.OwnerID), ws.ID)
		if ws.ConversationID != "" {
			pipe.SRem(ctx, redisConvIndexKey(ws.OwnerID, ws.ConversationID), ws.ID)
		}
	}
	_, err = pipe.Exec(ctx)
	return err
}

func sortWorkspaces(list []*Workspace) {
	sort.Slice(list, func(i, j int) bool {
		if !list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
			return list[i].UpdatedAt.After(list[j].UpdatedAt)
		}
		return list[i].ID < list[j].ID
	})
}

func cloneWorkspace(src *Workspace) *Workspace {
	if src == nil {
		return nil
	}
	cp := *src
	cp.BaseSnapshot = deepCopyMap(src.BaseSnapshot)
	cp.DataModel = deepCopyMap(src.DataModel)
	cp.Selection = deepCopyMap(src.Selection)
	if src.UndoStack != nil {
		cp.UndoStack = make([]map[string]any, len(src.UndoStack))
		for i, snap := range src.UndoStack {
			cp.UndoStack[i] = deepCopyMap(snap)
		}
	}
	return &cp
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return deepCopyMap(typed)
	case map[string]string:
		out := make(map[string]string, len(typed))
		for k, val := range typed {
			out[k] = val
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i, elem := range typed {
			out[i] = deepCopyMap(elem)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = deepCopyValue(elem)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		copy(out, typed)
		return out
	default:
		return v
	}
}
