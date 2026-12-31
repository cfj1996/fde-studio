package flowlang

import (
	"fmt"
	"sort"
	"strings"
)

// CheckedFlow holds the statically validated FlowFile, resolved catalog, types, stages, and taint traces.
type CheckedFlow struct {
	file            *FlowFile
	catalog         EndpointCatalog
	policy          CheckPolicy
	annotations     AnnotationRegistry
	stages          [][]FetchDecl
	inputType       *ObjectType
	fetchTypes      map[string]*Type
	viewTypes       map[string]*Type
	fnParamTypes    map[string][]ParamTypeSpec
	fnReturnTypes   map[string]*Type
	fnTaintFlows    map[string][]bool // whether return depends on param[i] taint
	outputType      *Type
	usedEndpoints   map[string]*EndpointSpec
	usedExternFuncs map[string]FuncManifest
	usedFeatures    map[string]bool
	taintTraces     []TaintTrace
	dynamicWarnings []Diagnostic
}

// CheckedExpr holds a statically checked standalone expression and its inferred output type.
type CheckedExpr struct {
	expr    Expr
	env     StaticEnv
	outType *Type
	policy  CheckPolicy
}

type flowChecker struct {
	file            *FlowFile
	catalog         EndpointCatalog
	policy          CheckPolicy
	builtins        BuiltinRegistry
	annotations     AnnotationRegistry
	localTypes      map[string]*ObjectType
	funcs           map[string]FnDecl
	fnParamTypes    map[string][]ParamTypeSpec
	fnReturnTypes   map[string]*Type
	fnTaintFlows    map[string][]bool
	inputType       *ObjectType
	fetchTypes      map[string]*Type
	viewTypes       map[string]*Type
	letTypes        map[string]*Type
	commitType      *Type
	usedEndpoints   map[string]*EndpointSpec
	usedExternFuncs map[string]FuncManifest
	usedFeatures    map[string]bool
	taintTraces     []TaintTrace
	earlyReturns    []earlyReturnSpec
	diags           []Diagnostic
}

type earlyReturnSpec struct {
	typ  *Type
	span Span
}

// CheckFlow performs complete zero-network syntax/semantic/type/security validation on file.
func CheckFlow(file *FlowFile, opts CheckOptions) (*CheckedFlow, []Diagnostic) {
	if file == nil || file.Flow == nil {
		return nil, []Diagnostic{newErrorDiag(CodeSyntaxUnexpected, Span{}, "missing flow declaration", "define a flow <name> { ... } block")}
	}
	policy, err := resolveCheckPolicy(opts.Policy)
	if err != nil {
		return nil, []Diagnostic{newErrorDiag(CodePolicyInvalid, file.Flow.Span, err.Error(), "")}
	}
	annReg := compositeAnnotationRegistry{primary: opts.Annotations, fallback: DefaultAnnotations()}
	cat, resolvedFile, impDiags := loadImportedSources(file, opts.Catalog, opts.SourceLoader, annReg)
	fc := newFlowChecker(resolvedFile, cat, policy, opts.Builtins, annReg, impDiags)

	fc.checkASTBudget()
	fc.checkLocalTypes()
	fc.checkFunctions()
	fc.checkFlowAnnotationsAndDocs()
	fc.checkInputs()

	if _, cycle := buildFetchDAGStages(resolvedFile.Flow.Fetches); len(cycle) > 0 {
		fc.diags = append(fc.diags, newErrorDiag(CodeCycleDAG, resolvedFile.Flow.Span, fmt.Sprintf("cyclic dependency among fetch nodes: %s", strings.Join(cycle, " -> ")), "break the circular fetch dependency"))
		return nil, fc.diags
	}
	steps := normalizeFlowSteps(resolvedFile.Flow)
	stages := buildExplicitFetchStages(steps)
	outType := fc.checkFlowBody(steps, stages)
	return fc.buildCheckedFlow(stages, outType), fc.diags
}

