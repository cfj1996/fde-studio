package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

type staticKillSwitch struct {
	mode   KillSwitchMode
	byOpID map[string]KillSwitchMode
}

func (s *staticKillSwitch) Check(_ context.Context, _, _, opID string) KillSwitchMode {
	if s == nil {
		return KillSwitchNone
	}
	if m, ok := s.byOpID[opID]; ok {
		return m
	}
	return s.mode
}

func mustLoadKpMallPack(t *testing.T) (*bizpack.Pack, bizpack.Digests) {
	t.Helper()
	p, err := bizpack.LoadDir(os.DirFS("../bizpack/testdata/kp-mall"))
	if err != nil {
		t.Fatalf("LoadDir(kp-mall) failed: %v", err)
	}
	d, err := bizpack.ComputeDigests(p)
	if err != nil {
		t.Fatalf("ComputeDigests(kp-mall) failed: %v", err)
	}
	return p, d
}

func TestRuntimeConfigDefaults(t *testing.T) {
	cfg := (RuntimeConfig{}).withDefaults()
	if cfg.CELTimeout != 50*time.Millisecond {
		t.Fatalf("CELTimeout = %v, want 50ms", cfg.CELTimeout)
	}
	if cfg.CELCostLimit != 100000 {
		t.Fatalf("CELCostLimit = %d, want 100000", cfg.CELCostLimit)
	}
	if cfg.HTTPTimeout != 15*time.Second {
		t.Fatalf("HTTPTimeout = %v, want 15s", cfg.HTTPTimeout)
	}
	if cfg.DriftTripThreshold != 3 {
		t.Fatalf("DriftTripThreshold = %d, want 3", cfg.DriftTripThreshold)
	}
	if cfg.Now == nil || cfg.Now().IsZero() {
		t.Fatalf("Now must default to non-nil clock")
	}
}

