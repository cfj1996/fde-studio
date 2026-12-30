package bizpack

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common"
	celast "github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/parser"
)

func celIsJSONFuncOpt() cel.EnvOption {
	return cel.Function("is_json",
		cel.Overload("is_json_dyn", []*cel.Type{cel.DynType}, cel.BoolType,
			cel.UnaryBinding(evalIsJSON)),
	)
}

func evalIsJSON(arg ref.Val) ref.Val {
	if types.IsUnknownOrError(arg) {
		return arg
	}
	if isCELNull(arg) {
		return types.False
	}
	native, err := celValToNative(arg)
	if err != nil {
		return types.NewErr("is_json: %v", err)
	}
	if native == nil {
		return types.False
	}
	switch v := native.(type) {
	case map[string]any:
		return types.Bool(isRespMapJSON(v))
	case string:
		trimmed := strings.TrimSpace(v)
		return types.Bool(trimmed != "" && json.Valid([]byte(trimmed)))
	case []byte:
		trimmed := strings.TrimSpace(string(v))
		return types.Bool(trimmed != "" && json.Valid([]byte(trimmed)))
	default:
		return types.False
	}
}

func isRespMapJSON(resp map[string]any) bool {
	if explicit, ok := resp["is_json"].(bool); ok {
		return explicit
	}
	ct, hasCT := extractRespContentType(resp)
	if hasCT && !strings.Contains(strings.ToLower(ct), "json") {
		return false
	}
	body, hasBody := resp["body"]
	if !hasBody || body == nil {
		return false
	}
	switch b := body.(type) {
	case map[string]any, []any:
		return true
	case string:
		if !hasCT {
			return false
		}
		trimmed := strings.TrimSpace(b)
		return trimmed != "" && json.Valid([]byte(trimmed))
	case []byte:
		if !hasCT {
			return false
		}
		trimmed := strings.TrimSpace(string(b))
		return trimmed != "" && json.Valid([]byte(trimmed))
	default:
		return hasCT
	}
}

func extractRespContentType(resp map[string]any) (string, bool) {
	if ct, ok := resp["content_type"].(string); ok && strings.TrimSpace(ct) != "" {
		return ct, true
	}
	hdrs, ok := resp["headers"].(map[string]any)
	if !ok {
		return "", false
	}
	for k, v := range hdrs {
		if !strings.EqualFold(k, "content-type") {
			continue
		}
		switch hv := v.(type) {
		case string:
			if strings.TrimSpace(hv) != "" {
				return hv, true
			}
		case []any:
			if len(hv) > 0 {
				return fmt.Sprint(hv[0]), true
			}
		case []string:
			if len(hv) > 0 {
				return hv[0], true
			}
		}
	}
	return "", false
}

func celSafeHasOptions() []cel.EnvOption {
	return []cel.EnvOption{
		cel.Function("_has_path",
			cel.Overload("_has_path_dyn_list", []*cel.Type{cel.DynType, celStringListType}, cel.BoolType,
				cel.BinaryBinding(evalHasPath))),
		cel.Macros(safeChainedHasMacro()),
	}
}

// safeChainedHasMacro keeps 1-hop `has(a.b)` as native PresenceTest while lowering 2+ hop
// `has(curr.f1.f2)` into a single `_has_path(curr, ["f1", "f2"])` call (evaluating `curr` once).
func safeChainedHasMacro() cel.Macro {
	return parser.NewGlobalMacro(operators.Has, 1, func(eh parser.ExprHelper, _ celast.Expr, args []celast.Expr) (celast.Expr, *common.Error) {
		if len(args) != 1 || args[0].Kind() != celast.SelectKind {
			var id int64
			if len(args) > 0 {
				id = args[0].ID()
			}
			return nil, eh.NewError(id, "invalid argument to has() macro")
		}
		var revFields []string
		curr := args[0]
		for curr.Kind() == celast.SelectKind {
			sel := curr.AsSelect()
			revFields = append(revFields, sel.FieldName())
			curr = sel.Operand()
		}
		if len(revFields) == 1 {
			return eh.NewPresenceTest(curr, revFields[0]), nil
		}
		pathElems := make([]celast.Expr, len(revFields))
		for i := range revFields {
			pathElems[i] = eh.NewLiteral(types.String(revFields[len(revFields)-1-i]))
		}
		return eh.NewCall("_has_path", curr, eh.NewList(pathElems...)), nil
	})
}

func evalHasPath(root, pathVal ref.Val) ref.Val {
	if types.IsUnknownOrError(root) {
		return root
	}
	if types.IsUnknownOrError(pathVal) {
		return pathVal
	}
	lister, ok := pathVal.(traits.Lister)
	if !ok {
		return types.NewErr("_has_path: expected list<string> path")
	}
	sz, ok := lister.Size().(types.Int)
	if !ok || sz <= 0 {
		return types.False
	}
	n := int(sz)
	curr := root
	for i := 0; i < n; i++ {
		if isCELNull(curr) {
			return types.False
		}
		keyVal := lister.Get(types.Int(i))
		if types.IsUnknownOrError(keyVal) {
			return keyVal
		}
		next, present, errVal := stepHasPath(curr, keyVal, i == n-1)
		if errVal != nil {
			return errVal
		}
		if !present {
			return types.False
		}
		curr = next
	}
	return types.True
}

func stepHasPath(curr, keyVal ref.Val, isLast bool) (ref.Val, bool, ref.Val) {
	if mapper, ok := curr.(traits.Mapper); ok {
		val, found := mapper.Find(keyVal)
		if !found {
			if val != nil && types.IsUnknownOrError(val) {
				return nil, false, val
			}
			return nil, false, nil
		}
		if isLast {
			return nil, true, nil
		}
		return val, true, nil
	}
	if ft, ok := curr.(traits.FieldTester); ok {
		res := ft.IsSet(keyVal)
		if types.IsUnknownOrError(res) {
			return nil, false, res
		}
		if res != types.True {
			return nil, false, nil
		}
		if isLast {
			return nil, true, nil
		}
		idxr, ok := curr.(traits.Indexer)
		if !ok {
			return nil, false, nil
		}
		next := idxr.Get(keyVal)
		if types.IsUnknownOrError(next) {
			return nil, false, next
		}
		return next, true, nil
	}
	return nil, false, nil
}
