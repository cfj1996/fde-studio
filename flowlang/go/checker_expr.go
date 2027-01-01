package flowlang

import "fmt"

type exprScope struct {
	vars     StaticEnv
	row      *ObjectType
	narrowed map[string]bool // variable or path narrowed to non-null
	inWindow bool
}

func newExprScope(vars StaticEnv, row *ObjectType, narrowed map[string]bool) *exprScope {
	v := make(StaticEnv, len(vars))
	for k, t := range vars {
		v[k] = t
	}
	n := make(map[string]bool, len(narrowed))
	for k, ok := range narrowed {
		n[k] = ok
	}
	return &exprScope{vars: v, row: row, narrowed: n}
}

func (s *exprScope) withNarrowed(paths []string) *exprScope {
	cp := newExprScope(s.vars, s.row, s.narrowed)
	cp.inWindow = s.inWindow
	for _, p := range paths {
		cp.narrowed[p] = true
	}
	return cp
}

func (fc *flowChecker) inferExpr(expr Expr, scope *exprScope) *Type {
	if expr == nil {
		return NullType()
	}
	switch n := expr.(type) {
	case *LiteralExpr:
		return typeOfLiteral(n.Val)
	case *IdentExpr:
		return fc.inferIdent(n, scope)
	case *MemberExpr:
		return fc.inferMember(n, scope)
	case *IndexExpr:
		return fc.inferIndex(n, scope)
	case *UnaryExpr:
		return fc.inferUnary(n, scope)
	case *BinaryExpr:
		return fc.inferBinary(n, scope)
	case *TernaryExpr:
		return fc.inferTernary(n, scope)
	case *CallExpr:
		return fc.inferCall(n, scope)
	case *ListLitExpr:
		return fc.inferListLit(n, scope)
	case *ObjectLitExpr:
		return fc.inferObjectLit(n, scope)
	case *HasExpr:
		return fc.inferHasExpr(n, scope)
	case *ListCompExpr:
		return fc.inferListCompExpr(n, scope)
	default:
		return AnyType()
	}
}

func typeOfLiteral(v Value) *Type {
	switch v.Kind {
	case ValNull:
		return NullType()
	case ValBool:
		return BoolType()
	case ValInt:
		return IntType()
	case ValDecimal:
		return DecimalType()
	case ValString:
		return StringType()
	default:
		return AnyType()
	}
}

func (fc *flowChecker) inferIdent(id *IdentExpr, scope *exprScope) *Type {
	if id.Name == "row" && scope.row != nil {
		return scope.row.Clone()
	}
	if ReservedNamespaces[id.Name] {
		if t, ok := scope.vars[id.Name]; ok {
			return applyNarrowing(t, id.Name, scope)
		}
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, id.Span, fmt.Sprintf("reserved namespace %q is not available in this scope", id.Name), ""))
		return AnyType()
	}
	if scope.row != nil {
		if f, ok := scope.row.Fields[id.Name]; ok {
			if _, alsoGlobal := scope.vars[id.Name]; alsoGlobal {
				fc.diags = append(fc.diags, newErrorDiag(CodeSymbolShadowing, id.Span, fmt.Sprintf("ambiguous bare identifier %q matches both row field and flow variable", id.Name), fmt.Sprintf("use row.%s or fetch.%s explicitly", id.Name, id.Name)))
			}
			return applyNarrowing(f.Type.WithSensitivity(f.Sensitivity), id.Name, scope)
		}
	}
	if t, ok := scope.vars[id.Name]; ok {
		return applyNarrowing(t, id.Name, scope)
	}
	fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, id.Span, fmt.Sprintf("undefined identifier %q", id.Name), ""))
	return AnyType()
}

