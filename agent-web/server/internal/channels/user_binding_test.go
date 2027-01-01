package channels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestMemoryIMUserBindingStoreCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	bs := NewMemoryIMUserBindingStore()

	// Reject forbidden one-way webhook channel type
	if _, err := bs.UpsertBinding(ctx, IMUserBinding{
		ChannelType:    store.IMChannelType("webhook"),
		ExternalUserID: "ext_1",
		FDEUserID:      "emp_1",
	}); !errors.Is(err, ErrUnsupportedChannelType) {
		t.Fatalf("expected ErrUnsupportedChannelType for webhook, got %v", err)
	}

	// Reject missing external_user_id or fde_user_id
	if _, err := bs.UpsertBinding(ctx, IMUserBinding{
		ChannelType: store.IMChannelWeComWS,
		FDEUserID:   "emp_1",
	}); !errors.Is(err, ErrInvalidChannelConfig) {
		t.Fatalf("expected ErrInvalidChannelConfig for empty external_user_id, got %v", err)
	}

	// Upsert + Get
	created, err := bs.UpsertBinding(ctx, IMUserBinding{
		ChannelType:    store.IMChannelWeComWS,
		ExternalUserID: "wx_emp_01",
		TenantID:       "ten_east",
		FDEUserID:      "emp_zhao",
		DisplayName:    "赵运营",
	})
	if err != nil {
		t.Fatalf("UpsertBinding: %v", err)
	}
	got, ok, err := bs.GetBinding(ctx, store.IMChannelWeComWS, "wx_emp_01")
	if err != nil || !ok {
		t.Fatalf("GetBinding expected found, ok=%v err=%v", ok, err)
	}
	if got.FDEUserID != "emp_zhao" || got.TenantID != "ten_east" || got.DisplayName != "赵运营" {
		t.Fatalf("unexpected binding: %+v", got)
	}

	// Re-upsert preserves CreatedAt and updates fields
	updated, err := bs.UpsertBinding(ctx, IMUserBinding{
		ChannelType:    store.IMChannelWeComWS,
		ExternalUserID: "wx_emp_01",
		TenantID:       "ten_east",
		FDEUserID:      "emp_qian",
		DisplayName:    "钱运营",
	})
	if err != nil {
		t.Fatalf("re-UpsertBinding: %v", err)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("expected CreatedAt preserved, got %v vs %v", updated.CreatedAt, created.CreatedAt)
	}
	if updated.FDEUserID != "emp_qian" {
		t.Fatalf("expected updated FDEUserID emp_qian, got %q", updated.FDEUserID)
	}

	// Delete
	if err := bs.DeleteBinding(ctx, store.IMChannelWeComWS, "wx_emp_01"); err != nil {
		t.Fatalf("DeleteBinding: %v", err)
	}
	if _, found, err := bs.GetBinding(ctx, store.IMChannelWeComWS, "wx_emp_01"); err != nil || found {
		t.Fatalf("expected binding deleted, found=%v err=%v", found, err)
	}
}

func newTestBizBridgeForDrivers(t *testing.T, bs IMUserBindingStore, resolveCaller func(context.Context, string) (*bizsession.CallerIdentity, error)) *BizBridge {
	t.Helper()
	stub := &stubBizRuntimeClient{
		packs: []bizsession.AccessiblePackItem{{PackID: "mall-pack", Title: "Mall Pack"}},
		caps: &bizsession.CapabilitiesView{
			PackID: "mall-pack", Version: "1.0.0", Slot: "stable",
			Operations: []bizsession.OperationSummary{
				{ID: "product.get", Aspect: "basic", Title: "查询商品", ReadOnly: true},
				{ID: "product.create", Aspect: "basic", Title: "创建商品", IsWrite: true},
			},
		},
		openDraft: &bizsession.DraftView{
			DraftID: "drf_im_1", PackID: "mall-pack", Revision: 1,
			Draft: bizsession.SessionPlanDraft{
				ID: "drf_im_1", Status: "editing",
				Sections: []bizsession.DraftSection{{Aspect: "basic", OpID: "product.create", Title: "基础信息", Missing: []string{"name"}}},
			},
			A2UIForm: &bizsession.A2UIForm{
				DraftID: "drf_im_1", Revision: 1,
				Sections: []bizsession.A2UISection{{
					Aspect: "basic", OpID: "product.create", Title: "基础信息", Missing: []string{"name"},
					Fields: []bizsession.A2UIField{{Name: "name", Label: "商品名称", Type: "string", Required: true}},
				}},
			},
		},
	}
	orch := bizsession.NewOrchestratorWithRepo(stub, nil, bizsession.NewMemorySessionRepo(), time.Now)
	return NewBizBridge(BizBridgeConfig{
		Orchestrator:  orch,
		Client:        stub,
		BindingStore:  bs,
		H5BaseURL:     "https://fde.example.com/h5",
		ResolveCaller: resolveCaller,
	})
}

