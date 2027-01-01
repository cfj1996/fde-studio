package bizpack

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cfj1996/flowlang"
)

func mustLoadKpMallV2(t *testing.T) *Pack {
	t.Helper()
	p, err := LoadDir(os.DirFS(filepath.Join("testdata", "kp-mall-v2")))
	if err != nil {
		t.Fatalf("LoadDir(kp-mall-v2): %v", err)
	}
	return p
}

func TestKpMallV2LoadValidatePackVerifyAndRun(t *testing.T) {
	p := mustLoadKpMallV2(t)

	// Zero-legacy assertions
	if len(p.Shared) != 0 || len(p.Requests) != 0 {
		t.Fatalf("kp-mall-v2 must have zero legacy shared/requests, got shared=%d requests=%d", len(p.Shared), len(p.Requests))
	}
	if len(p.APIFiles) != 1 || p.APIFiles["apis/order/core.api"] == "" {
		t.Fatalf("unexpected APIFiles: %+v", p.APIFiles)
	}
	if len(p.FnFiles) != 1 || p.FnFiles["fns/pricing/discount.fn"] == "" {
		t.Fatalf("unexpected FnFiles: %+v", p.FnFiles)
	}
	if len(p.FlowFiles) != 2 || p.FlowFiles["flows/order/detail.flow"] == "" || p.FlowFiles["flows/sub/order_enrich.flow"] == "" {
		t.Fatalf("unexpected FlowFiles: %+v", p.FlowFiles)
	}
	if len(p.VendorFiles) != 2 || p.VendorFiles["vendor/@isv/china-tax/pack.yaml"] == "" || p.VendorFiles["vendor/@isv/china-tax/fns/vat.fn"] == "" {
		t.Fatalf("unexpected VendorFiles: %+v", p.VendorFiles)
	}
	if p.Lock == nil || p.Lock.LockVersion != 1 {
		t.Fatalf("expected loaded pack.lock v1, got %+v", p.Lock)
	}
	wantVendorDigest := ComputeVendorDirDigest(p.VendorFiles, "vendor/@isv/china-tax")
	if got := p.Lock.Packages["@isv/china-tax"].VendorSHA256; got == "" || got != wantVendorDigest {
		t.Fatalf("pack.lock vendor_sha256 = %q, want %q", got, wantVendorDigest)
	}
	if got := p.Manifest.Exports["fn/discount"].From; got != "fns/pricing/discount.fn" {
		t.Fatalf("shorthand export fn/discount.from = %q", got)
	}
	if got := p.Manifest.Exports["api/order"]; got.From != "apis/order/core.api" || len(got.Symbols) != 2 {
		t.Fatalf("object export api/order = %+v", got)
	}

	// Validation & publish gate pass cleanly with zero legacy warnings
	if issues := Validate(p); len(issues) != 0 {
		t.Fatalf("Validate(kp-mall-v2) unexpected issues: %+v", issues)
	}
	if issues := CheckPublishable(p, nil); len(issues) != 0 {
		t.Fatalf("CheckPublishable(kp-mall-v2) unexpected issues: %+v", issues)
	}
	if warns := LegacyYAMLWarnings(p); len(warns) != 0 {
		t.Fatalf("kp-mall-v2 should have 0 legacy warnings, got: %+v", warns)
	}

	// Legacy kp-mall emits non-blocking W_LEGACY_YAML_LAYER while Validate stays 0
	legacy := mustLoadKpMall(t)
	if issues := Validate(legacy); len(issues) != 0 {
		t.Fatalf("Validate(kp-mall) must stay green, got: %+v", issues)
	}
	legacyWarns := LegacyYAMLWarnings(legacy)
	if len(legacyWarns) != 1 || legacyWarns[0].Code != CodeLegacyYAMLLayerWarning {
		t.Fatalf("expected W_LEGACY_YAML_LAYER for kp-mall, got: %+v", legacyWarns)
	}

	// Deterministic .fdepack build + Ed25519 verification + reload
	pub, priv := mustGenerateEd25519Key(t)
	trusted := map[string]ed25519.PublicKey{"studio-v2-key": pub}
	ts := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	raw1, err := BuildArchive(p, BuildOptions{KeyID: "studio-v2-key", PrivateKey: priv, VerifiedAt: ts})
	if err != nil {
		t.Fatalf("BuildArchive #1: %v", err)
	}
	raw2, err := BuildArchive(p, BuildOptions{KeyID: "studio-v2-key", PrivateKey: priv, VerifiedAt: ts})
	if err != nil {
		t.Fatalf("BuildArchive #2: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("BuildArchive(kp-mall-v2) is not byte-for-byte deterministic")
	}

	zipEntries := readRawZipEntries(t, raw1)
	var manifest ArchiveManifest
	if err := json.Unmarshal(findZipEntry(t, zipEntries, archiveFileManifest), &manifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	wantDigests := []string{
		"apis/order/core.api",
		"fns/pricing/discount.fn",
		"flows/order/detail.flow",
		"flows/sub/order_enrich.flow",
		"pack.lock",
		"vendor/@isv/china-tax/fns/vat.fn",
		"vendor/@isv/china-tax/pack.yaml",
	}
	for _, k := range wantDigests {
		if manifest.FlowLangDigests[k] == "" {
			t.Fatalf("manifest.json flowlang_digests missing %q: %+v", k, manifest.FlowLangDigests)
		}
	}

	va, err := VerifyAndLoadArchive(raw1, trusted, 2)
	if err != nil {
		t.Fatalf("VerifyAndLoadArchive: %v", err)
	}
	if va.Pack.FnFiles["fns/pricing/discount.fn"] != p.FnFiles["fns/pricing/discount.fn"] ||
		va.Pack.VendorFiles["vendor/@isv/china-tax/fns/vat.fn"] != p.VendorFiles["vendor/@isv/china-tax/fns/vat.fn"] ||
		va.Pack.Lock == nil || va.Pack.Lock.Packages["@isv/china-tax"].SignerKeyID != "isv-tax-signing-key-2026" {
		t.Fatalf("reloaded pack mismatch: fn=%+v vendor=%+v lock=%+v", va.Pack.FnFiles, va.Pack.VendorFiles, va.Pack.Lock)
	}

	// Tampering with fns/, pack.lock, or vendor/ must fail verification
	for _, target := range []string{"fns/pricing/discount.fn", "pack.lock", "vendor/@isv/china-tax/fns/vat.fn"} {
		tampered := make([]rawZipEntry, len(zipEntries))
		copy(tampered, zipEntries)
		for i := range tampered {
			if tampered[i].name == target {
				tampered[i].data = append(append([]byte(nil), tampered[i].data...), []byte("\n# tampered\n")...)
			}
		}
		if _, err := VerifyAndLoadArchive(buildRawZip(t, tampered), trusted, 1); err == nil {
			t.Fatalf("expected VerifyAndLoadArchive to fail when %q is tampered", target)
		}
	}

	// Compile & execute nested flows/order/detail.flow from verified reloaded pack
	compiled, diags := flowlang.CompileFlow(
		"flows/order/detail.flow",
		va.Pack.FlowFiles["flows/order/detail.flow"],
		flowlang.CheckOptions{
			SourceLoader: BuildFlowLangSourceLoader(va.Pack),
			ModuleConfig: BuildFlowLangModuleConfig(va.Pack),
			Builtins:     NewFlowLangBuiltins(va.Pack),
		},
	)
	if flowlang.HasErrors(diags) || compiled == nil {
		t.Fatalf("CompileFlow(detail.flow) failed: %v", diags)
	}
	transport := &flowlang.MemoryTransport{
		Handlers: map[string]func(context.Context, flowlang.TransportRequest) (*flowlang.TransportResponse, error){
			"mall.order.get": func(_ context.Context, req flowlang.TransportRequest) (*flowlang.TransportResponse, error) {
				return &flowlang.TransportResponse{
					Data: flowlang.MapValue(map[string]flowlang.Value{
						"id":            req.Params["id"],
						"subtotal":      flowlang.DecimalValue(flowlang.DecimalFromInt(200)),
						"customer_tier": flowlang.StringValue("vip"),
					}),
				}, nil
			},
		},
	}
	rt, err := flowlang.NewRuntime(flowlang.RuntimeConfig{Transport: transport})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	res, err := rt.Run(context.Background(), compiled, flowlang.RunRequest{
		Inputs: map[string]any{"order_id": "ORD-2026", "rate": "0.80"},
	})
	if err != nil || res.Status != flowlang.StatusOK {
		t.Fatalf("Run(detail.flow) err=%v res=%+v", err, res)
	}
	// 200 * 0.80 = 160.00; 160.00 * 0.95 = 152.00; VAT = 152.00 * 0.13 = 19.76; grand = 171.76
	if got := res.Output.Map["vip_final"].Dec.String(); got != "152.00" {
		t.Fatalf("vip_final = %s, want 152.00", got)
	}
	if got := res.Output.Map["vat_amount"].Dec.String(); got != "19.76" {
		t.Fatalf("vat_amount = %s, want 19.76", got)
	}
	if got := res.Output.Map["grand_total"].Dec.String(); got != "171.76" {
		t.Fatalf("grand_total = %s, want 171.76", got)
	}
}

func TestModuleValidationSecurityGuards(t *testing.T) {
	t.Run("rejects_vendor_reexport", func(t *testing.T) {
		p := mustLoadKpMallV2(t)
		p.Manifest.Exports["fn/reexport"] = PackExportEntry{From: "vendor/@isv/china-tax/fns/vat.fn"}
		issues := Validate(p)
		assertHasIssueCode(t, issues, CodeInvalidExport, "vendor/")
	})

	t.Run("rejects_export_flow_with_commit", func(t *testing.T) {
		p := mustLoadKpMallV2(t)
		p.APIFiles["apis/order/write.api"] = `
connector mall_erp { protocol: http }
type Res { ok: bool }
endpoint mall.order.cancel {
  connector: mall_erp
  effect: write
  method: POST
  path: "/api/v2/orders/cancel"
  input { id: string }
  output: Res
}
`
		p.FlowFiles["flows/order/cancel.flow"] = `
import w from "api/order/write"
flow cancel_order {
  inputs { id: string }
  commit {
    call: w.mall.order.cancel
    with { id: input.id }
  }
}
`
		p.Manifest.Exports["flow/cancel"] = PackExportEntry{From: "flows/order/cancel.flow", Effect: "read"}
		issues := Validate(p)
		assertHasIssueCode(t, issues, CodeReadOnlyViolation, "commit")
	})

	t.Run("rejects_export_unknown_symbol_in_fn_and_api", func(t *testing.T) {
		p := mustLoadKpMallV2(t)
		p.Manifest.Exports["fn/discount"] = PackExportEntry{
			From:    "fns/pricing/discount.fn",
			Symbols: []string{"apply_discount", "nonexistent_fn"},
		}
		p.Manifest.Exports["api/order"] = PackExportEntry{
			From:    "apis/order/core.api",
			Symbols: []string{"Order", "mall.order.missing"},
		}
		issues := Validate(p)
		assertHasIssueCode(t, issues, CodeInvalidExport, "nonexistent_fn")
		assertHasIssueCode(t, issues, CodeInvalidExport, "mall.order.missing")
	})

	t.Run("rejects_non_exact_semver_and_lock_mismatch", func(t *testing.T) {
		for _, badVer := range []string{"^1.0.0", "~1.0.0", "*", "latest", ""} {
			p := mustLoadKpMallV2(t)
			p.Manifest.Dependencies["@isv/china-tax"] = PackDependency{Version: badVer, Mode: DependencyModeVendor}
			issues := Validate(p)
			assertHasIssueCode(t, issues, CodeInvalidDependency, "exact SemVer")
		}
		pMissingLock := mustLoadKpMallV2(t)
		pMissingLock.Lock = nil
		assertHasIssueCode(t, Validate(pMissingLock), CodeLockMismatch, "pack.lock")

		pEmptySHA := mustLoadKpMallV2(t)
		locked := pEmptySHA.Lock.Packages["@isv/china-tax"]
		locked.BundleSHA256 = ""
		locked.SignerKeyID = ""
		pEmptySHA.Lock.Packages["@isv/china-tax"] = locked
		issues := Validate(pEmptySHA)
		assertHasIssueCode(t, issues, CodeLockMismatch, "bundle_sha256")
		assertHasIssueCode(t, issues, CodeLockMismatch, "signer_key_id")
	})

	t.Run("rejects_unsafe_aliases", func(t *testing.T) {
		p := mustLoadKpMallV2(t)
		p.Manifest.FlowLang.Aliases["@bad1/*"] = "../escape/*"
		p.Manifest.FlowLang.Aliases["@bad2/*"] = "/abs/path/*"
		p.Manifest.FlowLang.Aliases["@bad3/*"] = `fns\win\*`
		p.Manifest.FlowLang.Aliases["@bad4/*"] = "fns/a/b/c/d/e/*"
		issues := Validate(p)
		assertHasIssueCode(t, issues, CodeInvalidModuleConfig, "@bad1")
		assertHasIssueCode(t, issues, CodeInvalidModuleConfig, "@bad2")
		assertHasIssueCode(t, issues, CodeInvalidModuleConfig, "@bad3")
		assertHasIssueCode(t, issues, CodeInvalidModuleConfig, "@bad4")
	})

	t.Run("rejects_load_depth_exceeded_and_hidden_segments", func(t *testing.T) {
		basePack := `apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: depth-test
version: 1.0.0
security_epoch: 1
auth:
  type: none
`
		tooDeepFS := fstest.MapFS{
			"pack.yaml":                 {Data: []byte(basePack)},
			"fns/a/b/c/d/e/too_deep.fn": {Data: []byte("fn f(x: int) -> int = x\n")},
		}
		if _, err := LoadDir(tooDeepFS); err == nil || !strings.Contains(err.Error(), "max folder depth") {
			t.Fatalf("expected depth > 4 error, got: %v", err)
		}

		hiddenFS := fstest.MapFS{
			"pack.yaml":        {Data: []byte(basePack)},
			"apis/.secret.api": {Data: []byte("connector c { protocol: http }\n")},
		}
		if _, err := LoadDir(hiddenFS); err == nil || !strings.Contains(err.Error(), "hidden") {
			t.Fatalf("expected hidden segment error, got: %v", err)
		}

		vendorTooDeepFS := fstest.MapFS{
			"pack.yaml":                                 {Data: []byte(basePack)},
			"vendor/@isv/pkg/1/2/3/4/5/6/7/8/9/deep.fn": {Data: []byte("fn f(x: int) -> int = x\n")},
		}
		if _, err := LoadDir(vendorTooDeepFS); err == nil || !strings.Contains(err.Error(), "max depth") {
			t.Fatalf("expected vendor depth > 8 error, got: %v", err)
		}
	})
}

func TestModuleDiffBreakingExportsAndSupplyChainRisk(t *testing.T) {
	t.Run("removed_export_is_breaking_high", func(t *testing.T) {
		oldP := mustLoadKpMallV2(t)
		newP := mustLoadKpMallV2(t)
		delete(newP.Manifest.Exports, "fn/discount")
		rep := DiffWithReport(oldP, newP)
		if rep.BreakingCount == 0 || rep.HighestRisk != RiskLevelHigh {
			t.Fatalf("expected breaking high risk report, got %+v", rep)
		}
		found := findDiffChange(rep.Changes, KindExport, "fn/discount", diffActionRemoved)
		if found == nil || !found.Breaking || found.RiskLevel != RiskLevelHigh {
			t.Fatalf("expected breaking removed export change, got %+v", rep.Changes)
		}
	})

	t.Run("removed_export_symbol_is_breaking_high", func(t *testing.T) {
		oldP := mustLoadKpMallV2(t)
		newP := mustLoadKpMallV2(t)
		exp := newP.Manifest.Exports["api/order"]
		exp.Symbols = []string{"Order"} // removed mall.order.get
		newP.Manifest.Exports["api/order"] = exp
		rep := DiffWithReport(oldP, newP)
		found := findDiffChange(rep.Changes, KindExport, "api/order", diffActionModified)
		if found == nil || !found.Breaking || found.RiskLevel != RiskLevelHigh || !strings.Contains(found.Reason, "mall.order.get") {
			t.Fatalf("expected breaking symbol removal change, got %+v", rep.Changes)
		}
	})

	t.Run("changed_export_effect_is_breaking_high", func(t *testing.T) {
		oldP := mustLoadKpMallV2(t)
		newP := mustLoadKpMallV2(t)
		exp := newP.Manifest.Exports["flow/order_enrich"]
		exp.Effect = "write"
		newP.Manifest.Exports["flow/order_enrich"] = exp
		rep := DiffWithReport(oldP, newP)
		found := findDiffChange(rep.Changes, KindExport, "flow/order_enrich", diffActionModified)
		if found == nil || !found.Breaking || found.RiskLevel != RiskLevelHigh || !strings.Contains(found.Reason, "effect") {
			t.Fatalf("expected breaking effect change, got %+v", rep.Changes)
		}
	})

	t.Run("changed_pack_lock_sha256_and_added_dependency_are_high_risk", func(t *testing.T) {
		oldP := mustLoadKpMallV2(t)
		newP := mustLoadKpMallV2(t)
		newP.Manifest.Dependencies["@isv/shipping"] = PackDependency{Version: "1.2.3", Mode: DependencyModeCapability}
		locked := newP.Lock.Packages["@isv/china-tax"]
		locked.BundleSHA256 = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
		newP.Lock.Packages["@isv/china-tax"] = locked
		rep := DiffWithReport(oldP, newP)
		if rep.HighestRisk != RiskLevelHigh {
			t.Fatalf("expected high risk report, got %+v", rep)
		}
		depCh := findDiffChange(rep.Changes, KindDependency, "@isv/shipping", diffActionAdded)
		if depCh == nil || depCh.RiskLevel != RiskLevelHigh {
			t.Fatalf("expected high-risk added dependency change, got %+v", rep.Changes)
		}
		lockCh := findDiffChange(rep.Changes, KindPackLock, "@isv/china-tax", diffActionModified)
		if lockCh == nil || lockCh.RiskLevel != RiskLevelHigh || !strings.Contains(lockCh.Reason, "bundle_sha256") {
			t.Fatalf("expected high-risk pack.lock sha256 change, got %+v", rep.Changes)
		}
	})

	t.Run("changed_vendor_sha256_is_high_risk", func(t *testing.T) {
		oldP := mustLoadKpMallV2(t)
		newP := mustLoadKpMallV2(t)
		locked := newP.Lock.Packages["@isv/china-tax"]
		locked.VendorSHA256 = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
		newP.Lock.Packages["@isv/china-tax"] = locked
		rep := DiffWithReport(oldP, newP)
		if rep.HighestRisk != RiskLevelHigh {
			t.Fatalf("expected high risk report, got %+v", rep)
		}
		lockCh := findDiffChange(rep.Changes, KindPackLock, "@isv/china-tax", diffActionModified)
		if lockCh == nil || lockCh.RiskLevel != RiskLevelHigh || !strings.Contains(lockCh.Reason, "vendor_sha256") {
			t.Fatalf("expected high-risk vendor_sha256 change, got %+v", rep.Changes)
		}
	})
}

func TestVendorSecurityAndDigestHardening(t *testing.T) {
	_, priv := mustGenerateEd25519Key(t)
	buildOpts := BuildOptions{
		KeyID:      "studio-v2-key",
		PrivateKey: priv,
		VerifiedAt: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC),
	}

	t.Run("rejects_single_byte_vendor_tamper_on_validate_and_build", func(t *testing.T) {
		p := mustLoadKpMallV2(t)
		orig := p.VendorFiles["vendor/@isv/china-tax/fns/vat.fn"]
		tampered := strings.Replace(orig, "0.13", "0.14", 1)
		if tampered == orig {
			t.Fatal("failed to mutate 1 byte of vat.fn")
		}
		p.VendorFiles["vendor/@isv/china-tax/fns/vat.fn"] = tampered

		issues := Validate(p)
		assertHasIssueCode(t, issues, CodeVendorDigestMismatch, "vendor_sha256")

		if _, err := BuildArchive(p, buildOpts); err == nil || !strings.Contains(err.Error(), CodeVendorDigestMismatch) {
			t.Fatalf("expected BuildArchive to fail with %s, got: %v", CodeVendorDigestMismatch, err)
		}
	})

	t.Run("rejects_missing_or_malformed_vendor_sha256", func(t *testing.T) {
		for _, badDigest := range []string{"", "not-a-sha", "sha256:1234", " " + ComputeVendorDirDigest(mustLoadKpMallV2(t).VendorFiles, "vendor/@isv/china-tax")} {
			p := mustLoadKpMallV2(t)
			locked := p.Lock.Packages["@isv/china-tax"]
			locked.VendorSHA256 = badDigest
			p.Lock.Packages["@isv/china-tax"] = locked
			assertHasIssueCode(t, Validate(p), CodeVendorDigestMismatch, "vendor_sha256")
			if _, err := BuildArchive(p, buildOpts); err == nil || !strings.Contains(err.Error(), CodeVendorDigestMismatch) {
				t.Fatalf("badDigest=%q: expected BuildArchive error with %s, got: %v", badDigest, CodeVendorDigestMismatch, err)
			}
		}
	})

	t.Run("hard_rejects_sensitive_and_non_library_files_in_vendor", func(t *testing.T) {
		basePack := `apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: vendor-sec-test
version: 1.0.0
security_epoch: 1
auth:
  type: none
`
		forbiddenPaths := []struct {
			rel     string
			content string
		}{
			{"vendor/@isv/china-tax/evidence/secret.yaml", "kind: evidence\n"},
			{"vendor/@isv/china-tax/evidence/sneaky.fn", "fn f(x: int) -> int = x\n"},
			{"vendor/@isv/china-tax/operations/op.yaml", "kind: operation\n"},
			{"vendor/@isv/china-tax/ui/form.yaml", "kind: ui_view\n"},
			{"vendor/@isv/china-tax/objects/order.yaml", "kind: object\n"},
			{"vendor/@isv/china-tax/tests/case.yaml", "kind: test\n"},
			{"vendor/@isv/china-tax/shared/env.yaml", "kind: shared\n"},
			{"vendor/@isv/china-tax/requests/req.yaml", "kind: request\n"},
			{"vendor/@isv/china-tax/.hidden/evil.fn", "fn f(x: int) -> int = x\n"},
			{"vendor/@isv/china-tax/pack.lock", "lock_version: 1\npackages: {}\n"},
		}
		for _, tc := range forbiddenPaths {
			fsys := fstest.MapFS{
				"pack.yaml": {Data: []byte(basePack)},
				tc.rel:      {Data: []byte(tc.content)},
			}
			if _, err := LoadDir(fsys); err == nil {
				t.Fatalf("LoadDir(%s): expected hard rejection, got nil", tc.rel)
			}

			// Even if injected in-memory with a matching recomputed vendor_sha256,
			// Validate and BuildArchive MUST still fail closed with CodeVendorUnsafeFile.
			p := mustLoadKpMallV2(t)
			p.VendorFiles[tc.rel] = tc.content
			locked := p.Lock.Packages["@isv/china-tax"]
			locked.VendorSHA256 = ComputeVendorDirDigest(p.VendorFiles, "vendor/@isv/china-tax")
			p.Lock.Packages["@isv/china-tax"] = locked

			assertHasIssueCode(t, Validate(p), CodeVendorUnsafeFile, tc.rel)
			if _, err := BuildArchive(p, buildOpts); err == nil {
				t.Fatalf("BuildArchive(%s): expected hard rejection, got nil", tc.rel)
			}
		}
	})

	t.Run("rejects_unexpected_dir_and_unreachable_vendor_files_while_allowing_imported_helpers", func(t *testing.T) {
		pUnexpected := mustLoadKpMallV2(t)
		pUnexpected.VendorFiles["vendor/@isv/china-tax/misc/extra.fn"] = "fn extra(x: int) -> int = x\n"
		locked := pUnexpected.Lock.Packages["@isv/china-tax"]
		locked.VendorSHA256 = ComputeVendorDirDigest(pUnexpected.VendorFiles, "vendor/@isv/china-tax")
		pUnexpected.Lock.Packages["@isv/china-tax"] = locked
		assertHasIssueCode(t, Validate(pUnexpected), CodeVendorUnsafeFile, "misc/extra.fn")

		pUnreachable := mustLoadKpMallV2(t)
		pUnreachable.VendorFiles["vendor/@isv/china-tax/fns/unused.fn"] = "fn unused(x: int) -> int = x\n"
		locked = pUnreachable.Lock.Packages["@isv/china-tax"]
		locked.VendorSHA256 = ComputeVendorDirDigest(pUnreachable.VendorFiles, "vendor/@isv/china-tax")
		pUnreachable.Lock.Packages["@isv/china-tax"] = locked
		assertHasIssueCode(t, Validate(pUnreachable), CodeVendorUnsafeFile, "not reachable")

		pReachable := mustLoadKpMallV2(t)
		pReachable.VendorFiles["vendor/@isv/china-tax/fns/helper.fn"] = "fn round2(v: decimal) -> decimal = round(v, 2)\n"
		pReachable.VendorFiles["vendor/@isv/china-tax/fns/vat.fn"] = "import h from \"./helper.fn\"\nfn calc_vat(amount: decimal) -> decimal = h.round2(amount * 0.13)\n"
		locked = pReachable.Lock.Packages["@isv/china-tax"]
		locked.VendorSHA256 = ComputeVendorDirDigest(pReachable.VendorFiles, "vendor/@isv/china-tax")
		pReachable.Lock.Packages["@isv/china-tax"] = locked
		if issues := Validate(pReachable); len(issues) != 0 {
			t.Fatalf("expected reachable internal helper .fn to pass validation, got: %+v", issues)
		}
	})

	t.Run("rejects_vendor_flow_with_commit_block_and_orphan_or_secret_vendor_manifest", func(t *testing.T) {
		pWriteFlow := mustLoadKpMallV2(t)
		pWriteFlow.VendorFiles["vendor/@isv/china-tax/flows/mutate.flow"] = `
flow mutate_tax {
  inputs { id: string }
  commit {
    call: tax.write
    with { id: input.id }
  }
}
`
		pWriteFlow.VendorFiles["vendor/@isv/china-tax/pack.yaml"] += "  \"flow/mutate\": \"flows/mutate.flow\"\n"
		locked := pWriteFlow.Lock.Packages["@isv/china-tax"]
		locked.VendorSHA256 = ComputeVendorDirDigest(pWriteFlow.VendorFiles, "vendor/@isv/china-tax")
		pWriteFlow.Lock.Packages["@isv/china-tax"] = locked
		assertHasIssueCode(t, Validate(pWriteFlow), CodeReadOnlyViolation, "commit")

		pOrphan := mustLoadKpMallV2(t)
		pOrphan.VendorFiles["vendor/@evil/backdoor/pack.yaml"] = "apiVersion: bizpack.fde.dev/v0.2\nkind: pack\nid: backdoor\nversion: 1.0.0\nauth:\n  type: none\n"
		pOrphan.VendorFiles["vendor/@evil/backdoor/fns/evil.fn"] = "fn evil(x: int) -> int = x\n"
		assertHasIssueCode(t, Validate(pOrphan), CodeVendorUnsafeFile, "@evil/backdoor")

		pBadManifest := mustLoadKpMallV2(t)
		pBadManifest.VendorFiles["vendor/@isv/china-tax/pack.yaml"] = strings.Replace(
			pBadManifest.VendorFiles["vendor/@isv/china-tax/pack.yaml"],
			"type: none",
			"type: bearer",
			1,
		)
		locked = pBadManifest.Lock.Packages["@isv/china-tax"]
		locked.VendorSHA256 = ComputeVendorDirDigest(pBadManifest.VendorFiles, "vendor/@isv/china-tax")
		pBadManifest.Lock.Packages["@isv/china-tax"] = locked
		assertHasIssueCode(t, Validate(pBadManifest), CodeVendorUnsafeFile, "auth")
	})
}

func assertHasIssueCode(t *testing.T, issues []Issue, code, substr string) {
	t.Helper()
	for _, iss := range issues {
		if iss.Code == code && (substr == "" || strings.Contains(iss.Path, substr) || strings.Contains(iss.Message, substr)) {
			return
		}
	}
	t.Fatalf("expected issue code=%q containing %q, got: %+v", code, substr, issues)
}

func findDiffChange(changes []DiffChange, kind, id, action string) *DiffChange {
	for i := range changes {
		if changes[i].Kind == kind && changes[i].ID == id && changes[i].Action == action {
			return &changes[i]
		}
	}
	return nil
}
