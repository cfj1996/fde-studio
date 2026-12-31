package flowlang

import (
	"context"
	"sync/atomic"
	"testing"
)

const sampleMallAPI = `
connector mall_erp {
  protocol: http
  pagination kp_page {
    style: page
    in: body
    max_size: 100
  }
}

type Order {
  id: string
  order_no: string
  status: string
  store_id?: string
  amount_fen: int
  cost_fen: int @confidential
}

type Store {
  id: string
  name: string
  @pii
  contact_phone: string
}

endpoint mall.orders.list {
  connector: mall_erp
  effect: read
  method: POST
  path: "/admin/orders/page"
  pagination: kp_page
  input {
    status?: string
    page_size: int = 50
  }
  output: list<Order>
}

endpoint mall.stores.batch_get {
  connector: mall_erp
  effect: read
  method: POST
  path: "/admin/stores/batch"
  input {
    store_ids: list<string>
  }
  output: list<Store>
}
`

const sampleOrdersFlow = `
import mall from "./mall.api"

fn fen_to_yuan(fen: int) -> decimal = fen / 100
fn store_label(s: { name?: string }?) -> string = s?.name ?? "未知门店"

/// 分页查询订单并关联门店
@title("订单与门店聚合查询")
flow orders_with_store {
  inputs {
    status?: string
    min_yuan?: decimal
    page_size: int = 50
  }

  fetch orders = mall.orders.list {
    with { status: input.status, page_size: input.page_size }
    paginate { max_pages: 10 }
  }

  fetch stores = mall.stores.batch_get {
    for_each_batch {
      from: orders
      pick: store_id
      distinct: true
      batch_size: 2
      max_batches: 10
      concurrency: 3
      on_overflow: error
    }
    with { store_ids: batch }
  }

  view enriched = orders {
    where input.min_yuan == null || fen_to_yuan(amount_fen) >= input.min_yuan
    attach stores on store_id == id as store
    derive {
      amount_yuan: fen_to_yuan(amount_fen)
      store_label: store_label(store)
    }
    omit [cost_fen, store.contact_phone]
    sort amount_yuan desc, id asc
    take input.page_size
  }

  output {
    items: enriched
    total: orders.total
    pages: orders.pages
    truncated: orders.truncated
  }
}
`

