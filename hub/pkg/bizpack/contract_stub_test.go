package bizpack

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cfj1996/flowlang"
)

const testContractStubLogisticsAPI = `
connector sf_http {
  protocol: http
}

type WaybillResp {
  status: string
  eta: string
  courier_phone: string @pii
  route_secret: string @confidential
}

endpoint sf.waybill.get {
  connector: sf_http
  effect: read
  method: GET
  path: "/secret-internal/waybill/{waybill_no}"
  input {
    waybill_no: string
  }
  output: WaybillResp
}

endpoint sf.waybill.cancel {
  connector: sf_http
  effect: write
  method: POST
  path: "/secret-internal/waybill/{waybill_no}/cancel"
  input {
    waybill_no: string
  }
  output: { ok: bool }
}
`

const testContractStubTrackFlow = `
import sf from "api/sf"

/// Query shipment status and courier phone
flow track_waybill {
  inputs {
    waybill_no: string
    include_detail?: bool
  }
  fetch wb = sf.waybill.get {
    with { waybill_no: input.waybill_no }
  }
  output {
    status: wb.status
    eta: wb.eta
    courier_phone: wb.courier_phone
    route_secret: wb.route_secret
  }
}
`

const testContractStubWriteFlow = `
import sf from "api/sf"

flow cancel_order_waybill {
  inputs {
    waybill_no: string
  }
  commit {
    call: sf.waybill.cancel
    with { waybill_no: input.waybill_no }
  }
}
`

func newTestProviderPackForStub() *Pack {
	p := newEmptyPack()
	p.Manifest = Manifest{
		APIVersion:    APIVersionV02,
		Kind:          KindPack,
		ID:            "@sf-express/logistics",
		Version:       "1.2.0",
		SecurityEpoch: 1,
		Auth:          AuthConfig{Type: "none"},
		Exports: map[string]PackExportEntry{
			"flow/track": {
				From:    "flows/track.flow",
				Effect:  "read",
				Summary: "Track waybill status with courier contact",
			},
		},
	}
	p.APIFiles["apis/sf.api"] = testContractStubLogisticsAPI
	p.FlowFiles["flows/track.flow"] = testContractStubTrackFlow
	p.Evidence = []Evidence{{
		APIVersion: APIVersionV02,
		Kind:       KindEvidence,
		ID:         "ev.secret_capture",
		SourceType: "http_capture",
		Material:   "/secret-evidence-path",
		Locator:    EvidenceLocator{File: "evidence/secret.json"},
	}}
	return p
}

func TestBuildPackContractStub_ZeroSourceAndPIISensitivity(t *testing.T) {
	provider := newTestProviderPackForStub()
	bundleDigest := "sha256:1111111111111111111111111111111111111111111111111111111111111111"

	stub, err := BuildPackContractStub(provider, bundleDigest)
	if err != nil {
		t.Fatalf("BuildPackContractStub failed: %v", err)
	}
	if stub.PackID != "@sf-express/logistics" || stub.Version != "1.2.0" || stub.BundleSHA256 != bundleDigest {
		t.Fatalf("unexpected stub header: %+v", stub)
	}
	if !strings.HasPrefix(stub.ExportedContractSHA256, "sha256:") || len(stub.ExportedContractSHA256) != 71 {
		t.Fatalf("unexpected ExportedContractSHA256: %q", stub.ExportedContractSHA256)
	}
	recomputed, err := flowlang.ComputeContractStubDigest(*stub)
	if err != nil || recomputed != stub.ExportedContractSHA256 {
		t.Fatalf("digest mismatch: recomputed=%q want=%q err=%v", recomputed, stub.ExportedContractSHA256, err)
	}

	exp, ok := stub.Exports["flow/track"]
	if !ok {
		t.Fatalf("missing flow/track export in stub: %+v", stub.Exports)
	}
	if exp.Effect != "read" {
		t.Fatalf("expected effect=read, got %q", exp.Effect)
	}
	if exp.Output["courier_phone"].Sensitivity != "pii" {
		t.Fatalf("expected courier_phone sensitivity=pii, got %+v", exp.Output["courier_phone"])
	}
	if exp.Output["route_secret"].Sensitivity != "confidential" {
		t.Fatalf("expected route_secret sensitivity=confidential, got %+v", exp.Output["route_secret"])
	}
	mockMap, ok := exp.ExampleMock.(map[string]any)
	if !ok || mockMap["courier_phone"] != "[REDACTED_PII]" || mockMap["route_secret"] != "[REDACTED_CONFIDENTIAL]" {
		t.Fatalf("expected redacted example mock, got %+v", exp.ExampleMock)
	}

	raw, err := json.Marshal(stub)
	if err != nil {
		t.Fatalf("marshal stub: %v", err)
	}
	s := string(raw)
	for _, forbidden := range []string{
		"/secret-internal/waybill",
		"sf_secret_key",
		"SF_API_BASE_URL",
		"sf_http",
		"secret-evidence-path",
		"ev.secret_capture",
		"base_url",
	} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("zero-source contract stub leaked %q: %s", forbidden, s)
		}
	}
}

