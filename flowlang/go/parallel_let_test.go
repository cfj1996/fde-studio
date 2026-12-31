package flowlang

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const parallelTestAPI = `
connector erp { protocol: http }

type Order {
  id: string
  amount_fen: int
  @pii
  buyer_phone: string
}

type Refund {
  order_id: string
  refund_fen: int
}

type RiskResult {
  level: string
  score: int
}

endpoint erp.orders.list {
  connector: erp
  effect: read
  method: GET
  path: "/orders"
  input {}
  output: list<Order>
}

endpoint erp.refunds.list {
  connector: erp
  effect: read
  method: GET
  path: "/refunds"
  input {}
  output: list<Refund>
}

endpoint erp.risk.eval {
  connector: erp
  effect: read
  method: POST
  path: "/risk/eval"
  input {
    net_fen: int
    high_risk: bool
    ids: list<string>
  }
  output: RiskResult
}

endpoint erp.risk.batch {
  connector: erp
  effect: read
  method: POST
  path: "/risk/batch"
  input {
    order_ids: list<string>
  }
  output: list<RiskResult>
}
`

func compileParallelTestFlow(t *testing.T, flowSrc string) *CompiledFlow {
	t.Helper()
	loader := MapSourceLoader{Files: map[string]string{"erp.api": parallelTestAPI}}
	cf, diags := CompileFlow("test.flow", flowSrc, CheckOptions{SourceLoader: loader})
	if HasErrors(diags) || cf == nil {
		t.Fatalf("CompileFlow failed: %v", diags)
	}
	return cf
}

