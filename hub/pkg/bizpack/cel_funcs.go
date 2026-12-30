package bizpack

import (
	"fmt"
	"reflect"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"google.golang.org/protobuf/types/known/structpb"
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

	maxNativeConvertDepth = 64
	maxNativeConvertElems = 100000
)

var (
	celDecimalType    = cel.OpaqueType("bizpack.Decimal").WithTraits(traits.ComparerType)
	goDecimalType     = reflect.TypeOf(Decimal{})
	goDecimalPtrType  = reflect.TypeOf((*Decimal)(nil))
	goStringType      = reflect.TypeOf("")
	goAnyType         = reflect.TypeOf((*any)(nil)).Elem()
	goStructPBValType = reflect.TypeOf((*structpb.Value)(nil))
	celDynMapType     = cel.MapType(cel.StringType, cel.DynType)
	celDynListType    = cel.ListType(cel.DynType)
	celStringListType = cel.ListType(cel.StringType)
	celMapListType    = cel.ListType(celDynMapType)
)

// celDecimalVal wraps Decimal as an exact-precision comparable CEL ref.Val.
type celDecimalVal struct {
	val Decimal
}

func (d celDecimalVal) ConvertToNative(typeDesc reflect.Type) (any, error) {
	switch {
	case typeDesc == nil || typeDesc == goDecimalType || typeDesc == goAnyType:
		return d.val, nil
	case typeDesc == goDecimalPtrType:
		cp := cloneValue(d.val).(Decimal)
		return &cp, nil
	case typeDesc == goStringType:
		return d.val.String(), nil
	case typeDesc == goStructPBValType:
		return structpb.NewStringValue(d.val.String()), nil
	case typeDesc.Kind() == reflect.Interface && goDecimalType.Implements(typeDesc):
		return d.val, nil
	default:
		return nil, fmt.Errorf("bizpack: unsupported conversion from Decimal to %v", typeDesc)
	}
}

func (d celDecimalVal) ConvertToType(typeVal ref.Type) ref.Val {
	switch typeVal {
	case celDecimalType:
		return d
	case types.StringType:
		return types.String(d.val.String())
	case types.TypeType:
		return celDecimalType
	default:
		return types.NewErr("type conversion error from %q to %q", celDecimalType.TypeName(), typeVal.TypeName())
	}
}

func (d celDecimalVal) Equal(other ref.Val) ref.Val {
	if types.IsUnknownOrError(other) {
		return other
	}
	o, ok := other.(celDecimalVal)
	if !ok {
		return types.False
	}
	return types.Bool(d.val.Cmp(o.val) == 0)
}

func (d celDecimalVal) Compare(other ref.Val) ref.Val {
	if types.IsUnknownOrError(other) {
		return other
	}
	o, ok := other.(celDecimalVal)
	if !ok {
		return types.MaybeNoSuchOverloadErr(other)
	}
	switch cmp := d.val.Cmp(o.val); {
	case cmp < 0:
		return types.IntNegOne
	case cmp > 0:
		return types.IntOne
	default:
		return types.IntZero
	}
}

func (d celDecimalVal) Type() ref.Type { return celDecimalType }
func (d celDecimalVal) Value() any     { return d.val }

type bizpackTypeAdapter struct{}

func (bizpackTypeAdapter) NativeToValue(value any) ref.Val {
	if value == nil {
		return types.NullValue
	}
	switch v := value.(type) {
	case ref.Val:
		return v
	case Decimal:
		return celDecimalVal{val: v}
	case *Decimal:
		if v == nil {
			return types.NullValue
		}
		return celDecimalVal{val: *v}
	default:
		return types.DefaultTypeAdapter.NativeToValue(value)
	}
}

func nativeToCELVal(v any) ref.Val {
	return (bizpackTypeAdapter{}).NativeToValue(v)
}

func isCELNull(v ref.Val) bool {
	return v == nil || v == types.NullValue || v.Type() == types.NullType
}

func celValToNative(v ref.Val) (any, error) {
	elems := 0
	return celValToNativeBounded(v, 0, &elems)
}

func celValToNativeBounded(v ref.Val, depth int, elems *int) (any, error) {
	if depth > maxNativeConvertDepth {
		return nil, fmt.Errorf("value nesting depth exceeds limit %d", maxNativeConvertDepth)
	}
	*elems++
	if *elems > maxNativeConvertElems {
		return nil, fmt.Errorf("value element count exceeds limit %d", maxNativeConvertElems)
	}
	if isCELNull(v) {
		return nil, nil
	}
	switch tv := v.(type) {
	case celDecimalVal:
		return tv.val, nil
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
		return []byte(tv), nil
	case traits.Mapper:
		return celMapperToNativeBounded(tv, depth+1, elems)
	case traits.Lister:
		return celListerToNativeBounded(tv, depth+1, elems)
	default:
		return v.Value(), nil
	}
}

