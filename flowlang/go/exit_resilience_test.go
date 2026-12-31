package flowlang

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const resilienceTestAPI = `
connector erp { protocol: http }

type OrderDetail {
  id: string
  status: string
  last_refund_no?: string
  @pii
  buyer_phone: string
}

type PromoInfo {
  tag: string
}

type Quote {
  vendor: string
  price: int
}

type PaymentTx {
  tx_id: string
  status: string
}

type RefundOut {
  refund_no: string
}

endpoint erp.orders.get {
  connector: erp
  effect: read
  method: GET
  path: "/orders/{id}"
  input { id: string }
  output: OrderDetail
}

endpoint erp.promo.get {
  connector: erp
  effect: read
  method: GET
  path: "/promo"
  input { id: string }
  output: PromoInfo
}

endpoint erp.quote.a {
  connector: erp
  effect: read
  method: GET
  path: "/quote/a"
  input { sku: string }
  output: Quote
}

endpoint erp.quote.b {
  connector: erp
  effect: read
  method: GET
  path: "/quote/b"
  input { sku: string }
  output: Quote
}

endpoint erp.quote.c {
  connector: erp
  effect: read
  method: GET
  path: "/quote/c"
  input { sku: string }
  output: Quote
}

endpoint erp.payment.get {
  connector: erp
  effect: read
  method: GET
  path: "/payment"
  input { order_id: string }
  output: PaymentTx
}

endpoint erp.refund.create {
  connector: erp
  effect: write
  method: POST
  path: "/refunds"
  input { order_id: string, tx_id: string }
  output: RefundOut
}
`

func compileResilienceFlow(t *testing.T, flowSrc string, pol *CheckPolicy) *CompiledFlow {
	t.Helper()
	loader := MapSourceLoader{Files: map[string]string{"erp.api": resilienceTestAPI}}
	cf, diags := CompileFlow("resilience.flow", flowSrc, CheckOptions{SourceLoader: loader, Policy: pol})
	if HasErrors(diags) || cf == nil {
		t.Fatalf("CompileFlow failed: %v", diags)
	}
	return cf
}

type allowAllGate struct{}

func (allowAllGate) AuthorizeCommit(_ context.Context, _ CommitGateRequest) error { return nil }

