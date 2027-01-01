package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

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

func TestHandleBindIMUser_SignedBindCodeAndAntiHijack(t *testing.T) {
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

	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	bindingStore := channels.NewMemoryIMUserBindingStore()
	challengeStore := channels.NewMemoryIMBindChallengeStore()
	signer := channels.NewBindCodeSigner([]byte("0123456789abcdef0123456789abcdef"), 5*time.Minute, func() time.Time { return now })

	srv, err := NewServer(ServerConfig{
		Store:            st,
		Assistant:        asst,
		IMBindings:       bindingStore,
		IMBindChallenges: challengeStore,
		IMBindSigner:     signer,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. Unauthenticated request must return 401
	unauthResp, err := http.Post(ts.URL+"/api/v1/channels/bind", "application/json", bytes.NewBufferString(`{"bind_code":"abc"}`))
	if err != nil {
		t.Fatalf("unauth POST: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated bind, got %d", unauthResp.StatusCode)
	}

	// 2. Log in as emp_zhao
	jarA, _ := cookiejar.New(nil)
	clientA := &http.Client{Jar: jarA}
	loginResp, _ := clientA.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"user_id":"emp_zhao","display_name":"赵运营","tenant_id":"ten_east","role":"member"}`))
	loginResp.Body.Close()

	// 3. Reject legacy plaintext external_user_id without signed bind_code
	plainResp, _ := clientA.Post(ts.URL+"/api/v1/im/bindings", "application/json", bytes.NewBufferString(`{"channel_type":"wecom_ws","external_user_id":"wx_ext_42"}`))
	plainResp.Body.Close()
	if plainResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting plaintext external_user_id without bind_code, got %d", plainResp.StatusCode)
	}

	// 4. Reject tampered bind_code
	tamperedResp, _ := clientA.Post(ts.URL+"/api/v1/channels/bind", "application/json", bytes.NewBufferString(`{"bind_code":"tampered.signature"}`))
	tamperedResp.Body.Close()
	if tamperedResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting tampered bind_code, got %d", tamperedResp.StatusCode)
	}

	// 5. Issue valid 5-min HMAC-signed bind_code and consume on /api/v1/channels/bind
	code1, err := signer.Issue(context.Background(), challengeStore, store.IMChannelWeComWS, "wx_ext_42", "ten_east")
	if err != nil {
		t.Fatalf("Issue bind_code: %v", err)
	}
	okBody, _ := json.Marshal(map[string]string{"bind_code": code1})
	okResp, err := clientA.Post(ts.URL+"/api/v1/channels/bind", "application/json", bytes.NewReader(okBody))
	if err != nil {
		t.Fatalf("valid bind POST: %v", err)
	}
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid bind_code, got %d", okResp.StatusCode)
	}
	var out struct {
		OK      bool                   `json:"ok"`
		Binding channels.IMUserBinding `json:"binding"`
	}
	_ = json.NewDecoder(okResp.Body).Decode(&out)
	if !out.OK || out.Binding.FDEUserID != "emp_zhao" || out.Binding.ExternalUserID != "wx_ext_42" || out.Binding.ChannelType != store.IMChannelWeComWS {
		t.Fatalf("unexpected bind response: %+v", out)
	}

	// 6. Replay of consumed bind_code MUST fail with 400
	replayResp, _ := clientA.Post(ts.URL+"/api/v1/channels/bind", "application/json", bytes.NewReader(okBody))
	replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting replayed bind_code, got %d", replayResp.StatusCode)
	}

	// 7. Attacker emp_mallory with a fresh code for wx_ext_42 CANNOT overwrite emp_zhao's binding (409 Conflict!)
	jarB, _ := cookiejar.New(nil)
	clientB := &http.Client{Jar: jarB}
	loginB, _ := clientB.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewBufferString(`{"user_id":"emp_mallory","display_name":"Mallory","tenant_id":"ten_east","role":"member"}`))
	loginB.Body.Close()

	code2, err := signer.Issue(context.Background(), challengeStore, store.IMChannelWeComWS, "wx_ext_42", "ten_east")
	if err != nil {
		t.Fatalf("Issue bind_code #2: %v", err)
	}
	hijackBody, _ := json.Marshal(map[string]string{"bind_code": code2})
	hijackResp, _ := clientB.Post(ts.URL+"/api/v1/channels/bind", "application/json", bytes.NewReader(hijackBody))
	hijackResp.Body.Close()
	if hijackResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict refusing overwrite of another user's IM binding, got %d", hijackResp.StatusCode)
	}

	// Verify emp_zhao still owns wx_ext_42
	persisted, found, err := bindingStore.GetBinding(context.Background(), store.IMChannelWeComWS, "wx_ext_42")
	if err != nil || !found || persisted.FDEUserID != "emp_zhao" {
		t.Fatalf("expected emp_zhao binding intact, got found=%v err=%v binding=%+v", found, err, persisted)
	}

	// 8. Expired bind_code (>5 minutes) MUST fail with 400
	codeExp, err := signer.Issue(context.Background(), challengeStore, store.IMChannelWeComWS, "wx_ext_99", "ten_east")
	if err != nil {
		t.Fatalf("Issue expiring bind_code: %v", err)
	}
	now = now.Add(6 * time.Minute)
	expBody, _ := json.Marshal(map[string]string{"bind_code": codeExp})
	expResp, _ := clientA.Post(ts.URL+"/api/v1/channels/bind", "application/json", bytes.NewReader(expBody))
	expResp.Body.Close()
	if expResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting expired bind_code, got %d", expResp.StatusCode)
	}
}
