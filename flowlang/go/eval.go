package flowlang

import (
	"context"
	"fmt"
)

type evalEnv struct {
	ctx       context.Context
	budget    *ExecutionBudget
	divScale  int32
	rounding  RoundingMode
	maxFnDep  int
	fnDepth   int
	builtins    BuiltinRegistry
	funcs       map[string]FnDecl
	fnTypes     map[string][]ParamTypeSpec
	callTargets map[*CallExpr]string
	globals     map[string]Value // input, fetch, batch, fetch names, view names
	locals      map[string]Value // fn parameter bindings
	row         *Value           // active row map inside clause evaluation
	win         *windowState     // active scan state inside window clause
}

type ParamTypeSpec struct {
	Name string
	Type *Type
}

func indexFnDecls(fns []FnDecl) map[string]FnDecl {
	out := make(map[string]FnDecl, len(fns))
	for _, fn := range fns {
		out[fn.Name] = fn
	}
	return out
}

func (e *evalEnv) withRow(row Value) *evalEnv {
	cp := *e
	r := row
	cp.row = &r
	return &cp
}

func (e *evalEnv) withLocals(locals map[string]Value) *evalEnv {
	cp := *e
	cp.locals = locals
	cp.row = nil
	cp.win = nil
	cp.fnDepth = e.fnDepth + 1
	return &cp
}

func (e *evalEnv) eval(expr Expr) (Value, error) {
	if expr == nil {
		return NullValue(), nil
	}
	if e.ctx != nil {
		if err := e.ctx.Err(); err != nil {
			return NullValue(), err
		}
	}
	if e.budget != nil {
		if err := e.budget.ChargeStep(1); err != nil {
			return NullValue(), err
		}
	}
	switch node := expr.(type) {
	case *LiteralExpr:
		return node.Val, nil
	case *IdentExpr:
		return e.evalIdent(node.Name)
	case *MemberExpr:
		return e.evalMember(node)
	case *IndexExpr:
		return e.evalIndex(node)
	case *UnaryExpr:
		return e.evalUnary(node)
	case *BinaryExpr:
		return e.evalBinary(node)
	case *TernaryExpr:
		return e.evalTernary(node)
	case *CallExpr:
		return e.evalCall(node)
	case *ListLitExpr:
		return e.evalListLit(node)
	case *ObjectLitExpr:
		return e.evalObjectLit(node)
	case *HasExpr:
		return e.evalHasExpr(node)
	case *ListCompExpr:
		return e.evalListCompExpr(node)
	default:
		return NullValue(), fmt.Errorf("flowlang: unsupported expression node %T", expr)
	}
}

func (e *evalEnv) evalIdent(name string) (Value, error) {
	if e.locals != nil {
		if v, ok := e.locals[name]; ok {
			return v, nil
		}
	}
	if name == "row" && e.row != nil {
		return *e.row, nil
	}
	if ReservedNamespaces[name] {
		if v, ok := e.globals[name]; ok {
			return v, nil
		}
		return NullValue(), nil
	}
	if e.row != nil && e.row.Kind == ValMap {
		if v, ok := e.row.Map[name]; ok {
			return v, nil
		}
	}
	if v, ok := e.globals[name]; ok {
		return v, nil
	}
	return NullValue(), nil
}

func (e *evalEnv) evalMember(m *MemberExpr) (Value, error) {
	obj, err := e.eval(m.Object)
	if err != nil {
		return NullValue(), err
	}
	if obj.IsNull() {
		if m.Optional {
			return NullValue(), nil
		}
		return NullValue(), fmt.Errorf("flowlang: null dereference accessing .%s at %s:%d:%d", m.Field, m.Span.File, m.Span.Line, m.Span.Col)
	}
	if obj.Kind != ValMap {
		return NullValue(), fmt.Errorf("flowlang: cannot access .%s on %s", m.Field, obj.Kind)
	}
	if v, ok := obj.Map[m.Field]; ok {
		return v, nil
	}
	return NullValue(), nil
}

func (e *evalEnv) evalIndex(ix *IndexExpr) (Value, error) {
	obj, err := e.eval(ix.Object)
	if err != nil {
		return NullValue(), err
	}
	idx, err := e.eval(ix.Index)
	if err != nil {
		return NullValue(), err
	}
	switch obj.Kind {
	case ValList:
		if idx.Kind != ValInt {
			return NullValue(), fmt.Errorf("flowlang: list index must be int, got %s", idx.Kind)
		}
		if idx.Int < 0 || int(idx.Int) >= len(obj.List) {
			return NullValue(), fmt.Errorf("flowlang: list index %d out of range [0,%d)", idx.Int, len(obj.List))
		}
		return obj.List[idx.Int], nil
	case ValMap:
		if idx.Kind != ValString {
			return NullValue(), fmt.Errorf("flowlang: map key must be string, got %s", idx.Kind)
		}
		if v, ok := obj.Map[idx.Str]; ok {
			return v, nil
		}
		return NullValue(), nil
	default:
		return NullValue(), fmt.Errorf("flowlang: cannot index %s", obj.Kind)
	}
}