func TestFatalNeverSwallowedByOnErrorNullOrSettle(t *testing.T) {
	flowWeak := `
import erp from "./erp.api"

/// 弱依赖 fetch 不可吞噬 401/400/预算超限
flow weak_fetch {
  inputs { id: string }
  fetch promo = erp.promo.get {
    with { id: input.id }
    on_error: null
  }
  output { tag: promo?.tag ?? "fallback" }
}
`
	cf := compileResilienceFlow(t, flowWeak, nil)

	t.Run("401 auth required is fatal and preserves Trace", func(t *testing.T) {
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.promo.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, HTTPStatusError(401, "oauth token expired")
				},
			},
		}})
		res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"id": "1"}})
		if err == nil || res == nil {
			t.Fatalf("expected non-nil failed RunResult + error, got res=%v err=%v", res, err)
		}
		if res.Status != StatusFailed || res.Error == nil || res.Error.Category != ErrCatAuthRequired {
			t.Fatalf("expected auth_required fatal error, got status=%s err=%+v", res.Status, res.Error)
		}
		if res.Trace.Budget.ReadCalls != 1 {
			t.Fatalf("expected Trace to preserve ReadCalls=1, got %+v", res.Trace)
		}
	})

	t.Run("400 contract error is fatal", func(t *testing.T) {
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.promo.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, HTTPStatusError(400, "invalid param")
				},
			},
		}})
		res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"id": "1"}})
		if err == nil || res == nil || res.Error.Category != ErrCatUpstreamRejected {
			t.Fatalf("expected upstream_rejected fatal error, got res=%+v err=%v", res, err)
		}
	})

	t.Run("404 and 503 are recoverable and recorded in DegradedFetches", func(t *testing.T) {
		for _, status := range []int{404, 503} {
			rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
				Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
					"erp.promo.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
						return nil, HTTPStatusError(status, "recoverable")
					},
				},
			}})
			res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"id": "1"}})
			if err != nil || res.Status != StatusOK || res.Output.Map["tag"].Str != "fallback" {
				t.Fatalf("status %d: expected degraded fallback, got res=%+v err=%v", status, res, err)
			}
			if len(res.Trace.DegradedFetches) != 1 || res.Trace.DegradedFetches[0].NodeID != "fetch:promo" {
				t.Fatalf("status %d: expected DegradedFetches=[fetch:promo], got %+v", status, res.Trace.DegradedFetches)
			}
		}
	})

	t.Run("BudgetExceededError is fatal even with on_error: null", func(t *testing.T) {
		flowTwo := `
import erp from "./erp.api"
/// 第二个 fetch 超出读预算不可被 on_error: null 吞噬
flow budget_two {
  inputs { id: string }
  fetch a = erp.promo.get { with { id: input.id } }
  fetch b = erp.promo.get { with { id: input.id }, on_error: null }
  output { t: b?.tag ?? a.tag }
}
`
		pol := DefaultCheckPolicy()
		pol.MaxReadCalls = 2
		cf2 := compileResilienceFlow(t, flowTwo, &pol)
		// Lower runtime policy read cap to 1 to trigger runtime BudgetExceededError on 2nd fetch
		cf2.policy.MaxReadCalls = 1
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.promo.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: MapValue(map[string]Value{"tag": StringValue("ok")})}, nil
				},
			},
		}})
		res, err := rt.Run(context.Background(), cf2, RunRequest{Inputs: map[string]any{"id": "1"}})
		if err == nil || res == nil || res.Error.Category != ErrCatBudgetExceeded {
			t.Fatalf("expected budget_exceeded fatal error, got res=%+v err=%v", res, err)
		}
	})

	t.Run("parallel settle never swallows 401 or parent cancel", func(t *testing.T) {
		flowSettle := `
import erp from "./erp.api"
/// parallel settle 严禁吞噬 401 或父级取消
flow settle_fatal {
  inputs { id: string }
  parallel {
    on_error: settle
    fetch a = erp.promo.get { with { id: input.id } }
    fetch b = erp.promo.get { with { id: input.id } }
  }
  output { t: a?.tag ?? b?.tag ?? "none" }
}
`
		cfS := compileResilienceFlow(t, flowSettle, nil)
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.promo.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, HTTPStatusError(401, "expired")
				},
			},
		}})
		res, err := rt.Run(context.Background(), cfS, RunRequest{Inputs: map[string]any{"id": "1"}})
		if err == nil || res == nil || res.Error.Category != ErrCatAuthRequired {
			t.Fatalf("expected settle to surface 401 fatal error, got res=%+v err=%v", res, err)
		}

		// Parent context already canceled
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		res2, err2 := rt.Run(canceledCtx, cfS, RunRequest{Inputs: map[string]any{"id": "1"}})
		if err2 == nil || res2 == nil || res2.Error.Category != ErrCatCanceled {
			t.Fatalf("expected settle to surface parent cancel, got res=%+v err=%v", res2, err2)
		}
	})
}

func TestFetchTimeoutMsAndParallelMixedStrongWeak(t *testing.T) {
	flowSrc := `
import erp from "./erp.api"

/// 强弱分支混排 + 单请求 timeout_ms
flow mixed_parallel {
  inputs { id: string }
  parallel {
    timeout_ms: 500
    fetch order = erp.orders.get { with { id: input.id } }
    fetch promo = erp.promo.get  { with { id: input.id }, timeout_ms: 30, on_error: null }
  }
  output {
    order_id: order.id
    promo_tag: promo?.tag ?? "none"
  }
}
`
	cf := compileResilienceFlow(t, flowSrc, nil)
	if len(cf.Plan().Stages) != 1 || len(cf.Plan().Stages[0]) != 2 {
		t.Fatalf("unexpected stages: %+v", cf.Plan().Stages)
	}
	if cf.Plan().Stages[0][0].Degradable || !cf.Plan().Stages[0][1].Degradable {
		t.Fatalf("expected order Degradable=false and promo Degradable=true, got %+v", cf.Plan().Stages[0])
	}

	rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"erp.orders.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{Data: MapValue(map[string]Value{
					"id": StringValue("ord-1"), "status": StringValue("paid"), "buyer_phone": StringValue("13800001111"),
				})}, nil
			},
			"erp.promo.get": func(ctx context.Context, _ TransportRequest) (*TransportResponse, error) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(2 * time.Second):
					return &TransportResponse{Data: MapValue(map[string]Value{"tag": StringValue("late")})}, nil
				}
			},
		},
	}})
	res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"id": "ord-1"}})
	if err != nil || res.Status != StatusOK {
		t.Fatalf("expected mixed parallel to succeed with degraded weak branch, got res=%+v err=%v", res, err)
	}
	if res.Output.Map["order_id"].Str != "ord-1" || res.Output.Map["promo_tag"].Str != "none" {
		t.Fatalf("unexpected output: %+v", res.Output)
	}
	if len(res.Trace.DegradedFetches) != 1 || res.Trace.DegradedFetches[0].NodeID != "fetch:promo" {
		t.Fatalf("expected degraded fetch:promo in trace, got %+v", res.Trace.DegradedFetches)
	}
}

