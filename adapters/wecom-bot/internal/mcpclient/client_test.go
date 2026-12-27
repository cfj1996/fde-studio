package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTokenExchanger_EnforcesReadStageScopeCap(t *testing.T) {
	// Attempting to configure approve scope must fail immediately.
	_, err := NewTokenExchanger(TokenExchangeConfig{
		TokenEndpoint: "http://idp.local/token",
		Scopes:        []string{"read", "stage", "approve"},
	})
	if !errors.Is(err, ErrForbiddenScope) {
		t.Fatalf("expected ErrForbiddenScope when configuring approve scope, got %v", err)
	}

	// If a buggy/compromised IdP returns approve scope, client must also reject it.
	badIdP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "jwt-bad",
			"token_type":   "Bearer",
			"expires_in":   300,
			"scope":        "read stage approve",
		})
	}))
	defer badIdP.Close()

	ex, err := NewTokenExchanger(TokenExchangeConfig{
		TokenEndpoint: badIdP.URL,
		Scopes:        []string{"read", "stage"},
		HTTPClient:    badIdP.Client(),
	})
	if err != nil {
		t.Fatalf("NewTokenExchanger failed: %v", err)
	}
	_, err = ex.ExchangeForUser(context.Background(), "u1", "", "trace-1")
	if !errors.Is(err, ErrForbiddenScope) {
		t.Fatalf("expected ErrForbiddenScope when IdP returns approve scope, got %v", err)
	}
}

func TestTokenExchanger_RFC8693AndCaching(t *testing.T) {
	var calls atomic.Int32
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.FormValue("grant_type") != GrantTypeRFC8693 {
			http.Error(w, "wrong grant_type", http.StatusBadRequest)
			return
		}
		if r.FormValue("subject_token") != "wecom-subj-tok" {
			http.Error(w, "wrong subject_token", http.StatusBadRequest)
			return
		}
		if r.FormValue("scope") != "read stage" {
			http.Error(w, "wrong scope", http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Hub-Trace-Id") != "trace-ex-01" {
			http.Error(w, "missing trace header", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "hub-jwt-v1",
			"token_type":   "Bearer",
			"expires_in":   300,
			"scope":        "read stage",
		})
	}))
	defer idp.Close()

	ex, err := NewTokenExchanger(TokenExchangeConfig{
		TokenEndpoint: idp.URL,
		ClientID:      "wecom-adapter",
		ClientSecret:  "secret-1",
		Audience:      "https://hub.corp.internal/mcp",
		Mode:          "rfc8693",
		HTTPClient:    idp.Client(),
	})
	if err != nil {
		t.Fatalf("NewTokenExchanger failed: %v", err)
	}

	tok1, err := ex.ExchangeForUser(context.Background(), "store_mgr", "wecom-subj-tok", "trace-ex-01")
	if err != nil {
		t.Fatalf("ExchangeForUser failed: %v", err)
	}
	tok2, err := ex.ExchangeForUser(context.Background(), "store_mgr", "wecom-subj-tok", "trace-ex-01")
	if err != nil {
		t.Fatalf("cached ExchangeForUser failed: %v", err)
	}
	if tok1.AccessToken != "hub-jwt-v1" || tok2.AccessToken != "hub-jwt-v1" {
		t.Fatalf("unexpected token: %+v / %+v", tok1, tok2)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cached token reuse (1 IdP call), got %d", calls.Load())
	}
}

