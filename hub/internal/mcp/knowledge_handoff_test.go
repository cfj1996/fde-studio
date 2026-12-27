package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/golang-jwt/jwt/v5"
)

type kbHandoffHarness struct {
	privKey    *rsa.PrivateKey
	server     *Server
	handler    http.Handler
	kbStore    *control.InMemoryKnowledgeStore
	registry   *InMemoryPackRegistry
	failPerms  atomic.Bool
}

func newKBHandoffHarness(t *testing.T) *kbHandoffHarness {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa keygen: %v", err)
	}
	h := &kbHandoffHarness{
		privKey: priv,
		kbStore: control.NewInMemoryKnowledgeStore(),
	}

	// Mock permission & business API server for mall-api and wms-api
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mall/perms":
			if h.failPerms.Load() {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			uid := r.URL.Query().Get("user_id")
			switch uid {
			case "ops-user":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"perms":       []string{"pricing:rule", "sku:write", "refund:policy", "refund:create"},
					"data_scopes": map[string][]string{"region": {"east"}},
				})
			case "clerk-user":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"perms":       []string{"sku:write", "refund:create"},
					"data_scopes": map[string][]string{"region": {"west"}},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"perms": []string{}})
			}
		case "/wms/perms":
			if h.failPerms.Load() {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			uid := r.URL.Query().Get("user_id")
			if uid == "ops-user" {
				_ = json.NewEncoder(w).Encode(map[string]any{"perms": []string{"stock:write", "stock:read"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"perms": []string{}})
		case "/mall/upsert-sku":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku_id":   "SKU-1001",
				"stock":    0,
				"category": "fresh",
			})
		case "/mall/refund-draft":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"order_id":      "ORD-99",
				"refund_amount": 1500,
				"max_balance":   1000,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(apiSrv.Close)

	mallPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall-core", Namespace: "mall", Version: "1.0.0"},
		Connectors: map[string]pack.SystemConnector{
			"mall-api": {
				ID:       "mall-api",
				Env:      pack.EnvDev,
				BaseURL:  apiSrv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{
					EndpointID:      "get_perms",
					PermissionsExpr: "resp.perms",
					DataScopesExpr:  "resp.data_scopes",
				},
				Endpoints: map[string]pack.EndpointSpec{
					"get_perms":    {ID: "get_perms", Method: "GET", Path: "/mall/perms", Kind: pack.EndpointKindQuery},
					"upsert_sku":   {ID: "upsert_sku", Method: "GET", Path: "/mall/upsert-sku", Kind: pack.EndpointKindQuery},
					"refund_draft": {ID: "refund_draft", Method: "GET", Path: "/mall/refund-draft", Kind: pack.EndpointKindQuery},
					"save_refund":  {ID: "save_refund", Method: "POST", Path: "/mall/refund-save", Kind: pack.EndpointKindMutation},
				},
			},
		},
		Surfaces: map[string]pack.A2UISurface{
			"refund_surface": {ID: "refund_surface", Version: "1.0.0", Title: "Refund Workspace"},
		},
		Capabilities: map[string]pack.Capability{
			"mall.upsert_sku": {
				ID:       "mall.upsert_sku",
				Name:     "Upsert SKU",
				Domain:   "mall",
				Entities: []string{"sku"},
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "mall-api",
					Keys:        []string{"sku:write"},
				},
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps: []pack.StepSpec{
						{ID: "upsert", Op: pack.OpCall, ConnectorID: "mall-api", EndpointID: "upsert_sku"},
					},
					Output: map[string]string{
						"sku_id":   "steps.upsert.sku_id",
						"stock":    "steps.upsert.stock",
						"category": "steps.upsert.category",
					},
				},
				HandoffEdges: []pack.HandoffEdge{
					{
						ID:       "zero-stock-handoff",
						Target:   "wms.set_stock",
						Title:    "Set Warehouse Stock",
						WhenExpr: `output.stock == 0 && output.category == "fresh"`,
						ParamMapping: map[string]string{
							"sku_id": "output.sku_id",
						},
						IntentHints:      []string{"replenish zero-stock fresh SKU"},
						PreferenceWeight: 2.0,
					},
				},
			},
			"order.refund": {
				ID:        "order.refund",
				Name:      "Order Refund",
				Domain:    "mall",
				Entities:  []string{"order"},
				SurfaceID: "refund_surface",
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "mall-api",
					Keys:        []string{"refund:create"},
				},
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps: []pack.StepSpec{
						{ID: "load", Op: pack.OpCall, ConnectorID: "mall-api", EndpointID: "refund_draft"},
					},
					Output: map[string]string{
						"order_id":      "steps.load.order_id",
						"refund_amount": "steps.load.refund_amount",
						"max_balance":   "steps.load.max_balance",
					},
				},
				Guardrails: []pack.GuardrailRule{
					{
						ID:           "refund-balance-cap",
						Expr:         "draft.refund_amount <= draft.max_balance",
						Message:      "Refund exceeds maximum refundable balance",
						SourceDocRef: "rule-refund-2026#section-2",
					},
				},
				SaveEndpoint: &pack.EndpointRef{ConnectorID: "mall-api", EndpointID: "save_refund"},
			},
		},
	}

	wmsPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "wms-core", Namespace: "wms", Version: "1.0.0"},
		Connectors: map[string]pack.SystemConnector{
			"wms-api": {
				ID:       "wms-api",
				Env:      pack.EnvDev,
				BaseURL:  apiSrv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{
					EndpointID:      "get_perms",
					PermissionsExpr: "resp.perms",
				},
				Endpoints: map[string]pack.EndpointSpec{
					"get_perms": {ID: "get_perms", Method: "GET", Path: "/wms/perms", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"wms.set_stock": {
				ID:       "wms.set_stock",
				Name:     "Set SKU Stock",
				Domain:   "wms",
				Entities: []string{"sku"},
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "wms-api",
					Keys:        []string{"stock:write"},
				},
			},
			"wms.inspect_sku": {
				ID:       "wms.inspect_sku",
				Name:     "Inspect SKU Warehouse",
				Domain:   "wms",
				Entities: []string{"sku"},
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "wms-api",
					Keys:        []string{"stock:read"},
				},
			},
		},
	}

	h.registry = NewInMemoryPackRegistry(mallPack, wmsPack)
	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("new cel engine: %v", err)
	}
	authStore := auth.NewInMemoryAuthStore()
	verifier, err := auth.NewVerifier(auth.VerifierConfig{
		CanonicalResourceURI: "https://hub.example.com",
		AuthorizationServers: []string{"https://idp.example.com"},
		Keys:                 auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"k1": &priv.PublicKey}),
		Store:                authStore,
	})
	if err != nil {
		t.Fatalf("new verifier: %v", err)
	}
	permClient := auth.NewPermissionClient(apiSrv.Client(), celEng, nil, auth.NewInMemoryPermissionCache())
	exec := pipeline.NewExecutor(celEng, apiSrv.Client(), nil)
	wsBus := workspace.NewStateBus(workspace.NewInMemoryWorkspaceStore(), workspace.NewInMemoryBroadcaster(), celEng)
	appEng, err := approval.NewEngine(approval.EngineConfig{
		Store:        approval.NewInMemoryApprovalStore(),
		WorkspaceBus: wsBus,
		CEL:          celEng,
		Verifier:     verifier,
		Permissions:  permClient,
		Packs:        h.registry,
	})
	if err != nil {
		t.Fatalf("new approval engine: %v", err)
	}

	h.server = NewServer(Deps{
		Registry:       h.registry,
		Verifier:       verifier,
		Permissions:    permClient,
		CEL:            celEng,
		Executor:       exec,
		WorkspaceBus:   wsBus,
		ApprovalEngine: appEng,
		KnowledgeStore: h.kbStore,
	})
	h.handler = h.server.Handler()
	return h
}

