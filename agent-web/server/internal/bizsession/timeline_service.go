package bizsession

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TimelineService orchestrates the stateless per-(tenant_id, user_id) persistent single timeline,
// 2-stage cross-pack routing, async SSE runs, and active draft mutations via optimistic CAS.
type TimelineService struct {
	repo   TimelineRepo
	client RuntimeClient
	router *PackRouter
	runHub *TimelineRunHub
	now    func() time.Time
}

// NewTimelineService creates a TimelineService. Uses MemoryTimelineRepo if repo is nil (dev/tests).
func NewTimelineService(repo TimelineRepo, client RuntimeClient, parser IntentParser, completer ChatCompleter, now func() time.Time) *TimelineService {
	if now == nil {
		now = time.Now
	}
	if repo == nil {
		repo = NewMemoryTimelineRepo(now)
	}
	return &TimelineService{
		repo:   repo,
		client: client,
		router: NewPackRouter(client, parser, completer, now),
		runHub: NewTimelineRunHub(now),
		now:    now,
	}
}

// Router exposes the 2-stage PackRouter (e.g. to invalidate cache on OAuth change).
func (s *TimelineService) Router() *PackRouter { return s.router }

// RunHub exposes the TimelineRunHub (e.g. for commit-phase cancel lock tests).
func (s *TimelineService) RunHub() *TimelineRunHub { return s.runHub }

// GetTimeline auto-creates/loads the caller's unique (tenant_id, user_id) timeline with Keyset pagination.
func (s *TimelineService) GetTimeline(ctx context.Context, caller CallerIdentity, beforeSeq, afterSeq int64, limit int) (*TimelinePageResponse, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, ErrUnauthorized
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, err
	}
	msgs, hasMore, latestSeq, err := s.repo.ListMessages(ctx, tl.TimelineID, beforeSeq, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	var nextBefore int64
	if hasMore && len(msgs) > 0 {
		nextBefore = msgs[0].Seq
	}
	return &TimelinePageResponse{
		Timeline:      tl,
		Messages:      msgs,
		HasMore:       hasMore,
		NextBeforeSeq: nextBefore,
		LatestSeq:     latestSeq,
	}, nil
}

// ResetTopic inserts a kind='topic_boundary' divider and advances last_topic_seq via CAS version.
// Returns ErrActiveDraftExists if an open/awaiting draft exists and neither park_draft nor discard_draft is set.
func (s *TimelineService) ResetTopic(ctx context.Context, caller CallerIdentity, req TopicResetRequest) (*TopicResetResponse, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, ErrUnauthorized
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, err
	}
	if req.ExpectedVersion > 0 && tl.Version != req.ExpectedVersion {
		return nil, ErrSessionConflict
	}
	if tl.ActiveDraftRef != nil && (tl.ActiveDraftRef.Status == "open" || tl.ActiveDraftRef.Status == "awaiting_confirm") {
		if !req.ParkDraft && !req.DiscardDraft {
			return nil, ErrActiveDraftExists
		}
		if req.DiscardDraft {
			tl.ActiveDraftRef = nil
		} else if req.ParkDraft {
			tl.ActiveDraftRef.Status = "parked"
		}
	}
	boundary, err := s.repo.AppendMessage(ctx, &TimelineMessage{
		TimelineID:    tl.TimelineID,
		Role:          RoleSystem,
		Kind:          KindTopicBoundary,
		OriginChannel: "web",
		Payload: map[string]any{
			"content": firstNonBlank(req.Reason, "以上为历史，开始新话题"),
		},
	})
	if err != nil {
		return nil, err
	}
	tl.LastTopicSeq = boundary.Seq
	if err := s.repo.UpdateTimelineCAS(ctx, tl); err != nil {
		return nil, err
	}
	return &TopicResetResponse{Timeline: tl, BoundaryMessage: boundary}, nil
}

