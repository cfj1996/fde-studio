package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

var (
	// ErrInvalidConfig is returned when required SchedulerConfig dependencies are missing.
	ErrInvalidConfig = errors.New("automation: invalid scheduler config")
	// ErrMissingTimeSlot is returned when EvaluateAutomation is invoked without a timeSlot.
	ErrMissingTimeSlot = errors.New("automation: timeSlot is required")
)

// UserActiveChecker verifies whether an automation's creator is still active (e.g. Hub `pe` not revoked)
// before every scheduled execution.
type UserActiveChecker interface {
	IsUserActive(ctx context.Context, userID string) (active bool, reason string, err error)
}

// StaticUserActiveChecker is a concurrency-safe map-backed UserActiveChecker for dev and tests.
type StaticUserActiveChecker struct {
	mu      sync.RWMutex
	revoked map[string]string // userID -> revocation reason
}

// NewStaticUserActiveChecker creates a StaticUserActiveChecker where users are active unless revoked.
func NewStaticUserActiveChecker() *StaticUserActiveChecker {
	return &StaticUserActiveChecker{revoked: make(map[string]string)}
}

// Revoke marks userID as revoked (simulating Hub `pe` kill-switch / offboarding).
func (c *StaticUserActiveChecker) Revoke(userID, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.TrimSpace(reason) == "" {
		reason = "user revoked (pe invalidated)"
	}
	c.revoked[strings.TrimSpace(userID)] = strings.TrimSpace(reason)
}

// Restore marks userID active again.
func (c *StaticUserActiveChecker) Restore(userID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.revoked, strings.TrimSpace(userID))
}

// IsUserActive reports whether userID is active.
func (c *StaticUserActiveChecker) IsUserActive(_ context.Context, userID string) (bool, string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if reason, isRevoked := c.revoked[strings.TrimSpace(userID)]; isRevoked {
		return false, reason, nil
	}
	return true, "", nil
}

// ExecutionResult is returned by an AutomationRunner after inspecting business data (max read/stage).
type ExecutionResult struct {
	HasFindings   bool           `json:"has_findings"`
	FindingsCount int            `json:"findings_count"`
	Title         string         `json:"title,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	WorkspaceID   string         `json:"workspace_id,omitempty"`
	DeepLink      string         `json:"deep_link,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
}

// AutomationRunner executes a scheduled inspection with strictly read/stage-capped scopes.
type AutomationRunner interface {
	Execute(ctx context.Context, auto *store.Automation, allowedScopes []string) (*ExecutionResult, error)
}

// BrainAutomationRunner adapts brain.Assistant to AutomationRunner while enforcing read/stage scope cap.
type BrainAutomationRunner struct {
	Assistant *brain.Assistant
}

// Execute runs the automation prompt through brain.Assistant with read/stage scopes only.
func (r *BrainAutomationRunner) Execute(ctx context.Context, auto *store.Automation, allowedScopes []string) (*ExecutionResult, error) {
	if r == nil || r.Assistant == nil {
		return nil, errors.New("automation: BrainAutomationRunner requires Assistant")
	}
	safeScopes, err := mcpclient.ValidateScopes(allowedScopes)
	if err != nil {
		return nil, err
	}

	prompt := fmt.Sprintf("[Cloud Scheduled Automation: %s]\n%s\nIf no anomalies or actionable items are found, reply with NO_ANOMALIES.", auto.Name, auto.Prompt)
	handle, err := r.Assistant.StartRun(ctx, brain.AskRequest{
		UserID:    auto.UserID,
		Domain:    auto.Domain,
		Text:      prompt,
		Channel:   "automation",
		HostLevel: mcpclient.HostLevelL2IM,
		Scopes:    safeScopes,
	})
	if err != nil {
		return nil, err
	}
	runRes, err := handle.Wait(ctx)
	if err != nil {
		return nil, err
	}
	content := ""
	if runRes != nil && runRes.AssistantMessage != nil {
		content = strings.TrimSpace(runRes.AssistantMessage.Content)
	}
	if content == "" || strings.Contains(strings.ToUpper(content), "NO_ANOMALIES") {
		return &ExecutionResult{
			HasFindings:   false,
			FindingsCount: 0,
			Summary:       "No anomalies detected",
		}, nil
	}

	// Support structured JSON findings if the model emitted them.
	var structured ExecutionResult
	if json.Unmarshal([]byte(content), &structured) == nil && (structured.Summary != "" || structured.Title != "") {
		if structured.WorkspaceID == "" && runRes != nil {
			structured.WorkspaceID = runRes.WorkspaceID
		}
		if structured.FindingsCount > 0 {
			structured.HasFindings = true
		}
		return &structured, nil
	}

	wsID := ""
	if runRes != nil {
		wsID = runRes.WorkspaceID
	}
	return &ExecutionResult{
		HasFindings:   true,
		FindingsCount: 1,
		Title:         auto.Name,
		Summary:       content,
		WorkspaceID:   wsID,
	}, nil
}

