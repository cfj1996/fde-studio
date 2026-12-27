package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type stubMCP struct{}

func (stubMCP) Initialize(_ context.Context, _ mcpclient.InitializeRequest) (*mcpclient.InitializeResult, error) {
	return &mcpclient.InitializeResult{SessionID: "sess-http-1"}, nil
}
func (stubMCP) ListTools(_ context.Context, _ mcpclient.ListToolsRequest) ([]mcpclient.ToolDefinition, error) {
	return []mcpclient.ToolDefinition{{Name: mcpclient.ToolDiscoverDomain}}, nil
}
func (stubMCP) DiscoverDomain(_ context.Context, req mcpclient.DiscoverDomainRequest) (*mcpclient.DiscoverDomainResult, error) {
	return &mcpclient.DiscoverDomainResult{Domain: req.Domain}, nil
}
func (stubMCP) CallTool(_ context.Context, _ mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error) {
	return &mcpclient.ToolCallResult{Content: []mcpclient.ContentItem{{Type: "text", Text: `{"ok":true}`}}}, nil
}
func (stubMCP) CloseSession(_ context.Context, _, _ string) error { return nil }

type testEnv struct {
	store     *store.InMemoryStore
	assistant *brain.Assistant
	scheduler *automation.Scheduler
	checker   *automation.StaticUserActiveChecker
	channels  *channels.Manager
	server    *Server
	ts        *httptest.Server
	client    *http.Client
}

func newTestEnv(t *testing.T, llm brain.LLMProvider, staticDir string) *testEnv {
	t.Helper()
	st := store.NewInMemoryStore()
	if llm == nil {
		llm = brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
			chunks := []string{"chunk-1 ", "chunk-2 ", "chunk-3"}
			var sb strings.Builder
			for _, c := range chunks {
				sb.WriteString(c)
				if onDelta != nil {
					onDelta(brain.StreamDelta{Content: c})
				}
			}
			return &brain.ChatResponse{Content: sb.String(), FinishReason: "stop"}, nil
		})
	}
	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   stubMCP{},
		LLM:   llm,
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}
	mgr := channels.NewManager(channels.ManagerConfig{
		Store:     st,
		Assistant: asst,
	})
	checker := automation.NewStaticUserActiveChecker()
	sched, err := automation.NewScheduler(automation.SchedulerConfig{
		Store:       st,
		UserChecker: checker,
		Runner:      &automation.BrainAutomationRunner{Assistant: asst},
		Notifier:    mgr,
	})
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	srv, err := NewServer(ServerConfig{
		Store:     st,
		Assistant: asst,
		Scheduler: sched,
		Channels:  mgr,
		StaticDir: staticDir,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	return &testEnv{
		store:     st,
		assistant: asst,
		scheduler: sched,
		checker:   checker,
		channels:  mgr,
		server:    srv,
		ts:        ts,
		client:    client,
	}
}

func (e *testEnv) login(t *testing.T, userID string) []*http.Cookie {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"user_id":      userID,
		"display_name": "Ops " + userID,
		"role":         "store_manager",
	})
	resp, err := e.client.Post(e.ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("login POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	if strings.Contains(strings.ToLower(string(raw)), "access_token") || strings.Contains(strings.ToLower(string(raw)), "refresh_token") {
		t.Fatalf("BFF login must not expose OAuth tokens in JSON body: %s", string(raw))
	}
	return resp.Cookies()
}

type parsedSSE struct {
	ID    string
	Event string
	Data  string
}

func readSSEFrames(t *testing.T, r io.Reader, limit int) []parsedSSE {
	t.Helper()
	scanner := bufio.NewScanner(r)
	var (
		frames []parsedSSE
		cur    parsedSSE
	)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if cur.Data != "" || cur.ID != "" {
				frames = append(frames, cur)
				cur = parsedSSE{}
				if limit > 0 && len(frames) >= limit {
					return frames
				}
			}
			continue
		}
		if strings.HasPrefix(line, "id:") {
			cur.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		} else if strings.HasPrefix(line, "event:") {
			cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			cur.Data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	return frames
}

