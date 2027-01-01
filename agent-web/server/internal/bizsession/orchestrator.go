package bizsession

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type sessionRecord struct {
	mu                   sync.Mutex
	id, userID, tenantID string
	version              int64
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
// All remote LLM and Hub HTTP I/O executes strictly OUTSIDE rec.mu to prevent head-of-line blocking.
type Orchestrator struct {
	client   RuntimeClient
	parser   IntentParser
	repo     SessionRepo
	now      func() time.Time
	mu       sync.RWMutex
	sessions map[string]*sessionRecord
}

func NewOrchestrator(client RuntimeClient, parser IntentParser, now func() time.Time) *Orchestrator {
	return NewOrchestratorWithRepo(client, parser, nil, now)
}

// NewOrchestratorWithRepo constructs an Orchestrator backed by an optional durable SessionRepo.
func NewOrchestratorWithRepo(client RuntimeClient, parser IntentParser, repo SessionRepo, now func() time.Time) *Orchestrator {
	if parser == nil {
		parser = NewRuleIntentParser()
	}
	if now == nil {
		now = time.Now
	}
	return &Orchestrator{client: client, parser: parser, repo: repo, now: now, sessions: make(map[string]*sessionRecord)}
}

// CreateSession initializes a per-user session and loads pack capabilities from Hub.
func (o *Orchestrator) CreateSession(ctx context.Context, caller CallerIdentity, packID string, degraded bool) (*BizSessionState, error) {
	packID = strings.TrimSpace(packID)
	uid, tid := strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	if uid == "" || tid == "" {
		return nil, ErrUnauthorized
	}
	if packID == "" {
		return nil, fmt.Errorf("%w: pack_id is required", ErrBadRequest)
	}
	rec := &sessionRecord{
		id: newID("sess"), userID: uid, tenantID: tid, packID: packID, degraded: degraded,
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
	if err := o.persistLocked(ctx, rec); err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.evictSessionsLocked()
	o.sessions[rec.id] = rec
	o.mu.Unlock()
	return o.snapshotLocked(rec), nil
}

// GetSession returns the current session state if owned by caller.
func (o *Orchestrator) GetSession(ctx context.Context, caller CallerIdentity, sessionID string) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(ctx, caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer rec.mu.Unlock()
	return o.snapshotLocked(rec), nil
}

// SetDegradedMode switches between A2UI form mode and conversational FallbackPrompt mode.
func (o *Orchestrator) SetDegradedMode(ctx context.Context, caller CallerIdentity, sessionID string, degraded bool) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(ctx, caller, sessionID)
	if err != nil {
		return nil, err
	}
	rec.degraded = degraded
	if degraded && rec.activeDraft != nil {
		if fp := computeFallbackPrompt(rec.activeDraft); fp != nil {
			o.appendFallbackPromptLocked(rec, fp)
		}
	}
	st, pErr := o.commitAndUnlock(ctx, rec)
	return st, pErr
}

// HandleMessage processes chat turns with ALL remote LLM and Hub HTTP calls outside rec.mu.
func (o *Orchestrator) HandleMessage(ctx context.Context, caller CallerIdentity, sessionID string, req SendMessageRequest) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(ctx, caller, sessionID)
	if err != nil {
		return nil, err
	}
	content := strings.TrimSpace(req.Content)
	if content != "" {
		o.appendMsgLocked(rec, RoleUser, KindText, content)
	}
	ops := append([]OperationSummary(nil), rec.operations...)
	degraded := rec.degraded
	activeDraft := rec.activeDraft
	hasPendingConfirm := hasPendingConfirmLocked(rec)
	pctx := buildParseContextLocked(rec)
	if _, pErr := o.commitAndUnlock(ctx, rec); pErr != nil {
		return nil, pErr
	}

	if opID := strings.TrimSpace(req.TriggerOpID); opID != "" {
		var initial map[string]map[string]any
		if len(req.Prefill) > 0 {
			aspect := firstNonBlank(aspectForOp(ops, opID), "default")
			initial = map[string]map[string]any{aspect: req.Prefill}
		}
		return o.handleOpenDraft(ctx, caller, rec, []string{opID}, initial, firstNonBlank(content, "下一步操作"))
	}
	if cid := strings.TrimSpace(req.SelectCandidateID); cid != "" {
		return o.handleSelectCandidate(ctx, caller, rec, cid)
	}
	if content == "" {
		return nil, fmt.Errorf("%w: content, select_candidate_id, or trigger_op_id is required", ErrBadRequest)
	}
	if degraded && activeDraft != nil {
		if handled, st, dErr := o.tryDegradedAnswer(ctx, caller, rec, content, hasPendingConfirm, activeDraft); handled {
			return st, dErr
		}
	}
	// Remote LLM intent parsing executes strictly OUTSIDE rec.mu!
	intent := o.parser.Parse(ctx, content, pctx)
	return o.dispatchIntent(ctx, caller, rec, intent)
}

