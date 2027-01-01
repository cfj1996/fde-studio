package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
)

// RuntimeService orchestrates BizPack v0.2 capability pruning, read execution,
// persistent SessionPlanDraft lifecycles, two-phase confirmation, and fail-closed auditing.
type RuntimeService struct {
	stores        *Stores
	packs         *PackService
	oauth         *OAuthService
	confirmSecret []byte
	now           func() time.Time
	killSwitch    *KillSwitchAdapter
	drift         *DriftReporterAdapter
	audit         *AuditSinkAdapter
	capabilities  *CapabilityGrantService
}

// NewRuntimeService constructs a RuntimeService wired to stores, packs, oauth, and confirmSecret (>= 32 bytes).
func NewRuntimeService(stores *Stores, packs *PackService, oauth *OAuthService, confirmSecret []byte, now func() time.Time) (*RuntimeService, error) {
	if stores == nil || packs == nil || oauth == nil {
		return nil, fmt.Errorf("%w: stores, packs, and oauth are required", ErrInvalidInput)
	}
	if len(confirmSecret) < engine.MinConfirmSecretBytes {
		return nil, fmt.Errorf("%w: confirmSecret must be at least %d bytes", ErrInvalidInput, engine.MinConfirmSecretBytes)
	}
	if now == nil {
		now = time.Now
	}
	var capSvc *CapabilityGrantService
	if stores.CapabilityGrants != nil {
		capSvc = NewCapabilityGrantService(stores, packs, oauth.cipher, now)
	}
	return &RuntimeService{
		stores:        stores,
		packs:         packs,
		oauth:         oauth,
		confirmSecret: append([]byte(nil), confirmSecret...),
		now:           now,
		killSwitch:    &KillSwitchAdapter{store: stores.KillSwitches},
		drift:         &DriftReporterAdapter{store: stores.KillSwitches, now: now},
		audit:         &AuditSinkAdapter{store: stores.Audits},
		capabilities:  capSvc,
	}, nil
}

// SetCapabilityService overrides the CapabilityGrantService used by RunPackFlow and RuntimeHandler.
func (s *RuntimeService) SetCapabilityService(capSvc *CapabilityGrantService) {
	if s != nil {
		s.capabilities = capSvc
	}
}

// CapabilityService returns the configured CapabilityGrantService.
func (s *RuntimeService) CapabilityService() *CapabilityGrantService {
	if s == nil {
		return nil
	}
	return s.capabilities
}

// KillSwitch exposes the engine.KillSwitch adapter backed by KillSwitchStore.
func (s *RuntimeService) KillSwitch() engine.KillSwitch { return s.killSwitch }

// DriftReporter exposes the engine.DriftReporter adapter that auto-disables drifted operations.
func (s *RuntimeService) DriftReporter() engine.DriftReporter { return s.drift }

// AuditSink exposes the fail-closed engine.AuditSink adapter backed by AuditStore.
func (s *RuntimeService) AuditSink() engine.AuditSink { return s.audit }

// ListVisibleOperations resolves the employee's routed pack version, fetches live permission_keys,
// and returns the operation catalog pruned by permissions and kill-switches.
func (s *RuntimeService) ListVisibleOperations(ctx context.Context, tenantID, fdeUserID, packID string) (*CapabilitiesView, error) {
	exec, res, _, err := s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	principal, perms, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, "", 0)
	if err != nil {
		return nil, err
	}
	ops := exec.Catalog().VisibleOperations(ctx, principal, perms)
	return &CapabilitiesView{
		PackID:         packID,
		Version:        res.Version,
		Slot:           res.Slot,
		UpstreamUserID: principal.UpstreamUser,
		PermissionKeys: perms,
		Operations:     ops,
	}, nil
}

