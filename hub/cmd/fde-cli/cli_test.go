package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

func writePackYAML(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(content), 0o600); err != nil {
		t.Fatalf("write pack.yaml: %v", err)
	}
	return dir
}

func TestRunCLI_ValidateValidAndInvalidPacks(t *testing.T) {
	validDir := writePackYAML(t, `
manifest:
  id: store-replenish
  namespace: store
  version: "1.0.0"
connectors:
  wms:
    env: dev
    base_url: https://wms.dev.internal
    auth_mode: hub_signed_header
    endpoints:
      stock_query:
        method: GET
        path: /api/stock
        kind: query
capabilities:
  store.check_stock:
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch
          op: call
          call: wms.stock_query
      output:
        items: steps.fetch.items
    guardrails:
      - id: min_margin
        expr: "draft.sale_price >= draft.cost_price * 0.8"
        message: "below cost floor"
`)

	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{"validate", validDir}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("valid pack: expected exit 0, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	var validReport struct {
		Valid      bool                   `json:"valid"`
		ErrorCount int                    `json:"error_count"`
		Errors     []pack.ValidationError `json:"errors"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &validReport); err != nil {
		t.Fatalf("decode validate json: %v (raw=%s)", err, stdout.String())
	}
	if !validReport.Valid || validReport.ErrorCount != 0 {
		t.Fatalf("expected valid report, got %+v", validReport)
	}

	// Invalid pack: SSRF raw URL + unbounded for_each + invalid CEL guardrail type
	invalidDir := writePackYAML(t, `
manifest:
  id: bad-pack
  namespace: store
  version: "1.0.0"
connectors:
  wms:
    env: dev
    base_url: https://wms.dev.internal
    auth_mode: hub_signed_header
    endpoints:
      stock_query:
        method: GET
        path: /api/stock
        kind: query
capabilities:
  store.bad_cap:
    query_pipeline:
      timeout: 5s
      steps:
        - id: ssrf
          op: call
          call: "http://169.254.169.254/latest/meta-data"
        - id: unbounded
          op: for_each
          max_items: 200
          concurrency: 10
          steps:
            - id: inner
              op: call
              call: wms.stock_query
    guardrails:
      - id: non_bool_guard
        expr: "1 + 2"
        message: "must be bool"
`)

	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{"validate", invalidDir, "--format", "json"}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("invalid pack: expected non-zero exit code, got 0 (stdout=%s)", stdout.String())
	}
	var invalidReport struct {
		Valid      bool                   `json:"valid"`
		ErrorCount int                    `json:"error_count"`
		Errors     []pack.ValidationError `json:"errors"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &invalidReport); err != nil {
		t.Fatalf("decode invalid report: %v (raw=%s)", err, stdout.String())
	}
	if invalidReport.Valid || invalidReport.ErrorCount < 3 {
		t.Fatalf("expected >= 3 validation errors (SSRF, cap exceeded, non-bool CEL), got %+v", invalidReport)
	}
	outStr := stdout.String()
	if !strings.Contains(outStr, pack.ErrCodeUndeclaredEndpoint) || !strings.Contains(outStr, pack.ErrCodeCapExceeded) || !strings.Contains(outStr, "INVALID_CEL_EXPRESSION") {
		t.Fatalf("expected SSRF, CAP_EXCEEDED, and INVALID_CEL_EXPRESSION in report, got: %s", outStr)
	}

	// Text format check
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{"validate", invalidDir, "--format", "text"}, &stdout, &stderr)
	if code == 0 || !strings.Contains(stdout.String(), pack.ErrCodeUndeclaredEndpoint) {
		t.Fatalf("text format validate: code=%d stdout=%s", code, stdout.String())
	}
}

