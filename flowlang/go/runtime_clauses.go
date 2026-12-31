package flowlang

import (
	"fmt"
	"sort"
)

func execClauses(env *evalEnv, rows []Value, clauses []Clause) ([]Value, error) {
	cur := make([]Value, len(rows))
	for i, r := range rows {
		cur[i] = r.Clone()
	}
	if env.budget != nil {
		if err := env.budget.CheckRowCount(len(cur)); err != nil {
			return nil, err
		}
	}
	for _, cl := range clauses {
		if env.ctx != nil {
			if err := env.ctx.Err(); err != nil {
				return nil, err
			}
		}
		var err error
		switch c := cl.(type) {
		case *WhereClause:
			cur, err = execWhere(env, cur, c)
		case *AttachClause:
			cur, err = execAttach(env, cur, c)
		case *DeriveClause:
			cur, err = execDerive(env, cur, c)
		case *SelectClause:
			cur, err = execSelect(env, cur, c)
		case *OmitClause:
			cur, err = execOmit(cur, c)
		case *DistinctClause:
			cur, err = execDistinct(cur, c)
		case *SortClause:
			cur, err = execSort(env, cur, c)
		case *TakeClause:
			cur, err = execTake(env, cur, c)
		case *SkipClause:
			cur, err = execSkip(env, cur, c)
		case *GroupByClause:
			cur, err = execGroupBy(env, cur, c)
		case *FlattenClause:
			cur, err = execFlatten(env, cur, c)
		case *WindowClause:
			cur, err = execWindow(env, cur, c)
		default:
			return nil, fmt.Errorf("flowlang: unsupported clause %T", cl)
		}
		if err != nil {
			return nil, err
		}
		if env.budget != nil {
			if err := env.budget.CheckRowCount(len(cur)); err != nil {
				return nil, err
			}
		}
	}
	return cur, nil
}

func execWhere(env *evalEnv, rows []Value, c *WhereClause) ([]Value, error) {
	out := make([]Value, 0, len(rows))
	for _, r := range rows {
		v, err := env.withRow(r).eval(c.Cond)
		if err != nil {
			return nil, err
		}
		if v.Kind != ValBool {
			return nil, fmt.Errorf("flowlang: where condition must evaluate to bool, got %s", v.Kind)
		}
		if v.Bool {
			out = append(out, r)
		}
	}
	return out, nil
}

func extractRowsFromGlobal(val Value) ([]Value, error) {
	if val.IsNull() {
		return nil, nil
	}
	if val.Kind == ValList {
		return val.List, nil
	}
	if val.Kind == ValMap {
		if items, ok := val.Map["items"]; ok && items.Kind == ValList {
			return items.List, nil
		}
	}
	return nil, fmt.Errorf("flowlang: attach target must be list or paginated fetch, got %s", val.Kind)
}

func execAttach(env *evalEnv, rows []Value, c *AttachClause) ([]Value, error) {
	targetVal, ok := env.globals[c.Target]
	if !ok {
		return nil, fmt.Errorf("flowlang: attach target %q not found", c.Target)
	}
	rightRows, err := extractRowsFromGlobal(targetVal)
	if err != nil {
		return nil, err
	}
	if c.Many {
		return execAttachMany(env, rows, rightRows, c)
	}
	return execAttachOne(env, rows, rightRows, c)
}

func execAttachOne(env *evalEnv, rows, rightRows []Value, c *AttachClause) ([]Value, error) {
	index := make(map[string]Value, len(rightRows))
	for _, rr := range rightRows {
		kv := getFieldPath(rr, c.RightKey)
		if kv.IsNull() {
			continue
		}
		ks := kv.KeyString()
		if _, dup := index[ks]; dup {
			return nil, fmt.Errorf("flowlang: duplicate right key %q in 1:1 attach %q (use attach_many for 1:N)", ks, c.Target)
		}
		index[ks] = rr
	}
	for i := range rows {
		if rows[i].Kind != ValMap {
			return nil, fmt.Errorf("flowlang: attach requires object rows, got %s", rows[i].Kind)
		}
		lk := getFieldPath(rows[i], c.LeftKey)
		if lk.IsNull() {
			rows[i].Map[c.Alias] = NullValue()
			continue
		}
		if matched, found := index[lk.KeyString()]; found {
			cloned := matched.Clone()
			if env.budget != nil {
				if err := env.budget.ChargeMemory(cloned.EstimateBytes()); err != nil {
					return nil, err
				}
			}
			rows[i].Map[c.Alias] = cloned
		} else {
			rows[i].Map[c.Alias] = NullValue()
		}
	}
	return rows, nil
}

func execAttachMany(env *evalEnv, rows, rightRows []Value, c *AttachClause) ([]Value, error) {
	index := make(map[string][]Value, len(rightRows))
	for _, rr := range rightRows {
		kv := getFieldPath(rr, c.RightKey)
		if kv.IsNull() {
			continue
		}
		ks := kv.KeyString()
		index[ks] = append(index[ks], rr)
	}
	for i := range rows {
		if rows[i].Kind != ValMap {
			return nil, fmt.Errorf("flowlang: attach_many requires object rows, got %s", rows[i].Kind)
		}
		lk := getFieldPath(rows[i], c.LeftKey)
		var matched []Value
		if !lk.IsNull() {
			matched = index[lk.KeyString()]
		}
		if env.budget != nil {
			if err := env.budget.CheckAttachFanout(len(matched)); err != nil {
				return nil, err
			}
		}
		listCopy := make([]Value, len(matched))
		for j, m := range matched {
			listCopy[j] = m.Clone()
		}
		lv := ListValue(listCopy)
		if env.budget != nil {
			if err := env.budget.ChargeMemory(lv.EstimateBytes()); err != nil {
				return nil, err
			}
		}
		rows[i].Map[c.Alias] = lv
	}
	return rows, nil
}

