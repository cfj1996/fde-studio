package flowlang

import "fmt"

type evalContext struct {
	budget   *ExecutionBudget
	divScale int32
	rounding RoundingMode
}

type mapBuiltinRegistry struct {
	funcs map[string]BuiltinFunc
}

func (r mapBuiltinRegistry) Lookup(name string) (BuiltinFunc, bool) {
	f, ok := r.funcs[name]
	return f, ok
}

type compositeBuiltinRegistry struct {
	primary  BuiltinRegistry
	fallback BuiltinRegistry
}

func (c compositeBuiltinRegistry) Lookup(name string) (BuiltinFunc, bool) {
	if c.primary != nil {
		if f, ok := c.primary.Lookup(name); ok {
			return f, true
		}
	}
	if c.fallback != nil {
		return c.fallback.Lookup(name)
	}
	return BuiltinFunc{}, false
}

// DefaultBuiltins returns the v1 closed pure built-in function registry.
func DefaultBuiltins() BuiltinRegistry {
	return mapBuiltinRegistry{funcs: builtinFuncs}
}

var builtinFuncs = map[string]BuiltinFunc{
	"string": {
		Name: "string", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: func(args []*Type) (*Type, error) { return StringType(), nil },
		Eval:       evalToString,
	},
	"int": {
		Name: "int", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: func(args []*Type) (*Type, error) { return IntType(), nil },
		Eval:       evalToInt,
	},
	"decimal": {
		Name: "decimal", MinArgs: 1, MaxArgs: 1, CostPerCall: 3,
		CheckTypes: func(args []*Type) (*Type, error) { return DecimalType(), nil },
		Eval:       evalToDecimal,
	},
	"bool": {
		Name: "bool", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: func(args []*Type) (*Type, error) { return BoolType(), nil },
		Eval:       evalToBool,
	},
	"coalesce": {
		Name: "coalesce", MinArgs: 1, MaxArgs: -1, CostPerCall: 2,
		CheckTypes: checkCoalesceTypes,
		Eval:       evalCoalesce,
	},
	"size": {
		Name: "size", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkSizeTypes,
		Eval:       evalSize,
	},
	"len": {
		Name: "len", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkSizeTypes,
		Eval:       evalSize,
	},
	"is_empty": {
		Name: "is_empty", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: func(args []*Type) (*Type, error) { return BoolType(), nil },
		Eval:       evalIsEmpty,
	},
	"first": {
		Name: "first", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkFirstTypes,
		Eval:       evalFirst,
	},
	"trim": {
		Name: "trim", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkUnaryString,
		Eval:       evalTrim,
	},
	"lower": {
		Name: "lower", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkUnaryString,
		Eval:       evalLower,
	},
	"upper": {
		Name: "upper", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkUnaryString,
		Eval:       evalUpper,
	},
	"contains": {
		Name: "contains", MinArgs: 2, MaxArgs: 2, CostPerCall: 3,
		CheckTypes: checkContainsTypes,
		Eval:       evalContains,
	},
	"starts_with": {
		Name: "starts_with", MinArgs: 2, MaxArgs: 2, CostPerCall: 2,
		CheckTypes: checkBinaryStringBool,
		Eval:       evalStartsWith,
	},
	"ends_with": {
		Name: "ends_with", MinArgs: 2, MaxArgs: 2, CostPerCall: 2,
		CheckTypes: checkBinaryStringBool,
		Eval:       evalEndsWith,
	},
	"split": {
		Name: "split", MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: checkSplitTypes,
		Eval:       evalSplit,
	},
	"join": {
		Name: "join", MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: checkJoinTypes,
		Eval:       evalJoin,
	},
	"abs": {
		Name: "abs", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkUnaryNumeric,
		Eval:       evalAbs,
	},
	"round": {
		Name: "round", MinArgs: 2, MaxArgs: 2, CostPerCall: 3,
		CheckTypes: checkRoundTypes,
		Eval:       evalRound,
	},
	"min": {
		Name: "min", MinArgs: 2, MaxArgs: 2, CostPerCall: 2,
		CheckTypes: checkBinaryNumeric,
		Eval:       func(_ *evalContext, args []Value) (Value, error) { return evalMinMax(args, true) },
	},
	"max": {
		Name: "max", MinArgs: 2, MaxArgs: 2, CostPerCall: 2,
		CheckTypes: checkBinaryNumeric,
		Eval:       func(_ *evalContext, args []Value) (Value, error) { return evalMinMax(args, false) },
	},
	"mask": {
		Name: "mask", MinArgs: 1, MaxArgs: 1, ClearsTaint: true, CostPerCall: 2,
		CheckTypes: checkUnaryStringOrNullable,
		Eval:       evalMask,
	},
	"mask_phone": {
		Name: "mask_phone", MinArgs: 1, MaxArgs: 1, ClearsTaint: true, CostPerCall: 2,
		CheckTypes: checkUnaryStringOrNullable,
		Eval:       evalMaskPhone,
	},
	"mask_email": {
		Name: "mask_email", MinArgs: 1, MaxArgs: 1, ClearsTaint: true, CostPerCall: 2,
		CheckTypes: checkUnaryStringOrNullable,
		Eval:       evalMaskEmail,
	},
}

