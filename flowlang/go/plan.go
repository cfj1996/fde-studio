package flowlang

import (
	"errors"
	"sort"
)

// PlanInput summarizes one declared input field for human/AI review.
type PlanInput struct {
	Name        string           `json:"name"`
	Type        string           `json:"type"`
	Required    bool             `json:"required"`
	HasDefault  bool             `json:"has_default,omitempty"`
	Doc         string           `json:"doc,omitempty"`
	Annotations []AnnotationSpec `json:"annotations,omitempty"`
}

// PlanCall describes one static external call in a DAG execution stage.
type PlanCall struct {
	NodeID         string `json:"node_id"`
	Kind           string `json:"kind"` // "fetch" | "commit"
	EndpointID     string `json:"endpoint_id"`
	Protocol       string `json:"protocol"`
	Effect         Effect `json:"effect"`
	WorstCaseCalls int    `json:"worst_case_calls"`
	Concurrency    int    `json:"concurrency"`
	Degradable     bool   `json:"degradable,omitempty"`
	Doc            string `json:"doc,omitempty"`
}

// TaintTrace records the static lineage and clearance disposition of a sensitive field.
type TaintTrace struct {
	FieldPath   string      `json:"field_path"`
	Sensitivity Sensitivity `json:"sensitivity,omitempty"`
	Disposition string      `json:"disposition"` // "omitted" | "masked" | "exposed"
}

// DependencySummary lists external endpoints, engine features, and sensitive fields touched by a flow.
type DependencySummary struct {
	Endpoints       []string `json:"endpoints"`
	Features        []string `json:"features"`
	SensitiveFields []string `json:"sensitive_fields,omitempty"`
}

// ExecutionPlan is the zero-network human-auditable static plan generated at compile time.
type ExecutionPlan struct {
	FlowName            string            `json:"flow_name"`
	Title               string            `json:"title,omitempty"`
	Doc                 string            `json:"doc,omitempty"`
	Inputs              []PlanInput       `json:"inputs"`
	OutputType          string            `json:"output_type"`
	Stages              [][]PlanCall      `json:"stages"`
	WorstCaseReadCalls  int               `json:"worst_case_read_calls"`
	WorstCaseWriteCalls int               `json:"worst_case_write_calls"`
	HasCommit           bool              `json:"has_commit"`
	SensitiveLineage    []TaintTrace      `json:"sensitive_lineage,omitempty"`
	DynamicWarnings     []Diagnostic      `json:"dynamic_warnings,omitempty"`
	Dependencies        DependencySummary `json:"dependencies"`
	IRDigest            string            `json:"ir_digest"`
}

// BuildExecutionPlan constructs a deterministic ExecutionPlan from a CheckedFlow.
func BuildExecutionPlan(cf *CheckedFlow) (*ExecutionPlan, error) {
	if cf == nil || cf.file == nil || cf.file.Flow == nil {
		return nil, errors.New("flowlang: nil CheckedFlow")
	}
	fl := cf.file.Flow
	title := ""
	for _, ann := range fl.Annotations {
		if ann.Name == "title" && len(ann.Pos) > 0 && ann.Pos[0].Kind == ValString {
			title = ann.Pos[0].Str
		}
	}
	inputs := make([]PlanInput, 0, len(fl.Inputs))
	for _, fd := range fl.Inputs {
		spec := cf.inputType.Fields[fd.Name]
		inputs = append(inputs, PlanInput{
			Name:        fd.Name,
			Type:        spec.Type.String(),
			Required:    !spec.Optional && !spec.HasDefault,
			HasDefault:  spec.HasDefault,
			Doc:         fd.Doc,
			Annotations: fd.Annotations,
		})
	}

	stages := make([][]PlanCall, 0, len(cf.stages)+1)
	worstRead := 0
	for _, st := range cf.stages {
		calls := make([]PlanCall, 0, len(st))
		for _, fd := range st {
			ep := cf.usedEndpoints[fd.EndpointID]
			proto := "http"
			eff := EffectRead
			if ep != nil {
				proto = ep.Protocol
				eff = ep.Effect
			}
			wc := worstCaseFetchCalls(fd)
			worstRead += wc
			conc := 1
			if fd.ForEachBatch != nil && fd.ForEachBatch.Concurrency > 0 {
				conc = fd.ForEachBatch.Concurrency
			}
			calls = append(calls, PlanCall{
				NodeID:         fd.ID,
				Kind:           "fetch",
				EndpointID:     fd.EndpointID,
				Protocol:       proto,
				Effect:         eff,
				WorstCaseCalls: wc,
				Concurrency:    conc,
				Degradable:     fd.OnError == "null",
				Doc:            fd.Doc,
			})
		}
		stages = append(stages, calls)
	}

	worstWrite := 0
	hasCommit := fl.Commit != nil
	if hasCommit {
		worstWrite = 1
		ep := cf.usedEndpoints[fl.Commit.EndpointID]
		proto := "http"
		eff := EffectWrite
		if ep != nil {
			proto = ep.Protocol
			eff = ep.Effect
		}
		stages = append(stages, []PlanCall{{
			NodeID:         "commit",
			Kind:           "commit",
			EndpointID:     fl.Commit.EndpointID,
			Protocol:       proto,
			Effect:         eff,
			WorstCaseCalls: 1,
			Concurrency:    1,
			Doc:            fl.Commit.Doc,
		}})
	}

	traces := make([]TaintTrace, len(cf.taintTraces))
	copy(traces, cf.taintTraces)
	sort.Slice(traces, func(i, j int) bool {
		if traces[i].FieldPath != traces[j].FieldPath {
			return traces[i].FieldPath < traces[j].FieldPath
		}
		return traces[i].Disposition < traces[j].Disposition
	})

	return &ExecutionPlan{
		FlowName:            fl.Name,
		Title:               title,
		Doc:                 fl.Doc,
		Inputs:              inputs,
		OutputType:          cf.outputType.String(),
		Stages:              stages,
		WorstCaseReadCalls:  worstRead,
		WorstCaseWriteCalls: worstWrite,
		HasCommit:           hasCommit,
		SensitiveLineage:    traces,
		DynamicWarnings:     cf.dynamicWarnings,
		Dependencies:        InspectDependencies(cf),
	}, nil
}

