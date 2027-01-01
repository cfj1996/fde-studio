package bizpack

import (
	"fmt"
	"path"
	"strings"

	"github.com/cfj1996/flowlang"
)

func validateOrphanVendorFiles(p *Pack, c *issueCollector) {
	if len(p.VendorFiles) == 0 {
		return
	}
	declaredVendorDeps := make(map[string]bool)
	for pkgName, dep := range p.Manifest.Dependencies {
		if dep.Mode == DependencyModeVendor {
			declaredVendorDeps[pkgName] = true
		}
	}
	for _, rel := range sortedMapKeys(p.VendorFiles) {
		segs := strings.Split(rel, "/")
		if len(segs) < 4 || segs[0] != "vendor" || !strings.HasPrefix(segs[1], "@") || segs[2] == "" {
			continue // Already reported by validatePackModuleFilePaths.
		}
		pkgName := segs[1] + "/" + segs[2]
		if !declaredVendorDeps[pkgName] {
			c.addf(CodeVendorUnsafeFile, fmt.Sprintf("vendor_files[%s]", rel),
				"vendor file %q does not belong to any declared mode: vendor dependency (%q)", rel, pkgName)
		}
	}
}

func validateVendorPackageFiles(p *Pack, pkgName string, dep PackDependency, locked LockedPackage, c *issueCollector) {
	expectedDir := "vendor/" + pkgName
	vendorDir := expectedDir
	if rawDir := strings.TrimSpace(locked.VendorDir); rawDir != "" {
		cleaned := path.Clean(strings.TrimSuffix(rawDir, "/"))
		if cleaned != expectedDir {
			c.addf(CodeLockMismatch, fmt.Sprintf("pack.lock.packages[%s].vendor_dir", pkgName),
				"vendor_dir %q must equal %q", locked.VendorDir, expectedDir)
			return
		}
		vendorDir = cleaned
	}
	pkgPrefix := vendorDir + "/"
	vendorFiles := sortedVendorFileKeys(p.VendorFiles, pkgPrefix)
	if len(vendorFiles) == 0 {
		c.addf(CodeInvalidDependency, fmt.Sprintf("manifest.dependencies[%s]", pkgName),
			"vendor dependency %q has no files under %s", pkgName, pkgPrefix)
		return
	}
	validateVendorDigest(p.VendorFiles, pkgName, vendorDir, locked.VendorSHA256, c)

	manifestPath := pkgPrefix + "pack.yaml"
	rawManifest, ok := p.VendorFiles[manifestPath]
	if !ok {
		c.addf(CodeInvalidDependency, fmt.Sprintf("manifest.dependencies[%s]", pkgName),
			"vendor dependency %q is missing %s", pkgName, manifestPath)
		return
	}
	vm, err := parseVendorPackManifest(rawManifest, manifestPath)
	if err != nil {
		c.addf(CodeVendorUnsafeFile, fmt.Sprintf("vendor[%s].pack.yaml", pkgName),
			"invalid vendored pack.yaml: %s", err.Error())
		return
	}
	vendorRoots, rootsOK := validateVendorManifest(pkgName, dep, vm, c)
	exportTargets := validateVendorExports(p, pkgName, vendorDir, pkgPrefix, vm, vendorRoots, rootsOK, c)
	validateVendorFilesStrict(p, pkgName, pkgPrefix, vm, vendorRoots, rootsOK, vendorFiles, exportTargets, c)
}

func validateVendorDigest(vendorFiles map[string]string, pkgName, vendorDir, expected string, c *issueCollector) {
	issuePath := fmt.Sprintf("pack.lock.packages[%s].vendor_sha256", pkgName)
	trimmed := strings.TrimSpace(expected)
	if trimmed == "" || trimmed != expected || !lockSHA256Pattern.MatchString(trimmed) {
		c.addf(CodeVendorDigestMismatch, issuePath,
			"pack.lock vendor_sha256 %q must be a non-empty SHA-256 digest matching vendor directory %q", expected, vendorDir)
		return
	}
	actual := ComputeVendorDirDigest(vendorFiles, vendorDir)
	if !digestEqual(actual, trimmed) {
		c.addf(CodeVendorDigestMismatch, issuePath,
			"vendor directory %q digest mismatch (actual %s, pack.lock vendor_sha256 %s)", vendorDir, actual, trimmed)
	}
}

