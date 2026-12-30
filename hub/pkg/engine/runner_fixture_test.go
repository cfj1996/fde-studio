package engine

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
)

type mockFixtureBackend struct {
	mu                     sync.Mutex
	product                map[string]any
	wipeDetailOnSave       bool
	enforceLevelPriceCheck bool
	saveCalls              atomic.Int32
}

func newMockFixtureBackend() *mockFixtureBackend {
	return &mockFixtureBackend{
		product: map[string]any{
			"prod_id":     "1874938291047281664",
			"spu_cd":      "SPU-100",
			"prod_nm":     "测试卫衣",
			"min_prc":     int64(19900),
			"cost_prc":    int64(5000),
			"sale_sts":    int64(1),
			"cat_id":      "cat_1",
			"detail_html": "<p>" + strings.Repeat("详", 1024) + "</p>",
			"img_list": []any{
				map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": int64(1)},
				map[string]any{"url": "https://cdn.example.com/2.png", "is_cover": false, "sort": int64(2)},
			},
			"tag_id_lst":  []any{"10"},
			"levelPrices": []any{},
			"ver":         int64(1),
		},
	}
}

func (m *mockFixtureBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/"):
		m.mu.Lock()
		snap := deepCloneMap(m.product)
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": snap})
	case r.Method == http.MethodPost && r.URL.Path == "/admin/product/save":
		m.saveCalls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 400, "msg": "invalid json"})
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.enforceLevelPriceCheck {
			if lps, ok := body["levelPrices"].([]any); ok {
				for _, elem := range lps {
					if em, ok := elem.(map[string]any); ok {
						if fmtPrice, _ := em["price"].(string); fmtPrice > "199.00" {
							_ = json.NewEncoder(w).Encode(map[string]any{"code": 400, "msg": "level price exceeds base"})
							return
						}
					}
				}
			}
		}
		// Full-replace semantics: replace stored product with submitted payload.
		next := deepCloneMap(body)
		if next["prod_id"] == nil || next["prod_id"] == "" {
			next["prod_id"] = "1874938291047281664"
		}
		if tags, ok := next["tagIdLst"]; ok {
			next["tag_id_lst"] = deepCloneValue(tags)
		}
		if m.wipeDetailOnSave {
			next["detail_html"] = ""
			next["img_list"] = []any{}
		}
		if v, ok := m.product["ver"].(int64); ok {
			next["ver"] = v + 1
		}
		m.product = next
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": next["prod_id"]}})
	default:
		http.NotFound(w, r)
	}
}

