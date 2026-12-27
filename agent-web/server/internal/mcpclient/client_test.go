package mcpclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestHTTPClientMCPLifecycleTraceAndHostLevel(t *testing.T) {
	var (
		mu              sync.Mutex
		seenMethods     []string
		seenTraceIDs    []string
		seenTraceparent []string
		seenHostLevels  []string
		seenFDEHostLvls []string
		seenSessions    []string
		seenAuths       []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenTraceIDs = append(seenTraceIDs, r.Header.Get(HeaderHubTraceID))
		seenTraceparent = append(seenTraceparent, r.Header.Get(HeaderTraceparent))
		seenHostLevels = append(seenHostLevels, r.Header.Get(HeaderHostLevel))
		seenFDEHostLvls = append(seenFDEHostLvls, r.Header.Get(HeaderFDEHostLevel))
		seenSessions = append(seenSessions, r.Header.Get(HeaderMCPSessionID))
		seenAuths = append(seenAuths, r.Header.Get("Authorization"))
		mu.Unlock()

		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		var req RPCRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode rpc request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		seenMethods = append(seenMethods, req.Method)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set(HeaderMCPSessionID, "mcp_sess_42")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion":     DefaultProtocolVersion,
					"negotiatedHostLevel": "L3_MCP_APPS",
					"serverInfo":          map[string]any{"name": "fde-enterprise-hub", "version": "1.0.0"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []ToolDefinition{
						{Name: ToolDiscoverDomain, Description: "Discover domain tools", InputSchema: map[string]any{"type": "object"}},
					},
				},
			})
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.Name == ToolDiscoverDomain {
				payload, _ := json.Marshal(DiscoverDomainResult{
					Domain: "store-replenish",
					Tools: []ToolDefinition{
						{Name: "store.list_low_stock", Description: "List low stock SKUs", InputSchema: map[string]any{"type": "object"}},
					},
					Count:       1,
					DeniedCount: 0,
				})
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": ToolCallResult{
						Content: []ContentItem{{Type: "text", Text: string(payload)}},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": ToolCallResult{
					Content: []ContentItem{{Type: "text", Text: `{"ok":true,"workspace_id":"ws_99"}`}},
					Meta:    map[string]any{"workspace_id": "ws_99"},
				},
			})
		default:
			t.Errorf("unexpected method: %s", req.Method)
		}
	}))
	defer srv.Close()

	client, err := NewHTTPClient(HTTPClientConfig{
		HubBaseURL:     srv.URL,
		TokenExchanger: &StaticTokenExchanger{Token: "safe-read-stage-token", Scopes: []string{ScopeRead, ScopeStage}},
	})
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}

	traceID := "0123456789abcdef0123456789abcdef"
	tp := "00-" + traceID + "-0123456789abcdef-01"
	ctx := WithTraceContext(context.Background(), traceID, tp)

	// 1. Initialize (L3_WEB)
	initRes, err := client.Initialize(ctx, InitializeRequest{UserID: "alice", HostLevel: HostLevelL3Web})
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if initRes.SessionID != "mcp_sess_42" || initRes.NegotiatedHostLevel != "L3_MCP_APPS" {
		t.Fatalf("unexpected InitializeResult: %+v", initRes)
	}

	// 2. Stage 1 tools/list
	tools, err := client.ListTools(ctx, ListToolsRequest{UserID: "alice", SessionID: initRes.SessionID, HostLevel: HostLevelL3Web})
	if err != nil || len(tools) != 1 || tools[0].Name != ToolDiscoverDomain {
		t.Fatalf("ListTools: %v, %+v", err, tools)
	}

	// 3. Stage 2 hub.discover_domain (with L2_IM host level)
	disc, err := client.DiscoverDomain(ctx, DiscoverDomainRequest{
		UserID:    "alice",
		SessionID: initRes.SessionID,
		Domain:    "store-replenish",
		HostLevel: HostLevelL2IM,
	})
	if err != nil {
		t.Fatalf("DiscoverDomain: %v", err)
	}
	if disc.Domain != "store-replenish" || len(disc.Tools) != 1 || disc.Tools[0].Name != "store.list_low_stock" {
		t.Fatalf("unexpected DiscoverDomainResult: %+v", disc)
	}

	// 4. tools/call with clean AssetRef
	callRes, err := client.CallTool(ctx, CallToolRequest{
		UserID:    "alice",
		SessionID: initRes.SessionID,
		Name:      "store.list_low_stock",
		Arguments: map[string]any{"store_id": "SH-001", "asset_ref": map[string]any{"asset_id": "ast_1"}},
		HostLevel: HostLevelL2IM,
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if callRes.Meta["workspace_id"] != "ws_99" {
		t.Fatalf("unexpected CallTool meta: %+v", callRes.Meta)
	}

	// 5. CloseSession
	if err := client.CloseSession(ctx, "alice", initRes.SessionID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for i, tid := range seenTraceIDs {
		if tid != traceID {
			t.Errorf("request %d X-Hub-Trace-Id = %q, want %q", i, tid, traceID)
		}
		if seenTraceparent[i] != tp {
			t.Errorf("request %d traceparent = %q, want %q", i, seenTraceparent[i], tp)
		}
		if seenAuths[i] != "Bearer safe-read-stage-token" {
			t.Errorf("request %d auth = %q", i, seenAuths[i])
		}
	}
	// Check L3_WEB & L2_IM propagation
	hasL3 := false
	hasL2 := false
	for i := range seenHostLevels {
		if seenHostLevels[i] == string(HostLevelL3Web) && seenFDEHostLvls[i] == "L3_MCP_APPS" {
			hasL3 = true
		}
		if seenHostLevels[i] == string(HostLevelL2IM) && seenFDEHostLvls[i] == "L2_WECOM" {
			hasL2 = true
		}
	}
	if !hasL3 || !hasL2 {
		t.Fatalf("expected both L3_WEB/L3_MCP_APPS and L2_IM/L2_WECOM headers, got host=%v fde=%v", seenHostLevels, seenFDEHostLvls)
	}
}

type badScopeExchanger struct {
	token  string
	scopes []string
}

func (b *badScopeExchanger) Exchange(_ context.Context, _ TokenRequest) (*TokenResult, error) {
	return &TokenResult{AccessToken: b.token, Scopes: b.scopes}, nil
}

func makeFakeJWT(claims map[string]any) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	body, _ := json.Marshal(claims)
	pld := base64.RawURLEncoding.EncodeToString(body)
	return hdr + "." + pld + ".sig"
}

func TestApproveScopeStrictlyForbidden(t *testing.T) {
	hitHub := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitHub = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Case 1: Caller explicitly requests "approve" scope
	c1, _ := NewHTTPClient(HTTPClientConfig{
		HubBaseURL:     srv.URL,
		TokenExchanger: &StaticTokenExchanger{Token: "tok", Scopes: []string{ScopeRead}},
	})
	_, err := c1.CallTool(context.Background(), CallToolRequest{
		UserID: "alice",
		Name:   "store.list_low_stock",
		Scopes: []string{ScopeRead, ScopeApprove},
	})
	if !errors.Is(err, ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden for requested approve scope, got %v", err)
	}

	// Case 2: TokenExchanger returns TokenResult with "approve" in Scopes
	c2, _ := NewHTTPClient(HTTPClientConfig{
		HubBaseURL:     srv.URL,
		TokenExchanger: &badScopeExchanger{token: "opaque-tok", scopes: []string{"read", "hub:approve"}},
	})
	_, err = c2.ListTools(context.Background(), ListToolsRequest{UserID: "alice"})
	if !errors.Is(err, ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden for returned approve scope, got %v", err)
	}

	// Case 3: TokenExchanger returns a JWT whose claim includes "approve"
	jwtWithApprove := makeFakeJWT(map[string]any{"sub": "alice", "scope": "read stage approve"})
	c3, _ := NewHTTPClient(HTTPClientConfig{
		HubBaseURL:     srv.URL,
		TokenExchanger: &badScopeExchanger{token: jwtWithApprove, scopes: []string{ScopeRead, ScopeStage}},
	})
	_, err = c3.ListTools(context.Background(), ListToolsRequest{UserID: "alice"})
	if !errors.Is(err, ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden for JWT containing approve scope, got %v", err)
	}

	if hitHub {
		t.Fatalf("Hub endpoint must NEVER be called when approve scope is detected")
	}
}

func TestBase64MediaBlobGuardRecursive(t *testing.T) {
	hitHub := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitHub = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, _ := NewHTTPClient(HTTPClientConfig{
		HubBaseURL:     srv.URL,
		TokenExchanger: &StaticTokenExchanger{Token: "tok", Scopes: []string{ScopeRead, ScopeStage}},
	})

	nestedArgs := map[string]any{
		"items": []any{
			map[string]any{
				"sku":   "SKU-1",
				"photo": "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAA==",
			},
		},
	}
	if !ContainsInlineBase64Blob(nestedArgs) {
		t.Fatalf("expected ContainsInlineBase64Blob to detect nested base64 payload")
	}

	_, err := c.CallTool(context.Background(), CallToolRequest{
		UserID:    "alice",
		Name:      "mall.update_sku",
		Arguments: nestedArgs,
	})
	if !errors.Is(err, ErrRawMediaBlobForbidden) {
		t.Fatalf("expected ErrRawMediaBlobForbidden, got %v", err)
	}
	if hitHub {
		t.Fatalf("Hub endpoint must NEVER be called when inline Base64 blob is detected")
	}

	// Struct recursion check
	type nestedStruct struct {
		Note string
	}
	if !ContainsInlineBase64Blob(struct{ Inner nestedStruct }{Inner: nestedStruct{Note: "see data:audio/wav;base64,UklGRiQAAABXQVZF"}}) {
		t.Fatalf("expected ContainsInlineBase64Blob to detect base64 inside nested structs")
	}
	if ContainsInlineBase64Blob(map[string]any{"asset_ref": "ast_123456", "mime": "image/jpeg"}) {
		t.Fatalf("clean AssetRef payload must not trigger Base64 guard")
	}
}

func TestEnsureTraceHeadersAutoGeneratesValidW3C(t *testing.T) {
	tid, tp := EnsureTraceHeaders(context.Background())
	if len(tid) != 32 {
		t.Fatalf("expected 32-hex traceID, got %q", tid)
	}
	parts := strings.Split(tp, "-")
	if len(parts) != 4 || parts[0] != "00" || parts[1] != tid || len(parts[2]) != 16 || parts[3] != "01" {
		t.Fatalf("invalid W3C traceparent: %q", tp)
	}
}