func (fc *flowChecker) inferMember(m *MemberExpr, scope *exprScope) *Type {
	objType := fc.inferExpr(m.Object, scope)
	pathStr := exprPathString(m)
	if objType.Kind == KindAny {
		fc.diags = append(fc.diags, newWarnDiag(CodeWarnDynamicAny, m.Span, fmt.Sprintf("accessing .%s on dynamic 'any' will be verified at runtime", m.Field), ""))
		t := AnyType().WithSensitivity(objType.Sensitivity)
		return applyNarrowing(t, pathStr, scope)
	}
	if objType.Nullable && !m.Optional {
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableDeref, m.Span, fmt.Sprintf("cannot access '.%s' on nullable type %s", m.Field, objType.String()), fmt.Sprintf("use optional chaining '?.%s' with '??', or narrow with 'where/when ... != null'", m.Field)))
	}
	if objType.Kind == KindMap {
		t := objType.Elem.AsNullable().WithSensitivity(objType.Sensitivity)
		return applyNarrowing(t, pathStr, scope)
	}
	if objType.Kind != KindObject {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, m.Span, fmt.Sprintf("cannot access field '.%s' on non-object type %s", m.Field, objType.String()), ""))
		return AnyType()
	}
	f, ok := objType.Fields[m.Field]
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, m.Span, fmt.Sprintf("field %q does not exist on type %s", m.Field, objType.String()), ""))
		return AnyType()
	}
	res := f.Type.Clone().WithSensitivity(MaxSensitivity(objType.Sensitivity, f.Sensitivity))
	if m.Optional || objType.Nullable {
		res = res.AsNullable()
	}
	return applyNarrowing(res, pathStr, scope)
}

func (fc *flowChecker) inferIndex(ix *IndexExpr, scope *exprScope) *Type {
	objT := fc.inferExpr(ix.Object, scope)
	idxT := fc.inferExpr(ix.Index, scope)
	sens := MaxSensitivity(objT.Sensitivity, idxT.Sensitivity)
	if objT.Kind == KindAny {
		return AnyType().WithSensitivity(sens)
	}
	if objT.Nullable {
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableDeref, ix.Span, fmt.Sprintf("cannot index nullable type %s", objT.String()), ""))
	}
	switch objT.Kind {
	case KindList:
		if CheckAssignable(idxT, IntType()) == AssignMismatch || CheckAssignable(idxT, IntType()) == AssignNullableViolation {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, ix.Index.GetSpan(), fmt.Sprintf("list index must be int, got %s", idxT.String()), ""))
		}
		return objT.Elem.Clone().WithSensitivity(sens)
	case KindMap:
		if CheckAssignable(idxT, StringType()) == AssignMismatch || CheckAssignable(idxT, StringType()) == AssignNullableViolation {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, ix.Index.GetSpan(), fmt.Sprintf("map index must be string, got %s", idxT.String()), ""))
		}
		return objT.Elem.AsNullable().WithSensitivity(sens)
	default:
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, ix.Span, fmt.Sprintf("cannot index type %s", objT.String()), ""))
		return AnyType()
	}
}

func (fc *flowChecker) inferUnary(u *UnaryExpr, scope *exprScope) *Type {
	t := fc.inferExpr(u.Arg, scope)
	switch u.Op {
	case TokBang:
		if r := CheckAssignable(t, BoolType()); r == AssignMismatch || r == AssignNullableViolation {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, u.Span, fmt.Sprintf("operator '!' expects bool, got %s", t.String()), ""))
		}
		return BoolType().WithSensitivity(t.Sensitivity)
	case TokMinus:
		if t.Nullable && t.Kind != KindAny {
			fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, u.Span, fmt.Sprintf("unary '-' cannot operate on nullable %s", t.String()), ""))
		}
		if t.Kind != KindInt && t.Kind != KindDecimal && t.Kind != KindAny {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, u.Span, fmt.Sprintf("unary '-' expects int or decimal, got %s", t.String()), ""))
		}
		return t.Clone()
	default:
		return AnyType()
	}
}

