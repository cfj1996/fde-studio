package bizpack

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cfj1996/flowlang"
)

func evalFlowExprHelper(p *Pack, rawExpr string, vars map[string]any, scopeVars ...string) (any, error) {
	compiled, err := CompileFlowExpr(p, rawExpr, false, scopeVars...)
	if err != nil {
		return nil, err
	}
	rt, err := flowlang.NewRuntime(flowlang.RuntimeConfig{
		Builtins: NewFlowLangBuiltins(p),
	})
	if err != nil {
		return nil, err
	}
	normVars := make(map[string]any, len(vars))
	for k, v := range vars {
		fv, err := ToFlowLangValue(v)
		if err != nil {
			return nil, err
		}
		normVars[k] = fv
	}
	out, err := rt.EvalExpr(context.Background(), compiled, normVars)
	if err != nil {
		return nil, err
	}
	return FromFlowLangValue(out), nil
}

func mustEvalCEL(t *testing.T, p *Pack, rawExpr string, vars map[string]any, scopeVars ...string) any {
	t.Helper()
	val, err := evalFlowExprHelper(p, rawExpr, vars, scopeVars...)
	if err != nil {
		t.Fatalf("Eval(%q) unexpected error: %v", rawExpr, err)
	}
	return val
}

func evalCELErr(t *testing.T, p *Pack, rawExpr string, vars map[string]any, scopeVars ...string) error {
	t.Helper()
	_, err := evalFlowExprHelper(p, rawExpr, vars, scopeVars...)
	return err
}

func TestKpMallAllExprsCompile(t *testing.T) {
	p := mustLoadKpMall(t)
	issues := Validate(p)
	if len(issues) != 0 {
		t.Fatalf("Validate(kp-mall) expected 0 issues across all 6 layers of CEL exprs, got %d: %+v", len(issues), issues)
	}

	// Verify dual-source rule r_not_exceed_base from kp-mall works in both Scenario 1 (prepare) and Scenario 2 (draft).
	dualRule := `input.items.all(it, decimal(it.price) <= decimal(has(draft.basic.price) ? draft.basic.price : prepare.product.price))`

	// Scenario 1: single operation editing existing product (draft has no basic block, fallback to prepare.product.price == "199.00")
	okS1 := mustEvalCEL(t, p, dualRule, map[string]any{
		"input":   map[string]any{"items": []any{map[string]any{"level": "vip", "price": "99.00"}}},
		"draft":   map[string]any{},
		"prepare": map[string]any{"product": map[string]any{"price": "199.00"}},
	}, "input", "draft", "prepare")
	if okS1 != true {
		t.Fatalf("Scenario 1 dual-source rule (99.00 <= 199.00) = %v, want true", okS1)
	}

	failS1 := mustEvalCEL(t, p, dualRule, map[string]any{
		"input":   map[string]any{"items": []any{map[string]any{"level": "vip", "price": "299.00"}}},
		"draft":   map[string]any{},
		"prepare": map[string]any{"product": map[string]any{"price": "199.00"}},
	}, "input", "draft", "prepare")
	if failS1 != false {
		t.Fatalf("Scenario 1 dual-source rule (299.00 <= 199.00) = %v, want false", failS1)
	}

	// Scenario 2: composite draft where draft.basic.price == "88.00" overrides prepare
	failS2 := mustEvalCEL(t, p, dualRule, map[string]any{
		"input":   map[string]any{"items": []any{map[string]any{"level": "vip", "price": "99.00"}}},
		"draft":   map[string]any{"basic": map[string]any{"price": "88.00"}},
		"prepare": map[string]any{},
	}, "input", "draft", "prepare")
	if failS2 != false {
		t.Fatalf("Scenario 2 dual-source rule (99.00 <= draft 88.00) = %v, want false", failS2)
	}

	// Verify UI section rows_from and cell.disabled_when from kp-mall evaluate cleanly.
	ui := p.UISections[0].Overrides.Fields["items"]
	rows := mustEvalCEL(t, p, ui.RowsFrom, map[string]any{
		"prepare": map[string]any{"product": map[string]any{}},
		"input":   map[string]any{},
		"draft":   map[string]any{},
	}, "prepare", "input", "draft")
	rowSlice, ok := rows.([]refValAny)
	_ = rowSlice
	_ = ok
	disabled := mustEvalCEL(t, p, ui.Cell.DisabledWhen, map[string]any{
		"row": map[string]any{"status": "off_sale"},
	}, "row")
	if disabled != true {
		t.Fatalf("cell.disabled_when for off_sale row = %v, want true", disabled)
	}
}