func TestCELEvaluatorTimeoutCostAndCache(t *testing.T) {
	pack, _ := mustLoadKpMallPack(t)
	ctx := context.Background()

	t.Run("nil_pack_returns_error", func(t *testing.T) {
		ev, err := NewCELEvaluator(nil, 50*time.Millisecond, 100000)
		if err == nil || ev != nil {
			t.Fatalf("NewCELEvaluator(nil) = (%v, %v), want (nil, error)", ev, err)
		}
	})

	t.Run("exact_decimal_and_bool_check", func(t *testing.T) {
		ev, err := NewCELEvaluator(pack, 50*time.Millisecond, 100000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}

		ok, err := ev.EvalBool(ctx, `decimal('99.00') <= decimal('199.00')`, nil)
		if err != nil || !ok {
			t.Fatalf("99.00 <= 199.00 = (%v, %v), want (true, nil)", ok, err)
		}

		ok, err = ev.EvalBool(ctx, `decimal('200.00') <= decimal('199.00')`, nil)
		if err != nil || ok {
			t.Fatalf("200.00 <= 199.00 = (%v, %v), want (false, nil)", ok, err)
		}

		val, err := ev.Eval(ctx, `decimal('199.95')`, nil)
		if err != nil {
			t.Fatalf("Eval(decimal) failed: %v", err)
		}
		dec, okDec := val.(bizpack.Decimal)
		if !okDec || dec.String() != "199.95" {
			t.Fatalf("Eval(decimal('199.95')) = (%T, %v), want bizpack.Decimal(199.95)", val, val)
		}

		if _, err := ev.EvalBool(ctx, `1 + 2`, nil); err == nil {
			t.Fatalf("EvalBool on non-bool expression expected error, got nil")
		}
	})

	t.Run("dual_source_rule_draft_and_prepare", func(t *testing.T) {
		ev, err := NewCELEvaluator(pack, 50*time.Millisecond, 100000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}

		dualExpr := `has(draft.basic.price) ? draft.basic.price : prepare.product.price`

		v1, err := ev.Eval(ctx, dualExpr, map[string]any{
			"draft":   map[string]any{"basic": map[string]any{"price": "88.00"}},
			"prepare": map[string]any{"product": map[string]any{"price": "199.00"}},
		})
		if err != nil || v1 != "88.00" {
			t.Fatalf("dual source with draft = (%v, %v), want (88.00, nil)", v1, err)
		}

		v2, err := ev.Eval(ctx, dualExpr, map[string]any{
			"draft":   map[string]any{},
			"prepare": map[string]any{"product": map[string]any{"price": "199.00"}},
		})
		if err != nil || v2 != "199.00" {
			t.Fatalf("dual source fallback to prepare = (%v, %v), want (199.00, nil)", v2, err)
		}

		ruleExpr := `input.items.all(it, decimal(it.price) <= decimal(has(draft.basic.price) ? draft.basic.price : prepare.product.price))`
		pass, err := ev.EvalBool(ctx, ruleExpr, map[string]any{
			"input":   map[string]any{"items": []any{map[string]any{"level": "vip", "price": "99.00"}}},
			"draft":   map[string]any{"basic": map[string]any{"price": "199.00"}},
			"prepare": map[string]any{},
		})
		if err != nil || !pass {
			t.Fatalf("dual rule pass = (%v, %v), want (true, nil)", pass, err)
		}

		fail, err := ev.EvalBool(ctx, ruleExpr, map[string]any{
			"input":   map[string]any{"items": []any{map[string]any{"level": "vip", "price": "250.00"}}},
			"draft":   map[string]any{"basic": map[string]any{"price": "199.00"}},
			"prepare": map[string]any{},
		})
		if err != nil || fail {
			t.Fatalf("dual rule fail = (%v, %v), want (false, nil)", fail, err)
		}
	})

	t.Run("cost_limit_and_canceled_context", func(t *testing.T) {
		lowCostEval, err := NewCELEvaluator(pack, 50*time.Millisecond, 10)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}

		_, err = lowCostEval.Eval(ctx, `[1,2,3,4,5,6,7,8,9,10].filter(x, x > 0).map(x, x * 2)`, nil)
		if err == nil {
			t.Fatalf("expected cost limit error for comprehension with costLimit=10, got nil")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "cost") {
			t.Fatalf("expected cost limit error message, got: %v", err)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = lowCostEval.Eval(canceledCtx, `1 + 1`, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Eval with canceled ctx = %v, want context.Canceled", err)
		}
	})

	t.Run("lru_cache_bound_and_concurrent_race", func(t *testing.T) {
		const cacheCap = 8
		ev, err := NewCELEvaluatorWithCacheSize(pack, 100*time.Millisecond, 100000, cacheCap)
		if err != nil {
			t.Fatalf("NewCELEvaluatorWithCacheSize failed: %v", err)
		}

		for i := 0; i < 32; i++ {
			expr := fmt.Sprintf("x + %d", i)
			got, err := ev.Eval(ctx, expr, map[string]any{"x": int64(10)})
			if err != nil {
				t.Fatalf("Eval(%q) failed: %v", expr, err)
			}
			if got != int64(10+i) {
				t.Fatalf("Eval(%q) = %v, want %d", expr, got, 10+i)
			}
			if ev.CacheLen() > cacheCap {
				t.Fatalf("CacheLen() = %d exceeds cap %d", ev.CacheLen(), cacheCap)
			}
		}
		if ev.CacheLen() != cacheCap {
			t.Fatalf("CacheLen() = %d, want %d", ev.CacheLen(), cacheCap)
		}

		var wg sync.WaitGroup
		errCh := make(chan error, 16*30)
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				for i := 0; i < 30; i++ {
					expr := fmt.Sprintf("a + b + %d", (gid+i)%12)
					val, err := ev.Eval(ctx, expr, map[string]any{
						"a": int64(gid),
						"b": int64(i),
					})
					if err != nil {
						errCh <- err
						return
					}
					want := int64(gid + i + (gid+i)%12)
					if val != want {
						errCh <- fmt.Errorf("got %v, want %d", val, want)
						return
					}
				}
			}(g)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent Eval error: %v", err)
		}
		if ev.CacheLen() > cacheCap {
			t.Fatalf("concurrent CacheLen() = %d exceeds cap %d", ev.CacheLen(), cacheCap)
		}
	})

	t.Run("shared_macro_expansion", func(t *testing.T) {
		ev, err := NewCELEvaluator(pack, 50*time.Millisecond, 100000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}

		vars := map[string]any{
			"skus": []any{
				map[string]any{"id": "sku-1", "name": "红色L"},
				map[string]any{"id": "sku-2", "name": "蓝色M"},
			},
		}
		got, err := ev.Eval(ctx, `mall.match_sku_by_name(skus, '红色L')`, vars)
		if err != nil {
			t.Fatalf("Eval(mall.match_sku_by_name) failed: %v", err)
		}
		want := []any{map[string]any{"id": "sku-1", "name": "红色L"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("macro eval got %#v, want %#v", got, want)
		}
	})
}

