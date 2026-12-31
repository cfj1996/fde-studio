package bizsession

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHubClient_ForwardsBearerAndDecodesEndpoints(t *testing.T) {
	var gotAuth []string
	var gotPaths []string

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")

		switch r.Method + " " + r.URL.Path {
		case "GET /api/v2/bizruntime/oauth/kp-mall/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pack_id":          "kp-mall",
				"connected":        true,
				"status":           "active",
				"upstream_user_id": "mall_u_101",
				"expires_at":       "2026-12-31T12:00:00Z",
			})
		case "POST /api/v2/bizruntime/oauth/kp-mall/start":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"authorize_url": "https://oauth.kp-mall.example/authorize?state=st_1",
				"state":         "st_1",
				"expires_at":    "2026-12-31T02:00:00Z",
			})
		case "POST /api/v2/bizruntime/oauth/kp-mall/exchange":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pack_id":          "kp-mall",
				"connected":        true,
				"status":           "active",
				"upstream_user_id": "mall_u_101",
			})
		case "POST /api/v2/bizruntime/oauth/kp-mall/disconnect":
			_ = json.NewEncoder(w).Encode(map[string]any{"disconnected": true})
		case "GET /api/v2/bizruntime/packs/kp-mall/capabilities":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pack_id":          "kp-mall",
				"version":          "0.2.1",
				"slot":             "candidate",
				"upstream_user_id": "mall_u_101",
				"permission_keys":  []string{"product:create", "price:set"},
				"operations": []map[string]any{
					{
						"pack_id":     "kp-mall",
						"id":          "mall.product.create_basic",
						"object":      "mall.product",
						"role":        "create",
						"aspect":      "basic",
						"title":       "创建商品基本信息",
						"when_to_use": "新建商品基础属性",
						"is_write":    true,
					},
					{
						"pack_id":     "kp-mall",
						"id":          "mall.product.get_detail",
						"object":      "mall.product",
						"role":        "read",
						"aspect":      "basic",
						"title":       "查询商品详情",
						"when_to_use": "按名称或ID查询商品",
						"is_write":    false,
					},
				},
			})
		case "POST /api/v2/bizruntime/packs/kp-mall/read":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pack_id": "kp-mall",
				"version": "0.2.1",
				"op_id":   "mall.product.get_detail",
				"status":  "disambiguate",
				"candidates": []map[string]any{
					{
						"key":     "prod_001",
						"display": "春季风衣（卡其）",
						"columns": map[string]any{"price": "299.00", "stock": 42},
					},
					{
						"key":     "prod_002",
						"display": "春季风衣（黑色）",
						"columns": map[string]any{"price": "319.00", "stock": 18},
					},
				},
			})
		case "POST /api/v2/bizruntime/packs/kp-mall/drafts":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"draft_id":     "draft_1",
				"pack_id":      "kp-mall",
				"pack_version": "0.2.1",
				"revision":     1,
				"draft": map[string]any{
					"id":       "draft_1",
					"revision": 1,
					"status":   "editing",
					"sections": []map[string]any{
						{"op_id": "mall.product.set_level_price", "aspect": "level_price", "title": "配置等级价格"},
					},
				},
				"a2ui_form": map[string]any{
					"draft_id":          "draft_1",
					"revision":          1,
					"preferred_surface": "side_panel",
					"submit_action":     "finish_draft",
					"sections":          []map[string]any{},
				},
			})
		case "PATCH /api/v2/bizruntime/packs/kp-mall/drafts/draft_1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"draft_id":     "draft_1",
				"pack_id":      "kp-mall",
				"pack_version": "0.2.1",
				"revision":     2,
				"draft":        map[string]any{"id": "draft_1", "revision": 2, "status": "editing"},
			})
		case "POST /api/v2/bizruntime/packs/kp-mall/drafts/draft_1/confirm-request":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"draft_id":     "draft_1",
				"pack_id":      "kp-mall",
				"pack_version": "0.2.1",
				"confirm": map[string]any{
					"draft_id":       "draft_1",
					"draft_revision": 2,
					"confirm_token":  "ctok_abc",
					"expires_at":     "2026-12-31T02:05:00Z",
					"summary_title":  "配置等级价格",
					"has_high_risk":  false,
					"rows": []map[string]any{
						{"section_aspect": "level_price", "field": "items", "label": "VIP价", "before": "未设置/未核实", "after": "168.00"},
					},
				},
			})
		case "POST /api/v2/bizruntime/packs/kp-mall/drafts/draft_1/execute":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"draft_id":     "draft_1",
				"pack_id":      "kp-mall",
				"pack_version": "0.2.1",
				"report": map[string]any{
					"draft_id": "draft_1",
					"status":   "completed",
					"steps": []map[string]any{
						{"aspect": "level_price", "op_id": "mall.product.set_level_price", "status": "succeeded", "readback_verified": true},
					},
					"recommendations": []map[string]any{
						{"id": "next_tags", "op_id": "mall.product.set_tags", "priority": 1, "reason": "可设置商品标签"},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer hub.Close()

	client, err := NewHubClient(HubClientConfig{BaseURL: hub.URL})
	if err != nil {
		t.Fatalf("NewHubClient error: %v", err)
	}

	ctx := context.Background()
	tok := "emp_jwt_123"

	st, err := client.GetOAuthStatus(ctx, tok, "kp-mall")
	if err != nil || !st.Connected || st.UpstreamUserID != "mall_u_101" {
		t.Fatalf("GetOAuthStatus unexpected: %+v, err=%v", st, err)
	}
	start, err := client.StartOAuth(ctx, tok, "kp-mall", "https://app.example/agent/oauth/callback")
	if err != nil || start.State != "st_1" {
		t.Fatalf("StartOAuth unexpected: %+v, err=%v", start, err)
	}
	ex, err := client.ExchangeOAuth(ctx, tok, "kp-mall", OAuthExchangeRequest{Code: "c1", State: "st_1", Iss: "https://oauth.kp-mall.example"})
	if err != nil || !ex.Connected {
		t.Fatalf("ExchangeOAuth unexpected: %+v, err=%v", ex, err)
	}
	if err := client.DisconnectOAuth(ctx, tok, "kp-mall"); err != nil {
		t.Fatalf("DisconnectOAuth error: %v", err)
	}
	caps, err := client.GetCapabilities(ctx, tok, "kp-mall")
	if err != nil || caps.Slot != "candidate" || len(caps.Operations) != 2 {
		t.Fatalf("GetCapabilities unexpected: %+v, err=%v", caps, err)
	}
	if caps.Operations[0].Description != "新建商品基础属性" || caps.Operations[0].Effect != "create" {
		t.Fatalf("expected normalized write op metadata, got %+v", caps.Operations[0])
	}
	if !caps.Operations[1].ReadOnly || caps.Operations[1].Effect != "read" {
		t.Fatalf("expected normalized read op metadata, got %+v", caps.Operations[1])
	}

	readRes, err := client.RunReadOperation(ctx, tok, "kp-mall", "mall.product.get_detail", map[string]any{"keyword": "春季风衣"}, nil)
	if err != nil || len(readRes.Candidates) != 2 || readRes.Candidates[0].ID != "prod_001" || readRes.Candidates[0].Label != "春季风衣（卡其）" {
		t.Fatalf("RunReadOperation candidate normalization failed: %+v, err=%v", readRes, err)
	}
	if readRes.Candidates[0].Fields["price"] != "299.00" {
		t.Fatalf("expected normalized candidate fields, got %+v", readRes.Candidates[0].Fields)
	}

	dv, err := client.OpenDraft(ctx, tok, "kp-mall", OpenDraftRequest{OpIDs: []string{"mall.product.set_level_price"}})
	if err != nil || dv.DraftID != "draft_1" || dv.Revision != 1 {
		t.Fatalf("OpenDraft unexpected: %+v, err=%v", dv, err)
	}
	pv, err := client.PatchDraft(ctx, tok, "kp-mall", "draft_1", PatchDraftRequest{ExpectedRevision: 1})
	if err != nil || pv.Revision != 2 {
		t.Fatalf("PatchDraft unexpected: %+v, err=%v", pv, err)
	}
	cv, err := client.RequestConfirmation(ctx, tok, "kp-mall", "draft_1")
	if err != nil || cv.Confirm == nil || cv.Confirm.ConfirmToken != "ctok_abc" {
		t.Fatalf("RequestConfirmation unexpected: %+v, err=%v", cv, err)
	}
	ev, err := client.ConfirmAndExecute(ctx, tok, "kp-mall", "draft_1", "ctok_abc")
	if err != nil || ev.Report == nil || !ev.Report.ReadbackVerified || len(ev.Report.Recommendations) != 1 {
		t.Fatalf("ConfirmAndExecute unexpected: %+v, err=%v", ev, err)
	}

	for i, auth := range gotAuth {
		if auth != "Bearer emp_jwt_123" {
			t.Fatalf("call %d (%s) missing forwarded Bearer token: %q", i, gotPaths[i], auth)
		}
	}
}

func TestHubClient_ErrorMappings(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		code    string
		wantErr error
	}{
		{"oauth_reconnect", http.StatusUnauthorized, "oauth_reconnect_required", ErrOAuthReconnectRequired},
		{"unauthorized", http.StatusUnauthorized, "unauthorized", ErrUnauthorized},
		{"revision_conflict", http.StatusConflict, "draft_revision_conflict", ErrDraftRevisionConflict},
		{"confirm_replayed", http.StatusConflict, "confirm_token_replayed", ErrConfirmTokenReplayed},
		{"forbidden", http.StatusForbidden, "forbidden", ErrForbidden},
		{"not_found", http.StatusNotFound, "not_found", ErrNotFound},
		{"bad_request", http.StatusBadRequest, "invalid_input", ErrBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": tc.code, "message": "boom"},
				})
			}))
			defer hub.Close()

			c, err := NewHubClient(HubClientConfig{BaseURL: hub.URL})
			if err != nil {
				t.Fatalf("NewHubClient error: %v", err)
			}
			_, err = c.GetCapabilities(context.Background(), "tok", "kp-mall")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("want errors.Is(_, %v), got %v", tc.wantErr, err)
			}
		})
	}
}

