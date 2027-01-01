package flowlang

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPolicyAndDegradation_ConfigurableRulesAndPartialFailure(t *testing.T) {
	cat := mustTestCatalog(t, testSecurityAPI)

	t.Run("non-nil CheckPolicy and RuntimeLimits strictly reject <= 0 bounds", func(t *testing.T) {
		badPol := DefaultCheckPolicy()
		badPol.MaxASTNodes = 0
		src := `
flow tiny {
  inputs {}
  output { ok: true }
}
`
		_, diags := CompileFlow("tiny.flow", src, CheckOptions{Catalog: cat, Policy: &badPol})
		if !hasDiagCode(diags, CodePolicyInvalid) {
			t.Fatalf("expected %s for MaxASTNodes=0, got %v", CodePolicyInvalid, diags)
		}

		badLim := DefaultRuntimeLimits()
		badLim.MaxEvalSteps = -1
		if _, err := NewRuntime(RuntimeConfig{Limits: &badLim}); err == nil {
			t.Fatal("expected NewRuntime to reject MaxEvalSteps <= 0")
		}
		if _, err := NewRuntime(RuntimeConfig{}); err != nil {
			t.Fatalf("nil Limits must apply safe defaults, got: %v", err)
		}
	})

	t.Run("HalfUp vs HalfEven in compiled expression", func(t *testing.T) {
		polUp := DefaultCheckPolicy()
		polUp.DecimalDivScale = 1
		polUp.DecimalRounding = RoundHalfUp
		ceUp, d1 := CompileExpr("up.expr", `5 / 20`, StaticEnv{}, DecimalType(), ExprCheckOptions{Policy: &polUp})
		if HasErrors(d1) {
			t.Fatalf("CompileExpr failed: %v", d1)
		}

		polEven := DefaultCheckPolicy()
		polEven.DecimalDivScale = 1
		polEven.DecimalRounding = RoundHalfEven
		ceEven, d2 := CompileExpr("even.expr", `5 / 20`, StaticEnv{}, DecimalType(), ExprCheckOptions{Policy: &polEven})
		if HasErrors(d2) {
			t.Fatalf("CompileExpr failed: %v", d2)
		}

		rt, _ := NewRuntime(RuntimeConfig{})
		vUp, err := rt.EvalExpr(context.Background(), ceUp, nil)
		if err != nil || vUp.Dec.String() != "0.3" {
			t.Fatalf("HalfUp(5/20) = %v (err=%v), want 0.3", vUp, err)
		}
		vEven, err := rt.EvalExpr(context.Background(), ceEven, nil)
		if err != nil || vEven.Dec.String() != "0.2" {
			t.Fatalf("HalfEven(5/20) = %v (err=%v), want 0.2", vEven, err)
		}
	})

	t.Run("TaintWarn vs TaintBlock and RequireDocs", func(t *testing.T) {
		src := `
flow undoc_leak {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  output orders {
    omit [cost_cents]
  }
}
`
		polBlock := DefaultCheckPolicy()
		polBlock.TaintPolicy = TaintBlock
		polBlock.RequireDocs = true
		_, dBlock := CompileFlow("undoc.flow", src, CheckOptions{Catalog: cat, Policy: &polBlock})
		if !hasDiagCode(dBlock, CodeDocRequired) || !hasDiagCode(dBlock, CodeSecTaintExposed) {
			t.Fatalf("expected %s and %s, got %v", CodeDocRequired, CodeSecTaintExposed, dBlock)
		}

		polWarn := DefaultCheckPolicy()
		polWarn.TaintPolicy = TaintWarn
		cfWarn, dWarn := CompileFlow("undoc.flow", src, CheckOptions{Catalog: cat, Policy: &polWarn})
		if HasErrors(dWarn) || cfWarn == nil {
			t.Fatalf("TaintWarn should compile with warning, got: %v", dWarn)
		}
		if !hasDiagCode(dWarn, CodeWarnTaint) {
			t.Fatalf("expected %s warning, got %v", CodeWarnTaint, dWarn)
		}
	})

	t.Run("on_error: null widens static type to nullable and degrades gracefully at runtime", func(t *testing.T) {
		// Direct access without ?. or ?? must fail statically
		badOnErr := `
flow bad_degrade {
  inputs { status: string }
  fetch orders = mall.list_orders {
    with { status: input.status }
    on_error: null
  }
  output { first_id: orders[0].id }
}
`
		_, dBad := CompileFlow("bad_degrade.flow", badOnErr, CheckOptions{Catalog: cat})
		if !hasDiagCode(dBad, CodeNullableDeref) {
			t.Fatalf("expected %s on nullable on_error: null fetch, got %v", CodeNullableDeref, dBad)
		}

		goodOnErr := `
flow good_degrade {
  inputs { status: string }
  fetch orders = mall.list_orders {
    with { status: input.status }
    on_error: null
  }
  output {
    degraded: orders == null
    count: orders != null ? len(orders) : 0
  }
}
`
		cf, dGood := CompileFlow("good_degrade.flow", goodOnErr, CheckOptions{Catalog: cat})
		if HasErrors(dGood) || cf == nil {
			t.Fatalf("expected valid on_error: null flow, got %v", dGood)
		}
		if !cf.Plan().Stages[0][0].Degradable {
			t.Fatalf("expected PlanCall.Degradable == true")
		}

		transport := &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"mall.list_orders": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return nil, errors.New("upstream 503 timeout")
				},
			},
		}
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
		res, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"status": "paid"}})
		if err != nil {
			t.Fatalf("expected graceful degradation, got error: %v", err)
		}
		if !res.Output.Map["degraded"].Bool || res.Output.Map["count"].Int != 0 {
			t.Fatalf("unexpected degraded output: %+v", res.Output.Map)
		}
	})

	t.Run("for_each_batch partial failure cancels concurrent siblings and handles on_overflow", func(t *testing.T) {
		batchFlow := func(onOverflow string, maxBatches int) *CompiledFlow {
			src := fmt.Sprintf(`
flow batch_test {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  fetch stores = mall.batch_stores {
    for_each_batch {
      from: orders
      pick: store_id
      distinct: true
      batch_size: 1
      max_batches: %d
      concurrency: 3
      on_overflow: %s
    }
    with { ids: batch }
  }
  output { store_count: len(stores) }
}
`, maxBatches, onOverflow)
			cf, diags := CompileFlow("batch.flow", src, CheckOptions{Catalog: cat})
			if HasErrors(diags) || cf == nil {
				t.Fatalf("compile failed: %v", diags)
			}
			return cf
		}

		ordersList := ListValue([]Value{
			MapValue(map[string]Value{"id": StringValue("o1"), "store_id": StringValue("s1"), "customer_phone": StringValue("1"), "cost_cents": IntValue(1), "meta": NullValue()}),
			MapValue(map[string]Value{"id": StringValue("o2"), "store_id": StringValue("s2"), "customer_phone": StringValue("2"), "cost_cents": IntValue(2), "meta": NullValue()}),
			MapValue(map[string]Value{"id": StringValue("o3"), "store_id": StringValue("s3"), "customer_phone": StringValue("3"), "cost_cents": IntValue(3), "meta": NullValue()}),
		})

		// 1) Partial failure cancels concurrent sibling context
		var canceledSiblings atomic.Int32
		siblingEntered := make(chan struct{}, 2)
		transportFail := &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"mall.list_orders": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: ordersList}, nil
				},
				"mall.batch_stores": func(ctx context.Context, req TransportRequest) (*TransportResponse, error) {
					id := req.Params["ids"].List[0].Str
					if id == "s1" {
						select {
						case <-siblingEntered:
						case <-time.After(100 * time.Millisecond):
						}
						return nil, errors.New("batch s1 failed")
					}
					select {
					case siblingEntered <- struct{}{}:
					default:
					}
					select {
					case <-ctx.Done():
						canceledSiblings.Add(1)
						return nil, ctx.Err()
					case <-time.After(500 * time.Millisecond):
						return &TransportResponse{Data: ListValue(nil)}, nil
					}
				},
			},
		}
		rtFail, _ := NewRuntime(RuntimeConfig{Transport: transportFail})
		if _, err := rtFail.Run(context.Background(), batchFlow("error", 5), RunRequest{Inputs: map[string]any{"status": "paid"}}); err == nil {
			t.Fatal("expected partial batch failure error")
		}
		if canceledSiblings.Load() == 0 {
			t.Fatal("expected concurrent sibling batch to observe context cancellation")
		}

		// 2) on_overflow: error vs truncate
		transportOK := &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"mall.list_orders": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: ordersList}, nil
				},
				"mall.batch_stores": func(_ context.Context, req TransportRequest) (*TransportResponse, error) {
					id := req.Params["ids"].List[0]
					return &TransportResponse{Data: ListValue([]Value{
						MapValue(map[string]Value{"id": id, "name": StringValue("N"), "owner_email": StringValue("a@b.c")}),
					})}, nil
				},
			},
		}
		rtOK, _ := NewRuntime(RuntimeConfig{Transport: transportOK})
		if _, err := rtOK.Run(context.Background(), batchFlow("error", 2), RunRequest{Inputs: map[string]any{"status": "paid"}}); err == nil {
			t.Fatal("expected on_overflow: error when 3 batches > max_batches 2")
		}
		resTrunc, err := rtOK.Run(context.Background(), batchFlow("truncate", 2), RunRequest{Inputs: map[string]any{"status": "paid"}})
		if err != nil {
			t.Fatalf("on_overflow: truncate failed: %v", err)
		}
		if resTrunc.Output.Map["store_count"].Int != 2 {
			t.Fatalf("expected truncated 2 stores, got %+v", resTrunc.Output.Map)
		}
		if len(resTrunc.Trace.TruncatedFetches) != 1 || resTrunc.Trace.TruncatedFetches[0] != "stores" {
			t.Fatalf("expected ExecutionTrace.TruncatedFetches=[stores], got %+v", resTrunc.Trace.TruncatedFetches)
		}
	})
}

