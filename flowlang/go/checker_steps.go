package flowlang

import "fmt"

func normalizeFlowSteps(fl *FlowDecl) []FlowStep {
	if fl == nil {
		return nil
	}
	if len(fl.Steps) > 0 {
		return fl.Steps
	}
	steps := make([]FlowStep, 0, len(fl.Fetches)+len(fl.Views)+1)
	for i := range fl.Fetches {
		fd := fl.Fetches[i]
		steps = append(steps, FlowStep{Kind: "fetch", Fetch: &fd})
	}
	for i := range fl.Views {
		vd := fl.Views[i]
		steps = append(steps, FlowStep{Kind: "view", View: &vd})
	}
	if len(fl.Rules) > 0 {
		steps = append(steps, FlowStep{Kind: "rules", Rules: fl.Rules})
	}
	return steps
}

func collectDegradableFetches(steps []FlowStep) map[string]bool {
	out := make(map[string]bool)
	for _, st := range steps {
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil && st.Fetch.OnError == "null" {
				out[st.Fetch.ID] = true
			}
		case "parallel":
			if st.Parallel == nil {
				continue
			}
			groupDegradable := st.Parallel.OnError == "settle" || st.Parallel.MinOK > 0
			for _, fd := range st.Parallel.Fetches {
				if groupDegradable || fd.OnError == "null" {
					out[fd.ID] = true
				}
			}
		}
	}
	return out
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
		case "rules":
			fc.checkRulesStep(st.Rules)
		case "return":
			if st.Return != nil {
				fc.checkReturnStep(*st.Return)
			}
		case "use":
			if st.Use != nil {
				fc.checkUse(*st.Use)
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
	fc.validateParallelOptions(pd)

	siblingSet := make(map[string]FetchDecl, len(pd.Fetches))
	for _, fd := range pd.Fetches {
		if _, dup := siblingSet[fd.ID]; dup {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, fd.Span, fmt.Sprintf("duplicate fetch %q inside parallel block", fd.ID), ""))
		}
		siblingSet[fd.ID] = fd
	}
	for _, fd := range pd.Fetches {
		for _, dep := range collectFetchDeps(fd, siblingSet) {
			fc.diags = append(fc.diags, newErrorDiag(
				CodeCycleDAG, fd.Span,
				fmt.Sprintf("parallel branch %q cannot depend on sibling branch %q", fd.ID, dep),
				"move dependent fetch after the parallel { ... } block so it runs sequentially",
			))
		}
	}

	savedFetches := cloneTypeMap(fc.fetchTypes)
	branchResults := make(map[string]*Type, len(pd.Fetches))
	widenAll := pd.OnError == "settle" || pd.MinOK > 0
	for _, fd := range pd.Fetches {
		fc.fetchTypes = cloneTypeMap(savedFetches)
		if fc.isFlowSymbolTaken(fd.ID) {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, fd.Span, fmt.Sprintf("duplicate fetch %q", fd.ID), ""))
			continue
		}
		fc.checkFetch(fd)
		outT := fc.fetchTypes[fd.ID]
		if widenAll && outT != nil {
			outT = outT.AsNullable()
		}
		branchResults[fd.ID] = outT
	}
	fc.fetchTypes = savedFetches
	for id, t := range branchResults {
		fc.fetchTypes[id] = t
	}
}

func (fc *flowChecker) validateParallelOptions(pd ParallelDecl) {
	if pd.Concurrency < 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, pd.Span, fmt.Sprintf("parallel concurrency must be >= 0, got %d", pd.Concurrency), ""))
	}
	if pd.TimeoutMs < 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, pd.Span, fmt.Sprintf("parallel timeout_ms must be >= 0, got %d", pd.TimeoutMs), ""))
	}
	if pd.OnError != "" && pd.OnError != "fail_fast" && pd.OnError != "settle" {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, pd.Span, fmt.Sprintf("invalid parallel on_error %q (expected fail_fast or settle)", pd.OnError), ""))
	}
	if pd.MinOK < 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, pd.Span, fmt.Sprintf("parallel min_ok must be >= 0, got %d", pd.MinOK), ""))
	}
	if pd.MinOK > len(pd.Fetches) {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, pd.Span, fmt.Sprintf("parallel min_ok (%d) exceeds branch count (%d)", pd.MinOK, len(pd.Fetches)), ""))
	}
	if pd.MinOK > 0 {
		fc.usedFeatures["flow.parallel.min_ok"] = true
		if pd.OnError == "settle" {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, pd.Span, "parallel min_ok cannot be combined with on_error: settle", "remove on_error: settle when using min_ok"))
		}
		for _, fd := range pd.Fetches {
			if fd.OnError == "null" {
				fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fd.Span, fmt.Sprintf("fetch %q cannot set on_error: null inside a parallel min_ok block", fd.ID), "remove branch on_error: null when parent parallel uses min_ok"))
			}
		}
	}
}

