package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

var (
	reIdentBefore = regexp.MustCompile(`\bbefore\b`)
	reIdentAfter  = regexp.MustCompile(`\bafter\b`)
)

// ApplyReadModifyWritePatch deep-clones rawDTO and applies each declared CommitPatch
// (including optional when guard, dotted paths, and CEL merge_by slice upserts) without mutating rawDTO.
func ApplyReadModifyWritePatch(ctx context.Context, eval *CELEvaluator, rawDTO map[string]any, patches []bizpack.CommitPatch, evalVars map[string]any) (map[string]any, error) {
	if eval == nil {
		return nil, errors.New("engine: CEL evaluator is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	out := deepCloneMap(rawDTO)
	if out == nil {
		out = make(map[string]any)
	}
	for i, patch := range patches {
		if strings.TrimSpace(patch.When) != "" {
			ok, err := eval.EvalBool(ctx, patch.When, evalVars)
			if err != nil {
				return nil, fmt.Errorf("engine: patch[%d] when: %w", i, err)
			}
			if !ok {
				continue
			}
		}
		segments, err := parsePatchPath(patch.Path)
		if err != nil {
			return nil, fmt.Errorf("engine: patch[%d]: %w", i, err)
		}
		val, err := eval.Eval(ctx, patch.Value, evalVars)
		if err != nil {
			return nil, fmt.Errorf("engine: patch[%d] value: %w", i, err)
		}
		if strings.TrimSpace(patch.MergeBy) != "" {
			existing, _ := getMapPath(out, segments)
			merged, err := mergeSliceByCEL(ctx, eval, existing, val, patch.MergeBy, evalVars)
			if err != nil {
				return nil, fmt.Errorf("engine: patch[%d] merge_by: %w", i, err)
			}
			val = merged
		} else {
			val = deepCloneValue(val)
		}
		if err := setMapPath(out, segments, val); err != nil {
			return nil, fmt.Errorf("engine: patch[%d] path %q: %w", i, patch.Path, err)
		}
	}
	return out, nil
}

// EvaluatePreserveAssertions verifies that every preserve_assert sentinel evaluates to an equal
// value before and after the write (or evaluates true for explicit before/after comparisons).
func EvaluatePreserveAssertions(ctx context.Context, eval *CELEvaluator, asserts []string, beforeObj, afterObj map[string]any) error {
	if len(asserts) == 0 {
		return nil
	}
	if eval == nil {
		return errors.New("engine: CEL evaluator is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if beforeObj == nil || afterObj == nil {
		return errors.New("engine: preserve_assert requires non-nil before and after objects")
	}
	beforeVars := buildPreserveObjVars(beforeObj)
	afterVars := buildPreserveObjVars(afterObj)
	for _, rawExpr := range asserts {
		if err := evalSinglePreserveAssert(ctx, eval, rawExpr, beforeObj, afterObj, beforeVars, afterVars); err != nil {
			return err
		}
	}
	return nil
}

func evalSinglePreserveAssert(ctx context.Context, eval *CELEvaluator, rawExpr string, beforeObj, afterObj, beforeVars, afterVars map[string]any) error {
	expr := strings.TrimSpace(rawExpr)
	if expr == "" {
		return errors.New("engine: preserve_assert expression must not be empty")
	}
	if reIdentBefore.MatchString(expr) && reIdentAfter.MatchString(expr) {
		ok, err := eval.EvalBool(ctx, expr, map[string]any{"before": beforeObj, "after": afterObj})
		if err != nil {
			return fmt.Errorf("engine: preserve_assert %q failed: %w", expr, err)
		}
		if !ok {
			return fmt.Errorf("engine: preserve_assert %q violated", expr)
		}
		return nil
	}
	if isValidCELIdent(expr) {
		bv, av := beforeObj[expr], afterObj[expr]
		if !preserveValuesEqual(bv, av) {
			return fmt.Errorf("engine: preserve_assert %q violated: before=%v, after=%v", expr, bv, av)
		}
		return nil
	}
	if idents := extractTopLevelCELIdents(expr); len(idents) > 0 &&
		allFieldsAbsentOrNil(idents, beforeObj) && allFieldsAbsentOrNil(idents, afterObj) {
		return nil
	}
	beforeVal, err := eval.Eval(ctx, expr, beforeVars)
	if err != nil {
		return fmt.Errorf("engine: preserve_assert %q failed on before object: %w", expr, err)
	}
	afterVal, err := eval.Eval(ctx, expr, afterVars)
	if err != nil {
		return fmt.Errorf("engine: preserve_assert %q failed on after object: %w", expr, err)
	}
	if !preserveValuesEqual(beforeVal, afterVal) {
		return fmt.Errorf("engine: preserve_assert %q violated: before=%v, after=%v", expr, beforeVal, afterVal)
	}
	return nil
}

// VerifyOptimisticLock compares lock.Field between beforeRaw and freshRaw, returning an
// UpstreamError with ErrConflict if the field is missing or has changed concurrently.
func VerifyOptimisticLock(lock *bizpack.OptimisticLock, beforeRaw, freshRaw map[string]any) error {
	if lock == nil || strings.TrimSpace(lock.Field) == "" {
		return nil
	}
	field := strings.TrimSpace(lock.Field)
	if beforeRaw == nil || freshRaw == nil {
		return &UpstreamError{
			Category:  ErrConflict,
			Retryable: false,
			Status:    http.StatusConflict,
			Message:   fmt.Sprintf("optimistic lock %q cannot be verified: missing snapshot", field),
		}
	}
	segments, err := parsePatchPath(field)
	if err != nil {
		return &UpstreamError{Category: ErrConflict, Status: http.StatusConflict, Message: err.Error()}
	}
	beforeVal, hasBefore := getMapPath(beforeRaw, segments)
	freshVal, hasFresh := getMapPath(freshRaw, segments)
	if !hasBefore && !hasFresh && field == "version" {
		beforeVal, hasBefore = getMapPath(beforeRaw, []string{"ver"})
		freshVal, hasFresh = getMapPath(freshRaw, []string{"ver"})
	}
	if !hasBefore || !hasFresh || beforeVal == nil || freshVal == nil {
		return &UpstreamError{
			Category:  ErrConflict,
			Retryable: false,
			Status:    http.StatusConflict,
			Message:   fmt.Sprintf("optimistic lock field %q missing in snapshot", field),
		}
	}
	if !preserveValuesEqual(beforeVal, freshVal) {
		return &UpstreamError{
			Category:  ErrConflict,
			Retryable: false,
			Status:    http.StatusConflict,
			Message:   fmt.Sprintf("optimistic lock conflict on %q: expected %v, got %v", field, beforeVal, freshVal),
		}
	}
	return nil
}

func mergeSliceByCEL(ctx context.Context, eval *CELEvaluator, existingVal, newVal any, mergeBy string, baseVars map[string]any) ([]any, error) {
	var existingSlice []any
	if existingVal != nil {
		var ok bool
		existingSlice, ok = offlineSliceOfAny(existingVal)
		if !ok {
			return nil, fmt.Errorf("existing target is %T, want slice", existingVal)
		}
	}
	var incomingSlice []any
	if newVal != nil {
		var ok bool
		incomingSlice, ok = offlineSliceOfAny(newVal)
		if !ok {
			return nil, fmt.Errorf("patch value is %T, want slice", newVal)
		}
	}
	result := make([]any, 0, len(existingSlice)+len(incomingSlice))
	keyToIdx := make(map[string]int, len(existingSlice)+len(incomingSlice))
	for i, item := range existingSlice {
		key, err := evalMergeItemKey(ctx, eval, mergeBy, item, baseVars)
		if err != nil {
			return nil, fmt.Errorf("existing[%d]: %w", i, err)
		}
		keyToIdx[key] = len(result)
		result = append(result, deepCloneValue(item))
	}
	for i, item := range incomingSlice {
		key, err := evalMergeItemKey(ctx, eval, mergeBy, item, baseVars)
		if err != nil {
			return nil, fmt.Errorf("incoming[%d]: %w", i, err)
		}
		if idx, exists := keyToIdx[key]; exists {
			result[idx] = mergeSliceElement(result[idx], item)
			continue
		}
		keyToIdx[key] = len(result)
		result = append(result, deepCloneValue(item))
	}
	return result, nil
}

func evalMergeItemKey(ctx context.Context, eval *CELEvaluator, expr string, item any, baseVars map[string]any) (string, error) {
	vars := make(map[string]any, len(baseVars)+8)
	for k, v := range baseVars {
		vars[k] = v
	}
	vars["item"] = item
	if m, ok := item.(map[string]any); ok {
		for k, v := range m {
			if isValidCELIdent(k) {
				vars[k] = v
			}
		}
	}
	for _, ident := range extractTopLevelCELIdents(expr) {
		if val, exists := vars[ident]; !exists || val == nil {
			vars[ident] = ""
		}
	}
	val, err := eval.Eval(ctx, expr, vars)
	if err != nil {
		return "", err
	}
	if val == nil {
		return "", errors.New("merge_by expression evaluated to null")
	}
	return formatScalarString(val), nil
}

func mergeSliceElement(existing, incoming any) any {
	expMap, expOK := existing.(map[string]any)
	incMap, incOK := incoming.(map[string]any)
	if expOK && incOK {
		merged := deepCloneMap(expMap)
		for k, v := range incMap {
			merged[k] = deepCloneValue(v)
		}
		return merged
	}
	return deepCloneValue(incoming)
}

func parsePatchPath(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("patch path must not be empty")
	}
	segs := strings.Split(trimmed, ".")
	for _, s := range segs {
		if strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("invalid patch path %q", raw)
		}
	}
	return segs, nil
}

func getMapPath(m map[string]any, segments []string) (any, bool) {
	cur := any(m)
	for _, seg := range segments {
		cm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		val, exists := cm[seg]
		if !exists {
			return nil, false
		}
		cur = val
	}
	return cur, true
}

func setMapPath(m map[string]any, segments []string, val any) error {
	cur := m
	for i := 0; i < len(segments)-1; i++ {
		seg := segments[i]
		next, exists := cur[seg]
		if !exists || next == nil {
			child := make(map[string]any)
			cur[seg] = child
			cur = child
			continue
		}
		child, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("segment %q is %T, want object map", seg, next)
		}
		cur = child
	}
	cur[segments[len(segments)-1]] = val
	return nil
}

