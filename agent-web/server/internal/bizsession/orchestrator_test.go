package bizsession

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type fakeRuntimeClient struct {
	mu sync.Mutex

	oauthErr     error
	capabilities *CapabilitiesView
	readResult   *ReadResultView
	draftCounter int
	drafts       map[string]*DraftView
	confirmSeq   int
	usedTokens   map[string]bool
	executeCalls int
	confirmCalls int
	lastOpenReq  OpenDraftRequest
}

func newFakeRuntimeClient() *fakeRuntimeClient {
	return &fakeRuntimeClient{
		capabilities: &CapabilitiesView{
			PackID:         "kp-mall",
			Version:        "0.2.1",
			Slot:           "candidate",
			UpstreamUserID: "mall_emp_1",
			PermissionKeys: []string{"product:create", "price:set", "product:edit"},
			Operations: []OperationSummary{
				{ID: "mall.product.create_basic", Object: "mall.product", Role: "create", Aspect: "basic", Title: "创建商品基本信息", Effect: "create", IsWrite: true},
				{ID: "mall.product.set_level_price", Object: "mall.product", Role: "action", Aspect: "level_price", Title: "配置等级价格", Effect: "action", IsWrite: true},
				{ID: "mall.product.set_tags", Object: "mall.product", Role: "update", Aspect: "tags", Title: "设置商品标签", Effect: "update", IsWrite: true},
				{ID: "mall.product.get_detail", Object: "mall.product", Role: "read", Aspect: "basic", Title: "查询商品详情", Effect: "read", ReadOnly: true},
			},
		},
		drafts:     make(map[string]*DraftView),
		usedTokens: make(map[string]bool),
	}
}

func (f *fakeRuntimeClient) GetOAuthStatus(_ context.Context, _, packID string) (*OAuthStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return &OAuthStatus{PackID: packID, Connected: false, Status: "disconnected"}, nil
	}
	return &OAuthStatus{PackID: packID, Connected: true, Status: "active", UpstreamUserID: "mall_emp_1"}, nil
}

func (f *fakeRuntimeClient) StartOAuth(_ context.Context, _, packID, redirectURI string) (*OAuthStartResult, error) {
	return &OAuthStartResult{
		AuthorizeURL: "https://oauth.example/authorize?pack=" + packID,
		State:        "st_123",
		RedirectURI:  redirectURI,
		ExpiresAt:    "2026-12-31T03:00:00Z",
	}, nil
}

func (f *fakeRuntimeClient) ExchangeOAuth(_ context.Context, _, packID string, _ OAuthExchangeRequest) (*OAuthStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.oauthErr = nil
	return &OAuthStatus{PackID: packID, Connected: true, Status: "active", UpstreamUserID: "mall_emp_1"}, nil
}

func (f *fakeRuntimeClient) DisconnectOAuth(_ context.Context, _, _ string) error { return nil }

func (f *fakeRuntimeClient) GetCapabilities(_ context.Context, _, _ string) (*CapabilitiesView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	cp := *f.capabilities
	cp.Operations = append([]OperationSummary(nil), f.capabilities.Operations...)
	return &cp, nil
}

func (f *fakeRuntimeClient) RunReadOperation(_ context.Context, _, packID, opID string, input map[string]any, _ map[string]string) (*ReadResultView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	if f.readResult != nil {
		if id, ok := input["product_id"].(string); ok && id != "" {
			return &ReadResultView{
				PackID: packID, Version: "0.2.1", OpID: opID, Status: "ready",
				Data: map[string]any{"id": id, "name": "春季风衣（黑色）", "price": "319.00"},
			}, nil
		}
		cp := *f.readResult
		return &cp, nil
	}
	return &ReadResultView{PackID: packID, Version: "0.2.1", OpID: opID, Status: "ready", Data: map[string]any{"id": "prod_888", "name": "春季风衣"}}, nil
}

