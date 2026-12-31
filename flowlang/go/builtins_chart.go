package flowlang

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	maxRangeItems      = 1000
	maxDateRangeHours  = 744 // 31 days
	maxDateRangeDays   = 366
	maxDateRangeMonths = 120 // 10 years
	maxDateRangeYears  = 100
)

func init() {
	for k, v := range chartBuiltinFuncs {
		builtinFuncs[k] = v
	}
}

var chartBuiltinFuncs = map[string]BuiltinFunc{
	"range": {
		Name: "range", MinArgs: 2, MaxArgs: 3, CostPerCall: 4,
		CheckTypes: checkRangeTypes,
		Eval:       evalRange,
	},
	"date_range": {
		Name: "date_range", MinArgs: 3, MaxArgs: 3, CostPerCall: 6,
		CheckTypes: checkDateRangeTypes,
		Eval:       evalDateRange,
	},
	"percentile": {
		Name: "percentile", MinArgs: 2, MaxArgs: 2, CostPerCall: 8,
		CheckTypes: checkPercentileTypes,
		Eval:       evalPercentile,
	},
	"entries": {
		Name: "entries", MinArgs: 1, MaxArgs: 1, CostPerCall: 6,
		CheckTypes: checkEntriesTypes,
		Eval:       evalEntries,
	},
	"from_entries": {
		Name: "from_entries", MinArgs: 1, MaxArgs: 1, CostPerCall: 6,
		CheckTypes: checkFromEntriesTypes,
		Eval:       evalFromEntries,
	},
	"index_by": {
		Name: "index_by", MinArgs: 2, MaxArgs: 2, CostPerCall: 6,
		CheckTypes: checkIndexByTypes,
		Eval:       evalIndexBy,
	},
}

func checkRangeTypes(args []*Type) (*Type, error) {
	for i, a := range args {
		if a.Kind != KindInt && a.Kind != KindAny {
			return nil, fmt.Errorf("range() arg %d expects int, got %s", i+1, a.String())
		}
		if a.Nullable {
			return nil, fmt.Errorf("range() arg %d cannot be nullable %s", i+1, a.String())
		}
	}
	return ListType(IntType()), nil
}

func checkDateRangeTypes(args []*Type) (*Type, error) {
	for i, a := range args {
		if a.Kind != KindString && a.Kind != KindAny {
			return nil, fmt.Errorf("date_range() arg %d expects string, got %s", i+1, a.String())
		}
		if a.Nullable {
			return nil, fmt.Errorf("date_range() arg %d cannot be nullable %s", i+1, a.String())
		}
	}
	return ListType(StringType()), nil
}

func checkPercentileTypes(args []*Type) (*Type, error) {
	if args[0].Nullable {
		return nil, fmt.Errorf("percentile() list cannot be nullable %s", args[0].String())
	}
	if args[0].Kind != KindList && args[0].Kind != KindAny {
		return nil, fmt.Errorf("percentile() expects list<int|decimal>, got %s", args[0].String())
	}
	sens := args[0].Sensitivity
	if args[0].Kind == KindList && args[0].Elem != nil {
		e := args[0].Elem
		if e.Nullable && e.Kind != KindAny {
			return nil, fmt.Errorf("percentile() list element cannot be nullable %s (use compact() first)", e.String())
		}
		if e.Kind != KindInt && e.Kind != KindDecimal && e.Kind != KindAny {
			return nil, fmt.Errorf("percentile() expects numeric elements, got %s", e.String())
		}
		sens = MaxSensitivity(sens, e.Sensitivity)
	}
	if args[1].Nullable || (args[1].Kind != KindInt && args[1].Kind != KindDecimal && args[1].Kind != KindAny) {
		return nil, fmt.Errorf("percentile() p expects non-null int or decimal, got %s", args[1].String())
	}
	return DecimalType().AsNullable().WithSensitivity(sens), nil
}

