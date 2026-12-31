package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreThreadsIsolationAndArchiving(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	st := NewInMemoryStoreWithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	})

	// 1 rolling global thread per user
	g1, err := st.GetOrCreateGlobalThread(ctx, "alice")
	if err != nil {
		t.Fatalf("GetOrCreateGlobalThread: %v", err)
	}
	g2, err := st.GetOrCreateGlobalThread(ctx, "alice")
	if err != nil {
		t.Fatalf("GetOrCreateGlobalThread repeat: %v", err)
	}
	if g1.ID != g2.ID || g1.ScopeKind != ScopeGlobal || g1.WorkspaceID != "" {
		t.Fatalf("expected single global thread per user, got %+v vs %+v", g1, g2)
	}

	// Distinct global thread for another user
	gBob, err := st.GetOrCreateGlobalThread(ctx, "bob")
	if err != nil {
		t.Fatalf("GetOrCreateGlobalThread bob: %v", err)
	}
	if gBob.ID == g1.ID {
		t.Fatalf("expected separate global threads for alice and bob")
	}

	// Isolated per-workspace sub-threads keyed by (user_id, workspace_id)
	wA, err := st.GetOrCreateWorkspaceThread(ctx, "alice", "ws_100", "store-replenish", "Store 100 Restock")
	if err != nil {
		t.Fatalf("GetOrCreateWorkspaceThread ws_100: %v", err)
	}
	wARepeat, err := st.GetOrCreateWorkspaceThread(ctx, "alice", "ws_100", "", "")
	if err != nil {
		t.Fatalf("GetOrCreateWorkspaceThread repeat: %v", err)
	}
	if wA.ID != wARepeat.ID || wA.ScopeKind != ScopeWorkspace || wA.WorkspaceID != "ws_100" || wA.Domain != "store-replenish" {
		t.Fatalf("unexpected workspace thread: %+v vs %+v", wA, wARepeat)
	}

	wB, err := st.GetOrCreateWorkspaceThread(ctx, "alice", "ws_200", "mall-listing", "Mall Listing")
	if err != nil {
		t.Fatalf("GetOrCreateWorkspaceThread ws_200: %v", err)
	}
	if wB.ID == wA.ID || wB.ID == g1.ID {
		t.Fatalf("expected distinct workspace thread IDs")
	}

	// Invalid workspace scope rejected
	if _, err := st.GetOrCreateWorkspaceThread(ctx, "alice", "", "mall", "bad"); !errors.Is(err, ErrInvalidThreadScope) {
		t.Fatalf("expected ErrInvalidThreadScope, got %v", err)
	}

	// Messages stay strictly isolated per thread & sliding window limit works
	for i := 1; i <= 5; i++ {
		if _, err := st.AppendMessage(ctx, &Message{
			ThreadID: g1.ID,
			Role:     RoleUser,
			Content:  "global msg " + string(rune('0'+i)),
		}); err != nil {
			t.Fatalf("AppendMessage global: %v", err)
		}
	}
	if _, err := st.AppendMessage(ctx, &Message{
		ThreadID: wA.ID,
		Role:     RoleUser,
		Content:  "workspace A msg",
	}); err != nil {
		t.Fatalf("AppendMessage wsA: %v", err)
	}

	lastTwo, err := st.ListMessages(ctx, g1.ID, 2)
	if err != nil {
		t.Fatalf("ListMessages global: %v", err)
	}
	if len(lastTwo) != 2 || lastTwo[0].Content != "global msg 4" || lastTwo[1].Content != "global msg 5" {
		t.Fatalf("unexpected sliding window messages: %+v", lastTwo)
	}

	wsMsgs, err := st.ListMessages(ctx, wA.ID, 0)
	if err != nil {
		t.Fatalf("ListMessages wsA: %v", err)
	}
	if len(wsMsgs) != 1 || wsMsgs[0].Content != "workspace A msg" {
		t.Fatalf("expected isolated workspace messages, got %+v", wsMsgs)
	}

	// Archive workspace thread alongside business doc
	archived, err := st.ArchiveWorkspaceThread(ctx, "alice", "ws_100", "Submitted restock draft v3")
	if err != nil {
		t.Fatalf("ArchiveWorkspaceThread: %v", err)
	}
	if archived.Status != ThreadStatusArchived || archived.Summary != "Submitted restock draft v3" {
		t.Fatalf("unexpected archived thread: %+v", archived)
	}

	wsThreads, err := st.ListThreads(ctx, "alice", ScopeWorkspace)
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(wsThreads) != 2 {
		t.Fatalf("expected 2 workspace threads, got %d", len(wsThreads))
	}
}

