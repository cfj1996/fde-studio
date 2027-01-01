package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// PolicyEpochResolver resolves a user's current live policy_epoch for anti-stale approval enforcement.
type PolicyEpochResolver interface {
	CurrentPolicyEpoch(ctx context.Context, tenantID, userID string) (int64, error)
}

// ApprovalService implements the CAP v1.5 multi-actor approval lifecycle over biz_approval_plans.
type ApprovalService struct {
	stores      *Stores
	runtime     *RuntimeService
	packs       *PackService
	oauth       *OAuthService
	policyEpoch PolicyEpochResolver
	now         func() time.Time
}

// NewApprovalService constructs an ApprovalService wired to Stores, RuntimeService, PackService, and OAuthService.
func NewApprovalService(stores *Stores, runtime *RuntimeService, packs *PackService, oauth *OAuthService, now func() time.Time) *ApprovalService {
	if now == nil {
		now = time.Now
	}
	return &ApprovalService{
		stores:  stores,
		runtime: runtime,
		packs:   packs,
		oauth:   oauth,
		now:     now,
	}
}

// SetPolicyEpochResolver configures an optional live policy_epoch lookup for initiator revocation checks.
func (s *ApprovalService) SetPolicyEpochResolver(r PolicyEpochResolver) {
	if s != nil {
		s.policyEpoch = r
	}
}

// StagePlan stages an immutable multi-actor approval plan from an initiator's owned draft.
// High-risk / cross-actor plans enter pending_approval without issuing any execution token to the initiator.
func (s *ApprovalService) StagePlan(ctx context.Context, tenantID, initiatorUID string, req StageApprovalRequest) (*ApprovalPlanView, error) {
	if s == nil || s.stores == nil || s.stores.Approvals == nil || s.runtime == nil {
		return nil, fmt.Errorf("%w: approval service not configured", ErrInvalidInput)
	}
	tid := strings.TrimSpace(tenantID)
	uid := strings.TrimSpace(initiatorUID)
	packID := strings.TrimSpace(req.PackID)
	draftID := strings.TrimSpace(req.DraftID)
	if anyBlank(tid, uid, packID, draftID) {
		return nil, fmt.Errorf("%w: tenant_id, initiator_user_id, pack_id, and draft_id are required", ErrInvalidInput)
	}
	route := NormalizeStringSlice(req.ApproverRoute)
	if !hasDistinctApprover(route, uid) {
		return nil, fmt.Errorf("%w: approver_route must include at least one approver distinct from initiator", ErrInvalidInput)
	}

	draftRec, err := s.runtime.loadOwnedDraft(ctx, tid, uid, packID, draftID)
	if err != nil {
		return nil, err
	}
	exec, res, envCfg, err := s.runtime.buildExecutorForPinnedVersion(ctx, tid, uid, draftRec.PackID, draftRec.PackVersion)
	if err != nil {
		return nil, err
	}
	pe := policyEpochFromContext(ctx, 0)
	principal, _, err := s.runtime.fetchPrincipalWithPerms(ctx, exec, tid, uid, packID, draftRec.Draft.SessionID, pe)
	if err != nil {
		return nil, err
	}

	draft := draftRec.Draft
	sess := &engine.SessionContext{EnvParams: mergeEnvParams(envCfg.ContextDefaults, nil)}
	if err := s.runtime.hydrateDraftPrepares(ctx, exec, principal, sess, &draft); err != nil {
		return nil, err
	}
	rows, canonicalPayload, _, _, err := exec.Confirm().BuildConfirmPreview(principal, &draft)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	draft.Status = engine.DraftAwaitingConfirm
	draftRec.Draft = draft
	draftRec.UpdatedAt = s.now().UTC()
	if err := s.stores.Drafts.SaveDraft(ctx, *draftRec, draftRec.Revision); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(req.OperationID)
	if opID == "" && len(draft.Sections) > 0 {
		opID = draft.Sections[0].OpID
	}
	now := s.now().UTC()
	ttl := DefaultApprovalTTL
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
	}
	plan := ApprovalPlan{
		ApprovalID:      NewApprovalID(),
		TenantID:        tid,
		Env:             defaultEnv(req.Env),
		PackID:          packID,
		PackVersion:     res.Version,
		PackDigest:      res.Digests.SemanticDigest,
		SessionID:       draft.SessionID,
		DraftID:         draft.ID,
		DraftRevision:   draft.Revision,
		OperationID:     opID,
		InitiatorUserID: uid,
		ApproverRoute:   route,
		Status:          ApprovalStatusPending,
		Before:          extractDraftBeforeSnapshot(&draft),
		Proposed:        canonicalPayload,
		Diff:            rows,
		EditableFields:  NormalizeStringSlice(req.EditableFields),
		DecisionReason:  strings.TrimSpace(req.Reason),
		PolicyEpoch:     pe,
		CreatedAt:       now,
		UpdatedAt:       now,
		ExpiresAt:       now.Add(ttl),
	}
	digest, err := ComputeApprovalPlanDigest(plan)
	if err != nil {
		return nil, err
	}
	plan.PlanDigest = digest
	if err := s.stores.Approvals.CreateApprovalPlan(ctx, plan); err != nil {
		return nil, err
	}
	view := plan.View()
	return &view, nil
}

