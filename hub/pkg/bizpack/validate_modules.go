package bizpack

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/cfj1996/flowlang"
)

var (
	scopedPkgPattern   = regexp.MustCompile(`^@[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9._-]*$`)
	exactSemVerPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	lockSHA256Pattern  = regexp.MustCompile(`^(sha256:)?[0-9a-f]{64}$`)
)

func validateFlowLangModules(p *Pack, c *issueCollector) {
	roots, rootsOK := validateFlowLangWorkspace(p.Manifest.FlowLang, c)
	pathsOK := validatePackModuleFilePaths(p, roots, rootsOK, c)
	validatePackDependencies(p, c)
	validatePackExports(p, roots, c)
	if rootsOK && pathsOK && len(p.FlowFiles) > 0 {
		validatePackFlowsCompile(p, c)
	}
}

func validateFlowLangWorkspace(cfg *FlowLangWorkspaceConfig, c *issueCollector) (FlowLangRootsConfig, bool) {
	roots := EffectiveFlowLangRoots(cfg)
	if cfg == nil {
		return roots, true
	}
	ok := true
	for _, item := range []struct{ path, dir string }{
		{"manifest.flowlang.roots.api", roots.API},
		{"manifest.flowlang.roots.fn", roots.Fn},
		{"manifest.flowlang.roots.flow", roots.Flow},
	} {
		if err := validateSafeRootDir(item.dir); err != nil {
			c.addf(CodeInvalidModuleConfig, item.path, "invalid root directory %q: %s", item.dir, err.Error())
			ok = false
		}
	}
	for _, key := range sortedMapKeys(cfg.Aliases) {
		val := cfg.Aliases[key]
		aPath := fmt.Sprintf("manifest.flowlang.aliases[%s]", key)
		if err := validateAliasKey(key); err != nil {
			c.addf(CodeInvalidModuleConfig, aPath, "invalid alias key %q: %s", key, err.Error())
		}
		if err := validateAliasTarget(val, roots); err != nil {
			c.addf(CodeInvalidModuleConfig, aPath, "invalid alias target %q: %s", val, err.Error())
		}
	}
	return roots, ok
}

func validateAliasKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || trimmed != key {
		return fmt.Errorf("alias key must be non-empty without surrounding whitespace")
	}
	if strings.HasPrefix(key, "/") || strings.ContainsAny(key, `\:`+"\x00") {
		return fmt.Errorf("leading '/', '\\', or ':' is forbidden")
	}
	for _, seg := range strings.Split(strings.TrimSuffix(key, "/*"), "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("unsafe segment %q", seg)
		}
	}
	return nil
}

func validateAliasTarget(target string, roots FlowLangRootsConfig) error {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" || trimmed != target {
		return fmt.Errorf("alias target must be non-empty without surrounding whitespace")
	}
	if strings.HasPrefix(target, "/") || strings.ContainsAny(target, `\:`+"\x00") {
		return fmt.Errorf("leading '/', '\\', or ':' is forbidden")
	}
	base := strings.TrimSuffix(strings.TrimSuffix(target, "/*"), "*")
	base = strings.TrimSuffix(base, "/")
	if base == "" {
		return fmt.Errorf("empty alias target path")
	}
	for _, seg := range strings.Split(base, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("unsafe segment %q", seg)
		}
	}
	clean := path.Clean(base)
	if clean == "vendor" || strings.HasPrefix(clean, "vendor/") {
		return fmt.Errorf("workspace alias cannot target vendor/")
	}
	rel := stripFlowLangRootPrefix(clean, roots)
	segs := strings.Split(rel, "/")
	depth := len(segs)
	if strings.HasSuffix(rel, ".api") || strings.HasSuffix(rel, ".fn") || strings.HasSuffix(rel, ".flow") {
		depth = len(segs) - 1
	}
	if depth > maxFlowLangFolderDepth {
		return fmt.Errorf("target depth %d exceeds max depth %d beneath root", depth, maxFlowLangFolderDepth)
	}
	return nil
}

func stripFlowLangRootPrefix(clean string, roots FlowLangRootsConfig) string {
	for _, r := range []string{roots.API, roots.Fn, roots.Flow, "api", "fn", "flow"} {
		if r != "" && strings.HasPrefix(clean, r+"/") {
			return strings.TrimPrefix(clean, r+"/")
		}
	}
	return clean
}

