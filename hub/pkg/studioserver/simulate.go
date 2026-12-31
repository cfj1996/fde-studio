package studioserver

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

const (
	placeholderBaseURL = "http://127.0.0.1:1"
	maxSimSessions     = 64
)

type simSession struct {
	mu             sync.Mutex
	id             string
	packDir        string
	baseURL        string
	hasLiveBaseURL bool
	lastUsed       time.Time
	pack           *bizpack.Pack
	exec           *engine.Executor
	audit          *engine.MemoryAuditSink
	tokens         *memoryTokenProvider
	principal      engine.Principal
	sessCtx        *engine.SessionContext
	draft          *engine.SessionPlanDraft
}

// SimulateTurn runs one interactive Ops Simulator turn backed by engine.Executor
// using in-memory confirm storage, audit sink, and ephemeral local tokens.
func (s *Service) SimulateTurn(ctx context.Context, req SimulateTurnRequest, localToken string) (*SimulateTurnResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	sess, err := s.getOrCreateSimSession(cleanDir, req.SessionID, req.BaseURL, localToken)
	if err != nil {
		return nil, err
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.lastUsed = s.now().UTC()

	if strings.TrimSpace(localToken) != "" {
		sess.tokens.Set(localToken)
	}
	mergeContextParams(sess.sessCtx, req.ContextParams)
	permKeys := resolveSimPermissions(ctx, sess, req.PermissionKeys)

	visible := sess.exec.Catalog().VisibleOperations(ctx, sess.principal, permKeys)
	visibleIDs := make([]string, 0, len(visible))
	for _, op := range visible {
		visibleIDs = append(visibleIDs, op.ID)
	}
	trace := []TraceStep{{
		Stage:   "permission_prune",
		Status:  "ok",
		Summary: fmt.Sprintf("可见操作 %d/%d（已按权限键裁剪）", len(visible), len(sess.pack.Operations)),
		Detail:  map[string]any{"visible_ops": visibleIDs, "permission_keys": permKeys},
	}}

	if strings.TrimSpace(req.ConfirmToken) != "" {
		return handleConfirmTurn(ctx, sess, req, permKeys, localToken, trace), nil
	}
	if req.DraftPatch != nil || req.FinishDraft {
		return handleDraftTurn(ctx, sess, req, permKeys, visible, localToken, trace), nil
	}
	return handleMessageTurn(ctx, sess, req, permKeys, visible, localToken, trace), nil
}

func (s *Service) getOrCreateSimSession(cleanDir, sessionID, rawBaseURL, localToken string) (*simSession, error) {
	baseURL := strings.TrimSpace(rawBaseURL)
	s.simMu.Lock()
	defer s.simMu.Unlock()

	if sessionID != "" {
		if existing, ok := s.sessions[sessionID]; ok && existing.packDir == cleanDir && (baseURL == "" || existing.baseURL == baseURL) {
			return existing, nil
		}
	}
	if sessionID == "" {
		sessionID = newSessionID()
	}

	sess, err := s.newSimSession(cleanDir, sessionID, baseURL, localToken)
	if err != nil {
		return nil, err
	}
	if len(s.sessions) >= maxSimSessions {
		s.evictOldestSessionLocked()
	}
	s.sessions[sessionID] = sess
	return sess, nil
}

func (s *Service) newSimSession(cleanDir, sessionID, baseURL, localToken string) (*simSession, error) {
	pack, err := bizpack.LoadDir(os.DirFS(cleanDir))
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "pack_load_failed", Message: err.Error()}
	}
	effectiveURL, hasLive := baseURL, true
	if effectiveURL == "" {
		effectiveURL, hasLive = placeholderBaseURL, false
	}
	secret := make([]byte, engine.MinConfirmSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return nil, &ServiceError{Status: http.StatusInternalServerError, Code: "random_failed", Message: err.Error()}
	}
	tokProv := newMemoryTokenProvider(localToken)
	auditSink := engine.NewMemoryAuditSink()
	exec, err := engine.NewExecutor(pack, engine.RuntimeConfig{
		BaseURL:         effectiveURL,
		AllowPrivateNet: true,
		ConfirmSecret:   secret,
		Tokens:          tokProv,
		Audit:           auditSink,
		Now:             s.now,
	}, engine.NewMemoryConfirmStore())
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "executor_init_failed", Message: err.Error()}
	}
	return &simSession{
		id:             sessionID,
		packDir:        cleanDir,
		baseURL:        baseURL,
		hasLiveBaseURL: hasLive,
		lastUsed:       s.now().UTC(),
		pack:           pack,
		exec:           exec,
		audit:          auditSink,
		tokens:         tokProv,
		principal: engine.Principal{
			TenantID:     "studio-sim",
			FDEUserID:    "studio-dev",
			UpstreamUser: "studio-dev",
			SessionID:    sessionID,
			PolicyEpoch:  1,
		},
		sessCtx: &engine.SessionContext{EnvParams: make(map[string]any)},
	}, nil
}

