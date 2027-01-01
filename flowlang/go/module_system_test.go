package flowlang

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func findDiagMsg(diags []Diagnostic, code string) string {
	for _, d := range diags {
		if d.Code == code {
			return d.Message
		}
	}
	return ""
}

func TestModuleSystem_LogicalRootsAndQualifiedTypesAndEndpoints(t *testing.T) {
	files := map[string]string{
		"apis/mall/orders.api": `
connector mall_http { protocol: http }
type Order { id: string, subtotal: decimal }
endpoint orders.get {
  connector: mall_http
  effect: read
  method: GET
  path: "/orders/get"
  input { id: string }
  output: Order
}
`,
		"fns/pricing/discount.fn": `
type DiscountResult { final_price: decimal, saved: decimal }
fn calc_discount(price: decimal, rate: decimal) -> DiscountResult = {
  final_price: price * rate,
  saved: price - (price * rate)
}
`,
		"flows/sub/enrich.flow": `
import mall from "api/mall/orders"
import pricing from "fn/pricing/discount"

flow order_enrich {
  inputs { order_id: string, rate: decimal = 0.8 }
  fetch ord = mall.orders.get { with { id: input.order_id } }
  let disc = pricing.calc_discount(ord.subtotal, input.rate)
  output {
    id: ord.id,
    final_price: disc.final_price,
    saved: disc.saved
  }
}
`,
	}

	parentFlow := `
import enrich from "flow/sub/enrich"
import pricing from "fn/pricing/discount"

type QuoteSummary {
  order_id: string
  detail: pricing.DiscountResult
}

flow refund_quote {
  inputs { order_id: string }
  use enriched = enrich { with { order_id: input.order_id, rate: 0.75 } }
  let local_disc = pricing.calc_discount(enriched.final_price, 0.9)
  output {
    order_id: enriched.id,
    enriched_final: enriched.final_price,
    double_discounted: local_disc.final_price
  }
}
`
	compiled, diags := CompileFlow("flows/mall/order/refund.flow", parentFlow, CheckOptions{
		SourceLoader: MapSourceLoader{Files: files},
	})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("expected clean compile from deeply nested flow, got: %v", diags)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"orders.get": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{
					Data: MapValue(map[string]Value{
						"id":       req.Params["id"],
						"subtotal": DecimalValue(DecimalFromInt(200)),
					}),
				}, nil
			},
		},
	}
	rt, err := NewRuntime(RuntimeConfig{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Run(context.Background(), compiled, RunRequest{
		Inputs: map[string]any{"order_id": "ORD-99"},
	})
	if err != nil {
		t.Fatalf("runtime failed: %v", err)
	}
	if res.Status != StatusOK {
		t.Fatalf("unexpected status: %+v", res)
	}
	// 200 * 0.75 = 150.00; 150.00 * 0.9 = 135.000
	if got := res.Output.Map["enriched_final"].Dec.String(); got != "150.00" {
		t.Fatalf("enriched_final = %s, want 150.00", got)
	}
	if got := res.Output.Map["double_discounted"].Dec.String(); got != "135.000" {
		t.Fatalf("double_discounted = %s, want 135.000", got)
	}
	if res.Trace.Budget.ReadCalls != 1 {
		t.Fatalf("expected 1 read call charged to shared budget, got %d", res.Trace.Budget.ReadCalls)
	}
}

func TestModuleSystem_WorkspaceAliasesAndCustomRoots(t *testing.T) {
	cfg := &ModuleConfig{
		Roots: ModuleRoots{API: "contracts", Fn: "libs", Flow: "workflows"},
		Aliases: map[string]string{
			"@common/*": "libs/common/*",
		},
	}
	files := map[string]string{
		"libs/common/money.fn": `
fn fen_to_yuan(fen: int) -> decimal = fen / 100
`,
		"contracts/shop.api": `
connector c { protocol: http }
type Item { price_fen: int }
endpoint shop.item {
  connector: c
  effect: read
  method: GET
  path: "/item"
  input {}
  output: Item
}
`,
	}
	flowSrc := `
import shop from "api/shop"
import money from "@common/money"

flow f {
  fetch item = shop.item { with {} }
  output { yuan: money.fen_to_yuan(item.price_fen) }
}
`
	compiled, diags := CompileFlow("workflows/demo.flow", flowSrc, CheckOptions{
		SourceLoader: MapSourceLoader{Files: files},
		ModuleConfig: cfg,
	})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile with custom roots & alias failed: %v", diags)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"shop.item": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{Data: MapValue(map[string]Value{"price_fen": IntValue(1250)})}, nil
			},
		},
	}
	rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
	res, err := rt.Run(context.Background(), compiled, RunRequest{})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if got := res.Output.Map["yuan"].Dec.String(); got != "12.5" {
		t.Fatalf("yuan = %s, want 12.5", got)
	}
}

