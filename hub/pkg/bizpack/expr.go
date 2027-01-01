package bizpack

import (
	"fmt"
	"sort"
	"strings"

	"github.com/cfj1996/flowlang"
)

// CompileFlowExpr expands shared macros in rawExpr and compiles it with FlowLang using p's
// domain built-ins and the declared scopeVars (typed as dynamic any).
func CompileFlowExpr(p *Pack, rawExpr string, requireBool bool, scopeVars ...string) (*flowlang.CompiledExpr, error) {
	expanded, err := ExpandMacros(p, rawExpr)
	if err != nil {
		return nil, err
	}
	return compileExpandedFlowExpr(expanded, NewFlowLangBuiltins(p), requireBool, scopeVars)
}

// CompilePackFlowLang compiles a FlowLang .flow file with optional in-memory .api imports
// and pack domain built-ins.
func CompilePackFlowLang(filename, src string, files map[string]string, p *Pack) (*flowlang.CompiledFlow, []flowlang.Diagnostic) {
	var loader flowlang.SourceLoader
	if len(files) > 0 {
		loader = flowlang.MapSourceLoader{Files: files}
	}
	return flowlang.CompileFlow(filename, src, flowlang.CheckOptions{
		SourceLoader: loader,
		Builtins:     NewFlowLangBuiltins(p),
	})
}

func compileExpandedFlowExpr(
	expanded string,
	builtins flowlang.BuiltinRegistry,
	requireBool bool,
	scopeVars []string,
) (*flowlang.CompiledExpr, error) {
	return compileExpandedFlowExprWithEnv(expanded, builtins, requireBool, buildFlowStaticEnv(scopeVars))
}

func compileExpandedFlowExprWithEnv(
	expanded string,
	builtins flowlang.BuiltinRegistry,
	requireBool bool,
	env flowlang.StaticEnv,
) (*flowlang.CompiledExpr, error) {
	var expected *flowlang.Type
	if requireBool {
		expected = flowlang.BoolType()
	}
	policy := flowlang.DefaultCheckPolicy()
	policy.MaxASTNodes = MaxExpandedAST
	compiled, diags := flowlang.CompileExpr("<expr>", expanded, env, expected, flowlang.ExprCheckOptions{
		Policy:   &policy,
		Builtins: builtins,
	})
	if flowlang.HasErrors(diags) {
		for _, d := range diags {
			if d.Severity == flowlang.SeverityError && d.Code == flowlang.CodeBudgetExceeded {
				return nil, newExprLimitErrorf("%s", d.Message)
			}
		}
		return nil, fmt.Errorf("bizpack: FlowLang compile error: %s", formatFlowDiags(diags))
	}
	if compiled.NodeCount() > MaxExpandedAST {
		return nil, newExprLimitErrorf("compiled FlowLang AST node count %d exceeds MaxExpandedAST (%d)", compiled.NodeCount(), MaxExpandedAST)
	}
	return compiled, nil
}

func buildFlowStaticEnv(scopeVars []string) flowlang.StaticEnv {
	clean := uniqueValidVars(scopeVars)
	env := make(flowlang.StaticEnv, len(clean))
	for _, v := range clean {
		env[v] = flowlang.AnyType()
	}
	return env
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
	pack        *Pack
	idx         *packIndex
	cat         *macroCatalog
	sharedTypes map[string]SchemaDef
	builtins    flowlang.BuiltinRegistry
	issues      *issueCollector
}

func checkAllExprs(p *Pack, idx *packIndex, c *issueCollector) {
	ec := &exprChecker{
		pack:        p,
		idx:         idx,
		cat:         buildMacroCatalog(p),
		sharedTypes: buildSharedTypeIndex(p),
		builtins:    NewFlowLangBuiltins(p),
		issues:      c,
	}
	ec.checkManifestExprs(p.Manifest)
	ec.checkSharedExprs(p.Shared)
	ec.checkRequestLayerExprs(p)
	ec.checkObjectExprs(p.Objects)
	ec.checkOperationExprs(p.Operations)
	ec.checkUISectionExprs(p.UISections)
}

func (e *exprChecker) checkOptExpr(rawExpr, path, callerNS string, requireBool bool, scopeVars ...string) {
	if strings.TrimSpace(rawExpr) == "" {
		return
	}
	e.compileSlotWithEnv(rawExpr, path, callerNS, nil, requireBool, buildFlowStaticEnv(scopeVars))
}

func (e *exprChecker) checkReqExpr(rawExpr, path, callerNS string, requireBool bool, scopeVars ...string) {
	if strings.TrimSpace(rawExpr) == "" {
		e.issues.add(CodeExprInvalid, path, "expression is required and must not be empty")
		return
	}
	e.compileSlotWithEnv(rawExpr, path, callerNS, nil, requireBool, buildFlowStaticEnv(scopeVars))
}

