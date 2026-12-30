package bizpack

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestMacroParamAmplificationAndNestedBinderHygiene(t *testing.T) {
	t.Run("param_substitution_intermediate_byte_and_token_fuse", func(t *testing.T) {
		p := mustLoadKpMall(t)
		// 3 levels (<= MaxMacroDepth=4), 80 total string nodes (<= MaxExpandedAST=2000),
		// but with a 1000-byte literal argument -> ~80KB > 64KB intermediate byte cap!
		p.Shared[0].Exprs["amp1"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "string"}},
			Expr:   "mall.amp2(x + x + x + x + x)",
		}
		p.Shared[0].Exprs["amp2"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "string"}},
			Expr:   "mall.amp3(x + x + x + x)",
		}
		p.Shared[0].Exprs["amp3"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "string"}},
			Expr:   "x + x + x + x",
		}
		lit1KB := "'" + strings.Repeat("a", 1000) + "'"
		raw := fmt.Sprintf("size(mall.amp1(%s)) > 0", lit1KB)
		if len(raw) > MaxExprBytes {
			t.Fatalf("raw expr length %d must be <= %d", len(raw), MaxExprBytes)
		}
		_, err := ExpandMacros(p, raw)
		if err == nil || !isExprLimitError(err) {
			t.Fatalf("ExpandMacros(80KB intermediate param amplification) = %v, want exprLimitError", err)
		}

		// Token count amplification (> 16384 tokens inside invokeMacro substituted loop)
		p.Shared[0].Exprs["tok1"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "mall.tok2(x+x+x+x+x+x+x+x+x+x+x+x+x+x)",
		}
		p.Shared[0].Exprs["tok2"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "mall.tok3(x+x+x+x+x+x+x+x+x+x+x+x+x+x)",
		}
		p.Shared[0].Exprs["tok3"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "x+x+x+x+x+x+x+x+x+x+x+x+x+x",
		}
		_, err = ExpandMacros(p, "mall.tok1(1) > 0")
		if err == nil || !isExprLimitError(err) {
			t.Fatalf("ExpandMacros(>16384 tokens) = %v, want exprLimitError", err)
		}
	})

	t.Run("nested_comprehension_binders_get_distinct_monotonic_names", func(t *testing.T) {
		p := mustLoadKpMall(t)
		// Both .map(s, ...) and .filter(s, ...) sit at local token index 6 of their slices!
		p.Shared[0].Exprs["nested_same_idx"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "x", Type: "int"}},
			Expr:   "([0, x]).map(s, ([0, 1]).filter(s, s == 1))",
		}
		expanded, err := ExpandMacros(p, "mall.nested_same_idx(7)")
		if err != nil {
			t.Fatalf("ExpandMacros(nested_same_idx): %v", err)
		}
		re := regexp.MustCompile(`\.(?:map|filter)\((_h[0-9_]+_s),`)
		matches := re.FindAllStringSubmatch(expanded, -1)
		if len(matches) != 2 {
			t.Fatalf("expected 2 renamed comprehension binders in %q, got %v", expanded, matches)
		}
		if matches[0][1] == matches[1][1] {
			t.Fatalf("nested comprehension binders collided with identical name %q in %q", matches[0][1], expanded)
		}
		if got := mustEvalCEL(t, p, "size(mall.nested_same_idx(7)) == 2", nil); got != true {
			t.Fatalf("nested_same_idx eval = %v, want true", got)
		}
	})
}

func TestNativeConvertAndTreeFlattenCycleDepthGuards(t *testing.T) {
	p := mustLoadKpMall(t)

	t.Run("celValToNative_rejects_deep_nesting_and_go_reference_cycle", func(t *testing.T) {
		// 1) 70-level deep map (> maxNativeConvertDepth=64)
		deep := map[string]any{"leaf": "v"}
		for i := 0; i < 70; i++ {
			deep = map[string]any{"child": deep}
		}
		if err := evalCELErr(t, p, "mapping_encode('mall.product_wire', {'id': '1', 'images': [deep]})",
			map[string]any{"deep": deep}, "deep"); err == nil {
			t.Fatalf("expected celValToNative depth limit error on 70-level nested map, got nil")
		}

		// 2) True Go reference cycle (guarded with 4MB stack cap so a regression fails fast)
		prevStack := debug.SetMaxStack(4 * 1024 * 1024)
		defer debug.SetMaxStack(prevStack)

		cyc := map[string]any{"id": "c1", "name": "环"}
		cyc["children"] = []any{cyc}
		if err := evalCELErr(t, p, "tree_flatten([cyc], 'children')",
			map[string]any{"cyc": cyc}, "cyc"); err == nil {
			t.Fatalf("expected CEL error on Go reference cycle in tree_flatten, got nil")
		}
	})

	t.Run("tree_flatten_rejects_ancestor_id_cycle_and_excess_tree_depth", func(t *testing.T) {
		// Finite 3-node JSON/YAML tree with logical ancestor ID cycle: c1 -> c2 -> c1
		logicalCycle := []any{
			map[string]any{
				"id":   "c1",
				"name": "服装",
				"children": []any{
					map[string]any{
						"id":   "c2",
						"name": "男装",
						"children": []any{
							map[string]any{"id": "c1", "name": "回环节点"},
						},
					},
				},
			},
		}
		if err := evalCELErr(t, p, "tree_flatten(nodes, 'children')",
			map[string]any{"nodes": logicalCycle}, "nodes"); err == nil {
			t.Fatalf("expected tree_flatten error on ancestor ID cycle c1->c2->c1, got nil")
		}

		// 66-level linear tree (node count 66 << 5000, but depth > 64) — tested via direct helper
		// since celValToNative also caps nesting depth.
		var cur map[string]any
		for lvl := 66; lvl >= 0; lvl-- {
			node := map[string]any{"id": fmt.Sprintf("id_%d", lvl), "name": "层"}
			if cur != nil {
				node["children"] = []any{cur}
			}
			cur = node
		}
		if _, err := flattenTreeNodes([]any{cur}, "children"); err == nil {
			t.Fatalf("expected flattenTreeNodes error when tree depth exceeds MaxTreeFlattenDepth, got nil")
		}
	})
}

