package workspace

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestStateBus_OptimisticLockConflictReturnsLatestState(t *testing.T) {
	ctx := context.Background()
	bus := NewStateBus(nil, nil, nil)

	ws, err := bus.Open(ctx, OpenRequest{
		Namespace:      "store",
		PackID:         "store-replenish",
		PackVersion:    "1.2.0",
		SurfaceID:      "discount_form",
		SurfaceVersion: "2.0.0",
		ConversationID: "conv-1",
		OwnerID:        "user-alice",
		SiteID:         "site-sh-01",
		DataModel: map[string]any{
			"items": []any{
				map[string]any{"sku_id": "SKU-001", "sale_price": 100.0, "cost_price": 80.0},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if ws.Version != 1 {
		t.Fatalf("expected version 1, got %d", ws.Version)
	}

	// Human edits canvas: version 1 -> 2 using stable sku_id.
	updated, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "store", AtomicAction{
		ActionID:    "update_sku_price",
		BaseVersion: 1,
		ActorKind:   "human",
		Params: map[string]any{
			"sku_id":     "SKU-001",
			"sale_price": 92.0,
		},
	})
	if err != nil {
		t.Fatalf("ApplyAction v1->v2 failed: %v", err)
	}
	if updated.Version != 2 {
		t.Fatalf("expected version 2, got %d", updated.Version)
	}

	// Stale Agent action with base_version=1 must fail with ErrVersionConflict embedding latest v2 snapshot.
	_, err = bus.ApplyAction(ctx, ws.ID, "user-alice", "store", AtomicAction{
		ActionID:    "update_sku_price",
		BaseVersion: 1,
		ActorKind:   "agent",
		Params: map[string]any{
			"sku_id":     "SKU-001",
			"sale_price": 88.0,
		},
	})
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}

	var conflict *VersionConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected *VersionConflictError, got %T", err)
	}
	if conflict.CurrentVersion != 2 || conflict.ExpectedVersion != 1 {
		t.Fatalf("unexpected conflict versions: %+v", conflict)
	}
	if conflict.Latest == nil || conflict.Latest.Version != 2 {
		t.Fatalf("conflict must embed latest v2 workspace snapshot, got %+v", conflict.Latest)
	}
	items := conflict.Latest.DataModel["items"].([]any)
	first := items[0].(map[string]any)
	if first["sale_price"] != 92.0 {
		t.Fatalf("expected embedded snapshot sale_price=92.0, got %v", first["sale_price"])
	}
}

func TestStateBus_EnforcesOwnerAndNamespaceIsolation(t *testing.T) {
	ctx := context.Background()
	bus := NewStateBus(nil, nil, nil)

	ws, err := bus.Open(ctx, OpenRequest{
		Namespace:      "store",
		PackID:         "store-replenish",
		PackVersion:    "1.0.0",
		SurfaceID:      "replenish_sheet",
		SurfaceVersion: "1.0.0",
		ConversationID: "conv-iso",
		OwnerID:        "user-alice",
		DataModel:      map[string]any{"title": "Alice Draft"},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// User B attempting to read User A's workspace -> ErrForbiddenOwner.
	if _, err := bus.Get(ctx, ws.ID, "user-bob", "store"); !errors.Is(err, ErrForbiddenOwner) {
		t.Fatalf("expected ErrForbiddenOwner for User B Get, got %v", err)
	}
	// User B attempting to mutate User A's workspace -> ErrForbiddenOwner.
	if _, err := bus.ApplyAction(ctx, ws.ID, "user-bob", "store", AtomicAction{
		ActionID:    "update_title",
		BaseVersion: 1,
		Params:      map[string]any{"title": "Hijacked"},
	}); !errors.Is(err, ErrForbiddenOwner) {
		t.Fatalf("expected ErrForbiddenOwner for User B ApplyAction, got %v", err)
	}

	// Pack B (namespace "mall") attempting to access Pack A's ("store") workspace -> ErrNamespaceViolation.
	if _, err := bus.Get(ctx, ws.ID, "user-alice", "mall"); !errors.Is(err, ErrNamespaceViolation) {
		t.Fatalf("expected ErrNamespaceViolation for Pack B Get, got %v", err)
	}
	if _, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", AtomicAction{
		ActionID:    "update_title",
		BaseVersion: 1,
		Params:      map[string]any{"title": "Cross-pack"},
	}); !errors.Is(err, ErrNamespaceViolation) {
		t.Fatalf("expected ErrNamespaceViolation for Pack B ApplyAction, got %v", err)
	}
}

func TestStateBus_MultiWorkspaceTabsAndUniqueFocus(t *testing.T) {
	ctx := context.Background()
	bus := NewStateBus(nil, nil, nil)

	wsA, err := bus.Open(ctx, OpenRequest{
		WorkspaceID:    "ws-tab-a",
		Namespace:      "mall",
		PackID:         "mall-listing",
		PackVersion:    "1.0.0",
		SurfaceID:      "listing_form",
		SurfaceVersion: "1.0.0",
		Title:          "Product Listing",
		ConversationID: "conv-tabs",
		OwnerID:        "user-alice",
		DataModel:      map[string]any{"sku": "SKU-A"},
	})
	if err != nil {
		t.Fatalf("Open wsA failed: %v", err)
	}
	if !wsA.IsActive {
		t.Fatalf("wsA should start active")
	}

	wsB, err := bus.Open(ctx, OpenRequest{
		WorkspaceID:    "ws-tab-b",
		Namespace:      "mall",
		PackID:         "mall-listing",
		PackVersion:    "1.0.0",
		SurfaceID:      "floor_subset",
		SurfaceVersion: "1.0.0",
		Title:          "Mall Floor",
		ConversationID: "conv-tabs",
		OwnerID:        "user-alice",
		DataModel:      map[string]any{"floor": "F1"},
	})
	if err != nil {
		t.Fatalf("Open wsB failed: %v", err)
	}
	if !wsB.IsActive {
		t.Fatalf("wsB should be active upon open")
	}

	// ListByConversation returns both summaries with unique isActive focus on B; A's draft is preserved.
	tabs, err := bus.ListByConversation(ctx, "conv-tabs", "user-alice")
	if err != nil {
		t.Fatalf("ListByConversation failed: %v", err)
	}
	if len(tabs) != 2 {
		t.Fatalf("expected 2 tabs, got %d", len(tabs))
	}
	activeMap := map[string]bool{}
	for _, tab := range tabs {
		activeMap[tab.ID] = tab.IsActive
	}
	if activeMap["ws-tab-a"] || !activeMap["ws-tab-b"] {
		t.Fatalf("expected unique focus on ws-tab-b, got %+v", activeMap)
	}

	// Verify A's draft is still intact.
	gotA, err := bus.Get(ctx, "ws-tab-a", "user-alice", "mall")
	if err != nil || gotA.DataModel["sku"] != "SKU-A" {
		t.Fatalf("wsA draft should remain intact, got %+v, err=%v", gotA, err)
	}

	// SetActive switches focus back to A.
	if err := bus.SetActive(ctx, "conv-tabs", "ws-tab-a", "user-alice"); err != nil {
		t.Fatalf("SetActive failed: %v", err)
	}
	tabs, _ = bus.ListByConversation(ctx, "conv-tabs", "user-alice")
	activeMap = map[string]bool{}
	for _, tab := range tabs {
		activeMap[tab.ID] = tab.IsActive
	}
	if !activeMap["ws-tab-a"] || activeMap["ws-tab-b"] {
		t.Fatalf("expected focus flipped to ws-tab-a, got %+v", activeMap)
	}

	// ListByOwner powers Inbox "My Drafts" across conversations and excludes archived drafts.
	_, err = bus.Open(ctx, OpenRequest{
		WorkspaceID:    "ws-other-conv",
		Namespace:      "store",
		PackID:         "store-replenish",
		PackVersion:    "1.0.0",
		SurfaceID:      "replenish",
		SurfaceVersion: "1.0.0",
		ConversationID: "conv-other",
		OwnerID:        "user-alice",
		DataModel:      map[string]any{"qty": 10},
	})
	if err != nil {
		t.Fatalf("Open ws-other-conv failed: %v", err)
	}
	drafts, err := bus.ListByOwner(ctx, "user-alice")
	if err != nil || len(drafts) != 3 {
		t.Fatalf("expected 3 owner drafts, got %d (err=%v)", len(drafts), err)
	}

	if _, err := bus.Archive(ctx, "ws-other-conv", "user-alice", "store"); err != nil {
		t.Fatalf("Archive failed: %v", err)
	}
	drafts, err = bus.ListByOwner(ctx, "user-alice")
	if err != nil || len(drafts) != 2 {
		t.Fatalf("expected 2 non-archived owner drafts after archive, got %d (err=%v)", len(drafts), err)
	}
}

func TestStateBus_WebSocketBroadcastAndReconnectCatchUp(t *testing.T) {
	ctx := context.Background()
	bus := NewStateBus(nil, nil, nil)

	ws, err := bus.Open(ctx, OpenRequest{
		Namespace:      "mall",
		PackID:         "mall-listing",
		PackVersion:    "1.0.0",
		SurfaceID:      "floor_editor",
		SurfaceVersion: "1.1.0",
		ConversationID: "conv-ws",
		OwnerID:        "user-alice",
		DataModel:      map[string]any{"title": "v1"},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws/{id}", bus.ServeWS)
	mux.HandleFunc("/sse/{id}", bus.ServeSSE)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Unauthorized user must be rejected before WS upgrade with 403.
	req403, _ := http.NewRequest(http.MethodGet, srv.URL+"/ws/"+ws.ID+"?owner_id=user-eve&namespace=mall", nil)
	resp403, err := http.DefaultClient.Do(req403)
	if err != nil {
		t.Fatalf("http request failed: %v", err)
	}
	resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong owner on WS, got %d", resp403.StatusCode)
	}

	// Connect live WS client at last_version=1 (already up-to-date, so waits for live updates).
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/" + ws.ID + "?owner_id=user-alice&namespace=mall&last_version=1"
	dialCtx, cancelDial := context.WithTimeout(ctx, 5*time.Second)
	defer cancelDial()
	conn, _, err := websocket.Dial(dialCtx, wsURL, nil)
	if err != nil {
		t.Fatalf("WS dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	// Apply action v1 -> v2 and verify live WS push.
	if _, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", AtomicAction{
		ActionID:    "update_floor_title",
		BaseVersion: 1,
		ActorKind:   "agent",
		Params:      map[string]any{"title": "v2 live"},
	}); err != nil {
		t.Fatalf("ApplyAction v2 failed: %v", err)
	}

	var liveEv StateEvent
	readCtx, cancelRead := context.WithTimeout(ctx, 3*time.Second)
	defer cancelRead()
	if err := wsjson.Read(readCtx, conn, &liveEv); err != nil {
		t.Fatalf("WS read live event failed: %v", err)
	}
	if liveEv.Type != EventTypeStateUpdated || liveEv.Version != 2 || liveEv.Workspace.DataModel["title"] != "v2 live" {
		t.Fatalf("unexpected live WS event: %+v", liveEv)
	}

	// Advance workspace to v3.
	if _, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", AtomicAction{
		ActionID:    "update_floor_title",
		BaseVersion: 2,
		ActorKind:   "human",
		Params:      map[string]any{"title": "v3 catchup"},
	}); err != nil {
		t.Fatalf("ApplyAction v3 failed: %v", err)
	}

	// New WS client reconnecting with last_version=1 must immediately receive catch-up snapshot at v3.
	conn2, _, err := websocket.Dial(dialCtx, wsURL, nil)
	if err != nil {
		t.Fatalf("WS reconnect dial failed: %v", err)
	}
	defer conn2.Close(websocket.StatusNormalClosure, "")

	var catchupEv StateEvent
	readCtx2, cancelRead2 := context.WithTimeout(ctx, 3*time.Second)
	defer cancelRead2()
	if err := wsjson.Read(readCtx2, conn2, &catchupEv); err != nil {
		t.Fatalf("WS read catch-up event failed: %v", err)
	}
	if catchupEv.Type != EventTypeSnapshot || catchupEv.Version != 3 || catchupEv.Workspace.DataModel["title"] != "v3 catchup" {
		t.Fatalf("expected immediate v3 snapshot catch-up, got %+v", catchupEv)
	}

	// Also verify ServeSSE reconnect catch-up.
	sseCtx, cancelSSE := context.WithTimeout(ctx, 3*time.Second)
	defer cancelSSE()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/sse/"+ws.ID+"?owner_id=user-alice&namespace=mall&last_version=1", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE request failed: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.Contains(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE status/header: %d %q", sseResp.StatusCode, sseResp.Header.Get("Content-Type"))
	}
	scanner := bufio.NewScanner(sseResp.Body)
	var dataLine string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") {
			dataLine = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if dataLine == "" {
		t.Fatalf("expected SSE data line")
	}
	var sseEv StateEvent
	if err := json.Unmarshal([]byte(dataLine), &sseEv); err != nil {
		t.Fatalf("unmarshal SSE event: %v", err)
	}
	if sseEv.Type != EventTypeSnapshot || sseEv.Version != 3 {
		t.Fatalf("unexpected SSE catch-up event: %+v", sseEv)
	}
}