func execDerive(env *evalEnv, rows []Value, c *DeriveClause) ([]Value, error) {
	for i := range rows {
		if rows[i].Kind != ValMap {
			return nil, fmt.Errorf("flowlang: derive requires object rows, got %s", rows[i].Kind)
		}
		rowEnv := env.withRow(rows[i])
		for _, f := range c.Fields.Fields {
			v, err := rowEnv.eval(f.Val)
			if err != nil {
				return nil, err
			}
			rows[i].Map[f.Key] = v
		}
	}
	return rows, nil
}

func execSelect(env *evalEnv, rows []Value, c *SelectClause) ([]Value, error) {
	out := make([]Value, len(rows))
	for i := range rows {
		rowEnv := env.withRow(rows[i])
		m := make(map[string]Value, len(c.Fields.Fields))
		for _, f := range c.Fields.Fields {
			v, err := rowEnv.eval(f.Val)
			if err != nil {
				return nil, err
			}
			m[f.Key] = v
		}
		mv := MapValue(m)
		if env.budget != nil {
			if err := env.budget.ChargeMemory(mv.EstimateBytes()); err != nil {
				return nil, err
			}
		}
		out[i] = mv
	}
	return out, nil
}

func execOmit(rows []Value, c *OmitClause) ([]Value, error) {
	for i := range rows {
		for _, p := range c.Paths {
			deleteFieldPath(rows[i], p)
		}
	}
	return rows, nil
}

func execDistinct(rows []Value, c *DistinctClause) ([]Value, error) {
	seen := make(map[string]bool, len(rows))
	out := make([]Value, 0, len(rows))
	for _, r := range rows {
		var keyVal Value
		if len(c.ByPath) > 0 {
			keyVal = getFieldPath(r, c.ByPath)
		} else {
			keyVal = r
		}
		ks := keyVal.KeyString()
		if seen[ks] {
			continue
		}
		seen[ks] = true
		out = append(out, r)
	}
	return out, nil
}

func execSort(env *evalEnv, rows []Value, c *SortClause) ([]Value, error) {
	type keyedRow struct {
		row  Value
		keys []Value
	}
	kr := make([]keyedRow, len(rows))
	for i, r := range rows {
		rowEnv := env.withRow(r)
		ks := make([]Value, len(c.Items))
		for j, it := range c.Items {
			v, err := rowEnv.eval(it.Expr)
			if err != nil {
				return nil, err
			}
			ks[j] = v
		}
		kr[i] = keyedRow{row: r, keys: ks}
	}
	sort.SliceStable(kr, func(i, j int) bool {
		for idx, it := range c.Items {
			cmp := compareSortValues(kr[i].keys[idx], kr[j].keys[idx])
			if cmp == 0 {
				continue
			}
			if it.Desc {
				return cmp > 0
			}
			return cmp < 0
		}
		return false
	})
	out := make([]Value, len(kr))
	for i, item := range kr {
		out[i] = item.row
	}
	return out, nil
}

func compareSortValues(a, b Value) int {
	if a.IsNull() && b.IsNull() {
		return 0
	}
	if a.IsNull() {
		return -1
	}
	if b.IsNull() {
		return 1
	}
	if da, okA := a.AsDecimal(); okA {
		if db, okB := b.AsDecimal(); okB {
			return da.Cmp(db)
		}
	}
	if a.Kind == ValString && b.Kind == ValString {
		switch {
		case a.Str < b.Str:
			return -1
		case a.Str > b.Str:
			return 1
		default:
			return 0
		}
	}
	if a.Kind == ValBool && b.Kind == ValBool {
		if a.Bool == b.Bool {
			return 0
		}
		if !a.Bool {
			return -1
		}
		return 1
	}
	return 0
}

func execTake(env *evalEnv, rows []Value, c *TakeClause) ([]Value, error) {
	v, err := env.eval(c.Count)
	if err != nil {
		return nil, err
	}
	if v.Kind != ValInt || v.Int < 0 {
		return nil, fmt.Errorf("flowlang: take expects non-negative int, got %+v", v)
	}
	n := int(v.Int)
	if n >= len(rows) {
		return rows, nil
	}
	return rows[:n], nil
}

func getFieldPath(v Value, path []string) Value {
	cur := v
	for _, seg := range path {
		if cur.Kind != ValMap {
			return NullValue()
		}
		next, ok := cur.Map[seg]
		if !ok {
			return NullValue()
		}
		cur = next
	}
	return cur
}

func deleteFieldPath(v Value, path []string) {
	if len(path) == 0 || v.Kind != ValMap {
		return
	}
	if len(path) == 1 {
		delete(v.Map, path[0])
		return
	}
	child, ok := v.Map[path[0]]
	if !ok || child.IsNull() {
		return
	}
	deleteFieldPath(child, path[1:])
}