func validatePackModuleFilePaths(p *Pack, roots FlowLangRootsConfig, rootsOK bool, c *issueCollector) bool {
	if !rootsOK {
		return false
	}
	ok := true
	checkMap := func(m map[string]string, prefix, ext, label string) {
		for _, k := range sortedMapKeys(m) {
			if err := validateFlowLangRelPath(k, prefix, ext); err != nil {
				c.addf(CodeUnsafePath, fmt.Sprintf("%s[%s]", label, k), "%s", err.Error())
				ok = false
			}
		}
	}
	checkMap(p.APIFiles, roots.API+"/", ".api", "api_files")
	checkMap(p.FnFiles, roots.Fn+"/", ".fn", "fn_files")
	checkMap(p.FlowFiles, roots.Flow+"/", ".flow", "flow_files")
	for _, k := range sortedMapKeys(p.VendorFiles) {
		if err := validateVendorRelPath(k); err != nil {
			c.addf(CodeUnsafePath, fmt.Sprintf("vendor_files[%s]", k), "%s", err.Error())
			ok = false
		}
	}
	return ok
}

func validatePackDependencies(p *Pack, c *issueCollector) {
	if len(p.Manifest.Dependencies) == 0 {
		return
	}
	for _, pkgName := range sortedMapKeys(p.Manifest.Dependencies) {
		dep := p.Manifest.Dependencies[pkgName]
		base := fmt.Sprintf("manifest.dependencies[%s]", pkgName)
		if !scopedPkgPattern.MatchString(pkgName) {
			c.addf(CodeInvalidDependency, base, "dependency package name %q must match @org/pkg", pkgName)
			continue
		}
		if !exactSemVerPattern.MatchString(dep.Version) {
			c.addf(CodeInvalidDependency, base+".version",
				"dependency version %q must be an exact SemVer (ranges ^, ~, *, latest are forbidden)", dep.Version)
		}
		if dep.Mode != DependencyModeVendor && dep.Mode != DependencyModeCapability {
			c.addf(CodeInvalidDependency, base+".mode",
				"dependency mode %q must be %q or %q", dep.Mode, DependencyModeVendor, DependencyModeCapability)
		}
		validateLockedDependency(p, pkgName, dep, base, c)
	}
}

func validateLockedDependency(p *Pack, pkgName string, dep PackDependency, base string, c *issueCollector) {
	if p.Lock == nil {
		c.addf(CodeLockMismatch, base, "dependency %q requires pack.lock with a matching locked entry", pkgName)
		return
	}
	locked, ok := p.Lock.Packages[pkgName]
	if !ok {
		c.addf(CodeLockMismatch, base, "dependency %q is missing from pack.lock", pkgName)
		return
	}
	if locked.Version != dep.Version {
		c.addf(CodeLockMismatch, base+".version",
			"pack.lock version %q does not match manifest dependency version %q", locked.Version, dep.Version)
	}
	if locked.Mode != dep.Mode {
		c.addf(CodeLockMismatch, base+".mode",
			"pack.lock mode %q does not match manifest dependency mode %q", locked.Mode, dep.Mode)
	}
	if !lockSHA256Pattern.MatchString(strings.TrimSpace(locked.BundleSHA256)) {
		c.addf(CodeLockMismatch, fmt.Sprintf("pack.lock.packages[%s].bundle_sha256", pkgName),
			"pack.lock bundle_sha256 %q must be a non-empty SHA-256 digest", locked.BundleSHA256)
	}
	signer := strings.TrimSpace(locked.SignerKeyID)
	if signer == "" || signer != locked.SignerKeyID {
		c.addf(CodeLockMismatch, fmt.Sprintf("pack.lock.packages[%s].signer_key_id", pkgName),
			"pack.lock signer_key_id must be non-empty without surrounding whitespace")
	}
	if dep.Mode == DependencyModeVendor {
		validateVendorPackageFiles(p, pkgName, locked, c)
	}
}

