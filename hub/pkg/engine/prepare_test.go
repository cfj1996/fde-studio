package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func TestSessionContextResolveAndMultiPackIsolation(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	t.Run("push_focus_resolve_and_deep_clone", func(t *testing.T) {
		sess := &SessionContext{
			EnvParams: map[string]any{
				"shop_id": "shop-42",
			},
		}
		origFields := map[string]any{
			"id":    "prod-100",
			"name":  "春季连衣裙",
			"price": "199.00",
			"meta":  map[string]any{"tag": "new"},
		}
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.product",
			Key:       "prod-100",
			Display:   "春季连衣裙",
			Fields:    origFields,
			FetchedAt: now,
		})

		// Mutate caller map after PushFocus — stored focus must remain unaffected.
		origFields["id"] = "mutated"
		origFields["meta"].(map[string]any)["tag"] = "mutated"

		idVal, ok := sess.ResolveFromContext("mall.product.id")
		if !ok || idVal != "prod-100" {
			t.Fatalf("ResolveFromContext(mall.product.id) = (%v, %v), want (prod-100, true)", idVal, ok)
		}
		priceVal, ok := sess.ResolveFromContext("mall.product.price")
		if !ok || priceVal != "199.00" {
			t.Fatalf("ResolveFromContext(mall.product.price) = (%v, %v), want (199.00, true)", priceVal, ok)
		}
		metaVal, ok := sess.ResolveFromContext("mall.product.meta")
		if !ok {
			t.Fatalf("ResolveFromContext(mall.product.meta) missing")
		}
		metaMap := metaVal.(map[string]any)
		if metaMap["tag"] != "new" {
			t.Fatalf("stored nested field was mutated: %v", metaMap["tag"])
		}
		metaMap["tag"] = "caller-mutated"
		metaVal2, _ := sess.ResolveFromContext("mall.product.meta")
		if metaVal2.(map[string]any)["tag"] != "new" {
			t.Fatalf("returned value aliased internal focus map")
		}

		// EnvParams resolution.
		shopVal, ok := sess.ResolveFromContext("shop_id")
		if !ok || shopVal != "shop-42" {
			t.Fatalf("ResolveFromContext(shop_id) = (%v, %v), want (shop-42, true)", shopVal, ok)
		}
		if v, ok := sess.ResolveFromContextForPack("kp-mall", "shop_id"); !ok || v != "shop-42" {
			t.Fatalf("ResolveFromContextForPack(kp-mall, shop_id) = (%v, %v), want (shop-42, true)", v, ok)
		}
	})

	t.Run("multi_pack_isolation_and_stack_fallback", func(t *testing.T) {
		sess := &SessionContext{
			EnvParams: map[string]any{"id": "env-should-not-shadow-object-id"},
		}
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.product",
			Key:       "prod-kp-1",
			Display:   "KP商品",
			Fields:    map[string]any{"id": "prod-kp-1", "name": "KP商品"},
			FetchedAt: now,
		})
		sess.PushFocus(FocusItem{
			PackID:    "other-mall",
			ObjectID:  "mall.product",
			Key:       "prod-other-2",
			Display:   "Other商品",
			Fields:    map[string]any{"id": "prod-other-2", "name": "Other商品"},
			FetchedAt: now.Add(time.Second),
		})

		if v, ok := sess.ResolveFromContextForPack("kp-mall", "mall.product.id"); !ok || v != "prod-kp-1" {
			t.Fatalf("kp-mall resolve = (%v, %v), want (prod-kp-1, true)", v, ok)
		}
		if v, ok := sess.ResolveFromContextForPack("other-mall", "mall.product.id"); !ok || v != "prod-other-2" {
			t.Fatalf("other-mall resolve = (%v, %v), want (prod-other-2, true)", v, ok)
		}
		if v, ok := sess.ResolveFromContextForPack("third-mall", "mall.product.id"); ok || v != nil {
			t.Fatalf("third-mall must not collide with other packs, got (%v, %v)", v, ok)
		}

		// Push a different object in other-mall: ActiveFocus is now other-mall's category.
		sess.PushFocus(FocusItem{
			PackID:    "other-mall",
			ObjectID:  "mall.category",
			Key:       "cat-9",
			Display:   "女装",
			Fields:    map[string]any{"id": "cat-9", "name": "女装"},
			FetchedAt: now.Add(2 * time.Second),
		})
		// Default ResolveFromContext follows ActiveFocus's pack (other-mall) on FocusStack.
		if v, ok := sess.ResolveFromContext("mall.product.id"); !ok || v != "prod-other-2" {
			t.Fatalf("ResolveFromContext with other-mall active = (%v, %v), want (prod-other-2, true)", v, ok)
		}
		// Push an object in third-mall: ActiveFocus is now third-mall; must NOT leak kp-mall/other-mall mall.product!
		sess.PushFocus(FocusItem{
			PackID:    "third-mall",
			ObjectID:  "mall.order",
			Key:       "ord-1",
			Display:   "订单1",
			Fields:    map[string]any{"id": "ord-1"},
			FetchedAt: now.Add(3 * time.Second),
		})
		if v, ok := sess.ResolveFromContext("mall.product.id"); ok || v != nil {
			t.Fatalf("ResolveFromContext under third-mall must not leak other pack's product, got (%v, %v)", v, ok)
		}
		// Explicit pack lookup for kp-mall still finds it on the stack.
		if v, ok := sess.ResolveFromContextForPack("kp-mall", "mall.product.id"); !ok || v != "prod-kp-1" {
			t.Fatalf("explicit kp-mall lookup after switch = (%v, %v), want (prod-kp-1, true)", v, ok)
		}
	})

	t.Run("dedup_and_bounded_stack_cap", func(t *testing.T) {
		sess := &SessionContext{}
		for i := 0; i < DefaultFocusStackCap+5; i++ {
			id := fmt.Sprintf("prod-%02d", i)
			sess.PushFocus(FocusItem{
				PackID:    "kp-mall",
				ObjectID:  "mall.product",
				Key:       id,
				Display:   id,
				Fields:    map[string]any{"id": id},
				FetchedAt: now.Add(time.Duration(i) * time.Second),
			})
		}
		if len(sess.FocusStack) != DefaultFocusStackCap {
			t.Fatalf("len(FocusStack) = %d, want %d", len(sess.FocusStack), DefaultFocusStackCap)
		}
		// Re-pushing an existing item deduplicates and moves it to top.
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.product",
			Key:       "prod-10",
			Display:   "prod-10-updated",
			Fields:    map[string]any{"id": "prod-10", "name": "updated"},
			FetchedAt: now.Add(time.Hour),
		})
		if len(sess.FocusStack) != DefaultFocusStackCap {
			t.Fatalf("len(FocusStack) after dedup = %d, want %d", len(sess.FocusStack), DefaultFocusStackCap)
		}
		if sess.ActiveFocus == nil || sess.ActiveFocus.Key != "prod-10" || sess.ActiveFocus.Display != "prod-10-updated" {
			t.Fatalf("ActiveFocus after dedup = %+v", sess.ActiveFocus)
		}
		if sess.FocusStack[len(sess.FocusStack)-1].Key != "prod-10" {
			t.Fatalf("top of FocusStack = %s, want prod-10", sess.FocusStack[len(sess.FocusStack)-1].Key)
		}
	})

	t.Run("ttl_expiry", func(t *testing.T) {
		sess := &SessionContext{FocusTTL: 5 * time.Minute}
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.product",
			Key:       "stale-1",
			Display:   "旧商品",
			Fields:    map[string]any{"id": "stale-1"},
			FetchedAt: now.Add(-10 * time.Minute),
		})
		if v, ok := sess.ResolveFromContextAt("kp-mall", "mall.product.id", now); ok || v != nil {
			t.Fatalf("expired focus should not resolve, got (%v, %v)", v, ok)
		}
		if v, ok := sess.ResolveFromContextAt("kp-mall", "mall.product.id", now.Add(-8*time.Minute)); !ok || v != "stale-1" {
			t.Fatalf("fresh focus should resolve, got (%v, %v)", v, ok)
		}
	})

	t.Run("no_field_bleed_from_older_same_object_focus", func(t *testing.T) {
		sess := &SessionContext{FocusTTL: 5 * time.Minute}
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.product",
			Key:       "prod-A",
			Display:   "商品A",
			Fields:    map[string]any{"id": "prod-A", "price": "199.00"},
			FetchedAt: now,
		})
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.product",
			Key:       "prod-B",
			Display:   "商品B",
			Fields:    map[string]any{"id": "prod-B"},
			FetchedAt: now.Add(time.Second),
		})
		if v, ok := sess.ResolveFromContextAt("kp-mall", "mall.product.id", now.Add(2*time.Second)); !ok || v != "prod-B" {
			t.Fatalf("ResolveFromContextAt(id) = (%v, %v), want (prod-B, true)", v, ok)
		}
		if v, ok := sess.ResolveFromContextAt("kp-mall", "mall.product.price", now.Add(2*time.Second)); ok || v != nil {
			t.Fatalf("newer prod-B omits price; must NOT bleed prod-A price, got (%v, %v)", v, ok)
		}
		// Even after pushing another object (so prod-B is only in FocusStack), price must still not bleed from prod-A.
		sess.PushFocus(FocusItem{
			PackID:    "kp-mall",
			ObjectID:  "mall.category",
			Key:       "cat-1",
			Display:   "女装",
			Fields:    map[string]any{"id": "cat-1"},
			FetchedAt: now.Add(2 * time.Second),
		})
		if v, ok := sess.ResolveFromContextAt("kp-mall", "mall.product.id", now.Add(3*time.Second)); !ok || v != "prod-B" {
			t.Fatalf("stack fallback id = (%v, %v), want (prod-B, true)", v, ok)
		}
		if v, ok := sess.ResolveFromContextAt("kp-mall", "mall.product.price", now.Add(3*time.Second)); ok || v != nil {
			t.Fatalf("stack fallback must NOT bleed prod-A price through prod-B, got (%v, %v)", v, ok)
		}
	})
}

