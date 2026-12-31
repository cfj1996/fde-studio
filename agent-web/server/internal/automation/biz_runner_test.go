package automation

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type bizRunnerStubClient struct {
	packs         []bizsession.AccessiblePackItem
	caps          *bizsession.CapabilitiesView
	readResult    *bizsession.ReadResultView
	readCalls     atomic.Int32
	lastReadOpID  string
	writeAttempts atomic.Int32
}

func (s *bizRunnerStubClient) ListPacks(_ context.Context, _ string) ([]bizsession.AccessiblePackItem, error) {
	return s.packs, nil
}
func (s *bizRunnerStubClient) GetOAuthStatus(_ context.Context, _, _ string) (*bizsession.OAuthStatus, error) {
	return &bizsession.OAuthStatus{Connected: true}, nil
}
func (s *bizRunnerStubClient) StartOAuth(_ context.Context, _, _, _ string) (*bizsession.OAuthStartResult, error) {
	return &bizsession.OAuthStartResult{}, nil
}
func (s *bizRunnerStubClient) ExchangeOAuth(_ context.Context, _, _ string, _ bizsession.OAuthExchangeRequest) (*bizsession.OAuthStatus, error) {
	return &bizsession.OAuthStatus{Connected: true}, nil
}
func (s *bizRunnerStubClient) DisconnectOAuth(_ context.Context, _, _ string) error { return nil }
func (s *bizRunnerStubClient) GetCapabilities(_ context.Context, _, _ string) (*bizsession.CapabilitiesView, error) {
	return s.caps, nil
}
func (s *bizRunnerStubClient) RunReadOperation(_ context.Context, _, _, opID string, _ map[string]any, _ map[string]string) (*bizsession.ReadResultView, error) {
	s.readCalls.Add(1)
	s.lastReadOpID = opID
	return s.readResult, nil
}
func (s *bizRunnerStubClient) OpenDraft(_ context.Context, _, _ string, _ bizsession.OpenDraftRequest) (*bizsession.DraftView, error) {
	s.writeAttempts.Add(1)
	return nil, errors.New("write draft forbidden in BizAutomationRunner")
}
func (s *bizRunnerStubClient) PatchDraft(_ context.Context, _, _, _ string, _ bizsession.PatchDraftRequest) (*bizsession.DraftView, error) {
	s.writeAttempts.Add(1)
	return nil, errors.New("patch draft forbidden in BizAutomationRunner")
}
func (s *bizRunnerStubClient) RequestConfirmation(_ context.Context, _, _, _ string) (*bizsession.ConfirmView, error) {
	s.writeAttempts.Add(1)
	return nil, errors.New("confirm forbidden in BizAutomationRunner")
}
func (s *bizRunnerStubClient) ConfirmAndExecute(_ context.Context, _, _, _, _ string) (*bizsession.ExecuteView, error) {
	s.writeAttempts.Add(1)
	return nil, errors.New("execute forbidden in BizAutomationRunner")
}