func TestModuleSystem_PathValidationGuards(t *testing.T) {
	cases := []struct {
		name      string
		impPath   string
		wantCode  string
		wantValid bool
	}{
		{"parent traversal dotdot", "../secret.api", CodeImportInvalid, false},
		{"nested dotdot", "api/mall/../secret", CodeImportInvalid, false},
		{"backslash", `api\mall`, CodeImportInvalid, false},
		{"leading slash", "/apis/mall.api", CodeImportInvalid, false},
		{"empty path", "", CodeImportInvalid, false},
		{"trailing slash dir", "fn/common/", CodeImportInvalid, false},
		{"implicit index logical", "fn/common/index", CodeImportInvalid, false},
		{"implicit index relative", "./index.api", CodeImportInvalid, false},
		{"depth exactly 4 allowed", "fn/l1/l2/l3/l4/mod", "", true},
		{"depth 5 rejected", "fn/l1/l2/l3/l4/l5/mod", CodeImportInvalid, false},
		{"mismatched ext", "api/mall.fn", CodeImportInvalid, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, diag := ResolveImportPath("flows/a/b.flow", tc.impPath, nil)
			if tc.wantValid {
				if diag != nil || res == nil {
					t.Fatalf("expected valid resolution for %q, got diag=%v", tc.impPath, diag)
				}
				return
			}
			if diag == nil || diag.Code != tc.wantCode {
				t.Fatalf("ResolveImportPath(%q) diag=%+v, want code %s", tc.impPath, diag, tc.wantCode)
			}
		})
	}
}

