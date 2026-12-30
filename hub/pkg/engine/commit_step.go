package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type sectionCommitState struct {
	op          *bizpack.Operation
	input       map[string]any
	prepMap     map[string]any
	draftMap    map[string]any
	celCtx      map[string]any
	envCtx      map[string]any
	beforeObj   map[string]any
	commitParam map[string]any
}

func (e *Executor) executeSection(
	ctx context.Context,
	principal Principal,
	sess *SessionContext,
	draft *SessionPlanDraft,
	confirmRec *ConfirmRecord,
	stepIdx int,
	sec DraftSection,
	outputsByAspect map[string]map[string]any,
	resolvedByAspect map[string]map[string]any,
) (StepOutcome, map[string]any) {
	out := StepOutcome{Aspect: sec.Aspect, OpID: sec.OpID}
	st, err := e.prepareSectionCommitState(ctx, principal, sess, draft, sec, outputsByAspect, resolvedByAspect)
	if err != nil {
		out.Status, out.Error = StepFailedDefinite, err.Error()
		return out, nil
	}
	resolvedByAspect[sec.Aspect] = st.input

	idemKey := deriveStepIdempotencyKey(e.cfg.ConfirmSecret, confirmRec.TokenID, sec.OpID, stepIdx)
	baseAudit := e.newSectionAuditEvent(principal, draft, confirmRec, sec, stepIdx, idemKey, st.input)
	if err := recordWriteIntent(ctx, e.cfg.Audit, baseAudit); err != nil {
		out.Status, out.Error = StepFailedDefinite, err.Error()
		return out, nil
	}

	writeRes, writeStatus, writeErr := e.invokeCommitRequest(ctx, principal, sec.OpID, st, idemKey, baseAudit)
	if writeErr != nil {
		out.Status, out.Error = writeStatus, writeErr.Error()
		return out, nil
	}
	stepOutput, err := e.evalCommitOutput(ctx, st, writeRes)
	if err != nil {
		out.Status, out.Error = StepUnknownOutcome, err.Error()
		return out, nil
	}
	out.Output = stepOutput
	e.updateSessionFocus(sess, st.op, st.input, stepOutput, nil)

	rbData, rbVerified, rbErr := e.runSectionReadback(ctx, principal, st, writeRes, stepOutput, baseAudit)
	if rbErr != nil {
		out.Status, out.ReadbackVerified, out.Error = StepUnknownOutcome, false, rbErr.Error()
		return out, nil
	}
	out.ReadbackVerified = rbVerified
	if rbMap, ok := rbData.(map[string]any); ok {
		e.updateSessionFocus(sess, st.op, st.input, stepOutput, rbMap)
	}
	out.Status = StepSucceeded
	return out, buildRecommendationVars(st, stepOutput, rbData, writeRes.Data)
}

func (e *Executor) invokeCommitRequest(ctx context.Context, principal Principal, opID string, st *sectionCommitState, idemKey string, baseAudit AuditEvent) (*RequestResult, StepOutcomeStatus, error) {
	writeRes, writeErr := e.requests.Execute(ctx, principal, st.op.Commit.Call, st.commitParam, st.envCtx, idemKey)
	if writeErr != nil {
		status := e.classifyWriteError(ctx, principal.TenantID, opID, writeErr)
		resAudit := baseAudit
		resAudit.Timestamp = e.cfg.Now().UTC()
		resAudit.ErrorMessage = writeErr.Error()
		if status == StepUnknownOutcome {
			resAudit.Status = "unknown_outcome"
		} else {
			resAudit.Status = "failed"
		}
		_ = recordWriteResult(ctx, e.cfg.Audit, resAudit)
		return nil, status, writeErr
	}
	e.resetDrift(opID)
	okAudit := baseAudit
	okAudit.Timestamp = e.cfg.Now().UTC()
	okAudit.Status = "succeeded"
	_ = recordWriteResult(ctx, e.cfg.Audit, okAudit)
	return writeRes, StepSucceeded, nil
}