func TestDefaultSequentialFetchExecution(t *testing.T) {
	flowSrc := `
import erp from "./erp.api"

/// 默认顺序执行两个独立 fetch
flow seq_default {
  fetch orders  = erp.orders.list  { with {} }
  fetch refunds = erp.refunds.list { with {} }

  output {
    order_cnt: size(orders)
    refund_cnt: size(refunds)
  }
}
`
	cf := compileParallelTestFlow(t, flowSrc)
	if len(cf.Plan().Stages) != 2 {
		t.Fatalf("expected 2 sequential stages, got %d: %+v", len(cf.Plan().Stages), cf.Plan().Stages)
	}

	var mu sync.Mutex
	var events []string
	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"erp.orders.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				mu.Lock()
				events = append(events, "orders:start")
				mu.Unlock()
				time.Sleep(15 * time.Millisecond)
				mu.Lock()
				events = append(events, "orders:end")
				mu.Unlock()
				return &TransportResponse{Data: ListValue([]Value{
					MapValue(map[string]Value{"id": StringValue("o1"), "amount_fen": IntValue(100), "buyer_phone": StringValue("13800001111")}),
				})}, nil
			},
			"erp.refunds.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				mu.Lock()
				events = append(events, "refunds:start")
				mu.Unlock()
				return &TransportResponse{Data: ListValue([]Value{})}, nil
			},
		},
	}
	rt, err := NewRuntime(RuntimeConfig{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Run(context.Background(), cf, RunRequest{})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if res.Output.Map["order_cnt"].Int != 1 || res.Output.Map["refund_cnt"].Int != 0 {
		t.Fatalf("unexpected output: %+v", res.Output)
	}
	gotOrder := strings.Join(events, ",")
	if gotOrder != "orders:start,orders:end,refunds:start" {
		t.Fatalf("expected strict sequential order, got %q", gotOrder)
	}
}

func TestParallelLetSummaryAndDownstreamFetchWithIRRoundTrip(t *testing.T) {
	flowSrc := `
import erp from "./erp.api"

/// 并行拉取订单与退款 -> let 局部作用域汇总 -> 下游风控评估
flow parallel_summary_risk {
  parallel {
    concurrency: 2
    timeout_ms: 2000
    on_error: fail_fast

    fetch orders  = erp.orders.list  { with {} }
    fetch refunds = erp.refunds.list { with {} }
  }

  let summary {
    gross_fen:  sum(orders.map(o, o.amount_fen))
    refund_fen: sum(refunds.map(r, r.refund_fen))
    net_fen:    gross_fen - refund_fen
    high_risk:  net_fen > 100000
  }

  let target_ids = unique(orders.map(o, o.id))

  fetch risk = erp.risk.eval {
    with {
      net_fen:   summary.net_fen
      high_risk: summary.high_risk
      ids:       target_ids
    }
  }

  output {
    gross_fen:  summary.gross_fen
    refund_fen: summary.refund_fen
    net_fen:    summary.net_fen
    high_risk:  summary.high_risk
    risk_level: risk.level
    risk_score: risk.score
  }
}
`
	cf := compileParallelTestFlow(t, flowSrc)
	if len(cf.Plan().Stages) != 2 || len(cf.Plan().Stages[0]) != 2 || len(cf.Plan().Stages[1]) != 1 {
		t.Fatalf("unexpected plan stages: %+v", cf.Plan().Stages)
	}

	makeTransport := func() *MemoryTransport {
		// Barrier proves orders and refunds truly execute concurrently!
		arrived := make(chan struct{}, 2)
		release := make(chan struct{})
		var once sync.Once
		waitPeer := func(ctx context.Context) error {
			arrived <- struct{}{}
			if len(arrived) == 2 {
				once.Do(func() { close(release) })
			}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.orders.list": func(ctx context.Context, _ TransportRequest) (*TransportResponse, error) {
					if err := waitPeer(ctx); err != nil {
						return nil, err
					}
					return &TransportResponse{Data: ListValue([]Value{
						MapValue(map[string]Value{"id": StringValue("o1"), "amount_fen": IntValue(80000), "buyer_phone": StringValue("13800001111")}),
						MapValue(map[string]Value{"id": StringValue("o2"), "amount_fen": IntValue(70000), "buyer_phone": StringValue("13800002222")}),
					})}, nil
				},
				"erp.refunds.list": func(ctx context.Context, _ TransportRequest) (*TransportResponse, error) {
					if err := waitPeer(ctx); err != nil {
						return nil, err
					}
					return &TransportResponse{Data: ListValue([]Value{
						MapValue(map[string]Value{"order_id": StringValue("o1"), "refund_fen": IntValue(20000)}),
					})}, nil
				},
				"erp.risk.eval": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
					if req.Params["net_fen"].Int != 130000 || !req.Params["high_risk"].Bool || len(req.Params["ids"].List) != 2 {
						return nil, errors.New("unexpected downstream risk params")
					}
					return &TransportResponse{Data: MapValue(map[string]Value{
						"level": StringValue("HIGH"),
						"score": IntValue(92),
					})}, nil
				},
			},
		}
	}

	// 1. Direct execution
	rt1, _ := NewRuntime(RuntimeConfig{Transport: makeTransport()})
	res1, err := rt1.Run(context.Background(), cf, RunRequest{})
	if err != nil {
		t.Fatalf("direct run failed: %v", err)
	}
	if res1.Output.Map["net_fen"].Int != 130000 || !res1.Output.Map["high_risk"].Bool || res1.Output.Map["risk_level"].Str != "HIGH" {
		t.Fatalf("unexpected direct output: %+v", res1.Output)
	}

	// 2. JCS IR round-trip execution
	irJSON, err := cf.MarshalJCS()
	if err != nil {
		t.Fatalf("MarshalJCS failed: %v", err)
	}
	reloaded, err := LoadCompiledIR(irJSON, cf.catalog, &cf.policy)
	if err != nil {
		t.Fatalf("LoadCompiledIR failed: %v", err)
	}
	if len(reloaded.Plan().Stages) != 2 || len(reloaded.Plan().Stages[0]) != 2 {
		t.Fatalf("reloaded plan stages mismatch: %+v", reloaded.Plan().Stages)
	}
	rt2, _ := NewRuntime(RuntimeConfig{Transport: makeTransport()})
	res2, err := rt2.Run(context.Background(), reloaded, RunRequest{})
	if err != nil {
		t.Fatalf("reloaded run failed: %v", err)
	}
	if res2.Output.Map["net_fen"].Int != 130000 || res2.Output.Map["risk_score"].Int != 92 {
		t.Fatalf("unexpected reloaded output: %+v", res2.Output)
	}
}

