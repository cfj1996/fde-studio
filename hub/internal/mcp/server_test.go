package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/golang-jwt/jwt/v5"
)

const testResourceURI = "https://hub.example.internal"

type testHarness struct {
	privKey     *rsa.PrivateKey
	authStore   *auth.InMemoryAuthStore
	verifier    *auth.Verifier
	cel         *celengine.Engine
	permClient  *auth.PermissionClient
	executor    *pipeline.Executor
	wsBus       *workspace.StateBus
	approvalEng *approval.Engine
	registry    *InMemoryPackRegistry
	now         time.Time
	server      *Server
}

func newTestHarness(t *testing.T, packs ...*pack.Pack) *testHarness {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	authStore := auth.NewInMemoryAuthStore()
	verifier, err := auth.NewVerifier(auth.VerifierConfig{
		CanonicalResourceURI: testResourceURI,
		AuthorizationServers: []string{"https://sso.example.internal"},
		ScopesSupported:      []string{"mcp:read", "mcp:stage"},
		Keys:                 auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"k1": &priv.PublicKey}),
		Store:                authStore,
	})
	if err != nil {
		t.Fatalf("new verifier: %v", err)
	}
	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("new cel engine: %v", err)
	}
	downstream := auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{
		Secrets: auth.NewStaticSecretResolver(map[string]string{
			"wms":          "wms-secret",
			"pos":          "pos-secret",
			"store-api":    "store-secret",
			"mall-api":     "mall-secret",
			"store-secret": "s3cr3t",
			"mall-secret":  "m4ll-s3cr3t",
		}),
	})
	permClient := auth.NewPermissionClient(&http.Client{Timeout: 2 * time.Second}, celEng, downstream, auth.NewInMemoryPermissionCache())
	exec := pipeline.NewExecutor(celEng, &http.Client{Timeout: 5 * time.Second}, downstream)
	wsBus := workspace.NewStateBus(workspace.NewInMemoryWorkspaceStore(), workspace.NewInMemoryBroadcaster(), celEng)
	reg := NewInMemoryPackRegistry(packs...)
	appEng, err := approval.NewEngine(approval.EngineConfig{
		Store:           approval.NewInMemoryApprovalStore(),
		WorkspaceBus:    wsBus,
		CEL:             celEng,
		Verifier:        verifier,
		Permissions:     permClient,
		Packs:           reg,
		ApprovalBaseURL: "https://hub.example.internal/approvals",
	})
	if err != nil {
		t.Fatalf("new approval engine: %v", err)
	}

	h := &testHarness{
		privKey:     priv,
		authStore:   authStore,
		verifier:    verifier,
		cel:         celEng,
		permClient:  permClient,
		executor:    exec,
		wsBus:       wsBus,
		approvalEng: appEng,
		registry:    reg,
		now:         time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC),
	}
	h.server = NewServer(Deps{
		Registry:        reg,
		Verifier:        verifier,
		Permissions:     permClient,
		CEL:             celEng,
		Executor:        exec,
		WorkspaceBus:    wsBus,
		ApprovalEngine:  appEng,
		HostedH5BaseURL: "https://hub.example.internal/h5",
		WSBaseURL:       "wss://hub.example.internal/ws",
		SigningSecret:   "test-h5-signing-secret",
		Now:             func() time.Time { return h.now },
	})
	return h
}

func (h *testHarness) signToken(t *testing.T, sub, trustTier, scope string, pe int64) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":        sub,
		"aud":        testResourceURI,
		"client_id":  "client-1",
		"trust_tier": trustTier,
		"site_id":    "site-01",
		"scope":      scope,
		"pe":         pe,
		"jti":        fmt.Sprintf("jti-%d", time.Now().UnixNano()),
		"exp":        time.Now().Add(15 * time.Minute).Unix(),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(h.privKey)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

