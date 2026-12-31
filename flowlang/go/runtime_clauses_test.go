package flowlang

import (
	"context"
	"fmt"
	"testing"
)

func TestRuntimeNineMemoryClausesAndHashJoin(t *testing.T) {
	orders := ListValue([]Value{
		MapValue(map[string]Value{"id": StringValue("o1"), "store_id": StringValue("s1"), "amount_fen": IntValue(1500), "cost_fen": IntValue(800)}),
		MapValue(map[string]Value{"id": StringValue("o2"), "store_id": StringValue("s2"), "amount_fen": IntValue(500), "cost_fen": IntValue(200)}),
		MapValue(map[string]Value{"id": StringValue("o3"), "store_id": StringValue("s1"), "amount_fen": IntValue(2500), "cost_fen": IntValue(1000)}),
		MapValue(map[string]Value{"id": StringValue("o4"), "store_id": StringValue("s9"), "amount_fen": IntValue(2000), "cost_fen": IntValue(900)}),
	})
	stores := ListValue([]Value{
		MapValue(map[string]Value{"id": StringValue("s1"), "name": StringValue("旗舰店"), "contact_phone": StringValue("13800138000")}),
		MapValue(map[string]Value{"id": StringValue("s2"), "name": StringValue("分店"), "contact_phone": StringValue("13900139000")}),
	})
	items := ListValue([]Value{
		MapValue(map[string]Value{"order_id": StringValue("o1"), "sku": StringValue("sku-a")}),
		MapValue(map[string]Value{"order_id": StringValue("o1"), "sku": StringValue("sku-b")}),
		MapValue(map[string]Value{"order_id": StringValue("o3"), "sku": StringValue("sku-c")}),
	})

	flowSrc := `
fn fen_to_yuan(fen: int) -> decimal = fen / 100
flow test_clauses {
  output orders {
    where amount_fen >= 1000
    attach stores on store_id == id as store
    attach_many items on id == order_id as line_items
    derive {
      amount_yuan: fen_to_yuan(amount_fen)
      store_name: store?.name ?? "未知门店"
    }
    omit [cost_fen, store.contact_phone]
    sort amount_yuan desc, id asc
    take 2
  }
}`
	ff, diags := ParseFlow("clauses.flow", flowSrc)
	if HasErrors(diags) {
		t.Fatalf("parse errors: %v", diags)
	}
	budget := NewExecutionBudget(10, 1, DefaultRuntimeLimits())
	env := &evalEnv{
		ctx:      context.Background(),
		budget:   budget,
		divScale: 8,
		rounding: RoundHalfUp,
		builtins: DefaultBuiltins(),
		funcs:    indexFnDecls(ff.Functions),
		globals: map[string]Value{
			"orders": orders,
			"stores": stores,
			"items":  items,
		},
	}
	res, err := execClauses(env, orders.List, ff.Flow.Output.Clauses)
	if err != nil {
		t.Fatalf("execClauses failed: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 rows after take 2, got %d", len(res))
	}
	// First row should be o3 (25.00), second o4 (20.00, store=null -> "未知门店")
	if res[0].Map["id"].Str != "o3" || res[0].Map["amount_yuan"].Dec.String() != "25" {
		t.Fatalf("unexpected row 0: %+v", res[0].Map)
	}
	if _, hasCost := res[0].Map["cost_fen"]; hasCost {
		t.Fatal("cost_fen should be omitted")
	}
	if _, hasPhone := res[0].Map["store"].Map["contact_phone"]; hasPhone {
		t.Fatal("store.contact_phone should be omitted")
	}
	if len(res[0].Map["line_items"].List) != 1 {
		t.Fatalf("expected 1 line_item on o3, got %d", len(res[0].Map["line_items"].List))
	}
	if res[1].Map["id"].Str != "o4" || res[1].Map["store_name"].Str != "未知门店" || !res[1].Map["store"].IsNull() {
		t.Fatalf("unexpected row 1: %+v", res[1].Map)
	}
}

func TestAttachDuplicateRightKeyErrors(t *testing.T) {
	orders := ListValue([]Value{
		MapValue(map[string]Value{"id": StringValue("o1"), "store_id": StringValue("s1")}),
	})
	dupStores := ListValue([]Value{
		MapValue(map[string]Value{"id": StringValue("s1"), "name": StringValue("A")}),
		MapValue(map[string]Value{"id": StringValue("s1"), "name": StringValue("B")}),
	})
	ff, diags := ParseFlow("dup.flow", `flow d { output orders { attach stores on store_id == id as store } }`)
	if HasErrors(diags) {
		t.Fatalf("parse error: %v", diags)
	}
	env := &evalEnv{
		ctx:      context.Background(),
		budget:   NewExecutionBudget(10, 1, DefaultRuntimeLimits()),
		divScale: 8,
		rounding: RoundHalfUp,
		builtins: DefaultBuiltins(),
		globals:  map[string]Value{"orders": orders, "stores": dupStores},
	}
	if _, err := execClauses(env, orders.List, ff.Flow.Output.Clauses); err == nil {
		t.Fatal("expected error on duplicate right key in 1:1 attach")
	}
}

func BenchmarkAttachOrdersStores(b *testing.B) {
	orders := make([]Value, 10000)
	for i := 0; i < 10000; i++ {
		orders[i] = MapValue(map[string]Value{
			"id":         StringValue(fmt.Sprintf("o-%d", i)),
			"store_id":   StringValue(fmt.Sprintf("s-%d", i%500)),
			"amount_fen": IntValue(int64(1000 + (i % 5000))),
		})
	}
	stores := make([]Value, 500)
	for i := 0; i < 500; i++ {
		stores[i] = MapValue(map[string]Value{
			"id":   StringValue(fmt.Sprintf("s-%d", i)),
			"name": StringValue(fmt.Sprintf("Store %d", i)),
		})
	}
	ff, diags := ParseFlow("bench.flow", `
flow bench {
  output orders {
    where amount_fen >= 1500
    attach stores on store_id == id as store
    derive { amount_yuan: amount_fen / 100 }
    sort amount_yuan desc
  }
}`)
	if HasErrors(diags) {
		b.Fatalf("parse errors: %v", diags)
	}
	lim := DefaultRuntimeLimits()
	lim.MaxRowsPerStage = 20000
	lim.MaxMemoryBytes = 256 * 1024 * 1024
	lim.MaxEvalSteps = 5000000

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env := &evalEnv{
			ctx:      context.Background(),
			budget:   NewExecutionBudget(10, 1, lim),
			divScale: 8,
			rounding: RoundHalfUp,
			builtins: DefaultBuiltins(),
			globals: map[string]Value{
				"orders": ListValue(orders),
				"stores": ListValue(stores),
			},
		}
		if _, err := execClauses(env, orders, ff.Flow.Output.Clauses); err != nil {
			b.Fatal(err)
		}
	}
}
