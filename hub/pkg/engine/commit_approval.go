package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// ExecuteApprovedDraft executes all sections of an approved draft under principal (the initiator's
// delegated identity), binding idempotency step keys to approvalTokenID so retries after OAuth
// re-authorization reuse the exact same step idempotency keys. It returns the execution report
// and the last verified readback payload (if any).
func (e *Executor) ExecuteApprovedDraft(
	ctx context.Context,
	principal Principal,
	sess *SessionContext,
	draft *SessionPlanDraft,
	approvalTokenID string,
	currentPermKeys []string,
) (*ExecutionReport, any, error) {
	if e == nil {
		return nil, nil, errors.New("engine: executor is nil")
	}
	if draft == nil {
		return nil, nil, errors.New("engine: draft must not be nil")
	}
	if strings.TrimSpace(approvalTokenID) == "" {
		return nil, nil, errors.New("engine: approvalTokenID is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := e.authorizeDraftForCommit(ctx, principal, draft, currentPermKeys); err != nil {
		return nil, nil, err
	}

	confirmRec := &ConfirmRecord{
		TokenID:       strings.TrimSpace(approvalTokenID),
		TenantID:      principal.TenantID,
		UserID:        principal.FDEUserID,
		UpstreamUser:  principal.UpstreamUser,
		SessionID:     principal.SessionID,
		PolicyEpoch:   principal.PolicyEpoch,
		PackID:        e.pack.Manifest.ID,
		PackDigest:    e.digests.SemanticDigest,
		BundleDigest:  e.digests.BundleDigest,
		DraftID:       draft.ID,
		DraftRevision: draft.Revision,
	}

	draft.Status = DraftExecuting
	report := &ExecutionReport{
		DraftID: draft.ID,
		Status:  DraftCompleted,
		Steps:   make([]StepOutcome, 0, len(draft.Sections)),
	}
	outputsByAspect := make(map[string]map[string]any, len(draft.Sections))
	resolvedByAspect := make(map[string]map[string]any, len(draft.Sections))

	var lastReadback any
	var lastOp *bizpack.Operation
	var lastVars map[string]any
	for i, sec := range draft.Sections {
		outcome, recVars := e.executeSection(ctx, principal, sess, draft, confirmRec, i, sec, outputsByAspect, resolvedByAspect)
		report.Steps = append(report.Steps, outcome)
		if outcome.Status == StepSucceeded {
			outputsByAspect[sec.Aspect] = outcome.Output
			if recVars != nil {
				if rb, ok := recVars["readback"]; ok && rb != nil {
					lastReadback = rb
				}
			}
			lastOp = e.opsByID[sec.OpID]
			lastVars = recVars
			continue
		}
		for j := i + 1; j < len(draft.Sections); j++ {
			report.Steps = append(report.Steps, StepOutcome{
				Aspect: draft.Sections[j].Aspect,
				OpID:   draft.Sections[j].OpID,
				Status: StepSkipped,
			})
		}
		if outcome.Status == StepUnknownOutcome {
			report.Status = DraftUnknown
		} else {
			report.Status = DraftPartialFailed
		}
		draft.Status = report.Status
		return report, lastReadback, nil
	}

	draft.Status = DraftCompleted
	if lastOp != nil {
		report.Recommendations = e.computeRecommendations(ctx, principal, currentPermKeys, lastOp, lastVars)
	}
	return report, lastReadback, nil
}

// ReconcileDraftReadback executes ONLY the readback verification step(s) declared on draft
// without issuing any write request. Used to reconcile manual_review / unknown_outcome plans.
func (e *Executor) ReconcileDraftReadback(
	ctx context.Context,
	principal Principal,
	sess *SessionContext,
	draft *SessionPlanDraft,
	approvalTokenID string,
) (any, bool, error) {
	if e == nil || draft == nil {
		return nil, false, errors.New("engine: executor and draft are required for readback reconciliation")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	confirmRec := &ConfirmRecord{
		TokenID:       strings.TrimSpace(approvalTokenID),
		TenantID:      principal.TenantID,
		UserID:        principal.FDEUserID,
		UpstreamUser:  principal.UpstreamUser,
		SessionID:     principal.SessionID,
		PolicyEpoch:   principal.PolicyEpoch,
		PackID:        e.pack.Manifest.ID,
		PackDigest:    e.digests.SemanticDigest,
		BundleDigest:  e.digests.BundleDigest,
		DraftID:       draft.ID,
		DraftRevision: draft.Revision,
	}

	results := make(map[string]any)
	verifiedCount := 0
	for i, sec := range draft.Sections {
		op, ok := e.opsByID[sec.OpID]
		if !ok {
			return nil, false, fmt.Errorf("engine: unknown operation %q", sec.OpID)
		}
		if op.Readback == nil {
			continue
		}
		envCtx := sess.envParamsClone()
		if len(envCtx) == 0 && len(draft.envParams) > 0 {
			envCtx = deepCloneMap(draft.envParams)
		}
		celCtx := (&SessionContext{EnvParams: envCtx}).toCELMapAt(e.pack.Manifest.ID, e.cfg.Now())
		if sess != nil {
			celCtx = sess.toCELMapAt(e.pack.Manifest.ID, e.cfg.Now())
		}
		resolvedInput := nonNilMap(deepCloneMap(sec.Values))
		prepMap := buildSectionPrepareMap(op, sec.Prepare)
		draftMap := buildDraftAspectsMap(draft, op)
		draftMap[sec.Aspect] = deepCloneMap(resolvedInput)
		var beforeObj map[string]any
		if sec.Prepare != nil && op.Commit != nil && op.Commit.LoadStep != "" {
			if m, ok := sec.Prepare.Steps[op.Commit.LoadStep].(map[string]any); ok {
				beforeObj = deepCloneMap(m)
			}
		}
		st := &sectionCommitState{
			op:        op,
			input:     resolvedInput,
			prepMap:   prepMap,
			draftMap:  draftMap,
			celCtx:    celCtx,
			envCtx:    envCtx,
			beforeObj: beforeObj,
		}
		idemKey := deriveStepIdempotencyKey(e.cfg.ConfirmSecret, confirmRec.TokenID, sec.OpID, i)
		baseAudit := e.newSectionAuditEvent(principal, draft, confirmRec, sec, i, idemKey, resolvedInput)
		rbData, verified, err := e.runSectionReadback(ctx, principal, st, &RequestResult{Data: map[string]any{}}, map[string]any{}, baseAudit)
		if err != nil {
			return results, false, err
		}
		if verified {
			verifiedCount++
			results[sec.OpID] = rbData
		}
	}
	if verifiedCount == 0 {
		return nil, false, errors.New("engine: no readback specification declared for draft operations")
	}
	if len(results) == 1 {
		for _, v := range results {
			return v, true, nil
		}
	}
	return results, true, nil
}

// BuildConfirmPreview validates draft readiness and computes the authoritative diff rows and
// canonical payload WITHOUT issuing or persisting any confirm_token. Used when staging a
// multi-actor approval plan so the initiator never receives an execution token.
func (m *ConfirmManager) BuildConfirmPreview(principal Principal, draft *SessionPlanDraft) ([]DiffRow, map[string]any, string, bool, error) {
	if m == nil {
		return nil, nil, "", false, errors.New("engine: confirm manager is nil")
	}
	if err := m.validateDraftForConfirm(principal, draft); err != nil {
		return nil, nil, "", false, err
	}
	rows, payload, summaryTitle, hasHighRisk := m.buildConfirmDiffAndPayload(draft)
	return rows, payload, summaryTitle, hasHighRisk, nil
}
