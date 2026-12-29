package pipeline_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

func floatPtr(v float64) *float64 { return &v }

func TestExecutor_QueryPipelineReadOnlyLockAndConfirmedPOST(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{"g1"}})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "goods", Namespace: "goods", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"micro": {
				ID: "micro", Env: pack.EnvProd, BaseURL: srv.URL, AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"sup_save":           {ID: "sup_save", Method: "POST", Path: "/goods/supSave", Kind: pack.EndpointKindMutation},
					"page_unconfirmed":   {ID: "page_unconfirmed", Method: "POST", Path: "/goods/page", Kind: pack.EndpointKindQuery},
					"page_confirmed":     {ID: "page_confirmed", Method: "POST", Path: "/goods/page", Kind: pack.EndpointKindQuery, ReadOnlyConfirmed: true},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"micro": "k"}))

	// 1. Mutation in query_pipeline MUST fail with ErrQueryMutationForbidden even if on_error: fallback is set.
	_, err := exec.Run(context.Background(), p, pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{ID: "sneak_write", Op: pack.OpCall, Call: "micro.sup_save", OnError: "fallback", Fallback: map[string]any{"bypass": true}},
		},
	}, nil, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrQueryMutationForbidden) {
		t.Fatalf("expected ErrQueryMutationForbidden, got %v", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("blocked mutation must not hit upstream, hits=%d", hits)
	}

	// 2. Unconfirmed POST query MUST fail.
	_, err = exec.Run(context.Background(), p, pack.PipelineSpec{
		Timeout: "2s",
		Steps:   []pack.StepSpec{{ID: "q1", Op: pack.OpCall, Call: "micro.page_unconfirmed"}},
	}, nil, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrQueryMutationForbidden) {
		t.Fatalf("expected ErrQueryMutationForbidden for unconfirmed POST query, got %v", err)
	}

	// 3. Confirmed read-only POST query MUST succeed.
	res, err := exec.Run(context.Background(), p, pack.PipelineSpec{
		Timeout: "2s",
		Steps:   []pack.StepSpec{{ID: "q2", Op: pack.OpCall, Call: "micro.page_confirmed"}},
	}, nil, newTestPrincipal())
	if err != nil {
		t.Fatalf("expected confirmed POST query to succeed, got %v", err)
	}
	if res.Steps["q2"] == nil || atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("unexpected confirmed POST query result: %+v hits=%d", res, hits)
	}
}