func checkEntriesTypes(args []*Type) (*Type, error) {
	a := args[0]
	if a.Nullable {
		return nil, fmt.Errorf("entries() expects non-null object or map, got %s", a.String())
	}
	valT := AnyType()
	sens := a.Sensitivity
	switch a.Kind {
	case KindMap:
		if a.Elem != nil {
			valT = a.Elem.Clone()
			sens = MaxSensitivity(sens, a.Elem.Sensitivity)
		}
	case KindObject:
		valT, sens = unifyObjectFieldValues(a)
	case KindAny:
		valT = AnyType()
	default:
		return nil, fmt.Errorf("entries() expects object or map, got %s", a.String())
	}
	valT = valT.WithSensitivity(sens)
	entryObj := NewObjectType("", map[string]FieldSpec{
		"key":   {Type: StringType()},
		"value": {Type: valT, Optional: valT.Nullable, Sensitivity: valT.Sensitivity, Opaque: valT.Opaque},
	})
	return ListType(entryObj), nil
}

func unifyObjectFieldValues(obj *Type) (*Type, Sensitivity) {
	sens := obj.Sensitivity
	var common *Type
	for _, f := range obj.Fields {
		ft := f.Type
		sens = MaxSensitivity(sens, MaxSensitivity(f.Sensitivity, ft.Sensitivity))
		if common == nil {
			common = ft.Clone()
			continue
		}
		if common.Kind == ft.Kind && common.Kind != KindObject && common.Kind != KindList && common.Kind != KindMap {
			if ft.Nullable {
				common.Nullable = true
			}
		} else if (common.Kind == KindInt && ft.Kind == KindDecimal) || (common.Kind == KindDecimal && ft.Kind == KindInt) {
			common = DecimalType()
			if ft.Nullable {
				common.Nullable = true
			}
		} else {
			common = AnyType()
		}
	}
	if common == nil {
		common = AnyType()
	}
	return common, sens
}

func checkFromEntriesTypes(args []*Type) (*Type, error) {
	a := args[0]
	if a.Nullable || (a.Kind != KindList && a.Kind != KindAny) {
		return nil, fmt.Errorf("from_entries() expects non-null list<{key: string, value: T}>, got %s", a.String())
	}
	valT := AnyType()
	if a.Kind == KindList && a.Elem != nil && a.Elem.Kind == KindObject {
		kf, hasK := a.Elem.Fields["key"]
		vf, hasV := a.Elem.Fields["value"]
		if !hasK || !hasV {
			return nil, fmt.Errorf("from_entries() element must have 'key' and 'value' fields, got %s", a.Elem.String())
		}
		if kf.Type.Kind != KindString && kf.Type.Kind != KindAny {
			return nil, fmt.Errorf("from_entries() key field must be string, got %s", kf.Type.String())
		}
		valT = vf.Type.Clone().WithSensitivity(MaxSensitivity(vf.Sensitivity, vf.Type.Sensitivity))
	}
	return MapType(valT).WithSensitivity(MaxSensitivity(a.Sensitivity, valT.Sensitivity)), nil
}

func checkIndexByTypes(args []*Type) (*Type, error) {
	if args[0].Nullable || (args[0].Kind != KindList && args[0].Kind != KindAny) {
		return nil, fmt.Errorf("index_by() arg 1 expects non-null list, got %s", args[0].String())
	}
	if args[1].Nullable || (args[1].Kind != KindString && args[1].Kind != KindAny) {
		return nil, fmt.Errorf("index_by() arg 2 expects non-null string key field, got %s", args[1].String())
	}
	rowT := AnyType()
	if args[0].Kind == KindList && args[0].Elem != nil {
		rowT = args[0].Elem.Clone()
	}
	return MapType(rowT).WithSensitivity(MaxSensitivity(args[0].Sensitivity, rowT.Sensitivity)), nil
}

