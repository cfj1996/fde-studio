package engine

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/flowlang"
)

type exprCacheEntry struct {
	key  string
	expr *flowlang.CompiledExpr
}

// CELEvaluator evaluates BizPack pure expressions via FlowLang with hygienic macro expansion,
// bounded LRU compilation caching, step/cost budgets, and wall-clock context preemption.
type CELEvaluator struct {
	pack      *bizpack.Pack
	runtime   *flowlang.Runtime
	timeout   time.Duration
	costLimit uint64
	cacheCap  int

	mu      sync.Mutex
	lruList *list.List
	lruMap  map[string]*list.Element
}

// ExprEvaluator is the unified FlowLang alias for CELEvaluator.
type ExprEvaluator = CELEvaluator

// NewCELEvaluator constructs a bounded FlowLang expression evaluator using DefaultCELEvalCacheSize.
func NewCELEvaluator(p *bizpack.Pack, timeout time.Duration, costLimit uint64) (*CELEvaluator, error) {
	return NewCELEvaluatorWithCacheSize(p, timeout, costLimit, DefaultCELEvalCacheSize)
}

// NewCELEvaluatorWithCacheSize constructs a concurrency-safe FlowLang evaluator with an explicit LRU cap.
func NewCELEvaluatorWithCacheSize(p *bizpack.Pack, timeout time.Duration, costLimit uint64, cacheSize int) (*CELEvaluator, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	if timeout <= 0 {
		timeout = DefaultCELTimeout
	}
	if costLimit == 0 {
		costLimit = DefaultCELCostLimit
	}
	if cacheSize <= 0 {
		cacheSize = DefaultCELEvalCacheSize
	}
	limits := flowlang.DefaultRuntimeLimits()
	limits.MaxExprWallTime = timeout
	limits.MaxEvalSteps = int64(costLimit)
	rt, err := flowlang.NewRuntime(flowlang.RuntimeConfig{
		Builtins: bizpack.NewFlowLangBuiltins(p),
		Limits:   &limits,
	})
	if err != nil {
		return nil, fmt.Errorf("engine: init FlowLang runtime: %w", err)
	}
	return &CELEvaluator{
		pack:      p,
		runtime:   rt,
		timeout:   timeout,
		costLimit: costLimit,
		cacheCap:  cacheSize,
		lruList:   list.New(),
		lruMap:    make(map[string]*list.Element, cacheSize),
	}, nil
}

// CacheLen returns the current number of compiled expressions retained in the LRU cache.
func (e *CELEvaluator) CacheLen() int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lruList.Len()
}

// Eval validates rawExpr, looks up or compiles (with macro expansion on miss) the bounded FlowLang
// expression, evaluates with wall-clock timeout and step/cost budget, and converts to Go values
// preserving bizpack.Decimal.
func (e *CELEvaluator) Eval(ctx context.Context, rawExpr string, vars map[string]any) (any, error) {
	if e == nil {
		return nil, errors.New("engine: expression evaluator is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rawExpr) == "" {
		return nil, errors.New("engine: expression must not be empty")
	}
	if len(rawExpr) > bizpack.MaxExprBytes {
		return nil, fmt.Errorf("engine: expression length %d exceeds max %d", len(rawExpr), bizpack.MaxExprBytes)
	}

	varKeys := sortedValidVarKeys(vars)
	compiled, err := e.getOrCompile(varKeys, rawExpr)
	if err != nil {
		return nil, err
	}

	normVars, err := normalizeEvalVars(vars)
	if err != nil {
		return nil, fmt.Errorf("engine: normalize vars: %w", err)
	}

	evalCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	out, err := e.runtime.EvalExpr(evalCtx, compiled, normVars)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return nil, fmt.Errorf("engine: eval parent deadline exceeded: %w", ctxErr)
			}
			return nil, fmt.Errorf("engine: eval canceled: %w", ctxErr)
		}
		if evalErr := evalCtx.Err(); evalErr != nil {
			return nil, fmt.Errorf("engine: eval timed out after %s: %w", e.timeout, evalErr)
		}
		lowerErr := strings.ToLower(err.Error())
		if strings.Contains(lowerErr, "step budget") || strings.Contains(lowerErr, "eval_steps") {
			return nil, fmt.Errorf("engine: eval cost/step limit exceeded: %w", err)
		}
		return nil, fmt.Errorf("engine: eval: %w", err)
	}
	return bizpack.FromFlowLangValue(out), nil
}

// EvalBool evaluates rawExpr and requires a boolean result.
func (e *CELEvaluator) EvalBool(ctx context.Context, rawExpr string, vars map[string]any) (bool, error) {
	val, err := e.Eval(ctx, rawExpr, vars)
	if err != nil {
		return false, err
	}
	b, ok := val.(bool)
	if !ok {
		return false, fmt.Errorf("engine: expression %q evaluated to %T, want bool", rawExpr, val)
	}
	return b, nil
}

func (e *CELEvaluator) getOrCompile(varKeys []string, rawExpr string) (*flowlang.CompiledExpr, error) {
	cacheKey := strings.Join(varKeys, ",") + "\x00" + rawExpr

	e.mu.Lock()
	if elem, ok := e.lruMap[cacheKey]; ok {
		e.lruList.MoveToFront(elem)
		compiled := elem.Value.(*exprCacheEntry).expr
		e.mu.Unlock()
		return compiled, nil
	}
	e.mu.Unlock()

	compiled, err := bizpack.CompileFlowExpr(e.pack, rawExpr, false, varKeys...)
	if err != nil {
		return nil, fmt.Errorf("engine: compile expression: %w", err)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if elem, ok := e.lruMap[cacheKey]; ok {
		e.lruList.MoveToFront(elem)
		return elem.Value.(*exprCacheEntry).expr, nil
	}
	elem := e.lruList.PushFront(&exprCacheEntry{key: cacheKey, expr: compiled})
	e.lruMap[cacheKey] = elem
	for e.lruList.Len() > e.cacheCap {
		oldest := e.lruList.Back()
		if oldest == nil {
			break
		}
		e.lruList.Remove(oldest)
		delete(e.lruMap, oldest.Value.(*exprCacheEntry).key)
	}
	return compiled, nil
}

func normalizeEvalVars(vars map[string]any) (map[string]any, error) {
	if len(vars) == 0 {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(vars))
	for k, v := range vars {
		fv, err := bizpack.ToFlowLangValue(v)
		if err != nil {
			return nil, err
		}
		out[k] = fv
	}
	return out, nil
}

func sortedValidVarKeys(vars map[string]any) []string {
	if len(vars) == 0 {
		return nil
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		if isValidExprIdent(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func isValidCELIdent(s string) bool {
	return isValidExprIdent(s)
}

func isValidExprIdent(s string) bool {
	switch s {
	case "", "true", "false", "null", "in":
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isLetter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_'
		isDigit := ch >= '0' && ch <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if i > 0 && !isLetter && !isDigit {
			return false
		}
	}
	return true
}
