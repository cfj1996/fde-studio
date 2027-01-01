package flowlang

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const testSFLogisticsAPI = `
connector sf_http {
  protocol: http
  pagination page_num {
    in: query
    max_size: 100
  }
}

type TrackInfo {
  status: string
  eta: string
  courier_phone: string @pii
  route_secret: string @confidential
  raw_token: string @opaque
}

endpoint sf.waybill.track {
  connector: sf_http
  effect: read
  method: GET
  path: "/waybill/track"
  pagination: page_num
  input {
    waybill_no: string
  }
  output: list<TrackInfo>
}

endpoint sf.waybill.cancel {
  connector: sf_http
  effect: write
  method: POST
  path: "/waybill/cancel"
  input {
    waybill_no: string
  }
  output: { ok: bool }
}
`

const testSFTrackFlow = `
import sf from "api/sf"

/// Track shipment status and latest courier contact
flow track_shipment {
  inputs {
    waybill_no: string
    include_history?: bool
  }
  fetch events = sf.waybill.track {
    with { waybill_no: input.waybill_no }
    paginate { max_pages: 3 }
  }
  output {
    status: events.items[0].status
    eta: events.items[0].eta
    courier_phone: events.items[0].courier_phone
    route_secret: events.items[0].route_secret
    raw_token: events.items[0].raw_token
  }
}
`

const testSFCancelWriteFlow = `
import sf from "api/sf"

flow cancel_shipment {
  inputs {
    waybill_no: string
  }
  commit {
    call: sf.waybill.cancel
    with { waybill_no: input.waybill_no }
  }
}
`

type stubCapabilityInvoker struct {
	calls []struct {
		pkg       string
		exportKey string
		inputs    map[string]any
	}
	fn func(ctx context.Context, pkg, exportKey string, inputs map[string]any) (any, error)
}

func (s *stubCapabilityInvoker) InvokeCapability(ctx context.Context, pkg, exportKey string, inputs map[string]any) (any, error) {
	s.calls = append(s.calls, struct {
		pkg       string
		exportKey string
		inputs    map[string]any
	}{pkg: pkg, exportKey: exportKey, inputs: inputs})
	return s.fn(ctx, pkg, exportKey, inputs)
}

func buildSFPackageStub(t *testing.T) CapabilityPackageStub {
	t.Helper()
	pol := DefaultCheckPolicy()
	pol.TaintPolicy = TaintWarn // producer exports raw @pii contract for downstream enforcement
	compiled, diags := CompileFlow("flows/track.flow", testSFTrackFlow, CheckOptions{
		SourceLoader: MapSourceLoader{Files: map[string]string{
			"apis/sf.api": testSFLogisticsAPI,
		}},
		Policy: &pol,
	})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile producer flow failed: %v", diags)
	}
	exportStub, err := ExtractFlowContractStub(compiled, "", "")
	if err != nil {
		t.Fatalf("ExtractFlowContractStub failed: %v", err)
	}
	pkgStub := CapabilityPackageStub{
		PackID:       "@sf-express/logistics",
		Version:      "1.2.0",
		BundleSHA256: "sha256:deadbeef",
		Exports: map[string]CapabilityExportStub{
			"flow/track": exportStub,
		},
	}
	digest, err := ComputeContractStubDigest(pkgStub)
	if err != nil {
		t.Fatalf("ComputeContractStubDigest failed: %v", err)
	}
	pkgStub.ExportedContractSHA256 = digest
	return pkgStub
}