func TestModuleSystem_TransitiveDAGAndCycleDetection(t *testing.T) {
	t.Run("transitive api->api and fn->fn", func(t *testing.T) {
		files := map[string]string{
			"apis/common.api": `
connector shared_http { protocol: http }
type Money { amount: decimal, currency: string }
`,
			"apis/orders.api": `
import common from "api/common"
type Order { id: string, total: common.Money }
endpoint orders.get {
  connector: shared_http
  effect: read
  method: GET
  path: "/orders/get"
  input { id: string }
  output: Order
}
`,
			"fns/tax.fn": `
fn calc_vat(x: decimal) -> decimal = x * 0.13
`,
			"fns/pricing.fn": `
import tax from "fn/tax"
fn helper_add(a: decimal, b: decimal) -> decimal = a + b
fn total_with_tax(x: decimal) -> decimal = helper_add(x, tax.calc_vat(x))
`,
		}
		flowSrc := `
import ord from "api/orders"
import pricing from "fn/pricing"

flow checkout {
  inputs { id: string }
  fetch o = ord.orders.get { with { id: input.id } }
  output {
    id: o.id,
    currency: o.total.currency,
    gross: pricing.total_with_tax(o.total.amount)
  }
}
`
		compiled, diags := CompileFlow("flows/checkout.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if HasErrors(diags) || compiled == nil {
			t.Fatalf("transitive compile failed: %v", diags)
		}
		transport := &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"orders.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{
						Data: MapValue(map[string]Value{
							"id": StringValue("o1"),
							"total": MapValue(map[string]Value{
								"amount":   DecimalValue(DecimalFromInt(100)),
								"currency": StringValue("CNY"),
							}),
						}),
					}, nil
				},
			},
		}
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
		res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"id": "o1"}})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if got := res.Output.Map["gross"].Dec.String(); got != "113.00" {
			t.Fatalf("gross = %s, want 113.00", got)
		}

		// Verify JCS IR round-trip preserves transitive fn calls!
		irBytes, err := compiled.MarshalJCS()
		if err != nil {
			t.Fatal(err)
		}
		reloaded, err := LoadCompiledIR(irBytes, compiled.catalog, nil)
		if err != nil {
			t.Fatalf("LoadCompiledIR failed: %v", err)
		}
		res2, err := rt.Run(context.Background(), reloaded, RunRequest{Inputs: map[string]any{"id": "o1"}})
		if err != nil || !res2.Output.Equal(res.Output) {
			t.Fatalf("IR roundtrip mismatch: err=%v out=%+v", err, res2)
		}
	})

	t.Run("fn cycle detection reports exact chain", func(t *testing.T) {
		files := map[string]string{
			"fns/a.fn": `import b from "fn/b"
fn fa(x: int) -> int = b.fb(x)`,
			"fns/b.fn": `import a from "fn/a"
fn fb(x: int) -> int = a.fa(x)`,
		}
		flowSrc := `
import a from "fn/a"
flow f { output { v: a.fa(1) } }
`
		_, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeCycleImport) {
			t.Fatalf("expected %s, got %v", CodeCycleImport, diags)
		}
		msg := findDiagMsg(diags, CodeCycleImport)
		if !strings.Contains(msg, "fns/a.fn -> fns/b.fn -> fns/a.fn") {
			t.Fatalf("expected exact cycle chain in message, got %q", msg)
		}
	})

	t.Run("api cycle detection", func(t *testing.T) {
		files := map[string]string{
			"apis/a.api": `import b from "api/b"
type A { x: string }`,
			"apis/b.api": `import a from "api/a"
type B { y: string }`,
		}
		flowSrc := `
import a from "api/a"
flow f { output { ok: true } }
`
		_, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeCycleImport) {
			t.Fatalf("expected %s for .api cycle, got %v", CodeCycleImport, diags)
		}
	})

	t.Run("flow cycle detection", func(t *testing.T) {
		files := map[string]string{
			"flows/a.flow": `import b from "flow/b"
flow a {
  use x = b { with {} }
  output { v: 1 }
}`,
			"flows/b.flow": `import a from "flow/a"
flow b {
  use y = a { with {} }
  output { v: 2 }
}`,
		}
		_, diags := CompileFlow("flows/a.flow", files["flows/a.flow"], CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeCycleImport) {
			t.Fatalf("expected %s for .flow cycle, got %v", CodeCycleImport, diags)
		}
	})
}

func TestModuleSystem_NamespaceCollisionIsolation(t *testing.T) {
	files := map[string]string{
		"fns/pricing.fn": `
fn calc(x: decimal) -> decimal = x * 0.9
fn only_pricing(x: decimal) -> decimal = x + 1
`,
		"fns/promo.fn": `
fn calc(x: decimal) -> decimal = x * 0.5
`,
	}

	t.Run("qualified calls resolve distinct colliding names", func(t *testing.T) {
		flowSrc := `
import pricing from "fn/pricing"
import promo from "fn/promo"

flow f {
  inputs { amount: decimal }
  output {
    p1: pricing.calc(input.amount),
    p2: promo.calc(input.amount),
    bare_ok: only_pricing(input.amount)
  }
}
`
		compiled, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if HasErrors(diags) || compiled == nil {
			t.Fatalf("compile failed: %v", diags)
		}
		rt, _ := NewRuntime(RuntimeConfig{})
		res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"amount": 100}})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if res.Output.Map["p1"].Dec.String() != "90.0" || res.Output.Map["p2"].Dec.String() != "50.0" || res.Output.Map["bare_ok"].Dec.String() != "101" {
			t.Fatalf("unexpected outputs: %+v", res.Output.Map)
		}
	})

	t.Run("ambiguous bare call is rejected", func(t *testing.T) {
		flowSrc := `
import pricing from "fn/pricing"
import promo from "fn/promo"

flow f {
  inputs { amount: decimal }
  output { bad: calc(input.amount) }
}
`
		_, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeSymbolShadowing) {
			t.Fatalf("expected %s for ambiguous bare call, got %v", CodeSymbolShadowing, diags)
		}
	})
}

