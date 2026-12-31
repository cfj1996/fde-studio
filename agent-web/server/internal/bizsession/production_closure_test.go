package bizsession

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

type stubCompleter struct {
	calls atomic.Int32
	fn    func(ctx context.Context, sys, user string) (string, error)
}

func (s *stubCompleter) CompleteJSON(ctx context.Context, sys, user string) (string, error) {
	s.calls.Add(1)
	return s.fn(ctx, sys, user)
}

func TestHandler_ListPacks_ProxiesHubWithCallerToken(t *testing.T) {
	var seenAuth string
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/bizruntime/packs" {
			http.NotFound(w, r)
			return
		}
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"packs": []AccessiblePackItem{
				{
					PackID:         "kp-mall",
					Title:          "商城运营助手",
					Version:        "0.2.0",
					Slot:           "prod",
					OAuthConnected: true,
					Description:    "商品与等级价管理",
				},
			},
		})
	}))
	defer hubSrv.Close()

	hc, err := NewHubClient(HubClientConfig{BaseURL: hubSrv.URL, HTTPClient: hubSrv.Client()})
	if err != nil {
		t.Fatalf("NewHubClient: %v", err)
	}
	h := NewHandler(HandlerConfig{
		Client: hc,
		SessionLookup: func(sid string) (*CallerIdentity, bool) {
			if sid == "sid-alice" {
				return &CallerIdentity{
					UserID:   "usr_alice",
					TenantID: "ten_1",
					HubToken: "hub-emp-jwt-alice",
				}, true
			}
			return nil, false
		},
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	// 1. Unauthenticated returns 401.
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/v2/agent/packs", nil)
	recUnauth := httptest.NewRecorder()
	mux.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", recUnauth.Code)
	}

	// 2. Authenticated via HttpOnly cookie proxies caller's server-side HubToken.
	req := httptest.NewRequest(http.MethodGet, "/api/v2/agent/packs", nil)
	req.AddCookie(&http.Cookie{Name: DefaultSessionCookieName, Value: "sid-alice"})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if seenAuth != "Bearer hub-emp-jwt-alice" {
		t.Fatalf("expected Hub Bearer token forwarded, got %q", seenAuth)
	}
	var payload struct {
		Packs []AccessiblePackItem `json:"packs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode packs: %v", err)
	}
	if len(payload.Packs) != 1 || payload.Packs[0].PackID != "kp-mall" || !payload.Packs[0].OAuthConnected {
		t.Fatalf("unexpected packs payload: %+v", payload.Packs)
	}
}

func TestLLMIntentParser_ValidSafetyGuardAndFallback(t *testing.T) {
	ops := []OperationSummary{
		{ID: "mall.product.create_basic", Aspect: "basic", Role: "create", Title: "创建商品", IsWrite: true},
		{ID: "mall.product.set_level_price", Aspect: "level_price", Role: "write", Title: "设置等级价", IsWrite: true},
		{ID: "mall.product.get_detail", Aspect: "detail", Role: "get", Title: "查询商品详情", ReadOnly: true},
	}

	// 1. Hard safety guard: "确认" / "确定" / "同意" with pending confirm MUST refuse WITHOUT calling LLM.
	comp := &stubCompleter{fn: func(context.Context, string, string) (string, error) {
		return `{"kind":"open_draft","op_ids":["mall.product.create_basic"]}`, nil
	}}
	parser := NewLLMIntentParser(comp, nil)
	for _, phrase := range []string{"确认", "确定", "同意", "确认保存", "confirm"} {
		got := parser.Parse(context.Background(), phrase, ParseContext{
			PackID:            "kp-mall",
			Operations:        ops,
			HasPendingConfirm: true,
		})
		if got.Kind != IntentTextConfirmRefused {
			t.Fatalf("phrase %q: expected IntentTextConfirmRefused, got %+v", phrase, got)
		}
	}
	if comp.calls.Load() != 0 {
		t.Fatalf("expected ZERO LLM calls on text-confirm refusal, got %d", comp.calls.Load())
	}

	// 2. Valid structured JSON (including markdown fence) returns validated intent.
	compValid := &stubCompleter{fn: func(context.Context, string, string) (string, error) {
		return "```json\n{\"kind\":\"open_draft\",\"op_ids\":[\"mall.product.create_basic\"],\"initial\":{\"basic\":{\"name\":\"山姆烤鸡\"}},\"summary\":\"新建烤鸡\"}\n```", nil
	}}
	got := NewLLMIntentParser(compValid, nil).Parse(context.Background(), "帮我上架一个新品叫山姆烤鸡", ParseContext{
		PackID:     "kp-mall",
		Operations: ops,
	})
	if got.Kind != IntentOpenDraft || len(got.OpIDs) != 1 || got.OpIDs[0] != "mall.product.create_basic" || got.Summary != "新建烤鸡" {
		t.Fatalf("unexpected valid LLM intent: %+v", got)
	}

	// 3. Hallucinated op_id falls back cleanly to RuleIntentParser.
	compHalluc := &stubCompleter{fn: func(context.Context, string, string) (string, error) {
		return `{"kind":"open_draft","op_ids":["mall.evil.drop_database"]}`, nil
	}}
	gotHalluc := NewLLMIntentParser(compHalluc, nil).Parse(context.Background(), "帮我查询商品详情 ID: P100", ParseContext{
		PackID:     "kp-mall",
		Operations: ops,
	})
	if gotHalluc.Kind != IntentReadQuery || gotHalluc.ReadOpID != "mall.product.get_detail" {
		t.Fatalf("expected fallback to RuleIntentParser on hallucinated op_id, got %+v", gotHalluc)
	}

	// 4. Malformed JSON / LLM error falls back cleanly to RuleIntentParser.
	compErr := &stubCompleter{fn: func(context.Context, string, string) (string, error) {
		return "not-json-at-all", errors.New("upstream timeout")
	}}
	gotErr := NewLLMIntentParser(compErr, nil).Parse(context.Background(), "创建一个商品，商品名测试款，原价88", ParseContext{
		PackID:     "kp-mall",
		Operations: ops,
	})
	if gotErr.Kind != IntentOpenDraft || len(gotErr.OpIDs) != 1 || gotErr.OpIDs[0] != "mall.product.create_basic" {
		t.Fatalf("expected fallback to RuleIntentParser on LLM error, got %+v", gotErr)
	}
}