func (fc *flowChecker) inferBinary(b *BinaryExpr, scope *exprScope) *Type {
	lt := fc.inferExpr(b.Left, scope)
	// Short-circuit narrowing for && and ||
	rightScope := scope
	if b.Op == TokAnd {
		rightScope = scope.withNarrowed(extractNonNullWhenTrue(b.Left))
	} else if b.Op == TokOr {
		rightScope = scope.withNarrowed(extractNonNullWhenFalse(b.Left))
	}
	rt := fc.inferExpr(b.Right, rightScope)
	sens := MaxSensitivity(lt.Sensitivity, rt.Sensitivity)

	switch b.Op {
	case TokCoalesce:
		out := lt.Clone()
		if lt.Kind == KindNull {
			out = rt.Clone()
		} else if !rt.Nullable && rt.Kind != KindNull && rt.Kind != KindAny {
			out = lt.AsNonNull()
		}
		return out.WithSensitivity(sens)
	case TokAnd, TokOr:
		fc.requireBool(b.Left.GetSpan(), lt, string(b.Op))
		fc.requireBool(b.Right.GetSpan(), rt, string(b.Op))
		return BoolType().WithSensitivity(sens)
	case TokEq, TokNeq:
		return BoolType().WithSensitivity(sens)
	case TokIn:
		if rt.Kind != KindList && rt.Kind != KindMap && rt.Kind != KindAny {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, b.Right.GetSpan(), fmt.Sprintf("operator 'in' requires list or map on RHS, got %s", rt.String()), ""))
		}
		return BoolType().WithSensitivity(sens)
	case TokLt, TokLte, TokGt, TokGte:
		fc.checkOrderedCompare(b.Span, lt, rt)
		return BoolType().WithSensitivity(sens)
	case TokPlus:
		if lt.Kind == KindString && rt.Kind == KindString {
			if lt.Nullable || rt.Nullable {
				fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, b.Span, "cannot concatenate nullable string without '??'", ""))
			}
			return StringType().WithSensitivity(sens)
		}
		return fc.checkNumericArith(b.Span, b.Op, lt, rt, sens)
	case TokMinus, TokStar, TokSlash, TokMod:
		return fc.checkNumericArith(b.Span, b.Op, lt, rt, sens)
	default:
		return AnyType().WithSensitivity(sens)
	}
}

func (fc *flowChecker) checkOrderedCompare(span Span, lt, rt *Type) {
	if (lt.Nullable && lt.Kind != KindAny) || (rt.Nullable && rt.Kind != KindAny) {
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, span, fmt.Sprintf("cannot order-compare nullable types %s and %s", lt.String(), rt.String()), "narrow with '!= null' or '??' before comparing"))
		return
	}
	if lt.Kind == KindAny || rt.Kind == KindAny {
		return
	}
	bothNum := (lt.Kind == KindInt || lt.Kind == KindDecimal) && (rt.Kind == KindInt || rt.Kind == KindDecimal)
	bothStr := lt.Kind == KindString && rt.Kind == KindString
	if !bothNum && !bothStr {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, span, fmt.Sprintf("cannot order-compare %s and %s", lt.String(), rt.String()), ""))
	}
}

func (fc *flowChecker) checkNumericArith(span Span, op TokenKind, lt, rt *Type, sens Sensitivity) *Type {
	if (lt.Nullable && lt.Kind != KindAny) || (rt.Nullable && rt.Kind != KindAny) {
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, span, fmt.Sprintf("operator '%s' cannot accept nullable operands (%s, %s)", op, lt.String(), rt.String()), "provide fallback with '??'"))
	}
	if lt.Kind == KindAny || rt.Kind == KindAny {
		return AnyType().WithSensitivity(sens)
	}
	if op == TokMod {
		if lt.Kind != KindInt || rt.Kind != KindInt {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, span, fmt.Sprintf("operator '%%' requires int operands, got %s and %s", lt.String(), rt.String()), ""))
		}
		return IntType().WithSensitivity(sens)
	}
	if (lt.Kind != KindInt && lt.Kind != KindDecimal) || (rt.Kind != KindInt && rt.Kind != KindDecimal) {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, span, fmt.Sprintf("operator '%s' requires numeric operands, got %s and %s", op, lt.String(), rt.String()), ""))
		return DecimalType().WithSensitivity(sens)
	}
	if op == TokSlash || lt.Kind == KindDecimal || rt.Kind == KindDecimal {
		return DecimalType().WithSensitivity(sens)
	}
	return IntType().WithSensitivity(sens)
}