func TestBFFAuthCookieAndHealthz(t *testing.T) {
	env := newTestEnv(t, nil, "")

	// /healthz requires no auth
	resp, err := http.Get(env.ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", resp.StatusCode)
	}

	// /api/v1/me without cookie -> 401
	resp, err = env.client.Get(env.ts.URL + "/api/v1/me")
	if err != nil {
		t.Fatalf("GET /api/v1/me: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without session cookie, got %d", resp.StatusCode)
	}

	// Login sets HttpOnly + SameSite=Lax cookie
	cookies := env.login(t, "u_alice")
	var sessCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == SessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatalf("expected %s cookie on login", SessionCookieName)
	}
	if !sessCookie.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}
	if sessCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected SameSite=Lax, got %v", sessCookie.SameSite)
	}

	// /api/v1/me succeeds with cookie
	resp, err = env.client.Get(env.ts.URL + "/api/v1/me")
	if err != nil {
		t.Fatalf("GET /api/v1/me: %v", err)
	}
	var me map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || me["user_id"] != "u_alice" {
		t.Fatalf("unexpected /api/v1/me response: status=%d body=%+v", resp.StatusCode, me)
	}

	// Logout clears session -> subsequent /api/v1/me returns 401
	resp, err = env.client.Post(env.ts.URL+"/api/v1/auth/logout", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/v1/auth/logout: %v", err)
	}
	resp.Body.Close()
	resp, err = env.client.Get(env.ts.URL + "/api/v1/me")
	if err != nil {
		t.Fatalf("GET /api/v1/me after logout: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", resp.StatusCode)
	}
}

func TestAssistantRunsSSEAndLastEventIDCatchUp(t *testing.T) {
	gate := make(chan struct{})
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, _ brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		onDelta(brain.StreamDelta{Content: "part-1 "})
		<-gate
		onDelta(brain.StreamDelta{Content: "part-2 "})
		onDelta(brain.StreamDelta{Content: "part-3"})
		return &brain.ChatResponse{Content: "part-1 part-2 part-3", FinishReason: "stop"}, nil
	})

	env := newTestEnv(t, llm, "")
	env.login(t, "u_bob")

	// Verify approve scope and raw Base64 are rejected with 400
	badScopeResp, _ := env.client.Post(env.ts.URL+"/api/v1/assistant/runs", "application/json", strings.NewReader(`{"text":"hi","scopes":["approve"]}`))
	badScopeResp.Body.Close()
	if badScopeResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for approve scope, got %d", badScopeResp.StatusCode)
	}
	badB64Resp, _ := env.client.Post(env.ts.URL+"/api/v1/assistant/runs", "application/json", strings.NewReader(`{"text":"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAA"}`))
	badB64Resp.Body.Close()
	if badB64Resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for inline base64 blob, got %d", badB64Resp.StatusCode)
	}

	// Start detached run
	startResp, err := env.client.Post(env.ts.URL+"/api/v1/assistant/runs", "application/json", strings.NewReader(`{"text":"生成补货方案","workspace_id":"ws-101","domain":"replenish"}`))
	if err != nil {
		t.Fatalf("POST /api/v1/assistant/runs: %v", err)
	}
	var started struct {
		RunID       string `json:"run_id"`
		WorkspaceID string `json:"workspace_id"`
	}
	_ = json.NewDecoder(startResp.Body).Decode(&started)
	startResp.Body.Close()
	if startResp.StatusCode != http.StatusAccepted || started.RunID == "" {
		t.Fatalf("unexpected start response: status=%d %+v", startResp.StatusCode, started)
	}

	// Open SSE stream, read first 2 events (run.start + first content.delta), then disconnect mid-stream.
	ctx1, cancel1 := context.WithTimeout(context.Background(), 5*time.Second)
	req1, _ := http.NewRequestWithContext(ctx1, http.MethodGet, env.ts.URL+"/api/v1/assistant/runs/"+started.RunID+"/stream", nil)
	resp1, err := env.client.Do(req1)
	if err != nil {
		t.Fatalf("GET stream #1: %v", err)
	}
	if !strings.HasPrefix(resp1.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", resp1.Header.Get("Content-Type"))
	}
	firstFrames := readSSEFrames(t, resp1.Body, 2)
	cancel1()
	resp1.Body.Close()

	if len(firstFrames) != 2 || firstFrames[0].Event != string(store.StreamEventStart) || firstFrames[1].Event != string(store.StreamEventDelta) {
		t.Fatalf("unexpected initial SSE frames: %+v", firstFrames)
	}
	lastID := firstFrames[1].ID

	// Release remaining LLM chunks while no client is connected (detached execution!)
	close(gate)

	// Reconnect with Last-Event-ID and receive strictly remaining events through run.done
	req2, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/assistant/runs/"+started.RunID+"/stream", nil)
	req2.Header.Set("Last-Event-ID", lastID)
	resp2, err := env.client.Do(req2)
	if err != nil {
		t.Fatalf("GET stream #2: %v", err)
	}
	restFrames := readSSEFrames(t, resp2.Body, 0)
	resp2.Body.Close()

	if len(restFrames) != 3 {
		t.Fatalf("expected 3 remaining frames (2 deltas + run.done), got %d: %+v", len(restFrames), restFrames)
	}
	if restFrames[len(restFrames)-1].Event != string(store.StreamEventDone) {
		t.Fatalf("expected final frame run.done, got %+v", restFrames[len(restFrames)-1])
	}
	// Verify zero duplicates across disconnect boundary
	seen := map[string]bool{}
	for _, f := range append(firstFrames, restFrames...) {
		if seen[f.ID] {
			t.Fatalf("duplicate SSE event id %s across Last-Event-ID reconnect", f.ID)
		}
		seen[f.ID] = true
	}
}

