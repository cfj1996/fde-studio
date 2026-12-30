package bizpack

import "fmt"

func (e *exprChecker) checkOperationExprs(ops []Operation) {
	for i, op := range ops {
		base := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		ns := sharedNamespace(op.ID)
		for j, eff := range op.Effects {
			ePath := fmt.Sprintf("%s.effects[%d].produces_key", base, j)
			e.checkOptExpr(eff.ProducesKey, ePath, ns, false, "output", "input", "commit", "data", "ctx")
		}
		prepIDs := e.checkOpPrepareExprs(op.Prepare, base+".prepare", ns)

		reqScope := append([]string{"input", "prepare", "draft", "ctx"}, prepIDs...)
		for j, req := range op.Requires {
			rPath := fmt.Sprintf("%s.requires[%s].runtime_expr", base, elemKey(req.ID, j))
			e.checkOptExpr(req.RuntimeExpr, rPath, ns, true, reqScope...)
		}
		for j, rule := range op.Rules {
			rPath := fmt.Sprintf("%s.rules[%s].expr", base, elemKey(rule.ID, j))
			e.checkReqExpr(rule.Expr, rPath, ns, true, "input", "prepare", "draft", "ctx")
		}
		if op.Precheck != nil {
			e.checkOptExpr(op.Precheck.Expect, base+".precheck.expect", ns, true,
				"input", "prepare", "precheck", "current", "before", "ctx")
		}
		if op.Commit != nil {
			e.checkOpCommitExprs(op, op.Commit, base+".commit", ns)
		}
		compIDs := e.checkOpComposeExprs(op.Compose, base+".compose", ns)

		outScope := append([]string{"input", "prepare", "draft", "commit", "readback", "steps", "data", "resp", "ctx"}, prepIDs...)
		outScope = append(outScope, compIDs...)
		e.checkOptExpr(op.OutputExpr, base+".output_expr", ns, false, outScope...)

		if op.Readback != nil {
			rbBase := base + ".readback"
			for _, k := range sortedMapKeys(op.Readback.With) {
				e.checkReqExpr(op.Readback.With[k], fmt.Sprintf("%s.with[%s]", rbBase, k), ns, false,
					"input", "prepare", "draft", "commit", "output", "data", "ctx")
			}
			e.checkOptExpr(op.Readback.Expect, rbBase+".expect", ns, true,
				"input", "prepare", "draft", "commit", "output", "readback", "data", "resp", "ctx")
		}
		for j, rec := range op.Recommend {
			rPath := fmt.Sprintf("%s.recommend[%s].when", base, elemKey(rec.ID, j))
			e.checkOptExpr(rec.When, rPath, ns, true,
				"input", "prepare", "draft", "commit", "output", "readback", "data", "ctx")
		}
	}
}

func (e *exprChecker) checkOpPrepareExprs(prep *PrepareSpec, base, ns string) []string {
	if prep == nil {
		return nil
	}
	e.checkOptExpr(prep.When, base+".when", ns, true, "input", "draft", "ctx")
	stepIDs := make([]string, 0, len(prep.Steps))
	for j, step := range prep.Steps {
		sBase := fmt.Sprintf("%s.steps[%s]", base, elemKey(step.ID, j))
		scope := append([]string{"input", "prepare", "draft", "ctx"}, stepIDs...)
		e.checkOptExpr(step.When, sBase+".when", ns, true, scope...)
		for _, k := range sortedMapKeys(step.With) {
			e.checkReqExpr(step.With[k], fmt.Sprintf("%s.with[%s]", sBase, k), ns, false, scope...)
		}
		e.checkOptExpr(step.Let, sBase+".let", ns, false, scope...)
		if step.Select != nil {
			e.checkOptExpr(step.Select.From, sBase+".select.from", ns, false, scope...)
			whereScope := append(append([]string(nil), scope...), "item")
			e.checkOptExpr(step.Select.Where, sBase+".select.where", ns, true, whereScope...)
		}
		if step.ID != "" {
			stepIDs = append(stepIDs, step.ID)
		}
	}
	return stepIDs
}

