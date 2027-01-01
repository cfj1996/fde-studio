package bizsession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

func (o *Orchestrator) snapshotLocked(rec *sessionRecord) *BizSessionState {
	msgs := make([]BizSessionMessage, len(rec.messages))
	copy(msgs, rec.messages)
	st := &BizSessionState{
		SessionID:      rec.id,
		PackID:         rec.packID,
		PackVersion:    rec.packVersion,
		Slot:           rec.slot,
		UpstreamUserID: rec.upstreamUserID,
		Degraded:       rec.degraded,
		OAuthRequired:  rec.oauthRequired,
		Messages:       msgs,
	}
	if rec.activeDraft != nil {
		st.ActiveDraftID = rec.activeDraft.DraftID
		st.ActiveDraftRevision = rec.activeDraft.Revision
		if rec.degraded {
			st.FallbackPrompt = computeFallbackPrompt(rec.activeDraft)
		} else {
			st.A2UIForm = rec.activeDraft.A2UIForm
		}
	}
	return st
}

func cloneCandidates(in []DisambiguateCandidate) []DisambiguateCandidate {
	out := make([]DisambiguateCandidate, len(in))
	for i, c := range in {
		fields := make(map[string]string, len(c.Fields))
		for k, v := range c.Fields {
			fields[k] = v
		}
		out[i] = DisambiguateCandidate{ID: c.ID, Label: c.Label, Fields: fields}
	}
	return out
}

func (o *Orchestrator) appendMsgLocked(rec *sessionRecord, role, kind, content string) {
	rec.messages = append(rec.messages, BizSessionMessage{
		ID:        newID("msg"),
		Role:      role,
		Kind:      kind,
		Content:   content,
		CreatedAt: o.now().UTC().Format(time.RFC3339),
	})
}

func (o *Orchestrator) appendFallbackPromptLocked(rec *sessionRecord, fp *FallbackPrompt) {
	rec.messages = append(rec.messages, BizSessionMessage{
		ID:             newID("msg"),
		Role:           RoleAssistant,
		Kind:           KindFallbackQuestion,
		Content:        fp.Hint,
		CreatedAt:      o.now().UTC().Format(time.RFC3339),
		FallbackPrompt: fp,
	})
}

func computeFallbackPrompt(dv *DraftView) *FallbackPrompt {
	if dv == nil {
		return nil
	}
	for _, sec := range dv.Draft.Sections {
		for _, fieldName := range sec.Missing {
			if _, bound := sec.UpstreamBind[fieldName]; bound {
				continue
			}
			title, hint, opts := fieldMetaFromForm(dv.A2UIForm, sec.Aspect, fieldName)
			title = firstNonBlank(title, fieldName)
			return &FallbackPrompt{
				SectionAspect: sec.Aspect,
				Field:         fieldName,
				Title:         title,
				Hint:          firstNonBlank(hint, "请输入"+title),
				Options:       opts,
			}
		}
	}
	return nil
}

func fieldMetaFromForm(form *A2UIForm, aspect, fieldName string) (string, string, []string) {
	if form == nil {
		return "", "", nil
	}
	for _, sec := range form.Sections {
		if sec.Aspect != aspect {
			continue
		}
		for _, f := range sec.Fields {
			if f.Name == fieldName {
				opts := make([]string, 0, len(f.Options))
				for _, o := range f.Options {
					opts = append(opts, o.Label)
				}
				return f.Label, f.Help, opts
			}
		}
	}
	return "", "", nil
}

func buildParseContextLocked(rec *sessionRecord) ParseContext {
	pctx := ParseContext{
		PackID:            rec.packID,
		Operations:        rec.operations,
		HasActiveDraft:    rec.activeDraft != nil,
		HasPendingConfirm: hasPendingConfirmLocked(rec),
		PendingCandidates: rec.pendingCandidates,
		ActiveFocus:       rec.activeFocus,
	}
	if rec.activeDraft != nil {
		pctx.ActiveSections = rec.activeDraft.Draft.Sections
	}
	return pctx
}

func hasPendingConfirmLocked(rec *sessionRecord) bool {
	for i := len(rec.messages) - 1; i >= 0; i-- {
		if m := rec.messages[i]; m.Kind == KindConfirmDiff && !m.ConfirmSuperseded && !m.ConfirmExecuted {
			return true
		}
	}
	return false
}

func supersedePendingConfirmsLocked(rec *sessionRecord) {
	for i := range rec.messages {
		if rec.messages[i].Kind == KindConfirmDiff && !rec.messages[i].ConfirmExecuted {
			rec.messages[i].ConfirmSuperseded = true
		}
	}
}

func validateConfirmCardStateLocked(rec *sessionRecord, token string) error {
	for _, m := range rec.messages {
		if m.Kind == KindConfirmDiff && m.Confirm != nil && m.Confirm.ConfirmToken == token {
			if m.ConfirmExecuted {
				return ErrConfirmTokenReplayed
			}
			if m.ConfirmSuperseded {
				return fmt.Errorf("%w: confirmation card superseded by newer draft edits", ErrBadRequest)
			}
		}
	}
	return nil
}

