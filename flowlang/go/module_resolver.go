package flowlang

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// ModuleKind identifies whether a resolved import targets a .api, .fn, or .flow file.
type ModuleKind string

const (
	ModuleKindAPI  ModuleKind = "api"
	ModuleKindFn   ModuleKind = "fn"
	ModuleKindFlow ModuleKind = "flow"
)

const maxModuleFolderDepth = 4

// ResolvedImport is the sandboxed resolution result of an import declaration.
type ResolvedImport struct {
	RawPath        string
	ResolvedPath   string
	FallbackPath   string
	Kind           ModuleKind
	IsVendor       bool
	IsCapability   bool
	PackageName    string
	ExportKey      string
	Symbols        []string
	Effect         string
	Deprecated     string
	CapabilityStub *CapabilityExportStub
	CapabilityPkg  *CapabilityPackageStub
}

func effectiveModuleRoots(cfg *ModuleConfig) (ModuleRoots, error) {
	roots := ModuleRoots{API: "apis", Fn: "fns", Flow: "flows"}
	if cfg == nil {
		return roots, nil
	}
	if s := strings.TrimSpace(cfg.Roots.API); s != "" {
		clean, err := sanitizeRootDir(s)
		if err != nil {
			return roots, err
		}
		roots.API = clean
	}
	if s := strings.TrimSpace(cfg.Roots.Fn); s != "" {
		clean, err := sanitizeRootDir(s)
		if err != nil {
			return roots, err
		}
		roots.Fn = clean
	}
	if s := strings.TrimSpace(cfg.Roots.Flow); s != "" {
		clean, err := sanitizeRootDir(s)
		if err != nil {
			return roots, err
		}
		roots.Flow = clean
	}
	return roots, nil
}

func sanitizeRootDir(raw string) (string, error) {
	clean, err := sanitizeImportPath(raw)
	if err != nil {
		return "", err
	}
	return strings.Trim(clean, "/"), nil
}

// ResolveImportPath validates and resolves rawImport relative to importerFile and ModuleConfig.
func ResolveImportPath(importerFile, rawImport string, cfg *ModuleConfig) (*ResolvedImport, *Diagnostic) {
	raw := strings.TrimSpace(rawImport)
	if diag := validateRawImportSyntax(raw); diag != nil {
		return nil, diag
	}
	roots, err := effectiveModuleRoots(cfg)
	if err != nil {
		d := newErrorDiag(CodeImportInvalid, Span{}, err.Error(), "configure valid relative module roots without '..'")
		return nil, &d
	}

	if cfg != nil && len(cfg.Aliases) > 0 {
		if expanded, matched := expandModuleAlias(raw, cfg.Aliases); matched {
			return resolveAliasedPath(raw, expanded, roots)
		}
	}
	if strings.HasPrefix(raw, "api/") {
		return resolveLogicalRootImport(raw, strings.TrimPrefix(raw, "api/"), ModuleKindAPI, roots.API, ".api")
	}
	if strings.HasPrefix(raw, "fn/") {
		return resolveLogicalRootImport(raw, strings.TrimPrefix(raw, "fn/"), ModuleKindFn, roots.Fn, ".fn")
	}
	if strings.HasPrefix(raw, "flow/") {
		return resolveLogicalRootImport(raw, strings.TrimPrefix(raw, "flow/"), ModuleKindFlow, roots.Flow, ".flow")
	}
	if strings.HasPrefix(raw, "@") {
		return resolveVendorImport(raw, cfg)
	}
	return resolveRelativeImport(importerFile, raw, roots)
}

func validateRawImportSyntax(raw string) *Diagnostic {
	if raw == "" {
		d := newErrorDiag(CodeImportInvalid, Span{}, "empty import path", "specify a module path such as \"api/mall\" or \"fn/pricing\"")
		return &d
	}
	if strings.Contains(raw, "\\") || strings.HasPrefix(raw, "/") {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("absolute or backslash import path forbidden: %q", raw), "use logical root paths (api/, fn/, flow/) or ./ relative paths")
		return &d
	}
	if strings.HasSuffix(raw, "/") || raw == "." || raw == "./" {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("directory or implicit index import is forbidden: %q", raw), "import a concrete module file explicitly")
		return &d
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("parent traversal '..' is forbidden in import: %q", raw), "use logical root paths api/, fn/, or flow/ instead of '..'")
			return &d
		}
	}
	return nil
}