func (e *exprChecker) checkOptExprTyped(rawExpr, path, callerNS string, requireBool bool, overrides flowlang.StaticEnv, scopeVars ...string) {
	if strings.TrimSpace(rawExpr) == "" {
		return
	}
	e.compileSlotWithEnv(rawExpr, path, callerNS, nil, requireBool, mergeStaticEnv(scopeVars, overrides))
}

func (e *exprChecker) checkReqExprTyped(rawExpr, path, callerNS string, requireBool bool, overrides flowlang.StaticEnv, scopeVars ...string) {
	if strings.TrimSpace(rawExpr) == "" {
		e.issues.add(CodeExprInvalid, path, "expression is required and must not be empty")
		return
	}
	e.compileSlotWithEnv(rawExpr, path, callerNS, nil, requireBool, mergeStaticEnv(scopeVars, overrides))
}

func (e *exprChecker) compileSlotWithEnv(rawExpr, path, callerNS string, seedActive []string, requireBool bool, env flowlang.StaticEnv) {
	expanded, err := expandMacrosWithContext(e.cat, rawExpr, callerNS, seedActive)
	if err != nil {
		if isExprLimitError(err) {
			e.issues.add(CodeExprASTLimit, path, err.Error())
		} else {
			e.issues.add(CodeExprInvalid, path, err.Error())
		}
		return
	}
	compiled, err := compileExpandedFlowExprWithEnv(expanded, e.builtins, requireBool, env)
	if err != nil {
		if isExprLimitError(err) {
			e.issues.add(CodeExprASTLimit, path, err.Error())
		} else {
			e.issues.add(CodeExprInvalid, path, err.Error())
		}
		return
	}
	e.validateLiteralCodecMappingCalls(compiled.Expr(), path)
}

func (e *exprChecker) validateLiteralCodecMappingCalls(root flowlang.Expr, path string) {
	if e.idx == nil || root == nil {
		return
	}
	walkFlowExpr(root, func(node flowlang.Expr) {
		call, ok := node.(*flowlang.CallExpr)
		if !ok || len(call.Args) < 1 {
			return
		}
		lit, ok := call.Args[0].(*flowlang.LiteralExpr)
		if !ok || lit.Val.Kind != flowlang.ValString {
			return
		}
		targetID := lit.Val.Str
		switch call.Name {
		case "codec_encode", "codec_decode":
			if _, exists := e.idx.sharedCodecs[targetID]; !exists {
				e.issues.addf(CodeExprInvalid, path, "%s references unknown codec %q", call.Name, targetID)
			}
		case "mapping_encode", "mapping_decode":
			if _, exists := e.idx.mappings[targetID]; !exists {
				e.issues.addf(CodeExprInvalid, path, "%s references unknown mapping %q", call.Name, targetID)
			}
		}
	})
}

func walkFlowExpr(node flowlang.Expr, visit func(flowlang.Expr)) {
	if node == nil {
		return
	}
	visit(node)
	switch x := node.(type) {
	case *flowlang.MemberExpr:
		walkFlowExpr(x.Object, visit)
	case *flowlang.IndexExpr:
		walkFlowExpr(x.Object, visit)
		walkFlowExpr(x.Index, visit)
	case *flowlang.UnaryExpr:
		walkFlowExpr(x.Arg, visit)
	case *flowlang.BinaryExpr:
		walkFlowExpr(x.Left, visit)
		walkFlowExpr(x.Right, visit)
	case *flowlang.TernaryExpr:
		walkFlowExpr(x.Cond, visit)
		walkFlowExpr(x.Then, visit)
		walkFlowExpr(x.Else, visit)
	case *flowlang.CallExpr:
		for _, a := range x.Args {
			walkFlowExpr(a, visit)
		}
	case *flowlang.ListLitExpr:
		for _, el := range x.Elems {
			walkFlowExpr(el, visit)
		}
	case *flowlang.ObjectLitExpr:
		for _, f := range x.Fields {
			walkFlowExpr(f.Val, visit)
		}
	case *flowlang.HasExpr:
		walkFlowExpr(x.Target, visit)
	case *flowlang.ListCompExpr:
		walkFlowExpr(x.List, visit)
		walkFlowExpr(x.Body, visit)
	}
}