func TestPrepareSelectDisambiguationZeroOneMany(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	var records []map[string]any
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"code": 0,
			"data": map[string]any{
				"records": records,
				"total":   len(records),
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	pack := cloneKpMallPack(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	exec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         srv.URL,
		AllowPrivateNet: true,
	}, eval)
	if err != nil {
		t.Fatalf("NewRequestExecutor: %v", err)
	}

	makeFindOp := func(sel *bizpack.SelectSpec) *bizpack.Operation {
		return &bizpack.Operation{
			APIVersion:     bizpack.APIVersionV02,
			Kind:           bizpack.KindOperation,
			ID:             "mall.product.find_by_keyword",
			Object:         "mall.product",
			Role:           "get",
			Title:          "按关键词定位商品",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:view"}},
			Prepare: &bizpack.PrepareSpec{
				Steps: []bizpack.PrepareStep{
					{
						ID:   "search",
						Call: "mall.product.search",
						With: map[string]string{
							"keyword": "input.keyword",
						},
					},
					{
						ID:     "picked",
						Select: sel,
					},
					{
						ID:  "base_price",
						Let: "picked != null ? picked.price : ''",
					},
				},
			},
		}
	}

	t.Run("zero_matches_cardinality_one_returns_ask", func(t *testing.T) {
		records = []map[string]any{}
		op := makeFindOp(&bizpack.SelectSpec{
			From:        "search",
			Cardinality: "one",
			OnEmpty:     "ask:keyword:未找到匹配商品，请补充商品名称或编码",
			OnAmbiguous: "disambiguate:product_id",
		})
		out, err := RunPrepare(ctx, pack, exec, eval, principal, op, map[string]any{"keyword": "不存在"}, nil)
		if err != nil {
			t.Fatalf("RunPrepare unexpected error: %v", err)
		}
		if out.Status != PrepareStatusAsk {
			t.Fatalf("Status = %q, want %q", out.Status, PrepareStatusAsk)
		}
		if out.AskField != "keyword" {
			t.Fatalf("AskField = %q, want keyword", out.AskField)
		}
		if !strings.Contains(out.AskHint, "未找到匹配商品") {
			t.Fatalf("AskHint = %q, want hint text", out.AskHint)
		}
		if len(out.Candidates) != 0 {
			t.Fatalf("expected 0 candidates on ask, got %d", len(out.Candidates))
		}
	})

	t.Run("zero_matches_optional_one_binds_nil_and_continues", func(t *testing.T) {
		records = []map[string]any{}
		op := makeFindOp(&bizpack.SelectSpec{
			From:        "search",
			Cardinality: "optional_one",
			OnEmpty:     "ask:keyword",
			OnAmbiguous: "disambiguate:product_id",
		})
		out, err := RunPrepare(ctx, pack, exec, eval, principal, op, map[string]any{"keyword": "可选"}, nil)
		if err != nil {
			t.Fatalf("RunPrepare unexpected error: %v", err)
		}
		if out.Status != PrepareStatusReady {
			t.Fatalf("Status = %q, want %q", out.Status, PrepareStatusReady)
		}
		if val, exists := out.Vars["picked"]; !exists || val != nil {
			t.Fatalf("Vars[picked] = (%v, %v), want (nil, true)", val, exists)
		}
		if out.Vars["base_price"] != "" {
			t.Fatalf("Vars[base_price] = %v, want empty string", out.Vars["base_price"])
		}
	})

	t.Run("many_matches_disambiguates_and_never_picks_first", func(t *testing.T) {
		records = []map[string]any{
			{
				"prod_id":  "10001",
				"spu_cd":   "SPU-A",
				"prod_nm":  "春季连衣裙",
				"sale_sts": 1,
				"min_prc":  19900,
				"cost_prc": 5000,
				"cat_nm":   "女装/连衣裙",
			},
			{
				"prod_id":  "10002",
				"spu_cd":   "SPU-B",
				"prod_nm":  "春季连衣裙",
				"sale_sts": 0,
				"min_prc":  29900,
				"cost_prc": 8000,
				"cat_nm":   "童装/连衣裙",
			},
		}
		op := makeFindOp(&bizpack.SelectSpec{
			From:        "search",
			Cardinality: "one",
			OnEmpty:     "ask:keyword",
			OnAmbiguous: "disambiguate:product_id:找到多个同名商品，请选择目标商品",
		})
		out, err := RunPrepare(ctx, pack, exec, eval, principal, op, map[string]any{"keyword": "春季连衣裙"}, nil)
		if err != nil {
			t.Fatalf("RunPrepare unexpected error: %v", err)
		}
		if out.Status != PrepareStatusDisambiguate {
			t.Fatalf("Status = %q, want %q", out.Status, PrepareStatusDisambiguate)
		}
		if out.AskField != "product_id" {
			t.Fatalf("AskField = %q, want product_id", out.AskField)
		}
		if !strings.Contains(out.AskHint, "请选择") {
			t.Fatalf("AskHint = %q, want disambiguation hint", out.AskHint)
		}
		if len(out.Candidates) != 2 {
			t.Fatalf("len(Candidates) = %d, want 2", len(out.Candidates))
		}
		if _, exists := out.Vars["picked"]; exists {
			t.Fatalf("must NOT bind Vars[picked] when ambiguous")
		}
		c0 := out.Candidates[0]
		if c0.Key != "10001" || c0.Display != "春季连衣裙" {
			t.Fatalf("candidate[0] key/display = (%q, %q), want (10001, 春季连衣裙)", c0.Key, c0.Display)
		}
		// disambiguate_by: [spu_code, status, price, category_name]
		if c0.Columns["spu_code"] != "SPU-A" || c0.Columns["status"] != "on_sale" || c0.Columns["price"] != "199.00" || c0.Columns["category_name"] != "女装/连衣裙" {
			t.Fatalf("candidate[0] columns = %+v", c0.Columns)
		}
		if _, leaked := c0.Columns["cost_price"]; leaked {
			t.Fatalf("confidential cost_price must not appear in disambiguate columns")
		}
		c1 := out.Candidates[1]
		if c1.Key != "10002" || c1.Columns["spu_code"] != "SPU-B" || c1.Columns["status"] != "off_sale" || c1.Columns["price"] != "299.00" {
			t.Fatalf("candidate[1] unexpected: %+v", c1)
		}
	})

	t.Run("one_match_binds_frozen_object_and_runs_let", func(t *testing.T) {
		records = []map[string]any{
			{
				"prod_id":  "10001",
				"spu_cd":   "SPU-A",
				"prod_nm":  "春季连衣裙",
				"sale_sts": 1,
				"min_prc":  19900,
				"cat_nm":   "女装/连衣裙",
			},
		}
		op := makeFindOp(&bizpack.SelectSpec{
			From:        "search",
			Cardinality: "one",
			OnEmpty:     "ask:keyword",
			OnAmbiguous: "disambiguate:product_id",
		})
		out, err := RunPrepare(ctx, pack, exec, eval, principal, op, map[string]any{"keyword": "SPU-A"}, nil)
		if err != nil {
			t.Fatalf("RunPrepare unexpected error: %v", err)
		}
		if out.Status != PrepareStatusReady {
			t.Fatalf("Status = %q, want %q", out.Status, PrepareStatusReady)
		}
		picked, ok := out.Vars["picked"].(map[string]any)
		if !ok || picked["id"] != "10001" || picked["price"] != "199.00" {
			t.Fatalf("Vars[picked] = %#v", out.Vars["picked"])
		}
		if out.Vars["base_price"] != "199.00" {
			t.Fatalf("Vars[base_price] = %v, want 199.00", out.Vars["base_price"])
		}
	})

	t.Run("select_where_filters_to_single_match", func(t *testing.T) {
		records = []map[string]any{
			{"prod_id": "10001", "spu_cd": "SPU-A", "prod_nm": "春季连衣裙", "sale_sts": 1, "min_prc": 19900},
			{"prod_id": "10002", "spu_cd": "SPU-B", "prod_nm": "春季连衣裙", "sale_sts": 0, "min_prc": 29900},
		}
		op := makeFindOp(&bizpack.SelectSpec{
			From:        "search",
			Where:       "item.status == 'on_sale'",
			Cardinality: "one",
			OnEmpty:     "ask:keyword",
			OnAmbiguous: "disambiguate:product_id",
		})
		out, err := RunPrepare(ctx, pack, exec, eval, principal, op, map[string]any{"keyword": "春季连衣裙"}, nil)
		if err != nil {
			t.Fatalf("RunPrepare unexpected error: %v", err)
		}
		if out.Status != PrepareStatusReady {
			t.Fatalf("Status = %q, want %q", out.Status, PrepareStatusReady)
		}
		picked := out.Vars["picked"].(map[string]any)
		if picked["id"] != "10001" {
			t.Fatalf("picked id = %v, want 10001", picked["id"])
		}
	})

	t.Run("rejects_non_read_request_fail_closed", func(t *testing.T) {
		beforeHits := hits.Load()
		badOp := &bizpack.Operation{
			ID: "mall.product.bad_prepare",
			Prepare: &bizpack.PrepareSpec{
				Steps: []bizpack.PrepareStep{
					{ID: "illegal_write", Call: "mall.product.save_full"},
				},
			},
		}
		_, err := RunPrepare(ctx, pack, exec, eval, principal, badOp, map[string]any{}, nil)
		if err == nil {
			t.Fatalf("expected error when prepare step calls non-read request")
		}
		if hits.Load() != beforeHits {
			t.Fatalf("non-read request must never hit upstream HTTP, hits increased from %d to %d", beforeHits, hits.Load())
		}
	})
}

