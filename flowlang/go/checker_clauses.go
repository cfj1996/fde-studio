package flowlang

import (
	"fmt"
	"strings"
)

func (fc *flowChecker) baseFlowVars() StaticEnv {
	vars := StaticEnv{"input": fc.inputType}
	fetchFields := make(map[string]FieldSpec, len(fc.fetchTypes))
	for k, t := range fc.fetchTypes {
		vars[k] = t
		fetchFields[k] = FieldSpec{Type: t, Optional: t.Nullable}
	}
	vars["fetch"] = NewObjectType("FetchScope", fetchFields)
	for k, t := range fc.viewTypes {
		vars[k] = t
	}
	for k, t := range fc.letTypes {
		vars[k] = t
	}
	if fc.commitType != nil {
		vars["commit"] = fc.commitType
	}
	return vars
}

func (fc *flowChecker) checkFetch(fd FetchDecl) {
	fc.diags = append(fc.diags, validateAnnotations(fd.Annotations, AnnTargetField, nil, fc.annotations)...)
	if fc.isFlowSymbolTaken(fd.ID) {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, fd.Span, fmt.Sprintf("duplicate fetch %q", fd.ID), ""))
		return
	}
	ep, ok := fc.catalog.LookupEndpoint(fd.EndpointID)
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, fd.Span, fmt.Sprintf("unknown endpoint %q in fetch %q", fd.EndpointID, fd.ID), "import the .api file declaring this endpoint"))
		fc.fetchTypes[fd.ID] = AnyType()
		return
	}
	fc.usedEndpoints[ep.ID] = ep
	if ep.Effect != EffectRead {
		fc.diags = append(fc.diags, newErrorDiag(CodeSecEffect, fd.Span, fmt.Sprintf("fetch %q cannot call non-read endpoint %q (effect: %s)", fd.ID, ep.ID, ep.Effect), "only effect: read endpoints are allowed in fetch; move writes to top-level commit"))
	}
	for _, ann := range ep.Annotations {
		if ann.Name == "deprecated" {
			fc.diags = append(fc.diags, newWarnDiag(CodeWarnDeprecated, fd.Span, fmt.Sprintf("endpoint %q is deprecated", ep.ID), ""))
		}
	}

	scope := newExprScope(fc.baseFlowVars(), nil, nil)
	if fd.When != nil {
		wt := fc.inferExpr(fd.When, scope)
		fc.requireBool(fd.When.GetSpan(), wt, "fetch.when")
		scope = scope.withNarrowed(extractNonNullWhenTrue(fd.When))
	}
	if fd.TimeoutMs < 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, fd.Span, fmt.Sprintf("fetch %q timeout_ms must be >= 0, got %d", fd.ID, fd.TimeoutMs), ""))
	}
	if fd.OnError != "" && fd.OnError != "fail" && fd.OnError != "null" {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fd.Span, fmt.Sprintf("invalid fetch on_error %q (expected fail or null)", fd.OnError), ""))
	}

	if fd.Paginate != nil {
		fc.usedFeatures["fetch.paginate"] = true
		if fd.Paginate.MaxPages <= 0 {
			fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, fd.Paginate.Span, fmt.Sprintf("fetch %q paginate requires max_pages > 0", fd.ID), "set paginate { max_pages: 10 }"))
		}
	}
	if fd.ForEachBatch != nil {
		fc.usedFeatures["fetch.for_each_batch"] = true
		batchElem := fc.checkForEachBatch(fd)
		scope.vars["batch"] = ListType(batchElem)
	}

	fc.checkWithAgainstInput(fd.With, ep, scope, fd.Span)

	outType := ep.Output.Clone()
	if fd.Paginate != nil {
		elem := outType
		if outType.Kind == KindList && outType.Elem != nil {
			elem = outType.Elem
		}
		outType = NewPaginatedMetaType(elem)
	}
	if len(fd.Transform) > 0 {
		outType = fc.checkFetchTransform(fd, outType)
	}
	if fd.When != nil || fd.OnError == "null" {
		outType = outType.AsNullable()
	}
	fc.fetchTypes[fd.ID] = outType
}

