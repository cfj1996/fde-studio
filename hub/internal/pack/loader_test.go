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

func TestLoadModularPackDirectory(t *testing.T) {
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

	// pack.yaml intentionally omits manifest.version (Studio draft mode)
	mustWrite("pack.yaml", `
manifest:
  id: order-aftersales
  name: Order Aftersales
  namespace: order
connector_refs:
  - mall-api
pack_refs:
  - pack_id: wms-core
    version: "^1.2.0"
exports:
  order.refund_eligibility:
    description: Read-only refund eligibility check
    required_permissions:
      connector_id: mall-api
      match: ALL
      keys:
        - order:refund:read
    pipeline:
      timeout: 5s
      steps:
        - id: check_order
          op: call
          call: mall-api.get_order
`)

	mustWrite("connectors/mall-api.yaml", `
id: mall-api
env: dev
base_url: http://mall.dev.internal:8080
auth_mode: hub_signed_header
endpoints:
  get_order:
    method: GET
    path: /api/v1/orders/{order_id}
    kind: query
  presign_upload:
    method: POST
    path: /api/v1/oss/presign
    kind: query
  submit_refund:
    method: POST
    path: /api/v1/orders/{order_id}/refund
    kind: mutation
`)

	mustWrite("policies/sku-images.yaml", `
id: sku-images
mode: r1_direct_oss
connector_id: mall-api
presign_endpoint_id: presign_upload
allowed_mimes:
  - image/jpeg
  - image/png
max_size_bytes: 5242880
max_count: 5
`)

	mustWrite("capabilities/order.refund.yaml", `
id: order.refund
name: Order Refund
surface_id: refund
asset_policy: sku-images
entities:
  - order
  - refund
required_permissions:
  connector_id: mall-api
  match: ALL
  keys:
    - order:refund:create
query_pipeline:
  timeout: 10s
  steps:
    - id: fetch_order
      op: call
      call: mall-api.get_order
    - id: check_stock
      op: call
      pack_ref: wms-core
      export_id: wms.avail_stock
guardrails:
  - id: max_refund_cap
    expr: "draft.refund_amount <= 1000"
    message: "refund amount exceeds 1000 cap"
    source_doc_ref: "rule-refund-2026#section-2"
handoff_edges:
  - id: to_wms_release
    target: wms-core::wms.avail_stock
    title: Check Warehouse Stock
    when_expr: "output.status == 'approved'"
    param_mapping:
      sku_id: "output.sku_id"
    intent_hints:
      - check stock after refund
save_endpoint:
  connector_id: mall-api
  endpoint_id: submit_refund
`)

	mustWrite("surfaces/refund.yaml", `
id: refund
version: "1.0.0"
title: Refund Workbench
catalog: a2ui-core-v1
root:
  id: root_stack
  type: Stack
  children:
    - id: refund_form
      type: FormRenderer
      bind: draft
actions:
  - id: act_submit
    label: Submit Refund
    variant: primary
    action_type: submit_refund
    requires_confirm: true
`)

	mustWrite("knowledge/rule-refund-2026.md", `---
doc_id: rule-refund-2026
title: 2026 Refund Policy
base_revision: 3
required_permissions:
  connector_id: mall-api
  match: ALL
  keys:
    - order:refund:rule
linked_entities:
  - order
linked_capabilities:
  - order.refund
---
# 2026 Refund Policy

## section-2
Refunds over 1000 are strictly blocked.
`)

	mustWrite("triggers/low-stock.yaml", `
id: low-stock
type: cron
schedule: "*/15 * * * *"
alert_condition: "steps.check_order.stock < 5"
pipeline:
  timeout: 5s
  steps:
    - id: check_order
      op: call
      call: mall-api.get_order
`)

	mustWrite("pack-deps.lock.yaml", `
lock_version: 1
packs:
  wms-core:
    pack_id: wms-core
    version: "1.4.0"
    dependencies: []
    exports:
      wms.avail_stock:
        pack_id: wms-core
        export_id: wms.avail_stock
        version: "1.4.0"
        required_permissions:
          connector_id: wms-api
          match: ALL
          keys:
            - stock:read
        sample_response:
          available: 42
`)

	p, err := LoadPackFromDir(dir)
	if err != nil {
		t.Fatalf("LoadPackFromDir modular dir error = %v", err)
	}
	lock, err := LoadPackDepsLock(dir)
	if err != nil {
		t.Fatalf("LoadPackDepsLock error = %v", err)
	}

	if _, ok := p.Connectors["mall-api"]; !ok {
		t.Fatalf("expected connector mall-api merged from connectors/")
	}
	if _, ok := p.AssetPolicies["sku-images"]; !ok {
		t.Fatalf("expected asset policy sku-images merged from policies/")
	}
	capSpec, ok := p.Capabilities["order.refund"]
	if !ok {
		t.Fatalf("expected capability order.refund merged from capabilities/")
	}
	if len(capSpec.Entities) != 2 || len(capSpec.HandoffEdges) != 1 || capSpec.Guardrails[0].SourceDocRef != "rule-refund-2026#section-2" {
		t.Fatalf("unexpected capability fields: %+v", capSpec)
	}
	surf, ok := p.Surfaces["refund"]
	if !ok || surf.Root == nil || surf.Root.Type != "Stack" || len(surf.Actions) != 1 {
		t.Fatalf("expected tree surface merged from surfaces/, got %+v", surf)
	}
	doc, ok := p.KnowledgeDocs["rule-refund-2026"]
	if !ok || doc.BaseRevision != 3 || len(doc.RequiredPermissions.Keys) != 1 || doc.Content == "" {
		t.Fatalf("expected knowledge doc merged from knowledge/*.md, got %+v", doc)
	}
	if len(p.Triggers) != 1 || p.Triggers[0].ID != "low-stock" {
		t.Fatalf("expected trigger merged from triggers/, got %+v", p.Triggers)
	}

	// Draft mode validation passes with omitted version and valid lockfile.
	if errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: true, DepsLock: lock}); len(errs) != 0 {
		t.Fatalf("expected 0 errors in draft mode, got %+v", errs)
	}
}

