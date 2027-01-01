package flowlang

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

func mergeSourceMaps(maps ...map[string]string) map[string]string {
	total := 0
	for _, m := range maps {
		total += len(m)
	}
	if total == 0 {
		return nil
	}
	out := make(map[string]string, total*2)
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
			if clean := path.Clean(strings.ReplaceAll(k, "\\", "/")); clean != k {
				out[clean] = v
			}
		}
	}
	return out
}

// detectImportPathContext reports whether the completion cursor (or prefix) is inside an import path string.
func detectImportPathContext(req ideCompleteReq) (string, bool) {
	if req.FlowSource != "" && req.Line > 0 && req.Col > 0 {
		lines := strings.Split(strings.ReplaceAll(req.FlowSource, "\r\n", "\n"), "\n")
		if req.Line >= 1 && req.Line <= len(lines) {
			ln := lines[req.Line-1]
			idx := req.Col - 1
			if idx > len(ln) {
				idx = len(ln)
			}
			if idx > 0 {
				before := ln[:idx]
				if p, ok := extractImportStringPrefix(before); ok {
					if req.Prefix != "" {
						return req.Prefix, true
					}
					return p, true
				}
			}
		}
	}
	trimmed := strings.TrimSpace(req.Prefix)
	if strings.HasPrefix(trimmed, "api/") || strings.HasPrefix(trimmed, "fn/") ||
		strings.HasPrefix(trimmed, "flow/") || strings.HasPrefix(trimmed, "@") {
		return trimmed, true
	}
	return "", false
}

func extractImportStringPrefix(beforeCursor string) (string, bool) {
	trimmed := strings.TrimSpace(beforeCursor)
	if !strings.HasPrefix(trimmed, "import ") && !strings.HasPrefix(trimmed, "import\t") {
		return "", false
	}
	fromIdx := strings.Index(beforeCursor, "from")
	if fromIdx < 0 {
		return "", false
	}
	afterFrom := beforeCursor[fromIdx+4:]
	qIdx := strings.IndexByte(afterFrom, '"')
	if qIdx < 0 {
		return "", false
	}
	inside := afterFrom[qIdx+1:]
	if strings.ContainsRune(inside, '"') {
		return "", false // already closed string literal
	}
	return inside, true
}

func collectImportPathCompletions(req ideCompleteReq) []IDECompletionItem {
	roots, err := effectiveModuleRoots(req.ModuleConfig)
	if err != nil {
		roots = ModuleRoots{API: "apis", Fn: "fns", Flow: "flows"}
	}
	var items []IDECompletionItem

	addLogical := func(sources map[string]string, rootDir, prefix, ext, desc string) {
		keys := make([]string, 0, len(sources))
		for k := range sources {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			clean := path.Clean(strings.ReplaceAll(k, "\\", "/"))
			rel := clean
			if rootDir != "" && strings.HasPrefix(rel, rootDir+"/") {
				rel = strings.TrimPrefix(rel, rootDir+"/")
			}
			rel = strings.TrimSuffix(rel, ext)
			if rel == "" || strings.HasPrefix(rel, "vendor/") {
				continue
			}
			logical := prefix + "/" + rel
			items = append(items, IDECompletionItem{
				Label:      logical,
				Kind:       "module",
				Detail:     fmt.Sprintf("%s (%s)", desc, clean),
				InsertText: logical,
			})
		}
	}

	addLogical(req.APISources, roots.API, "api", ".api", "API contract")
	addLogical(req.FnSources, roots.Fn, "fn", ".fn", "Pure fn library")
	addLogical(req.FlowSources, roots.Flow, "flow", ".flow", "Read-only sub-flow")

	if req.ModuleConfig != nil {
		pkgNames := make([]string, 0, len(req.ModuleConfig.Packages))
		for name := range req.ModuleConfig.Packages {
			pkgNames = append(pkgNames, name)
		}
		sort.Strings(pkgNames)
		for _, pkgName := range pkgNames {
			pkg := req.ModuleConfig.Packages[pkgName]
			exKeys := make([]string, 0, len(pkg.Exports))
			for ek := range pkg.Exports {
				exKeys = append(exKeys, ek)
			}
			sort.Strings(exKeys)
			for _, ek := range exKeys {
				spec := pkg.Exports[ek]
				lbl := pkgName + "/" + ek
				detail := fmt.Sprintf("package export (%s)", spec.From)
				if spec.Deprecated != "" {
					detail += " [deprecated]"
				}
				items = append(items, IDECompletionItem{
					Label:      lbl,
					Kind:       "module",
					Detail:     detail,
					InsertText: lbl,
				})
			}
		}
		capNames := make([]string, 0, len(req.ModuleConfig.Capabilities))
		for name := range req.ModuleConfig.Capabilities {
			capNames = append(capNames, name)
		}
		sort.Strings(capNames)
		for _, pkgName := range capNames {
			capPkg := req.ModuleConfig.Capabilities[pkgName]
			exKeys := make([]string, 0, len(capPkg.Exports))
			for ek := range capPkg.Exports {
				exKeys = append(exKeys, ek)
			}
			sort.Strings(exKeys)
			for _, ek := range exKeys {
				stub := capPkg.Exports[ek]
				lbl := pkgName + "/" + ek
				detail := fmt.Sprintf("capability [%s, worst_case_read_calls: %d]", effectiveStubEffect(stub), stub.WorstCaseReadCalls)
				if stub.Summary != "" {
					detail += " - " + stub.Summary
				}
				if stub.Deprecated != "" {
					detail += " [deprecated]"
				}
				items = append(items, IDECompletionItem{
					Label:      lbl,
					Kind:       "module",
					Detail:     detail,
					InsertText: lbl,
				})
			}
		}
	}
	return items
}