func evalRange(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValInt || args[1].Kind != ValInt {
		return NullValue(), fmt.Errorf("range(): expects int arguments")
	}
	start, end := args[0].Int, args[1].Int
	step := int64(1)
	if len(args) == 3 {
		if args[2].Kind != ValInt {
			return NullValue(), fmt.Errorf("range(): step must be int")
		}
		step = args[2].Int
	}
	if step == 0 {
		return NullValue(), fmt.Errorf("range(): step cannot be 0")
	}
	var out []Value
	for i := start; (step > 0 && i < end) || (step < 0 && i > end); i += step {
		if len(out) >= maxRangeItems {
			return NullValue(), fmt.Errorf("range(): exceeds maximum %d items", maxRangeItems)
		}
		out = append(out, IntValue(i))
	}
	res := ListValue(out)
	if ctx != nil && ctx.budget != nil {
		if err := ctx.budget.ChargeStep(int64(len(out))); err != nil {
			return NullValue(), err
		}
		if err := ctx.budget.ChargeMemory(res.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return res, nil
}

func evalDateRange(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString || args[2].Kind != ValString {
		return NullValue(), fmt.Errorf("date_range(): expects (string, string, string)")
	}
	startT, err := parseDeterministicUTC(args[0].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_range(): start: %w", err)
	}
	endT, err := parseDeterministicUTC(args[1].Str)
	if err != nil {
		return NullValue(), fmt.Errorf("date_range(): end: %w", err)
	}
	unit := strings.ToLower(strings.TrimSpace(args[2].Str))
	cur, endTrunc, maxN, layout, stepFn, err := dateRangeSpec(startT, endT, unit)
	if err != nil {
		return NullValue(), err
	}
	var out []Value
	for !cur.After(endTrunc) {
		if len(out) >= maxN {
			return NullValue(), fmt.Errorf("date_range(): exceeds maximum %d %s buckets", maxN, unit)
		}
		out = append(out, StringValue(cur.Format(layout)))
		cur = stepFn(cur)
	}
	res := ListValue(out)
	if ctx != nil && ctx.budget != nil {
		if err := ctx.budget.ChargeStep(int64(len(out))); err != nil {
			return NullValue(), err
		}
		if err := ctx.budget.ChargeMemory(res.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return res, nil
}

func dateRangeSpec(startT, endT time.Time, unit string) (time.Time, time.Time, int, string, func(time.Time) time.Time, error) {
	switch unit {
	case "hour", "hours":
		s := time.Date(startT.Year(), startT.Month(), startT.Day(), startT.Hour(), 0, 0, 0, time.UTC)
		e := time.Date(endT.Year(), endT.Month(), endT.Day(), endT.Hour(), 0, 0, 0, time.UTC)
		return s, e, maxDateRangeHours, time.RFC3339, func(t time.Time) time.Time { return t.Add(time.Hour) }, nil
	case "day", "days":
		s := time.Date(startT.Year(), startT.Month(), startT.Day(), 0, 0, 0, 0, time.UTC)
		e := time.Date(endT.Year(), endT.Month(), endT.Day(), 0, 0, 0, 0, time.UTC)
		return s, e, maxDateRangeDays, "2006-01-02", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }, nil
	case "month", "months":
		s := time.Date(startT.Year(), startT.Month(), 1, 0, 0, 0, 0, time.UTC)
		e := time.Date(endT.Year(), endT.Month(), 1, 0, 0, 0, 0, time.UTC)
		return s, e, maxDateRangeMonths, "2006-01", func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }, nil
	case "year", "years":
		s := time.Date(startT.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		e := time.Date(endT.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		return s, e, maxDateRangeYears, "2006", func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }, nil
	default:
		return time.Time{}, time.Time{}, 0, "", nil, fmt.Errorf("date_range(): unsupported unit %q (expected hour, day, month, or year)", unit)
	}
}

func evalPercentile(ctx *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("percentile(): expects list")
	}
	pDec, ok := args[1].AsDecimal()
	if !ok {
		return NullValue(), fmt.Errorf("percentile(): p must be int or decimal")
	}
	if pDec.Cmp(DecimalFromInt(0)) < 0 || pDec.Cmp(DecimalFromInt(100)) > 0 {
		return NullValue(), fmt.Errorf("percentile(): p must be between 0 and 100, got %s", pDec.String())
	}
	items := args[0].List
	if len(items) == 0 {
		return NullValue(), nil
	}
	nums := make([]Decimal, len(items))
	for i, it := range items {
		d, ok := it.AsDecimal()
		if !ok {
			return NullValue(), fmt.Errorf("percentile(): element %d is not numeric (%s)", i, it.Kind)
		}
		nums[i] = d
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i].Cmp(nums[j]) < 0 })
	if len(nums) == 1 {
		return DecimalValue(nums[0]), nil
	}
	divScale := int32(6)
	rounding := RoundHalfUp
	if ctx != nil && ctx.divScale > 0 {
		divScale = ctx.divScale
		rounding = ctx.rounding
	}
	// R-7 linear interpolation: rank = (p / 100) * (n - 1)
	rankDec, err := pDec.Mul(DecimalFromInt(int64(len(nums)-1))).Div(DecimalFromInt(100), divScale, rounding)
	if err != nil {
		return NullValue(), err
	}
	loVal, err := evalFloorCeil(DecimalValue(rankDec), true)
	if err != nil {
		return NullValue(), err
	}
	loIdx := int(loVal.Int)
	if loIdx >= len(nums)-1 {
		return DecimalValue(nums[len(nums)-1]), nil
	}
	frac := rankDec.Sub(DecimalFromInt(loVal.Int))
	diff := nums[loIdx+1].Sub(nums[loIdx])
	return DecimalValue(nums[loIdx].Add(diff.Mul(frac))), nil
}

