package engine

import (
	"context"
	"time"
)

const (
	// DefaultCELTimeout is the default wall-clock timeout for a single CEL evaluation.
	DefaultCELTimeout = 50 * time.Millisecond
	// DefaultCELCostLimit is the default runtime cost cap for a single CEL evaluation.
	DefaultCELCostLimit uint64 = 100000
	// DefaultHTTPTimeout is the default timeout for outbound upstream HTTP calls.
	DefaultHTTPTimeout = 15 * time.Second
	// DefaultDriftTripThreshold is the consecutive schema-drift count before auto-disabling an operation.
	DefaultDriftTripThreshold = 3
	// DefaultCELEvalCacheSize is the default bounded LRU size for compiled CEL programs.
	DefaultCELEvalCacheSize = 512
)

// Principal identifies the authenticated caller and session scope executing BizPack operations.
type Principal struct {
	TenantID     string
	FDEUserID    string
	UpstreamUser string
	SessionID    string
	PolicyEpoch  int64
}

// KillSwitchMode controls runtime availability for a tenant, pack, or operation.
type KillSwitchMode string

const (
	KillSwitchNone     KillSwitchMode = ""
	KillSwitchReadOnly KillSwitchMode = "readonly"
	KillSwitchDisabled KillSwitchMode = "disabled"
)

// KillSwitch queries the control plane for active emergency circuit-breaker states.
type KillSwitch interface {
	Check(ctx context.Context, tenantID, packID, opID string) KillSwitchMode
}

// TokenProvider supplies short-lived upstream access tokens for a Principal and pack.
type TokenProvider interface {
	AccessToken(ctx context.Context, p Principal, packID string) (string, error)
}

// SecretProvider supplies per-tenant static credentials (strictly separated from per-user OAuth tokens).
type SecretProvider interface {
	TenantSecret(ctx context.Context, tenantID, packID, connectorID, key string) (string, error)
}

// DriftReporter notifies the control plane when upstream schema or contract drift trips an operation.
type DriftReporter interface {
	ReportDrift(ctx context.Context, tenantID, packID, opID, reason string)
}

// AuditEventKind classifies two-phase write and readback audit records.
type AuditEventKind string

const (
	AuditWriteIntent AuditEventKind = "WRITE_INTENT"
	AuditWriteResult AuditEventKind = "WRITE_RESULT"
	AuditReadback    AuditEventKind = "READBACK"
)

// AuditEvent records an immutable write intent, execution result, or readback verification outcome.
type AuditEvent struct {
	Kind             AuditEventKind `json:"kind"`
	Timestamp        time.Time      `json:"timestamp"`
	TenantID         string         `json:"tenant_id"`
	FDEUserID        string         `json:"fde_user_id"`
	UpstreamUserID   string         `json:"upstream_user_id"`
	SessionID        string         `json:"session_id"`
	PackID           string         `json:"pack_id"`
	PackVersion      string         `json:"pack_version"`
	PackDigest       string         `json:"pack_digest"`
	PolicyEpoch      int64          `json:"policy_epoch"`
	DraftID          string         `json:"draft_id"`
	ConfirmTokenID   string         `json:"confirm_token_id"`
	OpID             string         `json:"op_id"`
	StepID           string         `json:"step_id"`
	IdempotencyKey   string         `json:"idempotency_key"`
	SanitizedInput   map[string]any `json:"sanitized_input"`
	Status           string         `json:"status"` // intent | succeeded | failed | unknown_outcome
	ReadbackVerified *bool          `json:"readback_verified,omitempty"`
	ErrorMessage     string         `json:"error_message,omitempty"`
}

// AuditSink persists two-phase audit records. Returning an error for WRITE_INTENT must fail-closed.
type AuditSink interface {
	Record(ctx context.Context, ev AuditEvent) error
}

// RuntimeConfig configures outbound sandboxing, CEL budgets, confirmation secrets, and control-plane hooks.
type RuntimeConfig struct {
	BaseURL            string
	ConnectorBaseURLs  map[string]string
	AllowedHosts       []string
	AllowPrivateNet    bool
	ConfirmSecret      []byte
	CELTimeout         time.Duration
	CELCostLimit       uint64
	HTTPTimeout        time.Duration
	DriftTripThreshold int
	Tokens             TokenProvider
	Secrets            SecretProvider
	KillSwitch         KillSwitch
	Audit              AuditSink
	Drift              DriftReporter
	Now                func() time.Time
}

func (c RuntimeConfig) withDefaults() RuntimeConfig {
	if c.CELTimeout <= 0 {
		c.CELTimeout = DefaultCELTimeout
	}
	if c.CELCostLimit == 0 {
		c.CELCostLimit = DefaultCELCostLimit
	}
	if c.HTTPTimeout <= 0 {
		c.HTTPTimeout = DefaultHTTPTimeout
	}
	if c.DriftTripThreshold <= 0 {
		c.DriftTripThreshold = DefaultDriftTripThreshold
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}
