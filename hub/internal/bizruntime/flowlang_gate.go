package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
)

// ErrFlowCommitApprovalRequired indicates a FlowLang write commit was blocked by CommitGate
// because no valid confirm_token or approved dispatching plan authorized it.
var ErrFlowCommitApprovalRequired = errors.New("bizruntime: flow write commit requires verified confirmation or approval")

// FlowRunOptions configures optional commit authorization metadata for RunPackFlow.
type FlowRunOptions struct {
	ConfirmToken string `json:"confirm_token,omitempty"`
	ApprovalID   string `json:"approval_id,omitempty"`
	PlanDigest   string `json:"plan_digest,omitempty"`
}

// HubFlowCommitGate enforces kill-switch, live upstream permission_keys, and explicit
// confirm_token / approved-plan authorization before ANY FlowLang write commit executes.
type HubFlowCommitGate struct {
	stores    *Stores
	exec      *engine.Executor
	principal engine.Principal
	permKeys  []string
	opts      FlowRunOptions
}

var _ flowlang.CommitGate = (*HubFlowCommitGate)(nil)

// AuthorizeCommit blocks FlowLang write commits unless kill-switches, live permissions, and
// an explicit single-use confirmation or approved plan authorize the write.
func (g *HubFlowCommitGate) AuthorizeCommit(ctx context.Context, req flowlang.CommitGateRequest) error {
	if g == nil || g.exec == nil || g.stores == nil {
		return fmt.Errorf("%w: commit gate not configured", ErrOperationBlocked)
	}
	packID := g.exec.Pack().Manifest.ID
	if g.stores.KillSwitches != nil {
		ks := &KillSwitchAdapter{store: g.stores.KillSwitches}
		for _, targetOp := range []string{req.FlowName, req.EndpointID} {
			if targetOp == "" {
				continue
			}
			mode := ks.Check(ctx, g.principal.TenantID, packID, targetOp)
			if mode == engine.KillSwitchDisabled || mode == engine.KillSwitchReadOnly {
				return fmt.Errorf("%w: flow commit %q blocked by kill-switch (%s)", ErrOperationBlocked, req.FlowName, mode)
			}
		}
	}

	if err := authorizeMatchedFlowOperations(ctx, g.exec, g.principal, g.permKeys, req.FlowName, req.EndpointID); err != nil {
		return err
	}

	if aid := strings.TrimSpace(g.opts.ApprovalID); aid != "" {
		return g.verifyApprovedPlan(ctx, packID, aid)
	}
	if tok := strings.TrimSpace(g.opts.ConfirmToken); tok != "" {
		return g.verifyConfirmToken(ctx, tok)
	}
	return fmt.Errorf("%w: flow %q endpoint %q", ErrFlowCommitApprovalRequired, req.FlowName, req.EndpointID)
}

func (g *HubFlowCommitGate) verifyApprovedPlan(ctx context.Context, packID, approvalID string) error {
	if g.stores.Approvals == nil {
		return fmt.Errorf("%w: approval store unavailable", ErrFlowCommitApprovalRequired)
	}
	plan, err := g.stores.Approvals.GetApprovalPlan(ctx, g.principal.TenantID, approvalID)
	if err != nil {
		return fmt.Errorf("%w: approval %q not found", ErrFlowCommitApprovalRequired, approvalID)
	}
	if plan.PackID != packID || plan.InitiatorUserID != g.principal.FDEUserID {
		return fmt.Errorf("%w: approval %q does not match pack or initiator", ErrForbidden, approvalID)
	}
	if plan.Status != ApprovalStatusDispatching {
		return fmt.Errorf("%w: approval %q is in status %q (must be dispatching)", ErrFlowCommitApprovalRequired, approvalID, plan.Status)
	}
	if exp := strings.TrimSpace(g.opts.PlanDigest); exp != "" && exp != plan.PlanDigest {
		return ErrApprovalDigestMismatch
	}
	return nil
}