type refValAny = any

func TestDecimalCompareInCEL(t *testing.T) {
	p := mustLoadKpMall(t)

	cases := []struct {
		expr string
		want bool
	}{
		// Lexicographically '99.00' > '199.00', but numerically 99.00 <= 199.00 MUST be true!
		{expr: "decimal('99.00') <= decimal('199.00')", want: true},
		{expr: "decimal('99.00') < decimal('199.00')", want: true},
		{expr: "decimal('99.00') > decimal('199.00')", want: false},
		{expr: "decimal('200.00') <= decimal('199.00')", want: false},
		{expr: "decimal('200.00') >= decimal('199.00')", want: true},
		{expr: "decimal('99.0') == decimal('99.00')", want: true},
		{expr: "decimal('99.0') != decimal('99.00')", want: false},
		{expr: "decimal('99.01') != decimal('99.00')", want: true},
		{expr: "decimal('0.01') > decimal('0.00')", want: true},
		{expr: "decimal('-0.00') == decimal('0')", want: true},
		{expr: "decimal('-10.50') < decimal('-2.00')", want: true},
	}

	for _, tc := range cases {
		got := mustEvalCEL(t, p, tc.expr, nil)
		if got != tc.want {
			t.Fatalf("Eval(%q) = %v (%T), want %v", tc.expr, got, got, tc.want)
		}
	}

	for _, bad := range []string{
		"decimal('abc')",
		"decimal('')",
		"decimal('1.23e4')",
		"decimal('NaN')",
	} {
		if err := evalCELErr(t, p, bad, nil); err == nil {
			t.Fatalf("Eval(%q) expected CEL error for invalid decimal input, got nil", bad)
		}
	}
}