func TestBizAutomationRunner_ReadOnlyExecutionAndH5DeepLink(t *testing.T) {
	stub := &bizRunnerStubClient{
		packs: []bizsession.AccessiblePackItem{{PackID: "mall-pack", Title: "Mall Pack"}},
		caps: &bizsession.CapabilitiesView{
			PackID: "mall-pack", Version: "0.2.0", Slot: "stable",
			Operations: []bizsession.OperationSummary{
				{ID: "product.create", Title: "创建商品", IsWrite: true, Effect: "write"},
				{ID: "product.list_low_stock", Title: "低库存查询", ReadOnly: true, Effect: "read"},
			},
		},
		readResult: &bizsession.ReadResultView{
			PackID: "mall-pack",
			OpID:   "product.list_low_stock",
			Status: "ok",
			Data:   []any{map[string]any{"sku": "SKU-001", "stock": 2}, map[string]any{"sku": "SKU-002", "stock": 1}},
		},
	}
	repo := bizsession.NewMemorySessionRepo()
	orch := bizsession.NewOrchestratorWithRepo(stub, nil, repo, time.Now)
	fallback := &stubRunner{res: &ExecutionResult{HasFindings: true, Summary: "fallback used"}}

	runner := &BizAutomationRunner{
		Orchestrator: orch,
		Client:       stub,
		H5BaseURL:    "https://fde.example.com/h5",
		ResolveCaller: func(_ context.Context, userID string) (*bizsession.CallerIdentity, error) {
			return &bizsession.CallerIdentity{UserID: userID, TenantID: "ten_prod", HubToken: "jwt_emp"}, nil
		},
		Fallback: fallback,
	}

	auto := &store.Automation{
		ID:     "auto_v2_1",
		UserID: "emp_zhao",
		Name:   "每日低库存巡检",
		Domain: "mall-pack",
		Prompt: "创建商品并巡检低库存 SKU", // even with write words in prompt, strictly zero writes!
	}
	res, err := runner.Execute(context.Background(), auto, mcpclient.DefaultScopes())
	if err != nil {
		t.Fatalf("BizAutomationRunner.Execute: %v", err)
	}
	if stub.writeAttempts.Load() != 0 {
		t.Fatalf("expected ZERO write/draft attempts, got %d", stub.writeAttempts.Load())
	}
	if stub.readCalls.Load() != 1 || stub.lastReadOpID != "product.list_low_stock" {
		t.Fatalf("expected single read call to product.list_low_stock, got calls=%d op=%q", stub.readCalls.Load(), stub.lastReadOpID)
	}
	if atomic.LoadInt32(&fallback.calls) != 0 {
		t.Fatalf("expected fallback not to be called when v2 pack matched")
	}
	if !res.HasFindings || res.FindingsCount != 2 {
		t.Fatalf("expected 2 findings, got %+v", res)
	}
	wantPrefix := "https://fde.example.com/h5/?session_id="
	if !strings.HasPrefix(res.DeepLink, wantPrefix) {
		t.Fatalf("expected DeepLink with prefix %q, got %q", wantPrefix, res.DeepLink)
	}
	if !strings.Contains(res.Summary, res.DeepLink) {
		t.Fatalf("expected Summary to include H5 deep-link %q, got %q", res.DeepLink, res.Summary)
	}

	// Verify the session was persisted and can be loaded via /h5/?session_id=<id>
	if _, err := repo.Load(context.Background(), res.WorkspaceID); err != nil {
		t.Fatalf("expected v2 session %q persisted in repo: %v", res.WorkspaceID, err)
	}
}

func TestBizAutomationRunner_SilentFallbackAndScopeRejection(t *testing.T) {
	stub := &bizRunnerStubClient{
		packs: []bizsession.AccessiblePackItem{{PackID: "mall-pack", Title: "Mall Pack"}},
		caps: &bizsession.CapabilitiesView{
			PackID: "mall-pack", Version: "0.2.0",
			Operations: []bizsession.OperationSummary{{ID: "product.check", ReadOnly: true}},
		},
		readResult: &bizsession.ReadResultView{Status: "ok", Data: map[string]any{"count": 0}},
	}
	orch := bizsession.NewOrchestratorWithRepo(stub, nil, bizsession.NewMemorySessionRepo(), time.Now)
	fallback := &stubRunner{res: &ExecutionResult{HasFindings: true, Summary: "brain fallback finding"}}
	runner := &BizAutomationRunner{
		Orchestrator: orch,
		Client:       stub,
		H5BaseURL:    "https://fde.example.com/h5",
		Fallback:     fallback,
	}

	// 1. Zero anomalies -> silent
	silentRes, err := runner.Execute(context.Background(), &store.Automation{
		ID: "auto_silent", UserID: "emp_1", Name: "Silent Check", Domain: "mall-pack", Prompt: "巡检",
	}, mcpclient.DefaultScopes())
	if err != nil {
		t.Fatalf("silent execute: %v", err)
	}
	if silentRes.HasFindings {
		t.Fatalf("expected HasFindings=false when count=0, got %+v", silentRes)
	}

	// 2. Non-matching domain falls back to BrainAutomationRunner/Fallback
	fbRes, err := runner.Execute(context.Background(), &store.Automation{
		ID: "auto_legacy", UserID: "emp_1", Name: "Legacy Check", Domain: "legacy-v1-domain", Prompt: "巡检",
	}, mcpclient.DefaultScopes())
	if err != nil {
		t.Fatalf("fallback execute: %v", err)
	}
	if atomic.LoadInt32(&fallback.calls) != 1 || fbRes.Summary != "brain fallback finding" {
		t.Fatalf("expected fallback execution, calls=%d res=%+v", atomic.LoadInt32(&fallback.calls), fbRes)
	}

	// 3. Forbidden approve scope rejected before touching Hub or fallback
	if _, err := runner.Execute(context.Background(), &store.Automation{
		ID: "auto_bad", UserID: "emp_1", Name: "Bad Scope", Domain: "mall-pack", Prompt: "巡检",
	}, []string{"read", "approve"}); !errors.Is(err, mcpclient.ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden for approve scope, got %v", err)
	}
}