func TestModuleSystem_VendorExportsWhitelistAndDeprecation(t *testing.T) {
	cfg := &ModuleConfig{
		Packages: map[string]VendorPackageConfig{
			"@isv/china-tax": {
				VendorDir: "vendor/@isv/china-tax",
				Exports: map[string]VendorExportSpec{
					"fn/tax": {
						From:       "fns/tax.fn",
						Symbols:    []string{"calc_vat"},
						Deprecated: "migrate to @isv/china-tax/fn/tax_v2",
					},
				},
			},
		},
	}
	files := map[string]string{
		"vendor/@isv/china-tax/fns/tax.fn": `
fn round_cny(x: decimal) -> decimal = round(x, 2)
fn calc_vat(x: decimal) -> decimal = round_cny(x * 0.13)
`,
		"vendor/@isv/china-tax/fns/internal.fn": `
fn secret(x: decimal) -> decimal = x
`,
	}

	t.Run("whitelisted symbol works and emits W_DEPRECATED", func(t *testing.T) {
		flowSrc := `
import tax from "@isv/china-tax/fn/tax"
flow f {
  inputs { amount: decimal }
  output { vat: tax.calc_vat(input.amount) }
}
`
		compiled, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
			ModuleConfig: cfg,
		})
		if HasErrors(diags) || compiled == nil {
			t.Fatalf("expected valid compile, got %v", diags)
		}
		if !hasDiagCode(diags, CodeWarnDeprecated) {
			t.Fatalf("expected %s warning, got %v", CodeWarnDeprecated, diags)
		}
		rt, _ := NewRuntime(RuntimeConfig{})
		res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"amount": 100}})
		if err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if res.Output.Map["vat"].Dec.String() != "13.00" {
			t.Fatalf("vat = %s, want 13.00", res.Output.Map["vat"].Dec.String())
		}
	})

	t.Run("non-whitelisted symbol rejected with E_SYMBOL_NOT_EXPORTED", func(t *testing.T) {
		flowSrc := `
import tax from "@isv/china-tax/fn/tax"
flow f {
  inputs { amount: decimal }
  output { r: tax.round_cny(input.amount) }
}
`
		_, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
			ModuleConfig: cfg,
		})
		if !hasDiagCode(diags, CodeSymbolNotExported) {
			t.Fatalf("expected %s, got %v", CodeSymbolNotExported, diags)
		}
	})

	t.Run("unexported vendor module rejected with E_MODULE_NOT_EXPORTED", func(t *testing.T) {
		flowSrc := `
import sec from "@isv/china-tax/fn/internal"
flow f { output { ok: true } }
`
		_, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
			ModuleConfig: cfg,
		})
		if !hasDiagCode(diags, CodeModuleNotExported) {
			t.Fatalf("expected %s, got %v", CodeModuleNotExported, diags)
		}
	})

	t.Run("undeclared package rejected with E_IMPORT_INVALID", func(t *testing.T) {
		flowSrc := `
import x from "@unknown/pkg/fn/tax"
flow f { output { ok: true } }
`
		_, diags := CompileFlow("flows/f.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
			ModuleConfig: cfg,
		})
		if !hasDiagCode(diags, CodeImportInvalid) {
			t.Fatalf("expected %s, got %v", CodeImportInvalid, diags)
		}
	})
}