func TestStoreStreamEventsMonotonicAndCatchUp(t *testing.T) {
	ctx := context.Background()
	st := NewInMemoryStore()

	e1, err := st.AppendStreamEvent(ctx, &StreamEvent{RunID: "run_1", ThreadID: "t1", Type: StreamEventStart})
	if err != nil {
		t.Fatalf("AppendStreamEvent 1: %v", err)
	}
	e2, err := st.AppendStreamEvent(ctx, &StreamEvent{RunID: "run_1", ThreadID: "t1", Type: StreamEventDelta, Delta: "Hello "})
	if err != nil {
		t.Fatalf("AppendStreamEvent 2: %v", err)
	}
	e3, err := st.AppendStreamEvent(ctx, &StreamEvent{RunID: "run_1", ThreadID: "t1", Type: StreamEventDelta, Delta: "world"})
	if err != nil {
		t.Fatalf("AppendStreamEvent 3: %v", err)
	}
	e4, err := st.AppendStreamEvent(ctx, &StreamEvent{RunID: "run_1", ThreadID: "t1", Type: StreamEventDone})
	if err != nil {
		t.Fatalf("AppendStreamEvent 4: %v", err)
	}

	if e1.ID != 1 || e2.ID != 2 || e3.ID != 3 || e4.ID != 4 {
		t.Fatalf("expected monotonic IDs 1..4, got %d,%d,%d,%d", e1.ID, e2.ID, e3.ID, e4.ID)
	}

	// Simulate SSE reconnect with Last-Event-ID: 2
	missed, err := st.ListStreamEvents(ctx, "run_1", 2)
	if err != nil {
		t.Fatalf("ListStreamEvents: %v", err)
	}
	if len(missed) != 2 || missed[0].ID != 3 || missed[1].ID != 4 {
		t.Fatalf("expected events 3 and 4, got %+v", missed)
	}
}