func (fc *flowChecker) checkForEachBatch(fd FetchDecl) *Type {
	fb := fd.ForEachBatch
	if fb.BatchSize <= 0 || fb.MaxBatches <= 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, fb.Span, fmt.Sprintf("for_each_batch on %q requires batch_size > 0 and max_batches > 0", fd.ID), ""))
	}
	if fb.Concurrency <= 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetUnbounded, fb.Span, fmt.Sprintf("for_each_batch on %q requires concurrency > 0", fd.ID), ""))
	}
	if fb.OnOverflow != "" && fb.OnOverflow != "error" && fb.OnOverflow != "truncate" {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fb.Span, fmt.Sprintf("invalid on_overflow %q (expected error or truncate)", fb.OnOverflow), ""))
	}
	srcType, ok := fc.lookupSourceType(fb.From)
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, fb.Span, fmt.Sprintf("for_each_batch source %q not found", fb.From), ""))
		return AnyType()
	}
	rowType := unwrapRowType(srcType)
	pickedType := fc.resolvePathType(rowType, fb.Pick, fb.Span)
	// pick automatically skips null/empty values -> narrowed to non-null T!
	return pickedType.AsNonNull()
}

func (fc *flowChecker) checkWithAgainstInput(with *ObjectLitExpr, ep *EndpointSpec, scope *exprScope, fallback Span) {
	provided := make(map[string]*Type)
	spans := make(map[string]Span)
	if with != nil {
		for _, f := range with.Fields {
			provided[f.Key] = fc.inferExpr(f.Val, scope)
			spans[f.Key] = f.Span
		}
	}
	if ep.Input == nil {
		return
	}
	for k, spec := range ep.Input.Fields {
		pt, ok := provided[k]
		if !ok {
			if !spec.Optional && !spec.HasDefault && !spec.Type.Nullable {
				fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fallback, fmt.Sprintf("missing required parameter %q for endpoint %q", k, ep.ID), ""))
			}
			continue
		}
		switch CheckAssignable(pt, spec.Type) {
		case AssignNullableViolation:
			fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, spans[k], fmt.Sprintf("cannot pass nullable '%s' to required field '%s: %s' of '%s'", pt.String(), k, spec.Type.String(), ep.ID), "use '??' fallback or guard with 'when: ... != null'"))
		case AssignMismatch:
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, spans[k], fmt.Sprintf("parameter %q of '%s' expects %s, got %s", k, ep.ID, spec.Type.String(), pt.String()), ""))
		case AssignDynamicWarning:
			fc.diags = append(fc.diags, newWarnDiag(CodeWarnDynamicAny, spans[k], fmt.Sprintf("dynamic 'any' passed to parameter %q of '%s'", k, ep.ID), ""))
		}
	}
	for k, sp := range spans {
		if _, exists := ep.Input.Fields[k]; !exists {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, sp, fmt.Sprintf("unknown parameter %q for endpoint %q", k, ep.ID), ""))
		}
	}
}

func (fc *flowChecker) checkFetchTransform(fd FetchDecl, outType *Type) *Type {
	rowT := unwrapRowType(outType)
	newRowT := fc.checkClauses(rowT, fd.Transform)
	if outType.IsPaginated {
		return NewPaginatedMetaType(newRowT)
	}
	return ListType(newRowT)
}

func (fc *flowChecker) checkView(vd ViewDecl) {
	if fc.isFlowSymbolTaken(vd.ID) {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, vd.Span, fmt.Sprintf("duplicate view %q", vd.ID), ""))
		return
	}
	srcT, ok := fc.lookupSourceType(vd.Source)
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, vd.Span, fmt.Sprintf("view %q references unknown source %q", vd.ID, vd.Source), ""))
		fc.viewTypes[vd.ID] = ListType(AnyType())
		return
	}
	rowT := fc.checkClauses(unwrapRowType(srcT), vd.Clauses)
	fc.viewTypes[vd.ID] = ListType(rowT)
}

