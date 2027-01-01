package flowlang

import (
	"fmt"
	"path"
	"strings"
)

type diagCatalog interface {
	EndpointCatalog
	LookupTypeWithDiag(name string, span Span) (*ObjectType, *Diagnostic, bool)
	LookupEndpointWithDiag(id string, span Span) (*EndpointSpec, *Diagnostic, bool)
}

type importBinding struct {
	alias      string
	kind       ModuleKind
	resolved   *ResolvedImport
	apiMod     *apiModuleRecord
	fnMod      *fnModuleRecord
	subflow    *loadedSubflow
	symbols    map[string]bool
	deprecated string
	span       Span
}

type apiModuleRecord struct {
	path       string
	file       *APIFile
	bindings   map[string]*importBinding
	connectors map[string]*ConnectorSpec
	types      map[string]*ObjectType
	endpoints  map[string]*EndpointSpec
}

type fnModuleRecord struct {
	path      string
	lib       *FnLibFile
	bindings  map[string]*importBinding
	types     map[string]*ObjectType
	funcs     map[string]FnDecl
	canonName map[string]string
}

type loadedModuleGraph struct {
	rootFile *FlowFile
	bindings map[string]*importBinding
	apiMods  map[string]*apiModuleRecord
	fnMods   map[string]*fnModuleRecord
	fnOrder  []*fnModuleRecord
	subflows map[string]*loadedSubflow
	catalog  EndpointCatalog
}

type moduleLoaderState struct {
	opts         CheckOptions
	policy       CheckPolicy
	annReg       AnnotationRegistry
	visiting     []string
	subflowDepth int
	apiMods      map[string]*apiModuleRecord
	fnMods       map[string]*fnModuleRecord
	fnOrder      []*fnModuleRecord
	diags        []Diagnostic
}

func loadModuleGraph(file *FlowFile, opts CheckOptions, policy CheckPolicy, annReg AnnotationRegistry, visiting []string, subflowDepth int) (*loadedModuleGraph, []Diagnostic) {
	rootKey := normalizeModuleFileKey(file.File)
	stack := append([]string(nil), visiting...)
	if rootKey != "" && indexOfString(stack, rootKey) < 0 {
		stack = append(stack, rootKey)
	}
	st := &moduleLoaderState{
		opts:         opts,
		policy:       policy,
		annReg:       annReg,
		visiting:     stack,
		subflowDepth: subflowDepth,
		apiMods:      make(map[string]*apiModuleRecord),
		fnMods:       make(map[string]*fnModuleRecord),
	}
	bindings := st.loadImports(file.File, ModuleKindFlow, file.Imports)
	subflows := make(map[string]*loadedSubflow)
	for alias, b := range bindings {
		if b.subflow != nil {
			subflows[alias] = b.subflow
		}
	}
	cat := &scopedCatalog{
		bindings: bindings,
		fallback: opts.Catalog,
	}
	return &loadedModuleGraph{
		rootFile: file,
		bindings: bindings,
		apiMods:  st.apiMods,
		fnMods:   st.fnMods,
		fnOrder:  st.fnOrder,
		subflows: subflows,
		catalog:  cat,
	}, st.diags
}

func normalizeModuleFileKey(file string) string {
	s := strings.TrimSpace(strings.ReplaceAll(file, "\\", "/"))
	if s == "" {
		return ""
	}
	return path.Clean(s)
}

