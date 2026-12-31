package flowlang

import "fmt"

func normalizeFlowSteps(fl *FlowDecl) []FlowStep {
	if fl == nil {
		return nil
	}
	if len(fl.Steps) > 0 {
		return fl.Steps
	}
	steps := make([]FlowStep, 0, len(fl.Fetches)+len(fl.Views))
	for i := range fl.Fetches {
		fd := fl.Fetches[i]
		steps = append(steps, FlowStep{Kind: "fetch", Fetch: &fd})
	}
	for i := range fl.Views {
		vd := fl.Views[i]
		steps = append(steps, FlowStep{Kind: "view", View: &vd})
	}
	return steps
}

func buildExplicitFetchStages(steps []FlowStep) [][]FetchDecl {
	var stages [][]FetchDecl
	for _, st := range steps {
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil {
				stages = append(stages, []FetchDecl{*st.Fetch})
			}
		case "parallel":
			if st.Parallel != nil && len(st.Parallel.Fetches) > 0 {
				branch := make([]FetchDecl, len(st.Parallel.Fetches))
				copy(branch, st.Parallel.Fetches)
				stages = append(stages, branch)
			}
		}
	}
	return stages
}

func (fc *flowChecker) checkOrderedSteps(steps []FlowStep) {
	for _, st := range steps {
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil {
				fc.checkFetch(*st.Fetch)
			}
		case "parallel":
			if st.Parallel != nil {
				fc.checkParallel(*st.Parallel)
			}
		case "let":
			if st.Let != nil {
				fc.checkLet(*st.Let)
			}
		case "view":
			if st.View != nil {
				fc.checkView(*st.View)
			}
		}
	}
}

func (fc *flowChecker) checkParallel(pd ParallelDecl) {
	fc.usedFeatures["flow.parallel"] = true
	if len(pd.Fetches) == 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeSyntaxUnexpected, pd.Span, "parallel block must contain at least one fetch", ""))
		return
	}
	if pd.Concurrency < 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, pd.Span, fmt.Sprintf("parallel concurrency must be >= 0, got %d", pd.Concurrency), ""))
	}
	if pd.TimeoutMs < 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, pd.Span, fmt.Sprintf("parallel timeout_ms must be >= 0, got %d", pd.TimeoutMs), ""))
	}
	if pd.OnError != "" && pd.OnError != "fail_fast" && pd.OnError != "settle" {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, pd.Span, fmt.Sprintf("invalid parallel on_error %q (expected fail_fast or settle)", pd.OnError), ""))
	}

	siblingSet := make(map[string]FetchDecl, len(pd.Fetches))
	for _, fd := range pd.Fetches {
		if _, dup := siblingSet[fd.ID]; dup {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, fd.Span, fmt.Sprintf("duplicate fetch %q inside parallel block", fd.ID), ""))
		}
		siblingSet[fd.ID] = fd
	}
	// Reject any reference between sibling branches inside the same parallel block
	for _, fd := range pd.Fetches {
		for _, dep := range collectFetchDeps(fd, siblingSet) {
			fc.diags = append(fc.diags, newErrorDiag(
				CodeCycleDAG,
				fd.Span,
				fmt.Sprintf("parallel branch %q cannot depend on sibling branch %q", fd.ID, dep),
				"move dependent fetch after the parallel { ... } block so it runs sequentially",
			))
		}
	}

	// Snapshot outer fetchTypes so siblings cannot see each other during type-checking
	savedFetches := make(map[string]*Type, len(fc.fetchTypes))
	for k, v := range fc.fetchTypes {
		savedFetches[k] = v
	}
	branchResults := make(map[string]*Type, len(pd.Fetches))
	for _, fd := range pd.Fetches {
		fc.fetchTypes = cloneTypeMap(savedFetches)
		if fc.isFlowSymbolTaken(fd.ID) {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, fd.Span, fmt.Sprintf("duplicate fetch %q", fd.ID), ""))
			continue
		}
		fc.checkFetch(fd)
		outT := fc.fetchTypes[fd.ID]
		if pd.OnError == "settle" && outT != nil {
			outT = outT.AsNullable()
		}
		branchResults[fd.ID] = outT
	}
	fc.fetchTypes = savedFetches
	for id, t := range branchResults {
		fc.fetchTypes[id] = t
	}
}

func cloneTypeMap(in map[string]*Type) map[string]*Type {
	out := make(map[string]*Type, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (fc *flowChecker) checkLet(ld LetDecl) {
	fc.usedFeatures["flow.let"] = true
	if ReservedNamespaces[ld.ID] {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolShadowing, ld.Span, fmt.Sprintf("let %q shadows reserved namespace", ld.ID), "choose a non-reserved identifier"))
		return
	}
	if fc.isFlowSymbolTaken(ld.ID) {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, ld.Span, fmt.Sprintf("duplicate symbol %q in let declaration", ld.ID), ""))
		return
	}
	if ld.Expr != nil {
		scope := newExprScope(fc.baseFlowVars(), nil, nil)
		fc.letTypes[ld.ID] = fc.inferExpr(ld.Expr, scope)
		return
	}
	localVars := fc.baseFlowVars()
	fields := make(map[string]FieldSpec, len(ld.Fields))
	seenField := make(map[string]bool, len(ld.Fields))
	for _, f := range ld.Fields {
		if seenField[f.Key] {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, f.Span, fmt.Sprintf("duplicate field %q in let %q", f.Key, ld.ID), ""))
			continue
		}
		seenField[f.Key] = true
		ft := fc.inferExpr(f.Val, newExprScope(localVars, nil, nil))
		localVars[f.Key] = ft
		fields[f.Key] = FieldSpec{
			Type:        ft,
			Optional:    ft.Nullable,
			Sensitivity: ft.Sensitivity,
			Opaque:      ft.Opaque,
		}
	}
	fc.letTypes[ld.ID] = NewObjectType("", fields)
}

func (fc *flowChecker) isFlowSymbolTaken(id string) bool {
	if _, ok := fc.fetchTypes[id]; ok {
		return true
	}
	if _, ok := fc.viewTypes[id]; ok {
		return true
	}
	if _, ok := fc.letTypes[id]; ok {
		return true
	}
	return false
}