// ListPlans returns tenant-isolated approval plans filtered by role (approver|initiator) and optional status.
func (s *ApprovalService) ListPlans(ctx context.Context, tenantID, userID, role, status string) (*ListApprovalsResult, error) {
	if anyBlank(tenantID, userID) {
		return nil, fmt.Errorf("%w: tenant_id and user_id are required", ErrInvalidInput)
	}
	plans, counts, err := s.stores.Approvals.ListApprovalPlans(ctx, strings.TrimSpace(tenantID), strings.TrimSpace(userID), role, status)
	if err != nil {
		return nil, err
	}
	views := make([]ApprovalPlanView, 0, len(plans))
	for _, p := range plans {
		views = append(views, p.View())
	}
	return &ListApprovalsResult{Approvals: views, Counts: counts}, nil
}

// GetPlan returns one approval plan strictly if caller is the initiator or an authorized approver in the same tenant.
func (s *ApprovalService) GetPlan(ctx context.Context, tenantID, userID, approvalID string) (*ApprovalPlanView, error) {
	plan, err := s.loadAccessiblePlan(ctx, tenantID, userID, approvalID)
	if err != nil {
		return nil, err
	}
	view := plan.View()
	return &view, nil
}

// RejectPlan marks a pending_approval plan as rejected by an authorized approver with a mandatory reason.
func (s *ApprovalService) RejectPlan(ctx context.Context, tenantID, approverUID, approvalID string, req RejectPlanRequest) (*ApprovalPlanView, error) {
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, fmt.Errorf("%w: rejection reason is required", ErrInvalidInput)
	}
	plan, err := s.loadApproverPlan(ctx, tenantID, approverUID, approvalID)
	if err != nil {
		return nil, err
	}
	if plan.Status != ApprovalStatusPending {
		return nil, fmt.Errorf("%w: cannot reject plan in status %q", ErrApprovalInvalidState, plan.Status)
	}
	next := *plan
	next.Status = ApprovalStatusRejected
	next.DecidedBy = strings.TrimSpace(approverUID)
	next.DecisionReason = reason
	next.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusPending, next); err != nil {
		return nil, err
	}
	view := next.View()
	return &view, nil
}

// WithdrawPlan allows ONLY the initiator to withdraw a plan while it is still pending_approval.
func (s *ApprovalService) WithdrawPlan(ctx context.Context, tenantID, initiatorUID, approvalID string, req WithdrawPlanRequest) (*ApprovalPlanView, error) {
	plan, err := s.stores.Approvals.GetApprovalPlan(ctx, strings.TrimSpace(tenantID), strings.TrimSpace(approvalID))
	if err != nil {
		return nil, err
	}
	if plan.InitiatorUserID != strings.TrimSpace(initiatorUID) {
		return nil, fmt.Errorf("%w: only the initiator can withdraw this plan", ErrForbidden)
	}
	if plan.Status != ApprovalStatusPending {
		return nil, fmt.Errorf("%w: cannot withdraw plan in status %q", ErrApprovalInvalidState, plan.Status)
	}
	next := *plan
	next.Status = ApprovalStatusWithdrawn
	next.DecidedBy = strings.TrimSpace(initiatorUID)
	if r := strings.TrimSpace(req.Reason); r != "" {
		next.DecisionReason = r
	}
	next.UpdatedAt = s.now().UTC()
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusPending, next); err != nil {
		return nil, err
	}
	view := next.View()
	return &view, nil
}

