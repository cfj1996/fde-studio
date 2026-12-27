package channels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type stubMCPClient struct {
	mu           sync.Mutex
	hostLevels   []mcpclient.HostLevel
	scopesSeen   [][]string
	workspaceID  string
	toolInvoked  int
}

func (s *stubMCPClient) Initialize(_ context.Context, req mcpclient.InitializeRequest) (*mcpclient.InitializeResult, error) {
	s.mu.Lock()
	s.hostLevels = append(s.hostLevels, req.HostLevel)
	s.scopesSeen = append(s.scopesSeen, append([]string(nil), req.Scopes...))
	s.mu.Unlock()
	return &mcpclient.InitializeResult{SessionID: "sess-im-1"}, nil
}

func (s *stubMCPClient) ListTools(_ context.Context, _ mcpclient.ListToolsRequest) ([]mcpclient.ToolDefinition, error) {
	return []mcpclient.ToolDefinition{
		{Name: mcpclient.ToolDiscoverDomain, Description: "discover domain"},
	}, nil
}

func (s *stubMCPClient) DiscoverDomain(_ context.Context, req mcpclient.DiscoverDomainRequest) (*mcpclient.DiscoverDomainResult, error) {
	return &mcpclient.DiscoverDomainResult{Domain: req.Domain}, nil
}

func (s *stubMCPClient) CallTool(_ context.Context, req mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error) {
	s.mu.Lock()
	s.toolInvoked++
	wsID := s.workspaceID
	s.mu.Unlock()
	meta := map[string]any{}
	if wsID != "" {
		meta["workspace_id"] = wsID
	}
	return &mcpclient.ToolCallResult{
		Content: []mcpclient.ContentItem{{Type: "text", Text: `{"ok":true}`}},
		Meta:    meta,
	}, nil
}

func (s *stubMCPClient) CloseSession(_ context.Context, _, _ string) error { return nil }

func newTestAssistant(t *testing.T, llm brain.LLMProvider, mcp *stubMCPClient) *brain.Assistant {
	t.Helper()
	st := store.NewInMemoryStore()
	if mcp == nil {
		mcp = &stubMCPClient{}
	}
	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   mcp,
		LLM:   llm,
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}
	return asst
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func httpToWSURL(raw string) string {
	if strings.HasPrefix(raw, "https://") {
		return "wss://" + strings.TrimPrefix(raw, "https://")
	}
	return "ws://" + strings.TrimPrefix(raw, "http://")
}

func TestDedupCacheTTLAndConcurrency(t *testing.T) {
	now := time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	cache := NewDedupCache(5*time.Second, clock)

	if cache.SeenOrAdd("msg-1") {
		t.Fatal("expected first insert to return false")
	}
	if !cache.SeenOrAdd("msg-1") {
		t.Fatal("expected duplicate within TTL to return true")
	}
	if !cache.Contains("msg-1") {
		t.Fatal("expected Contains to be true")
	}

	mu.Lock()
	now = now.Add(6 * time.Second)
	mu.Unlock()

	if cache.Contains("msg-1") {
		t.Fatal("expected entry to expire after TTL")
	}
	if cache.SeenOrAdd("msg-1") {
		t.Fatal("expected re-insert after TTL expiry to return false")
	}
}

