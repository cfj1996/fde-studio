package celengine

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

const (
	// DefaultCostLimit bounds CEL runtime evaluation cost to prevent CPU exhaustion.
	DefaultCostLimit uint64 = 100000
	// DefaultMaskValue is used when a DLP rule specifies action "mask" without a custom mask_value.
	DefaultMaskValue = "***MASKED***"
)

// OutputKind constrains the static return type of a compiled CEL expression.
type OutputKind string

const (
	KindAny    OutputKind = "any"
	KindBool   OutputKind = "bool"
	KindString OutputKind = "string"
)

var (
	// ErrEmptyExpression is returned when compiling a blank CEL expression.
	ErrEmptyExpression = errors.New("celengine: empty expression")
	// ErrTypeMismatch is returned when an expression's output type violates expectedKind.
	ErrTypeMismatch = errors.New("celengine: expression output type mismatch")
)

// EvalContext holds all standard bindings exposed to CEL expressions.
// Zero custom I/O functions are registered; all data enters via EvalContext.
type EvalContext struct {
	Input map[string]any
	Draft map[string]any
	Base  map[string]any
	Steps map[string]any
	User  map[string]any
	Host  map[string]any
	Item  any
	Resp  any
}

// DLPRule defines a declarative data loss prevention transform evaluated via CEL.
type DLPRule struct {
	ID        string `yaml:"id,omitempty" json:"id,omitempty"`
	Condition string `yaml:"condition" json:"condition"`
	Path      string `yaml:"path" json:"path"`
	Action    string `yaml:"action" json:"action"` // "mask" | "omit"
	MaskValue string `yaml:"mask_value,omitempty" json:"mask_value,omitempty"`
}

// Engine is the unified google/cel-go static compiler and bounded evaluator.
type Engine struct {
	env       *cel.Env
	costLimit uint64

	mu    sync.RWMutex
	cache map[cacheKey]*Program
}

type cacheKey struct {
	expr string
	kind OutputKind
}

// Program is an immutable, concurrency-safe compiled CEL program.
type Program struct {
	expr         string
	expectedKind OutputKind
	prg          cel.Program
}

// NewEngine constructs a CEL Engine with standard typed variables, standard macros,
// DefaultCostLimit (100000), and zero custom I/O functions.
func NewEngine() (*Engine, error) {
	return NewEngineWithCostLimit(DefaultCostLimit)
}

// NewEngineWithCostLimit constructs a CEL Engine with a custom runtime cost limit.
func NewEngineWithCostLimit(costLimit uint64) (*Engine, error) {
	if costLimit == 0 {
		costLimit = DefaultCostLimit
	}
	dynMap := cel.MapType(cel.StringType, cel.DynType)
	env, err := cel.NewEnv(
		cel.Variable("input", dynMap),
		cel.Variable("draft", dynMap),
		cel.Variable("base", dynMap),
		cel.Variable("steps", dynMap),
		cel.Variable("user", dynMap),
		cel.Variable("host", dynMap),
		cel.Variable("item", cel.DynType),
		cel.Variable("resp", cel.DynType),
	)
	if err != nil {
		return nil, fmt.Errorf("celengine: init env: %w", err)
	}
	return &Engine{
		env:       env,
		costLimit: costLimit,
		cache:     make(map[cacheKey]*Program),
	}, nil
}

// Compile parses, statically type-checks, and builds a bounded CEL Program.
func (e *Engine) Compile(expr string, expectedKind OutputKind) (*Program, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, ErrEmptyExpression
	}
	if expectedKind == "" {
		expectedKind = KindAny
	}

	key := cacheKey{expr: trimmed, kind: expectedKind}
	e.mu.RLock()
	if cached, ok := e.cache[key]; ok {
		e.mu.RUnlock()
		return cached, nil
	}
	e.mu.RUnlock()

	ast, iss := e.env.Compile(trimmed)
	if iss != nil && iss.Err() != nil {
		return nil, fmt.Errorf("celengine: compile %q: %w", trimmed, iss.Err())
	}

	outType := ast.OutputType()
	switch expectedKind {
	case KindAny:
		// any output type permitted
	case KindBool:
		if !outType.IsExactType(cel.BoolType) {
			return nil, fmt.Errorf("%w: expected bool, got %s", ErrTypeMismatch, outType.String())
		}
	case KindString:
		if !outType.IsExactType(cel.StringType) {
			return nil, fmt.Errorf("%w: expected string, got %s", ErrTypeMismatch, outType.String())
		}
	default:
		return nil, fmt.Errorf("celengine: unsupported output kind %q", expectedKind)
	}

	prg, err := e.env.Program(ast, cel.CostLimit(e.costLimit))
	if err != nil {
		return nil, fmt.Errorf("celengine: build program %q: %w", trimmed, err)
	}

	p := &Program{
		expr:         trimmed,
		expectedKind: expectedKind,
		prg:          prg,
	}

	e.mu.Lock()
	e.cache[key] = p
	e.mu.Unlock()

	return p, nil
}

