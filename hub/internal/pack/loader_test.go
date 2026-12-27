package pack

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func validMinimalPack() *Pack {
	return &Pack{
		Manifest: Manifest{
			ID:        "store-replenish",
			Name:      "Store Replenishment",
			Namespace: "store",
			Version:   "1.0.0",
		},
		ConnectorRefs: []string{"wms-api"},
		Connectors: map[string]SystemConnector{
			"wms-api": {
				ID:       "wms-api",
				Env:      EnvDev,
				BaseURL:  "http://wms.internal.local:8080",
				AuthMode: AuthModeHubSignedHeader,
				PermissionProvider: &PermissionProviderSpec{
					EndpointID:      "get_user_permissions",
					PermissionsExpr: "resp.data.permissions",
					DataScopesExpr:  "resp.data.scopes",
					CacheTTLSeconds: 180,
				},
				Resilience: ResilienceConfig{
					CircuitBreaker: CircuitBreakerConfig{
						FailureThreshold:    5,
						OpenTimeoutSeconds:  30,
						HalfOpenMaxRequests: 2,
					},
					Bulkhead: BulkheadConfig{MaxConcurrent: 20},
					RateLimit: RateLimitConfig{
						RequestsPerSecond: 50,
						Burst:             100,
					},
				},
				Endpoints: map[string]EndpointSpec{
					"get_user_permissions": {
						ID:     "get_user_permissions",
						Method: "GET",
						Path:   "/api/v1/auth/permissions",
						Kind:   EndpointKindQuery,
					},
					"list_skus": {
						ID:     "list_skus",
						Method: "GET",
						Path:   "/api/v1/skus",
						Kind:   EndpointKindQuery,
					},
					"get_sku_detail": {
						ID:     "get_sku_detail",
						Method: "GET",
						Path:   "/api/v1/skus/{id}",
						Kind:   EndpointKindQuery,
					},
					"presign_oss": {
						ID:     "presign_oss",
						Method: "POST",
						Path:   "/api/v1/oss/presign",
						Kind:   EndpointKindQuery,
					},
					"save_order": {
						ID:         "save_order",
						Method:     "POST",
						Path:       "/api/v1/replenish/orders",
						Kind:       EndpointKindMutation,
						Idempotent: false,
					},
					"readback_order": {
						ID:     "readback_order",
						Method: "GET",
						Path:   "/api/v1/replenish/orders/{id}",
						Kind:   EndpointKindQuery,
					},
				},
			},
		},
		AssetPolicies: map[string]AssetPolicy{
			"sku-images": {
				ID:                "sku-images",
				Mode:              AssetModeR1DirectOSS,
				ConnectorID:       "wms-api",
				PresignEndpointID: "presign_oss",
				StagingPrefix:     "tmp/sku-images/",
				AllowedMIMEs:      []string{"image/jpeg", "image/png"},
				MaxSizeBytes:      5 * 1024 * 1024,
				MaxCount:          10,
				TTLSeconds:        3600,
			},
			"damage-evidence": {
				ID:           "damage-evidence",
				Mode:         AssetModeR2HubStaging,
				AllowedMIMEs: []string{"image/jpeg", "image/png"},
				MaxSizeBytes: 5 * 1024 * 1024,
				MaxCount:     5,
				TTLSeconds:   1800,
			},
		},
		Surfaces: map[string]A2UISurface{
			"replenish-form": {
				ID:      "replenish-form",
				Version: "1.0.0",
				Title:   "Replenish Draft",
				Catalog: "a2ui-core-v1",
			},
		},
		Capabilities: map[string]Capability{
			"store.replenish.submit": {
				ID:          "store.replenish.submit",
				Name:        "Submit Store Replenishment",
				Domain:      "store",
				SurfaceID:   "replenish-form",
				AssetPolicy: "damage-evidence",
				RequiredPermissions: PermissionRequirement{
					ConnectorID: "wms-api",
					Match:       "ALL",
					Keys:        []string{"wms:replenish:create"},
				},
				ApprovalPermissions: PermissionRequirement{
					ConnectorID: "wms-api",
					Match:       "ANY",
					Keys:        []string{"wms:replenish:approve"},
				},
				QueryPipeline: &PipelineSpec{
					Timeout: "15s",
					Steps: []StepSpec{
						{
							ID:          "page_skus",
							Op:          OpPaginate,
							ConnectorID: "wms-api",
							EndpointID:  "list_skus",
							MaxPages:    5,
						},
						{
							ID:          "enrich_skus",
							Op:          OpForEach,
							ItemsExpr:   "steps.page_skus.items",
							MaxItems:    20,
							Concurrency: 3,
							Steps: []StepSpec{
								{
									ID:          "fetch_detail",
									Op:          OpCall,
									ConnectorID: "wms-api",
									EndpointID:  "get_sku_detail",
									Retry:       1,
								},
							},
						},
					},
				},
				Guardrails: []GuardrailRule{
					{
						ID:      "margin-floor",
						Expr:    "draft.items.all(i, double(i.sale_price) >= double(i.cost_price) * 0.8)",
						Message: "sale price cannot be below 80% of cost price",
					},
				},
				ApprovalRouteExpr: `double(draft.discount) < 0.75 ? "ROUTE_FINANCE_MANAGER" : "SELF_CONFIRM"`,
				SaveEndpoint: &EndpointRef{
					ConnectorID: "wms-api",
					EndpointID:  "save_order",
				},
				ReadbackEndpoint: &EndpointRef{
					ConnectorID: "wms-api",
					EndpointID:  "readback_order",
				},
				Idempotent: false,
				DLPRules: []DLPRule{
					{
						ID:        "hide-cost",
						Condition: `host.trust_tier == "EXTERNAL"`,
						Path:      "cost_price",
						Action:    "omit",
					},
				},
			},
		},
	}
}

