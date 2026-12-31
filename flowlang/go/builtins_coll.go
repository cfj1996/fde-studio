package flowlang

import "fmt"

func init() {
	for k, v := range collBuiltinFuncs {
		builtinFuncs[k] = v
	}
}

var collBuiltinFuncs = map[string]BuiltinFunc{
	"sum": {
		Name: "sum", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkSumTypes,
		Eval:       evalSum,
	},
	"avg": {
		Name: "avg", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkAvgTypes,
		Eval:       evalAvg,
	},
	"min_of": {
		Name: "min_of", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkMinMaxOfTypes,
		Eval:       func(ctx *EvalContext, args []Value) (Value, error) { return evalMinMaxOf(ctx, args, true) },
	},
	"max_of": {
		Name: "max_of", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkMinMaxOfTypes,
		Eval:       func(ctx *EvalContext, args []Value) (Value, error) { return evalMinMaxOf(ctx, args, false) },
	},
	"last": {
		Name: "last", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkFirstTypes,
		Eval:       evalLast,
	},
	"slice": {
		Name: "slice", MinArgs: 3, MaxArgs: 3, CostPerCall: 4,
		CheckTypes: checkSliceTypes,
		Eval:       evalSlice,
	},
	"compact": {
		Name: "compact", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkCompactTypes,
		Eval:       evalCompact,
	},
	"unique": {
		Name: "unique", MinArgs: 1, MaxArgs: 1, CostPerCall: 6,
		CheckTypes: checkUnaryListSameType,
		Eval:       evalUnique,
	},
	"concat": {
		Name: "concat", MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: checkConcatTypes,
		Eval:       evalConcat,
	},
	"flatten": {
		Name: "flatten", MinArgs: 1, MaxArgs: 1, CostPerCall: 6,
		CheckTypes: checkFlattenTypes,
		Eval:       evalFlattenList,
	},
	"reverse": {
		Name: "reverse", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkUnaryListSameType,
		Eval:       evalReverse,
	},
}

func chargeCollSteps(ctx *EvalContext, n int) error {
	if ctx != nil && ctx.budget != nil && n > 0 {
		return ctx.budget.ChargeStep(int64(n))
	}
	return nil
}

func chargeCollMem(ctx *EvalContext, v Value) error {
	if ctx != nil && ctx.budget != nil {
		return ctx.budget.ChargeMemory(v.EstimateBytes())
	}
	return nil
}

func requireNonNullList(t *Type, name string) (*Type, error) {
	if t.Kind == KindAny {
		return AnyType(), nil
	}
	if t.Nullable || t.Kind != KindList {
		return nil, fmt.Errorf("%s expects non-null list<T>, got %s", name, t.String())
	}
	if t.Elem == nil {
		return AnyType(), nil
	}
	return t.Elem, nil
}

func checkSumTypes(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "sum")
	if err != nil {
		return nil, err
	}
	if elem.Nullable && elem.Kind != KindAny {
		return nil, fmt.Errorf("sum expects non-null numeric elements, got list<%s> (use sum(compact(xs)))", elem.String())
	}
	switch elem.Kind {
	case KindInt:
		return IntType(), nil
	case KindDecimal:
		return DecimalType(), nil
	case KindAny:
		return AnyType(), nil
	default:
		return nil, fmt.Errorf("sum expects list<int> or list<decimal>, got list<%s>", elem.String())
	}
}

func checkAvgTypes(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "avg")
	if err != nil {
		return nil, err
	}
	if elem.Nullable && elem.Kind != KindAny {
		return nil, fmt.Errorf("avg expects non-null numeric elements, got list<%s> (use avg(compact(xs)))", elem.String())
	}
	if elem.Kind != KindInt && elem.Kind != KindDecimal && elem.Kind != KindAny {
		return nil, fmt.Errorf("avg expects list<int> or list<decimal>, got list<%s>", elem.String())
	}
	return DecimalType().AsNullable(), nil
}

