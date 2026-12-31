package channels

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type stubBizRuntimeClient struct {
	packs       []bizsession.AccessiblePackItem
	caps        *bizsession.CapabilitiesView
	openDraft   *bizsession.DraftView
	confirmView *bizsession.ConfirmView
}

func (s *stubBizRuntimeClient) ListPacks(_ context.Context, _ string) ([]bizsession.AccessiblePackItem, error) {
	return s.packs, nil
}
func (s *stubBizRuntimeClient) GetOAuthStatus(_ context.Context, _, _ string) (*bizsession.OAuthStatus, error) {
	return &bizsession.OAuthStatus{Connected: true}, nil
}
func (s *stubBizRuntimeClient) StartOAuth(_ context.Context, _, _, _ string) (*bizsession.OAuthStartResult, error) {
	return &bizsession.OAuthStartResult{AuthorizeURL: "https://idp.example/auth"}, nil
}
func (s *stubBizRuntimeClient) ExchangeOAuth(_ context.Context, _, _ string, _ bizsession.OAuthExchangeRequest) (*bizsession.OAuthStatus, error) {
	return &bizsession.OAuthStatus{Connected: true}, nil
}
func (s *stubBizRuntimeClient) DisconnectOAuth(_ context.Context, _, _ string) error { return nil }
func (s *stubBizRuntimeClient) GetCapabilities(_ context.Context, _, _ string) (*bizsession.CapabilitiesView, error) {
	return s.caps, nil
}
func (s *stubBizRuntimeClient) RunReadOperation(_ context.Context, _, _, _ string, _ map[string]any, _ map[string]string) (*bizsession.ReadResultView, error) {
	return &bizsession.ReadResultView{Status: "ok", Data: map[string]any{"count": 3}}, nil
}
func (s *stubBizRuntimeClient) OpenDraft(_ context.Context, _, _ string, _ bizsession.OpenDraftRequest) (*bizsession.DraftView, error) {
	return s.openDraft, nil
}
func (s *stubBizRuntimeClient) PatchDraft(_ context.Context, _, _, _ string, _ bizsession.PatchDraftRequest) (*bizsession.DraftView, error) {
	return s.openDraft, nil
}
func (s *stubBizRuntimeClient) RequestConfirmation(_ context.Context, _, _, _ string) (*bizsession.ConfirmView, error) {
	return s.confirmView, nil
}
func (s *stubBizRuntimeClient) ConfirmAndExecute(_ context.Context, _, _, _, _ string) (*bizsession.ExecuteView, error) {
	return nil, bizsession.ErrForbidden
}

func TestBizBridgeRoutesIMMessageToV2SessionAndH5DeepLink(t *testing.T) {
	stub := &stubBizRuntimeClient{
		packs: []bizsession.AccessiblePackItem{{PackID: "mall-pack", Title: "Mall Pack"}},
		caps: &bizsession.CapabilitiesView{
			PackID: "mall-pack", Version: "1.0.0", Slot: "stable",
			Operations: []bizsession.OperationSummary{
				{ID: "product.create", Aspect: "basic", Title: "创建商品", IsWrite: true},
			},
		},
		openDraft: &bizsession.DraftView{
			DraftID: "drf_1", PackID: "mall-pack", Revision: 1,
			Draft: bizsession.SessionPlanDraft{
				ID: "drf_1", Status: "editing",
				Sections: []bizsession.DraftSection{
					{Aspect: "basic", OpID: "product.create", Title: "基础信息", Missing: []string{"name"}},
				},
			},
			A2UIForm: &bizsession.A2UIForm{
				DraftID: "drf_1", Revision: 1,
				Sections: []bizsession.A2UISection{
					{
						Aspect: "basic", OpID: "product.create", Title: "基础信息", Missing: []string{"name"},
						Fields: []bizsession.A2UIField{{Name: "name", Label: "商品名称", Type: "string", Required: true}},
					},
				},
			},
		},
		confirmView: &bizsession.ConfirmView{
			DraftID: "drf_1",
			Confirm: &bizsession.ConfirmMessage{
				ConfirmToken: "tok_safe",
				SummaryTitle: "确认创建商品",
				Rows:         []bizsession.DiffRow{{Label: "商品名称", Before: "", After: "鲜奶"}},
			},
		},
	}

	orch := bizsession.NewOrchestratorWithRepo(stub, nil, bizsession.NewMemorySessionRepo(), time.Now)
	bridge := NewBizBridge(BizBridgeConfig{
		Orchestrator: orch,
		Client:       stub,
		H5BaseURL:    "https://fde.example.com/h5",
		ResolveCaller: func(_ context.Context, imUserID string) (*bizsession.CallerIdentity, error) {
			return &bizsession.CallerIdentity{UserID: imUserID, TenantID: "t1", HubToken: "hub_jwt"}, nil
		},
	})

	// 1. Inbound IM message creates v2 session and returns /h5/?session_id=... deep-link
	mgr := NewManager(ManagerConfig{
		BizBridge: bridge,
		H5BaseURL: "https://fde.example.com/h5",
	})
	res, err := mgr.SendTestMessage(context.Background(), TestMessageRequest{
		ChannelType: store.IMChannelWeComWS,
		UserID:      "emp_wecom_1",
		Text:        "帮我创建商品",
	})
	if err != nil {
		t.Fatalf("SendTestMessage via BizBridge failed: %v", err)
	}
	if res.SessionID == "" {
		t.Fatalf("expected v2 SessionID to be populated")
	}
	if !strings.HasPrefix(res.H5URL, "https://fde.example.com/h5/?session_id="+res.SessionID) {
		t.Fatalf("unexpected H5URL %q", res.H5URL)
	}
	if !strings.Contains(res.OutboundText, res.H5URL) {
		t.Fatalf("expected OutboundText to contain H5 deep-link %q, got %q", res.H5URL, res.OutboundText)
	}

	// 2. Subsequent IM message reuses the exact same v2 session
	res2, err := mgr.SendTestMessage(context.Background(), TestMessageRequest{
		ChannelType: store.IMChannelWeComWS,
		UserID:      "emp_wecom_1",
		Text:        "确认",
	})
	if err != nil {
		t.Fatalf("second IM turn failed: %v", err)
	}
	if res2.SessionID != res.SessionID {
		t.Fatalf("expected same session %q reused, got %q", res.SessionID, res2.SessionID)
	}
}