// mockPubSubBroker simulates a shared Redis Pub/Sub broker across multiple Hub instances.
type mockPubSubBroker struct {
	mu      sync.RWMutex
	nextID  uint64
	subs    map[string]map[uint64]chan []byte
	pubLogs []string
}

func newMockPubSubBroker() *mockPubSubBroker {
	return &mockPubSubBroker{
		subs: make(map[string]map[uint64]chan []byte),
	}
}

func (m *mockPubSubBroker) Publish(_ context.Context, channel string, payload []byte) error {
	m.mu.Lock()
	m.pubLogs = append(m.pubLogs, channel)
	targets := make([]chan []byte, 0, len(m.subs[channel]))
	for _, ch := range m.subs[channel] {
		targets = append(targets, ch)
	}
	m.mu.Unlock()

	for _, ch := range targets {
		cp := append([]byte(nil), payload...)
		select {
		case ch <- cp:
		default:
		}
	}
	return nil
}

func (m *mockPubSubBroker) Subscribe(_ context.Context, channel string) (<-chan []byte, func() error, error) {
	ch := make(chan []byte, 16)
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	if m.subs[channel] == nil {
		m.subs[channel] = make(map[uint64]chan []byte)
	}
	m.subs[channel][id] = ch
	m.mu.Unlock()

	var once sync.Once
	closeFn := func() error {
		once.Do(func() {
			m.mu.Lock()
			if c, ok := m.subs[channel][id]; ok {
				delete(m.subs[channel], id)
				close(c)
			}
			m.mu.Unlock()
		})
		return nil
	}
	return ch, closeFn, nil
}

