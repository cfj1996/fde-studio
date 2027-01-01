package bizpack

import (
	"fmt"

	"github.com/cfj1996/flowlang"
)

func (e *exprChecker) operationTypedEnv(op Operation) flowlang.StaticEnv {
	env := flowlang.StaticEnv{
		"input":  schemaToFlowType(op.Input, e.sharedTypes, nil),
		"output": schemaToFlowType(op.OutputSchema, e.sharedTypes, nil),
	}
	if e.idx != nil && op.Object != "" {
		if obj, ok := e.idx.objects[op.Object]; ok {
			objCopy := obj
			env["self"] = objectToFlowType(&objCopy, e.sharedTypes)
		}
	}
	return env
}

func (e *exprChecker) checkOperationExprs(ops []Operation) {
	for i, op := range ops {
		base := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		ns := sharedNamespace(op.ID)
		opTypes := e.operationTypedEnv(op)
		for j, eff := range op.Effects {
			ePath := fmt.Sprintf("%s.effects[%d].produces_key", base, j)
			e.checkOptExprTyped(eff.ProducesKey, ePath, ns, false, opTypes, "output", "input", "commit", "data", "ctx")
		}
		prepIDs := e.checkOpPrepareExprs(op.Prepare, base+".prepare", ns, opTypes)

		reqScope := append([]string{"input", "prepare", "draft", "ctx"}, prepIDs...)
		for j, req := range op.Requires {
			rPath := fmt.Sprintf("%s.requires[%s].runtime_expr", base, elemKey(req.ID, j))
			e.checkOptExprTyped(req.RuntimeExpr, rPath, ns, true, opTypes, reqScope...)
		}
		for j, rule := range op.Rules {
			rPath := fmt.Sprintf("%s.rules[%s].expr", base, elemKey(rule.ID, j))
			e.checkReqExprTyped(rule.Expr, rPath, ns, true, opTypes, "input", "prepare", "draft", "ctx")
		}
		if op.Precheck != nil {
			e.checkOptExprTyped(op.Precheck.Expect, base+".precheck.expect", ns, true, opTypes,
				"input", "prepare", "precheck", "current", "before", "ctx")
		}
		if op.Commit != nil {
			e.checkOpCommitExprs(op, op.Commit, base+".commit", ns, opTypes)
		}
		compIDs := e.checkOpComposeExprs(op.Compose, base+".compose", ns, opTypes)

		outScope := append([]string{"input", "prepare", "draft", "commit", "readback", "steps", "data", "resp", "ctx"}, prepIDs...)
		outScope = append(outScope, compIDs...)
		e.checkOptExprTyped(op.OutputExpr, base+".output_expr", ns, false, opTypes, outScope...)

		if op.Readback != nil {
			rbBase := base + ".readback"
			for _, k := range sortedMapKeys(op.Readback.With) {
				e.checkReqExprTyped(op.Readback.With[k], fmt.Sprintf("%s.with[%s]", rbBase, k), ns, false, opTypes,
					"input", "prepare", "draft", "commit", "output", "data", "ctx")
			}
			e.checkOptExprTyped(op.Readback.Expect, rbBase+".expect", ns, true, opTypes,
				"input", "prepare", "draft", "commit", "output", "readback", "data", "resp", "ctx")
		}
		for j, rec := range op.Recommend {
			rPath := fmt.Sprintf("%s.recommend[%s].when", base, elemKey(rec.ID, j))
			e.checkOptExprTyped(rec.When, rPath, ns, true, opTypes,
				"input", "prepare", "draft", "commit", "output", "readback", "data", "ctx")
		}
	}
}

func (e *exprChecker) checkOpPrepareExprs(prep *PrepareSpec, base, ns string, opTypes flowlang.StaticEnv) []string {
	if prep == nil {
		return nil
	}
	e.checkOptExprTyped(prep.When, base+".when", ns, true, opTypes, "input", "draft", "ctx")
	stepIDs := make([]string, 0, len(prep.Steps))
	for j, step := range prep.Steps {
		sBase := fmt.Sprintf("%s.steps[%s]", base, elemKey(step.ID, j))
		scope := append([]string{"input", "prepare", "draft", "ctx"}, stepIDs...)
		e.checkOptExprTyped(step.When, sBase+".when", ns, true, opTypes, scope...)
		for _, k := range sortedMapKeys(step.With) {
			e.checkReqExprTyped(step.With[k], fmt.Sprintf("%s.with[%s]", sBase, k), ns, false, opTypes, scope...)
		}
		e.checkOptExprTyped(step.Let, sBase+".let", ns, false, opTypes, scope...)
		if step.Select != nil {
			e.checkOptExprTyped(step.Select.From, sBase+".select.from", ns, false, opTypes, scope...)
			whereScope := append(append([]string(nil), scope...), "item")
			e.checkOptExprTyped(step.Select.Where, sBase+".select.where", ns, true, opTypes, whereScope...)
		}
		if step.ID != "" {
			stepIDs = append(stepIDs, step.ID)
		}
	}
	return stepIDs
}

