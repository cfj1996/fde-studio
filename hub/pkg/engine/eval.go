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
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

const (
	celInterruptCheckFrequency = 100
	maxCELConvertDepth         = 64
	maxCELConvertElems         = 100000
)

type celCacheEntry struct {
	key string
	prg cel.Program
}

// CELEvaluator evaluates BizPack CEL expressions with macro expansion, bounded LRU compilation
// caching, runtime cost limits, and wall-clock context preemption.
type CELEvaluator struct {
	pack      *bizpack.Pack
	baseEnv   *cel.Env
	timeout   time.Duration
	costLimit uint64
	cacheCap  int

	mu      sync.Mutex
	lruList *list.List
	lruMap  map[string]*list.Element
}

// NewCELEvaluator constructs a bounded CELEvaluator using DefaultCELEvalCacheSize.
func NewCELEvaluator(p *bizpack.Pack, timeout time.Duration, costLimit uint64) (*CELEvaluator, error) {
	return NewCELEvaluatorWithCacheSize(p, timeout, costLimit, DefaultCELEvalCacheSize)
}

// NewCELEvaluatorWithCacheSize constructs a concurrency-safe CELEvaluator with an explicit LRU cap.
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
	baseEnv, err := bizpack.NewCELEnv(p)
	if err != nil {
		return nil, fmt.Errorf("engine: init CEL env: %w", err)
	}
	return &CELEvaluator{
		pack:      p,
		baseEnv:   baseEnv,
		timeout:   timeout,
		costLimit: costLimit,
		cacheCap:  cacheSize,
		lruList:   list.New(),
		lruMap:    make(map[string]*list.Element, cacheSize),
	}, nil
}

// CacheLen returns the current number of compiled CEL programs retained in the LRU cache.
func (e *CELEvaluator) CacheLen() int {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lruList.Len()
}

// Eval validates rawExpr, looks up or compiles (with macro expansion on miss) the bounded CEL
// program, evaluates with wall-clock timeout and cost limits, and converts to Go values while
// preserving bizpack.Decimal.
func (e *CELEvaluator) Eval(ctx context.Context, rawExpr string, vars map[string]any) (any, error) {
	if e == nil {
		return nil, errors.New("engine: CEL evaluator is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rawExpr) == "" {
		return nil, errors.New("engine: CEL expression must not be empty")
	}
	if len(rawExpr) > bizpack.MaxExprBytes {
		return nil, fmt.Errorf("engine: CEL expression length %d exceeds max %d", len(rawExpr), bizpack.MaxExprBytes)
	}

	varKeys := sortedValidVarKeys(vars)
	prg, err := e.getOrCompile(varKeys, rawExpr)
	if err != nil {
		return nil, err
	}

	evalCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	evalVars := vars
	if evalVars == nil {
		evalVars = map[string]any{}
	}
	out, _, err := prg.ContextEval(evalCtx, evalVars)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(ctxErr, context.DeadlineExceeded) {
				return nil, fmt.Errorf("engine: cel eval parent deadline exceeded: %w", ctxErr)
			}
			return nil, fmt.Errorf("engine: cel eval canceled: %w", ctxErr)
		}
		if evalErr := evalCtx.Err(); evalErr != nil {
			return nil, fmt.Errorf("engine: cel eval timed out after %s: %w", e.timeout, evalErr)
		}
		return nil, fmt.Errorf("engine: cel eval: %w", err)
	}
	return celValToGo(out)
}

// EvalBool evaluates rawExpr and requires a boolean result.
func (e *CELEvaluator) EvalBool(ctx context.Context, rawExpr string, vars map[string]any) (bool, error) {
	val, err := e.Eval(ctx, rawExpr, vars)
	if err != nil {
		return false, err
	}
	b, ok := val.(bool)
	if !ok {
		return false, fmt.Errorf("engine: CEL expression %q evaluated to %T, want bool", rawExpr, val)
	}
	return b, nil
}

