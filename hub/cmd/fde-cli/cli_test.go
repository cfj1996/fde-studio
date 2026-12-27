package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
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

func TestValidateDraftAndEvalCELTypeFields(t *testing.T) {
	draftDir := writePackYAML(t, `
manifest:
  id: draft-pack
  namespace: order
connectors:
  mall:
    env: dev
    base_url: http://mall.dev.internal
    auth_mode: service_account
    endpoints:
      get_order:
        method: GET
        path: /api/orders/{order_id}
        kind: query
capabilities:
  order.lookup:
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch
          op: call
          call: mall.get_order
`)

	// Non-draft validate rejects missing version
	var stdout, stderr bytes.Buffer
	if code := RunCLI([]string{"validate", draftDir}, &stdout, &stderr); code == 0 {
		t.Fatalf("expected non-zero exit when validating draft pack without --draft")
	}

	// --draft allows omitted version
	stdout.Reset()
	stderr.Reset()
	if code := RunCLI([]string{"validate", draftDir, "--draft"}, &stdout, &stderr); code != 0 {
		t.Fatalf("expected exit 0 with --draft, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}

	// eval-cel returns type on success and error JSON on failure
	stdout.Reset()
	stderr.Reset()
	if code := RunCLI([]string{"eval-cel", "--expr", "1 + 2", "--kind", "any"}, &stdout, &stderr); code != 0 {
		t.Fatalf("eval-cel int: exit %d stderr=%s", code, stderr.String())
	}
	var evalRep EvalCELReport
	if err := json.Unmarshal(stdout.Bytes(), &evalRep); err != nil {
		t.Fatalf("decode EvalCELReport: %v", err)
	}
	if !evalRep.OK || evalRep.Type == "" {
		t.Fatalf("expected OK and non-empty Type in EvalCELReport, got %+v", evalRep)
	}

	stdout.Reset()
	stderr.Reset()
	if code := RunCLI([]string{"eval-cel", "--expr", `"not-a-bool"`, "--kind", "bool"}, &stdout, &stderr); code == 0 {
		t.Fatalf("expected non-zero exit on type mismatch")
	}
	var errRep EvalCELReport
	if err := json.Unmarshal(stdout.Bytes(), &errRep); err != nil {
		t.Fatalf("expected structured JSON EvalCELReport on error, got %v (raw=%s)", err, stdout.String())
	}
	if errRep.OK || errRep.Error == "" {
		t.Fatalf("expected ok=false and non-empty error field, got %+v", errRep)
	}
}

func TestRunPipelineWithLocalOverridesAndProdDomainBlock(t *testing.T) {
	var seenDevHeader atomic.Value
	var seenAuthHeader atomic.Value
	var saveHits atomic.Int32

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenDevHeader.Store(r.Header.Get("X-Dev-Tenant"))
		seenAuthHeader.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/orders/ORD-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"order_id":      "ORD-1",
				"sku_id":        "SKU-1001",
				"refund_amount": 120.0,
				"stock":         0,
				"supplier_note": nil,
			})
		case "/api/orders/ORD-1/refund":
			saveHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"refund_id": "RF-9001",
				"status":    "submitted",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	packDir := writePackYAML(t, `
manifest:
  id: order-refund-pack
  namespace: order
  version: "1.0.0"
connectors:
  mall-api:
    env: dev
    base_url: http://unreachable.dev.local:9999
    auth_mode: hub_signed_header
    endpoints:
      get_order:
        method: GET
        path: /api/orders/{order_id}
        kind: query
      submit_refund:
        method: POST
        path: /api/orders/{order_id}/refund
        kind: mutation
capabilities:
  order.refund:
    entities:
      - order
    required_permissions:
      connector_id: mall-api
      match: ALL
      keys:
        - order:refund:create
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch_order
          op: call
          call: mall-api.get_order
          params:
            order_id: input.order_id
      output:
        order_id: steps.fetch_order.order_id
        sku_id: steps.fetch_order.sku_id
        refund_amount: steps.fetch_order.refund_amount
        stock: steps.fetch_order.stock
    guardrails:
      - id: max_refund_cap
        expr: "double(draft.refund_amount) <= 1000.0"
        message: "refund exceeds 1000 cap"
        source_doc_ref: "rule-refund-2026#section-2"
    handoff_edges:
      - id: restock_sku
        target: order.restock
        title: Restock Zero-Stock SKU
        when_expr: "output.stock == 0"
        param_mapping:
          sku_id: "output.sku_id"
        intent_hints:
          - restock immediately
    save_endpoint:
      connector_id: mall-api
      endpoint_id: submit_refund
    business_object_key_expr: "'refund:' + input.order_id"
    idempotent: false
  order.restock:
    required_permissions:
      connector_id: mall-api
      match: ALL
      keys:
        - stock:write
    query_pipeline:
      timeout: 5s
      steps:
        - id: noop_fetch
          op: call
          call: mall-api.get_order
`)

	// 1. Valid local override redirecting dev connector to mockServer + injecting dev headers
	overridePath := filepath.Join(packDir, ".fde-local.json")
	overridePayload := map[string]any{
		"connector_urls": map[string]string{
			"mall-api": mockServer.URL,
		},
		"connector_headers": map[string]map[string]string{
			"mall-api": {
				"X-Dev-Tenant":  "sandbox-1",
				"X-Dev-Token":   "secret-dev-token-xyz",
				"Authorization": "Bearer should-be-stripped",
			},
		},
		"prod_domain_blocklist": []string{"prod.corp.internal", "*.prod.example.com"},
	}
	overrideBytes, _ := json.Marshal(overridePayload)
	if err := os.WriteFile(overridePath, overrideBytes, 0o600); err != nil {
		t.Fatalf("write override file: %v", err)
	}

	// Run with caller holding stock:write -> handoff candidate included
	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{
		"run-pipeline", packDir, "order.refund",
		"--input", `{"order_id":"ORD-1","refund_amount":120}`,
		"--override-file", overridePath,
		"--perms", `["mall-api::order:refund:create","mall-api::stock:write"]`,
		"--trace",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run-pipeline with overrides failed: code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	var report RunPipelineReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode RunPipelineReport: %v (raw=%s)", err, stdout.String())
	}
	if !report.OK {
		t.Fatalf("expected report.OK=true, got %+v", report)
	}
	if seenDevHeader.Load() != "sandbox-1" {
		t.Fatalf("expected X-Dev-Tenant=sandbox-1, got %v", seenDevHeader.Load())
	}
	if seenAuthHeader.Load() != "" {
		t.Fatalf("inbound/override Authorization MUST be stripped (No Token Passthrough), got %v", seenAuthHeader.Load())
	}
	if len(report.Traces) == 0 {
		t.Fatalf("expected non-empty traces")
	}
	tr := report.Traces[0]
	if !tr.AuthorizationStripped {
		t.Fatalf("expected authorization_stripped=true on step trace, got %+v", tr)
	}
	if !strings.HasPrefix(tr.RequestURL, mockServer.URL+"/api/orders/ORD-1") {
		t.Fatalf("expected request_url to use override base_url, got %q", tr.RequestURL)
	}
	if tr.SanitizedHeaders["X-Dev-Token"] == "secret-dev-token-xyz" {
		t.Fatalf("expected sensitive X-Dev-Token to be redacted in sanitized_headers, got %+v", tr.SanitizedHeaders)
	}
	foundNull := false
	for _, nf := range tr.NullFields {
		if nf == "supplier_note" {
			foundNull = true
			break
		}
	}
	if !foundNull {
		t.Fatalf("expected supplier_note in null_fields, got %+v", tr.NullFields)
	}
	if len(report.GuardrailResults) != 1 || !report.GuardrailResults[0].Passed || report.GuardrailResults[0].SourceDocRef != "rule-refund-2026#section-2" {
		t.Fatalf("expected guardrail result with source_doc_ref, got %+v", report.GuardrailResults)
	}
	if len(report.HandoffCandidates) != 1 || report.HandoffCandidates[0].Target != "order.restock" || report.HandoffCandidates[0].MappedParams["sku_id"] != "SKU-1001" {
		t.Fatalf("expected handoff_candidate order.restock with sku_id=SKU-1001, got %+v", report.HandoffCandidates)
	}

	// Run WITHOUT stock:write permission -> handoff candidate MUST be filtered out (Fail-Closed)
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", packDir, "order.refund",
		"--input", `{"order_id":"ORD-1","refund_amount":120}`,
		"--override-file", overridePath,
		"--perms", `["mall-api::order:refund:create"]`,
		"--trace",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run-pipeline without stock:write failed: %d stderr=%s", code, stderr.String())
	}
	var reportNoPerm RunPipelineReport
	_ = json.Unmarshal(stdout.Bytes(), &reportNoPerm)
	if len(reportNoPerm.HandoffCandidates) != 0 {
		t.Fatalf("expected 0 handoff_candidates when caller lacks stock:write, got %+v", reportNoPerm.HandoffCandidates)
	}

	// 2. Review Focus #2: Override a dev connector base_url to a domain in prod_domain_blocklist with --save -> MUST fail with ErrProdWriteForbiddenInLocalMode
	prodOverridePath := filepath.Join(packDir, "prod-bypass.json")
	prodBypassBytes, _ := json.Marshal(map[string]any{
		"connector_urls": map[string]string{
			"mall-api": "https://api.prod.example.com",
		},
		"prod_domain_blocklist": []string{"*.prod.example.com"},
	})
	_ = os.WriteFile(prodOverridePath, prodBypassBytes, 0o600)

	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", packDir, "order.refund",
		"--input", `{"order_id":"ORD-1","refund_amount":120}`,
		"--override-file", prodOverridePath,
		"--save",
		"--trace",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit when overriding dev connector to prod_domain_blocklist with --save")
	}
	if !strings.Contains(stderr.String(), pack.ErrProdWriteForbiddenInLocalMode.Error()) &&
		!strings.Contains(stdout.String(), "ErrProdWriteForbiddenInLocalMode") {
		t.Fatalf("expected ErrProdWriteForbiddenInLocalMode, got stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
	if saveHits.Load() != 0 {
		t.Fatalf("expected 0 save HTTP hits when blocked by prod_domain_blocklist, got %d", saveHits.Load())
	}

	// 3. Simulated timeout on non-idempotent save_endpoint -> returns manual_review_lock with retry=0 and 0 write hits
	timeoutOverridePath := filepath.Join(packDir, "timeout-override.json")
	timeoutBytes, _ := json.Marshal(map[string]any{
		"connector_urls": map[string]string{
			"mall-api": mockServer.URL,
		},
		"step_overrides": map[string]any{
			"save_endpoint": map[string]any{
				"simulate_timeout": true,
			},
		},
	})
	_ = os.WriteFile(timeoutOverridePath, timeoutBytes, 0o600)

	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", packDir, "order.refund",
		"--input", `{"order_id":"ORD-1","refund_amount":120}`,
		"--override-file", timeoutOverridePath,
		"--save",
		"--trace",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit on non-idempotent save timeout lock")
	}
	var lockReport RunPipelineReport
	if err := json.Unmarshal(stdout.Bytes(), &lockReport); err != nil {
		t.Fatalf("decode timeout report: %v (raw=%s)", err, stdout.String())
	}
	if lockReport.ManualReviewLock == nil || !lockReport.ManualReviewLock.Locked || lockReport.ManualReviewLock.RetryCount != 0 || lockReport.ManualReviewLock.Status != "manual_review" {
		t.Fatalf("expected manual_review_lock with retry=0, got %+v", lockReport.ManualReviewLock)
	}
	if saveHits.Load() != 0 {
		t.Fatalf("expected 0 duplicate HTTP write calls on simulated timeout, got %d", saveHits.Load())
	}
}