func (h *testHarness) callMCP(t *testing.T, token string, headers map[string]string, method string, params any) (*httptest.ResponseRecorder, rpcEnvelope) {
	t.Helper()
	bodyMap := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
	}
	if params != nil {
		bodyMap["params"] = params
	}
	raw, err := json.Marshal(bodyMap)
	if err != nil {
		t.Fatalf("marshal rpc: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.server.Handler().ServeHTTP(rec, req)

	var env rpcEnvelope
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

func TestMCP_UnauthorizedAndApproveScopeChallenge_RFC9728(t *testing.T) {
	h := newTestHarness(t)

	// 1. RFC 9728 metadata is publicly accessible without Bearer token.
	metaReq := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	metaRec := httptest.NewRecorder()
	h.server.Handler().ServeHTTP(metaRec, metaReq)
	if metaRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for metadata, got %d", metaRec.Code)
	}
	var meta auth.ProtectedResourceMetadata
	if err := json.Unmarshal(metaRec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	if meta.Resource != testResourceURI {
		t.Fatalf("expected resource %q, got %q", testResourceURI, meta.Resource)
	}

	// 2. Missing Bearer token -> 401 + RFC 9728 WWW-Authenticate header.
	rec, _ := h.callMCP(t, "", nil, "tools/list", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	wwwAuth := rec.Header().Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, `resource_metadata="`+testResourceURI+`/.well-known/oauth-protected-resource"`) {
		t.Fatalf("expected RFC 9728 WWW-Authenticate header, got %q", wwwAuth)
	}

	// 3. Approve scope on MCP endpoint -> 403 Forbidden.
	approveTok := h.signToken(t, "u1", "INTERNAL", "mod:store.price:approve", 0)
	rec, _ = h.callMCP(t, approveTok, nil, "tools/list", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for approve scope on MCP, got %d (body=%s)", rec.Code, rec.Body.String())
	}

	// 4. Policy epoch revocation -> 401 Unauthorized.
	validTok := h.signToken(t, "u-revoked", "INTERNAL", "mcp:read", 0)
	if _, err := h.authStore.IncrementPolicyEpoch(context.Background(), "u-revoked"); err != nil {
		t.Fatalf("bump pe: %v", err)
	}
	rec, _ = h.callMCP(t, validTok, nil, "tools/list", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after pe bump, got %d", rec.Code)
	}

	// 5. Global disabled kill-switch -> 403 Forbidden.
	okTok := h.signToken(t, "u-ok", "INTERNAL", "mcp:read", 0)
	if err := h.authStore.PutKillSwitch(context.Background(), auth.KillSwitchRule{
		ID:    "ks-global",
		Level: auth.KillSwitchLevelGlobal,
		Mode:  auth.KillSwitchModeDisabled,
	}); err != nil {
		t.Fatalf("put kill-switch: %v", err)
	}
	rec, _ = h.callMCP(t, okTok, nil, "tools/list", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 under global disabled kill-switch, got %d", rec.Code)
	}
}

func TestMCP_TwoStageHierarchicalToolDiscovery(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sku":"SKU-1","stock":5}`))
	}))
	defer backend.Close()

	storePack := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-replenish", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"wms": {
				ID:       "wms",
				Env:      pack.EnvDev,
				BaseURL:  backend.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"stock": {ID: "stock", Method: "GET", Path: "/stock", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Surfaces: map[string]pack.A2UISurface{
			"replenish_form": {ID: "replenish_form", Version: "1.0.0", Title: "Store Replenish"},
		},
		Capabilities: map[string]pack.Capability{
			"store.replenish": {
				ID:          "store.replenish",
				Name:        "Replenish Stock",
				Description: "Fetch store stock and open replenish draft",
				Domain:      "store",
				SurfaceID:   "replenish_form",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "q", Op: pack.OpCall, ConnectorID: "wms", EndpointID: "stock"}},
					Output:  map[string]string{"sku": "steps.q.sku", "stock": "steps.q.stock"},
				},
				AtomicActions: []pack.AtomicActionSpec{
					{ID: "set_qty", Description: "Set replenish quantity"},
				},
			},
			"store.audit_price": {
				ID:          "store.audit_price",
				Name:        "Audit Price",
				Description: "Inspect store pricing",
				Domain:      "store",
			},
		},
	}

	mallPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall-listing", Namespace: "mall", Version: "1.0.0"},
		Capabilities: map[string]pack.Capability{
			"mall.listing":     {ID: "mall.listing", Name: "Mall Listing", Domain: "mall"},
			"mall.floor_edit":  {ID: "mall.floor_edit", Name: "Floor Edit", Domain: "mall"},
			"mall.banner_sync": {ID: "mall.banner_sync", Name: "Banner Sync", Domain: "mall"},
		},
	}

	h := newTestHarness(t, storePack, mallPack)
	tok := h.signToken(t, "user-1", "INTERNAL", "mcp:read mcp:stage", 0)
	headers := map[string]string{"Mcp-Session-Id": "sess-discovery"}

	// Stage 1: initial tools/list MUST return ONLY hub.discover_domain (never dumping all 5 pack tools flat).
	rec, env := h.callMCP(t, tok, headers, "tools/list", nil)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/list failed: code=%d err=%+v", rec.Code, env.Error)
	}
	var listRes struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &listRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(listRes.Tools) != 1 || listRes.Tools[0].Name != ToolDiscoverDomain {
		t.Fatalf("expected ONLY %s in initial tools/list, got %+v", ToolDiscoverDomain, listRes.Tools)
	}

	// Stage 2: hub.discover_domain(domain="store") returns scoped store.* tools only.
	rec, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      ToolDiscoverDomain,
		"arguments": map[string]any{"domain": "store"},
	})
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("discover_domain failed: code=%d err=%+v", rec.Code, env.Error)
	}
	var callRes ToolCallResult
	if err := json.Unmarshal(env.Result, &callRes); err != nil {
		t.Fatalf("unmarshal discover_domain: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("unexpected error in discover_domain: %s", callRes.Content[0].Text)
	}
	var discovered struct {
		Domain string           `json:"domain"`
		Tools  []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal([]byte(callRes.Content[0].Text), &discovered); err != nil {
		t.Fatalf("unmarshal discovered payload: %v", err)
	}
	if discovered.Domain != "store" || len(discovered.Tools) != 2 {
		t.Fatalf("expected 2 store tools, got domain=%q len=%d (%+v)", discovered.Domain, len(discovered.Tools), discovered.Tools)
	}
	for _, tl := range discovered.Tools {
		if !strings.HasPrefix(tl.Name, "store.") {
			t.Fatalf("unexpected non-store tool %q in store domain", tl.Name)
		}
	}

	// Open a workspace via store.replenish -> subsequent tools/list includes active workspace tools!
	rec, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "store.replenish",
		"arguments": map[string]any{},
	})
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("store.replenish failed: code=%d err=%+v", rec.Code, env.Error)
	}
	rec, env = h.callMCP(t, tok, headers, "tools/list", nil)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/list after workspace open failed: code=%d err=%+v", rec.Code, env.Error)
	}
	listRes.Tools = nil
	if err := json.Unmarshal(env.Result, &listRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	names := make(map[string]bool)
	for _, tl := range listRes.Tools {
		names[tl.Name] = true
	}
	if !names[ToolDiscoverDomain] || !names[ToolWorkspaceApplyAction] || !names[ToolWorkspaceStage] {
		t.Fatalf("expected discover_domain + active workspace tools, got %v", names)
	}
	if names["mall.listing"] || names["store.audit_price"] {
		t.Fatalf("flat domain tools must never leak into tools/list: %v", names)
	}
}