func (e *evalEnv) evalUnary(u *UnaryExpr) (Value, error) {
	v, err := e.eval(u.Arg)
	if err != nil {
		return NullValue(), err
	}
	switch u.Op {
	case TokBang:
		if v.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: ! expects bool, got %s", v.Kind)
		}
		return BoolValue(!v.Bool), nil
	case TokMinus:
		switch v.Kind {
		case ValInt:
			return IntValue(-v.Int), nil
		case ValDecimal:
			return DecimalValue(v.Dec.Neg()), nil
		default:
			return NullValue(), fmt.Errorf("flowlang: unary - expects number, got %s", v.Kind)
		}
	default:
		return NullValue(), fmt.Errorf("flowlang: unknown unary op %s", u.Op)
	}
}

func (e *evalEnv) evalBinary(b *BinaryExpr) (Value, error) {
	// Short-circuit operators first.
	switch b.Op {
	case TokCoalesce:
		l, err := e.eval(b.Left)
		if err != nil {
			return NullValue(), err
		}
		if !l.IsNull() {
			return l, nil
		}
		return e.eval(b.Right)
	case TokAnd:
		l, err := e.eval(b.Left)
		if err != nil {
			return NullValue(), err
		}
		if l.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: && expects bool, got %s", l.Kind)
		}
		if !l.Bool {
			return BoolValue(false), nil
		}
		r, err := e.eval(b.Right)
		if err != nil {
			return NullValue(), err
		}
		if r.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: && expects bool, got %s", r.Kind)
		}
		return r, nil
	case TokOr:
		l, err := e.eval(b.Left)
		if err != nil {
			return NullValue(), err
		}
		if l.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: || expects bool, got %s", l.Kind)
		}
		if l.Bool {
			return BoolValue(true), nil
		}
		r, err := e.eval(b.Right)
		if err != nil {
			return NullValue(), err
		}
		if r.Kind != ValBool {
			return NullValue(), fmt.Errorf("flowlang: || expects bool, got %s", r.Kind)
		}
		return r, nil
	}

	l, err := e.eval(b.Left)
	if err != nil {
		return NullValue(), err
	}
	r, err := e.eval(b.Right)
	if err != nil {
		return NullValue(), err
	}
	return e.applyBinaryOp(b.Op, l, r)
}

func (e *evalEnv) applyBinaryOp(op TokenKind, l, r Value) (Value, error) {
	switch op {
	case TokEq:
		return BoolValue(l.Equal(r)), nil
	case TokNeq:
		return BoolValue(!l.Equal(r)), nil
	case TokIn:
		return evalInOp(l, r)
	case TokLt, TokLte, TokGt, TokGte:
		return evalCompareOp(op, l, r)
	case TokPlus:
		if l.Kind == ValString && r.Kind == ValString {
			if e.budget != nil {
				if err := e.budget.ChargeMemory(int64(len(l.Str) + len(r.Str))); err != nil {
					return NullValue(), err
				}
			}
			return StringValue(l.Str + r.Str), nil
		}
		return e.evalNumArith(op, l, r)
	case TokMinus, TokStar, TokSlash, TokMod:
		return e.evalNumArith(op, l, r)
	default:
		return NullValue(), fmt.Errorf("flowlang: unknown binary operator %s", op)
	}
}

func evalInOp(needle, hay Value) (Value, error) {
	switch hay.Kind {
	case ValList:
		for _, elem := range hay.List {
			if elem.Equal(needle) {
				return BoolValue(true), nil
			}
		}
		return BoolValue(false), nil
	case ValMap:
		if needle.Kind != ValString {
			return NullValue(), fmt.Errorf("flowlang: map key for 'in' must be string")
		}
		_, ok := hay.Map[needle.Str]
		return BoolValue(ok), nil
	default:
		return NullValue(), fmt.Errorf("flowlang: 'in' expects list or map, got %s", hay.Kind)
	}
}

func evalCompareOp(op TokenKind, l, r Value) (Value, error) {
	var cmp int
	if da, okA := l.AsDecimal(); okA {
		db, okB := r.AsDecimal()
		if !okB {
			return NullValue(), fmt.Errorf("flowlang: cannot compare %s and %s", l.Kind, r.Kind)
		}
		cmp = da.Cmp(db)
	} else if l.Kind == ValString && r.Kind == ValString {
		switch {
		case l.Str < r.Str:
			cmp = -1
		case l.Str > r.Str:
			cmp = 1
		}
	} else {
		return NullValue(), fmt.Errorf("flowlang: cannot order-compare %s and %s", l.Kind, r.Kind)
	}
	switch op {
	case TokLt:
		return BoolValue(cmp < 0), nil
	case TokLte:
		return BoolValue(cmp <= 0), nil
	case TokGt:
		return BoolValue(cmp > 0), nil
	default:
		return BoolValue(cmp >= 0), nil
	}
}