func (fc *flowChecker) checkOutput(out *OutputDecl) *Type {
	if out.Object != nil {
		return fc.inferObjectLit(out.Object, newExprScope(fc.baseFlowVars(), nil, nil))
	}
	srcT, ok := fc.lookupSourceType(out.Source)
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, out.Span, fmt.Sprintf("output references unknown source %q", out.Source), ""))
		return ListType(AnyType())
	}
	rowT := fc.checkClauses(unwrapRowType(srcT), out.Clauses)
	return ListType(rowT)
}

func (fc *flowChecker) checkClauses(rowType *Type, clauses []Clause) *Type {
	cur := rowType.Clone()
	narrowed := make(map[string]bool)
	for _, cl := range clauses {
		rowObj := cur
		if rowObj.Kind != KindObject {
			rowObj = nil
		}
		scope := newExprScope(fc.baseFlowVars(), rowObj, narrowed)
		switch c := cl.(type) {
		case *WhereClause:
			fc.usedFeatures["clause.where"] = true
			ct := fc.inferExpr(c.Cond, scope)
			fc.requireBool(c.Cond.GetSpan(), ct, "where")
			for _, p := range extractNonNullWhenTrue(c.Cond) {
				narrowed[p] = true
			}
		case *AttachClause:
			if c.Many {
				fc.usedFeatures["clause.attach_many"] = true
			} else {
				fc.usedFeatures["clause.attach"] = true
			}
			cur = fc.checkAttachClause(cur, c)
		case *DeriveClause:
			fc.usedFeatures["clause.derive"] = true
			cur = fc.checkDeriveClause(cur, c, scope)
		case *SelectClause:
			fc.usedFeatures["clause.select"] = true
			cur = fc.inferObjectLit(c.Fields, scope)
			narrowed = make(map[string]bool)
		case *OmitClause:
			fc.usedFeatures["clause.omit"] = true
			cur = fc.checkOmitClause(cur, c)
		case *DistinctClause:
			fc.usedFeatures["clause.distinct"] = true
			if len(c.ByPath) > 0 {
				fc.resolvePathType(cur, c.ByPath, c.Span)
			}
		case *SortClause:
			fc.usedFeatures["clause.sort"] = true
			for _, it := range c.Items {
				fc.inferExpr(it.Expr, scope)
			}
		case *TakeClause:
			fc.usedFeatures["clause.take"] = true
			tt := fc.inferExpr(c.Count, scope)
			if r := CheckAssignable(tt, IntType()); r == AssignMismatch || r == AssignNullableViolation {
				fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Count.GetSpan(), fmt.Sprintf("take expects int, got %s", tt.String()), ""))
			}
		case *SkipClause:
			fc.usedFeatures["clause.skip"] = true
			fc.checkSkipClause(c, scope)
		case *GroupByClause:
			fc.usedFeatures["clause.group_by"] = true
			cur = fc.checkGroupByClause(cur, c, scope)
			narrowed = make(map[string]bool)
		case *FlattenClause:
			fc.usedFeatures["clause.flatten"] = true
			cur = fc.checkFlattenClause(cur, c)
		case *WindowClause:
			fc.usedFeatures["clause.window"] = true
			cur = fc.checkWindowClause(cur, c, scope)
		}
	}
	return cur
}

func (fc *flowChecker) checkAttachClause(rowType *Type, c *AttachClause) *Type {
	targetT, ok := fc.lookupSourceType(c.Target)
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, c.Span, fmt.Sprintf("attach target %q not found", c.Target), ""))
		return rowType
	}
	rightRow := unwrapRowType(targetT)
	lk := fc.resolvePathType(rowType, c.LeftKey, c.Span)
	rk := fc.resolvePathType(rightRow, c.RightKey, c.Span)
	if lk.Kind != KindAny && rk.Kind != KindAny && lk.Kind != rk.Kind {
		fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, c.Span, fmt.Sprintf("attach key type mismatch: %s (%s) == %s (%s)", strings.Join(c.LeftKey, "."), lk.String(), strings.Join(c.RightKey, "."), rk.String()), ""))
	}
	out := rowType.Clone()
	if out.Kind != KindObject {
		return out
	}
	if _, exists := out.Fields[c.Alias]; exists {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, c.Span, fmt.Sprintf("attach alias %q collides with existing field on row", c.Alias), "choose a distinct alias name"))
		return out
	}
	if c.Many {
		out.Fields[c.Alias] = FieldSpec{Type: ListType(rightRow)}
	} else {
		out.Fields[c.Alias] = FieldSpec{Type: rightRow.AsNullable(), Optional: true}
	}
	return out
}