func checkUnaryString(args []*Type) (*Type, error) {
	if r := CheckAssignable(args[0], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("expected string, got %s", args[0].String())
	}
	return StringType(), nil
}

func checkUnaryStringOrNullable(args []*Type) (*Type, error) {
	if CheckAssignable(args[0], StringType().AsNullable()) == AssignMismatch {
		return nil, fmt.Errorf("expected string or string?, got %s", args[0].String())
	}
	return StringType(), nil
}

func checkBinaryStringBool(args []*Type) (*Type, error) {
	for i := 0; i < 2; i++ {
		if r := CheckAssignable(args[i], StringType()); r == AssignMismatch || r == AssignNullableViolation {
			return nil, fmt.Errorf("arg %d expected string, got %s", i+1, args[i].String())
		}
	}
	return BoolType(), nil
}

func checkSplitTypes(args []*Type) (*Type, error) {
	if _, err := checkBinaryStringBool(args); err != nil {
		return nil, err
	}
	return ListType(StringType()), nil
}

func checkCoalesceTypes(args []*Type) (*Type, error) {
	var out *Type
	nonNullFound := false
	for _, a := range args {
		if a.Kind == KindNull {
			continue
		}
		if out == nil {
			out = a.Clone()
		}
		if !a.Nullable && a.Kind != KindAny {
			nonNullFound = true
		}
	}
	if out == nil {
		return NullType(), nil
	}
	if nonNullFound {
		out.Nullable = false
	}
	return out, nil
}

func checkSizeTypes(args []*Type) (*Type, error) {
	t := args[0]
	if t.Nullable && t.Kind != KindAny {
		return nil, fmt.Errorf("cannot call size/len on nullable %s", t.String())
	}
	if t.Kind != KindString && t.Kind != KindList && t.Kind != KindMap && t.Kind != KindObject && t.Kind != KindAny {
		return nil, fmt.Errorf("size/len expects string, list, or map, got %s", t.String())
	}
	return IntType(), nil
}

func checkFirstTypes(args []*Type) (*Type, error) {
	t := args[0]
	if t.Kind == KindAny {
		return AnyType(), nil
	}
	if t.Nullable || t.Kind != KindList {
		return nil, fmt.Errorf("first expects non-null list<T>, got %s", t.String())
	}
	return t.Elem.AsNullable(), nil
}

func checkContainsTypes(args []*Type) (*Type, error) {
	c := args[0]
	if c.Kind == KindAny {
		return BoolType(), nil
	}
	if c.Nullable {
		return nil, fmt.Errorf("contains receiver cannot be nullable (%s)", c.String())
	}
	if c.Kind == KindString {
		if r := CheckAssignable(args[1], StringType()); r == AssignMismatch || r == AssignNullableViolation {
			return nil, fmt.Errorf("contains(string, sub) requires string, got %s", args[1].String())
		}
		return BoolType(), nil
	}
	if c.Kind == KindList {
		return BoolType(), nil
	}
	return nil, fmt.Errorf("contains expects string or list, got %s", c.String())
}

func checkJoinTypes(args []*Type) (*Type, error) {
	if args[0].Kind != KindAny && (args[0].Nullable || args[0].Kind != KindList) {
		return nil, fmt.Errorf("join expects list<string>, got %s", args[0].String())
	}
	if r := CheckAssignable(args[1], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("join separator expects string, got %s", args[1].String())
	}
	return StringType(), nil
}

func checkUnaryNumeric(args []*Type) (*Type, error) {
	t := args[0]
	if t.Nullable && t.Kind != KindAny {
		return nil, fmt.Errorf("numeric function requires non-null number, got %s", t.String())
	}
	if t.Kind == KindInt || t.Kind == KindDecimal || t.Kind == KindAny {
		return t.Clone(), nil
	}
	return nil, fmt.Errorf("expected int or decimal, got %s", t.String())
}

func checkBinaryNumeric(args []*Type) (*Type, error) {
	for i := 0; i < 2; i++ {
		if _, err := checkUnaryNumeric([]*Type{args[i]}); err != nil {
			return nil, err
		}
	}
	if args[0].Kind == KindDecimal || args[1].Kind == KindDecimal {
		return DecimalType(), nil
	}
	if args[0].Kind == KindAny || args[1].Kind == KindAny {
		return AnyType(), nil
	}
	return IntType(), nil
}

func checkRoundTypes(args []*Type) (*Type, error) {
	if _, err := checkUnaryNumeric([]*Type{args[0]}); err != nil {
		return nil, err
	}
	if r := CheckAssignable(args[1], IntType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("round scale expects int, got %s", args[1].String())
	}
	return DecimalType(), nil
}
