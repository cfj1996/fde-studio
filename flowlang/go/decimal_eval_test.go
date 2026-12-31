package flowlang

import (
	"context"
	"errors"
	"testing"
)

func TestDecimalExactArithmeticAndRounding(t *testing.T) {
	a, err := ParseDecimal("0.1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseDecimal("0.2")
	if err != nil {
		t.Fatal(err)
	}
	sum := a.Add(b)
	if sum.String() != "0.3" {
		t.Fatalf("0.1 + 0.2 = %s, want 0.3", sum.String())
	}

	// 10 / 3 with scale 8
	ten := DecimalFromInt(10)
	three := DecimalFromInt(3)
	q, err := ten.Div(three, 8, RoundHalfUp)
	if err != nil {
		t.Fatal(err)
	}
	if q.String() != "3.33333333" {
		t.Fatalf("10 / 3 = %s, want 3.33333333", q.String())
	}

	// HalfUp vs HalfEven on 2.5 and 3.5
	twoHalf, _ := ParseDecimal("2.5")
	threeHalf, _ := ParseDecimal("3.5")
	if got := twoHalf.Round(0, RoundHalfUp).String(); got != "3" {
		t.Fatalf("HalfUp(2.5) = %s, want 3", got)
	}
	if got := twoHalf.Round(0, RoundHalfEven).String(); got != "2" {
		t.Fatalf("HalfEven(2.5) = %s, want 2", got)
	}
	if got := threeHalf.Round(0, RoundHalfEven).String(); got != "4" {
		t.Fatalf("HalfEven(3.5) = %s, want 4", got)
	}

	// Division by zero
	if _, err := ten.Div(DecimalFromInt(0), 8, RoundHalfUp); !errors.Is(err, ErrDivisionByZero) {
		t.Fatalf("expected ErrDivisionByZero, got %v", err)
	}
}

func TestJSONLossless64BitIntAndDecimalWire(t *testing.T) {
	raw := []byte(`{"snowflake": 9007199254740993, "price": {"$dec": "99.95"}}`)
	val, err := DecodeJSONValue(raw)
	if err != nil {
		t.Fatal(err)
	}
	if val.Kind != ValMap {
		t.Fatalf("expected map, got %s", val.Kind)
	}
	sf := val.Map["snowflake"]
	if sf.Kind != ValInt || sf.Int != 9007199254740993 {
		t.Fatalf("64-bit int lost precision: %+v", sf)
	}
	pr := val.Map["price"]
	if pr.Kind != ValDecimal || pr.Dec.String() != "99.95" {
		t.Fatalf("expected exact decimal 99.95, got %+v", pr)
	}
	wire, err := val.MarshalWireJSON()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeJSONValue(wire)
	if err != nil || !decoded.Equal(val) {
		t.Fatalf("wire round-trip mismatch: %v vs %v (err=%v)", decoded, val, err)
	}
}

func TestPolicyValidationAndBudgetLimits(t *testing.T) {
	p := DefaultCheckPolicy()
	if err := p.Validate(); err != nil {
		t.Fatalf("default policy must be valid: %v", err)
	}
	bad := p
	bad.MaxReadCalls = 0
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for MaxReadCalls == 0")
	}

	lim := DefaultRuntimeLimits()
	lim.MaxMemoryBytes = 128
	b := NewExecutionBudget(2, 1, lim)
	if err := b.ChargeReadCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ChargeReadCall(); err != nil {
		t.Fatal(err)
	}
	if err := b.ChargeReadCall(); err == nil {
		t.Fatal("expected read_calls budget exceeded")
	}
	if err := b.ChargeMemory(256); err == nil {
		t.Fatal("expected memory_bytes budget exceeded")
	}
}

func TestStandaloneExprCompileAndConcurrentEval(t *testing.T) {
	env := StaticEnv{
		"amount_fen": IntType(),
		"rate":       DecimalType(),
		"store": NewObjectType("Store", map[string]FieldSpec{
			"name": {Type: StringType()},
		}).AsNullable(),
	}

	t.Run("rejects expected return type mismatch and undefined variable", func(t *testing.T) {
		if _, diags := CompileExpr("mismatch.expr", `amount_fen + 1`, env, BoolType(), ExprCheckOptions{}); !hasDiagCode(diags, CodeTypeMismatch) {
			t.Fatalf("expected %s, got %v", CodeTypeMismatch, diags)
		}
		if _, diags := CompileExpr("undef.expr", `ghost_var > 0`, env, BoolType(), ExprCheckOptions{}); !hasDiagCode(diags, CodeSymbolUndefined) {
			t.Fatalf("expected %s, got %v", CodeSymbolUndefined, diags)
		}
	})

	t.Run("concurrent EvalExpr with exact decimal, ?., and ??", func(t *testing.T) {
		compiled, diags := CompileExpr(
			"pricing.expr",
			`(amount_fen / 100) * rate > 10 && (store?.name ?? "default") != ""`,
			env,
			BoolType(),
			ExprCheckOptions{},
		)
		if HasErrors(diags) || compiled == nil {
			t.Fatalf("CompileExpr failed: %v", diags)
		}
		rt, err := NewRuntime(RuntimeConfig{})
		if err != nil {
			t.Fatal(err)
		}
		rateDec, _ := ParseDecimal("1.5")
		errCh := make(chan error, 16)
		for i := 0; i < 16; i++ {
			i := i
			go func() {
				var st any
				if i%2 == 0 {
					st = map[string]any{"name": "门店A"}
				}
				val, err := rt.EvalExpr(context.Background(), compiled, map[string]any{
					"amount_fen": int64(1000 + i*100),
					"rate":       rateDec,
					"store":      st,
				})
				if err != nil {
					errCh <- err
					return
				}
				if val.Kind != ValBool || !val.Bool {
					errCh <- errors.New("expected true result")
					return
				}
				errCh <- nil
			}()
		}
		for i := 0; i < 16; i++ {
			if err := <-errCh; err != nil {
				t.Fatalf("concurrent EvalExpr failed: %v", err)
			}
		}
	})

	t.Run("StepBudget abort and cancelled/expired wall time preemption", func(t *testing.T) {
		compiled, diags := CompileExpr("steps.expr", `1 + 2 + 3 + 4 + 5 + 6 + 7 + 8`, StaticEnv{}, IntType(), ExprCheckOptions{})
		if HasErrors(diags) {
			t.Fatalf("CompileExpr failed: %v", diags)
		}
		tightLimits := DefaultRuntimeLimits()
		tightLimits.MaxEvalSteps = 3
		rtTight, err := NewRuntime(RuntimeConfig{Limits: &tightLimits})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rtTight.EvalExpr(context.Background(), compiled, nil); err == nil {
			t.Fatal("expected StepBudget abort error")
		}

		// Pre-cancelled context simulates wall-time timeout preemption cleanly without flaky sleeps
		rtNormal, _ := NewRuntime(RuntimeConfig{})
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := rtNormal.EvalExpr(canceledCtx, compiled, nil); err == nil {
			t.Fatal("expected context cancellation/wall-time error")
		}
	})
}

