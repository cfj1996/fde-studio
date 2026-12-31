package flowlang

import "fmt"

// inferHasExpr statically validates has(a.b.c) presence tests (returns bool, never fails nullable deref).
func (fc *flowChecker) inferHasExpr(h *HasExpr, scope *exprScope) *Type {
	if h == nil || h.Target == nil {
		return BoolType()
	}
	root, fields := splitHasPath(h.Target)
	if len(fields) == 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, h.Span, "has() requires a field selection path such as has(obj.field)", ""))
		return BoolType()
	}
	rt := fc.inferExpr(root, scope)
	return BoolType().WithSensitivity(rt.Sensitivity)
}

// inferListCompExpr statically checks bounded pure list comprehensions: .all/.exists/.filter/.map.
func (fc *flowChecker) inferListCompExpr(lc *ListCompExpr, scope *exprScope) *Type {
	listT := fc.inferExpr(lc.List, scope)
	if listT.Nullable && listT.Kind != KindAny {
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableDeref, lc.Span, fmt.Sprintf("cannot call .%s() on nullable %s", lc.Op, listT.String()), "use '?? []' before comprehension"))
	}
	elemT := AnyType()
	if listT.Kind == KindList && listT.Elem != nil {
		elemT = listT.Elem.Clone().WithSensitivity(MaxSensitivity(listT.Sensitivity, listT.Elem.Sensitivity))
	} else if listT.Kind != KindAny && listT.Kind != KindList {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, lc.Span, fmt.Sprintf(".%s() requires list receiver, got %s", lc.Op, listT.String()), ""))
	}
	innerScope := newExprScope(scope.vars, scope.row, scope.narrowed)
	innerScope.vars[lc.Var] = elemT
	bodyT := fc.inferExpr(lc.Body, innerScope)
	sens := MaxSensitivity(listT.Sensitivity, bodyT.Sensitivity)

	switch lc.Op {
	case "all", "exists":
		fc.requireBool(lc.Body.GetSpan(), bodyT, "."+lc.Op+"()")
		return BoolType().WithSensitivity(sens)
	case "filter":
		fc.requireBool(lc.Body.GetSpan(), bodyT, ".filter()")
		return ListType(elemT).WithSensitivity(sens)
	case "map":
		return ListType(bodyT).WithSensitivity(sens)
	case "find":
		fc.requireBool(lc.Body.GetSpan(), bodyT, ".find()")
		return elemT.AsNullable().WithSensitivity(sens)
	case "count":
		fc.requireBool(lc.Body.GetSpan(), bodyT, ".count()")
		return IntType().WithSensitivity(sens)
	default:
		fc.diags = append(fc.diags, newErrorDiag(CodeSyntaxUnexpected, lc.Span, fmt.Sprintf("unknown list comprehension %q", lc.Op), ""))
		return AnyType()
	}
}

func splitHasPath(e Expr) (Expr, []string) {
	var rev []string
	cur := e
	for {
		m, ok := cur.(*MemberExpr)
		if !ok || m == nil {
			break
		}
		rev = append(rev, m.Field)
		cur = m.Object
	}
	fields := make([]string, len(rev))
	for i := range rev {
		fields[i] = rev[len(rev)-1-i]
	}
	return cur, fields
}

// evalHasExpr evaluates has(a.b.c) safely by evaluating the root once and stepping through maps.
func (e *evalEnv) evalHasExpr(h *HasExpr) (Value, error) {
	root, fields := splitHasPath(h.Target)
	if len(fields) == 0 {
		return BoolValue(false), fmt.Errorf("flowlang: invalid has() target")
	}
	cur, err := e.eval(root)
	if err != nil {
		return NullValue(), err
	}
	for _, f := range fields {
		if cur.Kind != ValMap {
			return BoolValue(false), nil
		}
		next, exists := cur.Map[f]
		if !exists {
			return BoolValue(false), nil
		}
		cur = next
	}
	return BoolValue(true), nil
}

// evalListCompExpr evaluates bounded pure .all/.exists/.filter/.map/.find/.count with per-element step & memory checks.
func (e *evalEnv) evalListCompExpr(lc *ListCompExpr) (Value, error) {
	listVal, err := e.eval(lc.List)
	if err != nil {
		return NullValue(), err
	}
	if listVal.Kind != ValList {
		return NullValue(), fmt.Errorf("flowlang: .%s() expects list, got %s", lc.Op, listVal.Kind)
	}
	switch lc.Op {
	case "all":
		return e.evalCompAllExists(lc, listVal.List, true)
	case "exists":
		return e.evalCompAllExists(lc, listVal.List, false)
	case "filter":
		return e.evalCompFilter(lc, listVal.List)
	case "map":
		return e.evalCompMap(lc, listVal.List)
	case "find":
		return e.evalCompFind(lc, listVal.List)
	case "count":
		return e.evalCompCount(lc, listVal.List)
	default:
		return NullValue(), fmt.Errorf("flowlang: unsupported comprehension %q", lc.Op)
	}
}

