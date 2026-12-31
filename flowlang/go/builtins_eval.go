package flowlang

import (
	"fmt"
	"strconv"
	"strings"
)

func evalToString(_ *EvalContext, args []Value) (Value, error) {
	v := args[0]
	switch v.Kind {
	case "", ValNull:
		return StringValue("null"), nil
	case ValBool:
		return StringValue(strconv.FormatBool(v.Bool)), nil
	case ValInt:
		return StringValue(strconv.FormatInt(v.Int, 10)), nil
	case ValDecimal:
		return StringValue(v.Dec.String()), nil
	case ValString:
		return v, nil
	default:
		b, err := v.MarshalWireJSON()
		if err != nil {
			return NullValue(), err
		}
		return StringValue(string(b)), nil
	}
}

func evalToInt(_ *EvalContext, args []Value) (Value, error) {
	v := args[0]
	switch v.Kind {
	case ValInt:
		return v, nil
	case ValDecimal:
		r := v.Dec.Round(0, RoundHalfUp)
		n, err := strconv.ParseInt(r.String(), 10, 64)
		if err != nil {
			return NullValue(), fmt.Errorf("int(): overflow converting %s", v.Dec.String())
		}
		return IntValue(n), nil
	case ValString:
		n, err := strconv.ParseInt(strings.TrimSpace(v.Str), 10, 64)
		if err != nil {
			return NullValue(), fmt.Errorf("int(): invalid integer %q", v.Str)
		}
		return IntValue(n), nil
	default:
		return NullValue(), fmt.Errorf("int(): cannot convert %s", v.Kind)
	}
}

func evalToDecimal(_ *EvalContext, args []Value) (Value, error) {
	v := args[0]
	switch v.Kind {
	case ValDecimal:
		return v, nil
	case ValInt:
		return DecimalValue(DecimalFromInt(v.Int)), nil
	case ValString:
		d, err := ParseDecimal(v.Str)
		if err != nil {
			return NullValue(), err
		}
		return DecimalValue(d), nil
	default:
		return NullValue(), fmt.Errorf("decimal(): cannot convert %s", v.Kind)
	}
}

func evalToBool(_ *EvalContext, args []Value) (Value, error) {
	v := args[0]
	switch v.Kind {
	case ValBool:
		return v, nil
	case ValString:
		b, err := strconv.ParseBool(strings.TrimSpace(v.Str))
		if err != nil {
			return NullValue(), fmt.Errorf("bool(): invalid boolean %q", v.Str)
		}
		return BoolValue(b), nil
	default:
		return NullValue(), fmt.Errorf("bool(): cannot convert %s", v.Kind)
	}
}

func evalCoalesce(_ *EvalContext, args []Value) (Value, error) {
	for _, a := range args {
		if !a.IsNull() {
			return a, nil
		}
	}
	return NullValue(), nil
}

func evalSize(_ *EvalContext, args []Value) (Value, error) {
	v := args[0]
	switch v.Kind {
	case ValString:
		return IntValue(int64(len([]rune(v.Str)))), nil
	case ValList:
		return IntValue(int64(len(v.List))), nil
	case ValMap:
		return IntValue(int64(len(v.Map))), nil
	default:
		return NullValue(), fmt.Errorf("size(): unsupported type %s", v.Kind)
	}
}

func evalIsEmpty(_ *EvalContext, args []Value) (Value, error) {
	v := args[0]
	switch v.Kind {
	case "", ValNull:
		return BoolValue(true), nil
	case ValString:
		return BoolValue(v.Str == ""), nil
	case ValList:
		return BoolValue(len(v.List) == 0), nil
	case ValMap:
		return BoolValue(len(v.Map) == 0), nil
	default:
		return BoolValue(false), nil
	}
}

func evalFirst(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("first(): expected list, got %s", args[0].Kind)
	}
	if len(args[0].List) == 0 {
		return NullValue(), nil
	}
	return args[0].List[0], nil
}

func evalTrim(_ *EvalContext, args []Value) (Value, error)  { return strOp(args[0], strings.TrimSpace) }
func evalLower(_ *EvalContext, args []Value) (Value, error) { return strOp(args[0], strings.ToLower) }
func evalUpper(_ *EvalContext, args []Value) (Value, error) { return strOp(args[0], strings.ToUpper) }
func evalStartsWith(_ *EvalContext, args []Value) (Value, error) {
	return strPred(args, strings.HasPrefix)
}
func evalEndsWith(_ *EvalContext, args []Value) (Value, error) {
	return strPred(args, strings.HasSuffix)
}