func (fc *flowChecker) inferTernary(t *TernaryExpr, scope *exprScope) *Type {
	ct := fc.inferExpr(t.Cond, scope)
	fc.requireBool(t.Cond.GetSpan(), ct, "?:")
	thenT := fc.inferExpr(t.Then, scope.withNarrowed(extractNonNullWhenTrue(t.Cond)))
	elseT := fc.inferExpr(t.Else, scope.withNarrowed(extractNonNullWhenFalse(t.Cond)))
	sens := MaxSensitivity(ct.Sensitivity, MaxSensitivity(thenT.Sensitivity, elseT.Sensitivity))
	if thenT.Kind == KindNull {
		return elseT.AsNullable().WithSensitivity(sens)
	}
	if elseT.Kind == KindNull {
		return thenT.AsNullable().WithSensitivity(sens)
	}
	out := thenT.Clone()
	if elseT.Nullable {
		out = out.AsNullable()
	}
	if (thenT.Kind == KindInt && elseT.Kind == KindDecimal) || (thenT.Kind == KindDecimal && elseT.Kind == KindInt) {
		out.Kind = KindDecimal
	}
	return out.WithSensitivity(sens)
}

func (fc *flowChecker) inferCall(c *CallExpr, scope *exprScope) *Type {
	argTypes := make([]*Type, len(c.Args))
	maxSens := SensPublic
	for i, a := range c.Args {
		at := fc.inferExpr(a, scope)
		argTypes[i] = at
		maxSens = MaxSensitivity(maxSens, at.Sensitivity)
	}
	if isWindowFuncName(c.Name) {
		return fc.inferWindowFunc(c, argTypes, scope)
	}
	if canon, ok, diag := fc.resolveCallFn(c); diag != nil {
		fc.diags = append(fc.diags, *diag)
		return AnyType()
	} else if ok {
		if fc.callTargets != nil {
			fc.callTargets[c] = canon
		}
		fn := fc.funcs[canon]
		fc.usedFeatures["fn."+c.Name] = true
		for _, ann := range fn.Annotations {
			if ann.Name == "deprecated" {
				fc.diags = append(fc.diags, newWarnDiag(CodeWarnDeprecated, c.Span, fmt.Sprintf("function %q is deprecated", c.Name), ""))
			}
		}
		params := fc.fnParamTypes[canon]
		if len(argTypes) != len(params) {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Span, fmt.Sprintf("fn %s expects %d args, got %d", c.Name, len(params), len(argTypes)), ""))
			return fc.fnReturnTypes[canon].Clone()
		}
		outSens := SensPublic
		flows := fc.fnTaintFlows[canon]
		for i, sp := range params {
			switch CheckAssignable(argTypes[i], sp.Type) {
			case AssignNullableViolation:
				fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, c.Args[i].GetSpan(), fmt.Sprintf("cannot pass '%s' to required parameter '%s: %s' of fn %s", argTypes[i].String(), sp.Name, sp.Type.String(), c.Name), "use '??' fallback or narrow with 'where/when ... != null'"))
			case AssignMismatch:
				fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Args[i].GetSpan(), fmt.Sprintf("argument %q of fn %s expects %s, got %s", sp.Name, c.Name, sp.Type.String(), argTypes[i].String()), ""))
			case AssignDynamicWarning:
				fc.diags = append(fc.diags, newWarnDiag(CodeWarnDynamicAny, c.Args[i].GetSpan(), fmt.Sprintf("dynamic 'any' passed to fn %s parameter %q (runtime checked)", c.Name, sp.Name), ""))
			}
			if i >= len(flows) || flows[i] {
				outSens = MaxSensitivity(outSens, argTypes[i].Sensitivity)
			}
		}
		return fc.fnReturnTypes[canon].Clone().WithSensitivity(outSens)
	}
	if bf, ok := fc.builtins.Lookup(c.Name); ok {
		fc.usedFeatures["builtin."+c.Name] = true
		if bf.Manifest != nil {
			if fc.usedExternFuncs == nil {
				fc.usedExternFuncs = make(map[string]FuncManifest)
			}
			fc.usedExternFuncs[bf.Name] = *bf.Manifest
		}
		if len(argTypes) < bf.MinArgs || (bf.MaxArgs >= 0 && len(argTypes) > bf.MaxArgs) {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Span, fmt.Sprintf("builtin %s expects %d..%d args, got %d", c.Name, bf.MinArgs, bf.MaxArgs, len(argTypes)), ""))
			return AnyType()
		}
		ret, err := bf.CheckTypes(argTypes)
		if err != nil {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Span, fmt.Sprintf("builtin %s: %v", c.Name, err), ""))
			return AnyType()
		}
		if bf.ClearsTaint {
			if maxSens.IsSensitive() {
				path := c.Name
				if len(c.Args) > 0 {
					if p := exprPathString(c.Args[0]); p != "" {
						path = p
					}
				}
				fc.taintTraces = append(fc.taintTraces, TaintTrace{
					FieldPath:   path,
					Sensitivity: maxSens,
					Disposition: "masked",
				})
			}
			return ret.ClearSensitivity()
		}
		return ret.WithSensitivity(maxSens)
	}
	fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, c.Span, fmt.Sprintf("undefined function %q", c.Name), ""))
	return AnyType()
}