func (h *kbHandoffHarness) mintToken(t *testing.T, sub string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":   sub,
		"aud":   "https://hub.example.com",
		"iss":   "https://idp.example.com",
		"scope": "read stage mcp",
		"exp":   time.Now().Add(time.Hour).Unix(),
		"iat":   time.Now().Unix(),
	})
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(h.privKey)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signed
}

func (h *kbHandoffHarness) callRPC(t *testing.T, token, sessionID, method string, params any) (*httptest.ResponseRecorder, RPCResponse) {
	t.Helper()
	rawParams, _ := json.Marshal(params)
	body, _ := json.Marshal(RPCRequest{JSONRPC: "2.0", ID: 1, Method: method, Params: rawParams})
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if sessionID != "" {
		req.Header.Set(HeaderMCPSessionID, sessionID)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	var rpcResp RPCResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &rpcResp)
	return rec, rpcResp
}

func TestKnowledgeSearchRulesFailClosedAndBudget(t *testing.T) {
	h := newKBHandoffHarness(t)

	// Seed Rule KB docs: one normal promo doc (requires pricing:rule + region:east), one oversized > 24KB doc.
	_, err := h.kbStore.UpsertDoc(context.Background(), control.RuleDocument{
		DocID:   "rule-promo-2026",
		Title:   "2026大促规则",
		Content: "# 2026大促规则\n\n生鲜商品大促折扣不得低于成本价 110%。",
		RequiredPermissions: pack.PermissionRequirement{
			ConnectorID: "mall-api",
			Keys:        []string{"pricing:rule"},
		},
		DataScopes:         []string{"region:east"},
		LinkedEntities:     []string{"sku"},
		LinkedCapabilities: []string{"mall.upsert_sku"},
	}, control.KnowledgeSourceOnlineHotEdit, "seed promo")
	if err != nil {
		t.Fatalf("seed promo doc: %v", err)
	}

	oversized := strings.Repeat("大促定价规则细则与合规条款。\n", 1500) // > 40KB
	_, err = h.kbStore.UpsertDoc(context.Background(), control.RuleDocument{
		DocID:   "rule-huge-doc",
		Title:   "Huge Policy",
		Content: oversized,
		RequiredPermissions: pack.PermissionRequirement{
			ConnectorID: "mall-api",
			Keys:        []string{"pricing:rule"},
		},
	}, control.KnowledgeSourceOnlineHotEdit, "seed huge")
	if err != nil {
		t.Fatalf("seed huge doc: %v", err)
	}

	opsTok := h.mintToken(t, "ops-user")
	clerkTok := h.mintToken(t, "clerk-user")

	// 1. Authorized ops-user sees 《2026大促规则》 via knowledge.search_rules and fde-kb://rule-promo-2026.
	_, rpcResp := h.callRPC(t, opsTok, "s1", "tools/call", map[string]any{
		"name":      ToolKnowledgeSearchRules,
		"arguments": map[string]any{"query": "大促", "entity": "sku"},
	})
	if rpcResp.Error != nil {
		t.Fatalf("search_rules rpc error: %+v", rpcResp.Error)
	}
	resBytes, _ := json.Marshal(rpcResp.Result)
	var toolRes ToolCallResult
	_ = json.Unmarshal(resBytes, &toolRes)
	if toolRes.IsError || !strings.Contains(toolRes.Content[0].Text, "rule-promo-2026") {
		t.Fatalf("expected ops-user to see rule-promo-2026, got %+v", toolRes)
	}

	_, readResp := h.callRPC(t, opsTok, "s1", "resources/read", map[string]any{"uri": "fde-kb://rule-promo-2026"})
	if readResp.Error != nil {
		t.Fatalf("expected ops-user resources/read to succeed, got err: %+v", readResp.Error)
	}
	readBytes, _ := json.Marshal(readResp.Result)
	if !strings.Contains(string(readBytes), "110%") {
		t.Fatalf("expected promo rule content, got %s", string(readBytes))
	}

	// 2. Unauthorized clerk-user gets 0 matches from search_rules and -32003 (403) from resources/read.
	_, clerkSearch := h.callRPC(t, clerkTok, "s2", "tools/call", map[string]any{
		"name":      ToolKnowledgeSearchRules,
		"arguments": map[string]any{"query": "大促"},
	})
	clerkBytes, _ := json.Marshal(clerkSearch.Result)
	if strings.Contains(string(clerkBytes), "rule-promo-2026") || strings.Contains(string(clerkBytes), "110%") {
		t.Fatalf("unauthorized clerk-user leaked rule-promo-2026: %s", string(clerkBytes))
	}

	_, clerkRead := h.callRPC(t, clerkTok, "s2", "resources/read", map[string]any{"uri": "fde-kb://rule-promo-2026"})
	if clerkRead.Error == nil || clerkRead.Error.Code != -32003 {
		t.Fatalf("expected -32003 403 error for unauthorized clerk-user resources/read, got %+v", clerkRead)
	}

	// 3. Oversized doc truncates cleanly <= 16KB Payload Budget.
	_, hugeRead := h.callRPC(t, opsTok, "s1", "resources/read", map[string]any{"uri": "fde-kb://rule-huge-doc"})
	if hugeRead.Error != nil {
		t.Fatalf("huge doc read failed: %+v", hugeRead.Error)
	}
	var readPayload struct {
		Contents []ResourceContent `json:"contents"`
	}
	hugeBytes, _ := json.Marshal(hugeRead.Result)
	_ = json.Unmarshal(hugeBytes, &readPayload)
	if len(readPayload.Contents) != 1 || len(readPayload.Contents[0].Text) > DefaultMaxPayloadBytes {
		t.Fatalf("expected huge doc truncated <= %d bytes, got %d bytes", DefaultMaxPayloadBytes, len(readPayload.Contents[0].Text))
	}

	// 4. Permission provider timeout MUST fail closed with zero doc leak!
	h.failPerms.Store(true)
	freshUserTok := h.mintToken(t, "uncached-user")
	_, failSearch := h.callRPC(t, freshUserTok, "s3", "tools/call", map[string]any{
		"name":      ToolKnowledgeSearchRules,
		"arguments": map[string]any{"query": "大促"},
	})
	failBytes, _ := json.Marshal(failSearch.Result)
	if strings.Contains(string(failBytes), "110%") || strings.Contains(string(failBytes), "rule-promo-2026") {
		t.Fatalf("Fail-Closed violated on provider timeout: %s", string(failBytes))
	}
	var failRes ToolCallResult
	_ = json.Unmarshal(failBytes, &failRes)
	if !failRes.IsError {
		t.Fatalf("expected Fail-Closed error ToolCallResult when permission provider times out, got %+v", failRes)
	}
}