func checkImplicitIndexAndDepth(rawPath, relUnderRoot string) *Diagnostic {
	clean := path.Clean(relUnderRoot)
	if clean == "." || clean == "" || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "/") {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("invalid import path: %q", rawPath), "")
		return &d
	}
	base := path.Base(clean)
	stem := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(base, ".api"), ".fn"), ".flow")
	if stem == "index" {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("implicit index directory lookup is forbidden in import %q", rawPath), "use an explicit module filename instead of index")
		return &d
	}
	segs := strings.Split(clean, "/")
	folderDepth := len(segs) - 1
	if folderDepth > maxModuleFolderDepth {
		d := newErrorDiag(
			CodeImportInvalid, Span{},
			fmt.Sprintf("import %q exceeds maximum folder depth %d beneath root (got %d)", rawPath, maxModuleFolderDepth, folderDepth),
			"flatten module directory hierarchy to at most 4 subfolders beneath root",
		)
		return &d
	}
	return nil
}

func resolveLogicalRootImport(raw, sub string, kind ModuleKind, rootDir, ext string) (*ResolvedImport, *Diagnostic) {
	if strings.TrimSpace(sub) == "" || strings.Contains(sub, "//") {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("invalid logical import path %q", raw), "")
		return nil, &d
	}
	for _, seg := range strings.Split(sub, "/") {
		if seg == "" || seg == "." || seg == ".." {
			d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("invalid path segment in import %q", raw), "")
			return nil, &d
		}
	}
	if hasConflictingExt(sub, ext) {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("import %q has mismatched extension for %s/ root", raw, kind), fmt.Sprintf("expected %s file under %s/", ext, kind))
		return nil, &d
	}
	if !strings.HasSuffix(sub, ext) {
		sub += ext
	}
	if diag := checkImplicitIndexAndDepth(raw, sub); diag != nil {
		return nil, diag
	}
	resolved := path.Clean(rootDir + "/" + sub)
	return &ResolvedImport{
		RawPath:      raw,
		ResolvedPath: resolved,
		Kind:         kind,
	}, nil
}

func hasConflictingExt(p, expectedExt string) bool {
	for _, ext := range []string{".api", ".fn", ".flow"} {
		if strings.HasSuffix(p, ext) && ext != expectedExt {
			return true
		}
	}
	return false
}

func expandModuleAlias(raw string, aliases map[string]string) (string, bool) {
	if target, ok := aliases[raw]; ok {
		return target, true
	}
	keys := make([]string, 0, len(aliases))
	for k := range aliases {
		if strings.HasSuffix(k, "/*") {
			keys = append(keys, k)
		}
	}
	// Longest prefix match first for determinism.
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, pat := range keys {
		prefix := strings.TrimSuffix(pat, "*")
		if strings.HasPrefix(raw, prefix) {
			rest := strings.TrimPrefix(raw, prefix)
			target := aliases[pat]
			if strings.HasSuffix(target, "*") {
				return strings.TrimSuffix(target, "*") + rest, true
			}
			return strings.TrimRight(target, "/") + "/" + rest, true
		}
	}
	return "", false
}

