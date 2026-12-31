package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/flowlang"
	"github.com/redis/go-redis/v9"
)

const (
	// DefaultCronLockTTL is the default distributed lock TTL preventing duplicate alert cards across Hub replicas.
	DefaultCronLockTTL = 10 * time.Minute
)

var (
	// ErrTriggerNotFound is returned when triggerID is not registered for the target pack.
	ErrTriggerNotFound = errors.New("notify: trigger not found")
	// ErrInvalidConfig is returned when required SchedulerConfig dependencies are missing.
	ErrInvalidConfig = errors.New("notify: invalid scheduler config")
	// ErrMissingTimeSlot is returned when EvaluateTrigger is called with an empty timeSlot.
	ErrMissingTimeSlot = errors.New("notify: timeSlot is required")
)

// TriggerSpec defines a proactive Cron or Webhook alert rule evaluated via FlowLang expressions.
type TriggerSpec struct {
	ID              string   `json:"id"`
	PackID          string   `json:"pack_id"`
	PackVersion     string   `json:"pack_version,omitempty"`
	OperationID     string   `json:"operation_id,omitempty"`
	Type            string   `json:"type"` // "cron" | "webhook"
	Schedule        string   `json:"schedule,omitempty"`
	AlertCondition  string   `json:"alert_condition,omitempty"`
	Channel         string   `json:"channel"`
	CardTitleExpr   string   `json:"card_title_expr,omitempty"`
	CardSummaryExpr string   `json:"card_summary_expr,omitempty"`
	Recipients      []string `json:"recipients,omitempty"`
}

// TriggerLookup resolves a proactive trigger definition by (packID, triggerID).
type TriggerLookup interface {
	GetTrigger(ctx context.Context, packID, triggerID string) (*TriggerSpec, error)
}