// RunReadOperation executes a declared read-only operation after permission and kill-switch checks.
func (s *RuntimeService) RunReadOperation(ctx context.Context, tenantID, fdeUserID, packID, opID string, input map[string]any, envParams map[string]string) (*ReadResultView, error) {
	if anyBlank(opID) {
		return nil, fmt.Errorf("%w: op_id is required", ErrInvalidInput)
	}
	exec, res, envCfg, err := s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	principal, perms, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, "", 0)
	if err != nil {
		return nil, err
	}
	op, ok := exec.Catalog().Operation(opID)
	if !ok {
		return nil, fmt.Errorf("%w: operation %q", ErrNotFound, opID)
	}
	if exec.Catalog().IsWrite(opID) || op.Commit != nil {
		return nil, fmt.Errorf("%w: operation %q is a write operation; use draft + confirm flow", ErrInvalidInput, opID)
	}
	if !exec.Catalog().CanExecute(ctx, principal, perms, opID) {
		return nil, fmt.Errorf("%w: operation %q", ErrOperationBlocked, opID)
	}

	sess := &engine.SessionContext{EnvParams: mergeEnvParams(envCfg.ContextDefaults, envParams)}
	prepOut, err := engine.RunPrepare(ctx, res.Pack, exec.Requests(), nil, principal, op, input, sess)
	if err != nil {
		return nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	data, err := evalReadOutputForOp(ctx, res, op, input, prepOut)
	if err != nil {
		return nil, err
	}
	var uiView *engine.A2UIView
	if prepOut.Status != engine.PrepareStatusDisambiguate && prepOut.Status != engine.PrepareStatusAsk && len(prepOut.Candidates) <= 1 && data != nil {
		if projected, projErr := exec.Drafts().ProjectA2UIView(ctx, opID, data); projErr == nil {
			uiView = projected
		}
	}
	return &ReadResultView{
		PackID:     packID,
		Version:    res.Version,
		OpID:       opID,
		Status:     prepOut.Status,
		Data:       data,
		Steps:      prepOut.Steps,
		Vars:       prepOut.Vars,
		AskField:   prepOut.AskField,
		AskHint:    prepOut.AskHint,
		Candidates: prepOut.Candidates,
		A2UIView:   uiView,
	}, nil
}

// OpenDraft creates a permission-checked SessionPlanDraft and persists it with revision 1.
func (s *RuntimeService) OpenDraft(ctx context.Context, tenantID, fdeUserID, packID string, req OpenDraftRequest) (*DraftView, error) {
	if len(req.OpIDs) == 0 {
		return nil, fmt.Errorf("%w: at least one op_id is required", ErrInvalidInput)
	}
	exec, res, envCfg, err := s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	sessID := strings.TrimSpace(req.SessionID)
	if sessID == "" {
		sessID = newRuntimeSessionID()
	}
	principal, perms, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, sessID, policyEpochFromContext(ctx, req.PolicyEpoch))
	if err != nil {
		return nil, err
	}
	sess := &engine.SessionContext{
		ActiveFocus: req.ActiveFocus,
		EnvParams:   mergeEnvParams(envCfg.ContextDefaults, req.EnvParams),
	}
	draft, err := exec.Drafts().OpenDraftWithPermissions(ctx, principal, perms, sess, req.OpIDs, req.Initial)
	if err != nil {
		return nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	rec := SessionDraftRecord{
		TenantID:    tenantID,
		DraftID:     draft.ID,
		FDEUserID:   fdeUserID,
		PackID:      packID,
		PackVersion: res.Version,
		Revision:    draft.Revision,
		Draft:       *draft,
		UpdatedAt:   s.now().UTC(),
	}
	if err := s.stores.Drafts.SaveDraft(ctx, rec, 0); err != nil {
		return nil, err
	}
	return buildDraftView(ctx, exec, rec), nil
}