func TestBizBridge_UnboundEmployeeGetsH5BindPromptAndBoundResolvesIdentity(t *testing.T) {
	ctx := context.Background()
	bs := NewMemoryIMUserBindingStore()
	var resolvedIDs []string
	bridge := newTestBizBridgeForDrivers(t, bs, func(_ context.Context, userID string) (*bizsession.CallerIdentity, error) {
		resolvedIDs = append(resolvedIDs, userID)
		if userID == "emp_zhao" {
			return &bizsession.CallerIdentity{
				UserID: "emp_zhao", TenantID: "ten_prod", DisplayName: "赵运营", HubToken: "jwt_zhao",
			}, nil
		}
		return nil, bizsession.ErrUnauthorized
	})

	// 1. Unbound external user receives clean H5 bind guidance (no error!)
	reply1, err := bridge.HandleInbound(ctx, InboundBizRequest{
		ChannelType: store.IMChannelWeComWS,
		UserID:      "wx_ext_007",
		Text:        "帮我创建商品",
	})
	if err != nil {
		t.Fatalf("expected non-error H5 bind reply for unbound user, got err=%v", err)
	}
	if reply1.SessionID != "" {
		t.Fatalf("expected no session created for unbound user, got %q", reply1.SessionID)
	}
	if !strings.HasPrefix(reply1.H5URL, "https://fde.example.com/h5/bind?bind_code=") || !strings.Contains(reply1.Text, reply1.H5URL) {
		t.Fatalf("expected signed bind_code URL in H5URL (%q) and Text (%q)", reply1.H5URL, reply1.Text)
	}
	if strings.Contains(reply1.H5URL, "bind_im_user=") {
		t.Fatalf("plaintext bind_im_user MUST NOT appear in bind URL: %q", reply1.H5URL)
	}

	// 2. Bind (wecom_ws, wx_ext_007) -> emp_zhao
	if _, err := bs.UpsertBinding(ctx, IMUserBinding{
		ChannelType:    store.IMChannelWeComWS,
		ExternalUserID: "wx_ext_007",
		TenantID:       "ten_prod",
		FDEUserID:      "emp_zhao",
		DisplayName:    "赵运营",
	}); err != nil {
		t.Fatalf("UpsertBinding: %v", err)
	}

	// 3. Subsequent inbound message resolves emp_zhao and creates a v2 session with /h5/?session_id=...
	reply2, err := bridge.HandleInbound(ctx, InboundBizRequest{
		ChannelType: store.IMChannelWeComWS,
		UserID:      "wx_ext_007",
		Text:        "帮我创建商品",
	})
	if err != nil {
		t.Fatalf("bound HandleInbound failed: %v", err)
	}
	if reply2.SessionID == "" {
		t.Fatalf("expected v2 SessionID for bound user")
	}
	wantPrefix := "https://fde.example.com/h5/?session_id=" + reply2.SessionID
	if !strings.HasPrefix(reply2.H5URL, wantPrefix) || !strings.Contains(reply2.Text, wantPrefix) {
		t.Fatalf("expected H5 session URL %q in reply, got H5URL=%q Text=%q", wantPrefix, reply2.H5URL, reply2.Text)
	}
	if len(resolvedIDs) < 2 || resolvedIDs[len(resolvedIDs)-1] != "emp_zhao" {
		t.Fatalf("expected ResolveCaller to receive bound FDEUserID emp_zhao, got %v", resolvedIDs)
	}
}