func collectImportedModuleSymbolCompletions(req ideCompleteReq) []IDECompletionItem {
	hasCaps := req.ModuleConfig != nil && len(req.ModuleConfig.Capabilities) > 0
	if req.FlowSource == "" || (len(req.FnSources) == 0 && len(req.APISources) == 0 && len(req.FlowSources) == 0 && !hasCaps) {
		return nil
	}
	ff, _ := ParseFlow("buffer.flow", req.FlowSource)
	if ff == nil || len(ff.Imports) == 0 {
		return nil
	}
	merged := mergeSourceMaps(req.APISources, req.FnSources, req.FlowSources)
	loader := MapSourceLoader{Files: merged}
	var items []IDECompletionItem

	for _, imp := range ff.Imports {
		res, diag := ResolveImportPath("buffer.flow", imp.Path, req.ModuleConfig)
		if diag != nil || res == nil {
			continue
		}
		if res.IsCapability && res.CapabilityStub != nil {
			items = append(items, IDECompletionItem{
				Label:      imp.Alias,
				Kind:       "module",
				Detail:     formatCapabilityStubSignature(res.PackageName+"/"+res.ExportKey, *res.CapabilityStub),
				InsertText: imp.Alias,
			})
			continue
		}
		_, fname, src, err := loadSourceWithFallback(loader, res)
		if err != nil {
			continue
		}
		symSet := makeSymbolSet(res.Symbols)
		switch res.Kind {
		case ModuleKindFn:
			lib, _ := ParseFnLib(fname, src)
			if lib == nil {
				continue
			}
			for _, fn := range lib.Functions {
				if symSet != nil && !symSet[fn.Name] {
					continue
				}
				lbl := imp.Alias + "." + fn.Name
				items = append(items, IDECompletionItem{
					Label:      lbl,
					Kind:       "function",
					Detail:     formatFnDeclSig(imp.Alias+"."+fn.Name, fn),
					InsertText: lbl + "()",
				})
			}
			for _, td := range lib.Types {
				if symSet != nil && !symSet[td.Name] {
					continue
				}
				lbl := imp.Alias + "." + td.Name
				items = append(items, IDECompletionItem{
					Label:      lbl,
					Kind:       "type",
					Detail:     "type " + lbl,
					InsertText: lbl,
				})
			}
		case ModuleKindFlow:
			subFF, _ := ParseFlow(fname, src)
			if subFF != nil && subFF.Flow != nil {
				items = append(items, IDECompletionItem{
					Label:      imp.Alias,
					Kind:       "module",
					Detail:     "sub-flow " + subFF.Flow.Name,
					InsertText: imp.Alias,
				})
			}
		}
	}
	return items
}

func formatFnDeclSig(name string, fn FnDecl) string {
	params := make([]string, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = p.Name + ": " + typeRefToString(p.Type)
	}
	return fmt.Sprintf("fn %s(%s) -> %s", name, strings.Join(params, ", "), typeRefToString(fn.ReturnType))
}

func lookupHoverFromModuleSources(sym string, req ideHoverReq) (map[string]any, bool) {
	if len(req.FnSources) > 0 {
		targetName := sym
		if dot := strings.LastIndexByte(sym, '.'); dot >= 0 {
			targetName = sym[dot+1:]
		}
		keys := make([]string, 0, len(req.FnSources))
		for k := range req.FnSources {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			lib, _ := ParseFnLib(k, req.FnSources[k])
			if lib == nil {
				continue
			}
			for _, fn := range lib.Functions {
				if fn.Name == targetName {
					return map[string]any{
						"title":  sym,
						"detail": formatFnDeclSig(sym, fn),
						"doc":    fn.Doc,
					}, true
				}
			}
			for _, td := range lib.Types {
				if td.Name == targetName {
					return map[string]any{
						"title":  sym,
						"detail": "type " + sym,
						"doc":    td.Doc,
					}, true
				}
			}
		}
	}
	if len(req.FlowSources) > 0 {
		keys := make([]string, 0, len(req.FlowSources))
		for k := range req.FlowSources {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ff, _ := ParseFlow(k, req.FlowSources[k])
			if ff != nil && ff.Flow != nil && ff.Flow.Name == sym {
				return map[string]any{
					"title":  ff.Flow.Name,
					"detail": "flow " + ff.Flow.Name,
					"doc":    ff.Flow.Doc,
				}, true
			}
		}
	}
	if res, ok := lookupHoverFromCapabilities(sym, req); ok {
		return res, true
	}
	return nil, false
}