func (e *evalEnv) compItemEnv(varName string, item Value) *evalEnv {
	cp := *e
	locals := make(map[string]Value, len(e.locals)+1)
	for k, v := range e.locals {
		locals[k] = v
	}
	locals[varName] = item
	cp.locals = locals
	return &cp
}

func (e *evalEnv) evalCompAllExists(lc *ListCompExpr, items []Value, isAll bool) (Value, error) {
	for _, item := range items {
		if e.ctx != nil && e.ctx.Err() != nil {
			return NullValue(), e.ctx.Err()
		}
		if e.budget != nil {
			if err := e.budget.ChargeStep(1); err != nil {
				return NullValue(), err
			}
		}
		v, err := e.compItemEnv(lc.Var, item).eval(lc.Body)
		if err != nil {
			return NullValue(), err
		}
		if v.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: .%s() predicate must return bool, got %s", lc.Op, v.Kind)
		}
		if isAll && !v.Bool {
			return BoolValue(false), nil
		}
		if !isAll && v.Bool {
			return BoolValue(true), nil
		}
	}
	return BoolValue(isAll), nil
}

func (e *evalEnv) evalCompFilter(lc *ListCompExpr, items []Value) (Value, error) {
	out := make([]Value, 0, len(items))
	for _, item := range items {
		if e.ctx != nil && e.ctx.Err() != nil {
			return NullValue(), e.ctx.Err()
		}
		if e.budget != nil {
			if err := e.budget.ChargeStep(1); err != nil {
				return NullValue(), err
			}
		}
		v, err := e.compItemEnv(lc.Var, item).eval(lc.Body)
		if err != nil {
			return NullValue(), err
		}
		if v.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: .filter() predicate must return bool, got %s", v.Kind)
		}
		if v.Bool {
			out = append(out, item)
		}
	}
	res := ListValue(out)
	if e.budget != nil {
		if err := e.budget.ChargeMemory(res.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return res, nil
}

func (e *evalEnv) evalCompMap(lc *ListCompExpr, items []Value) (Value, error) {
	out := make([]Value, len(items))
	for i, item := range items {
		if e.ctx != nil && e.ctx.Err() != nil {
			return NullValue(), e.ctx.Err()
		}
		if e.budget != nil {
			if err := e.budget.ChargeStep(1); err != nil {
				return NullValue(), err
			}
		}
		v, err := e.compItemEnv(lc.Var, item).eval(lc.Body)
		if err != nil {
			return NullValue(), err
		}
		out[i] = v
	}
	res := ListValue(out)
	if e.budget != nil {
		if err := e.budget.ChargeMemory(res.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return res, nil
}

func (e *evalEnv) evalCompFind(lc *ListCompExpr, items []Value) (Value, error) {
	for _, item := range items {
		if e.ctx != nil && e.ctx.Err() != nil {
			return NullValue(), e.ctx.Err()
		}
		if e.budget != nil {
			if err := e.budget.ChargeStep(1); err != nil {
				return NullValue(), err
			}
		}
		v, err := e.compItemEnv(lc.Var, item).eval(lc.Body)
		if err != nil {
			return NullValue(), err
		}
		if v.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: .find() predicate must return bool, got %s", v.Kind)
		}
		if v.Bool {
			return item, nil
		}
	}
	return NullValue(), nil
}

func (e *evalEnv) evalCompCount(lc *ListCompExpr, items []Value) (Value, error) {
	var total int64
	for _, item := range items {
		if e.ctx != nil && e.ctx.Err() != nil {
			return NullValue(), e.ctx.Err()
		}
		if e.budget != nil {
			if err := e.budget.ChargeStep(1); err != nil {
				return NullValue(), err
			}
		}
		v, err := e.compItemEnv(lc.Var, item).eval(lc.Body)
		if err != nil {
			return NullValue(), err
		}
		if v.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: .count() predicate must return bool, got %s", v.Kind)
		}
		if v.Bool {
			total++
		}
	}
	return IntValue(total), nil
}
