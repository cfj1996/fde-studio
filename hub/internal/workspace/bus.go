package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// OpenRequest creates a new ephemeral collaborative workspace draft pinned to pack & surface versions.
type OpenRequest struct {
	WorkspaceID    string
	Namespace      string
	PackID         string
	PackVersion    string
	SurfaceID      string
	SurfaceVersion string
	CapabilityID   string
	Title          string
	ConversationID string
	OwnerID        string
	SiteID         string
	BaseSnapshot   map[string]any
	DataModel      map[string]any
	Selection      map[string]any
	TTL            time.Duration
}

// AtomicAction represents a domain-level stable-ID workspace mutation (never raw array-index JSON Patch).
type AtomicAction struct {
	ActionID    string                 `json:"action_id"`
	BaseVersion int64                  `json:"base_version"`
	ActorKind   string                 `json:"actor_kind"` // "human" | "agent" | "system"
	Params      map[string]any         `json:"params,omitempty"`
	Selection   map[string]any         `json:"selection,omitempty"`
	ActionSpec  *pack.AtomicActionSpec `json:"-"`
}

// ActionHandler transforms a cloned workspace DataModel for a named semantic domain action.
type ActionHandler func(ctx context.Context, ws *Workspace, data map[string]any, params map[string]any) (map[string]any, error)

// StateBus manages workspace lifecycle, namespace/owner isolation, optimistic locking,
// semantic atomic actions, undo history, multi-tab focus, and live WS/SSE push.
type StateBus struct {
	store       WorkspaceStore
	broadcaster EventBroadcaster
	cel         *celengine.Engine
	now         func() time.Time

	mu       sync.RWMutex
	handlers map[string]ActionHandler
	wsLocks  map[string]*sync.Mutex
}

// NewStateBus constructs a StateBus. Nil store/broadcaster default to in-memory implementations.
func NewStateBus(store WorkspaceStore, broadcaster EventBroadcaster, cel *celengine.Engine) *StateBus {
	if store == nil {
		store = NewInMemoryWorkspaceStore()
	}
	if broadcaster == nil {
		broadcaster = NewInMemoryBroadcaster()
	}
	return &StateBus{
		store:       store,
		broadcaster: broadcaster,
		cel:         cel,
		now:         time.Now,
		handlers:    make(map[string]ActionHandler),
		wsLocks:     make(map[string]*sync.Mutex),
	}
}

// RegisterActionHandler registers a custom semantic domain action handler by actionID.
func (b *StateBus) RegisterActionHandler(actionID string, handler ActionHandler) {
	if strings.TrimSpace(actionID) == "" || handler == nil {
		return
	}
	b.mu.Lock()
	b.handlers[actionID] = handler
	b.mu.Unlock()
}

