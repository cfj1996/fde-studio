package pipeline

import (
	"context"
	"errors"
	"fmt"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

var (
	// ErrExecutionModeNotImplemented is returned deterministically (HTTP 501) for reserved wasm_extension mode.
	ErrExecutionModeNotImplemented = errors.New("EXECUTION_MODE_NOT_IMPLEMENTED")
	ErrEvidenceTierBlocked         = errors.New("EVIDENCE_TIER_NOT_VALIDATED")
	ErrKillSwitchActive            = errors.New("KILL_SWITCH_ACTIVE")
	ErrPermissionDenied            = errors.New("PERMISSION_DENIED")
	ErrPolicyEpochRevoked          = errors.New("TOKEN_REVOKED")
	ErrGuardrailViolation          = errors.New("GUARDRAIL_VIOLATION")
	ErrPayloadBudgetExceeded       = errors.New("PAYLOAD_BUDGET_EXCEEDED")
)

// InvokeRequest carries capability metadata, caller principal, and parameters into CapabilityInvoker.
type InvokeRequest struct {
	Principal           *auth.Principal
	CapabilityID        string
	SystemID            string
	ObjectID            string
	ConnectorID         string
	ExecutionMode       pack.ExecutionMode
	EvidenceTier        pack.EvidenceTier
	RequiredPermissions []string
	GuardrailExprs      []string
	Input               map[string]any
	RawCallerAuthHeader string // NEVER forwarded downstream (No-Token-Passthrough invariant)
}

// InvokeResult holds normalized execution output after PostDLP and payload budgeting.
type InvokeResult struct {
	Status     string         `json:"status"`
	Data       map[string]any `json:"data"`
	Warnings   []string       `json:"warnings,omitempty"`
	EngineUsed string         `json:"engine_used"`
}

// PrepareResult holds normalized CAP v1 Stage-1 prepare output across both declarative & managed_mcp engines.
type PrepareResult struct {
	Target       map[string]any          `json:"target"`
	Before       map[string]any          `json:"before"`
	Proposed     map[string]any          `json:"proposed"`
	Diff         []map[string]any        `json:"diff"`
	SnapshotHash string                  `json:"snapshot_hash"`
	Warnings     []string                `json:"warnings,omitempty"`
	Steps        []string                `json:"steps,omitempty"`
	Review       pack.ApprovalReviewSpec `json:"review"`
}

// CapabilityInvoker is the unified dual-engine execution contract wrapped by GovernanceMiddleware (CAP v1 §4).
type CapabilityInvoker interface {
	InvokeQuery(ctx context.Context, req InvokeRequest) (*InvokeResult, error)
	InvokePrepare(ctx context.Context, req InvokeRequest) (*PrepareResult, error)
	InvokeWrite(ctx context.Context, req InvokeRequest) (*InvokeResult, error)
	InvokeReadback(ctx context.Context, req InvokeRequest) (*InvokeResult, error)
}

// DualEngineRouter dispatches requests by ExecutionMode:
// - declarative -> DeclarativeExecutor
// - managed_mcp -> MCPProxyExecutor
// - wasm_extension -> deterministic 501 EXECUTION_MODE_NOT_IMPLEMENTED (zero silent fallback).
type DualEngineRouter struct {
	Declarative CapabilityInvoker
	ManagedMCP  CapabilityInvoker
}

func (r *DualEngineRouter) pick(mode pack.ExecutionMode) (CapabilityInvoker, error) {
	switch mode {
	case "", pack.ExecutionModeDeclarative:
		if r.Declarative == nil {
			return nil, fmt.Errorf("%w: declarative executor not configured", ErrExecutionModeNotImplemented)
		}
		return r.Declarative, nil
	case pack.ExecutionModeManagedMCP:
		if r.ManagedMCP == nil {
			return nil, fmt.Errorf("%w: managed_mcp executor not configured", ErrExecutionModeNotImplemented)
		}
		return r.ManagedMCP, nil
	case pack.ExecutionModeWasmExtension:
		return nil, fmt.Errorf("%w: wasm_extension is reserved and not enabled in this release", ErrExecutionModeNotImplemented)
	default:
		return nil, fmt.Errorf("%w: unknown execution_mode %q", ErrExecutionModeNotImplemented, mode)
	}
}

func (r *DualEngineRouter) InvokeQuery(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	eng, err := r.pick(req.ExecutionMode)
	if err != nil {
		return nil, err
	}
	return eng.InvokeQuery(ctx, req)
}

func (r *DualEngineRouter) InvokePrepare(ctx context.Context, req InvokeRequest) (*PrepareResult, error) {
	eng, err := r.pick(req.ExecutionMode)
	if err != nil {
		return nil, err
	}
	return eng.InvokePrepare(ctx, req)
}

func (r *DualEngineRouter) InvokeWrite(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	eng, err := r.pick(req.ExecutionMode)
	if err != nil {
		return nil, err
	}
	return eng.InvokeWrite(ctx, req)
}

func (r *DualEngineRouter) InvokeReadback(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	eng, err := r.pick(req.ExecutionMode)
	if err != nil {
		return nil, err
	}
	return eng.InvokeReadback(ctx, req)
}