// PatchDraft verifies ownership & expected revision, applies patches, and saves via optimistic CAS.
func (s *RuntimeService) PatchDraft(ctx context.Context, tenantID, fdeUserID, packID, draftID string, req PatchDraftRequest) (*DraftView, error) {
	draftRec, err := s.loadOwnedDraft(ctx, tenantID, fdeUserID, packID, draftID)
	if err != nil {
		return nil, err
	}
	if req.ExpectedRevision != draftRec.Revision {
		return nil, fmt.Errorf("%w: expected %d, current %d", ErrDraftRevisionConflict, req.ExpectedRevision, draftRec.Revision)
	}
	exec, _, _, err := s.buildExecutorForPinnedVersion(ctx, tenantID, fdeUserID, draftRec.PackID, draftRec.PackVersion)
	if err != nil {
		return nil, err
	}
	draft := draftRec.Draft
	if err := exec.Drafts().PatchDraft(ctx, &draft, req.ExpectedRevision, req.Patches); err != nil {
		if errors.Is(err, engine.ErrDraftRevisionConflict) {
			return nil, ErrDraftRevisionConflict
		}
		return nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	draftRec.Draft = draft
	draftRec.Revision = draft.Revision
	draftRec.UpdatedAt = s.now().UTC()
	if err := s.stores.Drafts.SaveDraft(ctx, *draftRec, req.ExpectedRevision); err != nil {
		return nil, err
	}
	return buildDraftView(ctx, exec, *draftRec), nil
}

// RequestConfirmation builds the authoritative diff card and persists a single-use confirm_token.
func (s *RuntimeService) RequestConfirmation(ctx context.Context, tenantID, fdeUserID, packID, draftID string) (*ConfirmView, error) {
	draftRec, err := s.loadOwnedDraft(ctx, tenantID, fdeUserID, packID, draftID)
	if err != nil {
		return nil, err
	}
	exec, res, envCfg, err := s.buildExecutorForPinnedVersion(ctx, tenantID, fdeUserID, draftRec.PackID, draftRec.PackVersion)
	if err != nil {
		return nil, err
	}
	principal, _, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, draftRec.Draft.SessionID, policyEpochFromContext(ctx, 0))
	if err != nil {
		return nil, err
	}
	draft := draftRec.Draft
	sess := &engine.SessionContext{EnvParams: mergeEnvParams(envCfg.ContextDefaults, nil)}
	if err := s.hydrateDraftPrepares(ctx, exec, principal, sess, &draft); err != nil {
		return nil, err
	}
	msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, &draft)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	draftRec.Draft = draft
	draftRec.UpdatedAt = s.now().UTC()
	if err := s.stores.Drafts.SaveDraft(ctx, *draftRec, draftRec.Revision); err != nil {
		return nil, err
	}
	return &ConfirmView{
		DraftID:     draft.ID,
		PackID:      packID,
		PackVersion: res.Version,
		Confirm:     msg,
	}, nil
}

// ConfirmAndExecute atomically consumes confirmToken, executes writes with fail-closed auditing,
// persists final draft status, and maps upstream 401 responses to immediate OAuth invalidation.
func (s *RuntimeService) ConfirmAndExecute(ctx context.Context, tenantID, fdeUserID, packID, draftID, confirmToken string) (*ExecuteView, error) {
	draftRec, err := s.loadOwnedDraft(ctx, tenantID, fdeUserID, packID, draftID)
	if err != nil {
		return nil, err
	}
	exec, res, envCfg, err := s.buildExecutorForPinnedVersion(ctx, tenantID, fdeUserID, draftRec.PackID, draftRec.PackVersion)
	if err != nil {
		return nil, err
	}
	principal, perms, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, draftRec.Draft.SessionID, policyEpochFromContext(ctx, 0))
	if err != nil {
		return nil, err
	}
	draft := draftRec.Draft
	sess := &engine.SessionContext{EnvParams: mergeEnvParams(envCfg.ContextDefaults, nil)}
	report, err := exec.ConfirmAndExecute(ctx, principal, sess, &draft, confirmToken, perms)
	if err != nil {
		return nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	draftRec.Draft = draft
	draftRec.UpdatedAt = s.now().UTC()
	_ = s.stores.Drafts.SaveDraft(ctx, *draftRec, draftRec.Revision)

	if stepsContainAuthExpired(report.Steps) {
		_ = s.oauth.MarkBindingExpired(ctx, tenantID, fdeUserID, packID)
		return nil, ErrOAuthReconnectRequired
	}
	return &ExecuteView{
		DraftID:     draft.ID,
		PackID:      packID,
		PackVersion: res.Version,
		Report:      report,
	}, nil
}