func TestThreadsInboxAutomationsChannelsAndStaticSPA(t *testing.T) {
	staticDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<html><body>FDE Agent SPA</body></html>"), 0o600)

	env := newTestEnv(t, nil, staticDir)
	env.login(t, "u_carol")

	// 1. Threads & Workspace thread isolation
	resp, _ := env.client.Get(env.ts.URL + "/api/v1/threads")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/threads status=%d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = env.client.Get(env.ts.URL + "/api/v1/workspaces/ws-A/thread?domain=pricing")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/workspaces/ws-A/thread status=%d", resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Automations: strictly reject approve scope with 400
	badAutoResp, _ := env.client.Post(env.ts.URL+"/api/v1/automations", "application/json", strings.NewReader(`{
		"name": "Forbidden Write",
		"cron_expr": "0 9 * * *",
		"prompt": "approve all",
		"scopes": ["read", "approve"]
	}`))
	badAutoResp.Body.Close()
	if badAutoResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting approve scope on automation, got %d", badAutoResp.StatusCode)
	}

	// Create valid automation (read/stage)
	createAutoResp, err := env.client.Post(env.ts.URL+"/api/v1/automations", "application/json", strings.NewReader(`{
		"name": "Morning Stock Check",
		"cron_expr": "0 8 * * *",
		"prompt": "inspect expiring dairy",
		"capability_hint": "stage"
	}`))
	if err != nil {
		t.Fatalf("POST /api/v1/automations: %v", err)
	}
	var createdAuto store.Automation
	_ = json.NewDecoder(createAutoResp.Body).Decode(&createdAuto)
	createAutoResp.Body.Close()
	if createAutoResp.StatusCode != http.StatusCreated || createdAuto.ID == "" {
		t.Fatalf("expected 201 creating automation, got %d %+v", createAutoResp.StatusCode, createdAuto)
	}

	// Run automation now -> creates Triage Inbox item
	runNowResp, err := env.client.Post(env.ts.URL+"/api/v1/automations/"+createdAuto.ID+"/run", "application/json", nil)
	if err != nil {
		t.Fatalf("POST run-now: %v", err)
	}
	var runNowPayload struct {
		Run       *store.AutomationRun `json:"run"`
		InboxItem *store.InboxItem     `json:"inbox_item"`
	}
	_ = json.NewDecoder(runNowResp.Body).Decode(&runNowPayload)
	runNowResp.Body.Close()
	if runNowResp.StatusCode != http.StatusOK || runNowPayload.InboxItem == nil {
		t.Fatalf("expected 200 + inbox item from run-now, got %d %+v", runNowResp.StatusCode, runNowPayload)
	}

	// Pause & resume automation via PATCH
	pauseReq, _ := http.NewRequest(http.MethodPatch, env.ts.URL+"/api/v1/automations/"+createdAuto.ID, strings.NewReader(`{"status":"paused"}`))
	pauseResp, _ := env.client.Do(pauseReq)
	pauseResp.Body.Close()
	if pauseResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 pausing automation, got %d", pauseResp.StatusCode)
	}

	// 3. Triage Inbox GET & PATCH status
	inboxResp, _ := env.client.Get(env.ts.URL + "/api/v1/inbox")
	var inboxList struct {
		Items []*store.InboxItem `json:"items"`
	}
	_ = json.NewDecoder(inboxResp.Body).Decode(&inboxList)
	inboxResp.Body.Close()
	if len(inboxList.Items) != 1 {
		t.Fatalf("expected 1 inbox item, got %d", len(inboxList.Items))
	}
	patchInboxReq, _ := http.NewRequest(http.MethodPatch, env.ts.URL+"/api/v1/inbox/"+inboxList.Items[0].ID, strings.NewReader(`{"status":"read"}`))
	patchInboxResp, _ := env.client.Do(patchInboxReq)
	var patchedItem store.InboxItem
	_ = json.NewDecoder(patchInboxResp.Body).Decode(&patchedItem)
	patchInboxResp.Body.Close()
	if patchInboxResp.StatusCode != http.StatusOK || patchedItem.Status != store.InboxStatusRead {
		t.Fatalf("expected patched inbox item status=read, got %d %+v", patchInboxResp.StatusCode, patchedItem)
	}

	// 4. IM Channels: reject webhook, accept wecom_ws, test message
	badChanReq, _ := http.NewRequest(http.MethodPut, env.ts.URL+"/api/v1/channels", strings.NewReader(`{
		"channel_type": "webhook",
		"name": "One-way Webhook"
	}`))
	badChanResp, _ := env.client.Do(badChanReq)
	badChanResp.Body.Close()
	if badChanResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting webhook channel, got %d", badChanResp.StatusCode)
	}

	goodChanReq, _ := http.NewRequest(http.MethodPut, env.ts.URL+"/api/v1/channels/wecom-1", strings.NewReader(`{
		"channel_type": "wecom_ws",
		"name": "WeCom Smart Bot",
		"enabled": false,
		"bot_id": "bot-1",
		"secret_ref": "super-secret"
	}`))
	goodChanResp, _ := env.client.Do(goodChanReq)
	var upserted struct {
		Channel store.IMChannelConfig `json:"channel"`
	}
	_ = json.NewDecoder(goodChanResp.Body).Decode(&upserted)
	goodChanResp.Body.Close()
	if goodChanResp.StatusCode != http.StatusOK || upserted.Channel.SecretRef != "***" {
		t.Fatalf("expected 200 with redacted secret, got %d %+v", goodChanResp.StatusCode, upserted)
	}

	testMsgResp, err := env.client.Post(env.ts.URL+"/api/v1/channels/wecom-1/test", "application/json", strings.NewReader(`{
		"channel_type": "wecom_ws",
		"mode": "dm",
		"text": "测试企微双向长连接"
	}`))
	if err != nil {
		t.Fatalf("POST channel test: %v", err)
	}
	var testRes channels.TestMessageResult
	_ = json.NewDecoder(testMsgResp.Body).Decode(&testRes)
	testMsgResp.Body.Close()
	if testMsgResp.StatusCode != http.StatusOK || testRes.OutboundText == "" {
		t.Fatalf("expected 200 with bidirectional test reply, got %d %+v", testMsgResp.StatusCode, testRes)
	}

	// 5. Static SPA fallback for non-/api/ routes
	spaResp, err := http.Get(env.ts.URL + "/workspaces/ws-A")
	if err != nil {
		t.Fatalf("GET SPA route: %v", err)
	}
	spaBody, _ := io.ReadAll(spaResp.Body)
	spaResp.Body.Close()
	if spaResp.StatusCode != http.StatusOK || !strings.Contains(string(spaBody), "FDE Agent SPA") {
		t.Fatalf("expected SPA index.html fallback, got %d %q", spaResp.StatusCode, string(spaBody))
	}
}