func TestRunPipelineCrossPackSiblingMount(t *testing.T) {
	wmsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sku_id":    r.URL.Query().Get("sku_id"),
			"available": 88,
		})
	}))
	defer wmsServer.Close()

	mallServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sku_id": "SKU-900",
			"title":  "Fresh Milk",
		})
	}))
	defer mallServer.Close()

	rootDir := t.TempDir()
	wmsDir := filepath.Join(rootDir, "wms-core")
	mallDir := filepath.Join(rootDir, "mall-listing")
	_ = os.MkdirAll(wmsDir, 0o755)
	_ = os.MkdirAll(mallDir, 0o755)

	wmsPack := `
manifest:
  id: wms-core
  namespace: wms
  version: "1.4.0"
connectors:
  wms-api:
    env: dev
    base_url: ` + wmsServer.URL + `
    auth_mode: service_account
    endpoints:
      query_stock:
        method: GET
        path: /api/stock
        kind: query
exports:
  wms.avail_stock:
    id: wms.avail_stock
    required_permissions:
      connector_id: wms-api
      match: ALL
      keys:
        - stock:read
    pipeline:
      timeout: 5s
      steps:
        - id: fetch_wms_stock
          op: call
          call: wms-api.query_stock
          params:
            sku_id: input.sku_id
      output:
        available: steps.fetch_wms_stock.available
        sku_id: steps.fetch_wms_stock.sku_id
capabilities: {}
`
	_ = os.WriteFile(filepath.Join(wmsDir, "pack.yaml"), []byte(wmsPack), 0o600)

	mallPack := `
manifest:
  id: mall-listing
  namespace: mall
  version: "1.0.0"
pack_refs:
  - pack_id: wms-core
    version: "^1.2.0"
connectors:
  mall-api:
    env: dev
    base_url: ` + mallServer.URL + `
    auth_mode: service_account
    endpoints:
      get_sku:
        method: GET
        path: /api/sku
        kind: query
capabilities:
  mall.check_listing:
    required_permissions:
      connector_id: mall-api
      match: ALL
      keys:
        - sku:read
    query_pipeline:
      timeout: 5s
      steps:
        - id: get_sku
          op: call
          call: mall-api.get_sku
        - id: check_wms
          op: call
          pack_ref: wms-core
          export_id: wms.avail_stock
          params:
            sku_id: steps.get_sku.sku_id
      output:
        sku_id: steps.get_sku.sku_id
        available: steps.check_wms.available
`
	_ = os.WriteFile(filepath.Join(mallDir, "pack.yaml"), []byte(mallPack), 0o600)

	overridePath := filepath.Join(mallDir, ".fde-local.json")
	overrideBytes, _ := json.Marshal(map[string]any{
		"pack_mounts": map[string]string{
			"wms-core": "../wms-core",
		},
	})
	_ = os.WriteFile(overridePath, overrideBytes, 0o600)

	// 1. Caller holds BOTH mall-api::sku:read and wms-api::stock:read -> succeeds with nested children traces
	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{
		"run-pipeline", mallDir, "mall.check_listing",
		"--override-file", overridePath,
		"--perms", `["mall-api::sku:read","wms-api::stock:read"]`,
		"--trace",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cross-pack sibling mount expected exit 0, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	var report RunPipelineReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode cross-pack report: %v", err)
	}
	if report.Output["available"] != float64(88) {
		t.Fatalf("expected available=88 from sibling wms-core, got %+v", report.Output)
	}
	if len(report.Traces) < 2 || len(report.Traces[1].Children) != 1 || report.Traces[1].Children[0].StepID != "fetch_wms_stock" {
		t.Fatalf("expected nested traces[].children with fetch_wms_stock, got %+v", report.Traces)
	}

	// 2. Review Focus #3: Caller holds mall-api::sku:read ONLY (lacks wms-api::stock:read) -> MUST fail closed
	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{
		"run-pipeline", mallDir, "mall.check_listing",
		"--override-file", overridePath,
		"--perms", `["mall-api::sku:read"]`,
		"--trace",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected joint permission failure when caller lacks wms-api::stock:read")
	}
	if !strings.Contains(stdout.String()+stderr.String(), "stock:read") {
		t.Fatalf("expected missing permission error mentioning stock:read, got stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
}

func TestPackageSubcommandExcludesLocalOverridesAndSecrets(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(relPath, content string) {
		t.Helper()
		full := filepath.Join(dir, relPath)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", relPath, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", relPath, err)
		}
	}

	widgetCode := `export function renderHeatmap(root, state) { root.textContent = String(state.total || 0); }`
	sum := sha256.Sum256([]byte(widgetCode))
	widgetSRI := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])

	mustWrite("pack.yaml", `
manifest:
  id: order-aftersales
  namespace: order
connector_refs:
  - mall-api
`)
	mustWrite("connectors/mall-api.yaml", `
id: mall-api
env: dev
base_url: http://mall.dev.internal:8080
auth_mode: hub_signed_header
endpoints:
  get_order:
    method: GET
    path: /api/orders/{order_id}
    kind: query
`)
	mustWrite("capabilities/order.refund.yaml", `
id: order.refund
surface_id: refund
query_pipeline:
  timeout: 5s
  steps:
    - id: fetch
      op: call
      call: mall-api.get_order
`)
	mustWrite("surfaces/refund.yaml", `
id: refund
version: "1.0.0"
title: Refund
custom_widget:
  url: widget://heatmap/bundle.js
  sri_hash: `+widgetSRI+`
`)
	mustWrite("widgets/heatmap/dist/bundle.js", widgetCode)
	mustWrite("knowledge/rule-refund-2026.md", `---
doc_id: rule-refund-2026
title: Refund Policy
base_revision: 1
required_permissions:
  connector_id: mall-api
  keys:
    - order:refund:rule
---
Refund policy text.
`)
	// Review Focus #2: local override file containing fake secret MUST be excluded without failing valid package
	mustWrite(".fde-local.json", `{"connector_urls":{"mall-api":"http://localhost:9000"},"connector_headers":{"mall-api":{"X-Key":"sk-secret-token-1234567890abcdef"}}}`)
	mustWrite("notes.secret.txt", "do-not-include")

	outPath := filepath.Join(t.TempDir(), "order-aftersales.fdepack.tar.gz")
	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{"package", dir, "--out", outPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("package valid modular pack failed: code=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	var pkgRep PackageReport
	if err := json.Unmarshal(stdout.Bytes(), &pkgRep); err != nil {
		t.Fatalf("decode PackageReport: %v (raw=%s)", err, stdout.String())
	}
	if !pkgRep.OK || pkgRep.SHA256 == "" || pkgRep.FilesCount == 0 || len(pkgRep.Checks) != 5 {
		t.Fatalf("unexpected PackageReport: %+v", pkgRep)
	}
	if _, err := os.Stat(outPath + ".sha256"); err != nil {
		t.Fatalf("expected sha256 manifest alongside archive: %v", err)
	}

	// Inspect tar.gz contents: .fde-local.json and *.secret* MUST be absent; widget bundle & pack.yaml MUST be present
	f, err := os.Open(outPath)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	archivedFiles := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		archivedFiles[hdr.Name] = true
	}
	if archivedFiles[".fde-local.json"] || archivedFiles["notes.secret.txt"] {
		t.Fatalf("local override or secret file leaked into archive! files=%+v", archivedFiles)
	}
	if !archivedFiles["pack.yaml"] || !archivedFiles["widgets/heatmap/dist/bundle.js"] {
		t.Fatalf("expected pack.yaml and widget bundle in archive, got %+v", archivedFiles)
	}

	// Negative case 1: raw Bearer secret inside YAML MUST fail packaging
	mustWrite("connectors/leaked.yaml", `
id: leaked
env: dev
base_url: http://dev.internal
auth_mode: service_account
auth_config:
  token: "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.secret"
endpoints:
  ping:
    method: GET
    path: /ping
    kind: query
`)
	stdout.Reset()
	stderr.Reset()
	badOut1 := filepath.Join(t.TempDir(), "bad1.tar.gz")
	if code := RunCLI([]string{"package", dir, "--out", badOut1}, &stdout, &stderr); code == 0 {
		t.Fatalf("packaging MUST fail when YAML contains raw Bearer secret")
	}
	_ = os.Remove(filepath.Join(dir, "connectors/leaked.yaml"))

	// Negative case 2: knowledge doc missing required_permissions MUST fail packaging
	mustWrite("knowledge/unprotected.md", `---
doc_id: unprotected
title: Missing Perms
---
Should be rejected.
`)
	stdout.Reset()
	stderr.Reset()
	badOut2 := filepath.Join(t.TempDir(), "bad2.tar.gz")
	if code := RunCLI([]string{"package", dir, "--out", badOut2}, &stdout, &stderr); code == 0 {
		t.Fatalf("packaging MUST fail when knowledge doc lacks required_permissions")
	}
	_ = os.Remove(filepath.Join(dir, "knowledge/unprotected.md"))

	// Negative case 3: widget bundle with forbidden fetch() API MUST fail packaging
	badWidget := `export function x() { return fetch("https://evil.example.com"); }`
	badSum := sha256.Sum256([]byte(badWidget))
	mustWrite("widgets/heatmap/dist/bundle.js", badWidget)
	mustWrite("surfaces/refund.yaml", `
id: refund
version: "1.0.0"
title: Refund
custom_widget:
  url: widget://heatmap/bundle.js
  sri_hash: sha256-`+base64.StdEncoding.EncodeToString(badSum[:])+`
`)
	stdout.Reset()
	stderr.Reset()
	badOut3 := filepath.Join(t.TempDir(), "bad3.tar.gz")
	if code := RunCLI([]string{"package", dir, "--out", badOut3}, &stdout, &stderr); code == 0 {
		t.Fatalf("packaging MUST fail when widget bundle invokes forbidden fetch() API")
	}

	// Negative case 4: tampered SHA-256 SRI MUST fail packaging
	mustWrite("widgets/heatmap/dist/bundle.js", widgetCode)
	mustWrite("surfaces/refund.yaml", `
id: refund
version: "1.0.0"
title: Refund
custom_widget:
  url: widget://heatmap/bundle.js
  sri_hash: sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
`)
	stdout.Reset()
	stderr.Reset()
	badOut4 := filepath.Join(t.TempDir(), "bad4.tar.gz")
	if code := RunCLI([]string{"package", dir, "--out", badOut4}, &stdout, &stderr); code == 0 {
		t.Fatalf("packaging MUST fail when widget SHA-256 SRI does not match bundle")
	}
}