func hasErrorCode(errs []ValidationError, code string) bool {
	for _, e := range errs {
		if e.Code == code {
			return true
		}
	}
	return false
}

func TestValidatePack_ValidMinimalPack(t *testing.T) {
	p := validMinimalPack()
	errs := ValidatePack(p)
	if len(errs) != 0 {
		t.Fatalf("expected 0 validation errors, got %d: %+v", len(errs), errs)
	}
}

func TestValidatePack_RejectsUndeclaredEndpointSSRF(t *testing.T) {
	p := validMinimalPack()
	cap := p.Capabilities["store.replenish.submit"]
	cap.QueryPipeline = &PipelineSpec{
		Timeout: "10s",
		Steps: []StepSpec{
			{
				ID:   "ssrf_attempt",
				Op:   OpCall,
				Call: "http://10.0.0.1/secret",
			},
			{
				ID:          "undeclared_ep",
				Op:          OpCall,
				ConnectorID: "wms-api",
				EndpointID:  "does_not_exist",
			},
		},
	}
	p.Capabilities["store.replenish.submit"] = cap

	errs := ValidatePack(p)
	if !hasErrorCode(errs, ErrCodeUndeclaredEndpoint) {
		t.Fatalf("expected %s error, got: %+v", ErrCodeUndeclaredEndpoint, errs)
	}
	count := 0
	for _, e := range errs {
		if e.Code == ErrCodeUndeclaredEndpoint {
			count++
		}
	}
	if count < 2 {
		t.Fatalf("expected at least 2 UNDECLARED_ENDPOINT errors (raw URL + undeclared ID), got %d: %+v", count, errs)
	}
}

