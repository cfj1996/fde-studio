package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/httpapi"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// makeReadStageJWT crafts an unsigned test JWT carrying strictly read & stage scopes (never approve).
func makeReadStageJWT() string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"agent-web","scope":"read stage"}`))
	return hdr + "." + pay + ".sig"
}

type hubCallRecord struct {
	Method    string
	HostLevel string
	Auth      string
	ToolName  string
}

// startMockEnterpriseHub spins up a real HTTP JSON-RPC 2.0 mock Enterprise Hub `/mcp` server
// verifying strict read/stage token cap and tracking all MCP calls.
func startMockEnterpriseHub(t *testing.T) (*httptest.Server, *[]hubCallRecord, *sync.Mutex) {
	t.Helper()
	var (
		mu      sync.Mutex
		records []hubCallRecord
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") {
			token := strings.TrimPrefix(auth, "Bearer ")
			if err := mcpclient.ValidateTokenJWTScopes(token); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
		}

		var rpcReq mcpclient.RPCRequest
		if err := json.NewDecoder(r.Body).Decode(&rpcReq); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		rec := hubCallRecord{
			Method:    rpcReq.Method,
			HostLevel: r.Header.Get(mcpclient.HeaderHostLevel),
			Auth:      auth,
		}

		var result any
		switch rpcReq.Method {
		case "initialize":
			w.Header().Set(mcpclient.HeaderMCPSessionID, "hub-sess-e2e-1")
			result = map[string]any{
				"protocolVersion": mcpclient.DefaultProtocolVersion,
				"serverInfo":      map[string]any{"name": "mock-enterprise-hub", "version": "1.0.0"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []mcpclient.ToolDefinition{
					{Name: mcpclient.ToolDiscoverDomain, Description: "Discover business domain tools", InputSchema: map[string]any{"type": "object"}},
					{Name: "pricing.stage_markdown", Description: "Stage markdown pricing draft", InputSchema: map[string]any{"type": "object"}},
				},
			}
		case "tools/call":
			var params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(rpcReq.Params, &params)
			rec.ToolName = params.Name
			if params.Name == mcpclient.ToolDiscoverDomain {
				dom, _ := params.Arguments["domain"].(string)
				result = mcpclient.ToolCallResult{
					Content: []mcpclient.ContentItem{{
						Type: "text",
						Text: `{"domain":"` + dom + `","tools":[{"name":"pricing.stage_markdown","description":"stage markdown","inputSchema":{"type":"object"}}]}`,
					}},
				}
			} else {
				result = mcpclient.ToolCallResult{
					Content: []mcpclient.ContentItem{{
						Type: "text",
						Text: `{"workspace_id":"ws-draft-hub-01","status":"staged","items":2}`,
					}},
					Meta: map[string]any{"workspace_id": "ws-draft-hub-01"},
				}
			}
		default:
			result = map[string]any{}
		}

		mu.Lock()
		records = append(records, rec)
		mu.Unlock()

		rawRes, _ := json.Marshal(result)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mcpclient.RPCResponse{
			JSONRPC: "2.0",
			ID:      rpcReq.ID,
			Result:  rawRes,
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &records, &mu
}

func httpToWS(raw string) string {
	return "ws://" + strings.TrimPrefix(raw, "http://")
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

type sseFrame struct {
	ID    string
	Event string
	Data  string
}

func readSSE(r io.Reader, limit int) []sseFrame {
	sc := bufio.NewScanner(r)
	var frames []sseFrame
	var cur sseFrame
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if cur.ID != "" || cur.Data != "" {
				frames = append(frames, cur)
				cur = sseFrame{}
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

// Scenario 1: Web BFF login cookie -> Workspace A & B isolated sub-contexts ->
// live SSE stream + mid-stream disconnect & Last-Event-ID catch-up -> cross-workspace lightweight summary ref.
func TestE2E_WebBFF_WorkspaceIsolation_SSEReconnect_CrossWorkspaceRef(t *testing.T) {
	hubSrv, hubRecords, hubMu := startMockEnterpriseHub(t)

	sseGate := make(chan struct{})
	var (
		llmMu          sync.Mutex
		capturedPrompts []brain.ChatRequest
	)
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		llmMu.Lock()
		capturedPrompts = append(capturedPrompts, req)
		llmMu.Unlock()

		last := req.Messages[len(req.Messages)-1].Content
		if strings.Contains(last, "STREAM_RECONNECT_TEST") {
			onDelta(brain.StreamDelta{Content: "SSE-delta-1 "})
			<-sseGate
			onDelta(brain.StreamDelta{Content: "SSE-delta-2 "})
			onDelta(brain.StreamDelta{Content: "SSE-delta-3"})
			return &brain.ChatResponse{Content: "SSE-delta-1 SSE-delta-2 SSE-delta-3", FinishReason: "stop"}, nil
		}
		reply := "ACK: " + last
		onDelta(brain.StreamDelta{Content: reply})
		return &brain.ChatResponse{Content: reply, FinishReason: "stop"}, nil
	})

	app, err := BuildApp(Config{
		HubBaseURL: hubSrv.URL,
		HubToken:   makeReadStageJWT(),
		WebBaseURL: "https://agent.fde.local",
	}, llm)
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}

	webSrv := httptest.NewServer(app.HTTPAPI)
	defer webSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// 1. BFF Login cookie check (HttpOnly, SameSite=Lax, no OAuth tokens in body)
	loginResp, err := client.Post(webSrv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"user_id":"mgr_lin","display_name":"Lin","role":"ops"}`))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	loginBody, _ := io.ReadAll(loginResp.Body)
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}
	if strings.Contains(string(loginBody), "access_token") {
		t.Fatalf("login body must not leak OAuth tokens: %s", string(loginBody))
	}
	var foundCookie bool
	for _, c := range loginResp.Cookies() {
		if c.Name == httpapi.SessionCookieName && c.HttpOnly && c.SameSite == http.SameSiteLaxMode {
			foundCookie = true
			app.Sessions.UpdateHubTokens(c.Value, makeReadStageJWT(), "", time.Now().UTC().Add(15*time.Minute))
		}
	}
	if !foundCookie {
		t.Fatal("missing HttpOnly SameSite=Lax BFF session cookie")
	}

	// 2. Send secret turn in Workspace A and separate turn in Workspace B
	startRun := func(payload string) string {
		r, err := client.Post(webSrv.URL+"/api/v1/assistant/runs", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatalf("start run: %v", err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusAccepted {
			b, _ := io.ReadAll(r.Body)
			t.Fatalf("expected 202, got %d: %s", r.StatusCode, string(b))
		}
		var out struct {
			RunID string `json:"run_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		return out.RunID
	}

	runA := startRun(`{"workspace_id":"ws-alpha","domain":"pricing","text":"ALPHA_SECRET_CHAT_TURN_999"}`)
	// Drain run A via SSE until done
	respA, _ := client.Get(webSrv.URL + "/api/v1/assistant/runs/" + runA + "/stream")
	_ = readSSE(respA.Body, 0)
	respA.Body.Close()

	// 3. Live SSE stream with mid-stream disconnect & Last-Event-ID catch-up on Workspace B
	runB := startRun(`{"workspace_id":"ws-beta","domain":"replenish","text":"STREAM_RECONNECT_TEST"}`)
	ctx1, cancel1 := context.WithTimeout(context.Background(), 5*time.Second)
	req1, _ := http.NewRequestWithContext(ctx1, http.MethodGet, webSrv.URL+"/api/v1/assistant/runs/"+runB+"/stream", nil)
	sResp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("SSE stream #1: %v", err)
	}
	part1 := readSSE(sResp1.Body, 2) // run.start + first delta
	cancel1()
	sResp1.Body.Close()
	if len(part1) != 2 {
		t.Fatalf("expected 2 initial SSE frames, got %d", len(part1))
	}

	// Unblock LLM while client is disconnected (detached run finishes in background)
	close(sseGate)

	// Reconnect using Last-Event-ID
	req2, _ := http.NewRequest(http.MethodGet, webSrv.URL+"/api/v1/assistant/runs/"+runB+"/stream", nil)
	req2.Header.Set("Last-Event-ID", part1[1].ID)
	sResp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("SSE stream #2: %v", err)
	}
	part2 := readSSE(sResp2.Body, 0)
	sResp2.Body.Close()

	allFrames := append(part1, part2...)
	if len(allFrames) != 5 || allFrames[len(allFrames)-1].Event != string(store.StreamEventDone) {
		t.Fatalf("expected 5 total SSE frames ending in run.done, got %d: %+v", len(allFrames), allFrames)
	}

	// 4. Verify Workspace A & Workspace B threads are strictly isolated
	getThreadMsgs := func(wsID string) []store.Message {
		r, err := client.Get(webSrv.URL + "/api/v1/workspaces/" + wsID + "/thread")
		if err != nil {
			t.Fatalf("GET workspace thread %s: %v", wsID, err)
		}
		defer r.Body.Close()
		var out struct {
			Messages []store.Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		return out.Messages
	}

	msgsA := getThreadMsgs("ws-alpha")
	msgsB := getThreadMsgs("ws-beta")
	for _, m := range msgsB {
		if strings.Contains(m.Content, "ALPHA_SECRET_CHAT_TURN_999") {
			t.Fatalf("Workspace B thread leaked Workspace A raw history: %+v", m)
		}
	}
	if len(msgsA) < 2 || len(msgsB) < 2 {
		t.Fatalf("expected >=2 messages in each workspace thread, got A=%d B=%d", len(msgsA), len(msgsB))
	}

	// 5. Cross-workspace lightweight summary ref in Workspace B (summary ONLY, zero raw chat history)
	runCross := startRun(`{
		"workspace_id": "ws-beta",
		"domain": "replenish",
		"text": "Align replenish qty with pricing draft",
		"cross_workspace_refs": [{
			"workspace_id": "ws-alpha",
			"title": "East Pricing Draft",
			"domain": "pricing",
			"status": "draft",
			"summary": "2 dairy SKUs discounted to 88% cost floor"
		}]
	}`)
	respC, _ := client.Get(webSrv.URL + "/api/v1/assistant/runs/" + runCross + "/stream")
	_ = readSSE(respC.Body, 0)
	respC.Body.Close()

	llmMu.Lock()
	lastPrompt := capturedPrompts[len(capturedPrompts)-1]
	llmMu.Unlock()

	var fullPrompt strings.Builder
	for _, m := range lastPrompt.Messages {
		fullPrompt.WriteString(m.Content)
		fullPrompt.WriteByte('\n')
	}
	if !strings.Contains(fullPrompt.String(), "2 dairy SKUs discounted to 88% cost floor") {
		t.Fatalf("expected lightweight cross-workspace summary in prompt, got:\n%s", fullPrompt.String())
	}
	if strings.Contains(fullPrompt.String(), "ALPHA_SECRET_CHAT_TURN_999") {
		t.Fatalf("cross-workspace ref MUST NOT leak Workspace A raw chat history:\n%s", fullPrompt.String())
	}

	// Verify Enterprise Hub /mcp was called with HostLevel L3_WEB
	hubMu.Lock()
	defer hubMu.Unlock()
	if len(*hubRecords) == 0 || (*hubRecords)[0].HostLevel != string(mcpclient.HostLevelL3Web) {
		t.Fatalf("expected Enterprise Hub /mcp calls with L3_WEB, got %+v", *hubRecords)
	}
}

// Scenario 2: All 3 live WebSocket IM bots (WeCom WS, DingTalk Stream WS, Feishu WS) running simultaneously
// against mock IM WS servers and calling mock Enterprise Hub /mcp (proving read/stage cap & zero direct Java calls).
func TestE2E_AllThreeLiveIMWebSocketBots_SimultaneousViaEnterpriseHubMCP(t *testing.T) {
	hubSrv, hubRecords, hubMu := startMockEnterpriseHub(t)

	// Scripted LLM that calls Enterprise Hub MCP tool on turn 1, then streams final reply on turn 2.
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		hasToolResult := false
		for _, m := range req.Messages {
			if m.Role == string(store.RoleTool) {
				hasToolResult = true
				break
			}
		}
		if !hasToolResult {
			return &brain.ChatResponse{
				ToolCalls: []store.ToolCallRecord{{
					ID:        "tc-hub-1",
					Name:      "pricing.stage_markdown",
					Arguments: map[string]any{"store": "east-01", "discount": 0.88},
				}},
				FinishReason: "tool_calls",
			}, nil
		}
		chunks := []string{"已通过 Enterprise Hub MCP 完成草稿生成，", "工作区已就绪。"}
		var sb strings.Builder
		for _, c := range chunks {
			sb.WriteString(c)
			if onDelta != nil {
				onDelta(brain.StreamDelta{Content: c})
			}
		}
		return &brain.ChatResponse{Content: sb.String(), FinishReason: "stop"}, nil
	})

	app, err := BuildApp(Config{
		HubBaseURL: hubSrv.URL,
		HubToken:   makeReadStageJWT(),
		WebBaseURL: "https://agent.fde.local",
	}, llm)
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}

	// Seed per-user short-lived Hub JWT sessions for each IM employee (zero global static MCP token).
	for _, uid := range []string{"wecom_u1", "dingtalk_u1", "feishu_u1"} {
		app.Sessions.Create(httpapi.SessionUser{
			UserID:   uid,
			TenantID: "default",
			Role:     "operator",
			HubToken: makeReadStageJWT(),
		})
	}

	// Reject one-way webhook bot explicitly
	if _, _, err := app.Channels.UpsertChannel(context.Background(), &store.IMChannelConfig{
		ID:          "bad-webhook",
		ChannelType: "webhook",
		Name:        "Forbidden Webhook",
		AppID:       "x",
		Enabled:     true,
	}); err == nil {
		t.Fatal("expected Manager to reject one-way webhook channel")
	}

	// Mock Server 1: WeCom Smart Bot WS
	var wecomFinished atomic.Bool
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")
		var sub map[string]any
		if err := wsjson.Read(r.Context(), ws, &sub); err != nil {
			return
		}
		hdr, _ := sub["headers"].(map[string]any)
		_ = wsjson.Write(r.Context(), ws, map[string]any{
			"cmd":     "aibot_subscribe",
			"headers": map[string]any{"req_id": hdr["req_id"]},
			"errcode": 0,
		})
		_ = wsjson.Write(r.Context(), ws, map[string]any{
			"cmd":     "aibot_msg_callback",
			"headers": map[string]any{"req_id": "wc-req-1"},
			"body": map[string]any{
				"msgid":    "wc-e2e-1",
				"chattype": "single",
				"from":     map[string]any{"userid": "wecom_u1"},
				"text":     map[string]any{"content": "企微触发调价草稿"},
			},
		})
		for {
			var f map[string]any
			if err := wsjson.Read(r.Context(), ws, &f); err != nil {
				return
			}
			if f["cmd"] == "aibot_respond_msg" {
				if body, ok := f["body"].(map[string]any); ok {
					if st, ok := body["stream"].(map[string]any); ok {
						if fin, _ := st["finish"].(bool); fin && strings.Contains(st["content"].(string), "ws-draft-hub-01") {
							wecomFinished.Store(true)
						}
					}
				}
			}
		}
	}))
	defer wecomSrv.Close()

	// Mock Server 2: DingTalk Stream WS
	var dingtalkReplied atomic.Bool
	var dtSrv *httptest.Server
	dtMux := http.NewServeMux()
	dtMux.HandleFunc("/open", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"endpoint": httpToWS(dtSrv.URL) + "/ws",
			"ticket":   "dt-e2e-ticket",
		})
	})
	dtMux.HandleFunc("/reply", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if wsURL, _ := body["workspaceUrl"].(string); strings.Contains(wsURL, "ws-draft-hub-01") {
			dingtalkReplied.Store(true)
		}
		w.WriteHeader(http.StatusOK)
	})
	dtMux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")
		dataBytes, _ := json.Marshal(map[string]any{
			"msgId":            "dt-e2e-1",
			"conversationId":   "dt-conv-1",
			"conversationType": "2",
			"senderStaffId":    "dingtalk_u1",
			"sessionWebhook":   dtSrv.URL + "/reply",
			"text":             map[string]any{"content": "@助手 钉钉群聊触发调价草稿"},
		})
		_ = wsjson.Write(r.Context(), ws, map[string]any{
			"specVersion": "1.0",
			"type":        "CALLBACK",
			"headers":     map[string]any{"messageId": "dt-mid-1", "topic": "/v1.0/im/bot/messages/get"},
			"data":        string(dataBytes),
		})
		for {
			var ack map[string]any
			if err := wsjson.Read(r.Context(), ws, &ack); err != nil {
				return
			}
		}
	})
	dtSrv = httptest.NewServer(dtMux)
	defer dtSrv.Close()

	// Mock Server 3: Feishu Official WS
	var feishuReplied atomic.Bool
	var fsSrv *httptest.Server
	fsMux := http.NewServeMux()
	fsMux.HandleFunc("/callback/ws/endpoint", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"URL":          httpToWS(fsSrv.URL) + "/ws",
				"ClientConfig": map[string]any{"PingInterval": 5},
			},
		})
	})
	fsMux.HandleFunc("/open-apis/im/v1/messages/om_e2e_1/reply", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"message_id": "om_e2e_reply_1"},
		})
	})
	fsMux.HandleFunc("/open-apis/im/v1/messages/om_e2e_reply_1", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if fin, _ := body["finish"].(bool); fin {
			if content, _ := body["content"].(string); strings.Contains(content, "ws-draft-hub-01") {
				feishuReplied.Store(true)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0})
	})
	fsMux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")
		_ = wsjson.Write(r.Context(), ws, map[string]any{
			"type":     "event",
			"frame_id": "fs-f1",
			"schema":   "2.0",
			"header":   map[string]any{"event_id": "fs-evt-1", "event_type": "im.message.receive_v1"},
			"event": map[string]any{
				"sender": map[string]any{"sender_id": map[string]any{"open_id": "feishu_u1"}},
				"message": map[string]any{
					"message_id": "om_e2e_1",
					"chat_id":    "oc_e2e_1",
					"chat_type":  "p2p",
					"content":    `{"text":"飞书单聊触发调价草稿"}`,
				},
			},
		})
		for {
			var ack map[string]any
			if err := wsjson.Read(r.Context(), ws, &ack); err != nil {
				return
			}
		}
	})
	fsSrv = httptest.NewServer(fsMux)
	defer fsSrv.Close()

	// Register & start all 3 genuine two-way WebSocket bots simultaneously
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wecomDrv, err := channels.NewWeComWSDriver(channels.WeComWSConfig{
		ChannelID:  "wecom-live",
		BotID:      "wc-bot",
		Secret:     "wc-sec",
		WSEndpoint: httpToWS(wecomSrv.URL),
		WebBaseURL: "https://agent.fde.local",
		Assistant:  app.Assistant,
	})
	if err != nil {
		t.Fatalf("NewWeComWSDriver: %v", err)
	}
	dtDrv, err := channels.NewDingTalkStreamDriver(channels.DingTalkStreamConfig{
		ChannelID:         "dingtalk-live",
		ClientID:          "dt-cid",
		ClientSecret:      "dt-csec",
		OpenConnectionURL: dtSrv.URL + "/open",
		WebBaseURL:        "https://agent.fde.local",
		Assistant:         app.Assistant,
	})
	if err != nil {
		t.Fatalf("NewDingTalkStreamDriver: %v", err)
	}
	fsDrv, err := channels.NewFeishuWSDriver(channels.FeishuWSConfig{
		ChannelID:  "feishu-live",
		AppID:      "fs-app",
		AppSecret:  "fs-sec",
		APIBaseURL: fsSrv.URL,
		WebBaseURL: "https://agent.fde.local",
		Assistant:  app.Assistant,
	})
	if err != nil {
		t.Fatalf("NewFeishuWSDriver: %v", err)
	}

	_ = app.Channels.RegisterDriver("wecom-live", store.IMChannelWeComWS, wecomDrv)
	_ = app.Channels.RegisterDriver("dingtalk-live", store.IMChannelDingTalkStream, dtDrv)
	_ = app.Channels.RegisterDriver("feishu-live", store.IMChannelFeishuWS, fsDrv)

	if err := app.Channels.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}
	defer app.Channels.StopAll()

	// Wait until ALL 3 bots are CONNECTED and ALL 3 completed bidirectional replies via Enterprise Hub /mcp
	waitUntil(t, 5*time.Second, "all 3 IM WS bots connected & replied via Enterprise Hub /mcp", func() bool {
		if !wecomFinished.Load() || !dingtalkReplied.Load() || !feishuReplied.Load() {
			return false
		}
		statuses := app.Channels.ListStatuses()
		if len(statuses) != 3 {
			return false
		}
		for _, st := range statuses {
			if st.State != channels.StateConnected {
				return false
			}
		}
		return true
	})

	// Verify Enterprise Hub /mcp recorded tool calls from all 3 bots with HostLevel L2_IM
	hubMu.Lock()
	defer hubMu.Unlock()
	toolCalls := 0
	for _, rec := range *hubRecords {
		if rec.HostLevel != string(mcpclient.HostLevelL2IM) {
			t.Fatalf("expected HostLevel L2_IM on IM calls, got %+v", rec)
		}
		if rec.Method == "tools/call" && rec.ToolName == "pricing.stage_markdown" {
			toolCalls++
		}
	}
	if toolCalls != 3 {
		t.Fatalf("expected 3 Enterprise Hub MCP tool calls (one per IM WS bot), got %d", toolCalls)
	}
}

// Scenario 3: Cloud Automation scheduled run creating Triage Inbox item + notifying IM channel +
// auto-pausing when user is revoked.
func TestE2E_CloudAutomation_TriageInbox_IMNotification_AndRevocationAutoPause(t *testing.T) {
	hubSrv, _, _ := startMockEnterpriseHub(t)

	var llmExecCount atomic.Int32
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, _ brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		llmExecCount.Add(1)
		finding := `{"has_findings":true,"findings_count":3,"title":"华东冷链临期告警","summary":"检测到 3 个 SKU 将在 48 小时内到期，已生成调价草稿","workspace_id":"ws-auto-900"}`
		onDelta(brain.StreamDelta{Content: finding})
		return &brain.ChatResponse{Content: finding, FinishReason: "stop"}, nil
	})

	app, err := BuildApp(Config{
		HubBaseURL: hubSrv.URL,
		HubToken:   makeReadStageJWT(),
		WebBaseURL: "https://agent.fde.local",
	}, llm)
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}

	// Start a live WeCom WS server to capture proactive Cloud Automation briefing
	var (
		imMu            sync.Mutex
		proactiveFrames []map[string]any
	)
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")
		var sub map[string]any
		if err := wsjson.Read(r.Context(), ws, &sub); err != nil {
			return
		}
		hdr, _ := sub["headers"].(map[string]any)
		_ = wsjson.Write(r.Context(), ws, map[string]any{
			"cmd":     "aibot_subscribe",
			"headers": map[string]any{"req_id": hdr["req_id"]},
			"errcode": 0,
		})
		for {
			var frame map[string]any
			if err := wsjson.Read(r.Context(), ws, &frame); err != nil {
				return
			}
			if frame["cmd"] == "aibot_send_msg" {
				imMu.Lock()
				proactiveFrames = append(proactiveFrames, frame)
				imMu.Unlock()
			}
		}
	}))
	defer wecomSrv.Close()

	wecomDrv, err := channels.NewWeComWSDriver(channels.WeComWSConfig{
		ChannelID:  "wecom-auto-notify",
		BotID:      "wc-auto",
		Secret:     "wc-sec",
		WSEndpoint: httpToWS(wecomSrv.URL),
		WebBaseURL: "https://agent.fde.local",
		Assistant:  app.Assistant,
	})
	if err != nil {
		t.Fatalf("NewWeComWSDriver: %v", err)
	}
	_ = app.Channels.RegisterDriver("wecom-auto-notify", store.IMChannelWeComWS, wecomDrv)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := app.Channels.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}
	defer app.Channels.StopAll()

	waitUntil(t, 3*time.Second, "WeCom WS driver connected for automation notifications", func() bool {
		return wecomDrv.Status().State == channels.StateConnected
	})

	// Spin up HTTP BFF server
	webSrv := httptest.NewServer(app.HTTPAPI)
	defer webSrv.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// Login as ops_director and attach their per-user short-lived Hub JWT
	loginResp, _ := client.Post(webSrv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"user_id":"ops_director","display_name":"Director"}`))
	for _, c := range loginResp.Cookies() {
		if c.Name == httpapi.SessionCookieName {
			app.Sessions.UpdateHubTokens(c.Value, makeReadStageJWT(), "", time.Now().UTC().Add(15*time.Minute))
		}
	}
	loginResp.Body.Close()

	// Reject approve scope on POST /api/v1/automations
	badResp, _ := client.Post(webSrv.URL+"/api/v1/automations", "application/json", strings.NewReader(`{
		"name":"Illegal Nightly Approval",
		"cron_expr":"0 8 * * *",
		"prompt":"auto approve all changes",
		"scopes":["approve"]
	}`))
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting approve scope, got %d", badResp.StatusCode)
	}

	// Create valid read/stage automation notifying wecom_ws
	createResp, err := client.Post(webSrv.URL+"/api/v1/automations", "application/json", strings.NewReader(`{
		"name":"Daily Cold-Chain Expiry Patrol",
		"cron_expr":"0 8 * * *",
		"prompt":"Check cold-chain items expiring within 48h and stage markdown draft",
		"capability_hint":"stage",
		"notify_channel":"wecom_ws"
	}`))
	if err != nil {
		t.Fatalf("create automation: %v", err)
	}
	var createdAuto store.Automation
	_ = json.NewDecoder(createResp.Body).Decode(&createdAuto)
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating automation, got %d", createResp.StatusCode)
	}

	// Trigger scheduled tick at 08:00 UTC -> should run, create Triage Inbox item, and push IM proactive briefing
	tick1Time := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	runs1, err := app.Scheduler.Tick(ctx, tick1Time)
	if err != nil {
		t.Fatalf("Scheduler.Tick #1: %v", err)
	}
	if len(runs1) != 1 || runs1[0].Status != store.RunStatusCompletedFindings {
		t.Fatalf("expected 1 completed_findings run, got %+v", runs1)
	}

	// Verify Triage Inbox item visible over HTTP BFF
	inboxResp, _ := client.Get(webSrv.URL + "/api/v1/inbox")
	var inboxOut struct {
		Items []*store.InboxItem `json:"items"`
	}
	_ = json.NewDecoder(inboxResp.Body).Decode(&inboxOut)
	inboxResp.Body.Close()
	if len(inboxOut.Items) != 1 || inboxOut.Items[0].WorkspaceID != "ws-auto-900" {
		t.Fatalf("expected 1 Triage Inbox item linked to ws-auto-900, got %+v", inboxOut.Items)
	}

	// Verify proactive IM briefing delivered over live WeCom WS connection
	waitUntil(t, 3*time.Second, "proactive briefing delivered over WeCom WS", func() bool {
		imMu.Lock()
		defer imMu.Unlock()
		return len(proactiveFrames) == 1
	})
	imMu.Lock()
	bodyMap, _ := proactiveFrames[0]["body"].(map[string]any)
	imMu.Unlock()
	if bodyMap["touser"] != "ops_director" || !strings.Contains(bodyMap["workspace_url"].(string), "ws-auto-900") {
		t.Fatalf("unexpected WeCom proactive briefing payload: %+v", bodyMap)
	}

	// Now revoke ops_director (Hub pe invalidated) and trigger next day's 08:00 UTC tick
	app.UserChecker.Revoke("ops_director", "employee offboarded (pe revoked)")
	runsBefore := llmExecCount.Load()

	tick2Time := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	runs2, err := app.Scheduler.Tick(ctx, tick2Time)
	if err != nil {
		t.Fatalf("Scheduler.Tick #2: %v", err)
	}
	if len(runs2) != 1 || runs2[0].Status != store.RunStatusSkippedRevoked {
		t.Fatalf("expected skipped_revoked run after revocation, got %+v", runs2)
	}
	if llmExecCount.Load() != runsBefore {
		t.Fatalf("revoked user automation must NOT invoke LLM/MCP")
	}

	// Verify automation is auto-paused as paused_revoked and cannot be resumed via PATCH
	autoAfter, err := app.Store.GetAutomation(ctx, createdAuto.ID)
	if err != nil {
		t.Fatalf("GetAutomation: %v", err)
	}
	if autoAfter.Status != store.AutomationStatusPausedRevoked {
		t.Fatalf("expected status paused_revoked, got %q", autoAfter.Status)
	}

	resumeReq, _ := http.NewRequest(http.MethodPatch, webSrv.URL+"/api/v1/automations/"+createdAuto.ID, strings.NewReader(`{"status":"active"}`))
	resumeResp, _ := client.Do(resumeReq)
	resumeResp.Body.Close()
	if resumeResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when trying to resume revoked automation, got %d", resumeResp.StatusCode)
	}
}