// RevisePlan applies controlled edits strictly restricted to editable_fields, re-runs deterministic
// BizPack schema & CEL guardrails via DraftManager.PatchDraft, and recomputes plan_digest.
func (s *ApprovalService) RevisePlan(ctx context.Context, tenantID, approverUID, approvalID string, req RevisePlanRequest) (*ApprovalPlanView, error) {
	if len(req.Fields) == 0 {
		return nil, fmt.Errorf("%w: fields map must not be empty", ErrInvalidInput)
	}
	plan, err := s.loadApproverPlan(ctx, tenantID, approverUID, approvalID)
	if err != nil {
		return nil, err
	}
	if plan.Status != ApprovalStatusPending {
		return nil, fmt.Errorf("%w: cannot revise plan in status %q", ErrApprovalInvalidState, plan.Status)
	}
	if exp := strings.TrimSpace(req.ExpectedPlanDigest); exp != "" && exp != plan.PlanDigest {
		return nil, ErrApprovalDigestMismatch
	}
	if err := validateEditableFields(plan.EditableFields, req.Fields); err != nil {
		return nil, err
	}

	draftRec, err := s.stores.Drafts.GetDraft(ctx, plan.TenantID, plan.DraftID)
	if err != nil {
		return nil, err
	}
	exec, _, _, err := s.runtime.buildExecutorForPinnedVersion(ctx, plan.TenantID, plan.InitiatorUserID, plan.PackID, plan.PackVersion)
	if err != nil {
		return nil, err
	}

	draft := draftRec.Draft
	patches := buildDraftFieldPatches(&draft, req.Fields)
	if err := exec.Drafts().PatchDraft(ctx, &draft, draft.Revision, patches); err != nil {
		if errors.Is(err, engine.ErrDraftRevisionConflict) {
			return nil, ErrDraftRevisionConflict
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if err := ensureDraftGuardrailsPass(&draft); err != nil {
		return nil, err
	}

	initPrincipal := engine.Principal{
		TenantID:    plan.TenantID,
		FDEUserID:   plan.InitiatorUserID,
		SessionID:   plan.SessionID,
		PolicyEpoch: plan.PolicyEpoch,
	}
	rows, canonicalPayload, _, _, err := exec.Confirm().BuildConfirmPreview(initPrincipal, &draft)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	prevRev := draftRec.Revision
	draftRec.Draft = draft
	draftRec.Revision = draft.Revision
	draftRec.UpdatedAt = s.now().UTC()
	if err := s.stores.Drafts.SaveDraft(ctx, *draftRec, prevRev); err != nil {
		return nil, err
	}

	next := *plan
	next.DraftRevision = draft.Revision
	next.Proposed = canonicalPayload
	next.Diff = rows
	if r := strings.TrimSpace(req.Reason); r != "" {
		next.DecisionReason = r
	}
	next.UpdatedAt = s.now().UTC()
	digest, err := ComputeApprovalPlanDigest(next)
	if err != nil {
		return nil, err
	}
	next.PlanDigest = digest
	if err := s.stores.Approvals.CompareAndSwapApproval(ctx, plan.TenantID, plan.ApprovalID, ApprovalStatusPending, next); err != nil {
		return nil, err
	}
	view := next.View()
	return &view, nil
}

func (s *ApprovalService) loadAccessiblePlan(ctx context.Context, tenantID, userID, approvalID string) (*ApprovalPlan, error) {
	tid, uid, aid := strings.TrimSpace(tenantID), strings.TrimSpace(userID), strings.TrimSpace(approvalID)
	if anyBlank(tid, uid, aid) {
		return nil, fmt.Errorf("%w: tenant_id, user_id, and approval_id are required", ErrInvalidInput)
	}
	plan, err := s.stores.Approvals.GetApprovalPlan(ctx, tid, aid)
	if err != nil {
		return nil, err
	}
	if plan.InitiatorUserID != uid && !sliceContainsString(plan.ApproverRoute, uid) {
		return nil, fmt.Errorf("%w: caller is neither initiator nor authorized approver", ErrForbidden)
	}
	return plan, nil
}

func (s *ApprovalService) loadApproverPlan(ctx context.Context, tenantID, approverUID, approvalID string) (*ApprovalPlan, error) {
	tid, uid, aid := strings.TrimSpace(tenantID), strings.TrimSpace(approverUID), strings.TrimSpace(approvalID)
	if anyBlank(tid, uid, aid) {
		return nil, fmt.Errorf("%w: tenant_id, approver_user_id, and approval_id are required", ErrInvalidInput)
	}
	plan, err := s.stores.Approvals.GetApprovalPlan(ctx, tid, aid)
	if err != nil {
		return nil, err
	}
	if plan.InitiatorUserID == uid {
		return nil, ErrApprovalSelfForbidden
	}
	if !sliceContainsString(plan.ApproverRoute, uid) {
		return nil, fmt.Errorf("%w: caller is not in approver_route", ErrForbidden)
	}
	return plan, nil
}

func hasDistinctApprover(route []string, initiatorUID string) bool {
	for _, u := range route {
		if u != "" && u != initiatorUID {
			return true
		}
	}
	return false
}

func validateEditableFields(editable []string, fields map[string]any) error {
	allowed := make(map[string]struct{}, len(editable))
	for _, f := range editable {
		allowed[strings.TrimSpace(f)] = struct{}{}
	}
	for k := range fields {
		if _, ok := allowed[k]; !ok {
			return fmt.Errorf("%w: field %q", ErrApprovalFieldNotEditable, k)
		}
	}
	return nil
}

func buildDraftFieldPatches(draft *engine.SessionPlanDraft, fields map[string]any) []engine.DraftPatch {
	defaultAspect := ""
	if len(draft.Sections) > 0 {
		defaultAspect = draft.Sections[0].Aspect
	}
	patches := make([]engine.DraftPatch, 0, len(fields))
	for rawKey, val := range fields {
		aspect := defaultAspect
		field := rawKey
		if a, f, hasDot := strings.Cut(rawKey, "."); hasDot && a != "" && f != "" {
			for _, sec := range draft.Sections {
				if sec.Aspect == a {
					aspect = a
					field = f
					break
				}
			}
		}
		patches = append(patches, engine.DraftPatch{
			SectionAspect: aspect,
			Field:         field,
			Value:         val,
		})
	}
	return patches
}

func ensureDraftGuardrailsPass(draft *engine.SessionPlanDraft) error {
	for _, sec := range draft.Sections {
		if len(sec.Missing) > 0 {
			return fmt.Errorf("%w: missing required field %q", ErrInvalidInput, sec.Missing[0])
		}
		for _, rv := range sec.RuleErrors {
			if strings.EqualFold(rv.Severity, "warn") || strings.EqualFold(rv.Severity, "warning") {
				continue
			}
			return fmt.Errorf("%w: rule %q violated: %s", ErrInvalidInput, rv.RuleID, rv.Message)
		}
	}
	return nil
}

func extractDraftBeforeSnapshot(draft *engine.SessionPlanDraft) map[string]any {
	before := make(map[string]any)
	if draft == nil {
		return before
	}
	for _, sec := range draft.Sections {
		if sec.Prepare == nil || len(sec.Prepare.Steps) == 0 {
			continue
		}
		if len(draft.Sections) == 1 {
			for k, v := range sec.Prepare.Steps {
				before[k] = v
			}
		} else {
			before[sec.Aspect] = sec.Prepare.Steps
		}
	}
	return before
}