func (fc *flowChecker) inferListLit(l *ListLitExpr, scope *exprScope) *Type {
	if len(l.Elems) == 0 {
		return ListType(AnyType())
	}
	elem := fc.inferExpr(l.Elems[0], scope)
	sens := elem.Sensitivity
	for _, el := range l.Elems[1:] {
		et := fc.inferExpr(el, scope)
		sens = MaxSensitivity(sens, et.Sensitivity)
		if et.Nullable {
			elem = elem.AsNullable()
		}
	}
	return ListType(elem).WithSensitivity(sens)
}

func (fc *flowChecker) inferObjectLit(o *ObjectLitExpr, scope *exprScope) *Type {
	fields := make(map[string]FieldSpec, len(o.Fields))
	for _, f := range o.Fields {
		ft := fc.inferExpr(f.Val, scope)
		fields[f.Key] = FieldSpec{Type: ft, Optional: ft.Nullable, Sensitivity: ft.Sensitivity, Opaque: ft.Opaque}
	}
	return NewObjectType("", fields)
}

func (fc *flowChecker) requireBool(span Span, t *Type, ctxName string) {
	switch CheckAssignable(t, BoolType()) {
	case AssignNullableViolation:
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, span, fmt.Sprintf("%s condition cannot be nullable bool (%s)", ctxName, t.String()), "use '?? false'"))
	case AssignMismatch:
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, span, fmt.Sprintf("%s condition must be bool, got %s", ctxName, t.String()), ""))
	}
}

func applyNarrowing(t *Type, path string, scope *exprScope) *Type {
	if t == nil || path == "" || scope == nil {
		return t
	}
	if scope.narrowed[path] {
		return t.AsNonNull()
	}
	return t
}

func exprPathString(e Expr) string {
	switch n := e.(type) {
	case *IdentExpr:
		return n.Name
	case *MemberExpr:
		if n.Optional {
			return ""
		}
		p := exprPathString(n.Object)
		if p == "" {
			return ""
		}
		return p + "." + n.Field
	default:
		return ""
	}
}

func extractNonNullWhenTrue(e Expr) []string {
	b, ok := e.(*BinaryExpr)
	if !ok {
		return nil
	}
	if b.Op == TokNeq {
		if lit, isLit := b.Right.(*LiteralExpr); isLit && lit.Val.IsNull() {
			if p := exprPathString(b.Left); p != "" {
				return []string{p}
			}
		}
		if lit, isLit := b.Left.(*LiteralExpr); isLit && lit.Val.IsNull() {
			if p := exprPathString(b.Right); p != "" {
				return []string{p}
			}
		}
	}
	if b.Op == TokAnd {
		return append(extractNonNullWhenTrue(b.Left), extractNonNullWhenTrue(b.Right)...)
	}
	return nil
}

func extractNonNullWhenFalse(e Expr) []string {
	b, ok := e.(*BinaryExpr)
	if !ok {
		return nil
	}
	if b.Op == TokEq {
		if lit, isLit := b.Right.(*LiteralExpr); isLit && lit.Val.IsNull() {
			if p := exprPathString(b.Left); p != "" {
				return []string{p}
			}
		}
		if lit, isLit := b.Left.(*LiteralExpr); isLit && lit.Val.IsNull() {
			if p := exprPathString(b.Right); p != "" {
				return []string{p}
			}
		}
	}
	if b.Op == TokOr {
		return append(extractNonNullWhenFalse(b.Left), extractNonNullWhenFalse(b.Right)...)
	}
	return nil
}