// Eval compiles (with caching) and evaluates an expression returning any Go value.
func (e *Engine) Eval(expr string, vars EvalContext) (any, error) {
	p, err := e.Compile(expr, KindAny)
	if err != nil {
		return nil, err
	}
	return p.Eval(vars)
}

// EvalBool compiles (with caching) and evaluates a boolean expression.
func (e *Engine) EvalBool(expr string, vars EvalContext) (bool, error) {
	p, err := e.Compile(expr, KindBool)
	if err != nil {
		return false, err
	}
	return p.EvalBool(vars)
}

// EvalString compiles (with caching) and evaluates a string expression.
func (e *Engine) EvalString(expr string, vars EvalContext) (string, error) {
	p, err := e.Compile(expr, KindString)
	if err != nil {
		return "", err
	}
	return p.EvalString(vars)
}

// Eval executes the compiled CEL program with the given EvalContext and converts
// CEL values recursively into native Go values (map[string]any, []any, primitives).
func (p *Program) Eval(vars EvalContext) (any, error) {
	out, _, err := p.prg.Eval(vars.toActivation())
	if err != nil {
		return nil, fmt.Errorf("celengine: eval %q: %w", p.expr, err)
	}
	return toGoValue(out), nil
}

// EvalBool executes the compiled program and asserts a boolean result.
func (p *Program) EvalBool(vars EvalContext) (bool, error) {
	val, err := p.Eval(vars)
	if err != nil {
		return false, err
	}
	b, ok := val.(bool)
	if !ok {
		return false, fmt.Errorf("%w: runtime result is %T, expected bool", ErrTypeMismatch, val)
	}
	return b, nil
}

// EvalString executes the compiled program and asserts a string result.
func (p *Program) EvalString(vars EvalContext) (string, error) {
	val, err := p.Eval(vars)
	if err != nil {
		return "", err
	}
	s, ok := val.(string)
	if !ok {
		return "", fmt.Errorf("%w: runtime result is %T, expected string", ErrTypeMismatch, val)
	}
	return s, nil
}