func lookupHoverFromCapabilities(sym string, req ideHoverReq) (map[string]any, bool) {
	if req.ModuleConfig == nil || len(req.ModuleConfig.Capabilities) == 0 {
		return nil, false
	}
	// 1. Direct "@org/pkg/<export_key>" match.
	if res, diag := ResolveImportPath("buffer.flow", sym, req.ModuleConfig); diag == nil && res != nil && res.IsCapability && res.CapabilityStub != nil {
		return buildCapabilityHoverResult(res.PackageName+"/"+res.ExportKey, *res.CapabilityStub), true
	}
	// 2. Alias match from optional FlowSource import declarations.
	if req.FlowSource != "" {
		if ff, _ := ParseFlow("buffer.flow", req.FlowSource); ff != nil {
			for _, imp := range ff.Imports {
				if imp.Alias != sym {
					continue
				}
				if res, diag := ResolveImportPath("buffer.flow", imp.Path, req.ModuleConfig); diag == nil && res != nil && res.IsCapability && res.CapabilityStub != nil {
					return buildCapabilityHoverResult(res.PackageName+"/"+res.ExportKey, *res.CapabilityStub), true
				}
			}
		}
	}
	// 3. Export-key lookup across configured capability packages.
	pkgNames := make([]string, 0, len(req.ModuleConfig.Capabilities))
	for name := range req.ModuleConfig.Capabilities {
		pkgNames = append(pkgNames, name)
	}
	sort.Strings(pkgNames)
	for _, pkgName := range pkgNames {
		if stub, ok := req.ModuleConfig.Capabilities[pkgName].Exports[sym]; ok {
			return buildCapabilityHoverResult(pkgName+"/"+sym, stub), true
		}
	}
	return nil, false
}

func buildCapabilityHoverResult(fullRef string, stub CapabilityExportStub) map[string]any {
	sig := formatCapabilityStubSignature(fullRef, stub)
	tags := collectStubSensitivityTags(stub.Output)
	var docParts []string
	if stub.Summary != "" {
		docParts = append(docParts, stub.Summary)
	}
	docParts = append(docParts, fmt.Sprintf("Worst-case read calls: %d", stub.WorstCaseReadCalls))
	if len(tags) > 0 {
		docParts = append(docParts, "Sensitivity tags: "+strings.Join(tags, ", "))
	}
	if stub.Deprecated != "" {
		docParts = append(docParts, "Deprecated: "+stub.Deprecated)
	}
	return map[string]any{
		"title":  fullRef,
		"detail": sig,
		"doc":    strings.Join(docParts, "\n"),
	}
}

func formatCapabilityStubSignature(fullRef string, stub CapabilityExportStub) string {
	inKeys := make([]string, 0, len(stub.Inputs))
	for k := range stub.Inputs {
		inKeys = append(inKeys, k)
	}
	sort.Strings(inKeys)
	inParts := make([]string, 0, len(inKeys))
	for _, k := range inKeys {
		f := stub.Inputs[k]
		opt := ""
		if !f.Required {
			opt = "?"
		}
		inParts = append(inParts, fmt.Sprintf("%s%s: %s", k, opt, f.Type))
	}
	outStr := formatStubOutputSignature(stub)
	return fmt.Sprintf("capability %s(%s) -> %s [%s, worst_case_read_calls: %d]",
		fullRef, strings.Join(inParts, ", "), outStr, effectiveStubEffect(stub), stub.WorstCaseReadCalls)
}

func formatStubOutputSignature(stub CapabilityExportStub) string {
	if len(stub.Output) == 0 {
		if stub.OutputType != "" {
			return stub.OutputType
		}
		return "any"
	}
	keys := make([]string, 0, len(stub.Output))
	for k := range stub.Output {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		f := stub.Output[k]
		s := fmt.Sprintf("%s: %s", k, f.Type)
		if f.Sensitivity != "" {
			s += " @" + f.Sensitivity
		}
		parts = append(parts, s)
	}
	obj := "{ " + strings.Join(parts, ", ") + " }"
	if strings.HasPrefix(strings.TrimSpace(stub.OutputType), "list<") {
		return "list<" + obj + ">"
	}
	return obj
}

func collectStubSensitivityTags(fields map[string]StubFieldSpec) []string {
	seen := make(map[string]bool)
	var walk func(prefix string, m map[string]StubFieldSpec)
	walk = func(prefix string, m map[string]StubFieldSpec) {
		for k, f := range m {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			if f.Sensitivity != "" {
				seen[p+"=@"+f.Sensitivity] = true
			}
			if len(f.Fields) > 0 {
				walk(p, f.Fields)
			}
			if f.Elem != nil {
				if f.Elem.Sensitivity != "" {
					seen[p+"[]=@"+f.Elem.Sensitivity] = true
				}
				if len(f.Elem.Fields) > 0 {
					walk(p+"[]", f.Elem.Fields)
				}
			}
		}
	}
	walk("", fields)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func effectiveStubEffect(stub CapabilityExportStub) string {
	if eff := strings.TrimSpace(stub.Effect); eff != "" {
		return eff
	}
	return string(EffectRead)
}