func TestProtocolEnvelope_AllSixMethodsAndErrors(t *testing.T) {
	callProto := func(req map[string]any) ProtocolResponse {
		b, _ := json.Marshal(req)
		raw := HandleProtocolJSON(b)
		var resp ProtocolResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("unmarshal protocol response failed: %v", err)
		}
		return resp
	}

	rAPI := callProto(map[string]any{
		"version": "v1", "method": "parse_api",
		"params": map[string]any{"filename": "mall.api", "src": sampleMallAPI},
	})
	if !rAPI.OK {
		t.Fatalf("parse_api failed: %+v", rAPI)
	}

	rFlow := callProto(map[string]any{
		"version": "v1", "method": "parse_flow",
		"params": map[string]any{"filename": "orders.flow", "src": sampleOrdersFlow},
	})
	if !rFlow.OK {
		t.Fatalf("parse_flow failed: %+v", rFlow)
	}

	flowParams := map[string]any{
		"filename": "orders.flow",
		"src":      sampleOrdersFlow,
		"files":    map[string]string{"mall.api": sampleMallAPI},
	}
	for _, method := range []string{"check_flow", "plan", "compile_flow"} {
		resp := callProto(map[string]any{"version": "v1", "method": method, "params": flowParams})
		if !resp.OK {
			t.Fatalf("protocol %s failed: %+v", method, resp)
		}
	}

	rEval := callProto(map[string]any{
		"version": "v1", "method": "eval_expr",
		"params": map[string]any{
			"filename": "calc.expr",
			"src":      "snowflake + 1",
			"env":      map[string]string{"snowflake": "int"},
			"expected": "int",
			"vars":     map[string]any{"snowflake": json.Number("9007199254740993")},
		},
	})
	if !rEval.OK {
		t.Fatalf("eval_expr failed: %+v", rEval)
	}
	// Verify lossless 64-bit integer in raw JSON output
	evalReqBytes, _ := json.Marshal(map[string]any{
		"version": "v1", "method": "eval_expr",
		"params": map[string]any{
			"filename": "calc.expr",
			"src":      "snowflake + 1",
			"env":      map[string]string{"snowflake": "int"},
			"expected": "int",
			"vars":     map[string]any{"snowflake": int64(9007199254740993)},
		},
	})
	rawResp := string(HandleProtocolJSON(evalReqBytes))
	if !strings.Contains(rawResp, "9007199254740994") {
		t.Fatalf("expected lossless 64-bit int 9007199254740994 in protocol response, got: %s", rawResp)
	}

	if rBad := callProto(map[string]any{"version": "v99", "method": "parse_api"}); rBad.OK || rBad.Error == "" {
		t.Fatalf("expected error for unsupported version, got %+v", rBad)
	}
	if rUnknown := callProto(map[string]any{"version": "v1", "method": "exec_shell"}); rUnknown.OK || rUnknown.Error == "" {
		t.Fatalf("expected error for unknown method, got %+v", rUnknown)
	}
}