func TestExtractFlowContractStub_ReadAndWrite(t *testing.T) {
	pkgStub := buildSFPackageStub(t)
	stub := pkgStub.Exports["flow/track"]

	if stub.Effect != "read" {
		t.Fatalf("expected effect=read, got %q", stub.Effect)
	}
	if stub.WorstCaseReadCalls != 3 {
		t.Fatalf("expected worst_case_read_calls=3, got %d", stub.WorstCaseReadCalls)
	}
	if stub.Summary != "Track shipment status and latest courier contact" {
		t.Fatalf("unexpected summary: %q", stub.Summary)
	}
	if !stub.Inputs["waybill_no"].Required || stub.Inputs["waybill_no"].Type != "string" {
		t.Fatalf("unexpected waybill_no input spec: %+v", stub.Inputs["waybill_no"])
	}
	if stub.Inputs["include_history"].Required {
		t.Fatalf("expected include_history to be optional: %+v", stub.Inputs["include_history"])
	}
	if stub.Output["courier_phone"].Sensitivity != "pii" {
		t.Fatalf("expected courier_phone sensitivity=pii, got %+v", stub.Output["courier_phone"])
	}
	if stub.Output["route_secret"].Sensitivity != "confidential" {
		t.Fatalf("expected route_secret sensitivity=confidential, got %+v", stub.Output["route_secret"])
	}
	if stub.Output["raw_token"].Sensitivity != "opaque" {
		t.Fatalf("expected raw_token sensitivity=opaque, got %+v", stub.Output["raw_token"])
	}
	mockMap, ok := stub.ExampleMock.(map[string]any)
	if !ok {
		t.Fatalf("expected ExampleMock map, got %T", stub.ExampleMock)
	}
	if mockMap["courier_phone"] != "[REDACTED_PII]" || mockMap["route_secret"] != "[REDACTED_CONFIDENTIAL]" || mockMap["raw_token"] != "[REDACTED_OPAQUE]" {
		t.Fatalf("expected redacted sensitive mock fields, got %+v", mockMap)
	}

	rawJSON, err := json.Marshal(pkgStub)
	if err != nil {
		t.Fatalf("marshal stub failed: %v", err)
	}
	jsonStr := string(rawJSON)
	for _, forbidden := range []string{"/waybill/track", "connector", "sf_http", "paginate"} {
		if strings.Contains(jsonStr, forbidden) {
			t.Fatalf("zero-source stub leaked source token %q: %s", forbidden, jsonStr)
		}
	}

	// Digest must be idempotent when ExportedContractSHA256 is already set.
	if !strings.HasPrefix(pkgStub.ExportedContractSHA256, "sha256:") || len(pkgStub.ExportedContractSHA256) != 71 {
		t.Fatalf("unexpected digest format: %q", pkgStub.ExportedContractSHA256)
	}
	recomputed, err := ComputeContractStubDigest(pkgStub)
	if err != nil || recomputed != pkgStub.ExportedContractSHA256 {
		t.Fatalf("digest not idempotent: got %q want %q (err=%v)", recomputed, pkgStub.ExportedContractSHA256, err)
	}

	// Write flow with commit block MUST be rejected with E_SUBFLOW_WRITE_FORBIDDEN.
	writeCompiled, wDiags := CompileFlow("flows/cancel.flow", testSFCancelWriteFlow, CheckOptions{
		SourceLoader: MapSourceLoader{Files: map[string]string{
			"apis/sf.api": testSFLogisticsAPI,
		}},
	})
	if HasErrors(wDiags) || writeCompiled == nil {
		t.Fatalf("compile write flow failed: %v", wDiags)
	}
	if _, err := ExtractFlowContractStub(writeCompiled, "", ""); err == nil || !strings.Contains(err.Error(), CodeSubflowWriteForbidden) {
		t.Fatalf("expected %s error for write flow, got %v", CodeSubflowWriteForbidden, err)
	}
}

