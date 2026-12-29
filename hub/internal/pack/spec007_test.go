package pack_test

import (
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

func TestBindPackConnectors_QueryPipelineRejectsMutationAndUnconfirmedPOST(t *testing.T) {
	liveConn := pack.SystemConnector{
		ID:       "mall",
		Env:      pack.EnvProd,
		BaseURL:  "https://mall.example.com",
		AuthMode: pack.AuthModeServiceAccount,
		Endpoints: map[string]pack.EndpointSpec{
			"save_goods": {
				ID: "save_goods", Method: "POST", Path: "/goods/supSave", Kind: pack.EndpointKindMutation,
			},
			"search_unconfirmed": {
				ID: "search_unconfirmed", Method: "POST", Path: "/goods/page", Kind: pack.EndpointKindQuery,
			},
			"search_confirmed": {
				ID: "search_confirmed", Method: "POST", Path: "/goods/page", Kind: pack.EndpointKindQuery, ReadOnlyConfirmed: true,
			},
		},
	}
	lookup := func(id string) (pack.SystemConnector, bool) {
		if id == "mall" {
			return liveConn, true
		}
		return pack.SystemConnector{}, false
	}

	// 1. Mutation sneaking into query_pipeline MUST fail BindPackConnectors AND ValidatePack.
	pMut := &pack.Pack{
		Manifest:      pack.Manifest{ID: "mall-pack", Namespace: "mall", Version: "1.0.0"},
		ConnectorRefs: []string{"mall"},
		Connectors:    map[string]pack.SystemConnector{"mall": liveConn},
		Capabilities: map[string]pack.Capability{
			"mall.goods.list": {
				ID: "mall.goods.list",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "s1", Op: pack.OpCall, Call: "mall.save_goods"}},
				},
			},
		},
	}
	if _, err := pack.BindPackConnectors(pMut, pack.EnvProd, lookup); err == nil || !strings.Contains(err.Error(), "expected \"query\"") {
		t.Fatalf("expected BindPackConnectors to reject mutation in query_pipeline, got %v", err)
	}
	valErrs := pack.ValidatePack(pMut)
	foundQueryMut := false
	for _, ve := range valErrs {
		if ve.Code == pack.ErrCodeQueryMutationForbidden {
			foundQueryMut = true
		}
	}
	if !foundQueryMut {
		t.Fatalf("expected %s validation error for mutation in query_pipeline, got %+v", pack.ErrCodeQueryMutationForbidden, valErrs)
	}

	// 2. Unconfirmed POST query endpoint in query_pipeline MUST fail BindPackConnectors.
	pUnconfirmed := &pack.Pack{
		Manifest:      pack.Manifest{ID: "mall-pack", Namespace: "mall", Version: "1.0.0"},
		ConnectorRefs: []string{"mall"},
		Capabilities: map[string]pack.Capability{
			"mall.goods.list": {
				ID: "mall.goods.list",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "s1", Op: pack.OpCall, Call: "mall.search_unconfirmed"}},
				},
			},
		},
	}
	if _, err := pack.BindPackConnectors(pUnconfirmed, pack.EnvProd, lookup); err == nil || !strings.Contains(err.Error(), "read_only_confirmed") {
		t.Fatalf("expected unconfirmed POST query to fail binding, got %v", err)
	}

	// 3. Confirmed POST query endpoint (read_only_confirmed: true) MUST succeed.
	pConfirmed := &pack.Pack{
		Manifest:      pack.Manifest{ID: "mall-pack", Namespace: "mall", Version: "1.0.0"},
		ConnectorRefs: []string{"mall"},
		Capabilities: map[string]pack.Capability{
			"mall.goods.list": {
				ID: "mall.goods.list",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "s1", Op: pack.OpCall, Call: "mall.search_confirmed"}},
				},
			},
		},
	}
	if _, err := pack.BindPackConnectors(pConfirmed, pack.EnvProd, lookup); err != nil {
		t.Fatalf("expected read_only_confirmed POST query to bind cleanly, got %v", err)
	}
}

func TestPermissionUnionAndCAPv1YAMLAlignment(t *testing.T) {
	yamlSpec := `
manifest:
  id: goods-pack
  namespace: goods
  version: 1.0.0
connectors:
  micro:
    connector_kind: http_api
    env: prod
    base_url: https://micro.example.com
    auth_mode: service_account
    endpoints:
      page:
        method: POST
        path: /goods/goods/page
        kind: query
        read_only_confirmed: true
        required_permissions:
          keys: [goods:read]
        success_codes: [0, "200"]
        biz_code_expr: "string(resp.code)"
        biz_msg_expr: "resp.msg"
      sup_save:
        method: POST
        path: /goods/supSave
        kind: mutation
        required_permissions:
          keys: [goods:write]
  mall:
    connector_kind: http_api
    env: prod
    base_url: https://mall.example.com
    auth_mode: service_account
    endpoints:
      retail_levels:
        method: GET
        path: /merchant/retail/getRetailLevelList
        kind: query
        required_permissions:
          keys: [retail:read]
capabilities:
  goods.manage:
    description: Goods management
    object_ref:
      object_id: obj.goods
      system_id: micro
      primary_key: goods_id
    execution_mode: declarative
    evidence_tier: runtime_validated
    required_permissions:
      match: ALL
      keys: [micro::goods:base]
    query_pipeline:
      timeout: 10s
      output_pick: [id, name, price_yuan]
      steps:
        - id: fetch_goods
          op: call
          call: micro.page
        - id: fetch_levels
          op: call
          call: mall.retail_levels
        - id: map_fields
          op: transform
          field_mappings:
            - from: price_fen
              to: price_yuan
              scale: 0.01
    save_endpoint:
      connector_id: micro
      endpoint_id: sup_save
      encoding: query
      query_encoding: uri_component
      query_params:
        name: input.name
    readback_spec:
      op_id: micro.page
      match_fields: [name, price_fen]
`
	p, err := pack.LoadPackFromBytes([]byte(yamlSpec))
	if err != nil {
		t.Fatalf("LoadPackFromBytes: %v", err)
	}
	if errs := pack.ValidatePack(p); len(errs) > 0 {
		t.Fatalf("expected valid CAP v1 pack, got errors: %+v", errs)
	}
	capSpec := p.Capabilities["goods.manage"]
	if capSpec.ReadbackSpec == nil || capSpec.ReadbackSpec.OpID != "micro.page" {
		t.Fatalf("expected ReadbackSpec parsed, got %+v", capSpec.ReadbackSpec)
	}
	if capSpec.SaveEndpoint == nil || capSpec.SaveEndpoint.Encoding != pack.WriteEncodingQuery {
		t.Fatalf("expected SaveEndpoint WriteCallSpec parsed, got %+v", capSpec.SaveEndpoint)
	}
	eff := capSpec.EffectiveRequiredPermissions(p)
	if eff.Match != "ALL" {
		t.Fatalf("expected Match=ALL union, got %q", eff.Match)
	}
	got := strings.Join(eff.Keys, ",")
	want := "mall::retail:read,micro::goods:base,micro::goods:read,micro::goods:write"
	if got != want {
		t.Fatalf("expected union keys %q, got %q", want, got)
	}
}