func (fc *flowChecker) checkRulesStep(rules []RuleDecl) {
	for _, rd := range rules {
		fc.checkRule(rd)
		fc.narrowFlowVars(extractNonNullWhenTrue(rd.Check))
	}
}

func (fc *flowChecker) checkReturnStep(ret ReturnStep) {
	fc.usedFeatures["flow.return_when"] = true
	scope := newExprScope(fc.baseFlowVars(), nil, nil)
	condT := fc.inferExpr(ret.When, scope)
	fc.requireBool(ret.When.GetSpan(), condT, "return.when")
	valScope := scope.withNarrowed(extractNonNullWhenTrue(ret.When))
	valT := fc.inferExpr(ret.Value, valScope)
	if !fc.isSubflow {
		fc.auditOutputSensitivity(valT, ret.Span)
	}
	fc.earlyReturns = append(fc.earlyReturns, earlyReturnSpec{typ: valT, span: ret.Span})
	fc.narrowFlowVars(extractNonNullWhenFalse(ret.When))
}

func (fc *flowChecker) narrowFlowVars(paths []string) {
	for _, p := range paths {
		if t, ok := fc.fetchTypes[p]; ok && t != nil && t.Nullable {
			fc.fetchTypes[p] = t.AsNonNull()
		}
		if t, ok := fc.letTypes[p]; ok && t != nil && t.Nullable {
			fc.letTypes[p] = t.AsNonNull()
		}
		if t, ok := fc.viewTypes[p]; ok && t != nil && t.Nullable {
			fc.viewTypes[p] = t.AsNonNull()
		}
		if t, ok := fc.useTypes[p]; ok && t != nil && t.Nullable {
			fc.useTypes[p] = t.AsNonNull()
		}
	}
}

func (fc *flowChecker) unifyEarlyReturns(mainOut *Type) *Type {
	unified := mainOut
	for _, er := range fc.earlyReturns {
		var errMsg string
		unified, errMsg = unifyOutputTypes(unified, er.typ)
		if errMsg != "" {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, er.span, "return when output is incompatible with flow output: "+errMsg, "align field names and types with the main output block"))
		}
	}
	return unified
}

func unifyOutputTypes(a, b *Type) (*Type, string) {
	if a == nil || a.Kind == KindAny {
		return b, ""
	}
	if b == nil || b.Kind == KindAny {
		return a, ""
	}
	if a.Kind == KindNull {
		return b.AsNullable(), ""
	}
	if b.Kind == KindNull {
		return a.AsNullable(), ""
	}
	if a.Kind == KindObject && b.Kind == KindObject {
		return unifyObjectOutputTypes(a, b)
	}
	if a.Kind == KindList && b.Kind == KindList {
		elem, errMsg := unifyOutputTypes(a.Elem, b.Elem)
		if errMsg != "" {
			return a, errMsg
		}
		res := ListType(elem)
		if a.Nullable || b.Nullable {
			res = res.AsNullable()
		}
		return res, ""
	}
	if a.Kind == b.Kind {
		res := a.Clone()
		if b.Nullable {
			res.Nullable = true
		}
		return res, ""
	}
	if (a.Kind == KindInt && b.Kind == KindDecimal) || (a.Kind == KindDecimal && b.Kind == KindInt) {
		res := DecimalType()
		if a.Nullable || b.Nullable {
			res = res.AsNullable()
		}
		return res, ""
	}
	return a, fmt.Sprintf("type mismatch (%s vs %s)", a.String(), b.String())
}

func unifyObjectOutputTypes(a, b *Type) (*Type, string) {
	fields := make(map[string]FieldSpec, len(a.Fields)+len(b.Fields))
	for k, fa := range a.Fields {
		if fb, ok := b.Fields[k]; ok {
			ut, errMsg := unifyOutputTypes(fa.Type, fb.Type)
			if errMsg != "" {
				return a, fmt.Sprintf("field %q: %s", k, errMsg)
			}
			fields[k] = FieldSpec{Type: ut, Optional: fa.Optional || fb.Optional || ut.Nullable}
		} else {
			ft := fa.Type.AsNullable()
			fields[k] = FieldSpec{Type: ft, Optional: true}
		}
	}
	for k, fb := range b.Fields {
		if _, ok := a.Fields[k]; !ok {
			ft := fb.Type.AsNullable()
			fields[k] = FieldSpec{Type: ft, Optional: true}
		}
	}
	res := NewObjectType(a.Name, fields)
	if a.Nullable || b.Nullable {
		res = res.AsNullable()
	}
	return res, ""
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
	if _, ok := fc.useTypes[id]; ok {
		return true
	}
	return false
}
