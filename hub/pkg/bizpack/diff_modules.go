package bizpack

import (
	"fmt"
	"strings"

	"github.com/cfj1996/flowlang"
)

func diffModuleContracts(oldP, newP *Pack, out *[]DiffChange) {
	diffExports(oldP, newP, out)
	diffDependencies(oldP.Manifest.Dependencies, newP.Manifest.Dependencies, out)
	diffPackLock(oldP.Lock, newP.Lock, out)
}

func diffExports(oldP, newP *Pack, out *[]DiffChange) {
	oldExp := oldP.Manifest.Exports
	newExp := newP.Manifest.Exports
	keys := unionMapKeys(oldExp, newExp)
	for _, k := range keys {
		oldVal, inOld := oldExp[k]
		newVal, inNew := newExp[k]
		switch {
		case !inOld && inNew:
			*out = append(*out, DiffChange{
				Kind:      KindExport,
				ID:        k,
				Action:    diffActionAdded,
				Breaking:  false,
				RiskLevel: RiskLevelLow,
				Reason:    "export added",
			})
		case inOld && !inNew:
			*out = append(*out, DiffChange{
				Kind:      KindExport,
				ID:        k,
				Action:    diffActionRemoved,
				Breaking:  true,
				RiskLevel: RiskLevelHigh,
				Reason:    "export removed",
			})
		case !canonicalEqual(oldVal, newVal) || effectiveExportEffect(oldP, oldVal) != effectiveExportEffect(newP, newVal):
			breaking, risk, reason := classifyExportModify(oldP, newP, oldVal, newVal)
			*out = append(*out, DiffChange{
				Kind:      KindExport,
				ID:        k,
				Action:    diffActionModified,
				Breaking:  breaking,
				RiskLevel: risk,
				Reason:    reason,
			})
		}
	}
}

func classifyExportModify(oldP, newP *Pack, oldE, newE PackExportEntry) (bool, string, string) {
	var breakingReasons []string
	var nonBreakingReasons []string

	oldEff := effectiveExportEffect(oldP, oldE)
	newEff := effectiveExportEffect(newP, newE)
	if oldEff != newEff {
		breakingReasons = append(breakingReasons, fmt.Sprintf("export effect changed from %q to %q", oldEff, newEff))
	}

	if len(oldE.Symbols) == 0 && len(newE.Symbols) > 0 {
		breakingReasons = append(breakingReasons, "export restricted previously unrestricted symbols whitelist")
	} else if len(oldE.Symbols) > 0 && len(newE.Symbols) > 0 {
		newSet := toStringSet(newE.Symbols)
		for _, sym := range oldE.Symbols {
			if _, ok := newSet[sym]; !ok {
				breakingReasons = append(breakingReasons, fmt.Sprintf("removed exported symbol %q", sym))
			}
		}
	}

	if oldE.From != newE.From {
		if exportKindOf(oldE.From) != exportKindOf(newE.From) {
			breakingReasons = append(breakingReasons, fmt.Sprintf("export target kind changed from %q to %q", oldE.From, newE.From))
		} else {
			nonBreakingReasons = append(nonBreakingReasons, fmt.Sprintf("export target changed from %q to %q", oldE.From, newE.From))
		}
	}

	if len(breakingReasons) > 0 {
		return true, RiskLevelHigh, joinReasons(breakingReasons)
	}
	if len(nonBreakingReasons) > 0 {
		return false, RiskLevelMedium, joinReasons(nonBreakingReasons)
	}
	return false, RiskLevelLow, "export metadata updated"
}

func effectiveExportEffect(p *Pack, e PackExportEntry) string {
	eff := strings.ToLower(strings.TrimSpace(e.Effect))
	if eff != "" {
		return eff
	}
	from := strings.TrimSpace(e.From)
	if strings.HasSuffix(from, ".flow") && p != nil {
		if src, ok := p.FlowFiles[from]; ok {
			if ff, diags := flowlang.ParseFlow(from, src); !flowlang.HasErrors(diags) && ff != nil && ff.Flow != nil && ff.Flow.Commit != nil {
				return "write"
			}
		}
		return "read"
	}
	return "read"
}

func exportKindOf(from string) string {
	switch {
	case strings.HasSuffix(from, ".api"):
		return "api"
	case strings.HasSuffix(from, ".fn"):
		return "fn"
	case strings.HasSuffix(from, ".flow"):
		return "flow"
	default:
		return ""
	}
}