func TestBuildPackContractStub_RejectsWriteFlowExport(t *testing.T) {
	p := newTestProviderPackForStub()
	p.FlowFiles["flows/cancel.flow"] = testContractStubWriteFlow
	p.Manifest.Exports["flow/cancel"] = PackExportEntry{From: "flows/cancel.flow", Effect: "read"}

	if _, err := BuildPackContractStub(p, "sha256:2222222222222222222222222222222222222222222222222222222222222222"); err == nil || !strings.Contains(err.Error(), flowlang.CodeSubflowWriteForbidden) {
		t.Fatalf("expected %s error for write flow export, got %v", flowlang.CodeSubflowWriteForbidden, err)
	}
}

func TestValidateCapabilityModeDependencies_ZeroVendorAndLockDigest(t *testing.T) {
	provider := newTestProviderPackForStub()
	bundleSHA := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	stub, err := BuildPackContractStub(provider, bundleSHA)
	if err != nil {
		t.Fatalf("BuildPackContractStub: %v", err)
	}

	makeConsumer := func(contractSHA string) *Pack {
		c := newEmptyPack()
		c.Manifest = Manifest{
			APIVersion:    APIVersionV02,
			Kind:          KindPack,
			ID:            "order-consumer",
			Version:       "1.0.0",
			SecurityEpoch: 1,
			Auth:          AuthConfig{Type: "none"},
			Dependencies: map[string]PackDependency{
				"@sf-express/logistics": {Version: "1.2.0", Mode: DependencyModeCapability},
			},
		}
		c.Lock = &PackLock{
			LockVersion: PackLockVersionV1,
			Packages: map[string]LockedPackage{
				"@sf-express/logistics": {
					Version:                "1.2.0",
					Mode:                   DependencyModeCapability,
					BundleSHA256:           bundleSHA,
					SignerKeyID:            "dev-k1",
					ExportedContractSHA256: contractSHA,
				},
			},
		}
		c.CapabilityStubs = map[string]flowlang.CapabilityPackageStub{
			"@sf-express/logistics": *stub,
		}
		c.FlowFiles["flows/order_track.flow"] = `
import sf_track from "@sf-express/logistics/flow/track"

flow order_track {
  inputs {
    waybill_no: string
  }
  use tr = sf_track {
    with { waybill_no: input.waybill_no }
  }
  output {
    status: tr.status
    masked_phone: mask_phone(tr.courier_phone)
  }
}
`
		return c
	}

	// Valid mode: capability pack with ZERO vendor/ files must pass Validate cleanly!
	validConsumer := makeConsumer(stub.ExportedContractSHA256)
	if issues := Validate(validConsumer); len(issues) != 0 {
		t.Fatalf("expected 0 validation issues for zero-vendor mode: capability pack, got: %+v", issues)
	}

	// Missing exported_contract_sha256 in pack.lock must fail with CodeLockMismatch.
	missingContract := makeConsumer("")
	if issues := Validate(missingContract); !hasIssueCode(issues, CodeLockMismatch) {
		t.Fatalf("expected %s when exported_contract_sha256 is missing, got: %+v", CodeLockMismatch, issues)
	}

	// Mismatched exported_contract_sha256 vs stub must fail with CodeLockMismatch.
	tamperedContract := makeConsumer("sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	if issues := Validate(tamperedContract); !hasIssueCode(issues, CodeLockMismatch) {
		t.Fatalf("expected %s on contract stub digest mismatch, got: %+v", CodeLockMismatch, issues)
	}

	// Any vendor/ files under a mode: capability dependency must be rejected as orphan/unsafe.
	withVendor := makeConsumer(stub.ExportedContractSHA256)
	withVendor.VendorFiles["vendor/@sf-express/logistics/pack.yaml"] = "apiVersion: bizpack.fde.dev/v0.2\nkind: pack\nid: sf\nversion: 1.2.0\n"
	if issues := Validate(withVendor); !hasIssueCode(issues, CodeVendorUnsafeFile) {
		t.Fatalf("expected %s when vendor files exist for mode: capability dep, got: %+v", CodeVendorUnsafeFile, issues)
	}
}

func hasIssueCode(issues []Issue, code string) bool {
	for _, iss := range issues {
		if iss.Code == code {
			return true
		}
	}
	return false
}