func TestModuleSystem_SubflowBudgetTaintWriteGuardAndWhen(t *testing.T) {
	baseAPI := `
connector crm { protocol: http }
type Customer {
  id: string
  phone: string @pii
}
endpoint crm.customers.list {
  connector: crm
  effect: read
  method: GET
  path: "/customers"
  input {}
  output: list<Customer>
}
endpoint crm.customers.update {
  connector: crm
  effect: write
  method: POST
  path: "/customers/update"
  input { id: string }
  output: Customer
}
`
	readSubflow := `
import crm from "api/crm"
flow fetch_customer {
  inputs { idx: int = 0 }
  fetch customers = crm.customers.list {
    with {}
    paginate { max_pages: 5 }
  }
  output {
    first_phone: customers.items[input.idx].phone
  }
}
`
	writeSubflow := `
import crm from "api/crm"
flow mutating_sub {
  inputs { id: string }
  commit {
    call: crm.customers.update
    with { id: input.id }
  }
}
`

	t.Run("sub-flow with commit is strictly rejected", func(t *testing.T) {
		files := map[string]string{
			"apis/crm.api":         baseAPI,
			"flows/sub/write.flow": writeSubflow,
		}
		parent := `
import mut from "flow/sub/write"
flow main_flow {
  inputs { id: string }
  use res = mut { with { id: input.id } }
  output { ok: true }
}
`
		_, diags := CompileFlow("flows/main.flow", parent, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeSubflowWriteForbidden) {
			t.Fatalf("expected %s, got %v", CodeSubflowWriteForbidden, diags)
		}
	})

	t.Run("budget accumulation blocks sub-flow read-call cap bypass", func(t *testing.T) {
		files := map[string]string{
			"apis/crm.api":         baseAPI,
			"flows/sub/fetch.flow": readSubflow,
		}
		parent := `
import crm from "api/crm"
import sub from "flow/sub/fetch"
flow main_flow {
  fetch direct = crm.customers.list { with {} }
  use cust = sub { with { idx: 0 } }
  output { masked: mask_phone(cust.first_phone) }
}
`
		pol := DefaultCheckPolicy()
		pol.MaxReadCalls = 5 // direct(1) + sub(5) = 6 > 5
		_, diags := CompileFlow("flows/main.flow", parent, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
			Policy:       &pol,
		})
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s when parent+subflow exceeds MaxReadCalls, got %v", CodeBudgetExceeded, diags)
		}

		// With MaxReadCalls = 6, it compiles and Plan accumulates WorstCaseReadCalls == 6!
		pol.MaxReadCalls = 6
		compiled, diags2 := CompileFlow("flows/main.flow", parent, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
			Policy:       &pol,
		})
		if HasErrors(diags2) || compiled == nil {
			t.Fatalf("expected compile to succeed with MaxReadCalls=6, got %v", diags2)
		}
		plan := compiled.Plan()
		if plan.WorstCaseReadCalls != 6 {
			t.Fatalf("WorstCaseReadCalls = %d, want 6", plan.WorstCaseReadCalls)
		}
		if len(plan.Subflows) != 1 || plan.Subflows[0].WorstCaseReadCalls != 5 || plan.Subflows[0].FlowName != "fetch_customer" {
			t.Fatalf("unexpected plan.Subflows: %+v", plan.Subflows)
		}
	})

	t.Run("taint propagates from sub-flow output to parent", func(t *testing.T) {
		files := map[string]string{
			"apis/crm.api":         baseAPI,
			"flows/sub/fetch.flow": readSubflow,
		}
		leakingParent := `
import sub from "flow/sub/fetch"
flow leak_parent {
  use cust = sub { with { idx: 0 } }
  output { raw_phone: cust.first_phone }
}
`
		_, diags := CompileFlow("flows/leak.flow", leakingParent, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeSecTaintExposed) {
			t.Fatalf("expected %s when parent leaks sub-flow @pii, got %v", CodeSecTaintExposed, diags)
		}

		safeParent := `
import sub from "flow/sub/fetch"
flow safe_parent {
  inputs { run_sub: bool }
  use cust = sub {
    with { idx: 0 }
    when: input.run_sub
  }
  output { safe_phone: mask_phone(cust?.first_phone ?? "00000000000") }
}
`
		compiled, diags2 := CompileFlow("flows/safe.flow", safeParent, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if HasErrors(diags2) || compiled == nil {
			t.Fatalf("expected masked parent to compile, got %v", diags2)
		}
		transport := &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"crm.customers.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{
						Data: ListValue([]Value{
							MapValue(map[string]Value{"id": StringValue("c1"), "phone": StringValue("13812345678")}),
						}),
					}, nil
				},
			},
		}
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
		// When run_sub == false, sub-flow is skipped -> 0 transport calls!
		resSkip, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"run_sub": false}})
		if err != nil {
			t.Fatalf("run (skip) failed: %v", err)
		}
		if len(transport.RecordedCalls()) != 0 {
			t.Fatalf("expected 0 transport calls when use.when=false, got %d", len(transport.RecordedCalls()))
		}
		if !strings.Contains(resSkip.Output.Map["safe_phone"].Str, "****") {
			t.Fatalf("unexpected masked fallback: %q", resSkip.Output.Map["safe_phone"].Str)
		}
		// When run_sub == true, sub-flow executes and phone is masked!
		resRun, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"run_sub": true}})
		if err != nil {
			t.Fatalf("run (exec) failed: %v", err)
		}
		if resRun.Output.Map["safe_phone"].Str != "138****5678" {
			t.Fatalf("safe_phone = %q, want 138****5678", resRun.Output.Map["safe_phone"].Str)
		}
	})

	t.Run("sub-flow nesting depth > 4 rejected", func(t *testing.T) {
		files := map[string]string{
			"flows/d1.flow": `import d2 from "flow/d2"
flow d1 { use r = d2 { with {} } output { v: r.v } }`,
			"flows/d2.flow": `import d3 from "flow/d3"
flow d2 { use r = d3 { with {} } output { v: r.v } }`,
			"flows/d3.flow": `import d4 from "flow/d4"
flow d3 { use r = d4 { with {} } output { v: r.v } }`,
			"flows/d4.flow": `import d5 from "flow/d5"
flow d4 { use r = d5 { with {} } output { v: r.v } }`,
			"flows/d5.flow": `flow d5 { output { v: 1 } }`,
		}
		root := `import d1 from "flow/d1"
flow root { use r = d1 { with {} } output { v: r.v } }`
		_, diags := CompileFlow("flows/root.flow", root, CheckOptions{
			SourceLoader: MapSourceLoader{Files: files},
		})
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for sub-flow depth 5, got %v", CodeBudgetExceeded, diags)
		}
	})
}