func TestRedTeam_SecurityBombsAndIsolation(t *testing.T) {
	t.Run("path traversal imports blocked", func(t *testing.T) {
		for _, imp := range []string{`../secret.api`, `/etc/passwd`, `a/../../etc/passwd`} {
			src := fmt.Sprintf("import x from %q\nflow f { inputs {} output { ok: true } }\n", imp)
			_, diags := CompileFlow("evil.flow", src, CheckOptions{SourceLoader: MapSourceLoader{Files: map[string]string{}}})
			if !hasDiagCode(diags, CodeImportInvalid) {
				t.Fatalf("import %q should fail with %s, got %v", imp, CodeImportInvalid, diags)
			}
		}
	})

	t.Run(".api rejects hardcoded URLs and secrets", func(t *testing.T) {
		leakyAPI := `
connector bad {
  protocol: http
  base_url: "https://internal.prod.corp"
}
`
		_, diags := ParseAPI("bad.api", leakyAPI)
		if !hasDiagCode(diags, CodeSecEnvLeak) {
			t.Fatalf("expected %s for hardcoded URL in .api, got %v", CodeSecEnvLeak, diags)
		}
	})

	t.Run("AST node count and nesting depth bombs rejected statically", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("1")
		for i := 0; i < 60; i++ {
			sb.WriteString(" + 1")
		}
		pol := DefaultCheckPolicy()
		pol.MaxASTNodes = 50
		pol.MaxExprDepth = 20
		_, diags := CompileExpr("bomb.expr", sb.String(), StaticEnv{}, IntType(), ExprCheckOptions{Policy: &pol})
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for AST/depth bomb, got %v", CodeBudgetExceeded, diags)
		}
	})

	t.Run("fn diamond call amplification aborted by StepBudget", func(t *testing.T) {
		// f1 calls f0 twice, ..., f7 calls f6 twice -> 2^7 = 128 calls (depth 8 <= default 8)
		src := `
fn f0(x: int) -> int = x + 1
fn f1(x: int) -> int = f0(x) + f0(x)
fn f2(x: int) -> int = f1(x) + f1(x)
fn f3(x: int) -> int = f2(x) + f2(x)
fn f4(x: int) -> int = f3(x) + f3(x)
fn f5(x: int) -> int = f4(x) + f4(x)
fn f6(x: int) -> int = f5(x) + f5(x)
fn f7(x: int) -> int = f6(x) + f6(x)

flow diamond {
  inputs {}
  output { v: f7(1) }
}
`
		cf, diags := CompileFlow("diamond.flow", src, CheckOptions{})
		if HasErrors(diags) || cf == nil {
			t.Fatalf("compile failed: %v", diags)
		}
		lim := DefaultRuntimeLimits()
		lim.MaxEvalSteps = 100
		rt, _ := NewRuntime(RuntimeConfig{Limits: &lim})
		if _, err := rt.Run(context.Background(), cf, RunRequest{}); err == nil {
			t.Fatal("expected StepBudget abort on diamond fn amplification")
		}
	})

	t.Run("string concatenation memory bomb aborted by MaxMemoryBytes", func(t *testing.T) {
		src := `
fn dbl(s: string) -> string = s + s
fn quad(s: string) -> string = dbl(dbl(s))
fn hex16(s: string) -> string = quad(quad(s))
fn bomb(s: string) -> string = hex16(hex16(s))

flow mem_bomb {
  inputs { seed: string }
  output { out: bomb(input.seed) }
}
`
		cf, diags := CompileFlow("mem.flow", src, CheckOptions{})
		if HasErrors(diags) || cf == nil {
			t.Fatalf("compile failed: %v", diags)
		}
		lim := DefaultRuntimeLimits()
		lim.MaxMemoryBytes = 4096
		rt, _ := NewRuntime(RuntimeConfig{Limits: &lim})
		if _, err := rt.Run(context.Background(), cf, RunRequest{
			Inputs: map[string]any{"seed": strings.Repeat("A", 128)},
		}); err == nil {
			t.Fatal("expected MaxMemoryBytes abort on string concat bomb")
		}
	})

	t.Run("attach_many fan-out overflow blocked by MaxAttachFanoutPerRow", func(t *testing.T) {
		cat := mustTestCatalog(t, testSecurityAPI)
		src := `
flow fanout {
  inputs { status: string }
  fetch orders = mall.list_orders { with { status: input.status } }
  fetch stores = mall.batch_stores { with { ids: ["s1"] } }
  output orders {
    attach_many stores on store_id == id as matched_stores
    omit [customer_phone, cost_cents]
  }
}
`
		polWarn := DefaultCheckPolicy()
		polWarn.TaintPolicy = TaintWarn
		cf, diags := CompileFlow("fanout.flow", src, CheckOptions{Catalog: cat, Policy: &polWarn})
		if HasErrors(diags) || cf == nil {
			t.Fatalf("compile failed: %v", diags)
		}
		stores := make([]Value, 10)
		for i := range stores {
			stores[i] = MapValue(map[string]Value{"id": StringValue("s1"), "name": StringValue("dup"), "owner_email": StringValue("a@b.c")})
		}
		transport := &MemoryTransport{
			Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
				"mall.list_orders": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: ListValue([]Value{
						MapValue(map[string]Value{"id": StringValue("o1"), "store_id": StringValue("s1"), "customer_phone": StringValue("1"), "cost_cents": IntValue(1), "meta": NullValue()}),
					})}, nil
				},
				"mall.batch_stores": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					return &TransportResponse{Data: ListValue(stores)}, nil
				},
			},
		}
		lim := DefaultRuntimeLimits()
		lim.MaxAttachFanoutPerRow = 5
		rt, _ := NewRuntime(RuntimeConfig{Transport: transport, Limits: &lim})
		if _, err := rt.Run(context.Background(), cf, RunRequest{Inputs: map[string]any{"status": "paid"}}); err == nil {
			t.Fatal("expected MaxAttachFanoutPerRow overflow error")
		}
	})

	t.Run("malformed non-ASCII tokens terminate cleanly without infinite loop", func(t *testing.T) {
		_, diags := ParseFlow("fuzz.flow", "flow f { inputs { 名称: string } paginate { 坏: 1 } commit { 坏: 1 } }")
		if !hasDiagCode(diags, CodeSyntaxUnexpected) {
			t.Fatalf("expected %s on malformed Unicode tokens, got %v", CodeSyntaxUnexpected, diags)
		}
	})

	t.Run("2000-deep nested list type returns CodeBudgetExceeded without stack overflow", func(t *testing.T) {
		deepType := strings.Repeat("list<", 2000) + "int" + strings.Repeat(">", 2000)
		apiSrc := "type Bomb {\n  x: " + deepType + "\n}\n"
		_, diags := ParseAPI("deep_list.api", apiSrc)
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for 2000-deep list<...>, got %d diags: %v", CodeBudgetExceeded, len(diags), diags)
		}

		unclosed := "type Unclosed {\n  x: " + strings.Repeat("list<", 2000) + "int\n}\n"
		_, diags2 := ParseAPI("unclosed_list.api", unclosed)
		if !hasDiagCode(diags2, CodeBudgetExceeded) {
			t.Fatalf("expected %s for unclosed 2000-deep list<..., got %d diags", CodeBudgetExceeded, len(diags2))
		}
	})

	t.Run("2000-deep nested inline object type returns CodeBudgetExceeded", func(t *testing.T) {
		deepObj := strings.Repeat("{ a: ", 2000) + "int" + strings.Repeat(" }", 2000)
		apiSrc := "type ObjBomb {\n  x: " + deepObj + "\n}\n"
		_, diags := ParseAPI("deep_obj.api", apiSrc)
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for 2000-deep inline object type, got %d diags", CodeBudgetExceeded, len(diags))
		}
	})

	t.Run("2000-deep unary prefix chains return CodeBudgetExceeded", func(t *testing.T) {
		bangs := strings.Repeat("!", 2000) + "x"
		_, diags := ParseExpr("bangs.expr", bangs)
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for 2000-deep !!!!x, got %v", CodeBudgetExceeded, diags)
		}

		minuses := strings.Repeat("-", 2000) + "1"
		_, diags2 := ParseExpr("minuses.expr", minuses)
		if !hasDiagCode(diags2, CodeBudgetExceeded) {
			t.Fatalf("expected %s for 2000-deep ----1, got %v", CodeBudgetExceeded, diags2)
		}
	})

	t.Run("lexer rejects token flood exceeding maxTokens", func(t *testing.T) {
		flood := strings.Repeat("1 + ", 100005) + "1"
		_, diags := ParseExpr("flood.expr", flood)
		if !hasDiagCode(diags, CodeBudgetExceeded) {
			t.Fatalf("expected %s for >200000 token flood, got %d diags", CodeBudgetExceeded, len(diags))
		}
	})
}