func (b *StateBus) lockWorkspace(workspaceID string) func() {
	b.mu.Lock()
	l, ok := b.wsLocks[workspaceID]
	if !ok {
		l = &sync.Mutex{}
		b.wsLocks[workspaceID] = l
	}
	b.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Open creates a new ephemeral workspace, pins PackVersion & SurfaceVersion, rejects inline Base64 blobs,
// and promotes it to the unique active focus within the conversation (flipping prior tabs to IsActive=false).
func (b *StateBus) Open(ctx context.Context, req OpenRequest) (*Workspace, error) {
	if strings.TrimSpace(req.Namespace) == "" || strings.TrimSpace(req.OwnerID) == "" {
		return nil, fmt.Errorf("%w: namespace and owner_id are required", ErrInvalidRequest)
	}
	if ContainsInlineBase64Blob(req.BaseSnapshot) || ContainsInlineBase64Blob(req.DataModel) || ContainsInlineBase64Blob(req.Selection) {
		return nil, ErrRawMediaBlobForbidden
	}

	wsID := strings.TrimSpace(req.WorkspaceID)
	if wsID == "" {
		wsID = generateID("ws")
	}

	now := b.now().UTC()
	ttl := req.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}

	baseSnap := deepCopyMap(req.BaseSnapshot)
	dataModel := deepCopyMap(req.DataModel)
	if baseSnap == nil && dataModel != nil {
		baseSnap = deepCopyMap(dataModel)
	}
	if dataModel == nil && baseSnap != nil {
		dataModel = deepCopyMap(baseSnap)
	}
	if baseSnap == nil {
		baseSnap = make(map[string]any)
	}
	if dataModel == nil {
		dataModel = make(map[string]any)
	}

	// Ensure unique isActive focus per (conversationID, ownerID) without deleting existing drafts.
	if req.ConversationID != "" {
		existing, err := b.store.ListByConversation(ctx, req.ConversationID, req.OwnerID)
		if err != nil {
			return nil, err
		}
		for _, other := range existing {
			if other.ID != wsID && other.IsActive {
				unlockOther := b.lockWorkspace(other.ID)
				latestOther, gerr := b.store.Get(ctx, other.ID)
				if gerr == nil && latestOther.IsActive {
					latestOther.IsActive = false
					latestOther.UpdatedAt = now
					_ = b.store.Save(ctx, latestOther)
					_ = b.broadcaster.Publish(ctx, StateEvent{
						Type:        EventTypeFocusChanged,
						WorkspaceID: latestOther.ID,
						Namespace:   latestOther.Namespace,
						Version:     latestOther.Version,
						ActorKind:   "system",
						Workspace:   latestOther,
						Timestamp:   now,
					})
				}
				unlockOther()
			}
		}
	}

	ws := &Workspace{
		ID:             wsID,
		Namespace:      req.Namespace,
		PackID:         req.PackID,
		PackVersion:    req.PackVersion,
		SurfaceID:      req.SurfaceID,
		SurfaceVersion: req.SurfaceVersion,
		CapabilityID:   req.CapabilityID,
		Title:          req.Title,
		ConversationID: req.ConversationID,
		OwnerID:        req.OwnerID,
		SiteID:         req.SiteID,
		Status:         StatusDraft,
		IsActive:       true,
		Version:        1,
		BaseSnapshot:   baseSnap,
		DataModel:      dataModel,
		Selection:      deepCopyMap(req.Selection),
		UndoStack:      make([]map[string]any, 0),
		CreatedAt:      now,
		UpdatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}

	if err := b.store.Save(ctx, ws); err != nil {
		return nil, err
	}
	_ = b.broadcaster.Publish(ctx, StateEvent{
		Type:        EventTypeSnapshot,
		WorkspaceID: ws.ID,
		Namespace:   ws.Namespace,
		Version:     ws.Version,
		ActorKind:   "system",
		Workspace:   ws,
		Timestamp:   now,
	})
	return cloneWorkspace(ws), nil
}

// Get retrieves a workspace while strictly enforcing ownerID and namespace isolation.
func (b *StateBus) Get(ctx context.Context, workspaceID, ownerID, namespace string) (*Workspace, error) {
	ws, err := b.store.Get(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.OwnerID != ownerID {
		return nil, fmt.Errorf("%w: workspace %q does not belong to %q", ErrForbiddenOwner, workspaceID, ownerID)
	}
	if namespace != "" && ws.Namespace != namespace {
		return nil, fmt.Errorf("%w: workspace %q belongs to namespace %q, got %q", ErrNamespaceViolation, workspaceID, ws.Namespace, namespace)
	}
	return ws, nil
}

// ListByConversation lists all non-archived workspaces in a conversation owned by ownerID.
func (b *StateBus) ListByConversation(ctx context.Context, conversationID, ownerID string) ([]WorkspaceSummary, error) {
	list, err := b.store.ListByConversation(ctx, conversationID, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]WorkspaceSummary, 0, len(list))
	for _, ws := range list {
		if ws.Status == StatusArchived {
			continue
		}
		out = append(out, ws.Summary())
	}
	return out, nil
}

// ListByOwner lists all non-archived workspaces owned by ownerID (powers End-User Actionable Inbox "My Drafts").
func (b *StateBus) ListByOwner(ctx context.Context, ownerID string) ([]WorkspaceSummary, error) {
	list, err := b.store.ListByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]WorkspaceSummary, 0, len(list))
	for _, ws := range list {
		if ws.Status == StatusArchived {
			continue
		}
		out = append(out, ws.Summary())
	}
	return out, nil
}