// NotificationCard is the channel-agnostic proactive alert payload sent to WeCom, DingTalk, or App Push.
type NotificationCard struct {
	TriggerID   string         `json:"trigger_id"`
	PackID      string         `json:"pack_id"`
	PackVersion string         `json:"pack_version,omitempty"`
	OperationID string         `json:"operation_id,omitempty"`
	TimeSlot    string         `json:"time_slot"`
	Channel     string         `json:"channel"`
	Recipients  []string       `json:"recipients,omitempty"`
	Title       string         `json:"title"`
	Summary     string         `json:"summary"`
	Data        map[string]any `json:"data,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
}

// ChannelDispatcher delivers proactive NotificationCards to an external channel.
type ChannelDispatcher interface {
	SendCard(ctx context.Context, msg NotificationCard) error
}

// CronLockStore coordinates multi-replica Hub instances so only 1 replica executes a given (pack_id, trigger_id, time_slot).
type CronLockStore interface {
	Acquire(ctx context.Context, packID, triggerID, timeSlot string, ttl time.Duration) (bool, error)
}

// CronLockKey builds the canonical Redis key for a distributed Cron/Webhook deduplication lock.
func CronLockKey(packID, triggerID, timeSlot string) string {
	return "fde:cron:lock:" + packID + ":" + triggerID + ":" + timeSlot
}

// InMemoryCronLockStore is a concurrency-safe CronLockStore for unit tests and single-instance dev mode.
type InMemoryCronLockStore struct {
	mu    sync.Mutex
	locks map[string]time.Time
	now   func() time.Time
}

// NewInMemoryCronLockStore creates an InMemoryCronLockStore using time.Now.
func NewInMemoryCronLockStore() *InMemoryCronLockStore {
	return NewInMemoryCronLockStoreWithClock(time.Now)
}

// NewInMemoryCronLockStoreWithClock creates an InMemoryCronLockStore with a custom clock for deterministic tests.
func NewInMemoryCronLockStoreWithClock(now func() time.Time) *InMemoryCronLockStore {
	if now == nil {
		now = time.Now
	}
	return &InMemoryCronLockStore{
		locks: make(map[string]time.Time),
		now:   now,
	}
}

// Acquire atomically claims (packID, triggerID, timeSlot) if not currently held by another replica.
func (s *InMemoryCronLockStore) Acquire(_ context.Context, packID, triggerID, timeSlot string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = DefaultCronLockTTL
	}
	key := CronLockKey(packID, triggerID, timeSlot)
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if exp, ok := s.locks[key]; ok && now.Before(exp) {
		return false, nil
	}
	s.locks[key] = now.Add(ttl)

	if len(s.locks) > 1024 {
		for k, exp := range s.locks {
			if !now.Before(exp) {
				delete(s.locks, k)
			}
		}
	}
	return true, nil
}

// RedisSetNXClient is the minimal Redis subset required for SET NX EX distributed locks.
type RedisSetNXClient interface {
	SetNX(ctx context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd
}

// RedisCronLockStore enforces single-winner Cron execution across multi-replica Hub deployments via Redis SET NX EX.
type RedisCronLockStore struct {
	client    RedisSetNXClient
	replicaID string
}

// NewRedisCronLockStore constructs a Redis-backed CronLockStore using a go-redis UniversalClient.
func NewRedisCronLockStore(client redis.UniversalClient, replicaID string) *RedisCronLockStore {
	return NewRedisCronLockStoreWithClient(client, replicaID)
}

// NewRedisCronLockStoreWithClient constructs a RedisCronLockStore with any RedisSetNXClient.
func NewRedisCronLockStoreWithClient(client RedisSetNXClient, replicaID string) *RedisCronLockStore {
	if strings.TrimSpace(replicaID) == "" {
		replicaID = "hub-replica"
	}
	return &RedisCronLockStore{
		client:    client,
		replicaID: replicaID,
	}
}

// Acquire executes Redis SET <key> <replicaID> NX EX <ttl> so at most 1 Hub replica wins the time slot.
func (s *RedisCronLockStore) Acquire(ctx context.Context, packID, triggerID, timeSlot string, ttl time.Duration) (bool, error) {
	if s.client == nil {
		return false, fmt.Errorf("%w: nil redis client", ErrInvalidConfig)
	}
	if ttl <= 0 {
		ttl = DefaultCronLockTTL
	}
	key := CronLockKey(packID, triggerID, timeSlot)
	return s.client.SetNX(ctx, key, s.replicaID, ttl).Result()
}

// SchedulerConfig configures the proactive Cron/Webhook trigger Scheduler.
type SchedulerConfig struct {
	Triggers   TriggerLookup
	Dispatcher ChannelDispatcher
	LockStore  CronLockStore
	LockTTL    time.Duration
	Now        func() time.Time
}

// Scheduler evaluates proactive Cron and Webhook triggers using distributed locks, FlowLang alert
// predicates, and ChannelDispatcher card delivery.
type Scheduler struct {
	triggers   TriggerLookup
	dispatcher ChannelDispatcher
	lockStore  CronLockStore
	lockTTL    time.Duration
	runtime    *flowlang.Runtime
	now        func() time.Time
}

// NewScheduler creates a proactive trigger Scheduler backed by FlowLang.
func NewScheduler(cfg SchedulerConfig) (*Scheduler, error) {
	if cfg.Triggers == nil {
		return nil, fmt.Errorf("%w: Triggers lookup is required", ErrInvalidConfig)
	}
	if cfg.Dispatcher == nil {
		return nil, fmt.Errorf("%w: ChannelDispatcher is required", ErrInvalidConfig)
	}
	if cfg.LockStore == nil {
		cfg.LockStore = NewInMemoryCronLockStore()
	}
	if cfg.LockTTL <= 0 {
		cfg.LockTTL = DefaultCronLockTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	rt, err := flowlang.NewRuntime(flowlang.RuntimeConfig{})
	if err != nil {
		return nil, fmt.Errorf("notify: init flowlang runtime: %w", err)
	}
	return &Scheduler{
		triggers:   cfg.Triggers,
		dispatcher: cfg.Dispatcher,
		lockStore:  cfg.LockStore,
		lockTTL:    cfg.LockTTL,
		runtime:    rt,
		now:        cfg.Now,
	}, nil
}

// EvaluateTrigger runs a proactive Cron or Webhook trigger using FlowLang predicates and distributed deduplication locks.
func (s *Scheduler) EvaluateTrigger(ctx context.Context, packID, triggerID, timeSlot string, eventPayload map[string]any) (bool, error) {
	if strings.TrimSpace(timeSlot) == "" {
		return false, ErrMissingTimeSlot
	}
	trig, err := s.triggers.GetTrigger(ctx, packID, triggerID)
	if err != nil {
		return false, err
	}
	if trig == nil {
		return false, fmt.Errorf("%w: pack=%q trigger=%q", ErrTriggerNotFound, packID, triggerID)
	}

	acquired, err := s.lockStore.Acquire(ctx, packID, triggerID, timeSlot, s.lockTTL)
	if err != nil {
		return false, fmt.Errorf("notify: acquire cron lock: %w", err)
	}
	if !acquired {
		return false, nil
	}

	data := cloneMap(eventPayload)
	vars := map[string]any{
		"input": data,
		"data":  data,
	}

	if strings.TrimSpace(trig.AlertCondition) != "" {
		alerted, err := s.evalBool(ctx, trig.AlertCondition, vars)
		if err != nil {
			return false, fmt.Errorf("notify: eval alert_condition %q: %w", triggerID, err)
		}
		if !alerted {
			return false, nil
		}
	}

	cardTitle := trig.ID
	if strings.TrimSpace(trig.CardTitleExpr) != "" {
		val, err := s.evalString(ctx, trig.CardTitleExpr, vars)
		if err != nil {
			return false, fmt.Errorf("notify: eval card_title_expr %q: %w", triggerID, err)
		}
		if val != "" {
			cardTitle = val
		}
	}

	cardSummary := "Proactive inspection alert triggered"
	if strings.TrimSpace(trig.CardSummaryExpr) != "" {
		val, err := s.evalString(ctx, trig.CardSummaryExpr, vars)
		if err != nil {
			return false, fmt.Errorf("notify: eval card_summary_expr %q: %w", triggerID, err)
		}
		if val != "" {
			cardSummary = val
		}
	}

	card := NotificationCard{
		TriggerID:   trig.ID,
		PackID:      packID,
		PackVersion: trig.PackVersion,
		OperationID: trig.OperationID,
		TimeSlot:    timeSlot,
		Channel:     trig.Channel,
		Recipients:  append([]string(nil), trig.Recipients...),
		Title:       cardTitle,
		Summary:     cardSummary,
		Data:        data,
		CreatedAt:   s.now().UTC(),
	}
	if err := s.dispatcher.SendCard(ctx, card); err != nil {
		return false, fmt.Errorf("notify: dispatch card: %w", err)
	}
	return true, nil
}

// EvaluateWebhook is a convenience wrapper for webhook-triggered inspections keyed by eventID.
func (s *Scheduler) EvaluateWebhook(ctx context.Context, packID, triggerID, eventID string, eventPayload map[string]any) (bool, error) {
	if strings.TrimSpace(eventID) == "" {
		return false, ErrMissingTimeSlot
	}
	return s.EvaluateTrigger(ctx, packID, triggerID, "webhook:"+eventID, eventPayload)
}

func (s *Scheduler) evalBool(ctx context.Context, expr string, vars map[string]any) (bool, error) {
	compiled, diags := flowlang.CompileExpr("<trigger>", expr, flowlang.StaticEnv{
		"input": flowlang.AnyType(),
		"data":  flowlang.AnyType(),
	}, flowlang.BoolType(), flowlang.ExprCheckOptions{})
	if flowlang.HasErrors(diags) {
		return false, fmt.Errorf("%s", diags[0].String())
	}
	val, err := s.runtime.EvalExpr(ctx, compiled, vars)
	if err != nil {
		return false, err
	}
	if val.Kind != flowlang.ValBool {
		return false, fmt.Errorf("expected bool, got %s", val.Kind)
	}
	return val.Bool, nil
}

func (s *Scheduler) evalString(ctx context.Context, expr string, vars map[string]any) (string, error) {
	compiled, diags := flowlang.CompileExpr("<trigger>", expr, flowlang.StaticEnv{
		"input": flowlang.AnyType(),
		"data":  flowlang.AnyType(),
	}, flowlang.StringType(), flowlang.ExprCheckOptions{})
	if flowlang.HasErrors(diags) {
		return "", fmt.Errorf("%s", diags[0].String())
	}
	val, err := s.runtime.EvalExpr(ctx, compiled, vars)
	if err != nil {
		return "", err
	}
	if val.Kind != flowlang.ValString {
		return "", fmt.Errorf("expected string, got %s", val.Kind)
	}
	return val.Str, nil
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return make(map[string]any)
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