func TestRuleIntentParser_Scenarios(t *testing.T) {
	parser := NewRuleIntentParser()
	ctx := context.Background()
	ops := []OperationSummary{
		{ID: "mall.product.create_basic", Role: "create", Aspect: "basic", Title: "创建商品基本信息", IsWrite: true},
		{ID: "mall.product.set_level_price", Role: "action", Aspect: "level_price", Title: "配置等级价格", IsWrite: true},
		{ID: "mall.product.get_detail", Role: "read", Aspect: "basic", Title: "查询商品详情", ReadOnly: true},
	}

	t.Run("scenario1_set_level_price_with_focus", func(t *testing.T) {
		res := parser.Parse(ctx, "帮我配置等级价格", ParseContext{
			Operations:  ops,
			ActiveFocus: &FocusItem{ObjectID: "mall.product", Key: "prod_888", Display: "春季风衣"},
		})
		if res.Kind != IntentOpenDraft || len(res.OpIDs) != 1 || res.OpIDs[0] != "mall.product.set_level_price" {
			t.Fatalf("unexpected intent: %+v", res)
		}
		if res.Initial["level_price"]["product_id"] != "prod_888" {
			t.Fatalf("expected focused product_id=prod_888, got %+v", res.Initial)
		}
	})

	t.Run("scenario2_create_product_with_level_price_inline_params", func(t *testing.T) {
		res := parser.Parse(ctx, "创建商品并带等级价格，名称春季防风外套，原价 299", ParseContext{Operations: ops})
		if res.Kind != IntentOpenDraft || len(res.OpIDs) != 2 {
			t.Fatalf("expected 2-section draft intent, got %+v", res)
		}
		if res.OpIDs[0] != "mall.product.create_basic" || res.OpIDs[1] != "mall.product.set_level_price" {
			t.Fatalf("unexpected op order: %+v", res.OpIDs)
		}
		if res.Initial["basic"]["name"] != "春季防风外套" || res.Initial["basic"]["price"] != "299.00" {
			t.Fatalf("unexpected inline params: %+v", res.Initial)
		}
	})

	t.Run("read_query", func(t *testing.T) {
		res := parser.Parse(ctx, "查询商品 春季风衣", ParseContext{Operations: ops})
		if res.Kind != IntentReadQuery || res.ReadOpID != "mall.product.get_detail" {
			t.Fatalf("unexpected read intent: %+v", res)
		}
		if res.ReadInput["keyword"] != "春季风衣" {
			t.Fatalf("expected keyword=春季风衣, got %+v", res.ReadInput)
		}
	})

	t.Run("chat_dictation_patch_price_name_and_levels", func(t *testing.T) {
		pctx := ParseContext{
			Operations:     ops,
			HasActiveDraft: true,
			ActiveSections: []DraftSection{
				{Aspect: "basic", Values: map[string]any{"name": "旧名称", "price": "299.00"}},
				{Aspect: "level_price", Values: map[string]any{
					"items": []any{map[string]any{"sku_id": "default", "level": "vip", "price": "199.00"}},
				}},
			},
		}

		p1 := parser.Parse(ctx, "把价格改成 199", pctx)
		if p1.Kind != IntentPatchDraft || len(p1.Patches) != 1 || p1.Patches[0].SectionAspect != "basic" || p1.Patches[0].Field != "price" || p1.Patches[0].Value != "199.00" {
			t.Fatalf("unexpected price patch: %+v", p1)
		}

		p2 := parser.Parse(ctx, "名称改为春季轻奢风衣", pctx)
		if p2.Kind != IntentPatchDraft || len(p2.Patches) != 1 || p2.Patches[0].Field != "name" || p2.Patches[0].Value != "春季轻奢风衣" {
			t.Fatalf("unexpected name patch: %+v", p2)
		}

		p3 := parser.Parse(ctx, "把黑卡价改成 158，VIP价 168", pctx)
		if p3.Kind != IntentPatchDraft || len(p3.Patches) != 1 || p3.Patches[0].SectionAspect != "level_price" || p3.Patches[0].Field != "items" {
			t.Fatalf("unexpected level_price patch: %+v", p3)
		}
		items, ok := p3.Patches[0].Value.([]map[string]any)
		if !ok || len(items) != 2 {
			t.Fatalf("expected 2 merged level items, got %#v", p3.Patches[0].Value)
		}
	})

	t.Run("text_confirm_refused_when_confirm_pending", func(t *testing.T) {
		for _, phrase := range []string{"确认", "保存", "确定", "confirm", "确认保存"} {
			res := parser.Parse(ctx, phrase, ParseContext{
				Operations:        ops,
				HasActiveDraft:    true,
				HasPendingConfirm: true,
			})
			if res.Kind != IntentTextConfirmRefused {
				t.Fatalf("phrase %q should be refused, got %+v", phrase, res)
			}
		}
	})

	t.Run("disambiguation_numeric_pick", func(t *testing.T) {
		res := parser.Parse(ctx, "选 2", ParseContext{
			Operations: ops,
			PendingCandidates: []DisambiguateCandidate{
				{ID: "prod_001", Label: "春季风衣（卡其）"},
				{ID: "prod_002", Label: "春季风衣（黑色）"},
			},
		})
		if res.Kind != IntentSelectCandidate || res.CandidateID != "prod_002" {
			t.Fatalf("expected candidate prod_002, got %+v", res)
		}
	})
}
