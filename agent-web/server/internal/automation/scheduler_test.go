package automation

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

func TestCronScheduleParsingAndMatching(t *testing.T) {
	// Weekdays at 08:30
	sched, err := ParseCron("30 8 * * 1-5")
	if err != nil {
		t.Fatalf("ParseCron: %v", err)
	}
	mon := time.Date(2026, 12, 28, 8, 30, 0, 0, time.UTC) // Monday
	sun := time.Date(2026, 12, 27, 8, 30, 0, 0, time.UTC) // Sunday
	if !sched.Matches(mon) {
		t.Fatalf("expected Monday 08:30 to match %q", sched.String())
	}
	if sched.Matches(sun) {
		t.Fatalf("expected Sunday 08:30 NOT to match %q", sched.String())
	}

	// Step syntax and Sunday=7
	sunSched, err := ParseCron("*/15 0-23 * * 7")
	if err != nil {
		t.Fatalf("ParseCron sunday=7: %v", err)
	}
	if !sunSched.Matches(time.Date(2026, 12, 27, 9, 45, 0, 0, time.UTC)) {
		t.Fatalf("expected Sunday 09:45 to match */15 * * * 7")
	}
	if sunSched.Matches(time.Date(2026, 12, 27, 9, 46, 0, 0, time.UTC)) {
		t.Fatalf("expected Sunday 09:46 NOT to match */15")
	}

	// Invalid expressions
	for _, bad := range []string{"", "* * *", "60 * * * *", "* 25 * * *", "* * 0 * *", "*/0 * * * *"} {
		if _, err := ParseCron(bad); !errors.Is(err, ErrInvalidCron) {
			t.Fatalf("expected ErrInvalidCron for %q, got %v", bad, err)
		}
	}
}

type stubRunner struct {
	mu           sync.Mutex
	calls        int32
	seenScopes   [][]string
	res          *ExecutionResult
	err          error
}

func (r *stubRunner) Execute(_ context.Context, _ *store.Automation, allowedScopes []string) (*ExecutionResult, error) {
	atomic.AddInt32(&r.calls, 1)
	r.mu.Lock()
	r.seenScopes = append(r.seenScopes, append([]string(nil), allowedScopes...))
	r.mu.Unlock()
	return r.res, r.err
}

