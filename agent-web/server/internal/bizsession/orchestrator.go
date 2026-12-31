package bizsession

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type sessionRecord struct {
	mu                   sync.Mutex
	id, userID, tenantID string
	packID, packVersion  string
	slot, upstreamUserID string
	degraded             bool
	oauthRequired        bool
	operations           []OperationSummary
	activeFocus          *FocusItem
	activeDraft          *DraftView
	pendingDisambigOpID  string
	pendingCandidates    []DisambiguateCandidate
	messages             []BizSessionMessage
}

// Orchestrator manages concurrency-safe per-user BizPack v0.2 conversation sessions.
type Orchestrator struct {
	client   RuntimeClient
	parser   IntentParser
	now      func() time.Time
	mu       sync.RWMutex
	sessions map[string]*sessionRecord
}

func NewOrchestrator(client RuntimeClient, parser IntentParser, now func() time.Time) *Orchestrator {
	if parser == nil {
		parser = NewRuleIntentParser()
	}
	if now == nil {
		now = time.Now
	}
	return &Orchestrator{client: client, parser: parser, now: now, sessions: make(map[string]*sessionRecord)}
}

// CreateSession initializes a per-user session and loads pack capabilities from Hub.
func (o *Orchestrator) CreateSession(ctx context.Context, caller CallerIdentity, packID string, degraded bool) (*BizSessionState, error) {
	packID = strings.TrimSpace(packID)
	if strings.TrimSpace(caller.UserID) == "" {
		return nil, ErrUnauthorized
	}
	if packID == "" {
		return nil, fmt.Errorf("%w: pack_id is required", ErrBadRequest)
	}
	rec := &sessionRecord{
		id: newID("sess"), userID: strings.TrimSpace(caller.UserID), tenantID: strings.TrimSpace(caller.TenantID),
		packID: packID, degraded: degraded,
	}
	caps, err := o.client.GetCapabilities(ctx, caller.HubToken, packID)
	if err != nil {
		if !o.handleOAuthErrLocked(rec, err, "尚未授权或业务平台凭证已失效，请先完成 OAuth 授权后再继续。") {
			return nil, err
		}
	} else {
		rec.packVersion, rec.slot, rec.upstreamUserID = caps.Version, caps.Slot, caps.UpstreamUserID
		rec.operations = append([]OperationSummary(nil), caps.Operations...)
		o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已接入业务包 %s（%s），可直接对话发起查询或配置。", packID, caps.Version))
	}
	o.mu.Lock()
	o.sessions[rec.id] = rec
	o.mu.Unlock()
	return o.snapshotLocked(rec), nil
}

// GetSession returns the current session state if owned by caller.
func (o *Orchestrator) GetSession(_ context.Context, caller CallerIdentity, sessionID string) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()
	return o.snapshotLocked(rec), nil
}

// SetDegradedMode switches between A2UI form mode and conversational FallbackPrompt mode.
func (o *Orchestrator) SetDegradedMode(_ context.Context, caller CallerIdentity, sessionID string, degraded bool) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()
	rec.degraded = degraded
	if degraded && rec.activeDraft != nil {
		if fp := computeFallbackPrompt(rec.activeDraft); fp != nil {
			o.appendFallbackPromptLocked(rec, fp)
		}
	}
	return o.snapshotLocked(rec), nil
}

// HandleMessage processes chat turns, disambiguation picks, recommendation triggers, and degraded Q&A.
func (o *Orchestrator) HandleMessage(ctx context.Context, caller CallerIdentity, sessionID string, req SendMessageRequest) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()

	content := strings.TrimSpace(req.Content)
	if content != "" {
		o.appendMsgLocked(rec, RoleUser, KindText, content)
	}
	if opID := strings.TrimSpace(req.TriggerOpID); opID != "" {
		return o.handleOpenDraftLocked(ctx, caller, rec, []string{opID}, nil, "下一步推荐操作")
	}
	if cid := strings.TrimSpace(req.SelectCandidateID); cid != "" {
		return o.handleSelectCandidateLocked(ctx, caller, rec, cid)
	}
	if content == "" {
		return nil, fmt.Errorf("%w: content, select_candidate_id, or trigger_op_id is required", ErrBadRequest)
	}
	if rec.degraded && rec.activeDraft != nil {
		if handled, st, err := o.tryDegradedAnswerLocked(ctx, caller, rec, content); handled {
			return st, err
		}
	}
	return o.dispatchIntentLocked(ctx, caller, rec, o.parser.Parse(ctx, content, buildParseContextLocked(rec)))
}