func TestBuiltInTreeMatrixAndCodecFuncs(t *testing.T) {
	p := mustLoadKpMall(t)

	t.Run("tree_flatten_3_levels_and_5000_node_limit", func(t *testing.T) {
		tree := []any{
			map[string]any{
				"id":   "c1",
				"name": "服装",
				"children": []any{
					map[string]any{
						"id":   "c11",
						"name": "男装",
						"children": []any{
							map[string]any{
								"id":   "c111",
								"name": "T恤",
							},
						},
					},
				},
			},
		}

		checkExpr := `
			size(tree_flatten(nodes, 'children')) == 3 &&
			tree_flatten(nodes, 'children')[0].is_leaf == false &&
			tree_flatten(nodes, 'children')[0].depth == 0 &&
			tree_flatten(nodes, 'children')[2].path_names == '服装 > 男装 > T恤' &&
			tree_flatten(nodes, 'children')[2].is_leaf == true &&
			tree_flatten(nodes, 'children')[2].depth == 2 &&
			tree_flatten(nodes, 'children')[2].path_ids == ['c1', 'c11', 'c111']
		`
		if got := mustEvalCEL(t, p, checkExpr, map[string]any{"nodes": tree}, "nodes"); got != true {
			t.Fatalf("tree_flatten check = %v, want true", got)
		}

		// Exceed 5000 node hard ceiling -> must return CEL error
		huge := make([]any, 5001)
		for i := range huge {
			huge[i] = map[string]any{"id": fmt.Sprintf("n%d", i), "name": "节点"}
		}
		if err := evalCELErr(t, p, "tree_flatten(nodes, 'children')", map[string]any{"nodes": huge}, "nodes"); err == nil {
			t.Fatalf("tree_flatten with 5001 nodes expected CEL error, got nil")
		}
	})

	t.Run("matrix_cartesian_6_items_and_500_limit_and_list_merge_by_key", func(t *testing.T) {
		specGroups := []any{
			map[string]any{"name": "颜色", "values": []any{"红", "蓝"}},
			map[string]any{"name": "尺码", "values": []any{"S", "M", "L"}},
		}
		oldList := []any{
			map[string]any{
				"key":    "颜色=红|尺码=S",
				"sku_id": "sku_1",
				"price":  "99.00",
				"stock":  int64(5),
			},
			map[string]any{
				"key":    "颜色=绿|尺码=XL",
				"sku_id": "sku_removed",
				"price":  "88.00",
			},
		}

		cartesianExpr := `
			size(matrix_cartesian(groups)) == 6 &&
			matrix_cartesian(groups)[0].key == '颜色=红|尺码=S' &&
			matrix_cartesian(groups)[0].specs['颜色'] == '红' &&
			matrix_cartesian(groups)[0].specs['尺码'] == 'S' &&
			matrix_cartesian(groups)[5].key == '颜色=蓝|尺码=L'
		`
		if got := mustEvalCEL(t, p, cartesianExpr, map[string]any{"groups": specGroups}, "groups"); got != true {
			t.Fatalf("matrix_cartesian check = %v, want true", got)
		}

		mergeExpr := `
			size(list_merge_by_key(old_skus, matrix_cartesian(groups), 'key')) == 6 &&
			list_merge_by_key(old_skus, matrix_cartesian(groups), 'key')[0].sku_id == 'sku_1' &&
			list_merge_by_key(old_skus, matrix_cartesian(groups), 'key')[0].price == '99.00' &&
			list_merge_by_key(old_skus, matrix_cartesian(groups), 'key')[0].specs['颜色'] == '红' &&
			!('sku_id' in list_merge_by_key(old_skus, matrix_cartesian(groups), 'key')[1])
		`
		if got := mustEvalCEL(t, p, mergeExpr, map[string]any{"old_skus": oldList, "groups": specGroups}, "old_skus", "groups"); got != true {
			t.Fatalf("list_merge_by_key cartesian check = %v, want true", got)
		}

		// Explicit field override + new item addition in list_merge_by_key
		overrideNew := []any{
			map[string]any{"key": "颜色=红|尺码=S", "stock": int64(20)},
			map[string]any{"key": "颜色=黑|尺码=M", "price": "129.00", "stock": int64(8)},
		}
		overrideExpr := `
			size(list_merge_by_key(old_skus, new_skus, 'key')) == 2 &&
			list_merge_by_key(old_skus, new_skus, 'key')[0].sku_id == 'sku_1' &&
			list_merge_by_key(old_skus, new_skus, 'key')[0].price == '99.00' &&
			list_merge_by_key(old_skus, new_skus, 'key')[0].stock == 20 &&
			list_merge_by_key(old_skus, new_skus, 'key')[1].key == '颜色=黑|尺码=M' &&
			list_merge_by_key(old_skus, new_skus, 'key')[1].price == '129.00'
		`
		if got := mustEvalCEL(t, p, overrideExpr, map[string]any{"old_skus": oldList, "new_skus": overrideNew}, "old_skus", "new_skus"); got != true {
			t.Fatalf("list_merge_by_key override/add check = %v, want true", got)
		}

		// Exceed 500 combinations ceiling (10 * 10 * 6 == 600 > 500) -> CEL error
		tooBigGroups := []any{
			map[string]any{"name": "g1", "values": []any{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}},
			map[string]any{"name": "g2", "values": []any{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}},
			map[string]any{"name": "g3", "values": []any{"1", "2", "3", "4", "5", "6"}},
		}
		if err := evalCELErr(t, p, "matrix_cartesian(groups)", map[string]any{"groups": tooBigGroups}, "groups"); err == nil {
			t.Fatalf("matrix_cartesian with 600 combinations expected CEL error, got nil")
		}
	})

	t.Run("codec_encode_decode_null_passthrough_mapping_encode_and_is_json", func(t *testing.T) {
		codecExpr := `
			codec_encode('mall.sale_status', 'on_sale') == 1 &&
			codec_encode('mall.sale_status', null) == null &&
			codec_decode('mall.sale_status', 1) == 'on_sale' &&
			codec_decode('mall.sale_status', null) == null &&
			codec_encode('mall.money_fen', '19.99') == 1999 &&
			codec_decode('mall.money_fen', 1999) == '19.99'
		`
		if got := mustEvalCEL(t, p, codecExpr, nil); got != true {
			t.Fatalf("codec_encode/decode check = %v, want true", got)
		}

		mapExpr := `
			mapping_encode('mall.product_wire', input).prod_id == '1874938291047281664' &&
			mapping_encode('mall.product_wire', input).prod_nm == 'T恤' &&
			mapping_encode('mall.product_wire', input).min_prc == 19900 &&
			mapping_encode('mall.product_wire', input).sale_sts == 1
		`
		domainInput := map[string]any{
			"id":     "1874938291047281664",
			"name":   "T恤",
			"price":  "199.00",
			"status": "on_sale",
		}
		if got := mustEvalCEL(t, p, mapExpr, map[string]any{"input": domainInput}, "input"); got != true {
			t.Fatalf("mapping_encode check = %v, want true", got)
		}

		isJSONExpr := `
			is_json(json_resp) == true &&
			is_json(html_resp) == false &&
			is_json(empty_resp) == false
		`
		respVars := map[string]any{
			"json_resp":  map[string]any{"status": int64(200), "body": map[string]any{"code": int64(0)}},
			"html_resp":  map[string]any{"status": int64(502), "body": "<html>Bad Gateway</html>"},
			"empty_resp": map[string]any{"status": int64(204), "body": nil},
		}
		if got := mustEvalCEL(t, p, isJSONExpr, respVars, "json_resp", "html_resp", "empty_resp"); got != true {
			t.Fatalf("is_json check = %v, want true", got)
		}
	})
}