func (f *fakeRuntimeClient) OpenDraft(_ context.Context, _, packID string, req OpenDraftRequest) (*DraftView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	f.lastOpenReq = req
	f.draftCounter++
	id := fmt.Sprintf("draft_%d", f.draftCounter)

	sections := make([]DraftSection, 0, len(req.OpIDs))
	uiSections := make([]A2UISection, 0, len(req.OpIDs))
	for _, opID := range req.OpIDs {
		sec, uiSec := buildFakeSection(opID, req.Initial, req.ActiveFocus, len(req.OpIDs) > 1)
		sections = append(sections, sec)
		uiSections = append(uiSections, uiSec)
	}
	dv := &DraftView{
		DraftID:     id,
		PackID:      packID,
		PackVersion: "0.2.1",
		Revision:    1,
		Draft: SessionPlanDraft{
			ID:       id,
			PackID:   packID,
			Revision: 1,
			Status:   "editing",
			Sections: sections,
			Ready:    allSectionsReady(sections),
		},
		A2UIForm: &A2UIForm{
			DraftID:          id,
			Revision:         1,
			PreferredSurface: "side_panel",
			SubmitAction:     "finish_draft",
			Sections:         uiSections,
		},
	}
	f.drafts[id] = dv
	return dv, nil
}

func (f *fakeRuntimeClient) PatchDraft(_ context.Context, _, _, draftID string, req PatchDraftRequest) (*DraftView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	dv, ok := f.drafts[draftID]
	if !ok {
		return nil, ErrNotFound
	}
	if req.ExpectedRevision != dv.Revision {
		return nil, &APIError{Status: 409, Code: "draft_revision_conflict", Message: "revision mismatch", Err: ErrDraftRevisionConflict}
	}
	for _, p := range req.Patches {
		for i := range dv.Draft.Sections {
			if dv.Draft.Sections[i].Aspect == p.SectionAspect {
				if dv.Draft.Sections[i].Values == nil {
					dv.Draft.Sections[i].Values = map[string]any{}
				}
				dv.Draft.Sections[i].Values[p.Field] = p.Value
				dv.Draft.Sections[i].Missing = recomputeMissing(dv.Draft.Sections[i])
				if dv.A2UIForm != nil && i < len(dv.A2UIForm.Sections) {
					dv.A2UIForm.Sections[i].Missing = append([]string(nil), dv.Draft.Sections[i].Missing...)
					for j := range dv.A2UIForm.Sections[i].Fields {
						if dv.A2UIForm.Sections[i].Fields[j].Name == p.Field {
							dv.A2UIForm.Sections[i].Fields[j].Value = p.Value
						}
					}
				}
			}
		}
	}
	dv.Revision++
	dv.Draft.Revision = dv.Revision
	dv.Draft.Ready = allSectionsReady(dv.Draft.Sections)
	if dv.A2UIForm != nil {
		dv.A2UIForm.Revision = dv.Revision
	}
	return dv, nil
}

func (f *fakeRuntimeClient) RequestConfirmation(_ context.Context, _, packID, draftID string) (*ConfirmView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	dv, ok := f.drafts[draftID]
	if !ok {
		return nil, ErrNotFound
	}
	f.confirmCalls++
	f.confirmSeq++
	tok := fmt.Sprintf("ctok_%d_rev%d", f.confirmSeq, dv.Revision)
	return &ConfirmView{
		DraftID:     draftID,
		PackID:      packID,
		PackVersion: "0.2.1",
		Confirm: &ConfirmMessage{
			DraftID:       draftID,
			DraftRevision: dv.Revision,
			ConfirmToken:  tok,
			ExpiresAt:     "2026-12-31T02:10:00Z",
			SummaryTitle:  "变更确认",
			HasHighRisk:   true,
			Rows: []DiffRow{
				{SectionAspect: dv.Draft.Sections[0].Aspect, Field: "price", Label: "价格", Before: "未设置/未核实", After: "158.00", HighRisk: true, RiskReason: "价格变动"},
			},
		},
	}, nil
}