func (e *CELEvaluator) getOrCompile(varKeys []string, rawExpr string) (cel.Program, error) {
	cacheKey := strings.Join(varKeys, ",") + "\x00" + rawExpr

	e.mu.Lock()
	if elem, ok := e.lruMap[cacheKey]; ok {
		e.lruList.MoveToFront(elem)
		prg := elem.Value.(*celCacheEntry).prg
		e.mu.Unlock()
		return prg, nil
	}
	e.mu.Unlock()

	expanded, err := bizpack.ExpandMacros(e.pack, rawExpr)
	if err != nil {
		return nil, fmt.Errorf("engine: expand macros: %w", err)
	}
	prg, err := e.compileProgram(varKeys, expanded)
	if err != nil {
		return nil, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if elem, ok := e.lruMap[cacheKey]; ok {
		e.lruList.MoveToFront(elem)
		return elem.Value.(*celCacheEntry).prg, nil
	}
	elem := e.lruList.PushFront(&celCacheEntry{key: cacheKey, prg: prg})
	e.lruMap[cacheKey] = elem
	for e.lruList.Len() > e.cacheCap {
		oldest := e.lruList.Back()
		if oldest == nil {
			break
		}
		e.lruList.Remove(oldest)
		delete(e.lruMap, oldest.Value.(*celCacheEntry).key)
	}
	return prg, nil
}

func (e *CELEvaluator) compileProgram(varKeys []string, expanded string) (cel.Program, error) {
	env := e.baseEnv
	if len(varKeys) > 0 {
		opts := make([]cel.EnvOption, len(varKeys))
		for i, k := range varKeys {
			opts[i] = cel.Variable(k, cel.DynType)
		}
		var err error
		env, err = e.baseEnv.Extend(opts...)
		if err != nil {
			return nil, fmt.Errorf("engine: extend CEL env: %w", err)
		}
	}
	ast, iss := env.Compile(expanded)
	if iss.Err() != nil {
		return nil, fmt.Errorf("engine: compile CEL %q: %w", expanded, iss.Err())
	}
	prg, err := env.Program(
		ast,
		cel.CostLimit(e.costLimit),
		cel.InterruptCheckFrequency(celInterruptCheckFrequency),
	)
	if err != nil {
		return nil, fmt.Errorf("engine: build CEL program: %w", err)
	}
	return prg, nil
}

func sortedValidVarKeys(vars map[string]any) []string {
	if len(vars) == 0 {
		return nil
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		if isValidCELIdent(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func isValidCELIdent(s string) bool {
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

func celValToGo(v ref.Val) (any, error) {
	elems := 0
	return celValToGoBounded(v, 0, &elems)
}

func celValToGoBounded(v ref.Val, depth int, elems *int) (any, error) {
	if depth > maxCELConvertDepth {
		return nil, fmt.Errorf("engine: CEL value nesting depth exceeds limit %d", maxCELConvertDepth)
	}
	*elems++
	if *elems > maxCELConvertElems {
		return nil, fmt.Errorf("engine: CEL value element count exceeds limit %d", maxCELConvertElems)
	}
	if v == nil || v == types.NullValue || v.Type() == types.NullType {
		return nil, nil
	}
	if types.IsError(v) {
		if err, ok := v.Value().(error); ok && err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("engine: CEL error value: %v", v)
	}
	if types.IsUnknown(v) {
		return nil, fmt.Errorf("engine: CEL value is unknown: %v", v)
	}
	switch tv := v.(type) {
	case types.Bool:
		return bool(tv), nil
	case types.Int:
		return int64(tv), nil
	case types.Uint:
		return uint64(tv), nil
	case types.Double:
		return float64(tv), nil
	case types.String:
		return string(tv), nil
	case types.Bytes:
		cp := make([]byte, len(tv))
		copy(cp, tv)
		return cp, nil
	case traits.Mapper:
		return celMapperToGoBounded(tv, depth+1, elems)
	case traits.Lister:
		return celListerToGoBounded(tv, depth+1, elems)
	default:
		val := v.Value()
		if dec, ok := val.(bizpack.Decimal); ok {
			return dec, nil
		}
		return val, nil
	}
}

func celListerToGoBounded(l traits.Lister, depth int, elems *int) ([]any, error) {
	if depth > maxCELConvertDepth {
		return nil, fmt.Errorf("engine: CEL value nesting depth exceeds limit %d", maxCELConvertDepth)
	}
	sz, ok := l.Size().(types.Int)
	if !ok || sz < 0 {
		return nil, errors.New("engine: invalid CEL list size")
	}
	n := int(sz)
	if n < 0 || *elems+n > maxCELConvertElems {
		return nil, fmt.Errorf("engine: CEL value element count exceeds limit %d", maxCELConvertElems)
	}
	out := make([]any, n)
	for i := 0; i < n; i++ {
		elem, err := celValToGoBounded(l.Get(types.Int(i)), depth, elems)
		if err != nil {
			return nil, err
		}
		out[i] = elem
	}
	return out, nil
}

func celMapperToGoBounded(m traits.Mapper, depth int, elems *int) (map[string]any, error) {
	if depth > maxCELConvertDepth {
		return nil, fmt.Errorf("engine: CEL value nesting depth exceeds limit %d", maxCELConvertDepth)
	}
	sz, ok := m.Size().(types.Int)
	if !ok || sz < 0 {
		return nil, errors.New("engine: invalid CEL map size")
	}
	n := int(sz)
	if n < 0 || *elems+n > maxCELConvertElems {
		return nil, fmt.Errorf("engine: CEL value element count exceeds limit %d", maxCELConvertElems)
	}
	out := make(map[string]any, n)
	it := m.Iterator()
	for it.HasNext() == types.True {
		kVal := it.Next()
		keyStr, err := celMapKeyToString(kVal, depth, elems)
		if err != nil {
			return nil, err
		}
		val, err := celValToGoBounded(m.Get(kVal), depth, elems)
		if err != nil {
			return nil, err
		}
		out[keyStr] = val
	}
	return out, nil
}

func celMapKeyToString(kVal ref.Val, depth int, elems *int) (string, error) {
	if ks, ok := kVal.(types.String); ok {
		return string(ks), nil
	}
	raw, err := celValToGoBounded(kVal, depth, elems)
	if err != nil {
		return "", err
	}
	return fmt.Sprint(raw), nil
}