func (e *exprChecker) checkOpCommitExprs(op Operation, commit *CommitSpec, base, ns string) {
	commitScope := []string{"input", "prepare", "draft", "raw", "current", "ctx"}
	for _, k := range sortedMapKeys(commit.With) {
		e.checkReqExpr(commit.With[k], fmt.Sprintf("%s.with[%s]", base, k), ns, false, commitScope...)
	}
	for _, k := range sortedMapKeys(commit.LoadWith) {
		e.checkReqExpr(commit.LoadWith[k], fmt.Sprintf("%s.load_with[%s]", base, k), ns, false, "input", "prepare", "draft", "ctx")
	}
	e.checkOptExpr(commit.OutputExpr, base+".output_expr", ns, false,
		"input", "prepare", "draft", "data", "resp", "raw", "ctx")

	objFields := e.collectObjectAndWireFields(op.Object)
	mergeByScope := append([]string{"item", "input", "prepare", "ctx"}, objFields...)
	mergeByScope = append(mergeByScope, collectSchemaPropNames(op.Input)...)

	for j, pt := range commit.Patch {
		pBase := fmt.Sprintf("%s.patch[%d]", base, j)
		e.checkReqExpr(pt.Value, pBase+".value", ns, false, commitScope...)
		e.checkOptExpr(pt.When, pBase+".when", ns, true, commitScope...)
		e.checkOptExpr(pt.MergeBy, pBase+".merge_by", ns, false, mergeByScope...)
	}
	preserveScope := append([]string{"self", "before", "after", "raw", "readback", "prepare", "input", "ctx"}, objFields...)
	for j, pa := range commit.PreserveAssert {
		e.checkReqExpr(pa, fmt.Sprintf("%s.preserve_assert[%d]", base, j), ns, false, preserveScope...)
	}
}

func (e *exprChecker) collectObjectAndWireFields(objID string) []string {
	if e.idx == nil || objID == "" {
		return nil
	}
	var fields []string
	if obj, ok := e.idx.objects[objID]; ok {
		for k := range obj.Fields {
			fields = append(fields, k)
		}
	}
	for _, m := range e.pack.Mappings {
		if m.Object == objID {
			for dk, fm := range m.Fields {
				fields = append(fields, dk, fm.Wire)
			}
		}
	}
	return fields
}

func collectSchemaPropNames(schema *SchemaDef) []string {
	if schema == nil {
		return nil
	}
	var out []string
	for k, sub := range schema.Properties {
		out = append(out, k)
		subCopy := sub
		out = append(out, collectSchemaPropNames(&subCopy)...)
	}
	if schema.Items != nil {
		out = append(out, collectSchemaPropNames(schema.Items)...)
	}
	return out
}

func (e *exprChecker) checkOpComposeExprs(steps []ComposeStep, base, ns string) []string {
	prevStepIDs := make([]string, 0, len(steps))
	for j, step := range steps {
		sBase := fmt.Sprintf("%s[%s]", base, elemKey(step.ID, j))
		scope := append([]string{"input", "prepare", "draft", "steps", "ctx"}, prevStepIDs...)
		e.checkOptExpr(step.Foreach, sBase+".foreach", ns, false, scope...)

		bodyScope := scope
		if step.Foreach == "" {
			if step.ForeachAs != "" {
				e.issues.addf(CodeExprInvalid, sBase+".foreach_as",
					"foreach_as %q cannot be set without foreach", step.ForeachAs)
			}
		} else {
			iterVar := "item"
			if step.ForeachAs != "" {
				if !isValidMacroParamIdent(step.ForeachAs) {
					e.issues.addf(CodeExprInvalid, sBase+".foreach_as",
						"invalid foreach_as identifier %q", step.ForeachAs)
				} else {
					iterVar = step.ForeachAs
				}
			}
			bodyScope = append(append([]string(nil), scope...), iterVar)
		}

		e.checkOptExpr(step.When, sBase+".when", ns, true, bodyScope...)
		for _, k := range sortedMapKeys(step.With) {
			e.checkReqExpr(step.With[k], fmt.Sprintf("%s.with[%s]", sBase, k), ns, false, bodyScope...)
		}
		if step.ID != "" {
			prevStepIDs = append(prevStepIDs, step.ID)
		}
	}
	return prevStepIDs
}

func (e *exprChecker) checkUISectionExprs(sections []UISection) {
	for i, ui := range sections {
		if ui.Overrides == nil {
			continue
		}
		base := fmt.Sprintf("ui_sections[%s].overrides.fields", elemKey(ui.ID, i))
		ns := sharedNamespace(ui.ID)
		fieldScope := []string{"input", "prepare", "draft", "ctx"}
		cellScope := []string{"row", "col", "column", "cell", "value", "input", "prepare", "draft", "ctx"}
		for _, fName := range sortedMapKeys(ui.Overrides.Fields) {
			fo := ui.Overrides.Fields[fName]
			fBase := fmt.Sprintf("%s[%s]", base, fName)
			e.checkOptExpr(fo.HiddenWhen, fBase+".hidden_when", ns, true, fieldScope...)
			e.checkOptExpr(fo.DisabledWhen, fBase+".disabled_when", ns, true, fieldScope...)
			e.checkOptExpr(fo.RowsFrom, fBase+".rows_from", ns, false, fieldScope...)
			if fo.Cell != nil {
				e.checkOptExpr(fo.Cell.DisabledWhen, fBase+".cell.disabled_when", ns, true, cellScope...)
			}
		}
	}
}