func TestCatalogPermissionAndKillSwitchPruning(t *testing.T) {
	pack, digests := mustLoadKpMallPack(t)

	// Extend pack copy with read-only, compose write, internal_only, no-perm, and cycle compose ops.
	extPack := *pack
	extPack.Operations = append([]bizpack.Operation(nil), pack.Operations...)
	extPack.Operations = append(extPack.Operations,
		bizpack.Operation{
			ID:             "mall.product.get_detail",
			Object:         "mall.product",
			Role:           "get",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "查看商品详情",
			WhenToUse:      "查询单个商品的基础信息与价格",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:read"}},
		},
		bizpack.Operation{
			ID:             "mall.product.create_and_price",
			Object:         "mall.product",
			Role:           "compose",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "新建商品并配置等级价",
			WhenToUse:      "一步创建商品并设置会员等级价格",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:create"}},
			Compose: []bizpack.ComposeStep{
				{ID: "s1", Op: "mall.product.create_basic"},
				{ID: "s2", Op: "mall.product.set_level_price"},
			},
		},
		bizpack.Operation{
			ID:             "mall.product.internal_sync",
			Object:         "mall.product",
			Role:           "action",
			Domain:         "product",
			Exposure:       "internal_only",
			Title:          "内部同步任务",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:create"}},
		},
		bizpack.Operation{
			ID:       "mall.product.no_perm",
			Object:   "mall.product",
			Role:     "get",
			Domain:   "product",
			Exposure: "primary",
			Title:    "未声明权限操作",
		},
		bizpack.Operation{
			ID:             "mall.product.cycle_a",
			Object:         "mall.product",
			Role:           "compose",
			Domain:         "product",
			Exposure:       "on_demand",
			Title:          "环路A",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"cycle:a"}},
			Compose:        []bizpack.ComposeStep{{ID: "next", Op: "mall.product.cycle_b"}},
		},
		bizpack.Operation{
			ID:             "mall.product.cycle_b",
			Object:         "mall.product",
			Role:           "compose",
			Domain:         "product",
			Exposure:       "on_demand",
			Title:          "环路B",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"cycle:b"}},
			Compose:        []bizpack.ComposeStep{{ID: "back", Op: "mall.product.cycle_a"}},
		},
	)

	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}
	allPerms := []string{"product:create", "price:set", "product:edit", "product:read", "cycle:a", "cycle:b"}

	ks := &staticKillSwitch{}
	cat := NewCatalog(&extPack, digests, ks)

	if cat.Pack() != &extPack {
		t.Fatalf("Pack() mismatch")
	}
	if cat.Digests().BundleDigest != digests.BundleDigest {
		t.Fatalf("Digests() mismatch")
	}
	if !cat.IsWrite("mall.product.create_basic") || !cat.IsWrite("mall.product.create_and_price") {
		t.Fatalf("expected direct and composed write ops to be classified as write")
	}
	if cat.IsWrite("mall.product.get_detail") || cat.IsWrite("mall.product.cycle_a") {
		t.Fatalf("expected read-only ops not to be classified as write")
	}

	// 1. Only ["product:create"] -> only create_basic (not set_level_price, not set_tags, not compose needing price:set, not internal_only, not no_perm).
	visCreate := cat.VisibleOperations(ctx, principal, []string{"product:create"})
	gotIDs := summaryIDs(visCreate)
	wantIDs := []string{"mall.product.create_basic"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("VisibleOperations([product:create]) = %v, want %v", gotIDs, wantIDs)
	}

	// 2. Holding ["price:set", "product:edit"] -> set_level_price and set_tags (sorted by ID).
	visEdit := cat.VisibleOperations(ctx, principal, []string{"price:set", "product:edit"})
	gotEdit := summaryIDs(visEdit)
	wantEdit := []string{"mall.product.set_level_price", "mall.product.set_tags"}
	if !reflect.DeepEqual(gotEdit, wantEdit) {
		t.Fatalf("VisibleOperations([price:set, product:edit]) = %v, want %v", gotEdit, wantEdit)
	}

	// 3. Compose requires union of all child permission keys.
	if cat.CanExecute(ctx, principal, []string{"product:create"}, "mall.product.create_and_price") {
		t.Fatalf("compose op must be denied when child permission price:set is missing")
	}
	if !cat.CanExecute(ctx, principal, []string{"product:create", "price:set"}, "mall.product.create_and_price") {
		t.Fatalf("compose op must be allowed when union [product:create, price:set] is held")
	}
	// Cycle compose requires union of cycle:a and cycle:b without infinite recursion.
	if cat.CanExecute(ctx, principal, []string{"cycle:a"}, "mall.product.cycle_a") {
		t.Fatalf("cycle compose op must require cycle:b too")
	}
	if !cat.CanExecute(ctx, principal, []string{"cycle:a", "cycle:b"}, "mall.product.cycle_a") {
		t.Fatalf("cycle compose op must succeed when both cycle:a and cycle:b are held")
	}

	// 4. internal_only & missing permission_keys are NEVER visible or executable even with all permissions.
	visAll := cat.VisibleOperations(ctx, principal, allPerms)
	if !sort.StringsAreSorted(summaryIDs(visAll)) {
		t.Fatalf("VisibleOperations not sorted by ID: %v", summaryIDs(visAll))
	}
	for _, s := range visAll {
		if s.ID == "mall.product.internal_sync" {
			t.Fatalf("internal_only op leaked into VisibleOperations")
		}
		if s.ID == "mall.product.no_perm" {
			t.Fatalf("op without permission_keys leaked into VisibleOperations")
		}
	}
	if cat.CanExecute(ctx, principal, allPerms, "mall.product.internal_sync") {
		t.Fatalf("CanExecute must return false for internal_only op")
	}
	if cat.CanExecute(ctx, principal, allPerms, "mall.product.no_perm") {
		t.Fatalf("CanExecute must return false for op missing permission_keys")
	}
	if len(cat.Search(ctx, principal, allPerms, "", "内部同步", 10)) != 0 {
		t.Fatalf("internal_only op must never appear in Search")
	}

	// 5. Verify CanExecute matches VisibleOperations for every operation in pack.
	visSet := make(map[string]bool, len(visAll))
	for _, s := range visAll {
		visSet[s.ID] = true
	}
	for _, op := range extPack.Operations {
		if cat.CanExecute(ctx, principal, allPerms, op.ID) != visSet[op.ID] {
			t.Fatalf("CanExecute(%q) = %v, VisibleOperations presence = %v", op.ID, !visSet[op.ID], visSet[op.ID])
		}
	}

	// 6. KillSwitchReadOnly hides all write ops (including compose write), keeps read-only ops.
	ks.mode = KillSwitchReadOnly
	visRO := cat.VisibleOperations(ctx, principal, allPerms)
	gotRO := summaryIDs(visRO)
	wantRO := []string{"mall.product.cycle_a", "mall.product.cycle_b", "mall.product.get_detail"}
	if !reflect.DeepEqual(gotRO, wantRO) {
		t.Fatalf("KillSwitchReadOnly VisibleOperations = %v, want %v", gotRO, wantRO)
	}
	if cat.CanExecute(ctx, principal, allPerms, "mall.product.create_basic") ||
		cat.CanExecute(ctx, principal, allPerms, "mall.product.create_and_price") {
		t.Fatalf("KillSwitchReadOnly must deny direct and composed write ops")
	}
	if !cat.CanExecute(ctx, principal, allPerms, "mall.product.get_detail") {
		t.Fatalf("KillSwitchReadOnly must allow read-only op")
	}

	// 7. KillSwitchDisabled hides everything.
	ks.mode = KillSwitchDisabled
	if got := cat.VisibleOperations(ctx, principal, allPerms); len(got) != 0 {
		t.Fatalf("KillSwitchDisabled VisibleOperations = %v, want empty", summaryIDs(got))
	}
	if cat.CanExecute(ctx, principal, allPerms, "mall.product.get_detail") {
		t.Fatalf("KillSwitchDisabled must deny read-only op too")
	}
}