func (st *moduleLoaderState) loadImports(importerFile string, importerKind ModuleKind, imports []ImportDecl) map[string]*importBinding {
	bindings := make(map[string]*importBinding, len(imports))
	for _, imp := range imports {
		if _, dup := bindings[imp.Alias]; dup {
			st.diags = append(st.diags, newErrorDiag(CodeSymbolDuplicate, imp.Span, fmt.Sprintf("duplicate import alias %q", imp.Alias), "choose a distinct alias for each import"))
			continue
		}
		res, rDiag := ResolveImportPath(importerFile, imp.Path, st.opts.ModuleConfig)
		if rDiag != nil {
			d := *rDiag
			d.Span = imp.Span
			st.diags = append(st.diags, d)
			continue
		}
		if res.IsCapability {
			if importerKind != ModuleKindFlow {
				st.diags = append(st.diags, newErrorDiag(
					CodeCapabilityInPureModule, imp.Span,
					fmt.Sprintf("%s module cannot import capability %q", importerKind, imp.Path),
					"only .flow files may import and invoke cross-pack capabilities",
				))
				continue
			}
			if res.Deprecated != "" {
				st.diags = append(st.diags, newWarnDiag(CodeWarnDeprecated, imp.Span, fmt.Sprintf("import %q is deprecated: %s", imp.Path, res.Deprecated), ""))
			}
			sub := st.loadCapabilitySubflow(res, imp.Span)
			bindings[imp.Alias] = &importBinding{
				alias:      imp.Alias,
				kind:       ModuleKindFlow,
				resolved:   res,
				subflow:    sub,
				deprecated: res.Deprecated,
				span:       imp.Span,
			}
			continue
		}
		if res.Deprecated != "" {
			st.diags = append(st.diags, newWarnDiag(CodeWarnDeprecated, imp.Span, fmt.Sprintf("import %q is deprecated: %s", imp.Path, res.Deprecated), ""))
		}
		if importerKind != ModuleKindFlow && res.Kind == ModuleKindFlow {
			st.diags = append(st.diags, newErrorDiag(CodeImportInvalid, imp.Span, fmt.Sprintf("%s module cannot import .flow file %q", importerKind, imp.Path), "only .flow files may import sub-flows"))
			continue
		}
		if st.opts.SourceLoader == nil {
			if st.opts.Catalog != nil && res.Kind == ModuleKindAPI {
				continue
			}
			st.diags = append(st.diags, newErrorDiag(CodeImportInvalid, imp.Span, fmt.Sprintf("cannot resolve import %q without SourceLoader", imp.Path), "configure CheckOptions.SourceLoader or pre-build CheckOptions.Catalog"))
			continue
		}
		modKey, fname, src, err := loadSourceWithFallback(st.opts.SourceLoader, res)
		if err != nil {
			st.diags = append(st.diags, newErrorDiag(CodeImportInvalid, imp.Span, err.Error(), ""))
			continue
		}
		if idx := indexOfString(st.visiting, modKey); idx >= 0 {
			chain := append(append([]string(nil), st.visiting[idx:]...), modKey)
			st.diags = append(st.diags, newErrorDiag(CodeCycleImport, imp.Span, fmt.Sprintf("cyclic module import detected: %s", strings.Join(chain, " -> ")), "break the circular import dependency"))
			continue
		}

		b := &importBinding{
			alias:      imp.Alias,
			kind:       res.Kind,
			resolved:   res,
			symbols:    makeSymbolSet(res.Symbols),
			deprecated: res.Deprecated,
			span:       imp.Span,
		}
		switch res.Kind {
		case ModuleKindAPI:
			b.apiMod = st.loadAPIModule(modKey, fname, src)
		case ModuleKindFn:
			b.fnMod = st.loadFnModule(modKey, fname, src)
		case ModuleKindFlow:
			b.subflow = st.loadSubflowModule(modKey, fname, src, res, imp.Span)
		}
		bindings[imp.Alias] = b
	}
	return bindings
}

func loadSourceWithFallback(loader SourceLoader, res *ResolvedImport) (string, string, string, error) {
	fname, src, err := loader.Load(res.ResolvedPath)
	if err == nil {
		return res.ResolvedPath, fname, src, nil
	}
	if res.FallbackPath != "" {
		fname2, src2, err2 := loader.Load(res.FallbackPath)
		if err2 == nil {
			return res.FallbackPath, fname2, src2, nil
		}
	}
	return "", "", "", err
}

func makeSymbolSet(syms []string) map[string]bool {
	if len(syms) == 0 {
		return nil
	}
	m := make(map[string]bool, len(syms))
	for _, s := range syms {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			m[trimmed] = true
		}
	}
	return m
}