func (f *fakeRuntimeClient) ConfirmAndExecute(_ context.Context, _, packID, draftID, confirmToken string) (*ExecuteView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	if f.usedTokens[confirmToken] {
		return nil, &APIError{Status: 409, Code: "confirm_token_replayed", Message: "token already used", Err: ErrConfirmTokenReplayed}
	}
	dv, ok := f.drafts[draftID]
	if !ok {
		return nil, ErrNotFound
	}
	f.usedTokens[confirmToken] = true
	f.executeCalls++

	steps := make([]StepOutcome, 0, len(dv.Draft.Sections))
	for _, s := range dv.Draft.Sections {
		out := map[string]any{"product_id": "prod_new_999"}
		steps = append(steps, StepOutcome{
			Aspect: s.Aspect, OpID: s.OpID, Status: "succeeded", Output: out, ReadbackVerified: true,
		})
	}
	return &ExecuteView{
		DraftID:     draftID,
		PackID:      packID,
		PackVersion: "0.2.1",
		Report: &ExecutionReport{
			DraftID:          draftID,
			Status:           "completed",
			Steps:            steps,
			ReadbackVerified: true,
			Recommendations: []Recommendation{
				{ID: "next_tags", OpID: "mall.product.set_tags", Priority: 1, Reason: "可为新品添加标签"},
			},
		},
	}, nil
}

func buildFakeSection(opID string, initial map[string]map[string]any, focus *FocusItem, multi bool) (DraftSection, A2UISection) {
	switch opID {
	case "mall.product.create_basic":
		vals := map[string]any{}
		for k, v := range initial["basic"] {
			vals[k] = v
		}
		sec := DraftSection{OpID: opID, Aspect: "basic", Title: "基本信息", Values: vals}
		sec.Missing = recomputeMissing(sec)
		ui := A2UISection{
			OpID: opID, Aspect: "basic", Title: "基本信息", PreferredSurface: "side_panel", Missing: sec.Missing,
			Fields: []A2UIField{
				{Name: "name", Label: "商品名称", Type: "string", Widget: "text_input", Required: true, Value: vals["name"]},
				{Name: "price", Label: "商品原价", Type: "decimal", Widget: "decimal_input", Required: true, Value: vals["price"]},
			},
		}
		return sec, ui
	case "mall.product.set_level_price":
		vals := map[string]any{}
		for k, v := range initial["level_price"] {
			vals[k] = v
		}
		var bind map[string]UpstreamRef
		if multi {
			bind = map[string]UpstreamRef{"product_id": {FromAspect: "basic", FromOpID: "mall.product.create_basic", OutputField: "product_id"}}
			vals["product_id"] = "$pending"
		} else if _, ok := vals["product_id"]; !ok && focus != nil {
			vals["product_id"] = focus.Key
		}
		sec := DraftSection{OpID: opID, Aspect: "level_price", Title: "等级价格", Values: vals, UpstreamBind: bind}
		sec.Missing = recomputeMissing(sec)
		ui := A2UISection{
			OpID: opID, Aspect: "level_price", Title: "等级价格", PreferredSurface: "side_panel", Missing: sec.Missing,
			Fields: []A2UIField{
				{Name: "product_id", Label: "商品", Type: "string", Widget: "text_input", Required: true, Hidden: multi, Value: vals["product_id"]},
				{Name: "items", Label: "等级价格明细", Type: "array", Widget: "table_editor", Required: true, Value: vals["items"]},
			},
		}
		return sec, ui
	default:
		vals := map[string]any{}
		if focus != nil {
			vals["product_id"] = focus.Key
		}
		sec := DraftSection{OpID: opID, Aspect: "tags", Title: "商品标签", Values: vals}
		sec.Missing = []string{"tag_ids"}
		ui := A2UISection{
			OpID: opID, Aspect: "tags", Title: "商品标签", PreferredSurface: "inline_card", Missing: sec.Missing,
			Fields: []A2UIField{{Name: "tag_ids", Label: "标签", Type: "array", Widget: "remote_select", Required: true}},
		}
		return sec, ui
	}
}