func TestWeComWS_SubscribePingStreamingAndReconnect(t *testing.T) {
	mcpStub := &stubMCPClient{}
	var llmCalls atomic.Int32
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		llmCalls.Add(1)
		chunks := []string{"已检索华东门店，", "发现 2 个临期 SKU，", "草稿已就绪。"}
		var sb strings.Builder
		for _, c := range chunks {
			sb.WriteString(c)
			if onDelta != nil {
				onDelta(brain.StreamDelta{Content: c})
			}
		}
		return &brain.ChatResponse{Content: sb.String(), FinishReason: "stop"}, nil
	})
	asst := newTestAssistant(t, llm, mcpStub)

	var (
		mu             sync.Mutex
		connCount      int
		subscribeCount int
		pingCount      int
		streamFrames   []wecomStreamPayload
		proactiveCount int
		activeSrvConn  *websocket.Conn
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "server close")

		mu.Lock()
		connCount++
		thisConn := connCount
		activeSrvConn = ws
		mu.Unlock()

		// Expect aibot_subscribe as first frame
		var sub wecomFrame
		if err := wsjson.Read(r.Context(), ws, &sub); err != nil {
			return
		}
		if sub.Cmd != "aibot_subscribe" {
			t.Errorf("expected aibot_subscribe, got %q", sub.Cmd)
			return
		}
		var subBody wecomSubscribeBody
		_ = json.Unmarshal(sub.Body, &subBody)
		if subBody.BotID != "bot-wecom-01" || subBody.Secret != "sec-wecom-01" {
			t.Errorf("unexpected subscribe credentials: %+v", subBody)
			return
		}

		mu.Lock()
		subscribeCount++
		mu.Unlock()

		// Acknowledge subscribe
		if err := wsjson.Write(r.Context(), ws, wecomFrame{
			Cmd:     "aibot_subscribe",
			Headers: wecomHeaders{ReqID: sub.Headers.ReqID},
			ErrCode: 0,
			ErrMsg:  "ok",
		}); err != nil {
			return
		}

		// On first connection, push inbound DM + duplicate msgid once subscribed.
		if thisConn == 1 {
			go func() {
				bodyJSON, _ := json.Marshal(map[string]any{
					"msgid":    "wc-msg-100",
					"chattype": "single",
					"chatid":   "chat-dm-1",
					"from":     map[string]any{"userid": "emp_zhang"},
					"msgtype":  "text",
					"text":     map[string]any{"content": "查一下华东门店临期库存"},
				})
				_ = wsjson.Write(r.Context(), ws, wecomFrame{
					Cmd:     "aibot_msg_callback",
					Headers: wecomHeaders{ReqID: "req-in-1"},
					Body:    bodyJSON,
				})
				// Duplicate msgid must be ignored by DedupCache
				_ = wsjson.Write(r.Context(), ws, wecomFrame{
					Cmd:     "aibot_msg_callback",
					Headers: wecomHeaders{ReqID: "req-in-1-dup"},
					Body:    bodyJSON,
				})
			}()
		}

		for {
			var frame wecomFrame
			if err := wsjson.Read(r.Context(), ws, &frame); err != nil {
				return
			}
			switch frame.Cmd {
			case "ping":
				mu.Lock()
				pingCount++
				mu.Unlock()
				_ = wsjson.Write(r.Context(), ws, wecomFrame{
					Cmd:     "pong",
					Headers: wecomHeaders{ReqID: frame.Headers.ReqID},
					ErrCode: 0,
				})
			case "aibot_respond_msg":
				var resp wecomRespondBody
				if json.Unmarshal(frame.Body, &resp) == nil && resp.Stream != nil {
					mu.Lock()
					streamFrames = append(streamFrames, *resp.Stream)
					mu.Unlock()
				}
			case "aibot_send_msg":
				mu.Lock()
				proactiveCount++
				mu.Unlock()
			}
		}
	}))
	defer srv.Close()

	drv, err := NewWeComWSDriver(WeComWSConfig{
		ChannelID:          "wecom-main",
		BotID:              "bot-wecom-01",
		Secret:             "sec-wecom-01",
		WSEndpoint:         httpToWSURL(srv.URL),
		WebBaseURL:         "https://agent.example.com",
		Assistant:          asst,
		PingInterval:       40 * time.Millisecond,
		ReconnectBaseDelay: 30 * time.Millisecond,
		ReconnectMaxDelay:  100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewWeComWSDriver: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := drv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer drv.Stop()

	// Wait for connected + ping + streaming reply finish=true.
	waitForCondition(t, 4*time.Second, "WeCom connected, pinged, and finished streaming reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		if drv.Status().State != StateConnected || pingCount < 1 || len(streamFrames) < 4 {
			return false
		}
		return streamFrames[len(streamFrames)-1].Finish
	})

	mu.Lock()
	gotStreams := append([]wecomStreamPayload(nil), streamFrames...)
	firstConn := activeSrvConn
	mu.Unlock()

	// Verify cumulative deltas followed by finish=true
	if len(gotStreams) != 4 {
		t.Fatalf("expected 4 stream frames (3 deltas + 1 final), got %d: %+v", len(gotStreams), gotStreams)
	}
	if gotStreams[0].Finish || gotStreams[0].Content != "已检索华东门店，" {
		t.Fatalf("unexpected first delta frame: %+v", gotStreams[0])
	}
	if gotStreams[1].Finish || gotStreams[1].Content != "已检索华东门店，发现 2 个临期 SKU，" {
		t.Fatalf("unexpected second cumulative frame: %+v", gotStreams[1])
	}
	if !gotStreams[3].Finish || gotStreams[3].Content != "已检索华东门店，发现 2 个临期 SKU，草稿已就绪。" {
		t.Fatalf("unexpected final stream frame: %+v", gotStreams[3])
	}
	if llmCalls.Load() != 1 {
		t.Fatalf("expected DedupCache to block duplicate msgid so LLM runs once, got %d", llmCalls.Load())
	}

	// Verify HostLevel L2_IM was propagated to Enterprise Hub MCP
	mcpStub.mu.Lock()
	if len(mcpStub.hostLevels) == 0 || mcpStub.hostLevels[0] != mcpclient.HostLevelL2IM {
		t.Fatalf("expected HostLevelL2IM, got %+v", mcpStub.hostLevels)
	}
	mcpStub.mu.Unlock()

	// Verify proactive briefing over live WS
	if err := drv.SendProactiveBriefing(ctx, "emp_zhang", "晨间巡检", "2 个临期商品待处理", "https://agent.example.com/workspaces/ws-1"); err != nil {
		t.Fatalf("SendProactiveBriefing: %v", err)
	}
	waitForCondition(t, 2*time.Second, "WeCom proactive briefing received", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return proactiveCount == 1
	})

	// Drop connection from server side and verify automatic reconnect + re-subscribe.
	_ = firstConn.Close(websocket.StatusGoingAway, "simulate server drop")
	waitForCondition(t, 4*time.Second, "WeCom reconnect after server drop", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return subscribeCount >= 2 && drv.Status().State == StateConnected
	})
}