func TestValidateDraftVersionVsInstallSemver(t *testing.T) {
	p := validMinimalPack()
	p.Manifest.Version = ""

	if errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: true}); len(errs) != 0 {
		t.Fatalf("DraftMode=true should allow empty version, got %+v", errs)
	}
	if errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: false}); !hasErrorCode(errs, ErrCodeInvalidManifest) {
		t.Fatalf("DraftMode=false must reject empty version with %s, got %+v", ErrCodeInvalidManifest, errs)
	}

	p.Manifest.Version = DraftVersionSentinel
	if errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: true}); len(errs) != 0 {
		t.Fatalf("DraftMode=true should allow %s, got %+v", DraftVersionSentinel, errs)
	}
	if errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: false}); !hasErrorCode(errs, ErrCodeInvalidManifest) {
		t.Fatalf("DraftMode=false must reject %s with %s, got %+v", DraftVersionSentinel, ErrCodeInvalidManifest, errs)
	}

	p.Manifest.Version = "not-a-semver"
	if errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: false}); !hasErrorCode(errs, ErrCodeInvalidManifest) {
		t.Fatalf("DraftMode=false must reject malformed semver with %s, got %+v", ErrCodeInvalidManifest, errs)
	}
}

func TestValidateCrossPackCyclesAndReadOnly(t *testing.T) {
	p := validMinimalPack()
	p.Manifest.ID = "pack-a"
	p.PackRefs = []PackRef{{PackID: "pack-b", Version: "^1.0.0"}}

	// Transitive cycle: pack-a -> pack-b -> pack-c -> pack-a
	lock := &PackDepsLock{
		LockVersion: 1,
		Packs: map[string]LockedPack{
			"pack-b": {
				PackID:       "pack-b",
				Version:      "1.1.0",
				Dependencies: []string{"pack-c"},
				Exports: map[string]LockedExport{
					"b.read": {PackID: "pack-b", ExportID: "b.read"},
				},
			},
			"pack-c": {
				PackID:       "pack-c",
				Version:      "1.0.0",
				Dependencies: []string{"pack-a"},
			},
		},
	}

	// Undeclared export call
	capSpec := p.Capabilities["store.replenish.submit"]
	capSpec.QueryPipeline.Steps = append(capSpec.QueryPipeline.Steps, StepSpec{
		ID:       "bad_cross_pack",
		Op:       OpCall,
		PackRef:  "pack-unknown",
		ExportID: "x.read",
	})
	p.Capabilities["store.replenish.submit"] = capSpec

	// ExportedNode containing a mutation endpoint (forbidden)
	p.Exports = map[string]ExportedNode{
		"store.bad_export": {
			ID: "store.bad_export",
			Pipeline: &PipelineSpec{
				Timeout: "5s",
				Steps: []StepSpec{
					{ID: "mut", Op: OpCall, ConnectorID: "wms-api", EndpointID: "save_order"},
				},
			},
		},
	}

	// KnowledgeDoc missing required_permissions (forbidden)
	p.KnowledgeDocs = map[string]KnowledgeDocSpec{
		"public-leak": {
			DocID:   "public-leak",
			Title:   "Unprotected Doc",
			Content: "secret policy",
		},
	}

	errs := ValidatePackWithOptions(p, ValidateOptions{DraftMode: false, DepsLock: lock})
	if !hasErrorCode(errs, ErrCodeCrossPackCycle) {
		t.Fatalf("expected %s for transitive A->B->C->A cycle, got %+v", ErrCodeCrossPackCycle, errs)
	}
	if !hasErrorCode(errs, ErrCodeUndeclaredExport) {
		t.Fatalf("expected %s for undeclared pack_ref/export_id, got %+v", ErrCodeUndeclaredExport, errs)
	}
	if !hasErrorCode(errs, ErrCodeExportMutationForbidden) {
		t.Fatalf("expected %s for mutation inside ExportedNode, got %+v", ErrCodeExportMutationForbidden, errs)
	}
	if !hasErrorCode(errs, ErrCodeKnowledgeMissingPermissions) {
		t.Fatalf("expected %s for knowledge doc without required_permissions, got %+v", ErrCodeKnowledgeMissingPermissions, errs)
	}
}