func TestUndeclaredVarAndNonBoolRejected(t *testing.T) {
	t.Run("undeclared_variable_in_rule_and_other_layers_rejected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				p.Operations[i].Rules = append(p.Operations[i].Rules, RuleDef{
					ID:          "r_undeclared",
					Expr:        "foo.bar == 1",
					Message:     "引用未声明变量",
					ConfirmedBy: "dev@kp",
				})
			}
		}
		p.UISections[0].Overrides.Fields["items"] = UIFieldOverride{
			Widget:       "table_editor",
			RowsFrom:     "ghost_root.rows",
			DisabledWhen: "ghost_flag == true",
		}

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.create_basic].rules[r_undeclared].expr")
		requireIssue(t, issues, CodeExprInvalid, "ui_sections[mall.ui.level_price_section].overrides.fields[items].rows_from")
		requireIssue(t, issues, CodeExprInvalid, "ui_sections[mall.ui.level_price_section].overrides.fields[items].disabled_when")
	})

	t.Run("non_bool_output_in_rule_and_envelope_success_rejected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				p.Operations[i].Rules = append(p.Operations[i].Rules, RuleDef{
					ID:          "r_string_out",
					Expr:        "'abc'",
					Message:     "非布尔输出",
					ConfirmedBy: "dev@kp",
				})
			}
		}
		kpEnv := p.Shared[0].Envelopes["kp"]
		kpEnv.Success = "'abc'"
		p.Shared[0].Envelopes["kp"] = kpEnv

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.create_basic].rules[r_string_out].expr")
		requireIssue(t, issues, CodeExprInvalid, "shared[mall.common].envelopes[kp].success")
	})
}