func TestSuggestedNextNodesEntityAndPermissionFilter(t *testing.T) {
	h := newKBHandoffHarness(t)

	opsTok := h.mintToken(t, "ops-user")
	clerkTok := h.mintToken(t, "clerk-user")

	// 1. Ops user holding wms-api::stock:write & stock:read executes mall.upsert_sku:
	//    MUST receive suggested_next_nodes[] containing wms.set_stock with mapped_params.sku_id == "SKU-1001"
	//    plus same-entity discovery node wms.inspect_sku.
	_, opsResp := h.callRPC(t, opsTok, "sess-ops", "tools/call", map[string]any{
		"name":      "mall.upsert_sku",
		"arguments": map[string]any{"sku_id": "SKU-1001"},
	})
	if opsResp.Error != nil {
		t.Fatalf("mall.upsert_sku rpc err: %+v", opsResp.Error)
	}
	rawRes, _ := json.Marshal(opsResp.Result)
	var toolRes ToolCallResult
	_ = json.Unmarshal(rawRes, &toolRes)
	if toolRes.IsError {
		t.Fatalf("mall.upsert_sku tool error: %+v", toolRes)
	}
	var env struct {
		SuggestedNextNodes []SuggestedNextNode `json:"suggested_next_nodes"`
	}
	if err := json.Unmarshal([]byte(toolRes.Content[0].Text), &env); err != nil {
		t.Fatalf("decode tool payload: %v", err)
	}
	if len(env.SuggestedNextNodes) < 2 {
		t.Fatalf("expected >= 2 suggested_next_nodes (explicit edge + same-entity discovery), got %+v", env.SuggestedNextNodes)
	}
	if env.SuggestedNextNodes[0].CapabilityID != "wms.set_stock" {
		t.Fatalf("expected highest-weight handoff node wms.set_stock first, got %+v", env.SuggestedNextNodes[0])
	}
	if env.SuggestedNextNodes[0].MappedParams["sku_id"] != "SKU-1001" {
		t.Fatalf("expected mapped_params.sku_id=SKU-1001, got %+v", env.SuggestedNextNodes[0].MappedParams)
	}

	// 2. Store clerk lacking wms-api::stock:write MUST NOT see wms.set_stock (Fail-Closed filter).
	_, clerkResp := h.callRPC(t, clerkTok, "sess-clerk", "tools/call", map[string]any{
		"name":      "mall.upsert_sku",
		"arguments": map[string]any{"sku_id": "SKU-1001"},
	})
	rawClerk, _ := json.Marshal(clerkResp.Result)
	var clerkToolRes ToolCallResult
	_ = json.Unmarshal(rawClerk, &clerkToolRes)
	if clerkToolRes.IsError {
		t.Fatalf("clerk mall.upsert_sku failed: %+v", clerkToolRes)
	}
	var clerkEnv struct {
		SuggestedNextNodes []SuggestedNextNode `json:"suggested_next_nodes"`
	}
	_ = json.Unmarshal([]byte(clerkToolRes.Content[0].Text), &clerkEnv)
	for _, n := range clerkEnv.SuggestedNextNodes {
		if n.CapabilityID == "wms.set_stock" || n.CapabilityID == "wms.inspect_sku" {
			t.Fatalf("unauthorized clerk leaked WMS handoff node: %+v", n)
		}
	}
}