func (fc *flowChecker) checkDeriveClause(rowType *Type, c *DeriveClause, scope *exprScope) *Type {
	out := rowType.Clone()
	if out.Kind != KindObject {
		return out
	}
	if out.Fields == nil {
		out.Fields = make(map[string]FieldSpec)
	}
	for _, f := range c.Fields.Fields {
		ft := fc.inferExpr(f.Val, scope)
		out.Fields[f.Key] = FieldSpec{Type: ft, Optional: ft.Nullable, Sensitivity: ft.Sensitivity, Opaque: ft.Opaque}
	}
	return out
}

func (fc *flowChecker) checkOmitClause(rowType *Type, c *OmitClause) *Type {
	out := rowType.Clone()
	for _, path := range c.Paths {
		if fc.omitTypePath(out, path) {
			fc.taintTraces = append(fc.taintTraces, TaintTrace{
				FieldPath:   strings.Join(path, "."),
				Disposition: "omitted",
			})
		}
	}
	return out
}

func (fc *flowChecker) omitTypePath(t *Type, path []string) bool {
	if t == nil || len(path) == 0 || t.Kind != KindObject {
		return false
	}
	if len(path) == 1 {
		f, ok := t.Fields[path[0]]
		if !ok {
			return false
		}
		delete(t.Fields, path[0])
		return f.Sensitivity.IsSensitive() || (f.Type != nil && f.Type.Sensitivity.IsSensitive())
	}
	child, ok := t.Fields[path[0]]
	if !ok || child.Type == nil {
		return false
	}
	childClone := child.Type.Clone()
	cleared := fc.omitTypePath(childClone, path[1:])
	child.Type = childClone
	t.Fields[path[0]] = child
	return cleared
}

func (fc *flowChecker) checkRule(rd RuleDecl) {
	scope := newExprScope(fc.baseFlowVars(), nil, nil)
	ct := fc.inferExpr(rd.Check, scope)
	fc.requireBool(rd.Check.GetSpan(), ct, fmt.Sprintf("rule %q", rd.ID))
	if rd.Message != nil {
		mt := fc.inferExpr(rd.Message, scope)
		if r := CheckAssignable(mt, StringType()); r == AssignMismatch || r == AssignNullableViolation {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, rd.Message.GetSpan(), fmt.Sprintf("rule %q message must be string, got %s", rd.ID, mt.String()), ""))
		}
		if mt.Sensitivity.IsSensitive() {
			fc.recordTaintExposure(rd.Message.GetSpan(), "rules."+rd.ID+".message", mt.Sensitivity)
		}
	}
}

func (fc *flowChecker) checkCommit(cd *CommitDecl) {
	fc.usedFeatures["commit"] = true
	ep, ok := fc.catalog.LookupEndpoint(cd.EndpointID)
	if !ok {
		fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, cd.Span, fmt.Sprintf("unknown commit endpoint %q", cd.EndpointID), ""))
		return
	}
	fc.usedEndpoints[ep.ID] = ep
	scope := newExprScope(fc.baseFlowVars(), nil, nil)
	if cd.When != nil {
		wt := fc.inferExpr(cd.When, scope)
		fc.requireBool(cd.When.GetSpan(), wt, "commit.when")
		scope = scope.withNarrowed(extractNonNullWhenTrue(cd.When))
	}
	fc.checkWithAgainstInput(cd.With, ep, scope, cd.Span)
}

