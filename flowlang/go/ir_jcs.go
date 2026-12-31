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
	Inputs    []irField                 `json:"inputs"`
	Functions []irFn                    `json:"functions"`
	Fetches   []irFetch                 `json:"fetches"`
	Views     []irView                  `json:"views"`
	Rules     []irRule                  `json:"rules"`
	Output    any                       `json:"output,omitempty"`
	Commit    *irCommit                 `json:"commit,omitempty"`
	Endpoints map[string]irEndpointSnap `json:"endpoints"`
}

type irArithmeticConfig struct {
	DivScale int32        `json:"div_scale"`
	Rounding RoundingMode `json:"rounding"`
}

type irField struct {
	Name        string             `json:"name"`
	Optional    bool               `json:"optional,omitempty"`
	Type        string             `json:"type"`
	Default     any                `json:"default,omitempty"`
	Annotations []irSemanticAnn    `json:"annotations,omitempty"`
}

type irSemanticAnn struct {
	Name string           `json:"name"`
	Args map[string]any   `json:"args,omitempty"`
	Pos  []any            `json:"pos,omitempty"`
}

type irFn struct {
	Name   string    `json:"name"`
	Params []irField `json:"params"`
	Return string    `json:"return"`
	Body   any       `json:"body"`
}

type irFetch struct {
	ID           string      `json:"id"`
	EndpointID   string      `json:"endpoint_id"`
	With         any         `json:"with,omitempty"`
	When         any         `json:"when,omitempty"`
	OnError      string      `json:"on_error,omitempty"`
	MaxPages     int         `json:"max_pages,omitempty"`
	ForEachBatch any         `json:"for_each_batch,omitempty"`
	Transform    []any       `json:"transform,omitempty"`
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
	ID       string            `json:"id"`
	Protocol string            `json:"protocol"`
	Effect   Effect            `json:"effect"`
	Method   string            `json:"method,omitempty"`
	Path     string            `json:"path,omitempty"`
	Input    any               `json:"input,omitempty"`
	Output   any               `json:"output,omitempty"`
}

func buildCanonicalClosureIR(cf *CheckedFlow, plan *ExecutionPlan) ([]byte, string, error) {
	fl := cf.file.Flow
	ir := canonicalClosureIR{
		Version:  "v1",
		FlowName: fl.Name,
		Arithmetic: irArithmeticConfig{
			DivScale: cf.policy.DecimalDivScale,
			Rounding: cf.policy.DecimalRounding,
		},
		Inputs:    make([]irField, 0, len(fl.Inputs)),
		Functions: make([]irFn, 0, len(cf.file.Functions)),
		Fetches:   make([]irFetch, 0, len(fl.Fetches)),
		Views:     make([]irView, 0, len(fl.Views)),
		Rules:     make([]irRule, 0, len(fl.Rules)),
		Endpoints: make(map[string]irEndpointSnap, len(cf.usedEndpoints)),
	}
	for _, fd := range fl.Inputs {
		spec := cf.inputType.Fields[fd.Name]
		ir.Inputs = append(ir.Inputs, irField{
			Name:        fd.Name,
			Optional:    spec.Optional,
			Type:        spec.Type.String(),
			Default:     exprToIR(fd.Default),
			Annotations: semanticAnnsToIR(fd.Annotations),
		})
	}
	for _, fn := range cf.file.Functions {
		ps := make([]irField, len(fn.Params))
		for i, sp := range cf.fnParamTypes[fn.Name] {
			ps[i] = irField{Name: sp.Name, Type: sp.Type.String()}
		}
		ir.Functions = append(ir.Functions, irFn{
			Name:   fn.Name,
			Params: ps,
			Return: cf.fnReturnTypes[fn.Name].String(),
			Body:   exprToIR(fn.Body),
		})
	}
	for _, fd := range fl.Fetches {
		fIR := irFetch{
			ID:         fd.ID,
			EndpointID: fd.EndpointID,
			With:       exprToIR(fd.With),
			When:       exprToIR(fd.When),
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
		ir.Fetches = append(ir.Fetches, fIR)
	}
	for _, vd := range fl.Views {
		ir.Views = append(ir.Views, irView{ID: vd.ID, Source: vd.Source, Clauses: clausesToIR(vd.Clauses)})
	}
	for _, rd := range fl.Rules {
		ir.Rules = append(ir.Rules, irRule{ID: rd.ID, Check: exprToIR(rd.Check), Message: exprToIR(rd.Message)})
	}
	if fl.Output != nil {
		if fl.Output.Object != nil {
			ir.Output = map[string]any{"kind": "object", "expr": exprToIR(fl.Output.Object)}
		} else {
			ir.Output = map[string]any{"kind": "pipe", "source": fl.Output.Source, "clauses": clausesToIR(fl.Output.Clauses)}
		}
	}
	if fl.Commit != nil {
		ir.Commit = &irCommit{EndpointID: fl.Commit.EndpointID, With: exprToIR(fl.Commit.With), When: exprToIR(fl.Commit.When)}
	}
	for id, ep := range cf.usedEndpoints {
		ir.Endpoints[id] = irEndpointSnap{
			ID:       ep.ID,
			Protocol: ep.Protocol,
			Effect:   ep.Effect,
			Method:   ep.Method,
			Path:     ep.Path,
			Input:    typeToIR(ep.Input),
			Output:   typeToIR(ep.Output),
		}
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

// LoadCompiledIR validates and verifies a canonical JCS FlowIR JSON envelope.
func LoadCompiledIR(irJSON []byte, catalog EndpointCatalog, policy *CheckPolicy) (*ExecutionPlan, string, error) {
	if _, err := resolveCheckPolicy(policy); err != nil {
		return nil, "", err
	}
	jcs, err := canonicalizeJCS(irJSON)
	if err != nil {
		return nil, "", fmt.Errorf("flowlang: invalid FlowIR JSON: %w", err)
	}
	var ir canonicalClosureIR
	if err := json.Unmarshal(jcs, &ir); err != nil {
		return nil, "", fmt.Errorf("flowlang: decode FlowIR: %w", err)
	}
	if ir.Version != "v1" || ir.FlowName == "" {
		return nil, "", fmt.Errorf("flowlang: unsupported FlowIR version %q or empty flow_name", ir.Version)
	}
	if catalog != nil {
		for id, snap := range ir.Endpoints {
			ep, ok := catalog.LookupEndpoint(id)
			if !ok {
				return nil, "", fmt.Errorf("flowlang: FlowIR endpoint %q missing in catalog", id)
			}
			if ep.Effect != snap.Effect {
				return nil, "", fmt.Errorf("flowlang: FlowIR endpoint %q effect drift (%s vs %s)", id, snap.Effect, ep.Effect)
			}
		}
	}
	sum := sha256.Sum256(jcs)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	return &ExecutionPlan{FlowName: ir.FlowName, HasCommit: ir.Commit != nil, IRDigest: digest}, digest, nil
}

func semanticAnnsToIR(anns []AnnotationSpec) []irSemanticAnn {
	var out []irSemanticAnn
	reg := DefaultAnnotations()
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