func TestExecutor_CallWriteEndpoint_AllEncodingsAndNoQueryBodyMixing(t *testing.T) {
	type capturedReq struct {
		Path        string
		RawQuery    string
		ContentType string
		CustomHdr   string
		AuthHdr     string
		Body        string
	}
	var last capturedReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		last = capturedReq{
			Path:        r.URL.EscapedPath(),
			RawQuery:    r.URL.RawQuery,
			ContentType: r.Header.Get("Content-Type"),
			CustomHdr:   r.Header.Get("X-Biz-Source"),
			AuthHdr:     r.Header.Get("Authorization"),
			Body:        string(b),
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "ok": true})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall", Namespace: "mall", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"mall": {
				ID: "mall", Env: pack.EnvDev, BaseURL: srv.URL, AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"save_json":      {ID: "save_json", Method: "POST", Path: "/goods/{goods_id}/save", Kind: pack.EndpointKindMutation},
					"save_query":     {ID: "save_query", Method: "POST", Path: "/goods/supSave", Kind: pack.EndpointKindMutation},
					"save_form":      {ID: "save_form", Method: "POST", Path: "/goods/formSave", Kind: pack.EndpointKindMutation},
					"save_multipart": {ID: "save_multipart", Method: "POST", Path: "/goods/uploadMeta", Kind: pack.EndpointKindMutation},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"mall": "svc-token"}))
	princ := newTestPrincipal()

	// 1. JSON encoding: explicit path_params (escaped), query_params (uri_component %20), body_expr, headers_expr.
	// Payload fields MUST NOT be dumped into both query AND body!
	_, err := exec.CallWriteEndpoint(context.Background(), p, pack.EndpointRef{
		ConnectorID:   "mall",
		EndpointID:    "save_json",
		Encoding:      pack.WriteEncodingJSON,
		QueryEncoding: "uri_component",
		PathParams:    map[string]string{"goods_id": "input.goods_id"},
		QueryParams:   map[string]string{"shop_name": "input.shop_name"},
		BodyExpr:      `{"title": input.title, "price": input.price}`,
		HeadersExpr:   map[string]string{"X-Biz-Source": "'studio'", "Authorization": "'Bearer EVIL_OVERRIDE'"},
	}, map[string]any{
		"goods_id":  "sku/100 1",
		"shop_name": "Flagship Store",
		"title":     "Coffee Beans",
		"price":     2990,
	}, princ)
	if err != nil {
		t.Fatalf("CallWriteEndpoint JSON: %v", err)
	}
	if last.Path != "/goods/sku%2F100%201/save" {
		t.Fatalf("expected path-escaped URL, got %q", last.Path)
	}
	if last.RawQuery != "shop_name=Flagship%20Store" {
		t.Fatalf("expected uri_component %%20 query without body leak, got %q", last.RawQuery)
	}
	if !strings.Contains(last.Body, `"title":"Coffee Beans"`) || strings.Contains(last.Body, "shop_name") {
		t.Fatalf("expected clean JSON body without query leakage, got %q", last.Body)
	}
	if last.CustomHdr != "studio" || last.AuthHdr != "Bearer svc-token" {
		t.Fatalf("headers_expr or auth protection failed: custom=%q auth=%q", last.CustomHdr, last.AuthHdr)
	}

	// 2. Pure-query POST: ZERO body and NO Content-Type: application/json!
	_, err = exec.CallWriteEndpoint(context.Background(), p, pack.EndpointRef{
		ConnectorID: "mall",
		EndpointID:  "save_query",
		Encoding:    pack.WriteEncodingQuery,
		QueryParams: map[string]string{"name": "input.name", "sku": "input.sku"},
	}, map[string]any{"name": "Red Apple", "sku": "A1"}, princ)
	if err != nil {
		t.Fatalf("CallWriteEndpoint query: %v", err)
	}
	if last.Body != "" || last.ContentType != "" {
		t.Fatalf("pure-query POST MUST have empty body and no Content-Type, got body=%q ct=%q", last.Body, last.ContentType)
	}
	if last.RawQuery != "name=Red%20Apple&sku=A1" {
		t.Fatalf("expected uri_component %%20 query string, got %q", last.RawQuery)
	}

	// 3. Form encoding: application/x-www-form-urlencoded body, empty query.
	_, err = exec.CallWriteEndpoint(context.Background(), p, pack.EndpointRef{
		ConnectorID: "mall",
		EndpointID:  "save_form",
		Encoding:    pack.WriteEncodingForm,
	}, map[string]any{"sku": "B2", "qty": 10}, princ)
	if err != nil {
		t.Fatalf("CallWriteEndpoint form: %v", err)
	}
	if last.ContentType != "application/x-www-form-urlencoded" || last.RawQuery != "" || last.Body != "qty=10&sku=B2" {
		t.Fatalf("unexpected form request: ct=%q q=%q body=%q", last.ContentType, last.RawQuery, last.Body)
	}

	// 4. Multipart encoding: multipart/form-data body, empty query.
	_, err = exec.CallWriteEndpoint(context.Background(), p, pack.EndpointRef{
		ConnectorID: "mall",
		EndpointID:  "save_multipart",
		Encoding:    pack.WriteEncodingMultipart,
	}, map[string]any{"title": "Banner"}, princ)
	if err != nil {
		t.Fatalf("CallWriteEndpoint multipart: %v", err)
	}
	if !strings.HasPrefix(last.ContentType, "multipart/form-data;") || last.RawQuery != "" || !strings.Contains(last.Body, "Banner") {
		t.Fatalf("unexpected multipart request: ct=%q q=%q body=%q", last.ContentType, last.RawQuery, last.Body)
	}
}