func TestParallelMinOKQuorumAndNonBlockingSlowBranch(t *testing.T) {
	flowSrc := `
import erp from "./erp.api"

/// 3 选 2 法定人数并行询价
flow quote_quorum {
  inputs { sku: string }
  parallel {
    timeout_ms: 1000
    min_ok: 2
    fetch qa = erp.quote.a { with { sku: input.sku } }
    fetch qb = erp.quote.b { with { sku: input.sku } }
    fetch qc = erp.quote.c { with { sku: input.sku } }
  }
  let valid = compact([qa, qb, qc])
  output {
    cnt: size(valid)
    min_price: min_of(valid.map(q, q.price)) ?? 0
  }
}
`
	cf := compileResilienceFlow(t, flowSrc, nil)
	for _, call := range cf.Plan().Stages[0] {
		if !call.Degradable {
			t.Fatalf("expected all min_ok calls marked Degradable=true, got %+v", call)
		}
	}

	t.Run("returns immediately when 2 of 3 succeed despite unresponsive 3rd branch", func(t *testing.T) {
		unresponsiveDone := make(chan struct{})
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.quote.a": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: MapValue(map[string]Value{"vendor": StringValue("A"), "price": IntValue(120)})}, nil
				},
				"erp.quote.b": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: MapValue(map[string]Value{"vendor": StringValue("B"), "price": IntValue(105)})}, nil
				},
				"erp.quote.c": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					// Intentionally ignores ctx.Done() for 200ms to prove non-blocking early exit!
					time.Sleep(200 * time.Millisecond)
					close(unresponsiveDone)
					return &TransportResponse{Data: MapValue(map[string]Value{"vendor": StringValue("C"), "price": IntValue(99)})}, nil
				},
			},
		}})
		start := time.Now()
		res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"sku": "S1"}})
		elapsed := time.Since(start)
		if err != nil || res.Status != StatusOK {
			t.Fatalf("min_ok run failed: res=%+v err=%v", res, err)
		}
		if elapsed > 120*time.Millisecond {
			t.Fatalf("expected non-blocking early exit (<120ms), took %v", elapsed)
		}
		if res.Output.Map["cnt"].Int != 2 || res.Output.Map["min_price"].Int != 105 {
			t.Fatalf("unexpected quorum output: %+v", res.Output)
		}
		if len(res.Trace.DegradedFetches) != 1 || res.Trace.DegradedFetches[0].NodeID != "fetch:qc" {
			t.Fatalf("expected canceled qc in DegradedFetches, got %+v", res.Trace.DegradedFetches)
		}
		// Let detached goroutine finish cleanly under -race to verify zero late write race
		<-unresponsiveDone
	})

	t.Run("fails fast when min_ok becomes unreachable", func(t *testing.T) {
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.quote.a": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, HTTPStatusError(503, "down")
				},
				"erp.quote.b": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, HTTPStatusError(503, "down")
				},
				"erp.quote.c": func(ctx context.Context, _ TransportRequest) (*TransportResponse, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				},
			},
		}})
		res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"sku": "S1"}})
		if err == nil || res == nil || res.Error.Code != "E_RT_PARALLEL_MIN_OK" {
			t.Fatalf("expected E_RT_PARALLEL_MIN_OK, got res=%+v err=%v", res, err)
		}
	})

	t.Run("static validation rejects invalid min_ok combinations", func(t *testing.T) {
		loader := MapSourceLoader{Files: map[string]string{"erp.api": resilienceTestAPI}}
		badCases := []string{
			`import erp from "./erp.api"
/// min_ok 超过分支数
flow bad1 { parallel { min_ok: 3, fetch a = erp.quote.a { with { sku: "1" } } } output { n: 1 } }`,
			`import erp from "./erp.api"
/// min_ok 与 settle 不可混用
flow bad2 { parallel { min_ok: 1, on_error: settle, fetch a = erp.quote.a { with { sku: "1" } } } output { n: 1 } }`,
			`import erp from "./erp.api"
/// min_ok 与分支 on_error: null 不可混用
flow bad3 { parallel { min_ok: 1, fetch a = erp.quote.a { with { sku: "1" }, on_error: null } } output { n: 1 } }`,
		}
		for i, src := range badCases {
			if _, diags := CompileFlow("bad.flow", src, CheckOptions{SourceLoader: loader}); !HasErrors(diags) {
				t.Fatalf("case %d: expected compile error", i)
			}
		}
	})
}