func TestMatchSemverRangeAndBindPackConnectors(t *testing.T) {
	cases := []struct {
		version    string
		constraint string
		want       bool
	}{
		{"1.2.0", "^1.2.0", true},
		{"1.9.4", "^1.2.0", true},
		{"2.0.0", "^1.2.0", false},
		{"1.1.9", "^1.2.0", false},
		{"1.2.5", "~1.2.0", true},
		{"1.3.0", "~1.2.0", false},
		{"2.1.0", ">=1.5.0", true},
		{"1.4.9", ">=1.5.0", false},
		{"1.2.0", "1.2.0", true},
		{"1.2.1", "1.2.0", false},
	}
	for _, tc := range cases {
		got, err := MatchSemverRange(tc.version, tc.constraint)
		if err != nil {
			t.Fatalf("MatchSemverRange(%q, %q) error = %v", tc.version, tc.constraint, err)
		}
		if got != tc.want {
			t.Fatalf("MatchSemverRange(%q, %q) = %v, want %v", tc.version, tc.constraint, got, tc.want)
		}
	}

	latest, err := SelectLatestMatchingVersion([]string{"1.1.0", "1.4.0", "1.2.3", "2.0.0"}, "^1.2.0")
	if err != nil || latest != "1.4.0" {
		t.Fatalf("SelectLatestMatchingVersion = (%q, %v), want (1.4.0, nil)", latest, err)
	}

	// BindPackConnectors replaces dev snapshot with Hub ConnectorStore prod connector
	p := validMinimalPack()
	liveProdConn := p.Connectors["wms-api"]
	liveProdConn.Env = EnvProd
	liveProdConn.BaseURL = "https://wms.prod.corp.internal"
	liveProdConn.Endpoints = make(map[string]EndpointSpec, len(p.Connectors["wms-api"].Endpoints))
	for k, v := range p.Connectors["wms-api"].Endpoints {
		liveProdConn.Endpoints[k] = v
	}

	bound, err := BindPackConnectors(p, EnvProd, func(connectorID string) (SystemConnector, bool) {
		if connectorID == "wms-api" {
			return liveProdConn, true
		}
		return SystemConnector{}, false
	})
	if err != nil {
		t.Fatalf("BindPackConnectors prod error = %v", err)
	}
	if bound.Connectors["wms-api"].BaseURL != "https://wms.prod.corp.internal" || bound.Connectors["wms-api"].Env != EnvProd {
		t.Fatalf("expected bound connector from Hub store, got %+v", bound.Connectors["wms-api"])
	}
	// Original pack should remain untouched (dev)
	if p.Connectors["wms-api"].Env != EnvDev {
		t.Fatalf("original pack should not be mutated")
	}

	// Reject env mismatch
	_, err = BindPackConnectors(p, EnvStaging, func(connectorID string) (SystemConnector, bool) {
		if connectorID == "wms-api" {
			return liveProdConn, true // env is prod != staging
		}
		return SystemConnector{}, false
	})
	if !errors.Is(err, ErrEnvMismatch) {
		t.Fatalf("expected ErrEnvMismatch when connector.Env != hubEnv, got %v", err)
	}

	// Reject missing endpoint allowlist
	missingEpConn := liveProdConn
	missingEpConn.Endpoints = map[string]EndpointSpec{
		"list_skus": liveProdConn.Endpoints["list_skus"],
	}
	_, err = BindPackConnectors(p, EnvProd, func(connectorID string) (SystemConnector, bool) {
		if connectorID == "wms-api" {
			return missingEpConn, true
		}
		return SystemConnector{}, false
	})
	if err == nil {
		t.Fatalf("expected error when target Hub connector is missing referenced allowlist endpoint")
	}

	// Reject endpoint kind mismatch (e.g. save_order declared as query in Hub store)
	wrongKindConn := liveProdConn
	wrongKindConn.Endpoints = make(map[string]EndpointSpec, len(liveProdConn.Endpoints))
	for k, v := range liveProdConn.Endpoints {
		wrongKindConn.Endpoints[k] = v
	}
	saveEp := wrongKindConn.Endpoints["save_order"]
	saveEp.Kind = EndpointKindQuery
	wrongKindConn.Endpoints["save_order"] = saveEp
	_, err = BindPackConnectors(p, EnvProd, func(connectorID string) (SystemConnector, bool) {
		if connectorID == "wms-api" {
			return wrongKindConn, true
		}
		return SystemConnector{}, false
	})
	if err == nil {
		t.Fatalf("expected error when Hub connector endpoint kind mismatches mutation requirement")
	}
}