func (fc *flowChecker) checkWorstCaseBudget(stages [][]FetchDecl) {
	reads := 0
	for _, st := range stages {
		for _, fd := range st {
			reads += worstCaseFetchCalls(fd)
		}
	}
	if reads > fc.policy.MaxReadCalls {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, fc.file.Flow.Span, fmt.Sprintf("worst-case read calls %d exceeds policy max_read_calls (%d)", reads, fc.policy.MaxReadCalls), "reduce max_pages/max_batches or use distinct+batch"))
	}
	writes := 0
	if fc.file.Flow.Commit != nil {
		writes = 1
	}
	if writes > fc.policy.MaxWriteCalls {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, fc.file.Flow.Commit.Span, fmt.Sprintf("worst-case write calls %d exceeds policy max_write_calls (%d)", writes, fc.policy.MaxWriteCalls), ""))
	}
}

func (fc *flowChecker) auditOutputSensitivity(outType *Type, span Span) {
	var walk func(prefix string, t *Type)
	walk = func(prefix string, t *Type) {
		if t == nil {
			return
		}
		if t.Sensitivity.IsSensitive() && t.Kind != KindObject && t.Kind != KindList {
			fc.recordTaintExposure(span, prefix, t.Sensitivity)
			return
		}
		if t.Kind == KindList {
			walk(prefix+"[]", t.Elem)
			return
		}
		if t.Kind == KindObject {
			for k, f := range t.Fields {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				sens := MaxSensitivity(f.Sensitivity, f.Type.Sensitivity)
				if sens.IsSensitive() && f.Type.Kind != KindObject && f.Type.Kind != KindList {
					fc.recordTaintExposure(span, p, sens)
					continue
				}
				walk(p, f.Type)
			}
		}
	}
	walk("output", outType)
}

func (fc *flowChecker) recordTaintExposure(span Span, path string, sens Sensitivity) {
	fc.taintTraces = append(fc.taintTraces, TaintTrace{
		FieldPath:   path,
		Sensitivity: sens,
		Disposition: "exposed",
	})
	msg := fmt.Sprintf("sensitive field %q (@%s) reaches output/message without omit or mask", path, sens)
	help := "add 'omit [...]' or wrap with mask()/mask_phone()/mask_email()"
	if fc.policy.TaintPolicy == TaintWarn {
		fc.diags = append(fc.diags, newWarnDiag(CodeWarnTaint, span, msg, help))
	} else {
		fc.diags = append(fc.diags, newErrorDiag(CodeSecTaintExposed, span, msg, help))
	}
}

func (fc *flowChecker) lookupSourceType(name string) (*Type, bool) {
	if t, ok := fc.viewTypes[name]; ok {
		return t, true
	}
	if t, ok := fc.letTypes[name]; ok {
		return t, true
	}
	if t, ok := fc.fetchTypes[name]; ok {
		return t, true
	}
	return nil, false
}

func (fc *flowChecker) resolvePathType(base *Type, path []string, span Span) *Type {
	cur := base
	for _, seg := range path {
		if cur == nil || cur.Kind == KindAny {
			return AnyType()
		}
		if cur.Kind != KindObject {
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, span, fmt.Sprintf("cannot resolve %q on non-object %s", seg, cur.String()), ""))
			return AnyType()
		}
		f, ok := cur.Fields[seg]
		if !ok {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, span, fmt.Sprintf("field %q not found on %s", seg, cur.String()), ""))
			return AnyType()
		}
		cur = f.Type.WithSensitivity(f.Sensitivity)
	}
	return cur
}

func unwrapRowType(t *Type) *Type {
	if t == nil {
		return AnyType()
	}
	if t.IsPaginated {
		if items, ok := t.Fields["items"]; ok && items.Type != nil && items.Type.Elem != nil {
			return items.Type.Elem
		}
	}
	if t.Kind == KindList && t.Elem != nil {
		return t.Elem
	}
	return t
}

func worstCaseFetchCalls(fd FetchDecl) int {
	if fd.ForEachBatch != nil && fd.ForEachBatch.MaxBatches > 0 {
		return fd.ForEachBatch.MaxBatches
	}
	if fd.Paginate != nil && fd.Paginate.MaxPages > 0 {
		return fd.Paginate.MaxPages
	}
	return 1
}