func validateVendorManifest(pkgName string, dep PackDependency, vm *Manifest, c *issueCollector) (FlowLangRootsConfig, bool) {
	base := fmt.Sprintf("vendor[%s].pack.yaml", pkgName)
	if strings.TrimSpace(vm.ID) == "" {
		c.addf(CodeVendorUnsafeFile, base+".id", "vendored pack.yaml must declare non-empty id")
	}
	if strings.TrimSpace(vm.Version) == "" || !exactSemVerPattern.MatchString(vm.Version) {
		c.addf(CodeVendorUnsafeFile, base+".version", "vendored pack.yaml version %q must be an exact SemVer", vm.Version)
	} else if exactSemVerPattern.MatchString(dep.Version) && vm.Version != dep.Version {
		c.addf(CodeLockMismatch, base+".version",
			"vendored pack.yaml version %q does not match dependency version %q", vm.Version, dep.Version)
	}
	authType := strings.ToLower(strings.TrimSpace(vm.Auth.Type))
	if (authType != "" && authType != "none") || vm.Auth.AuthBinding != nil || strings.TrimSpace(vm.Auth.PermissionKeysRequest) != "" {
		c.addf(CodeVendorUnsafeFile, base+".auth", "vendored pack.yaml must not declare auth credentials or bindings")
	}
	if len(vm.Connectors) > 0 {
		c.addf(CodeVendorUnsafeFile, base+".connectors", "vendored pack.yaml must not declare connectors or secret bindings")
	}
	if len(vm.Includes) > 0 {
		c.addf(CodeVendorUnsafeFile, base+".includes", "vendored pack.yaml must not declare includes")
	}
	if len(vm.Dependencies) > 0 {
		c.addf(CodeVendorUnsafeFile, base+".dependencies", "vendored pack.yaml must not declare transitive dependencies")
	}
	roots := EffectiveFlowLangRoots(vm.FlowLang)
	ok := true
	for _, item := range []struct{ field, dir string }{
		{"flowlang.roots.api", roots.API},
		{"flowlang.roots.fn", roots.Fn},
		{"flowlang.roots.flow", roots.Flow},
	} {
		if err := validateSafeRootDir(item.dir); err != nil {
			c.addf(CodeInvalidModuleConfig, base+"."+item.field, "invalid vendor root %q: %s", item.dir, err.Error())
			ok = false
			continue
		}
		topSeg := strings.Split(item.dir, "/")[0]
		if isForbiddenVendorDir(topSeg) {
			c.addf(CodeInvalidModuleConfig, base+"."+item.field,
				"vendor root %q cannot use forbidden directory %q", item.dir, topSeg)
			ok = false
		}
	}
	return roots, ok
}

