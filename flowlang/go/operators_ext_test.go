package flowlang

import (
	"context"
	"strings"
	"testing"
)

func evalTestExpr(t *testing.T, expr string, env StaticEnv, vars map[string]any, expected *Type) Value {
	t.Helper()
	ce, diags := CompileExpr("test.expr", expr, env, expected, ExprCheckOptions{})
	if HasErrors(diags) || ce == nil {
		t.Fatalf("CompileExpr(%q) failed: %v", expr, diags)
	}
	rt, err := NewRuntime(RuntimeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	val, err := rt.EvalExpr(context.Background(), ce, vars)
	if err != nil {
		t.Fatalf("EvalExpr(%q) failed: %v", expr, err)
	}
	return val
}

func TestOperatorsExtCollectionsAndComprehensions(t *testing.T) {
	env := StaticEnv{
		"nums":    ListType(IntType()),
		"prices":  ListType(DecimalType()),
		"optNums": ListType(IntType().AsNullable()),
		"nested":  ListType(ListType(StringType())),
		"items":   ListType(NewObjectType("Item", map[string]FieldSpec{"id": {Type: StringType()}, "qty": {Type: IntType()}})),
	}
	d1, _ := ParseDecimal("10.50")
	d2, _ := ParseDecimal("20.25")
	d3, _ := ParseDecimal("9.25")
	vars := map[string]any{
		"nums":    []any{10, 20, 30, 20},
		"prices":  []any{d1, d2, d3},
		"optNums": []any{5, nil, 15, nil},
		"nested":  []any{[]any{"a", "b"}, []any{"c"}},
		"items":   []any{map[string]any{"id": "k1", "qty": 2}, map[string]any{"id": "k2", "qty": 8}, map[string]any{"id": "k3", "qty": 5}},
	}

	if got := evalTestExpr(t, `sum(nums)`, env, vars, IntType()); got.Int != 80 {
		t.Fatalf("sum(nums) = %+v, want 80", got)
	}
	if got := evalTestExpr(t, `sum(prices)`, env, vars, DecimalType()); got.Dec.String() != "40.00" {
		t.Fatalf("sum(prices) = %s, want 40.00", got.Dec.String())
	}
	if got := evalTestExpr(t, `avg(nums)`, env, vars, DecimalType().AsNullable()); got.Dec.Round(2, RoundHalfUp).String() != "20.00" {
		t.Fatalf("avg(nums) = %+v, want 20.00", got)
	}
	if got := evalTestExpr(t, `avg([])`, env, vars, nil); !got.IsNull() {
		t.Fatalf("avg([]) = %+v, want null", got)
	}
	if got := evalTestExpr(t, `min_of(nums)`, env, vars, IntType().AsNullable()); got.Int != 10 {
		t.Fatalf("min_of(nums) = %+v", got)
	}
	if got := evalTestExpr(t, `max_of(prices)`, env, vars, DecimalType().AsNullable()); got.Dec.String() != "20.25" {
		t.Fatalf("max_of(prices) = %+v", got)
	}
	if got := evalTestExpr(t, `last(nums)`, env, vars, IntType().AsNullable()); got.Int != 20 {
		t.Fatalf("last(nums) = %+v", got)
	}
	if got := evalTestExpr(t, `size(slice(nums, 1, 3))`, env, vars, IntType()); got.Int != 2 {
		t.Fatalf("slice = %+v", got)
	}
	if got := evalTestExpr(t, `sum(compact(optNums))`, env, vars, IntType()); got.Int != 20 {
		t.Fatalf("sum(compact(optNums)) = %+v, want 20", got)
	}
	// Static safety: sum(optNums) without compact MUST fail type check!
	if _, diags := CompileExpr("bad.expr", `sum(optNums)`, env, nil, ExprCheckOptions{}); !HasErrors(diags) {
		t.Fatal("expected sum(list<int?>) to fail static type check without compact()")
	}
	if got := evalTestExpr(t, `size(unique(nums))`, env, vars, IntType()); got.Int != 3 {
		t.Fatalf("unique(nums) len = %+v, want 3", got)
	}
	if got := evalTestExpr(t, `join(concat(flatten(nested), ["d"]), ",")`, env, vars, StringType()); got.Str != "a,b,c,d" {
		t.Fatalf("concat/flatten = %+v", got)
	}
	if got := evalTestExpr(t, `first(reverse(nums))`, env, vars, IntType().AsNullable()); got.Int != 20 {
		t.Fatalf("reverse = %+v", got)
	}
	if got := evalTestExpr(t, `items.find(i, i.qty > 4)?.id ?? "none"`, env, vars, StringType()); got.Str != "k2" {
		t.Fatalf("find hit = %+v, want k2", got)
	}
	if got := evalTestExpr(t, `items.find(i, i.qty > 99)?.id ?? "none"`, env, vars, StringType()); got.Str != "none" {
		t.Fatalf("find miss = %+v, want none", got)
	}
	if got := evalTestExpr(t, `items.count(i, i.qty >= 5)`, env, vars, IntType()); got.Int != 2 {
		t.Fatalf("count = %+v, want 2", got)
	}
}

func TestOperatorsExtStringsObjectsMathAndDates(t *testing.T) {
	env := StaticEnv{
		"obj": MapType(AnyType()),
		"a":   NewObjectType("A", map[string]FieldSpec{"x": {Type: IntType()}}),
		"b":   NewObjectType("B", map[string]FieldSpec{"y": {Type: StringType()}}),
	}
	vars := map[string]any{
		"obj": map[string]any{"b": 2, "a": 1, "c": 3},
		"a":   map[string]any{"x": 10},
		"b":   map[string]any{"y": "hi"},
	}

	if got := evalTestExpr(t, `replace("a-b-c", "-", "_")`, env, vars, StringType()); got.Str != "a_b_c" {
		t.Fatalf("replace = %+v", got)
	}
	if got := evalTestExpr(t, `substring("你好世界FDE", 2, 2)`, env, vars, StringType()); got.Str != "世界" {
		t.Fatalf("substring = %+v, want 世界", got)
	}
	if got := evalTestExpr(t, `pad_left("42", 5, "0")`, env, vars, StringType()); got.Str != "00042" {
		t.Fatalf("pad_left = %+v", got)
	}
	if got := evalTestExpr(t, `pad_right("AB", 5, ".")`, env, vars, StringType()); got.Str != "AB..." {
		t.Fatalf("pad_right = %+v", got)
	}
	if got := evalTestExpr(t, `join(keys(obj), ",")`, env, vars, StringType()); got.Str != "a,b,c" {
		t.Fatalf("keys = %+v, want sorted a,b,c", got)
	}
	if got := evalTestExpr(t, `size(values(obj))`, env, vars, IntType()); got.Int != 3 {
		t.Fatalf("values = %+v", got)
	}
	if got := evalTestExpr(t, `merge(a, b).y`, env, vars, StringType()); got.Str != "hi" {
		t.Fatalf("merge = %+v", got)
	}
	if got := evalTestExpr(t, `size(keys(pick(obj, ["a", "c"])))`, env, vars, IntType()); got.Int != 2 {
		t.Fatalf("pick = %+v", got)
	}
	if got := evalTestExpr(t, `get(obj, "missing", "fallback")`, env, vars, StringType()); got.Str != "fallback" {
		t.Fatalf("get = %+v", got)
	}

	// Exact decimal floor / ceil / clamp
	if got := evalTestExpr(t, `floor(decimal("2.9"))`, env, vars, IntType()); got.Int != 2 {
		t.Fatalf("floor(2.9) = %+v", got)
	}
	if got := evalTestExpr(t, `floor(decimal("-2.1"))`, env, vars, IntType()); got.Int != -3 {
		t.Fatalf("floor(-2.1) = %+v, want -3", got)
	}
	if got := evalTestExpr(t, `ceil(decimal("2.1"))`, env, vars, IntType()); got.Int != 3 {
		t.Fatalf("ceil(2.1) = %+v, want 3", got)
	}
	if got := evalTestExpr(t, `ceil(decimal("-2.9"))`, env, vars, IntType()); got.Int != -2 {
		t.Fatalf("ceil(-2.9) = %+v, want -2", got)
	}
	if got := evalTestExpr(t, `clamp(150, 0, 100)`, env, vars, IntType()); got.Int != 100 {
		t.Fatalf("clamp = %+v", got)
	}

	// Deterministic UTC dates
	if got := evalTestExpr(t, `date_parse("2026-12-31")`, env, vars, StringType()); got.Str != "2026-12-31T00:00:00Z" {
		t.Fatalf("date_parse = %+v", got)
	}
	if got := evalTestExpr(t, `date_format("2026-12-31T08:30:05Z", "YYYY/MM/DD HH:mm")`, env, vars, StringType()); got.Str != "2026/12/31 08:30" {
		t.Fatalf("date_format = %+v", got)
	}
	if got := evalTestExpr(t, `date_add("2026-12-28T00:00:00Z", 3, "days")`, env, vars, StringType()); got.Str != "2026-12-31T00:00:00Z" {
		t.Fatalf("date_add = %+v", got)
	}
	if got := evalTestExpr(t, `date_diff("2026-12-31T00:00:00Z", "2026-12-28T00:00:00Z", "days")`, env, vars, IntType()); got.Int != 3 {
		t.Fatalf("date_diff = %+v", got)
	}
	if got := evalTestExpr(t, `date_truncate("2026-12-31T15:45:10Z", "month")`, env, vars, StringType()); got.Str != "2026-12-01T00:00:00Z" {
		t.Fatalf("date_truncate = %+v", got)
	}
	if got := evalTestExpr(t, `date_is_before("2026-12-28", "2026-12-31")`, env, vars, BoolType()); !got.Bool {
		t.Fatalf("date_is_before = %+v", got)
	}
}

func TestSecurityExtRegexAndSanitizers(t *testing.T) {
	if got := evalTestExpr(t, `matches("ORD-2026-001", "^ORD-[0-9]{4}-[0-9]{3}$")`, StaticEnv{}, nil, BoolType()); !got.Bool {
		t.Fatalf("matches valid = %+v", got)
	}
	if got := evalTestExpr(t, `mask_id_card("110101199001011234")`, StaticEnv{}, nil, StringType()); got.Str != "110***********1234" {
		t.Fatalf("mask_id_card = %q", got.Str)
	}
	if got := evalTestExpr(t, `mask_bank_card("6222 0202 0001 1234")`, StaticEnv{}, nil, StringType()); got.Str != "6222 **** **** 1234" {
		t.Fatalf("mask_bank_card = %q", got.Str)
	}

	// Overlong regex pattern must fail cleanly
	longPat := strings.Repeat("a", 300)
	ce, diags := CompileExpr("re.expr", `matches("aaa", pat)`, StaticEnv{"pat": StringType()}, BoolType(), ExprCheckOptions{})
	if HasErrors(diags) {
		t.Fatalf("unexpected compile err: %v", diags)
	}
	rt, _ := NewRuntime(RuntimeConfig{})
	if _, err := rt.EvalExpr(context.Background(), ce, map[string]any{"pat": longPat}); err == nil {
		t.Fatal("expected overlong regex pattern to be rejected")
	}

	// Oversized pad width must fail cleanly
	cePad, _ := CompileExpr("pad.expr", `pad_left("x", 99999, "0")`, StaticEnv{}, StringType(), ExprCheckOptions{})
	if _, err := rt.EvalExpr(context.Background(), cePad, nil); err == nil {
		t.Fatal("expected pad_left width > 1024 to be rejected")
	}
}

func TestClausesExtFlattenGroupBySkipAndIRRoundTrip(t *testing.T) {
	apiSrc := `
connector erp { protocol: http }
type Line {
  sku: string
  qty: int
  price_fen: int
}
type Order {
  id: string
  store_id: string
  @pii
  id_card: string
  lines: list<Line>
}
endpoint erp.orders.list {
  connector: erp
  effect: read
  method: GET
  path: "/orders"
  input {}
  output: list<Order>
}
`
	flowSrc := `
import erp from "./erp.api"

/// 展平订单明细并按门店汇总，支持分页切片与脱敏
flow store_sales_summary {
  inputs {
    offset: int = 0
    limit: int = 10
  }

  fetch orders = erp.orders.list {
    with {}
  }

  view flat_lines = orders {
    flatten lines as line
    derive {
      masked_id: mask_id_card(id_card)
      line_total: line.qty * line.price_fen
    }
    omit [id_card, lines]
  }

  view by_store = flat_lines {
    group_by store_id {
      line_count: size(group)
      total_fen: sum(group.map(r, r.line_total))
      avg_fen: avg(group.map(r, r.line_total))
    }
    sort total_fen desc, store_id asc
    skip input.offset
    take input.limit
  }

  output {
    rows: by_store
    total_lines: size(flat_lines)
  }
}
`
	loader := MapSourceLoader{Files: map[string]string{"erp.api": apiSrc}}
	compiled, diags := CompileFlow("summary.flow", flowSrc, CheckOptions{SourceLoader: loader})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile failed: %v", diags)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"erp.orders.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{
					Data: ListValue([]Value{
						MapValue(map[string]Value{
							"id": StringValue("o1"), "store_id": StringValue("s1"), "id_card": StringValue("110101199001011234"),
							"lines": ListValue([]Value{
								MapValue(map[string]Value{"sku": StringValue("A"), "qty": IntValue(2), "price_fen": IntValue(500)}),
								MapValue(map[string]Value{"sku": StringValue("B"), "qty": IntValue(1), "price_fen": IntValue(1000)}),
							}),
						}),
						MapValue(map[string]Value{
							"id": StringValue("o2"), "store_id": StringValue("s2"), "id_card": StringValue("110101199001019999"),
							"lines": ListValue([]Value{
								MapValue(map[string]Value{"sku": StringValue("C"), "qty": IntValue(3), "price_fen": IntValue(1000)}),
							}),
						}),
					}),
				}, nil
			},
		},
	}

	rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
	res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"offset": 1, "limit": 1}})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if res.Output.Map["total_lines"].Int != 3 {
		t.Fatalf("total_lines = %+v, want 3", res.Output.Map["total_lines"])
	}
	rows := res.Output.Map["rows"].List
	// s2=3000 (rank 0 skipped), s1=2000 (rank 1 taken)
	if len(rows) != 1 || rows[0].Map["store_id"].Str != "s1" || rows[0].Map["total_fen"].Int != 2000 || rows[0].Map["line_count"].Int != 2 {
		t.Fatalf("unexpected grouped/skipped rows: %+v", rows)
	}

	// Verify JCS IR round-trip executes identically for flatten + group_by + skip
	irBytes, err := compiled.MarshalJCS()
	if err != nil {
		t.Fatalf("MarshalJCS failed: %v", err)
	}
	reloaded, err := LoadCompiledIR(irBytes, compiled.catalog, nil)
	if err != nil {
		t.Fatalf("LoadCompiledIR failed: %v", err)
	}
	res2, err := rt.Run(context.Background(), reloaded, RunRequest{Inputs: map[string]any{"offset": 1, "limit": 1}})
	if err != nil || !res2.Output.Equal(res.Output) {
		t.Fatalf("IR round-trip diverged: err=%v got=%+v want=%+v", err, res2, res)
	}
}