func TestParallelGovernanceConcurrencyTimeoutFailFastAndSettle(t *testing.T) {
	t.Run("concurrency cap bounds peak in-flight", func(t *testing.T) {
		flowSrc := `
import erp from "./erp.api"

/// 限制最大并发度为 2
flow capped_parallel {
  parallel {
    concurrency: 2
    fetch a = erp.orders.list  { with {} }
    fetch b = erp.orders.list  { with {} }
    fetch c = erp.refunds.list { with {} }
    fetch d = erp.refunds.list { with {} }
  }
  output {
    total: size(a) + size(b) + size(c) + size(d)
  }
}
`
		cf := compileParallelTestFlow(t, flowSrc)
		var inFlight, maxSeen atomic.Int32
		handler := func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			inFlight.Add(-1)
			return &TransportResponse{Data: ListValue([]Value{})}, nil
		}
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.orders.list":  handler,
				"erp.refunds.list": handler,
			},
		}})
		if _, err := rt.Run(context.Background(), cf, RunRequest{}); err != nil {
			t.Fatalf("run failed: %v", err)
		}
		if got := maxSeen.Load(); got > 2 {
			t.Fatalf("peak concurrency exceeded cap: got %d, want <= 2", got)
		}
	})

	t.Run("fail_fast cancels slow sibling", func(t *testing.T) {
		flowSrc := `
import erp from "./erp.api"

/// fail_fast 立即取消慢分支
flow ff_parallel {
  parallel {
    on_error: fail_fast
    fetch orders  = erp.orders.list  { with {} }
    fetch refunds = erp.refunds.list { with {} }
  }
  output { n: size(orders) }
}
`
		cf := compileParallelTestFlow(t, flowSrc)
		started := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.orders.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					<-started
					return nil, errors.New("orders upstream 500")
				},
				"erp.refunds.list": func(ctx context.Context, _ TransportRequest) (*TransportResponse, error) {
					started <- struct{}{}
					<-ctx.Done()
					canceled <- struct{}{}
					return nil, ctx.Err()
				},
			},
		}})
		if _, err := rt.Run(context.Background(), cf, RunRequest{}); err == nil {
			t.Fatal("expected fail_fast error")
		}
		select {
		case <-canceled:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("expected slow sibling context to be canceled by fail_fast")
		}
	})

	t.Run("timeout_ms cancels slow branch", func(t *testing.T) {
		flowSrc := `
import erp from "./erp.api"

/// parallel 整体超时控制
flow timeout_parallel {
  parallel {
    timeout_ms: 35
    fetch orders = erp.orders.list { with {} }
  }
  output { n: size(orders) }
}
`
		cf := compileParallelTestFlow(t, flowSrc)
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.orders.list": func(ctx context.Context, _ TransportRequest) (*TransportResponse, error) {
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(2 * time.Second):
						return &TransportResponse{Data: ListValue(nil)}, nil
					}
				},
			},
		}})
		if _, err := rt.Run(context.Background(), cf, RunRequest{}); err == nil {
			t.Fatal("expected timeout error")
		}
	})

	t.Run("settle degrades failed branch to null with static null safety", func(t *testing.T) {
		// 1. Unsafe use without ?? must fail compile
		unsafeFlow := `
import erp from "./erp.api"

/// 未处理 settle 可空类型必须被静态拦下
flow unsafe_settle {
  parallel {
    on_error: settle
    fetch orders  = erp.orders.list  { with {} }
    fetch refunds = erp.refunds.list { with {} }
  }
  output {
    n: size(refunds)
  }
}
`
		loader := MapSourceLoader{Files: map[string]string{"erp.api": parallelTestAPI}}
		if _, diags := CompileFlow("unsafe.flow", unsafeFlow, CheckOptions{SourceLoader: loader}); !HasErrors(diags) {
			t.Fatal("expected compile error when using settle branch without null handling")
		}

		// 2. Safe use with ?? succeeds and settles failed branch to null
		safeFlow := `
import erp from "./erp.api"

/// settle 容错降级
flow safe_settle {
  parallel {
    timeout_ms: 80
    on_error: settle
    fetch orders  = erp.orders.list  { with {} }
    fetch refunds = erp.refunds.list { with {} }
  }
  output {
    order_cnt:  size(orders ?? [])
    refund_cnt: size(refunds ?? [])
    degraded:   refunds == null
  }
}
`
		cf := compileParallelTestFlow(t, safeFlow)
		rt, _ := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"erp.orders.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: ListValue([]Value{
						MapValue(map[string]Value{"id": StringValue("o1"), "amount_fen": IntValue(100), "buyer_phone": StringValue("138")}),
					})}, nil
				},
				"erp.refunds.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, errors.New("refund service down")
				},
			},
		}})
		res, err := rt.Run(context.Background(), cf, RunRequest{})
		if err != nil {
			t.Fatalf("safe settle run failed: %v", err)
		}
		if res.Output.Map["order_cnt"].Int != 1 || res.Output.Map["refund_cnt"].Int != 0 || !res.Output.Map["degraded"].Bool {
			t.Fatalf("unexpected settle output: %+v", res.Output)
		}
	})
}