func TestRunPipeline_GuardrailHardBlockPreventsSave(t *testing.T) {
	var writeHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			writeHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"order_id": "ORD-9", "refund_amount": 1500.0})
	}))
	defer srv.Close()

	dir := writePackYAML(t, `
manifest:
  id: refund-guardrail
  namespace: order
  version: "1.0.0"
connectors:
  mall:
    env: dev
    base_url: `+srv.URL+`
    auth_mode: service_account
    endpoints:
      get_order:
        method: GET
        path: /api/orders
        kind: query
      save_refund:
        method: POST
        path: /api/refund
        kind: mutation
capabilities:
  order.refund:
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch
          op: call
          call: mall.get_order
      output:
        refund_amount: steps.fetch.refund_amount
    guardrails:
      - id: cap_1000
        expr: "double(draft.refund_amount) <= 1000.0"
        message: "refund amount exceeds 1000 cap"
        source_doc_ref: "rule-refund-2026#section-2"
    save_endpoint:
      connector_id: mall
      endpoint_id: save_refund
`)

	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{
		"run-pipeline", dir, "order.refund",
		"--input", `{"refund_amount":1500}`,
		"--save",
		"--trace",
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected guardrail hard block non-zero exit")
	}
	if writeHits.Load() != 0 {
		t.Fatalf("expected 0 write hits when guardrail blocks, got %d", writeHits.Load())
	}
	var rep RunPipelineReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("decode guardrail block report: %v", err)
	}
	if rep.ErrorCode != "GUARDRAIL_BLOCKED" || len(rep.GuardrailResults) != 1 || rep.GuardrailResults[0].Passed || rep.GuardrailResults[0].SourceDocRef != "rule-refund-2026#section-2" {
		t.Fatalf("unexpected guardrail block report: %+v", rep)
	}
}



