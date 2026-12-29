package pipeline_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

func TestCrossPackExportExecutionAndJointPermissions(t *testing.T) {
	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("new cel engine: %v", err)
	}

	// Upstream WMS v1.4.0 vs v2.0.0 endpoints + permission provider
	wmsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/stock":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku_id":          r.URL.Query().Get("sku_id"),
				"available_stock": 42,
				"warehouse_note":  nil,
				"served_version":  "1.4.0",
			})
		case "/v2/stock":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku_id":          r.URL.Query().Get("sku_id"),
				"available_stock": 999,
				"served_version":  "2.0.0",
			})
		case "/perms":
			uid := r.URL.Query().Get("user_id")
			if uid == "authorized-ops" {
				_ = json.NewEncoder(w).Encode(map[string]any{"perms": []string{"stock:read"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"perms": []string{"other:read"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer wmsServer.Close()

	mallServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sku_id": "SKU-1001",
			"title":  "Fresh Apples",
			"promo":  nil,
		})
	}))
	defer mallServer.Close()

	// Build WMS v1.4.0 and v2.0.0 installed in PackStore
	makeWMSPack := func(version, stockPath string) *pack.Pack {
		return &pack.Pack{
			Manifest: pack.Manifest{ID: "wms-core", Namespace: "wms", Version: version},
			Connectors: map[string]pack.SystemConnector{
				"wms-api": {
					ID:       "wms-api",
					Env:      pack.EnvDev,
					BaseURL:  wmsServer.URL,
					AuthMode: pack.AuthModeServiceAccount,
					PermissionProvider: &pack.PermissionProviderSpec{
						EndpointID:      "get_perms",
						PermissionsExpr: "resp.perms",
					},
					Endpoints: map[string]pack.EndpointSpec{
						"get_stock": {ID: "get_stock", Method: "GET", Path: stockPath, Kind: pack.EndpointKindQuery},
						"get_perms": {ID: "get_perms", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
					},
				},
			},
			Exports: map[string]pack.ExportedNode{
				"wms.avail_stock": {
					ID: "wms.avail_stock",
					RequiredPermissions: pack.PermissionRequirement{
						ConnectorID: "wms-api",
						Match:       "ALL",
						Keys:        []string{"stock:read"},
					},
					Pipeline: &pack.PipelineSpec{
						Timeout: "5s",
						Steps: []pack.StepSpec{
							{
								ID:          "fetch_stock",
								Op:          pack.OpCall,
								ConnectorID: "wms-api",
								EndpointID:  "get_stock",
								Params:      map[string]string{"sku_id": "input.sku_id"},
							},
						},
						Output: map[string]string{
							"available_stock": "steps.fetch_stock.available_stock",
							"served_version":  "steps.fetch_stock.served_version",
							"warehouse_note":  "steps.fetch_stock.warehouse_note",
						},
					},
				},
			},
		}
	}

	packStore := control.NewInMemoryPackStore()
	if _, err := packStore.InstallPack(context.Background(), makeWMSPack("1.4.0", "/v1/stock"), "admin", true); err != nil {
		t.Fatalf("install wms 1.4.0: %v", err)
	}
	if _, err := packStore.InstallPack(context.Background(), makeWMSPack("2.0.0", "/v2/stock"), "admin", true); err != nil {
		t.Fatalf("install wms 2.0.0: %v", err)
	}

	mallPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall-listing", Namespace: "mall", Version: "1.0.0"},
		PackRefs: []pack.PackRef{
			{PackID: "wms-core", SemverRange: "^1.2.0"},
		},
		Connectors: map[string]pack.SystemConnector{
			"mall-api": {
				ID:       "mall-api",
				Env:      pack.EnvDev,
				BaseURL:  mallServer.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"get_sku": {ID: "get_sku", Method: "GET", Path: "/sku", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"mall.get_listing": {
				ID: "mall.get_listing",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "10s",
					Steps: []pack.StepSpec{
						{
							ID:          "load_sku",
							Op:          pack.OpCall,
							ConnectorID: "mall-api",
							EndpointID:  "get_sku",
						},
						{
							ID:       "load_stock",
							Op:       pack.OpCall,
							PackRef:  "wms-core",
							ExportID: "wms.avail_stock",
							Params:   map[string]string{"sku_id": "steps.load_sku.sku_id"},
							OnError:  "fallback", // MUST NOT bypass permission denial
							Fallback: map[string]any{"available_stock": -1},
						},
					},
					Output: map[string]string{
						"sku_id":          "steps.load_sku.sku_id",
						"available_stock": "steps.load_stock.available_stock",
						"wms_version":     "steps.load_stock.served_version",
					},
				},
			},
		},
	}

	permClient := auth.NewPermissionClient(wmsServer.Client(), celEng, nil, auth.NewInMemoryPermissionCache())
	exec := pipeline.NewExecutorWithConfig(celEng, wmsServer.Client(), nil, pipeline.ExecutorConfig{
		PackResolver:         packStore,
		PermissionAuthorizer: pipeline.NewPermissionClientAuthorizer(permClient, nil),
		MaxCrossPackDepth:    4,
	})

	// 1. Authorized principal holds Pack B wms-api::stock:read -> succeeds, routes to 1.4.0 (NOT 2.0.0), records nested Children & NullFields.
	res, err := exec.Run(context.Background(), mallPack, *mallPack.Capabilities["mall.get_listing"].QueryPipeline, map[string]any{}, &auth.Principal{Sub: "authorized-ops"})
	if err != nil {
		t.Fatalf("expected cross-pack run to succeed for authorized-ops, got err: %v", err)
	}
	if res.Output["wms_version"] != "1.4.0" {
		t.Fatalf("expected semver ^1.2.0 to dispatch to wms-core@1.4.0, got %v", res.Output["wms_version"])
	}
	if res.Output["available_stock"] != int64(42) && res.Output["available_stock"] != float64(42) {
		t.Fatalf("expected available_stock=42, got %v (%T)", res.Output["available_stock"], res.Output["available_stock"])
	}
	if len(res.Traces) != 2 {
		t.Fatalf("expected 2 top-level traces, got %d", len(res.Traces))
	}
	if !res.Traces[0].AuthorizationStripped || !strings.Contains(res.Traces[0].RequestURL, "/sku") {
		t.Fatalf("expected trace[0] request URL & AuthorizationStripped telemetry, got %+v", res.Traces[0])
	}
	if len(res.Traces[0].NullFields) != 1 || res.Traces[0].NullFields[0] != "promo" {
		t.Fatalf("expected trace[0].NullFields=[promo], got %v", res.Traces[0].NullFields)
	}
	if len(res.Traces[1].Children) != 1 || res.Traces[1].Children[0].StepID != "fetch_stock" {
		t.Fatalf("expected nested child trace for cross-pack call, got %+v", res.Traces[1].Children)
	}
	if len(res.Traces[1].Children[0].NullFields) != 1 || res.Traces[1].Children[0].NullFields[0] != "warehouse_note" {
		t.Fatalf("expected child NullFields=[warehouse_note], got %v", res.Traces[1].Children[0].NullFields)
	}

	// 2. Unauthorized principal lacks wms-api::stock:read -> MUST fail closed with NON_RETRYABLE_BUSINESS (Review Focus #3),
	//    even though on_error: fallback is configured on the step.
	_, err = exec.Run(context.Background(), mallPack, *mallPack.Capabilities["mall.get_listing"].QueryPipeline, map[string]any{}, &auth.Principal{Sub: "mall-only-user"})
	if err == nil {
		t.Fatalf("expected Fail-Closed permission error for mall-only-user, got nil")
	}
	if !errors.Is(err, pipeline.ErrCrossPackPermissionDenied) || !errors.Is(err, auth.ErrPermissionDenied) {
		t.Fatalf("expected ErrCrossPackPermissionDenied wrapping ErrPermissionDenied, got: %v", err)
	}
	if !strings.Contains(err.Error(), pipeline.SemanticCodeNonRetryableBusiness) {
		t.Fatalf("expected NON_RETRYABLE_BUSINESS in error message, got: %v", err)
	}
}