func TestSessionRepo_PersistenceSurvivesOrchestratorRestart(t *testing.T) {
	ctx := context.Background()
	repo := NewMemorySessionRepo()
	mockClient := newFakeRuntimeClient()

	alice := CallerIdentity{UserID: "usr_alice", TenantID: "ten_1", HubToken: "tok_a"}
	bobSameTenant := CallerIdentity{UserID: "usr_bob", TenantID: "ten_1", HubToken: "tok_b"}
	aliceOtherTenant := CallerIdentity{UserID: "usr_alice", TenantID: "ten_2", HubToken: "tok_a2"}

	// Orchestrator 1 creates session & opens a draft.
	orch1 := NewOrchestratorWithRepo(mockClient, nil, repo, nil)
	created, err := orch1.CreateSession(ctx, alice, "kp-mall", false)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	afterMsg, err := orch1.HandleMessage(ctx, alice, created.SessionID, SendMessageRequest{
		Content: "创建一个商品，商品名山茶花拿铁，原价28",
	})
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if afterMsg.ActiveDraftID == "" {
		t.Fatalf("expected active draft before restart")
	}

	// Simulate server restart: brand-new Orchestrator with empty in-memory map sharing the same SessionRepo.
	orch2 := NewOrchestratorWithRepo(mockClient, nil, repo, nil)
	reloaded, err := orch2.GetSession(ctx, alice, created.SessionID)
	if err != nil {
		t.Fatalf("GetSession after restart: %v", err)
	}
	if reloaded.SessionID != created.SessionID || reloaded.ActiveDraftID != afterMsg.ActiveDraftID || len(reloaded.Messages) != len(afterMsg.Messages) {
		t.Fatalf("reloaded session mismatch: got %+v vs expected %+v", reloaded, afterMsg)
	}

	// Ownership & tenant isolation still enforced after reload.
	if _, err := orch2.GetSession(ctx, bobSameTenant, created.SessionID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for different user after reload, got %v", err)
	}
	if _, err := orch2.GetSession(ctx, aliceOtherTenant, created.SessionID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for different tenant after reload, got %v", err)
	}
}