func (s *Service) evictOldestSessionLocked() {
	var oldestID string
	var oldestTime time.Time
	for id, sess := range s.sessions {
		if oldestID == "" || sess.lastUsed.Before(oldestTime) {
			oldestID = id
			oldestTime = sess.lastUsed
		}
	}
	if oldestID != "" {
		delete(s.sessions, oldestID)
	}
}

func handleConfirmTurn(
	ctx context.Context,
	sess *simSession,
	req SimulateTurnRequest,
	permKeys []string,
	localToken string,
	trace []TraceStep,
) *SimulateTurnResponse {
	if sess.draft == nil {
		trace = append(trace, TraceStep{Stage: "http_commit", Status: "blocked", Summary: "当前会话不存在待确认草稿"})
		return &SimulateTurnResponse{SessionID: sess.id, Reply: "当前没有待确认的操作草稿，请先发起操作。", Trace: trace}
	}
	auditBefore := len(sess.audit.Events())
	report, err := sess.exec.ConfirmAndExecute(ctx, sess.principal, sess.sessCtx, sess.draft, strings.TrimSpace(req.ConfirmToken), permKeys)
	if err != nil {
		msg := redactSecret(err.Error(), localToken)
		trace = append(trace, TraceStep{Stage: "http_commit", Status: "error", Summary: "确认执行失败", Detail: msg})
		return &SimulateTurnResponse{SessionID: sess.id, Reply: "执行失败：" + msg, Trace: trace}
	}

	newAudits := sess.audit.Events()[auditBefore:]
	commitStatus := "ok"
	if report.Status != engine.DraftCompleted {
		commitStatus = "error"
	}
	trace = append(trace, TraceStep{
		Stage:   "http_commit",
		Status:  commitStatus,
		Summary: fmt.Sprintf("执行完成（status=%s，步骤=%d，审计事件=%d）", report.Status, len(report.Steps), len(newAudits)),
		Detail:  map[string]any{"status": report.Status, "steps": report.Steps, "audit_events": len(newAudits)},
	})
	trace = append(trace, buildReadbackTrace(report))
	if report.Status == engine.DraftCompleted {
		sess.draft = nil
	}
	return &SimulateTurnResponse{
		SessionID:       sess.id,
		Reply:           fmt.Sprintf("已完成执行（共 %d 步，状态：%s）。", len(report.Steps), report.Status),
		ExecutionReport: report,
		Trace:           trace,
	}
}