func TestValidatePack_InvalidHandoffEdge(t *testing.T) {
	p := validMinimalPack()
	capSpec := p.Capabilities["store.replenish.submit"]
	capSpec.HandoffEdges = []HandoffEdge{
		{ID: "bad_local", Target: "store.does_not_exist"},
		{ID: "bad_cross", Target: "unknown-pack::exp"},
	}
	p.Capabilities["store.replenish.submit"] = capSpec

	errs := ValidatePack(p)
	count := 0
	for _, e := range errs {
		if e.Code == ErrCodeInvalidHandoffEdge {
			count++
		}
	}
	if count < 2 {
		t.Fatalf("expected >= 2 %s errors, got %d: %+v", ErrCodeInvalidHandoffEdge, count, errs)
	}
}

func TestGlobalKBRefsAndSourceDocRefValidation(t *testing.T) {
	// 1. ParseSourceDocRef supports global://, pack://, and backward-compatible unprefixed refs.
	scope, docID, anchor, err := ParseSourceDocRef("global://refund-compliance-2026#section-1")
	if err != nil || scope != "global" || docID != "refund-compliance-2026" || anchor != "section-1" {
		t.Fatalf("ParseSourceDocRef(global) = (%q,%q,%q,%v)", scope, docID, anchor, err)
	}
	scope, docID, anchor, err = ParseSourceDocRef("pack://local-rule#sec-2")
	if err != nil || scope != "pack" || docID != "local-rule" || anchor != "sec-2" {
		t.Fatalf("ParseSourceDocRef(pack) = (%q,%q,%q,%v)", scope, docID, anchor, err)
	}
	scope, docID, anchor, err = ParseSourceDocRef("legacy-rule#s3")
	if err != nil || scope != "pack" || docID != "legacy-rule" || anchor != "s3" {
		t.Fatalf("ParseSourceDocRef(legacy) = (%q,%q,%q,%v)", scope, docID, anchor, err)
	}
	if _, _, _, err := ParseSourceDocRef("http://evil.local/doc#s1"); err == nil {
		t.Fatal("expected ParseSourceDocRef to reject unknown http:// scheme")
	}
	if _, _, _, err := ParseSourceDocRef("global://#missing-doc"); err == nil {
		t.Fatal("expected ParseSourceDocRef to reject empty doc_id")
	}

	// 2. Valid YAML pack with global_kb_refs + global:// and pack:// guardrail source_doc_ref.
	rawYAML := `
manifest:
  id: mall-aftersales
  namespace: mall
  version: "1.0.0"
global_kb_refs:
  - doc_id: refund-compliance-2026
    base_revision: 5
    override_policy: locked
    linked_capabilities:
      - mall.orders.refund
connectors:
  mall-api:
    env: dev
    base_url: http://mall.internal:8080
    auth_mode: service_account
    endpoints:
      get_order:
        method: GET
        path: /api/orders/{id}
        kind: query
knowledge_docs:
  local-refund-guide:
    doc_id: local-refund-guide
    title: Local Refund Guide
    required_permissions:
      connector_id: mall-api
      keys: ["order:refund"]
    content: Local guidance
capabilities:
  mall.orders.refund:
    name: Refund Order
    query_pipeline:
      timeout: 5s
      steps:
        - id: fetch
          op: call
          call: mall-api.get_order
    guardrails:
      - id: g_global
        expr: "draft.amount <= 500"
        message: "exceeds company limit"
        source_doc_ref: "global://refund-compliance-2026#section-1"
      - id: g_pack
        expr: "draft.reason != ''"
        message: "reason required"
        source_doc_ref: "pack://local-refund-guide#section-2"
      - id: g_legacy
        expr: "draft.order_id != ''"
        message: "order_id required"
        source_doc_ref: "local-refund-guide#section-3"
`
	p, err := LoadPackFromBytes([]byte(rawYAML))
	if err != nil {
		t.Fatalf("LoadPackFromBytes error = %v", err)
	}
	if len(p.GlobalKBRefs) != 1 || p.GlobalKBRefs[0].DocID != "refund-compliance-2026" ||
		p.GlobalKBRefs[0].BaseRevision != 5 || p.GlobalKBRefs[0].OverridePolicy != GlobalKBPolicyLocked {
		t.Fatalf("unexpected GlobalKBRefs parsed: %+v", p.GlobalKBRefs)
	}
	if errs := ValidatePack(p); len(errs) != 0 {
		t.Fatalf("expected valid pack with global_kb_refs and global:// / pack:// refs, got %+v", errs)
	}

	// 3. Invalid GlobalKBRefs and invalid source_doc_ref must fail validation.
	bad := validMinimalPack()
	bad.GlobalKBRefs = []GlobalKBRef{
		{DocID: "", BaseRevision: 1},
		{DocID: "dup-doc", BaseRevision: -1, OverridePolicy: "unknown_policy"},
		{DocID: "dup-doc", BaseRevision: 2, OverridePolicy: GlobalKBPolicyOverridable},
	}
	capSpec := bad.Capabilities["store.replenish.submit"]
	capSpec.Guardrails = []GuardrailRule{
		{ID: "bad_global", Expr: "true", Message: "m", SourceDocRef: "global://undeclared-global#s1"},
		{ID: "bad_pack", Expr: "true", Message: "m", SourceDocRef: "pack://undeclared-pack#s1"},
		{ID: "bad_scheme", Expr: "true", Message: "m", SourceDocRef: "https://evil.example/doc"},
	}
	bad.Capabilities["store.replenish.submit"] = capSpec

	errs := ValidatePack(bad)
	if !hasErrorCode(errs, ErrCodeInvalidGlobalKBRef) {
		t.Fatalf("expected %s for invalid global_kb_refs, got %+v", ErrCodeInvalidGlobalKBRef, errs)
	}
	srcErrCount := 0
	for _, e := range errs {
		if e.Code == ErrCodeInvalidSourceDocRef {
			srcErrCount++
		}
	}
	if srcErrCount < 3 {
		t.Fatalf("expected >= 3 %s errors (undeclared global://, undeclared pack://, bad scheme), got %d: %+v", ErrCodeInvalidSourceDocRef, srcErrCount, errs)
	}
}