func TestStagedRulesReturnWhenZeroWriteAndIRRoundTrip(t *testing.T) {
	flowSrc := `
import erp from "./erp.api"

/// 阶段化 rules 拦截 + 自动非空窄化 + return when 幂等早退 + 0 写保证
flow refund_order_safe {
  inputs { order_id: string }

  fetch order = erp.orders.get {
    with { id: input.order_id }
    timeout_ms: 1500
    on_error: null
  }

  rules {
    order_exists: {
      check: order != null
      message: "未找到订单 " + input.order_id
    }
  }

  return when order.status == "refunded" {
    order_id: order.id
    status: "already_refunded"
    refund_no: order.last_refund_no ?? "RF-HIST"
  }

  fetch payment = erp.payment.get {
    with { order_id: order.id }
  }

  rules {
    paid_check: {
      check: payment.status == "settled"
      message: "支付单未结算"
    }
  }

  commit {
    call: erp.refund.create
    with { order_id: order.id, tx_id: payment.tx_id }
  }

  output {
    order_id: order.id
    status: "refund_submitted"
    refund_no: commit.output.refund_no
  }
}
`
	cf := compileResilienceFlow(t, flowSrc, nil)
	irJSON, err := cf.MarshalJCS()
	if err != nil {
		t.Fatalf("MarshalJCS failed: %v", err)
	}
	reloaded, err := LoadCompiledIR(irJSON, cf.catalog, &cf.policy)
	if err != nil {
		t.Fatalf("LoadCompiledIR failed: %v", err)
	}

	for _, tc := range []struct {
		name string
		flow *CompiledFlow
	}{{"direct", cf}, {"ir_reloaded", reloaded}} {
		t.Run(tc.name, func(t *testing.T) {
			var downstreamCalls, writeCalls atomic.Int32
			makeRT := func(orderResp *TransportResponse, orderErr error, payStatus string, writeErr error) *Runtime {
				downstreamCalls.Store(0)
				writeCalls.Store(0)
				rt, _ := NewRuntime(RuntimeConfig{
					CommitGate: allowAllGate{},
					Transport: &MemoryTransport{
						Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
							"erp.orders.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
								return orderResp, orderErr
							},
							"erp.payment.get": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
								downstreamCalls.Add(1)
								return &TransportResponse{Data: MapValue(map[string]Value{
									"tx_id": StringValue("tx-1"), "status": StringValue(payStatus),
								})}, nil
							},
							"erp.refund.create": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
								writeCalls.Add(1)
								if writeErr != nil {
									return nil, writeErr
								}
								return &TransportResponse{Data: MapValue(map[string]Value{"refund_no": StringValue("RF-NEW")})}, nil
							},
						},
					},
				})
				return rt
			}

			// 1. Order 404 -> blocked at staged rules, 0 downstream calls, 0 writes
			rt1 := makeRT(nil, HTTPStatusError(404, "not found"), "settled", nil)
			res1, err := rt1.Run(context.Background(), tc.flow, RunRequest{Inputs: map[string]any{"order_id": "O404"}})
			if err != nil || res1.Status != StatusBlocked || res1.StoppedAt != "rules:order_exists" {
				t.Fatalf("expected StatusBlocked at order_exists, got res=%+v err=%v", res1, err)
			}
			if downstreamCalls.Load() != 0 || writeCalls.Load() != 0 {
				t.Fatalf("expected 0 downstream & 0 write calls, got down=%d write=%d", downstreamCalls.Load(), writeCalls.Load())
			}

			// 2. Order already refunded -> return when early exit, StatusOK + EarlyExit=true, 0 downstream & 0 writes (Run & DryRun!)
			refundedOrder := &TransportResponse{Data: MapValue(map[string]Value{
				"id": StringValue("O2"), "status": StringValue("refunded"),
				"last_refund_no": StringValue("RF-OLD"), "buyer_phone": StringValue("13800001111"),
			})}
			rt2 := makeRT(refundedOrder, nil, "settled", nil)
			res2, err := rt2.Run(context.Background(), tc.flow, RunRequest{Inputs: map[string]any{"order_id": "O2"}})
			if err != nil || res2.Status != StatusOK || !res2.EarlyExit || res2.Output.Map["refund_no"].Str != "RF-OLD" {
				t.Fatalf("expected early exit RF-OLD, got res=%+v err=%v", res2, err)
			}
			if downstreamCalls.Load() != 0 || writeCalls.Load() != 0 {
				t.Fatalf("expected 0 downstream & 0 write calls on return when")
			}
			dry2, err := rt2.DryRun(context.Background(), tc.flow, RunRequest{Inputs: map[string]any{"order_id": "O2"}})
			if err != nil || dry2.Status != StatusOK || !dry2.EarlyExit || dry2.PlannedCommit != nil {
				t.Fatalf("expected DryRun early exit with nil PlannedCommit, got %+v err=%v", dry2, err)
			}

			// 3. Normal refund -> executes commit
			paidOrder := &TransportResponse{Data: MapValue(map[string]Value{
				"id": StringValue("O3"), "status": StringValue("paid"), "buyer_phone": StringValue("13800001111"),
			})}
			rt3 := makeRT(paidOrder, nil, "settled", nil)
			res3, err := rt3.Run(context.Background(), tc.flow, RunRequest{Inputs: map[string]any{"order_id": "O3"}})
			if err != nil || res3.Status != StatusOK || res3.EarlyExit || res3.Output.Map["refund_no"].Str != "RF-NEW" {
				t.Fatalf("expected normal refund RF-NEW, got res=%+v err=%v", res3, err)
			}

			// 4. Commit error certainty: 400 -> definite, timeout -> unknown
			rt4 := makeRT(paidOrder, nil, "settled", HTTPStatusError(400, "bad refund"))
			res4, err4 := rt4.Run(context.Background(), tc.flow, RunRequest{Inputs: map[string]any{"order_id": "O3"}})
			if err4 == nil || res4.Error.Certainty != "definite" {
				t.Fatalf("expected definite commit failure, got res=%+v err=%v", res4, err4)
			}
			rt5 := makeRT(paidOrder, nil, "settled", context.DeadlineExceeded)
			res5, err5 := rt5.Run(context.Background(), tc.flow, RunRequest{Inputs: map[string]any{"order_id": "O3"}})
			if err5 == nil || res5.Error.Category != ErrCatCommitUncertain || res5.Error.Certainty != "unknown" {
				t.Fatalf("expected uncertain commit failure, got res=%+v err=%v", res5, err5)
			}
		})
	}
}

