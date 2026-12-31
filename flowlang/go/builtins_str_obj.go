package flowlang

import (
	"fmt"
	"sort"
	"strings"
)

const (
	maxReplaceOutputBytes = 1 << 20 // 1 MiB cap to prevent replacement expansion bombs
	maxPadWidth           = 1024
)

func init() {
	for k, v := range strObjBuiltinFuncs {
		builtinFuncs[k] = v
	}
}

var strObjBuiltinFuncs = map[string]BuiltinFunc{
	"replace": {
		Name: "replace", MinArgs: 3, MaxArgs: 3, CostPerCall: 4,
		CheckTypes: checkReplaceTypes,
		Eval:       evalReplace,
	},
	"substring": {
		Name: "substring", MinArgs: 3, MaxArgs: 3, CostPerCall: 3,
		CheckTypes: checkSubstringTypes,
		Eval:       evalSubstring,
	},
	"pad_left": {
		Name: "pad_left", MinArgs: 3, MaxArgs: 3, CostPerCall: 3,
		CheckTypes: checkPadTypes,
		Eval:       func(ctx *EvalContext, args []Value) (Value, error) { return evalPad(ctx, args, true) },
	},
	"pad_right": {
		Name: "pad_right", MinArgs: 3, MaxArgs: 3, CostPerCall: 3,
		CheckTypes: checkPadTypes,
		Eval:       func(ctx *EvalContext, args []Value) (Value, error) { return evalPad(ctx, args, false) },
	},
	"keys": {
		Name: "keys", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkKeysTypes,
		Eval:       evalKeys,
	},
	"values": {
		Name: "values", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkValuesTypes,
		Eval:       evalValues,
	},
	"merge": {
		Name: "merge", MinArgs: 2, MaxArgs: 2, CostPerCall: 5,
		CheckTypes: checkMergeTypes,
		Eval:       evalMerge,
	},
	"pick": {
		Name: "pick", MinArgs: 2, MaxArgs: 2, CostPerCall: 5,
		CheckTypes: checkPickTypes,
		Eval:       evalPick,
	},
	"get": {
		Name: "get", MinArgs: 3, MaxArgs: 3, CostPerCall: 2,
		CheckTypes: checkGetTypes,
		Eval:       evalGet,
	},
}

func checkReplaceTypes(args []*Type) (*Type, error) {
	for i := 0; i < 3; i++ {
		if r := CheckAssignable(args[i], StringType()); r == AssignMismatch || r == AssignNullableViolation {
			return nil, fmt.Errorf("replace arg %d expects string, got %s", i+1, args[i].String())
		}
	}
	return StringType(), nil
}

func checkSubstringTypes(args []*Type) (*Type, error) {
	if r := CheckAssignable(args[0], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("substring arg 1 expects string, got %s", args[0].String())
	}
	for i := 1; i <= 2; i++ {
		if r := CheckAssignable(args[i], IntType()); r == AssignMismatch || r == AssignNullableViolation {
			return nil, fmt.Errorf("substring arg %d expects int, got %s", i+1, args[i].String())
		}
	}
	return StringType(), nil
}

func checkPadTypes(args []*Type) (*Type, error) {
	if r := CheckAssignable(args[0], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("pad arg 1 expects string, got %s", args[0].String())
	}
	if r := CheckAssignable(args[1], IntType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("pad width expects int, got %s", args[1].String())
	}
	if r := CheckAssignable(args[2], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("pad char expects string, got %s", args[2].String())
	}
	return StringType(), nil
}

func requireMapOrObject(t *Type, name string) error {
	if t.Kind == KindAny {
		return nil
	}
	if t.Nullable || (t.Kind != KindMap && t.Kind != KindObject) {
		return fmt.Errorf("%s expects non-null object or map, got %s", name, t.String())
	}
	return nil
}

func checkKeysTypes(args []*Type) (*Type, error) {
	if err := requireMapOrObject(args[0], "keys"); err != nil {
		return nil, err
	}
	return ListType(StringType()), nil
}

func checkValuesTypes(args []*Type) (*Type, error) {
	if err := requireMapOrObject(args[0], "values"); err != nil {
		return nil, err
	}
	if args[0].Kind == KindMap && args[0].Elem != nil {
		return ListType(args[0].Elem.Clone()), nil
	}
	return ListType(AnyType()), nil
}

func checkMergeTypes(args []*Type) (*Type, error) {
	if err := requireMapOrObject(args[0], "merge"); err != nil {
		return nil, err
	}
	if err := requireMapOrObject(args[1], "merge"); err != nil {
		return nil, err
	}
	if args[0].Kind == KindObject && args[1].Kind == KindObject {
		fields := make(map[string]FieldSpec, len(args[0].Fields)+len(args[1].Fields))
		for k, f := range args[0].Fields {
			fields[k] = f
		}
		for k, f := range args[1].Fields {
			fields[k] = f
		}
		return NewObjectType("", fields), nil
	}
	return MapType(AnyType()), nil
}

func checkPickTypes(args []*Type) (*Type, error) {
	if err := requireMapOrObject(args[0], "pick"); err != nil {
		return nil, err
	}
	elem, err := requireNonNullList(args[1], "pick")
	if err != nil {
		return nil, err
	}
	if elem.Kind != KindString && elem.Kind != KindAny {
		return nil, fmt.Errorf("pick keys must be list<string>, got list<%s>", elem.String())
	}
	return MapType(AnyType()), nil
}

