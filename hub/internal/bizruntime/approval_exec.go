package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// ApprovePlan verifies approver separation of duties, anti-replay JTI, plan_digest, live pack_digest,
// and policy_epoch, then executes the staged write once using the initiator's delegated OAuth token
// and mandatory readback verification.
func (s *ApprovalService) ApprovePlan(ctx context.Context, tenantID, approverUID, approvalID string, req ApprovePlanRequest) (*ApprovalExecutionResult, error) {
	plan, err := s.loadApproverPlan(ctx, tenantID, approverUID, approvalID)
	if err != nil {
		return nil, err
	}
	jti := strings.TrimSpace(req.JTI)
	if jti != "" {
		used, jtiErr := s.stores.Approvals.IsApprovalJTIUsed(ctx, plan.TenantID, jti)
		if jtiErr != nil {
			return nil, jtiErr
		}
		if used {
			return nil, ErrApprovalReplay
		}
	} else {
		jti = newApprovalJTI()
	}

	if plan.Status != ApprovalStatusPending {
		if plan.UsedJTI != "" && plan.UsedJTI == jti {
			return nil, ErrApprovalReplay
		}
		return nil, fmt.Errorf("%w: plan is already in status %q", ErrApprovalInvalidState, plan.Status)
	}
	if !plan.ExpiresAt.IsZero() && s.now().UTC().After(plan.ExpiresAt) {
		return nil, ErrApprovalExpired
	}
	if exp := strings.TrimSpace(req.ExpectedPlanDigest); exp != "" && exp != plan.PlanDigest {
		return nil, ErrApprovalDigestMismatch
	}
	if err := s.verifyLivePackDigest(ctx, plan); err != nil {
		return nil, err
	}
	if err := s.verifyLivePolicyEpoch(ctx, plan); err != nil {
		return nil, err
	}

	dispatching := *plan
	dispatching.Status = ApprovalStatusDispatching
	dispatching.DecidedBy = strings.TrimSpace(approverUID)
	if r := strings.TrimSpace(req.Reason); r != "" {
		dispatching.DecisionReason = r
	}
	dispatching.UsedJTI = jti
	dispatching.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusPending, dispatching); err != nil {
		return nil, err
	}

	return s.executeDispatchingPlan(ctx, dispatching)
}

// ResumeAfterOAuth resumes an oauth_pending plan after the initiator has re-authorized OAuth,
// reusing the exact same ApprovalID-bound idempotency step key so upstream writes remain idempotent.
func (s *ApprovalService) ResumeAfterOAuth(ctx context.Context, tenantID, actorUID, approvalID string) (*ApprovalExecutionResult, error) {
	plan, err := s.loadAccessiblePlan(ctx, tenantID, actorUID, approvalID)
	if err != nil {
		return nil, err
	}
	if plan.Status != ApprovalStatusOAuthPending {
		return nil, fmt.Errorf("%w: plan must be in oauth_pending status (current=%q)", ErrApprovalInvalidState, plan.Status)
	}
	if err := s.verifyLivePackDigest(ctx, plan); err != nil {
		return nil, err
	}
	if err := s.verifyLivePolicyEpoch(ctx, plan); err != nil {
		return nil, err
	}

	// Ensure initiator's OAuth binding is active before claiming dispatching.
	initPrincipal := engine.Principal{
		TenantID:    plan.TenantID,
		FDEUserID:   plan.InitiatorUserID,
		SessionID:   plan.SessionID,
		PolicyEpoch: plan.PolicyEpoch,
	}
	if _, tokErr := s.oauth.AccessToken(ctx, initPrincipal, plan.PackID); tokErr != nil {
		return nil, s.runtime.interceptAuthErr(ctx, plan.TenantID, plan.InitiatorUserID, plan.PackID, tokErr)
	}

	dispatching := *plan
	dispatching.Status = ApprovalStatusDispatching
	dispatching.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusOAuthPending, dispatching); err != nil {
		return nil, err
	}
	return s.executeDispatchingPlan(ctx, dispatching)
}