func TestRunCLI_EvalCEL(t *testing.T) {
	// 1. Bool guardrail evaluation (passing)
	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{
		"eval-cel",
		"--expr", "draft.items.all(i, i.sale_price >= i.cost_price * 0.8)",
		"--data", `{"draft":{"items":[{"sku":"A1","sale_price":90.0,"cost_price":100.0}]}}`,
		"--kind", "bool",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("eval-cel bool pass: expected exit 0, got %d (stderr=%s)", code, stderr.String())
	}
	var res struct {
		OK     bool   `json:"ok"`
		Kind   string `json:"kind"`
		Result any    `json:"result"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("decode eval-cel result: %v", err)
	}
	if !res.OK || res.Result != true {
		t.Fatalf("expected result=true, got %+v", res)
	}

	// 2. String approval routing evaluation
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"eval-cel",
		"--expr", `draft.discount < 0.75 ? "ROUTE_FINANCE_MANAGER" : "SELF_CONFIRM"`,
		"--data", `{"draft":{"discount":0.70}}`,
		"--kind", "string",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("eval-cel string: expected exit 0, got %d (stderr=%s)", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("decode string result: %v", err)
	}
	if res.Result != "ROUTE_FINANCE_MANAGER" {
		t.Fatalf("expected ROUTE_FINANCE_MANAGER, got %+v", res)
	}

	// 3. Static type mismatch when --kind bool given string expr -> non-zero exit
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"eval-cel",
		"--expr", `"not-a-bool"`,
		"--data", `{}`,
		"--kind", "bool",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit on CEL type mismatch, got 0")
	}
}

func TestRunCLI_RunPipelineTraceAndProdMutationHardBlock(t *testing.T) {
	var mutationHits atomic.Int32
	mockBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/stock":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku":   r.URL.Query().Get("sku"),
				"stock": 42,
			})
		case "/api/orders":
			mutationHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"saved": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockBackend.Close()

	// 1. Dev pack query pipeline succeeds and emits ExecutionResult with StepTrace[]
	devPackDir := writePackYAML(t, `
manifest:
  id: store-dev
  namespace: store
  version: "1.0.0"
connectors:
  wms:
    env: dev
    base_url: `+mockBackend.URL+`
    auth_mode: service_account
    endpoints:
      stock_query:
        method: GET
        path: /api/stock
        kind: query
capabilities:
  store.check_stock:
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch_stock
          op: call
          call: wms.stock_query
          params:
            sku: input.sku
      output:
        sku: steps.fetch_stock.sku
        stock: steps.fetch_stock.stock
`)

	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{
		"run-pipeline", devPackDir, "store.check_stock",
		"--input", `{"sku":"SKU-100"}`,
		"--trace",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run-pipeline dev: expected exit 0, got %d (stderr=%s)", code, stderr.String())
	}
	var execRes pipeline.ExecutionResult
	if err := json.Unmarshal(stdout.Bytes(), &execRes); err != nil {
		t.Fatalf("decode ExecutionResult: %v (raw=%s)", err, stdout.String())
	}
	if execRes.Output["sku"] != "SKU-100" || execRes.Output["stock"] != float64(42) {
		t.Fatalf("unexpected pipeline output: %+v", execRes.Output)
	}
	if len(execRes.Traces) != 1 || execRes.Traces[0].StepID != "fetch_stock" {
		t.Fatalf("expected StepTrace for fetch_stock, got %+v", execRes.Traces)
	}

	// 2. Prod pack: mutation endpoint MUST be physically blocked with ErrProdWriteForbiddenInLocalMode (even with --allow-prod-readonly!)
	prodPackDir := writePackYAML(t, `
manifest:
  id: store-prod
  namespace: store
  version: "1.0.0"
connectors:
  wms_prod:
    env: prod
    base_url: `+mockBackend.URL+`
    auth_mode: service_account
    endpoints:
      stock_query:
        method: GET
        path: /api/stock
        kind: query
      save_order:
        method: POST
        path: /api/orders
        kind: mutation
capabilities:
  store.prod_write:
    query_pipeline:
      timeout: 5s
      steps:
        - id: dangerous_write
          op: call
          call: wms_prod.save_order
          body_expr: input
  store.prod_read:
    query_pipeline:
      timeout: 5s
      steps:
        - id: read_stock
          op: call
          call: wms_prod.stock_query
          params:
            sku: input.sku
      output:
        stock: steps.read_stock.stock
`)

	// 2a. Attempt prod mutation WITHOUT --allow-prod-readonly -> MUST fail with ErrProdWriteForbiddenInLocalMode and 0 HTTP hits
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", prodPackDir, "store.prod_write",
		"--input", `{"qty":10}`,
		"--trace",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("prod mutation MUST fail in local CLI mode, got exit 0")
	}
	if !strings.Contains(stderr.String(), pack.ErrProdWriteForbiddenInLocalMode.Error()) {
		t.Fatalf("expected ErrProdWriteForbiddenInLocalMode in stderr, got: %s", stderr.String())
	}

	// 2b. Attempt prod mutation WITH --allow-prod-readonly -> MUST STILL fail with ErrProdWriteForbiddenInLocalMode and 0 HTTP hits
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", prodPackDir, "store.prod_write",
		"--input", `{"qty":10}`,
		"--allow-prod-readonly",
		"--trace",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("prod mutation MUST STILL fail even with --allow-prod-readonly, got exit 0")
	}
	if !strings.Contains(stderr.String(), pack.ErrProdWriteForbiddenInLocalMode.Error()) {
		t.Fatalf("expected ErrProdWriteForbiddenInLocalMode in stderr, got: %s", stderr.String())
	}
	if mutationHits.Load() != 0 {
		t.Fatalf("prod mutation must NEVER send HTTP request in local mode, got %d hits", mutationHits.Load())
	}

	// 2c. Prod read-only query WITHOUT --allow-prod-readonly -> blocked until explicitly opted in
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", prodPackDir, "store.prod_read",
		"--input", `{"sku":"SKU-100"}`,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("prod read without --allow-prod-readonly should require opt-in flag")
	}

	// 2d. Prod read-only query WITH --allow-prod-readonly -> succeeds!
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", prodPackDir, "store.prod_read",
		"--input", `{"sku":"SKU-100"}`,
		"--allow-prod-readonly",
		"--trace",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("prod read with --allow-prod-readonly: expected exit 0, got %d (stderr=%s)", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &execRes); err != nil {
		t.Fatalf("decode prod read result: %v", err)
	}
	if execRes.Output["stock"] != float64(42) {
		t.Fatalf("expected stock=42, got %+v", execRes.Output)
	}
}

func TestRunCLI_SaveEndpointProdMutationBlockedAndHelp(t *testing.T) {
	var hits atomic.Int32
	mockBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer mockBackend.Close()

	prodSaveDir := writePackYAML(t, `
manifest:
  id: prod-save-only
  namespace: store
  version: "1.0.0"
connectors:
  wms_prod:
    env: prod
    base_url: `+mockBackend.URL+`
    auth_mode: service_account
    endpoints:
      save_order:
        method: POST
        path: /api/orders
        kind: mutation
capabilities:
  store.save_order:
    save_endpoint:
      connector_id: wms_prod
      endpoint_id: save_order
`)

	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{
		"run-pipeline", prodSaveDir, "store.save_order",
		"--input", `{"order_id":"ORD-1"}`,
		"--allow-prod-readonly",
		"--save",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("save_endpoint on prod MUST be physically blocked, got exit 0")
	}
	if !strings.Contains(stderr.String(), pack.ErrProdWriteForbiddenInLocalMode.Error()) {
		t.Fatalf("expected ErrProdWriteForbiddenInLocalMode, got: %s", stderr.String())
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP hits on blocked prod save_endpoint, got %d", hits.Load())
	}

	// Help and unknown command
	stdout.Reset()
	stderr.Reset()
	if code := RunCLI([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--help: expected exit 0, got %d", code)
	}
	stdout.Reset()
	stderr.Reset()
	if code := RunCLI([]string{"nonexistent"}, &stdout, &stderr); code != 2 {
		t.Fatalf("unknown command: expected exit 2, got %d", code)
	}
}