func TestValidatePack_RejectsUnboundedLoopAndExceededCaps(t *testing.T) {
	p := validMinimalPack()
	cap := p.Capabilities["store.replenish.submit"]
	cap.QueryPipeline = &PipelineSpec{
		Timeout: "", // missing timeout
		Steps: []StepSpec{
			{
				ID:          "bad_foreach",
				Op:          OpForEach,
				ItemsExpr:   "input.ids",
				MaxItems:    100, // > 50
				Concurrency: 10,  // > 5
				Steps: []StepSpec{
					{ID: "c1", Op: OpCall, ConnectorID: "wms-api", EndpointID: "get_sku_detail"},
				},
			},
			{
				ID:          "bad_paginate_zero",
				Op:          OpPaginate,
				ConnectorID: "wms-api",
				EndpointID:  "list_skus",
				MaxPages:    0,
			},
			{
				ID:          "bad_paginate_high",
				Op:          OpPaginate,
				ConnectorID: "wms-api",
				EndpointID:  "list_skus",
				MaxPages:    15, // > 10
			},
		},
	}
	p.Capabilities["store.replenish.submit"] = cap

	errs := ValidatePack(p)
	if !hasErrorCode(errs, ErrCodeMissingTimeout) {
		t.Fatalf("expected %s, got: %+v", ErrCodeMissingTimeout, errs)
	}
	if !hasErrorCode(errs, ErrCodeCapExceeded) {
		t.Fatalf("expected %s, got: %+v", ErrCodeCapExceeded, errs)
	}

	// Also verify timeout > 30s triggers CAP_EXCEEDED.
	p2 := validMinimalPack()
	cap2 := p2.Capabilities["store.replenish.submit"]
	cap2.QueryPipeline.Timeout = "45s"
	p2.Capabilities["store.replenish.submit"] = cap2
	errs2 := ValidatePack(p2)
	if !hasErrorCode(errs2, ErrCodeCapExceeded) {
		t.Fatalf("expected %s for timeout > 30s, got: %+v", ErrCodeCapExceeded, errs2)
	}
}

func TestValidatePack_RejectsMutationInLoopOrRetry(t *testing.T) {
	p := validMinimalPack()
	cap := p.Capabilities["store.replenish.submit"]
	cap.SaveEndpoint = nil
	cap.QueryPipeline = &PipelineSpec{
		Timeout: "10s",
		Steps: []StepSpec{
			{
				ID:          "loop_write",
				Op:          OpForEach,
				ItemsExpr:   "input.orders",
				MaxItems:    10,
				Concurrency: 2,
				Steps: []StepSpec{
					{
						ID:          "bad_write_in_loop",
						Op:          OpCall,
						ConnectorID: "wms-api",
						EndpointID:  "save_order",
					},
				},
			},
			{
				ID:          "bad_write_with_retry",
				Op:          OpCall,
				ConnectorID: "wms-api",
				EndpointID:  "save_order",
				Retry:       2,
			},
		},
	}
	p.Capabilities["store.replenish.submit"] = cap

	errs := ValidatePack(p)
	count := 0
	for _, e := range errs {
		if e.Code == ErrCodeMutationInLoopOrRetry {
			count++
		}
	}
	if count < 2 {
		t.Fatalf("expected at least 2 %s errors (for_each + retry), got %d: %+v", ErrCodeMutationInLoopOrRetry, count, errs)
	}
}

func TestValidatePack_RejectsInvalidNamespaceEnvAndAssetPolicy(t *testing.T) {
	p := validMinimalPack()
	// Bad capability namespace prefix.
	cap := p.Capabilities["store.replenish.submit"]
	cap.ID = "mall.wrong.prefix"
	p.Capabilities["mall.wrong.prefix"] = cap

	// Bad connector env.
	conn := p.Connectors["wms-api"]
	conn.Env = "qa"
	p.Connectors["wms-api"] = conn

	// Bad asset policies: R1 undeclared presign endpoint + R2 empty AllowedMIMEs.
	ap1 := p.AssetPolicies["sku-images"]
	ap1.PresignEndpointID = "missing_presign"
	p.AssetPolicies["sku-images"] = ap1

	ap2 := p.AssetPolicies["damage-evidence"]
	ap2.AllowedMIMEs = nil
	p.AssetPolicies["damage-evidence"] = ap2

	errs := ValidatePack(p)
	if !hasErrorCode(errs, ErrCodeNamespaceViolation) {
		t.Fatalf("expected %s, got: %+v", ErrCodeNamespaceViolation, errs)
	}
	if !hasErrorCode(errs, ErrCodeInvalidEnv) {
		t.Fatalf("expected %s, got: %+v", ErrCodeInvalidEnv, errs)
	}
	if !hasErrorCode(errs, ErrCodeInvalidAssetPolicy) {
		t.Fatalf("expected %s, got: %+v", ErrCodeInvalidAssetPolicy, errs)
	}
}