func buildRecommendationVars(st *sectionCommitState, stepOutput map[string]any, rbData, writeData any) map[string]any {
	return map[string]any{
		"input":    st.input,
		"prepare":  st.prepMap,
		"draft":    st.draftMap,
		"commit":   map[string]any{"output": stepOutput},
		"output":   stepOutput,
		"readback": rbData,
		"data":     writeData,
		"ctx":      st.celCtx,
	}
}

func (e *Executor) prepareSectionCommitState(
	ctx context.Context,
	principal Principal,
	sess *SessionContext,
	draft *SessionPlanDraft,
	sec DraftSection,
	outputsByAspect map[string]map[string]any,
	resolvedByAspect map[string]map[string]any,
) (*sectionCommitState, error) {
	op := e.opsByID[sec.OpID]
	resolvedInput, err := resolveSectionUpstreamInput(sec, outputsByAspect)
	if err != nil {
		return nil, err
	}
	prepMap := buildSectionPrepareMap(op, sec.Prepare)
	draftMap := buildDraftAspectsMap(draft, op)
	for asp, vals := range resolvedByAspect {
		draftMap[asp] = deepCloneMap(vals)
	}
	draftMap[sec.Aspect] = deepCloneMap(resolvedInput)

	envCtx := sess.envParamsClone()
	if len(envCtx) == 0 && len(draft.envParams) > 0 {
		envCtx = deepCloneMap(draft.envParams)
	}
	celCtx := (&SessionContext{EnvParams: envCtx}).toCELMapAt(e.pack.Manifest.ID, e.cfg.Now())
	if sess != nil {
		celCtx = sess.toCELMapAt(e.pack.Manifest.ID, e.cfg.Now())
	}

	st := &sectionCommitState{
		op:       op,
		input:    resolvedInput,
		prepMap:  prepMap,
		draftMap: draftMap,
		celCtx:   celCtx,
		envCtx:   envCtx,
	}
	if op.Commit.Mode == "read_modify_write" {
		if err := e.prepareReadModifyWrite(ctx, principal, sec, st); err != nil {
			return nil, err
		}
		return st, nil
	}
	if err := e.recheckSectionRules(ctx, st); err != nil {
		return nil, err
	}
	commitParams, err := e.evalParamMap(ctx, op.Commit.With, st.evalScope(nil))
	if err != nil {
		return nil, fmt.Errorf("engine: commit.with for %q: %w", op.ID, err)
	}
	st.commitParam = commitParams
	return st, nil
}

func resolveSectionUpstreamInput(sec DraftSection, outputsByAspect map[string]map[string]any) (map[string]any, error) {
	resolved := nonNilMap(deepCloneMap(sec.Values))
	for _, field := range sortedStringKeys(sec.UpstreamBind) {
		bind := sec.UpstreamBind[field]
		upOut, ok := outputsByAspect[bind.FromAspect]
		if !ok {
			return nil, fmt.Errorf("engine: missing upstream output from aspect %q for %s.%s", bind.FromAspect, sec.Aspect, field)
		}
		val, exists := upOut[bind.OutputField]
		if !exists || val == nil {
			return nil, fmt.Errorf("engine: missing upstream field %q.%q for %s.%s", bind.FromAspect, bind.OutputField, sec.Aspect, field)
		}
		resolved[field] = deepCloneValue(val)
	}
	return resolved, nil
}

func (e *Executor) recheckSectionRules(ctx context.Context, st *sectionCommitState) error {
	scope := st.evalScope(nil)
	for _, rule := range st.op.Rules {
		ok, err := e.eval.EvalBool(ctx, rule.Expr, scope)
		if err != nil {
			return fmt.Errorf("engine: rule %q failed before commit: %w", rule.ID, err)
		}
		if !ok {
			return fmt.Errorf("engine: rule %q violated before commit: %s", rule.ID, rule.Message)
		}
	}
	return nil
}