func (s *RuntimeService) buildExecutorForUser(ctx context.Context, tenantID, fdeUserID, packID string) (*engine.Executor, *ResolvedPack, *ProdEnvConfig, error) {
	if anyBlank(tenantID, fdeUserID, packID) {
		return nil, nil, nil, fmt.Errorf("%w: tenant_id, fde_user_id, and pack_id are required", ErrInvalidInput)
	}
	res, err := s.packs.ResolvePackForUser(ctx, tenantID, packID, fdeUserID)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.buildExecutorWithPack(ctx, tenantID, packID, res)
}

func (s *RuntimeService) buildExecutorForPinnedVersion(ctx context.Context, tenantID, fdeUserID, packID, packVersion string) (*engine.Executor, *ResolvedPack, *ProdEnvConfig, error) {
	if anyBlank(tenantID, fdeUserID, packID) {
		return nil, nil, nil, fmt.Errorf("%w: tenant_id, fde_user_id, and pack_id are required", ErrInvalidInput)
	}
	ver := strings.TrimSpace(packVersion)
	if ver == "" {
		return s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	}
	res, err := s.packs.GetVerifiedVersion(ctx, tenantID, packID, ver)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.buildExecutorWithPack(ctx, tenantID, packID, res)
}

func (s *RuntimeService) buildExecutorWithPack(ctx context.Context, tenantID, packID string, res *ResolvedPack) (*engine.Executor, *ResolvedPack, *ProdEnvConfig, error) {
	envCfg, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, packID)
	if err != nil {
		return nil, nil, nil, err
	}
	exec, err := engine.NewExecutor(res.Pack, engine.RuntimeConfig{
		BaseURL:         envCfg.BaseURL,
		AllowedHosts:    envCfg.AllowedHosts,
		AllowPrivateNet: envCfg.AllowPrivateNet,
		ConfirmSecret:   s.confirmSecret,
		Tokens:          s.oauth,
		KillSwitch:      s.killSwitch,
		Audit:           s.audit,
		Drift:           s.drift,
		Now:             s.now,
	}, s.stores.Confirm)
	if err != nil {
		return nil, nil, nil, err
	}
	return exec, res, envCfg, nil
}

func (s *RuntimeService) fetchPrincipalWithPerms(ctx context.Context, exec *engine.Executor, tenantID, fdeUserID, packID, sessionID string, policyEpoch int64) (engine.Principal, []string, error) {
	p := engine.Principal{
		TenantID:    tenantID,
		FDEUserID:   fdeUserID,
		SessionID:   sessionID,
		PolicyEpoch: policyEpoch,
	}
	upstreamUID, perms, err := exec.Requests().FetchPermissionKeys(ctx, p)
	if err != nil {
		return engine.Principal{}, nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
	}
	p.UpstreamUser = upstreamUID
	return p, perms, nil
}

func (s *RuntimeService) loadOwnedDraft(ctx context.Context, tenantID, fdeUserID, packID, draftID string) (*SessionDraftRecord, error) {
	if anyBlank(tenantID, fdeUserID, packID, draftID) {
		return nil, fmt.Errorf("%w: tenant_id, fde_user_id, pack_id, and draft_id are required", ErrInvalidInput)
	}
	rec, err := s.stores.Drafts.GetDraft(ctx, tenantID, draftID)
	if err != nil {
		return nil, err
	}
	if rec.FDEUserID != fdeUserID || rec.PackID != packID {
		return nil, ErrForbidden
	}
	return rec, nil
}

