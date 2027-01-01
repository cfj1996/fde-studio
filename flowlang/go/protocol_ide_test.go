package flowlang

import (
	"encoding/json"
	"strings"
	"testing"
)

const testIDEAPISource = `
connector shop_erp {
  protocol: http
}

type Order {
  id: string
  amount: int
}

/// List orders by status
endpoint shop.orders.list {
  connector: shop_erp
  effect: read
  method: GET
  path: "/orders"
  input {
    status?: string
  }
  output: list<Order>
}

/// Create a new order
endpoint shop.orders.create {
  connector: shop_erp
  effect: write
  method: POST
  path: "/orders"
  input {
    sku: string
  }
  output: Order
}
`

func TestProtocolIDE_FormatAndImportAPI(t *testing.T) {
	t.Run("format op flat", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"op":     "format",
			"source": "flow demo{\ninputs{id: string}\noutput{ok:true}\n}",
		})
		var resp struct {
			OK        bool   `json:"ok"`
			Formatted string `json:"formatted"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		if !resp.OK || !strings.Contains(resp.Formatted, "flow demo {\n  inputs { id: string }") {
			t.Fatalf("unexpected format response: %+v", resp)
		}
	})

	t.Run("format method envelope", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"version": "v1",
			"method":  "format",
			"params":  map[string]any{"source": "flow demo{\n}"},
		})
		var resp ProtocolResponse
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("method envelope format failed: %+v (err=%v)", resp, err)
		}
	})

	t.Run("import_api op flat", func(t *testing.T) {
		curl := `curl -X GET "https://api.shop.test/v1/orders?status=paid" -H "Authorization: Bearer secret"`
		req, _ := json.Marshal(map[string]any{
			"op":      "import_api",
			"format":  "curl",
			"content": curl,
			"module":  "shop",
		})
		var resp struct {
			OK            bool   `json:"ok"`
			APISource     string `json:"api_source"`
			EndpointCount int    `json:"endpoint_count"`
			Error         string `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		if !resp.OK || resp.EndpointCount != 1 {
			t.Fatalf("unexpected import_api response: %+v", resp)
		}
		if _, diags := ParseAPIFile("shop.api", resp.APISource); HasErrors(diags) {
			t.Fatalf("imported api failed to parse: %v", diags)
		}
	})
}