func strOp(v Value, fn func(string) string) (Value, error) {
	if v.Kind != ValString {
		return NullValue(), fmt.Errorf("expected string, got %s", v.Kind)
	}
	return StringValue(fn(v.Str)), nil
}

func strPred(args []Value, fn func(string, string) bool) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("expected (string, string)")
	}
	return BoolValue(fn(args[0].Str, args[1].Str)), nil
}

func evalContains(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind == ValString {
		if args[1].Kind != ValString {
			return NullValue(), fmt.Errorf("contains(string, sub) expects string")
		}
		return BoolValue(strings.Contains(args[0].Str, args[1].Str)), nil
	}
	if args[0].Kind == ValList {
		for _, item := range args[0].List {
			if item.Equal(args[1]) {
				return BoolValue(true), nil
			}
		}
		return BoolValue(false), nil
	}
	return NullValue(), fmt.Errorf("contains(): unsupported receiver %s", args[0].Kind)
}

func evalSplit(ec *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("split(): expected (string, string)")
	}
	parts := strings.Split(args[0].Str, args[1].Str)
	items := make([]Value, len(parts))
	for i, s := range parts {
		items[i] = StringValue(s)
	}
	out := ListValue(items)
	if ec != nil && ec.budget != nil {
		if err := ec.budget.ChargeMemory(out.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return out, nil
}

func evalJoin(ec *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("join(): expected (list, string)")
	}
	parts := make([]string, len(args[0].List))
	totalLen := 0
	for i, item := range args[0].List {
		s, err := evalToString(ec, []Value{item})
		if err != nil {
			return NullValue(), err
		}
		parts[i] = s.Str
		totalLen += len(s.Str) + len(args[1].Str)
	}
	if ec != nil && ec.budget != nil {
		if err := ec.budget.ChargeMemory(int64(totalLen)); err != nil {
			return NullValue(), err
		}
	}
	return StringValue(strings.Join(parts, args[1].Str)), nil
}

func evalAbs(_ *EvalContext, args []Value) (Value, error) {
	switch args[0].Kind {
	case ValInt:
		if args[0].Int < 0 {
			return IntValue(-args[0].Int), nil
		}
		return args[0], nil
	case ValDecimal:
		return DecimalValue(args[0].Dec.Abs()), nil
	default:
		return NullValue(), fmt.Errorf("abs(): expected number, got %s", args[0].Kind)
	}
}

func evalRound(ec *EvalContext, args []Value) (Value, error) {
	d, ok := args[0].AsDecimal()
	if !ok {
		return NullValue(), fmt.Errorf("round(): expected number, got %s", args[0].Kind)
	}
	if args[1].Kind != ValInt {
		return NullValue(), fmt.Errorf("round(): scale must be int")
	}
	mode := RoundHalfUp
	if ec != nil && ec.rounding != "" {
		mode = ec.rounding
	}
	return DecimalValue(d.Round(int32(args[1].Int), mode)), nil
}

func evalMinMax(args []Value, pickMin bool) (Value, error) {
	da, okA := args[0].AsDecimal()
	db, okB := args[1].AsDecimal()
	if !okA || !okB {
		return NullValue(), fmt.Errorf("min/max: expected numeric args")
	}
	cmp := da.Cmp(db)
	if (pickMin && cmp <= 0) || (!pickMin && cmp >= 0) {
		return args[0], nil
	}
	return args[1], nil
}

func evalMask(_ *EvalContext, args []Value) (Value, error) {
	return StringValue("***"), nil
}

func evalMaskPhone(_ *EvalContext, args []Value) (Value, error) {
	if args[0].IsNull() || args[0].Kind != ValString {
		return StringValue("***"), nil
	}
	r := []rune(args[0].Str)
	if len(r) < 7 {
		return StringValue("***"), nil
	}
	return StringValue(string(r[:3]) + "****" + string(r[len(r)-4:])), nil
}

func evalMaskEmail(_ *EvalContext, args []Value) (Value, error) {
	if args[0].IsNull() || args[0].Kind != ValString {
		return StringValue("***"), nil
	}
	local, domain, ok := strings.Cut(args[0].Str, "@")
	if !ok || local == "" {
		return StringValue("***"), nil
	}
	r := []rune(local)
	return StringValue(string(r[:1]) + "***@" + domain), nil
}