// PatchDraft applies A2UI form field patches via optimistic CAS and supersedes old confirm cards.
func (o *Orchestrator) PatchDraft(ctx context.Context, caller CallerIdentity, sessionID string, expectedRev int64, sectionAspect string, values map[string]any) (*BizSessionState, error) {
	sectionAspect = strings.TrimSpace(sectionAspect)
	if sectionAspect == "" || len(values) == 0 {
		return nil, fmt.Errorf("%w: section_aspect and non-empty values are required", ErrBadRequest)
	}
	return o.PatchDraftPatches(ctx, caller, sessionID, expectedRev, mapValuesToPatches(sectionAspect, values))
}

// PatchDraftPatches applies explicit draft patches via optimistic CAS (Hub HTTP runs outside rec.mu).
func (o *Orchestrator) PatchDraftPatches(ctx context.Context, caller CallerIdentity, sessionID string, expectedRev int64, patches []DraftPatch) (*BizSessionState, error) {
	if len(patches) == 0 {
		return nil, fmt.Errorf("%w: non-empty patches are required", ErrBadRequest)
	}
	rec, err := o.lockOwnedSession(ctx, caller, sessionID)
	if err != nil {
		return nil, err
	}
	if rec.activeDraft == nil {
		rec.mu.Unlock()
		return nil, fmt.Errorf("%w: no active draft in session", ErrBadRequest)
	}
	packID, draftID := rec.packID, rec.activeDraft.DraftID
	rec.mu.Unlock()

	dv, err := o.client.PatchDraft(ctx, caller.HubToken, packID, draftID, PatchDraftRequest{
		ExpectedRevision: expectedRev, Patches: patches,
	})
	rec.mu.Lock()
	if err != nil {
		o.handleOAuthErrLocked(rec, err, "业务平台授权已过期，请重新授权后再修改草稿。")
		_, _ = o.commitAndUnlock(ctx, rec)
		return nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	return o.commitAndUnlock(ctx, rec)
}

// FinishDraft requests an authoritative diff card from Hub outside rec.mu and NEVER executes a write directly.
func (o *Orchestrator) FinishDraft(ctx context.Context, caller CallerIdentity, sessionID string) (*BizSessionState, error) {
	rec, err := o.lockOwnedSession(ctx, caller, sessionID)
	if err != nil {
		return nil, err
	}
	rec.mu.Unlock()
	return o.finishDraft(ctx, caller, rec)
}

// ConfirmExecute submits an explicit confirm_token to Hub outside rec.mu, records readback, and clears draft.
func (o *Orchestrator) ConfirmExecute(ctx context.Context, caller CallerIdentity, sessionID, confirmToken string) (*BizSessionState, error) {
	tok := strings.TrimSpace(confirmToken)
	if tok == "" {
		return nil, fmt.Errorf("%w: confirm_token is required", ErrBadRequest)
	}
	rec, err := o.lockOwnedSession(ctx, caller, sessionID)
	if err != nil {
		return nil, err
	}
	if err := validateConfirmCardStateLocked(rec, tok); err != nil {
		rec.mu.Unlock()
		return nil, err
	}
	if rec.activeDraft == nil {
		rec.mu.Unlock()
		return nil, fmt.Errorf("%w: no active draft awaiting confirmation", ErrBadRequest)
	}
	packID, draftID := rec.packID, rec.activeDraft.DraftID
	rec.mu.Unlock()

	ev, err := o.client.ConfirmAndExecute(ctx, caller.HubToken, packID, draftID, tok)
	rec.mu.Lock()
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "执行保存时上游返回 401，请重新授权业务平台后再试。") {
			return o.commitAndUnlock(ctx, rec)
		}
		rec.mu.Unlock()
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
	return o.commitAndUnlock(ctx, rec)
}

func (o *Orchestrator) dispatchIntent(ctx context.Context, caller CallerIdentity, rec *sessionRecord, intent ParsedIntent) (*BizSessionState, error) {
	switch intent.Kind {
	case IntentSelectCandidate:
		return o.handleSelectCandidate(ctx, caller, rec, intent.CandidateID)
	case IntentTextConfirmRefused:
		rec.mu.Lock()
		o.appendMsgLocked(rec, RoleAssistant, KindText, "为保障业务安全，文字输入「确认」不会触发写入。请核对上方变更差异卡片后，点击 [确认保存] 按钮执行。")
		return o.commitAndUnlock(ctx, rec)
	case IntentPatchDraft:
		return o.applyDictationPatches(ctx, caller, rec, intent.Patches)
	case IntentOpenDraft:
		return o.handleOpenDraft(ctx, caller, rec, intent.OpIDs, intent.Initial, intent.Summary)
	case IntentReadQuery:
		return o.handleReadQuery(ctx, caller, rec, intent.ReadOpID, intent.ReadInput)
	default:
		rec.mu.Lock()
		o.appendMsgLocked(rec, RoleAssistant, KindText, "我可以帮你查询商品、创建商品并配置等级价格，或在草稿打开时口述修改字段。")
		return o.commitAndUnlock(ctx, rec)
	}
}

