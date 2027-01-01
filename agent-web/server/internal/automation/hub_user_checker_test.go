package automation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type stubAutoRunner struct {
	calls atomic.Int32
}

func (r *stubAutoRunner) Execute(_ context.Context, _ *store.Automation, _ []string) (*ExecutionResult, error) {
	r.calls.Add(1)
	return &ExecutionResult{HasFindings: false, Summary: "ok"}, nil
}

func TestHubPolicyEpochChecker_PausesAutomationOnRevocation(t *testing.T) {
	var revoked atomic.Bool
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/me" {
			http.NotFound(w, r)
			return
		}
		if revoked.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"policy_epoch_revoked","message":"user disabled"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"user_id":"emp_1","status":"active"}`))
	}))
	defer hubSrv.Close()

	st := store.NewInMemoryStore()
	auto, err := st.SaveAutomation(context.Background(), &store.Automation{
		UserID:   "emp_1",
		Name:     "Hourly Inventory Check",
		CronExpr: "0 * * * *",
		Prompt:   "check stock",
		Status:   store.AutomationStatusActive,
	})
	if err != nil {
		t.Fatalf("SaveAutomation: %v", err)
	}

	checker := NewHubPolicyEpochChecker(hubSrv.URL, hubSrv.Client(), func(_ context.Context, userID string) (string, bool) {
		return "jwt_" + userID, true
	}, nil)
	runner := &stubAutoRunner{}
	sched, err := NewScheduler(SchedulerConfig{
		Store:       st,
		UserChecker: checker,
		Runner:      runner,
	})
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}

	// 1. Active user -> runs normally
	run1, executed, err := sched.EvaluateAutomation(context.Background(), auto, "2027-01-01T10:00Z")
	if err != nil || !executed || run1.Status != store.RunStatusCompletedSilent {
		t.Fatalf("expected active run to execute, run=%+v executed=%v err=%v", run1, executed, err)
	}

	// 2. Disable user in Hub (policy_epoch incremented -> 401) -> pauses automation with paused_revoked
	revoked.Store(true)
	run2, executed2, err := sched.EvaluateAutomation(context.Background(), auto, "2027-01-01T11:00Z")
	if err != nil || executed2 || run2.Status != store.RunStatusSkippedRevoked {
		t.Fatalf("expected revoked run skipped_revoked, run=%+v executed=%v err=%v", run2, executed2, err)
	}
	updated, err := st.GetAutomation(context.Background(), auto.ID)
	if err != nil || updated.Status != store.AutomationStatusPausedRevoked {
		t.Fatalf("expected automation status=paused_revoked, got %+v err=%v", updated, err)
	}
	if runner.calls.Load() != 1 {
		t.Fatalf("runner must NOT execute after revocation, calls=%d", runner.calls.Load())
	}
}
