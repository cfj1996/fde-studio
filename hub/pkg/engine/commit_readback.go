package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func (e *Executor) runSectionReadback(ctx context.Context, principal Principal, st *sectionCommitState, writeRes *RequestResult, stepOutput map[string]any, baseAudit AuditEvent) (any, bool, error) {
	rb := st.op.Readback
	if rb == nil {
		return nil, false, nil
	}
	rbReq, ok := e.reqsByID[rb.Call]
	if !ok {
		return nil, false, fmt.Errorf("engine: unknown readback request %q", rb.Call)
	}
	if rbReq.Effect != "read" {
		return nil, false, fmt.Errorf("engine: readback request %q must have effect: read", rbReq.ID)
	}
	maxAttempts, backoffs := readbackRetryConfig(rb.Retry)
	withScope := map[string]any{
		"input":   st.input,
		"prepare": st.prepMap,
		"draft":   st.draftMap,
		"commit":  map[string]any{"output": stepOutput},
		"output":  stepOutput,
		"data":    writeRes.Data,
		"ctx":     st.celCtx,
	}
	rbParams, err := e.evalParamMap(ctx, rb.With, withScope)
	if err != nil {
		return nil, false, fmt.Errorf("engine: readback.with for %q: %w", st.op.ID, err)
	}

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleepReadbackBackoff(ctx, backoffs, attempt-1); err != nil {
				lastErr = err
				break
			}
		}
		rbRes, err := e.requests.Execute(ctx, principal, rbReq.ID, rbParams, st.envCtx, "")
		if err != nil {
			e.maybeRecordDrift(ctx, principal.TenantID, st.op.ID, err)
			lastErr = err
			continue
		}
		if err := e.verifyReadbackResponse(ctx, st, stepOutput, rbRes); err != nil {
			lastErr = err
			continue
		}
		e.emitReadbackAudit(ctx, baseAudit, true, "")
		return rbRes.Data, true, nil
	}

	errMsg := ""
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	e.emitReadbackAudit(ctx, baseAudit, false, errMsg)
	return nil, false, fmt.Errorf("engine: readback failed after %d attempt(s): %w", maxAttempts, lastErr)
}

func readbackRetryConfig(retry *bizpack.RetryPolicy) (int, []int) {
	if retry == nil {
		return 1, nil
	}
	attempts := retry.MaxAttempts
	if attempts <= 0 {
		attempts = 1
	}
	return attempts, retry.BackoffMS
}

func (e *Executor) emitReadbackAudit(ctx context.Context, baseAudit AuditEvent, verified bool, errMsg string) {
	rbAudit := baseAudit
	rbAudit.Timestamp = e.cfg.Now().UTC()
	rbAudit.ReadbackVerified = &verified
	if verified {
		rbAudit.Status = "succeeded"
	} else {
		rbAudit.Status = "unknown_outcome"
		rbAudit.ErrorMessage = errMsg
	}
	_ = recordReadback(ctx, e.cfg.Audit, rbAudit)
}

func (e *Executor) verifyReadbackResponse(ctx context.Context, st *sectionCommitState, stepOutput map[string]any, rbRes *RequestResult) error {
	if strings.TrimSpace(st.op.Readback.Expect) != "" {
		scope := map[string]any{
			"input":    st.input,
			"prepare":  st.prepMap,
			"draft":    st.draftMap,
			"commit":   map[string]any{"output": stepOutput},
			"output":   stepOutput,
			"readback": rbRes.Data,
			"data":     rbRes.Data,
			"ctx":      st.celCtx,
		}
		ok, err := e.eval.EvalBool(ctx, st.op.Readback.Expect, scope)
		if err != nil {
			return fmt.Errorf("readback.expect error: %w", err)
		}
		if !ok {
			return errors.New("readback.expect evaluated false")
		}
	}
	if len(st.op.Commit.PreserveAssert) > 0 && st.beforeObj != nil {
		afterObj, ok := rbRes.Data.(map[string]any)
		if !ok {
			return fmt.Errorf("preserve_assert expected object readback, got %T", rbRes.Data)
		}
		if err := EvaluatePreserveAssertions(ctx, e.eval, st.op.Commit.PreserveAssert, st.beforeObj, afterObj); err != nil {
			return err
		}
	}
	return nil
}

func (e *Executor) updateSessionFocus(sess *SessionContext, op *bizpack.Operation, input, output, rbObj map[string]any) {
	if sess == nil || op == nil || op.Object == "" {
		return
	}
	obj := e.objectsByID[op.Object]
	keyField, displayField := "id", "name"
	if obj != nil {
		if obj.Identity.Key != "" {
			keyField = obj.Identity.Key
		}
		if obj.Identity.Display != "" {
			displayField = obj.Identity.Display
		}
	}
	fields := make(map[string]any)
	for k, v := range input {
		fields[k] = deepCloneValue(v)
	}
	for k, v := range output {
		fields[k] = deepCloneValue(v)
	}
	for k, v := range rbObj {
		fields[k] = deepCloneValue(v)
	}
	key := formatOptionalStr(fields[keyField])
	if key == "" {
		key = formatOptionalStr(output["product_id"])
		if key == "" {
			key = formatOptionalStr(input["product_id"])
		}
	}
	if key == "" {
		return
	}
	if _, ok := fields[keyField]; !ok {
		fields[keyField] = key
	}
	sess.PushFocus(FocusItem{
		PackID:    e.pack.Manifest.ID,
		ObjectID:  op.Object,
		Key:       key,
		Display:   formatOptionalStr(fields[displayField]),
		Fields:    fields,
		FetchedAt: e.cfg.Now().UTC(),
	})
}

func sleepReadbackBackoff(ctx context.Context, backoffs []int, idx int) error {
	ms := 100
	if len(backoffs) > 0 {
		if idx >= len(backoffs) {
			idx = len(backoffs) - 1
		}
		if backoffs[idx] > 0 {
			ms = backoffs[idx]
		}
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