func validateVendorExports(
	p *Pack,
	pkgName, vendorDir, pkgPrefix string,
	vm *Manifest,
	roots FlowLangRootsConfig,
	rootsOK bool,
	c *issueCollector,
) []string {
	var targets []string
	for _, expKey := range sortedMapKeys(vm.Exports) {
		exp := vm.Exports[expKey]
		base := fmt.Sprintf("vendor[%s].exports[%s]", pkgName, expKey)
		if err := validateExportKey(expKey); err != nil {
			c.addf(CodeInvalidExport, base, "invalid vendor export key %q: %s", expKey, err.Error())
		}
		from := strings.TrimSpace(exp.From)
		if from == "" || strings.HasPrefix(from, "/") || strings.Contains(from, "..") || strings.Contains(from, `\`) {
			c.addf(CodeInvalidExport, base+".from", "unsafe vendor export target %q", exp.From)
			continue
		}
		target := path.Clean(pkgPrefix + from)
		if !strings.HasPrefix(target, pkgPrefix) {
			c.addf(CodeInvalidExport, base+".from", "vendor export target %q escapes %s", exp.From, vendorDir)
			continue
		}
		src, exists := p.VendorFiles[target]
		if !exists {
			c.addf(CodeInvalidExport, base+".from", "vendored export file %q not found under %s", target, vendorDir)
			continue
		}
		if rootsOK {
			if err := validateVendorFileUnderRoot(target, pkgPrefix, roots); err != nil {
				c.addf(CodeVendorUnsafeFile, base+".from", "%s", err.Error())
			}
		}
		validateVendorExportTargetContent(base, target, src, exp, c)
		targets = append(targets, target)
	}
	return targets
}

func validateVendorExportTargetContent(base, target, src string, exp PackExportEntry, c *issueCollector) {
	switch strings.ToLower(path.Ext(target)) {
	case ".fn":
		validateExportedFnSymbols(base, target, src, exp.Symbols, c)
	case ".api":
		validateExportedAPISymbols(base, target, src, exp.Symbols, c)
	case ".flow":
		validateExportedFlow(base, target, src, exp, c)
	default:
		c.addf(CodeInvalidExport, base+".from", "vendored export %q must end with .api, .fn, or .flow", target)
	}
}

func validateVendorFilesStrict(
	p *Pack,
	pkgName, pkgPrefix string,
	vm *Manifest,
	roots FlowLangRootsConfig,
	rootsOK bool,
	vendorFiles, exportTargets []string,
	c *issueCollector,
) {
	manifestPath := pkgPrefix + "pack.yaml"
	importsByFile := make(map[string][]flowlang.ImportDecl, len(vendorFiles))
	for _, rel := range vendorFiles {
		if rel == manifestPath {
			continue
		}
		if validateVendorRelPath(rel) != nil {
			continue // Already flagged as CodeVendorUnsafeFile by validatePackModuleFilePaths.
		}
		if rootsOK {
			if err := validateVendorFileUnderRoot(rel, pkgPrefix, roots); err != nil {
				c.addf(CodeVendorUnsafeFile, fmt.Sprintf("vendor_files[%s]", rel), "%s", err.Error())
			}
		}
		importsByFile[rel] = parseAndCheckVendorSource(rel, p.VendorFiles[rel], c)
	}
	reachable := computeReachableVendorFiles(pkgPrefix, roots, vm.FlowLang, exportTargets, importsByFile, p.VendorFiles)
	for _, rel := range vendorFiles {
		if rel == manifestPath || validateVendorRelPath(rel) != nil {
			continue
		}
		if !reachable[rel] {
			c.addf(CodeVendorUnsafeFile, fmt.Sprintf("vendor_files[%s]", rel),
				"vendored file %q is not reachable from %s exports", rel, pkgName)
		}
	}
}

func validateVendorFileUnderRoot(rel, pkgPrefix string, roots FlowLangRootsConfig) error {
	inner := strings.TrimPrefix(rel, pkgPrefix)
	ext := strings.ToLower(path.Ext(inner))
	var wantRoot string
	switch ext {
	case ".fn":
		wantRoot = roots.Fn
	case ".api":
		wantRoot = roots.API
	case ".flow":
		wantRoot = roots.Flow
	default:
		return fmt.Errorf("vendored file %q has disallowed extension %q", rel, ext)
	}
	if !strings.HasPrefix(inner, wantRoot+"/") {
		return fmt.Errorf("vendored %s file %q must live under configured root %q", ext, rel, pkgPrefix+wantRoot+"/")
	}
	return nil
}

func parseAndCheckVendorSource(rel, src string, c *issueCollector) []flowlang.ImportDecl {
	issuePath := fmt.Sprintf("vendor_files[%s]", rel)
	switch strings.ToLower(path.Ext(rel)) {
	case ".fn":
		lib, diags := flowlang.ParseFnLib(rel, src)
		if flowlang.HasErrors(diags) || lib == nil {
			c.addf(CodeVendorUnsafeFile, issuePath, "vendored .fn %q failed to parse: %s", rel, firstFlowDiagError(diags))
			return nil
		}
		return lib.Imports
	case ".api":
		af, diags := flowlang.ParseAPI(rel, src)
		if flowlang.HasErrors(diags) || af == nil {
			c.addf(CodeVendorUnsafeFile, issuePath, "vendored .api %q failed to parse: %s", rel, firstFlowDiagError(diags))
			return nil
		}
		return af.Imports
	case ".flow":
		ff, diags := flowlang.ParseFlow(rel, src)
		if flowlang.HasErrors(diags) || ff == nil || ff.Flow == nil {
			c.addf(CodeVendorUnsafeFile, issuePath, "vendored .flow %q failed to parse: %s", rel, firstFlowDiagError(diags))
			return nil
		}
		if ff.Flow.Commit != nil {
			c.addf(CodeReadOnlyViolation, issuePath,
				"vendored .flow %q cannot contain a commit block (vendored flows must be strictly read-only)", rel)
		}
		return ff.Imports
	default:
		return nil
	}
}

func computeReachableVendorFiles(
	pkgPrefix string,
	roots FlowLangRootsConfig,
	cfg *FlowLangWorkspaceConfig,
	exportTargets []string,
	importsByFile map[string][]flowlang.ImportDecl,
	vendorFiles map[string]string,
) map[string]bool {
	var aliases map[string]string
	if cfg != nil {
		aliases = cfg.Aliases
	}
	reachable := make(map[string]bool, len(exportTargets))
	queue := make([]string, 0, len(exportTargets))
	for _, target := range exportTargets {
		if !reachable[target] {
			reachable[target] = true
			queue = append(queue, target)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, imp := range importsByFile[cur] {
			next := resolveVendorInternalImport(cur, imp.Path, pkgPrefix, roots, aliases, vendorFiles)
			if next != "" && !reachable[next] {
				reachable[next] = true
				queue = append(queue, next)
			}
		}
	}
	return reachable
}

func resolveVendorInternalImport(
	fromRel, rawImport, pkgPrefix string,
	roots FlowLangRootsConfig,
	aliases map[string]string,
	vendorFiles map[string]string,
) string {
	imp := strings.TrimSpace(rawImport)
	if imp == "" || strings.HasPrefix(imp, "/") {
		return ""
	}
	candidates := buildVendorImportCandidates(fromRel, imp, pkgPrefix, roots, aliases)
	for _, base := range candidates {
		clean := path.Clean(base)
		if !strings.HasPrefix(clean, pkgPrefix) {
			continue
		}
		if _, ok := vendorFiles[clean]; ok {
			return clean
		}
		if path.Ext(clean) == "" {
			for _, ext := range []string{".fn", ".api", ".flow"} {
				if _, ok := vendorFiles[clean+ext]; ok {
					return clean + ext
				}
			}
		}
	}
	return ""
}

func buildVendorImportCandidates(
	fromRel, imp, pkgPrefix string,
	roots FlowLangRootsConfig,
	aliases map[string]string,
) []string {
	if strings.HasPrefix(imp, "./") || strings.HasPrefix(imp, "../") {
		return []string{path.Join(path.Dir(fromRel), imp)}
	}
	var out []string
	for _, key := range sortedMapKeys(aliases) {
		val := aliases[key]
		if strings.HasSuffix(key, "/*") {
			kp := strings.TrimSuffix(key, "*")
			vp := strings.TrimSuffix(val, "*")
			if strings.HasPrefix(imp, kp) {
				out = append(out, pkgPrefix+vp+strings.TrimPrefix(imp, kp))
			}
		} else if imp == key {
			out = append(out, pkgPrefix+val)
		}
	}
	switch {
	case strings.HasPrefix(imp, "fn/"):
		out = append(out, pkgPrefix+roots.Fn+"/"+strings.TrimPrefix(imp, "fn/"))
	case strings.HasPrefix(imp, "api/"):
		out = append(out, pkgPrefix+roots.API+"/"+strings.TrimPrefix(imp, "api/"))
	case strings.HasPrefix(imp, "flow/"):
		out = append(out, pkgPrefix+roots.Flow+"/"+strings.TrimPrefix(imp, "flow/"))
	}
	out = append(out, pkgPrefix+imp)
	return out
}
