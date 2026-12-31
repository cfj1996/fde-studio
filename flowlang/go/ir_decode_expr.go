package flowlang

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

func irToClauses(raw []any) ([]Clause, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]Clause, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cl, err := irMapToClause(m)
		if err != nil {
			return nil, err
		}
		if cl != nil {
			out = append(out, cl)
		}
	}
	return out, nil
}

func irMapToClause(m map[string]any) (Clause, error) {
	switch asIRString(m["op"]) {
	case "where":
		c, err := irToExpr(m["cond"])
		return &WhereClause{Cond: c}, err
	case "attach", "attach_many":
		return &AttachClause{
			Many:     asIRString(m["op"]) == "attach_many",
			Target:   asIRString(m["target"]),
			LeftKey:  asIRStringSlice(m["left"]),
			RightKey: asIRStringSlice(m["right"]),
			Alias:    asIRString(m["as"]),
		}, nil
	case "derive":
		e, err := irToExpr(m["fields"])
		obj, _ := e.(*ObjectLitExpr)
		return &DeriveClause{Fields: obj}, err
	case "select":
		e, err := irToExpr(m["fields"])
		obj, _ := e.(*ObjectLitExpr)
		return &SelectClause{Fields: obj}, err
	case "omit":
		var paths [][]string
		for _, p := range asIRAnySlice(m["paths"]) {
			paths = append(paths, asIRStringSlice(p))
		}
		return &OmitClause{Paths: paths}, nil
	case "distinct":
		return &DistinctClause{ByPath: asIRStringSlice(m["by"])}, nil
	case "sort":
		return irMapToSortClause(m)
	case "take":
		e, err := irToExpr(m["count"])
		return &TakeClause{Count: e}, err
	case "skip":
		e, err := irToExpr(m["count"])
		return &SkipClause{Count: e}, err
	case "group_by":
		e, err := irToExpr(m["fields"])
		obj, _ := e.(*ObjectLitExpr)
		gc := &GroupByClause{KeyPath: asIRStringSlice(m["key"]), Fields: obj}
		for _, kp := range asIRAnySlice(m["keys"]) {
			gc.Keys = append(gc.Keys, asIRStringSlice(kp))
		}
		return gc, err
	case "flatten":
		return &FlattenClause{FieldPath: asIRStringSlice(m["field"]), Alias: asIRString(m["as"])}, nil
	case "window":
		e, err := irToExpr(m["fields"])
		obj, _ := e.(*ObjectLitExpr)
		return &WindowClause{Fields: obj}, err
	default:
		return nil, fmt.Errorf("flowlang: unknown FlowIR clause op %q", asIRString(m["op"]))
	}
}

func irMapToSortClause(m map[string]any) (Clause, error) {
	var items []SortItem
	for _, it := range asIRAnySlice(m["items"]) {
		im, _ := it.(map[string]any)
		e, err := irToExpr(im["expr"])
		if err != nil {
			return nil, err
		}
		items = append(items, SortItem{Expr: e, Desc: asIRBool(im["desc"])})
	}
	return &SortClause{Items: items}, nil
}

func irToExpr(raw any) (Expr, error) {
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("flowlang: invalid FlowIR expression node %T", raw)
	}
	kind := asIRString(m["kind"])
	switch kind {
	case "null", "bool", "int", "decimal", "string":
		return irLiteralToExpr(kind, m["value"])
	case "ident":
		return &IdentExpr{Name: asIRString(m["name"])}, nil
	case "member":
		obj, err := irToExpr(m["obj"])
		return &MemberExpr{Object: obj, Field: asIRString(m["field"]), Optional: asIRBool(m["opt"])}, err
	case "index":
		obj, err := irToExpr(m["obj"])
		if err != nil {
			return nil, err
		}
		idx, err := irToExpr(m["idx"])
		return &IndexExpr{Object: obj, Index: idx}, err
	case "unary":
		arg, err := irToExpr(m["arg"])
		return &UnaryExpr{Op: TokenKind(asIRString(m["op"])), Arg: arg}, err
	case "binary":
		l, err := irToExpr(m["left"])
		if err != nil {
			return nil, err
		}
		r, err := irToExpr(m["right"])
		return &BinaryExpr{Op: TokenKind(asIRString(m["op"])), Left: l, Right: r}, err
	case "ternary":
		return irTernaryToExpr(m)
	case "call":
		return irCallToExpr(m)
	case "list":
		return irListToExpr(m)
	case "object":
		return irObjectToExpr(m)
	case "has":
		t, err := irToExpr(m["target"])
		return &HasExpr{Target: t}, err
	case "comp":
		lst, err := irToExpr(m["list"])
		if err != nil {
			return nil, err
		}
		body, err := irToExpr(m["body"])
		return &ListCompExpr{List: lst, Op: asIRString(m["op"]), Var: asIRString(m["var"]), Body: body}, err
	default:
		return nil, fmt.Errorf("flowlang: unknown FlowIR expr kind %q", kind)
	}
}

func irLiteralToExpr(kind string, raw any) (Expr, error) {
	if kind == "decimal" {
		d, err := ParseDecimal(asIRString(raw))
		if err != nil {
			return nil, err
		}
		return &LiteralExpr{Val: DecimalValue(d)}, nil
	}
	v, err := FromGo(raw)
	if err != nil {
		return nil, err
	}
	return &LiteralExpr{Val: v}, nil
}

func irTernaryToExpr(m map[string]any) (Expr, error) {
	c, err := irToExpr(m["cond"])
	if err != nil {
		return nil, err
	}
	t, err := irToExpr(m["then"])
	if err != nil {
		return nil, err
	}
	e, err := irToExpr(m["else"])
	return &TernaryExpr{Cond: c, Then: t, Else: e}, err
}

func irCallToExpr(m map[string]any) (Expr, error) {
	rawArgs := asIRAnySlice(m["args"])
	args := make([]Expr, len(rawArgs))
	for i, a := range rawArgs {
		ex, err := irToExpr(a)
		if err != nil {
			return nil, err
		}
		args[i] = ex
	}
	return &CallExpr{Name: asIRString(m["name"]), Args: args}, nil
}

func irListToExpr(m map[string]any) (Expr, error) {
	rawEls := asIRAnySlice(m["elems"])
	els := make([]Expr, len(rawEls))
	for i, el := range rawEls {
		ex, err := irToExpr(el)
		if err != nil {
			return nil, err
		}
		els[i] = ex
	}
	return &ListLitExpr{Elems: els}, nil
}

func irObjectToExpr(m map[string]any) (Expr, error) {
	rawFields := asIRAnySlice(m["fields"])
	fields := make([]ObjectField, len(rawFields))
	for i, f := range rawFields {
		fm, _ := f.(map[string]any)
		val, err := irToExpr(fm["v"])
		if err != nil {
			return nil, err
		}
		fields[i] = ObjectField{Key: asIRString(fm["k"]), Val: val}
	}
	return &ObjectLitExpr{Fields: fields}, nil
}

func parseTypeRefFromString(s string) TypeRef {
	if strings.TrimSpace(s) == "" {
		return TypeRef{Kind: "named", Name: "any"}
	}
	p := newParser("<ir>", s)
	return p.parseTypeRef()
}

func asIRString(v any) string {
	s, _ := v.(string)
	return s
}

func asIRBool(v any) bool {
	b, _ := v.(bool)
	return b
}

func asIRInt(v any) int {
	switch x := v.(type) {
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}

func asIRAnySlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asIRStringSlice(v any) []string {
	raw := asIRAnySlice(v)
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, len(raw))
	for i, item := range raw {
		out[i] = asIRString(item)
	}
	return out
}