func resolveAliasedPath(raw, expanded string, roots ModuleRoots) (*ResolvedImport, *Diagnostic) {
	if diag := validateRawImportSyntax(expanded); diag != nil {
		return nil, diag
	}
	if strings.HasPrefix(expanded, "api/") {
		res, diag := resolveLogicalRootImport(raw, strings.TrimPrefix(expanded, "api/"), ModuleKindAPI, roots.API, ".api")
		if res != nil {
			res.RawPath = raw
		}
		return res, diag
	}
	if strings.HasPrefix(expanded, "fn/") {
		res, diag := resolveLogicalRootImport(raw, strings.TrimPrefix(expanded, "fn/"), ModuleKindFn, roots.Fn, ".fn")
		if res != nil {
			res.RawPath = raw
		}
		return res, diag
	}
	if strings.HasPrefix(expanded, "flow/") {
		res, diag := resolveLogicalRootImport(raw, strings.TrimPrefix(expanded, "flow/"), ModuleKindFlow, roots.Flow, ".flow")
		if res != nil {
			res.RawPath = raw
		}
		return res, diag
	}

	kind, ext := inferKindAndExtFromPath(expanded, roots)
	target := expanded
	if ext != "" && !strings.HasSuffix(target, ".api") && !strings.HasSuffix(target, ".fn") && !strings.HasSuffix(target, ".flow") {
		target += ext
	}
	clean := path.Clean(target)
	rel := stripKnownRoot(clean, roots)
	if diag := checkImplicitIndexAndDepth(raw, rel); diag != nil {
		return nil, diag
	}
	return &ResolvedImport{
		RawPath:      raw,
		ResolvedPath: clean,
		Kind:         kind,
	}, nil
}

func resolveVendorImport(raw string, cfg *ModuleConfig) (*ResolvedImport, *Diagnostic) {
	segs := strings.Split(raw, "/")
	if len(segs) < 3 || segs[0] == "@" || segs[1] == "" {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("invalid scoped import %q", raw), "expected \"@org/pkg/<export_key>\" or a configured workspace alias")
		return nil, &d
	}
	pkgName := segs[0] + "/" + segs[1]
	exportKey := strings.Join(segs[2:], "/")
	if cfg == nil || (len(cfg.Packages) == 0 && len(cfg.Capabilities) == 0) {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("undeclared package dependency %q", pkgName), "declare the package in pack.yaml / ModuleConfig.Packages or ModuleConfig.Capabilities")
		return nil, &d
	}
	pkg, ok := cfg.Packages[pkgName]
	if !ok {
		if capPkg, isCap := cfg.Capabilities[pkgName]; isCap {
			return resolveCapabilityImport(raw, pkgName, exportKey, capPkg)
		}
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("undeclared package dependency %q", pkgName), "add the dependency to pack.yaml / ModuleConfig.Packages or ModuleConfig.Capabilities")
		return nil, &d
	}
	spec, exported := pkg.Exports[exportKey]
	if !exported {
		d := newErrorDiag(
			CodeModuleNotExported, Span{},
			fmt.Sprintf("module %q is not exported by package %q", exportKey, pkgName),
			"import only paths declared in the package's pack.yaml exports table",
		)
		return nil, &d
	}
	vendorDir, err := sanitizeRootDir(pkg.VendorDir)
	if err != nil || vendorDir == "" {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("invalid vendor_dir %q for package %q", pkg.VendorDir, pkgName), "")
		return nil, &d
	}
	fromPath := strings.TrimSpace(spec.From)
	if diag := validateRawImportSyntax(fromPath); diag != nil {
		return nil, diag
	}
	cleanFrom := path.Clean(fromPath)
	kind, ext := inferVendorKind(cleanFrom, exportKey)
	if ext != "" && !strings.HasSuffix(cleanFrom, ".api") && !strings.HasSuffix(cleanFrom, ".fn") && !strings.HasSuffix(cleanFrom, ".flow") {
		cleanFrom += ext
	}
	relFrom := stripKnownRoot(cleanFrom, ModuleRoots{API: "apis", Fn: "fns", Flow: "flows"})
	if diag := checkImplicitIndexAndDepth(raw, relFrom); diag != nil {
		return nil, diag
	}
	resolved := path.Clean(vendorDir + "/" + cleanFrom)
	if !strings.HasPrefix(resolved, vendorDir+"/") {
		d := newErrorDiag(CodeImportInvalid, Span{}, fmt.Sprintf("vendor export %q escapes vendor directory %q", raw, vendorDir), "")
		return nil, &d
	}
	return &ResolvedImport{
		RawPath:      raw,
		ResolvedPath: resolved,
		Kind:         kind,
		IsVendor:     true,
		PackageName:  pkgName,
		ExportKey:    exportKey,
		Symbols:      append([]string(nil), spec.Symbols...),
		Effect:       strings.ToLower(strings.TrimSpace(spec.Effect)),
		Deprecated:   strings.TrimSpace(spec.Deprecated),
	}, nil
}