func TestReturnWhenStaticTaintUnificationAndNullNarrowing(t *testing.T) {
	loader := MapSourceLoader{Files: map[string]string{"erp.api": resilienceTestAPI}}

	t.Run("return when blocks @pii taint leak", func(t *testing.T) {
		src := `
import erp from "./erp.api"
/// return when 不可绕过 PII 污点审计
flow pii_leak_early {
  inputs { id: string }
  fetch order = erp.orders.get { with { id: input.id } }
  return when order.status == "refunded" {
    phone: order.buyer_phone
  }
  output { phone: mask_phone(order.buyer_phone) }
}
`
		_, diags := CompileFlow("pii.flow", src, CheckOptions{SourceLoader: loader})
		found := false
		for _, d := range diags {
			if d.Code == CodeSecTaintExposed {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected %s, got %v", CodeSecTaintExposed, diags)
		}
	})

	t.Run("return when rejects incompatible field type against main output", func(t *testing.T) {
		src := `
import erp from "./erp.api"
/// return when 字段类型必须与主 output 统一
flow bad_return_type {
  inputs { id: string }
  fetch order = erp.orders.get { with { id: input.id } }
  return when order.status == "refunded" {
    status: 123
  }
  output { status: "ok" }
}
`
		_, diags := CompileFlow("mismatch.flow", src, CheckOptions{SourceLoader: loader})
		found := false
		for _, d := range diags {
			if d.Code == CodeTypeMismatch && strings.Contains(d.Message, "return when") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected return when type mismatch, got %v", diags)
		}
	})

	t.Run("return when order == null narrows order to non-null afterward", func(t *testing.T) {
		src := `
import erp from "./erp.api"
/// return when order == null 自动将后续 order 窄化为非空
flow return_narrows_null {
  inputs { id: string }
  fetch order = erp.orders.get { with { id: input.id }, on_error: null }
  return when order == null {
    found: false
    status: "missing"
  }
  output {
    found: true
    status: order.status
  }
}
`
		cf := compileResilienceFlow(t, src, nil)
		if cf == nil {
			t.Fatal("expected compile success via automatic narrowing")
		}
	})
}