func TestDingTalkStream_TicketPingCallbackAndDisconnectReconnect(t *testing.T) {
	mcpStub := &stubMCPClient{}
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		lastUser := req.Messages[len(req.Messages)-1].Content
		chunks := []string{"钉钉回复：", lastUser}
		var sb strings.Builder
		for _, c := range chunks {
			sb.WriteString(c)
			if onDelta != nil {
				onDelta(brain.StreamDelta{Content: c})
			}
		}
		return &brain.ChatResponse{Content: sb.String(), FinishReason: "stop"}, nil
	})
	asst := newTestAssistant(t, llm, mcpStub)

	var (
		mu              sync.Mutex
		openConnCalls   int
		wsConnectTickets []string
		pingEchoOpaque  string
		callbackAcks    []string
		webhookReplies  []map[string]any
		cardUpdates     []map[string]any
	)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.0/gateway/connections/open", func(w http.ResponseWriter, r *http.Request) {
		var req dingtalkOpenConnReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.ClientID != "dt-app-1" || req.ClientSecret != "dt-sec-1" {
			http.Error(w, "invalid creds", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		openConnCalls++
		ticket := "ticket-" + string(rune('0'+openConnCalls))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(dingtalkOpenConnResp{
			Endpoint: httpToWSURL(srv.URL) + "/ws",
			Ticket:   ticket,
		})
	})

	mux.HandleFunc("/session-webhook", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		webhookReplies = append(webhookReplies, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	})

	mux.HandleFunc("/card-update", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		cardUpdates = append(cardUpdates, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ticket := r.URL.Query().Get("ticket")
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")

		mu.Lock()
		wsConnectTickets = append(wsConnectTickets, ticket)
		connNum := len(wsConnectTickets)
		mu.Unlock()

		if connNum == 1 {
			// 1. Send SYSTEM/ping and assert opaque echo
			_ = wsjson.Write(r.Context(), ws, dingtalkStreamFrame{
				SpecVersion: "1.0",
				Type:        "SYSTEM",
				Headers: dingtalkStreamHeaders{
					MessageID: "sys-ping-1",
					Topic:     "ping",
				},
				Data: `{"opaque":"opaque-xyz-99"}`,
			})
			var pingAck dingtalkStreamAck
			if err := wsjson.Read(r.Context(), ws, &pingAck); err == nil {
				var parsed map[string]string
				_ = json.Unmarshal([]byte(pingAck.Data), &parsed)
				mu.Lock()
				pingEchoOpaque = parsed["opaque"]
				mu.Unlock()
			}

			// 2. Send DM CALLBACK
			dmData, _ := json.Marshal(map[string]any{
				"msgId":            "dt-dm-1",
				"conversationId":   "cid-dm-1",
				"conversationType": "1",
				"senderStaffId":    "staff_li",
				"sessionWebhook":   srv.URL + "/session-webhook",
				"text":             map[string]any{"content": "查看补货单"},
			})
			_ = wsjson.Write(r.Context(), ws, dingtalkStreamFrame{
				SpecVersion: "1.0",
				Type:        "CALLBACK",
				Headers: dingtalkStreamHeaders{
					MessageID: "cb-msg-1",
					Topic:     "/v1.0/im/bot/messages/get",
				},
				Data: string(dmData),
			})
			var cbAck1 dingtalkStreamAck
			if err := wsjson.Read(r.Context(), ws, &cbAck1); err == nil && cbAck1.Code == 200 {
				mu.Lock()
				callbackAcks = append(callbackAcks, cbAck1.Headers.MessageID)
				mu.Unlock()
			}

			// 3. Send Group @ CALLBACK
			grpData, _ := json.Marshal(map[string]any{
				"msgId":            "dt-grp-2",
				"conversationId":   "cid-grp-2",
				"conversationType": "2",
				"senderStaffId":    "staff_wang",
				"isInAtList":       true,
				"sessionWebhook":   srv.URL + "/session-webhook",
				"text":             map[string]any{"content": "@FDE助手 汇总华东调价"},
			})
			_ = wsjson.Write(r.Context(), ws, dingtalkStreamFrame{
				SpecVersion: "1.0",
				Type:        "CALLBACK",
				Headers: dingtalkStreamHeaders{
					MessageID: "cb-msg-2",
					Topic:     "/v1.0/im/bot/messages/get",
				},
				Data: string(grpData),
			})
			var cbAck2 dingtalkStreamAck
			if err := wsjson.Read(r.Context(), ws, &cbAck2); err == nil && cbAck2.Code == 200 {
				mu.Lock()
				callbackAcks = append(callbackAcks, cbAck2.Headers.MessageID)
				mu.Unlock()
			}

			// Wait until both replies have landed before triggering SYSTEM/disconnect
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				n := len(webhookReplies)
				mu.Unlock()
				if n >= 2 {
					break
				}
				time.Sleep(15 * time.Millisecond)
			}

			// 4. Send SYSTEM/disconnect to verify clean reconnect with fresh ticket
			_ = wsjson.Write(r.Context(), ws, dingtalkStreamFrame{
				SpecVersion: "1.0",
				Type:        "SYSTEM",
				Headers: dingtalkStreamHeaders{
					MessageID: "sys-disc-1",
					Topic:     "disconnect",
				},
				Data: `{}`,
			})
			var discAck dingtalkStreamAck
			_ = wsjson.Read(r.Context(), ws, &discAck)
			return
		}

		// Keep second connection open until test ends
		<-r.Context().Done()
	})

	srv = httptest.NewServer(mux)
	defer srv.Close()

	drv, err := NewDingTalkStreamDriver(DingTalkStreamConfig{
		ChannelID:          "dingtalk-main",
		ClientID:           "dt-app-1",
		ClientSecret:       "dt-sec-1",
		OpenConnectionURL:  srv.URL + "/v1.0/gateway/connections/open",
		CardUpdateURL:      srv.URL + "/card-update",
		Assistant:          asst,
		ReconnectBaseDelay: 25 * time.Millisecond,
		ReconnectMaxDelay:  100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDingTalkStreamDriver: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := drv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer drv.Stop()

	waitForCondition(t, 5*time.Second, "DingTalk ping, callbacks, replies, and SYSTEM/disconnect reconnect", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return pingEchoOpaque == "opaque-xyz-99" &&
			len(callbackAcks) == 2 &&
			len(webhookReplies) == 2 &&
			len(wsConnectTickets) >= 2 &&
			drv.Status().State == StateConnected
	})

	mu.Lock()
	defer mu.Unlock()
	if wsConnectTickets[0] == wsConnectTickets[1] {
		t.Fatalf("expected fresh ticket on reconnect, got %v", wsConnectTickets)
	}
	if len(cardUpdates) < 2 {
		t.Fatalf("expected streaming card updates, got %d", len(cardUpdates))
	}
	// Ensure @mention was stripped on group reply
	foundGroup := false
	for _, rep := range webhookReplies {
		if rep["chatType"] == "group" {
			md := rep["markdown"].(map[string]any)["text"].(string)
			if !strings.Contains(md, "汇总华东调价") || strings.Contains(md, "@FDE助手") {
				t.Fatalf("expected @mention stripped in group reply, got %q", md)
			}
			foundGroup = true
		}
	}
	if !foundGroup {
		t.Fatalf("missing group reply in %+v", webhookReplies)
	}
}

