package mcp

import (
	"context"
	"fmt"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
)

// CAPv1ToolDescriptor models an MCP tool with standard `annotations["x-fde"]` discovery metadata (CAP v1 §2).
type CAPv1ToolDescriptor struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Annotations map[string]any `json:"annotations"`
}

// BuildXFDEAnnotation builds the host-agnostic `annotations["x-fde"]` metadata block.
func BuildXFDEAnnotation(scope auth.TenantEnvScope, c RegisteredCAPCapability) map[string]any {
	readOnly := c.ApprovalPhase == "none"
	destructive := c.ApprovalPhase == "prepare" || c.ApprovalPhase == "apply"
	return map[string]any{
		"readOnlyHint":    readOnly,
		"destructiveHint": destructive,
		"x-fde": map[string]any{
			"protocol":       "fde.cap.v1",
			"tenant_id":      scope.TenantID,
			"env":            scope.Env,
			"system_id":      c.SystemID,
			"object_id":      c.ObjectID,
			"domain":         c.Domain,
			"approval_phase": c.ApprovalPhase,
			"execution_mode": string(c.ExecutionMode),
			"evidence_tier":  string(c.EvidenceTier),
			"pack_digest":    c.PackDigest,
		},
	}
}

// DiscoverCAPv1Tools returns O(1)-filtered tools for the caller's (tenant_id, env),
// strictly hiding `approval_phase == "apply"` tools from normal chat discovery (CAP v1 §2).
func DiscoverCAPv1Tools(
	principal *auth.Principal,
	reg *TenantPackRegistry,
	objectFilter string,
) ([]CAPv1ToolDescriptor, error) {
	scope, err := auth.ScopeFromPrincipal(principal)
	if err != nil {
		return nil, err
	}
	caps := reg.List(scope)
	out := make([]CAPv1ToolDescriptor, 0, len(caps)+1)
	for _, c := range caps {
		if c.ApprovalPhase == "apply" {
			// Apply phase is strictly out-of-band human confirmation; NEVER exposed to chat discovery.
			continue
		}
		if objectFilter != "" && c.ObjectID != objectFilter {
			continue
		}
		name := c.CapabilityID
		if c.ApprovalPhase == "prepare" {
			name = c.CapabilityID + ".stage"
		}
		out = append(out, CAPv1ToolDescriptor{
			Name:        name,
			Description: c.Description,
			Annotations: BuildXFDEAnnotation(scope, c),
		})
	}
	// Always expose built-in read-only `hub.change.get` review tool for host anti-tamper verification.
	out = append(out, CAPv1ToolDescriptor{
		Name:        "hub.change.get",
		Description: "Read-only fetch of an immutable CAP v1 staged change plan and canonical review.digest.",
		Annotations: map[string]any{
			"readOnlyHint":    true,
			"destructiveHint": false,
			"x-fde": map[string]any{
				"protocol":       "fde.cap.v1",
				"tenant_id":      scope.TenantID,
				"env":            scope.Env,
				"approval_phase": "none",
			},
		},
	})
	return out, nil
}

// HandleHubChangeGet executes the read-only `hub.change.get` MCP tool scoped strictly to (tenant_id, env).
func HandleHubChangeGet(
	ctx context.Context,
	principal *auth.Principal,
	svc *approval.CAPv1Service,
	changeID string,
) (*approval.CAPv1Plan, error) {
	if svc == nil {
		return nil, fmt.Errorf("cap v1 approval service not configured")
	}
	return svc.GetPlan(ctx, principal, changeID)
}