func recomputeMissing(sec DraftSection) []string {
	var req []string
	switch sec.Aspect {
	case "basic":
		req = []string{"name", "price"}
	case "level_price":
		req = []string{"product_id", "items"}
	case "tags":
		req = []string{"product_id", "tag_ids"}
	}
	var missing []string
	for _, k := range req {
		if _, bound := sec.UpstreamBind[k]; bound {
			continue
		}
		v, ok := sec.Values[k]
		if !ok || v == nil || fmt.Sprint(v) == "" {
			missing = append(missing, k)
		}
	}
	return missing
}

func allSectionsReady(secs []DraftSection) bool {
	for _, s := range secs {
		if len(s.Missing) > 0 {
			return false
		}
	}
	return true
}

func TestOrchestrator_OAuthReconnectPrompt(t *testing.T) {
	hub := newFakeRuntimeClient()
	hub.oauthErr = &APIError{Status: 401, Code: "oauth_reconnect_required", Message: "token expired", Err: ErrOAuthReconnectRequired}
	orch := NewOrchestrator(hub, nil, func() time.Time { return time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC) })
	caller := CallerIdentity{UserID: "emp_a", TenantID: "t1", HubToken: "tok_a"}

	st, err := orch.CreateSession(context.Background(), caller, "kp-mall", false)
	if err != nil {
		t.Fatalf("CreateSession should return state with oauth prompt, got err: %v", err)
	}
	if !st.OAuthRequired {
		t.Fatalf("expected OAuthRequired=true")
	}
	if len(st.Messages) == 0 || st.Messages[len(st.Messages)-1].Kind != KindOAuthPrompt {
		t.Fatalf("expected oauth_prompt message, got %+v", st.Messages)
	}
}

