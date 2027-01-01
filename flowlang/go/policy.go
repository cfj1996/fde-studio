package flowlang

import (
	"fmt"
	"time"
)

// TaintMode defines how the static checker handles unmasked/unomitted sensitive field exposure.
type TaintMode string

const (
	TaintBlock TaintMode = "block"
	TaintWarn  TaintMode = "warn"
)

// CheckPolicy configures compile-time safety, complexity, and decimal arithmetic rules.
// A nil *CheckPolicy in options resolves to DefaultCheckPolicy(); a non-nil policy is strictly validated.
type CheckPolicy struct {
	MaxReadCalls    int          `json:"max_read_calls"`
	MaxWriteCalls   int          `json:"max_write_calls"`
	MaxASTNodes     int          `json:"max_ast_nodes"`
	MaxExprDepth    int          `json:"max_expr_depth"`
	MaxFnCallDepth  int          `json:"max_fn_call_depth"`
	DecimalDivScale int32        `json:"decimal_div_scale"`
	DecimalRounding RoundingMode `json:"decimal_rounding"`
	TaintPolicy     TaintMode    `json:"taint_policy"`
	RequireDocs     bool         `json:"require_docs"`
}

// DefaultCheckPolicy returns conservative safe compile-time defaults.
func DefaultCheckPolicy() CheckPolicy {
	return CheckPolicy{
		MaxReadCalls:    30,
		MaxWriteCalls:   1,
		MaxASTNodes:     2000,
		MaxExprDepth:    64,
		MaxFnCallDepth:  8,
		DecimalDivScale: 8,
		DecimalRounding: RoundHalfUp,
		TaintPolicy:     TaintBlock,
		RequireDocs:     false,
	}
}

// Validate strictly rejects zero/negative resource caps or unsupported enum modes.
func (p CheckPolicy) Validate() error {
	if p.MaxReadCalls <= 0 {
		return fmt.Errorf("flowlang: policy.max_read_calls must be > 0, got %d", p.MaxReadCalls)
	}
	if p.MaxWriteCalls <= 0 {
		return fmt.Errorf("flowlang: policy.max_write_calls must be > 0, got %d", p.MaxWriteCalls)
	}
	if p.MaxASTNodes <= 0 {
		return fmt.Errorf("flowlang: policy.max_ast_nodes must be > 0, got %d", p.MaxASTNodes)
	}
	if p.MaxExprDepth <= 0 {
		return fmt.Errorf("flowlang: policy.max_expr_depth must be > 0, got %d", p.MaxExprDepth)
	}
	if p.MaxFnCallDepth <= 0 {
		return fmt.Errorf("flowlang: policy.max_fn_call_depth must be > 0, got %d", p.MaxFnCallDepth)
	}
	if p.DecimalDivScale < 1 || p.DecimalDivScale > 34 {
		return fmt.Errorf("flowlang: policy.decimal_div_scale must be in [1,34], got %d", p.DecimalDivScale)
	}
	if p.DecimalRounding != RoundHalfUp && p.DecimalRounding != RoundHalfEven {
		return fmt.Errorf("flowlang: policy.decimal_rounding invalid: %q", p.DecimalRounding)
	}
	if p.TaintPolicy != TaintBlock && p.TaintPolicy != TaintWarn {
		return fmt.Errorf("flowlang: policy.taint_policy invalid: %q", p.TaintPolicy)
	}
	return nil
}

func resolveCheckPolicy(p *CheckPolicy) (CheckPolicy, error) {
	if p == nil {
		return DefaultCheckPolicy(), nil
	}
	if err := p.Validate(); err != nil {
		return CheckPolicy{}, err
	}
	return *p, nil
}

// RuntimeLimits bounds runtime rows, attach fan-out, memory bytes, eval steps, and wall time.
type RuntimeLimits struct {
	MaxRowsPerStage       int           `json:"max_rows_per_stage"`
	MaxAttachFanoutPerRow int           `json:"max_attach_fanout_per_row"`
	MaxMemoryBytes        int64         `json:"max_memory_bytes"`
	MaxEvalSteps          int64         `json:"max_eval_steps"`
	MaxWallTime           time.Duration `json:"max_wall_time"`
	MaxExprWallTime       time.Duration `json:"max_expr_wall_time"`
}

// DefaultRuntimeLimits returns conservative non-zero runtime limits.
func DefaultRuntimeLimits() RuntimeLimits {
	return RuntimeLimits{
		MaxRowsPerStage:       5000,
		MaxAttachFanoutPerRow: 200,
		MaxMemoryBytes:        16 * 1024 * 1024,
		MaxEvalSteps:          100000,
		MaxWallTime:           30 * time.Second,
		MaxExprWallTime:       50 * time.Millisecond,
	}
}

// Validate strictly rejects any <= 0 runtime limit.
func (l RuntimeLimits) Validate() error {
	if l.MaxRowsPerStage <= 0 {
		return fmt.Errorf("flowlang: limits.max_rows_per_stage must be > 0, got %d", l.MaxRowsPerStage)
	}
	if l.MaxAttachFanoutPerRow <= 0 {
		return fmt.Errorf("flowlang: limits.max_attach_fanout_per_row must be > 0, got %d", l.MaxAttachFanoutPerRow)
	}
	if l.MaxMemoryBytes <= 0 {
		return fmt.Errorf("flowlang: limits.max_memory_bytes must be > 0, got %d", l.MaxMemoryBytes)
	}
	if l.MaxEvalSteps <= 0 {
		return fmt.Errorf("flowlang: limits.max_eval_steps must be > 0, got %d", l.MaxEvalSteps)
	}
	if l.MaxWallTime <= 0 {
		return fmt.Errorf("flowlang: limits.max_wall_time must be > 0, got %v", l.MaxWallTime)
	}
	if l.MaxExprWallTime <= 0 {
		return fmt.Errorf("flowlang: limits.max_expr_wall_time must be > 0, got %v", l.MaxExprWallTime)
	}
	return nil
}

// RuntimeConfig configures a FlowLang Runtime instance and its host SPI adapters.
type RuntimeConfig struct {
	Transport    Transport
	Capabilities CapabilityInvoker
	CommitGate   CommitGate
	AuditSink    AuditSink
	Builtins     BuiltinRegistry
	Limits       *RuntimeLimits
	Now          func() time.Time
}

// DefaultRuntimeConfig returns a baseline RuntimeConfig with safe default limits.
func DefaultRuntimeConfig() RuntimeConfig {
	lim := DefaultRuntimeLimits()
	return RuntimeConfig{
		Limits: &lim,
		Now:    time.Now,
	}
}

func resolveRuntimeLimits(l *RuntimeLimits) (RuntimeLimits, error) {
	if l == nil {
		return DefaultRuntimeLimits(), nil
	}
	if err := l.Validate(); err != nil {
		return RuntimeLimits{}, err
	}
	return *l, nil
}