// PatchDraft applies A2UI form field patches via optimistic CAS and supersedes old confirm cards.
func (o *Orchestrator) PatchDraft(ctx context.Context, caller CallerIdentity, sessionID string, expectedRev int64, sectionAspect string, values map[string]any) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()

	if rec.activeDraft == nil {
		return nil, fmt.Errorf("%w: no active draft in session", ErrBadRequest)
	}
	sectionAspect = strings.TrimSpace(sectionAspect)
	if sectionAspect == "" || len(values) == 0 {
		return nil, fmt.Errorf("%w: section_aspect and non-empty values are required", ErrBadRequest)
	}
	dv, err := o.client.PatchDraft(ctx, caller.HubToken, rec.packID, rec.activeDraft.DraftID, PatchDraftRequest{
		ExpectedRevision: expectedRev, Patches: mapValuesToPatches(sectionAspect, values),
	})
	if err != nil {
		o.handleOAuthErrLocked(rec, err, "业务平台授权已过期，请重新授权后再修改草稿。")
		return nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	return o.snapshotLocked(rec), nil
}

// FinishDraft requests an authoritative diff card from Hub and NEVER executes a write directly.
func (o *Orchestrator) FinishDraft(ctx context.Context, caller CallerIdentity, sessionID string) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()
	return o.finishDraftLocked(ctx, caller, rec)
}

// ConfirmExecute submits an explicit confirm_token to Hub, records readback & recommendations, and clears the draft.
func (o *Orchestrator) ConfirmExecute(ctx context.Context, caller CallerIdentity, sessionID, confirmToken string) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()

	tok := strings.TrimSpace(confirmToken)
	if tok == "" {
		return nil, fmt.Errorf("%w: confirm_token is required", ErrBadRequest)
	}
	if err := validateConfirmCardStateLocked(rec, tok); err != nil {
		return nil, err
	}
	if rec.activeDraft == nil {
		return nil, fmt.Errorf("%w: no active draft awaiting confirmation", ErrBadRequest)
	}
	ev, err := o.client.ConfirmAndExecute(ctx, caller.HubToken, rec.packID, rec.activeDraft.DraftID, tok)
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "执行保存时上游返回 401，请重新授权业务平台后再试。") {
			return o.snapshotLocked(rec), nil
		}
		return nil, err
	}
	rec.oauthRequired = false
	markConfirmExecutedLocked(rec, tok)
	updateFocusFromReportLocked(rec, ev.Report)
	rec.activeDraft = nil
	rec.messages = append(rec.messages, BizSessionMessage{
		ID: newID("msg"), Role: RoleAssistant, Kind: KindExecutionReport,
		Content: formatExecutionSummary(ev.Report), CreatedAt: o.now().UTC().Format(time.RFC3339),
		ExecutionReport: ev.Report,
	})
	return o.snapshotLocked(rec), nil
}

func (o *Orchestrator) dispatchIntentLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord, intent ParsedIntent) (*BizSessionState, error) {
	switch intent.Kind {
	case IntentSelectCandidate:
		return o.handleSelectCandidateLocked(ctx, caller, rec, intent.CandidateID)
	case IntentTextConfirmRefused:
		o.appendMsgLocked(rec, RoleAssistant, KindText, "为保障业务安全，文字输入「确认」不会触发写入。请核对上方变更差异卡片后，点击 [确认保存] 按钮执行。")
		return o.snapshotLocked(rec), nil
	case IntentPatchDraft:
		return o.applyDictationPatchesLocked(ctx, caller, rec, intent.Patches)
	case IntentOpenDraft:
		return o.handleOpenDraftLocked(ctx, caller, rec, intent.OpIDs, intent.Initial, intent.Summary)
	case IntentReadQuery:
		return o.handleReadQueryLocked(ctx, caller, rec, intent.ReadOpID, intent.ReadInput)
	default:
		o.appendMsgLocked(rec, RoleAssistant, KindText, "我可以帮你查询商品、创建商品并配置等级价格，或在草稿打开时口述修改字段。")
		return o.snapshotLocked(rec), nil
	}
}