func validateVendorPackageFiles(p *Pack, pkgName string, locked LockedPackage, c *issueCollector) {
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
	manifestPath := pkgPrefix + "pack.yaml"
	rawManifest, ok := p.VendorFiles[manifestPath]
	if !ok {
		c.addf(CodeInvalidDependency, fmt.Sprintf("manifest.dependencies[%s]", pkgName),
			"vendor dependency %q is missing %s", pkgName, manifestPath)
		return
	}
	vm, err := parseVendorPackManifest(rawManifest, manifestPath)
	if err != nil {
		c.addf(CodeInvalidDependency, fmt.Sprintf("vendor[%s].pack.yaml", pkgName),
			"invalid vendored pack.yaml: %s", err.Error())
		return
	}
	for _, expKey := range sortedMapKeys(vm.Exports) {
		exp := vm.Exports[expKey]
		from := strings.TrimSpace(exp.From)
		if from == "" || strings.HasPrefix(from, "/") || strings.Contains(from, "..") || strings.Contains(from, `\`) {
			c.addf(CodeInvalidExport, fmt.Sprintf("vendor[%s].exports[%s].from", pkgName, expKey),
				"unsafe vendor export target %q", exp.From)
			continue
		}
		target := path.Clean(pkgPrefix + from)
		if !strings.HasPrefix(target, pkgPrefix) {
			c.addf(CodeInvalidExport, fmt.Sprintf("vendor[%s].exports[%s].from", pkgName, expKey),
				"vendor export target %q escapes %s", exp.From, vendorDir)
			continue
		}
		if _, exists := p.VendorFiles[target]; !exists {
			c.addf(CodeInvalidExport, fmt.Sprintf("vendor[%s].exports[%s].from", pkgName, expKey),
				"vendored export file %q not found under %s", target, vendorDir)
		}
	}
}

func validatePackExports(p *Pack, roots FlowLangRootsConfig, c *issueCollector) {
	if len(p.Manifest.Exports) == 0 {
		return
	}
	for _, expKey := range sortedMapKeys(p.Manifest.Exports) {
		entry := p.Manifest.Exports[expKey]
		base := fmt.Sprintf("manifest.exports[%s]", expKey)
		if err := validateExportKey(expKey); err != nil {
			c.addf(CodeInvalidExport, base, "invalid export key %q: %s", expKey, err.Error())
		}
		from := strings.TrimSpace(entry.From)
		if err := validateExportFromPath(from); err != nil {
			c.addf(CodeInvalidExport, base+".from", "invalid export target %q: %s", entry.From, err.Error())
			continue
		}
		validateSingleExportTarget(p, roots, base, from, entry, c)
	}
}

func validateExportKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || trimmed != key {
		return fmt.Errorf("export key must be non-empty without surrounding whitespace")
	}
	if strings.HasPrefix(key, "/") || strings.HasSuffix(key, "/") || strings.ContainsAny(key, `\:`+"\x00") {
		return fmt.Errorf("export key contains forbidden characters")
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("unsafe segment %q", seg)
		}
	}
	return nil
}

func validateExportFromPath(from string) error {
	if from == "" || strings.HasPrefix(from, "/") || strings.HasSuffix(from, "/") ||
		strings.ContainsAny(from, `\:`+"\x00") {
		return fmt.Errorf("must be a safe relative pack file path")
	}
	for _, seg := range strings.Split(from, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("unsafe path segment %q", seg)
		}
	}
	clean := path.Clean(from)
	if clean == "vendor" || strings.HasPrefix(clean, "vendor/") {
		return fmt.Errorf("re-exporting third-party vendor/ files is forbidden")
	}
	return nil
}

func validateSingleExportTarget(p *Pack, roots FlowLangRootsConfig, base, from string, entry PackExportEntry, c *issueCollector) {
	switch {
	case strings.HasSuffix(from, ".fn"):
		src, ok := p.FnFiles[from]
		if !ok {
			c.addf(CodeInvalidExport, base+".from", "exported .fn file %q not found in pack (expected under %s/)", from, roots.Fn)
			return
		}
		validateExportedFnSymbols(base, from, src, entry.Symbols, c)
	case strings.HasSuffix(from, ".api"):
		src, ok := p.APIFiles[from]
		if !ok {
			c.addf(CodeInvalidExport, base+".from", "exported .api file %q not found in pack (expected under %s/)", from, roots.API)
			return
		}
		validateExportedAPISymbols(base, from, src, entry.Symbols, c)
	case strings.HasSuffix(from, ".flow"):
		src, ok := p.FlowFiles[from]
		if !ok {
			c.addf(CodeInvalidExport, base+".from", "exported .flow file %q not found in pack (expected under %s/)", from, roots.Flow)
			return
		}
		validateExportedFlow(base, from, src, entry, c)
	default:
		c.addf(CodeInvalidExport, base+".from", "exported file %q must end with .api, .fn, or .flow", from)
	}
}

func validateExportedFnSymbols(base, from, src string, symbols []string, c *issueCollector) {
	lib, diags := flowlang.ParseFnLib(from, src)
	if flowlang.HasErrors(diags) || lib == nil {
		c.addf(CodeInvalidExport, base+".from", "exported .fn %q failed to parse: %s", from, firstFlowDiagError(diags))
		return
	}
	if len(symbols) == 0 {
		return
	}
	declared := make(map[string]bool, len(lib.Functions)+len(lib.Types))
	for _, fn := range lib.Functions {
		declared[fn.Name] = true
	}
	for _, tp := range lib.Types {
		declared[tp.Name] = true
	}
	for i, sym := range symbols {
		if !declared[sym] {
			c.addf(CodeInvalidExport, fmt.Sprintf("%s.symbols[%d]", base, i),
				"exported symbol %q not declared in %q", sym, from)
		}
	}
}

func validateExportedAPISymbols(base, from, src string, symbols []string, c *issueCollector) {
	af, diags := flowlang.ParseAPI(from, src)
	if flowlang.HasErrors(diags) || af == nil {
		c.addf(CodeInvalidExport, base+".from", "exported .api %q failed to parse: %s", from, firstFlowDiagError(diags))
		return
	}
	if len(symbols) == 0 {
		return
	}
	declared := make(map[string]bool, len(af.Types)+len(af.Endpoints)+len(af.Connectors))
	for _, tp := range af.Types {
		declared[tp.Name] = true
	}
	for _, ep := range af.Endpoints {
		declared[ep.ID] = true
	}
	for _, conn := range af.Connectors {
		declared[conn.Name] = true
	}
	for i, sym := range symbols {
		if !declared[sym] {
			c.addf(CodeInvalidExport, fmt.Sprintf("%s.symbols[%d]", base, i),
				"exported symbol %q not declared in %q", sym, from)
		}
	}
}

func validateExportedFlow(base, from, src string, entry PackExportEntry, c *issueCollector) {
	eff := strings.ToLower(strings.TrimSpace(entry.Effect))
	if eff != "" && eff != "read" {
		c.addf(CodeInvalidExport, base+".effect",
			"exported .flow %q must have effect \"read\" (got %q)", from, entry.Effect)
	}
	ff, diags := flowlang.ParseFlow(from, src)
	if flowlang.HasErrors(diags) || ff == nil || ff.Flow == nil {
		c.addf(CodeInvalidExport, base+".from", "exported .flow %q failed to parse: %s", from, firstFlowDiagError(diags))
		return
	}
	if ff.Flow.Commit != nil {
		c.addf(CodeReadOnlyViolation, base+".from",
			"exported .flow %q cannot contain a commit block (sub-flow exports must be strictly read-only)", from)
	}
}

func validatePackFlowsCompile(p *Pack, c *issueCollector) {
	opts := flowlang.CheckOptions{
		SourceLoader: BuildFlowLangSourceLoader(p),
		ModuleConfig: BuildFlowLangModuleConfig(p),
		Builtins:     NewFlowLangBuiltins(p),
	}
	for _, rel := range sortedMapKeys(p.FlowFiles) {
		_, diags := flowlang.CompileFlow(rel, p.FlowFiles[rel], opts)
		if flowlang.HasErrors(diags) {
			c.addf(CodeFlowCompileError, fmt.Sprintf("flow_files[%s]", rel),
				"flow compile failed: %s", firstFlowDiagError(diags))
		}
	}
}

func firstFlowDiagError(diags []flowlang.Diagnostic) string {
	for _, d := range diags {
		if d.Severity == flowlang.SeverityError {
			return d.String()
		}
	}
	if len(diags) > 0 {
		return diags[0].String()
	}
	return "unknown FlowLang error"
}

// LegacyYAMLWarnings returns a non-blocking W_LEGACY_YAML_LAYER deprecation advisory
// when a pack still relies on legacy YAML shared/requests layers without FlowLang apis/*.api.
func LegacyYAMLWarnings(p *Pack) []Issue {
	if p == nil {
		return nil
	}
	if (len(p.Shared) > 0 || len(p.Requests) > 0) && len(p.APIFiles) == 0 {
		return []Issue{{
			Code:    CodeLegacyYAMLLayerWarning,
			Path:    "manifest",
			Message: "pack uses deprecated legacy YAML shared/requests layers without FlowLang apis/*.api contracts; migrate to apis/, fns/, and flows/",
		}}
	}
	return nil
}

// PackWarnings returns all non-blocking validation advisories (auth bindings + legacy YAML deprecation).
func PackWarnings(p *Pack) []Issue {
	if p == nil {
		return nil
	}
	var c issueCollector
	c.issues = append(c.issues, AuthBindingWarnings(p)...)
	c.issues = append(c.issues, LegacyYAMLWarnings(p)...)
	return c.sorted()
}