// StartRun persists the user's message and launches an async cross-pack SSE run.
func (s *TimelineService) StartRun(ctx context.Context, caller CallerIdentity, idempotencyKey string, req StartTimelineRunRequest) (*StartTimelineRunResponse, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, ErrUnauthorized
	}
	if prev, ok := s.runHub.CheckIdempotency(caller.TenantID, caller.UserID, idempotencyKey); ok {
		return &prev, nil
	}
	content := strings.TrimSpace(req.Content)
	if content == "" && strings.TrimSpace(req.TriggerOpID) == "" && strings.TrimSpace(req.SelectCandidateID) == "" && len(req.Attachments) == 0 {
		return nil, fmt.Errorf("%w: content, trigger_op_id, select_candidate_id, or attachments is required", ErrBadRequest)
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, err
	}
	if tl.ActiveDraftRef != nil && (req.DraftAction == "park" || req.DraftAction == "discard") {
		if req.DraftAction == "discard" {
			tl.ActiveDraftRef = nil
		} else {
			tl.ActiveDraftRef.Status = "parked"
		}
		_ = s.repo.UpdateTimelineCAS(ctx, tl)
	}

	channel := firstNonBlank(req.OriginChannel, "web")
	payload := map[string]any{"content": content}
	if len(req.Attachments) > 0 {
		payload["attachments"] = req.Attachments
	}
	userMsg, err := s.repo.AppendMessage(ctx, &TimelineMessage{
		TimelineID:    tl.TimelineID,
		Role:          RoleUser,
		Kind:          KindText,
		OriginChannel: channel,
		PackID:        strings.TrimSpace(req.PackID),
		Payload:       payload,
	})
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	rec := s.runHub.Register(tl.TimelineID, caller.TenantID, caller.UserID, userMsg.Seq, cancel)
	tl.ActiveRunID = rec.runID
	_ = s.repo.UpdateTimelineCAS(ctx, tl)

	resp := StartTimelineRunResponse{
		RunID:      rec.runID,
		TimelineID: tl.TimelineID,
		UserMsgSeq: userMsg.Seq,
		Status:     "running",
	}
	s.runHub.RecordIdempotency(caller.TenantID, caller.UserID, idempotencyKey, resp)

	go s.executeRun(runCtx, cancel, rec, caller, tl, req, channel)
	return &resp, nil
}

// SubscribeRun streams SSE events strictly for the owning (tenant_id, user_id).
func (s *TimelineService) SubscribeRun(ctx context.Context, caller CallerIdentity, runID string, lastEventID int64) (<-chan TimelineSSEEvent, error) {
	return s.runHub.Subscribe(ctx, caller, runID, lastEventID)
}

// CancelRun cancels an active run if owned by caller and not in final commit execution.
func (s *TimelineService) CancelRun(caller CallerIdentity, runID string) (string, error) {
	return s.runHub.Cancel(caller, runID)
}

func (s *TimelineService) executeRun(
	ctx context.Context,
	cancel context.CancelFunc,
	rec *timelineRunRecord,
	caller CallerIdentity,
	tl *EmployeeTimeline,
	req StartTimelineRunRequest,
	channel string,
) {
	defer cancel()
	stopFlusher := make(chan struct{})
	go func() {
		ticker := time.NewTicker(thinkingCoalesceInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopFlusher:
				return
			case <-ticker.C:
				rec.flushThinking(s.now())
			}
		}
	}()
	defer close(stopFlusher)

	// Handle 1-click pack disambiguation candidate selection.
	if strings.HasPrefix(strings.TrimSpace(req.SelectCandidateID), "pack:") {
		req.PackID = strings.TrimPrefix(strings.TrimSpace(req.SelectCandidateID), "pack:")
		req.SelectCandidateID = ""
	}

	rec.appendThinking("正在识别业务意图并路由目标能力包…")
	rec.emit(TimelineSSEEvent{Type: "tool_progress", Step: "routing", Label: "正在匹配授权能力包", Status: "running"}, s.now())

	contextMsgs, _ := s.repo.ListContextMessages(ctx, tl.TimelineID, tl.LastTopicSeq, MaxLLMContextTurns)
	if ctx.Err() != nil {
		s.finishCanceled(rec, tl)
		return
	}

	dec, err := s.router.Route(ctx, caller, tl, req, contextMsgs)
	if ctx.Err() != nil {
		s.finishCanceled(rec, tl)
		return
	}
	if err != nil {
		s.failRun(rec, tl, "routing_error", err.Error())
		return
	}
	rec.emit(TimelineSSEEvent{Type: "tool_progress", Step: "routing", Label: "能力包匹配完成", Status: "done"}, s.now())

	s.dispatchRouteDecision(ctx, rec, caller, tl, req, dec, channel)
}

