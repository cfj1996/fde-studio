package flowlang

import "fmt"

func execSkip(env *evalEnv, rows []Value, c *SkipClause) ([]Value, error) {
	v, err := env.eval(c.Count)
	if err != nil {
		return nil, err
	}
	if v.Kind != ValInt {
		return nil, fmt.Errorf("flowlang: skip count must be int, got %s", v.Kind)
	}
	n := int(v.Int)
	if n <= 0 {
		return rows, nil
	}
	if n >= len(rows) {
		return []Value{}, nil
	}
	return rows[n:], nil
}

func execGroupBy(env *evalEnv, rows []Value, c *GroupByClause) ([]Value, error) {
	keys := groupByKeyPaths(c)
	if len(keys) == 0 {
		return nil, fmt.Errorf("flowlang: group_by requires at least one key field path")
	}
	keyNames := make([]string, len(keys))
	for i, kp := range keys {
		keyNames[i] = kp[len(kp)-1]
	}
	type groupBucket struct {
		keyVals []Value
		items   []Value
	}
	order := make([]string, 0)
	buckets := make(map[string]*groupBucket)
	for _, r := range rows {
		if env.budget != nil {
			if err := env.budget.ChargeStep(1); err != nil {
				return nil, err
			}
		}
		kvs := make([]Value, len(keys))
		var ks string
		for i, kp := range keys {
			kv := getFieldPath(r, kp)
			kvs[i] = kv
			if i > 0 {
				ks += "\x00"
			}
			ks += kv.KeyString()
		}
		b, exists := buckets[ks]
		if !exists {
			clonedKVs := make([]Value, len(kvs))
			for i, kv := range kvs {
				clonedKVs[i] = kv.Clone()
			}
			b = &groupBucket{keyVals: clonedKVs}
			buckets[ks] = b
			order = append(order, ks)
		}
		b.items = append(b.items, r)
	}

	out := make([]Value, 0, len(order))
	for _, ks := range order {
		if env.ctx != nil && env.ctx.Err() != nil {
			return nil, env.ctx.Err()
		}
		b := buckets[ks]
		grpEnv := env.withGroupKeys(keyNames, b.keyVals, ListValue(b.items))
		rowMap := make(map[string]Value, len(c.Fields.Fields)+len(keyNames))
		for i, kn := range keyNames {
			rowMap[kn] = b.keyVals[i].Clone()
		}
		for _, f := range c.Fields.Fields {
			val, err := grpEnv.eval(f.Val)
			if err != nil {
				return nil, err
			}
			rowMap[f.Key] = val
		}
		out = append(out, MapValue(rowMap))
	}
	return out, nil
}

func (e *evalEnv) withGroupKeys(keyNames []string, keyVals []Value, groupVal Value) *evalEnv {
	cp := *e
	cp.row = nil
	locals := make(map[string]Value, len(e.locals)+len(keyNames)+2)
	for k, v := range e.locals {
		locals[k] = v
	}
	if len(keyVals) > 0 {
		locals["key"] = keyVals[0]
	}
	for i, kn := range keyNames {
		locals[kn] = keyVals[i]
	}
	locals["group"] = groupVal
	cp.locals = locals
	return &cp
}

type windowAccum struct {
	sumInt  int64
	sumDec  Decimal
	useDec  bool
	count   int64
	ring    []Decimal
	ringSum Decimal
}

type windowState struct {
	accum map[*CallExpr]*windowAccum
}

func execWindow(env *evalEnv, rows []Value, c *WindowClause) ([]Value, error) {
	ws := &windowState{accum: make(map[*CallExpr]*windowAccum)}
	out := make([]Value, len(rows))
	for i, r := range rows {
		if env.ctx != nil && env.ctx.Err() != nil {
			return nil, env.ctx.Err()
		}
		if env.budget != nil {
			if err := env.budget.ChargeStep(1); err != nil {
				return nil, err
			}
		}
		prevVal := NullValue()
		if i > 0 {
			prevVal = rows[i-1]
		}
		wEnv := env.withWindow(r, i, prevVal, ws)
		cloned := r.Clone()
		if cloned.Kind != ValMap {
			cloned = MapValue(map[string]Value{})
		}
		for _, f := range c.Fields.Fields {
			val, err := wEnv.eval(f.Val)
			if err != nil {
				return nil, err
			}
			cloned.Map[f.Key] = val
		}
		out[i] = cloned
	}
	return out, nil
}

