package pipeline

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// execTransform executes a zero-I/O pure CEL `op: transform` step with field_mappings,
// output_map, and output_pick whitelist pruning (bounded by celengine.DefaultCostLimit <= 100000).
func (e *Executor) execTransform(scope *execScope, step pack.StepSpec) (any, any, error) {
	evalCtx := scope.evalContext(nil)
	traceInput := map[string]any{
		"source_expr":    step.SourceExpr,
		"mappings_count": len(step.FieldMappings),
		"output_pick":    step.OutputPick,
	}

	var current any
	if strings.TrimSpace(step.SourceExpr) != "" {
		val, err := e.cel.Eval(step.SourceExpr, evalCtx)
		if err != nil {
			return nil, traceInput, fmt.Errorf("pipeline: transform %q source_expr: %w", step.ID, err)
		}
		current = val
	} else {
		current = scope.input
	}

	if len(step.OutputMap) > 0 {
		mapped := make(map[string]any, len(step.OutputMap))
		ctxWithResp := evalCtx
		ctxWithResp.Resp = current
		for k, expr := range step.OutputMap {
			val, err := e.cel.Eval(expr, ctxWithResp)
			if err != nil {
				return nil, traceInput, fmt.Errorf("pipeline: transform %q output_map[%q]: %w", step.ID, k, err)
			}
			mapped[k] = val
		}
		current = mapped
	}

	if len(step.FieldMappings) > 0 {
		mapped, err := ApplyFieldMappings(e.cel, current, step.FieldMappings, evalCtx)
		if err != nil {
			return nil, traceInput, fmt.Errorf("pipeline: transform %q field_mappings: %w", step.ID, err)
		}
		current = mapped
	}

	if len(step.OutputPick) > 0 {
		current = PruneOutputPick(current, step.OutputPick)
	}
	return current, traceInput, nil
}

// ApplyFieldMappings applies declarative field renames, numeric scale factors, bidirectional enum_map,
// and optional pure CEL expressions to either a single map or a slice of maps.
func ApplyFieldMappings(cel *celengine.Engine, src any, mappings []pack.FieldMapping, baseCtx celengine.EvalContext) (any, error) {
	if len(mappings) == 0 || src == nil {
		return src, nil
	}
	switch typed := src.(type) {
	case map[string]any:
		return applyFieldMappingsToObject(cel, typed, mappings, baseCtx)
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			if m, ok := elem.(map[string]any); ok {
				mapped, err := applyFieldMappingsToObject(cel, m, mappings, baseCtx)
				if err != nil {
					return nil, err
				}
				out[i] = mapped
			} else {
				out[i] = elem
			}
		}
		return out, nil
	default:
		return src, nil
	}
}

func applyFieldMappingsToObject(cel *celengine.Engine, obj map[string]any, mappings []pack.FieldMapping, baseCtx celengine.EvalContext) (map[string]any, error) {
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		out[k] = v
	}

	for _, fm := range mappings {
		reverse := strings.EqualFold(strings.TrimSpace(fm.Direction), "reverse")
		srcPath, dstPath := strings.TrimSpace(fm.From), strings.TrimSpace(fm.To)
		if reverse && dstPath != "" {
			srcPath, dstPath = dstPath, srcPath
		}
		if dstPath == "" {
			dstPath = srcPath
		}

		var (
			val   any
			found bool
		)
		if strings.TrimSpace(fm.Expr) != "" && cel != nil && !reverse {
			evalCtx := baseCtx
			evalCtx.Item = obj
			evalCtx.Resp = obj
			v, err := cel.Eval(fm.Expr, evalCtx)
			if err != nil {
				return nil, fmt.Errorf("field_mapping %q expr: %w", dstPath, err)
			}
			val, found = v, true
		} else if srcPath != "" {
			val, found = getDotPath(obj, srcPath)
		}

		if (!found || val == nil) && fm.DefaultVal != nil {
			val, found = fm.DefaultVal, true
		}
		if !found {
			continue
		}

		val = applyEnumAndScale(val, fm, reverse)
		if srcPath != "" && srcPath != dstPath {
			deleteDotPath(out, srcPath)
		}
		setDotPath(out, dstPath, val)
	}
	return out, nil
}

func applyEnumAndScale(val any, fm pack.FieldMapping, reverse bool) any {
	if len(fm.EnumMap) > 0 && val != nil {
		key := fmt.Sprint(val)
		if !reverse {
			if mapped, ok := fm.EnumMap[key]; ok {
				val = mapped
			}
		} else {
			for k, v := range fm.EnumMap {
				if v == key {
					val = k
					break
				}
			}
		}
	}
	if fm.Scale != nil && *fm.Scale != 0 {
		if num, ok := toNumericFloat64(val); ok {
			if reverse {
				val = num / *fm.Scale
			} else {
				val = num * *fm.Scale
			}
		}
	}
	return val
}

// PruneOutputPick retains ONLY the whitelisted fields/dot-paths from val, stripping all unpicked fields.
func PruneOutputPick(val any, picks []string) any {
	if len(picks) == 0 || val == nil {
		return val
	}
	switch typed := val.(type) {
	case map[string]any:
		return pruneMapByPicks(typed, picks)
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = PruneOutputPick(elem, picks)
		}
		return out
	default:
		return val
	}
}

func pruneMapByPicks(src map[string]any, picks []string) map[string]any {
	direct := make(map[string]bool)
	nested := make(map[string][]string)
	for _, raw := range picks {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if idx := strings.IndexByte(p, '.'); idx > 0 {
			head := p[:idx]
			tail := p[idx+1:]
			nested[head] = append(nested[head], tail)
		} else {
			direct[p] = true
		}
	}

	out := make(map[string]any)
	for k := range direct {
		if v, exists := src[k]; exists {
			out[k] = v
		}
	}
	for head, subPicks := range nested {
		if direct[head] {
			continue
		}
		if v, exists := src[head]; exists {
			out[head] = PruneOutputPick(v, subPicks)
		}
	}
	return out
}

func getDotPath(m map[string]any, path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur any = m
	for _, seg := range parts {
		cm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, exists := cm[seg]
		if !exists {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

func setDotPath(m map[string]any, path string, val any) {
	parts := strings.Split(path, ".")
	cur := m
	for i := 0; i < len(parts)-1; i++ {
		seg := parts[i]
		next, ok := cur[seg].(map[string]any)
		if !ok {
			next = make(map[string]any)
			cur[seg] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = val
}

func deleteDotPath(m map[string]any, path string) {
	parts := strings.Split(path, ".")
	cur := m
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, parts[len(parts)-1])
}

func toNumericFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
