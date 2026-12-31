package flowlang

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// FuncManifest is the language-neutral signature and governance contract for a host-registered platform function.
// It is shared across Go, TypeScript/Node, Rust, CLI, and Studio for zero-code-string static checking and IR pinning.
type FuncManifest struct {
	Name          string   `json:"name"`
	Doc           string   `json:"doc,omitempty"`
	Params        []string `json:"params"`
	Return        string   `json:"return"`
	ClearsTaint   bool     `json:"clears_taint,omitempty"`
	Cost          int64    `json:"cost,omitempty"`
	Version       string   `json:"version,omitempty"`
	Deterministic *bool    `json:"deterministic,omitempty"`
}

// FuncHandler implements a host platform function in native Go.
type FuncHandler func(ctx *EvalContext, args []Value) (Value, error)

// FuncRegistry is a concurrency-safe BuiltinRegistry for registering native host platform functions
// (e.g. encrypt_name, encrypt_bank_card, custom numeric/financial calculators) with automatic static
// signature validation, core-builtin shadowing protection, and manifest export.
type FuncRegistry struct {
	mu        sync.RWMutex
	funcs     map[string]BuiltinFunc
	manifests map[string]FuncManifest
}

// NewFuncRegistry creates an empty host platform function registry.
func NewFuncRegistry() *FuncRegistry {
	return &FuncRegistry{
		funcs:     make(map[string]BuiltinFunc),
		manifests: make(map[string]FuncManifest),
	}
}

// Register binds a native Go handler to a validated FuncManifest.
// It rejects invalid names, core builtin shadowing, duplicate names, and malformed type signatures.
func (r *FuncRegistry) Register(m FuncManifest, handler FuncHandler) error {
	norm, paramTypes, retType, err := validateFuncManifest(m)
	if err != nil {
		return err
	}
	if handler == nil {
		return fmt.Errorf("flowlang: handler is required for platform function %q", norm.Name)
	}
	return r.insert(norm, paramTypes, retType, handler)
}

// MustRegister calls Register and panics on misconfiguration (convenient during host startup).
func (r *FuncRegistry) MustRegister(m FuncManifest, handler FuncHandler) *FuncRegistry {
	if err := r.Register(m, handler); err != nil {
		panic(err)
	}
	return r
}

// RegisterManifest registers a compile-only signature stub (no runtime handler) for static checking
// in CLI, Studio, or cross-language WASM/protocol bridges.
func (r *FuncRegistry) RegisterManifest(m FuncManifest) error {
	norm, paramTypes, retType, err := validateFuncManifest(m)
	if err != nil {
		return err
	}
	stub := func(_ *EvalContext, _ []Value) (Value, error) {
		return NullValue(), fmt.Errorf("flowlang: platform function %q is manifest-only (bind a host handler at runtime)", norm.Name)
	}
	return r.insert(norm, paramTypes, retType, stub)
}