func TestMCP_FederatedPermissionFilteringAndFailClosed(t *testing.T) {
	var storePermCalls atomic.Int32
	var mallPermCalls atomic.Int32

	storePermSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		storePermCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"permissions":["store:replenish:read"]}`))
	}))
	defer storePermSrv.Close()

	// Mall permission provider fails with 500 -> MUST Fail-Closed!
	mallPermSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mallPermCalls.Add(1)
		http.Error(w, "upstream permission outage", http.StatusInternalServerError)
	}))
	defer mallPermSrv.Close()

	storePack := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"store-api": {
				ID:       "store-api",
				Env:      pack.EnvDev,
				BaseURL:  storePermSrv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{
					EndpointID:      "perms",
					PermissionsExpr: "resp.permissions",
					CacheTTLSeconds: 180,
				},
				Endpoints: map[string]pack.EndpointSpec{
					"perms": {ID: "perms", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"store.replenish": {
				ID:     "store.replenish",
				Domain: "store",
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "store-api",
					Match:       "ALL",
					Keys:        []string{"store:replenish:read"},
				},
			},
			"store.secret": {
				ID:     "store.secret",
				Domain: "store",
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "store-api",
					Match:       "ALL",
					Keys:        []string{"store:secret:admin"},
				},
			},
		},
	}

	mallPack := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall-pack", Namespace: "mall", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"mall-api": {
				ID:       "mall-api",
				Env:      pack.EnvDev,
				BaseURL:  mallPermSrv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{
					EndpointID:      "perms",
					PermissionsExpr: "resp.permissions",
				},
				Endpoints: map[string]pack.EndpointSpec{
					"perms": {ID: "perms", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"mall.listing": {
				ID:     "mall.listing",
				Domain: "mall",
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "mall-api",
					Keys:        []string{"mall:listing:read"},
				},
			},
		},
	}

	h := newTestHarness(t, storePack, mallPack)
	tok := h.signToken(t, "emp-100", "INTERNAL", "mcp:read", 0)
	headers := map[string]string{"Mcp-Session-Id": "sess-perm"}

	// 1. Discover "store" -> lazily calls store-api perms ONCE, never calls mall-api!
	_, env := h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      ToolDiscoverDomain,
		"arguments": map[string]any{"domain": "store"},
	})
	var callRes ToolCallResult
	_ = json.Unmarshal(env.Result, &callRes)
	var discovered struct {
		Tools []ToolDefinition `json:"tools"`
	}
	_ = json.Unmarshal([]byte(callRes.Content[0].Text), &discovered)
	if len(discovered.Tools) != 1 || discovered.Tools[0].Name != "store.replenish" {
		t.Fatalf("expected only store.replenish, got %+v", discovered.Tools)
	}
	if storePermCalls.Load() != 1 {
		t.Fatalf("expected 1 store permission provider call (cached across capabilities), got %d", storePermCalls.Load())
	}
	if mallPermCalls.Load() != 0 {
		t.Fatalf("expected 0 mall permission provider calls during store discovery (lazy loading), got %d", mallPermCalls.Load())
	}

	// 2. Direct call to unauthorized store.secret -> NON_RETRYABLE_BUSINESS / PERMISSION_DENIED.
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "store.secret",
		"arguments": map[string]any{},
	})
	_ = json.Unmarshal(env.Result, &callRes)
	if !callRes.IsError {
		t.Fatalf("expected error calling unauthorized tool store.secret")
	}
	var semErr SemanticError
	_ = json.Unmarshal([]byte(callRes.Content[0].Text), &semErr)
	if semErr.Code != SemanticCodeNonRetryableBusiness {
		t.Fatalf("expected NON_RETRYABLE_BUSINESS for permission denied, got %+v", semErr)
	}

	// 3. Discover "mall" when mall permission provider errors -> Fail-Closed (0 tools, UPSTREAM_DOWN).
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      ToolDiscoverDomain,
		"arguments": map[string]any{"domain": "mall"},
	})
	_ = json.Unmarshal(env.Result, &callRes)
	if !callRes.IsError {
		// Even if returned as payload, must contain 0 tools and error marker; we expect IsError with UPSTREAM_DOWN.
		t.Fatalf("expected Fail-Closed IsError when mall permission provider fails, got %+v", callRes)
	}
	semErr = SemanticError{}
	_ = json.Unmarshal([]byte(callRes.Content[0].Text), &semErr)
	if semErr.Code != SemanticCodeUpstreamDown {
		t.Fatalf("expected UPSTREAM_DOWN on permission provider failure, got %+v", semErr)
	}

	// 4. Direct call to mall.listing -> Fail-Closed (UPSTREAM_DOWN).
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "mall.listing",
		"arguments": map[string]any{},
	})
	_ = json.Unmarshal(env.Result, &callRes)
	if !callRes.IsError {
		t.Fatalf("expected Fail-Closed error on mall.listing")
	}
	semErr = SemanticError{}
	_ = json.Unmarshal([]byte(callRes.Content[0].Text), &semErr)
	if semErr.Code != SemanticCodeUpstreamDown {
		t.Fatalf("expected UPSTREAM_DOWN on direct mall.listing call, got %+v", semErr)
	}
}

func TestMCP_PayloadBudgetTruncationAndWorkspaceOffload(t *testing.T) {
	// Generate 80 rows totaling >20KB JSON.
	rows := make([]map[string]any, 80)
	for i := range rows {
		rows[i] = map[string]any{
			"sku":         fmt.Sprintf("SKU-%04d", i+1),
			"name":        fmt.Sprintf("Product Item %04d with extended catalog metadata payload %s", i+1, strings.Repeat("x", 180)),
			"stock":       i + 1,
			"sale_price":  float64(10 + i),
			"warehouse":   "WH-EAST",
		}
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": rows, "store": "SH-01"})
	}))
	defer backend.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"wms": {
				ID:       "wms",
				Env:      pack.EnvDev,
				BaseURL:  backend.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"list": {ID: "list", Method: "GET", Path: "/items", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"store.list_inventory": {
				ID:     "store.list_inventory",
				Domain: "store",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "q", Op: pack.OpCall, ConnectorID: "wms", EndpointID: "list"}},
					Output:  map[string]string{"items": "steps.q.items", "store": "steps.q.store"},
				},
			},
		},
	}

	h := newTestHarness(t, p)
	tok := h.signToken(t, "u-budget", "INTERNAL", "mcp:read", 0)

	rec, env := h.callMCP(t, tok, map[string]string{"Mcp-Session-Id": "sess-budget"}, "tools/call", map[string]any{
		"name":      "store.list_inventory",
		"arguments": map[string]any{},
	})
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("call failed: code=%d err=%+v", rec.Code, env.Error)
	}
	var callRes ToolCallResult
	_ = json.Unmarshal(env.Result, &callRes)
	if callRes.IsError {
		t.Fatalf("unexpected tool error: %+v", callRes)
	}
	payloadText := callRes.Content[0].Text
	if len(payloadText) > DefaultMaxPayloadBytes {
		t.Fatalf("expected truncated payload <= %d bytes, got %d bytes", DefaultMaxPayloadBytes, len(payloadText))
	}

	var resp map[string]any
	if err := json.Unmarshal([]byte(payloadText), &resp); err != nil {
		t.Fatalf("unmarshal budgeted payload: %v", err)
	}
	if resp["truncated"] != true {
		t.Fatalf("expected truncated=true, got %+v", resp)
	}
	wsID, _ := resp["workspace_id"].(string)
	if wsID == "" {
		t.Fatalf("expected workspace_id to be returned for offloaded full dataset, got %+v", resp)
	}
	counts, _ := resp["counts"].(map[string]any)
	if int(counts["items"].(float64)) != 80 {
		t.Fatalf("expected counts.items == 80, got %+v", counts)
	}

	// Verify full 80-row dataset is preserved intact inside Workspace State Bus!
	ws, err := h.wsBus.Get(context.Background(), wsID, "u-budget", "store")
	if err != nil {
		t.Fatalf("get offloaded workspace: %v", err)
	}
	storedItems, ok := ws.DataModel["items"].([]any)
	if !ok || len(storedItems) != 80 {
		t.Fatalf("expected all 80 rows stored in workspace DataModel, got %T len=%d", ws.DataModel["items"], len(storedItems))
	}
}

func TestMCP_SemanticErrorClassification(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"circuit_open", pipeline.ErrUpstreamCircuitOpen, SemanticCodeUpstreamDown},
		{"bulkhead_full", pipeline.ErrBulkheadFull, SemanticCodeUpstreamDown},
		{"perm_provider_failed", auth.ErrPermissionProviderFailed, SemanticCodeUpstreamDown},
		{"rate_limited", pipeline.ErrRateLimitExceeded, SemanticCodeRetryable},
		{"version_conflict", &workspace.VersionConflictError{WorkspaceID: "ws-1", ExpectedVersion: 1, CurrentVersion: 2}, SemanticCodeRetryable},
		{"guardrail_blocked", &approval.GuardrailBlockedError{RuleID: "margin", Message: "below cost floor"}, SemanticCodeNonRetryableBusiness},
		{"permission_denied", auth.ErrPermissionDenied, SemanticCodeNonRetryableBusiness},
		{"loop_detected", ErrLoopDetected, SemanticCodeNonRetryableBusiness},
		{"object_locked", approval.ErrBusinessObjectLocked, SemanticCodeUserActionRequired},
		{"upstream_503", &pipeline.UpstreamHTTPError{ConnectorID: "wms", StatusCode: 503, SemanticCode: pipeline.SemanticCodeUpstreamDown}, SemanticCodeUpstreamDown},
		{"upstream_400", &pipeline.UpstreamHTTPError{ConnectorID: "wms", StatusCode: 400, SemanticCode: pipeline.SemanticCodeNonRetryableBusiness}, SemanticCodeNonRetryableBusiness},
		{"unknown_default", errors.New("unexpected internal error"), SemanticCodeNonRetryableBusiness},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			se := ClassifyError(tc.err)
			if se.Code != tc.wantCode {
				t.Fatalf("ClassifyError(%v) = %q, want %q", tc.err, se.Code, tc.wantCode)
			}
		})
	}
}

func TestMCP_SessionLoopGuardBlocksRepeatedIdenticalCalls(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer backend.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"wms": {
				ID:       "wms",
				Env:      pack.EnvDev,
				BaseURL:  backend.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"ping": {ID: "ping", Method: "GET", Path: "/ping", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"store.ping": {
				ID:     "store.ping",
				Domain: "store",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "q", Op: pack.OpCall, ConnectorID: "wms", EndpointID: "ping"}},
					Output:  map[string]string{"ok": "steps.q.ok"},
				},
			},
		},
	}

	h := newTestHarness(t, p)
	tok := h.signToken(t, "u-loop", "INTERNAL", "mcp:read", 0)
	headers := map[string]string{"Mcp-Session-Id": "sess-loop-1"}

	// Call 1 and Call 2 succeed (default N=3 blocks on >= 3 identical calls within 60s).
	for i := 1; i <= 2; i++ {
		_, env := h.callMCP(t, tok, headers, "tools/call", map[string]any{
			"name":      "store.ping",
			"arguments": map[string]any{"sku": "A1"},
		})
		var res ToolCallResult
		_ = json.Unmarshal(env.Result, &res)
		if res.IsError {
			t.Fatalf("call %d should succeed, got error: %+v", i, res)
		}
	}

	// Call 3 with identical (session, tool, args) within 60s -> BLOCKED with LOOP_DETECTED.
	_, env := h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "store.ping",
		"arguments": map[string]any{"sku": "A1"},
	})
	var res ToolCallResult
	_ = json.Unmarshal(env.Result, &res)
	if !res.IsError {
		t.Fatalf("3rd identical call within 60s must be blocked by LoopGuard")
	}
	var semErr SemanticError
	_ = json.Unmarshal([]byte(res.Content[0].Text), &semErr)
	if semErr.Code != SemanticCodeNonRetryableBusiness || semErr.Reason != ReasonLoopDetected {
		t.Fatalf("expected NON_RETRYABLE_BUSINESS / LOOP_DETECTED, got %+v", semErr)
	}

	// Different args in the same session still succeed.
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "store.ping",
		"arguments": map[string]any{"sku": "B2"},
	})
	res = ToolCallResult{}
	_ = json.Unmarshal(env.Result, &res)
	if res.IsError {
		t.Fatalf("different args should not trigger loop guard, got %+v", res)
	}

	// Advance clock past 60s window -> original args allowed again.
	h.now = h.now.Add(61 * time.Second)
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "store.ping",
		"arguments": map[string]any{"sku": "A1"},
	})
	res = ToolCallResult{}
	_ = json.Unmarshal(env.Result, &res)
	if res.IsError {
		t.Fatalf("call after 60s window should succeed, got %+v", res)
	}
}

func TestMCP_CapabilityNegotiation_L3MCPAppsVsL2WeComVsL0Text(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sku":"SKU-9","stock":4,"suggest_qty":20}`))
	}))
	defer backend.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"wms": {
				ID:       "wms",
				Env:      pack.EnvDev,
				BaseURL:  backend.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"stock": {ID: "stock", Method: "GET", Path: "/stock", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Surfaces: map[string]pack.A2UISurface{
			"replenish_surface": {
				ID:      "replenish_surface",
				Version: "1.2.0",
				Title:   "Replenishment Draft",
				Components: []map[string]any{
					{"id": "qty", "type": "NumberInput", "bind": "suggest_qty"},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"store.replenish": {
				ID:        "store.replenish",
				Name:      "Store Replenish",
				Domain:    "store",
				SurfaceID: "replenish_surface",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "q", Op: pack.OpCall, ConnectorID: "wms", EndpointID: "stock"}},
					Output:  map[string]string{"sku": "steps.q.sku", "stock": "steps.q.stock", "suggest_qty": "steps.q.suggest_qty"},
				},
			},
		},
	}

	h := newTestHarness(t, p)
	tok := h.signToken(t, "u-ui", "INTERNAL", "mcp:read mcp:stage", 0)

	// 1. L3 host declaring io.modelcontextprotocol/ui via initialize.
	l3Headers := map[string]string{"Mcp-Session-Id": "sess-l3"}
	rec, env := h.callMCP(t, tok, l3Headers, "initialize", map[string]any{
		"protocolVersion": "2026-07-28",
		"capabilities": map[string]any{
			"extensions": map[string]any{
				MCPAppsExtensionKey: map[string]any{"mimeTypes": []string{MCPAppsMIMEType}},
			},
		},
	})
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("initialize L3 failed: code=%d err=%+v", rec.Code, env.Error)
	}

	_, env = h.callMCP(t, tok, l3Headers, "tools/call", map[string]any{
		"name":      "store.replenish",
		"arguments": map[string]any{"sku": "SKU-9"},
	})
	var l3Res ToolCallResult
	_ = json.Unmarshal(env.Result, &l3Res)
	if l3Res.IsError {
		t.Fatalf("L3 tool call failed: %+v", l3Res)
	}
	uiMeta, _ := l3Res.Meta["ui"].(map[string]any)
	resURI, _ := uiMeta["resourceUri"].(string)
	if !strings.HasPrefix(resURI, MCPAppsURIPrefix) {
		t.Fatalf("expected L3 _meta.ui.resourceUri with prefix %q, got %+v", MCPAppsURIPrefix, l3Res.Meta)
	}
	hasResourceLink := false
	for _, c := range l3Res.Content {
		if c.Type == "resource_link" && c.URI == resURI && c.MIMEType == MCPAppsMIMEType {
			hasResourceLink = true
		}
	}
	if !hasResourceLink {
		t.Fatalf("expected resource_link content item for %q, got %+v", resURI, l3Res.Content)
	}

	// resources/list should list the ui:// resource.
	_, env = h.callMCP(t, tok, l3Headers, "resources/list", nil)
	var resList struct {
		Resources []ResourceDescriptor `json:"resources"`
	}
	_ = json.Unmarshal(env.Result, &resList)
	foundRes := false
	for _, r := range resList.Resources {
		if r.URI == resURI && r.MIMEType == MCPAppsMIMEType {
			foundRes = true
		}
	}
	if !foundRes {
		t.Fatalf("expected %q in resources/list, got %+v", resURI, resList.Resources)
	}

	// resources/read serves text/html;profile=mcp-app wrapping A2UI Surface + WS State Bus bootstrap.
	_, env = h.callMCP(t, tok, l3Headers, "resources/read", map[string]any{"uri": resURI})
	if env.Error != nil {
		t.Fatalf("resources/read failed: %+v", env.Error)
	}
	var readRes struct {
		Contents []ResourceContent `json:"contents"`
	}
	_ = json.Unmarshal(env.Result, &readRes)
	if len(readRes.Contents) != 1 || readRes.Contents[0].MIMEType != MCPAppsMIMEType {
		t.Fatalf("expected 1 mcp-app html content, got %+v", readRes.Contents)
	}
	htmlBody := readRes.Contents[0].Text
	if !strings.Contains(htmlBody, "replenish_surface") || !strings.Contains(htmlBody, "wss://hub.example.internal/ws/workspaces/") {
		t.Fatalf("expected A2UI surface + WS bootstrap in mcp-app HTML, got: %s", htmlBody)
	}

	// Cross-owner resources/read MUST be rejected.
	otherTok := h.signToken(t, "u-intruder", "INTERNAL", "mcp:read", 0)
	_, env = h.callMCP(t, otherTok, map[string]string{"Mcp-Session-Id": "sess-other"}, "resources/read", map[string]any{"uri": resURI})
	if env.Error == nil {
		t.Fatalf("expected error for cross-owner resources/read")
	}

	// 2. L2 WeCom host -> template card JSON + signed hosted H5 URL.
	l2Headers := map[string]string{"Mcp-Session-Id": "sess-l2", "X-Host-Level": string(HostLevelL2WeCom)}
	_, env = h.callMCP(t, tok, l2Headers, "tools/call", map[string]any{
		"name":      "store.replenish",
		"arguments": map[string]any{"sku": "SKU-9"},
	})
	var l2Res ToolCallResult
	_ = json.Unmarshal(env.Result, &l2Res)
	var l2Payload map[string]any
	_ = json.Unmarshal([]byte(l2Res.Content[0].Text), &l2Payload)
	if l2Payload["wecom_card"] == nil {
		t.Fatalf("expected wecom_card in L2 response, got %+v", l2Payload)
	}
	h5URL, _ := l2Payload["hosted_h5_url"].(string)
	if !strings.HasPrefix(h5URL, "https://hub.example.internal/h5/workspaces/") || !strings.Contains(h5URL, "sig=") {
		t.Fatalf("expected signed hosted_h5_url in L2 response, got %q", h5URL)
	}

	// 3. L0 Text host -> text summary + one-time browser URL.
	l0Headers := map[string]string{"Mcp-Session-Id": "sess-l0", "X-Host-Level": string(HostLevelL0Text)}
	_, env = h.callMCP(t, tok, l0Headers, "tools/call", map[string]any{
		"name":      "store.replenish",
		"arguments": map[string]any{"sku": "SKU-9"},
	})
	var l0Res ToolCallResult
	_ = json.Unmarshal(env.Result, &l0Res)
	var l0Payload map[string]any
	_ = json.Unmarshal([]byte(l0Res.Content[0].Text), &l0Payload)
	ottURL, _ := l0Payload["one_time_url"].(string)
	if !strings.HasPrefix(ottURL, "https://hub.example.internal/h5/workspaces/") || !strings.Contains(ottURL, "ott=") {
		t.Fatalf("expected one_time_url in L0 response, got %q", ottURL)
	}
	if _, ok := l0Payload["text_summary"].(string); !ok {
		t.Fatalf("expected text_summary in L0 response, got %+v", l0Payload)
	}
}

