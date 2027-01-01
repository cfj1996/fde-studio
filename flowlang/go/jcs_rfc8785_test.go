package flowlang

import (
	"strings"
	"testing"
)

func TestJCS_RFC8785_NoHTMLEscaping(t *testing.T) {
	raw := []byte(`{"expr":"a < b && c > d","tag":"<script>&</script>","slash":"a/b"}`)
	got, err := canonicalizeJCS(raw)
	if err != nil {
		t.Fatalf("canonicalizeJCS failed: %v", err)
	}
	want := `{"expr":"a < b && c > d","slash":"a/b","tag":"<script>&</script>"}`
	if string(got) != want {
		t.Fatalf("JCS HTML escaping mismatch:\n got: %s\nwant: %s", string(got), want)
	}
	if strings.Contains(string(got), `\u003c`) || strings.Contains(string(got), `\u003e`) || strings.Contains(string(got), `\u0026`) {
		t.Fatalf("JCS must not HTML-escape <, >, &: %s", string(got))
	}
}

func TestJCS_RFC8785_UTF16KeyOrder(t *testing.T) {
	// Per RFC 8785 Section 3.2.3:
	// U+1F600 (😀) encodes as UTF-16 surrogate pair [0xD83D, 0xDE00],
	// which MUST sort before U+FB33 and U+FF01 (！) even though 0x1F600 > 0xFF01 in UTF-8/code-point order.
	raw := []byte("{\"\uff01\":1,\"\U0001F600\":2,\"\ufb33\":3,\"\u20ac\":4,\"\u0080\":5,\"1\":6,\"\\r\":7}")
	got, err := canonicalizeJCS(raw)
	if err != nil {
		t.Fatalf("canonicalizeJCS failed: %v", err)
	}
	want := "{\"\\r\":7,\"1\":6,\"\u0080\":5,\"\u20ac\":4,\"\U0001F600\":2,\"\ufb33\":3,\"\uff01\":1}"
	if string(got) != want {
		t.Fatalf("UTF-16 key sort mismatch:\n got: %s\nwant: %s", string(got), want)
	}
}

func TestJCS_RFC8785_ControlAndUnicodeStrings(t *testing.T) {
	raw := []byte(`{"ctrl":"\b\t\n\f\r\u0000\u001F\"\\","sep":"\u2028\u2029"}`)
	got, err := canonicalizeJCS(raw)
	if err != nil {
		t.Fatalf("canonicalizeJCS failed: %v", err)
	}
	want := "{\"ctrl\":\"\\b\\t\\n\\f\\r\\u0000\\u001f\\\"\\\\\",\"sep\":\"\u2028\u2029\"}"
	if string(got) != want {
		t.Fatalf("string escaping mismatch:\n got: %s\nwant: %s", string(got), want)
	}
}

func TestJCS_RFC8785_ES6NumberFormatting(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`0.0`, `0`},
		{`-0.0`, `0`},
		{`-0`, `0`},
		{`1.000`, `1`},
		{`4.50`, `4.5`},
		{`1e+2`, `100`},
		{`1e20`, `100000000000000000000`},
		{`1e21`, `1e+21`},
		{`1e-6`, `0.000001`},
		{`1e-7`, `1e-7`},
		{`1e30`, `1e+30`},
		{`0.000000000000000000000000001`, `1e-27`},
		{`333333333.33333329`, `333333333.3333333`},
		{`9007199254740993`, `9007199254740993`}, // lossless 64-bit integer
	}
	for _, tc := range cases {
		got, err := canonicalizeJCS([]byte(tc.in))
		if err != nil {
			t.Fatalf("canonicalizeJCS(%s) error: %v", tc.in, err)
		}
		if string(got) != tc.want {
			t.Errorf("canonicalizeJCS(%s) = %s, want %s", tc.in, string(got), tc.want)
		}
	}
}

func TestJCS_RFC8785_FlowIRContainsRawComparisonOps(t *testing.T) {
	src := `
flow cmp_jcs {
  inputs { a: int, b: int }
  output { ok: input.a < input.b && input.b > 0 }
}
`
	cf, diags := CompileFlow("cmp.flow", src, CheckOptions{})
	if HasErrors(diags) || cf == nil {
		t.Fatalf("CompileFlow failed: %v", diags)
	}
	ir, err := cf.MarshalJCS()
	if err != nil {
		t.Fatalf("MarshalJCS failed: %v", err)
	}
	s := string(ir)
	if strings.Contains(s, `\u003c`) || strings.Contains(s, `\u003e`) || strings.Contains(s, `\u0026`) {
		t.Fatalf("FlowIR JCS must not HTML-escape <, >, &: %s", s)
	}
	if !strings.Contains(s, `"op":"<"`) || !strings.Contains(s, `"op":">"`) || !strings.Contains(s, `"op":"&&"`) {
		t.Fatalf("FlowIR JCS missing raw comparison operators: %s", s)
	}
}
