package pipeline_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

func newTestCEL(t *testing.T) *celengine.Engine {
	t.Helper()
	eng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("celengine.NewEngine: %v", err)
	}
	return eng
}

func newTestDownstreamAuth(secrets map[string]string) auth.DownstreamAuthProvider {
	return auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{
		Secrets: auth.NewStaticSecretResolver(secrets),
	})
}

func newTestPrincipal() *auth.Principal {
	return &auth.Principal{
		Sub:       "u-1001",
		ClientID:  "mcp-client",
		TrustTier: "INTERNAL",
		SiteID:    "S001",
		RawToken:  "inbound-mcp-secret-token-must-never-leak",
	}
}

func TestExecutor_SequenceAndParallelMerge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/orders/ORD-42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"order_id": "ORD-42",
				"sku_id":   "SKU-9",
				"amount":   199.5,
			})
		case "/refund/options":
			if r.URL.Query().Get("order_id") != "ORD-42" {
				http.Error(w, "bad order_id", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"eligible":   true,
				"max_refund": 199.5,
			})
		case "/wms/stock":
			if r.URL.Query().Get("sku_id") != "SKU-9" {
				http.Error(w, "bad sku_id", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku_id":    "SKU-9",
				"available": 14,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"oms": {
				ID:       "oms",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeHubSignedHeader,
				Endpoints: map[string]pack.EndpointSpec{
					"get_order":      {ID: "get_order", Method: "GET", Path: "/orders/{order_id}", Kind: pack.EndpointKindQuery},
					"refund_options": {ID: "refund_options", Method: "GET", Path: "/refund/options", Kind: pack.EndpointKindQuery},
					"wms_stock":      {ID: "wms_stock", Method: "GET", Path: "/wms/stock", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	spec := pack.PipelineSpec{
		Timeout: "5s",
		Steps: []pack.StepSpec{
			{
				ID: "flow",
				Op: pack.OpSequence,
				Steps: []pack.StepSpec{
					{
						ID:          "order",
						Op:          pack.OpCall,
						ConnectorID: "oms",
						EndpointID:  "get_order",
						Params:      map[string]string{"order_id": "input.order_id"},
					},
					{
						ID: "enrich",
						Op: pack.OpParallel,
						Steps: []pack.StepSpec{
							{
								ID:     "refund",
								Op:     pack.OpCall,
								Call:   "oms.refund_options",
								Params: map[string]string{"order_id": "steps.order.order_id"},
							},
							{
								ID:     "stock",
								Op:     pack.OpCall,
								Call:   "oms.wms_stock",
								Params: map[string]string{"sku_id": "steps.order.sku_id"},
							},
						},
					},
				},
			},
		},
		Output: map[string]string{
			"order_id":  "steps.order.order_id",
			"eligible":  "steps.refund.eligible",
			"available": "steps.stock.available",
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"oms": "oms-secret"}))
	res, err := exec.Run(context.Background(), p, spec, map[string]any{"order_id": "ORD-42"}, newTestPrincipal())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	if res.Output["order_id"] != "ORD-42" {
		t.Fatalf("expected order_id=ORD-42, got %v", res.Output["order_id"])
	}
	if res.Output["eligible"] != true {
		t.Fatalf("expected eligible=true, got %v", res.Output["eligible"])
	}
	if fmt.Sprint(res.Output["available"]) != "14" {
		t.Fatalf("expected available=14, got %v", res.Output["available"])
	}

	traceIDs := make(map[string]pipeline.StepTrace)
	for _, tr := range res.Traces {
		traceIDs[tr.StepID] = tr
	}
	for _, want := range []string{"flow", "order", "enrich", "refund", "stock"} {
		tr, ok := traceIDs[want]
		if !ok {
			t.Errorf("missing StepTrace for %q", want)
			continue
		}
		if tr.Error != "" {
			t.Errorf("step %q unexpected trace error: %s", want, tr.Error)
		}
	}
}

func TestExecutor_ForEachConcurrencyCapAndMaxItems(t *testing.T) {
	var inFlight int64
	var maxInFlight int64
	var calls int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			prev := atomic.LoadInt64(&maxInFlight)
			if cur <= prev || atomic.CompareAndSwapInt64(&maxInFlight, prev, cur) {
				break
			}
		}
		atomic.AddInt64(&calls, 1)
		time.Sleep(25 * time.Millisecond)
		atomic.AddInt64(&inFlight, -1)

		sku := r.URL.Query().Get("sku")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sku": sku, "price": 99})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall-pack", Namespace: "mall", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"catalog": {
				ID:       "catalog",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"sku_detail": {ID: "sku_detail", Method: "GET", Path: "/sku", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"catalog": "svc-key"}))

	skus := make([]any, 10)
	for i := range skus {
		skus[i] = fmt.Sprintf("SKU-%d", i)
	}

	spec := pack.PipelineSpec{
		Timeout: "5s",
		Steps: []pack.StepSpec{
			{
				ID:          "enrich_skus",
				Op:          pack.OpForEach,
				ItemsExpr:   "input.skus",
				MaxItems:    20,
				Concurrency: 2,
				Steps: []pack.StepSpec{
					{
						ID:     "get_sku",
						Op:     pack.OpCall,
						Call:   "catalog.sku_detail",
						Params: map[string]string{"sku": "item"},
					},
				},
			},
		},
		Output: map[string]string{"items": "steps.enrich_skus"},
	}

	res, err := exec.Run(context.Background(), p, spec, map[string]any{"skus": skus}, newTestPrincipal())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if gotMax := atomic.LoadInt64(&maxInFlight); gotMax > 2 {
		t.Fatalf("expected max in-flight <= 2, got %d", gotMax)
	}
	items, ok := res.Output["items"].([]any)
	if !ok || len(items) != 10 {
		t.Fatalf("expected 10 items, got %T len=%d", res.Output["items"], len(items))
	}
	first := items[0].(map[string]any)
	last := items[9].(map[string]any)
	if first["sku"] != "SKU-0" || last["sku"] != "SKU-9" {
		t.Fatalf("expected deterministic ordering SKU-0..SKU-9, got first=%v last=%v", first["sku"], last["sku"])
	}

	// Now test runtime max_items guard
	atomic.StoreInt64(&calls, 0)
	specMax := spec
	specMax.Steps = []pack.StepSpec{
		{
			ID:          "too_many",
			Op:          pack.OpForEach,
			ItemsExpr:   "input.skus",
			MaxItems:    5,
			Concurrency: 2,
			Steps:       spec.Steps[0].Steps,
		},
	}
	_, err = exec.Run(context.Background(), p, specMax, map[string]any{"skus": skus}, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrMaxItemsExceeded) {
		t.Fatalf("expected ErrMaxItemsExceeded, got %v", err)
	}
	if got := atomic.LoadInt64(&calls); got != 0 {
		t.Fatalf("expected 0 HTTP calls when max_items exceeded, got %d", got)
	}
}

func TestExecutor_PaginateStopsAtMaxPages(t *testing.T) {
	var pageCalls int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt64(&pageCalls, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items":       []any{map[string]any{"id": fmt.Sprintf("item-%d", n)}},
			"next_cursor": fmt.Sprintf("cursor-%d", n+1), // infinite cursor
		})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "erp", Namespace: "erp", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"erp": {
				ID:       "erp",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"list_orders": {ID: "list_orders", Method: "GET", Path: "/orders", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	spec := pack.PipelineSpec{
		Timeout: "5s",
		Steps: []pack.StepSpec{
			{
				ID:          "orders",
				Op:          pack.OpPaginate,
				Call:        "erp.list_orders",
				MaxPages:    3,
				CursorParam: "cursor",
				CursorExpr:  "resp.next_cursor",
				ItemsPath:   "items",
			},
		},
		Output: map[string]string{
			"items":     "steps.orders.items",
			"truncated": "steps.orders.truncated",
			"pages":     "steps.orders.pages",
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"erp": "k"}))
	res, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	if atomic.LoadInt64(&pageCalls) != 3 {
		t.Fatalf("expected exactly 3 page calls, got %d", atomic.LoadInt64(&pageCalls))
	}
	if res.Output["truncated"] != true {
		t.Fatalf("expected truncated=true, got %v", res.Output["truncated"])
	}
	items := res.Output["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("expected 3 collected items, got %d", len(items))
	}
}

func TestExecutor_SwitchTimeoutFallbackAndReadOnlyRetry(t *testing.T) {
	var retryHits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/slow-reco":
			time.Sleep(200 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{"score": 99})
		case "/flaky-vip":
			n := atomic.AddInt64(&retryHits, 1)
			if n <= 2 {
				http.Error(w, "temporary error", http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tier_badge": "GOLD"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "crm", Namespace: "crm", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"crm": {
				ID:       "crm",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"slow_reco": {ID: "slow_reco", Method: "GET", Path: "/slow-reco", Kind: pack.EndpointKindQuery},
					"flaky_vip": {ID: "flaky_vip", Method: "GET", Path: "/flaky-vip", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	spec := pack.PipelineSpec{
		Timeout: "5s",
		Steps: []pack.StepSpec{
			{
				ID: "route_tier",
				Op: pack.OpSwitch,
				Cases: []pack.SwitchCase{
					{
						When: `input.tier == "VIP"`,
						Steps: []pack.StepSpec{
							{
								ID:    "vip_info",
								Op:    pack.OpCall,
								Call:  "crm.flaky_vip",
								Retry: 2,
							},
						},
					},
				},
			},
			{
				ID:       "optional_reco",
				Op:       pack.OpCall,
				Call:     "crm.slow_reco",
				Timeout:  "50ms",
				OnError:  "fallback",
				Fallback: map[string]any{"score": 0, "degraded": true},
			},
		},
		Output: map[string]string{
			"badge":    "steps.vip_info.tier_badge",
			"degraded": "steps.optional_reco.degraded",
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"crm": "k"}))
	res, err := exec.Run(context.Background(), p, spec, map[string]any{"tier": "VIP"}, newTestPrincipal())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.Output["badge"] != "GOLD" {
		t.Fatalf("expected GOLD after retries, got %v", res.Output["badge"])
	}
	if atomic.LoadInt64(&retryHits) != 3 {
		t.Fatalf("expected 3 attempts (1 + 2 retries), got %d", atomic.LoadInt64(&retryHits))
	}
	if res.Output["degraded"] != true {
		t.Fatalf("expected fallback degraded=true, got %v", res.Output["degraded"])
	}

	foundFallback := false
	for _, tr := range res.Traces {
		if tr.StepID == "optional_reco" {
			if !tr.FallbackUsed {
				t.Errorf("expected FallbackUsed=true for optional_reco")
			}
			if tr.Error == "" {
				t.Errorf("expected timeout error captured in trace for optional_reco")
			}
			foundFallback = true
		}
	}
	if !foundFallback {
		t.Fatalf("missing StepTrace for optional_reco")
	}
}

func TestExecutor_BlocksUndeclaredEndpointAtRuntime(t *testing.T) {
	p := &pack.Pack{
		Manifest:   pack.Manifest{ID: "store", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{},
	}

	spec := pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{
				ID:       "ssrf_attempt",
				Op:       pack.OpCall,
				Call:     "http://169.254.169.254/latest/meta-data",
				OnError:  "fallback", // security block must NOT be swallowed by fallback
				Fallback: map[string]any{"ok": true},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), http.DefaultClient, newTestDownstreamAuth(nil))
	_, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrEndpointNotAllowed) {
		t.Fatalf("expected ErrEndpointNotAllowed, got %v", err)
	}
}

func TestExecutor_LocalDevModeBlocksProdMutation(t *testing.T) {
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "prod-pack", Namespace: "prodops", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"erp_prod": {
				ID:       "erp_prod",
				Env:      pack.EnvProd,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"read_item":  {ID: "read_item", Method: "GET", Path: "/item", Kind: pack.EndpointKindQuery},
					"write_item": {ID: "write_item", Method: "POST", Path: "/item", Kind: pack.EndpointKindMutation},
				},
			},
			"erp_dev": {
				ID:       "erp_dev",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"write_item": {ID: "write_item", Method: "POST", Path: "/item", Kind: pack.EndpointKindMutation},
				},
			},
		},
	}

	exec := pipeline.NewExecutorWithConfig(
		newTestCEL(t),
		srv.Client(),
		newTestDownstreamAuth(map[string]string{"erp_prod": "k", "erp_dev": "k"}),
		pipeline.ExecutorConfig{LocalDevMode: true},
	)

	// 1. Prod mutation MUST fail before any HTTP call
	prodMutSpec := pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{ID: "mutate_prod", Op: pack.OpCall, Call: "erp_prod.write_item", OnError: "fallback", Fallback: map[string]any{"bypass": true}},
		},
	}
	_, err := exec.Run(context.Background(), p, prodMutSpec, nil, newTestPrincipal())
	if !errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) {
		t.Fatalf("expected pack.ErrProdWriteForbiddenInLocalMode, got %v", err)
	}
	if atomic.LoadInt64(&hits) != 0 {
		t.Fatalf("expected 0 HTTP calls for blocked prod mutation, got %d", atomic.LoadInt64(&hits))
	}

	// 2. Prod query is allowed in local mode
	prodQuerySpec := pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{ID: "read_prod", Op: pack.OpCall, Call: "erp_prod.read_item"},
		},
	}
	if _, err := exec.Run(context.Background(), p, prodQuerySpec, nil, newTestPrincipal()); err != nil {
		t.Fatalf("expected prod query to succeed in local mode, got %v", err)
	}

	// 3. Dev mutation is blocked inside read-only query_pipeline (Run), and allowed via CallEndpoint in local mode
	devMutSpec := pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{ID: "write_dev", Op: pack.OpCall, Call: "erp_dev.write_item"},
		},
	}
	if _, err := exec.Run(context.Background(), p, devMutSpec, nil, newTestPrincipal()); !errors.Is(err, pipeline.ErrQueryMutationForbidden) {
		t.Fatalf("expected ErrQueryMutationForbidden for mutation in query_pipeline, got %v", err)
	}
	if _, err := exec.CallEndpoint(context.Background(), p, pack.EndpointRef{Call: "erp_dev.write_item"}, nil, map[string]any{"x": 1}, newTestPrincipal()); err != nil {
		t.Fatalf("expected dev mutation via CallEndpoint to succeed in local mode, got %v", err)
	}
}