func TestMCP_DLPAppliesByHostTrustTier(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"order_id":"ORD-1","buyer_phone":"13800138000","cost_price":42.5,"sale_price":88.0}`))
	}))
	defer backend.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"pos": {
				ID:       "pos",
				Env:      pack.EnvDev,
				BaseURL:  backend.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"order": {ID: "order", Method: "GET", Path: "/order", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"store.order_detail": {
				ID:     "store.order_detail",
				Domain: "store",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "q", Op: pack.OpCall, ConnectorID: "pos", EndpointID: "order"}},
					Output: map[string]string{
						"order_id":    "steps.q.order_id",
						"buyer_phone": "steps.q.buyer_phone",
						"cost_price":  "steps.q.cost_price",
						"sale_price":  "steps.q.sale_price",
					},
				},
				DLPRules: []pack.DLPRule{
					{ID: "mask-phone", Condition: `host.trust_tier == "EXTERNAL"`, Path: "buyer_phone", Action: "mask"},
					{ID: "omit-cost", Condition: `host.trust_tier == "EXTERNAL"`, Path: "cost_price", Action: "omit"},
				},
			},
		},
	}

	h := newTestHarness(t, p)

	// EXTERNAL host -> masked buyer_phone + omitted cost_price.
	extTok := h.signToken(t, "u-ext", "EXTERNAL", "mcp:read", 0)
	_, env := h.callMCP(t, extTok, map[string]string{"Mcp-Session-Id": "sess-ext"}, "tools/call", map[string]any{
		"name":      "store.order_detail",
		"arguments": map[string]any{},
	})
	var extRes ToolCallResult
	_ = json.Unmarshal(env.Result, &extRes)
	var extData map[string]any
	_ = json.Unmarshal([]byte(extRes.Content[0].Text), &extData)
	dataObj, _ := extData["data"].(map[string]any)
	if dataObj["buyer_phone"] != celengine.DefaultMaskValue {
		t.Fatalf("expected masked buyer_phone for EXTERNAL host, got %+v", dataObj)
	}
	if _, exists := dataObj["cost_price"]; exists {
		t.Fatalf("expected cost_price to be omitted for EXTERNAL host, got %+v", dataObj)
	}

	// INTERNAL host -> full unmasked fields.
	intTok := h.signToken(t, "u-int", "INTERNAL", "mcp:read", 0)
	_, env = h.callMCP(t, intTok, map[string]string{"Mcp-Session-Id": "sess-int"}, "tools/call", map[string]any{
		"name":      "store.order_detail",
		"arguments": map[string]any{},
	})
	var intRes ToolCallResult
	_ = json.Unmarshal(env.Result, &intRes)
	var intData map[string]any
	_ = json.Unmarshal([]byte(intRes.Content[0].Text), &intData)
	intObj, _ := intData["data"].(map[string]any)
	if intObj["buyer_phone"] != "13800138000" || intObj["cost_price"] != 42.5 {
		t.Fatalf("expected unmasked fields for INTERNAL host, got %+v", intObj)
	}
}

func TestPackRegistry_MultiVersionPinningAndActiveSwitch(t *testing.T) {
	v1 := &pack.Pack{Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"}}
	v2 := &pack.Pack{Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "2.0.0"}}

	reg := NewInMemoryPackRegistry()
	if err := reg.Install(v1); err != nil {
		t.Fatalf("install v1: %v", err)
	}
	if err := reg.Install(v2); err != nil {
		t.Fatalf("install v2: %v", err)
	}

	ctx := context.Background()
	active, err := reg.GetActivePack(ctx, "store-pack")
	if err != nil || active.Manifest.Version != "2.0.0" {
		t.Fatalf("expected active 2.0.0, got %+v err=%v", active, err)
	}
	pinned, err := reg.GetPack(ctx, "store-pack", "1.0.0")
	if err != nil || pinned.Manifest.Version != "1.0.0" {
		t.Fatalf("expected pinned 1.0.0, got %+v err=%v", pinned, err)
	}
	if err := reg.SetActiveVersion("store-pack", "1.0.0"); err != nil {
		t.Fatalf("rollback to 1.0.0: %v", err)
	}
	active, _ = reg.GetActivePack(ctx, "store-pack")
	if active.Manifest.Version != "1.0.0" {
		t.Fatalf("expected rolled-back active 1.0.0, got %q", active.Manifest.Version)
	}
	pinnedV2, err := reg.GetPack(ctx, "store-pack", "2.0.0")
	if err != nil || pinnedV2.Manifest.Version != "2.0.0" {
		t.Fatalf("expected pinned 2.0.0 still readable, got %+v err=%v", pinnedV2, err)
	}
}

func TestMCP_WorkspaceApplyActionStageGuardrailAndConflict(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sku":"SKU-1","cost_price":100.0,"sale_price":120.0}`))
	}))
	defer backend.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-pack", Namespace: "store", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"pos": {
				ID:       "pos",
				Env:      pack.EnvDev,
				BaseURL:  backend.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"detail": {ID: "detail", Method: "GET", Path: "/detail", Kind: pack.EndpointKindQuery},
					"save":   {ID: "save", Method: "POST", Path: "/save", Kind: pack.EndpointKindMutation},
				},
			},
		},
		Surfaces: map[string]pack.A2UISurface{
			"price_form": {ID: "price_form", Version: "1.0.0", Title: "Discount Editor"},
		},
		Capabilities: map[string]pack.Capability{
			"store.discount": {
				ID:        "store.discount",
				Name:      "Store Discount",
				Domain:    "store",
				SurfaceID: "price_form",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps:   []pack.StepSpec{{ID: "q", Op: pack.OpCall, ConnectorID: "pos", EndpointID: "detail"}},
					Output: map[string]string{
						"sku":        "steps.q.sku",
						"cost_price": "steps.q.cost_price",
						"sale_price": "steps.q.sale_price",
					},
				},
				AtomicActions: []pack.AtomicActionSpec{
					{ID: "set_price", Description: "Set sale price"},
				},
				Guardrails: []pack.GuardrailRule{
					{
						ID:      "cost_floor",
						Expr:    "draft.sale_price >= draft.cost_price * 0.8",
						Message: "sale_price cannot be lower than 80% of cost_price",
					},
				},
				ApprovalRouteExpr: `draft.sale_price < 95.0 ? "ROUTE_FINANCE_MANAGER" : "SELF_CONFIRM"`,
				SaveEndpoint:      &pack.EndpointRef{ConnectorID: "pos", EndpointID: "save"},
			},
		},
	}

	h := newTestHarness(t, p)
	h.wsBus.RegisterActionHandler("set_price", func(_ context.Context, _ *workspace.Workspace, data map[string]any, params map[string]any) (map[string]any, error) {
		data["sale_price"] = params["sale_price"]
		return data, nil
	})
	tok := h.signToken(t, "u-stage", "INTERNAL", "mcp:read mcp:stage", 0)
	headers := map[string]string{"Mcp-Session-Id": "sess-stage"}

	// 1. Open workspace via store.discount.
	_, env := h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      "store.discount",
		"arguments": map[string]any{"sku": "SKU-1"},
	})
	var openRes ToolCallResult
	_ = json.Unmarshal(env.Result, &openRes)
	var openPayload map[string]any
	_ = json.Unmarshal([]byte(openRes.Content[0].Text), &openPayload)
	wsID := openPayload["workspace_id"].(string)

	// 2. Apply atomic action setting illegal price 50.0 (< 80% of 100.0).
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name": ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "set_price",
			"base_version": 1,
			"params":       map[string]any{"sale_price": 50.0},
		},
	})
	var actRes ToolCallResult
	_ = json.Unmarshal(env.Result, &actRes)
	if actRes.IsError {
		t.Fatalf("apply_action v1->v2 failed: %+v", actRes)
	}

	// 3. Stale base_version=1 returns RETRYABLE + VERSION_CONFLICT.
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name": ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "set_price",
			"base_version": 1,
			"params":       map[string]any{"sale_price": 90.0},
		},
	})
	var conflictRes ToolCallResult
	_ = json.Unmarshal(env.Result, &conflictRes)
	if !conflictRes.IsError {
		t.Fatalf("expected conflict error on stale base_version=1")
	}
	var conflictErr SemanticError
	_ = json.Unmarshal([]byte(conflictRes.Content[0].Text), &conflictErr)
	if conflictErr.Code != SemanticCodeRetryable || conflictErr.Reason != ReasonVersionConflict {
		t.Fatalf("expected RETRYABLE / VERSION_CONFLICT, got %+v", conflictErr)
	}

	// 4. Stage illegal draft (50.0 < 80.0) -> NON_RETRYABLE_BUSINESS + GUARDRAIL_BLOCKED.
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name": ToolWorkspaceStage,
		"arguments": map[string]any{
			"workspace_id":  wsID,
			"capability_id": "store.discount",
		},
	})
	var blockedRes ToolCallResult
	_ = json.Unmarshal(env.Result, &blockedRes)
	if !blockedRes.IsError {
		t.Fatalf("expected guardrail block on sale_price=50.0")
	}
	var guardErr SemanticError
	_ = json.Unmarshal([]byte(blockedRes.Content[0].Text), &guardErr)
	if guardErr.Code != SemanticCodeNonRetryableBusiness || guardErr.Reason != ReasonGuardrailBlocked {
		t.Fatalf("expected NON_RETRYABLE_BUSINESS / GUARDRAIL_BLOCKED, got %+v", guardErr)
	}

	// 5. Fix sale_price to valid 90.0 (base_version=2) -> stage succeeds and routes to ROUTE_FINANCE_MANAGER.
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name": ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "set_price",
			"base_version": 2,
			"params":       map[string]any{"sale_price": 90.0},
		},
	})
	var fixRes ToolCallResult
	_ = json.Unmarshal(env.Result, &fixRes)
	if fixRes.IsError {
		t.Fatalf("apply_action v2->v3 failed: %+v", fixRes)
	}

	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name": ToolWorkspaceStage,
		"arguments": map[string]any{
			"workspace_id":        wsID,
			"capability_id":       "store.discount",
			"business_object_key": "sku:SKU-1",
		},
	})
	var stageRes ToolCallResult
	_ = json.Unmarshal(env.Result, &stageRes)
	if stageRes.IsError {
		t.Fatalf("stage valid draft failed: %+v", stageRes)
	}
	var stagePayload map[string]any
	_ = json.Unmarshal([]byte(stageRes.Content[0].Text), &stagePayload)
	if stagePayload["approver_route"] != "ROUTE_FINANCE_MANAGER" || stagePayload["change_id"] == "" {
		t.Fatalf("unexpected stage payload: %+v", stagePayload)
	}

	// 6. Undo + Get workspace.
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      ToolWorkspaceUndo,
		"arguments": map[string]any{"workspace_id": wsID},
	})
	var undoRes ToolCallResult
	_ = json.Unmarshal(env.Result, &undoRes)
	if undoRes.IsError {
		t.Fatalf("workspace undo failed: %+v", undoRes)
	}
	_, env = h.callMCP(t, tok, headers, "tools/call", map[string]any{
		"name":      ToolWorkspaceGet,
		"arguments": map[string]any{"workspace_id": wsID},
	})
	var getRes ToolCallResult
	_ = json.Unmarshal(env.Result, &getRes)
	if getRes.IsError {
		t.Fatalf("workspace get failed: %+v", getRes)
	}
}

func TestPayloadBudget_HugeStringField(t *testing.T) {
	huge := map[string]any{
		"report": strings.Repeat("A", 32*1024),
		"store":  "SH-01",
	}
	res := EnforcePayloadBudget(huge, "ws_huge_1", PayloadBudgetConfig{})
	if !res.Truncated {
		t.Fatalf("expected truncation for 32KB payload")
	}
	b, err := json.Marshal(res.Payload)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if len(b) > DefaultMaxPayloadBytes {
		t.Fatalf("budgeted JSON exceeded 16KB: %d bytes", len(b))
	}
	if res.Payload["workspace_id"] != "ws_huge_1" {
		t.Fatalf("expected workspace_id ws_huge_1, got %+v", res.Payload)
	}
}