func (g *HubFlowCommitGate) verifyConfirmToken(ctx context.Context, tokenID string) error {
	if g.stores.Confirm == nil {
		return fmt.Errorf("%w: confirm store unavailable", ErrFlowCommitApprovalRequired)
	}
	rec, err := g.stores.Confirm.ClaimForExecution(ctx, tokenID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFlowCommitApprovalRequired, err)
	}
	if rec.TenantID != g.principal.TenantID || rec.UserID != g.principal.FDEUserID || rec.PackID != g.exec.Pack().Manifest.ID {
		return fmt.Errorf("%w: confirm token does not match caller or pack", ErrForbidden)
	}
	return nil
}

func (s *RuntimeService) prepareFlowAuthAndPerms(
	ctx context.Context,
	exec *engine.Executor,
	tenantID, fdeUserID, packID, flowName string,
	dryRun bool,
) (engine.Principal, []string, map[string]string, error) {
	pe := policyEpochFromContext(ctx, 0)
	principal := engine.Principal{
		TenantID:    tenantID,
		FDEUserID:   fdeUserID,
		PolicyEpoch: pe,
	}
	var perms []string
	headers := make(map[string]string)

	pack := exec.Pack()
	authCfg := pack.Manifest.Auth
	if strings.TrimSpace(authCfg.PermissionKeysRequest) != "" {
		p, livePerms, err := s.fetchPrincipalWithPerms(ctx, exec, tenantID, fdeUserID, packID, "", pe)
		if err != nil {
			return engine.Principal{}, nil, nil, err
		}
		principal = p
		perms = livePerms
	}

	if s.killSwitch != nil {
		mode := s.killSwitch.Check(ctx, tenantID, packID, flowName)
		if mode == engine.KillSwitchDisabled {
			return engine.Principal{}, nil, nil, fmt.Errorf("%w: flow %q is kill-switched", ErrOperationBlocked, flowName)
		}
	}
	if err := authorizeMatchedFlowOperations(ctx, exec, principal, perms, flowName, ""); err != nil {
		return engine.Principal{}, nil, nil, err
	}

	// If pack uses upstream permission keys and has no matching unguarded op, enforce non-empty permissions
	// or explicit permission_keys match so unauthorized employees are rejected with 403.
	if strings.TrimSpace(authCfg.PermissionKeysRequest) != "" && len(perms) == 0 && !dryRun {
		return engine.Principal{}, nil, nil, fmt.Errorf("%w: caller has no upstream permission_keys for pack %q", ErrOperationBlocked, packID)
	}

	authType := strings.ToLower(strings.TrimSpace(authCfg.Type))
	if authType != "" && authType != "none" {
		tok, err := s.oauth.AccessToken(ctx, principal, packID)
		if err != nil {
			return engine.Principal{}, nil, nil, s.interceptAuthErr(ctx, tenantID, fdeUserID, packID, err)
		}
		if strings.TrimSpace(tok) != "" {
			headers["Authorization"] = "Bearer " + tok
		}
	}
	return principal, perms, headers, nil
}

func authorizeMatchedFlowOperations(
	ctx context.Context,
	exec *engine.Executor,
	principal engine.Principal,
	perms []string,
	flowName string,
	endpointID string,
) error {
	normFlow := strings.TrimSpace(flowName)
	normFlowDot := strings.ReplaceAll(strings.TrimSuffix(normFlow, ".flow"), "/", ".")
	normEndpoint := strings.TrimSpace(endpointID)
	for i := range exec.Pack().Operations {
		op := &exec.Pack().Operations[i]
		if !operationMatchesFlow(op, normFlow, normFlowDot, normEndpoint) {
			continue
		}
		if !exec.Catalog().CanExecute(ctx, principal, perms, op.ID) {
			return fmt.Errorf("%w: lacks permission or kill-switched for operation %q", ErrOperationBlocked, op.ID)
		}
	}
	return nil
}

func operationMatchesFlow(op *bizpack.Operation, flowName, flowDot, endpointID string) bool {
	if op == nil {
		return false
	}
	if op.ID == flowName || (flowDot != "" && (op.ID == flowDot || strings.HasSuffix(op.ID, "."+flowDot))) {
		return true
	}
	if endpointID != "" {
		if op.ID == endpointID {
			return true
		}
		if op.Commit != nil && op.Commit.Call == endpointID {
			return true
		}
	}
	return false
}