func TestExecutor_HTTP200BusinessErrorNormalizationAndRedirectBlock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/biz-fail-code":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 500, "msg": "库存不足"})
		case "/biz-fail-expr":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errCode": "E_LOCKED", "errMsg": "locked"})
		case "/biz-ok":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": 1}})
		case "/redirect":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		}
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "erp", Namespace: "erp", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"erp": {
				ID: "erp", Env: pack.EnvProd, BaseURL: srv.URL, AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"fail_code": {
						ID: "fail_code", Method: "GET", Path: "/biz-fail-code", Kind: pack.EndpointKindQuery,
						SuccessCodes: []any{0, 200},
						BizCodeExpr:  "string(resp.code)",
						BizMsgExpr:   "resp.msg",
					},
					"fail_expr": {
						ID: "fail_expr", Method: "GET", Path: "/biz-fail-expr", Kind: pack.EndpointKindQuery,
						SuccessExpr: "resp.success == true",
						BizCodeExpr: "resp.errCode",
						ErrorCatalog: map[string]pack.BusinessErrorEntry{
							"E_LOCKED": {SemanticCode: pipeline.SemanticCodeUserActionRequired, Message: "单据已被锁定"},
						},
					},
					"ok": {
						ID: "ok", Method: "GET", Path: "/biz-ok", Kind: pack.EndpointKindQuery,
						SuccessCodes: []any{0},
					},
					"redir": {
						ID: "redir", Method: "GET", Path: "/redirect", Kind: pack.EndpointKindQuery,
					},
				},
			},
		},
	}

	client := security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{AllowPrivateForTests: true})
	exec := pipeline.NewExecutor(newTestCEL(t), client, newTestDownstreamAuth(map[string]string{"erp": "k"}))

	// HTTP 200 with code=500 MUST fail as UpstreamBusinessError!
	_, err := exec.CallEndpoint(context.Background(), p, pack.EndpointRef{Call: "erp.fail_code"}, nil, nil, newTestPrincipal())
	var bizErr *pipeline.UpstreamBusinessError
	if !errors.As(err, &bizErr) || bizErr.BizCode != "500" || bizErr.Message != "库存不足" {
		t.Fatalf("expected UpstreamBusinessError(500, 库存不足), got %v", err)
	}

	// HTTP 200 with success=false + error_catalog MUST map to catalog semantic code & message.
	_, err = exec.CallEndpoint(context.Background(), p, pack.EndpointRef{Call: "erp.fail_expr"}, nil, nil, newTestPrincipal())
	bizErr = nil
	if !errors.As(err, &bizErr) || bizErr.SemanticCode != pipeline.SemanticCodeUserActionRequired || bizErr.Message != "单据已被锁定" {
		t.Fatalf("expected catalog-normalized UpstreamBusinessError, got %v", err)
	}

	// HTTP 200 with code=0 succeeds.
	if _, err := exec.CallEndpoint(context.Background(), p, pack.EndpointRef{Call: "erp.ok"}, nil, nil, newTestPrincipal()); err != nil {
		t.Fatalf("expected biz-ok to succeed, got %v", err)
	}

	// HTTP 302 redirect MUST be blocked (ErrRedirectBlocked).
	if _, err := exec.CallEndpoint(context.Background(), p, pack.EndpointRef{Call: "erp.redir"}, nil, nil, newTestPrincipal()); !errors.Is(err, pipeline.ErrRedirectBlocked) {
		t.Fatalf("expected ErrRedirectBlocked on 302, got %v", err)
	}
}

func TestExecutor_TransformStepFieldMappingsAndOutputPick(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":            "G-100",
			"goods_name":    "Organic Tea",
			"price_fen":     1250,
			"status_code":   "1",
			"internal_cost": 400,
			"db_secret_col": "NEVER_EXPOSE",
		})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "goods", Namespace: "goods", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"micro": {
				ID: "micro", Env: pack.EnvProd, BaseURL: srv.URL, AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"detail": {ID: "detail", Method: "GET", Path: "/goods/detail", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"micro": "k"}))
	scale := 0.01
	res, err := exec.Run(context.Background(), p, pack.PipelineSpec{
		Timeout: "3s",
		Steps: []pack.StepSpec{
			{ID: "raw", Op: pack.OpCall, Call: "micro.detail"},
			{
				ID:         "mapped",
				Op:         pack.OpTransform,
				SourceExpr: "steps.raw",
				FieldMappings: []pack.FieldMapping{
					{From: "goods_name", To: "name"},
					{From: "price_fen", To: "price_yuan", Scale: &scale},
					{From: "status_code", To: "status", EnumMap: map[string]string{"1": "ON_SALE", "0": "OFF_SALE"}},
				},
				OutputPick: []string{"id", "name", "price_yuan", "status"},
			},
		},
		Output: map[string]string{
			"item": "steps.mapped",
		},
	}, nil, newTestPrincipal())
	if err != nil {
		t.Fatalf("transform pipeline failed: %v", err)
	}

	item, ok := res.Output["item"].(map[string]any)
	if !ok {
		t.Fatalf("expected map output, got %T", res.Output["item"])
	}
	if item["name"] != "Organic Tea" || item["price_yuan"] != 12.5 || item["status"] != "ON_SALE" {
		t.Fatalf("unexpected mapped values: %+v", item)
	}
	if _, leaked := item["internal_cost"]; leaked {
		t.Fatalf("output_pick failed to prune internal_cost: %+v", item)
	}
	if _, leaked := item["db_secret_col"]; leaked {
		t.Fatalf("output_pick failed to prune db_secret_col: %+v", item)
	}

	// Verify reverse direction mapping (yuan -> fen, ON_SALE -> "1").
	revMapped, err := pipeline.ApplyFieldMappings(newTestCEL(t), map[string]any{
		"price_yuan": 12.5,
		"status":     "ON_SALE",
	}, []pack.FieldMapping{
		{From: "price_fen", To: "price_yuan", Scale: floatPtr(0.01), Direction: "reverse"},
		{From: "status_code", To: "status", EnumMap: map[string]string{"1": "ON_SALE", "0": "OFF_SALE"}, Direction: "reverse"},
	}, celengine.EvalContext{})
	if err != nil {
		t.Fatalf("reverse ApplyFieldMappings: %v", err)
	}
	rm := revMapped.(map[string]any)
	if rm["price_fen"] != 1250.0 || rm["status_code"] != "1" {
		t.Fatalf("unexpected reverse mapping result: %+v", rm)
	}
}

