package flowlang

import "testing"

func TestFormatSource_IndentationBraceSpacingAndBlankLines(t *testing.T) {
	raw := "\r\n\r\n/// Fetch orders   \r\nflow   list_orders{\r\n\tinputs{status?: string}   \r\n\r\n\r\n\tfetch orders = shop.orders.list   {\r\n\t\twith{status: input.status}\r\n\t}\r\n\toutput{\r\n\t\titems: orders\r\n\t}\r\n}\r\n\r\n"
	want := `/// Fetch orders
flow   list_orders {
  inputs { status?: string }

  fetch orders = shop.orders.list {
    with { status: input.status }
  }
  output {
    items: orders
  }
}
`
	got := FormatSource(raw)
	if got != want {
		t.Fatalf("FormatSource mismatch:\n--- got ---\n%q\n--- want ---\n%q", got, want)
	}
	if again := FormatSource(got); again != got {
		t.Fatalf("FormatSource is not idempotent:\nfirst:  %q\nsecond: %q", got, again)
	}
	if _, diags := ParseFlow("formatted.flow", got); HasErrors(diags) {
		t.Fatalf("formatted flow failed to parse: %v", diags)
	}
}

func TestFormatSource_PreservesCommentsAndStringLiteralsVerbatim(t *testing.T) {
	raw := `
// keep {braces} and   spacing   in comments
endpoint shop.demo {
  connector: shop
  effect: read
  method: GET
  path: "/v1/{id}/items?a=1&b=2" // inline {comment}   kept
  input {
    msg: string = "hello   {world} // not a comment \"quoted\""
    single: string = 'keep  {braces}  here'
  }
  output: list<{id: string}>
}
`
	got := FormatSource(raw)
	want := `// keep {braces} and   spacing   in comments
endpoint shop.demo {
  connector: shop
  effect: read
  method: GET
  path: "/v1/{id}/items?a=1&b=2" // inline {comment}   kept
  input {
    msg: string = "hello   {world} // not a comment \"quoted\""
    single: string = 'keep  {braces}  here'
  }
  output: list<{ id: string }>
}
`
	if got != want {
		t.Fatalf("FormatSource comment/string mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	if again := FormatSource(got); again != got {
		t.Fatalf("FormatSource not idempotent:\n%s\nvs\n%s", got, again)
	}
	if _, diags := ParseAPI("formatted.api", got); HasErrors(diags) {
		t.Fatalf("formatted api failed to parse: %v", diags)
	}
}

func TestFormatSource_EmptyAndEmptyBraces(t *testing.T) {
	if got := FormatSource("   \n\t\r\n  "); got != "" {
		t.Fatalf("expected empty string for whitespace-only input, got %q", got)
	}
	got := FormatSource("flow f{\ninputs{}\noutput{ok:true}\n}")
	want := "flow f {\n  inputs {}\n  output { ok:true }\n}\n"
	if got != want {
		t.Fatalf("FormatSource empty braces mismatch:\n got: %q\nwant: %q", got, want)
	}
}
