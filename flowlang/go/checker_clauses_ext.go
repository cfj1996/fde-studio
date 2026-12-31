package flowlang

import (
	"fmt"
	"strings"
)

func (fc *flowChecker) checkSkipClause(c *SkipClause, scope *exprScope) {
	tt := fc.inferExpr(c.Count, scope)
	if r := CheckAssignable(tt, IntType()); r == AssignMismatch || r == AssignNullableViolation {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Count.GetSpan(), fmt.Sprintf("skip expects int, got %s", tt.String()), ""))
	}
}

func groupByKeyPaths(c *GroupByClause) [][]string {
	if len(c.Keys) > 0 {
		return c.Keys
	}
	if len(c.KeyPath) > 0 {
		return [][]string{c.KeyPath}
	}
	return nil
}

func (fc *flowChecker) checkGroupByClause(rowType *Type, c *GroupByClause, scope *exprScope) *Type {
	keys := groupByKeyPaths(c)
	if len(keys) == 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeSyntaxUnexpected, c.Span, "group_by requires at least one key field path", "example: group_by store_id { total: size(group) }"))
		return rowType
	}
	grpVars := make(StaticEnv, len(scope.vars)+len(keys)+2)
	for k, v := range scope.vars {
		grpVars[k] = v
	}
	fields := make(map[string]FieldSpec, len(c.Fields.Fields)+len(keys))
	seenKeys := make(map[string]bool, len(keys))
	for i, kp := range keys {
		kt := fc.resolvePathType(rowType, kp, c.Span)
		kName := kp[len(kp)-1]
		if seenKeys[kName] {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, c.Span, fmt.Sprintf("duplicate group_by key field %q", kName), ""))
		}
		seenKeys[kName] = true
		if i == 0 {
			grpVars["key"] = kt
		}
		grpVars[kName] = kt
		fields[kName] = FieldSpec{
			Type:        kt,
			Optional:    kt.Nullable,
			Sensitivity: kt.Sensitivity,
			Opaque:      kt.Opaque,
		}
	}
	grpVars["group"] = ListType(rowType)
	grpScope := newExprScope(grpVars, nil, nil)
	for _, f := range c.Fields.Fields {
		ft := fc.inferExpr(f.Val, grpScope)
		fields[f.Key] = FieldSpec{
			Type:        ft,
			Optional:    ft.Nullable,
			Sensitivity: ft.Sensitivity,
			Opaque:      ft.Opaque,
		}
	}
	return NewObjectType("", fields)
}

func (fc *flowChecker) checkWindowClause(rowType *Type, c *WindowClause, baseScope *exprScope) *Type {
	winVars := make(StaticEnv, len(baseScope.vars)+2)
	for k, v := range baseScope.vars {
		winVars[k] = v
	}
	winVars["row_index"] = IntType()
	winVars["prev"] = rowType.Clone().AsNullable()
	winScope := newExprScope(winVars, rowType, baseScope.narrowed)
	winScope.inWindow = true

	out := rowType.Clone()
	if out.Kind != KindObject {
		out = NewObjectType("", map[string]FieldSpec{})
	}
	if out.Fields == nil {
		out.Fields = make(map[string]FieldSpec)
	}
	for _, f := range c.Fields.Fields {
		ft := fc.inferExpr(f.Val, winScope)
		out.Fields[f.Key] = FieldSpec{
			Type:        ft,
			Optional:    ft.Nullable,
			Sensitivity: ft.Sensitivity,
			Opaque:      ft.Opaque,
		}
	}
	return out
}

func isWindowFuncName(name string) bool {
	return name == "running_sum" || name == "running_avg" || name == "moving_avg"
}

func (fc *flowChecker) inferWindowFunc(c *CallExpr, argTypes []*Type, scope *exprScope) *Type {
	if !scope.inWindow {
		fc.diags = append(fc.diags, newErrorDiag(
			CodeSyntaxUnexpected, c.Span,
			fmt.Sprintf("%s() is only valid inside a window { ... } clause", c.Name),
			"move this expression into a window { ... } clause inside a view or output pipeline",
		))
		return AnyType()
	}
	fc.usedFeatures["window."+c.Name] = true
	wantArgs := 1
	if c.Name == "moving_avg" {
		wantArgs = 2
	}
	if len(argTypes) != wantArgs {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Span, fmt.Sprintf("%s() expects %d argument(s), got %d", c.Name, wantArgs, len(argTypes)), ""))
		return DecimalType()
	}
	valT := argTypes[0]
	if valT.Nullable {
		fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, c.Args[0].GetSpan(), fmt.Sprintf("%s() argument cannot be nullable %s", c.Name, valT.String()), "provide a default with '?? 0'"))
	}
	if valT.Kind != KindInt && valT.Kind != KindDecimal && valT.Kind != KindAny {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Args[0].GetSpan(), fmt.Sprintf("%s() expects int or decimal, got %s", c.Name, valT.String()), ""))
	}
	if c.Name == "moving_avg" {
		wT := argTypes[1]
		if wT.Nullable || (wT.Kind != KindInt && wT.Kind != KindAny) {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Args[1].GetSpan(), fmt.Sprintf("moving_avg() window size expects non-null int, got %s", wT.String()), ""))
		}
		if lit, ok := c.Args[1].(*LiteralExpr); ok && lit.Val.Kind == ValInt && (lit.Val.Int < 1 || lit.Val.Int > 365) {
			fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, c.Args[1].GetSpan(), fmt.Sprintf("moving_avg() window size must be between 1 and 365, got %d", lit.Val.Int), ""))
		}
	}
	if c.Name == "running_sum" && valT.Kind == KindInt {
		return IntType().WithSensitivity(valT.Sensitivity)
	}
	return DecimalType().WithSensitivity(valT.Sensitivity)
}

func (fc *flowChecker) checkFlattenClause(rowType *Type, c *FlattenClause) *Type {
	if len(c.FieldPath) == 0 || c.Alias == "" {
		fc.diags = append(fc.diags, newErrorDiag(CodeSyntaxUnexpected, c.Span, "flatten requires '<field_path> as <alias>'", "example: flatten items as item"))
		return rowType
	}
	listT := fc.resolvePathType(rowType, c.FieldPath, c.Span)
	elemT := AnyType()
	if listT.Kind == KindList && listT.Elem != nil {
		elemT = listT.Elem.Clone().WithSensitivity(MaxSensitivity(listT.Sensitivity, listT.Elem.Sensitivity))
	} else if listT.Kind != KindAny && listT.Kind != KindList {
		fc.diags = append(fc.diags, newErrorDiag(
			CodeTypeMismatch,
			c.Span,
			fmt.Sprintf("flatten path %q expects list<T>, got %s", strings.Join(c.FieldPath, "."), listT.String()),
			"",
		))
	}
	out := rowType.Clone()
	if out.Kind != KindObject {
		return out
	}
	if out.Fields == nil {
		out.Fields = make(map[string]FieldSpec)
	}
	sameField := len(c.FieldPath) == 1 && c.FieldPath[0] == c.Alias
	if _, exists := out.Fields[c.Alias]; exists && !sameField {
		fc.diags = append(fc.diags, newErrorDiag(
			CodeSymbolDuplicate,
			c.Span,
			fmt.Sprintf("flatten alias %q collides with existing field on row", c.Alias),
			"choose a distinct alias name",
		))
		return out
	}
	out.Fields[c.Alias] = FieldSpec{
		Type:        elemT,
		Optional:    elemT.Nullable,
		Sensitivity: elemT.Sensitivity,
		Opaque:      elemT.Opaque,
	}
	return out
}