func TestWeComWSDriver_RoutesInboundThroughBizBridge(t *testing.T) {
	bridge := newTestBizBridgeForDrivers(t, NewMemoryIMUserBindingStore(), func(_ context.Context, uid string) (*bizsession.CallerIdentity, error) {
		return &bizsession.CallerIdentity{UserID: uid, TenantID: "t1", HubToken: "jwt"}, nil
	})

	var (
		mu        sync.Mutex
		gotReply  *wecomRespondBody
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")
		var sub wecomFrame
		if err := wsjson.Read(r.Context(), ws, &sub); err != nil {
			return
		}
		_ = wsjson.Write(r.Context(), ws, wecomFrame{Cmd: "aibot_subscribe", Headers: sub.Headers})

		bodyJSON, _ := json.Marshal(map[string]any{
			"msgid": "wc-biz-1", "chattype": "single", "chatid": "c1",
			"from": map[string]any{"userid": "emp_wecom"}, "msgtype": "text",
			"text": map[string]any{"content": "帮我创建商品"},
		})
		_ = wsjson.Write(r.Context(), ws, wecomFrame{Cmd: "aibot_msg_callback", Headers: wecomHeaders{ReqID: "req-biz-1"}, Body: bodyJSON})

		for {
			var frame wecomFrame
			if err := wsjson.Read(r.Context(), ws, &frame); err != nil {
				return
			}
			if frame.Cmd == "aibot_respond_msg" {
				var resp wecomRespondBody
				if json.Unmarshal(frame.Body, &resp) == nil {
					mu.Lock()
					gotReply = &resp
					mu.Unlock()
				}
			}
		}
	}))
	defer srv.Close()

	drv, err := NewWeComWSDriver(WeComWSConfig{
		BotID:        "bot-biz",
		Secret:       "sec-biz",
		WSEndpoint:   httpToWSURL(srv.URL),
		BizBridge:    bridge,
		PingInterval: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewWeComWSDriver: %v", err)
	}
	if err := drv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = drv.Stop() }()

	waitForCondition(t, 4*time.Second, "WeCom BizBridge reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return gotReply != nil && gotReply.Stream != nil && gotReply.Stream.Finish
	})

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(gotReply.Stream.Content, "https://fde.example.com/h5/?session_id=") {
		t.Fatalf("expected /h5/?session_id= in WeCom stream reply, got %q", gotReply.Stream.Content)
	}
	if !strings.HasPrefix(gotReply.Stream.WorkspaceURL, "https://fde.example.com/h5/?session_id=") {
		t.Fatalf("expected /h5/?session_id= in WeCom WorkspaceURL, got %q", gotReply.Stream.WorkspaceURL)
	}
}