func celListerToNativeBounded(l traits.Lister, depth int, elems *int) ([]any, error) {
	if depth > maxNativeConvertDepth {
		return nil, fmt.Errorf("value nesting depth exceeds limit %d", maxNativeConvertDepth)
	}
	sz, ok := l.Size().(types.Int)
	if !ok {
		return nil, fmt.Errorf("invalid list size")
	}
	n := int(sz)
	if *elems+n > maxNativeConvertElems {
		return nil, fmt.Errorf("value element count exceeds limit %d", maxNativeConvertElems)
	}
	out := make([]any, n)
	for i := 0; i < n; i++ {
		elem, err := celValToNativeBounded(l.Get(types.Int(i)), depth, elems)
		if err != nil {
			return nil, err
		}
		out[i] = elem
	}
	return out, nil
}

func celMapperToNativeBounded(m traits.Mapper, depth int, elems *int) (map[string]any, error) {
	if depth > maxNativeConvertDepth {
		return nil, fmt.Errorf("value nesting depth exceeds limit %d", maxNativeConvertDepth)
	}
	sz, ok := m.Size().(types.Int)
	if !ok {
		return nil, fmt.Errorf("invalid map size")
	}
	n := int(sz)
	if *elems+n > maxNativeConvertElems {
		return nil, fmt.Errorf("value element count exceeds limit %d", maxNativeConvertElems)
	}
	out := make(map[string]any, n)
	it := m.Iterator()
	for it.HasNext() == types.True {
		kVal := it.Next()
		var keyStr string
		if ks, ok := kVal.(types.String); ok {
			keyStr = string(ks)
		} else {
			rawKey, err := celValToNativeBounded(kVal, depth, elems)
			if err != nil {
				return nil, err
			}
			keyStr = fmt.Sprint(rawKey)
		}
		val, err := celValToNativeBounded(m.Get(kVal), depth, elems)
		if err != nil {
			return nil, err
		}
		out[keyStr] = val
	}
	return out, nil
}