func (st *moduleLoaderState) loadAPIModule(modKey, fname, src string) *apiModuleRecord {
	if cached, ok := st.apiMods[modKey]; ok {
		return cached
	}
	af, pDiags := ParseAPI(fname, src)
	st.diags = append(st.diags, pDiags...)
	rec := &apiModuleRecord{
		path:       modKey,
		file:       af,
		connectors: make(map[string]*ConnectorSpec),
		types:      make(map[string]*ObjectType),
		endpoints:  make(map[string]*EndpointSpec),
	}
	if af == nil {
		st.apiMods[modKey] = rec
		return rec
	}

	st.visiting = append(st.visiting, modKey)
	rec.bindings = st.loadImports(modKey, ModuleKindAPI, af.Imports)
	st.visiting = st.visiting[:len(st.visiting)-1]

	// Inherit connectors from imported intra-pack .api modules, then register local connectors.
	allConns := make(map[string]*ConnectorSpec)
	for _, b := range rec.bindings {
		if b.apiMod != nil {
			for cn, cs := range b.apiMod.connectors {
				allConns[cn] = cs
			}
		}
	}
	for _, conn := range af.Connectors {
		spec, cd := buildConnectorSpec(conn)
		st.diags = append(st.diags, cd...)
		if _, dup := rec.connectors[conn.Name]; dup {
			st.diags = append(st.diags, newErrorDiag(CodeSymbolDuplicate, conn.Span, fmt.Sprintf("duplicate connector %q", conn.Name), ""))
			continue
		}
		rec.connectors[conn.Name] = spec
		allConns[conn.Name] = spec
	}

	// Register type placeholders then resolve using scoped catalog.
	for _, td := range af.Types {
		if _, dup := rec.types[td.Name]; dup {
			st.diags = append(st.diags, newErrorDiag(CodeSymbolDuplicate, td.Span, fmt.Sprintf("duplicate type %q", td.Name), ""))
			continue
		}
		rec.types[td.Name] = NewObjectType(td.Name, nil)
	}
	typeCat := &scopedCatalog{ownTypes: rec.types, bindings: rec.bindings}
	for _, td := range af.Types {
		resolved, tdDiags := resolveTypeDecl(td, typeCat, st.annReg)
		st.diags = append(st.diags, tdDiags...)
		rec.types[td.Name] = resolved
	}

	// Build endpoints using combined connector map and scoped type catalog.
	epCat := &MemoryCatalog{Connectors: allConns, Types: rec.types, Endpoints: rec.endpoints}
	for _, ep := range af.Endpoints {
		spec, epDiags := buildEndpointSpecWithTypeCat(ep, epCat, typeCat, st.annReg)
		st.diags = append(st.diags, epDiags...)
		if _, dup := rec.endpoints[ep.ID]; dup {
			st.diags = append(st.diags, newErrorDiag(CodeSymbolDuplicate, ep.Span, fmt.Sprintf("duplicate endpoint %q", ep.ID), ""))
			continue
		}
		rec.endpoints[ep.ID] = spec
	}
	st.apiMods[modKey] = rec
	return rec
}