func (e *Executor) prepareReadModifyWrite(ctx context.Context, principal Principal, sec DraftSection, st *sectionCommitState) error {
	loadReqID, loadWith, err := resolveRMWLoadSpec(st.op)
	if err != nil {
		return err
	}
	loadReq, ok := e.reqsByID[loadReqID]
	if !ok {
		return fmt.Errorf("engine: unknown read_modify_write load request %q", loadReqID)
	}
	if loadReq.Effect != "read" {
		return fmt.Errorf("engine: read_modify_write load request %q must have effect: read", loadReq.ID)
	}
	loadParams, err := e.evalParamMap(ctx, loadWith, st.evalScope(nil))
	if err != nil {
		return fmt.Errorf("engine: evaluate load params for %q: %w", loadReq.ID, err)
	}
	freshRes, err := e.requests.Execute(ctx, principal, loadReq.ID, loadParams, st.envCtx, "")
	if err != nil {
		e.maybeRecordDrift(ctx, principal.TenantID, st.op.ID, err)
		return fmt.Errorf("engine: read_modify_write load %q: %w", loadReq.ID, err)
	}
	if freshRes.Raw == nil {
		return fmt.Errorf("engine: read_modify_write load %q did not return keep_raw DTO", loadReq.ID)
	}
	if err := e.verifyPrecheckAndLock(ctx, sec, st, freshRes); err != nil {
		return err
	}
	if st.op.Commit.LoadStep != "" {
		st.prepMap[st.op.Commit.LoadStep] = freshRes.Data
	}
	if err := e.recheckSectionRules(ctx, st); err != nil {
		return err
	}
	if m, ok := freshRes.Data.(map[string]any); ok {
		st.beforeObj = deepCloneMap(m)
	} else {
		st.beforeObj = deepCloneMap(freshRes.Raw)
	}
	patched, err := ApplyReadModifyWritePatch(ctx, e.eval, freshRes.Raw, st.op.Commit.Patch, st.evalScope(freshRes.Raw))
	if err != nil {
		return err
	}
	if len(st.op.Commit.With) > 0 {
		params, err := e.evalParamMap(ctx, st.op.Commit.With, st.evalScope(patched))
		if err != nil {
			return fmt.Errorf("engine: commit.with for %q: %w", st.op.ID, err)
		}
		st.commitParam = params
	} else {
		st.commitParam = map[string]any{"payload": patched}
	}
	return nil
}

func resolveRMWLoadSpec(op *bizpack.Operation) (string, map[string]string, error) {
	if op.Commit.LoadCall != "" {
		return op.Commit.LoadCall, op.Commit.LoadWith, nil
	}
	if op.Commit.LoadStep != "" && op.Prepare != nil {
		for _, step := range op.Prepare.Steps {
			if step.ID == op.Commit.LoadStep && step.Call != "" {
				return step.Call, step.With, nil
			}
		}
	}
	return "", nil, fmt.Errorf("engine: read_modify_write op %q missing load_step/load_call", op.ID)
}

func (e *Executor) verifyPrecheckAndLock(ctx context.Context, sec DraftSection, st *sectionCommitState, freshRes *RequestResult) error {
	var beforeRaw map[string]any
	var beforeDecoded any
	if sec.Prepare != nil && st.op.Commit.LoadStep != "" {
		beforeRaw = sec.Prepare.RawSteps[st.op.Commit.LoadStep]
		beforeDecoded = sec.Prepare.Steps[st.op.Commit.LoadStep]
	}
	if beforeRaw != nil && st.op.Commit.OptimisticLock != nil {
		if err := VerifyOptimisticLock(st.op.Commit.OptimisticLock, beforeRaw, freshRes.Raw); err != nil {
			return err
		}
	}
	pre := st.op.Precheck
	if pre == nil || (pre.Enabled != nil && !*pre.Enabled) {
		return nil
	}
	if beforeRaw != nil && strings.TrimSpace(pre.VersionField) != "" {
		if err := VerifyOptimisticLock(&bizpack.OptimisticLock{Field: pre.VersionField}, beforeRaw, freshRes.Raw); err != nil {
			return err
		}
	}
	if strings.TrimSpace(pre.Expect) != "" {
		scope := map[string]any{
			"input":    st.input,
			"prepare":  st.prepMap,
			"precheck": freshRes.Data,
			"current":  freshRes.Data,
			"before":   beforeDecoded,
			"ctx":      st.celCtx,
		}
		ok, err := e.eval.EvalBool(ctx, pre.Expect, scope)
		if err != nil || !ok {
			return &UpstreamError{Category: ErrConflict, Status: http.StatusConflict, Message: "precheck expectation failed"}
		}
	}
	return nil
}