// buildCELRegistry constructs a Registry for CEL functions, tolerating unrelated invalid
// codecs/mappings in partially broken packs so valid expressions can still be checked.
func buildCELRegistry(p *Pack) *Registry {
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

func bizpackCELFuncOptions(reg *Registry) []cel.EnvOption {
	opts := []cel.EnvOption{
		cel.CustomTypeAdapter(bizpackTypeAdapter{}),
		celDecimalFuncOpt(),
		celDecimalCmpFuncOpt(),
		cel.Function(operators.Less, cel.Overload("less_bizpack_decimal", []*cel.Type{celDecimalType, celDecimalType}, cel.BoolType)),
		cel.Function(operators.LessEquals, cel.Overload("less_equals_bizpack_decimal", []*cel.Type{celDecimalType, celDecimalType}, cel.BoolType)),
		cel.Function(operators.Greater, cel.Overload("greater_bizpack_decimal", []*cel.Type{celDecimalType, celDecimalType}, cel.BoolType)),
		cel.Function(operators.GreaterEquals, cel.Overload("greater_equals_bizpack_decimal", []*cel.Type{celDecimalType, celDecimalType}, cel.BoolType)),
		celIsJSONFuncOpt(),
		celCodecFuncOpt("codec_encode", reg, true),
		celCodecFuncOpt("codec_decode", reg, false),
		celMappingFuncOpt("mapping_encode", reg, true),
		celMappingFuncOpt("mapping_decode", reg, false),
		celTreeFlattenFuncOpt(),
		celMatrixCartesianFuncOpt(),
		celListMergeByKeyFuncOpt(),
	}
	return append(opts, celSafeHasOptions()...)
}

func celDecimalFuncOpt() cel.EnvOption {
	parseArg := func(arg ref.Val) ref.Val {
		if types.IsUnknownOrError(arg) {
			return arg
		}
		if cv, ok := arg.(celDecimalVal); ok {
			return cv
		}
		if d, ok := arg.Value().(Decimal); ok {
			return celDecimalVal{val: d}
		}
		s, ok := arg.(types.String)
		if !ok {
			return types.NewErr("decimal: expected decimal string, got %s", arg.Type().TypeName())
		}
		d, err := ParseDecimal(string(s))
		if err != nil {
			return types.NewErr("decimal: %v", err)
		}
		return celDecimalVal{val: d}
	}
	return cel.Function("decimal",
		cel.Overload("decimal_from_string", []*cel.Type{cel.StringType}, celDecimalType, cel.UnaryBinding(parseArg)),
		cel.Overload("decimal_identity", []*cel.Type{celDecimalType}, celDecimalType, cel.UnaryBinding(parseArg)),
	)
}

func celDecimalCmpFuncOpt() cel.EnvOption {
	return cel.Function("decimal_cmp",
		cel.Overload("decimal_cmp_decimal", []*cel.Type{celDecimalType, celDecimalType}, cel.IntType,
			cel.BinaryBinding(func(lhs, rhs ref.Val) ref.Val {
				if types.IsUnknownOrError(lhs) {
					return lhs
				}
				if types.IsUnknownOrError(rhs) {
					return rhs
				}
				ld, ok := lhs.(celDecimalVal)
				if !ok {
					return types.MaybeNoSuchOverloadErr(lhs)
				}
				return ld.Compare(rhs)
			})),
		cel.Overload("decimal_cmp_string", []*cel.Type{cel.StringType, cel.StringType}, cel.IntType,
			cel.BinaryBinding(func(lhs, rhs ref.Val) ref.Val {
				ls, ok1 := lhs.(types.String)
				rs, ok2 := rhs.(types.String)
				if !ok1 || !ok2 {
					return types.NewErr("decimal_cmp: expected decimal strings")
				}
				d1, err := ParseDecimal(string(ls))
				if err != nil {
					return types.NewErr("decimal_cmp: %v", err)
				}
				d2, err := ParseDecimal(string(rs))
				if err != nil {
					return types.NewErr("decimal_cmp: %v", err)
				}
				return types.Int(d1.Cmp(d2))
			})),
	)
}

func celCodecFuncOpt(fnName string, reg *Registry, encode bool) cel.EnvOption {
	return cel.Function(fnName,
		cel.Overload(fnName+"_string_dyn", []*cel.Type{cel.StringType, cel.DynType}, cel.DynType,
			cel.BinaryBinding(func(idVal, arg ref.Val) ref.Val {
				if types.IsUnknownOrError(idVal) {
					return idVal
				}
				if types.IsUnknownOrError(arg) {
					return arg
				}
				codecID, ok := idVal.(types.String)
				if !ok {
					return types.NewErr("%s: codec id must be string", fnName)
				}
				if !reg.HasCodec(string(codecID)) {
					return types.NewErr("%s: unknown codec %q", fnName, string(codecID))
				}
				if isCELNull(arg) {
					return types.NullValue
				}
				nativeVal, err := celValToNative(arg)
				if err != nil {
					return types.NewErr("%s: %v", fnName, err)
				}
				if nativeVal == nil {
					return types.NullValue
				}
				var out any
				if encode {
					out, err = reg.EncodeValue(string(codecID), nativeVal)
				} else {
					out, err = reg.DecodeValue(string(codecID), nativeVal)
				}
				if err != nil {
					return types.NewErr("%s: %v", fnName, err)
				}
				return nativeToCELVal(out)
			})),
	)
}

func celMappingFuncOpt(fnName string, reg *Registry, encode bool) cel.EnvOption {
	return cel.Function(fnName,
		cel.Overload(fnName+"_string_map", []*cel.Type{cel.StringType, celDynMapType}, celDynMapType,
			cel.BinaryBinding(func(idVal, objVal ref.Val) ref.Val {
				if types.IsUnknownOrError(idVal) {
					return idVal
				}
				if types.IsUnknownOrError(objVal) {
					return objVal
				}
				mapID, ok := idVal.(types.String)
				if !ok {
					return types.NewErr("%s: mapping id must be string", fnName)
				}
				if !reg.HasMapping(string(mapID)) {
					return types.NewErr("%s: unknown mapping %q", fnName, string(mapID))
				}
				nativeVal, err := celValToNative(objVal)
				if err != nil {
					return types.NewErr("%s: %v", fnName, err)
				}
				objMap, ok := nativeVal.(map[string]any)
				if !ok {
					return types.NewErr("%s: expected map<string, dyn>, got %T", fnName, nativeVal)
				}
				var out map[string]any
				if encode {
					out, err = reg.EncodeObject(string(mapID), objMap)
				} else {
					out, err = reg.DecodeObject(string(mapID), objMap)
				}
				if err != nil {
					return types.NewErr("%s: %v", fnName, err)
				}
				return nativeToCELVal(out)
			})),
	)
}