type countingCELMap struct {
	traits.Mapper
	finds map[string]int
}

func (m *countingCELMap) Find(key ref.Val) (ref.Val, bool) {
	if ks, ok := key.(types.String); ok {
		m.finds[string(ks)]++
	}
	return m.Mapper.Find(key)
}

func (m *countingCELMap) Get(key ref.Val) ref.Val {
	if ks, ok := key.(types.String); ok {
		m.finds[string(ks)]++
	}
	return m.Mapper.Get(key)
}

func TestChainedHasSingleEvalAndNoASTBlowup(t *testing.T) {
	p := mustLoadKpMall(t)
	env, err := NewCELEnv(p, "draft")
	if err != nil {
		t.Fatalf("NewCELEnv: %v", err)
	}

	// 2+ hop has(draft.a.b.c) must compile to compact _has_path AST and evaluate root/a only ONCE!
	ast, iss := env.Compile("has(draft.a.b.c)")
	if iss.Err() != nil {
		t.Fatalf("Compile(has(draft.a.b.c)): %v", iss.Err())
	}
	if nodes := countCELASTNodes(ast); nodes > 8 {
		t.Fatalf("expected compact _has_path AST (<= 8 nodes), got %d nodes", nodes)
	}
	prg, err := env.Program(ast)
	if err != nil {
		t.Fatalf("Program: %v", err)
	}

	baseVal := nativeToCELVal(map[string]any{
		"a": map[string]any{
			"b": map[string]any{"c": "ok"},
		},
	}).(traits.Mapper)
	cm := &countingCELMap{Mapper: baseVal, finds: make(map[string]int)}
	out, _, err := prg.Eval(map[string]any{"draft": cm})
	if err != nil || out.Value() != true {
		t.Fatalf("Eval(has(draft.a.b.c)) = (%v, %v), want (true, nil)", out, err)
	}
	if cm.finds["a"] != 1 {
		t.Fatalf("expected draft['a'] to be evaluated exactly 1 time, got %d", cm.finds["a"])
	}

	// Null, missing intermediate key, and scalar intermediate value must all return false safely.
	for _, draftVal := range []any{
		nil,
		map[string]any{},
		map[string]any{"a": nil},
		map[string]any{"a": int64(42)},
		map[string]any{"a": map[string]any{}},
	} {
		res, _, err := prg.Eval(map[string]any{"draft": draftVal})
		if err != nil || res.Value() != false {
			t.Fatalf("Eval(has(draft.a.b.c)) on %#v = (%v, %v), want (false, nil)", draftVal, res, err)
		}
	}

	// 1-hop has(draft.a) stays native PresenceTest (<= 3 AST nodes).
	ast1, iss1 := env.Compile("has(draft.a)")
	if iss1.Err() != nil {
		t.Fatalf("Compile(has(draft.a)): %v", iss1.Err())
	}
	if nodes1 := countCELASTNodes(ast1); nodes1 > 3 {
		t.Fatalf("expected 1-hop has(draft.a) to stay native PresenceTest (<= 3 nodes), got %d", nodes1)
	}
}

