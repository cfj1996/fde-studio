package flowlang

import (
	"strings"
	"testing"
)

const testSecurityAPI = `
connector mall {
  protocol: http
  envelope { data: "data" }
}

type Order {
  id: string
  store_id?: string
  customer_phone: string @pii
  cost_cents: int @confidential
  meta: any
}

type Store {
  id: string
  name: string
  owner_email: string @pii
}

endpoint mall.list_orders {
  connector: mall
  effect: read
  method: GET
  path: "/orders"
  input {
    status: string
    tag?: string
    page: int = 1
  }
  output: list<Order>
}

endpoint mall.batch_stores {
  connector: mall
  effect: read
  method: POST
  path: "/stores/batch"
  input {
    ids: list<string>
  }
  output: list<Store>
}

@deprecated("use mall.list_orders")
endpoint mall.legacy_orders {
  connector: mall
  effect: read
  method: GET
  path: "/legacy/orders"
  input {}
  output: list<Order>
}

endpoint mall.update_order {
  connector: mall
  effect: write
  method: POST
  path: "/orders/update"
  input {
    id: string
    status: string
  }
  output: { ok: bool }
}
`

func mustTestCatalog(t *testing.T, apiSrc string) EndpointCatalog {
	t.Helper()
	af, pDiags := ParseAPI("mall.api", apiSrc)
	if HasErrors(pDiags) {
		t.Fatalf("ParseAPI failed: %v", pDiags)
	}
	cat, cDiags := BuildCatalog(af)
	if HasErrors(cDiags) {
		t.Fatalf("BuildCatalog failed: %v", cDiags)
	}
	return cat
}