func TestClient_L2WeComNegotiation_TracePropagation_SSEAndJSON(t *testing.T) {
	var tokenSeq atomic.Int32
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := tokenSeq.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("hub-jwt-%d", n),
			"token_type":   "Bearer",
			"expires_in":   300,
			"scope":        "read stage",
		})
	}))
	defer idp.Close()

	var capturedTier, capturedTrace, capturedTraceparent string
	var unauthOnce atomic.Bool
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		capturedTier = r.Header.Get("X-FDE-Client-Tier")
		capturedTrace = r.Header.Get("X-Hub-Trace-Id")
		capturedTraceparent = r.Header.Get("traceparent")

		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		// Simulate one 401 token expiry on tools/list to verify automatic refresh.
		if req.Method == "tools/list" && unauthOnce.CompareAndSwap(false, true) {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://hub/.well-known/oauth-protected-resource"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("token expired"))
			return
		}

		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "sess-wecom-99")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": MCPProtocolVersion,
					"clientTier":      "L2_WECOM",
					"serverInfo":      map[string]any{"name": "fde-enterprise-hub"},
				},
			})
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "sess-wecom-99" {
				http.Error(w, "missing session id", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "hub.discover_domain", "description": "Hierarchical domain discovery"},
					},
				},
			})
		case "tools/call":
			// Return Streamable HTTP text/event-stream response to test SSE parsing.
			w.Header().Set("Content-Type", "text/event-stream")
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "已创建临期调价草稿工作区 ws_replenish_01"},
					},
					"structuredContent": map[string]any{
						"workspace_id":  "ws_replenish_01",
						"hosted_h5_url": "https://hub.corp.internal/h5/workspace/ws_replenish_01",
						"template_card": map[string]any{
							"title":    "门店补货与临期调价草稿",
							"subtitle": "涉及 3 个临期 SKU，等待店长确认",
						},
					},
				},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
		}
	}))
	defer hub.Close()

	ex, err := NewTokenExchanger(TokenExchangeConfig{
		TokenEndpoint: idp.URL,
		Mode:          "trusted_userid",
		HTTPClient:    idp.Client(),
	})
	if err != nil {
		t.Fatalf("NewTokenExchanger failed: %v", err)
	}

	client, err := NewClient(ClientConfig{
		HubMCPEndpoint: hub.URL + "/mcp",
		Tokens:         ex,
		HTTPClient:     hub.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	traceID := "abcdef0123456789abcdef0123456789"
	initRes, err := client.Initialize(context.Background(), "store_mgr_01", traceID)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if initRes.ClientTier != "L2_WECOM" || initRes.SessionID != "sess-wecom-99" {
		t.Fatalf("unexpected initialize result: %+v", initRes)
	}
	if capturedTier != "L2_WECOM" || capturedTrace != traceID || !strings.HasPrefix(capturedTraceparent, "00-"+traceID+"-") {
		t.Fatalf("unexpected headers: tier=%q trace=%q traceparent=%q", capturedTier, capturedTrace, capturedTraceparent)
	}

	tools, err := client.ListTools(context.Background(), "store_mgr_01", traceID)
	if err != nil {
		t.Fatalf("ListTools failed after 401 refresh: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "hub.discover_domain" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	if tokenSeq.Load() != 2 {
		t.Fatalf("expected 401 refresh to exchange a 2nd token, got %d", tokenSeq.Load())
	}

	callRes, err := client.CallTool(context.Background(), "store_mgr_01", "store.open_replenish_draft", map[string]any{
		"store_id": "SH001",
		"asset_ref": map[string]any{
			"asset_id": "ast_r2_9981",
			"mode":     "r2_hub_staging",
		},
	}, traceID)
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if callRes.WorkspaceID != "ws_replenish_01" || !strings.Contains(callRes.HostedH5URL, "ws_replenish_01") {
		t.Fatalf("unexpected tool call result: %+v", callRes)
	}
	if callRes.TemplateCard["title"] != "门店补货与临期调价草稿" {
		t.Fatalf("expected L2_WECOM template card payload, got %+v", callRes.TemplateCard)
	}

	// Base64 image data URI in tool arguments must be rejected client-side (raw string, map[string]string, []string, structs).
	_, err = client.CallTool(context.Background(), "store_mgr_01", "store.open_replenish_draft", map[string]any{
		"photo": "data:image/jpeg;base64,/9j/4AAQSkZJRg==",
	}, traceID)
	if !errors.Is(err, ErrBase64Forbidden) {
		t.Fatalf("expected ErrBase64Forbidden for string, got %v", err)
	}

	_, err = client.CallTool(context.Background(), "store_mgr_01", "store.open_replenish_draft", map[string]any{
		"structured_fields": map[string]string{
			"sku":     "SKU-1",
			"preview": "data:image/png;base64,iVBORw0KGgo=",
		},
	}, traceID)
	if !errors.Is(err, ErrBase64Forbidden) {
		t.Fatalf("expected ErrBase64Forbidden for map[string]string, got %v", err)
	}

	type nestedEvidence struct {
		Items []string `json:"items"`
	}
	_, err = client.CallTool(context.Background(), "store_mgr_01", "store.open_replenish_draft", map[string]any{
		"evidence": nestedEvidence{Items: []string{"ok", "data:image/webp;base64,UklGRh4="}},
	}, traceID)
	if !errors.Is(err, ErrBase64Forbidden) {
		t.Fatalf("expected ErrBase64Forbidden for struct/[]string, got %v", err)
	}
}
