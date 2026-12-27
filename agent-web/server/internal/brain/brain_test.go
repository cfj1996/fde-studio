package brain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type fakeMCPClient struct {
	mu              sync.Mutex
	baseTools       []mcpclient.ToolDefinition
	domainTools     map[string][]mcpclient.ToolDefinition
	discoveredCalls []string
	toolCalls       []mcpclient.CallToolRequest
	callHandler     func(req mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error)
}

func (f *fakeMCPClient) Initialize(_ context.Context, req mcpclient.InitializeRequest) (*mcpclient.InitializeResult, error) {
	if _, err := mcpclient.ValidateScopes(req.Scopes); err != nil {
		return nil, err
	}
	return &mcpclient.InitializeResult{
		SessionID:           "mcp_test_session",
		ProtocolVersion:     mcpclient.DefaultProtocolVersion,
		NegotiatedHostLevel: string(req.HostLevel),
	}, nil
}

func (f *fakeMCPClient) ListTools(_ context.Context, _ mcpclient.ListToolsRequest) ([]mcpclient.ToolDefinition, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mcpclient.ToolDefinition(nil), f.baseTools...), nil
}

func (f *fakeMCPClient) DiscoverDomain(_ context.Context, req mcpclient.DiscoverDomainRequest) (*mcpclient.DiscoverDomainResult, error) {
	f.mu.Lock()
	f.discoveredCalls = append(f.discoveredCalls, req.Domain)
	tools := append([]mcpclient.ToolDefinition(nil), f.domainTools[req.Domain]...)
	f.mu.Unlock()
	return &mcpclient.DiscoverDomainResult{
		Domain: req.Domain,
		Tools:  tools,
		Count:  len(tools),
	}, nil
}

func (f *fakeMCPClient) CallTool(_ context.Context, req mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error) {
	if _, err := mcpclient.ValidateScopes(req.Scopes); err != nil {
		return nil, err
	}
	if mcpclient.ContainsInlineBase64Blob(req.Arguments) {
		return nil, mcpclient.ErrRawMediaBlobForbidden
	}
	f.mu.Lock()
	f.toolCalls = append(f.toolCalls, req)
	handler := f.callHandler
	domainTools := f.domainTools
	f.mu.Unlock()

	if req.Name == mcpclient.ToolDiscoverDomain {
		domain, _ := req.Arguments["domain"].(string)
		b, _ := json.Marshal(mcpclient.DiscoverDomainResult{
			Domain: domain,
			Tools:  domainTools[domain],
			Count:  len(domainTools[domain]),
		})
		return &mcpclient.ToolCallResult{Content: []mcpclient.ContentItem{{Type: "text", Text: string(b)}}}, nil
	}
	if handler != nil {
		return handler(req)
	}
	return &mcpclient.ToolCallResult{Content: []mcpclient.ContentItem{{Type: "text", Text: `{"ok":true}`}}}, nil
}

func (f *fakeMCPClient) CloseSession(_ context.Context, _, _ string) error { return nil }