func TestStoreMemoriesAutomationsInboxAndIMChannels(t *testing.T) {
	ctx := context.Background()
	st := NewInMemoryStore()

	// Memories
	m, err := st.SaveUserMemory(ctx, &UserMemory{UserID: "alice", Category: "store", Content: "Default store is SH-001"})
	if err != nil {
		t.Fatalf("SaveUserMemory: %v", err)
	}
	mems, err := st.ListUserMemories(ctx, "alice", 10)
	if err != nil || len(mems) != 1 || mems[0].ID != m.ID {
		t.Fatalf("ListUserMemories: %v, %+v", err, mems)
	}
	if err := st.DeleteUserMemory(ctx, "alice", m.ID); err != nil {
		t.Fatalf("DeleteUserMemory: %v", err)
	}

	// Automations & Runs
	auto, err := st.SaveAutomation(ctx, &Automation{
		UserID:        "alice",
		Name:          "Morning low stock check",
		CronExpr:      "0 8 * * *",
		Domain:        "store-replenish",
		Prompt:        "Check low stock SKUs",
		NotifyChannel: IMChannelWeComWS,
	})
	if err != nil {
		t.Fatalf("SaveAutomation: %v", err)
	}
	run, err := st.SaveAutomationRun(ctx, &AutomationRun{
		AutomationID:  auto.ID,
		TimeSlot:      "2026-12-27T08:00Z",
		Status:        RunStatusCompletedFindings,
		Summary:       "3 SKUs below threshold",
		FindingsCount: 3,
	})
	if err != nil {
		t.Fatalf("SaveAutomationRun: %v", err)
	}
	// Duplicate slot with a different explicit run ID must conflict
	if _, err := st.SaveAutomationRun(ctx, &AutomationRun{
		ID:           "arun_duplicate",
		AutomationID: auto.ID,
		TimeSlot:     "2026-12-27T08:00Z",
		Status:       RunStatusCompletedSilent,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate slot, got %v", err)
	}
	runs, err := st.ListAutomationRuns(ctx, auto.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("ListAutomationRuns: %v, %+v", err, runs)
	}

	// Inbox
	item, err := st.CreateInboxItem(ctx, &InboxItem{
		UserID:          "alice",
		Kind:            InboxKindAutomationBriefing,
		Title:           "Low stock alert",
		Summary:         "3 SKUs below safety stock",
		AutomationID:    auto.ID,
		AutomationRunID: run.ID,
	})
	if err != nil {
		t.Fatalf("CreateInboxItem: %v", err)
	}
	unread, err := st.ListInboxItems(ctx, "alice", InboxStatusUnread)
	if err != nil || len(unread) != 1 || unread[0].ID != item.ID {
		t.Fatalf("ListInboxItems unread: %v, %+v", err, unread)
	}
	if _, err := st.UpdateInboxItemStatus(ctx, "alice", item.ID, InboxStatusActed); err != nil {
		t.Fatalf("UpdateInboxItemStatus: %v", err)
	}

	// IM Channel Configs: strictly two-way long-connection protocols, NO webhooks!
	for _, ct := range []IMChannelType{IMChannelWeComWS, IMChannelDingTalkStream, IMChannelFeishuWS} {
		cfg, err := st.SaveIMChannelConfig(ctx, &IMChannelConfig{
			ChannelType: ct,
			Name:        string(ct) + " bot",
			Enabled:     true,
			AppID:       "app_" + string(ct),
		})
		if err != nil {
			t.Fatalf("SaveIMChannelConfig(%s): %v", ct, err)
		}
		got, err := st.GetIMChannelConfig(ctx, cfg.ID)
		if err != nil || got.ChannelType != ct {
			t.Fatalf("GetIMChannelConfig: %v, %+v", err, got)
		}
	}

	for _, bad := range []IMChannelType{"wecom_webhook", "dingtalk_webhook", "feishu_webhook", "webhook", "slack"} {
		if _, err := st.SaveIMChannelConfig(ctx, &IMChannelConfig{
			ChannelType: bad,
			Name:        "Forbidden webhook",
			Enabled:     true,
			AppID:       "bad_app",
		}); !errors.Is(err, ErrInvalidIMChannelType) {
			t.Fatalf("expected ErrInvalidIMChannelType for %q, got %v", bad, err)
		}
	}

	// Also reject webhook notify_channel on Automation
	if _, err := st.SaveAutomation(ctx, &Automation{
		UserID:        "alice",
		Name:          "Bad notify",
		CronExpr:      "0 8 * * *",
		Prompt:        "test",
		NotifyChannel: "wecom_webhook",
	}); !errors.Is(err, ErrInvalidIMChannelType) {
		t.Fatalf("expected ErrInvalidIMChannelType on automation webhook notify_channel, got %v", err)
	}
}

func TestStoreConcurrentSafety(t *testing.T) {
	ctx := context.Background()
	st := NewInMemoryStore()
	thr, err := st.GetOrCreateGlobalThread(ctx, "alice")
	if err != nil {
		t.Fatalf("GetOrCreateGlobalThread: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _ = st.AppendMessage(ctx, &Message{ThreadID: thr.ID, Role: RoleUser, Content: "msg"})
			_, _ = st.AppendStreamEvent(ctx, &StreamEvent{RunID: "run_conc", ThreadID: thr.ID, Type: StreamEventDelta, Delta: "x"})
			_, _ = st.ListMessages(ctx, thr.ID, 5)
			_, _ = st.ListStreamEvents(ctx, "run_conc", 0)
		}(i)
	}
	wg.Wait()

	evts, err := st.ListStreamEvents(ctx, "run_conc", 0)
	if err != nil {
		t.Fatalf("ListStreamEvents: %v", err)
	}
	if len(evts) != 20 {
		t.Fatalf("expected 20 stream events, got %d", len(evts))
	}
	for i, e := range evts {
		if e.ID != int64(i+1) {
			t.Fatalf("expected monotonic event ID %d, got %d", i+1, e.ID)
		}
	}
}

func TestPostgresSchemaContainsAllAgentDBTables(t *testing.T) {
	raw, err := os.ReadFile("postgres_schema.sql")
	if err != nil {
		t.Fatalf("read postgres_schema.sql: %v", err)
	}
	sql := string(raw)
	required := []string{
		"CREATE TABLE IF NOT EXISTS threads",
		"CREATE TABLE IF NOT EXISTS messages",
		"CREATE TABLE IF NOT EXISTS user_memories",
		"CREATE TABLE IF NOT EXISTS automations",
		"CREATE TABLE IF NOT EXISTS automation_runs",
		"CREATE TABLE IF NOT EXISTS inbox_items",
		"CREATE TABLE IF NOT EXISTS im_channel_configs",
		"CREATE TABLE IF NOT EXISTS bff_sessions",
		"CREATE TABLE IF NOT EXISTS biz_sessions",
		"'wecom_ws', 'dingtalk_stream', 'feishu_ws'",
	}
	for _, needle := range required {
		if !strings.Contains(sql, needle) {
			t.Errorf("postgres_schema.sql missing %q", needle)
		}
	}
}