func handleDraftTurn(
	ctx context.Context,
	sess *simSession,
	req SimulateTurnRequest,
	permKeys []string,
	visible []engine.OperationSummary,
	localToken string,
	trace []TraceStep,
) *SimulateTurnResponse {
	if sess.draft == nil && strings.TrimSpace(req.Message) != "" {
		openResp := handleMessageTurn(ctx, sess, req, permKeys, visible, localToken, trace)
		if sess.draft == nil {
			return openResp
		}
		trace = openResp.Trace
	}
	if sess.draft == nil {
		trace = append(trace, TraceStep{Stage: "draft_compose", Status: "blocked", Summary: "未找到活跃草稿"})
		return &SimulateTurnResponse{SessionID: sess.id, Reply: "请先通过对话打开草稿后再提交修改。", Trace: trace}
	}
	if req.DraftPatch != nil {
		if err := sess.exec.Drafts().PatchDraft(ctx, sess.draft, sess.draft.Revision, toEnginePatches(req.DraftPatch)); err != nil {
			msg := redactSecret(err.Error(), localToken)
			trace = append(trace, TraceStep{Stage: "draft_compose", Status: "error", Summary: "更新草稿失败", Detail: msg})
			return &SimulateTurnResponse{SessionID: sess.id, Reply: "草稿更新失败：" + msg, Trace: trace}
		}
		trace = append(trace, TraceStep{
			Stage:   "draft_compose",
			Status:  "ok",
			Summary: fmt.Sprintf("已更新区块 %s（revision=%d）", req.DraftPatch.SectionAspect, sess.draft.Revision),
			Detail:  map[string]any{"draft_id": sess.draft.ID, "revision": sess.draft.Revision},
		})
	}
	celStep, ruleErrCount, missingCount := buildCELTrace(sess.draft)
	trace = append(trace, celStep)
	form, _ := sess.exec.Drafts().ProjectA2UI(ctx, sess.draft)
	if !req.FinishDraft {
		return &SimulateTurnResponse{
			SessionID: sess.id,
			Reply:     fmt.Sprintf("草稿已更新（待补字段 %d 项，规则告警 %d 项）。", missingCount, ruleErrCount),
			A2UIForm:  form,
			Trace:     trace,
		}
	}
	return finishDraftForConfirm(ctx, sess, form, localToken, trace)
}

func finishDraftForConfirm(
	ctx context.Context,
	sess *simSession,
	form *engine.A2UIForm,
	localToken string,
	trace []TraceStep,
) *SimulateTurnResponse {
	confirmMsg, err := sess.exec.Confirm().BuildConfirmMessage(ctx, sess.principal, sess.draft)
	if err != nil {
		msg := redactSecret(err.Error(), localToken)
		trace = append(trace, TraceStep{
			Stage:   "confirm_diff",
			Status:  "blocked",
			Summary: "草稿未满足提交条件，已阻断生成确认卡",
			Detail:  msg,
		})
		return &SimulateTurnResponse{SessionID: sess.id, Reply: "请先修正表单规则或补齐必填项：" + msg, A2UIForm: form, Trace: trace}
	}
	trace = append(trace, TraceStep{
		Stage:   "confirm_diff",
		Status:  "ok",
		Summary: fmt.Sprintf("已生成差异确认卡（%d 项变更，高风险=%v），等待人工点击确认", len(confirmMsg.Rows), confirmMsg.HasHighRisk),
		Detail: map[string]any{
			"draft_id":      confirmMsg.DraftID,
			"revision":      confirmMsg.DraftRevision,
			"has_high_risk": confirmMsg.HasHighRisk,
			"row_count":     len(confirmMsg.Rows),
		},
	})
	return &SimulateTurnResponse{
		SessionID: sess.id,
		Reply:     "请核对差异确认卡，确认无误后点击确认执行写操作。",
		A2UIForm:  form,
		Confirm:   confirmMsg,
		Trace:     trace,
	}
}