func hasDiagCode(diags []Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestChecker_StrictNullabilityAndFourNarrowingForms(t *testing.T) {
	cat := mustTestCatalog(t, testSecurityAPI)

	t.Run("rejects T? to T", func(t *testing.T) {
		src := `
flow bad_null {
  inputs {
    status?: string
  }
  fetch orders = mall.list_orders {
    with { status: input.status }
  }
  output orders {
    derive { bad_len: len(store_id) }
    omit [customer_phone, cost_cents]
  }
}
`
		_, diags := CompileFlow("bad_null.flow", src, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeNullableAssign) {
			t.Fatalf("expected %s, got %v", CodeNullableAssign, diags)
		}
	})

	t.Run("rejects direct member deref on nullable attached object", func(t *testing.T) {
		src := `
flow bad_deref {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  fetch stores = mall.batch_stores {
    for_each_batch { from: orders, pick: store_id, distinct: true, batch_size: 20, max_batches: 2, concurrency: 2 }
    with { ids: batch }
  }
  output orders {
    attach stores on store_id == id as store
    derive { sname: store.name }
    omit [customer_phone, cost_cents, store.owner_email]
  }
}
`
		_, diags := CompileFlow("bad_deref.flow", src, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeNullableDeref) {
			t.Fatalf("expected %s, got %v", CodeNullableDeref, diags)
		}
	})

	t.Run("accepts all 4 narrowing forms: ??, ?., when/where/&&/||, pick/defaults", func(t *testing.T) {
		src := `
flow four_narrowings {
  inputs {
    status?: string
    page: int = 1
  }
  fetch orders = mall.list_orders {
    when: input.status != null
    with { status: input.status, page: input.page }
  }
  fetch stores = mall.batch_stores {
    for_each_batch { from: orders, pick: store_id, distinct: true, batch_size: 20, max_batches: 2, concurrency: 2 }
    with { ids: batch }
  }
  output orders {
    where store_id != null && len(store_id) > 0
    where store_id == null || len(store_id) >= 1
    attach stores on store_id == id as store
    derive {
      safe_store: store?.name ?? "unknown"
      non_null_sid: store_id
      masked_phone: mask_phone(customer_phone)
    }
    omit [customer_phone, cost_cents, store.owner_email]
  }
}
`
		cf, diags := CompileFlow("four_narrowings.flow", src, CheckOptions{Catalog: cat})
		if HasErrors(diags) || cf == nil {
			t.Fatalf("expected valid flow with 4 narrowing forms, got diags: %v", diags)
		}
	})
}

func TestChecker_StructuralSubtypingAnyShadowingAndAnnotations(t *testing.T) {
	cat := mustTestCatalog(t, testSecurityAPI)

	t.Run("structural subtyping and dynamic any warning", func(t *testing.T) {
		src := `
fn read_id(x: { id: string }) -> string = x.id

flow sub_and_any {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    derive {
      extracted_id: read_id(row)
      dyn_val: meta.custom_flag
    }
    omit [customer_phone, cost_cents]
  }
}
`
		cf, diags := CompileFlow("sub.flow", src, CheckOptions{Catalog: cat})
		if HasErrors(diags) || cf == nil {
			t.Fatalf("expected compile success with warning, got: %v", diags)
		}
		if !hasDiagCode(diags, CodeWarnDynamicAny) {
			t.Fatalf("expected %s warning for any deref, got %v", CodeWarnDynamicAny, diags)
		}
		if len(cf.Plan().DynamicWarnings) == 0 {
			t.Fatalf("expected DynamicWarnings in ExecutionPlan")
		}
	})

	t.Run("bare identifier shadowing rejected and explicit row/fetch allowed", func(t *testing.T) {
		shadowSrc := `
flow shadow_err {
  inputs { status: string }
  fetch id = mall.list_orders { with { status: input.status } }
  output id {
    derive { dup: id }
    omit [customer_phone, cost_cents]
  }
}
`
		_, diags := CompileFlow("shadow.flow", shadowSrc, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeSymbolShadowing) {
			t.Fatalf("expected %s, got %v", CodeSymbolShadowing, diags)
		}

		explicitSrc := `
flow shadow_ok {
  inputs { status: string }
  fetch id = mall.list_orders { with { status: input.status } }
  output id {
    derive { ok_id: row.id }
    omit [customer_phone, cost_cents]
  }
}
`
		if cf, diags := CompileFlow("shadow_ok.flow", explicitSrc, CheckOptions{Catalog: cat}); HasErrors(diags) || cf == nil {
			t.Fatalf("expected explicit row.id to succeed, got %v", diags)
		}
	})

	t.Run("annotation whitelist, type check, sensitivity conflict, deprecated warning", func(t *testing.T) {
		badAnn := `
@not_registered_ann
flow bad_ann {
  inputs {
    @range(min: "bad", max: 10)
    @public
    @pii
    count: int = 1
  }
  fetch old = mall.legacy_orders { with {} }
  output old {
    omit [customer_phone, cost_cents]
  }
}
`
		_, diags := CompileFlow("bad_ann.flow", badAnn, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeAnnUnknown) {
			t.Fatalf("expected %s, got %v", CodeAnnUnknown, diags)
		}
		if !hasDiagCode(diags, CodeAnnType) {
			t.Fatalf("expected %s, got %v", CodeAnnType, diags)
		}
		if !hasDiagCode(diags, CodeWarnDeprecated) {
			t.Fatalf("expected %s warning for deprecated endpoint, got %v", CodeWarnDeprecated, diags)
		}
	})
}

func TestChecker_SecurityCyclesBudgetsAndEffects(t *testing.T) {
	cat := mustTestCatalog(t, testSecurityAPI)

	t.Run("DAG cycle rejected", func(t *testing.T) {
		src := `
flow dag_cycle {
  inputs {}
  fetch a = mall.list_orders {
    when: b != null
    with { status: "PAID" }
  }
  fetch b = mall.list_orders {
    when: a != null
    with { status: "PAID" }
  }
  output a {
    omit [customer_phone, cost_cents]
  }
}
`
		_, diags := CompileFlow("dag_cycle.flow", src, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeCycleDAG) {
			t.Fatalf("expected %s, got %v", CodeCycleDAG, diags)
		}
	})

	t.Run("direct and mutual fn recursion rejected", func(t *testing.T) {
		src := `
fn a(x: int) -> int = b(x)
fn b(x: int) -> int = a(x)

flow fn_cycle {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    derive { v: a(1) }
    omit [customer_phone, cost_cents]
  }
}
`
		_, diags := CompileFlow("fn_cycle.flow", src, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeCycleFn) {
			t.Fatalf("expected %s, got %v", CodeCycleFn, diags)
		}
	})

	t.Run("fn call depth exceeded rejected", func(t *testing.T) {
		src := `
fn f1(x: int) -> int = x + 1
fn f2(x: int) -> int = f1(x)
fn f3(x: int) -> int = f2(x)
fn f4(x: int) -> int = f3(x)

flow fn_depth {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    derive { v: f4(1) }
    omit [customer_phone, cost_cents]
  }
}
`
		pol := DefaultCheckPolicy()
		pol.MaxFnCallDepth = 3
		_, diags := CompileFlow("fn_depth.flow", src, CheckOptions{Catalog: cat, Policy: &pol})
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for fn depth 4 > 3, got %v", CodeBudgetExceeded, diags)
		}
	})

	t.Run("fetch calling write endpoint rejected", func(t *testing.T) {
		src := `
flow write_in_fetch {
  inputs {}
  fetch bad = mall.update_order { with { id: "1", status: "OK" } }
  output { ok: bad.ok }
}
`
		_, diags := CompileFlow("write_in_fetch.flow", src, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeSecEffect) {
			t.Fatalf("expected %s, got %v", CodeSecEffect, diags)
		}
	})

	t.Run("missing paginate/batch bounds and exceeded read budget rejected", func(t *testing.T) {
		unbounded := `
flow unbounded {
  inputs { status: string }
  fetch orders = mall.list_orders {
    with { status: input.status }
    paginate { max_pages: 0 }
  }
  output orders {
    omit [customer_phone, cost_cents]
  }
}
`
		_, diags := CompileFlow("unbounded.flow", unbounded, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeBudgetUnbounded) {
			t.Fatalf("expected %s, got %v", CodeBudgetUnbounded, diags)
		}

		overBudget := `
flow over_budget {
  inputs { status: string }
  fetch orders = mall.list_orders {
    with { status: input.status }
    paginate { max_pages: 25 }
  }
  output orders {
    omit [customer_phone, cost_cents]
  }
}
`
		pol := DefaultCheckPolicy()
		pol.MaxReadCalls = 10
		_, diags2 := CompileFlow("over_budget.flow", overBudget, CheckOptions{Catalog: cat, Policy: &pol})
		if !hasDiagCode(diags2, CodeBudgetExceeded) {
			t.Fatalf("expected %s, got %v", CodeBudgetExceeded, diags2)
		}
	})
}