func TestCrossPackCycleAndDepthGuard(t *testing.T) {
	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("new cel engine: %v", err)
	}

	packStore := control.NewInMemoryPackStore()

	// Dynamic cycle: Pack A -> Pack B -> Pack A
	packA := &pack.Pack{
		Manifest: pack.Manifest{ID: "pack-a", Namespace: "a", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "pack-b", SemverRange: "^1.0.0"}},
		Exports: map[string]pack.ExportedNode{
			"exp_a": {
				ID: "exp_a",
				Pipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "call_b", Op: pack.OpCall, PackRef: "pack-b", ExportID: "exp_b"}},
				},
			},
		},
	}
	packB := &pack.Pack{
		Manifest: pack.Manifest{ID: "pack-b", Namespace: "b", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "pack-a", SemverRange: "^1.0.0"}},
		Exports: map[string]pack.ExportedNode{
			"exp_b": {
				ID: "exp_b",
				Pipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "call_a", Op: pack.OpCall, PackRef: "pack-a", ExportID: "exp_a"}},
				},
			},
		},
	}
	_, _ = packStore.InstallPack(context.Background(), packA, "admin", true)
	_, _ = packStore.InstallPack(context.Background(), packB, "admin", true)

	exec := pipeline.NewExecutorWithConfig(celEng, nil, nil, pipeline.ExecutorConfig{
		PackResolver:      packStore,
		MaxCrossPackDepth: 4,
	})

	_, err = exec.Run(context.Background(), packA, *packA.Exports["exp_a"].Pipeline, nil, &auth.Principal{Sub: "u1"})
	if !errors.Is(err, pipeline.ErrCrossPackCycle) {
		t.Fatalf("expected ErrCrossPackCycle on A->B->A cycle, got: %v", err)
	}

	// Depth guard: linear chain p0 -> p1 -> p2 -> p3 with MaxCrossPackDepth=2 must abort with ErrCrossPackCycle.
	depthStore := control.NewInMemoryPackStore()
	p3 := &pack.Pack{
		Manifest: pack.Manifest{ID: "p3", Namespace: "p3", Version: "1.0.0"},
		Exports: map[string]pack.ExportedNode{
			"leaf": {ID: "leaf", Pipeline: &pack.PipelineSpec{Timeout: "5s", Steps: nil}},
		},
	}
	p2 := &pack.Pack{
		Manifest: pack.Manifest{ID: "p2", Namespace: "p2", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "p3", SemverRange: "^1.0.0"}},
		Exports: map[string]pack.ExportedNode{
			"e2": {ID: "e2", Pipeline: &pack.PipelineSpec{Timeout: "5s", Steps: []pack.StepSpec{{ID: "s", Op: pack.OpCall, PackRef: "p3", ExportID: "leaf"}}}},
		},
	}
	p1 := &pack.Pack{
		Manifest: pack.Manifest{ID: "p1", Namespace: "p1", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "p2", SemverRange: "^1.0.0"}},
		Exports: map[string]pack.ExportedNode{
			"e1": {ID: "e1", Pipeline: &pack.PipelineSpec{Timeout: "5s", Steps: []pack.StepSpec{{ID: "s", Op: pack.OpCall, PackRef: "p2", ExportID: "e2"}}}},
		},
	}
	p0 := &pack.Pack{
		Manifest: pack.Manifest{ID: "p0", Namespace: "p0", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "p1", SemverRange: "^1.0.0"}},
	}
	_, _ = depthStore.InstallPack(context.Background(), p3, "admin", true)
	_, _ = depthStore.InstallPack(context.Background(), p2, "admin", true)
	_, _ = depthStore.InstallPack(context.Background(), p1, "admin", true)

	depthExec := pipeline.NewExecutorWithConfig(celEng, nil, nil, pipeline.ExecutorConfig{
		PackResolver:      depthStore,
		MaxCrossPackDepth: 2,
	})
	_, err = depthExec.Run(context.Background(), p0, pack.PipelineSpec{
		Timeout: "5s",
		Steps:   []pack.StepSpec{{ID: "s0", Op: pack.OpCall, PackRef: "p1", ExportID: "e1"}},
	}, nil, &auth.Principal{Sub: "u1"})
	if !errors.Is(err, pipeline.ErrCrossPackCycle) {
		t.Fatalf("expected ErrCrossPackCycle when depth > MaxCrossPackDepth, got: %v", err)
	}

	// Transitive cycle check in PackStore.ValidateDependencyGraph (A -> B -> C -> A, Review Focus #3)
	graphStore := control.NewInMemoryPackStore()
	cPack := &pack.Pack{Manifest: pack.Manifest{ID: "pack-c", Namespace: "c", Version: "1.0.0"}}
	bPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "pack-b", Namespace: "b", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "pack-c", SemverRange: "^1.0.0"}},
	}
	aPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "pack-a", Namespace: "a", Version: "1.0.0"},
		PackRefs: []pack.PackRef{{PackID: "pack-b", SemverRange: "^1.0.0"}},
	}
	_, _ = graphStore.InstallPack(context.Background(), cPack, "admin", true)
	_, _ = graphStore.InstallPack(context.Background(), bPack, "admin", true)
	_, _ = graphStore.InstallPack(context.Background(), aPack, "admin", true)

	// Upgrading pack-c to depend on pack-a closes the cycle A -> B -> C -> A!
	cCyclic := &pack.Pack{
		Manifest: pack.Manifest{ID: "pack-c", Namespace: "c", Version: "1.1.0"},
		PackRefs: []pack.PackRef{{PackID: "pack-a", SemverRange: "^1.0.0"}},
	}
	if err := graphStore.ValidateDependencyGraph(context.Background(), cCyclic); !errors.Is(err, control.ErrDependencyCycle) {
		t.Fatalf("expected control.ErrDependencyCycle for transitive A->B->C->A, got: %v", err)
	}
}