// ReconcilePlan executes read-only readback verification for a manual_review plan without replaying writes.
func (s *ApprovalService) ReconcilePlan(ctx context.Context, tenantID, actorUID, approvalID string) (*ApprovalReconcileResult, error) {
	plan, err := s.loadAccessiblePlan(ctx, tenantID, actorUID, approvalID)
	if err != nil {
		return nil, err
	}
	if plan.Status != ApprovalStatusManualReview {
		return nil, fmt.Errorf("%w: reconcile requires manual_review status (current=%q)", ErrApprovalInvalidState, plan.Status)
	}

	draftRec, err := s.stores.Drafts.GetDraft(ctx, plan.TenantID, plan.DraftID)
	if err != nil {
		return nil, err
	}
	exec, _, envCfg, err := s.runtime.buildExecutorForPinnedVersion(ctx, plan.TenantID, plan.InitiatorUserID, plan.PackID, plan.PackVersion)
	if err != nil {
		return nil, err
	}
	principal, _, err := s.runtime.fetchPrincipalWithPerms(ctx, exec, plan.TenantID, plan.InitiatorUserID, plan.PackID, plan.SessionID, plan.PolicyEpoch)
	if err != nil {
		return nil, err
	}
	draft := draftRec.Draft
	restoreDraftPrepareFromBefore(&draft, plan.Before)
	sess := &engine.SessionContext{EnvParams: mergeEnvParams(envCfg.ContextDefaults, nil)}
	rbData, verified, rbErr := exec.ReconcileDraftReadback(ctx, principal, sess, &draft, plan.ApprovalID)
	if rbErr != nil || !verified {
		errMsg := ""
		if rbErr != nil {
			errMsg = rbErr.Error()
		}
		return &ApprovalReconcileResult{
			Approval: plan.View(),
			Verified: false,
			Readback: rbData,
			Error:    errMsg,
		}, nil
	}

	next := *plan
	next.Status = ApprovalStatusExecuted
	next.Readback = rbData
	next.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusManualReview, next); err != nil {
		return nil, err
	}
	return &ApprovalReconcileResult{
		Approval: next.View(),
		Verified: true,
		Readback: rbData,
	}, nil
}

func (s *ApprovalService) executeDispatchingPlan(ctx context.Context, plan ApprovalPlan) (*ApprovalExecutionResult, error) {
	draftRec, err := s.stores.Drafts.GetDraft(ctx, plan.TenantID, plan.DraftID)
	if err != nil {
		return s.transitionAfterFailure(ctx, plan, ApprovalStatusManualReview, "draft load failed: "+err.Error(), nil, nil)
	}
	exec, _, envCfg, err := s.runtime.buildExecutorForPinnedVersion(ctx, plan.TenantID, plan.InitiatorUserID, plan.PackID, plan.PackVersion)
	if err != nil {
		return s.transitionAfterFailure(ctx, plan, ApprovalStatusManualReview, err.Error(), nil, nil)
	}

	// Execute using INITIATOR's delegated OAuth identity (Spec 016 F2=A).
	principal, perms, err := s.runtime.fetchPrincipalWithPerms(ctx, exec, plan.TenantID, plan.InitiatorUserID, plan.PackID, plan.SessionID, plan.PolicyEpoch)
	if err != nil {
		if errors.Is(err, ErrOAuthReconnectRequired) || isUpstreamAuthExpired(err) {
			return s.transitionAfterFailure(ctx, plan, ApprovalStatusOAuthPending, "initiator oauth expired during approval execution", nil, nil)
		}
		return s.transitionAfterFailure(ctx, plan, ApprovalStatusManualReview, err.Error(), nil, nil)
	}

	draft := draftRec.Draft
	restoreDraftPrepareFromBefore(&draft, plan.Before)
	sess := &engine.SessionContext{EnvParams: mergeEnvParams(envCfg.ContextDefaults, nil)}
	report, rbData, execErr := exec.ExecuteApprovedDraft(ctx, principal, sess, &draft, plan.ApprovalID, perms)
	if execErr != nil {
		if errors.Is(execErr, ErrOAuthReconnectRequired) || isUpstreamAuthExpired(execErr) {
			_ = s.oauth.MarkBindingExpired(ctx, plan.TenantID, plan.InitiatorUserID, plan.PackID)
			return s.transitionAfterFailure(ctx, plan, ApprovalStatusOAuthPending, "initiator oauth expired during approval execution", nil, nil)
		}
		return s.transitionAfterFailure(ctx, plan, ApprovalStatusManualReview, execErr.Error(), nil, nil)
	}

	draftRec.Draft = draft
	draftRec.UpdatedAt = s.now().UTC()
	_ = s.stores.Drafts.SaveDraft(ctx, *draftRec, draftRec.Revision)

	if stepsContainAuthExpired(report.Steps) {
		_ = s.oauth.MarkBindingExpired(ctx, plan.TenantID, plan.InitiatorUserID, plan.PackID)
		return s.transitionAfterFailure(ctx, plan, ApprovalStatusOAuthPending, "upstream returned 401; awaiting initiator oauth re-authorization", report, rbData)
	}
	if report.Status != engine.DraftCompleted {
		reason := firstStepError(report.Steps)
		if reason == "" {
			reason = "execution did not complete; requires read-only reconciliation"
		}
		return s.transitionAfterFailure(ctx, plan, ApprovalStatusManualReview, reason, report, rbData)
	}

	next := plan
	next.Status = ApprovalStatusExecuted
	next.AuditID = s.lookupLatestAuditID(ctx, plan)
	next.Readback = rbData
	next.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusDispatching, next); err != nil {
		return nil, err
	}
	return &ApprovalExecutionResult{
		Approval: next.View(),
		Report:   report,
	}, nil
}