func TestDecimalJSONAndStructPBConversion(t *testing.T) {
	d, err := ParseDecimal("19.99")
	if err != nil {
		t.Fatalf("ParseDecimal: %v", err)
	}
	rawJSON, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("json.Marshal(Decimal): %v", err)
	}
	if string(rawJSON) != `"19.99"` {
		t.Fatalf("json.Marshal(Decimal(19.99)) = %s, want \"19.99\"", string(rawJSON))
	}

	var roundTrip Decimal
	if err := json.Unmarshal([]byte(`"199.95"`), &roundTrip); err != nil {
		t.Fatalf("json.Unmarshal(\"199.95\"): %v", err)
	}
	if roundTrip.String() != "199.95" {
		t.Fatalf("roundTrip.String() = %q, want 199.95", roundTrip.String())
	}

	for _, badJSON := range []string{`19.99`, `199`, `null`, `true`, `{}`, `[]`, `"abc"`, `""`} {
		var dst Decimal
		if err := json.Unmarshal([]byte(badJSON), &dst); err == nil {
			t.Fatalf("json.Unmarshal(%s) expected error, got %v", badJSON, dst)
		}
	}

	// Verify celDecimalVal.ConvertToNative supports *structpb.Value and *Decimal
	env, err := NewCELEnv(nil)
	if err != nil {
		t.Fatalf("NewCELEnv: %v", err)
	}
	ast, iss := env.Compile("decimal('19.99')")
	if iss.Err() != nil {
		t.Fatalf("Compile: %v", iss.Err())
	}
	prg, err := env.Program(ast)
	if err != nil {
		t.Fatalf("Program: %v", err)
	}
	val, _, err := prg.Eval(map[string]any{})
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}

	pbAny, err := val.ConvertToNative(reflect.TypeOf((*structpb.Value)(nil)))
	if err != nil {
		t.Fatalf("ConvertToNative(*structpb.Value) unexpected error: %v", err)
	}
	pbVal, ok := pbAny.(*structpb.Value)
	if !ok || pbVal.GetStringValue() != "19.99" {
		t.Fatalf("ConvertToNative(*structpb.Value) = %#v, want StringValue(\"19.99\")", pbAny)
	}

	ptrAny, err := val.ConvertToNative(reflect.TypeOf((*Decimal)(nil)))
	if err != nil {
		t.Fatalf("ConvertToNative(*Decimal) unexpected error: %v", err)
	}
	dPtr, ok := ptrAny.(*Decimal)
	if !ok || dPtr == nil || dPtr.Cmp(d) != 0 {
		t.Fatalf("ConvertToNative(*Decimal) = %#v, want *Decimal(19.99)", ptrAny)
	}
}

func TestStrictHeadersEffectsProducesKeyAndComposeScopes(t *testing.T) {
	p := mustLoadKpMall(t)

	// 1) Bare non-CEL / undeclared identifier headers on Request and UploadChannel (no heuristic skip!)
	for i := range p.Requests {
		if p.Requests[i].ID == "mall.product.search" {
			p.Requests[i].Headers = map[string]string{
				"X-Bare-Undeclared": "undeclared_header_var",
			}
		}
	}
	p.UploadChannels[0].Headers = map[string]string{
		"X-Unquoted-MIME": "application/json",
	}

	// 2) Invalid CEL in Operation.Effects[].ProducesKey
	for i := range p.Operations {
		if p.Operations[i].ID == "mall.product.create_basic" {
			p.Operations[i].Effects[0].ProducesKey = "undeclared_effect_var.product_id"
		}
	}

	// 3) Compose step scope rules:
	//    - non-foreach step cannot reference `item`
	//    - step cannot reference its own step.ID
	//    - invalid `foreach_as` identifier rejected
	//    - valid `foreach` + `foreach_as` + preceding step ID reference passes!
	p.Operations = append(p.Operations, Operation{
		APIVersion:     APIVersionV02,
		Kind:           KindOperation,
		ID:             "mall.product.compose_scope_check",
		Role:           "action",
		Title:          "组合作用域校验",
		Confirm:        "required",
		PermissionKeys: PermissionKeySet{AllOf: []string{"product:create", "price:set", "product:edit"}},
		Compose: []ComposeStep{
			{
				ID: "step_create",
				Op: "mall.product.create_basic",
				With: map[string]string{
					"no_item_here": "item.name",
					"no_self_ref":  "step_create.product_id",
				},
			},
			{
				ID:         "step_bad_as",
				Op:         "mall.product.set_tags",
				Foreach:    "input.tag_batches",
				ForeachAs:  "123-bad-ident",
				ForeachMax: 5,
			},
			{
				ID:         "step_valid_foreach",
				Op:         "mall.product.set_level_price",
				Foreach:    "input.price_batches",
				ForeachAs:  "batch_row",
				ForeachMax: 5,
				When:       "size(batch_row.items) > 0",
				With: map[string]string{
					"product_id": "step_create.product_id",
					"items":      "batch_row.items",
				},
			},
		},
	})

	issues := Validate(p)
	assertIssuesSorted(t, issues)

	requireIssue(t, issues, CodeExprInvalid, "requests[mall.product.search].headers[X-Bare-Undeclared]")
	requireIssue(t, issues, CodeExprInvalid, "upload_channels[mall.product_image_oss].headers[X-Unquoted-MIME]")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.create_basic].effects[0].produces_key")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.compose_scope_check].compose[step_create].with[no_item_here]")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.compose_scope_check].compose[step_create].with[no_self_ref]")
	requireIssue(t, issues, CodeExprInvalid, "operations[mall.product.compose_scope_check].compose[step_bad_as].foreach_as")

	if hasIssue(issues, CodeExprInvalid, "step_valid_foreach") {
		t.Fatalf("valid foreach compose step with preceding step_create ref should have 0 issues: %+v", issues)
	}
}