func TestDynamicConnectorStoreResolution(t *testing.T) {
	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("new cel engine: %v", err)
	}

	liveHits := 0
	liveServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		liveHits++
		_ = json.NewEncoder(w).Encode(map[string]any{"source": "live-connector-store", "path": r.URL.Path})
	}))
	defer liveServer.Close()

	// Pack carries a STALE connector snapshot pointing to an unreachable URL.
	p := &pack.Pack{
		Manifest:      pack.Manifest{ID: "orders", Namespace: "orders", Version: "1.0.0"},
		ConnectorRefs: []string{"erp-api"},
		Connectors: map[string]pack.SystemConnector{
			"erp-api": {
				ID:       "erp-api",
				Env:      pack.EnvDev,
				BaseURL:  "http://127.0.0.1:1", // stale unreachable snapshot
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"get_order": {ID: "get_order", Method: "GET", Path: "/stale/order", Kind: pack.EndpointKindQuery},
				},
			},
		},
	}

	// Live Hub ConnectorStore has the real URL and strict endpoint allowlist.
	connResolver := pipeline.ConnectorResolverFunc(func(_ context.Context, connectorID string) (pack.SystemConnector, bool) {
		if connectorID != "erp-api" {
			return pack.SystemConnector{}, false
		}
		return pack.SystemConnector{
			ID:       "erp-api",
			Env:      pack.EnvDev,
			BaseURL:  liveServer.URL,
			AuthMode: pack.AuthModeServiceAccount,
			Endpoints: map[string]pack.EndpointSpec{
				"get_order": {ID: "get_order", Method: "GET", Path: "/live/order", Kind: pack.EndpointKindQuery},
			},
		}, true
	})

	exec := pipeline.NewExecutorWithConfig(celEng, liveServer.Client(), nil, pipeline.ExecutorConfig{
		ConnectorResolver: connResolver,
	})

	// 1. Valid endpoint routes dynamically to liveServer.URL /live/order instead of stale snapshot.
	res, err := exec.Run(context.Background(), p, pack.PipelineSpec{
		Timeout: "5s",
		Steps: []pack.StepSpec{
			{ID: "fetch", Op: pack.OpCall, ConnectorID: "erp-api", EndpointID: "get_order"},
		},
	}, nil, &auth.Principal{Sub: "u1"})
	if err != nil {
		t.Fatalf("expected dynamic connector resolution to succeed, got: %v", err)
	}
	if liveHits != 1 {
		t.Fatalf("expected 1 hit on live connector server, got %d", liveHits)
	}
	fetchOut, _ := res.Steps["fetch"].(map[string]any)
	if fetchOut["source"] != "live-connector-store" || fetchOut["path"] != "/live/order" {
		t.Fatalf("unexpected live output: %+v", fetchOut)
	}

	// 2. Undeclared endpoint ID MUST be rejected with ErrEndpointNotAllowed.
	_, err = exec.Run(context.Background(), p, pack.PipelineSpec{
		Timeout: "5s",
		Steps: []pack.StepSpec{
			{ID: "bad", Op: pack.OpCall, ConnectorID: "erp-api", EndpointID: "undeclared_ep"},
		},
	}, nil, &auth.Principal{Sub: "u1"})
	if !errors.Is(err, pipeline.ErrEndpointNotAllowed) {
		t.Fatalf("expected ErrEndpointNotAllowed for undeclared endpoint, got: %v", err)
	}
}