func TestOrchestrator_Scenario1And2_Supersede_RefuseTextConfirm_ExecuteAndRecommend(t *testing.T) {
	hub := newFakeRuntimeClient()
	orch := NewOrchestrator(hub, nil, nil)
	ctx := context.Background()
	caller := CallerIdentity{UserID: "emp_a", TenantID: "t1", HubToken: "tok_a"}

	st, err := orch.CreateSession(ctx, caller, "kp-mall", false)
	if err != nil || st.Slot != "candidate" || st.PackVersion != "0.2.1" {
		t.Fatalf("CreateSession unexpected: %+v, err=%v", st, err)
	}

	// Scenario 2: create product with level price (multi-section A2UI form)
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{
		Content: "创建商品并带等级价格，名称春季防风外套，原价 299",
	})
	if err != nil {
		t.Fatalf("HandleMessage scenario 2 error: %v", err)
	}
	if st.A2UIForm == nil || len(st.A2UIForm.Sections) != 2 {
		t.Fatalf("expected 2-section A2UI form, got %+v", st.A2UIForm)
	}
	if st.ActiveDraftRevision != 1 {
		t.Fatalf("expected rev 1, got %d", st.ActiveDraftRevision)
	}

	// Form PatchDraft (rev 1 -> 2)
	st, err = orch.PatchDraft(ctx, caller, st.SessionID, 1, "level_price", map[string]any{
		"items": []map[string]any{{"sku_id": "default", "level": "vip", "price": "199.00"}},
	})
	if err != nil || st.ActiveDraftRevision != 2 {
		t.Fatalf("PatchDraft failed: rev=%d err=%v", st.ActiveDraftRevision, err)
	}

	// Chat dictation syncs same draft (rev 2 -> 3)
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{Content: "把黑卡价改成 158"})
	if err != nil || st.ActiveDraftRevision != 3 {
		t.Fatalf("dictation patch failed: rev=%d err=%v", st.ActiveDraftRevision, err)
	}

	// FinishDraft ONLY creates confirm_diff card, NEVER writes upstream!
	st, err = orch.FinishDraft(ctx, caller, st.SessionID)
	if err != nil {
		t.Fatalf("FinishDraft error: %v", err)
	}
	if hub.executeCalls != 0 {
		t.Fatalf("FinishDraft MUST NOT call execute, got %d", hub.executeCalls)
	}
	confirmMsg1 := st.Messages[len(st.Messages)-1]
	if confirmMsg1.Kind != KindConfirmDiff || confirmMsg1.Confirm == nil || confirmMsg1.Confirm.ConfirmToken == "" {
		t.Fatalf("expected confirm_diff message, got %+v", confirmMsg1)
	}
	firstToken := confirmMsg1.Confirm.ConfirmToken

	// A4: typing "确认" in chat MUST be refused and NEVER execute
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{Content: "确认"})
	if err != nil {
		t.Fatalf("text confirm refusal error: %v", err)
	}
	if hub.executeCalls != 0 {
		t.Fatalf("text confirm MUST NEVER execute write, got %d", hub.executeCalls)
	}

	// A4: editing draft immediately supersedes earlier confirm_diff card
	st, err = orch.PatchDraft(ctx, caller, st.SessionID, 3, "basic", map[string]any{"price": "269.00"})
	if err != nil || st.ActiveDraftRevision != 4 {
		t.Fatalf("PatchDraft after confirm failed: %v", err)
	}
	foundSuperseded := false
	for _, m := range st.Messages {
		if m.Kind == KindConfirmDiff && m.Confirm != nil && m.Confirm.ConfirmToken == firstToken {
			foundSuperseded = m.ConfirmSuperseded
		}
	}
	if !foundSuperseded {
		t.Fatalf("expected first confirm_diff card to be marked confirm_superseded=true")
	}
	// Using superseded token is rejected
	if _, err := orch.ConfirmExecute(ctx, caller, st.SessionID, firstToken); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for superseded token, got %v", err)
	}

	// Re-finish draft and execute with latest confirm_token
	st, err = orch.FinishDraft(ctx, caller, st.SessionID)
	if err != nil {
		t.Fatalf("second FinishDraft error: %v", err)
	}
	latestToken := st.Messages[len(st.Messages)-1].Confirm.ConfirmToken

	st, err = orch.ConfirmExecute(ctx, caller, st.SessionID, latestToken)
	if err != nil {
		t.Fatalf("ConfirmExecute error: %v", err)
	}
	if hub.executeCalls != 1 {
		t.Fatalf("expected 1 execute call, got %d", hub.executeCalls)
	}
	if st.ActiveDraftID != "" || st.A2UIForm != nil {
		t.Fatalf("expected active draft cleared after execute, got id=%q form=%v", st.ActiveDraftID, st.A2UIForm)
	}
	lastMsg := st.Messages[len(st.Messages)-1]
	if lastMsg.Kind != KindExecutionReport || lastMsg.ExecutionReport == nil || !lastMsg.ExecutionReport.ReadbackVerified || len(lastMsg.ExecutionReport.Recommendations) != 1 {
		t.Fatalf("expected execution_report with readback & recommendations, got %+v", lastMsg)
	}

	// Trigger recommended next step chip inherits focus product_id
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{TriggerOpID: "mall.product.set_tags"})
	if err != nil || st.ActiveDraftID == "" {
		t.Fatalf("trigger recommendation failed: %+v err=%v", st, err)
	}
	if hub.lastOpenReq.ActiveFocus == nil || hub.lastOpenReq.ActiveFocus.Key != "prod_new_999" {
		t.Fatalf("expected focus carried from executed product, got %+v", hub.lastOpenReq.ActiveFocus)
	}
}