func TestCatalogProgressiveSearchAndMultiPackID(t *testing.T) {
	pack, digests := mustLoadKpMallPack(t)
	extPack := *pack
	extPack.Operations = append([]bizpack.Operation(nil), pack.Operations...)
	extPack.Operations = append(extPack.Operations,
		bizpack.Operation{
			ID:             "mall.product.update_basic",
			Object:         "mall.product",
			Role:           "update",
			Aspect:         "basic",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "修改商品基本信息",
			WhenToUse:      "修改商品名称、分类或商品原价",
			Intents:        &bizpack.IntentSpec{Phrases: []string{"改商品原价", "修改商品原价"}},
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:edit"}},
			Commit:         &bizpack.CommitSpec{Mode: "direct", Call: "mall.product.save_full"},
		},
		bizpack.Operation{
			ID:             "mall.order.list",
			Object:         "mall.order",
			Role:           "search",
			Domain:         "order",
			Exposure:       "primary",
			Title:          "查询订单列表",
			WhenToUse:      "按条件搜索订单记录",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"order:read"}},
		},
	)

	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}
	allPerms := []string{"product:create", "price:set", "product:edit", "order:read"}

	cat := NewCatalog(&extPack, digests, nil)

	// 1. Query "改VIP价" hits mall.product.set_level_price #1.
	resVIP := cat.Search(ctx, principal, allPerms, "product", "改VIP价", 5)
	if len(resVIP) == 0 || resVIP[0].ID != "mall.product.set_level_price" {
		t.Fatalf("Search('改VIP价') = %+v, want top hit mall.product.set_level_price", resVIP)
	}
	if resVIP[0].PackID != "kp-mall" || !resVIP[0].IsWrite {
		t.Fatalf("Search result metadata mismatch: PackID=%q IsWrite=%v", resVIP[0].PackID, resVIP[0].IsWrite)
	}

	// 2. Query "改商品原价" hits NotFor on set_level_price -> update_basic ranks #1, set_level_price not prioritized.
	resBasePrice := cat.Search(ctx, principal, allPerms, "product", "改商品原价", 5)
	if len(resBasePrice) == 0 || resBasePrice[0].ID != "mall.product.update_basic" {
		t.Fatalf("Search('改商品原价') = %+v, want top hit mall.product.update_basic", resBasePrice)
	}
	for _, item := range resBasePrice {
		if item.ID == "mall.product.set_level_price" {
			t.Fatalf("Search('改商品原价') should exclude/demote set_level_price matched by intents.not_for, got %+v", resBasePrice)
		}
	}

	// 3. Generic query "商品" must NOT be falsely penalized by not_for ["改商品原价"].
	resProduct := cat.Search(ctx, principal, allPerms, "product", "商品", 10)
	foundLevelPrice := false
	for _, item := range resProduct {
		if item.ID == "mall.product.set_level_price" {
			foundLevelPrice = true
			break
		}
	}
	if !foundLevelPrice {
		t.Fatalf("Search('商品') should still include mall.product.set_level_price, got %v", summaryIDs(resProduct))
	}

	// 4. Domain filter separates order from product.
	resOrder := cat.Search(ctx, principal, allPerms, "order", "", 5)
	if !reflect.DeepEqual(summaryIDs(resOrder), []string{"mall.order.list"}) {
		t.Fatalf("Search(domain=order) = %v, want [mall.order.list]", summaryIDs(resOrder))
	}
	if resOrder[0].IsWrite {
		t.Fatalf("mall.order.list should have IsWrite=false")
	}

	// 5. topK limits result count.
	resTop2 := cat.Search(ctx, principal, allPerms, "product", "商品", 2)
	if len(resTop2) != 2 {
		t.Fatalf("Search(topK=2) len = %d, want 2", len(resTop2))
	}
	for _, item := range resTop2 {
		if item.PackID != "kp-mall" {
			t.Fatalf("item PackID = %q, want kp-mall", item.PackID)
		}
	}

	// 5. NewCatalog(nil, ...) is safe and does not panic.
	nilCat := NewCatalog(nil, bizpack.Digests{}, nil)
	if got := nilCat.VisibleOperations(ctx, principal, allPerms); len(got) != 0 {
		t.Fatalf("nil catalog VisibleOperations = %v, want empty", got)
	}
	if got := nilCat.Search(ctx, principal, allPerms, "", "商品", 5); len(got) != 0 {
		t.Fatalf("nil catalog Search = %v, want empty", got)
	}
	if nilCat.CanExecute(ctx, principal, allPerms, "mall.product.create_basic") {
		t.Fatalf("nil catalog CanExecute should be false")
	}
	if op, ok := nilCat.Operation("mall.product.create_basic"); ok || op != nil {
		t.Fatalf("nil catalog Operation = (%v, %v), want (nil, false)", op, ok)
	}
	if nilCat.IsWrite("mall.product.create_basic") {
		t.Fatalf("nil catalog IsWrite should be false")
	}
	if nilCat.Pack() != nil {
		t.Fatalf("nil catalog Pack() should be nil")
	}
}

