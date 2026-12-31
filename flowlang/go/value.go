package flowlang

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// ValueKind identifies the runtime kind of a FlowLang Value.
type ValueKind string

const (
	ValNull    ValueKind = "null"
	ValBool    ValueKind = "bool"
	ValInt     ValueKind = "int"
	ValDecimal ValueKind = "decimal"
	ValString  ValueKind = "string"
	ValList    ValueKind = "list"
	ValMap     ValueKind = "map"
)

// Value is the unified runtime value representation preserving exact int64 and Decimal.
type Value struct {
	Kind ValueKind
	Bool bool
	Int  int64
	Dec  Decimal
	Str  string
	List []Value
	Map  map[string]Value
}

func NullValue() Value                 { return Value{Kind: ValNull} }
func BoolValue(b bool) Value           { return Value{Kind: ValBool, Bool: b} }
func IntValue(n int64) Value           { return Value{Kind: ValInt, Int: n} }
func DecimalValue(d Decimal) Value     { return Value{Kind: ValDecimal, Dec: d} }
func StringValue(s string) Value       { return Value{Kind: ValString, Str: s} }
func ListValue(items []Value) Value    { return Value{Kind: ValList, List: items} }
func MapValue(m map[string]Value) Value { return Value{Kind: ValMap, Map: m} }

// IsNull reports whether v is null (or zero Value).
func (v Value) IsNull() bool { return v.Kind == "" || v.Kind == ValNull }

// AsDecimal promotes an int64 or decimal Value into a Decimal.
func (v Value) AsDecimal() (Decimal, bool) {
	switch v.Kind {
	case ValDecimal:
		return v.Dec, true
	case ValInt:
		return DecimalFromInt(v.Int), true
	default:
		return Decimal{}, false
	}
}