func TestOrchestrator_DegradedModeFallbackPromptFlow(t *testing.T) {
	hub := newFakeRuntimeClient()
	orch := NewOrchestrator(hub, nil, nil)
	ctx := context.Background()
	caller := CallerIdentity{UserID: "emp_deg", TenantID: "t1", HubToken: "tok_deg"}

	st, err := orch.CreateSession(ctx, caller, "kp-mall", true)
	if err != nil || !st.Degraded {
		t.Fatalf("expected degraded session, got %+v err=%v", st, err)
	}

	// Open draft with missing name & price -> A2UIForm MUST be nil, FallbackPrompt asks for name
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{Content: "创建商品"})
	if err != nil {
		t.Fatalf("open degraded draft error: %v", err)
	}
	if st.A2UIForm != nil {
		t.Fatalf("degraded mode MUST suppress a2ui_form")
	}
	if st.FallbackPrompt == nil || st.FallbackPrompt.Field != "name" {
		t.Fatalf("expected FallbackPrompt for name, got %+v", st.FallbackPrompt)
	}

	// Reply with product name -> asks for price
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{Content: "春季风衣"})
	if err != nil {
		t.Fatalf("degraded answer 1 error: %v", err)
	}
	if st.FallbackPrompt == nil || st.FallbackPrompt.Field != "price" {
		t.Fatalf("expected FallbackPrompt for price, got %+v", st.FallbackPrompt)
	}

	// Reply with price -> all fields complete -> automatically emits confirm_diff card!
	st, err = orch.HandleMessage(ctx, caller, st.SessionID, SendMessageRequest{Content: "299"})
	if err != nil {
		t.Fatalf("degraded answer 2 error: %v", err)
	}
	if st.FallbackPrompt != nil {
		t.Fatalf("expected FallbackPrompt nil once complete, got %+v", st.FallbackPrompt)
	}
	last := st.Messages[len(st.Messages)-1]
	if last.Kind != KindConfirmDiff || last.Confirm == nil {
		t.Fatalf("expected automatic confirm_diff once degraded Q&A completes, got %+v", last)
	}
}

func TestOrchestrator_Disambiguate_RevisionConflict_And_CrossUserIsolation(t *testing.T) {
	hub := newFakeRuntimeClient()
	hub.readResult = &ReadResultView{
		PackID: "kp-mall", Version: "0.2.1", OpID: "mall.product.get_detail", Status: "disambiguate",
		AskField: "product_id", AskHint: "找到多个同名商品，请选择：",
		Candidates: []DisambiguateCandidate{
			{ID: "prod_001", Label: "春季风衣（卡其）"},
			{ID: "prod_002", Label: "春季风衣（黑色）"},
		},
	}
	orch := NewOrchestrator(hub, nil, nil)
	ctx := context.Background()
	userA := CallerIdentity{UserID: "emp_a", TenantID: "t1", HubToken: "tok_a"}
	userB := CallerIdentity{UserID: "emp_b", TenantID: "t1", HubToken: "tok_b"}

	st, err := orch.CreateSession(ctx, userA, "kp-mall", false)
	if err != nil {
		t.Fatalf("CreateSession error: %v", err)
	}

	// Cross-user isolation
	if _, err := orch.GetSession(ctx, userB, st.SessionID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for cross-user GetSession, got %v", err)
	}
	if _, err := orch.SetDegradedMode(ctx, userB, st.SessionID, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for cross-user SetDegradedMode, got %v", err)
	}

	// Disambiguation shows candidates, never picks [0] blindly
	st, err = orch.HandleMessage(ctx, userA, st.SessionID, SendMessageRequest{Content: "查询商品 春季风衣"})
	if err != nil {
		t.Fatalf("read query error: %v", err)
	}
	last := st.Messages[len(st.Messages)-1]
	if last.Kind != KindDisambiguate || len(last.Candidates) != 2 {
		t.Fatalf("expected disambiguate message with 2 candidates, got %+v", last)
	}

	// Select candidate 2
	st, err = orch.HandleMessage(ctx, userA, st.SessionID, SendMessageRequest{SelectCandidateID: "prod_002"})
	if err != nil {
		t.Fatalf("select candidate error: %v", err)
	}

	// Open Scenario 1 level_price -> inherits selected prod_002!
	st, err = orch.HandleMessage(ctx, userA, st.SessionID, SendMessageRequest{Content: "配置等级价格"})
	if err != nil || st.ActiveDraftID == "" {
		t.Fatalf("open scenario 1 error: %v", err)
	}
	if hub.lastOpenReq.ActiveFocus == nil || hub.lastOpenReq.ActiveFocus.Key != "prod_002" {
		t.Fatalf("expected focus prod_002, got %+v", hub.lastOpenReq.ActiveFocus)
	}

	// Stale revision -> ErrDraftRevisionConflict
	if _, err := orch.PatchDraft(ctx, userA, st.SessionID, 99, "level_price", map[string]any{"items": []any{}}); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("expected ErrDraftRevisionConflict, got %v", err)
	}
}