func TestE2EOrdersWithStoreAggregation(t *testing.T) {
	loader := MapSourceLoader{Files: map[string]string{"mall.api": sampleMallAPI}}
	compiled, diags := CompileFlow("orders.flow", sampleOrdersFlow, CheckOptions{SourceLoader: loader})
	if HasErrors(diags) {
		t.Fatalf("compile failed: %v", diags)
	}

	var totalCount int64 = 5
	var storeBatchCalls atomic.Int32
	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"mall.orders.list": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
				if req.Page == 1 {
					return &TransportResponse{
						Data: ListValue([]Value{
							MapValue(map[string]Value{"id": StringValue("o1"), "order_no": StringValue("NO1"), "status": StringValue("paid"), "store_id": StringValue("s1"), "amount_fen": IntValue(1990), "cost_fen": IntValue(900)}),
							MapValue(map[string]Value{"id": StringValue("o2"), "order_no": StringValue("NO2"), "status": StringValue("paid"), "store_id": StringValue("s1"), "amount_fen": IntValue(500), "cost_fen": IntValue(200)}),
							MapValue(map[string]Value{"id": StringValue("o3"), "order_no": StringValue("NO3"), "status": StringValue("paid"), "store_id": NullValue(), "amount_fen": IntValue(3000), "cost_fen": IntValue(1200)}),
						}),
						Total:   &totalCount,
						HasMore: true,
					}, nil
				}
				return &TransportResponse{
					Data: ListValue([]Value{
						MapValue(map[string]Value{"id": StringValue("o4"), "order_no": StringValue("NO4"), "status": StringValue("paid"), "store_id": StringValue("s2"), "amount_fen": IntValue(2500), "cost_fen": IntValue(1000)}),
						MapValue(map[string]Value{"id": StringValue("o5"), "order_no": StringValue("NO5"), "status": StringValue("paid"), "store_id": StringValue("s3"), "amount_fen": IntValue(1200), "cost_fen": IntValue(400)}),
					}),
					Total:   &totalCount,
					HasMore: false,
				}, nil
			},
			"mall.stores.batch_get": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
				storeBatchCalls.Add(1)
				ids := req.Params["store_ids"].List
				var out []Value
				for _, id := range ids {
					out = append(out, MapValue(map[string]Value{
						"id":            id,
						"name":          StringValue("门店-" + id.Str),
						"contact_phone": StringValue("13800138000"),
					}))
				}
				return &TransportResponse{Data: ListValue(out)}, nil
			},
		},
	}

	rt, err := NewRuntime(RuntimeConfig{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Run(context.Background(), compiled, RunRequest{
		Inputs: map[string]any{"status": "paid", "min_yuan": "10.00"},
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	// Distinct non-null store_ids are s1, s2, s3 (3 items) with batch_size=2 -> exactly 2 batch calls!
	if storeBatchCalls.Load() != 2 {
		t.Fatalf("expected 2 deduplicated store batch calls, got %d", storeBatchCalls.Load())
	}
	if res.Output.Kind != ValMap {
		t.Fatalf("expected composite object output, got %s", res.Output.Kind)
	}
	if res.Output.Map["total"].Int != 5 || res.Output.Map["pages"].Int != 2 || res.Output.Map["truncated"].Bool {
		t.Fatalf("unexpected pagination meta: %+v", res.Output.Map)
	}
	rows := res.Output.Map["items"].List
	// o2 (5.00) filtered out by min_yuan=10.00 -> 4 rows left, sorted desc: o3(30), o4(25), o1(19.9), o5(12)
	if len(rows) != 4 {
		t.Fatalf("expected 4 filtered rows, got %d", len(rows))
	}
	if rows[0].Map["id"].Str != "o3" || rows[0].Map["store_label"].Str != "未知门店" {
		t.Fatalf("unexpected first row: %+v", rows[0].Map)
	}
	if rows[1].Map["id"].Str != "o4" || rows[1].Map["store"].Map["name"].Str != "门店-s2" {
		t.Fatalf("unexpected second row: %+v", rows[1].Map)
	}
	if _, hasCost := rows[1].Map["cost_fen"]; hasCost {
		t.Fatal("cost_fen must be omitted")
	}
	if _, hasPhone := rows[1].Map["store"].Map["contact_phone"]; hasPhone {
		t.Fatal("store.contact_phone must be omitted")
	}

	// Verify T050: CompileFlow -> MarshalJCS -> LoadCompiledIR -> Runtime.Run produces identical output
	irBytes, err := compiled.MarshalJCS()
	if err != nil {
		t.Fatalf("MarshalJCS failed: %v", err)
	}
	reloaded, err := LoadCompiledIR(irBytes, compiled.catalog, nil)
	if err != nil {
		t.Fatalf("LoadCompiledIR failed: %v", err)
	}
	if reloaded.Digest() != compiled.Digest() {
		t.Fatalf("reloaded digest %s != %s", reloaded.Digest(), compiled.Digest())
	}
	resReloaded, err := rt.Run(context.Background(), reloaded, RunRequest{
		Inputs: map[string]any{"status": "paid", "min_yuan": "10.00"},
	})
	if err != nil {
		t.Fatalf("reloaded Run failed: %v", err)
	}
	if !resReloaded.Output.Equal(res.Output) {
		t.Fatalf("LoadCompiledIR execution output diverged:\n got: %+v\nwant: %+v", resReloaded.Output, res.Output)
	}
}

type stubCommitGate struct {
	err   error
	calls int
}

func (g *stubCommitGate) AuthorizeCommit(_ context.Context, _ CommitGateRequest) error {
	g.calls++
	return g.err
}

type stubAuditSink struct {
	failPhase string
	failErr   error
	events    []AuditEvent
}

func (a *stubAuditSink) Record(_ context.Context, ev AuditEvent) error {
	a.events = append(a.events, ev)
	if a.failPhase != "" && ev.Phase == a.failPhase {
		return a.failErr
	}
	return nil
}

const sampleWriteAPI = `
connector pricing {
  protocol: http
}

type Sku {
  id: string
  status: string
  cost_yuan: decimal @confidential
}

endpoint pricing.sku.get {
  connector: pricing
  effect: read
  method: GET
  path: "/skus/{sku_id}"
  input { sku_id: string }
  output: Sku
}

endpoint pricing.vip_price.set {
  connector: pricing
  effect: write
  method: POST
  path: "/skus/vip-price"
  input {
    sku_id: string
    tier: string
    new_price: decimal
    reason: string
  }
  output: { ok: bool, applied_price: decimal }
}
`

const sampleSetVipPriceFlow = `
import pricing from "./pricing.api"

/// 调整商品 VIP 价格并校验毛利与上架状态
@title("VIP 改价审批流")
flow set_vip_price {
  inputs {
    @len(min: 2, max: 32)
    sku_id: string
    @enum("gold", "platinum")
    tier: string
    @range(min: 1, max: 99999)
    new_price: decimal
    @len(min: 4, max: 100)
    reason: string
  }

  fetch sku = pricing.sku.get {
    with { sku_id: input.sku_id }
  }

  rules {
    must_be_active: {
      check: sku.status == "active"
      message: "SKU 必须处于在售状态"
    }
    above_cost: {
      check: input.new_price >= sku.cost_yuan
      message: "VIP 价格不得低于成本价"
    }
  }

  commit {
    call: pricing.vip_price.set
    with {
      sku_id: input.sku_id
      tier: input.tier
      new_price: input.new_price
      reason: input.reason
    }
  }
}
`

func TestE2EWriteFlowRulesDryRunAndCommitGate(t *testing.T) {
	loader := MapSourceLoader{Files: map[string]string{"pricing.api": sampleWriteAPI}}
	compiled, diags := CompileFlow("set_vip_price.flow", sampleSetVipPriceFlow, CheckOptions{SourceLoader: loader})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile failed: %v", diags)
	}
	if !compiled.Plan().HasCommit || compiled.Plan().WorstCaseWriteCalls != 1 {
		t.Fatalf("unexpected write plan: %+v", compiled.Plan())
	}

	writeCalls := 0
	skuStatus := "active"
	costYuan, _ := ParseDecimal("50.00")
	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"pricing.sku.get": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{
					Data: MapValue(map[string]Value{
						"id":        req.Params["sku_id"],
						"status":    StringValue(skuStatus),
						"cost_yuan": DecimalValue(costYuan),
					}),
				}, nil
			},
			"pricing.vip_price.set": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
				writeCalls++
				return &TransportResponse{
					Data: MapValue(map[string]Value{
						"ok":            BoolValue(true),
						"applied_price": req.Params["new_price"],
					}),
				}, nil
			},
		},
	}

	validInputs := map[string]any{
		"sku_id":    "SKU-001",
		"tier":      "gold",
		"new_price": "88.50",
		"reason":    "年度会员活动调价",
	}

	t.Run("input annotations reject invalid @range, @enum, @len before any I/O", func(t *testing.T) {
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
		for name, bad := range map[string]map[string]any{
			"range": {"sku_id": "SKU-001", "tier": "gold", "new_price": "0", "reason": "年度活动调价"},
			"enum":  {"sku_id": "SKU-001", "tier": "bronze", "new_price": "88", "reason": "年度活动调价"},
			"len":   {"sku_id": "SKU-001", "tier": "gold", "new_price": "88", "reason": "短"},
		} {
			if _, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: bad}); err == nil {
				t.Fatalf("case %s: expected input annotation error", name)
			}
		}
		if writeCalls != 0 {
			t.Fatalf("expected 0 writes on invalid input, got %d", writeCalls)
		}
	})

	t.Run("collects ALL rule violations simultaneously with 0 writes", func(t *testing.T) {
		skuStatus = "archived"
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport, CommitGate: &stubCommitGate{}})
		res, err := rt.Run(context.Background(), compiled, RunRequest{
			Inputs: map[string]any{"sku_id": "SKU-001", "tier": "gold", "new_price": "30.00", "reason": "低价测试原因"},
		})
		if err != nil {
			t.Fatalf("unexpected runtime error: %v", err)
		}
		if len(res.RuleViolations) != 2 {
			t.Fatalf("expected 2 collected rule violations, got %+v", res.RuleViolations)
		}
		if writeCalls != 0 {
			t.Fatalf("expected 0 writes when rules fail, got %d", writeCalls)
		}
		skuStatus = "active"
	})

	t.Run("DryRun returns PlannedCommit with guaranteed 0 writes", func(t *testing.T) {
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
		dr, err := rt.DryRun(context.Background(), compiled, RunRequest{Inputs: validInputs})
		if err != nil {
			t.Fatalf("DryRun failed: %v", err)
		}
		if dr.PlannedCommit == nil || dr.PlannedCommit.EndpointID != "pricing.vip_price.set" {
			t.Fatalf("expected PlannedCommit, got %+v", dr.PlannedCommit)
		}
		if writeCalls != 0 {
			t.Fatalf("DryRun must perform 0 writes, got %d", writeCalls)
		}
	})

	t.Run("missing or denied CommitGate fails closed with 0 writes", func(t *testing.T) {
		rtNoGate, _ := NewRuntime(RuntimeConfig{Transport: transport})
		if _, err := rtNoGate.Run(context.Background(), compiled, RunRequest{Inputs: validInputs}); err == nil {
			t.Fatal("expected fail-closed error without CommitGate")
		}
		audit := &stubAuditSink{}
		rtDenied, _ := NewRuntime(RuntimeConfig{
			Transport:  transport,
			CommitGate: &stubCommitGate{err: context.Canceled},
			AuditSink:  audit,
		})
		if _, err := rtDenied.Run(context.Background(), compiled, RunRequest{Inputs: validInputs}); err == nil {
			t.Fatal("expected denied CommitGate error")
		}
		if writeCalls != 0 {
			t.Fatalf("expected 0 writes when gate missing/denied, got %d", writeCalls)
		}
		if len(audit.events) != 1 || audit.events[0].Status != "denied" {
			t.Fatalf("expected denied audit event, got %+v", audit.events)
		}
	})

	t.Run("AuditSink write_intent failure fails closed with 0 writes", func(t *testing.T) {
		auditFail := &stubAuditSink{failPhase: "write_intent", failErr: context.DeadlineExceeded}
		rt, _ := NewRuntime(RuntimeConfig{
			Transport:  transport,
			CommitGate: &stubCommitGate{},
			AuditSink:  auditFail,
		})
		if _, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: validInputs}); err == nil {
			t.Fatal("expected fail-closed error when write_intent audit fails")
		}
		if writeCalls != 0 {
			t.Fatalf("expected 0 writes when audit fails, got %d", writeCalls)
		}
	})

	t.Run("authorized CommitGate executes exactly 1 write with two-phase audit events", func(t *testing.T) {
		gate := &stubCommitGate{}
		audit := &stubAuditSink{}
		rt, _ := NewRuntime(RuntimeConfig{
			Transport:  transport,
			CommitGate: gate,
			AuditSink:  audit,
		})
		res, err := rt.Run(context.Background(), compiled, RunRequest{
			Principal: Principal{TenantID: "t1", UserID: "admin@fde"},
			Inputs:    validInputs,
		})
		if err != nil {
			t.Fatalf("authorized Run failed: %v", err)
		}
		if writeCalls != 1 || gate.calls != 1 {
			t.Fatalf("expected 1 write and 1 gate call, got write=%d gate=%d", writeCalls, gate.calls)
		}
		if res.CommitOutcome == nil || !res.CommitOutcome.Executed || !res.CommitOutcome.Output.Map["ok"].Bool {
			t.Fatalf("unexpected commit outcome: %+v", res.CommitOutcome)
		}
		if len(audit.events) != 2 || audit.events[0].Phase != "write_intent" || audit.events[1].Phase != "write_result" || audit.events[1].Status != "succeeded" {
			t.Fatalf("expected two-phase audit events [write_intent, write_result], got %+v", audit.events)
		}
	})
}