// EvalStringSlice executes the compiled program and converts a list result into []string.
func (p *Program) EvalStringSlice(vars EvalContext) ([]string, error) {
	val, err := p.Eval(vars)
	if err != nil {
		return nil, err
	}
	if val == nil {
		return nil, nil
	}
	switch v := val.(type) {
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, elem := range v {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("%w: list element is %T, expected string", ErrTypeMismatch, elem)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: runtime result is %T, expected list of strings", ErrTypeMismatch, val)
	}
}

// ApplyDLP evaluates each DLP rule against ctx and returns a deep-copied payload with
// matching dot-paths masked or omitted. The caller's original map is never mutated.
func (e *Engine) ApplyDLP(payload map[string]any, rules []DLPRule, ctx EvalContext) (map[string]any, error) {
	cloned := deepCopyMap(payload)
	if len(rules) == 0 || cloned == nil {
		return cloned, nil
	}

	for _, rule := range rules {
		matched := true
		if strings.TrimSpace(rule.Condition) != "" {
			var err error
			matched, err = e.EvalBool(rule.Condition, ctx)
			if err != nil {
				return nil, fmt.Errorf("celengine: dlp rule %q condition: %w", rule.ID, err)
			}
		}
		if !matched {
			continue
		}

		action := strings.ToLower(strings.TrimSpace(rule.Action))
		if action != "mask" && action != "omit" {
			return nil, fmt.Errorf("celengine: dlp rule %q invalid action %q", rule.ID, rule.Action)
		}
		maskVal := rule.MaskValue
		if maskVal == "" {
			maskVal = DefaultMaskValue
		}
		segments := splitDotPath(rule.Path)
		if len(segments) == 0 {
			continue
		}
		applyDLPPath(cloned, segments, action, maskVal)
	}

	return cloned, nil
}

func (c EvalContext) toActivation() map[string]any {
	return map[string]any{
		"input": nonNilMap(c.Input),
		"draft": nonNilMap(c.Draft),
		"base":  nonNilMap(c.Base),
		"steps": nonNilMap(c.Steps),
		"user":  nonNilMap(c.User),
		"host":  nonNilMap(c.Host),
		"item":  c.Item,
		"resp":  c.Resp,
	}
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func toGoValue(v ref.Val) any {
	if v == nil || types.IsUnknownOrError(v) || v == types.NullValue {
		return nil
	}
	switch typed := v.(type) {
	case traits.Mapper:
		it := typed.Iterator()
		out := make(map[string]any)
		for it.HasNext() == types.True {
			k := it.Next()
			val := typed.Get(k)
			out[fmt.Sprint(toGoValue(k))] = toGoValue(val)
		}
		return out
	case traits.Lister:
		it := typed.Iterator()
		out := make([]any, 0)
		for it.HasNext() == types.True {
			out = append(out, toGoValue(it.Next()))
		}
		return out
	default:
		raw := v.Value()
		return normalizeGoValue(raw)
	}
}

func normalizeGoValue(raw any) any {
	switch x := raw.(type) {
	case ref.Val:
		return toGoValue(x)
	case map[ref.Val]ref.Val:
		out := make(map[string]any, len(x))
		for k, v := range x {
			out[fmt.Sprint(toGoValue(k))] = toGoValue(v)
		}
		return out
	case []ref.Val:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = toGoValue(v)
		}
		return out
	default:
		return raw
	}
}

func splitDotPath(path string) []string {
	raw := strings.Split(strings.TrimSpace(path), ".")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func applyDLPPath(curr any, segments []string, action, maskVal string) {
	if len(segments) == 0 || curr == nil {
		return
	}
	seg := segments[0]
	rest := segments[1:]

	switch node := curr.(type) {
	case map[string]any:
		if seg == "*" {
			for k, v := range node {
				if len(rest) == 0 {
					if action == "omit" {
						delete(node, k)
					} else {
						node[k] = maskVal
					}
				} else {
					applyDLPPath(v, rest, action, maskVal)
				}
			}
			return
		}
		v, exists := node[seg]
		if !exists {
			return
		}
		if len(rest) == 0 {
			if action == "omit" {
				delete(node, seg)
			} else {
				node[seg] = maskVal
			}
			return
		}
		applyDLPPath(v, rest, action, maskVal)
	case []any:
		if seg == "*" {
			for i, elem := range node {
				if len(rest) == 0 {
					if action == "mask" {
						node[i] = maskVal
					}
				} else {
					applyDLPPath(elem, rest, action, maskVal)
				}
			}
		}
	case []map[string]any:
		if seg == "*" {
			for _, elem := range node {
				if len(rest) > 0 {
					applyDLPPath(elem, rest, action, maskVal)
				}
			}
		}
	case map[string]string:
		if seg == "*" {
			for k := range node {
				if len(rest) == 0 {
					if action == "omit" {
						delete(node, k)
					} else {
						node[k] = maskVal
					}
				}
			}
			return
		}
		if _, exists := node[seg]; exists && len(rest) == 0 {
			if action == "omit" {
				delete(node, seg)
			} else {
				node[seg] = maskVal
			}
		}
	}
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return deepCopyMap(typed)
	case map[string]string:
		out := make(map[string]string, len(typed))
		for k, val := range typed {
			out[k] = val
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i, elem := range typed {
			out[i] = deepCopyMap(elem)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = deepCopyValue(elem)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		copy(out, typed)
		return out
	default:
		return v
	}
}