// SetActive sets a single unique workspace as active within (conversationID, ownerID),
// flipping all sibling workspaces in that conversation to IsActive=false without deleting drafts.
func (b *StateBus) SetActive(ctx context.Context, conversationID, workspaceID, ownerID string) error {
	target, err := b.Get(ctx, workspaceID, ownerID, "")
	if err != nil {
		return err
	}
	if target.Status == StatusArchived {
		return ErrWorkspaceArchived
	}
	convID := conversationID
	if convID == "" {
		convID = target.ConversationID
	}
	if convID != target.ConversationID {
		return fmt.Errorf("%w: workspace %q is not in conversation %q", ErrInvalidRequest, workspaceID, convID)
	}

	now := b.now().UTC()
	siblings, err := b.store.ListByConversation(ctx, convID, ownerID)
	if err != nil {
		return err
	}
	for _, sib := range siblings {
		unlock := b.lockWorkspace(sib.ID)
		cur, gerr := b.store.Get(ctx, sib.ID)
		if gerr != nil {
			unlock()
			continue
		}
		desired := cur.ID == workspaceID
		if cur.IsActive != desired {
			cur.IsActive = desired
			cur.UpdatedAt = now
			if err := b.store.Save(ctx, cur); err != nil {
				unlock()
				return err
			}
			_ = b.broadcaster.Publish(ctx, StateEvent{
				Type:        EventTypeFocusChanged,
				WorkspaceID: cur.ID,
				Namespace:   cur.Namespace,
				Version:     cur.Version,
				ActorKind:   "human",
				Workspace:   cur,
				Timestamp:   now,
			})
		}
		unlock()
	}
	return nil
}

// ApplyAction validates owner/namespace isolation, rejects raw array-index JSON Patch and Base64 blobs,
// enforces optimistic version locking, records undo history (capped at 20), and broadcasts state_updated.
func (b *StateBus) ApplyAction(ctx context.Context, workspaceID, ownerID, namespace string, act AtomicAction) (*Workspace, error) {
	if strings.TrimSpace(act.ActionID) == "" {
		return nil, fmt.Errorf("%w: action_id is required", ErrInvalidAction)
	}
	if isForbiddenArrayIndexPatch(act) {
		return nil, ErrArrayIndexPatchForbidden
	}
	if ContainsInlineBase64Blob(act.Params) || ContainsInlineBase64Blob(act.Selection) {
		return nil, ErrRawMediaBlobForbidden
	}

	unlock := b.lockWorkspace(workspaceID)
	defer unlock()

	ws, err := b.Get(ctx, workspaceID, ownerID, namespace)
	if err != nil {
		return nil, err
	}
	if ws.Status == StatusArchived {
		return nil, ErrWorkspaceArchived
	}
	if act.BaseVersion != ws.Version {
		return nil, &VersionConflictError{
			WorkspaceID:     ws.ID,
			ExpectedVersion: act.BaseVersion,
			CurrentVersion:  ws.Version,
			Latest:          cloneWorkspace(ws),
		}
	}

	prevData := deepCopyMap(ws.DataModel)
	nextData, err := b.executeAction(ctx, ws, deepCopyMap(ws.DataModel), act)
	if err != nil {
		return nil, err
	}
	if ContainsInlineBase64Blob(nextData) {
		return nil, ErrRawMediaBlobForbidden
	}

	// Push previous snapshot onto UndoStack capped at MaxUndoEntries.
	ws.UndoStack = append(ws.UndoStack, prevData)
	if len(ws.UndoStack) > MaxUndoEntries {
		ws.UndoStack = ws.UndoStack[len(ws.UndoStack)-MaxUndoEntries:]
	}

	now := b.now().UTC()
	ws.DataModel = nextData
	if act.Selection != nil {
		ws.Selection = deepCopyMap(act.Selection)
	}
	ws.Version++
	ws.UpdatedAt = now

	if err := b.store.Save(ctx, ws); err != nil {
		return nil, err
	}

	actorKind := act.ActorKind
	if actorKind == "" {
		actorKind = "human"
	}
	_ = b.broadcaster.Publish(ctx, StateEvent{
		Type:        EventTypeStateUpdated,
		WorkspaceID: ws.ID,
		Namespace:   ws.Namespace,
		Version:     ws.Version,
		ActorKind:   actorKind,
		ActionID:    act.ActionID,
		Workspace:   ws,
		Timestamp:   now,
	})
	return cloneWorkspace(ws), nil
}