func TestOpenAICompatProviderStreamsTextAndToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-api-key" {
			t.Errorf("missing bearer auth: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"index":0,"delta":{"role":"assistant","content":"Checking "}}]}`,
			`{"choices":[{"index":0,"delta":{"content":"inventory..."}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"store.list_low_stock","arguments":"{\"store_id\":"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"SH-001\"}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	prov, err := NewOpenAICompatProvider(OpenAICompatConfig{
		BaseURL:      srv.URL,
		APIKey:       "test-api-key",
		DefaultModel: "gpt-4o-mini",
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatProvider: %v", err)
	}

	var deltas []string
	resp, err := prov.StreamChat(context.Background(), ChatRequest{
		Messages: []ChatMessage{{Role: "user", Content: "check stock"}},
	}, func(d StreamDelta) {
		if d.Content != "" {
			deltas = append(deltas, d.Content)
		}
	})
	if err != nil {
		t.Fatalf("StreamChat: %v", err)
	}
	if resp.Content != "Checking inventory..." {
		t.Fatalf("unexpected content: %q", resp.Content)
	}
	if strings.Join(deltas, "") != "Checking inventory..." {
		t.Fatalf("unexpected deltas: %v", deltas)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "call_1" || resp.ToolCalls[0].Name != "store.list_low_stock" || resp.ToolCalls[0].Arguments["store_id"] != "SH-001" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
}

type fakeASR struct{ out string }

func (f fakeASR) Transcribe(_ context.Context, _ []byte, _ string) (string, error) { return f.out, nil }

type fakeOCR struct {
	text   string
	fields map[string]any
}

func (f fakeOCR) Extract(_ context.Context, _ []byte, _ string) (string, map[string]any, error) {
	return f.text, f.fields, nil
}

type fakeBarcode struct{ code string }

func (f fakeBarcode) Decode(_ context.Context, _ []byte, _ string) (string, error) { return f.code, nil }

func TestMultimodalPreprocessorAndHubR2Upload(t *testing.T) {
	var seenTraceID, seenPack, seenPolicy, seenWS string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/assets/upload" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		seenTraceID = r.Header.Get(mcpclient.HeaderHubTraceID)
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("MultipartReader: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			b, _ := io.ReadAll(part)
			switch part.FormName() {
			case "pack_id":
				seenPack = string(b)
			case "policy_id":
				seenPolicy = string(b)
			case "workspace_id":
				seenWS = string(b)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(store.AssetRef{
			AssetID:     "ast_r2_999",
			Mode:        "r2_hub_staging",
			ObjectKey:   "staging/store-replenish/ws_100/ast_r2_999",
			MIME:        "image/jpeg",
			WorkspaceID: seenWS,
		})
	}))
	defer srv.Close()

	uploader, err := NewHubAssetUploader(HubAssetUploaderConfig{
		HubBaseURL:     srv.URL,
		TokenExchanger: &mcpclient.StaticTokenExchanger{Token: "safe-tok", Scopes: []string{mcpclient.ScopeRead, mcpclient.ScopeStage}},
	})
	if err != nil {
		t.Fatalf("NewHubAssetUploader: %v", err)
	}

	pre := &DefaultMultimodalPreprocessor{
		ASR:      fakeASR{out: "Restock 20 cases of oat milk"},
		OCR:      fakeOCR{text: "Shelf label SKU-8848", fields: map[string]any{"sku": "SKU-8848"}},
		Barcode:  fakeBarcode{code: "6901234567890"},
		Uploader: uploader,
	}

	ctx := mcpclient.WithTraceContext(context.Background(), "abcdef0123456789abcdef0123456789", "")

	// Photo OCR + Barcode + Hub R2 Upload
	photoRes, err := pre.Preprocess(ctx, MediaInput{
		Kind:        MediaKindPhoto,
		FileName:    "shelf.jpg",
		MIME:        "image/jpeg",
		Data:        []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x01, 0x02},
		PackID:      "store-replenish",
		PolicyID:    "r2_shelf_photo",
		WorkspaceID: "ws_100",
		UserID:      "alice",
	})
	if err != nil {
		t.Fatalf("Preprocess photo: %v", err)
	}
	if photoRes.AssetRef == nil || photoRes.AssetRef.AssetID != "ast_r2_999" {
		t.Fatalf("expected AssetRef ast_r2_999, got %+v", photoRes.AssetRef)
	}
	if photoRes.StructuredFields["barcode"] != "6901234567890" || photoRes.StructuredFields["sku"] != "SKU-8848" {
		t.Fatalf("unexpected structured fields: %+v", photoRes.StructuredFields)
	}
	if seenTraceID != "abcdef0123456789abcdef0123456789" || seenPack != "store-replenish" || seenPolicy != "r2_shelf_photo" || seenWS != "ws_100" {
		t.Fatalf("unexpected hub upload metadata: trace=%q pack=%q policy=%q ws=%q", seenTraceID, seenPack, seenPolicy, seenWS)
	}

	// Base64 leakage from a buggy OCR engine must be rejected
	badPre := &DefaultMultimodalPreprocessor{
		OCR: fakeOCR{text: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAA"},
	}
	if _, err := badPre.Preprocess(ctx, MediaInput{Kind: MediaKindPhoto, MIME: "image/png", Data: []byte("img")}); !errors.Is(err, mcpclient.ErrRawMediaBlobForbidden) {
		t.Fatalf("expected ErrRawMediaBlobForbidden, got %v", err)
	}
}

func TestAssistantGlobalSlidingWindowMemoryAndWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()
	st := store.NewInMemoryStore()

	// Seed long-term UserMemory
	_, _ = st.SaveUserMemory(ctx, &store.UserMemory{
		UserID:   "alice",
		Category: "store",
		Content:  "Alice manages flagship store SH-001",
	})

	// Pre-populate 6 old messages in alice's global thread to verify sliding window (max=3)
	globalThread, _ := st.GetOrCreateGlobalThread(ctx, "alice")
	for i := 1; i <= 6; i++ {
		_, _ = st.AppendMessage(ctx, &store.Message{
			ThreadID: globalThread.ID,
			Role:     store.RoleUser,
			Content:  fmt.Sprintf("old_global_chatter_%d", i),
		})
	}

	// Pre-populate secret chat in workspace B so we verify workspace A NEVER sees workspace B's raw history
	wsB, _ := st.GetOrCreateWorkspaceThread(ctx, "alice", "ws_B", "mall-listing", "Mall Draft B")
	_, _ = st.AppendMessage(ctx, &store.Message{
		ThreadID: wsB.ID,
		Role:     store.RoleUser,
		Content:  "SECRET_WORKSPACE_B_RAW_CHAT_NEVER_COPY",
	})

	mcpMock := &fakeMCPClient{
		baseTools: []mcpclient.ToolDefinition{
			{Name: mcpclient.ToolDiscoverDomain, Description: "Discover domain"},
			{Name: mcpclient.ToolWorkspaceApplyAction, Description: "Apply action"},
		},
		domainTools: map[string][]mcpclient.ToolDefinition{
			"store-replenish": {{Name: "store.list_low_stock", Description: "List low stock"}},
			"mall-listing":    {{Name: "mall.publish_sku", Description: "Publish SKU"}},
		},
	}

	llmMock := NewMockLLMProvider(
		// Turn 1 (Global): reply directly
		MockTurn{Chunks: []string{"Global ", "answer"}},
		// Turn 2 (Workspace A): reply directly
		MockTurn{Chunks: []string{"Workspace A ", "updated"}},
	)

	asst, err := NewAssistant(AssistantConfig{
		Store:                st,
		MCP:                  mcpMock,
		LLM:                  llmMock,
		MaxGlobalWindowTurns: 3, // Only last 3 messages (including the new user message)
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}

	// 1. Run on Global Thread
	hGlobal, err := asst.StartRun(ctx, AskRequest{
		UserID: "alice",
		Text:   "latest global question",
	})
	if err != nil {
		t.Fatalf("StartRun global: %v", err)
	}
	resGlobal, err := hGlobal.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait global: %v", err)
	}
	if resGlobal.ScopeKind != store.ScopeGlobal || resGlobal.AssistantMessage.Content != "Global answer" {
		t.Fatalf("unexpected global result: %+v", resGlobal)
	}

	// 2. Run on Isolated Workspace A with CrossWorkspaceRef pointing to Workspace B
	hWS, err := asst.StartRun(ctx, AskRequest{
		UserID:      "alice",
		WorkspaceID: "ws_A",
		Domain:      "store-replenish",
		Text:        "adjust quantity using Mall Draft B summary",
		CrossWorkspaceRefs: []store.WorkspaceSummaryRef{
			{WorkspaceID: "ws_B", Title: "Mall Draft B", Domain: "mall-listing", Status: "draft", Summary: "Promo bundle needs 50 units", Version: 2},
		},
	})
	if err != nil {
		t.Fatalf("StartRun workspace: %v", err)
	}
	resWS, err := hWS.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait workspace: %v", err)
	}
	if resWS.ScopeKind != store.ScopeWorkspace || resWS.WorkspaceID != "ws_A" {
		t.Fatalf("unexpected workspace result: %+v", resWS)
	}

	reqs := llmMock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 LLM requests, got %d", len(reqs))
	}

	// Verify Global Request: UserMemory injected + sliding window capped at 3 history messages
	globalReq := reqs[0]
	if !strings.Contains(globalReq.Messages[0].Content, "Alice manages flagship store SH-001") {
		t.Fatalf("expected UserMemory injected into global system prompt, got: %s", globalReq.Messages[0].Content)
	}
	// System + 3 windowed history messages = 4 total
	if len(globalReq.Messages) != 4 {
		t.Fatalf("expected 1 system + 3 sliding-window messages = 4, got %d", len(globalReq.Messages))
	}
	for _, m := range globalReq.Messages {
		if strings.Contains(m.Content, "old_global_chatter_1") {
			t.Fatalf("sliding window failed to evict old global message: %+v", globalReq.Messages)
		}
	}

	// Verify Workspace A Request: isolated from global & ws_B raw history, CrossWorkspaceRef summary present, ONLY store-replenish + hub.workspace.* tools loaded!
	wsReq := reqs[1]
	allWSJSON, _ := json.Marshal(wsReq.Messages)
	allWSStr := string(allWSJSON)
	if strings.Contains(allWSStr, "old_global_chatter") || strings.Contains(allWSStr, "SECRET_WORKSPACE_B_RAW_CHAT_NEVER_COPY") {
		t.Fatalf("workspace isolation violated! leaked external chat into ws_A: %s", allWSStr)
	}
	if !strings.Contains(allWSStr, "Promo bundle needs 50 units") {
		t.Fatalf("expected lightweight CrossWorkspaceRef summary in ws_A prompt: %s", allWSStr)
	}

	toolNames := make(map[string]bool)
	for _, tl := range wsReq.Tools {
		toolNames[tl.Name] = true
	}
	if !toolNames["store.list_low_stock"] || !toolNames[mcpclient.ToolWorkspaceApplyAction] {
		t.Fatalf("expected store-replenish + hub.workspace.* tools in ws_A, got %v", toolNames)
	}
	if toolNames["mall.publish_sku"] {
		t.Fatalf("unrelated mall-listing tool leaked into store-replenish workspace: %v", toolNames)
	}
}

func TestAssistantDetachedRunSurvivesDisconnectAndReconnectCatchesUp(t *testing.T) {
	st := store.NewInMemoryStore()
	mcpMock := &fakeMCPClient{
		baseTools: []mcpclient.ToolDefinition{{Name: mcpclient.ToolDiscoverDomain}},
	}

	// Gate chunk 2 & 3 so we can cancel caller's request ctx mid-stream!
	chunk1Sent := make(chan struct{})
	releaseRest := make(chan struct{})

	llmMock := NewMockLLMProviderFunc(func(ctx context.Context, req ChatRequest, onDelta func(StreamDelta)) (*ChatResponse, error) {
		onDelta(StreamDelta{Content: "Part 1. "})
		close(chunk1Sent)
		<-releaseRest
		if ctx.Err() != nil {
			return nil, fmt.Errorf("detached run context was unexpectedly canceled: %w", ctx.Err())
		}
		onDelta(StreamDelta{Content: "Part 2. "})
		onDelta(StreamDelta{Content: "Part 3."})
		onDelta(StreamDelta{FinishReason: "stop"})
		return &ChatResponse{Content: "Part 1. Part 2. Part 3.", FinishReason: "stop"}, nil
	})

	asst, err := NewAssistant(AssistantConfig{
		Store: st,
		MCP:   mcpMock,
		LLM:   llmMock,
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}

	// Track OnDelta callback (used by both Web SSE & IM streaming cards)
	var (
		cbMu     sync.Mutex
		cbDeltas []string
	)

	// Start run with a short-lived HTTP request context that will be canceled mid-stream
	reqCtx, cancelReq := context.WithCancel(context.Background())
	handle, err := asst.StartRun(reqCtx, AskRequest{
		UserID:    "alice",
		Text:      "generate morning briefing",
		Channel:   string(store.IMChannelWeComWS),
		HostLevel: mcpclient.HostLevelL2IM,
		OnDelta: func(evt store.StreamEvent) {
			if evt.Type == store.StreamEventDelta {
				cbMu.Lock()
				cbDeltas = append(cbDeltas, evt.Delta)
				cbMu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}

	// First client subscribes and reads until Part 1 arrives, then simulates browser refresh / disconnect
	subCtx1, cancelSub1 := context.WithCancel(context.Background())
	ch1, err := handle.Subscribe(subCtx1, 0)
	if err != nil {
		t.Fatalf("Subscribe 1: %v", err)
	}

	<-chunk1Sent
	var lastSeenID int64
	for evt := range ch1 {
		lastSeenID = evt.ID
		if evt.Type == store.StreamEventDelta && evt.Delta == "Part 1. " {
			break
		}
	}

	// Simulate BOTH the originating HTTP request AND the SSE subscriber disconnecting!
	cancelReq()
	cancelSub1()

	// Allow detached goroutine to finish generation while client is disconnected
	close(releaseRest)
	res, err := handle.Wait(context.Background())
	if err != nil {
		t.Fatalf("detached run failed after caller disconnect: %v", err)
	}
	if res.AssistantMessage == nil || res.AssistantMessage.Content != "Part 1. Part 2. Part 3." {
		t.Fatalf("unexpected final message after disconnect: %+v", res.AssistantMessage)
	}

	// Reconnect with Last-Event-ID = lastSeenID and verify seamless catch-up of Part 2, Part 3, and run.done
	ch2, err := asst.SubscribeRun(context.Background(), handle.RunID, lastSeenID)
	if err != nil {
		t.Fatalf("SubscribeRun reconnect: %v", err)
	}
	var caughtUpDeltas []string
	var sawDone bool
	prevID := lastSeenID
	for evt := range ch2 {
		if evt.ID <= prevID {
			t.Fatalf("non-monotonic or duplicate event ID %d <= %d", evt.ID, prevID)
		}
		prevID = evt.ID
		if evt.Type == store.StreamEventDelta {
			caughtUpDeltas = append(caughtUpDeltas, evt.Delta)
		}
		if evt.Type == store.StreamEventDone {
			sawDone = true
		}
	}
	if strings.Join(caughtUpDeltas, "") != "Part 2. Part 3." || !sawDone {
		t.Fatalf("reconnect catch-up mismatch: deltas=%v sawDone=%v", caughtUpDeltas, sawDone)
	}

	cbMu.Lock()
	gotCB := strings.Join(cbDeltas, "")
	cbMu.Unlock()
	if gotCB != "Part 1. Part 2. Part 3." {
		t.Fatalf("OnDelta callback missed chunks: %q", gotCB)
	}
}

func TestAssistantEnforcesScopeCapAndBase64Guard(t *testing.T) {
	st := store.NewInMemoryStore()
	asst, _ := NewAssistant(AssistantConfig{
		Store: st,
		MCP:   &fakeMCPClient{},
		LLM:   NewMockLLMProvider(),
	})

	if _, err := asst.StartRun(context.Background(), AskRequest{
		UserID: "alice",
		Text:   "approve everything",
		Scopes: []string{mcpclient.ScopeRead, mcpclient.ScopeApprove},
	}); !errors.Is(err, mcpclient.ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden, got %v", err)
	}

	if _, err := asst.StartRun(context.Background(), AskRequest{
		UserID: "alice",
		Text:   "here is image data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAA",
	}); !errors.Is(err, mcpclient.ErrRawMediaBlobForbidden) {
		t.Fatalf("expected ErrRawMediaBlobForbidden, got %v", err)
	}
}

func TestAssistantTwoStageDiscoveryAndToolLoop(t *testing.T) {
	st := store.NewInMemoryStore()
	mcpMock := &fakeMCPClient{
		baseTools: []mcpclient.ToolDefinition{
			{Name: mcpclient.ToolDiscoverDomain, Description: "Discover domain"},
		},
		domainTools: map[string][]mcpclient.ToolDefinition{
			"store-replenish": {
				{Name: "store.create_restock_draft", Description: "Create restock draft"},
			},
		},
		callHandler: func(req mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error) {
			if req.Name == "store.create_restock_draft" {
				return &mcpclient.ToolCallResult{
					Content: []mcpclient.ContentItem{{Type: "text", Text: `{"workspace_id":"ws_restock_77","items":3}`}},
					Meta:    map[string]any{"workspace_id": "ws_restock_77"},
				}, nil
			}
			return &mcpclient.ToolCallResult{Content: []mcpclient.ContentItem{{Type: "text", Text: `{}`}}}, nil
		},
	}

	llmMock := NewMockLLMProvider(
		// Round 1: LLM calls hub.discover_domain
		MockTurn{
			ToolCalls: []store.ToolCallRecord{{
				ID:        "tc_1",
				Name:      mcpclient.ToolDiscoverDomain,
				Arguments: map[string]any{"domain": "store-replenish"},
			}},
		},
		// Round 2: LLM calls newly discovered store.create_restock_draft
		MockTurn{
			ToolCalls: []store.ToolCallRecord{{
				ID:        "tc_2",
				Name:      "store.create_restock_draft",
				Arguments: map[string]any{"store_id": "SH-001"},
			}},
		},
		// Round 3: Final response
		MockTurn{
			Chunks: []string{"Draft ws_restock_77 is ready for review."},
		},
	)

	asst, err := NewAssistant(AssistantConfig{
		Store: st,
		MCP:   mcpMock,
		LLM:   llmMock,
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}

	h, err := asst.StartRun(context.Background(), AskRequest{
		UserID: "alice",
		Text:   "Create restock draft for SH-001",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	res, err := h.Wait(context.Background())
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.WorkspaceID != "ws_restock_77" {
		t.Fatalf("expected linked workspace ws_restock_77, got %q", res.WorkspaceID)
	}
	if len(res.ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(res.ToolCalls))
	}
	// Verify Round 2 ChatRequest received the dynamically discovered tool
	reqs := llmMock.Requests()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 LLM rounds, got %d", len(reqs))
	}
	foundDiscovered := false
	for _, tl := range reqs[1].Tools {
		if tl.Name == "store.create_restock_draft" {
			foundDiscovered = true
		}
	}
	if !foundDiscovered {
		t.Fatalf("Round 2 LLM request did not receive dynamically discovered tool: %+v", reqs[1].Tools)
	}
}