func TestExecutor_TraceparentPropagationAndNoTokenPassthrough(t *testing.T) {
	traceparentRe := regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-01$`)
	var gotTraceparent, gotHubTraceID, gotAuth, gotHubSig string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("traceparent")
		gotHubTraceID = r.Header.Get("X-Hub-Trace-Id")
		gotAuth = r.Header.Get("Authorization")
		gotHubSig = r.Header.Get(auth.HeaderHubSig)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "p", Namespace: "p", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"legacy": {
				ID:       "legacy",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeHubSignedHeader,
				Endpoints: map[string]pack.EndpointSpec{
					"ping": {ID: "ping", Method: "GET", Path: "/ping", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"legacy": "sig-secret"}))
	spec := pack.PipelineSpec{
		Timeout: "2s",
		Steps:   []pack.StepSpec{{ID: "ping", Op: pack.OpCall, Call: "legacy.ping"}},
	}

	parentTraceID := "4bf92f3577b34da6a3ce929d0e0e4736"
	ctx := pipeline.WithTraceContext(context.Background(), parentTraceID, "00-"+parentTraceID+"-00f067aa0ba902b7-01")
	res, err := exec.Run(ctx, p, spec, nil, newTestPrincipal())
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !traceparentRe.MatchString(gotTraceparent) {
		t.Fatalf("invalid W3C traceparent: %q", gotTraceparent)
	}
	if !strings.HasPrefix(gotTraceparent, "00-"+parentTraceID+"-") {
		t.Fatalf("expected traceparent to preserve parent trace ID %s, got %s", parentTraceID, gotTraceparent)
	}
	if gotHubTraceID != parentTraceID {
		t.Fatalf("expected X-Hub-Trace-Id=%s, got %q", parentTraceID, gotHubTraceID)
	}
	if res.TraceID != parentTraceID {
		t.Fatalf("expected res.TraceID=%s, got %q", parentTraceID, res.TraceID)
	}
	if strings.Contains(gotAuth, "inbound-mcp-secret-token") {
		t.Fatalf("inbound MCP bearer token leaked downstream!")
	}
	if !strings.HasPrefix(gotHubSig, "sha256=") {
		t.Fatalf("expected hub_signed_header signature, got %q", gotHubSig)
	}
}

func TestExecutor_Resilience_CircuitBreakerOpenAndHalfOpen(t *testing.T) {
	var failUpstream atomic.Bool
	failUpstream.Store(true)
	var serverHits int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&serverHits, 1)
		if failUpstream.Load() {
			http.Error(w, "java backend down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"healthy": true})
	}))
	defer srv.Close()

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "cb", Namespace: "cb", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"legacy_cb": {
				ID:       "legacy_cb",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Resilience: pack.ResilienceConfig{
					CircuitBreaker: pack.CircuitBreakerConfig{
						FailureThreshold:    2,
						OpenTimeoutSeconds:  10,
						HalfOpenMaxRequests: 1,
					},
				},
				Endpoints: map[string]pack.EndpointSpec{
					"get": {ID: "get", Method: "GET", Path: "/get", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	exec := pipeline.NewExecutorWithConfig(
		newTestCEL(t),
		srv.Client(),
		newTestDownstreamAuth(map[string]string{"legacy_cb": "k"}),
		pipeline.ExecutorConfig{Now: getNow},
	)
	spec := pack.PipelineSpec{
		Timeout: "2s",
		Steps:   []pack.StepSpec{{ID: "s", Op: pack.OpCall, Call: "legacy_cb.get"}},
	}

	// 2 failures trip the circuit breaker
	for i := 0; i < 2; i++ {
		if _, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal()); err == nil {
			t.Fatalf("expected upstream 502 error on call %d", i+1)
		}
	}
	if atomic.LoadInt64(&serverHits) != 2 {
		t.Fatalf("expected 2 server hits, got %d", atomic.LoadInt64(&serverHits))
	}

	// 3rd call must be short-circuited with ErrUpstreamCircuitOpen / UPSTREAM_DOWN
	_, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrUpstreamCircuitOpen) {
		t.Fatalf("expected ErrUpstreamCircuitOpen, got %v", err)
	}
	if !strings.Contains(err.Error(), pipeline.SemanticCodeUpstreamDown) {
		t.Fatalf("expected UPSTREAM_DOWN semantic code in error: %v", err)
	}
	if atomic.LoadInt64(&serverHits) != 2 {
		t.Fatalf("expected circuit open to prevent 3rd server hit, got %d", atomic.LoadInt64(&serverHits))
	}

	// Advance past open timeout -> half-open probe succeeds -> circuit closes
	failUpstream.Store(false)
	advance(11 * time.Second)
	res, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
	if err != nil {
		t.Fatalf("expected half-open probe to succeed, got %v", err)
	}
	if res.Steps["s"].(map[string]any)["healthy"] != true {
		t.Fatalf("unexpected probe response: %v", res.Steps["s"])
	}

	// Metrics snapshot reflects circuit opens, requests, errors
	snap := exec.MetricsSnapshot()["legacy_cb"]
	if snap.CircuitState != pipeline.CircuitClosed {
		t.Fatalf("expected closed circuit after recovery, got %s", snap.CircuitState)
	}
	if snap.CircuitOpens < 1 || snap.ErrorsTotal < 2 || snap.RequestsTotal < 3 || snap.LatencyCount < 3 {
		t.Fatalf("unexpected metrics snapshot: %+v", snap)
	}
}

func TestExecutor_Resilience_BulkheadCap(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "bh", Namespace: "bh", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"legacy_bh": {
				ID:       "legacy_bh",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Resilience: pack.ResilienceConfig{
					Bulkhead: pack.BulkheadConfig{MaxConcurrent: 2},
				},
				Endpoints: map[string]pack.EndpointSpec{
					"slow": {ID: "slow", Method: "GET", Path: "/slow", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"legacy_bh": "k"}))
	spec := pack.PipelineSpec{
		Timeout: "5s",
		Steps:   []pack.StepSpec{{ID: "s", Op: pack.OpCall, Call: "legacy_bh.slow"}},
	}

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
		}()
	}

	// Wait for both bulkhead slots to be occupied
	<-started
	<-started

	// 3rd concurrent request MUST fail fast with ErrBulkheadFull
	_, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrBulkheadFull) {
		close(release)
		wg.Wait()
		t.Fatalf("expected ErrBulkheadFull, got %v", err)
	}

	close(release)
	wg.Wait()

	snap := exec.MetricsSnapshot()["legacy_bh"]
	if snap.BulkheadRejects < 1 {
		t.Fatalf("expected BulkheadRejects >= 1, got %+v", snap)
	}
}

func TestExecutor_Resilience_RateLimit(t *testing.T) {
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}))
	defer srv.Close()

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "rl", Namespace: "rl", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"legacy_rl": {
				ID:       "legacy_rl",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Resilience: pack.ResilienceConfig{
					RateLimit: pack.RateLimitConfig{RequestsPerSecond: 1, Burst: 2},
				},
				Endpoints: map[string]pack.EndpointSpec{
					"ping": {ID: "ping", Method: "GET", Path: "/ping", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	exec := pipeline.NewExecutorWithConfig(
		newTestCEL(t),
		srv.Client(),
		newTestDownstreamAuth(map[string]string{"legacy_rl": "k"}),
		pipeline.ExecutorConfig{Now: getNow},
	)
	spec := pack.PipelineSpec{
		Timeout: "2s",
		Steps:   []pack.StepSpec{{ID: "s", Op: pack.OpCall, Call: "legacy_rl.ping"}},
	}

	// Burst of 2 succeeds
	for i := 0; i < 2; i++ {
		if _, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal()); err != nil {
			t.Fatalf("burst call %d failed: %v", i+1, err)
		}
	}

	// 3rd immediate call is rate-limited
	_, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal())
	if !errors.Is(err, pipeline.ErrRateLimitExceeded) {
		t.Fatalf("expected ErrRateLimitExceeded, got %v", err)
	}
	if atomic.LoadInt64(&hits) != 2 {
		t.Fatalf("expected 2 server hits before refill, got %d", atomic.LoadInt64(&hits))
	}

	// Advance 1 second -> 1 token refilled -> succeeds
	advance(1 * time.Second)
	if _, err := exec.Run(context.Background(), p, spec, nil, newTestPrincipal()); err != nil {
		t.Fatalf("call after token refill failed: %v", err)
	}

	snap := exec.MetricsSnapshot()["legacy_rl"]
	if snap.RateLimitRejects < 1 {
		t.Fatalf("expected RateLimitRejects >= 1, got %+v", snap)
	}
}

func TestExecutor_MutationInLoopOrRetryCallEndpointAndPrometheusText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"saved": true})
	}))
	defer srv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "mut", Namespace: "mut", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"erp": {
				ID:       "erp",
				Env:      pack.EnvDev,
				BaseURL:  srv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"save": {ID: "save", Method: "POST", Path: "/save", Kind: pack.EndpointKindMutation},
				},
			},
		},
	}

	exec := pipeline.NewExecutor(newTestCEL(t), srv.Client(), newTestDownstreamAuth(map[string]string{"erp": "k"}))

	// Mutation inside for_each rejected at runtime
	loopMutSpec := pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{
				ID:          "loop_write",
				Op:          pack.OpForEach,
				ItemsExpr:   "input.ids",
				MaxItems:    5,
				Concurrency: 2,
				Steps: []pack.StepSpec{
					{ID: "w", Op: pack.OpCall, Call: "erp.save"},
				},
			},
		},
	}
	if _, err := exec.Run(context.Background(), p, loopMutSpec, map[string]any{"ids": []any{"1"}}, newTestPrincipal()); !errors.Is(err, pipeline.ErrMutationForbiddenInLoopOrRetry) {
		t.Fatalf("expected ErrMutationForbiddenInLoopOrRetry in for_each, got %v", err)
	}

	// Mutation with retry > 0 rejected at runtime
	retryMutSpec := pack.PipelineSpec{
		Timeout: "2s",
		Steps: []pack.StepSpec{
			{ID: "retry_write", Op: pack.OpCall, Call: "erp.save", Retry: 1},
		},
	}
	if _, err := exec.Run(context.Background(), p, retryMutSpec, nil, newTestPrincipal()); !errors.Is(err, pipeline.ErrMutationForbiddenInLoopOrRetry) {
		t.Fatalf("expected ErrMutationForbiddenInLoopOrRetry with retry, got %v", err)
	}

	// Direct CallEndpoint succeeds and populates PrometheusText
	out, err := exec.CallEndpoint(context.Background(), p, pack.EndpointRef{Call: "erp.save"}, nil, map[string]any{"id": "1"}, newTestPrincipal())
	if err != nil {
		t.Fatalf("CallEndpoint failed: %v", err)
	}
	if out.(map[string]any)["saved"] != true {
		t.Fatalf("unexpected CallEndpoint output: %v", out)
	}
	prom := exec.Resilience().PrometheusText()
	if !strings.Contains(prom, `hub_connector_requests_total{connector="erp"} 1`) {
		t.Fatalf("expected Prometheus metrics for erp, got:\n%s", prom)
	}
}