func evalEntries(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValMap {
		return NullValue(), fmt.Errorf("entries(): expects object or map, got %s", args[0].Kind)
	}
	ks := sortedMapKeys(args[0].Map)
	out := make([]Value, len(ks))
	for i, k := range ks {
		out[i] = MapValue(map[string]Value{
			"key":   StringValue(k),
			"value": args[0].Map[k].Clone(),
		})
	}
	return ListValue(out), nil
}

func evalFromEntries(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList {
		return NullValue(), fmt.Errorf("from_entries(): expects list, got %s", args[0].Kind)
	}
	m := make(map[string]Value, len(args[0].List))
	for i, item := range args[0].List {
		if item.Kind != ValMap {
			return NullValue(), fmt.Errorf("from_entries(): element %d must be object", i)
		}
		kv, okK := item.Map["key"]
		vv, okV := item.Map["value"]
		if !okK || !okV || kv.Kind != ValString {
			return NullValue(), fmt.Errorf("from_entries(): element %d must have string 'key' and 'value'", i)
		}
		m[kv.Str] = vv.Clone()
	}
	return MapValue(m), nil
}

func evalIndexBy(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValList || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("index_by(): expects (list, string)")
	}
	path := strings.Split(args[1].Str, ".")
	m := make(map[string]Value, len(args[0].List))
	for _, row := range args[0].List {
		kv := getFieldPath(row, path)
		if kv.IsNull() {
			continue
		}
		var keyStr string
		switch kv.Kind {
		case ValString:
			keyStr = kv.Str
		case ValInt:
			keyStr = fmt.Sprintf("%d", kv.Int)
		case ValDecimal:
			keyStr = kv.Dec.String()
		case ValBool:
			if kv.Bool {
				keyStr = "true"
			} else {
				keyStr = "false"
			}
		default:
			keyStr = kv.KeyString()
		}
		m[keyStr] = row.Clone()
	}
	return MapValue(m), nil
}