func diffDependencies(oldDeps, newDeps map[string]PackDependency, out *[]DiffChange) {
	keys := unionMapKeys(oldDeps, newDeps)
	for _, pkg := range keys {
		oldVal, inOld := oldDeps[pkg]
		newVal, inNew := newDeps[pkg]
		switch {
		case !inOld && inNew:
			*out = append(*out, DiffChange{
				Kind:      KindDependency,
				ID:        pkg,
				Action:    diffActionAdded,
				Breaking:  false,
				RiskLevel: RiskLevelHigh,
				Reason:    fmt.Sprintf("dependency added (%s@%s, mode=%s)", pkg, newVal.Version, newVal.Mode),
			})
		case inOld && !inNew:
			*out = append(*out, DiffChange{
				Kind:      KindDependency,
				ID:        pkg,
				Action:    diffActionRemoved,
				Breaking:  false,
				RiskLevel: RiskLevelHigh,
				Reason:    fmt.Sprintf("dependency removed (%s@%s)", pkg, oldVal.Version),
			})
		case oldVal != newVal:
			var reasons []string
			if oldVal.Version != newVal.Version {
				reasons = append(reasons, fmt.Sprintf("version changed from %q to %q", oldVal.Version, newVal.Version))
			}
			if oldVal.Mode != newVal.Mode {
				reasons = append(reasons, fmt.Sprintf("mode changed from %q to %q", oldVal.Mode, newVal.Mode))
			}
			*out = append(*out, DiffChange{
				Kind:      KindDependency,
				ID:        pkg,
				Action:    diffActionModified,
				Breaking:  false,
				RiskLevel: RiskLevelHigh,
				Reason:    "dependency changed: " + joinReasons(reasons),
			})
		}
	}
}

func diffPackLock(oldLock, newLock *PackLock, out *[]DiffChange) {
	var oldPkgs, newPkgs map[string]LockedPackage
	if oldLock != nil {
		oldPkgs = oldLock.Packages
	}
	if newLock != nil {
		newPkgs = newLock.Packages
	}
	keys := unionMapKeys(oldPkgs, newPkgs)
	for _, pkg := range keys {
		oldVal, inOld := oldPkgs[pkg]
		newVal, inNew := newPkgs[pkg]
		switch {
		case !inOld && inNew:
			reason := fmt.Sprintf("pack.lock entry added (bundle_sha256=%s)", newVal.BundleSHA256)
			if newVal.VendorSHA256 != "" {
				reason = fmt.Sprintf("pack.lock entry added (bundle_sha256=%s, vendor_sha256=%s)", newVal.BundleSHA256, newVal.VendorSHA256)
			}
			*out = append(*out, DiffChange{
				Kind:      KindPackLock,
				ID:        pkg,
				Action:    diffActionAdded,
				Breaking:  false,
				RiskLevel: RiskLevelHigh,
				Reason:    reason,
			})
		case inOld && !inNew:
			*out = append(*out, DiffChange{
				Kind:      KindPackLock,
				ID:        pkg,
				Action:    diffActionRemoved,
				Breaking:  false,
				RiskLevel: RiskLevelHigh,
				Reason:    "pack.lock entry removed",
			})
		case oldVal != newVal:
			var reasons []string
			if oldVal.BundleSHA256 != newVal.BundleSHA256 {
				reasons = append(reasons, fmt.Sprintf("bundle_sha256 changed from %q to %q", oldVal.BundleSHA256, newVal.BundleSHA256))
			}
			if oldVal.VendorSHA256 != newVal.VendorSHA256 {
				reasons = append(reasons, fmt.Sprintf("vendor_sha256 changed from %q to %q", oldVal.VendorSHA256, newVal.VendorSHA256))
			}
			if oldVal.SignerKeyID != newVal.SignerKeyID {
				reasons = append(reasons, fmt.Sprintf("signer_key_id changed from %q to %q", oldVal.SignerKeyID, newVal.SignerKeyID))
			}
			if oldVal.Version != newVal.Version {
				reasons = append(reasons, fmt.Sprintf("version changed from %q to %q", oldVal.Version, newVal.Version))
			}
			if oldVal.Mode != newVal.Mode {
				reasons = append(reasons, fmt.Sprintf("mode changed from %q to %q", oldVal.Mode, newVal.Mode))
			}
			if oldVal.ExportedContractSHA256 != newVal.ExportedContractSHA256 {
				reasons = append(reasons, "exported_contract_sha256 changed")
			}
			if oldVal.VendorDir != newVal.VendorDir {
				reasons = append(reasons, fmt.Sprintf("vendor_dir changed from %q to %q", oldVal.VendorDir, newVal.VendorDir))
			}
			*out = append(*out, DiffChange{
				Kind:      KindPackLock,
				ID:        pkg,
				Action:    diffActionModified,
				Breaking:  false,
				RiskLevel: RiskLevelHigh,
				Reason:    "pack.lock changed: " + joinReasons(reasons),
			})
		}
	}
}

func unionMapKeys[V any](a, b map[string]V) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		set[k] = struct{}{}
	}
	for k := range b {
		set[k] = struct{}{}
	}
	return sortedMapKeys(set)
}
