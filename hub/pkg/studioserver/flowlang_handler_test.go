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

func TestFlowLangFilesThreeRootsAndModuleConfig(t *testing.T) {
	t.Run("recursive_save_and_list_across_3_roots_and_depth_limit", func(t *testing.T) {
		allowedRoot := t.TempDir()
		packDir := filepath.Join(allowedRoot, "modern-pack")
		if err := os.MkdirAll(packDir, 0o755); err != nil {
			t.Fatalf("mkdir packDir: %v", err)
		}
		svc, err := NewService(Config{AllowedRoot: allowedRoot})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		handler := NewHandler(svc)

		// GET on empty dir must not create fns/
		req := httptest.NewRequest(http.MethodGet, "/api/v1/flowlang/files?pack_dir="+url.QueryEscape(packDir), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET empty status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(filepath.Join(packDir, "fns")); !os.IsNotExist(err) {
			t.Fatal("GET /api/v1/flowlang/files must NOT create fns/ directory on read")
		}

		// Save nested files across apis/, fns/, flows/ including depth 4
		items := []struct{ path, content string }{
			{"apis/order/core.api", "connector c { protocol: http }\ntype Order { id: string }\n"},
			{"fns/pricing/discount.fn", "fn disc(x: decimal) -> decimal = x * 0.9\n"},
			{"fns/l1/l2/l3/l4/deep_ok.fn", "fn ok(x: int) -> int = x\n"},
			{"flows/sub/enrich.flow", "flow enrich { output { ok: true } }\n"},
		}
		for _, it := range items {
			body, _ := json.Marshal(FlowLangSaveRequest{PackDir: packDir, Path: it.path, Content: it.content})
			sReq := httptest.NewRequest(http.MethodPost, "/api/v1/flowlang/files/save", bytes.NewReader(body))
			sRec := httptest.NewRecorder()
			handler.ServeHTTP(sRec, sReq)
			if sRec.Code != http.StatusOK {
				t.Fatalf("save %s status = %d, body = %s", it.path, sRec.Code, sRec.Body.String())
			}
		}

		// Reject depth 5 beneath root
		bodyTooDeep, _ := json.Marshal(FlowLangSaveRequest{
			PackDir: packDir,
			Path:    "fns/l1/l2/l3/l4/l5/too_deep.fn",
			Content: "fn bad(x: int) -> int = x\n",
		})
		dReq := httptest.NewRequest(http.MethodPost, "/api/v1/flowlang/files/save", bytes.NewReader(bodyTooDeep))
		dRec := httptest.NewRecorder()
		handler.ServeHTTP(dRec, dReq)
		if dRec.Code != http.StatusBadRequest {
			t.Fatalf("depth 5 save status = %d, want 400 (body=%s)", dRec.Code, dRec.Body.String())
		}

		// GET returns all 3 roots recursively plus default module_config
		lReq := httptest.NewRequest(http.MethodGet, "/api/v1/flowlang/files?pack_dir="+url.QueryEscape(packDir), nil)
		lRec := httptest.NewRecorder()
		handler.ServeHTTP(lRec, lReq)
		if lRec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, body = %s", lRec.Code, lRec.Body.String())
		}
		var resp FlowLangFilesResponse
		if err := json.Unmarshal(lRec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.APIs) != 1 || len(resp.Fns) != 2 || len(resp.Flows) != 1 {
			t.Fatalf("unexpected 3-root counts: apis=%d fns=%d flows=%d", len(resp.APIs), len(resp.Fns), len(resp.Flows))
		}
		if resp.ModuleConfig == nil || resp.ModuleConfig.Roots.Fn != "fns" {
			t.Fatalf("expected default module_config, got %+v", resp.ModuleConfig)
		}
	})

	t.Run("lists_kp_mall_v2_with_vendor_module_config", func(t *testing.T) {
		fixtureDir, err := filepath.Abs(filepath.Join("..", "bizpack", "testdata", "kp-mall-v2"))
		if err != nil {
			t.Fatalf("abs fixtureDir: %v", err)
		}
		svc, err := NewService(Config{AllowedRoot: filepath.Dir(fixtureDir)})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		handler := NewHandler(svc)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/flowlang/files?pack_dir="+url.QueryEscape(fixtureDir), nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET kp-mall-v2 status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var resp FlowLangFilesResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(resp.APIs) != 1 || resp.APIs[0].Path != "apis/order/core.api" {
			t.Fatalf("unexpected apis: %+v", resp.APIs)
		}
		if len(resp.Fns) != 1 || resp.Fns[0].Path != "fns/pricing/discount.fn" {
			t.Fatalf("unexpected fns: %+v", resp.Fns)
		}
		if len(resp.Flows) != 2 {
			t.Fatalf("unexpected flows: %+v", resp.Flows)
		}
		if resp.ModuleConfig == nil || resp.ModuleConfig.Aliases["@pricing/*"] != "fns/pricing/*" {
			t.Fatalf("expected aliases in module_config, got %+v", resp.ModuleConfig)
		}
		pkg, ok := resp.ModuleConfig.Packages["@isv/china-tax"]
		if !ok || pkg.VendorDir != "vendor/@isv/china-tax" || pkg.Exports["fn/vat"].From != "fns/vat.fn" {
			t.Fatalf("expected vendored @isv/china-tax exports in module_config, got %+v", resp.ModuleConfig.Packages)
		}
	})
}