func TestModuleSystem_IDEProtocolSupport(t *testing.T) {
	modCfg := &ModuleConfig{
		Packages: map[string]VendorPackageConfig{
			"@isv/china-tax": {
				VendorDir: "vendor/@isv/china-tax",
				Exports: map[string]VendorExportSpec{
					"fn/tax": {
						From:    "fns/tax.fn",
						Symbols: []string{"calc_vat"},
					},
				},
			},
		},
	}
	apiSources := map[string]string{
		"apis/mall.api": `
connector c { protocol: http }
type Order { id: string, total: decimal }
endpoint mall.orders.get {
  connector: c
  effect: read
  method: GET
  path: "/o"
  input { id: string }
  output: Order
}
`,
	}
	fnSources := map[string]string{
		"fns/pricing.fn": `
/// Calculate VIP discount
fn calc_discount(x: decimal) -> decimal = x * 0.85
`,
		"vendor/@isv/china-tax/fns/tax.fn": `
fn hidden_helper(x: decimal) -> decimal = x
fn calc_vat(x: decimal) -> decimal = hidden_helper(x * 0.13)
`,
	}
	flowSources := map[string]string{
		"flows/sub/enrich.flow": `
import mall from "api/mall"
flow order_enrich {
  inputs { id: string }
  fetch o = mall.orders.get { with { id: input.id } }
  output { id: o.id, total: o.total }
}
`,
	}

	t.Run("complete inside import path string", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"op":            "complete",
			"file_kind":     "flow",
			"api_sources":   apiSources,
			"fn_sources":    fnSources,
			"flow_sources":  flowSources,
			"module_config": modCfg,
			"flow_source":   "import x from \"",
			"line":          1,
			"col":           16,
		})
		var resp struct {
			OK    bool                `json:"ok"`
			Items []IDECompletionItem `json:"items"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("import completion failed: %+v (err=%v)", resp, err)
		}
		labels := map[string]bool{}
		for _, it := range resp.Items {
			labels[it.Label] = true
		}
		for _, want := range []string{"api/mall", "fn/pricing", "flow/sub/enrich", "@isv/china-tax/fn/tax"} {
			if !labels[want] {
				t.Fatalf("missing logical import completion %q; got %+v", want, resp.Items)
			}
		}
	})

	t.Run("complete alias.fn respects vendor symbols whitelist", func(t *testing.T) {
		src := `import pricing from "fn/pricing"
import tax from "@isv/china-tax/fn/tax"
flow f { output { v: 1 } }
`
		req, _ := json.Marshal(map[string]any{
			"op":            "complete",
			"file_kind":     "flow",
			"fn_sources":    fnSources,
			"module_config": modCfg,
			"flow_source":   src,
			"prefix":        "tax.",
		})
		var resp struct {
			OK    bool                `json:"ok"`
			Items []IDECompletionItem `json:"items"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("alias.fn completion failed: %+v (err=%v)", resp, err)
		}
		hasCalcVat := false
		hasHidden := false
		for _, it := range resp.Items {
			if it.Label == "tax.calc_vat" {
				hasCalcVat = true
			}
			if it.Label == "tax.hidden_helper" {
				hasHidden = true
			}
		}
		if !hasCalcVat || hasHidden {
			t.Fatalf("expected only whitelisted tax.calc_vat, got %+v", resp.Items)
		}
	})

	t.Run("hover on fn module symbol and use keyword", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"op":         "hover",
			"symbol":     "pricing.calc_discount",
			"fn_sources": fnSources,
		})
		var resp struct {
			OK     bool   `json:"ok"`
			Detail string `json:"detail"`
			Doc    string `json:"doc"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("hover failed: %+v (err=%v)", resp, err)
		}
		if !strings.Contains(resp.Detail, "calc_discount") || !strings.Contains(resp.Doc, "VIP discount") {
			t.Fatalf("unexpected hover response: %+v", resp)
		}
	})

	t.Run("protocol check, plan, and dry_run_flow with sub-flow & fn_sources", func(t *testing.T) {
		mainSrc := `
import enrich from "flow/sub/enrich"
import pricing from "fn/pricing"
flow main_flow {
  inputs { id: string }
  use e = enrich { with { id: input.id } }
  output { id: e.id, vip: pricing.calc_discount(e.total) }
}
`
		planReq, _ := json.Marshal(map[string]any{
			"version": "v1",
			"method":  "plan",
			"params": map[string]any{
				"filename":      "flows/main.flow",
				"src":           mainSrc,
				"api_sources":   apiSources,
				"fn_sources":    fnSources,
				"flow_sources":  flowSources,
				"module_config": modCfg,
			},
		})
		var planResp ProtocolResponse
		if err := json.Unmarshal(HandleProtocolJSON(planReq), &planResp); err != nil || !planResp.OK {
			t.Fatalf("protocol plan failed: %+v (err=%v)", planResp, err)
		}

		dryReq, _ := json.Marshal(map[string]any{
			"op":            "dry_run_flow",
			"flow_name":     "flows/main.flow",
			"flow_source":   mainSrc,
			"api_sources":   apiSources,
			"fn_sources":    fnSources,
			"flow_sources":  flowSources,
			"module_config": modCfg,
			"inputs":        map[string]any{"id": "O-1"},
			"mocks": map[string]any{
				"mall.orders.get": map[string]any{
					"status": 200,
					"body":   map[string]any{"id": "O-1", "total": 100},
				},
			},
		})
		var dryResp struct {
			OK     bool           `json:"ok"`
			Output map[string]any `json:"output"`
			Error  string         `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(dryReq), &dryResp); err != nil || !dryResp.OK {
			t.Fatalf("dry_run_flow with sub-flow failed: %+v (err=%v)", dryResp, err)
		}
		if dryResp.Output["id"] != "O-1" {
			t.Fatalf("unexpected dry_run output: %+v", dryResp.Output)
		}
	})
}