func TestMacroExpansionLimit(t *testing.T) {
	// Ensure CompileFlowExpr signature matches unified FlowLang contract
	var _ func(*Pack, string, bool, ...string) (*flowlang.CompiledExpr, error) = CompileFlowExpr

	t.Run("hygienic_macro_expansion_and_literal_preservation", func(t *testing.T) {
		p := mustLoadKpMall(t)
		skus := []any{
			map[string]any{"id": "s1", "name": "红-S"},
			map[string]any{"id": "s2", "name": "蓝-M"},
		}
		// Test canonical name, fn.<canonical> name, short name, string literal safety, and binder hygiene (outer 's' vs macro's internal 's').
		expr := `
			size(mall.match_sku_by_name(skus, '红-S')) == 1 &&
			size(fn.mall.match_sku_by_name(skus, '蓝-M')) == 1 &&
			size(match_sku_by_name(skus, '红-S')) == 1 &&
			'mall.match_sku_by_name(skus, "x")' == 'mall.match_sku_by_name(skus, "x")' &&
			queries.all(s, size(mall.match_sku_by_name(skus, s.target)) == 1)
		`
		queries := []any{
			map[string]any{"target": "红-S"},
			map[string]any{"target": "蓝-M"},
		}
		if got := mustEvalCEL(t, p, expr, map[string]any{"skus": skus, "queries": queries}, "skus", "queries"); got != true {
			t.Fatalf("hygienic macro eval = %v, want true", got)
		}
	})

	t.Run("doubling_macros_f1_to_f12_rejected_with_ast_limit", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := 1; i <= 11; i++ {
			next := fmt.Sprintf("mall.f%d", i+1)
			p.Shared[0].Exprs[fmt.Sprintf("f%d", i)] = ExprMacroDef{
				Params: []ExprParamDef{{Name: "x", Type: "int"}},
				Expr:   fmt.Sprintf("%s(x) + %s(x)", next, next),
			}
		}
		p.Shared[0].Exprs["f12"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "x + x",
		}
		if _, err := ExpandMacros(p, "mall.f1(1)"); err == nil {
			t.Fatalf("ExpandMacros(mall.f1(1)) expected limit error, got nil")
		}
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				p.Operations[i].Rules = append(p.Operations[i].Rules, RuleDef{
					ID:          "r_bomb",
					Expr:        "mall.f1(1) > 0",
					Message:     "宏爆炸",
					ConfirmedBy: "dev@kp",
				})
			}
		}
		issues := Validate(p)
		requireIssue(t, issues, CodeExprASTLimit, "operations[mall.product.create_basic].rules[r_bomb].expr")
	})

	t.Run("self_and_mutual_recursive_macros_rejected_with_ast_limit", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Shared[0].Exprs["self_rec"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "mall.self_rec(x)",
		}
		p.Shared[0].Exprs["ping"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "mall.pong(x)",
		}
		p.Shared[0].Exprs["pong"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "mall.ping(x)",
		}
		if _, err := ExpandMacros(p, "mall.self_rec(1)"); err == nil {
			t.Fatalf("ExpandMacros(self_rec) expected recursion limit error, got nil")
		}
		if _, err := ExpandMacros(p, "mall.ping(1)"); err == nil {
			t.Fatalf("ExpandMacros(ping/pong) expected mutual recursion limit error, got nil")
		}
		issues := Validate(p)
		requireIssue(t, issues, CodeExprASTLimit, "shared[mall.common].exprs[self_rec].expr")
		requireIssue(t, issues, CodeExprASTLimit, "shared[mall.common].exprs[ping].expr")
	})

	t.Run("over_4096_bytes_and_over_2000_ast_nodes_within_depth_4_rejected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		// 1) Raw expression > MaxExprBytes (4096)
		longExpr := strings.Repeat("1 + ", 1100) + "1 > 0"
		if len(longExpr) <= MaxExprBytes {
			t.Fatalf("test setup: longExpr len %d <= %d", len(longExpr), MaxExprBytes)
		}
		if _, err := ExpandMacros(p, longExpr); err == nil {
			t.Fatalf("ExpandMacros(>4096 bytes) expected error, got nil")
		}

		// 2) Depth 4 (within MaxMacroDepth=4), 8x per level -> 8^4 = 4096 > MaxExpandedAST (2000)
		for i := 1; i <= 3; i++ {
			next := fmt.Sprintf("mall.g%d(x)", i+1)
			parts := make([]string, 8)
			for k := range parts {
				parts[k] = next
			}
			p.Shared[0].Exprs[fmt.Sprintf("g%d", i)] = ExprMacroDef{
				Params: []ExprParamDef{{Name: "x", Type: "int"}},
				Expr:   strings.Join(parts, " + "),
			}
		}
		p.Shared[0].Exprs["g4"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "x + x + x + x + x + x + x + x",
		}
		if _, err := ExpandMacros(p, "mall.g1(1) > 0"); err == nil {
			t.Fatalf("ExpandMacros(>2000 AST nodes within depth 4) expected error, got nil")
		}

		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				p.Operations[i].Rules = append(p.Operations[i].Rules,
					RuleDef{ID: "r_too_long", Expr: longExpr, Message: "超长", ConfirmedBy: "dev@kp"},
					RuleDef{ID: "r_ast_huge", Expr: "mall.g1(1) > 0", Message: "AST超限", ConfirmedBy: "dev@kp"},
				)
			}
		}
		issues := Validate(p)
		requireIssue(t, issues, CodeExprASTLimit, "operations[mall.product.create_basic].rules[r_too_long].expr")
		requireIssue(t, issues, CodeExprASTLimit, "operations[mall.product.create_basic].rules[r_ast_huge].expr")
	})

	t.Run("macro_arity_mismatch_and_free_variable_capture_rejected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Shared[0].Exprs["capture_outer"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "x + int(input.price)",
		}
		if _, err := ExpandMacros(p, "mall.capture_outer(1)"); err == nil {
			t.Fatalf("ExpandMacros(capture_outer) expected variable capture error, got nil")
		}
		if _, err := ExpandMacros(p, "mall.match_sku_by_name(skus)"); err == nil {
			t.Fatalf("ExpandMacros(arity mismatch) expected error, got nil")
		}
		issues := Validate(p)
		requireIssue(t, issues, CodeExprInvalid, "shared[mall.common].exprs[capture_outer].expr")
	})

	t.Run("depth_4_macro_chain_passes_while_depth_5_fails", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := 1; i <= 3; i++ {
			p.Shared[0].Exprs[fmt.Sprintf("d%d", i)] = ExprMacroDef{
				Params: []ExprParamDef{{Name: "x", Type: "int"}},
				Expr:   fmt.Sprintf("mall.d%d(x + 1)", i+1),
			}
		}
		p.Shared[0].Exprs["d4"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "x + 1",
		}
		if got := mustEvalCEL(t, p, "mall.d1(10) == 14", nil); got != true {
			t.Fatalf("depth 4 macro chain = %v, want true", got)
		}
		p.Shared[0].Exprs["d0"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "mall.d1(x + 1)",
		}
		if _, err := ExpandMacros(p, "mall.d0(10)"); err == nil {
			t.Fatalf("depth 5 macro chain expected MaxMacroDepth error, got nil")
		}
	})
}