func handleMessageTurn(
	ctx context.Context,
	sess *simSession,
	req SimulateTurnRequest,
	permKeys []string,
	visible []engine.OperationSummary,
	localToken string,
	trace []TraceStep,
) *SimulateTurnResponse {
	allowed, denied := selectOpsForMessage(ctx, sess, permKeys, visible, req.Message)
	if len(denied) > 0 && len(allowed) == 0 {
		trace[0] = TraceStep{
			Stage:   "permission_prune",
			Status:  "blocked",
			Summary: fmt.Sprintf("权限不足，已裁剪操作：%s", strings.Join(denied, ", ")),
			Detail:  map[string]any{"denied_ops": denied, "permission_keys": permKeys},
		}
		return &SimulateTurnResponse{SessionID: sess.id, Reply: "当前账号缺少该操作所需的权限键，已被权限裁剪拦截。", Trace: trace}
	}
	if len(allowed) == 0 {
		return &SimulateTurnResponse{
			SessionID: sess.id,
			Reply:     "未匹配到可执行操作，请描述具体业务动作（例如「配置等级价」或「创建商品并带等级价格」）。",
			Trace:     trace,
		}
	}
	if len(allowed) == 1 {
		if op := findPackOp(sess.pack, allowed[0]); op != nil && !sess.exec.Catalog().IsWrite(op.ID) && op.Commit == nil {
			prepOut, prepErr := engine.RunPrepare(ctx, sess.pack, sess.exec.Requests(), nil, sess.principal, op, map[string]any{}, sess.sessCtx)
			if prepErr == nil && prepOut != nil {
				var data any = prepOut.Steps
				if len(prepOut.Vars) > 0 {
					data = prepOut.Vars
				}
				view, _ := sess.exec.Drafts().ProjectA2UIView(ctx, op.ID, data)
				if view != nil {
					trace = append(trace, TraceStep{
						Stage:   "a2ui_view",
						Status:  "ok",
						Summary: fmt.Sprintf("已投影只读视图 %s（%d 个展示块）", view.ViewID, len(view.Blocks)),
						Detail:  map[string]any{"view_id": view.ViewID, "blocks": len(view.Blocks)},
					})
					return &SimulateTurnResponse{
						SessionID: sess.id,
						Reply:     fmt.Sprintf("已为你渲染只读视图「%s」。", view.Title),
						A2UIView:  view,
						Trace:     trace,
					}
				}
			}
		}
	}
	draft, err := sess.exec.Drafts().OpenDraftWithPermissions(ctx, sess.principal, permKeys, sess.sessCtx, allowed, nil)
	if err != nil {
		msg := redactSecret(err.Error(), localToken)
		trace = append(trace, TraceStep{Stage: "draft_compose", Status: "error", Summary: "草稿编排失败", Detail: msg})
		return &SimulateTurnResponse{SessionID: sess.id, Reply: "草稿初始化失败：" + msg, Trace: trace}
	}
	sess.draft = draft
	aspects := make([]string, 0, len(draft.Sections))
	for _, sec := range draft.Sections {
		aspects = append(aspects, sec.Aspect)
	}
	trace = append(trace, TraceStep{
		Stage:   "draft_compose",
		Status:  "ok",
		Summary: fmt.Sprintf("已编排 %d 个草稿区块：%s", len(draft.Sections), strings.Join(aspects, " -> ")),
		Detail:  map[string]any{"draft_id": draft.ID, "operations": allowed, "aspects": aspects},
	})
	celStep, _, _ := buildCELTrace(draft)
	trace = append(trace, celStep)
	form, _ := sess.exec.Drafts().ProjectA2UI(ctx, draft)
	return &SimulateTurnResponse{
		SessionID: sess.id,
		Reply:     fmt.Sprintf("已为你打开「%s」表单，请填写并提交预览差异确认卡。", strings.Join(aspects, " + ")),
		A2UIForm:  form,
		Trace:     trace,
	}
}

func findPackOp(pack *bizpack.Pack, opID string) *bizpack.Operation {
	if pack == nil {
		return nil
	}
	for i := range pack.Operations {
		if pack.Operations[i].ID == opID {
			return &pack.Operations[i]
		}
	}
	return nil
}