func checkGetTypes(args []*Type) (*Type, error) {
	if args[0].Kind != KindAny && args[0].Kind != KindMap && args[0].Kind != KindObject && args[0].Kind != KindNull {
		return nil, fmt.Errorf("get expects object or map, got %s", args[0].String())
	}
	if r := CheckAssignable(args[1], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("get key expects string, got %s", args[1].String())
	}
	if args[0].Kind == KindMap && args[0].Elem != nil && args[0].Elem.Kind != KindAny {
		sens := MaxSensitivity(args[0].Sensitivity, args[0].Elem.Sensitivity)
		if args[2].Kind == KindNull {
			return args[0].Elem.AsNullable().WithSensitivity(sens), nil
		}
		if args[2].Kind == args[0].Elem.Kind {
			res := args[0].Elem.Clone().WithSensitivity(sens)
			if args[2].Nullable {
				res = res.AsNullable()
			}
			return res, nil
		}
	}
	return args[2].Clone(), nil
}

func evalReplace(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString || args[2].Kind != ValString {
		return NullValue(), fmt.Errorf("replace(): expects (string, string, string)")
	}
	s, oldStr, newStr := args[0].Str, args[1].Str, args[2].Str
	if oldStr == "" {
		return StringValue(s), nil
	}
	if len(newStr) > len(oldStr) {
		count := strings.Count(s, oldStr)
		est := len(s) + count*(len(newStr)-len(oldStr))
		if est > maxReplaceOutputBytes {
			return NullValue(), fmt.Errorf("replace(): output size %d exceeds %d-byte safety limit", est, maxReplaceOutputBytes)
		}
	}
	res := StringValue(strings.ReplaceAll(s, oldStr, newStr))
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalSubstring(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValInt || args[2].Kind != ValInt {
		return NullValue(), fmt.Errorf("substring(): expects (string, int, int)")
	}
	runes := []rune(args[0].Str)
	start := clampIdx(int(args[1].Int), len(runes))
	length := int(args[2].Int)
	if length <= 0 || start >= len(runes) {
		return StringValue(""), nil
	}
	end := clampIdx(start+length, len(runes))
	return StringValue(string(runes[start:end])), nil
}

func evalPad(_ *EvalContext, args []Value, left bool) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValInt || args[2].Kind != ValString {
		return NullValue(), fmt.Errorf("pad(): expects (string, int, string)")
	}
	width := int(args[1].Int)
	if width < 0 || width > maxPadWidth {
		return NullValue(), fmt.Errorf("pad(): width %d out of bounds [0, %d]", width, maxPadWidth)
	}
	padRunes := []rune(args[2].Str)
	if len(padRunes) == 0 {
		return NullValue(), fmt.Errorf("pad(): pad string cannot be empty")
	}
	srcRunes := []rune(args[0].Str)
	if len(srcRunes) >= width {
		return StringValue(args[0].Str), nil
	}
	need := width - len(srcRunes)
	buf := make([]rune, need)
	for i := 0; i < need; i++ {
		buf[i] = padRunes[i%len(padRunes)]
	}
	if left {
		return StringValue(string(buf) + args[0].Str), nil
	}
	return StringValue(args[0].Str + string(buf)), nil
}

func sortedMapKeys(m map[string]Value) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func evalKeys(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValMap {
		return NullValue(), fmt.Errorf("keys(): expects object/map, got %s", args[0].Kind)
	}
	ks := sortedMapKeys(args[0].Map)
	if err := chargeCollSteps(ctx, len(ks)); err != nil {
		return NullValue(), err
	}
	out := make([]Value, len(ks))
	for i, k := range ks {
		out[i] = StringValue(k)
	}
	return ListValue(out), nil
}

func evalValues(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValMap {
		return NullValue(), fmt.Errorf("values(): expects object/map, got %s", args[0].Kind)
	}
	ks := sortedMapKeys(args[0].Map)
	if err := chargeCollSteps(ctx, len(ks)); err != nil {
		return NullValue(), err
	}
	out := make([]Value, len(ks))
	for i, k := range ks {
		out[i] = args[0].Map[k].Clone()
	}
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalMerge(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValMap || args[1].Kind != ValMap {
		return NullValue(), fmt.Errorf("merge(): expects two objects/maps")
	}
	if err := chargeCollSteps(ctx, len(args[0].Map)+len(args[1].Map)); err != nil {
		return NullValue(), err
	}
	out := make(map[string]Value, len(args[0].Map)+len(args[1].Map))
	for k, v := range args[0].Map {
		out[k] = v.Clone()
	}
	for k, v := range args[1].Map {
		out[k] = v.Clone()
	}
	res := MapValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalPick(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValMap || args[1].Kind != ValList {
		return NullValue(), fmt.Errorf("pick(): expects (object, list<string>)")
	}
	if err := chargeCollSteps(ctx, len(args[1].List)); err != nil {
		return NullValue(), err
	}
	out := make(map[string]Value, len(args[1].List))
	for _, kv := range args[1].List {
		if kv.Kind != ValString {
			return NullValue(), fmt.Errorf("pick(): key must be string, got %s", kv.Kind)
		}
		if v, exists := args[0].Map[kv.Str]; exists {
			out[kv.Str] = v.Clone()
		}
	}
	return MapValue(out), nil
}

func evalGet(_ *EvalContext, args []Value) (Value, error) {
	if args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("get(): key must be string, got %s", args[1].Kind)
	}
	if args[0].Kind != ValMap {
		return args[2], nil
	}
	v, exists := args[0].Map[args[1].Str]
	if !exists || v.IsNull() {
		return args[2], nil
	}
	return v, nil
}
