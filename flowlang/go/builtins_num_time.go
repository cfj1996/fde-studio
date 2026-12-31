package flowlang

import (
	"fmt"
	"math/big"
	"strings"
	"time"
)

func init() {
	for k, v := range numTimeBuiltinFuncs {
		builtinFuncs[k] = v
	}
}

var numTimeBuiltinFuncs = map[string]BuiltinFunc{
	"floor": {
		Name: "floor", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkFloorCeilTypes,
		Eval:       func(_ *EvalContext, args []Value) (Value, error) { return evalFloorCeil(args[0], true) },
	},
	"ceil": {
		Name: "ceil", MinArgs: 1, MaxArgs: 1, CostPerCall: 2,
		CheckTypes: checkFloorCeilTypes,
		Eval:       func(_ *EvalContext, args []Value) (Value, error) { return evalFloorCeil(args[0], false) },
	},
	"clamp": {
		Name: "clamp", MinArgs: 3, MaxArgs: 3, CostPerCall: 3,
		CheckTypes: checkClampTypes,
		Eval:       evalClamp,
	},
	"date_parse": {
		Name: "date_parse", MinArgs: 1, MaxArgs: 1, CostPerCall: 4,
		CheckTypes: checkUnaryString,
		Eval:       evalDateParse,
	},
	"date_format": {
		Name: "date_format", MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: checkBinaryStringToString,
		Eval:       evalDateFormat,
	},
	"date_add": {
		Name: "date_add", MinArgs: 3, MaxArgs: 3, CostPerCall: 4,
		CheckTypes: checkDateAddTypes,
		Eval:       evalDateAdd,
	},
	"date_diff": {
		Name: "date_diff", MinArgs: 3, MaxArgs: 3, CostPerCall: 4,
		CheckTypes: checkDateDiffTypes,
		Eval:       evalDateDiff,
	},
	"date_truncate": {
		Name: "date_truncate", MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: checkBinaryStringToString,
		Eval:       evalDateTruncate,
	},
	"date_is_before": {
		Name: "date_is_before", MinArgs: 2, MaxArgs: 2, CostPerCall: 4,
		CheckTypes: checkBinaryStringBool,
		Eval:       evalDateIsBefore,
	},
}

func checkFloorCeilTypes(args []*Type) (*Type, error) {
	if _, err := checkUnaryNumeric(args); err != nil {
		return nil, err
	}
	return IntType(), nil
}

func checkClampTypes(args []*Type) (*Type, error) {
	hasDec := false
	hasAny := false
	for i := 0; i < 3; i++ {
		if _, err := checkUnaryNumeric([]*Type{args[i]}); err != nil {
			return nil, fmt.Errorf("clamp arg %d: %w", i+1, err)
		}
		if args[i].Kind == KindDecimal {
			hasDec = true
		}
		if args[i].Kind == KindAny {
			hasAny = true
		}
	}
	if hasDec {
		return DecimalType(), nil
	}
	if hasAny {
		return AnyType(), nil
	}
	return IntType(), nil
}

func checkBinaryStringToString(args []*Type) (*Type, error) {
	if _, err := checkBinaryStringBool(args); err != nil {
		return nil, err
	}
	return StringType(), nil
}

func checkDateAddTypes(args []*Type) (*Type, error) {
	if r := CheckAssignable(args[0], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("date_add timestamp expects string, got %s", args[0].String())
	}
	if r := CheckAssignable(args[1], IntType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("date_add amount expects int, got %s", args[1].String())
	}
	if r := CheckAssignable(args[2], StringType()); r == AssignMismatch || r == AssignNullableViolation {
		return nil, fmt.Errorf("date_add unit expects string, got %s", args[2].String())
	}
	return StringType(), nil
}

func checkDateDiffTypes(args []*Type) (*Type, error) {
	for i := 0; i < 3; i++ {
		if r := CheckAssignable(args[i], StringType()); r == AssignMismatch || r == AssignNullableViolation {
			return nil, fmt.Errorf("date_diff arg %d expects string, got %s", i+1, args[i].String())
		}
	}
	return IntType(), nil
}

func evalFloorCeil(v Value, isFloor bool) (Value, error) {
	if v.Kind == ValInt {
		return v, nil
	}
	if v.Kind != ValDecimal {
		return NullValue(), fmt.Errorf("floor/ceil(): expects int or decimal, got %s", v.Kind)
	}
	d := v.Dec
	if d.scale <= 0 {
		c := d.normCoeff()
		if !c.IsInt64() {
			return NullValue(), fmt.Errorf("floor/ceil(): integer overflow")
		}
		return IntValue(c.Int64()), nil
	}
	denom := pow10Big(int64(d.scale))
	q, r := new(big.Int).QuoRem(d.normCoeff(), denom, new(big.Int))
	if isFloor && r.Sign() < 0 {
		q.Sub(q, bigOne)
	} else if !isFloor && r.Sign() > 0 {
		q.Add(q, bigOne)
	}
	if !q.IsInt64() {
		return NullValue(), fmt.Errorf("floor/ceil(): integer overflow")
	}
	return IntValue(q.Int64()), nil
}

