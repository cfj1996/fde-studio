package pack

import (
	"fmt"
	"strings"
)

// ConnectorKind classifies downstream system execution transport (Spec Kit 006 · T036).
type ConnectorKind string

const (
	ConnectorKindHTTPAPI       ConnectorKind = "http_api"
	ConnectorKindManagedMCP    ConnectorKind = "managed_mcp"
	ConnectorKindWasmExtension ConnectorKind = "wasm_extension"
)

func (k ConnectorKind) IsValid() bool {
	switch k {
	case ConnectorKindHTTPAPI, ConnectorKindManagedMCP, ConnectorKindWasmExtension:
		return true
	default:
		return false
	}
}

// ExecutionMode selects which engine executes a CapabilityIR behind GovernanceMiddleware.
type ExecutionMode string

const (
	ExecutionModeDeclarative   ExecutionMode = "declarative"
	ExecutionModeManagedMCP    ExecutionMode = "managed_mcp"
	ExecutionModeWasmExtension ExecutionMode = "wasm_extension"
)

func (m ExecutionMode) IsValid() bool {
	switch m {
	case ExecutionModeDeclarative, ExecutionModeManagedMCP, ExecutionModeWasmExtension:
		return true
	default:
		return false
	}
}

// EvidenceTier represents objective verification status (Spec Kit 006 · FR-006).
type EvidenceTier string

const (
	EvidenceTierSourceConfirmed  EvidenceTier = "source_confirmed"
	EvidenceTierRuntimeValidated EvidenceTier = "runtime_validated"
	EvidenceTierStale            EvidenceTier = "stale"
	EvidenceTierBlocked          EvidenceTier = "blocked"
)

func (t EvidenceTier) IsValid() bool {
	switch t {
	case EvidenceTierSourceConfirmed, EvidenceTierRuntimeValidated, EvidenceTierStale, EvidenceTierBlocked:
		return true
	default:
		return false
	}
}

// ObjectRef binds a capability to its canonical BusinessObject ontology anchor.
type ObjectRef struct {
	ObjectID   string `json:"object_id" yaml:"object_id"`
	SystemID   string `json:"system_id" yaml:"system_id"`
	PrimaryKey string `json:"primary_key" yaml:"primary_key"`
}

// ReadbackSpec defines post-write independent authoritative readback verification.
type ReadbackSpec struct {
	OpID        string   `json:"op_id" yaml:"op_id"`
	MatchFields []string `json:"match_fields" yaml:"match_fields"`
	TimeoutMS   int      `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"`
}

// ApprovalHighlight renders a key-value review callout in any host-agnostic approval card.
type ApprovalHighlight struct {
	Label    string `json:"label" yaml:"label"`
	Value    string `json:"value" yaml:"value"`
	Emphasis string `json:"emphasis" yaml:"emphasis"`
}

// ApprovalEditableField defines bounded fields a human approver may revise before applying.
type ApprovalEditableField struct {
	ID      string   `json:"id" yaml:"id"`
	Label   string   `json:"label" yaml:"label"`
	Type    string   `json:"type" yaml:"type"` // number | string | enum | boolean
	Min     *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max     *float64 `json:"max,omitempty" yaml:"max,omitempty"`
	Options []string `json:"options,omitempty" yaml:"options,omitempty"`
	Value   any      `json:"value,omitempty" yaml:"value,omitempty"`
}

// ApprovalReviewSpec carries host-agnostic declarative approval review metadata (CAP v1 §3.1).
type ApprovalReviewSpec struct {
	Version        int                     `json:"version" yaml:"version"`
	Mode           string                  `json:"mode" yaml:"mode"`
	Highlights     []ApprovalHighlight     `json:"highlights" yaml:"highlights"`
	EditableFields []ApprovalEditableField `json:"editable_fields" yaml:"editable_fields"`
	Digest         string                  `json:"digest,omitempty" yaml:"digest,omitempty"`
}

// ValidateCAPv1Extension validates connector kind, execution mode, and evidence tier.
func ValidateCAPv1Extension(kind ConnectorKind, mode ExecutionMode, tier EvidenceTier) error {
	if kind != "" && !kind.IsValid() {
		return fmt.Errorf("invalid connector_kind %q", kind)
	}
	if mode != "" && !mode.IsValid() {
		return fmt.Errorf("invalid execution_mode %q", mode)
	}
	if tier != "" && !tier.IsValid() {
		return fmt.Errorf("invalid evidence_tier %q", tier)
	}
	if kind == ConnectorKindManagedMCP && mode == ExecutionModeDeclarative {
		return fmt.Errorf("managed_mcp connector cannot run declarative execution_mode")
	}
	return nil
}

// NormalizeExecutionMode defaults empty execution_mode to declarative for legacy packs.
func NormalizeExecutionMode(raw string) ExecutionMode {
	switch ExecutionMode(strings.ToLower(strings.TrimSpace(raw))) {
	case ExecutionModeManagedMCP:
		return ExecutionModeManagedMCP
	case ExecutionModeWasmExtension:
		return ExecutionModeWasmExtension
	default:
		return ExecutionModeDeclarative
	}
}
