package bizpack

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"sort"
	"strings"

	"github.com/cfj1996/flowlang"
	"gopkg.in/yaml.v3"
)

// BuildFlowLangModuleConfig constructs a FlowLang ModuleConfig from p's workspace roots,
// aliases, and vendored dependency pack.yaml export tables.
func BuildFlowLangModuleConfig(p *Pack) *flowlang.ModuleConfig {
	roots := EffectiveFlowLangRoots(nil)
	if p != nil {
		roots = EffectiveFlowLangRoots(p.Manifest.FlowLang)
	}
	cfg := &flowlang.ModuleConfig{
		Roots: flowlang.ModuleRoots{
			API:  roots.API,
			Fn:   roots.Fn,
			Flow: roots.Flow,
		},
	}
	if p == nil {
		return cfg
	}
	if p.Manifest.FlowLang != nil && len(p.Manifest.FlowLang.Aliases) > 0 {
		cfg.Aliases = make(map[string]string, len(p.Manifest.FlowLang.Aliases))
		maps.Copy(cfg.Aliases, p.Manifest.FlowLang.Aliases)
	}
	if len(p.CapabilityStubs) > 0 {
		cfg.Capabilities = make(map[string]flowlang.CapabilityPackageStub, len(p.CapabilityStubs))
		maps.Copy(cfg.Capabilities, p.CapabilityStubs)
	}
	if len(p.Manifest.Dependencies) == 0 {
		return cfg
	}
	pkgs := make(map[string]flowlang.VendorPackageConfig)
	for _, pkgName := range sortedMapKeys(p.Manifest.Dependencies) {
		dep := p.Manifest.Dependencies[pkgName]
		if dep.Mode != DependencyModeVendor {
			continue
		}
		vendorDir := resolveVendorDirForDep(pkgName, p.Lock)
		manifestPath := vendorDir + "/pack.yaml"
		raw, ok := p.VendorFiles[manifestPath]
		if !ok {
			continue
		}
		vm, err := parseVendorPackManifest(raw, manifestPath)
		if err != nil {
			continue
		}
		exports := make(map[string]flowlang.VendorExportSpec, len(vm.Exports))
		for k, exp := range vm.Exports {
			exports[k] = flowlang.VendorExportSpec{
				From:       strings.TrimSpace(exp.From),
				Symbols:    append([]string(nil), exp.Symbols...),
				Effect:     strings.TrimSpace(exp.Effect),
				Deprecated: strings.TrimSpace(exp.Deprecated),
			}
		}
		pkgs[pkgName] = flowlang.VendorPackageConfig{
			VendorDir: vendorDir,
			Exports:   exports,
		}
	}
	if len(pkgs) > 0 {
		cfg.Packages = pkgs
	}
	return cfg
}

// BuildFlowLangSourceLoader builds an in-memory sandboxed SourceLoader exposing
// p's APIFiles, FnFiles, FlowFiles, and VendorFiles.
func BuildFlowLangSourceLoader(p *Pack) flowlang.SourceLoader {
	if p == nil {
		return flowlang.MapSourceLoader{Files: map[string]string{}}
	}
	roots := EffectiveFlowLangRoots(p.Manifest.FlowLang)
	apiPrefix := roots.API + "/"
	total := len(p.APIFiles)*2 + len(p.FnFiles) + len(p.FlowFiles) + len(p.VendorFiles)
	files := make(map[string]string, total)

	apiKeys := sortedMapKeys(p.APIFiles)
	shortCounts := make(map[string]int, len(apiKeys))
	for _, k := range apiKeys {
		shortCounts[strings.TrimPrefix(k, apiPrefix)]++
	}
	for _, k := range apiKeys {
		src := p.APIFiles[k]
		files[k] = src
		if short := strings.TrimPrefix(k, apiPrefix); short != k && shortCounts[short] == 1 {
			files[short] = src
		}
	}
	for _, k := range sortedMapKeys(p.FnFiles) {
		files[k] = p.FnFiles[k]
	}
	for _, k := range sortedMapKeys(p.FlowFiles) {
		files[k] = p.FlowFiles[k]
	}
	for _, k := range sortedMapKeys(p.VendorFiles) {
		files[k] = p.VendorFiles[k]
	}
	return flowlang.MapSourceLoader{Files: files}
}

// LoadFlowLangModuleConfig inspects pack.yaml, optional pack.lock, and vendored package manifests
// in fsys to build a FlowLang ModuleConfig without failing when pack.yaml is absent.
func LoadFlowLangModuleConfig(fsys fs.FS) (*flowlang.ModuleConfig, error) {
	if fsys == nil {
		return BuildFlowLangModuleConfig(nil), nil
	}
	if _, err := ensureNoSymlinkChain(fsys, "pack.yaml"); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return BuildFlowLangModuleConfig(nil), nil
		}
		return nil, err
	}
	packBytes, err := fs.ReadFile(fsys, "pack.yaml")
	if err != nil {
		return nil, fmt.Errorf("pack.yaml: %w", err)
	}
	p := newEmptyPack()
	hasManifest := false
	if err := decodeStreamIntoPack(p, packBytes, "pack.yaml", &hasManifest); err != nil {
		return nil, err
	}
	if !hasManifest {
		return BuildFlowLangModuleConfig(nil), nil
	}
	lock, err := LoadPackLock(fsys)
	if err != nil {
		return nil, err
	}
	p.Lock = lock
	for _, pkgName := range sortedMapKeys(p.Manifest.Dependencies) {
		dep := p.Manifest.Dependencies[pkgName]
		if dep.Mode != DependencyModeVendor {
			continue
		}
		vendorDir := resolveVendorDirForDep(pkgName, lock)
		manifestPath := path.Clean(vendorDir + "/pack.yaml")
		if err := validateVendorRelPath(manifestPath); err != nil {
			continue
		}
		if _, err := ensureNoSymlinkChain(fsys, manifestPath); err != nil {
			continue
		}
		raw, err := fs.ReadFile(fsys, manifestPath)
		if err != nil {
			continue
		}
		p.VendorFiles[manifestPath] = string(raw)
	}
	return BuildFlowLangModuleConfig(p), nil
}

func resolveVendorDirForDep(pkgName string, lock *PackLock) string {
	defaultDir := "vendor/" + pkgName
	if lock == nil {
		return defaultDir
	}
	if locked, ok := lock.Packages[pkgName]; ok {
		if dir := strings.Trim(strings.TrimSpace(locked.VendorDir), "/"); dir != "" {
			return dir
		}
	}
	return defaultDir
}

func parseVendorPackManifest(raw, sourceName string) (*Manifest, error) {
	data := []byte(raw)
	headers, err := inspectDocuments(data, sourceName)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var manifest *Manifest
	for _, h := range headers {
		if h.empty {
			var dummy any
			_ = dec.Decode(&dummy)
			continue
		}
		if h.kind != KindPack {
			return nil, fmt.Errorf("%s: unexpected document kind %q in vendored pack.yaml (only kind: pack is allowed)", sourceName, h.kind)
		}
		if manifest != nil {
			return nil, fmt.Errorf("%s: duplicate kind: pack manifest", sourceName)
		}
		var m Manifest
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("%s: %w", sourceName, err)
		}
		manifest = &m
	}
	if manifest == nil {
		return nil, fmt.Errorf("%s: missing kind: pack manifest", sourceName)
	}
	return manifest, nil
}

func sortedVendorFileKeys(m map[string]string, prefix string) []string {
	var out []string
	for k := range m {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
