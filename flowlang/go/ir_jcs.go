package flowlang

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// canonicalClosureIR is the comment-free, span-free, cross-language FlowIR closure
// hashed with RFC 8785 JCS to produce ExecutionPlan.IRDigest.
type canonicalClosureIR struct {
	Version   string                    `json:"version"`
	FlowName  string                    `json:"flow_name"`
	Arithmetic irArithmeticConfig       `json:"arithmetic"`
	Inputs      []irField                   `json:"inputs"`
	Functions   []irFn                      `json:"functions"`
	Steps       []irStep                    `json:"steps,omitempty"`
	Fetches     []irFetch                   `json:"fetches"`
	Views       []irView                    `json:"views"`
	Rules       []irRule                    `json:"rules"`
	Output      any                         `json:"output,omitempty"`
	Commit      *irCommit                   `json:"commit,omitempty"`
	Endpoints   map[string]irEndpointSnap   `json:"endpoints"`
	Subflows    map[string]irSubflowSnap    `json:"subflows,omitempty"`
	ExternFuncs map[string]irExternFuncSnap `json:"extern_funcs,omitempty"`
}

type irSubflowSnap struct {
	FlowName  string `json:"flow_name"`
	IRDigest  string `json:"ir_digest"`
	Package   string `json:"package,omitempty"`
	ExportKey string `json:"export_key,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

type irExternFuncSnap struct {
	Name        string   `json:"name"`
	Params      []string `json:"params"`
	Return      string   `json:"return"`
	ClearsTaint bool     `json:"clears_taint,omitempty"`
	Version     string   `json:"version"`
}

type irArithmeticConfig struct {
	DivScale int32        `json:"div_scale"`
	Rounding RoundingMode `json:"rounding"`
}

type irField struct {
	Name        string          `json:"name"`
	Optional    bool            `json:"optional,omitempty"`
	Type        string          `json:"type"`
	Default     any             `json:"default,omitempty"`
	Annotations []irSemanticAnn `json:"annotations,omitempty"`
}

type irSemanticAnn struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
	Pos  []any          `json:"pos,omitempty"`
}

type irFn struct {
	Name   string    `json:"name"`
	Params []irField `json:"params"`
	Return string    `json:"return"`
	Body   any       `json:"body"`
}

type irFetch struct {
	ID           string `json:"id"`
	EndpointID   string `json:"endpoint_id"`
	With         any    `json:"with,omitempty"`
	When         any    `json:"when,omitempty"`
	TimeoutMs    int    `json:"timeout_ms,omitempty"`
	OnError      string `json:"on_error,omitempty"`
	MaxPages     int    `json:"max_pages,omitempty"`
	ForEachBatch any    `json:"for_each_batch,omitempty"`
	Transform    []any  `json:"transform,omitempty"`
}

type irView struct {
	ID      string `json:"id"`
	Source  string `json:"source"`
	Clauses []any  `json:"clauses"`
}

type irRule struct {
	ID      string `json:"id"`
	Check   any    `json:"check"`
	Message any    `json:"message,omitempty"`
}

type irCommit struct {
	EndpointID string `json:"endpoint_id"`
	With       any    `json:"with,omitempty"`
	When       any    `json:"when,omitempty"`
}

type irEndpointSnap struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
	Effect   Effect `json:"effect"`
	Method   string `json:"method,omitempty"`
	Path     string `json:"path,omitempty"`
	Input    any    `json:"input,omitempty"`
	Output   any    `json:"output,omitempty"`
}

func buildCanonicalClosureIR(cf *CheckedFlow, _ *ExecutionPlan) ([]byte, string, error) {
	fl := cf.file.Flow
	targets := cf.callTargets
	ir := canonicalClosureIR{
		Version:  "v1",
		FlowName: fl.Name,
		Arithmetic: irArithmeticConfig{
			DivScale: cf.policy.DecimalDivScale,
			Rounding: cf.policy.DecimalRounding,
		},
		Inputs:      buildIRInputs(cf, targets),
		Functions:   buildIRFunctions(cf, targets),
		Steps:       buildIRSteps(fl, targets),
		Fetches:     buildIRFetches(fl.Fetches, targets),
		Views:       buildIRViews(fl.Views, targets),
		Rules:       buildIRRules(fl.Rules, targets),
		Output:      buildIROutput(fl.Output, targets),
		Commit:      buildIRCommit(fl.Commit, targets),
		Endpoints:   buildIREndpoints(cf.usedEndpoints),
		Subflows:    buildIRSubflows(cf.usedSubflows),
		ExternFuncs: buildIRExternFuncs(cf.usedExternFuncs),
	}
	raw, err := json.Marshal(ir)
	if err != nil {
		return nil, "", err
	}
	jcs, err := canonicalizeJCS(raw)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(jcs)
	return jcs, "sha256:" + hex.EncodeToString(sum[:]), nil
}

func buildIRSubflows(used map[string]*loadedSubflow) map[string]irSubflowSnap {
	if len(used) == 0 {
		return nil
	}
	out := make(map[string]irSubflowSnap, len(used))
	for id, sub := range used {
		if sub == nil {
			continue
		}
		if sub.isCapability {
			out[id] = irSubflowSnap{
				FlowName:  sub.pkgName + "/" + sub.exportKey,
				IRDigest:  sub.capDigest(),
				Package:   sub.pkgName,
				ExportKey: sub.exportKey,
				Mode:      "capability",
			}
			continue
		}
		if sub.compiled != nil {
			out[id] = irSubflowSnap{
				FlowName: sub.compiled.file.Flow.Name,
				IRDigest: sub.compiled.digest,
			}
		}
	}
	return out
}

func buildIRInputs(cf *CheckedFlow, targets map[*CallExpr]string) []irField {
	out := make([]irField, 0, len(cf.file.Flow.Inputs))
	for _, fd := range cf.file.Flow.Inputs {
		spec := cf.inputType.Fields[fd.Name]
		out = append(out, irField{
			Name:        fd.Name,
			Optional:    spec.Optional,
			Type:        spec.Type.String(),
			Default:     exprToIRWithTargets(fd.Default, targets),
			Annotations: semanticAnnsToIR(fd.Annotations, cf.annotations),
		})
	}
	return out
}

func buildIRFunctions(cf *CheckedFlow, targets map[*CallExpr]string) []irFn {
	out := make([]irFn, 0, len(cf.file.Functions))
	for _, fn := range cf.file.Functions {
		ps := make([]irField, len(fn.Params))
		for i, sp := range cf.fnParamTypes[fn.Name] {
			ps[i] = irField{Name: sp.Name, Type: sp.Type.String()}
		}
		out = append(out, irFn{
			Name:   fn.Name,
			Params: ps,
			Return: cf.fnReturnTypes[fn.Name].String(),
			Body:   exprToIRWithTargets(fn.Body, targets),
		})
	}
	return out
}

func buildIRFetches(fetches []FetchDecl, targets map[*CallExpr]string) []irFetch {
	out := make([]irFetch, 0, len(fetches))
	for _, fd := range fetches {
		fIR := irFetch{
			ID:         fd.ID,
			EndpointID: fd.EndpointID,
			With:       exprToIRWithTargets(fd.With, targets),
			When:       exprToIRWithTargets(fd.When, targets),
			TimeoutMs:  fd.TimeoutMs,
			OnError:    fd.OnError,
			Transform:  clausesToIR(fd.Transform, targets),
		}
		if fd.Paginate != nil {
			fIR.MaxPages = fd.Paginate.MaxPages
		}
		if fd.ForEachBatch != nil {
			fIR.ForEachBatch = map[string]any{
				"from":        fd.ForEachBatch.From,
				"pick":        fd.ForEachBatch.Pick,
				"distinct":    fd.ForEachBatch.Distinct,
				"batch_size":  fd.ForEachBatch.BatchSize,
				"max_batches": fd.ForEachBatch.MaxBatches,
				"concurrency": fd.ForEachBatch.Concurrency,
				"on_overflow": fd.ForEachBatch.OnOverflow,
			}
		}
		out = append(out, fIR)
	}
	return out
}

func buildIRViews(views []ViewDecl, targets map[*CallExpr]string) []irView {
	out := make([]irView, 0, len(views))
	for _, vd := range views {
		out = append(out, irView{ID: vd.ID, Source: vd.Source, Clauses: clausesToIR(vd.Clauses, targets)})
	}
	return out
}

func buildIRRules(rules []RuleDecl, targets map[*CallExpr]string) []irRule {
	out := make([]irRule, 0, len(rules))
	for _, rd := range rules {
		out = append(out, irRule{ID: rd.ID, Check: exprToIRWithTargets(rd.Check, targets), Message: exprToIRWithTargets(rd.Message, targets)})
	}
	return out
}

func buildIROutput(out *OutputDecl, targets map[*CallExpr]string) any {
	if out == nil {
		return nil
	}
	if out.Object != nil {
		return map[string]any{"kind": "object", "expr": exprToIRWithTargets(out.Object, targets)}
	}
	return map[string]any{"kind": "pipe", "source": out.Source, "clauses": clausesToIR(out.Clauses, targets)}
}

func buildIRCommit(cd *CommitDecl, targets map[*CallExpr]string) *irCommit {
	if cd == nil {
		return nil
	}
	return &irCommit{EndpointID: cd.EndpointID, With: exprToIRWithTargets(cd.With, targets), When: exprToIRWithTargets(cd.When, targets)}
}

func buildIREndpoints(used map[string]*EndpointSpec) map[string]irEndpointSnap {
	out := make(map[string]irEndpointSnap, len(used))
	for id, ep := range used {
		out[id] = irEndpointSnap{
			ID:       ep.ID,
			Protocol: ep.Protocol,
			Effect:   ep.Effect,
			Method:   ep.Method,
			Path:     ep.Path,
			Input:    typeToIR(ep.Input),
			Output:   typeToIR(ep.Output),
		}
	}
	return out
}

func buildIRExternFuncs(used map[string]FuncManifest) map[string]irExternFuncSnap {
	if len(used) == 0 {
		return nil
	}
	out := make(map[string]irExternFuncSnap, len(used))
	for name, m := range used {
		out[name] = irExternFuncSnap{
			Name:        m.Name,
			Params:      append([]string(nil), m.Params...),
			Return:      m.Return,
			ClearsTaint: m.ClearsTaint,
			Version:     m.Version,
		}
	}
	return out
}

func semanticAnnsToIR(anns []AnnotationSpec, reg AnnotationRegistry) []irSemanticAnn {
	if reg == nil {
		reg = DefaultAnnotations()
	}
	var out []irSemanticAnn
	for _, a := range anns {
		if def, ok := reg.Lookup(a.Name); ok && !def.AffectsDigest {
			continue // exclude display-only @title / @example / @deprecated from semantic digest
		}
		ia := irSemanticAnn{Name: a.Name}
		if len(a.Args) > 0 {
			ia.Args = make(map[string]any, len(a.Args))
			for k, v := range a.Args {
				ia.Args[k] = v.ToWireAny()
			}
		}
		for _, pv := range a.Pos {
			ia.Pos = append(ia.Pos, pv.ToWireAny())
		}
		out = append(out, ia)
	}
	return out
}

func typeToIR(t *Type) any {
	if t == nil {
		return nil
	}
	m := map[string]any{"kind": string(t.Kind)}
	if t.Nullable {
		m["nullable"] = true
	}
	if t.Sensitivity != "" && t.Sensitivity != SensPublic {
		m["sensitivity"] = string(t.Sensitivity)
	}
	if t.Opaque {
		m["opaque"] = true
	}
	if t.Elem != nil {
		m["elem"] = typeToIR(t.Elem)
	}
	if len(t.Fields) > 0 {
		fm := make(map[string]any, len(t.Fields))
		for k, f := range t.Fields {
			fm[k] = map[string]any{
				"type":        typeToIR(f.Type),
				"optional":    f.Optional,
				"sensitivity": string(f.Sensitivity),
				"opaque":      f.Opaque,
			}
		}
		m["fields"] = fm
	}
	return m
}

func clausesToIR(clauses []Clause, targets map[*CallExpr]string) []any {
	if len(clauses) == 0 {
		return nil
	}
	out := make([]any, 0, len(clauses))
	for _, cl := range clauses {
		switch c := cl.(type) {
		case *WhereClause:
			out = append(out, map[string]any{"op": "where", "cond": exprToIRWithTargets(c.Cond, targets)})
		case *AttachClause:
			op := "attach"
			if c.Many {
				op = "attach_many"
			}
			out = append(out, map[string]any{"op": op, "target": c.Target, "left": c.LeftKey, "right": c.RightKey, "as": c.Alias})
		case *DeriveClause:
			out = append(out, map[string]any{"op": "derive", "fields": exprToIRWithTargets(c.Fields, targets)})
		case *SelectClause:
			out = append(out, map[string]any{"op": "select", "fields": exprToIRWithTargets(c.Fields, targets)})
		case *OmitClause:
			out = append(out, map[string]any{"op": "omit", "paths": c.Paths})
		case *DistinctClause:
			out = append(out, map[string]any{"op": "distinct", "by": c.ByPath})
		case *SortClause:
			items := make([]any, len(c.Items))
			for i, it := range c.Items {
				items[i] = map[string]any{"expr": exprToIRWithTargets(it.Expr, targets), "desc": it.Desc}
			}
			out = append(out, map[string]any{"op": "sort", "items": items})
		case *TakeClause:
			out = append(out, map[string]any{"op": "take", "count": exprToIRWithTargets(c.Count, targets)})
		case *SkipClause:
			out = append(out, map[string]any{"op": "skip", "count": exprToIRWithTargets(c.Count, targets)})
		case *GroupByClause:
			gm := map[string]any{"op": "group_by", "key": c.KeyPath, "fields": exprToIRWithTargets(c.Fields, targets)}
			if len(c.Keys) > 1 {
				gm["keys"] = c.Keys
			}
			out = append(out, gm)
		case *FlattenClause:
			out = append(out, map[string]any{"op": "flatten", "field": c.FieldPath, "as": c.Alias})
		case *WindowClause:
			out = append(out, map[string]any{"op": "window", "fields": exprToIRWithTargets(c.Fields, targets)})
		}
	}
	return out
}

func exprToIRWithTargets(e Expr, targets map[*CallExpr]string) any {
	if e == nil {
		return nil
	}
	switch n := e.(type) {
	case *LiteralExpr:
		if n.Val.Kind == ValDecimal {
			return map[string]any{"kind": "decimal", "value": n.Val.Dec.String()}
		}
		return map[string]any{"kind": string(n.Val.Kind), "value": n.Val.ToWireAny()}
	case *IdentExpr:
		return map[string]any{"kind": "ident", "name": n.Name}
	case *MemberExpr:
		return map[string]any{"kind": "member", "obj": exprToIRWithTargets(n.Object, targets), "field": n.Field, "opt": n.Optional}
	case *IndexExpr:
		return map[string]any{"kind": "index", "obj": exprToIRWithTargets(n.Object, targets), "idx": exprToIRWithTargets(n.Index, targets)}
	case *UnaryExpr:
		return map[string]any{"kind": "unary", "op": string(n.Op), "arg": exprToIRWithTargets(n.Arg, targets)}
	case *BinaryExpr:
		return map[string]any{"kind": "binary", "op": string(n.Op), "left": exprToIRWithTargets(n.Left, targets), "right": exprToIRWithTargets(n.Right, targets)}
	case *TernaryExpr:
		return map[string]any{"kind": "ternary", "cond": exprToIRWithTargets(n.Cond, targets), "then": exprToIRWithTargets(n.Then, targets), "else": exprToIRWithTargets(n.Else, targets)}
	case *CallExpr:
		args := make([]any, len(n.Args))
		for i, a := range n.Args {
			args[i] = exprToIRWithTargets(a, targets)
		}
		name := n.Name
		if targets != nil {
			if canon, ok := targets[n]; ok {
				name = canon
			}
		}
		return map[string]any{"kind": "call", "name": name, "args": args}
	case *ListLitExpr:
		els := make([]any, len(n.Elems))
		for i, el := range n.Elems {
			els[i] = exprToIRWithTargets(el, targets)
		}
		return map[string]any{"kind": "list", "elems": els}
	case *ObjectLitExpr:
		if n == nil {
			return nil
		}
		fields := make([]any, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = map[string]any{"k": f.Key, "v": exprToIRWithTargets(f.Val, targets)}
		}
		return map[string]any{"kind": "object", "fields": fields}
	case *HasExpr:
		if n == nil {
			return nil
		}
		return map[string]any{"kind": "has", "target": exprToIRWithTargets(n.Target, targets)}
	case *ListCompExpr:
		if n == nil {
			return nil
		}
		return map[string]any{"kind": "comp", "op": n.Op, "var": n.Var, "list": exprToIRWithTargets(n.List, targets), "body": exprToIRWithTargets(n.Body, targets)}
	default:
		return nil
	}
}