func summaryIDs(items []OperationSummary) []string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids
}

type badSizeLister struct{ traits.Lister }

func (badSizeLister) Size() ref.Val  { return types.Int(-1) }
func (badSizeLister) Type() ref.Type { return types.ListType }
func (badSizeLister) Value() any     { return nil }

type badSizeMapper struct{ traits.Mapper }

func (badSizeMapper) Size() ref.Val  { return types.Int(-2) }
func (badSizeMapper) Type() ref.Type { return types.MapType }
func (badSizeMapper) Value() any     { return nil }

var (
	_ traits.Lister = badSizeLister{}
	_ traits.Mapper = badSizeMapper{}
)

type spyKillSwitch struct {
	mode    KillSwitchMode
	byOpID  map[string]KillSwitchMode
	checked []string
}

func (s *spyKillSwitch) Check(_ context.Context, _, _, opID string) KillSwitchMode {
	s.checked = append(s.checked, opID)
	if m, ok := s.byOpID[opID]; ok {
		return m
	}
	return s.mode
}

func TestCELEvaluatorEdgeCasesAndRealTimeout(t *testing.T) {
	pack, _ := mustLoadKpMallPack(t)
	ctx := context.Background()

	t.Run("empty_whitespace_oversized_and_reserved_idents", func(t *testing.T) {
		ev, err := NewCELEvaluator(pack, 50*time.Millisecond, 100000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}
		for _, expr := range []string{"", "   \t\n  "} {
			if _, err := ev.Eval(ctx, expr, nil); err == nil {
				t.Fatalf("Eval(%q) expected error, got nil", expr)
			}
		}
		oversized := strings.Repeat("1+", bizpack.MaxExprBytes) + "1"
		if _, err := ev.Eval(ctx, oversized, nil); err == nil {
			t.Fatalf("Eval(oversized) expected error, got nil")
		}

		// CEL reserved words in vars map must not break compilation.
		got, err := ev.Eval(ctx, `x + 1`, map[string]any{
			"x":     int64(41),
			"true":  "ignored",
			"false": "ignored",
			"null":  "ignored",
			"in":    "ignored",
		})
		if err != nil || got != int64(42) {
			t.Fatalf("Eval with reserved var keys = (%v, %v), want (42, nil)", got, err)
		}
	})

	t.Run("cache_key_uses_raw_expr_on_hot_path", func(t *testing.T) {
		ev, err := NewCELEvaluator(pack, 50*time.Millisecond, 100000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}
		raw := `mall.match_sku_by_name(skus, '红色L')`
		vars := map[string]any{
			"skus": []any{map[string]any{"id": "1", "name": "红色L"}},
		}
		if _, err := ev.Eval(ctx, raw, vars); err != nil {
			t.Fatalf("Eval(%q) failed: %v", raw, err)
		}
		wantKey := "skus\x00" + raw
		ev.mu.Lock()
		_, hasRawKey := ev.lruMap[wantKey]
		ev.mu.Unlock()
		if !hasRawKey {
			t.Fatalf("expected LRU cache to key by rawExpr %q to skip macro expansion on cache hit", wantKey)
		}
	})

	t.Run("cel_val_to_go_types_and_guards", func(t *testing.T) {
		ev, err := NewCELEvaluator(pack, 50*time.Millisecond, 100000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}

		if v, err := ev.Eval(ctx, `null`, nil); err != nil || v != nil {
			t.Fatalf("Eval(null) = (%v, %v), want (nil, nil)", v, err)
		}
		if v, err := ev.Eval(ctx, `b'abc'`, nil); err != nil || !reflect.DeepEqual(v, []byte("abc")) {
			t.Fatalf("Eval(b'abc') = (%#v, %v), want ([]byte(\"abc\"), nil)", v, err)
		}
		if v, err := ev.Eval(ctx, `uint(42)`, nil); err != nil || v != uint64(42) {
			t.Fatalf("Eval(uint(42)) = (%T %v, %v), want (uint64 42, nil)", v, v, err)
		}
		if v, err := ev.Eval(ctx, `3.5`, nil); err != nil || v != float64(3.5) {
			t.Fatalf("Eval(3.5) = (%T %v, %v), want (float64 3.5, nil)", v, v, err)
		}
		nested, err := ev.Eval(ctx, `{'items': [decimal('12.34')]}`, nil)
		if err != nil {
			t.Fatalf("Eval(nested decimal) failed: %v", err)
		}
		m, ok := nested.(map[string]any)
		if !ok {
			t.Fatalf("nested = %T, want map[string]any", nested)
		}
		items, ok := m["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("nested items = %#v", m["items"])
		}
		dec, ok := items[0].(bizpack.Decimal)
		if !ok || dec.String() != "12.34" {
			t.Fatalf("nested decimal = (%T %v), want bizpack.Decimal(12.34)", items[0], items[0])
		}

		if _, err := celValToGo(types.NewErr("boom_cel")); err == nil || !strings.Contains(err.Error(), "boom_cel") {
			t.Fatalf("celValToGo(Err) = %v, want error containing boom_cel", err)
		}
		if _, err := celValToGo(types.NewUnknown(1, nil)); err == nil {
			t.Fatalf("celValToGo(Unknown) expected error, got nil")
		}
		if _, err := celValToGo(badSizeLister{}); err == nil {
			t.Fatalf("celValToGo(negative size lister) expected error, got nil")
		}
		if _, err := celValToGo(badSizeMapper{}); err == nil {
			t.Fatalf("celValToGo(negative size mapper) expected error, got nil")
		}
	})

	t.Run("real_context_eval_timeout_and_parent_deadline", func(t *testing.T) {
		nums := make([]int64, 5000)
		for i := range nums {
			nums[i] = int64(i)
		}
		// High cost limit + ultra-short timeout forces real ContextEval wall-clock preemption.
		shortEval, err := NewCELEvaluator(pack, 10*time.Microsecond, 100_000_000)
		if err != nil {
			t.Fatalf("NewCELEvaluator failed: %v", err)
		}
		_, err = shortEval.Eval(ctx, `xs.filter(x, x >= 0).map(x, x * 2)`, map[string]any{"xs": nums})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("real ContextEval timeout err = %v, want context.DeadlineExceeded", err)
		}

		parentCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		_, err = shortEval.Eval(parentCtx, `1 + 1`, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("parent expired ctx err = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestCatalogFailClosedAndCanExecuteInternal(t *testing.T) {
	pack, digests := mustLoadKpMallPack(t)
	extPack := *pack
	extPack.Operations = append([]bizpack.Operation(nil), pack.Operations...)
	extPack.Operations = append(extPack.Operations,
		bizpack.Operation{
			ID:             "mall.product.any_of_op",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "多选权限操作",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"base:read"}, AnyOf: []string{"role:a", "role:b"}},
		},
		bizpack.Operation{
			ID:             "mall.product.blank_all_of",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "空白all_of",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"base:read", "   "}},
		},
		bizpack.Operation{
			ID:             "mall.product.blank_any_of",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "空白any_of",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"base:read"}, AnyOf: []string{"role:a", ""}},
		},
		bizpack.Operation{
			ID:             "mall.product.compose_unknown_child",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "引用未知子操作",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:create"}},
			Compose:        []bizpack.ComposeStep{{ID: "bad", Op: "mall.product.does_not_exist"}},
		},
		bizpack.Operation{
			ID:       "mall.product.child_no_perm",
			Domain:   "product",
			Exposure: "internal_only",
			Title:    "无权限子操作",
		},
		bizpack.Operation{
			ID:             "mall.product.compose_no_perm_child",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "引用无权限子操作",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:create"}},
			Compose:        []bizpack.ComposeStep{{ID: "noperm", Op: "mall.product.child_no_perm"}},
		},
		bizpack.Operation{
			ID:             "mall.product.internal_step",
			Domain:         "product",
			Exposure:       "internal_only",
			Title:          "内部写步骤",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"internal:run"}},
			Commit:         &bizpack.CommitSpec{Mode: "direct", Call: "mall.product.save_full"},
		},
		bizpack.Operation{
			ID:             "mall.product.compose_child_ks",
			Domain:         "product",
			Exposure:       "primary",
			Title:          "组合子操作熔断测试",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:create"}},
			Compose:        []bizpack.ComposeStep{{ID: "c1", Op: "mall.product.set_level_price"}},
		},
		bizpack.Operation{
			ID:             "mall.order.detail",
			Domain:         "order",
			Exposure:       "primary",
			Title:          "订单详情",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"order:read"}},
		},
	)

	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}
	allPerms := []string{"base:read", "role:a", "role:b", "product:create", "price:set", "product:edit", "internal:run", "order:read"}

	spy := &spyKillSwitch{byOpID: map[string]KillSwitchMode{}}
	cat := NewCatalog(&extPack, digests, spy)

	// 1. permission_keys.any_of checks.
	if cat.CanExecute(ctx, principal, []string{"base:read"}, "mall.product.any_of_op") {
		t.Fatalf("any_of_op should fail when no any_of key is held")
	}
	if !cat.CanExecute(ctx, principal, []string{"base:read", "role:a"}, "mall.product.any_of_op") {
		t.Fatalf("any_of_op should pass with role:a")
	}
	if !cat.CanExecute(ctx, principal, []string{"base:read", "role:b"}, "mall.product.any_of_op") {
		t.Fatalf("any_of_op should pass with role:b")
	}

	// 2. Blank permission keys and invalid compose children fail closed.
	for _, opID := range []string{
		"mall.product.blank_all_of",
		"mall.product.blank_any_of",
		"mall.product.compose_unknown_child",
		"mall.product.compose_no_perm_child",
	} {
		if cat.CanExecute(ctx, principal, allPerms, opID) {
			t.Fatalf("expected fail-closed false for %q", opID)
		}
	}

	// 3. CanExecuteInternal allows internal_only when authorized; CanExecute denies it.
	if cat.CanExecute(ctx, principal, allPerms, "mall.product.internal_step") {
		t.Fatalf("CanExecute must reject internal_only op")
	}
	if !cat.CanExecuteInternal(ctx, principal, []string{"internal:run"}, "mall.product.internal_step") {
		t.Fatalf("CanExecuteInternal must allow authorized internal_only op")
	}
	if cat.CanExecuteInternal(ctx, principal, []string{"product:create"}, "mall.product.internal_step") {
		t.Fatalf("CanExecuteInternal must reject internal_only op when permission is missing")
	}
	spy.byOpID["mall.product.internal_step"] = KillSwitchReadOnly
	if cat.CanExecuteInternal(ctx, principal, allPerms, "mall.product.internal_step") {
		t.Fatalf("CanExecuteInternal must respect KillSwitchReadOnly on write internal_only op")
	}
	delete(spy.byOpID, "mall.product.internal_step")

	// 4. Individual kill switch on compose child blocks parent compose op.
	if !cat.CanExecute(ctx, principal, allPerms, "mall.product.compose_child_ks") {
		t.Fatalf("compose_child_ks should be allowed before child kill switch")
	}
	spy.byOpID["mall.product.set_level_price"] = KillSwitchDisabled
	if cat.CanExecute(ctx, principal, allPerms, "mall.product.compose_child_ks") {
		t.Fatalf("compose_child_ks must be blocked when child op is individually disabled")
	}
	delete(spy.byOpID, "mall.product.set_level_price")

	// 5. Unknown non-empty KillSwitchMode fails closed.
	spy.mode = KillSwitchMode("maintenance")
	if cat.CanExecute(ctx, principal, allPerms, "mall.order.detail") {
		t.Fatalf("unknown non-empty KillSwitchMode must fail closed")
	}
	spy.mode = KillSwitchNone

	// 6. Search pre-filters domain before calling KillSwitch.Check.
	spy.checked = nil
	orderRes := cat.Search(ctx, principal, allPerms, "order", "", 10)
	if !reflect.DeepEqual(summaryIDs(orderRes), []string{"mall.order.detail"}) {
		t.Fatalf("Search(domain=order) = %v, want [mall.order.detail]", summaryIDs(orderRes))
	}
	for _, opID := range spy.checked {
		if opID != "mall.order.detail" {
			t.Fatalf("Search(domain=order) queried KillSwitch for non-order op %q", opID)
		}
	}
}

