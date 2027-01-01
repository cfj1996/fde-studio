package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFlowLangCLICheckPlanEvalAndProtocol(t *testing.T) {
	dir := t.TempDir()
	apiPath := filepath.Join(dir, "shop.api")
	flowPath := filepath.Join(dir, "orders.flow")

	apiSrc := `
connector shop_erp {
  protocol: http
}
type Order {
  id: string
  amount_fen: int
}
endpoint shop.orders.list {
  connector: shop_erp
  effect: read
  method: GET
  path: "/orders"
  input { status?: string }
  output: list<Order>
}
`
	flowSrc := `
import shop from "./shop.api"

/// 查询订单列表
flow list_orders {
  inputs { status?: string }
  fetch orders = shop.orders.list {
    with { status: input.status }
  }
  output { items: orders }
}
`
	if err := os.WriteFile(apiPath, []byte(apiSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(flowPath, []byte(flowSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("check .api and .flow", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"check", apiPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("check api failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		out.Reset()
		if code := run([]string{"check", "--require-docs", flowPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("check flow failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "flow=list_orders") {
			t.Fatalf("unexpected check output: %s", out.String())
		}
	})

	t.Run("plan outputs JSON execution plan", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"plan", flowPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("plan failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		var parsed map[string]any
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil || parsed["ok"] != true {
			t.Fatalf("unexpected plan output: %s", out.String())
		}
	})

	t.Run("eval evaluates pure expression with type checking", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{
			"eval",
			"--expr", `items.all(i, i.price >= 10)`,
			"--env", `{"items":"list<{price: int}>"}`,
			"--vars", `{"items":[{"price":12},{"price":25}]}`,
			"--expected", "bool",
		}, strings.NewReader(""), &out, &errBuf)
		if code != 0 {
			t.Fatalf("eval failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), `"value":true`) {
			t.Fatalf("unexpected eval output: %s", out.String())
		}
	})

	t.Run("protocol dispatches stdin JSON", func(t *testing.T) {
		req := `{"version":"v1","method":"eval_expr","params":{"filename":"t.expr","src":"1 + 2","expected":"int"}}`
		var out, errBuf bytes.Buffer
		if code := run([]string{"protocol"}, strings.NewReader(req), &out, &errBuf); code != 0 {
			t.Fatalf("protocol failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), `"value":3`) {
			t.Fatalf("unexpected protocol output: %s", out.String())
		}
	})

	t.Run("check supports .fn library and --extern-funcs manifest", func(t *testing.T) {
		fnPath := filepath.Join(dir, "math.fn")
		manifestPath := filepath.Join(dir, "platform-funcs.json")
		encFlowPath := filepath.Join(dir, "enc.flow")

		if err := os.WriteFile(fnPath, []byte("fn double_fen(fen: int) -> int = fen * 2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		manifestJSON := `[{"name":"encrypt_id","params":["string"],"return":"string","clears_taint":true,"version":"1.0.0"}]`
		if err := os.WriteFile(manifestPath, []byte(manifestJSON), 0o600); err != nil {
			t.Fatal(err)
		}
		encFlow := `
import shop from "./shop.api"
import math from "./math.fn"
/// 测试外部平台加密与共享 .fn 函数
flow enc_orders {
  fetch orders = shop.orders.list { with {} }
  output orders {
    derive {
      id_cipher: encrypt_id(id)
      doubled: double_fen(amount_fen)
    }
  }
}
`
		if err := os.WriteFile(encFlowPath, []byte(encFlow), 0o600); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		if code := run([]string{"check", fnPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("check .fn failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		out.Reset()
		if code := run([]string{"check", "--extern-funcs", manifestPath, encFlowPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("check --extern-funcs failed (%d): %s %s", code, out.String(), errBuf.String())
		}
	})

	t.Run("fmt formats stdin and files with --check and -w", func(t *testing.T) {
		messyPath := filepath.Join(dir, "messy.flow")
		messy := "flow demo{\ninputs{id: string}\noutput{ok:true}\n}\n"
		if err := os.WriteFile(messyPath, []byte(messy), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if code := run([]string{"fmt", "--check", messyPath}, strings.NewReader(""), &out, &errBuf); code != 1 {
			t.Fatalf("expected fmt --check to exit 1 on unformatted file, got %d", code)
		}
		out.Reset()
		if code := run([]string{"fmt", "-w", messyPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("fmt -w failed (%d): %s", code, errBuf.String())
		}
		out.Reset()
		if code := run([]string{"fmt", "--check", messyPath}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("expected fmt --check to exit 0 after -w, got %d", code)
		}
		// stdin mode
		out.Reset()
		if code := run([]string{"fmt"}, strings.NewReader("flow a{\n}"), &out, &errBuf); code != 0 || out.String() != "flow a {\n}\n" {
			t.Fatalf("fmt stdin failed (%d): %q %s", code, out.String(), errBuf.String())
		}
	})

	t.Run("import transpiles curl and openapi to valid .api", func(t *testing.T) {
		outAPI := filepath.Join(dir, "imported.api")
		curlInput := `curl -X GET "https://api.example.com/v1/items?limit=10" -H "Authorization: Bearer secret"`
		var out, errBuf bytes.Buffer
		if code := run([]string{"import", "--format", "curl", "--module", "items", "--out", outAPI}, strings.NewReader(curlInput), &out, &errBuf); code != 0 {
			t.Fatalf("import curl failed (%d): %s", code, errBuf.String())
		}
		// Verify generated file passes `flowlang check`
		out.Reset()
		if code := run([]string{"check", outAPI}, strings.NewReader(""), &out, &errBuf); code != 0 {
			t.Fatalf("check imported.api failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		// Protocol op format via stdin
		out.Reset()
		if code := run([]string{"protocol"}, strings.NewReader(`{"op":"format","source":"flow x{\n}"}`), &out, &errBuf); code != 0 {
			t.Fatalf("protocol format op failed (%d): %s %s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), `"formatted":"flow x {\n}\n"`) {
			t.Fatalf("unexpected protocol format output: %s", out.String())
		}
	})
}

