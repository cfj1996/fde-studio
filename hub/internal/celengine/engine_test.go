package celengine

import (
	"sync"
	"testing"
)

func TestCompile_StaticTypeCheckRejectsInvalidExpr(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	cases := []struct {
		name string
		expr string
		kind OutputKind
	}{
		{"empty_expr", "", KindAny},
		{"syntax_error", "draft.price >=", KindBool},
		{"string_when_bool_expected", `"not-a-bool"`, KindBool},
		{"int_when_bool_expected", `1 + 2`, KindBool},
		{"bool_when_string_expected", `true`, KindString},
		{"int_when_string_expected", `42`, KindString},
		{"undeclared_variable", `unknown_var.foo == 1`, KindBool},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := eng.Compile(tc.expr, tc.kind)
			if err == nil {
				t.Fatalf("expected compile error for %q (%v), got nil", tc.expr, tc.kind)
			}
		})
	}
}

func TestEval_DataTransformAndFilter(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	prog, err := eng.Compile(
		`steps.skus.filter(s, s.active == true).map(s, {"sku_id": s.id, "margin": (double(s.sale_price) - double(s.cost_price)) / double(s.sale_price)})`,
		KindAny,
	)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	res, err := prog.Eval(EvalContext{
		Steps: map[string]any{
			"skus": []any{
				map[string]any{"id": "SKU-1", "active": true, "sale_price": 100.0, "cost_price": 60.0},
				map[string]any{"id": "SKU-2", "active": false, "sale_price": 200.0, "cost_price": 100.0},
				map[string]any{"id": "SKU-3", "active": true, "sale_price": 80.0, "cost_price": 40.0},
			},
		},
	})
	if err != nil {
		t.Fatalf("Eval() error = %v", err)
	}

	items, ok := res.([]any)
	if !ok {
		t.Fatalf("expected []any, got %T (%v)", res, res)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 active skus, got %d", len(items))
	}

	first, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any element, got %T", items[0])
	}
	if first["sku_id"] != "SKU-1" {
		t.Fatalf("expected SKU-1, got %v", first["sku_id"])
	}
	margin, ok := first["margin"].(float64)
	if !ok || margin < 0.399 || margin > 0.401 {
		t.Fatalf("expected margin ~0.4, got %v (%T)", first["margin"], first["margin"])
	}
}

func TestEvalBool_DeterministicBusinessHardGuardrail(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	prog, err := eng.Compile(
		`draft.items.all(i, double(i.sale_price) >= double(i.cost_price) * 0.8) && size(draft.items) <= 20`,
		KindBool,
	)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	blocked, err := prog.EvalBool(EvalContext{
		Draft: map[string]any{
			"items": []any{
				map[string]any{"sku_id": "A", "sale_price": 90.0, "cost_price": 100.0},
				map[string]any{"sku_id": "B", "sale_price": 59.9, "cost_price": 400.0},
			},
		},
	})
	if err != nil {
		t.Fatalf("EvalBool() error = %v", err)
	}
	if blocked {
		t.Fatalf("expected guardrail to return false when sale_price < cost_price * 0.8")
	}

	passed, err := prog.EvalBool(EvalContext{
		Draft: map[string]any{
			"items": []any{
				map[string]any{"sku_id": "A", "sale_price": 90.0, "cost_price": 100.0},
				map[string]any{"sku_id": "B", "sale_price": 320.0, "cost_price": 400.0},
			},
		},
	})
	if err != nil {
		t.Fatalf("EvalBool() error = %v", err)
	}
	if !passed {
		t.Fatalf("expected guardrail to pass when all items >= 0.8 * cost_price")
	}
}

func TestEval_ApprovalRouting(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	prog, err := eng.Compile(
		`double(draft.discount) < 0.75 ? "ROUTE_FINANCE_MANAGER" : "SELF_CONFIRM"`,
		KindString,
	)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	route1, err := prog.EvalString(EvalContext{Draft: map[string]any{"discount": 0.70}})
	if err != nil {
		t.Fatalf("EvalString() error = %v", err)
	}
	if route1 != "ROUTE_FINANCE_MANAGER" {
		t.Fatalf("expected ROUTE_FINANCE_MANAGER, got %q", route1)
	}

	route2, err := prog.EvalString(EvalContext{Draft: map[string]any{"discount": 0.85}})
	if err != nil {
		t.Fatalf("EvalString() error = %v", err)
	}
	if route2 != "SELF_CONFIRM" {
		t.Fatalf("expected SELF_CONFIRM, got %q", route2)
	}
}