func (s *TimelineService) dispatchRouteDecision(
	ctx context.Context,
	rec *timelineRunRecord,
	caller CallerIdentity,
	tl *EmployeeTimeline,
	req StartTimelineRunRequest,
	dec *RouteDecision,
	channel string,
) {
	if dec.OAuthRequiredPackID != "" {
		s.finishWithMessage(ctx, rec, tl, channel, dec.OAuthRequiredPackID, KindOAuthPrompt, map[string]any{
			"content":       fmt.Sprintf("继续操作业务包 %s 需要完成 OAuth 授权。", dec.OAuthRequiredPackID),
			"oauth_pack_id": dec.OAuthRequiredPackID,
		})
		return
	}
	if len(dec.DisambiguatePacks) > 1 {
		s.finishWithMessage(ctx, rec, tl, channel, "", KindDisambiguate, map[string]any{
			"content":    "匹配到多个相关业务包，请点选要办理的业务域：",
			"candidates": dec.DisambiguatePacks,
		})
		return
	}
	if dec.DraftConflictPackID != "" {
		s.finishWithMessage(ctx, rec, tl, channel, dec.TargetPack.PackID, KindDraftConflict, map[string]any{
			"content":           fmt.Sprintf("当前存在未提交草稿（业务包 %s），请先挂起或放弃旧草稿后再开启新业务包 %s 的写操作。", dec.DraftConflictPackID, dec.TargetPack.PackID),
			"conflict_pack_id":  dec.DraftConflictPackID,
			"conflict_draft_id": dec.DraftConflictDraftID,
			"target_pack_id":    dec.TargetPack.PackID,
		})
		return
	}

	packID := ""
	if dec.TargetPack != nil {
		packID = dec.TargetPack.PackID
	}
	switch dec.Intent.Kind {
	case IntentTextConfirmRefused:
		s.finishWithMessage(ctx, rec, tl, channel, packID, KindText, map[string]any{
			"content": "为保障业务安全，文字输入「确认」不会触发写入。请核对变更差异卡片后，点击 [确认保存] 按钮执行。",
		})
	case IntentPatchDraft:
		s.runPatchDraft(ctx, rec, caller, tl, packID, dec.Intent.Patches, channel)
	case IntentOpenDraft:
		s.runOpenDraft(ctx, rec, caller, tl, packID, dec.Intent, channel)
	case IntentReadQuery:
		s.runReadQuery(ctx, rec, caller, tl, packID, dec.Intent, channel)
	default:
		s.finishWithMessage(ctx, rec, tl, channel, packID, KindText, map[string]any{
			"content": "我已收到你的请求。请描述要查询或办理的具体业务（如查询商品、调整价格、查库存），或输入 `/` 选择快捷能力。",
		})
	}
}