func (s *RuntimeService) hydrateDraftPrepares(ctx context.Context, exec *engine.Executor, principal engine.Principal, sess *engine.SessionContext, draft *engine.SessionPlanDraft) error {
	for i := range draft.Sections {
		sec := &draft.Sections[i]
		if sec.Prepare != nil {
			continue
		}
		op, ok := exec.Catalog().Operation(sec.OpID)
		if !ok || op.Prepare == nil {
			continue
		}
		prepOut, err := engine.RunPrepare(ctx, exec.Pack(), exec.Requests(), nil, principal, op, sec.Values, sess)
		if err != nil {
			return s.interceptAuthErr(ctx, principal.TenantID, principal.FDEUserID, draft.PackID, err)
		}
		sec.Prepare = prepOut
	}
	return nil
}

func (s *RuntimeService) interceptAuthErr(ctx context.Context, tenantID, fdeUserID, packID string, err error) error {
	if isUpstreamAuthExpired(err) {
		if !errors.Is(err, ErrOAuthReconnectRequired) {
			_ = s.oauth.MarkBindingExpired(ctx, tenantID, fdeUserID, packID)
		}
		return ErrOAuthReconnectRequired
	}
	return err
}

// RunPackFlow compiles and executes a verified pack's FlowLang .flow DAG using Hub SPI bridges.
// Live upstream permission_keys and CommitGate are enforced on every invocation.
func (s *RuntimeService) RunPackFlow(
	ctx context.Context,
	tenantID, fdeUserID, packID, flowName string,
	inputs map[string]any,
	dryRun bool,
) (any, error) {
	return s.RunPackFlowWithOptions(ctx, tenantID, fdeUserID, packID, flowName, inputs, dryRun, FlowRunOptions{})
}

// RunPackFlowWithOptions compiles and executes a verified pack's FlowLang .flow DAG with live
// upstream permission checks and a fail-closed HubFlowCommitGate wired into every write commit.
func (s *RuntimeService) RunPackFlowWithOptions(
	ctx context.Context,
	tenantID, fdeUserID, packID, flowName string,
	inputs map[string]any,
	dryRun bool,
	opts FlowRunOptions,
) (any, error) {
	if anyBlank(tenantID, fdeUserID, packID, flowName) {
		return nil, fmt.Errorf("%w: tenant_id, fde_user_id, pack_id, and flow_name are required", ErrInvalidInput)
	}
	exec, res, envCfg, err := s.buildExecutorForUser(ctx, tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	engPrincipal, perms, authHeaders, err := s.prepareFlowAuthAndPerms(ctx, exec, tenantID, fdeUserID, packID, flowName, dryRun)
	if err != nil {
		return nil, err
	}
	principal := flowlang.Principal{
		TenantID: tenantID,
		UserID:   fdeUserID,
	}
	invoker := NewHubCapabilityInvoker(s.capabilities, s.stores, s.packs, s.oauth.cipher, tenantID, packID, EnvClassProd, principal, s.now)
	capStubs, err := invoker.ResolveConsumerCapabilities(ctx, exec.Pack())
	if err != nil {
		return nil, err
	}
	commitGate := &HubFlowCommitGate{
		stores:    s.stores,
		exec:      exec,
		principal: engPrincipal,
		permKeys:  perms,
		opts:      opts,
	}
	flowExec, err := NewFlowLangExecutor(exec.Pack(), FlowLangExecConfig{
		BaseURL:           envCfg.BaseURL,
		Headers:           authHeaders,
		CommitGate:        commitGate,
		AuditStore:        s.stores.Audits,
		Capabilities:      capStubs,
		CapabilityInvoker: invoker,
		Principal:         principal,
		Meta: map[string]any{
			"pack_id":      packID,
			"pack_version": res.Version,
		},
		Now: s.now,
	})
	if err != nil {
		return nil, err
	}
	envVars := map[string]string{"base_url": envCfg.BaseURL}
	if dryRun {
		return flowExec.DryRunFlow(ctx, flowName, inputs, envVars)
	}
	return flowExec.ExecuteFlow(ctx, flowName, inputs, envVars)
}