// Undo restores the most recent snapshot from UndoStack while monotonically incrementing Version.
func (b *StateBus) Undo(ctx context.Context, workspaceID, ownerID string) (*Workspace, error) {
	unlock := b.lockWorkspace(workspaceID)
	defer unlock()

	ws, err := b.Get(ctx, workspaceID, ownerID, "")
	if err != nil {
		return nil, err
	}
	if ws.Status == StatusArchived {
		return nil, ErrWorkspaceArchived
	}
	if len(ws.UndoStack) == 0 {
		return nil, ErrUndoStackEmpty
	}

	lastIdx := len(ws.UndoStack) - 1
	ws.DataModel = deepCopyMap(ws.UndoStack[lastIdx])
	ws.UndoStack = ws.UndoStack[:lastIdx]
	ws.Version++
	ws.UpdatedAt = b.now().UTC()

	if err := b.store.Save(ctx, ws); err != nil {
		return nil, err
	}
	_ = b.broadcaster.Publish(ctx, StateEvent{
		Type:        EventTypeStateUpdated,
		WorkspaceID: ws.ID,
		Namespace:   ws.Namespace,
		Version:     ws.Version,
		ActorKind:   "human",
		ActionID:    "undo",
		Workspace:   ws,
		Timestamp:   ws.UpdatedAt,
	})
	return cloneWorkspace(ws), nil
}

// Archive transitions a workspace to archived (read-only), clears IsActive, increments Version, and broadcasts archived.
func (b *StateBus) Archive(ctx context.Context, workspaceID, ownerID, namespace string) (*Workspace, error) {
	unlock := b.lockWorkspace(workspaceID)
	defer unlock()

	ws, err := b.Get(ctx, workspaceID, ownerID, namespace)
	if err != nil {
		return nil, err
	}
	if ws.Status == StatusArchived {
		return cloneWorkspace(ws), nil
	}

	now := b.now().UTC()
	ws.Status = StatusArchived
	ws.IsActive = false
	ws.Version++
	ws.UpdatedAt = now

	if err := b.store.Save(ctx, ws); err != nil {
		return nil, err
	}
	_ = b.broadcaster.Publish(ctx, StateEvent{
		Type:        EventTypeArchived,
		WorkspaceID: ws.ID,
		Namespace:   ws.Namespace,
		Version:     ws.Version,
		ActorKind:   "system",
		ActionID:    "archive",
		Workspace:   ws,
		Timestamp:   now,
	})
	return cloneWorkspace(ws), nil
}

// Subscribe listens for live StateEvents for workspaceID. If lastVersion < currentVersion,
// a catch-up snapshot event is immediately emitted before subsequent live updates.
func (b *StateBus) Subscribe(workspaceID string, lastVersion int64) (<-chan StateEvent, func()) {
	rawCh, rawUnsub := b.broadcaster.Subscribe(workspaceID)
	out := make(chan StateEvent, defaultSubscriberBuffer)
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})

	var catchUpVersion int64
	if ws, err := b.store.Get(context.Background(), workspaceID); err == nil {
		if lastVersion < ws.Version {
			catchUpVersion = ws.Version
			out <- StateEvent{
				Type:        EventTypeSnapshot,
				WorkspaceID: ws.ID,
				Namespace:   ws.Namespace,
				Version:     ws.Version,
				ActorKind:   "system",
				Workspace:   ws,
				Timestamp:   b.now().UTC(),
			}
		}
	}

	go func() {
		defer close(doneCh)
		defer close(out)
		for {
			select {
			case <-stopCh:
				return
			case ev, ok := <-rawCh:
				if !ok {
					return
				}
				// Deduplicate events already covered by the immediate catch-up snapshot.
				if catchUpVersion > 0 && ev.Version > 0 && ev.Version <= catchUpVersion && ev.Type != EventTypeFocusChanged {
					continue
				}
				select {
				case out <- ev:
				case <-stopCh:
					return
				}
			}
		}
	}()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			close(stopCh)
			rawUnsub()
			<-doneCh
		})
	}
	return out, unsubscribe
}

type identityContextKey struct{}

type requestIdentity struct {
	ownerID   string
	namespace string
}

// WithRequestIdentity binds verified ownerID and optional namespace to an HTTP request context
// for ServeWS and ServeSSE.
func WithRequestIdentity(ctx context.Context, ownerID, namespace string) context.Context {
	return context.WithValue(ctx, identityContextKey{}, requestIdentity{
		ownerID:   ownerID,
		namespace: namespace,
	})
}