func (s *TimelineService) runReadQuery(
	ctx context.Context, rec *timelineRunRecord, caller CallerIdentity,
	tl *EmployeeTimeline, packID string, intent ParsedIntent, channel string,
) {
	rec.emit(TimelineSSEEvent{
		Type: "tool_progress", Step: "executing_read", Label: "正在查询业务数据",
		PackID: packID, OpID: intent.ReadOpID, Status: "running",
	}, s.now())
	res, err := s.client.RunReadOperation(ctx, caller.HubToken, packID, intent.ReadOpID, intent.ReadInput, nil)
	if ctx.Err() != nil {
		s.finishCanceled(rec, tl)
		return
	}
	if err != nil {
		if errors.Is(err, ErrOAuthReconnectRequired) {
			s.finishWithMessage(ctx, rec, tl, channel, packID, KindOAuthPrompt, map[string]any{
				"content":       "查询业务数据需要有效的 OAuth 授权，请先完成单包授权。",
				"oauth_pack_id": packID,
			})
			return
		}
		s.failRun(rec, tl, "read_failed", err.Error())
		return
	}
	rec.emit(TimelineSSEEvent{
		Type: "tool_progress", Step: "executing_read", Label: "数据查询完成",
		PackID: packID, OpID: intent.ReadOpID, Status: "done",
	}, s.now())

	if res.Status == "disambiguate" || len(res.Candidates) > 1 {
		s.finishWithMessage(ctx, rec, tl, channel, packID, KindDisambiguate, map[string]any{
			"content":    firstNonBlank(res.AskHint, "找到多条匹配记录，请选择具体目标："),
			"candidates": res.Candidates,
		})
		return
	}
	if m, ok := res.Data.(map[string]any); ok {
		if id := firstNonBlank(fmtVal(m["id"]), fmtVal(m["product_id"])); id != "" {
			if tl.FocusByPack == nil {
				tl.FocusByPack = map[string]*FocusItem{}
			}
			tl.FocusByPack[packID] = &FocusItem{
				PackID: packID, Key: id, Display: fmtVal(m["name"]), FetchedAt: s.now().UTC().Format(time.RFC3339),
			}
		}
	}
	if len(res.A2UIView) > 0 {
		rec.emit(TimelineSSEEvent{Type: "a2ui_patch", PackID: packID, A2UIView: res.A2UIView}, s.now())
		s.finishWithMessage(ctx, rec, tl, channel, packID, KindA2UIView, map[string]any{
			"content":       formatReadSummary(res),
			"a2ui_view":     res.A2UIView,
			"untrusted_ctx": WrapUntrustedPackData(packID, res.Data, MaxUntrustedPackChars),
		})
		return
	}
	s.finishWithMessage(ctx, rec, tl, channel, packID, KindText, map[string]any{
		"content":       formatReadSummary(res),
		"data":          res.Data,
		"untrusted_ctx": WrapUntrustedPackData(packID, res.Data, MaxUntrustedPackChars),
	})
}

func (s *TimelineService) runOpenDraft(
	ctx context.Context, rec *timelineRunRecord, caller CallerIdentity,
	tl *EmployeeTimeline, packID string, intent ParsedIntent, channel string,
) {
	rec.emit(TimelineSSEEvent{
		Type: "tool_progress", Step: "opening_draft", Label: "正在准备业务表单草稿",
		PackID: packID, Status: "running",
	}, s.now())
	var focus *FocusItem
	if tl.FocusByPack != nil {
		focus = tl.FocusByPack[packID]
	}
	dv, err := s.client.OpenDraft(ctx, caller.HubToken, packID, OpenDraftRequest{
		OpIDs: intent.OpIDs, Initial: intent.Initial, SessionID: tl.TimelineID, ActiveFocus: focus,
	})
	if ctx.Err() != nil {
		s.finishCanceled(rec, tl)
		return
	}
	if err != nil {
		if errors.Is(err, ErrOAuthReconnectRequired) {
			s.finishWithMessage(ctx, rec, tl, channel, packID, KindOAuthPrompt, map[string]any{
				"content":       "打开业务表单需要有效的 OAuth 授权，请先完成单包授权。",
				"oauth_pack_id": packID,
			})
			return
		}
		s.failRun(rec, tl, "open_draft_failed", err.Error())
		return
	}
	tl.ActiveDraftRef = &TimelineDraftRef{
		PackID: packID, DraftID: dv.DraftID, Revision: dv.Revision,
		SessionID: tl.TimelineID, Status: "open", Title: firstNonBlank(intent.Summary, "业务草稿"),
		A2UIForm: dv.A2UIForm, Draft: dv,
	}
	rec.emit(TimelineSSEEvent{Type: "a2ui_patch", PackID: packID, DraftID: dv.DraftID, A2UIForm: dv.A2UIForm}, s.now())
	s.finishWithMessage(ctx, rec, tl, channel, packID, KindText, map[string]any{
		"content":   fmt.Sprintf("已打开草稿（%s），可在右侧表单填写或在对话中口述修改，完成后点击「完成填写」。", firstNonBlank(intent.Summary, "业务草稿")),
		"draft_id":  dv.DraftID,
		"a2ui_form": dv.A2UIForm,
	})
}