func buildPreserveObjVars(obj map[string]any) map[string]any {
	vars := make(map[string]any, len(obj)+2)
	for k, v := range obj {
		if isValidCELIdent(k) {
			vars[k] = v
		}
	}
	vars["obj"] = obj
	vars["self"] = obj
	return vars
}

func preserveValuesEqual(a, b any) bool {
	a = normalizeOfflineDecimal(a)
	b = normalizeOfflineDecimal(b)
	if ai, aok := offlineNumericInt64(a); aok {
		bi, bok := offlineNumericInt64(b)
		return bok && ai == bi
	}
	return reflect.DeepEqual(a, b)
}

func allFieldsAbsentOrNil(idents []string, obj map[string]any) bool {
	for _, ident := range idents {
		if ident == "obj" || ident == "self" {
			return false
		}
		if v, exists := obj[ident]; exists && v != nil {
			return false
		}
	}
	return true
}

func extractTopLevelCELIdents(expr string) []string {
	var idents []string
	seen := make(map[string]bool)
	for i := 0; i < len(expr); {
		ch := expr[i]
		if ch == '\'' || ch == '"' {
			i = skipQuotedLiteral(expr, i)
			continue
		}
		if isIdentStart(ch) {
			start := i
			for i < len(expr) && isIdentPart(expr[i]) {
				i++
			}
			ident := expr[start:i]
			if !isMemberOrCall(expr, start, i) && isValidCELIdent(ident) && !seen[ident] {
				seen[ident] = true
				idents = append(idents, ident)
			}
			continue
		}
		i++
	}
	return idents
}

func skipQuotedLiteral(s string, start int) int {
	quote := s[start]
	for i := start + 1; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == quote {
			return i + 1
		}
		i++
	}
	return len(s)
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

func isMemberOrCall(expr string, start, end int) bool {
	for p := start - 1; p >= 0; p-- {
		if expr[p] == ' ' || expr[p] == '\t' {
			continue
		}
		if expr[p] == '.' {
			return true
		}
		break
	}
	for q := end; q < len(expr); q++ {
		if expr[q] == ' ' || expr[q] == '\t' {
			continue
		}
		return expr[q] == '('
	}
	return false
}