func (e *evalEnv) withWindow(row Value, idx int, prev Value, ws *windowState) *evalEnv {
	cp := *e
	r := row
	cp.row = &r
	cp.win = ws
	locals := make(map[string]Value, len(e.locals)+2)
	for k, v := range e.locals {
		locals[k] = v
	}
	locals["row_index"] = IntValue(int64(idx))
	locals["prev"] = prev
	cp.locals = locals
	return &cp
}

func (e *evalEnv) evalWindowFunc(c *CallExpr, args []Value) (Value, error) {
	if e.win == nil {
		return NullValue(), fmt.Errorf("flowlang: %s() is only valid inside a window clause", c.Name)
	}
	acc, ok := e.win.accum[c]
	if !ok {
		acc = &windowAccum{sumDec: DecimalFromInt(0), ringSum: DecimalFromInt(0)}
		e.win.accum[c] = acc
	}
	divScale := e.divScale
	if divScale <= 0 {
		divScale = 6
	}
	switch c.Name {
	case "running_sum":
		if len(args) != 1 {
			return NullValue(), fmt.Errorf("running_sum(): expects 1 argument")
		}
		if args[0].Kind == ValInt && !acc.useDec {
			acc.sumInt += args[0].Int
			return IntValue(acc.sumInt), nil
		}
		d, ok := args[0].AsDecimal()
		if !ok {
			return NullValue(), fmt.Errorf("running_sum(): expects int or decimal, got %s", args[0].Kind)
		}
		if !acc.useDec {
			acc.sumDec = DecimalFromInt(acc.sumInt)
			acc.useDec = true
		}
		acc.sumDec = acc.sumDec.Add(d)
		return DecimalValue(acc.sumDec), nil
	case "running_avg":
		if len(args) != 1 {
			return NullValue(), fmt.Errorf("running_avg(): expects 1 argument")
		}
		d, ok := args[0].AsDecimal()
		if !ok {
			return NullValue(), fmt.Errorf("running_avg(): expects int or decimal, got %s", args[0].Kind)
		}
		acc.sumDec = acc.sumDec.Add(d)
		acc.count++
		q, err := acc.sumDec.Div(DecimalFromInt(acc.count), divScale, e.rounding)
		if err != nil {
			return NullValue(), err
		}
		return DecimalValue(q), nil
	case "moving_avg":
		if len(args) != 2 {
			return NullValue(), fmt.Errorf("moving_avg(): expects (number, int)")
		}
		d, ok := args[0].AsDecimal()
		if !ok || args[1].Kind != ValInt {
			return NullValue(), fmt.Errorf("moving_avg(): expects (int|decimal, int)")
		}
		w := int(args[1].Int)
		if w < 1 || w > 365 {
			return NullValue(), fmt.Errorf("moving_avg(): window size must be 1..365, got %d", w)
		}
		acc.ring = append(acc.ring, d)
		acc.ringSum = acc.ringSum.Add(d)
		if len(acc.ring) > w {
			acc.ringSum = acc.ringSum.Sub(acc.ring[0])
			acc.ring = acc.ring[1:]
		}
		q, err := acc.ringSum.Div(DecimalFromInt(int64(len(acc.ring))), divScale, e.rounding)
		if err != nil {
			return NullValue(), err
		}
		return DecimalValue(q), nil
	default:
		return NullValue(), fmt.Errorf("flowlang: unknown window function %q", c.Name)
	}
}

func execFlatten(env *evalEnv, rows []Value, c *FlattenClause) ([]Value, error) {
	out := make([]Value, 0, len(rows))
	for _, r := range rows {
		if env.ctx != nil && env.ctx.Err() != nil {
			return nil, env.ctx.Err()
		}
		if r.Kind != ValMap {
			return nil, fmt.Errorf("flowlang: flatten requires object rows, got %s", r.Kind)
		}
		lv := getFieldPath(r, c.FieldPath)
		if lv.IsNull() {
			continue
		}
		if lv.Kind != ValList {
			return nil, fmt.Errorf("flowlang: flatten field must be list, got %s", lv.Kind)
		}
		if env.budget != nil {
			if err := env.budget.CheckAttachFanout(len(lv.List)); err != nil {
				return nil, err
			}
		}
		for _, elem := range lv.List {
			if env.budget != nil {
				if err := env.budget.ChargeStep(1); err != nil {
					return nil, err
				}
			}
			cloned := r.Clone()
			cloned.Map[c.Alias] = elem.Clone()
			out = append(out, cloned)
			if env.budget != nil {
				if err := env.budget.CheckRowCount(len(out)); err != nil {
					return nil, err
				}
			}
		}
	}
	return out, nil
}