func buildEndpointSpecWithTypeCat(ep EndpointDecl, connCat *MemoryCatalog, typeCat EndpointCatalog, reg AnnotationRegistry) (*EndpointSpec, []Diagnostic) {
	var diags []Diagnostic
	eff := Effect(strings.ToLower(strings.TrimSpace(ep.Effect)))
	switch eff {
	case EffectRead, EffectWrite, EffectDestructive:
	default:
		diags = append(diags, newErrorDiag(CodeSecEffect, ep.Span, fmt.Sprintf("endpoint %q must declare effect: read | write | destructive", ep.ID), ""))
	}
	if strings.Contains(ep.Path, "://") {
		diags = append(diags, newErrorDiag(CodeSecEnvLeak, ep.Span, fmt.Sprintf("endpoint %q path must be relative without scheme/host: %q", ep.ID, ep.Path), "remove host/scheme; host injects base_url at runtime"))
	}
	proto := "http"
	var pgSpec *PaginationSpec
	if ep.Connector != "" {
		conn, ok := connCat.Connectors[ep.Connector]
		if !ok {
			diags = append(diags, newErrorDiag(CodeSymbolUndefined, ep.Span, fmt.Sprintf("unknown connector %q on endpoint %q", ep.Connector, ep.ID), ""))
		} else {
			proto = conn.Protocol
			if ep.Pagination != "" {
				if p, exists := conn.Paginations[ep.Pagination]; exists {
					cp := p
					pgSpec = &cp
				} else {
					diags = append(diags, newErrorDiag(CodeSymbolUndefined, ep.Span, fmt.Sprintf("unknown pagination %q on connector %q", ep.Pagination, conn.Name), ""))
				}
			}
		}
	}
	inputFields, inDiags := resolveFields(ep.Inputs, typeCat, reg)
	diags = append(diags, inDiags...)
	outType, outDiags := resolveTypeRef(ep.Output, typeCat, reg)
	diags = append(diags, outDiags...)
	diags = append(diags, validateAnnotations(ep.Annotations, AnnTargetEndpoint, nil, reg)...)
	return &EndpointSpec{
		ID: ep.ID, Connector: ep.Connector, Protocol: proto, Effect: eff,
		Method: strings.ToUpper(ep.Method), Path: ep.Path, Pagination: pgSpec,
		Input: NewObjectType(ep.ID+".Input", inputFields), Output: outType,
		Doc: ep.Doc, Annotations: ep.Annotations,
	}, diags
}

func (st *moduleLoaderState) loadFnModule(modKey, fname, src string) *fnModuleRecord {
	if cached, ok := st.fnMods[modKey]; ok {
		return cached
	}
	lib, pDiags := ParseFnLib(fname, src)
	st.diags = append(st.diags, pDiags...)
	rec := &fnModuleRecord{
		path:      modKey,
		lib:       lib,
		types:     make(map[string]*ObjectType),
		funcs:     make(map[string]FnDecl),
		canonName: make(map[string]string),
	}
	if lib == nil {
		st.fnMods[modKey] = rec
		return rec
	}

	st.visiting = append(st.visiting, modKey)
	rec.bindings = st.loadImports(modKey, ModuleKindFn, lib.Imports)
	st.visiting = st.visiting[:len(st.visiting)-1]

	// Resolve types in this .fn module now (dependencies already resolved in DFS post-order).
	for _, td := range lib.Types {
		if _, dup := rec.types[td.Name]; dup {
			st.diags = append(st.diags, newErrorDiag(CodeSymbolDuplicate, td.Span, fmt.Sprintf("duplicate type %q in %s", td.Name, modKey), ""))
			continue
		}
		rec.types[td.Name] = NewObjectType(td.Name, nil)
	}
	typeCat := &scopedCatalog{ownTypes: rec.types, bindings: rec.bindings}
	for _, td := range lib.Types {
		resolved, tdDiags := resolveTypeDecl(td, typeCat, st.annReg)
		st.diags = append(st.diags, tdDiags...)
		rec.types[td.Name] = resolved
	}
	for _, fn := range lib.Functions {
		if _, dup := rec.funcs[fn.Name]; dup {
			st.diags = append(st.diags, newErrorDiag(CodeSymbolDuplicate, fn.Span, fmt.Sprintf("duplicate function %q in %s", fn.Name, modKey), ""))
			continue
		}
		canon := modKey + "::" + fn.Name
		fnCopy := fn
		fnCopy.Name = canon
		rec.funcs[fn.Name] = fnCopy
		rec.canonName[fn.Name] = canon
	}
	st.fnMods[modKey] = rec
	st.fnOrder = append(st.fnOrder, rec)
	return rec
}

func indexOfString(slice []string, target string) int {
	for i, s := range slice {
		if s == target {
			return i
		}
	}
	return -1
}
