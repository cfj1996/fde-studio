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
}
