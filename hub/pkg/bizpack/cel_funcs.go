package bizpack

import (
	"fmt"
	"strings"

	"github.com/cfj1996/flowlang"
)

const (
	// MaxTreeFlattenNodes caps total visited nodes in tree_flatten to prevent CPU/memory exhaustion.
	MaxTreeFlattenNodes = 5000
	// MaxTreeFlattenDepth caps maximum tree depth in tree_flatten.
	MaxTreeFlattenDepth = 64
	// MaxCartesianCombinations caps total generated SKU combinations in matrix_cartesian.
	MaxCartesianCombinations = 500
	// MaxMergeListItems caps input list sizes in list_merge_by_key.
	MaxMergeListItems = 5000
)

type bizpackBuiltinRegistry struct {
	funcs map[string]flowlang.BuiltinFunc
}

func (r bizpackBuiltinRegistry) Lookup(name string) (flowlang.BuiltinFunc, bool) {
	fn, ok := r.funcs[name]
	return fn, ok
}

// NewFlowLangBuiltins constructs the domain pure BuiltinRegistry for a Pack
// (exact decimal, decimal_cmp, is_json, codec/mapping encode/decode, tree_flatten,
// matrix_cartesian, and list_merge_by_key).
func NewFlowLangBuiltins(p *Pack) flowlang.BuiltinRegistry {
	reg := buildDomainRegistry(p)
	return bizpackBuiltinRegistry{
		funcs: map[string]flowlang.BuiltinFunc{
			"decimal_cmp":       builtinDecimalCmp(),
			"is_json":           builtinIsJSON(),
			"codec_encode":      builtinCodec("codec_encode", reg, true),
			"codec_decode":      builtinCodec("codec_decode", reg, false),
			"mapping_encode":    builtinMapping("mapping_encode", reg, true),
			"mapping_decode":    builtinMapping("mapping_decode", reg, false),
			"tree_flatten":      builtinTreeFlatten(),
			"matrix_cartesian":  builtinMatrixCartesian(),
			"list_merge_by_key": builtinListMergeByKey(),
		},
	}
}

// ToFlowLangValue converts arbitrary Go values (including bizpack.Decimal) into flowlang.Value.
func ToFlowLangValue(raw any) (flowlang.Value, error) {
	converted, err := normalizeForFlowLang(raw, 0)
	if err != nil {
		return flowlang.NullValue(), err
	}
	return flowlang.FromGo(converted)
}

func normalizeForFlowLang(raw any, depth int) (any, error) {
	if depth > 64 {
		return nil, fmt.Errorf("bizpack: value nesting depth exceeds limit 64")
	}
	if raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case Decimal:
		d, err := flowlang.ParseDecimal(v.String())
		if err != nil {
			return nil, err
		}
		return d, nil
	case *Decimal:
		if v == nil {
			return nil, nil
		}
		d, err := flowlang.ParseDecimal(v.String())
		if err != nil {
			return nil, err
		}
		return d, nil
	case []any:
		out := make([]any, len(v))
		for i, el := range v {
			nv, err := normalizeForFlowLang(el, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = nv
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, val := range v {
			nv, err := normalizeForFlowLang(val, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = nv
		}
		return out, nil
	default:
		return raw, nil
	}
}

// FromFlowLangValue converts flowlang.Value into native Go types preserving bizpack.Decimal.
func FromFlowLangValue(v flowlang.Value) any {
	switch v.Kind {
	case "", flowlang.ValNull:
		return nil
	case flowlang.ValBool:
		return v.Bool
	case flowlang.ValInt:
		return v.Int
	case flowlang.ValDecimal:
		d, err := ParseDecimal(v.Dec.String())
		if err != nil {
			return v.Dec.String()
		}
		return d
	case flowlang.ValString:
		return v.Str
	case flowlang.ValList:
		out := make([]any, len(v.List))
		for i, item := range v.List {
			out[i] = FromFlowLangValue(item)
		}
		return out
	case flowlang.ValMap:
		out := make(map[string]any, len(v.Map))
		for k, val := range v.Map {
			out[k] = FromFlowLangValue(val)
		}
		return out
	default:
		return nil
	}
}

func buildDomainRegistry(p *Pack) *Registry {
	if reg, err := NewRegistry(p); err == nil {
		return reg
	}
	reg := &Registry{
		codecs:   make(map[string]compiledCodec),
		mappings: make(map[string]compiledMapping),
	}
	if p == nil {
		return reg
	}
	for _, s := range p.Shared {
		for _, subKey := range sortedMapKeys(s.Codecs) {
			id := SharedCanonicalID(s.ID, subKey)
			if _, dup := reg.codecs[id]; dup {
				continue
			}
			if cc, err := compileCodec(id, s.Codecs[subKey]); err == nil {
				reg.codecs[id] = cc
			}
		}
	}
	shapes := indexObjectFieldShapes(p)
	for _, m := range p.Mappings {
		_ = reg.registerMapping(m, shapes)
	}
	return reg
}

func builtinDecimalCmp() flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: "decimal_cmp", MinArgs: 2, MaxArgs: 2, CostPerCall: 3,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) { return flowlang.IntType(), nil },
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			d1, err := argToDecimal(args[0])
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("decimal_cmp: %w", err)
			}
			d2, err := argToDecimal(args[1])
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("decimal_cmp: %w", err)
			}
			return flowlang.IntValue(int64(d1.Cmp(d2))), nil
		},
	}
}