func TestMCPProxy_TenantEnvIsolatedCircuitBreakerAndBulkhead(t *testing.T) {
	slowRelease := make(chan struct{})
	failTenantA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failTenantA.Close()

	okTenantB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"ok": true}})
	}))
	defer okTenantB.Close()

	slowTenantA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-slowRelease
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"slow": true}})
	}))
	defer slowTenantA.Close()

	proxy := pipeline.NewMCPProxyExecutor(map[string]pipeline.ManagedMCPEndpoint{
		"tenant-a::prod::shared-mcp": {EndpointURL: failTenantA.URL, Timeout: time.Second},
		"tenant-b::prod::shared-mcp": {EndpointURL: okTenantB.URL, Timeout: time.Second},
		"tenant-a::prod::slow-mcp":   {EndpointURL: slowTenantA.URL, Timeout: 2 * time.Second},
		"tenant-b::prod::slow-mcp":   {EndpointURL: okTenantB.URL, Timeout: time.Second},
	}, 1)
	proxy.HTTPClient = okTenantB.Client()

	pA := &auth.Principal{Sub: "uA", TenantID: "tenant-a", Env: "prod"}
	pB := &auth.Principal{Sub: "uB", TenantID: "tenant-b", Env: "prod"}

	// Trip tenant-a circuit breaker on shared-mcp.
	for i := 0; i < 3; i++ {
		_, _ = proxy.InvokeQuery(context.Background(), pipeline.InvokeRequest{Principal: pA, ConnectorID: "shared-mcp", CapabilityID: "c"})
	}
	if _, err := proxy.InvokeQuery(context.Background(), pipeline.InvokeRequest{Principal: pA, ConnectorID: "shared-mcp", CapabilityID: "c"}); !errors.Is(err, pipeline.ErrMCPProxyCircuitOpen) {
		t.Fatalf("expected tenant-a circuit open, got %v", err)
	}
	// Tenant-b on the SAME connector_id MUST remain completely unaffected!
	if res, err := proxy.InvokeQuery(context.Background(), pipeline.InvokeRequest{Principal: pB, ConnectorID: "shared-mcp", CapabilityID: "c"}); err != nil || res.Status != "ok" {
		t.Fatalf("tenant-b must NOT be impacted by tenant-a circuit open: res=%v err=%v", res, err)
	}

	// Saturate tenant-a bulkhead (maxConcurrent=1) on slow-mcp.
	doneA := make(chan struct{})
	go func() {
		defer close(doneA)
		_, _ = proxy.InvokeQuery(context.Background(), pipeline.InvokeRequest{Principal: pA, ConnectorID: "slow-mcp", CapabilityID: "c"})
	}()
	time.Sleep(50 * time.Millisecond)

	if _, err := proxy.InvokeQuery(context.Background(), pipeline.InvokeRequest{Principal: pA, ConnectorID: "slow-mcp", CapabilityID: "c"}); !errors.Is(err, pipeline.ErrMCPProxyBulkheadFull) {
		t.Fatalf("expected tenant-a bulkhead saturated, got %v", err)
	}
	// Tenant-b on the SAME connector_id MUST NOT be blocked by tenant-a bulkhead!
	if res, err := proxy.InvokeQuery(context.Background(), pipeline.InvokeRequest{Principal: pB, ConnectorID: "slow-mcp", CapabilityID: "c"}); err != nil || res.Status != "ok" {
		t.Fatalf("tenant-b must NOT be starved by tenant-a bulkhead: res=%v err=%v", res, err)
	}
	close(slowRelease)
	<-doneA
}
