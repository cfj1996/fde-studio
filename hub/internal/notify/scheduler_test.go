package notify

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

type staticTriggerLookup struct {
	triggers map[string]*TriggerSpec
}

func (s *staticTriggerLookup) GetTrigger(_ context.Context, packID, triggerID string) (*TriggerSpec, error) {
	t, ok := s.triggers[packID+":"+triggerID]
	if !ok {
		return nil, ErrTriggerNotFound
	}
	return t, nil
}

func buildTestTriggers() *staticTriggerLookup {
	return &staticTriggerLookup{
		triggers: map[string]*TriggerSpec{
			"store-replenish:morning-low-stock": {
				ID:              "morning-low-stock",
				PackID:          "store-replenish",
				PackVersion:     "1.0.0",
				OperationID:     "store.replenish",
				Type:            "cron",
				Schedule:        "0 8 * * *",
				AlertCondition:  "data.stock < 10",
				Channel:         "wecom",
				CardTitleExpr:   `"Low Stock Alert: " + data.sku`,
				CardSummaryExpr: `"Stock=" + string(data.stock) + ", Suggested Replenish=" + string(data.suggest_qty)`,
				Recipients:      []string{"store-mgr-01"},
			},
			"store-replenish:webhook-stock-drop": {
				ID:              "webhook-stock-drop",
				PackID:          "store-replenish",
				PackVersion:     "1.0.0",
				OperationID:     "store.replenish",
				Type:            "webhook",
				AlertCondition:  "input.stock < 5",
				Channel:         "wecom",
				CardTitleExpr:   `"Webhook Alert: " + input.sku`,
				CardSummaryExpr: `"Immediate reorder required"`,
				Recipients:      []string{"store-mgr-02"},
			},
		},
	}
}

func TestScheduler_FlowLangAlertConditionAndDispatch(t *testing.T) {
	disp := &recordingDispatcher{}
	sched, err := NewScheduler(SchedulerConfig{
		Triggers:   buildTestTriggers(),
		Dispatcher: disp,
		LockStore:  NewInMemoryCronLockStore(),
	})
	if err != nil {
		t.Fatalf("new scheduler: %v", err)
	}

	triggered, err := sched.EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T08:00", map[string]any{
		"sku":         "SKU-MILK-01",
		"stock":       int64(3),
		"suggest_qty": int64(24),
	})
	if err != nil || !triggered {
		t.Fatalf("EvaluateTrigger(low stock) = (%v, %v), want (true, nil)", triggered, err)
	}

	cards := disp.Cards()
	if len(cards) != 1 {
		t.Fatalf("expected 1 dispatched card, got %d", len(cards))
	}
	if cards[0].Title != "Low Stock Alert: SKU-MILK-01" {
		t.Fatalf("unexpected card title %q", cards[0].Title)
	}
	if cards[0].Summary != "Stock=3, Suggested Replenish=24" {
		t.Fatalf("unexpected card summary %q", cards[0].Summary)
	}

	// AlertCondition == false does not dispatch
	notFired, err := sched.EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T09:00", map[string]any{
		"sku":         "SKU-OK",
		"stock":       int64(50),
		"suggest_qty": int64(0),
	})
	if err != nil || notFired {
		t.Fatalf("EvaluateTrigger(ok stock) = (%v, %v), want (false, nil)", notFired, err)
	}
	if len(disp.Cards()) != 1 {
		t.Fatalf("expected still 1 card, got %d", len(disp.Cards()))
	}
}

func TestScheduler_MultiReplicaDistributedCronLockRace(t *testing.T) {
	sharedLock := NewInMemoryCronLockStore()
	sharedDisp := &recordingDispatcher{}
	triggers := buildTestTriggers()

	const replicas = 3
	schedulers := make([]*Scheduler, replicas)
	for i := 0; i < replicas; i++ {
		s, err := NewScheduler(SchedulerConfig{
			Triggers:   triggers,
			Dispatcher: sharedDisp,
			LockStore:  sharedLock,
		})
		if err != nil {
			t.Fatalf("replica %d: %v", i, err)
		}
		schedulers[i] = s
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	var firedCount atomic.Int32
	errs := make(chan error, replicas)
	payload := map[string]any{"sku": "SKU-RACE", "stock": int64(1), "suggest_qty": int64(30)}

	for i := 0; i < replicas; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			fired, err := schedulers[idx].EvaluateTrigger(context.Background(), "store-replenish", "morning-low-stock", "2026-12-27T08:00", payload)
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
		t.Fatalf("expected EXACTLY 1 of 3 replicas to fire, got %d", firedCount.Load())
	}
	if len(sharedDisp.Cards()) != 1 {
		t.Fatalf("expected EXACTLY 1 alert card across 3 replicas, got %d", len(sharedDisp.Cards()))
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

func (f *fakeRedisSetNX) SetNX(_ context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd {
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
