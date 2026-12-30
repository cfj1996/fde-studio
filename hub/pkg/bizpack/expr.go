package bizpack

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/cel-go/cel"
	celast "github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
)

// NewCELEnv builds a BizPack v0.2 CEL environment equipped with built-in exact decimal,
// codec/mapping conversion, JSON envelope predicate, tree flattening, and spec matrix functions,
// plus dynamic variable bindings for scopeVars.
func NewCELEnv(p *Pack, scopeVars ...string) (*cel.Env, error) {
	reg := buildCELRegistry(p)
	opts := bizpackCELFuncOptions(reg)
	for _, v := range uniqueValidVars(scopeVars) {
		opts = append(opts, cel.Variable(v, cel.DynType))
	}
	return cel.NewEnv(opts...)
}

func uniqueValidVars(vars []string) []string {
	if len(vars) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(vars))
	out := make([]string, 0, len(vars))
	for _, raw := range vars {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] || !isValidMacroParamIdent(v) {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

type exprChecker struct {
	pack       *Pack
	idx        *packIndex
	cat        *macroCatalog
	baseEnv    *cel.Env
	scopedEnvs map[string]*cel.Env
	issues     *issueCollector
}

func checkAllExprs(p *Pack, idx *packIndex, c *issueCollector) {
	baseEnv, err := NewCELEnv(p)
	if err != nil {
		c.addf(CodeExprInvalid, "manifest", "failed to initialize CEL environment: %v", err)
		return
	}
	ec := &exprChecker{
		pack:       p,
		idx:        idx,
		cat:        buildMacroCatalog(p),
		baseEnv:    baseEnv,
		scopedEnvs: make(map[string]*cel.Env, 16),
		issues:     c,
	}
	ec.checkManifestExprs(p.Manifest)
	ec.checkSharedExprs(p.Shared)
	ec.checkRequestLayerExprs(p)
	ec.checkObjectExprs(p.Objects)
	ec.checkOperationExprs(p.Operations)
	ec.checkUISectionExprs(p.UISections)
}

func (e *exprChecker) envForScope(scopeVars []string) (*cel.Env, error) {
	clean := uniqueValidVars(scopeVars)
	if len(clean) == 0 {
		return e.baseEnv, nil
	}
	key := strings.Join(clean, "\x00")
	if cached, ok := e.scopedEnvs[key]; ok {
		return cached, nil
	}
	opts := make([]cel.EnvOption, len(clean))
	for i, v := range clean {
		opts[i] = cel.Variable(v, cel.DynType)
	}
	ext, err := e.baseEnv.Extend(opts...)
	if err != nil {
		return nil, err
	}
	e.scopedEnvs[key] = ext
	return ext, nil
}

func (e *exprChecker) checkOptExpr(rawExpr, path, callerNS string, requireBool bool, scopeVars ...string) {
	if strings.TrimSpace(rawExpr) == "" {
		return
	}
	e.compileSlot(rawExpr, path, callerNS, nil, requireBool, scopeVars)
}

func (e *exprChecker) checkReqExpr(rawExpr, path, callerNS string, requireBool bool, scopeVars ...string) {
	if strings.TrimSpace(rawExpr) == "" {
		e.issues.add(CodeExprInvalid, path, "CEL expression is required and must not be empty")
		return
	}
	e.compileSlot(rawExpr, path, callerNS, nil, requireBool, scopeVars)
}

func (e *exprChecker) compileSlot(rawExpr, path, callerNS string, seedActive []string, requireBool bool, scopeVars []string) {
	expanded, err := expandMacrosWithContext(e.cat, rawExpr, callerNS, seedActive)
	if err != nil {
		if isExprLimitError(err) {
			e.issues.add(CodeExprASTLimit, path, err.Error())
		} else {
			e.issues.add(CodeExprInvalid, path, err.Error())
		}
		return
	}
	env, err := e.envForScope(scopeVars)
	if err != nil {
		e.issues.add(CodeExprInvalid, path, err.Error())
		return
	}
	ast, iss := env.Compile(expanded)
	if iss.Err() != nil {
		e.issues.add(CodeExprInvalid, path, iss.Err().Error())
		return
	}
	if nodes := countCELASTNodes(ast); nodes > MaxExpandedAST {
		e.issues.addf(CodeExprASTLimit, path, "compiled CEL AST node count %d exceeds MaxExpandedAST (%d)", nodes, MaxExpandedAST)
		return
	}
	if requireBool {
		outType := ast.OutputType()
		if !outType.IsExactType(cel.BoolType) && !outType.IsExactType(cel.DynType) {
			e.issues.addf(CodeExprInvalid, path, "boolean expression must output bool or dyn, got %s", outType.String())
			return
		}
	}
	e.validateLiteralCodecMappingCalls(ast, path)
}

func (e *exprChecker) validateLiteralCodecMappingCalls(ast *cel.Ast, path string) {
	if e.idx == nil || ast == nil || ast.NativeRep() == nil {
		return
	}
	celast.PreOrderVisit(ast.NativeRep().Expr(), celast.NewExprVisitor(func(node celast.Expr) {
		if node.Kind() != celast.CallKind {
			return
		}
		call := node.AsCall()
		if call.IsMemberFunction() || len(call.Args()) < 1 || call.Args()[0].Kind() != celast.LiteralKind {
			return
		}
		lit, ok := call.Args()[0].AsLiteral().(types.String)
		if !ok {
			return
		}
		targetID := string(lit)
		switch call.FunctionName() {
		case "codec_encode", "codec_decode":
			if _, exists := e.idx.sharedCodecs[targetID]; !exists {
				e.issues.addf(CodeExprInvalid, path, "%s references unknown codec %q", call.FunctionName(), targetID)
			}
		case "mapping_encode", "mapping_decode":
			if _, exists := e.idx.mappings[targetID]; !exists {
				e.issues.addf(CodeExprInvalid, path, "%s references unknown mapping %q", call.FunctionName(), targetID)
			}
		}
	}))
}

func (e *exprChecker) checkManifestExprs(m Manifest) {
	e.checkOptExpr(m.Auth.UserIDExpr, "manifest.auth.user_id_expr", "", false, "data", "resp", "ctx")
	e.checkOptExpr(m.Auth.KeysExpr, "manifest.auth.keys_expr", "", false, "data", "resp", "ctx")
}

func (e *exprChecker) checkSharedExprs(sharedList []Shared) {
	for i, s := range sharedList {
		base := fmt.Sprintf("shared[%s]", elemKey(s.ID, i))
		ns := sharedNamespace(s.ID)
		for _, profKey := range sortedMapKeys(s.HeadersProfiles) {
			hdrMap := s.HeadersProfiles[profKey]
			for _, hk := range sortedMapKeys(hdrMap) {
				p := fmt.Sprintf("%s.headers_profiles[%s][%s]", base, profKey, hk)
				e.checkReqExpr(hdrMap[hk], p, ns, false, "ctx", "params")
			}
		}
		for _, envKey := range sortedMapKeys(s.Envelopes) {
			ed := s.Envelopes[envKey]
			eb := fmt.Sprintf("%s.envelopes[%s]", base, envKey)
			e.checkReqExpr(ed.Success, eb+".success", ns, true, "resp")
			e.checkReqExpr(ed.Data, eb+".data", ns, false, "resp")
			e.checkOptExpr(ed.Error, eb+".error", ns, false, "resp")
			for j, er := range ed.Errors {
				e.checkReqExpr(er.When, fmt.Sprintf("%s.errors[%d].when", eb, j), ns, true, "resp")
			}
		}
		for _, pgKey := range sortedMapKeys(s.Paginations) {
			pg := s.Paginations[pgKey]
			pb := fmt.Sprintf("%s.paginations[%s]", base, pgKey)
			e.checkReqExpr(pg.ItemsExpr, pb+".items_expr", ns, false, "data", "resp")
			e.checkOptExpr(pg.TotalExpr, pb+".total_expr", ns, false, "data", "resp")
			e.checkOptExpr(pg.NextCursorExpr, pb+".next_cursor_expr", ns, false, "data", "resp")
		}
		e.checkSharedMacroDefs(s, base+".exprs", ns)
	}
}

func (e *exprChecker) checkSharedMacroDefs(s Shared, base, ns string) {
	for _, macroKey := range sortedMapKeys(s.Exprs) {
		def := s.Exprs[macroKey]
		mPath := fmt.Sprintf("%s[%s]", base, macroKey)
		canon := SharedCanonicalID(s.ID, macroKey)
		paramNames := make([]string, 0, len(def.Params))
		seen := make(map[string]bool, len(def.Params))
		paramValid := true
		for j, pm := range def.Params {
			if !isValidMacroParamIdent(pm.Name) || seen[pm.Name] {
				e.issues.addf(CodeExprInvalid, fmt.Sprintf("%s.params[%d].name", mPath, j),
					"invalid or duplicate macro parameter name %q", pm.Name)
				paramValid = false
				continue
			}
			seen[pm.Name] = true
			paramNames = append(paramNames, pm.Name)
		}
		if !paramValid {
			continue
		}
		if strings.TrimSpace(def.Expr) == "" {
			e.issues.add(CodeExprInvalid, mPath+".expr", "macro expr must not be empty")
			continue
		}
		e.compileSlot(def.Expr, mPath+".expr", ns, []string{canon}, false, paramNames)
	}
}

func (e *exprChecker) checkRequestLayerExprs(p *Pack) {
	for i, req := range p.Requests {
		base := fmt.Sprintf("requests[%s]", elemKey(req.ID, i))
		ns := sharedNamespace(req.ID)
		reqScope := []string{"params", "ctx", "page"}
		for _, k := range sortedMapKeys(req.PathParams) {
			e.checkReqExpr(req.PathParams[k], fmt.Sprintf("%s.path_params[%s]", base, k), ns, false, reqScope...)
		}
		for _, k := range sortedMapKeys(req.Headers) {
			if looksLikeHeaderCELExpr(req.Headers[k]) {
				e.checkReqExpr(req.Headers[k], fmt.Sprintf("%s.headers[%s]", base, k), ns, false, reqScope...)
			}
		}
		for _, k := range sortedMapKeys(req.Query) {
			e.checkReqExpr(req.Query[k], fmt.Sprintf("%s.query[%s]", base, k), ns, false, reqScope...)
		}
		if req.Body != nil {
			for _, k := range sortedMapKeys(req.Body.Fields) {
				e.checkReqExpr(req.Body.Fields[k], fmt.Sprintf("%s.body.fields[%s]", base, k), ns, false, reqScope...)
			}
			e.checkOptExpr(req.Body.RawExpr, base+".body.raw_expr", ns, false, reqScope...)
		}
	}
	for i, uc := range p.UploadChannels {
		base := fmt.Sprintf("upload_channels[%s]", elemKey(uc.ID, i))
		ns := sharedNamespace(uc.ID)
		ucScope := []string{"data", "resp", "upload", "ctx"}
		e.checkOptExpr(uc.UploadURLExpr, base+".upload_url_expr", ns, false, ucScope...)
		for _, k := range sortedMapKeys(uc.Headers) {
			if looksLikeHeaderCELExpr(uc.Headers[k]) {
				e.checkReqExpr(uc.Headers[k], fmt.Sprintf("%s.headers[%s]", base, k), ns, false, ucScope...)
			}
		}
		for _, k := range sortedMapKeys(uc.FormFields) {
			e.checkReqExpr(uc.FormFields[k], fmt.Sprintf("%s.form_fields[%s]", base, k), ns, false, ucScope...)
		}
		e.checkOptExpr(uc.ObjectURLExpr, base+".object_url_expr", ns, false, "data", "resp", "upload", "form", "upload_resp", "ctx")
	}
	for i, vs := range p.ValueSets {
		base := fmt.Sprintf("value_sets[%s]", elemKey(vs.ID, i))
		ns := sharedNamespace(vs.ID)
		e.checkOptExpr(vs.ItemsExpr, base+".items_expr", ns, false, "data", "resp", "ctx")
		e.checkReqExpr(vs.ValueExpr, base+".value_expr", ns, false, "item", "data", "ctx")
		e.checkReqExpr(vs.LabelExpr, base+".label_expr", ns, false, "item", "data", "ctx")
	}
}

func looksLikeHeaderCELExpr(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if strings.ContainsAny(s, `'"()[]{}?`) {
		return true
	}
	for _, op := range []string{"&&", "||", "==", "!=", "<=", ">=", " + "} {
		if strings.Contains(s, op) {
			return true
		}
	}
	toks, err := tokenizeCEL(s)
	return err == nil && len(toks) >= 3 && toks[0].kind == tokIdent && isPunct(toks[1], ".") && toks[2].kind == tokIdent
}

func (e *exprChecker) checkObjectExprs(objects []Object) {
	for i, obj := range objects {
		base := fmt.Sprintf("objects[%s]", elemKey(obj.ID, i))
		ns := sharedNamespace(obj.ID)
		for _, relName := range sortedMapKeys(obj.Relations) {
			rel := obj.Relations[relName]
			for _, bk := range sortedMapKeys(rel.Bind) {
				p := fmt.Sprintf("%s.relations[%s].bind[%s]", base, relName, bk)
				e.checkReqExpr(rel.Bind[bk], p, ns, false, "self", "ctx")
			}
		}
	}
}

func (e *exprChecker) checkOperationExprs(ops []Operation) {
	for i, op := range ops {
		base := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		ns := sharedNamespace(op.ID)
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
	stepIDs := make([]string, 0, len(steps))
	for _, s := range steps {
		if s.ID != "" {
			stepIDs = append(stepIDs, s.ID)
		}
	}
	for j, step := range steps {
		sBase := fmt.Sprintf("%s[%s]", base, elemKey(step.ID, j))
		scope := append([]string{"input", "prepare", "draft", "steps", "ctx"}, stepIDs...)
		e.checkOptExpr(step.Foreach, sBase+".foreach", ns, false, scope...)
		iterScope := append(append([]string(nil), scope...), "item")
		if step.ForeachAs != "" {
			iterScope = append(iterScope, step.ForeachAs)
		}
		if step.Foreach != "" {
			e.checkOptExpr(step.When, sBase+".when", ns, true, iterScope...)
		} else {
			e.checkOptExpr(step.When, sBase+".when", ns, true, scope...)
		}
		for _, k := range sortedMapKeys(step.With) {
			e.checkReqExpr(step.With[k], fmt.Sprintf("%s.with[%s]", sBase, k), ns, false, iterScope...)
		}
	}
	return stepIDs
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