func checkMinMaxOfTypes(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "min_of/max_of")
	if err != nil {
		return nil, err
	}
	if elem.Nullable && elem.Kind != KindAny {
		return nil, fmt.Errorf("min_of/max_of expects non-null comparable elements, got list<%s>", elem.String())
	}
	if elem.Kind != KindInt && elem.Kind != KindDecimal && elem.Kind != KindString && elem.Kind != KindAny {
		return nil, fmt.Errorf("min_of/max_of expects int, decimal, or string elements, got list<%s>", elem.String())
	}
	return elem.AsNullable(), nil
}

func checkUnaryListSameType(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "list function")
	if err != nil {
		return nil, err
	}
	return ListType(elem.Clone()), nil
}

func checkSliceTypes(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "slice")
	if err != nil {
		return nil, err
	}
	for i := 1; i <= 2; i++ {
		if r := CheckAssignable(args[i], IntType()); r == AssignMismatch || r == AssignNullableViolation {
			return nil, fmt.Errorf("slice arg %d expects int, got %s", i+1, args[i].String())
		}
	}
	return ListType(elem.Clone()), nil
}

func checkCompactTypes(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "compact")
	if err != nil {
		return nil, err
	}
	return ListType(elem.AsNonNull()), nil
}

func checkConcatTypes(args []*Type) (*Type, error) {
	e1, err := requireNonNullList(args[0], "concat")
	if err != nil {
		return nil, err
	}
	e2, err := requireNonNullList(args[1], "concat")
	if err != nil {
		return nil, err
	}
	if e1.Kind == KindAny {
		return ListType(e2.Clone()), nil
	}
	if e2.Kind == KindAny {
		return ListType(e1.Clone()), nil
	}
	if e1.Kind != e2.Kind {
		return nil, fmt.Errorf("concat expects compatible list element types, got %s and %s", e1.String(), e2.String())
	}
	out := e1.Clone()
	if e2.Nullable {
		out.Nullable = true
	}
	return ListType(out), nil
}

func checkFlattenTypes(args []*Type) (*Type, error) {
	elem, err := requireNonNullList(args[0], "flatten")
	if err != nil {
		return nil, err
	}
	if elem.Kind == KindAny {
		return ListType(AnyType()), nil
	}
	if elem.Nullable || elem.Kind != KindList || elem.Elem == nil {
		return nil, fmt.Errorf("flatten expects list<list<T>>, got list<%s>", elem.String())
	}
	return ListType(elem.Elem.Clone()), nil
}

func evalSum(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("sum(): expects list, got %s", args[0].Kind)
	}
	items := args[0].List
	if err := chargeCollSteps(ctx, len(items)); err != nil {
		return NullValue(), err
	}
	if len(items) == 0 {
		return IntValue(0), nil
	}
	hasDec := false
	var intAcc int64
	decAcc := DecimalFromInt(0)
	for _, it := range items {
		switch it.Kind {
		case ValInt:
			if hasDec {
				decAcc = decAcc.Add(DecimalFromInt(it.Int))
			} else {
				intAcc += it.Int
			}
		case ValDecimal:
			if !hasDec {
				decAcc = DecimalFromInt(intAcc)
				hasDec = true
			}
			decAcc = decAcc.Add(it.Dec)
		default:
			return NullValue(), fmt.Errorf("sum(): element must be int or decimal, got %s", it.Kind)
		}
	}
	if hasDec {
		return DecimalValue(decAcc), nil
	}
	return IntValue(intAcc), nil
}

func evalAvg(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("avg(): expects list, got %s", args[0].Kind)
	}
	items := args[0].List
	if len(items) == 0 {
		return NullValue(), nil
	}
	totalVal, err := evalSum(ctx, args)
	if err != nil {
		return NullValue(), err
	}
	totalDec, _ := totalVal.AsDecimal()
	scale := int32(8)
	mode := RoundHalfUp
	if ctx != nil && ctx.divScale > 0 {
		scale = ctx.divScale
		mode = ctx.rounding
	}
	avg, err := totalDec.Div(DecimalFromInt(int64(len(items))), scale, mode)
	if err != nil {
		return NullValue(), err
	}
	return DecimalValue(avg), nil
}