func (s *TimelineService) runPatchDraft(
	ctx context.Context, rec *timelineRunRecord, caller CallerIdentity,
	tl *EmployeeTimeline, packID string, patches []DraftPatch, channel string,
) {
	if tl.ActiveDraftRef == nil {
		s.failRun(rec, tl, "no_active_draft", "no active draft to patch")
		return
	}
	dv, err := s.client.PatchDraft(ctx, caller.HubToken, packID, tl.ActiveDraftRef.DraftID, PatchDraftRequest{
		ExpectedRevision: tl.ActiveDraftRef.Revision, Patches: patches,
	})
	if err != nil {
		s.failRun(rec, tl, "patch_draft_failed", err.Error())
		return
	}
	tl.ActiveDraftRef.Revision = dv.Revision
	tl.ActiveDraftRef.A2UIForm = dv.A2UIForm
	tl.ActiveDraftRef.Draft = dv
	tl.ActiveDraftRef.PendingConfirm = nil
	rec.emit(TimelineSSEEvent{Type: "a2ui_patch", PackID: packID, DraftID: dv.DraftID, A2UIForm: dv.A2UIForm}, s.now())
	s.finishWithMessage(ctx, rec, tl, channel, packID, KindText, map[string]any{
		"content":  fmt.Sprintf("已同步更新草稿（版本 v%d）。如需提交，请点击「完成填写」生成最新确认卡。", dv.Revision),
		"draft_id": dv.DraftID,
	})
}

func (s *TimelineService) finishWithMessage(ctx context.Context, rec *timelineRunRecord, tl *EmployeeTimeline, channel, packID, kind string, payload map[string]any) {
	msg, err := s.repo.AppendMessage(ctx, &TimelineMessage{
		TimelineID: tl.TimelineID, Role: RoleAssistant, Kind: kind,
		OriginChannel: channel, PackID: packID, RunID: rec.runID, Payload: payload,
	})
	if err != nil {
		s.failRun(rec, tl, "store_error", err.Error())
		return
	}
	tl.ActiveRunID = ""
	if err := s.repo.UpdateTimelineCAS(ctx, tl); errors.Is(err, ErrSessionConflict) {
		if latest, lErr := s.repo.GetOrCreateTimeline(ctx, tl.TenantID, tl.UserID); lErr == nil {
			latest.ActiveDraftRef = tl.ActiveDraftRef
			latest.FocusByPack = tl.FocusByPack
			latest.ActiveRunID = ""
			_ = s.repo.UpdateTimelineCAS(ctx, latest)
			tl = latest
		}
	}
	rec.emit(TimelineSSEEvent{Type: "final", PackID: packID, Message: msg, Timeline: tl}, s.now())
	rec.finish("completed", s.now())
}

func (s *TimelineService) failRun(rec *timelineRunRecord, tl *EmployeeTimeline, code, message string) {
	tl.ActiveRunID = ""
	_ = s.repo.UpdateTimelineCAS(context.Background(), tl)
	rec.emit(TimelineSSEEvent{Type: "error", Code: code, Message: message}, s.now())
	rec.finish("failed", s.now())
}

func (s *TimelineService) finishCanceled(rec *timelineRunRecord, tl *EmployeeTimeline) {
	tl.ActiveRunID = ""
	_ = s.repo.UpdateTimelineCAS(context.Background(), tl)
	rec.emit(TimelineSSEEvent{Type: "error", Code: "canceled", Message: "已停止当前生成"}, s.now())
	rec.finish("canceled", s.now())
}