func (e *exprChecker) checkManifestExprs(m Manifest) {
	e.checkOptExpr(m.Auth.UserIDExpr, "manifest.auth.user_id_expr", "", false, "data", "resp", "ctx", "env")
	e.checkOptExpr(m.Auth.KeysExpr, "manifest.auth.keys_expr", "", false, "data", "resp", "ctx", "env")
	for _, cid := range sortedMapKeys(m.Connectors) {
		conn := m.Connectors[cid]
		for _, hk := range sortedMapKeys(conn.Headers) {
			p := fmt.Sprintf("manifest.connectors[%s].headers[%s]", cid, hk)
			e.checkReqExpr(conn.Headers[hk], p, "", false, "ctx", "env", "params")
		}
	}
}

func (e *exprChecker) checkSharedExprs(sharedList []Shared) {
	for i, s := range sharedList {
		base := fmt.Sprintf("shared[%s]", elemKey(s.ID, i))
		ns := sharedNamespace(s.ID)
		for _, profKey := range sortedMapKeys(s.HeadersProfiles) {
			hdrMap := s.HeadersProfiles[profKey]
			for _, hk := range sortedMapKeys(hdrMap) {
				p := fmt.Sprintf("%s.headers_profiles[%s][%s]", base, profKey, hk)
				e.checkReqExpr(hdrMap[hk], p, ns, false, "ctx", "env", "params")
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
		paramEnv := make(flowlang.StaticEnv, len(def.Params))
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
			paramEnv[pm.Name] = paramTypeToFlowType(pm.Type, e.sharedTypes)
		}
		if !paramValid {
			continue
		}
		if strings.TrimSpace(def.Expr) == "" {
			e.issues.add(CodeExprInvalid, mPath+".expr", "macro expr must not be empty")
			continue
		}
		e.compileSlotWithEnv(def.Expr, mPath+".expr", ns, []string{canon}, false, paramEnv)
	}
}

func (e *exprChecker) checkRequestLayerExprs(p *Pack) {
	for i, req := range p.Requests {
		base := fmt.Sprintf("requests[%s]", elemKey(req.ID, i))
		ns := sharedNamespace(req.ID)
		reqScope := []string{"params", "ctx", "env", "page"}
		reqTypes := flowlang.StaticEnv{
			"params": schemaToFlowType(req.Params, e.sharedTypes, nil),
		}
		for _, k := range sortedMapKeys(req.PathParams) {
			e.checkReqExprTyped(req.PathParams[k], fmt.Sprintf("%s.path_params[%s]", base, k), ns, false, reqTypes, reqScope...)
		}
		for _, k := range sortedMapKeys(req.Headers) {
			e.checkReqExprTyped(req.Headers[k], fmt.Sprintf("%s.headers[%s]", base, k), ns, false, reqTypes, reqScope...)
		}
		for _, k := range sortedMapKeys(req.Query) {
			e.checkReqExprTyped(req.Query[k], fmt.Sprintf("%s.query[%s]", base, k), ns, false, reqTypes, reqScope...)
		}
		if req.Body != nil {
			for _, k := range sortedMapKeys(req.Body.Fields) {
				e.checkReqExprTyped(req.Body.Fields[k], fmt.Sprintf("%s.body.fields[%s]", base, k), ns, false, reqTypes, reqScope...)
			}
			e.checkOptExprTyped(req.Body.RawExpr, base+".body.raw_expr", ns, false, reqTypes, reqScope...)
		}
	}
	for i, uc := range p.UploadChannels {
		base := fmt.Sprintf("upload_channels[%s]", elemKey(uc.ID, i))
		ns := sharedNamespace(uc.ID)
		ucScope := []string{"data", "resp", "upload", "ctx"}
		e.checkOptExpr(uc.UploadURLExpr, base+".upload_url_expr", ns, false, ucScope...)
		for _, k := range sortedMapKeys(uc.Headers) {
			e.checkReqExpr(uc.Headers[k], fmt.Sprintf("%s.headers[%s]", base, k), ns, false, ucScope...)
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

func (e *exprChecker) checkObjectExprs(objects []Object) {
	for i, obj := range objects {
		base := fmt.Sprintf("objects[%s]", elemKey(obj.ID, i))
		ns := sharedNamespace(obj.ID)
		objCopy := obj
		objTypes := flowlang.StaticEnv{
			"self": objectToFlowType(&objCopy, e.sharedTypes),
		}
		for _, relName := range sortedMapKeys(obj.Relations) {
			rel := obj.Relations[relName]
			for _, bk := range sortedMapKeys(rel.Bind) {
				p := fmt.Sprintf("%s.relations[%s].bind[%s]", base, relName, bk)
				e.checkReqExprTyped(rel.Bind[bk], p, ns, false, objTypes, "self", "ctx")
			}
		}
	}
}