func TestCapabilityStub_CompileAndRunZeroSource(t *testing.T) {
	pkgStub := buildSFPackageStub(t)
	consumerFlow := `
import sf_track from "@sf-express/logistics/flow/track"

flow order_tracking {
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
	// Compile with NIL SourceLoader (zero source code for @sf-express/logistics!).
	compiled, diags := CompileFlow("flows/order_tracking.flow", consumerFlow, CheckOptions{
		ModuleConfig: &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{
				"@sf-express/logistics": pkgStub,
			},
		},
	})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("expected zero-source capability compile to pass, got diags: %v", diags)
	}

	plan := compiled.Plan()
	if plan.WorstCaseReadCalls != 3 {
		t.Fatalf("expected WorstCaseReadCalls=3 from stub, got %d", plan.WorstCaseReadCalls)
	}
	if len(plan.Subflows) != 1 {
		t.Fatalf("expected 1 subflow entry in plan, got %+v", plan.Subflows)
	}
	sf := plan.Subflows[0]
	if sf.Package != "@sf-express/logistics" || sf.ExportKey != "flow/track" || sf.Mode != "capability" || sf.WorstCaseReadCalls != 3 {
		t.Fatalf("unexpected capability plan subflow: %+v", sf)
	}

	// Fail closed when Runtime.Capabilities is nil.
	rtNil, err := NewRuntime(DefaultRuntimeConfig())
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	if _, err := rtNil.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"waybill_no": "SF123456"}}); err == nil || !strings.Contains(err.Error(), "CapabilityInvoker") {
		t.Fatalf("expected fail-closed CapabilityInvoker error, got %v", err)
	}

	// Execute with mock CapabilityInvoker.
	invoker := &stubCapabilityInvoker{
		fn: func(_ context.Context, pkg, exportKey string, inputs map[string]any) (any, error) {
			return map[string]any{
				"status":        "IN_TRANSIT",
				"eta":           "2026-06-01",
				"courier_phone": "13812345678",
				"route_secret":  "sec-xyz",
				"raw_token":     "tok-abc",
			}, nil
		},
	}
	cfg := DefaultRuntimeConfig()
	cfg.Capabilities = invoker
	rt, err := NewRuntime(cfg)
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: map[string]any{"waybill_no": "SF123456"}})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(invoker.calls) != 1 || invoker.calls[0].pkg != "@sf-express/logistics" || invoker.calls[0].exportKey != "flow/track" || invoker.calls[0].inputs["waybill_no"] != "SF123456" {
		t.Fatalf("unexpected invoker call: %+v", invoker.calls)
	}
	if res.Trace.Budget.ReadCalls != 3 {
		t.Fatalf("expected 3 read calls charged against budget, got %d", res.Trace.Budget.ReadCalls)
	}
	outMap := res.Output.Map
	if outMap["status"].Str != "IN_TRANSIT" || outMap["masked_phone"].Str != "138****5678" {
		t.Fatalf("unexpected flow output: %+v", outMap)
	}

	// DryRun also invokes CapabilityInvoker cleanly.
	dryRes, err := rt.DryRun(context.Background(), compiled, RunRequest{Inputs: map[string]any{"waybill_no": "SF123456"}})
	if err != nil || dryRes.Output.Map["status"].Str != "IN_TRANSIT" {
		t.Fatalf("DryRun failed: res=%+v err=%v", dryRes, err)
	}

	// Budget cap cannot be bypassed statically.
	tightPol := DefaultCheckPolicy()
	tightPol.MaxReadCalls = 2
	_, tightDiags := CompileFlow("flows/order_tracking.flow", consumerFlow, CheckOptions{
		ModuleConfig: &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{"@sf-express/logistics": pkgStub},
		},
		Policy: &tightPol,
	})
	if !hasDiagCode(tightDiags, CodeBudgetExceeded) {
		t.Fatalf("expected %s when stub worst_case_read_calls exceeds policy, got %v", CodeBudgetExceeded, tightDiags)
	}

	// Missing required parameter in `with` fails type check.
	missingArgFlow := `
import sf_track from "@sf-express/logistics/flow/track"

flow bad_args {
  use tr = sf_track { with {} }
  output { status: tr.status }
}
`
	if _, badDiags := CompileFlow("flows/bad_args.flow", missingArgFlow, CheckOptions{
		ModuleConfig: &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{"@sf-express/logistics": pkgStub},
		},
	}); !hasDiagCode(badDiags, CodeTypeMismatch) {
		t.Fatalf("expected %s for missing required capability input, got %v", CodeTypeMismatch, badDiags)
	}
}

func TestCapabilityStub_CrossPackTaintPropagation(t *testing.T) {
	pkgStub := buildSFPackageStub(t)
	opts := CheckOptions{
		ModuleConfig: &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{
				"@sf-express/logistics": pkgStub,
			},
		},
	}

	// 1. Unredacted @pii field MUST trigger E_SEC_TAINT_EXPOSED.
	leakyFlow := `
import sf_track from "@sf-express/logistics/flow/track"

flow leaky {
  inputs { waybill_no: string }
  use tr = sf_track { with { waybill_no: input.waybill_no } }
  output {
    status: tr.status
    courier_phone: tr.courier_phone
  }
}
`
	_, diags := CompileFlow("flows/leaky.flow", leakyFlow, opts)
	if !hasDiagCode(diags, CodeSecTaintExposed) {
		t.Fatalf("expected %s for unredacted @pii from capability stub, got %v", CodeSecTaintExposed, diags)
	}

	// 2. Masking with mask_phone clears taint and passes.
	maskedFlow := `
import sf_track from "@sf-express/logistics/flow/track"

flow masked {
  inputs { waybill_no: string }
  use tr = sf_track { with { waybill_no: input.waybill_no } }
  output {
    status: tr.status
    courier_phone: mask_phone(tr.courier_phone)
  }
}
`
	if _, diags := CompileFlow("flows/masked.flow", maskedFlow, opts); HasErrors(diags) {
		t.Fatalf("expected masked flow to compile cleanly, got %v", diags)
	}

	// 3. List-returning capability stub: unredacted fails, omit [courier_phone] passes!
	listPkg := CapabilityPackageStub{
		PackID:  "@sf-express/logistics",
		Version: "1.0.0",
		Exports: map[string]CapabilityExportStub{
			"flow/list_tracks": {
				Effect:     "read",
				OutputType: "list<TrackRow>",
				Output: map[string]StubFieldSpec{
					"status":        {Type: "string", Required: true},
					"courier_phone": {Type: "string", Required: true, Sensitivity: "pii"},
				},
				WorstCaseReadCalls: 2,
			},
		},
	}
	listOpts := CheckOptions{
		ModuleConfig: &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{"@sf-express/logistics": listPkg},
		},
	}
	leakyList := `
import sf_list from "@sf-express/logistics/flow/list_tracks"

flow leaky_list {
  use rows = sf_list {}
  output rows {}
}
`
	if _, diags := CompileFlow("flows/leaky_list.flow", leakyList, listOpts); !hasDiagCode(diags, CodeSecTaintExposed) {
		t.Fatalf("expected %s for unredacted list capability, got %v", CodeSecTaintExposed, diags)
	}
	omittedList := `
import sf_list from "@sf-express/logistics/flow/list_tracks"

flow omitted_list {
  use rows = sf_list {}
  output rows {
    omit [courier_phone]
  }
}
`
	if _, diags := CompileFlow("flows/omitted_list.flow", omittedList, listOpts); HasErrors(diags) {
		t.Fatalf("expected omit [courier_phone] to pass, got %v", diags)
	}
}

func TestCapabilityStub_NegativeGuards(t *testing.T) {
	pkgStub := buildSFPackageStub(t)
	modCfg := &ModuleConfig{
		Capabilities: map[string]CapabilityPackageStub{
			"@sf-express/logistics": pkgStub,
		},
	}

	t.Run("capability imported inside .fn is forbidden", func(t *testing.T) {
		fnSrc := `
import sf_track from "@sf-express/logistics/flow/track"
fn helper(x: int) -> int { x + 1 }
`
		flowSrc := `
import h from "fn/helper"
flow main {
  output { v: h.helper(1) }
}
`
		_, diags := CompileFlow("flows/main.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: map[string]string{"fns/helper.fn": fnSrc}},
			ModuleConfig: modCfg,
		})
		if !hasDiagCode(diags, CodeCapabilityInPureModule) {
			t.Fatalf("expected %s when .fn imports capability, got %v", CodeCapabilityInPureModule, diags)
		}
	})

	t.Run("capability imported inside .api is forbidden", func(t *testing.T) {
		apiSrc := `
import sf_track from "@sf-express/logistics/flow/track"
type Foo { id: string }
`
		flowSrc := `
import a from "api/bad"
flow main {
  output { ok: true }
}
`
		_, diags := CompileFlow("flows/main.flow", flowSrc, CheckOptions{
			SourceLoader: MapSourceLoader{Files: map[string]string{"apis/bad.api": apiSrc}},
			ModuleConfig: modCfg,
		})
		if !hasDiagCode(diags, CodeCapabilityInPureModule) {
			t.Fatalf("expected %s when .api imports capability, got %v", CodeCapabilityInPureModule, diags)
		}
	})

	t.Run("missing export key emits E_MODULE_NOT_EXPORTED", func(t *testing.T) {
		flowSrc := `
import sf_missing from "@sf-express/logistics/flow/does_not_exist"
flow main {
  output { ok: true }
}
`
		_, diags := CompileFlow("flows/main.flow", flowSrc, CheckOptions{ModuleConfig: modCfg})
		if !hasDiagCode(diags, CodeModuleNotExported) {
			t.Fatalf("expected %s, got %v", CodeModuleNotExported, diags)
		}
	})

	t.Run("write effect capability emits E_SUBFLOW_WRITE_FORBIDDEN", func(t *testing.T) {
		badCfg := &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{
				"@sf-express/logistics": {
					PackID: "@sf-express/logistics",
					Exports: map[string]CapabilityExportStub{
						"flow/mutate": {Effect: "write", WorstCaseReadCalls: 1},
					},
				},
			},
		}
		flowSrc := `
import m from "@sf-express/logistics/flow/mutate"
flow main {
  use x = m {}
  output { ok: true }
}
`
		_, diags := CompileFlow("flows/main.flow", flowSrc, CheckOptions{ModuleConfig: badCfg})
		if !hasDiagCode(diags, CodeSubflowWriteForbidden) {
			t.Fatalf("expected %s, got %v", CodeSubflowWriteForbidden, diags)
		}
	})

	t.Run("deprecated capability emits W_DEPRECATED warning", func(t *testing.T) {
		depStub := pkgStub.Exports["flow/track"]
		depStub.Deprecated = "use flow/track_v2 instead"
		depCfg := &ModuleConfig{
			Capabilities: map[string]CapabilityPackageStub{
				"@sf-express/logistics": {
					PackID:  "@sf-express/logistics",
					Exports: map[string]CapabilityExportStub{"flow/track": depStub},
				},
			},
		}
		flowSrc := `
import sf_track from "@sf-express/logistics/flow/track"
flow main {
  inputs { waybill_no: string }
  use tr = sf_track { with { waybill_no: input.waybill_no } }
  output { status: tr.status }
}
`
		_, diags := CompileFlow("flows/main.flow", flowSrc, CheckOptions{ModuleConfig: depCfg})
		if HasErrors(diags) {
			t.Fatalf("deprecated warning should not fail compile, got %v", diags)
		}
		if !hasDiagCode(diags, CodeWarnDeprecated) {
			t.Fatalf("expected %s warning, got %v", CodeWarnDeprecated, diags)
		}
	})
}

func TestCapabilityStub_IDEProtocolCompleteHoverDryRun(t *testing.T) {
	pkgStub := buildSFPackageStub(t)
	modCfg := &ModuleConfig{
		Capabilities: map[string]CapabilityPackageStub{
			"@sf-express/logistics": pkgStub,
		},
	}

	// 1. complete inside import "..." suggests @sf-express/logistics/flow/track
	compReq, _ := json.Marshal(map[string]any{
		"op":            "complete",
		"file_kind":     "flow",
		"flow_source":   "import sf from \"@sf",
		"line":          1,
		"col":           20,
		"module_config": modCfg,
	})
	var compResp struct {
		OK    bool                `json:"ok"`
		Items []IDECompletionItem `json:"items"`
	}
	if err := json.Unmarshal(HandleProtocolJSON(compReq), &compResp); err != nil || !compResp.OK {
		t.Fatalf("complete failed: %+v err=%v", compResp, err)
	}
	foundCap := false
	for _, it := range compResp.Items {
		if it.Label == "@sf-express/logistics/flow/track" {
			foundCap = true
			break
		}
	}
	if !foundCap {
		t.Fatalf("expected capability completion item, got %+v", compResp.Items)
	}

	// 2. hover shows capability signature, @pii sensitivity tag, and worst_case_read_calls
	hoverReq, _ := json.Marshal(map[string]any{
		"op":            "hover",
		"symbol":        "@sf-express/logistics/flow/track",
		"module_config": modCfg,
	})
	var hoverResp struct {
		OK     bool   `json:"ok"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Doc    string `json:"doc"`
	}
	if err := json.Unmarshal(HandleProtocolJSON(hoverReq), &hoverResp); err != nil || !hoverResp.OK {
		t.Fatalf("hover failed: %+v err=%v", hoverResp, err)
	}
	if !strings.Contains(hoverResp.Detail, "@pii") || !strings.Contains(hoverResp.Detail, "worst_case_read_calls: 3") {
		t.Fatalf("expected hover detail to contain @pii and worst_case_read_calls, got %q", hoverResp.Detail)
	}
	if !strings.Contains(hoverResp.Doc, "courier_phone=@pii") {
		t.Fatalf("expected hover doc to contain sensitivity tags, got %q", hoverResp.Doc)
	}

	// 3. dry_run_flow with explicit capability_mocks works 100% offline
	consumerFlow := `
import sf_track from "@sf-express/logistics/flow/track"

flow track_order {
  inputs { waybill_no: string }
  use tr = sf_track { with { waybill_no: input.waybill_no } }
  output {
    status: tr.status
    phone: mask_phone(tr.courier_phone)
  }
}
`
	dryReq, _ := json.Marshal(map[string]any{
		"op":            "dry_run_flow",
		"flow_name":     "flows/track_order.flow",
		"flow_source":   consumerFlow,
		"module_config": modCfg,
		"inputs":        map[string]any{"waybill_no": "SF999"},
		"capability_mocks": map[string]any{
			"@sf-express/logistics/flow/track": map[string]any{
				"status":        "DELIVERED",
				"courier_phone": "13987654321",
			},
		},
	})
	var dryResp struct {
		OK     bool           `json:"ok"`
		Error  string         `json:"error"`
		Output map[string]any `json:"output"`
		Steps  []DryRunStep   `json:"steps"`
	}
	if err := json.Unmarshal(HandleProtocolJSON(dryReq), &dryResp); err != nil || !dryResp.OK {
		t.Fatalf("dry_run_flow with capability_mocks failed: %+v err=%v", dryResp, err)
	}
	if dryResp.Output["status"] != "DELIVERED" || dryResp.Output["phone"] != "139****4321" {
		t.Fatalf("unexpected dry_run_flow output: %+v", dryResp.Output)
	}
	if len(dryResp.Steps) != 1 {
		t.Fatalf("expected 1 capability dry-run step, got %+v", dryResp.Steps)
	}
	st := dryResp.Steps[0]
	if st.Stage != 0 || st.CallID != "tr" || st.EndpointID != "@sf-express/logistics/flow/track" || st.Status != 200 || !st.MockHit || st.OutputPreview == "" {
		t.Fatalf("unexpected capability dry-run step: %+v", st)
	}

	// 4. dry_run_flow without capability_mocks falls back to stub.ExampleMock
	fallbackReq, _ := json.Marshal(map[string]any{
		"op":            "dry_run_flow",
		"flow_name":     "flows/track_order.flow",
		"flow_source":   consumerFlow,
		"module_config": modCfg,
		"inputs":        map[string]any{"waybill_no": "SF999"},
	})
	var fbResp struct {
		OK     bool           `json:"ok"`
		Error  string         `json:"error"`
		Output map[string]any `json:"output"`
		Steps  []DryRunStep   `json:"steps"`
	}
	if err := json.Unmarshal(HandleProtocolJSON(fallbackReq), &fbResp); err != nil || !fbResp.OK {
		t.Fatalf("dry_run_flow fallback to ExampleMock failed: %+v err=%v", fbResp, err)
	}
	if fbResp.Output["status"] != "sample_status" {
		t.Fatalf("expected ExampleMock status=sample_status, got %+v", fbResp.Output)
	}
	if len(fbResp.Steps) != 1 || !fbResp.Steps[0].MockHit || fbResp.Steps[0].EndpointID != "@sf-express/logistics/flow/track" {
		t.Fatalf("expected ExampleMock step with mock_hit=true, got %+v", fbResp.Steps)
	}
}