func (e *Executor) evalCommitOutput(ctx context.Context, st *sectionCommitState, writeRes *RequestResult) (map[string]any, error) {
	expr := strings.TrimSpace(st.op.Commit.OutputExpr)
	if expr == "" {
		expr = strings.TrimSpace(st.op.OutputExpr)
	}
	if expr == "" {
		if m, ok := writeRes.Data.(map[string]any); ok {
			return deepCloneMap(m), nil
		}
		return map[string]any{}, nil
	}
	scope := st.evalScope(writeRes.Raw)
	scope["data"] = writeRes.Data
	val, err := e.eval.Eval(ctx, expr, scope)
	if err != nil {
		return nil, fmt.Errorf("engine: commit output_expr for %q: %w", st.op.ID, err)
	}
	if m, ok := val.(map[string]any); ok {
		return deepCloneMap(m), nil
	}
	return map[string]any{"value": val}, nil
}

func (e *Executor) classifyWriteError(ctx context.Context, tenantID, opID string, err error) StepOutcomeStatus {
	var uErr *UpstreamError
	if errors.As(err, &uErr) {
		if uErr.Category == ErrSchemaDrift {
			e.recordDrift(ctx, tenantID, opID, uErr.Error())
			if uErr.Status >= 400 && uErr.Status < 500 {
				return StepFailedDefinite
			}
			return StepUnknownOutcome
		}
		switch uErr.Category {
		case ErrAuthExpired, ErrPermissionDenied, ErrConflict, ErrValidationFailed:
			return StepFailedDefinite
		default:
			return StepUnknownOutcome
		}
	}
	return StepUnknownOutcome
}

func (e *Executor) maybeRecordDrift(ctx context.Context, tenantID, opID string, err error) {
	var uErr *UpstreamError
	if errors.As(err, &uErr) && uErr.Category == ErrSchemaDrift {
		e.recordDrift(ctx, tenantID, opID, uErr.Error())
	}
}

func (e *Executor) newSectionAuditEvent(principal Principal, draft *SessionPlanDraft, rec *ConfirmRecord, sec DraftSection, stepIdx int, idemKey string, input map[string]any) AuditEvent {
	return AuditEvent{
		Timestamp:      e.cfg.Now().UTC(),
		TenantID:       principal.TenantID,
		FDEUserID:      principal.FDEUserID,
		UpstreamUserID: principal.UpstreamUser,
		SessionID:      principal.SessionID,
		PackID:         e.pack.Manifest.ID,
		PackVersion:    e.pack.Manifest.Version,
		PackDigest:     e.digests.SemanticDigest,
		PolicyEpoch:    principal.PolicyEpoch,
		DraftID:        draft.ID,
		ConfirmTokenID: rec.TokenID,
		OpID:           sec.OpID,
		StepID:         fmt.Sprintf("step_%d_%s", stepIdx, sec.Aspect),
		IdempotencyKey: idemKey,
		SanitizedInput: sanitizeAuditInput(e.pack, input),
	}
}

func (e *Executor) evalParamMap(ctx context.Context, exprs map[string]string, scope map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(exprs))
	for _, k := range sortedStringKeys(exprs) {
		val, err := e.eval.Eval(ctx, exprs[k], scope)
		if err != nil {
			return nil, fmt.Errorf("param %q: %w", k, err)
		}
		out[k] = val
	}
	return out, nil
}

func (st *sectionCommitState) evalScope(raw map[string]any) map[string]any {
	scope := map[string]any{
		"input":   st.input,
		"prepare": st.prepMap,
		"draft":   st.draftMap,
		"ctx":     st.celCtx,
	}
	if raw != nil {
		scope["raw"] = raw
		scope["current"] = raw
	}
	return scope
}
