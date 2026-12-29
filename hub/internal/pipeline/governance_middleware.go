package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// GovernancePolicyChecker provides externalized policy epoch, kill-switch, federated permission, and audit hooks.
type GovernancePolicyChecker interface {
	CurrentPolicyEpoch(ctx context.Context, tenantID, userID string) (int64, error)
	IsKillSwitchBlocked(ctx context.Context, tenantID, env, systemID, capabilityID string, isWrite bool) (bool, string)
	CheckFederatedPermissions(ctx context.Context, tenantID, env, userID string, requiredKeys []string) (bool, error)
	RecordAudit(ctx context.Context, tenantID, env, userID, capabilityID, phase, outcome string)
}

// GovernanceMiddleware physically wraps ALL CapabilityInvoker engines in fixed non-bypassable order (CAP v1 §4):
// TenantEnvCheck -> PolicyEpoch & KillSwitch -> EvidenceTierGate(prod) -> FederatedPermissionCheck(Fail-Closed)
// -> PreCEL -> DelegateToEngine -> PostDLP & PayloadBudget -> ImmutableAudit.
type GovernanceMiddleware struct {
	Next            CapabilityInvoker
	Policy          GovernancePolicyChecker
	CEL             *celengine.Engine
	MaxPayloadBytes int
}

func NewGovernanceMiddleware(next CapabilityInvoker, policy GovernancePolicyChecker) (*GovernanceMiddleware, error) {
	celEng, err := celengine.NewEngine()
	if err != nil {
		return nil, fmt.Errorf("init governance CEL engine: %w", err)
	}
	return &GovernanceMiddleware{
		Next:            next,
		Policy:          policy,
		CEL:             celEng,
		MaxPayloadBytes: 256 * 1024,
	}, nil
}

func (g *GovernanceMiddleware) enforcePreChecks(ctx context.Context, req *InvokeRequest, phase string, isWrite bool) (string, string, error) {
	tid, env, err := auth.RequirePrincipalTenantEnv(req.Principal)
	if err != nil {
		return "", "", err
	}
	// Strip caller authorization header so downstream engines NEVER receive caller tokens.
	req.RawCallerAuthHeader = ""

	if g.Policy != nil {
		curEpoch, err := g.Policy.CurrentPolicyEpoch(ctx, tid, req.Principal.Sub)
		if err != nil || req.Principal.PolicyEpoch < curEpoch {
			g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, phase, "revoked_epoch")
			return tid, env, fmt.Errorf("%w: token policy_epoch=%d < current=%d", ErrPolicyEpochRevoked, req.Principal.PolicyEpoch, curEpoch)
		}
		if blocked, reason := g.Policy.IsKillSwitchBlocked(ctx, tid, env, req.SystemID, req.CapabilityID, isWrite); blocked {
			g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, phase, "kill_switch_blocked")
			return tid, env, fmt.Errorf("%w: %s", ErrKillSwitchActive, reason)
		}
	}

	if env == pack.EnvProd && req.EvidenceTier != pack.EvidenceTierRuntimeValidated {
		if g.Policy != nil {
			g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, phase, "evidence_blocked")
		}
		return tid, env, fmt.Errorf("%w: prod requires runtime_validated, got %q", ErrEvidenceTierBlocked, req.EvidenceTier)
	}

	// Fail-Closed federated permission check
	if len(req.RequiredPermissions) > 0 {
		if g.Policy == nil {
			return tid, env, fmt.Errorf("%w: permission provider unavailable (fail-closed)", ErrPermissionDenied)
		}
		allowed, err := g.Policy.CheckFederatedPermissions(ctx, tid, env, req.Principal.Sub, req.RequiredPermissions)
		if err != nil || !allowed {
			g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, phase, "permission_denied")
			return tid, env, fmt.Errorf("%w: missing required permissions %v", ErrPermissionDenied, req.RequiredPermissions)
		}
	}

	// PreCEL deterministic guardrails
	if g.CEL != nil && len(req.GuardrailExprs) > 0 {
		vars := celengine.EvalContext{Input: req.Input}
		for _, expr := range req.GuardrailExprs {
			ok, err := g.CEL.EvalBool(expr, vars)
			if err != nil || !ok {
				if g.Policy != nil {
					g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, phase, "guardrail_blocked")
				}
				return tid, env, fmt.Errorf("%w: expression %q rejected", ErrGuardrailViolation, expr)
			}
		}
	}
	return tid, env, nil
}