func markConfirmExecutedLocked(rec *sessionRecord, token string) {
	for i := range rec.messages {
		if rec.messages[i].Kind == KindConfirmDiff && rec.messages[i].Confirm != nil && rec.messages[i].Confirm.ConfirmToken == token {
			rec.messages[i].ConfirmExecuted = true
		}
	}
}

func mapValuesToPatches(aspect string, values map[string]any) []DraftPatch {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	patches := make([]DraftPatch, 0, len(keys))
	for _, k := range keys {
		patches = append(patches, DraftPatch{SectionAspect: aspect, Field: k, Value: values[k]})
	}
	return patches
}

func aspectForOp(ops []OperationSummary, opID string) string {
	for _, op := range ops {
		if op.ID == opID {
			return op.Aspect
		}
	}
	return ""
}

func updateFocusFromReportLocked(rec *sessionRecord, rep *ExecutionReport) {
	if rep == nil {
		return
	}
	for _, st := range rep.Steps {
		if pid, ok := st.Output["product_id"]; ok && fmtVal(pid) != "" {
			rec.activeFocus = &FocusItem{PackID: rec.packID, ObjectID: "mall.product", Key: fmtVal(pid)}
			return
		}
	}
}

func updateFocusFromReadLocked(rec *sessionRecord, res *ReadResultView) {
	if m, ok := res.Data.(map[string]any); ok {
		if id := firstNonBlank(fmtVal(m["id"]), fmtVal(m["product_id"])); id != "" {
			rec.activeFocus = &FocusItem{PackID: rec.packID, ObjectID: "mall.product", Key: id, Display: fmtVal(m["name"])}
		}
	}
}

func fmtVal(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func formatExecutionSummary(rep *ExecutionReport) string {
	if rep == nil {
		return "执行完成。"
	}
	if rep.ReadbackVerified {
		return fmt.Sprintf("保存成功（状态：%s），已完成上游回读核实。", rep.Status)
	}
	return fmt.Sprintf("执行结束（状态：%s），请核实执行结果。", rep.Status)
}

func formatReadSummary(res *ReadResultView) string {
	if m, ok := res.Data.(map[string]any); ok && m["name"] != nil {
		return fmt.Sprintf("已查到商品：%v（ID: %v）。", m["name"], m["id"])
	}
	return fmt.Sprintf("查询操作 %s 已完成。", res.OpID)
}

func newID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (o *Orchestrator) lockOwnedSession(ctx context.Context, caller CallerIdentity, sessionID string) (*sessionRecord, error) {
	uid, tid := strings.TrimSpace(caller.UserID), strings.TrimSpace(caller.TenantID)
	if uid == "" || tid == "" {
		return nil, ErrUnauthorized
	}
	sid := strings.TrimSpace(sessionID)
	o.mu.RLock()
	rec, ok := o.sessions[sid]
	o.mu.RUnlock()
	if !ok {
		if o.repo == nil {
			return nil, ErrNotFound
		}
		snap, err := o.repo.Load(ctx, sid)
		if err != nil {
			return nil, err
		}
		loaded := recordFromSnapshot(snap)
		o.mu.Lock()
		o.evictSessionsLocked()
		if existing, exists := o.sessions[sid]; exists {
			rec = existing
		} else {
			o.sessions[sid] = loaded
			rec = loaded
		}
		o.mu.Unlock()
	}
	rec.mu.Lock()
	if o.repo != nil {
		if snap, err := o.repo.Load(ctx, sid); err == nil && snap != nil && snap.Version > rec.version {
			applySnapshotLocked(rec, snap)
		}
	}
	if rec.userID != uid || rec.tenantID != tid {
		rec.mu.Unlock()
		return nil, ErrForbidden
	}
	return rec, nil
}

func (o *Orchestrator) commitAndUnlock(ctx context.Context, rec *sessionRecord) (*BizSessionState, error) {
	snap := o.snapshotLocked(rec)
	err := o.persistLocked(ctx, rec)
	rec.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func (o *Orchestrator) persistLocked(ctx context.Context, rec *sessionRecord) error {
	if o.repo == nil || rec == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	snap := toSnapshotLocked(rec, o.now().UTC())
	if err := o.repo.Save(ctx, snap); err != nil {
		return err
	}
	rec.version = snap.Version
	return nil
}

func (o *Orchestrator) handleOAuthErrLocked(rec *sessionRecord, err error, reason string) bool {
	if !errors.Is(err, ErrOAuthReconnectRequired) {
		return false
	}
	rec.oauthRequired = true
	o.appendMsgLocked(rec, RoleAssistant, KindOAuthPrompt, reason)
	return true
}