func newFlowChecker(file *FlowFile, cat EndpointCatalog, policy CheckPolicy, builtins BuiltinRegistry, annReg AnnotationRegistry, impDiags []Diagnostic) *flowChecker {
	return &flowChecker{
		file:            file,
		catalog:         cat,
		policy:          policy,
		builtins:        compositeBuiltinRegistry{primary: builtins, fallback: DefaultBuiltins()},
		annotations:     annReg,
		localTypes:      make(map[string]*ObjectType),
		funcs:           make(map[string]FnDecl, len(file.Functions)),
		fnParamTypes:    make(map[string][]ParamTypeSpec, len(file.Functions)),
		fnReturnTypes:   make(map[string]*Type, len(file.Functions)),
		fnTaintFlows:    make(map[string][]bool, len(file.Functions)),
		fetchTypes:      make(map[string]*Type),
		viewTypes:       make(map[string]*Type),
		letTypes:        make(map[string]*Type),
		usedEndpoints:   make(map[string]*EndpointSpec),
		usedExternFuncs: make(map[string]FuncManifest),
		usedFeatures:    make(map[string]bool),
		diags:           impDiags,
	}
}

func (fc *flowChecker) checkFlowBody(steps []FlowStep, stages [][]FetchDecl) *Type {
	fc.checkOrderedSteps(steps)
	var outType *Type = NullType()
	if fc.file.Flow.Commit != nil {
		fc.checkCommit(fc.file.Flow.Commit)
		if ep, ok := fc.catalog.LookupEndpoint(fc.file.Flow.Commit.EndpointID); ok && ep.Output != nil {
			outType = ep.Output.Clone()
			cOut := ep.Output.Clone()
			if fc.file.Flow.Commit.When != nil {
				cOut = cOut.AsNullable()
			}
			fc.commitType = NewObjectType("CommitResult", map[string]FieldSpec{
				"output": {Type: cOut, Optional: cOut.Nullable},
			})
		}
	}
	if fc.file.Flow.Output != nil {
		outType = fc.checkOutput(fc.file.Flow.Output)
	}
	fc.checkWorstCaseBudget(stages)
	fc.auditOutputSensitivity(outType, fc.file.Flow.Span)
	outType = fc.unifyEarlyReturns(outType)
	return outType
}

func (fc *flowChecker) buildCheckedFlow(stages [][]FetchDecl, outType *Type) *CheckedFlow {
	var dynWarns []Diagnostic
	for _, d := range fc.diags {
		if d.Severity == SeverityWarning {
			dynWarns = append(dynWarns, d)
		}
	}
	return &CheckedFlow{
		file:            fc.file,
		catalog:         fc.catalog,
		policy:          fc.policy,
		annotations:     fc.annotations,
		stages:          stages,
		inputType:       fc.inputType,
		fetchTypes:      fc.fetchTypes,
		viewTypes:       fc.viewTypes,
		fnParamTypes:    fc.fnParamTypes,
		fnReturnTypes:   fc.fnReturnTypes,
		fnTaintFlows:    fc.fnTaintFlows,
		outputType:      outType,
		usedEndpoints:   fc.usedEndpoints,
		usedExternFuncs: fc.usedExternFuncs,
		usedFeatures:    fc.usedFeatures,
		taintTraces:     fc.taintTraces,
		dynamicWarnings: dynWarns,
	}
}