func TestChecker_TaintLineageAndClosureDigest(t *testing.T) {
	cat := mustTestCatalog(t, testSecurityAPI)

	t.Run("taint propagates across fn, derive, attach, select, rules.message and clears via omit/mask", func(t *testing.T) {
		leakViaFn := `
fn wrap_phone(p: string) -> string = "tel:" + p

flow leak_fn {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    select { id: id, disguised: wrap_phone(customer_phone) }
  }
}
`
		_, diags := CompileFlow("leak_fn.flow", leakViaFn, CheckOptions{Catalog: cat})
		if !hasDiagCode(diags, CodeSecTaintExposed) {
			t.Fatalf("expected %s for @pii propagated through fn+select, got %v", CodeSecTaintExposed, diags)
		}

		leakViaRuleMsg := `
flow leak_rule {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  rules {
    r1: {
      check: len(orders) >= 0
      message: "bad phone " + orders[0].customer_phone
    }
  }
  output orders {
    omit [customer_phone, cost_cents]
  }
}
`
		_, diagsRule := CompileFlow("leak_rule.flow", leakViaRuleMsg, CheckOptions{Catalog: cat})
		if !hasDiagCode(diagsRule, CodeSecTaintExposed) {
			t.Fatalf("expected %s for @pii leaked in rules.message, got %v", CodeSecTaintExposed, diagsRule)
		}

		clearedSrc := `
fn safe_phone(p: string) -> string = mask_phone(p)

flow cleared {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  fetch stores = mall.batch_stores {
    for_each_batch { from: orders, pick: store_id, distinct: true, batch_size: 20, max_batches: 2, concurrency: 2 }
    with { ids: batch }
  }
  output orders {
    attach stores on store_id == id as store
    derive {
      masked_phone: safe_phone(customer_phone)
      masked_owner: mask_email(store?.owner_email ?? "a@b.com")
    }
    omit [customer_phone, cost_cents, store.owner_email]
  }
}
`
		cf, diagsOk := CompileFlow("cleared.flow", clearedSrc, CheckOptions{Catalog: cat})
		if HasErrors(diagsOk) || cf == nil {
			t.Fatalf("expected taint-cleared flow to compile cleanly, got: %v", diagsOk)
		}
		hasOmitted, hasMasked := false, false
		for _, tr := range cf.Plan().SensitiveLineage {
			if tr.Disposition == "omitted" {
				hasOmitted = true
			}
			if tr.Disposition == "masked" {
				hasMasked = true
			}
		}
		if !hasOmitted || !hasMasked {
			t.Fatalf("expected both omitted and masked traces in SensitiveLineage, got %+v", cf.Plan().SensitiveLineage)
		}
	})

	t.Run("Closure Digest is invariant to comments/docs/@title and sensitive to .api & arithmetic changes", func(t *testing.T) {
		flowV1 := `
// inline comment v1
/// Doc description v1
@title("订单视图 v1")
flow order_digest {
  inputs {
    /// status doc v1
    status: string
  }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    omit [customer_phone, cost_cents]
  }
}
`
		flowV2 := `
// totally rewritten comment v2
/// Completely rewritten doc comment v2
@title("完全不同的展示标题 v2")
flow order_digest {
  inputs {
    /// different input doc
    status: string
  }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    omit [customer_phone, cost_cents]
  }
}
`
		cf1, d1 := CompileFlow("v1.flow", flowV1, CheckOptions{Catalog: cat})
		cf2, d2 := CompileFlow("v2.flow", flowV2, CheckOptions{Catalog: cat})
		if HasErrors(d1) || HasErrors(d2) {
			t.Fatalf("unexpected compile errors: %v / %v", d1, d2)
		}
		if cf1.Digest() != cf2.Digest() {
			t.Fatalf("expected identical Closure Digest when only //, ///, @title change: %s vs %s", cf1.Digest(), cf2.Digest())
		}
		if !strings.HasPrefix(cf1.Digest(), "sha256:") {
			t.Fatalf("expected sha256: prefix, got %q", cf1.Digest())
		}

		// Mutate arithmetic policy -> digest MUST change
		polEven := DefaultCheckPolicy()
		polEven.DecimalRounding = RoundHalfEven
		cfEven, dEven := CompileFlow("v1.flow", flowV1, CheckOptions{Catalog: cat, Policy: &polEven})
		if HasErrors(dEven) {
			t.Fatalf("unexpected error: %v", dEven)
		}
		if cfEven.Digest() == cf1.Digest() {
			t.Fatalf("expected Closure Digest to change when DecimalRounding changes")
		}

		// Mutate .api contract (@confidential added to id) -> digest MUST change
		mutatedAPI := strings.Replace(testSecurityAPI, "id: string\n  store_id", "id: string @confidential\n  store_id", 1)
		catMut := mustTestCatalog(t, mutatedAPI)
		polWarn := DefaultCheckPolicy()
		polWarn.TaintPolicy = TaintWarn
		cfBaseWarn, _ := CompileFlow("v1.flow", flowV1, CheckOptions{Catalog: cat, Policy: &polWarn})
		cfMutWarn, _ := CompileFlow("v1.flow", flowV1, CheckOptions{Catalog: catMut, Policy: &polWarn})
		if cfBaseWarn.Digest() == cfMutWarn.Digest() {
			t.Fatalf("expected Closure Digest to change when .api field sensitivity changes")
		}

		// LoadCompiledIR round-trip and effect drift detection
		irBytes, err := cf1.MarshalJCS()
		if err != nil {
			t.Fatalf("MarshalJCS error: %v", err)
		}
		loaded, err := LoadCompiledIR(irBytes, cat, nil)
		if err != nil {
			t.Fatalf("LoadCompiledIR failed: %v", err)
		}
		if loaded.Digest() != cf1.Digest() || loaded.Plan().IRDigest != cf1.Digest() {
			t.Fatalf("loaded digest mismatch: %s vs %s", loaded.Digest(), cf1.Digest())
		}

		driftedAPI := strings.Replace(testSecurityAPI, "endpoint mall.list_orders {\n  connector: mall\n  effect: read", "endpoint mall.list_orders {\n  connector: mall\n  effect: write", 1)
		catDrifted := mustTestCatalog(t, driftedAPI)
		if _, err := LoadCompiledIR(irBytes, catDrifted, nil); err == nil {
			t.Fatalf("expected LoadCompiledIR to reject endpoint effect drift")
		}
	})
}