func argToDecimal(v flowlang.Value) (Decimal, error) {
	switch v.Kind {
	case flowlang.ValDecimal:
		return ParseDecimal(v.Dec.String())
	case flowlang.ValInt:
		return ParseDecimal(fmt.Sprintf("%d", v.Int))
	case flowlang.ValString:
		return ParseDecimal(v.Str)
	default:
		return Decimal{}, fmt.Errorf("expected decimal or numeric string, got %s", v.Kind)
	}
}

func builtinIsJSON() flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: "is_json", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) { return flowlang.BoolType(), nil },
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			return flowlang.BoolValue(isValueJSON(FromFlowLangValue(args[0]))), nil
		},
	}
}

func builtinCodec(fnName string, reg *Registry, encode bool) flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: fnName, MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) { return flowlang.AnyType(), nil },
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			if args[0].Kind != flowlang.ValString {
				return flowlang.NullValue(), fmt.Errorf("%s: codec id must be string", fnName)
			}
			codecID := args[0].Str
			if !reg.HasCodec(codecID) {
				return flowlang.NullValue(), fmt.Errorf("%s: unknown codec %q", fnName, codecID)
			}
			if args[1].IsNull() {
				return flowlang.NullValue(), nil
			}
			nativeVal := FromFlowLangValue(args[1])
			var (
				out any
				err error
			)
			if encode {
				out, err = reg.EncodeValue(codecID, nativeVal)
			} else {
				out, err = reg.DecodeValue(codecID, nativeVal)
			}
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("%s: %w", fnName, err)
			}
			return ToFlowLangValue(out)
		},
	}
}

func builtinMapping(fnName string, reg *Registry, encode bool) flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: fnName, MinArgs: 2, MaxArgs: 2, CostPerCall: 6,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) { return flowlang.MapType(flowlang.AnyType()), nil },
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			if args[0].Kind != flowlang.ValString {
				return flowlang.NullValue(), fmt.Errorf("%s: mapping id must be string", fnName)
			}
			mapID := args[0].Str
			if !reg.HasMapping(mapID) {
				return flowlang.NullValue(), fmt.Errorf("%s: unknown mapping %q", fnName, mapID)
			}
			objMap, ok := FromFlowLangValue(args[1]).(map[string]any)
			if !ok {
				return flowlang.NullValue(), fmt.Errorf("%s: expected map<string, any>, got %s", fnName, args[1].Kind)
			}
			var (
				out map[string]any
				err error
			)
			if encode {
				out, err = reg.EncodeObject(mapID, objMap)
			} else {
				out, err = reg.DecodeObject(mapID, objMap)
			}
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("%s: %w", fnName, err)
			}
			return ToFlowLangValue(out)
		},
	}
}

func builtinTreeFlatten() flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: "tree_flatten", MinArgs: 2, MaxArgs: 2, CostPerCall: 10,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) {
			return flowlang.ListType(flowlang.MapType(flowlang.AnyType())), nil
		},
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			if args[1].Kind != flowlang.ValString || strings.TrimSpace(args[1].Str) == "" {
				return flowlang.NullValue(), fmt.Errorf("tree_flatten: childrenField must be a non-empty string")
			}
			slice, ok := FromFlowLangValue(args[0]).([]any)
			if !ok {
				return flowlang.NullValue(), fmt.Errorf("tree_flatten: expected list of node maps, got %s", args[0].Kind)
			}
			out, err := flattenTreeNodes(slice, args[1].Str)
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("tree_flatten: %w", err)
			}
			return ToFlowLangValue(out)
		},
	}
}

func builtinMatrixCartesian() flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: "matrix_cartesian", MinArgs: 1, MaxArgs: 1, CostPerCall: 10,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) {
			return flowlang.ListType(flowlang.MapType(flowlang.AnyType())), nil
		},
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			slice, ok := FromFlowLangValue(args[0]).([]any)
			if !ok {
				return flowlang.NullValue(), fmt.Errorf("matrix_cartesian: expected list of spec groups, got %s", args[0].Kind)
			}
			out, err := buildCartesianSpecs(slice)
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("matrix_cartesian: %w", err)
			}
			return ToFlowLangValue(out)
		},
	}
}

func builtinListMergeByKey() flowlang.BuiltinFunc {
	return flowlang.BuiltinFunc{
		Name: "list_merge_by_key", MinArgs: 3, MaxArgs: 3, CostPerCall: 10,
		CheckTypes: func(args []*flowlang.Type) (*flowlang.Type, error) {
			return flowlang.ListType(flowlang.MapType(flowlang.AnyType())), nil
		},
		Eval: func(_ *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
			if args[2].Kind != flowlang.ValString || strings.TrimSpace(args[2].Str) == "" {
				return flowlang.NullValue(), fmt.Errorf("list_merge_by_key: keyField must be a non-empty string")
			}
			oldSlice, ok1 := FromFlowLangValue(args[0]).([]any)
			newSlice, ok2 := FromFlowLangValue(args[1]).([]any)
			if !ok1 || !ok2 {
				return flowlang.NullValue(), fmt.Errorf("list_merge_by_key: expected two lists")
			}
			out, err := mergeListsByKey(oldSlice, newSlice, args[2].Str)
			if err != nil {
				return flowlang.NullValue(), fmt.Errorf("list_merge_by_key: %w", err)
			}
			return ToFlowLangValue(out)
		},
	}
}