func TestStreamRunCrossUserForbidden(t *testing.T) {
	env := newTestEnv(t, nil, "")

	// User A logs in and starts a run.
	env.login(t, "user_a")
	startResp, err := env.client.Post(env.ts.URL+"/api/v1/assistant/runs", "application/json", strings.NewReader(`{"text":"user A confidential prompt"}`))
	if err != nil {
		t.Fatalf("POST /api/v1/assistant/runs: %v", err)
	}
	var started struct {
		RunID string `json:"run_id"`
	}
	_ = json.NewDecoder(startResp.Body).Decode(&started)
	startResp.Body.Close()
	if startResp.StatusCode != http.StatusAccepted || started.RunID == "" {
		t.Fatalf("unexpected start response: status=%d %+v", startResp.StatusCode, started)
	}

	// Drain User A's own SSE stream so events are also persisted in store.
	ownResp, err := env.client.Get(env.ts.URL + "/api/v1/assistant/runs/" + started.RunID + "/stream")
	if err != nil {
		t.Fatalf("GET own stream: %v", err)
	}
	_ = readSSEFrames(t, ownResp.Body, 0)
	ownResp.Body.Close()
	if ownResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for owner User A, got %d", ownResp.StatusCode)
	}

	// User B logs in with an independent cookie jar and attempts to subscribe to User A's runID.
	jarB, _ := cookiejar.New(nil)
	clientB := &http.Client{Jar: jarB}
	loginB, err := clientB.Post(env.ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"user_id":"user_b","display_name":"User B"}`))
	if err != nil {
		t.Fatalf("login User B: %v", err)
	}
	loginB.Body.Close()

	// 1. Direct check via in-memory runOwners map
	idorResp, err := clientB.Get(env.ts.URL + "/api/v1/assistant/runs/" + started.RunID + "/stream")
	if err != nil {
		t.Fatalf("GET stream as User B: %v", err)
	}
	idorBody, _ := io.ReadAll(idorResp.Body)
	idorResp.Body.Close()
	if idorResp.StatusCode != http.StatusForbidden || !strings.Contains(string(idorBody), "ERR_FORBIDDEN") {
		t.Fatalf("expected 403 ERR_FORBIDDEN for User B on User A's run, got %d: %s", idorResp.StatusCode, string(idorBody))
	}

	// 2. Fallback check via Store (simulating fresh server instance without cached runOwners entry)
	env.server.runOwnersMu.Lock()
	delete(env.server.runOwners, started.RunID)
	env.server.runOwnersMu.Unlock()

	idorResp2, err := clientB.Get(env.ts.URL + "/api/v1/assistant/runs/" + started.RunID + "/stream")
	if err != nil {
		t.Fatalf("GET stream as User B (store fallback): %v", err)
	}
	idorBody2, _ := io.ReadAll(idorResp2.Body)
	idorResp2.Body.Close()
	if idorResp2.StatusCode != http.StatusForbidden || !strings.Contains(string(idorBody2), "ERR_FORBIDDEN") {
		t.Fatalf("expected 403 ERR_FORBIDDEN via store fallback, got %d: %s", idorResp2.StatusCode, string(idorBody2))
	}
}

func TestUpsertChannelWithoutManagerReturns400OnInvalidConfig(t *testing.T) {
	st := store.NewInMemoryStore()
	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   stubMCP{},
		LLM:   brain.NewMockLLMProvider(),
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}
	// Construct Server intentionally with Channels == nil to exercise store fallback error path.
	srv, err := NewServer(ServerConfig{
		Store:     st,
		Assistant: asst,
		Channels:  nil,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	loginResp, _ := client.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"user_id":"u_ops"}`))
	loginResp.Body.Close()

	// Missing app_id and bot_id triggers store.ErrInvalidArgument; must return 400 cleanly without nil dereference panic.
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/channels", strings.NewReader(`{
		"channel_type": "wecom_ws",
		"name": "Missing AppID Bot"
	}`))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT /api/v1/channels: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when app_id missing and Channels==nil, got %d", resp.StatusCode)
	}
}