func (s *ApprovalService) transitionAfterFailure(
	ctx context.Context,
	plan ApprovalPlan,
	targetStatus ApprovalStatus,
	reason string,
	report *engine.ExecutionReport,
	rbData any,
) (*ApprovalExecutionResult, error) {
	next := plan
	next.Status = targetStatus
	if reason != "" {
		next.DecisionReason = reason
	}
	if rbData != nil {
		next.Readback = rbData
	}
	next.AuditID = s.lookupLatestAuditID(ctx, plan)
	next.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusDispatching, next); err != nil {
		return nil, err
	}
	return &ApprovalExecutionResult{
		Approval:               next.View(),
		Report:                 report,
		OAuthReconnectRequired: targetStatus == ApprovalStatusOAuthPending,
	}, nil
}

func (s *ApprovalService) verifyLivePackDigest(ctx context.Context, plan *ApprovalPlan) error {
	resolved, err := s.packs.ResolvePackForUser(ctx, plan.TenantID, plan.PackID, plan.InitiatorUserID)
	if err != nil {
		return err
	}
	if resolved.Digests.SemanticDigest != plan.PackDigest {
		expired := *plan
		expired.Status = ApprovalStatusExpiredByUpgrade
		expired.DecisionReason = fmt.Sprintf("pack upgraded from %s to %s", plan.PackVersion, resolved.Version)
		expired.UpdatedAt = s.now().UTC()
		_ = s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, plan.Status, expired)
		return ErrApprovalPackUpgraded
	}
	return nil
}

func (s *ApprovalService) verifyLivePolicyEpoch(ctx context.Context, plan *ApprovalPlan) error {
	if s.policyEpoch != nil {
		livePE, err := s.policyEpoch.CurrentPolicyEpoch(ctx, plan.TenantID, plan.InitiatorUserID)
		if err != nil {
			return fmt.Errorf("bizruntime: check live policy_epoch: %w", err)
		}
		if livePE != plan.PolicyEpoch {
			return ErrApprovalPolicyEpochChanged
		}
		return nil
	}
	if ctxPE := policyEpochFromContext(ctx, 0); ctxPE > 0 && plan.PolicyEpoch > 0 && ctxPE != plan.PolicyEpoch {
		return ErrApprovalPolicyEpochChanged
	}
	return nil
}

func (s *ApprovalService) lookupLatestAuditID(ctx context.Context, plan ApprovalPlan) string {
	if s.stores == nil || s.stores.Audits == nil {
		return ""
	}
	records, _, err := s.stores.Audits.QueryAudits(ctx, AuditQuery{
		TenantID:       plan.TenantID,
		PackID:         plan.PackID,
		ConfirmTokenID: plan.ApprovalID,
		Limit:          1,
	})
	if err != nil || len(records) == 0 {
		return ""
	}
	return records[0].AuditID
}

func firstStepError(steps []engine.StepOutcome) string {
	for _, st := range steps {
		if strings.TrimSpace(st.Error) != "" {
			return st.Error
		}
	}
	return ""
}

func restoreDraftPrepareFromBefore(draft *engine.SessionPlanDraft, before map[string]any) {
	if draft == nil || len(before) == 0 {
		return
	}
	for i := range draft.Sections {
		sec := &draft.Sections[i]
		if sec.Prepare != nil {
			continue
		}
		if len(draft.Sections) == 1 {
			sec.Prepare = &engine.PrepareOutcome{Steps: before}
		} else if sub, ok := before[sec.Aspect].(map[string]any); ok {
			sec.Prepare = &engine.PrepareOutcome{Steps: sub}
		}
	}
}
