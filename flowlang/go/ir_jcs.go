package flowlang

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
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
	ExternFuncs map[string]irExternFuncSnap `json:"extern_funcs,omitempty"`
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
	ir := canonicalClosureIR{
		Version:  "v1",
		FlowName: fl.Name,
		Arithmetic: irArithmeticConfig{
			DivScale: cf.policy.DecimalDivScale,
			Rounding: cf.policy.DecimalRounding,
		},
		Inputs:      buildIRInputs(cf),
		Functions:   buildIRFunctions(cf),
		Steps:       buildIRSteps(fl),
		Fetches:     buildIRFetches(fl.Fetches),
		Views:       buildIRViews(fl.Views),
		Rules:       buildIRRules(fl.Rules),
		Output:      buildIROutput(fl.Output),
		Commit:      buildIRCommit(fl.Commit),
		Endpoints:   buildIREndpoints(cf.usedEndpoints),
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

func buildIRInputs(cf *CheckedFlow) []irField {
	out := make([]irField, 0, len(cf.file.Flow.Inputs))
	for _, fd := range cf.file.Flow.Inputs {
		spec := cf.inputType.Fields[fd.Name]
		out = append(out, irField{
			Name:        fd.Name,
			Optional:    spec.Optional,
			Type:        spec.Type.String(),
			Default:     exprToIR(fd.Default),
			Annotations: semanticAnnsToIR(fd.Annotations, cf.annotations),
		})
	}
	return out
}

func buildIRFunctions(cf *CheckedFlow) []irFn {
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
			Body:   exprToIR(fn.Body),
		})
	}
	return out
}

func buildIRFetches(fetches []FetchDecl) []irFetch {
	out := make([]irFetch, 0, len(fetches))
	for _, fd := range fetches {
		fIR := irFetch{
			ID:         fd.ID,
			EndpointID: fd.EndpointID,
			With:       exprToIR(fd.With),
			When:       exprToIR(fd.When),
			TimeoutMs:  fd.TimeoutMs,
			OnError:    fd.OnError,
			Transform:  clausesToIR(fd.Transform),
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

func buildIRViews(views []ViewDecl) []irView {
	out := make([]irView, 0, len(views))
	for _, vd := range views {
		out = append(out, irView{ID: vd.ID, Source: vd.Source, Clauses: clausesToIR(vd.Clauses)})
	}
	return out
}

func buildIRRules(rules []RuleDecl) []irRule {
	out := make([]irRule, 0, len(rules))
	for _, rd := range rules {
		out = append(out, irRule{ID: rd.ID, Check: exprToIR(rd.Check), Message: exprToIR(rd.Message)})
	}
	return out
}

func buildIROutput(out *OutputDecl) any {
	if out == nil {
		return nil
	}
	if out.Object != nil {
		return map[string]any{"kind": "object", "expr": exprToIR(out.Object)}
	}
	return map[string]any{"kind": "pipe", "source": out.Source, "clauses": clausesToIR(out.Clauses)}
}

func buildIRCommit(cd *CommitDecl) *irCommit {
	if cd == nil {
		return nil
	}
	return &irCommit{EndpointID: cd.EndpointID, With: exprToIR(cd.With), When: exprToIR(cd.When)}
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

func clausesToIR(clauses []Clause) []any {
	if len(clauses) == 0 {
		return nil
	}
	out := make([]any, 0, len(clauses))
	for _, cl := range clauses {
		switch c := cl.(type) {
		case *WhereClause:
			out = append(out, map[string]any{"op": "where", "cond": exprToIR(c.Cond)})
		case *AttachClause:
			op := "attach"
			if c.Many {
				op = "attach_many"
			}
			out = append(out, map[string]any{"op": op, "target": c.Target, "left": c.LeftKey, "right": c.RightKey, "as": c.Alias})
		case *DeriveClause:
			out = append(out, map[string]any{"op": "derive", "fields": exprToIR(c.Fields)})
		case *SelectClause:
			out = append(out, map[string]any{"op": "select", "fields": exprToIR(c.Fields)})
		case *OmitClause:
			out = append(out, map[string]any{"op": "omit", "paths": c.Paths})
		case *DistinctClause:
			out = append(out, map[string]any{"op": "distinct", "by": c.ByPath})
		case *SortClause:
			items := make([]any, len(c.Items))
			for i, it := range c.Items {
				items[i] = map[string]any{"expr": exprToIR(it.Expr), "desc": it.Desc}
			}
			out = append(out, map[string]any{"op": "sort", "items": items})
		case *TakeClause:
			out = append(out, map[string]any{"op": "take", "count": exprToIR(c.Count)})
		case *SkipClause:
			out = append(out, map[string]any{"op": "skip", "count": exprToIR(c.Count)})
		case *GroupByClause:
			gm := map[string]any{"op": "group_by", "key": c.KeyPath, "fields": exprToIR(c.Fields)}
			if len(c.Keys) > 1 {
				gm["keys"] = c.Keys
			}
			out = append(out, gm)
		case *FlattenClause:
			out = append(out, map[string]any{"op": "flatten", "field": c.FieldPath, "as": c.Alias})
		case *WindowClause:
			out = append(out, map[string]any{"op": "window", "fields": exprToIR(c.Fields)})
		}
	}
	return out
}

func exprToIR(e Expr) any {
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
		return map[string]any{"kind": "member", "obj": exprToIR(n.Object), "field": n.Field, "opt": n.Optional}
	case *IndexExpr:
		return map[string]any{"kind": "index", "obj": exprToIR(n.Object), "idx": exprToIR(n.Index)}
	case *UnaryExpr:
		return map[string]any{"kind": "unary", "op": string(n.Op), "arg": exprToIR(n.Arg)}
	case *BinaryExpr:
		return map[string]any{"kind": "binary", "op": string(n.Op), "left": exprToIR(n.Left), "right": exprToIR(n.Right)}
	case *TernaryExpr:
		return map[string]any{"kind": "ternary", "cond": exprToIR(n.Cond), "then": exprToIR(n.Then), "else": exprToIR(n.Else)}
	case *CallExpr:
		args := make([]any, len(n.Args))
		for i, a := range n.Args {
			args[i] = exprToIR(a)
		}
		return map[string]any{"kind": "call", "name": n.Name, "args": args}
	case *ListLitExpr:
		els := make([]any, len(n.Elems))
		for i, el := range n.Elems {
			els[i] = exprToIR(el)
		}
		return map[string]any{"kind": "list", "elems": els}
	case *ObjectLitExpr:
		if n == nil {
			return nil
		}
		fields := make([]any, len(n.Fields))
		for i, f := range n.Fields {
			fields[i] = map[string]any{"k": f.Key, "v": exprToIR(f.Val)}
		}
		return map[string]any{"kind": "object", "fields": fields}
	case *HasExpr:
		if n == nil {
			return nil
		}
		return map[string]any{"kind": "has", "target": exprToIR(n.Target)}
	case *ListCompExpr:
		if n == nil {
			return nil
		}
		return map[string]any{"kind": "comp", "op": n.Op, "var": n.Var, "list": exprToIR(n.List), "body": exprToIR(n.Body)}
	default:
		return nil
	}
}

// canonicalizeJCS implements deterministic RFC 8785 JSON Canonicalization Scheme serialization.
func canonicalizeJCS(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeJCSValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJCSValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		buf.WriteString(x.String())
	case string:
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		buf.Write(b)
	case []any:
		buf.WriteByte('[')
		for i, elem := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJCSValue(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeJCSValue(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		buf.WriteString(strconv.Quote(fmt.Sprint(x)))
	}
	return nil
}