func compareOrderedValues(a, b Value) (int, error) {
	if da, okA := a.AsDecimal(); okA {
		if db, okB := b.AsDecimal(); okB {
			return da.Cmp(db), nil
		}
	}
	if a.Kind == ValString && b.Kind == ValString {
		if a.Str < b.Str {
			return -1, nil
		}
		if a.Str > b.Str {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("cannot compare %s with %s", a.Kind, b.Kind)
}

func evalMinMaxOf(ctx *EvalContext, args []Value, isMin bool) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("min_of/max_of(): expects list, got %s", args[0].Kind)
	}
	items := args[0].List
	if err := chargeCollSteps(ctx, len(items)); err != nil {
		return NullValue(), err
	}
	if len(items) == 0 {
		return NullValue(), nil
	}
	best := items[0]
	for _, it := range items[1:] {
		cmp, err := compareOrderedValues(it, best)
		if err != nil {
			return NullValue(), err
		}
		if (isMin && cmp < 0) || (!isMin && cmp > 0) {
			best = it
		}
	}
	return best, nil
}

func evalLast(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("last(): expects list, got %s", args[0].Kind)
	}
	if len(args[0].List) == 0 {
		return NullValue(), nil
	}
	return args[0].List[len(args[0].List)-1], nil
}

func evalSlice(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList || args[1].Kind != ValInt || args[2].Kind != ValInt {
		return NullValue(), fmt.Errorf("slice(): expects (list, int, int)")
	}
	items := args[0].List
	n := len(items)
	start := clampIdx(int(args[1].Int), n)
	end := clampIdx(int(args[2].Int), n)
	if end < start {
		end = start
	}
	out := make([]Value, end-start)
	copy(out, items[start:end])
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func clampIdx(i, n int) int {
	if i < 0 {
		return 0
	}
	if i > n {
		return n
	}
	return i
}

func evalCompact(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("compact(): expects list, got %s", args[0].Kind)
	}
	items := args[0].List
	if err := chargeCollSteps(ctx, len(items)); err != nil {
		return NullValue(), err
	}
	out := make([]Value, 0, len(items))
	for _, it := range items {
		if !it.IsNull() {
			out = append(out, it)
		}
	}
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalUnique(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("unique(): expects list, got %s", args[0].Kind)
	}
	items := args[0].List
	if err := chargeCollSteps(ctx, len(items)); err != nil {
		return NullValue(), err
	}
	seen := make(map[string]bool, len(items))
	out := make([]Value, 0, len(items))
	for _, it := range items {
		k := it.KeyString()
		if !seen[k] {
			seen[k] = true
			out = append(out, it)
		}
	}
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalConcat(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList || args[1].Kind != ValList {
		return NullValue(), fmt.Errorf("concat(): expects two lists")
	}
	a, b := args[0].List, args[1].List
	if err := chargeCollSteps(ctx, len(a)+len(b)); err != nil {
		return NullValue(), err
	}
	out := make([]Value, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalFlattenList(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("flatten(): expects list<list<T>>, got %s", args[0].Kind)
	}
	out := make([]Value, 0)
	for _, inner := range args[0].List {
		if inner.IsNull() {
			continue
		}
		if inner.Kind != ValList {
			return NullValue(), fmt.Errorf("flatten(): inner element must be list, got %s", inner.Kind)
		}
		if err := chargeCollSteps(ctx, len(inner.List)+1); err != nil {
			return NullValue(), err
		}
		out = append(out, inner.List...)
	}
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}

func evalReverse(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("reverse(): expects list, got %s", args[0].Kind)
	}
	items := args[0].List
	if err := chargeCollSteps(ctx, len(items)); err != nil {
		return NullValue(), err
	}
	out := make([]Value, len(items))
	for i := range items {
		out[i] = items[len(items)-1-i]
	}
	res := ListValue(out)
	if err := chargeCollMem(ctx, res); err != nil {
		return NullValue(), err
	}
	return res, nil
}