func TestFixtureSuiteLegacyValidationGapAndTeardown(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "up1", SessionID: "s-fixture"}

	t.Run("normal_overwrite_regression_and_legacy_validation_gap", func(t *testing.T) {
		backend := newMockFixtureBackend()
		srv := httptest.NewServer(backend)
		defer srv.Close()

		pack := cloneKpMallPack(t)
		// Speed up readback backoff in test.
		for i := range pack.Operations {
			if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
				pack.Operations[i].Readback.Retry.BackoffMS = []int{1, 1}
			}
		}

		var teardownCalls atomic.Int32
		suite := FixtureSuite{
			APIVersion: "bizpack.fde.dev/v0.2",
			Kind:       "test_suite",
			Cases: []FixtureCase{
				{
					ID:   "normal_set_tags",
					OpID: "mall.product.set_tags",
					Kind: FixtureKindNormal,
					Input: map[string]any{
						"product_id": "1874938291047281664",
						"tag_ids":    []any{"10", "20"},
					},
				},
				{
					ID:              "overwrite_regression_preserves_detail_and_images",
					OpID:            "mall.product.set_level_price",
					Kind:            FixtureKindOverwriteRegression,
					AssertUnchanged: []string{"detail_html", "size(images)"},
					Input: map[string]any{
						"product_id": "1874938291047281664",
						"items": []any{
							map[string]any{"sku_id": "sku_1", "level": "vip", "price": "99.00"},
						},
					},
				},
				{
					ID:                "negative_rule_engine_enforced",
					OpID:              "mall.product.set_level_price",
					Kind:              FixtureKindNegativeRule,
					RuleID:            "r_not_exceed_base",
					BypassEngineRules: false,
					Input: map[string]any{
						"product_id": "1874938291047281664",
						"items": []any{
							map[string]any{"sku_id": "sku_1", "level": "vip", "price": "250.00"},
						},
					},
				},
				{
					ID:                "negative_rule_probe_legacy_gap",
					OpID:              "mall.product.set_level_price",
					Kind:              FixtureKindNegativeRule,
					RuleID:            "r_not_exceed_base",
					BypassEngineRules: true,
					Input: map[string]any{
						"product_id": "1874938291047281664",
						"items": []any{
							map[string]any{"sku_id": "sku_1", "level": "vip", "price": "250.00"},
						},
					},
				},
			},
		}

		results := RunFixtureSuite(ctx, pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, principal, suite, func(_ context.Context) error {
			teardownCalls.Add(1)
			return nil
		})

		if teardownCalls.Load() != 1 {
			t.Fatalf("expected teardown called once, got %d", teardownCalls.Load())
		}
		if len(results) != 4 {
			t.Fatalf("expected 4 results, got %d: %+v", len(results), results)
		}
		if results[0].Status != FixtureStatusPassed {
			t.Errorf("case 0 (normal) = %+v, want passed", results[0])
		}
		if results[1].Status != FixtureStatusPassed {
			t.Errorf("case 1 (overwrite_regression) = %+v, want passed", results[1])
		}
		if results[2].Status != FixtureStatusPassed {
			t.Errorf("case 2 (negative_rule engine) = %+v, want passed", results[2])
		}
		if results[3].Status != FixtureStatusLegacyValidationGap {
			t.Errorf("case 3 (negative_rule bypass probe) = %+v, want legacy_validation_gap", results[3])
		}

		// Now enable legacy backend validation: same bypass probe must pass!
		backend.mu.Lock()
		backend.enforceLevelPriceCheck = true
		backend.mu.Unlock()

		resValidated := RunFixtureSuite(ctx, pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, principal, FixtureSuite{Cases: []FixtureCase{suite.Cases[3]}}, nil)
		if len(resValidated) != 1 || resValidated[0].Status != FixtureStatusPassed {
			t.Fatalf("expected bypass probe to pass when legacy rejects invalid input, got %+v", resValidated)
		}
	})

	t.Run("overwrite_regression_catches_wipe_and_teardown_always_runs_even_on_failure", func(t *testing.T) {
		backend := newMockFixtureBackend()
		backend.wipeDetailOnSave = true
		srv := httptest.NewServer(backend)
		defer srv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.Operations {
			if pack.Operations[i].ID == "mall.product.set_tags" {
				// Clear op's own preserve_assert so AssertUnchanged on the fixture case is also exercised.
				pack.Operations[i].Commit.PreserveAssert = nil
				if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
					pack.Operations[i].Readback.Retry.BackoffMS = []int{1}
				}
			}
		}

		var teardownCalls atomic.Int32
		teardownErr := errors.New("cleanup timeout")
		suite := FixtureSuite{
			Cases: []FixtureCase{
				{
					ID:              "overwrite_regression_detects_wiped_detail",
					OpID:            "mall.product.set_tags",
					Kind:            FixtureKindOverwriteRegression,
					AssertUnchanged: []string{"detail_html", "size(images)"},
					Input: map[string]any{
						"product_id": "1874938291047281664",
						"tag_ids":    []any{"10", "30"},
					},
				},
			},
		}

		results := RunFixtureSuite(ctx, pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, principal, suite, func(_ context.Context) error {
			teardownCalls.Add(1)
			return teardownErr
		})

		if teardownCalls.Load() != 1 {
			t.Fatalf("expected teardown to run even after case failure, got %d", teardownCalls.Load())
		}
		if len(results) != 2 {
			t.Fatalf("expected 2 results (case failure + _teardown error), got %+v", results)
		}
		if results[0].Status != FixtureStatusFailed {
			t.Fatalf("expected overwrite_regression to fail when backend wipes detail_html/images, got %+v", results[0])
		}
		if results[1].ID != "_teardown" || results[1].Status != FixtureStatusFailed || !strings.Contains(results[1].Message, "cleanup timeout") {
			t.Fatalf("expected _teardown failure result, got %+v", results[1])
		}
	})
}