func extractWSParams(r *http.Request) (workspaceID, ownerID, namespace string, lastVersion int64) {
	workspaceID = r.PathValue("id")
	if workspaceID == "" {
		workspaceID = r.PathValue("workspace_id")
	}
	if workspaceID == "" {
		workspaceID = r.URL.Query().Get("workspace_id")
	}

	if id, ok := r.Context().Value(identityContextKey{}).(requestIdentity); ok {
		ownerID = id.ownerID
		namespace = id.namespace
	}
	if ownerID == "" {
		ownerID = r.Header.Get("X-Owner-Id")
	}
	if ownerID == "" {
		ownerID = r.URL.Query().Get("owner_id")
	}
	if namespace == "" {
		namespace = r.Header.Get("X-Workspace-Namespace")
	}
	if namespace == "" {
		namespace = r.URL.Query().Get("namespace")
	}

	lvStr := r.URL.Query().Get("last_version")
	if lvStr == "" {
		lvStr = r.URL.Query().Get("lastVersion")
	}
	if lvStr == "" {
		lvStr = r.Header.Get("Last-Event-ID")
	}
	if lvStr != "" {
		if v, err := strconv.ParseInt(strings.TrimSpace(lvStr), 10, 64); err == nil && v >= 0 {
			lastVersion = v
		}
	}
	return workspaceID, ownerID, namespace, lastVersion
}

func writeHTTPError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrWorkspaceNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, ErrForbiddenOwner), errors.Is(err, ErrNamespaceViolation):
		http.Error(w, err.Error(), http.StatusForbidden)
	default:
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
}