func resolveCapabilityImport(raw, pkgName, exportKey string, capPkg CapabilityPackageStub) (*ResolvedImport, *Diagnostic) {
	stub, exported := capPkg.Exports[exportKey]
	if !exported {
		d := newErrorDiag(
			CodeModuleNotExported, Span{},
			fmt.Sprintf("capability %q is not exported by package %q", exportKey, pkgName),
			"import only export keys declared in the package's capability contract stub",
		)
		return nil, &d
	}
	stubCopy := stub
	pkgCopy := capPkg
	return &ResolvedImport{
		RawPath:        raw,
		ResolvedPath:   pkgName + "/" + exportKey,
		Kind:           ModuleKindFlow,
		IsVendor:       true,
		IsCapability:   true,
		PackageName:    pkgName,
		ExportKey:      exportKey,
		Effect:         strings.ToLower(strings.TrimSpace(stub.Effect)),
		Deprecated:     strings.TrimSpace(stub.Deprecated),
		CapabilityStub: &stubCopy,
		CapabilityPkg:  &pkgCopy,
	}, nil
}

func resolveRelativeImport(importerFile, raw string, roots ModuleRoots) (*ResolvedImport, *Diagnostic) {
	rel := strings.TrimPrefix(raw, "./")
	cleanRel, err := sanitizeImportPath(rel)
	if err != nil {
		d := newErrorDiag(CodeImportInvalid, Span{}, err.Error(), "use a relative path without '..'")
		return nil, &d
	}
	baseDir := ""
	if importerFile != "" {
		dir := path.Dir(strings.ReplaceAll(importerFile, "\\", "/"))
		if dir != "." && dir != "/" && dir != "" {
			baseDir = dir
		}
	}
	resolved := cleanRel
	fallback := ""
	if baseDir != "" {
		resolved = path.Clean(baseDir + "/" + cleanRel)
		if resolved != cleanRel {
			fallback = cleanRel
		}
	}
	depthTarget := stripKnownRoot(resolved, roots)
	if diag := checkImplicitIndexAndDepth(raw, depthTarget); diag != nil {
		return nil, diag
	}
	kind, _ := inferKindAndExtFromPath(resolved, roots)
	return &ResolvedImport{
		RawPath:      raw,
		ResolvedPath: resolved,
		FallbackPath: fallback,
		Kind:         kind,
	}, nil
}

func inferKindAndExtFromPath(p string, roots ModuleRoots) (ModuleKind, string) {
	switch {
	case strings.HasSuffix(p, ".fn"):
		return ModuleKindFn, ".fn"
	case strings.HasSuffix(p, ".flow"):
		return ModuleKindFlow, ".flow"
	case strings.HasSuffix(p, ".api"):
		return ModuleKindAPI, ".api"
	case strings.HasPrefix(p, roots.Fn+"/"):
		return ModuleKindFn, ".fn"
	case strings.HasPrefix(p, roots.Flow+"/"):
		return ModuleKindFlow, ".flow"
	default:
		return ModuleKindAPI, ".api"
	}
}

func inferVendorKind(fromPath, exportKey string) (ModuleKind, string) {
	switch {
	case strings.HasSuffix(fromPath, ".fn") || strings.HasPrefix(exportKey, "fn/"):
		return ModuleKindFn, ".fn"
	case strings.HasSuffix(fromPath, ".flow") || strings.HasPrefix(exportKey, "flow/"):
		return ModuleKindFlow, ".flow"
	default:
		return ModuleKindAPI, ".api"
	}
}

func stripKnownRoot(clean string, roots ModuleRoots) string {
	cur := clean
	if strings.HasPrefix(cur, "vendor/") {
		segs := strings.Split(cur, "/")
		if len(segs) > 3 && strings.HasPrefix(segs[1], "@") {
			cur = strings.Join(segs[3:], "/")
		}
	}
	for _, r := range []string{roots.API, roots.Fn, roots.Flow} {
		if r != "" && strings.HasPrefix(cur, r+"/") {
			return strings.TrimPrefix(cur, r+"/")
		}
	}
	return cur
}