// InspectDependencies extracts sorted endpoints, features, and touched sensitive fields.
func InspectDependencies(cf *CheckedFlow) DependencySummary {
	if cf == nil {
		return DependencySummary{}
	}
	eps := make([]string, 0, len(cf.usedEndpoints))
	for id := range cf.usedEndpoints {
		eps = append(eps, id)
	}
	sort.Strings(eps)

	feats := make([]string, 0, len(cf.usedFeatures))
	for f := range cf.usedFeatures {
		feats = append(feats, f)
	}
	sort.Strings(feats)

	sensSet := make(map[string]bool)
	for _, tr := range cf.taintTraces {
		sensSet[tr.FieldPath] = true
	}
	sens := make([]string, 0, len(sensSet))
	for k := range sensSet {
		sens = append(sens, k)
	}
	sort.Strings(sens)

	return DependencySummary{
		Endpoints:       eps,
		Features:        feats,
		SensitiveFields: sens,
	}
}

func measureExpr(e Expr) (nodes int, depth int) {
	if e == nil {
		return 0, 0
	}
	switch n := e.(type) {
	case *LiteralExpr:
		if n == nil {
			return 0, 0
		}
		return 1, 1
	case *IdentExpr:
		if n == nil {
			return 0, 0
		}
		return 1, 1
	case *MemberExpr:
		if n == nil {
			return 0, 0
		}
		sn, sd := measureExpr(n.Object)
		return sn + 1, sd + 1
	case *IndexExpr:
		if n == nil {
			return 0, 0
		}
		ln, ld := measureExpr(n.Object)
		rn, rd := measureExpr(n.Index)
		return ln + rn + 1, maxInt(ld, rd) + 1
	case *UnaryExpr:
		if n == nil {
			return 0, 0
		}
		sn, sd := measureExpr(n.Arg)
		return sn + 1, sd + 1
	case *BinaryExpr:
		if n == nil {
			return 0, 0
		}
		ln, ld := measureExpr(n.Left)
		rn, rd := measureExpr(n.Right)
		return ln + rn + 1, maxInt(ld, rd) + 1
	case *TernaryExpr:
		if n == nil {
			return 0, 0
		}
		cn, cd := measureExpr(n.Cond)
		tn, td := measureExpr(n.Then)
		en, ed := measureExpr(n.Else)
		return cn + tn + en + 1, maxInt(cd, maxInt(td, ed)) + 1
	case *CallExpr:
		if n == nil {
			return 0, 0
		}
		total, best := 1, 0
		for _, a := range n.Args {
			an, ad := measureExpr(a)
			total += an
			if ad > best {
				best = ad
			}
		}
		return total, best + 1
	case *ListLitExpr:
		if n == nil {
			return 0, 0
		}
		total, best := 1, 0
		for _, el := range n.Elems {
			an, ad := measureExpr(el)
			total += an
			if ad > best {
				best = ad
			}
		}
		return total, best + 1
	case *ObjectLitExpr:
		if n == nil {
			return 0, 0
		}
		total, best := 1, 0
		for _, f := range n.Fields {
			an, ad := measureExpr(f.Val)
			total += an
			if ad > best {
				best = ad
			}
		}
		return total, best + 1
	default:
		return 1, 1
	}
}

func visitClauseExprs(cl Clause, fn func(Expr)) {
	switch c := cl.(type) {
	case *WhereClause:
		fn(c.Cond)
	case *DeriveClause:
		fn(c.Fields)
	case *SelectClause:
		fn(c.Fields)
	case *SortClause:
		for _, it := range c.Items {
			fn(it.Expr)
		}
	case *TakeClause:
		fn(c.Count)
	}
}

func collectCallNames(e Expr, onCall func(string)) {
	if e == nil {
		return
	}
	switch n := e.(type) {
	case *CallExpr:
		onCall(n.Name)
		for _, a := range n.Args {
			collectCallNames(a, onCall)
		}
	case *MemberExpr:
		collectCallNames(n.Object, onCall)
	case *IndexExpr:
		collectCallNames(n.Object, onCall)
		collectCallNames(n.Index, onCall)
	case *UnaryExpr:
		collectCallNames(n.Arg, onCall)
	case *BinaryExpr:
		collectCallNames(n.Left, onCall)
		collectCallNames(n.Right, onCall)
	case *TernaryExpr:
		collectCallNames(n.Cond, onCall)
		collectCallNames(n.Then, onCall)
		collectCallNames(n.Else, onCall)
	case *ListLitExpr:
		for _, el := range n.Elems {
			collectCallNames(el, onCall)
		}
	case *ObjectLitExpr:
		for _, f := range n.Fields {
			collectCallNames(f.Val, onCall)
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