// AutomationNotification is passed to ResultNotifier (e.g. Wave 2 IM long-connection channels)
// when a scheduled automation produces non-empty findings.
type AutomationNotification struct {
	Automation *store.Automation    `json:"automation"`
	Run        *store.AutomationRun `json:"run"`
	InboxItem  *store.InboxItem     `json:"inbox_item"`
}

// ResultNotifier delivers non-empty automation findings to external channels (e.g. WeCom/DingTalk/Feishu).
type ResultNotifier interface {
	NotifyAutomationResult(ctx context.Context, notification AutomationNotification) error
}

// ResultNotifierFunc adapts a plain function to ResultNotifier.
type ResultNotifierFunc func(ctx context.Context, notification AutomationNotification) error

// NotifyAutomationResult invokes the underlying function.
func (f ResultNotifierFunc) NotifyAutomationResult(ctx context.Context, notification AutomationNotification) error {
	return f(ctx, notification)
}

// SchedulerConfig configures the Cloud Scheduled Automation engine.
type SchedulerConfig struct {
	Store         store.Store
	Locks         AutomationLockStore
	UserChecker   UserActiveChecker
	Runner        AutomationRunner
	Notifier      ResultNotifier
	LockTTL       time.Duration
	AllowedScopes []string // Strictly capped at read/stage; approve is rejected at construction and runtime
	Now           func() time.Time
}

// Scheduler evaluates active user automations on Cron schedules with multi-replica locking,
// mandatory UserActiveChecker (pe revocation) checks, read/stage scope caps, and Triage Inbox routing.
type Scheduler struct {
	store         store.Store
	locks         AutomationLockStore
	userChecker   UserActiveChecker
	runner        AutomationRunner
	notifier      ResultNotifier
	lockTTL       time.Duration
	allowedScopes []string
	now           func() time.Time
}