// CheckExpr statically checks a standalone pure expression against env and an optional expected return type.
func CheckExpr(expr Expr, env StaticEnv, expected *Type, opts ExprCheckOptions) (*CheckedExpr, []Diagnostic) {
	policy, err := resolveCheckPolicy(opts.Policy)
	if err != nil {
		return nil, []Diagnostic{newErrorDiag(CodePolicyInvalid, spanOf(expr, Span{}), err.Error(), "")}
	}
	fc := &flowChecker{
		policy:          policy,
		builtins:        compositeBuiltinRegistry{primary: opts.Builtins, fallback: DefaultBuiltins()},
		annotations:     DefaultAnnotations(),
		usedExternFuncs: make(map[string]FuncManifest),
		usedFeatures:    make(map[string]bool),
	}
	nodes, depth := measureExpr(expr)
	if nodes > policy.MaxASTNodes {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, expr.GetSpan(), fmt.Sprintf("AST node count %d exceeds limit %d", nodes, policy.MaxASTNodes), ""))
	}
	if depth > policy.MaxExprDepth {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, expr.GetSpan(), fmt.Sprintf("expression depth %d exceeds limit %d", depth, policy.MaxExprDepth), ""))
	}
	scope := newExprScope(env, nil, nil)
	outType := fc.inferExpr(expr, scope)
	if expected != nil {
		switch CheckAssignable(outType, expected) {
		case AssignNullableViolation:
			fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, expr.GetSpan(), fmt.Sprintf("expression evaluates to nullable %s, expected non-null %s", outType.String(), expected.String()), "provide a fallback with '??'"))
		case AssignMismatch:
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, expr.GetSpan(), fmt.Sprintf("expression evaluates to %s, expected %s", outType.String(), expected.String()), ""))
		case AssignDynamicWarning:
			fc.diags = append(fc.diags, newWarnDiag(CodeWarnDynamicAny, expr.GetSpan(), fmt.Sprintf("dynamic 'any' expression checked against %s at runtime", expected.String()), ""))
		}
	}
	return &CheckedExpr{expr: expr, env: env, outType: outType, policy: policy}, fc.diags
}

func loadImportedSources(file *FlowFile, base EndpointCatalog, loader SourceLoader, annReg AnnotationRegistry) (EndpointCatalog, *FlowFile, []Diagnostic) {
	var diags []Diagnostic
	var apiFiles []*APIFile
	var importedTypes []TypeDecl
	var importedFuncs []FnDecl
	seenPaths := make(map[string]bool)
	for _, imp := range file.Imports {
		clean, err := sanitizeImportPath(imp.Path)
		if err != nil {
			diags = append(diags, newErrorDiag(CodeImportInvalid, imp.Span, err.Error(), "use a relative path without '..'"))
			continue
		}
		if seenPaths[clean] {
			continue
		}
		seenPaths[clean] = true
		if loader == nil {
			if base != nil && !strings.HasSuffix(clean, ".fn") {
				continue
			}
			diags = append(diags, newErrorDiag(CodeImportInvalid, imp.Span, fmt.Sprintf("cannot resolve import %q without SourceLoader", imp.Path), "configure CheckOptions.SourceLoader or pre-build CheckOptions.Catalog"))
			continue
		}
		fname, src, err := loader.Load(clean)
		if err != nil {
			diags = append(diags, newErrorDiag(CodeImportInvalid, imp.Span, err.Error(), ""))
			continue
		}
		if strings.HasSuffix(clean, ".fn") {
			lib, pDiags := ParseFnLib(fname, src)
			diags = append(diags, pDiags...)
			if lib != nil {
				importedTypes = append(importedTypes, lib.Types...)
				importedFuncs = append(importedFuncs, lib.Functions...)
			}
			continue
		}
		af, pDiags := ParseAPI(fname, src)
		diags = append(diags, pDiags...)
		if af != nil {
			apiFiles = append(apiFiles, af)
		}
	}
	resolved := mergeImportedFnLib(file, importedTypes, importedFuncs)
	if len(apiFiles) == 0 {
		if base != nil {
			return base, resolved, diags
		}
		return NewMemoryCatalog(), resolved, diags
	}
	built, bDiags := BuildCatalogWithAnnotations(annReg, apiFiles...)
	diags = append(diags, bDiags...)
	if base != nil {
		return compositeCatalog{primary: built, fallback: base}, resolved, diags
	}
	return built, resolved, diags
}

func mergeImportedFnLib(file *FlowFile, types []TypeDecl, funcs []FnDecl) *FlowFile {
	if len(types) == 0 && len(funcs) == 0 {
		return file
	}
	cp := *file
	cp.Types = append(append([]TypeDecl(nil), types...), file.Types...)
	cp.Functions = append(append([]FnDecl(nil), funcs...), file.Functions...)
	return &cp
}