// Equal performs deterministic structural equality (supporting exact int == decimal).
func (v Value) Equal(o Value) bool {
	if v.IsNull() && o.IsNull() {
		return true
	}
	if (v.Kind == ValInt || v.Kind == ValDecimal) && (o.Kind == ValInt || o.Kind == ValDecimal) {
		da, _ := v.AsDecimal()
		db, _ := o.AsDecimal()
		return da.Cmp(db) == 0
	}
	if v.Kind != o.Kind {
		return false
	}
	switch v.Kind {
	case ValBool:
		return v.Bool == o.Bool
	case ValString:
		return v.Str == o.Str
	case ValList:
		if len(v.List) != len(o.List) {
			return false
		}
		for i := range v.List {
			if !v.List[i].Equal(o.List[i]) {
				return false
			}
		}
		return true
	case ValMap:
		if len(v.Map) != len(o.Map) {
			return false
		}
		for k, val := range v.Map {
			ov, ok := o.Map[k]
			if !ok || !val.Equal(ov) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// KeyString produces a deterministic hash-join / distinct key representation.
func (v Value) KeyString() string {
	switch v.Kind {
	case "", ValNull:
		return "null:"
	case ValBool:
		if v.Bool {
			return "bool:true"
		}
		return "bool:false"
	case ValInt:
		return "num:" + DecimalFromInt(v.Int).CanonicalString()
	case ValDecimal:
		return "num:" + v.Dec.CanonicalString()
	case ValString:
		return "str:" + v.Str
	default:
		b, _ := v.MarshalWireJSON()
		return "json:" + string(b)
	}
}

// EstimateBytes estimates heap footprint of v for ExecutionBudget accounting.
func (v Value) EstimateBytes() int64 {
	const base = 32
	switch v.Kind {
	case ValString:
		return base + int64(len(v.Str))
	case ValDecimal:
		return base + 64
	case ValList:
		total := int64(base + len(v.List)*32)
		for _, item := range v.List {
			total += item.EstimateBytes()
		}
		return total
	case ValMap:
		total := int64(base + len(v.Map)*48)
		for k, val := range v.Map {
			total += int64(len(k)) + val.EstimateBytes()
		}
		return total
	default:
		return base
	}
}

const (
	maxFromGoDepth = 64
	maxFromGoElems = 100000
)

// FromGo converts native Go values (including json.Number and Decimal) to Value losslessly,
// enforcing nesting depth, element count, and reference cycle bounds.
func FromGo(raw any) (Value, error) {
	elems := 0
	return fromGoBounded(raw, 0, &elems, make(map[uintptr]bool))
}

func fromGoBounded(raw any, depth int, elems *int, active map[uintptr]bool) (Value, error) {
	if depth > maxFromGoDepth {
		return NullValue(), fmt.Errorf("flowlang: value nesting depth exceeds limit %d", maxFromGoDepth)
	}
	*elems++
	if *elems > maxFromGoElems {
		return NullValue(), fmt.Errorf("flowlang: value element count exceeds limit %d", maxFromGoElems)
	}
	if raw == nil {
		return NullValue(), nil
	}
	switch v := raw.(type) {
	case Value:
		return v, nil
	case bool:
		return BoolValue(v), nil
	case int:
		return IntValue(int64(v)), nil
	case int32:
		return IntValue(int64(v)), nil
	case int64:
		return IntValue(v), nil
	case uint64:
		return IntValue(int64(v)), nil
	case Decimal:
		return DecimalValue(v), nil
	case *Decimal:
		if v == nil {
			return NullValue(), nil
		}
		return DecimalValue(*v), nil
	case json.Number:
		return fromJSONNumber(v.String())
	case float64:
		d, err := ParseDecimal(strconv.FormatFloat(v, 'f', -1, 64))
		if err != nil {
			return NullValue(), err
		}
		return DecimalValue(d), nil
	case string:
		return StringValue(v), nil
	case []byte:
		return StringValue(string(v)), nil
	case []string:
		items := make([]Value, len(v))
		for i, s := range v {
			items[i] = StringValue(s)
		}
		return ListValue(items), nil
	case []int64:
		items := make([]Value, len(v))
		for i, n := range v {
			items[i] = IntValue(n)
		}
		return ListValue(items), nil
	case []int:
		items := make([]Value, len(v))
		for i, n := range v {
			items[i] = IntValue(int64(n))
		}
		return ListValue(items), nil
	case []Value:
		cp := make([]Value, len(v))
		copy(cp, v)
		return ListValue(cp), nil
	case []any:
		return fromGoAnySlice(v, depth, elems, active)
	case []map[string]any:
		items := make([]Value, len(v))
		for i, elem := range v {
			cv, err := fromGoAnyMap(elem, depth+1, elems, active)
			if err != nil {
				return NullValue(), err
			}
			items[i] = cv
		}
		return ListValue(items), nil
	case map[string]Value:
		m := make(map[string]Value, len(v))
		for k, val := range v {
			m[k] = val
		}
		return MapValue(m), nil
	case map[string]any:
		return fromGoAnyMap(v, depth, elems, active)
	default:
		return NullValue(), fmt.Errorf("flowlang: unsupported Go value type %T", raw)
	}
}

func fromGoAnySlice(v []any, depth int, elems *int, active map[uintptr]bool) (Value, error) {
	if len(v) > 0 {
		ptr := reflect.ValueOf(v).Pointer()
		if active[ptr] {
			return NullValue(), fmt.Errorf("flowlang: reference cycle detected in slice")
		}
		active[ptr] = true
		defer delete(active, ptr)
	}
	items := make([]Value, len(v))
	for i, elem := range v {
		cv, err := fromGoBounded(elem, depth+1, elems, active)
		if err != nil {
			return NullValue(), err
		}
		items[i] = cv
	}
	return ListValue(items), nil
}

func fromGoAnyMap(v map[string]any, depth int, elems *int, active map[uintptr]bool) (Value, error) {
	if v == nil {
		return NullValue(), nil
	}
	ptr := reflect.ValueOf(v).Pointer()
	if ptr != 0 {
		if active[ptr] {
			return NullValue(), fmt.Errorf("flowlang: reference cycle detected in map")
		}
		active[ptr] = true
		defer delete(active, ptr)
	}
	if len(v) == 1 {
		if decStr, ok := v["$dec"].(string); ok {
			d, err := ParseDecimal(decStr)
			if err != nil {
				return NullValue(), err
			}
			return DecimalValue(d), nil
		}
	}
	m := make(map[string]Value, len(v))
	for k, elem := range v {
		cv, err := fromGoBounded(elem, depth+1, elems, active)
		if err != nil {
			return NullValue(), err
		}
		m[k] = cv
	}
	return MapValue(m), nil
}

func fromJSONNumber(s string) (Value, error) {
	if !strings.ContainsAny(s, ".eE") {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return IntValue(n), nil
		}
	}
	d, err := ParseDecimal(s)
	if err != nil {
		return NullValue(), err
	}
	return DecimalValue(d), nil
}

// DecodeJSONValue decodes JSON bytes using UseNumber() to preserve 64-bit ints and decimals losslessly.
func DecodeJSONValue(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return NullValue(), err
	}
	return FromGo(raw)
}

// ToWireAny converts Value into cross-language wire representation where Decimals are {"$dec":"..."}.
func (v Value) ToWireAny() any {
	switch v.Kind {
	case "", ValNull:
		return nil
	case ValBool:
		return v.Bool
	case ValInt:
		return v.Int
	case ValDecimal:
		return map[string]any{"$dec": v.Dec.String()}
	case ValString:
		return v.Str
	case ValList:
		out := make([]any, len(v.List))
		for i, item := range v.List {
			out[i] = item.ToWireAny()
		}
		return out
	case ValMap:
		out := make(map[string]any, len(v.Map))
		for k, val := range v.Map {
			out[k] = val.ToWireAny()
		}
		return out
	default:
		return nil
	}
}

// MarshalWireJSON serializes v to cross-language wire JSON (Decimals encoded as {"$dec":"..."}).
func (v Value) MarshalWireJSON() ([]byte, error) {
	return json.Marshal(v.ToWireAny())
}

// Clone deep-copies a Value so row mutations in clauses never alias upstream fetch data.
func (v Value) Clone() Value {
	switch v.Kind {
	case ValList:
		out := make([]Value, len(v.List))
		for i, item := range v.List {
			out[i] = item.Clone()
		}
		return ListValue(out)
	case ValMap:
		out := make(map[string]Value, len(v.Map))
		for k, val := range v.Map {
			out[k] = val.Clone()
		}
		return MapValue(out)
	default:
		return v
	}
}