func evalClamp(_ *EvalContext, args []Value) (Value, error) {
	cmpBounds, err := compareOrderedValues(args[1], args[2])
	if err != nil {
		return NullValue(), err
	}
	if cmpBounds > 0 {
		return NullValue(), fmt.Errorf("clamp(): min cannot exceed max")
	}
	val, lo, hi := args[0], args[1], args[2]
	out := val
	if c, err := compareOrderedValues(val, lo); err != nil {
		return NullValue(), err
	} else if c < 0 {
		out = lo
	} else if c2, err := compareOrderedValues(val, hi); err != nil {
		return NullValue(), err
	} else if c2 > 0 {
		out = hi
	}
	if val.Kind == ValDecimal || lo.Kind == ValDecimal || hi.Kind == ValDecimal {
		d, _ := out.AsDecimal()
		return DecimalValue(d), nil
	}
	return out, nil
}

func parseDeterministicUTC(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid timestamp %q (expected RFC3339, YYYY-MM-DD, or YYYY-MM-DD HH:MM:SS)", raw)
}

func evalDateParse(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString {
		return NullValue(), fmt.Errorf("date_parse(): expects string")
	}
	t, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_parse(): %w", err)
	}
	return StringValue(t.Format(time.RFC3339)), nil
}

func evalDateFormat(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("date_format(): expects (string, string)")
	}
	t, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_format(): %w", err)
	}
	pat := args[1].Str
	if pat == "RFC3339" {
		return StringValue(t.Format(time.RFC3339)), nil
	}
	repl := strings.NewReplacer(
		"YYYY", fmt.Sprintf("%04d", t.Year()),
		"MM", fmt.Sprintf("%02d", int(t.Month())),
		"DD", fmt.Sprintf("%02d", t.Day()),
		"HH", fmt.Sprintf("%02d", t.Hour()),
		"mm", fmt.Sprintf("%02d", t.Minute()),
		"ss", fmt.Sprintf("%02d", t.Second()),
	)
	return StringValue(repl.Replace(pat)), nil
}

func evalDateAdd(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValInt || args[2].Kind != ValString {
		return NullValue(), fmt.Errorf("date_add(): expects (string, int, string)")
	}
	t, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_add(): %w", err)
	}
	n := args[1].Int
	switch strings.ToLower(strings.TrimSpace(args[2].Str)) {
	case "seconds", "second":
		t = t.Add(time.Duration(n) * time.Second)
	case "minutes", "minute":
		t = t.Add(time.Duration(n) * time.Minute)
	case "hours", "hour":
		t = t.Add(time.Duration(n) * time.Hour)
	case "days", "day":
		t = t.AddDate(0, 0, int(n))
	case "months", "month":
		t = t.AddDate(0, int(n), 0)
	case "years", "year":
		t = t.AddDate(int(n), 0, 0)
	default:
		return NullValue(), fmt.Errorf("date_add(): unsupported unit %q (expected seconds/minutes/hours/days/months/years)", args[2].Str)
	}
	return StringValue(t.UTC().Format(time.RFC3339)), nil
}

func evalDateDiff(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString || args[2].Kind != ValString {
		return NullValue(), fmt.Errorf("date_diff(): expects (string, string, string)")
	}
	a, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_diff(): arg 1: %w", err)
	}
	b, err := parseDeterministicUTC(args[1].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_diff(): arg 2: %w", err)
	}
	diff := a.Sub(b)
	switch strings.ToLower(strings.TrimSpace(args[2].Str)) {
	case "seconds", "second":
		return IntValue(int64(diff / time.Second)), nil
	case "minutes", "minute":
		return IntValue(int64(diff / time.Minute)), nil
	case "hours", "hour":
		return IntValue(int64(diff / time.Hour)), nil
	case "days", "day":
		return IntValue(int64(diff / (24 * time.Hour))), nil
	default:
		return NullValue(), fmt.Errorf("date_diff(): unsupported unit %q (expected seconds/minutes/hours/days)", args[2].Str)
	}
}

func evalDateTruncate(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("date_truncate(): expects (string, string)")
	}
	t, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_truncate(): %w", err)
	}
	var out time.Time
	switch strings.ToLower(strings.TrimSpace(args[1].Str)) {
	case "hour":
		out = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC)
	case "day":
		out = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	case "month":
		out = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	case "year":
		out = time.Date(t.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	default:
		return NullValue(), fmt.Errorf("date_truncate(): unsupported unit %q (expected hour/day/month/year)", args[1].Str)
	}
	return StringValue(out.Format(time.RFC3339)), nil
}

func evalDateIsBefore(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("date_is_before(): expects (string, string)")
	}
	a, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_is_before(): arg 1: %w", err)
	}
	b, err := parseDeterministicUTC(args[1].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_is_before(): arg 2: %w", err)
	}
	return BoolValue(a.Before(b)), nil
}