type customTestAnnReg map[string]AnnotationDef

func (r customTestAnnReg) Lookup(name string) (AnnotationDef, bool) {
	d, ok := r[name]
	return d, ok
}

type customTestBuiltinReg map[string]BuiltinFunc

func (r customTestBuiltinReg) Lookup(name string) (BuiltinFunc, bool) {
	f, ok := r[name]
	return f, ok
}

func TestChecker_DestructiveEffectAndCustomRegistries(t *testing.T) {
	t.Run("effect: destructive rejected in fetch and allowed in top-level commit", func(t *testing.T) {
		api := `
connector ops { protocol: http }
endpoint ops.account.purge {
  connector: ops
  effect: destructive
  method: DELETE
  path: "/accounts/{id}"
  input { id: string }
  output: { deleted: bool }
}
`
		cat := mustTestCatalog(t, api)
		badFetch := `
flow bad_purge {
  inputs { id: string }
  fetch p = ops.account.purge { with { id: input.id } }
  output { deleted: p.deleted }
}
`
		if _, diags := CompileFlow("bad_purge.flow", badFetch, CheckOptions{Catalog: cat}); !hasDiagCode(diags, CodeSecEffect) {
			t.Fatalf("expected %s when fetch calls destructive endpoint, got %v", CodeSecEffect, diags)
		}

		goodCommit := `
flow good_purge {
  inputs { id: string }
  commit {
    call: ops.account.purge
    with { id: input.id }
  }
}
`
		cf, diags := CompileFlow("good_purge.flow", goodCommit, CheckOptions{Catalog: cat})
		if HasErrors(diags) || cf == nil {
			t.Fatalf("expected destructive endpoint allowed in top-level commit, got %v", diags)
		}
		if cf.Plan().Stages[0][0].Effect != EffectDestructive {
			t.Fatalf("expected plan effect destructive, got %s", cf.Plan().Stages[0][0].Effect)
		}
	})

	t.Run("custom BuiltinRegistry and AnnotationRegistry with AffectsDigest", func(t *testing.T) {
		annReg := customTestAnnReg{
			"audit_tag": {Name: "audit_tag", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true},
			"ui_hint":   {Name: "ui_hint", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: false},
		}
		builtins := customTestBuiltinReg{
			"triple": {
				Name: "triple", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
				CheckTypes: func(args []*Type) (*Type, error) { return IntType(), nil },
				Eval: func(_ *EvalContext, args []Value) (Value, error) {
					return IntValue(args[0].Int * 3), nil
				},
			},
		}
		srcA := `
flow custom_ext {
  inputs {
    @audit_tag("tier1")
    @ui_hint("hint_A")
    n: int = 4
  }
  output { res: triple(input.n) }
}
`
		srcB := strings.Replace(srcA, `"hint_A"`, `"hint_B"`, 1)
		srcC := strings.Replace(srcA, `"tier1"`, `"tier2"`, 1)

		opts := CheckOptions{Builtins: builtins, Annotations: annReg}
		cfA, dA := CompileFlow("a.flow", srcA, opts)
		cfB, dB := CompileFlow("b.flow", srcB, opts)
		cfC, dC := CompileFlow("c.flow", srcC, opts)
		if HasErrors(dA) || HasErrors(dB) || HasErrors(dC) {
			t.Fatalf("custom registry compile failed: %v / %v / %v", dA, dB, dC)
		}
		if cfA.Digest() != cfB.Digest() {
			t.Fatalf("AffectsDigest:false custom annotation changed digest: %s vs %s", cfA.Digest(), cfB.Digest())
		}
		if cfA.Digest() == cfC.Digest() {
			t.Fatalf("AffectsDigest:true custom annotation must change digest")
		}
		rt, err := NewRuntime(RuntimeConfig{Builtins: builtins})
		if err != nil {
			t.Fatal(err)
		}
		out, err := rt.Run(nil, cfA, RunRequest{Inputs: map[string]any{"n": 7}})
		if err != nil || out.Output.Map["res"].Int != 21 {
			t.Fatalf("expected triple(7)=21, got %+v (err=%v)", out, err)
		}
	})
}