func TestApplyDLP_MasksSensitiveFieldsForExternalHost(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	rules := []DLPRule{
		{
			ID:        "mask-buyer-phone",
			Condition: `host.trust_tier == "EXTERNAL"`,
			Path:      "buyer_phone",
			Action:    "mask",
		},
		{
			ID:        "omit-cost-price",
			Condition: `host.trust_tier == "EXTERNAL"`,
			Path:      "cost_price",
			Action:    "omit",
		},
		{
			ID:        "omit-nested-item-cost",
			Condition: `host.trust_tier == "EXTERNAL"`,
			Path:      "items.*.cost_price",
			Action:    "omit",
		},
	}

	orig := map[string]any{
		"order_id":    "ORD-1001",
		"buyer_phone": "13800138000",
		"cost_price":  120.5,
		"items": []any{
			map[string]any{"sku": "S1", "sale_price": 199.0, "cost_price": 80.0},
			map[string]any{"sku": "S2", "sale_price": 299.0, "cost_price": 150.0},
		},
	}

	extOut, err := eng.ApplyDLP(orig, rules, EvalContext{
		Host: map[string]any{"trust_tier": "EXTERNAL"},
	})
	if err != nil {
		t.Fatalf("ApplyDLP(EXTERNAL) error = %v", err)
	}
	if extOut["buyer_phone"] != DefaultMaskValue {
		t.Fatalf("expected buyer_phone masked to %q, got %v", DefaultMaskValue, extOut["buyer_phone"])
	}
	if _, exists := extOut["cost_price"]; exists {
		t.Fatalf("expected top-level cost_price omitted for EXTERNAL host")
	}
	extItems := extOut["items"].([]any)
	for idx, rawItem := range extItems {
		item := rawItem.(map[string]any)
		if _, exists := item["cost_price"]; exists {
			t.Fatalf("expected items[%d].cost_price omitted for EXTERNAL host", idx)
		}
		if item["sale_price"] == nil {
			t.Fatalf("expected items[%d].sale_price preserved", idx)
		}
	}

	// Ensure caller map was NOT mutated.
	if orig["buyer_phone"] != "13800138000" {
		t.Fatalf("original map was mutated: buyer_phone=%v", orig["buyer_phone"])
	}
	if orig["cost_price"] != 120.5 {
		t.Fatalf("original map was mutated: cost_price=%v", orig["cost_price"])
	}

	// INTERNAL host keeps all fields intact.
	intOut, err := eng.ApplyDLP(orig, rules, EvalContext{
		Host: map[string]any{"trust_tier": "INTERNAL"},
	})
	if err != nil {
		t.Fatalf("ApplyDLP(INTERNAL) error = %v", err)
	}
	if intOut["buyer_phone"] != "13800138000" {
		t.Fatalf("expected buyer_phone intact for INTERNAL host, got %v", intOut["buyer_phone"])
	}
	if intOut["cost_price"] != 120.5 {
		t.Fatalf("expected cost_price intact for INTERNAL host, got %v", intOut["cost_price"])
	}
}

func TestEval_RespExtractionAndConcurrency(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}

	prog, err := eng.Compile(`resp.data.permissions`, KindAny)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			perms, err := prog.EvalStringSlice(EvalContext{
				Resp: map[string]any{
					"data": map[string]any{
						"permissions": []any{"mall:sku:read", "mall:sku:publish"},
					},
				},
			})
			if err != nil {
				t.Errorf("EvalStringSlice() error = %v", err)
				return
			}
			if len(perms) != 2 || perms[0] != "mall:sku:read" || perms[1] != "mall:sku:publish" {
				t.Errorf("unexpected perms: %v", perms)
			}
		}()
	}
	wg.Wait()
}