func TestInterleavedParallelViewAndForEachBatch(t *testing.T) {
	flowSrc := `
import erp from "./erp.api"

/// parallel -> view 过滤 -> for_each_batch 查下游风控
flow interleaved_pipeline {
  parallel {
    fetch orders  = erp.orders.list  { with {} }
    fetch refunds = erp.refunds.list { with {} }
  }

  view abnormal = orders {
    where amount_fen >= 50000
  }

  fetch batch_risk = erp.risk.batch {
    for_each_batch {
      from: abnormal
      pick: id
      distinct: true
      batch_size: 2
      max_batches: 5
      concurrency: 1
    }
    with { order_ids: batch }
  }

  output {
    abnormal_cnt: size(abnormal)
    risk_cnt:     size(batch_risk)
  }
}
`
	cf := compileParallelTestFlow(t, flowSrc)
	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"erp.orders.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{Data: ListValue([]Value{
					MapValue(map[string]Value{"id": StringValue("o1"), "amount_fen": IntValue(10000), "buyer_phone": StringValue("138")}),
					MapValue(map[string]Value{"id": StringValue("o2"), "amount_fen": IntValue(90000), "buyer_phone": StringValue("139")}),
				})}, nil
			},
			"erp.refunds.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{Data: ListValue(nil)}, nil
			},
			"erp.risk.batch": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
				ids := req.Params["order_ids"].List
				if len(ids) != 1 || ids[0].Str != "o2" {
					return nil, errors.New("expected only abnormal order o2 in batch")
				}
				return &TransportResponse{Data: ListValue([]Value{
					MapValue(map[string]Value{"level": StringValue("MEDIUM"), "score": IntValue(60)}),
				})}, nil
			},
		},
	}
	rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
	res, err := rt.Run(context.Background(), cf, RunRequest{})
	if err != nil {
		t.Fatalf("interleaved run failed: %v", err)
	}
	if res.Output.Map["abnormal_cnt"].Int != 1 || res.Output.Map["risk_cnt"].Int != 1 {
		t.Fatalf("unexpected interleaved output: %+v", res.Output)
	}

	// Verify IR round-trip preserves view-before-fetch order
	irJSON, err := cf.MarshalJCS()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadCompiledIR(irJSON, cf.catalog, &cf.policy)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := rt.Run(context.Background(), reloaded, RunRequest{})
	if err != nil {
		t.Fatalf("reloaded interleaved run failed: %v", err)
	}
	if res2.Output.Map["risk_cnt"].Int != 1 {
		t.Fatalf("unexpected reloaded interleaved output: %+v", res2.Output)
	}
}

func TestParallelAndLetStaticValidationAndTaint(t *testing.T) {
	loader := MapSourceLoader{Files: map[string]string{"erp.api": parallelTestAPI}}

	cases := []struct {
		name     string
		flowSrc  string
		wantCode string
	}{
		{
			name: "intra-parallel sibling dependency rejected",
			flowSrc: `
import erp from "./erp.api"
/// 非法同级并行依赖
flow bad_sibling {
  parallel {
    fetch orders = erp.orders.list { with {} }
    fetch risk = erp.risk.eval {
      with { net_fen: size(orders), high_risk: false, ids: [] }
    }
  }
  output { n: size(orders) }
}
`,
			wantCode: CodeCycleDAG,
		},
		{
			name: "let shadows reserved namespace",
			flowSrc: `
import erp from "./erp.api"
/// let 遮蔽保留字
flow bad_let_shadow {
  let input = 123
  output { v: 1 }
}
`,
			wantCode: CodeSymbolShadowing,
		},
		{
			name: "let inner field does not leak to outer scope",
			flowSrc: `
import erp from "./erp.api"
/// let 局部字段不外泄
flow bad_let_leak {
  let summary {
    inner_only: 42
  }
  output { v: inner_only }
}
`,
			wantCode: CodeSymbolUndefined,
		},
		{
			name: "pii taint propagates through let summary",
			flowSrc: `
import erp from "./erp.api"
/// PII 经由 let 汇总仍受污点追踪保护
flow bad_let_pii {
  fetch orders = erp.orders.list { with {} }
  let summary {
    first_phone: first(orders.map(o, o.buyer_phone)) ?? ""
  }
  output { phone: summary.first_phone }
}
`,
			wantCode: CodeSecTaintExposed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags := CompileFlow("bad.flow", tc.flowSrc, CheckOptions{SourceLoader: loader})
			found := false
			for _, d := range diags {
				if d.Code == tc.wantCode {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected diagnostic %s, got: %v", tc.wantCode, diags)
			}
		})
	}
}
