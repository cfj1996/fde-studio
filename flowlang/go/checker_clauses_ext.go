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

func (fc *flowChecker) checkGroupByClause(rowType *Type, c *GroupByClause, scope *exprScope) *Type {
	if len(c.KeyPath) == 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeSyntaxUnexpected, c.Span, "group_by requires a key field path", "example: group_by store_id { total: size(group) }"))
		return rowType
	}
	keyType := fc.resolvePathType(rowType, c.KeyPath, c.Span)
	keyName := c.KeyPath[len(c.KeyPath)-1]

	grpVars := make(StaticEnv, len(scope.vars)+2)
	for k, v := range scope.vars {
		grpVars[k] = v
	}
	grpVars["key"] = keyType
	grpVars["group"] = ListType(rowType)
	grpScope := newExprScope(grpVars, nil, nil)

	fields := make(map[string]FieldSpec, len(c.Fields.Fields)+1)
	fields[keyName] = FieldSpec{
		Type:        keyType,
		Optional:    keyType.Nullable,
		Sensitivity: keyType.Sensitivity,
		Opaque:      keyType.Opaque,
	}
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