// NewScheduler constructs a Cloud Scheduled Automation Scheduler.
func NewScheduler(cfg SchedulerConfig) (*Scheduler, error) {
	if cfg.Store == nil {
		return nil, fmt.Errorf("%w: Store is required", ErrInvalidConfig)
	}
	if cfg.UserChecker == nil {
		return nil, fmt.Errorf("%w: UserActiveChecker is required", ErrInvalidConfig)
	}
	if cfg.Runner == nil {
		return nil, fmt.Errorf("%w: AutomationRunner is required", ErrInvalidConfig)
	}
	safeScopes, err := mcpclient.ValidateScopes(cfg.AllowedScopes)
	if err != nil {
		return nil, err
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	locks := cfg.Locks
	if locks == nil {
		locks = NewInMemoryLockStoreWithClock(nowFn)
	}
	ttl := cfg.LockTTL
	if ttl <= 0 {
		ttl = DefaultLockTTL
	}
	return &Scheduler{
		store:         cfg.Store,
		locks:         locks,
		userChecker:   cfg.UserChecker,
		runner:        cfg.Runner,
		notifier:      cfg.Notifier,
		lockTTL:       ttl,
		allowedScopes: safeScopes,
		now:           nowFn,
	}, nil
}

// Tick evaluates all active automations whose Cron schedule matches `now` (in each automation's timezone).
func (s *Scheduler) Tick(ctx context.Context, now time.Time) ([]*store.AutomationRun, error) {
	autos, err := s.store.ListActiveAutomations(ctx)
	if err != nil {
		return nil, err
	}
	slot := TimeSlot(now)
	var runs []*store.AutomationRun
	var firstErr error

	for _, auto := range autos {
		sched, err := ParseCron(auto.CronExpr)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		evalTime := now.UTC()
		if tz := strings.TrimSpace(auto.Timezone); tz != "" && !strings.EqualFold(tz, "UTC") {
			if loc, locErr := time.LoadLocation(tz); locErr == nil {
				evalTime = now.In(loc)
			}
		}
		if !sched.Matches(evalTime) {
			continue
		}

		run, _, err := s.EvaluateAutomation(ctx, auto, slot)
		if run != nil {
			runs = append(runs, run)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return runs, firstErr
}

// EvaluateAutomation executes a single automation for timeSlot with distributed locking,
// revocation verification, read/stage cap enforcement, Triage Inbox creation, and optional IM notification.
func (s *Scheduler) EvaluateAutomation(ctx context.Context, auto *store.Automation, timeSlot string) (*store.AutomationRun, bool, error) {
	if auto == nil || strings.TrimSpace(auto.ID) == "" {
		return nil, false, fmt.Errorf("%w: automation is required", ErrInvalidConfig)
	}
	timeSlot = strings.TrimSpace(timeSlot)
	if timeSlot == "" {
		return nil, false, ErrMissingTimeSlot
	}
	if auto.Status != store.AutomationStatusActive {
		return nil, false, nil
	}

	// 1. Multi-replica deduplication lock on (automation_id, time_slot).
	acquired, err := s.locks.Acquire(ctx, auto.ID, timeSlot, s.lockTTL)
	if err != nil {
		return nil, false, fmt.Errorf("automation: acquire lock: %w", err)
	}
	if !acquired {
		return nil, false, nil
	}

	startedAt := s.now().UTC()

	// 2. Verify creator is still active (Hub `pe` not revoked) BEFORE every run (Fail-Closed).
	active, reason, checkErr := s.userChecker.IsUserActive(ctx, auto.UserID)
	if checkErr != nil {
		fin := s.now().UTC()
		failedRun, _ := s.store.SaveAutomationRun(ctx, &store.AutomationRun{
			AutomationID: auto.ID,
			UserID:       auto.UserID,
			TimeSlot:     timeSlot,
			Status:       store.RunStatusFailed,
			Summary:      "user active verification failed (fail-closed)",
			ErrorMessage: checkErr.Error(),
			StartedAt:    startedAt,
			FinishedAt:   &fin,
		})
		return failedRun, false, fmt.Errorf("automation: user active check failed: %w", checkErr)
	}
	if !active {
		if strings.TrimSpace(reason) == "" {
			reason = "creator revoked (pe invalidated)"
		}
		_, _ = s.store.UpdateAutomationStatus(ctx, auto.ID, store.AutomationStatusPausedRevoked, reason)
		fin := s.now().UTC()
		auditRun, saveErr := s.store.SaveAutomationRun(ctx, &store.AutomationRun{
			AutomationID: auto.ID,
			UserID:       auto.UserID,
			TimeSlot:     timeSlot,
			Status:       store.RunStatusSkippedRevoked,
			Summary:      "automation auto-paused: " + reason,
			StartedAt:    startedAt,
			FinishedAt:   &fin,
		})
		return auditRun, false, saveErr
	}

	// 3. Enforce strict read/stage scope cap (NEVER approve / prod write overnight).
	safeScopes, err := mcpclient.ValidateScopes(s.allowedScopes)
	if err != nil {
		return nil, false, err
	}

	// 4. Execute automation runner.
	res, execErr := s.runner.Execute(ctx, auto, safeScopes)
	fin := s.now().UTC()
	if execErr != nil {
		failedRun, _ := s.store.SaveAutomationRun(ctx, &store.AutomationRun{
			AutomationID: auto.ID,
			UserID:       auto.UserID,
			TimeSlot:     timeSlot,
			Status:       store.RunStatusFailed,
			ErrorMessage: execErr.Error(),
			StartedAt:    startedAt,
			FinishedAt:   &fin,
		})
		return failedRun, true, execErr
	}

	hasFindings := res != nil && (res.HasFindings || res.FindingsCount > 0)
	if !hasFindings {
		// Silently archive when no anomalies/findings are present (do not spam Triage Inbox or IM).
		summary := "No anomalies detected"
		if res != nil && strings.TrimSpace(res.Summary) != "" {
			summary = strings.TrimSpace(res.Summary)
		}
		silentRun, saveErr := s.store.SaveAutomationRun(ctx, &store.AutomationRun{
			AutomationID:  auto.ID,
			UserID:        auto.UserID,
			TimeSlot:      timeSlot,
			Status:        store.RunStatusCompletedSilent,
			Summary:       summary,
			FindingsCount: 0,
			StartedAt:     startedAt,
			FinishedAt:    &fin,
		})
		return silentRun, true, saveErr
	}

	// 5. Non-empty findings: record run, create Triage Inbox item, and invoke optional ResultNotifier.
	findingsCount := res.FindingsCount
	if findingsCount <= 0 {
		findingsCount = 1
	}
	title := strings.TrimSpace(res.Title)
	if title == "" {
		title = auto.Name
	}
	summary := strings.TrimSpace(res.Summary)

	savedRun, err := s.store.SaveAutomationRun(ctx, &store.AutomationRun{
		AutomationID:  auto.ID,
		UserID:        auto.UserID,
		TimeSlot:      timeSlot,
		Status:        store.RunStatusCompletedFindings,
		Summary:       summary,
		FindingsCount: findingsCount,
		WorkspaceID:   strings.TrimSpace(res.WorkspaceID),
		StartedAt:     startedAt,
		FinishedAt:    &fin,
	})
	if err != nil {
		return nil, true, err
	}

	inboxItem, err := s.store.CreateInboxItem(ctx, &store.InboxItem{
		UserID:          auto.UserID,
		Kind:            store.InboxKindAutomationBriefing,
		Title:           title,
		Summary:         summary,
		Status:          store.InboxStatusUnread,
		WorkspaceID:     strings.TrimSpace(res.WorkspaceID),
		AutomationID:    auto.ID,
		AutomationRunID: savedRun.ID,
		DeepLink:        strings.TrimSpace(res.DeepLink),
		Payload:         res.Payload,
	})
	if err != nil {
		return savedRun, true, err
	}

	// Link InboxItemID back onto the AutomationRun record.
	savedRun.InboxItemID = inboxItem.ID
	savedRun, _ = s.store.SaveAutomationRun(ctx, savedRun)

	if s.notifier != nil {
		if notifyErr := s.notifier.NotifyAutomationResult(ctx, AutomationNotification{
			Automation: auto,
			Run:        savedRun,
			InboxItem:  inboxItem,
		}); notifyErr != nil {
			return savedRun, true, notifyErr
		}
	}

	return savedRun, true, nil
}

// Start runs a background ticker loop invoking Tick once per minute until ctx is canceled.
func (s *Scheduler) Start(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ticker.C:
			_, _ = s.Tick(ctx, t)
		}
	}
}