func TestValidatePack_EnforcesSingleWriteEndpointRule(t *testing.T) {
	p := validMinimalPack()
	cap := p.Capabilities["store.replenish.submit"]
	cap.SaveEndpoints = []EndpointRef{
		{ConnectorID: "wms-api", EndpointID: "save_order"},
		{ConnectorID: "wms-api", EndpointID: "save_order"},
	}
	p.Capabilities["store.replenish.submit"] = cap

	errs := ValidatePack(p)
	if !hasErrorCode(errs, ErrCodeMultipleWriteEndpoints) {
		t.Fatalf("expected %s for multiple save endpoints, got: %+v", ErrCodeMultipleWriteEndpoints, errs)
	}

	// Also reject a SaveEndpoint pointing to a query endpoint.
	p2 := validMinimalPack()
	cap2 := p2.Capabilities["store.replenish.submit"]
	cap2.SaveEndpoint = &EndpointRef{ConnectorID: "wms-api", EndpointID: "list_skus"}
	p2.Capabilities["store.replenish.submit"] = cap2
	errs2 := ValidatePack(p2)
	if !hasErrorCode(errs2, ErrCodeInvalidWriteEndpoint) {
		t.Fatalf("expected %s when save_endpoint is not a mutation, got: %+v", ErrCodeInvalidWriteEndpoint, errs2)
	}

	// Also reject a mutation inside query_pipeline when save_endpoint is already set.
	p3 := validMinimalPack()
	cap3 := p3.Capabilities["store.replenish.submit"]
	cap3.QueryPipeline = &PipelineSpec{
		Timeout: "10s",
		Steps: []StepSpec{
			{ID: "sneaky_write", Op: OpCall, ConnectorID: "wms-api", EndpointID: "save_order"},
		},
	}
	p3.Capabilities["store.replenish.submit"] = cap3
	errs3 := ValidatePack(p3)
	if !hasErrorCode(errs3, ErrCodeMultipleWriteEndpoints) {
		t.Fatalf("expected %s when query_pipeline also invokes a mutation endpoint, got: %+v", ErrCodeMultipleWriteEndpoints, errs3)
	}
}

func TestValidatePack_PermissionProviderValidation(t *testing.T) {
	p := validMinimalPack()
	conn := p.Connectors["wms-api"]
	conn.PermissionProvider = &PermissionProviderSpec{
		EndpointID:      "save_order", // mutation not allowed as permission provider
		PermissionsExpr: "",
	}
	p.Connectors["wms-api"] = conn

	errs := ValidatePack(p)
	if !hasErrorCode(errs, ErrCodeInvalidPermissionProvider) {
		t.Fatalf("expected %s, got: %+v", ErrCodeInvalidPermissionProvider, errs)
	}
}

func TestLoadPackFromDir_AndValidateEnvMatch(t *testing.T) {
	dir := t.TempDir()
	raw := `
manifest:
  id: mall-listing
  namespace: mall
  version: "1.0.0"
connectors:
  mall-api:
    env: dev
    base_url: http://mall.internal:8080
    auth_mode: service_account
    endpoints:
      list_products:
        method: GET
        path: /api/products
        kind: query
      publish_product:
        method: POST
        path: /api/products/publish
        kind: mutation
capabilities:
  mall.product.publish:
    name: Publish Product
    query_pipeline:
      timeout: 10s
      steps:
        - id: list
          op: call
          call: mall-api.list_products
    save_endpoint:
      connector_id: mall-api
      endpoint_id: publish_product
`
	if err := os.WriteFile(filepath.Join(dir, "pack.yaml"), []byte(raw), 0o600); err != nil {
		t.Fatalf("WriteFile error = %v", err)
	}

	p, err := LoadPackFromDir(dir)
	if err != nil {
		t.Fatalf("LoadPackFromDir error = %v", err)
	}
	if errs := ValidatePack(p); len(errs) != 0 {
		t.Fatalf("expected valid YAML pack, got errors: %+v", errs)
	}
	if p.Connectors["mall-api"].ID != "mall-api" {
		t.Fatalf("expected normalized connector ID, got %q", p.Connectors["mall-api"].ID)
	}
	if err := ValidateEnvMatch(p, EnvDev); err != nil {
		t.Fatalf("expected env match for dev, got %v", err)
	}
	if err := ValidateEnvMatch(p, EnvProd); !errors.Is(err, ErrEnvMismatch) {
		t.Fatalf("expected ErrEnvMismatch for dev pack in prod hub, got %v", err)
	}
}