func TestSchedulerMultiReplicaDeduplicationAndFindingsRouting(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()
	sharedLocks := NewInMemoryLockStore()
	checker := NewStaticUserActiveChecker()

	auto, err := st.SaveAutomation(ctx, &store.Automation{
		UserID:        "alice",
		Name:          "Morning low stock briefing",
		CronExpr:      "0 8 * * *",
		Timezone:      "UTC",
		Domain:        "store-replenish",
		Prompt:        "Check low stock SKUs",
		NotifyChannel: store.IMChannelWeComWS,
	})
	if err != nil {
		t.Fatalf("SaveAutomation: %v", err)
	}

	runner := &stubRunner{
		res: &ExecutionResult{
			HasFindings:   true,
			FindingsCount: 4,
			Title:         "4 SKUs below safety stock",
			Summary:       "Prepared restock draft ws_auto_1 for review",
			WorkspaceID:   "ws_auto_1",
			DeepLink:      "/workspaces/ws_auto_1",
		},
	}

	var notifyMu sync.Mutex
	var notifications []AutomationNotification
	notifier := ResultNotifierFunc(func(_ context.Context, n AutomationNotification) error {
		notifyMu.Lock()
		notifications = append(notifications, n)
		notifyMu.Unlock()
		return nil
	})

	// Simulate 5 replicas sharing the same Store + AutomationLockStore ticking at 08:00 UTC simultaneously.
	tickTime := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sched, err := NewScheduler(SchedulerConfig{
				Store:       st,
				Locks:       sharedLocks,
				UserChecker: checker,
				Runner:      runner,
				Notifier:    notifier,
			})
			if err != nil {
				t.Errorf("NewScheduler: %v", err)
				return
			}
			if _, err := sched.Tick(ctx, tickTime); err != nil {
				t.Errorf("Tick: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt32(&runner.calls); got != 1 {
		t.Fatalf("expected exactly 1 execution across 5 replicas, got %d", got)
	}

	// Verify strict read/stage scope cap passed to runner
	runner.mu.Lock()
	if len(runner.seenScopes) != 1 || len(runner.seenScopes[0]) != 2 || runner.seenScopes[0][0] != mcpclient.ScopeRead || runner.seenScopes[0][1] != mcpclient.ScopeStage {
		t.Fatalf("unexpected scopes passed to runner: %v", runner.seenScopes)
	}
	runner.mu.Unlock()

	// Verify Triage Inbox item created + linked to AutomationRun + Notifier invoked once
	items, err := st.ListInboxItems(ctx, "alice", store.InboxStatusUnread)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 unread inbox item, got %d (err=%v)", len(items), err)
	}
	if items[0].WorkspaceID != "ws_auto_1" || items[0].AutomationID != auto.ID {
		t.Fatalf("unexpected inbox item: %+v", items[0])
	}

	runs, err := st.ListAutomationRuns(ctx, auto.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != store.RunStatusCompletedFindings || runs[0].InboxItemID != items[0].ID {
		t.Fatalf("unexpected automation runs: %+v (err=%v)", runs, err)
	}

	notifyMu.Lock()
	if len(notifications) != 1 || notifications[0].InboxItem.ID != items[0].ID {
		t.Fatalf("expected 1 notification matching inbox item, got %+v", notifications)
	}
	notifyMu.Unlock()
}

func TestSchedulerSilentArchiveWhenNoAnomalies(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()
	checker := NewStaticUserActiveChecker()

	auto, _ := st.SaveAutomation(ctx, &store.Automation{
		UserID:   "alice",
		Name:     "Nightly price guard",
		CronExpr: "0 2 * * *",
		Prompt:   "Check pricing anomalies",
	})

	runner := &stubRunner{
		res: &ExecutionResult{
			HasFindings:   false,
			FindingsCount: 0,
			Summary:       "All SKU prices within bounds",
		},
	}

	notified := false
	sched, err := NewScheduler(SchedulerConfig{
		Store:       st,
		UserChecker: checker,
		Runner:      runner,
		Notifier: ResultNotifierFunc(func(_ context.Context, _ AutomationNotification) error {
			notified = true
			return nil
		}),
	})
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}

	run, executed, err := sched.EvaluateAutomation(ctx, auto, "2026-12-27T02:00Z")
	if err != nil || !executed {
		t.Fatalf("EvaluateAutomation: executed=%v err=%v", executed, err)
	}
	if run.Status != store.RunStatusCompletedSilent {
		t.Fatalf("expected RunStatusCompletedSilent, got %s", run.Status)
	}
	if notified {
		t.Fatalf("ResultNotifier must NOT be called when there are no anomalies")
	}
	items, _ := st.ListInboxItems(ctx, "alice", "")
	if len(items) != 0 {
		t.Fatalf("InboxItem must NOT be created when there are no anomalies, got %d", len(items))
	}
}

func TestSchedulerRevokedUserAutoPausesAndAudits(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()
	checker := NewStaticUserActiveChecker()
	checker.Revoke("bob", "employee offboarded (pe=7)")

	auto, _ := st.SaveAutomation(ctx, &store.Automation{
		UserID:   "bob",
		Name:     "Daily revenue summary",
		CronExpr: "0 9 * * *",
		Prompt:   "Summarize revenue",
	})

	runner := &stubRunner{
		res: &ExecutionResult{HasFindings: true, FindingsCount: 1, Summary: "should never run"},
	}

	sched, err := NewScheduler(SchedulerConfig{
		Store:       st,
		UserChecker: checker,
		Runner:      runner,
	})
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}

	run, executed, err := sched.EvaluateAutomation(ctx, auto, "2026-12-27T09:00Z")
	if err != nil {
		t.Fatalf("EvaluateAutomation revoked: %v", err)
	}
	if executed {
		t.Fatalf("revoked user automation must NOT execute runner")
	}
	if atomic.LoadInt32(&runner.calls) != 0 {
		t.Fatalf("runner was called %d times for revoked user!", runner.calls)
	}
	if run == nil || run.Status != store.RunStatusSkippedRevoked {
		t.Fatalf("expected RunStatusSkippedRevoked audit run, got %+v", run)
	}

	updatedAuto, _ := st.GetAutomation(ctx, auto.ID)
	if updatedAuto.Status != store.AutomationStatusPausedRevoked || updatedAuto.PauseReason != "employee offboarded (pe=7)" {
		t.Fatalf("expected automation auto-paused with reason, got %+v", updatedAuto)
	}
}

