package flowlang

import "testing"

func TestParserRecovery_API_NoCascadeAndExactSpans(t *testing.T) {
	src := `garbage foo bar baz;
connector shop {
  protocol: http
}
type Order {
  id: string
}
bad_top extra1 extra2
endpoint shop.orders {
  connector: shop
  effect: read
  method: GET
  path: "/orders"
  output: list<Order>
}
`
	af, diags := ParseAPI("recover.api", src)
	if len(af.Connectors) != 1 || len(af.Types) != 1 || len(af.Endpoints) != 1 {
		t.Fatalf("expected recovery to parse 1 connector, 1 type, 1 endpoint; got %d, %d, %d (diags=%v)",
			len(af.Connectors), len(af.Types), len(af.Endpoints), diags)
	}
	if len(diags) != 2 {
		t.Fatalf("expected exactly 2 non-cascading diagnostics, got %d: %v", len(diags), diags)
	}
	if diags[0].Span.File != "recover.api" || diags[0].Span.Line != 1 || diags[0].Span.Col != 1 || diags[0].Span.EndCol != 8 {
		t.Fatalf("unexpected first span: %+v", diags[0].Span)
	}
	if diags[1].Span.File != "recover.api" || diags[1].Span.Line != 8 || diags[1].Span.Col != 1 || diags[1].Span.EndCol != 8 {
		t.Fatalf("unexpected second span: %+v", diags[1].Span)
	}
}

func TestParserRecovery_API_MultipleErrorsAcrossEndpoints(t *testing.T) {
	src := `connector shop {
  protocol: http
}
endpoint shop.first {
  connector: shop
  effect: read
  method: GET
  path: 123
  output: any
}
endpoint shop.second {
  connector: shop
  effect: read
  method: GET
  path: "/ok"
  bogus_attr: "x"
  output: any
}
`
	af, diags := ParseAPI("multi.api", src)
	if len(af.Endpoints) != 2 {
		t.Fatalf("expected both endpoints parsed, got %d (diags=%v)", len(af.Endpoints), diags)
	}
	if len(diags) != 2 {
		t.Fatalf("expected exactly 2 diagnostics (one per endpoint), got %d: %v", len(diags), diags)
	}
	if diags[0].Span.File != "multi.api" || diags[0].Span.Line != 8 || diags[0].Span.Col != 9 || diags[0].Span.EndCol != 12 {
		t.Fatalf("unexpected first error span: %+v", diags[0].Span)
	}
	if diags[1].Span.File != "multi.api" || diags[1].Span.Line != 16 || diags[1].Span.Col != 3 || diags[1].Span.EndCol != 13 {
		t.Fatalf("unexpected second error span: %+v", diags[1].Span)
	}
}

func TestParserRecovery_Flow_MultipleErrorsAndValidStatementsPreserved(t *testing.T) {
	src := `junk_top alpha beta;
fn helper(x: int) -> int = x + 1
flow demo {
  inputs { id: string }
  bogus_stmt x y z;
  fetch a = shop.a { with { id: input.id } }
  let broken_let
  parallel {
    fetch b = shop.b { with {} }
  }
  return when false { ok: false }
  output { ok: true }
}
`
	ff, diags := ParseFlow("recover.flow", src)
	if len(ff.Functions) != 1 || ff.Flow == nil {
		t.Fatalf("expected fn and flow recovered, got funcs=%d flow=%v (diags=%v)", len(ff.Functions), ff.Flow, diags)
	}
	if len(ff.Flow.Fetches) != 2 {
		t.Fatalf("expected 2 fetches recovered (a and parallel b), got %d (diags=%v)", len(ff.Flow.Fetches), diags)
	}
	if ff.Flow.Output == nil {
		t.Fatalf("expected output block recovered")
	}
	if len(diags) != 3 {
		t.Fatalf("expected exactly 3 non-cascading diagnostics (junk_top, bogus_stmt, broken_let), got %d: %v", len(diags), diags)
	}
	// Line 1: junk_top (col 1..9)
	if diags[0].Span.File != "recover.flow" || diags[0].Span.Line != 1 || diags[0].Span.Col != 1 || diags[0].Span.EndCol != 9 {
		t.Fatalf("unexpected diag[0] span: %+v", diags[0].Span)
	}
	// Line 5: bogus_stmt (col 3..13)
	if diags[1].Span.File != "recover.flow" || diags[1].Span.Line != 5 || diags[1].Span.Col != 3 || diags[1].Span.EndCol != 13 {
		t.Fatalf("unexpected diag[1] span: %+v", diags[1].Span)
	}
	// Line 8: parallel token where '=' was expected for broken_let
	if diags[2].Span.File != "recover.flow" || diags[2].Span.Line != 8 {
		t.Fatalf("unexpected diag[2] span: %+v", diags[2].Span)
	}
}