func TestAllSixLayerSlotsAndUnknownCodecMappingInCEL(t *testing.T) {
	p := mustLoadKpMall(t)

	p.Manifest.Auth.UserIDExpr = "ghost.user_id"
	p.Shared[0].HeadersProfiles["kp_default"]["X-Bad"] = "ghost.hdr"
	for i := range p.Requests {
		if p.Requests[i].ID == "mall.product.search" {
			p.Requests[i].Body.Fields["badCodec"] = "codec_encode('mall.ghost_codec', params.status)"
		}
	}
	p.UploadChannels[0].ObjectURLExpr = "ghost.url"
	p.ValueSets[0].ValueExpr = "ghost.val"
	for i := range p.Objects {
		if p.Objects[i].ID == "mall.product" {
			rel := p.Objects[i].Relations["skus"]
			rel.Bind["product_id"] = "ghost.id"
			p.Objects[i].Relations["skus"] = rel
		}
	}
	for i := range p.Operations {
		if p.Operations[i].ID == "mall.product.create_basic" {
			p.Operations[i].Commit.With["payload"] = "mapping_encode('mall.ghost_map', input)"
			p.Operations[i].Readback.Expect = "123" // non-bool
		}
		if p.Operations[i].ID == "mall.product.set_level_price" {
			p.Operations[i].Requires[0].RuntimeExpr = "'not_bool'"
			p.Operations[i].Prepare.When = "456"
		}
	}
	fo := p.UISections[0].Overrides.Fields["items"]
	fo.HiddenWhen = "'not_bool'"
	fo.Cell.DisabledWhen = "999"
	p.UISections[0].Overrides.Fields["items"] = fo

	issues := Validate(p)
	assertIssuesSorted(t, issues)

	requireIssue(t, issues, CodeExprInvalid, "manifest.auth.user_id_expr")
	requireIssue(t, issues, CodeExprInvalid, "shared[mall.common].headers_profiles[kp_default][X-Bad]")
	requireIssue(t, issues, CodeExprInvalid, "requests[mall.product.search].body.fields[badCodec]")
	requireIssue(t, issues, CodeExprInvalid, "upload_channels[mall.product_image_oss].object_url_expr")
	requireIssue(t, issues, CodeExprInvalid, "value_sets[mall.product_tags].value_expr")
	requireIssue(t, issues, CodeExprInvalid, "objects[mall.product].relations[skus].bind[product_id]")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.create_basic].commit.with[payload]")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.create_basic].readback.expect")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.set_level_price].requires[req_product_exists].runtime_expr")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.set_level_price].prepare.when")
	requireIssue(t, issues, CodeExprInvalid, "ui_sections[mall.ui.level_price_section].overrides.fields[items].hidden_when")
	requireIssue(t, issues, CodeExprInvalid, "ui_sections[mall.ui.level_price_section].overrides.fields[items].cell.disabled_when")
}

