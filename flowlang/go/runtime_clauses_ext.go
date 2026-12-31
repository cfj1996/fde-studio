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
	if len(c.KeyPath) == 0 {
		return nil, fmt.Errorf("flowlang: group_by requires a key field path")
	}
	keyName := c.KeyPath[len(c.KeyPath)-1]
	type groupBucket struct {
		keyVal Value
		items  []Value
	}
	order := make([]string, 0)
	buckets := make(map[string]*groupBucket)
	for _, r := range rows {
		if env.budget != nil {
			if err := env.budget.ChargeStep(1); err != nil {
				return nil, err
			}
		}
		kv := getFieldPath(r, c.KeyPath)
		ks := kv.KeyString()
		b, exists := buckets[ks]
		if !exists {
			b = &groupBucket{keyVal: kv.Clone()}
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
		grpEnv := env.withGroup(b.keyVal, ListValue(b.items))
		rowMap := make(map[string]Value, len(c.Fields.Fields)+1)
		rowMap[keyName] = b.keyVal.Clone()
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

func (e *evalEnv) withGroup(keyVal, groupVal Value) *evalEnv {
	cp := *e
	cp.row = nil
	locals := make(map[string]Value, len(e.locals)+2)
	for k, v := range e.locals {
		locals[k] = v
	}
	locals["key"] = keyVal
	locals["group"] = groupVal
	cp.locals = locals
	return &cp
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
