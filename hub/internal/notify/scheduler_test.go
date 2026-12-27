package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/redis/go-redis/v9"
)

type recordingDispatcher struct {
	mu    sync.Mutex
	cards []NotificationCard
}

func (d *recordingDispatcher) SendCard(_ context.Context, msg NotificationCard) error {
	d.mu.Lock()
	d.cards = append(d.cards, msg)
	d.mu.Unlock()
	return nil
}

func (d *recordingDispatcher) Cards() []NotificationCard {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]NotificationCard, len(d.cards))
	copy(out, d.cards)
	return out
}

type staticPackLookup struct {
	packs map[string]*pack.Pack
}

func (s *staticPackLookup) GetActivePack(_ context.Context, packID string) (*pack.Pack, error) {
	p, ok := s.packs[packID]
	if !ok {
		return nil, ErrPackNotFound
	}
	return p, nil
}

func buildTestStorePack(baseURL string) *pack.Pack {
	return &pack.Pack{
		Manifest: pack.Manifest{
			ID:        "store-replenish",
			Namespace: "store",
			Version:   "1.0.0",
		},
		Connectors: map[string]pack.Connector{
			"wms": {
				ID:       "wms",
				Env:      pack.EnvDev,
				BaseURL:  baseURL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"stock": {ID: "stock", Method: "GET", Path: "/stock", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Surfaces: map[string]pack.A2UISurface{
			"replenish_form": {ID: "replenish_form", Version: "1.0.0", Title: "Replenishment Draft"},
		},
		Capabilities: map[string]pack.Capability{
			"store.replenish": {
				ID:        "store.replenish",
				Name:      "Store Replenish",
				Domain:    "store",
				SurfaceID: "replenish_form",
			},
		},
		Triggers: []pack.TriggerSpec{
			{
				ID:       "morning-low-stock",
				Type:     "cron",
				Schedule: "0 8 * * *",
				Pipeline: pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "inv", Op: pack.OpCall, ConnectorID: "wms", EndpointID: "stock"}},
					Output: map[string]string{
						"sku":         "steps.inv.sku",
						"stock":       "steps.inv.stock",
						"suggest_qty": "steps.inv.suggest_qty",
					},
				},
				AlertCondition:  "draft.stock < 10",
				CapabilityID:    "store.replenish",
				Channel:         "wecom",
				CardTitleExpr:   `"Low Stock Alert: " + draft.sku`,
				CardSummaryExpr: `"Stock=" + string(draft.stock) + ", Suggested Replenish=" + string(draft.suggest_qty)`,
				Recipients:      []string{"store-mgr-01"},
			},
			{
				ID:              "webhook-stock-drop",
				Type:            "webhook",
				AlertCondition:  "input.stock < 5",
				CapabilityID:    "store.replenish",
				Channel:         "wecom",
				CardTitleExpr:   `"Webhook Alert: " + input.sku`,
				CardSummaryExpr: `"Immediate reorder required"`,
				Recipients:      []string{"store-mgr-02"},
			},
		},
	}
}

func TestScheduler_CronTriggerOpensDraftAndDispatchesCard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sku":"SKU-MILK-01","stock":3,"suggest_qty":24}`))
	}))
	defer srv.Close()

	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("cel: %v", err)
	}
	wsBus := workspace.NewStateBus(workspace.NewInMemoryWorkspaceStore(), workspace.NewInMemoryBroadcaster(), celEng)
	disp := &recordingDispatcher{}
	p := buildTestStorePack(srv.URL)

	sched, err := NewScheduler(SchedulerConfig{
		Packs:            &staticPackLookup{packs: map[string]*pack.Pack{p.Manifest.ID: p}},
		Executor:         pipeline.NewExecutor(celEng, srv.Client(), auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{Secrets: auth.NewStaticSecretResolver(map[string]string{"wms": "wms-secret"})})),
		CEL:              celEng,
		WorkspaceBus:     wsBus,
		Dispatcher:       disp,
		LockStore:        NewInMemoryCronLockStore(),
		WorkspaceBaseURL: "https://hub.example.internal/h5",
	})
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}

	triggered, err := sched.EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T08:00", nil)
	if err != nil {
		t.Fatalf("evaluate trigger: %v", err)
	}
	if !triggered {
		t.Fatalf("expected trigger to fire when stock=3 < 10")
	}

	cards := disp.Cards()
	if len(cards) != 1 {
		t.Fatalf("expected 1 dispatched card, got %d", len(cards))
	}
	card := cards[0]
	if card.Title != "Low Stock Alert: SKU-MILK-01" {
		t.Fatalf("unexpected card title %q", card.Title)
	}
	if card.WorkspaceID == "" || !strings.HasPrefix(card.WorkspaceURL, "https://hub.example.internal/h5/workspaces/") {
		t.Fatalf("expected pre-opened workspace URL in card, got id=%q url=%q", card.WorkspaceID, card.WorkspaceURL)
	}

	// Verify draft workspace exists in StateBus with the pipeline output.
	ws, err := wsBus.Get(context.Background(), card.WorkspaceID, "store-mgr-01", "store")
	if err != nil {
		t.Fatalf("get pre-opened workspace: %v", err)
	}
	if ws.PackVersion != "1.0.0" || ws.SurfaceID != "replenish_form" {
		t.Fatalf("expected pinned pack/surface on workspace, got %+v", ws)
	}
	if ws.DataModel["sku"] != "SKU-MILK-01" {
		t.Fatalf("expected pipeline output in workspace DataModel, got %+v", ws.DataModel)
	}
}