func TestPrepareSkipsWhenPendingUpstream(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"prod_id":"1001","prod_nm":"连衣裙","min_prc":19900,"sale_sts":1,"detail_html":"<p>50kb</p>","ver":3}}`))
	}))
	defer srv.Close()

	pack := cloneKpMallPack(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	exec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         srv.URL,
		AllowPrivateNet: true,
	}, eval)
	if err != nil {
		t.Fatalf("NewRequestExecutor: %v", err)
	}

	var setLevelPriceOp *bizpack.Operation
	for i := range pack.Operations {
		if pack.Operations[i].ID == "mall.product.set_level_price" {
			setLevelPriceOp = &pack.Operations[i]
			break
		}
	}
	if setLevelPriceOp == nil {
		t.Fatalf("mall.product.set_level_price not found in kp-mall")
	}

	// Scenario 2: product_id is "$pending" -> prepare.when is false -> skip HTTP calls, return ready.
	outPending, err := RunPrepare(ctx, pack, exec, eval, principal, setLevelPriceOp, map[string]any{"product_id": "$pending"}, &SessionContext{})
	if err != nil {
		t.Fatalf("RunPrepare($pending) unexpected error: %v", err)
	}
	if outPending.Status != PrepareStatusReady {
		t.Fatalf("Status = %q, want %q", outPending.Status, PrepareStatusReady)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP hits when prepare.when is false, got %d", hits.Load())
	}
	if outPending.Steps == nil || outPending.RawSteps == nil || outPending.Vars == nil {
		t.Fatalf("expected initialized non-nil maps on skipped prepare outcome")
	}

	// Scenario 1: product_id is concrete "1001" -> executes raw_detail and preserves keep_raw.
	outReal, err := RunPrepare(ctx, pack, exec, eval, principal, setLevelPriceOp, map[string]any{"product_id": "1001"}, &SessionContext{})
	if err != nil {
		t.Fatalf("RunPrepare(1001) unexpected error: %v", err)
	}
	if outReal.Status != PrepareStatusReady {
		t.Fatalf("Status = %q, want %q", outReal.Status, PrepareStatusReady)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit for concrete product_id, got %d", hits.Load())
	}
	prodStep, ok := outReal.Steps["product"].(map[string]any)
	if !ok || prodStep["price"] != "199.00" || prodStep["id"] != "1001" {
		t.Fatalf("Steps[product] = %#v", outReal.Steps["product"])
	}
	rawStep := outReal.RawSteps["product"]
	if rawStep == nil || rawStep["detail_html"] != "<p>50kb</p>" || rawStep["min_prc"] != int64(19900) {
		t.Fatalf("RawSteps[product] = %#v", rawStep)
	}

	// Nil prepare returns ready with initialized maps.
	noPrepOp := &bizpack.Operation{ID: "mall.product.no_prep"}
	outNoPrep, err := RunPrepare(ctx, pack, exec, eval, principal, noPrepOp, nil, nil)
	if err != nil {
		t.Fatalf("RunPrepare(nil prepare) error: %v", err)
	}
	if outNoPrep.Status != PrepareStatusReady || outNoPrep.Steps == nil || outNoPrep.RawSteps == nil || outNoPrep.Vars == nil {
		t.Fatalf("unexpected nil prepare outcome: %+v", outNoPrep)
	}
}

func TestEvaluateRecommendationsFiltersPermissionAndWhen(t *testing.T) {
	ctx := context.Background()
	pack := cloneKpMallPack(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}

	op := &bizpack.Operation{
		ID: "mall.product.create_basic",
		Recommend: []bizpack.RecommendItem{
			{ID: "rec_z_prio2", Priority: 2, Reason: "后排标签推荐", Op: "mall.product.set_tags"},
			{ID: "rec_a_prio2", Priority: 2, When: "output.price != '0.00'", Reason: "同优先级按ID升序", Op: "mall.product.set_tags"},
			{ID: "rec_hidden_perm", Priority: 0, Reason: "无权限不可推荐", Op: "mall.product.delete"},
			{ID: "rec_when_false", Priority: 1, When: "output.status == 'off_sale'", Reason: "条件不满足", Op: "mall.product.set_tags"},
			{ID: "rec_when_err", Priority: 1, When: "nonexistent_var.foo == 1", Reason: "坏表达式默认拒绝", Op: "mall.product.set_tags"},
			{ID: "rec_level_price", Priority: 1, When: "decimal(output.price) > decimal('0.00')", Reason: "可继续配置会员等级价格", Op: "mall.product.set_level_price"},
		},
	}

	visible := map[string]bool{
		"mall.product.set_level_price": true,
		"mall.product.set_tags":        true,
		// mall.product.delete intentionally omitted (no permission)
	}
	vars := map[string]any{
		"output": map[string]any{
			"product_id": "1001",
			"price":      "199.00",
			"status":     "on_sale",
		},
	}

	recs := EvaluateRecommendations(ctx, pack, eval, op, visible, vars)
	if len(recs) != 3 {
		t.Fatalf("len(recs) = %d, want 3; got %+v", len(recs), recs)
	}
	wantIDs := []string{"rec_level_price", "rec_a_prio2", "rec_z_prio2"}
	for i, wantID := range wantIDs {
		if recs[i].ID != wantID {
			t.Fatalf("recs[%d].ID = %q, want %q (all=%+v)", i, recs[i].ID, wantID, recs)
		}
	}
	if recs[0].OpID != "mall.product.set_level_price" || recs[0].Priority != 1 || recs[0].Reason != "可继续配置会员等级价格" {
		t.Fatalf("recs[0] unexpected: %+v", recs[0])
	}

	// Empty visibleOpIDs returns empty slice.
	if empty := EvaluateRecommendations(ctx, pack, eval, op, map[string]bool{}, vars); len(empty) != 0 {
		t.Fatalf("expected 0 recommendations when nothing is visible, got %+v", empty)
	}
}