func TestGuardrailBlockIncludesAuthorizedRuleCitation(t *testing.T) {
	h := newKBHandoffHarness(t)

	_, err := h.kbStore.UpsertDoc(context.Background(), control.RuleDocument{
		DocID:   "rule-refund-2026",
		Title:   "2026 Refund Policy",
		Content: "# Refund Policy\n\n## Section 2 {#section-2}\nRefunds must never exceed customer refundable balance of ¥1000.",
		RequiredPermissions: pack.PermissionRequirement{
			ConnectorID: "mall-api",
			Keys:        []string{"refund:policy"},
		},
	}, control.KnowledgeSourceOnlineHotEdit, "seed refund policy")
	if err != nil {
		t.Fatalf("seed refund doc: %v", err)
	}

	opsTok := h.mintToken(t, "ops-user")
	clerkTok := h.mintToken(t, "clerk-user")

	// 1. ops-user holds mall-api::refund:policy -> staging order.refund trips guardrail AND attaches rule_citation.
	_, openOps := h.callRPC(t, opsTok, "sess-guard-ops", "tools/call", map[string]any{
		"name":      "order.refund",
		"arguments": map[string]any{"order_id": "ORD-99"},
	})
	if openOps.Error != nil {
		t.Fatalf("open refund workspace ops err: %+v", openOps.Error)
	}
	_, stageOps := h.callRPC(t, opsTok, "sess-guard-ops", "tools/call", map[string]any{
		"name":      ToolWorkspaceStage,
		"arguments": map[string]any{},
	})
	rawStageOps, _ := json.Marshal(stageOps.Result)
	var stageOpsRes ToolCallResult
	_ = json.Unmarshal(rawStageOps, &stageOpsRes)
	if !stageOpsRes.IsError {
		t.Fatalf("expected guardrail block error for ops-user, got %+v", stageOpsRes)
	}
	var opsErr SemanticError
	_ = json.Unmarshal([]byte(stageOpsRes.Content[0].Text), &opsErr)
	if opsErr.Reason != ReasonGuardrailBlocked {
		t.Fatalf("expected GUARDRAIL_BLOCKED, got %+v", opsErr)
	}
	citation, ok := opsErr.Details["rule_citation"].(map[string]any)
	if !ok || !strings.Contains(citation["excerpt"].(string), "¥1000") {
		t.Fatalf("expected authorized rule_citation with section-2 excerpt, got details=%+v", opsErr.Details)
	}

	// 2. clerk-user lacks mall-api::refund:policy -> guardrail STILL blocks, but rule_citation MUST be omitted!
	_, openClerk := h.callRPC(t, clerkTok, "sess-guard-clerk", "tools/call", map[string]any{
		"name":      "order.refund",
		"arguments": map[string]any{"order_id": "ORD-99"},
	})
	if openClerk.Error != nil {
		t.Fatalf("open refund workspace clerk err: %+v", openClerk.Error)
	}
	_, stageClerk := h.callRPC(t, clerkTok, "sess-guard-clerk", "tools/call", map[string]any{
		"name":      ToolWorkspaceStage,
		"arguments": map[string]any{},
	})
	rawStageClerk, _ := json.Marshal(stageClerk.Result)
	var stageClerkRes ToolCallResult
	_ = json.Unmarshal(rawStageClerk, &stageClerkRes)
	if !stageClerkRes.IsError {
		t.Fatalf("expected guardrail block error for clerk-user, got %+v", stageClerkRes)
	}
	var clerkErr SemanticError
	_ = json.Unmarshal([]byte(stageClerkRes.Content[0].Text), &clerkErr)
	if _, leaked := clerkErr.Details["rule_citation"]; leaked {
		t.Fatalf("unauthorized clerk leaked restricted rule_citation: %+v", clerkErr.Details)
	}
	if strings.Contains(stageClerkRes.Content[0].Text, "¥1000") {
		t.Fatalf("unauthorized clerk leaked restricted rule content: %s", stageClerkRes.Content[0].Text)
	}
}