func (o *Orchestrator) handleOpenDraftLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord, opIDs []string, initial map[string]map[string]any, summary string) (*BizSessionState, error) {
	if len(initial) == 0 && len(opIDs) == 1 && rec.activeFocus != nil && rec.activeFocus.Key != "" {
		if aspect := aspectForOp(rec.operations, opIDs[0]); aspect != "" && aspect != "basic" {
			initial = map[string]map[string]any{aspect: {"product_id": rec.activeFocus.Key}}
		}
	}
	dv, err := o.client.OpenDraft(ctx, caller.HubToken, rec.packID, OpenDraftRequest{
		OpIDs: opIDs, Initial: initial, SessionID: rec.id, ActiveFocus: rec.activeFocus,
	})
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "业务平台授权已失效，请重新授权后再打开业务表单。") {
			return o.snapshotLocked(rec), nil
		}
		return nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	if rec.degraded {
		if fp := computeFallbackPrompt(dv); fp != nil {
			o.appendFallbackPromptLocked(rec, fp)
			return o.snapshotLocked(rec), nil
		}
		return o.finishDraftLocked(ctx, caller, rec)
	}
	o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已打开草稿（%s），可在右侧表单填写或在对话中口述修改，完成后点击「完成填写」。", firstNonBlank(summary, "业务草稿")))
	return o.snapshotLocked(rec), nil
}

func (o *Orchestrator) applyDictationPatchesLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord, patches []DraftPatch) (*BizSessionState, error) {
	if rec.activeDraft == nil {
		return nil, fmt.Errorf("%w: no active draft to patch", ErrBadRequest)
	}
	dv, err := o.client.PatchDraft(ctx, caller.HubToken, rec.packID, rec.activeDraft.DraftID, PatchDraftRequest{
		ExpectedRevision: rec.activeDraft.Revision, Patches: patches,
	})
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "业务平台授权已失效，请重新授权后再修改草稿。") {
			return o.snapshotLocked(rec), nil
		}
		return nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已同步更新草稿（版本 v%d）。如需提交，请点击「完成填写」生成最新确认卡。", dv.Revision))
	return o.snapshotLocked(rec), nil
}

func (o *Orchestrator) handleReadQueryLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord, opID string, input map[string]any) (*BizSessionState, error) {
	res, err := o.client.RunReadOperation(ctx, caller.HubToken, rec.packID, opID, input, nil)
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "查询业务数据需要有效的 OAuth 授权，请先重新连接。") {
			return o.snapshotLocked(rec), nil
		}
		return nil, err
	}
	rec.oauthRequired = false
	if res.Status == "disambiguate" || len(res.Candidates) > 1 {
		cands := cloneCandidates(res.Candidates)
		rec.pendingCandidates = cands
		rec.pendingDisambigOpID = opID
		rec.messages = append(rec.messages, BizSessionMessage{
			ID: newID("msg"), Role: RoleAssistant, Kind: KindDisambiguate,
			Content:    firstNonBlank(res.AskHint, "找到多条同名记录，请点击选择具体目标："),
			CreatedAt:  o.now().UTC().Format(time.RFC3339),
			Candidates: cloneCandidates(cands),
		})
		return o.snapshotLocked(rec), nil
	}
	updateFocusFromReadLocked(rec, res)
	o.appendMsgLocked(rec, RoleAssistant, KindText, formatReadSummary(res))
	return o.snapshotLocked(rec), nil
}