func (fc *flowChecker) checkASTBudget() {
	totalNodes := 0
	maxDep := 0
	visit := func(e Expr) {
		n, d := measureExpr(e)
		totalNodes += n
		if d > maxDep {
			maxDep = d
		}
	}
	for _, fn := range fc.file.Functions {
		visit(fn.Body)
	}
	fl := fc.file.Flow
	for _, in := range fl.Inputs {
		visit(in.Default)
	}
	for _, f := range fl.Fetches {
		visit(f.When)
		visit(f.With)
		for _, cl := range f.Transform {
			visitClauseExprs(cl, visit)
		}
	}
	for _, v := range fl.Views {
		for _, cl := range v.Clauses {
			visitClauseExprs(cl, visit)
		}
	}
	for _, st := range fl.Steps {
		if st.Kind == "let" && st.Let != nil {
			visit(st.Let.Expr)
			for _, lf := range st.Let.Fields {
				visit(lf.Val)
			}
		}
		if st.Kind == "return" && st.Return != nil {
			visit(st.Return.When)
			visit(st.Return.Value)
		}
	}
	for _, r := range fl.Rules {
		visit(r.Check)
		visit(r.Message)
	}
	if fl.Output != nil {
		visit(fl.Output.Object)
		for _, cl := range fl.Output.Clauses {
			visitClauseExprs(cl, visit)
		}
	}
	if fl.Commit != nil {
		visit(fl.Commit.When)
		visit(fl.Commit.With)
	}
	if totalNodes > fc.policy.MaxASTNodes {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, fl.Span, fmt.Sprintf("flow AST node count %d exceeds limit %d", totalNodes, fc.policy.MaxASTNodes), "simplify expressions or split flow"))
	}
	if maxDep > fc.policy.MaxExprDepth {
		fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, fl.Span, fmt.Sprintf("expression nesting depth %d exceeds limit %d", maxDep, fc.policy.MaxExprDepth), ""))
	}
}

func (fc *flowChecker) checkLocalTypes() {
	cat := fc.combinedCatalog()
	for _, td := range fc.file.Types {
		if _, dup := fc.localTypes[td.Name]; dup {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, td.Span, fmt.Sprintf("duplicate local type %q", td.Name), ""))
			continue
		}
		resolved, d := resolveTypeDecl(td, cat, fc.annotations)
		fc.diags = append(fc.diags, d...)
		fc.localTypes[td.Name] = resolved
	}
}

func (fc *flowChecker) combinedCatalog() EndpointCatalog {
	if len(fc.localTypes) == 0 {
		return fc.catalog
	}
	local := &MemoryCatalog{Types: fc.localTypes}
	return compositeCatalog{primary: local, fallback: fc.catalog}
}

func (fc *flowChecker) checkFunctions() {
	cat := fc.combinedCatalog()
	for _, fn := range fc.file.Functions {
		if _, dup := fc.funcs[fn.Name]; dup {
			fc.diags = append(fc.diags, newErrorDiag(CodeSymbolDuplicate, fn.Span, fmt.Sprintf("duplicate function %q", fn.Name), ""))
			continue
		}
		fc.funcs[fn.Name] = fn
		fc.diags = append(fc.diags, validateAnnotations(fn.Annotations, AnnTargetFn, nil, fc.annotations)...)
		params := make([]ParamTypeSpec, len(fn.Params))
		for i, pm := range fn.Params {
			pt, d := resolveTypeRef(pm.Type, cat, fc.annotations)
			fc.diags = append(fc.diags, d...)
			if pm.Optional {
				pt = pt.AsNullable()
			}
			params[i] = ParamTypeSpec{Name: pm.Name, Type: pt}
		}
		ret, d := resolveTypeRef(fn.ReturnType, cat, fc.annotations)
		fc.diags = append(fc.diags, d...)
		fc.fnParamTypes[fn.Name] = params
		fc.fnReturnTypes[fn.Name] = ret
	}
	fc.checkFnCyclesAndDepth()
	for _, fn := range fc.file.Functions {
		envMap := make(StaticEnv, len(fn.Params))
		taintFlags := make([]bool, len(fn.Params))
		for i, sp := range fc.fnParamTypes[fn.Name] {
			envMap[sp.Name] = sp.Type.Clone()
			taintFlags[i] = true // conservative: pure fn propagates param taint unless cleared by mask*
		}
		bodyType := fc.inferExpr(fn.Body, newExprScope(envMap, nil, nil))
		// Check if body explicitly clears taint via top-level mask*
		if call, ok := fn.Body.(*CallExpr); ok {
			if bf, okB := fc.builtins.Lookup(call.Name); okB && bf.ClearsTaint {
				for i := range taintFlags {
					taintFlags[i] = false
				}
			}
		}
		fc.fnTaintFlows[fn.Name] = taintFlags
		ret := fc.fnReturnTypes[fn.Name]
		switch CheckAssignable(bodyType, ret) {
		case AssignNullableViolation:
			fc.diags = append(fc.diags, newErrorDiag(CodeNullableAssign, fn.Body.GetSpan(), fmt.Sprintf("fn %s body returns nullable %s, declared %s", fn.Name, bodyType.String(), ret.String()), "add '??' fallback or mark return type nullable"))
		case AssignMismatch:
			fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fn.Body.GetSpan(), fmt.Sprintf("fn %s body returns %s, declared %s", fn.Name, bodyType.String(), ret.String()), ""))
		}
	}
}