func (o *Orchestrator) handleOpenDraft(ctx context.Context, caller CallerIdentity, rec *sessionRecord, opIDs []string, initial map[string]map[string]any, summary string) (*BizSessionState, error) {
	rec.mu.Lock()
	packID, sid, focus := rec.packID, rec.id, rec.activeFocus
	if len(initial) == 0 && len(opIDs) == 1 && focus != nil && focus.Key != "" {
		if aspect := aspectForOp(rec.operations, opIDs[0]); aspect != "" && aspect != "basic" {
			initial = map[string]map[string]any{aspect: {"product_id": focus.Key}}
		}
	}
	rec.mu.Unlock()

	dv, err := o.client.OpenDraft(ctx, caller.HubToken, packID, OpenDraftRequest{
		OpIDs: opIDs, Initial: initial, SessionID: sid, ActiveFocus: focus,
	})
	rec.mu.Lock()
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "业务平台授权已失效，请重新授权后再打开业务表单。") {
			return o.commitAndUnlock(ctx, rec)
		}
		rec.mu.Unlock()
		return nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	if rec.degraded {
		if fp := computeFallbackPrompt(dv); fp != nil {
			o.appendFallbackPromptLocked(rec, fp)
			return o.commitAndUnlock(ctx, rec)
		}
		if _, pErr := o.commitAndUnlock(ctx, rec); pErr != nil {
			return nil, pErr
		}
		return o.finishDraft(ctx, caller, rec)
	}
	o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已打开草稿（%s），可在右侧表单填写或在对话中口述修改，完成后点击「完成填写」。", firstNonBlank(summary, "业务草稿")))
	return o.commitAndUnlock(ctx, rec)
}

func (o *Orchestrator) applyDictationPatches(ctx context.Context, caller CallerIdentity, rec *sessionRecord, patches []DraftPatch) (*BizSessionState, error) {
	rec.mu.Lock()
	if rec.activeDraft == nil {
		rec.mu.Unlock()
		return nil, fmt.Errorf("%w: no active draft to patch", ErrBadRequest)
	}
	packID, draftID, rev := rec.packID, rec.activeDraft.DraftID, rec.activeDraft.Revision
	rec.mu.Unlock()

	dv, err := o.client.PatchDraft(ctx, caller.HubToken, packID, draftID, PatchDraftRequest{
		ExpectedRevision: rev, Patches: patches,
	})
	rec.mu.Lock()
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "业务平台授权已失效，请重新授权后再修改草稿。") {
			return o.commitAndUnlock(ctx, rec)
		}
		rec.mu.Unlock()
		return nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已同步更新草稿（版本 v%d）。如需提交，请点击「完成填写」生成最新确认卡。", dv.Revision))
	return o.commitAndUnlock(ctx, rec)
}

func (o *Orchestrator) handleReadQuery(ctx context.Context, caller CallerIdentity, rec *sessionRecord, opID string, input map[string]any) (*BizSessionState, error) {
	rec.mu.Lock()
	packID := rec.packID
	rec.mu.Unlock()

	res, err := o.client.RunReadOperation(ctx, caller.HubToken, packID, opID, input, nil)
	rec.mu.Lock()
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "查询业务数据需要有效的 OAuth 授权，请先重新连接。") {
			return o.commitAndUnlock(ctx, rec)
		}
		rec.mu.Unlock()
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
		return o.commitAndUnlock(ctx, rec)
	}
	updateFocusFromReadLocked(rec, res)
	if len(res.A2UIView) > 0 {
		rec.messages = append(rec.messages, BizSessionMessage{
			ID: newID("msg"), Role: RoleAssistant, Kind: KindA2UIView,
			Content: formatReadSummary(res), CreatedAt: o.now().UTC().Format(time.RFC3339),
			A2UIView: res.A2UIView,
		})
		return o.commitAndUnlock(ctx, rec)
	}
	o.appendMsgLocked(rec, RoleAssistant, KindText, formatReadSummary(res))
	return o.commitAndUnlock(ctx, rec)
}