var (
	rePhone  = regexp.MustCompile(`\b1[3-9]\d{9}\b`)
	reIDCard = regexp.MustCompile(`\b\d{17}[\dXx]\b`)
	reBearer = regexp.MustCompile(`(?i)bearer\s+[a-z0-9._-]{8,}`)
)

// ScrubDLPPayload masks PII (Chinese mobile, ID card, Bearer secrets) recursively before returning to any LLM/host.
func ScrubDLPPayload(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		kl := strings.ToLower(k)
		if strings.Contains(kl, "password") || strings.Contains(kl, "secret") || strings.Contains(kl, "cookie") || strings.Contains(kl, "authorization") {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = scrubDLPValue(v)
	}
	return out
}

func scrubDLPValue(v any) any {
	switch val := v.(type) {
	case string:
		s := reBearer.ReplaceAllString(val, "Bearer [REDACTED]")
		s = reIDCard.ReplaceAllString(s, "[REDACTED_ID]")
		s = rePhone.ReplaceAllString(s, "[REDACTED_PHONE]")
		return s
	case map[string]any:
		return ScrubDLPPayload(val)
	case []any:
		arr := make([]any, len(val))
		for i, item := range val {
			arr[i] = scrubDLPValue(item)
		}
		return arr
	default:
		return val
	}
}

func (g *GovernanceMiddleware) enforcePostAndAudit(ctx context.Context, tid, env, userID, capID, phase string, res *InvokeResult, err error) (*InvokeResult, error) {
	if err != nil {
		if g.Policy != nil {
			g.Policy.RecordAudit(ctx, tid, env, userID, capID, phase, "error")
		}
		return nil, err
	}
	if res != nil && res.Data != nil {
		res.Data = ScrubDLPPayload(res.Data)
		if g.MaxPayloadBytes > 0 {
			if raw, mErr := json.Marshal(res.Data); mErr == nil && len(raw) > g.MaxPayloadBytes {
				if g.Policy != nil {
					g.Policy.RecordAudit(ctx, tid, env, userID, capID, phase, "payload_budget_exceeded")
				}
				return nil, fmt.Errorf("%w: response size %d > %d", ErrPayloadBudgetExceeded, len(raw), g.MaxPayloadBytes)
			}
		}
	}
	if g.Policy != nil {
		g.Policy.RecordAudit(ctx, tid, env, userID, capID, phase, "ok")
	}
	return res, nil
}

func (g *GovernanceMiddleware) InvokeQuery(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	tid, env, err := g.enforcePreChecks(ctx, &req, "query", false)
	if err != nil {
		return nil, err
	}
	res, err := g.Next.InvokeQuery(ctx, req)
	return g.enforcePostAndAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, "query", res, err)
}

func (g *GovernanceMiddleware) InvokePrepare(ctx context.Context, req InvokeRequest) (*PrepareResult, error) {
	tid, env, err := g.enforcePreChecks(ctx, &req, "prepare", false)
	if err != nil {
		return nil, err
	}
	res, err := g.Next.InvokePrepare(ctx, req)
	if err != nil {
		if g.Policy != nil {
			g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, "prepare", "error")
		}
		return nil, err
	}
	if res != nil {
		res.Before = ScrubDLPPayload(res.Before)
		res.Proposed = ScrubDLPPayload(res.Proposed)
	}
	if g.Policy != nil {
		g.Policy.RecordAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, "prepare", "ok")
	}
	return res, nil
}

func (g *GovernanceMiddleware) InvokeWrite(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	tid, env, err := g.enforcePreChecks(ctx, &req, "write", true)
	if err != nil {
		return nil, err
	}
	res, err := g.Next.InvokeWrite(ctx, req)
	return g.enforcePostAndAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, "write", res, err)
}

func (g *GovernanceMiddleware) InvokeReadback(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	tid, env, err := g.enforcePreChecks(ctx, &req, "readback", false)
	if err != nil {
		return nil, err
	}
	res, err := g.Next.InvokeReadback(ctx, req)
	return g.enforcePostAndAudit(ctx, tid, env, req.Principal.Sub, req.CapabilityID, "readback", res, err)
}
