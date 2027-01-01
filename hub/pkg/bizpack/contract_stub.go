package bizpack

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/flowlang"
)

// BuildPackContractStub extracts a zero-source CapabilityPackageStub containing only
// typed input/output/sensitivity declarations and redacted example mocks for all
// read-only .flow entries declared in p.Manifest.Exports.
//
// Security guarantee: the returned stub contains ZERO source code, ZERO evidence/,
// ZERO upstream base_url/connector details, and ZERO secrets.
func BuildPackContractStub(p *Pack, bundleSHA256 string) (*flowlang.CapabilityPackageStub, error) {
	if p == nil {
		return nil, errors.New("bizpack: pack is nil")
	}
	packID := strings.TrimSpace(p.Manifest.ID)
	if packID == "" {
		return nil, errors.New("bizpack: manifest.id is required to build contract stub")
	}

	loader := BuildFlowLangSourceLoader(p)
	modCfg := BuildFlowLangModuleConfig(p)
	builtins := NewFlowLangBuiltins(p)
	pol := flowlang.DefaultCheckPolicy()
	pol.TaintPolicy = flowlang.TaintWarn // Producer exports @pii/@confidential contract for downstream enforcement.

	exports := make(map[string]flowlang.CapabilityExportStub)
	for _, expKey := range sortedMapKeys(p.Manifest.Exports) {
		entry := p.Manifest.Exports[expKey]
		from := strings.TrimSpace(entry.From)
		if !strings.HasSuffix(from, ".flow") {
			continue
		}
		if err := validateExportKey(expKey); err != nil {
			return nil, fmt.Errorf("bizpack: invalid export key %q: %w", expKey, err)
		}
		if err := validateExportFromPath(from); err != nil {
			return nil, fmt.Errorf("bizpack: invalid export path %q for %q: %w", from, expKey, err)
		}
		if eff := strings.ToLower(strings.TrimSpace(entry.Effect)); eff != "" && eff != "read" {
			return nil, fmt.Errorf("bizpack: exported flow %q has forbidden effect %q (capabilities must be read-only)", expKey, entry.Effect)
		}
		src, ok := p.FlowFiles[from]
		if !ok {
			return nil, fmt.Errorf("bizpack: exported flow file %q for %q not found in pack", from, expKey)
		}

		compiled, diags := flowlang.CompileFlow(from, src, flowlang.CheckOptions{
			SourceLoader: loader,
			ModuleConfig: modCfg,
			Builtins:     builtins,
			Policy:       &pol,
		})
		if flowlang.HasErrors(diags) || compiled == nil {
			return nil, fmt.Errorf("bizpack: compile exported flow %q (%s) failed: %s", expKey, from, firstFlowDiagError(diags))
		}

		exportStub, err := flowlang.ExtractFlowContractStub(compiled, entry.Summary, entry.Deprecated)
		if err != nil {
			return nil, fmt.Errorf("bizpack: extract contract stub for %q: %w", expKey, err)
		}
		exports[expKey] = exportStub
	}

	pkgStub := flowlang.CapabilityPackageStub{
		PackID:       packID,
		Version:      strings.TrimSpace(p.Manifest.Version),
		BundleSHA256: strings.TrimSpace(bundleSHA256),
		Exports:      exports,
	}
	digest, err := flowlang.ComputeContractStubDigest(pkgStub)
	if err != nil {
		return nil, fmt.Errorf("bizpack: compute contract stub digest for %q: %w", packID, err)
	}
	pkgStub.ExportedContractSHA256 = digest
	return &pkgStub, nil
}

func exportedFlowPaths(p *Pack) map[string]bool {
	if p == nil || len(p.Manifest.Exports) == 0 {
		return nil
	}
	out := make(map[string]bool)
	for _, entry := range p.Manifest.Exports {
		from := strings.TrimSpace(entry.From)
		if strings.HasSuffix(from, ".flow") {
			out[from] = true
		}
	}
	return out
}