func (o *Orchestrator) handleSelectCandidate(ctx context.Context, caller CallerIdentity, rec *sessionRecord, cid string) (*BizSessionState, error) {
	rec.mu.Lock()
	var picked *DisambiguateCandidate
	for i := range rec.pendingCandidates {
		if rec.pendingCandidates[i].ID == cid {
			cp := rec.pendingCandidates[i]
			picked = &cp
			break
		}
	}
	if picked == nil {
		rec.mu.Unlock()
		return nil, fmt.Errorf("%w: unknown candidate %q", ErrBadRequest, cid)
	}
	rec.activeFocus = &FocusItem{
		PackID: rec.packID, ObjectID: "mall.product", Key: picked.ID, Display: picked.Label, FetchedAt: o.now().UTC().Format(time.RFC3339),
	}
	opID := rec.pendingDisambigOpID
	rec.pendingCandidates, rec.pendingDisambigOpID = nil, ""
	if opID != "" {
		if _, pErr := o.commitAndUnlock(ctx, rec); pErr != nil {
			return nil, pErr
		}
		return o.handleReadQuery(ctx, caller, rec, opID, map[string]any{"id": picked.ID, "product_id": picked.ID})
	}
	o.appendMsgLocked(rec, RoleAssistant, KindText, fmt.Sprintf("已选定目标：%s（%s）。", picked.Label, picked.ID))
	return o.commitAndUnlock(ctx, rec)
}

func (o *Orchestrator) tryDegradedAnswer(ctx context.Context, caller CallerIdentity, rec *sessionRecord, content string, hasPendingConfirm bool, activeDraft *DraftView) (bool, *BizSessionState, error) {
	if hasPendingConfirm && isTextConfirmAttempt(content) {
		rec.mu.Lock()
		o.appendMsgLocked(rec, RoleAssistant, KindText, "为保障业务安全，文字输入「确认」不会触发写入。请核对上方变更差异卡片后，点击 [确认保存] 按钮执行。")
		st, err := o.commitAndUnlock(ctx, rec)
		return true, st, err
	}
	fp := computeFallbackPrompt(activeDraft)
	if fp == nil {
		return false, nil, nil
	}
	rec.mu.Lock()
	packID := rec.packID
	rec.mu.Unlock()

	dv, err := o.client.PatchDraft(ctx, caller.HubToken, packID, activeDraft.DraftID, PatchDraftRequest{
		ExpectedRevision: activeDraft.Revision,
		Patches:          []DraftPatch{{SectionAspect: fp.SectionAspect, Field: fp.Field, Value: parseFallbackFieldValue(fp, content)}},
	})
	rec.mu.Lock()
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "业务平台授权已失效，请重新授权。") {
			st, pErr := o.commitAndUnlock(ctx, rec)
			return true, st, pErr
		}
		rec.mu.Unlock()
		return true, nil, err
	}
	rec.oauthRequired, rec.activeDraft = false, dv
	supersedePendingConfirmsLocked(rec)
	if next := computeFallbackPrompt(dv); next != nil {
		o.appendFallbackPromptLocked(rec, next)
		st, pErr := o.commitAndUnlock(ctx, rec)
		return true, st, pErr
	}
	if _, pErr := o.commitAndUnlock(ctx, rec); pErr != nil {
		return true, nil, pErr
	}
	st, fErr := o.finishDraft(ctx, caller, rec)
	return true, st, fErr
}

func (o *Orchestrator) finishDraft(ctx context.Context, caller CallerIdentity, rec *sessionRecord) (*BizSessionState, error) {
	rec.mu.Lock()
	if rec.activeDraft == nil {
		rec.mu.Unlock()
		return nil, fmt.Errorf("%w: no active draft to finish", ErrBadRequest)
	}
	packID, draftID := rec.packID, rec.activeDraft.DraftID
	rec.mu.Unlock()

	cv, err := o.client.RequestConfirmation(ctx, caller.HubToken, packID, draftID)
	rec.mu.Lock()
	if err != nil {
		if o.handleOAuthErrLocked(rec, err, "生成确认卡片时业务平台返回 401，请重新授权。") {
			return o.commitAndUnlock(ctx, rec)
		}
		rec.mu.Unlock()
		return nil, err
	}
	rec.oauthRequired = false
	supersedePendingConfirmsLocked(rec)
	if rec.activeDraft != nil {
		rec.activeDraft.Draft.Status = "awaiting_confirm"
	}
	title := "请核对以下变更差异，确认无误后点击 [确认保存]"
	if cv.Confirm != nil && strings.TrimSpace(cv.Confirm.SummaryTitle) != "" {
		title = cv.Confirm.SummaryTitle
	}
	rec.messages = append(rec.messages, BizSessionMessage{
		ID: newID("msg"), Role: RoleAssistant, Kind: KindConfirmDiff,
		Content: title, CreatedAt: o.now().UTC().Format(time.RFC3339), Confirm: cv.Confirm,
	})
	return o.commitAndUnlock(ctx, rec)
}
