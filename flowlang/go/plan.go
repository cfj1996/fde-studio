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
	Subflows            []PlanSubflow     `json:"subflows,omitempty"`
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
	stages, subflows, worstRead, worstWrite := buildPlanStages(cf)
	return &ExecutionPlan{
		FlowName:            fl.Name,
		Title:               extractFlowTitle(fl.Annotations),
		Doc:                 fl.Doc,
		Inputs:              buildPlanInputs(cf),
		OutputType:          cf.outputType.String(),
		Stages:              stages,
		Subflows:            subflows,
		WorstCaseReadCalls:  worstRead,
		WorstCaseWriteCalls: worstWrite,
		HasCommit:           fl.Commit != nil,
		SensitiveLineage:    sortTaintTraces(cf.taintTraces),
		DynamicWarnings:     cf.dynamicWarnings,
		Dependencies:        InspectDependencies(cf),
	}, nil
}

func extractFlowTitle(anns []AnnotationSpec) string {
	for _, ann := range anns {
		if ann.Name == "title" && len(ann.Pos) > 0 && ann.Pos[0].Kind == ValString {
			return ann.Pos[0].Str
		}
	}
	return ""
}

func buildPlanInputs(cf *CheckedFlow) []PlanInput {
	inputs := make([]PlanInput, 0, len(cf.file.Flow.Inputs))
	for _, fd := range cf.file.Flow.Inputs {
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
	return inputs
}

func buildPlanStages(cf *CheckedFlow) ([][]PlanCall, []PlanSubflow, int, int) {
	steps := normalizeFlowSteps(cf.file.Flow)
	stages := make([][]PlanCall, 0, len(cf.stages)+len(cf.usedSubflows)+1)
	var subflows []PlanSubflow
	degradable := collectDegradableFetches(steps)
	worstRead := 0

	lookupEP := func(id string) *EndpointSpec {
		if ep := cf.usedEndpoints[id]; ep != nil {
			return ep
		}
		if cf.catalog != nil {
			if ep, ok := cf.catalog.LookupEndpoint(id); ok {
				return ep
			}
		}
		return nil
	}
	makeFetchCall := func(fd FetchDecl) PlanCall {
		ep := lookupEP(fd.EndpointID)
		proto, eff := "http", EffectRead
		if ep != nil {
			proto, eff = ep.Protocol, ep.Effect
		}
		wc := worstCaseFetchCalls(fd)
		worstRead += wc
		return PlanCall{
			NodeID: fd.ID, Kind: "fetch", EndpointID: fd.EndpointID,
			Protocol: proto, Effect: eff, WorstCaseCalls: wc,
			Concurrency: maxInt(1, batchConc(fd)), Degradable: degradable[fd.ID], Doc: fd.Doc,
		}
	}

	for _, st := range steps {
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil {
				stages = append(stages, []PlanCall{makeFetchCall(*st.Fetch)})
			}
		case "parallel":
			if st.Parallel != nil && len(st.Parallel.Fetches) > 0 {
				calls := make([]PlanCall, 0, len(st.Parallel.Fetches))
				for _, fd := range st.Parallel.Fetches {
					calls = append(calls, makeFetchCall(fd))
				}
				stages = append(stages, calls)
			}
		case "use":
			if st.Use != nil {
				call, info, wc := buildUsePlanStageAndInfo(cf, *st.Use)
				worstRead += wc
				stages = append(stages, []PlanCall{call})
				subflows = append(subflows, info)
			}
		}
	}
	worstWrite := 0
	if cd := cf.file.Flow.Commit; cd != nil {
		worstWrite = 1
		proto, eff := "http", EffectWrite
		if ep := lookupEP(cd.EndpointID); ep != nil {
			proto, eff = ep.Protocol, ep.Effect
		}
		stages = append(stages, []PlanCall{{
			NodeID: "commit", Kind: "commit", EndpointID: cd.EndpointID,
			Protocol: proto, Effect: eff, WorstCaseCalls: 1, Concurrency: 1, Doc: cd.Doc,
		}})
	}
	return stages, subflows, worstRead, worstWrite
}

func sortTaintTraces(in []TaintTrace) []TaintTrace {
	traces := make([]TaintTrace, len(in))
	copy(traces, in)
	sort.Slice(traces, func(i, j int) bool {
		if traces[i].FieldPath != traces[j].FieldPath {
			return traces[i].FieldPath < traces[j].FieldPath
		}
		return traces[i].Disposition < traces[j].Disposition
	})
	return traces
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
		return measureLeaf(n != nil)
	case *IdentExpr:
		return measureLeaf(n != nil)
	case *MemberExpr:
		return measureUnaryExpr(n != nil, func() Expr { return n.Object })
	case *UnaryExpr:
		return measureUnaryExpr(n != nil, func() Expr { return n.Arg })
	case *IndexExpr:
		return measureBinaryExpr(n != nil, func() (Expr, Expr) { return n.Object, n.Index })
	case *BinaryExpr:
		return measureBinaryExpr(n != nil, func() (Expr, Expr) { return n.Left, n.Right })
	case *TernaryExpr:
		if n == nil {
			return 0, 0
		}
		return measureExprSlice([]Expr{n.Cond, n.Then, n.Else})
	case *CallExpr:
		if n == nil {
			return 0, 0
		}
		return measureExprSlice(n.Args)
	case *ListLitExpr:
		if n == nil {
			return 0, 0
		}
		return measureExprSlice(n.Elems)
	case *ObjectLitExpr:
		if n == nil {
			return 0, 0
		}
		vals := make([]Expr, len(n.Fields))
		for i, f := range n.Fields {
			vals[i] = f.Val
		}
		return measureExprSlice(vals)
	case *HasExpr:
		return measureUnaryExpr(n != nil, func() Expr { return n.Target })
	case *ListCompExpr:
		return measureBinaryExpr(n != nil, func() (Expr, Expr) { return n.List, n.Body })
	default:
		return 1, 1
	}
}

func measureLeaf(nonNil bool) (int, int) {
	if !nonNil {
		return 0, 0
	}
	return 1, 1
}

func measureUnaryExpr(nonNil bool, child func() Expr) (int, int) {
	if !nonNil {
		return 0, 0
	}
	sn, sd := measureExpr(child())
	return sn + 1, sd + 1
}

func measureBinaryExpr(nonNil bool, pair func() (Expr, Expr)) (int, int) {
	if !nonNil {
		return 0, 0
	}
	l, r := pair()
	ln, ld := measureExpr(l)
	rn, rd := measureExpr(r)
	return ln + rn + 1, maxInt(ld, rd) + 1
}

func measureExprSlice(exprs []Expr) (int, int) {
	total, best := 1, 0
	for _, el := range exprs {
		an, ad := measureExpr(el)
		total += an
		if ad > best {
			best = ad
		}
	}
	return total, best + 1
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
	case *SkipClause:
		fn(c.Count)
	case *GroupByClause:
		fn(c.Fields)
	case *WindowClause:
		fn(c.Fields)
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
	case *HasExpr:
		collectCallNames(n.Target, onCall)
	case *ListCompExpr:
		collectCallNames(n.List, onCall)
		collectCallNames(n.Body, onCall)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