func (e *evalEnv) evalNumArith(op TokenKind, l, r Value) (Value, error) {
	if op == TokMod {
		if l.Kind != ValInt || r.Kind != ValInt {
			return NullValue(), fmt.Errorf("flowlang: %% requires int operands")
		}
		if r.Int == 0 {
			return NullValue(), ErrDivisionByZero
		}
		return IntValue(l.Int % r.Int), nil
	}
	if op != TokSlash && l.Kind == ValInt && r.Kind == ValInt {
		switch op {
		case TokPlus:
			return IntValue(l.Int + r.Int), nil
		case TokMinus:
			return IntValue(l.Int - r.Int), nil
		case TokStar:
			return IntValue(l.Int * r.Int), nil
		}
	}
	da, okA := l.AsDecimal()
	db, okB := r.AsDecimal()
	if !okA || !okB {
		return NullValue(), fmt.Errorf("flowlang: arithmetic %s requires numeric operands, got %s and %s", op, l.Kind, r.Kind)
	}
	switch op {
	case TokPlus:
		return DecimalValue(da.Add(db)), nil
	case TokMinus:
		return DecimalValue(da.Sub(db)), nil
	case TokStar:
		return DecimalValue(da.Mul(db)), nil
	case TokSlash:
		scale := e.divScale
		if scale < 1 {
			scale = 8
		}
		mode := e.rounding
		if mode == "" {
			mode = RoundHalfUp
		}
		q, err := da.Div(db, scale, mode)
		if err != nil {
			return NullValue(), err
		}
		return DecimalValue(q), nil
	default:
		return NullValue(), fmt.Errorf("flowlang: unsupported arithmetic op %s", op)
	}
}

func (e *evalEnv) evalTernary(t *TernaryExpr) (Value, error) {
	c, err := e.eval(t.Cond)
	if err != nil {
		return NullValue(), err
	}
	if c.Kind != ValBool {
		return NullValue(), fmt.Errorf("flowlang: ternary condition expects bool, got %s", c.Kind)
	}
	if c.Bool {
		return e.eval(t.Then)
	}
	return e.eval(t.Else)
}

func (e *evalEnv) evalCall(c *CallExpr) (Value, error) {
	args := make([]Value, len(c.Args))
	for i, a := range c.Args {
		v, err := e.eval(a)
		if err != nil {
			return NullValue(), err
		}
		args[i] = v
	}
	if isWindowFuncName(c.Name) {
		return e.evalWindowFunc(c, args)
	}
	fnKey := c.Name
	if e.callTargets != nil {
		if target, ok := e.callTargets[c]; ok {
			fnKey = target
		}
	}
	if fn, ok := e.funcs[fnKey]; ok {
		maxDepth := e.maxFnDep
		if maxDepth <= 0 {
			maxDepth = DefaultCheckPolicy().MaxFnCallDepth
		}
		if e.fnDepth >= maxDepth {
			return NullValue(), fmt.Errorf("flowlang: fn call depth exceeds max %d", maxDepth)
		}
		if len(args) != len(fn.Params) {
			return NullValue(), fmt.Errorf("flowlang: fn %s expects %d args, got %d", fn.Name, len(fn.Params), len(args))
		}
		if specs, hasTypes := e.fnTypes[fn.Name]; hasTypes {
			for i, sp := range specs {
				if !RuntimeValueMatchesType(args[i], sp.Type) {
					return NullValue(), fmt.Errorf("flowlang: fn %s arg %q runtime type mismatch (expected %s, got %s)", fn.Name, sp.Name, sp.Type.String(), args[i].Kind)
				}
			}
		}
		locals := make(map[string]Value, len(fn.Params))
		for i, pm := range fn.Params {
			locals[pm.Name] = args[i]
		}
		return e.withLocals(locals).eval(fn.Body)
	}
	reg := compositeBuiltinRegistry{primary: e.builtins, fallback: DefaultBuiltins()}
	bf, ok := reg.Lookup(c.Name)
	if !ok {
		return NullValue(), fmt.Errorf("flowlang: undefined function %q", c.Name)
	}
	if e.budget != nil && bf.CostPerCall > 0 {
		if err := e.budget.ChargeStep(bf.CostPerCall); err != nil {
			return NullValue(), err
		}
	}
	return bf.Eval(&EvalContext{budget: e.budget, divScale: e.divScale, rounding: e.rounding}, args)
}

func (e *evalEnv) evalListLit(l *ListLitExpr) (Value, error) {
	items := make([]Value, len(l.Elems))
	for i, el := range l.Elems {
		v, err := e.eval(el)
		if err != nil {
			return NullValue(), err
		}
		items[i] = v
	}
	out := ListValue(items)
	if e.budget != nil {
		if err := e.budget.ChargeMemory(out.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return out, nil
}

func (e *evalEnv) evalObjectLit(o *ObjectLitExpr) (Value, error) {
	m := make(map[string]Value, len(o.Fields))
	for _, f := range o.Fields {
		v, err := e.eval(f.Val)
		if err != nil {
			return NullValue(), err
		}
		m[f.Key] = v
	}
	out := MapValue(m)
	if e.budget != nil {
		if err := e.budget.ChargeMemory(out.EstimateBytes()); err != nil {
			return NullValue(), err
		}
	}
	return out, nil
}