// NewManifestOnlyRegistry builds a compile-only FuncRegistry from a slice of FuncManifest definitions.
func NewManifestOnlyRegistry(manifests []FuncManifest) (*FuncRegistry, error) {
	reg := NewFuncRegistry()
	for _, m := range manifests {
		if err := reg.RegisterManifest(m); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// LoadManifestRegistryJSON parses a JSON array (or {"functions":[...]}) of FuncManifests into a compile-only registry.
func LoadManifestRegistryJSON(raw []byte) (*FuncRegistry, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return NewFuncRegistry(), nil
	}
	var list []FuncManifest
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("flowlang: invalid function manifest array JSON: %w", err)
		}
	} else {
		var wrapper struct {
			Functions []FuncManifest `json:"functions"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wrapper); err != nil {
			return nil, fmt.Errorf("flowlang: invalid function manifest object JSON: %w", err)
		}
		list = wrapper.Functions
	}
	return NewManifestOnlyRegistry(list)
}

// Lookup implements BuiltinRegistry.
func (r *FuncRegistry) Lookup(name string) (BuiltinFunc, bool) {
	if r == nil {
		return BuiltinFunc{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	bf, ok := r.funcs[name]
	return bf, ok
}

// Manifests returns all registered FuncManifests sorted deterministically by name.
func (r *FuncRegistry) Manifests() []FuncManifest {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.manifests))
	for k := range r.manifests {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]FuncManifest, len(names))
	for i, name := range names {
		m := r.manifests[name]
		cp := m
		cp.Params = append([]string(nil), m.Params...)
		out[i] = cp
	}
	return out
}

// ManifestJSON exports all registered platform function manifests as formatted JSON for CLI/Studio/Agent consumption.
func (r *FuncRegistry) ManifestJSON() ([]byte, error) {
	return json.MarshalIndent(r.Manifests(), "", "  ")
}

func (r *FuncRegistry) insert(norm FuncManifest, paramTypes []*Type, retType *Type, handler FuncHandler) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.funcs[norm.Name]; dup {
		return fmt.Errorf("flowlang: duplicate platform function %q", norm.Name)
	}
	manifestCopy := norm
	manifestCopy.Params = append([]string(nil), norm.Params...)
	bf := BuiltinFunc{
		Name:        norm.Name,
		MinArgs:     len(paramTypes),
		MaxArgs:     len(paramTypes),
		ClearsTaint: norm.ClearsTaint,
		CostPerCall: norm.Cost,
		Manifest:    &manifestCopy,
		CheckTypes:  makeManifestTypeChecker(norm.Name, paramTypes, retType),
		Eval:        handler,
	}
	r.funcs[norm.Name] = bf
	r.manifests[norm.Name] = manifestCopy
	return nil
}

func validateFuncManifest(m FuncManifest) (FuncManifest, []*Type, *Type, error) {
	name := strings.TrimSpace(m.Name)
	if !isValidFuncIdent(name) {
		return FuncManifest{}, nil, nil, fmt.Errorf("flowlang: invalid platform function name %q", m.Name)
	}
	if _, isCore := builtinFuncs[name]; isCore || name == "has" {
		return FuncManifest{}, nil, nil, fmt.Errorf("flowlang: platform function %q cannot shadow core FlowLang builtin", name)
	}
	paramTypes := make([]*Type, len(m.Params))
	normParams := make([]string, len(m.Params))
	for i, raw := range m.Params {
		t, err := parseStrictTypeName(raw)
		if err != nil {
			return FuncManifest{}, nil, nil, fmt.Errorf("flowlang: platform function %q param %d (%q): %w", name, i+1, raw, err)
		}
		paramTypes[i] = t
		normParams[i] = t.String()
	}
	retType, err := parseStrictTypeName(m.Return)
	if err != nil {
		return FuncManifest{}, nil, nil, fmt.Errorf("flowlang: platform function %q return type (%q): %w", name, m.Return, err)
	}
	cost := m.Cost
	if cost <= 0 {
		cost = 5
	}
	version := strings.TrimSpace(m.Version)
	if version == "" {
		version = "1.0.0"
	}
	norm := FuncManifest{
		Name:          name,
		Doc:           strings.TrimSpace(m.Doc),
		Params:        normParams,
		Return:        retType.String(),
		ClearsTaint:   m.ClearsTaint,
		Cost:          cost,
		Version:       version,
		Deterministic: m.Deterministic,
	}
	return norm, paramTypes, retType, nil
}

func makeManifestTypeChecker(name string, paramTypes []*Type, retType *Type) func([]*Type) (*Type, error) {
	return func(args []*Type) (*Type, error) {
		for i, want := range paramTypes {
			switch CheckAssignable(args[i], want) {
			case AssignNullableViolation:
				return nil, fmt.Errorf("arg %d cannot pass nullable %s to required %s (use '??' fallback)", i+1, args[i].String(), want.String())
			case AssignMismatch:
				return nil, fmt.Errorf("arg %d expects %s, got %s", i+1, want.String(), args[i].String())
			}
		}
		return retType.Clone(), nil
	}
}

func parseStrictTypeName(raw string) (*Type, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("empty type name")
	}
	p := newParser("<manifest>", s)
	tr := p.parseTypeRef()
	p.skipSep()
	if p.cur().Kind != TokEOF {
		return nil, fmt.Errorf("unexpected token %q in type %q", p.cur().Text, raw)
	}
	if HasErrors(p.diags) {
		return nil, fmt.Errorf("%s", p.diags[0].Message)
	}
	t, diags := resolveTypeRef(tr, nil, DefaultAnnotations())
	if HasErrors(diags) {
		return nil, fmt.Errorf("%s", diags[0].Message)
	}
	return t, nil
}

func isValidFuncIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}
