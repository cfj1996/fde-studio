package studioserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFlowLangProtocolEndpoint(t *testing.T) {
	svc, err := NewService(Config{})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	handler := NewHandler(svc)

	t.Run("method_not_allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/studio/v2/flowlang/protocol", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET status = %d, want 405", rec.Code)
		}
	})

	t.Run("compile_flow_and_plan_with_imports", func(t *testing.T) {
		apiSrc := `
connector mall_erp { protocol: http }
type Order {
  id: string
  store_id: string
  total: decimal
}
type Store {
  id: string
  name: string
}
endpoint mall.list_orders {
  connector: mall_erp
  effect: read
  method: GET
  path: "/orders"
  output: list<Order>
}
endpoint mall.batch_stores {
  connector: mall_erp
  effect: read
  method: POST
  path: "/stores/batch"
  input {
    ids: list<string>
  }
  output: list<Store>
}
`
		flowSrc := `
import mall from "./mall.api"

flow order_with_store {
  fetch orders = mall.list_orders {}
  fetch stores = mall.batch_stores {
    for_each_batch {
      from: orders
      pick: store_id
      distinct: true
      batch_size: 50
      max_batches: 5
    }
    with { ids: batch }
  }
  output orders {
    attach stores on store_id == id as store
  }
}
`
		body, _ := json.Marshal(map[string]any{
			"version": "v1",
			"method":  "compile_flow",
			"params": map[string]any{
				"filename": "order_with_store.flow",
				"src":      flowSrc,
				"files":    map[string]string{"mall.api": apiSrc},
			},
		})
		req := httptest.NewRequest(http.MethodPost, "/studio/v2/flowlang/protocol", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			OK          bool           `json:"ok"`
			Result      map[string]any `json:"result"`
			Diagnostics []any          `json:"diagnostics"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if !resp.OK || resp.Result["digest"] == "" {
			t.Fatalf("expected ok=true with ir digest, got %+v", resp)
		}
	})
}