func TestScheduler_AlertConditionFalseDoesNotOpenDraftOrDispatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sku":"SKU-OK","stock":50,"suggest_qty":0}`))
	}))
	defer srv.Close()

	celEng, _ := celengine.NewEngine()
	wsStore := workspace.NewInMemoryWorkspaceStore()
	wsBus := workspace.NewStateBus(wsStore, workspace.NewInMemoryBroadcaster(), celEng)
	disp := &recordingDispatcher{}
	p := buildTestStorePack(srv.URL)

	sched, err := NewScheduler(SchedulerConfig{
		Packs:            &staticPackLookup{packs: map[string]*pack.Pack{p.Manifest.ID: p}},
		Executor:         pipeline.NewExecutor(celEng, srv.Client(), auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{Secrets: auth.NewStaticSecretResolver(map[string]string{"wms": "wms-secret"})})),
		CEL:              celEng,
		WorkspaceBus:     wsBus,
		Dispatcher:       disp,
		LockStore:        NewInMemoryCronLockStore(),
		WorkspaceBaseURL: "https://hub.example.internal/h5",
	})
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}

	triggered, err := sched.EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T08:00", nil)
	if err != nil {
		t.Fatalf("evaluate trigger: %v", err)
	}
	if triggered {
		t.Fatalf("expected trigger NOT to fire when stock=50 >= 10")
	}
	if len(disp.Cards()) != 0 {
		t.Fatalf("expected 0 cards, got %d", len(disp.Cards()))
	}
	list, _ := wsBus.ListByOwner(context.Background(), "store-mgr-01")
	if len(list) != 0 {
		t.Fatalf("expected 0 workspaces opened when alert predicate is false, got %d", len(list))
	}
}

func TestScheduler_WebhookTriggerOpensDraftAndDeduplicates(t *testing.T) {
	celEng, _ := celengine.NewEngine()
	wsBus := workspace.NewStateBus(workspace.NewInMemoryWorkspaceStore(), workspace.NewInMemoryBroadcaster(), celEng)
	disp := &recordingDispatcher{}
	p := buildTestStorePack("http://127.0.0.1:0")

	sched, err := NewScheduler(SchedulerConfig{
		Packs:            &staticPackLookup{packs: map[string]*pack.Pack{p.Manifest.ID: p}},
		Executor:         pipeline.NewExecutor(celEng, nil, nil),
		CEL:              celEng,
		WorkspaceBus:     wsBus,
		Dispatcher:       disp,
		LockStore:        NewInMemoryCronLockStore(),
		WorkspaceBaseURL: "https://hub.example.internal/h5",
	})
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}

	payload := map[string]any{"sku": "SKU-WH-9", "stock": 2}
	fired1, err := sched.EvaluateTrigger(context.Background(), "store-replenish", "webhook-stock-drop", "evt-999", payload)
	if err != nil || !fired1 {
		t.Fatalf("first webhook trigger should fire: fired=%v err=%v", fired1, err)
	}
	// Duplicate delivery with same event slot must be deduplicated.
	fired2, err := sched.EvaluateTrigger(context.Background(), "store-replenish", "webhook-stock-drop", "evt-999", payload)
	if err != nil || fired2 {
		t.Fatalf("duplicate webhook slot must not fire twice: fired=%v err=%v", fired2, err)
	}
	if len(disp.Cards()) != 1 {
		t.Fatalf("expected exactly 1 card, got %d", len(disp.Cards()))
	}
}