func (e *exprChecker) checkOpCommitExprs(op Operation, commit *CommitSpec, base, ns string, opTypes flowlang.StaticEnv) {
	commitScope := []string{"input", "prepare", "draft", "raw", "current", "ctx"}
	for _, k := range sortedMapKeys(commit.With) {
		e.checkReqExprTyped(commit.With[k], fmt.Sprintf("%s.with[%s]", base, k), ns, false, opTypes, commitScope...)
	}
	for _, k := range sortedMapKeys(commit.LoadWith) {
		e.checkReqExprTyped(commit.LoadWith[k], fmt.Sprintf("%s.load_with[%s]", base, k), ns, false, opTypes, "input", "prepare", "draft", "ctx")
	}
	e.checkOptExprTyped(commit.OutputExpr, base+".output_expr", ns, false, opTypes,
		"input", "prepare", "draft", "data", "resp", "raw", "ctx")

	objFields := e.collectObjectAndWireFields(op.Object)
	mergeByScope := append([]string{"item", "input", "prepare", "ctx"}, objFields...)
	mergeByScope = append(mergeByScope, collectSchemaPropNames(op.Input)...)

	for j, pt := range commit.Patch {
		pBase := fmt.Sprintf("%s.patch[%d]", base, j)
		e.checkReqExprTyped(pt.Value, pBase+".value", ns, false, opTypes, commitScope...)
		e.checkOptExprTyped(pt.When, pBase+".when", ns, true, opTypes, commitScope...)
		e.checkOptExprTyped(pt.MergeBy, pBase+".merge_by", ns, false, opTypes, mergeByScope...)
	}
	preserveScope := append([]string{"self", "before", "after", "raw", "readback", "prepare", "input", "ctx"}, objFields...)
	for j, pa := range commit.PreserveAssert {
		e.checkReqExprTyped(pa, fmt.Sprintf("%s.preserve_assert[%d]", base, j), ns, false, opTypes, preserveScope...)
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

func (e *exprChecker) checkOpComposeExprs(steps []ComposeStep, base, ns string, opTypes flowlang.StaticEnv) []string {
	prevStepIDs := make([]string, 0, len(steps))
	for j, step := range steps {
		sBase := fmt.Sprintf("%s[%s]", base, elemKey(step.ID, j))
		scope := append([]string{"input", "prepare", "draft", "steps", "ctx"}, prevStepIDs...)
		e.checkOptExprTyped(step.Foreach, sBase+".foreach", ns, false, opTypes, scope...)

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

		e.checkOptExprTyped(step.When, sBase+".when", ns, true, opTypes, bodyScope...)
		for _, k := range sortedMapKeys(step.With) {
			e.checkReqExprTyped(step.With[k], fmt.Sprintf("%s.with[%s]", sBase, k), ns, false, opTypes, bodyScope...)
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
		var uiTypes flowlang.StaticEnv
		if e.idx != nil && ui.ForOperation != "" {
			if op, ok := e.idx.operations[ui.ForOperation]; ok {
				uiTypes = e.operationTypedEnv(op)
			}
		}
		fieldScope := []string{"input", "prepare", "draft", "ctx"}
		cellScope := []string{"row", "col", "column", "cell", "value", "input", "prepare", "draft", "ctx"}
		for _, fName := range sortedMapKeys(ui.Overrides.Fields) {
			fo := ui.Overrides.Fields[fName]
			fBase := fmt.Sprintf("%s[%s]", base, fName)
			e.checkOptExprTyped(fo.HiddenWhen, fBase+".hidden_when", ns, true, uiTypes, fieldScope...)
			e.checkOptExprTyped(fo.DisabledWhen, fBase+".disabled_when", ns, true, uiTypes, fieldScope...)
			e.checkOptExprTyped(fo.RowsFrom, fBase+".rows_from", ns, false, uiTypes, fieldScope...)
			if fo.Cell != nil {
				e.checkOptExprTyped(fo.Cell.DisabledWhen, fBase+".cell.disabled_when", ns, true, uiTypes, cellScope...)
			}
		}
	}
}