func TestFeishuWS_EndpointAckDedupAndInteractiveCardReply(t *testing.T) {
	mcpStub := &stubMCPClient{}
	var llmCalls atomic.Int32
	llm := brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		llmCalls.Add(1)
		chunks := []string{"飞书流式卡片：", "已完成库存核验。"}
		var sb strings.Builder
		for _, c := range chunks {
			sb.WriteString(c)
			if onDelta != nil {
				onDelta(brain.StreamDelta{Content: c})
			}
		}
		return &brain.ChatResponse{Content: sb.String(), FinishReason: "stop"}, nil
	})
	asst := newTestAssistant(t, llm, mcpStub)

	var (
		mu             sync.Mutex
		endpointCalled int
		acks           []feishuAckFrame
		replyPosts     []map[string]any
		replyPatches   []map[string]any
		proactivePosts []map[string]any
	)

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/callback/ws/endpoint", func(w http.ResponseWriter, r *http.Request) {
		var req feishuEndpointReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.AppID != "cli_fs_01" || req.AppSecret != "sec_fs_01" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		endpointCalled++
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(feishuEndpointResp{
			Code: 0,
			Msg:  "ok",
			Data: &feishuEndpointData{
				URL: httpToWSURL(srv.URL) + "/ws",
				ClientConfig: feishuClientConfig{
					PingInterval:      1,
					ReconnectInterval: 1,
				},
			},
		})
	})

	mux.HandleFunc("/open-apis/im/v1/messages/om_in_1/reply", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		replyPosts = append(replyPosts, payload)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"message_id": "om_card_reply_1"},
		})
	})

	mux.HandleFunc("/open-apis/im/v1/messages/om_card_reply_1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		replyPatches = append(replyPatches, payload)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0})
	})

	mux.HandleFunc("/open-apis/im/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		proactivePosts = append(proactivePosts, payload)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0})
	})

	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")

		// Push Event v2 im.message.receive_v1 twice with same event_id to verify ACK + dedup
		evBody, _ := json.Marshal(map[string]any{
			"sender": map[string]any{
				"sender_id": map[string]any{"open_id": "ou_chen"},
			},
			"message": map[string]any{
				"message_id":   "om_in_1",
				"chat_id":      "oc_grp_1",
				"chat_type":    "group",
				"message_type": "text",
				"content":      `{"text":"@_user_1 检查仓库临期批次"}`,
			},
		})
		evFrame := feishuWSFrame{
			Type:    "event",
			FrameID: "frm-1",
			Schema:  "2.0",
			Header: &feishuEventHdr{
				EventID:   "evt-fs-100",
				EventType: "im.message.receive_v1",
			},
			Event: evBody,
		}
		_ = wsjson.Write(r.Context(), ws, evFrame)
		// Send duplicate retry with same event_id
		evFrameDup := evFrame
		evFrameDup.FrameID = "frm-2"
		_ = wsjson.Write(r.Context(), ws, evFrameDup)

		for {
			var ack feishuAckFrame
			if err := wsjson.Read(r.Context(), ws, &ack); err != nil {
				return
			}
			if ack.Type == "ack" {
				mu.Lock()
				acks = append(acks, ack)
				mu.Unlock()
			} else if ack.Type == "ping" {
				_ = wsjson.Write(r.Context(), ws, feishuWSFrame{Type: "pong", FrameID: ack.FrameID})
			}
		}
	})

	srv = httptest.NewServer(mux)
	defer srv.Close()

	drv, err := NewFeishuWSDriver(FeishuWSConfig{
		ChannelID:          "feishu-main",
		AppID:              "cli_fs_01",
		AppSecret:          "sec_fs_01",
		APIBaseURL:         srv.URL,
		Assistant:          asst,
		PingInterval:       80 * time.Millisecond,
		ReconnectBaseDelay: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewFeishuWSDriver: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := drv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer drv.Stop()

	waitForCondition(t, 4*time.Second, "Feishu ACKs and streaming interactive card reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return endpointCalled >= 1 && len(acks) >= 2 && len(replyPosts) == 1 && len(replyPatches) >= 2
	})

	if llmCalls.Load() != 1 {
		t.Fatalf("expected event_id dedup to run LLM exactly once, got %d", llmCalls.Load())
	}

	// Verify final card patch has finish=true and full content
	mu.Lock()
	lastPatch := replyPatches[len(replyPatches)-1]
	mu.Unlock()
	if fin, _ := lastPatch["finish"].(bool); !fin {
		t.Fatalf("expected final Feishu card patch finish=true, got %+v", lastPatch)
	}
	cardContent, _ := lastPatch["content"].(string)
	if !strings.Contains(cardContent, "飞书流式卡片：已完成库存核验。") {
		t.Fatalf("expected final card content to contain full reply, got %s", cardContent)
	}

	// Verify proactive Interactive Card delivery
	if err := drv.SendProactiveBriefing(ctx, "ou_chen", "自动巡检简报", "发现 1 项异常", "https://agent.example.com/workspaces/ws-9"); err != nil {
		t.Fatalf("SendProactiveBriefing: %v", err)
	}
	mu.Lock()
	if len(proactivePosts) != 1 {
		t.Fatalf("expected 1 proactive Feishu card post, got %d", len(proactivePosts))
	}
	mu.Unlock()
}