func TestScheduler_MultiReplicaDistributedCronLockRace(t *testing.T) {
	var upstreamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sku": "SKU-RACE", "stock": 1, "suggest_qty": 30})
	}))
	defer srv.Close()

	celEng, _ := celengine.NewEngine()
	sharedLock := NewInMemoryCronLockStore()
	sharedWS := workspace.NewStateBus(workspace.NewInMemoryWorkspaceStore(), workspace.NewInMemoryBroadcaster(), celEng)
	sharedDisp := &recordingDispatcher{}
	p := buildTestStorePack(srv.URL)

	// Spin up 3 independent Hub replica Scheduler instances sharing the distributed lock store.
	const replicas = 3
	schedulers := make([]*Scheduler, replicas)
	for i := 0; i < replicas; i++ {
		s, err := NewScheduler(SchedulerConfig{
			Packs:            &staticPackLookup{packs: map[string]*pack.Pack{p.Manifest.ID: p}},
			Executor:         pipeline.NewExecutor(celEng, srv.Client(), auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{Secrets: auth.NewStaticSecretResolver(map[string]string{"wms": "wms-secret"})})),
			CEL:              celEng,
			WorkspaceBus:     sharedWS,
			Dispatcher:       sharedDisp,
			LockStore:        sharedLock,
			WorkspaceBaseURL: "https://hub.example.internal/h5",
		})
		if err != nil {
			t.Fatalf("replica %d new scheduler: %v", i, err)
		}
		schedulers[i] = s
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var firedCount atomic.Int32
	errs := make(chan error, replicas)

	for i := 0; i < replicas; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			fired, err := schedulers[idx].EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T08:00", nil)
			if err != nil {
				errs <- err
				return
			}
			if fired {
				firedCount.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("replica error: %v", err)
	}
	if firedCount.Load() != 1 {
		t.Fatalf("expected EXACTLY 1 of 3 replicas to fire for same timeSlot, got %d", firedCount.Load())
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("expected upstream pipeline called EXACTLY ONCE across 3 replicas, got %d", upstreamCalls.Load())
	}
	if len(sharedDisp.Cards()) != 1 {
		t.Fatalf("expected EXACTLY 1 alert card across 3 replicas, got %d", len(sharedDisp.Cards()))
	}

	// Next timeSlot (09:00) MUST acquire a fresh lock and dispatch cleanly.
	firedNext, err := schedulers[2].EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T09:00", nil)
	if err != nil || !firedNext {
		t.Fatalf("expected next timeSlot to fire cleanly: fired=%v err=%v", firedNext, err)
	}
	if len(sharedDisp.Cards()) != 2 {
		t.Fatalf("expected 2 total cards across 2 distinct time slots, got %d", len(sharedDisp.Cards()))
	}
}

func TestCronLockStore_InMemoryTTLExpiration(t *testing.T) {
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	store := NewInMemoryCronLockStoreWithClock(func() time.Time { return now })

	ok, err := store.Acquire(context.Background(), "p1", "t1", "slot-1", 5*time.Minute)
	if err != nil || !ok {
		t.Fatalf("first acquire must succeed: ok=%v err=%v", ok, err)
	}
	ok, err = store.Acquire(context.Background(), "p1", "t1", "slot-1", 5*time.Minute)
	if err != nil || ok {
		t.Fatalf("second acquire before TTL must fail: ok=%v err=%v", ok, err)
	}
	now = now.Add(6 * time.Minute)
	ok, err = store.Acquire(context.Background(), "p1", "t1", "slot-1", 5*time.Minute)
	if err != nil || !ok {
		t.Fatalf("acquire after TTL must succeed: ok=%v err=%v", ok, err)
	}
}

type fakeRedisSetNX struct {
	mu   sync.Mutex
	keys map[string]string
	ttls map[string]time.Duration
}

func (f *fakeRedisSetNX) SetNX(ctx context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys == nil {
		f.keys = make(map[string]string)
		f.ttls = make(map[string]time.Duration)
	}
	if _, exists := f.keys[key]; exists {
		return redis.NewBoolResult(false, nil)
	}
	f.keys[key] = value.(string)
	f.ttls[key] = expiration
	return redis.NewBoolResult(true, nil)
}

func TestRedisCronLockStore_SetNX(t *testing.T) {
	fake := &fakeRedisSetNX{}
	r1 := NewRedisCronLockStoreWithClient(fake, "replica-1")
	r2 := NewRedisCronLockStoreWithClient(fake, "replica-2")

	ok1, err := r1.Acquire(context.Background(), "store-pack", "trig-1", "2026-12-27T08:00", 10*time.Minute)
	if err != nil || !ok1 {
		t.Fatalf("replica-1 SetNX should win: ok=%v err=%v", ok1, err)
	}
	ok2, err := r2.Acquire(context.Background(), "store-pack", "trig-1", "2026-12-27T08:00", 10*time.Minute)
	if err != nil || ok2 {
		t.Fatalf("replica-2 SetNX must lose for same timeSlot: ok=%v err=%v", ok2, err)
	}
	expectedKey := CronLockKey("store-pack", "trig-1", "2026-12-27T08:00")
	if fake.keys[expectedKey] != "replica-1" || fake.ttls[expectedKey] != 10*time.Minute {
		t.Fatalf("unexpected redis key/ttl state: %+v %+v", fake.keys, fake.ttls)
	}
}