func (fc *flowChecker) checkFnCyclesAndDepth() {
	adj := make(map[string][]string, len(fc.funcs))
	for name, fn := range fc.funcs {
		var callees []string
		collectCallNames(fn.Body, func(c string) {
			if _, ok := fc.funcs[c]; ok {
				callees = append(callees, c)
			}
		})
		sort.Strings(callees)
		adj[name] = callees
	}
	state := make(map[string]int) // 0=unvisited, 1=visiting, 2=done
	memoDepth := make(map[string]int)
	var dfs func(name string) int
	dfs = func(name string) int {
		if state[name] == 1 {
			fc.diags = append(fc.diags, newErrorDiag(CodeCycleFn, fc.funcs[name].Span, fmt.Sprintf("recursive function cycle detected involving fn %q", name), "FlowLang pure functions must be non-recursive"))
			return 0
		}
		if state[name] == 2 {
			return memoDepth[name]
		}
		state[name] = 1
		best := 1
		for _, nxt := range adj[name] {
			sub := 1 + dfs(nxt)
			if sub > best {
				best = sub
			}
		}
		state[name] = 2
		memoDepth[name] = best
		if best > fc.policy.MaxFnCallDepth {
			fc.diags = append(fc.diags, newErrorDiag(CodeBudgetExceeded, fc.funcs[name].Span, fmt.Sprintf("fn %q call depth %d exceeds policy max_fn_call_depth (%d)", name, best, fc.policy.MaxFnCallDepth), "flatten nested pure function calls"))
		}
		return best
	}
	for _, fn := range fc.file.Functions {
		dfs(fn.Name)
	}
}

func (fc *flowChecker) checkFlowAnnotationsAndDocs() {
	fl := fc.file.Flow
	fc.diags = append(fc.diags, validateAnnotations(fl.Annotations, AnnTargetFlow, nil, fc.annotations)...)
	if fc.policy.RequireDocs && strings.TrimSpace(fl.Doc) == "" {
		fc.diags = append(fc.diags, newErrorDiag(CodeDocRequired, fl.Span, fmt.Sprintf("flow %q requires a /// documentation comment under RequireDocs policy", fl.Name), "add /// description above flow declaration"))
	}
}

func (fc *flowChecker) checkInputs() {
	fields, d := resolveFields(fc.file.Flow.Inputs, fc.combinedCatalog(), fc.annotations)
	fc.diags = append(fc.diags, d...)
	for _, fd := range fc.file.Flow.Inputs {
		if fd.Default != nil {
			defType := fc.inferExpr(fd.Default, newExprScope(nil, nil, nil))
			spec := fields[fd.Name]
			if CheckAssignable(defType, spec.Type) == AssignMismatch {
				fc.diags = append(fc.diags, newErrorDiag(CodeTypeMismatch, fd.Default.GetSpan(), fmt.Sprintf("default value for input %q has type %s, expected %s", fd.Name, defType.String(), spec.Type.String()), ""))
			}
		}
	}
	fc.inputType = NewObjectType("Inputs", fields)
}
