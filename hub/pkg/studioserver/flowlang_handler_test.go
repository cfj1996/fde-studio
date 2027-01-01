package studioserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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
		for _, endpoint := range []string{"/studio/v2/flowlang/protocol", "/api/v1/flowlang/protocol"} {
			req := httptest.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST %s status = %d, body = %s", endpoint, rec.Code, rec.Body.String())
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
		}
	})
}

func TestFlowLangFilesListAndSaveEndpoints(t *testing.T) {
	allowedRoot := t.TempDir()
	packDir := filepath.Join(allowedRoot, "kp-mall")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir packDir: %v", err)
	}
	svc, err := NewService(Config{AllowedRoot: allowedRoot})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	handler := NewHandler(svc)

	t.Run("list_empty_creates_no_files", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/flowlang/files?pack_dir="+url.QueryEscape(packDir), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp FlowLangFilesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.APIs) != 0 || len(resp.Flows) != 0 {
			t.Fatalf("expected empty apis/flows, got %+v", resp)
		}
		if _, err := os.Stat(filepath.Join(packDir, "apis")); !os.IsNotExist(err) {
			t.Fatal("GET /api/v1/flowlang/files must NOT create apis/ directory on read")
		}
		if _, err := os.Stat(filepath.Join(packDir, "flows")); !os.IsNotExist(err) {
			t.Fatal("GET /api/v1/flowlang/files must NOT create flows/ directory on read")
		}
	})

	t.Run("save_and_list_round_trip", func(t *testing.T) {
		apiContent := "connector mall_erp { protocol: http }\ntype Order { id: string }\n"
		flowContent := "import mall from \"./mall.api\"\nflow list_orders { output { ok: true } }\n"

		for _, item := range []struct{ path, content string }{
			{"apis/mall.api", apiContent},
			{"flows/orders.flow", flowContent},
		} {
			body, _ := json.Marshal(FlowLangSaveRequest{
				PackDir: packDir,
				Path:    item.path,
				Content: item.content,
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/flowlang/files/save", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("save %s status = %d, body = %s", item.path, rec.Code, rec.Body.String())
			}
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/flowlang/files?pack_dir="+url.QueryEscape(packDir), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp FlowLangFilesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.APIs) != 1 || resp.APIs[0].Path != "apis/mall.api" || resp.APIs[0].Content != apiContent {
			t.Fatalf("unexpected apis: %+v", resp.APIs)
		}
		if len(resp.Flows) != 1 || resp.Flows[0].Path != "flows/orders.flow" || resp.Flows[0].Content != flowContent {
			t.Fatalf("unexpected flows: %+v", resp.Flows)
		}
	})

	t.Run("rejects_traversal_bad_extensions_and_outside_root", func(t *testing.T) {
		badPaths := []string{
			"../evil.api",
			"apis/../evil.api",
			"apis/bad.txt",
			"flows/wrong.api",
			"objects/prod.yaml",
			"apis/.api",
			"apis/.hidden.api",
			"/etc/passwd.api",
			`apis\win.api`,
		}
		for _, badPath := range badPaths {
			body, _ := json.Marshal(FlowLangSaveRequest{
				PackDir: packDir,
				Path:    badPath,
				Content: "connector x { protocol: http }\n",
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/flowlang/files/save", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("save %q status = %d, want 400 (body=%s)", badPath, rec.Code, rec.Body.String())
			}
		}

		outsideDir := t.TempDir()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/flowlang/files?pack_dir="+url.QueryEscape(outsideDir), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("outside allowed_root GET status = %d, want 400", rec.Code)
		}
	})

	t.Run("rejects_secrets_and_env_literals_on_save", func(t *testing.T) {
		secretPayloads := []string{
			"base_url: https://prod.corp.com\n",
			"// Bearer eyJhbGciOiJIUzI1NiJ9.abcdef\n",
			"api_key = \"sk-1234567890abcdef\"\n",
			"Authorization: Basic dXNlcjpwYXNz\n",
			"-----BEGIN RSA PRIVATE KEY-----\n",
		}
		for i, payload := range secretPayloads {
			rel := "apis/secret_test.api"
			body, _ := json.Marshal(FlowLangSaveRequest{
				PackDir: packDir,
				Path:    rel,
				Content: payload,
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/flowlang/files/save", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("secret case %d status = %d, want 400 (body=%s)", i, rec.Code, rec.Body.String())
			}
		}
		if _, err := os.Stat(filepath.Join(packDir, "apis", "secret_test.api")); !os.IsNotExist(err) {
			t.Fatal("rejected secret payload must not be written to disk")
		}
	})
}