func TestStateBus_RedisPubSubBroadcasterCrossInstanceContract(t *testing.T) {
	ctx := context.Background()
	sharedStore := NewInMemoryWorkspaceStore()
	broker := newMockPubSubBroker()

	// Two independent Hub replicas sharing store + Redis Pub/Sub broker.
	bcA := NewRedisPubSubBroadcasterWithTransport(broker, "")
	defer bcA.Close()
	bcB := NewRedisPubSubBroadcasterWithTransport(broker, "")
	defer bcB.Close()

	busA := NewStateBus(sharedStore, bcA, nil)
	busB := NewStateBus(sharedStore, bcB, nil)

	ws, err := busA.Open(ctx, OpenRequest{
		WorkspaceID: "ws-ha-1",
		Namespace:   "store",
		PackID:      "store-replenish",
		PackVersion: "1.0.0",
		OwnerID:     "user-alice",
		DataModel:   map[string]any{"qty": 10},
	})
	if err != nil {
		t.Fatalf("Open on Instance A failed: %v", err)
	}

	// Verify canonical Redis key naming contract.
	if gotKey := WorkspaceRedisKey(ws.Namespace, ws.ID); gotKey != "fde:ws:store:ws-ha-1" {
		t.Fatalf("unexpected Redis workspace key: %q", gotKey)
	}
	if gotChan := bcB.EventChannel(ws.ID); gotChan != "fde:ws:events:ws-ha-1" {
		t.Fatalf("unexpected Redis pubsub channel: %q", gotChan)
	}

	// Mobile client connects to Instance B.
	eventsB, unsubB := busB.Subscribe(ws.ID, ws.Version)
	defer unsubB()

	// Write arrives at Instance A -> must fan out through Redis Pub/Sub to Instance B subscriber.
	if _, err := busA.ApplyAction(ctx, ws.ID, "user-alice", "store", AtomicAction{
		ActionID:    "set_qty",
		BaseVersion: 1,
		ActorKind:   "agent",
		Params:      map[string]any{"qty": 25},
	}); err != nil {
		t.Fatalf("ApplyAction on Instance A failed: %v", err)
	}

	select {
	case ev := <-eventsB:
		if ev.Type != EventTypeStateUpdated || ev.Version != 2 {
			t.Fatalf("unexpected cross-instance event: %+v", ev)
		}
		// JSON round-trip converts numbers to float64.
		if ev.Workspace.DataModel["qty"] != float64(25) {
			t.Fatalf("expected qty=25 on Instance B, got %v", ev.Workspace.DataModel["qty"])
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for cross-instance Pub/Sub event on Instance B")
	}
}

func TestStateBus_UndoRestoresPreviousDraftAndIncrementsVersion(t *testing.T) {
	ctx := context.Background()
	bus := NewStateBus(nil, nil, nil)

	ws, err := bus.Open(ctx, OpenRequest{
		Namespace:   "store",
		PackID:      "store-replenish",
		PackVersion: "1.0.0",
		OwnerID:     "user-alice",
		DataModel:   map[string]any{"step": 0},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// Apply 25 edits to verify UndoStack cap at 20 entries.
	cur := ws
	for i := 1; i <= 25; i++ {
		cur, err = bus.ApplyAction(ctx, ws.ID, "user-alice", "store", AtomicAction{
			ActionID:    "set_step",
			BaseVersion: cur.Version,
			Params:      map[string]any{"step": i},
		})
		if err != nil {
			t.Fatalf("ApplyAction %d failed: %v", i, err)
		}
	}
	if cur.Version != 26 {
		t.Fatalf("expected version 26, got %d", cur.Version)
	}
	if len(cur.UndoStack) != MaxUndoEntries {
		t.Fatalf("expected UndoStack capped at %d, got %d", MaxUndoEntries, len(cur.UndoStack))
	}

	// Undo restores previous draft (step=24) while monotonically incrementing version to 27.
	undone, err := bus.Undo(ctx, ws.ID, "user-alice")
	if err != nil {
		t.Fatalf("Undo failed: %v", err)
	}
	if undone.Version != 27 {
		t.Fatalf("expected monotonic version 27 after Undo, got %d", undone.Version)
	}
	if undone.DataModel["step"] != 24 {
		t.Fatalf("expected restored step=24, got %v", undone.DataModel["step"])
	}
	if len(undone.UndoStack) != MaxUndoEntries-1 {
		t.Fatalf("expected undo stack size %d, got %d", MaxUndoEntries-1, len(undone.UndoStack))
	}
}

func TestStateBus_VersionPinningAndArchive(t *testing.T) {
	ctx := context.Background()
	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	bus := NewStateBus(nil, nil, celEng)

	ws, err := bus.Open(ctx, OpenRequest{
		Namespace:      "mall",
		PackID:         "mall-listing",
		PackVersion:    "2.3.1",
		SurfaceID:      "product_card",
		SurfaceVersion: "4.0.0",
		OwnerID:        "user-alice",
		DataModel:      map[string]any{"name": "Sneaker"},
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if ws.PackVersion != "2.3.1" || ws.SurfaceVersion != "4.0.0" {
		t.Fatalf("expected pinned versions 2.3.1/4.0.0, got %s/%s", ws.PackVersion, ws.SurfaceVersion)
	}

	archived, err := bus.Archive(ctx, ws.ID, "user-alice", "mall")
	if err != nil {
		t.Fatalf("Archive failed: %v", err)
	}
	if archived.Status != StatusArchived || archived.IsActive || archived.Version != 2 {
		t.Fatalf("unexpected archived workspace state: %+v", archived)
	}
	if archived.PackVersion != "2.3.1" || archived.SurfaceVersion != "4.0.0" {
		t.Fatalf("pinned versions must remain intact after archive")
	}

	// Mutations on archived workspace must fail.
	if _, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", AtomicAction{
		ActionID:    "rename",
		BaseVersion: archived.Version,
		Params:      map[string]any{"name": "Blocked"},
	}); !errors.Is(err, ErrWorkspaceArchived) {
		t.Fatalf("expected ErrWorkspaceArchived, got %v", err)
	}
}

func TestStateBus_RejectsInlineBase64MediaBlobsAndArrayIndexPatch(t *testing.T) {
	ctx := context.Background()
	bus := NewStateBus(nil, nil, nil)

	// Open with inline base64 data URI must fail with ErrRawMediaBlobForbidden.
	_, err := bus.Open(ctx, OpenRequest{
		Namespace: "mall",
		PackID:    "mall-listing",
		OwnerID:   "user-alice",
		DataModel: map[string]any{
			"main_image": "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAUA",
		},
	})
	if !errors.Is(err, ErrRawMediaBlobForbidden) {
		t.Fatalf("expected ErrRawMediaBlobForbidden on Open, got %v", err)
	}

	// Structured AssetRef is allowed.
	ws, err := bus.Open(ctx, OpenRequest{
		Namespace: "mall",
		PackID:    "mall-listing",
		OwnerID:   "user-alice",
		DataModel: map[string]any{
			"slots": []any{
				map[string]any{"slot_id": "slot-hero-1", "sku_id": "SKU-100"},
			},
			"main_image": map[string]any{
				"asset_id":   "ast_123",
				"mode":       "r1_direct_oss",
				"object_key": "staging/mall/ws1/ast_123.jpg",
				"mime":       "image/jpeg",
			},
		},
	})
	if err != nil {
		t.Fatalf("Open with structured AssetRef should succeed, got %v", err)
	}

	// ApplyAction attempting to inject nested inline Base64 image must fail with ErrRawMediaBlobForbidden.
	_, err = bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", AtomicAction{
		ActionID:    "attach_product_image",
		BaseVersion: 1,
		Params: map[string]any{
			"attachments": []any{
				map[string]any{"url": "DATA:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD"},
			},
		},
	})
	if !errors.Is(err, ErrRawMediaBlobForbidden) {
		t.Fatalf("expected ErrRawMediaBlobForbidden on ApplyAction, got %v", err)
	}

	// Raw array-index JSON Patch attempts must be rejected with ErrArrayIndexPatchForbidden.
	forbiddenPatches := []AtomicAction{
		{
			ActionID:    "json_patch",
			BaseVersion: 1,
			Params:      map[string]any{"op": "replace", "path": "/slots/0/sku_id", "value": "SKU-999"},
		},
		{
			ActionID:    "replace_slot_sku",
			BaseVersion: 1,
			Params:      map[string]any{"path": "/slots/0/sku_id", "value": "SKU-999"},
		},
		{
			ActionID:    "replace_slot_sku",
			BaseVersion: 1,
			Params:      map[string]any{"field": "slots[0].sku_id", "value": "SKU-999"},
		},
		{
			ActionID:    "replace_slot_sku",
			BaseVersion: 1,
			Params:      map[string]any{"index": 0, "sku_id": "SKU-999"},
		},
	}
	for i, bad := range forbiddenPatches {
		if _, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", bad); !errors.Is(err, ErrArrayIndexPatchForbidden) {
			t.Fatalf("case %d: expected ErrArrayIndexPatchForbidden, got %v", i, err)
		}
	}

	// Stable-ID semantic action succeeds.
	updated, err := bus.ApplyAction(ctx, ws.ID, "user-alice", "mall", AtomicAction{
		ActionID:    "replace_slot_sku",
		BaseVersion: 1,
		Params: map[string]any{
			"slot_id": "slot-hero-1",
			"sku_id":  "SKU-200",
		},
	})
	if err != nil {
		t.Fatalf("stable-ID semantic action should succeed, got %v", err)
	}
	slots := updated.DataModel["slots"].([]any)
	slot0 := slots[0].(map[string]any)
	if slot0["sku_id"] != "SKU-200" {
		t.Fatalf("expected slot-hero-1 sku_id=SKU-200, got %v", slot0["sku_id"])
	}
}