func (o *Orchestrator) handleSelectCandidateLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord, cid string) (*BizSessionState, error) {
	var picked *DisambiguateCandidate
	for i := range rec.pendingCandidates {
		if rec.pendingCandidates[i].ID == cid {
			cp := rec.pendingCandidates[i]
			picked = &cp
			break
		}
	}
	if picked == nil {
		return nil, fmt.Errorf("%w: unknown candidate %q", ErrBadRequest, cid)
	}
	rec.activeFocus = &FocusItem{
		PackID: rec.packID, ObjectID: "mall.product", Key: picked.ID, Display: picked.Label, FetchedAt: o.now().UTC().Format(time.RFC3339),
	}
	opID := rec.pendingDisambigOpID
	rec.pendingCandidates, rec.pendingDisambigOpID = nil, ""
	if opID != "" {
		return o.handleReadQueryLocked(ctx, caller, rec, opID, map[string]any{"id": picked.ID, "product_id": picked.ID})
	}
	o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已选定目标：%s（%s）。", picked.Label, picked.ID))
	return o.snapshotLocked(rec), nil
}

func (o *Orchestrator) tryDegradedAnswerLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord, content string) (bool, *BizSessionState, error) {
	if hasPendingConfirmLocked(rec) && isTextConfirmAttempt(content) {
		o.appendMsgLocked(rec, RoleAssistant, KindText, "为保障业务安全，文字输入「确认」不会触发写入。请核对上方变更差异卡片后，点击 [确认保存] 按钮执行。")
		return true, o.snapshotLocked(rec), nil
	}
	fp := computeFallbackPrompt(rec.activeDraft)
	if fp == nil {
		return false, nil, nil
	}
	dv, err := o.client.PatchDraft(ctx, caller.HubToken, rec.packID, rec.activeDraft.DraftID, PatchDraftRequest{
		ExpectedRevision: rec.activeDraft.Revision,
		Patches:          []DraftPatch{{SectionAspect: fp.SectionAspect, Field: fp.Field, Value: parseFallbackFieldValue(fp, content)}},
	})
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "业务平台授权已失效，请重新授权。") {
			return true, o.snapshotLocked(rec), nil
		}
		return true, nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	if next := computeFallbackPrompt(dv); next != nil {
		o.appendFallbackPromptLocked(rec, next)
		return true, o.snapshotLocked(rec), nil
	}
	st, err := o.finishDraftLocked(ctx, caller, rec)
	return true, st, err
}

func (o *Orchestrator) finishDraftLocked(ctx context.Context, caller CallerIdentity, rec *sessionRecord) (*BizSessionState, error) {
	if rec.activeDraft == nil {
		return nil, fmt.Errorf("%w: no active draft to finish", ErrBadRequest)
	}
	cv, err := o.client.RequestConfirmation(ctx, caller.HubToken, rec.packID, rec.activeDraft.DraftID)
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "生成确认卡片时业务平台返回 401，请重新授权。") {
			return o.snapshotLocked(rec), nil
		}
		return nil, err
	}
	rec.oauthRequired = false
	supersedePendingConfirmsLocked(rec)
	rec.activeDraft.Draft.Status = "awaiting_confirm"
	title := "请核对以下变更差异，确认无误后点击 [确认保存]"
	if cv.Confirm != nil && strings.TrimSpace(cv.Confirm.SummaryTitle) != "" {
		title = cv.Confirm.SummaryTitle
	}
	rec.messages = append(rec.messages, BizSessionMessage{
		ID: newID("msg"), Role: RoleAssistant, Kind: KindConfirmDiff,
		Content: title, CreatedAt: o.now().UTC().Format(time.RFC3339), Confirm: cv.Confirm,
	})
	return o.snapshotLocked(rec), nil
}

func (o *Orchestrator) lockOwnedSession(caller CallerIdentity, sessionID string) (*sessionRecord, error) {
	if strings.TrimSpace(caller.UserID) == "" {
		return nil, ErrUnauthorized
	}
	o.mu.RLock()
	rec, ok := o.sessions[strings.TrimSpace(sessionID)]
	o.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	rec.mu.Lock()
	if rec.userID != strings.TrimSpace(caller.UserID) {
		rec.mu.Unlock()
		return nil, ErrForbidden
	}
	return rec, nil
}

func (o *Orchestrator) handleOAuthErrLocked(rec *sessionRecord, err error, reason string) bool {
	if !errors.Is(err, ErrOAuthReconnectRequired) {
		return false
	}
	rec.oauthRequired = true
	o.appendMsgLocked(rec, RoleAssistant, KindOAuthPrompt, reason)
	return true
}
