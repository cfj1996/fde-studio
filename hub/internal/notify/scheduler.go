package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/redis/go-redis/v9"
)

const (
	// DefaultCronLockTTL is the default distributed lock TTL preventing duplicate alert cards across Hub replicas.
	DefaultCronLockTTL = 10 * time.Minute
)

var (
	// ErrPackNotFound is returned when the target pack does not exist in PackLookup.
	ErrPackNotFound = errors.New("notify: pack not found")
	// ErrTriggerNotFound is returned when triggerID is not declared on the target pack.
	ErrTriggerNotFound = errors.New("notify: trigger not found")
	// ErrInvalidConfig is returned when required SchedulerConfig dependencies are missing.
	ErrInvalidConfig = errors.New("notify: invalid scheduler config")
	// ErrMissingTimeSlot is returned when EvaluateTrigger is called with an empty timeSlot.
	ErrMissingTimeSlot = errors.New("notify: timeSlot is required")
)

// NotificationCard is the channel-agnostic proactive alert payload sent to WeCom, DingTalk, or App Push.
type NotificationCard struct {
	TriggerID    string         `json:"trigger_id"`
	PackID       string         `json:"pack_id"`
	PackVersion  string         `json:"pack_version,omitempty"`
	CapabilityID string         `json:"capability_id,omitempty"`
	TimeSlot     string         `json:"time_slot"`
	Channel      string         `json:"channel"`
	Recipients   []string       `json:"recipients,omitempty"`
	Title        string         `json:"title"`
	Summary      string         `json:"summary"`
	WorkspaceID  string         `json:"workspace_id,omitempty"`
	WorkspaceURL string         `json:"workspace_url,omitempty"`
	Data         map[string]any `json:"data,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
}

// ChannelDispatcher delivers proactive NotificationCards to an external channel (e.g. WeCom self-built app).
type ChannelDispatcher interface {
	SendCard(ctx context.Context, msg NotificationCard) error
}

// PackLookup resolves the active pack by packID (satisfied directly by mcp.PackRegistry).
type PackLookup interface {
	GetActivePack(ctx context.Context, packID string) (*pack.Pack, error)
}

// CronLockStore coordinates multi-replica Hub instances so only 1 replica executes a given (pack_id, trigger_id, time_slot).
type CronLockStore interface {
	Acquire(ctx context.Context, packID, triggerID, timeSlot string, ttl time.Duration) (bool, error)
}

// CronLockKey builds the canonical Redis key for a distributed Cron/Webhook deduplication lock (spec §6.8).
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

	// Opportunistic cleanup of expired slots.
	if len(s.locks) > 1024 {
		for k, exp := range s.locks {
			if !now.Before(exp) {
				delete(s.locks, k)
			}
		}
	}
	return true, nil
}

// RedisSetNXClient is the minimal Redis subset required for SET NX EX distributed locks (satisfied by redis.UniversalClient).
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
	Packs            PackLookup
	Executor         *pipeline.Executor
	CEL              *celengine.Engine
	WorkspaceBus     *workspace.StateBus
	Dispatcher       ChannelDispatcher
	LockStore        CronLockStore
	WorkspaceBaseURL string
	LockTTL          time.Duration
	SystemPrincipal  *auth.Principal
	Now              func() time.Time
}

// Scheduler evaluates proactive Cron and Webhook triggers using distributed locks, bounded pipelines,
// cel-go alert predicates, draft workspace pre-opening, and ChannelDispatcher card delivery.
type Scheduler struct {
	packs            PackLookup
	executor         *pipeline.Executor
	cel              *celengine.Engine
	wsBus            *workspace.StateBus
	dispatcher       ChannelDispatcher
	lockStore        CronLockStore
	workspaceBaseURL string
	lockTTL          time.Duration
	systemPrincipal  *auth.Principal
	now              func() time.Time
}

// NewScheduler creates a proactive trigger Scheduler.
func NewScheduler(cfg SchedulerConfig) (*Scheduler, error) {
	if cfg.Packs == nil {
		return nil, fmt.Errorf("%w: Packs lookup is required", ErrInvalidConfig)
	}
	if cfg.Dispatcher == nil {
		return nil, fmt.Errorf("%w: ChannelDispatcher is required", ErrInvalidConfig)
	}
	if cfg.CEL == nil {
		eng, err := celengine.NewEngine()
		if err != nil {
			return nil, err
		}
		cfg.CEL = eng
	}
	if cfg.LockStore == nil {
		cfg.LockStore = NewInMemoryCronLockStore()
	}
	if cfg.LockTTL <= 0 {
		cfg.LockTTL = DefaultCronLockTTL
	}
	if cfg.WorkspaceBaseURL == "" {
		cfg.WorkspaceBaseURL = "/h5"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.SystemPrincipal == nil {
		cfg.SystemPrincipal = &auth.Principal{
			Sub:       "system:scheduler",
			ClientID:  "fde-hub-scheduler",
			TrustTier: "INTERNAL",
		}
	}
	return &Scheduler{
		packs:            cfg.Packs,
		executor:         cfg.Executor,
		cel:              cfg.CEL,
		wsBus:            cfg.WorkspaceBus,
		dispatcher:       cfg.Dispatcher,
		lockStore:        cfg.LockStore,
		workspaceBaseURL: strings.TrimRight(cfg.WorkspaceBaseURL, "/"),
		lockTTL:          cfg.LockTTL,
		systemPrincipal:  cfg.SystemPrincipal,
		now:              cfg.Now,
	}, nil
}

// EvaluateTrigger runs a proactive Cron or Webhook trigger:
//  1. Acquires the distributed CronLockStore lock for (packID, triggerID, timeSlot).
//  2. Executes the trigger's read-only pipeline (if configured).
//  3. Evaluates the cel-go AlertCondition predicate.
//  4. If alerted, pre-opens a draft workspace via workspace.StateBus.
//  5. Dispatches a NotificationCard with the workspace URL via ChannelDispatcher.
//
// Returns (false, nil) when another replica already won the distributed lock or when AlertCondition is false.
func (s *Scheduler) EvaluateTrigger(ctx context.Context, packID, triggerID, timeSlot string, eventPayload map[string]any) (bool, error) {
	if strings.TrimSpace(timeSlot) == "" {
		return false, ErrMissingTimeSlot
	}
	p, err := s.packs.GetActivePack(ctx, packID)
	if err != nil {
		return false, err
	}
	trig, found := findTrigger(p, triggerID)
	if !found {
		return false, fmt.Errorf("%w: pack=%q trigger=%q", ErrTriggerNotFound, packID, triggerID)
	}

	// Step 1: Acquire distributed lock keyed by (pack_id, trigger_id, time_slot) before running pipeline/dispatch.
	acquired, err := s.lockStore.Acquire(ctx, packID, triggerID, timeSlot, s.lockTTL)
	if err != nil {
		return false, fmt.Errorf("notify: acquire cron lock: %w", err)
	}
	if !acquired {
		return false, nil
	}

	if eventPayload == nil {
		eventPayload = make(map[string]any)
	}

	// Step 2: Execute trigger read pipeline (if steps are configured).
	output := cloneMap(eventPayload)
	steps := make(map[string]any)
	if len(trig.Pipeline.Steps) > 0 {
		if s.executor == nil {
			return false, fmt.Errorf("%w: pipeline executor required for trigger %q", ErrInvalidConfig, triggerID)
		}
		res, err := s.executor.Run(ctx, p, trig.Pipeline, eventPayload, s.systemPrincipal)
		if err != nil {
			return false, fmt.Errorf("notify: trigger pipeline %q: %w", triggerID, err)
		}
		if res != nil {
			if res.Output != nil {
				output = res.Output
			}
			if res.Steps != nil {
				steps = res.Steps
			}
		}
	}

	// Step 3: Evaluate cel-go alert predicate.
	evalCtx := celengine.EvalContext{
		Input: eventPayload,
		Steps: steps,
		Draft: output,
		Base:  output,
		User: map[string]any{
			"sub":     s.systemPrincipal.Sub,
			"site_id": s.systemPrincipal.SiteID,
		},
		Host: map[string]any{
			"trust_tier": s.systemPrincipal.TrustTier,
		},
	}
	alerted := true
	if strings.TrimSpace(trig.AlertCondition) != "" {
		alerted, err = s.cel.EvalBool(trig.AlertCondition, evalCtx)
		if err != nil {
			return false, fmt.Errorf("notify: eval alert_condition %q: %w", triggerID, err)
		}
	}
	if !alerted {
		return false, nil
	}

	// Step 4: Pre-open draft workspace via workspace.StateBus.
	ownerID := "system"
	if len(trig.Recipients) > 0 && strings.TrimSpace(trig.Recipients[0]) != "" {
		ownerID = strings.TrimSpace(trig.Recipients[0])
	}

	var surfaceID, surfaceVersion, title string
	var wsTTL time.Duration
	if trig.CapabilityID != "" {
		if capSpec, ok := p.Capabilities[trig.CapabilityID]; ok {
			surfaceID = capSpec.SurfaceID
			title = capSpec.Name
			if capSpec.WorkspaceTTLSeconds > 0 {
				wsTTL = time.Duration(capSpec.WorkspaceTTLSeconds) * time.Second
			}
			if surf, ok := p.Surfaces[surfaceID]; ok {
				surfaceVersion = surf.Version
				if surf.Title != "" {
					title = surf.Title
				}
			}
		}
	}

	cardTitle := title
	if strings.TrimSpace(trig.CardTitleExpr) != "" {
		if evaluated, err := s.cel.EvalString(trig.CardTitleExpr, evalCtx); err == nil && evaluated != "" {
			cardTitle = evaluated
		} else if err != nil {
			return false, fmt.Errorf("notify: eval card_title_expr %q: %w", triggerID, err)
		}
	}
	if cardTitle == "" {
		cardTitle = trig.ID
	}

	cardSummary := "Proactive inspection alert triggered"
	if strings.TrimSpace(trig.CardSummaryExpr) != "" {
		evaluated, err := s.cel.EvalString(trig.CardSummaryExpr, evalCtx)
		if err != nil {
			return false, fmt.Errorf("notify: eval card_summary_expr %q: %w", triggerID, err)
		}
		if evaluated != "" {
			cardSummary = evaluated
		}
	}

	var wsID, wsURL string
	if s.wsBus != nil {
		ws, err := s.wsBus.Open(ctx, workspace.OpenRequest{
			Namespace:      p.Manifest.Namespace,
			PackID:         p.Manifest.ID,
			PackVersion:    p.Manifest.Version,
			SurfaceID:      surfaceID,
			SurfaceVersion: surfaceVersion,
			CapabilityID:   trig.CapabilityID,
			Title:          cardTitle,
			ConversationID: "trigger:" + trig.ID + ":" + timeSlot,
			OwnerID:        ownerID,
			BaseSnapshot:   output,
			DataModel:      output,
			TTL:            wsTTL,
		})
		if err != nil {
			return false, fmt.Errorf("notify: pre-open draft workspace: %w", err)
		}
		wsID = ws.ID
		wsURL = fmt.Sprintf("%s/workspaces/%s", s.workspaceBaseURL, url.PathEscape(ws.ID))
	}

	// Step 5: Dispatch NotificationCard with pre-opened workspace URL.
	card := NotificationCard{
		TriggerID:    trig.ID,
		PackID:       p.Manifest.ID,
		PackVersion:  p.Manifest.Version,
		CapabilityID: trig.CapabilityID,
		TimeSlot:     timeSlot,
		Channel:      trig.Channel,
		Recipients:   append([]string(nil), trig.Recipients...),
		Title:        cardTitle,
		Summary:      cardSummary,
		WorkspaceID:  wsID,
		WorkspaceURL: wsURL,
		Data:         output,
		CreatedAt:    s.now().UTC(),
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

func findTrigger(p *pack.Pack, triggerID string) (pack.TriggerSpec, bool) {
	if p == nil {
		return pack.TriggerSpec{}, false
	}
	for _, t := range p.Triggers {
		if t.ID == triggerID {
			return t, true
		}
	}
	return pack.TriggerSpec{}, false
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