func TestManager_RejectsOneWayWebhookBots(t *testing.T) {
	st := store.NewInMemoryStore()
	asst := newTestAssistant(t, brain.NewMockLLMProvider(), nil)
	mgr := NewManager(ManagerConfig{
		Store:     st,
		Assistant: asst,
	})

	forbiddenTypes := []store.IMChannelType{
		"webhook",
		"wecom_webhook",
		"dingtalk_webhook",
		"feishu_webhook",
		"slack_webhook",
		"",
	}

	for _, ct := range forbiddenTypes {
		if _, _, err := mgr.UpsertChannel(context.Background(), &store.IMChannelConfig{
			ID:          "bad-chan",
			TenantID:    "t1",
			ChannelType: ct,
			Name:        "One-Way Notification Bot",
			Enabled:     true,
		}); !errors.Is(err, store.ErrInvalidIMChannelType) {
			t.Fatalf("UpsertChannel(%q) expected ErrInvalidIMChannelType, got %v", ct, err)
		}

		if _, err := mgr.SendTestMessage(context.Background(), TestMessageRequest{
			ChannelType: ct,
			UserID:      "u1",
			Text:        "hello",
		}); !errors.Is(err, store.ErrInvalidIMChannelType) {
			t.Fatalf("SendTestMessage(%q) expected ErrInvalidIMChannelType, got %v", ct, err)
		}
	}

	// Also verify NotifyAutomationResult rejects a webhook notify channel
	err := mgr.NotifyAutomationResult(context.Background(), automation.AutomationNotification{
		Automation: &store.Automation{
			ID:            "auto-1",
			UserID:        "u1",
			Name:          "Nightly Check",
			NotifyChannel: store.IMChannelType("webhook"),
		},
	})
	if !errors.Is(err, store.ErrInvalidIMChannelType) {
		t.Fatalf("NotifyAutomationResult(webhook) expected ErrInvalidIMChannelType, got %v", err)
	}
}