func TestFlowLangOperatorsComprehensionsAndTypedStaticEnv(t *testing.T) {
	t.Run("coalesce_optdot_find_and_count_direct_and_in_macros", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Shared[0].Exprs["find_by_level"] = ExprMacroDef{
			Params: []ExprParamDef{
				{Name: "items", Type: "list"},
				{Name: "lvl", Type: "string"},
			},
			Expr: "items.find(it, it.level == lvl)?.price ?? '0.00'",
		}
		p.Shared[0].Exprs["count_active"] = ExprMacroDef{
			Params: []ExprParamDef{
				{Name: "items", Type: "list"},
			},
			Expr: "items.count(it, it.active == true)",
		}

		// Verify tokenization preserves ?? and ?. without splitting into '? ?'
		expanded, err := ExpandMacros(p, "mall.find_by_level(items, 'vip')")
		if err != nil {
			t.Fatalf("ExpandMacros(find_by_level): %v", err)
		}
		if !strings.Contains(expanded, "??") || !strings.Contains(expanded, "?.") {
			t.Fatalf("expected expanded macro to preserve '??' and '?.', got: %q", expanded)
		}

		items := []any{
			map[string]any{"level": "normal", "price": "199.00", "active": true},
			map[string]any{"level": "vip", "price": "99.00", "active": true},
			map[string]any{"level": "svip", "price": "79.00", "active": false},
		}

		// Direct ??, ?., .find, .count evaluation
		if got := mustEvalCEL(t, p, "items.find(x, x.level == 'vip')?.price ?? '0.00'", map[string]any{"items": items}, "items"); got != "99.00" {
			t.Fatalf("direct .find + ?. + ?? = %v, want 99.00", got)
		}
		if got := mustEvalCEL(t, p, "items.find(x, x.level == 'missing')?.price ?? 'fallback'", map[string]any{"items": items}, "items"); got != "fallback" {
			t.Fatalf("direct .find miss + ?? = %v, want fallback", got)
		}
		if got := mustEvalCEL(t, p, "items.count(x, x.active == true)", map[string]any{"items": items}, "items"); got != int64(2) {
			t.Fatalf("direct .count = %v (%T), want 2", got, got)
		}

		// Macro-expanded .find, .count, ??, ?. with outer comprehension binder hygiene
		if got := mustEvalCEL(t, p, "mall.find_by_level(items, 'vip')", map[string]any{"items": items}, "items"); got != "99.00" {
			t.Fatalf("macro find_by_level hit = %v, want 99.00", got)
		}
		if got := mustEvalCEL(t, p, "mall.find_by_level(items, 'unknown')", map[string]any{"items": items}, "items"); got != "0.00" {
			t.Fatalf("macro find_by_level miss = %v, want 0.00", got)
		}
		if got := mustEvalCEL(t, p, "mall.count_active(items)", map[string]any{"items": items}, "items"); got != int64(2) {
			t.Fatalf("macro count_active = %v, want 2", got)
		}

		// Full pack validation passes with the new FlowLang macros
		if issues := Validate(p); len(issues) != 0 {
			t.Fatalf("Validate(p) with FlowLang macros returned unexpected issues: %+v", issues)
		}
	})

	t.Run("typed_static_env_from_object_and_schema_fields", func(t *testing.T) {
		p := mustLoadKpMall(t)
		var prodObj *Object
		for i := range p.Objects {
			if p.Objects[i].ID == "mall.product" {
				prodObj = &p.Objects[i]
				break
			}
		}
		if prodObj == nil {
			t.Fatal("mall.product object not found")
		}

		objType := BuildObjectFlowType(p, prodObj)
		if objType.Kind != flowlang.KindObject {
			t.Fatalf("BuildObjectFlowType kind = %s, want object", objType.Kind)
		}
		if objType.Fields["name"].Type.Kind != flowlang.KindString {
			t.Fatalf("name kind = %s, want string", objType.Fields["name"].Type.Kind)
		}
		if objType.Fields["version"].Type.Kind != flowlang.KindInt {
			t.Fatalf("version kind = %s, want int", objType.Fields["version"].Type.Kind)
		}
		if objType.Fields["price"].Type.Kind != flowlang.KindDecimal {
			t.Fatalf("price (type:mall.Money) kind = %s, want decimal", objType.Fields["price"].Type.Kind)
		}
		if objType.Fields["images"].Type.Kind != flowlang.KindList ||
			objType.Fields["images"].Type.Elem.Fields["is_cover"].Type.Kind != flowlang.KindBool {
			t.Fatalf("images array element typing mismatch: %s", objType.Fields["images"].Type.String())
		}

		// Valid typed expression compiles cleanly and infers exact output type
		env := flowlang.StaticEnv{"self": objType}
		compiled, err := CompileFlowExprWithEnv(p, "self.images.count(img, img.is_cover == true)", false, env)
		if err != nil {
			t.Fatalf("CompileFlowExprWithEnv valid expr: %v", err)
		}
		if compiled.OutputType().Kind != flowlang.KindInt {
			t.Fatalf("inferred output type = %s, want int", compiled.OutputType().String())
		}

		// Invalid field access on typed Object is rejected statically
		if _, err := CompileFlowExprWithEnv(p, "self.no_such_field", false, env); err == nil {
			t.Fatal("expected static type error for unknown field on typed Object")
		}

		// Pack Validate catches unknown field on typed Operation.Input and Object.Relations.Bind
		badPack := mustLoadKpMall(t)
		for i := range badPack.Objects {
			if badPack.Objects[i].ID == "mall.product" {
				rel := badPack.Objects[i].Relations["skus"]
				rel.Bind["product_id"] = "self.missing_attr"
				badPack.Objects[i].Relations["skus"] = rel
			}
		}
		for i := range badPack.Operations {
			if badPack.Operations[i].ID == "mall.product.create_basic" {
				badPack.Operations[i].Rules = append(badPack.Operations[i].Rules, RuleDef{
					ID:          "r_bad_field",
					Expr:        "input.typo_price > 0",
					Message:     "bad field",
					ConfirmedBy: "dev@kp",
				})
			}
		}
		issues := Validate(badPack)
		requireIssue(t, issues, CodeExprInvalid, "objects[mall.product].relations[skus].bind[product_id]")
		requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.create_basic].rules[r_bad_field].expr")
	})
}
