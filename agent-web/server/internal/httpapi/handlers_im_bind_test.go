package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type bindTestMCPStub struct{}

func (b *bindTestMCPStub) Initialize(_ context.Context, _ mcpclient.InitializeRequest) (*mcpclient.InitializeResult, error) {
	return &mcpclient.InitializeResult{SessionID: "s1"}, nil
}
func (b *bindTestMCPStub) ListTools(_ context.Context, _ mcpclient.ListToolsRequest) ([]mcpclient.ToolDefinition, error) {
	return nil, nil
}
func (b *bindTestMCPStub) DiscoverDomain(_ context.Context, req mcpclient.DiscoverDomainRequest) (*mcpclient.DiscoverDomainResult, error) {
	return &mcpclient.DiscoverDomainResult{Domain: req.Domain}, nil
}
func (b *bindTestMCPStub) CallTool(_ context.Context, _ mcpclient.CallToolRequest) (*mcpclient.ToolCallResult, error) {
	return &mcpclient.ToolCallResult{}, nil
}
func (b *bindTestMCPStub) CloseSession(_ context.Context, _, _ string) error { return nil }

func TestHandleBindIMUser_AuthAndPersistence(t *testing.T) {
	st := store.NewInMemoryStore()
	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   &bindTestMCPStub{},
		LLM: brain.NewMockLLMProviderFunc(func(_ context.Context, _ brain.ChatRequest, _ func(brain.StreamDelta)) (*brain.ChatResponse, error) {
			return &brain.ChatResponse{Content: "ok"}, nil
		}),
	})
	if err != nil {
		t.Fatalf("NewAssistant: %v", err)
	}

	bindingStore := channels.NewMemoryIMUserBindingStore()
	srv, err := NewServer(ServerConfig{
		Store:      st,
		Assistant:  asst,
		IMBindings: bindingStore,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. Unauthenticated request must return 401
	unauthResp, err := http.Post(ts.URL+"/api/v1/im/bindings", "application/json", bytes.NewBufferString(`{"channel_type":"wecom_ws","external_user_id":"wx_1"}`))
	if err != nil {
		t.Fatalf("unauth POST: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated bind, got %d", unauthResp.StatusCode)
	}

	// 2. Log in via BFF session cookie
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	loginResp, err := client.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"user_id":"emp_zhao","display_name":"赵运营","tenant_id":"ten_east"}`))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}

	// 3. Reject invalid channel type (webhook)
	badChResp, err := client.Post(ts.URL+"/api/v1/im/bindings", "application/json", bytes.NewBufferString(`{"channel_type":"webhook","external_user_id":"wx_1"}`))
	if err != nil {
		t.Fatalf("bad channel POST: %v", err)
	}
	badChResp.Body.Close()
	if badChResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for webhook channel_type, got %d", badChResp.StatusCode)
	}

	// 4. Reject missing external_user_id
	badArgResp, err := client.Post(ts.URL+"/api/v1/im/bindings", "application/json", bytes.NewBufferString(`{"channel_type":"wecom_ws","external_user_id":""}`))
	if err != nil {
		t.Fatalf("empty ext user POST: %v", err)
	}
	badArgResp.Body.Close()
	if badArgResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty external_user_id, got %d", badArgResp.StatusCode)
	}

	// 5. Valid bind associates (wecom_ws, wx_ext_42) with logged-in SessionUser
	okResp, err := client.Post(ts.URL+"/api/v1/im/bindings", "application/json", bytes.NewBufferString(`{"channel_type":"wecom_ws","external_user_id":"wx_ext_42"}`))
	if err != nil {
		t.Fatalf("valid bind POST: %v", err)
	}
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid bind, got %d", okResp.StatusCode)
	}
	var out struct {
		OK      bool                   `json:"ok"`
		Binding channels.IMUserBinding `json:"binding"`
	}
	if err := json.NewDecoder(okResp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !out.OK || out.Binding.FDEUserID != "emp_zhao" || out.Binding.ExternalUserID != "wx_ext_42" || out.Binding.ChannelType != store.IMChannelWeComWS {
		t.Fatalf("unexpected bind response: %+v", out)
	}

	// Verify persisted in IMUserBindingStore
	persisted, found, err := bindingStore.GetBinding(context.Background(), store.IMChannelWeComWS, "wx_ext_42")
	if err != nil || !found {
		t.Fatalf("expected persisted binding, found=%v err=%v", found, err)
	}
	if persisted.FDEUserID != "emp_zhao" || persisted.DisplayName != "赵运营" {
		t.Fatalf("unexpected persisted binding: %+v", persisted)
	}
}