// ServeWS upgrades an authenticated HTTP request to a WebSocket pushing live StateEvents (github.com/coder/websocket).
func (b *StateBus) ServeWS(w http.ResponseWriter, r *http.Request) {
	workspaceID, ownerID, namespace, lastVersion := extractWSParams(r)
	if workspaceID == "" || ownerID == "" {
		http.Error(w, "workspace_id and owner_id are required", http.StatusBadRequest)
		return
	}
	if _, err := b.Get(r.Context(), workspaceID, ownerID, namespace); err != nil {
		writeHTTPError(w, err)
		return
	}

	events, unsub := b.Subscribe(workspaceID, lastVersion)
	defer unsub()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	ctx := conn.CloseRead(r.Context())
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(writeCtx, conn, ev)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// ServeSSE streams live StateEvents over Server-Sent Events (text/event-stream) with reconnect catch-up.
func (b *StateBus) ServeSSE(w http.ResponseWriter, r *http.Request) {
	workspaceID, ownerID, namespace, lastVersion := extractWSParams(r)
	if workspaceID == "" || ownerID == "" {
		http.Error(w, "workspace_id and owner_id are required", http.StatusBadRequest)
		return
	}
	if _, err := b.Get(r.Context(), workspaceID, ownerID, namespace); err != nil {
		writeHTTPError(w, err)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	events, unsub := b.Subscribe(workspaceID, lastVersion)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			payload, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Version, ev.Type, string(payload)); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (b *StateBus) executeAction(ctx context.Context, ws *Workspace, data map[string]any, act AtomicAction) (map[string]any, error) {
	if data == nil {
		data = make(map[string]any)
	}

	// 1. Custom registered semantic handler.
	b.mu.RLock()
	handler := b.handlers[act.ActionID]
	b.mu.RUnlock()
	if handler != nil {
		return handler(ctx, cloneWorkspace(ws), data, deepCopyMap(act.Params))
	}

	// 2. Pack-declared CEL UpdateExpr.
	if act.ActionSpec != nil && strings.TrimSpace(act.ActionSpec.UpdateExpr) != "" {
		if b.cel == nil {
			return nil, fmt.Errorf("%w: cel engine required for update_expr", ErrInvalidAction)
		}
		res, err := b.cel.Eval(act.ActionSpec.UpdateExpr, celengine.EvalContext{
			Draft: data,
			Base:  ws.BaseSnapshot,
			Input: act.Params,
		})
		if err != nil {
			return nil, fmt.Errorf("%w: cel update_expr failed: %v", ErrInvalidAction, err)
		}
		if act.ActionSpec.TargetPath != "" {
			if hasNumericPathSegment(act.ActionSpec.TargetPath) {
				return nil, ErrArrayIndexPatchForbidden
			}
			setNestedField(data, act.ActionSpec.TargetPath, deepCopyValue(res))
			return data, nil
		}
		if m, ok := res.(map[string]any); ok {
			return deepCopyMap(m), nil
		}
		return nil, fmt.Errorf("%w: update_expr without target_path must return map[string]any", ErrInvalidAction)
	}

	// 3. Built-in stable-ID semantic action execution.
	return applyBuiltInSemanticAction(data, act)
}

var stableIDParamKeys = []string{"slot_id", "sku_id", "item_id", "row_id", "element_id", "id"}

func applyBuiltInSemanticAction(data map[string]any, act AtomicAction) (map[string]any, error) {
	params := act.Params
	if len(params) == 0 {
		return nil, fmt.Errorf("%w: params required for action %q", ErrInvalidAction, act.ActionID)
	}

	// Stable-ID collection item update (e.g. update_sku_price, replace_slot_sku, update_item).
	idKey, idVal := findStableIDParam(params)
	if idKey != "" {
		collectionName, _ := params["collection"].(string)
		if collectionName == "" {
			collectionName = detectCollectionKey(data, idKey)
		}
		if collectionName != "" {
			if updated, ok := updateItemByStableID(data, collectionName, idKey, idVal, params); ok {
				return updated, nil
			}
			// If explicit collection was specified and item wasn't found, fail deterministically.
			if _, explicit := params["collection"]; explicit {
				return nil, fmt.Errorf("%w: item with %s=%q not found in %q", ErrInvalidAction, idKey, idVal, collectionName)
			}
		}
	}

	// Explicit field + value semantic update.
	if field, ok := params["field"].(string); ok && strings.TrimSpace(field) != "" {
		if hasNumericPathSegment(field) {
			return nil, ErrArrayIndexPatchForbidden
		}
		setNestedField(data, field, deepCopyValue(params["value"]))
		return data, nil
	}

	// Explicit fields map merge.
	if fields, ok := params["fields"].(map[string]any); ok {
		for k, v := range fields {
			if hasNumericPathSegment(k) {
				return nil, ErrArrayIndexPatchForbidden
			}
			setNestedField(data, k, deepCopyValue(v))
		}
		return data, nil
	}

	// Direct semantic field assignments from params (e.g., update_floor_title{title: "..."}, attach_product_image{main_image: AssetRef}).
	for k, v := range params {
		if hasNumericPathSegment(k) {
			return nil, ErrArrayIndexPatchForbidden
		}
		data[k] = deepCopyValue(v)
	}
	return data, nil
}

func findStableIDParam(params map[string]any) (string, string) {
	for _, k := range stableIDParamKeys {
		if raw, ok := params[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return k, s
			}
		}
	}
	return "", ""
}

func detectCollectionKey(data map[string]any, idKey string) string {
	candidates := []string{"items", "slots", "rows", "elements", "products"}
	if idKey == "slot_id" {
		candidates = []string{"slots", "items", "elements"}
	}
	for _, c := range candidates {
		if _, ok := data[c]; ok {
			return c
		}
	}
	return ""
}

func updateItemByStableID(data map[string]any, collectionName, idKey, idVal string, params map[string]any) (map[string]any, bool) {
	rawColl, exists := data[collectionName]
	if !exists {
		return nil, false
	}

	// Gather update fields from "fields"/"patch" submap or non-control keys in params.
	updates := make(map[string]any)
	if f, ok := params["fields"].(map[string]any); ok {
		for k, v := range f {
			updates[k] = deepCopyValue(v)
		}
	} else if p, ok := params["patch"].(map[string]any); ok {
		for k, v := range p {
			updates[k] = deepCopyValue(v)
		}
	} else {
		for k, v := range params {
			if k == idKey || k == "collection" {
				continue
			}
			updates[k] = deepCopyValue(v)
		}
	}

	matchKeys := []string{idKey, "id"}
	applyToItem := func(item map[string]any) bool {
		for _, mk := range matchKeys {
			if existing, ok := item[mk]; ok && fmt.Sprint(existing) == idVal {
				for uk, uv := range updates {
					item[uk] = uv
				}
				return true
			}
		}
		return false
	}

	switch slice := rawColl.(type) {
	case []any:
		for _, elem := range slice {
			if item, ok := elem.(map[string]any); ok {
				if applyToItem(item) {
					return data, true
				}
			}
		}
	case []map[string]any:
		for _, item := range slice {
			if applyToItem(item) {
				return data, true
			}
		}
	}
	return nil, false
}

func setNestedField(root map[string]any, dotPath string, val any) {
	parts := strings.Split(dotPath, ".")
	curr := root
	for i := 0; i < len(parts)-1; i++ {
		seg := strings.TrimSpace(parts[i])
		if seg == "" {
			continue
		}
		next, ok := curr[seg].(map[string]any)
		if !ok {
			next = make(map[string]any)
			curr[seg] = next
		}
		curr = next
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	if last != "" {
		curr[last] = val
	}
}

var (
	jsonPointerIndexRe = regexp.MustCompile(`/(?:0|[1-9]\d*)(?:/|$)`)
	bracketIndexRe     = regexp.MustCompile(`\[\s*\d+\s*\]`)
	dotIndexRe         = regexp.MustCompile(`(?:^|\.)(?:0|[1-9]\d*)(?:\.|$)`)
	inlineBase64Re     = regexp.MustCompile(`(?i)^\s*data:[a-z0-9.+-]+/[a-z0-9.+-]+(?:;[a-z0-9.=+-]+)*;base64,`)
)

func isForbiddenArrayIndexPatch(act AtomicAction) bool {
	lowerID := strings.ToLower(strings.TrimSpace(act.ActionID))
	switch lowerID {
	case "json_patch", "jsonpatch", "raw_patch", "apply_json_patch", "patch":
		return true
	}
	return containsArrayIndexPatchParams(act.Params)
}

func containsArrayIndexPatchParams(params map[string]any) bool {
	if len(params) == 0 {
		return false
	}
	// Detect RFC 6902 JSON Patch shape: {"op": "replace", "path": "/items/0/..."} or {"ops": [...]} / {"patches": [...]}.
	if _, hasOp := params["op"]; hasOp {
		if pathStr, ok := params["path"].(string); ok {
			if strings.HasPrefix(pathStr, "/") || hasNumericPathSegment(pathStr) {
				return true
			}
		}
	}
	for _, listKey := range []string{"ops", "patches", "json_patch"} {
		if raw, exists := params[listKey]; exists {
			switch ops := raw.(type) {
			case []any:
				for _, elem := range ops {
					if m, ok := elem.(map[string]any); ok {
						if containsArrayIndexPatchParams(m) {
							return true
						}
					}
				}
			case []map[string]any:
				for _, m := range ops {
					if containsArrayIndexPatchParams(m) {
						return true
					}
				}
			}
		}
	}
	for _, pathKey := range []string{"path", "target_path", "field"} {
		if p, ok := params[pathKey].(string); ok && hasNumericPathSegment(p) {
			return true
		}
	}
	if _, hasIndex := params["index"]; hasIndex {
		return true
	}
	if _, hasArrayIdx := params["array_index"]; hasArrayIdx {
		return true
	}
	return false
}

func hasNumericPathSegment(p string) bool {
	if p == "" {
		return false
	}
	return jsonPointerIndexRe.MatchString(p) || bracketIndexRe.MatchString(p) || dotIndexRe.MatchString(p)
}

// ContainsInlineBase64Blob recursively inspects v and returns true if any string value
// carries an inline data:<mime>;base64,... media payload (strictly forbidden by spec §6.7).
func ContainsInlineBase64Blob(v any) bool {
	switch typed := v.(type) {
	case string:
		return inlineBase64Re.MatchString(typed)
	case map[string]any:
		for _, val := range typed {
			if ContainsInlineBase64Blob(val) {
				return true
			}
		}
	case map[string]string:
		for _, val := range typed {
			if ContainsInlineBase64Blob(val) {
				return true
			}
		}
	case []any:
		for _, elem := range typed {
			if ContainsInlineBase64Blob(elem) {
				return true
			}
		}
	case []map[string]any:
		for _, elem := range typed {
			if ContainsInlineBase64Blob(elem) {
				return true
			}
		}
	case []string:
		for _, elem := range typed {
			if ContainsInlineBase64Blob(elem) {
				return true
			}
		}
	}
	return false
}

func generateID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}