func TestDingTalkStreamDriver_RoutesInboundThroughBizBridge(t *testing.T) {
	bridge := newTestBizBridgeForDrivers(t, NewMemoryIMUserBindingStore(), func(_ context.Context, uid string) (*bizsession.CallerIdentity, error) {
		return &bizsession.CallerIdentity{UserID: uid, TenantID: "t1", HubToken: "jwt"}, nil
	})

	var (
		mu          sync.Mutex
		webhookBody map[string]any
	)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open":
			_ = json.NewEncoder(w).Encode(dingtalkOpenConnResp{Endpoint: httpToWSURL(srv.URL) + "/ws", Ticket: "tkt"})
		case "/webhook":
			var payload map[string]any
			if json.NewDecoder(r.Body).Decode(&payload) == nil {
				mu.Lock()
				webhookBody = payload
				mu.Unlock()
			}
			w.WriteHeader(http.StatusOK)
		case "/ws":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close(websocket.StatusNormalClosure, "done")
			cbData, _ := json.Marshal(map[string]any{
				"msgId": "dt-biz-1", "conversationId": "conv1", "conversationType": "1",
				"senderStaffId": "emp_dt", "sessionWebhook": srv.URL + "/webhook",
				"text": map[string]string{"content": "帮我创建商品"},
			})
			_ = wsjson.Write(r.Context(), ws, dingtalkStreamFrame{
				Type:    "CALLBACK",
				Headers: dingtalkStreamHeaders{MessageID: "dt-biz-1", Topic: "/v1.0/im/bot/messages/get"},
				Data:    string(cbData),
			})
			for {
				var ack dingtalkStreamAck
				if err := wsjson.Read(r.Context(), ws, &ack); err != nil {
					return
				}
			}
		}
	}))
	defer srv.Close()

	drv, err := NewDingTalkStreamDriver(DingTalkStreamConfig{
		ClientID:          "dt-cid",
		ClientSecret:      "dt-csec",
		OpenConnectionURL: srv.URL + "/open",
		BizBridge:         bridge,
	})
	if err != nil {
		t.Fatalf("NewDingTalkStreamDriver: %v", err)
	}
	if err := drv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = drv.Stop() }()

	waitForCondition(t, 4*time.Second, "DingTalk BizBridge reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return webhookBody != nil
	})

	mu.Lock()
	defer mu.Unlock()
	md, _ := webhookBody["markdown"].(map[string]any)
	text, _ := md["text"].(string)
	if !strings.Contains(text, "https://fde.example.com/h5/?session_id=") {
		t.Fatalf("expected /h5/?session_id= in DingTalk reply, got %q", text)
	}
}

func TestFeishuWSDriver_RoutesInboundThroughBizBridge(t *testing.T) {
	bridge := newTestBizBridgeForDrivers(t, NewMemoryIMUserBindingStore(), func(_ context.Context, uid string) (*bizsession.CallerIdentity, error) {
		return &bizsession.CallerIdentity{UserID: uid, TenantID: "t1", HubToken: "jwt"}, nil
	})

	var (
		mu          sync.Mutex
		replyCard   string
	)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/callback/ws/endpoint":
			_ = json.NewEncoder(w).Encode(feishuEndpointResp{
				Code: 0, Data: &feishuEndpointData{URL: httpToWSURL(srv.URL) + "/ws"},
			})
		case strings.HasPrefix(r.URL.Path, "/open-apis/im/v1/messages/"):
			var body struct {
				Content string `json:"content"`
			}
			if json.NewDecoder(r.Body).Decode(&body) == nil {
				mu.Lock()
				replyCard = body.Content
				mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"message_id": "om_reply_1"}})
		case r.URL.Path == "/ws":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close(websocket.StatusNormalClosure, "done")
			evBody, _ := json.Marshal(map[string]any{
				"sender": map[string]any{"sender_id": map[string]string{"open_id": "ou_feishu_1"}},
				"message": map[string]any{
					"message_id": "om_in_1", "chat_id": "oc_1", "chat_type": "p2p",
					"message_type": "text", "content": `{"text":"帮我创建商品"}`,
				},
			})
			_ = wsjson.Write(r.Context(), ws, feishuWSFrame{
				Type: "event", FrameID: "f-biz-1",
				Header: &feishuEventHdr{EventID: "ev-biz-1", EventType: "im.message.receive_v1"},
				Event:  evBody,
			})
			for {
				var ack feishuAckFrame
				if err := wsjson.Read(r.Context(), ws, &ack); err != nil {
					return
				}
			}
		}
	}))
	defer srv.Close()

	drv, err := NewFeishuWSDriver(FeishuWSConfig{
		AppID:        "cli_biz",
		AppSecret:    "sec_biz",
		APIBaseURL:   srv.URL,
		BizBridge:    bridge,
		PingInterval: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewFeishuWSDriver: %v", err)
	}
	if err := drv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = drv.Stop() }()

	waitForCondition(t, 4*time.Second, "Feishu BizBridge card reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return replyCard != ""
	})

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(replyCard, "https://fde.example.com/h5/?session_id=") {
		t.Fatalf("expected /h5/?session_id= in Feishu interactive card reply, got %q", replyCard)
	}
}