func TestSchedulerRejectsApproveScopeInConfig(t *testing.T) {
	st := store.NewInMemoryStore()
	_, err := NewScheduler(SchedulerConfig{
		Store:         st,
		UserChecker:   NewStaticUserActiveChecker(),
		Runner:        &stubRunner{},
		AllowedScopes: []string{mcpclient.ScopeRead, mcpclient.ScopeApprove},
	})
	if !errors.Is(err, mcpclient.ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden, got %v", err)
	}
}

type noopMCPClient struct{}

func (noopMCPClient) Initialize(_ context.Context, req mcpclient.InitializeRequest) (*mcpclient.InitializeResult, error) {
	if _, err := mcpclient.ValidateScopes(req.Scopes); err != nil {
		return nil, err
	}
	return &mcpclient.InitializeResult{SessionID: "sess_auto"}, nil
}
func (noopMCPClient) ListTools(_ context.Context, _ mcpclient.ListToolsRequest) ([]mcpclient.ToolDefinition, error) {
	return nil, nil
}
func (noopMCPClient) DiscoverDomain(_ context.Context, req mcpclient.DiscoverDomainRequest) (*mcpclient.DiscoverDomainResult, error) {
	return &mcpclient.DiscoverDomainResult{Domain: req.Domain}, nil
}
func (noopMCPClient) CallTool(_ context.Context, req mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error) {
	if _, err := mcpclient.ValidateScopes(req.Scopes); err != nil {
		return nil, err
	}
	return &mcpclient.ToolCallResult{Content: []mcpclient.ContentItem{{Type: "text", Text: `{}`}}}, nil
}
func (noopMCPClient) CloseSession(_ context.Context, _, _ string) error { return nil }

func TestBrainAutomationRunnerIntegration(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()

	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   noopMCPClient{},
		LLM: brain.NewMockLLMProvider(
			brain.MockTurn{Chunks: []string{`{"has_findings":true,"findings_count":2,"title":"2 expiring batches","summary":"Batch A and B expire in 48h","workspace_id":"ws_exp_1"}`}},
		),
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}

	auto, _ := st.SaveAutomation(ctx, &store.Automation{
		UserID:   "alice",
		Name:     "Expiry scan",
		CronExpr: "30 7 * * *",
		Domain:   "store-replenish",
		Prompt:   "Find batches expiring within 48h",
	})

	sched, err := NewScheduler(SchedulerConfig{
		Store:       st,
		UserChecker: NewStaticUserActiveChecker(),
		Runner:      &BrainAutomationRunner{Assistant: asst},
	})
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}

	run, executed, err := sched.EvaluateAutomation(ctx, auto, "2026-12-27T07:30Z")
	if err != nil || !executed {
		t.Fatalf("EvaluateAutomation brain runner: executed=%v err=%v", executed, err)
	}
	if run.Status != store.RunStatusCompletedFindings || run.FindingsCount != 2 || run.WorkspaceID != "ws_exp_1" {
		t.Fatalf("unexpected run result: %+v", run)
	}
	items, _ := st.ListInboxItems(ctx, "alice", store.InboxStatusUnread)
	if len(items) != 1 || items[0].Title != "2 expiring batches" {
		t.Fatalf("unexpected inbox items: %+v", items)
	}
}