func TestProtocolIDE_CompleteAndHover(t *testing.T) {
	runComplete := func(prefix, fileKind string, externs []FuncManifest) []IDECompletionItem {
		t.Helper()
		payload := map[string]any{
			"op":          "complete",
			"file_kind":   fileKind,
			"api_sources": map[string]string{"shop.api": testIDEAPISource},
			"flow_source": "import shop from \"./shop.api\"\nflow f {\n  inputs { status: string }\n}\n",
			"env_keys":    []string{"SHOP_URL", "SHOP_SECRET"},
			"prefix":      prefix,
			"line":        3,
			"col":         3,
		}
		if len(externs) > 0 {
			payload["extern_funcs"] = externs
		}
		req, _ := json.Marshal(payload)
		var resp struct {
			OK    bool                `json:"ok"`
			Items []IDECompletionItem `json:"items"`
			Error string              `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("complete(%q) failed: %+v (err=%v)", prefix, resp, err)
		}
		return resp.Items
	}

	hasLabel := func(items []IDECompletionItem, label, kind string) bool {
		for _, it := range items {
			if it.Label == label && (kind == "" || it.Kind == kind) {
				return true
			}
		}
		return false
	}

	epItems := runComplete("shop.", "flow", nil)
	if !hasLabel(epItems, "shop.orders.list", "endpoint") || !hasLabel(epItems, "shop.orders.create", "endpoint") {
		t.Fatalf("expected shop endpoints in completion, got %+v", epItems)
	}

	envItems := runComplete("env.", "flow", nil)
	if !hasLabel(envItems, "env.SHOP_URL", "env") || !hasLabel(envItems, "env.SHOP_SECRET", "env") {
		t.Fatalf("expected env.<key> items in completion, got %+v", envItems)
	}

	builtinItems := runComplete("mask", "flow", []FuncManifest{{
		Name: "mask_custom_id", Params: []string{"string"}, Return: "string", Doc: "Custom masker",
	}})
	if !hasLabel(builtinItems, "mask_phone", "function") || !hasLabel(builtinItems, "mask_custom_id", "function") {
		t.Fatalf("expected core & registry builtins in completion, got %+v", builtinItems)
	}

	kwItems := runComplete("fe", "flow", nil)
	if !hasLabel(kwItems, "fetch", "keyword") {
		t.Fatalf("expected fetch keyword in completion, got %+v", kwItems)
	}

	apiKwItems := runComplete("end", "api", nil)
	if !hasLabel(apiKwItems, "endpoint", "keyword") {
		t.Fatalf("expected endpoint keyword in api completion, got %+v", apiKwItems)
	}

	// Hover checks
	hoverCases := []struct {
		symbol    string
		wantTitle string
		wantInDoc string
	}{
		{"shop.orders.list", "shop.orders.list", "List orders"},
		{"env.SHOP_URL", "env.SHOP_URL", "SHOP_URL"},
		{"mask_phone", "mask_phone", "phone"},
		{"fetch", "fetch", "read-only"},
	}
	for _, tc := range hoverCases {
		req, _ := json.Marshal(map[string]any{
			"op":          "hover",
			"symbol":      tc.symbol,
			"api_sources": map[string]string{"shop.api": testIDEAPISource},
			"env_keys":    []string{"SHOP_URL"},
		})
		var resp struct {
			OK     bool   `json:"ok"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
			Doc    string `json:"doc"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("hover(%q) failed: %+v (err=%v)", tc.symbol, resp, err)
		}
		if resp.Title != tc.wantTitle || !strings.Contains(strings.ToLower(resp.Doc+resp.Detail), strings.ToLower(tc.wantInDoc)) {
			t.Fatalf("hover(%q) unexpected: %+v", tc.symbol, resp)
		}
	}
}

func TestProtocolIDE_DryRunFlow_MockHitMissAndErrors(t *testing.T) {
	flowSrc := `
import shop from "./shop.api"

flow order_summary {
  inputs { status?: string }
  fetch orders = shop.orders.list {
    with { status: input.status }
  }
  output {
    total_count: len(orders)
    first_id: first(orders)?.id ?? "none"
  }
}
`
	t.Run("mock hit returns output, plan, and step trace", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"op":          "dry_run_flow",
			"api_sources": map[string]string{"shop.api": testIDEAPISource},
			"flow_name":   "order_summary.flow",
			"flow_source": flowSrc,
			"inputs":      map[string]any{"status": "paid"},
			"env":         map[string]any{"TENANT": "demo"},
			"mocks": map[string]any{
				"shop.orders.list": map[string]any{
					"status": 200,
					"body":   []map[string]any{{"id": "ord-1", "amount": 500}, {"id": "ord-2", "amount": 800}},
				},
			},
		})
		var resp struct {
			OK          bool           `json:"ok"`
			Output      map[string]any `json:"output"`
			Plan        *ExecutionPlan `json:"plan"`
			Steps       []DryRunStep   `json:"steps"`
			Diagnostics []Diagnostic   `json:"diagnostics"`
			Error       string         `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil {
			t.Fatalf("unmarshal dry_run_flow failed: %v", err)
		}
		if !resp.OK {
			t.Fatalf("dry_run_flow failed: err=%s diags=%v", resp.Error, resp.Diagnostics)
		}
		if resp.Plan == nil || resp.Plan.FlowName != "order_summary" {
			t.Fatalf("expected execution plan for order_summary, got %+v", resp.Plan)
		}
		if int(resp.Output["total_count"].(float64)) != 2 || resp.Output["first_id"] != "ord-1" {
			t.Fatalf("unexpected dry_run output: %+v", resp.Output)
		}
		if len(resp.Steps) != 1 {
			t.Fatalf("expected 1 recorded step, got %+v", resp.Steps)
		}
		st := resp.Steps[0]
		if st.Stage != 0 || st.CallID != "orders" || st.EndpointID != "shop.orders.list" || st.Status != 200 || !st.MockHit || st.OutputPreview == "" {
			t.Fatalf("unexpected step trace: %+v", st)
		}
	})

	t.Run("mock miss synthesizes deterministic default value", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"op":          "dry_run_flow",
			"api_sources": map[string]string{"shop.api": testIDEAPISource},
			"flow_name":   "order_summary.flow",
			"flow_source": flowSrc,
			"inputs":      map[string]any{},
			"mocks":       map[string]any{},
		})
		var resp struct {
			OK     bool           `json:"ok"`
			Output map[string]any `json:"output"`
			Steps  []DryRunStep   `json:"steps"`
			Error  string         `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("dry_run_flow mock miss failed: %+v (err=%v)", resp, err)
		}
		if len(resp.Steps) != 1 || resp.Steps[0].MockHit {
			t.Fatalf("expected mock_hit=false step, got %+v", resp.Steps)
		}
		if int(resp.Output["total_count"].(float64)) != 0 || resp.Output["first_id"] != "none" {
			t.Fatalf("unexpected fallback output: %+v", resp.Output)
		}
	})

	t.Run("mock 503 exercises on_error: null graceful degradation", func(t *testing.T) {
		degradeFlow := `
import shop from "./shop.api"

flow order_degrade {
  fetch orders = shop.orders.list {
    with {}
    on_error: null
  }
  output { degraded: orders == null }
}
`
		req, _ := json.Marshal(map[string]any{
			"op":          "dry_run_flow",
			"api_sources": map[string]string{"shop.api": testIDEAPISource},
			"flow_name":   "degrade.flow",
			"flow_source": degradeFlow,
			"mocks": map[string]any{
				"shop.orders.list": map[string]any{"status": 503, "error": "upstream unavailable"},
			},
		})
		var resp struct {
			OK     bool           `json:"ok"`
			Output map[string]any `json:"output"`
			Steps  []DryRunStep   `json:"steps"`
			Error  string         `json:"error"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil || !resp.OK {
			t.Fatalf("dry_run_flow 503 degrade failed: %+v (err=%v)", resp, err)
		}
		if resp.Output["degraded"] != true || len(resp.Steps) != 1 || resp.Steps[0].Status != 503 {
			t.Fatalf("unexpected degrade response: %+v", resp)
		}
	})

	t.Run("compile error returns ok=false with diagnostics", func(t *testing.T) {
		req, _ := json.Marshal(map[string]any{
			"op":          "dry_run_flow",
			"api_sources": map[string]string{"shop.api": testIDEAPISource},
			"flow_name":   "bad.flow",
			"flow_source": "flow bad { fetch x = missing.ep { with {} } output { a: x } }",
		})
		var resp struct {
			OK          bool         `json:"ok"`
			Diagnostics []Diagnostic `json:"diagnostics"`
		}
		if err := json.Unmarshal(HandleProtocolJSON(req), &resp); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		if resp.OK || len(resp.Diagnostics) == 0 {
			t.Fatalf("expected ok=false with diagnostics, got %+v", resp)
		}
	})
}
