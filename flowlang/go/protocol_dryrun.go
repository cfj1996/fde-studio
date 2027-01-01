package flowlang

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// DryRunStep records one external call trace step produced by the "dry_run_flow" protocol op.
type DryRunStep struct {
	Stage         int    `json:"stage"`
	CallID        string `json:"call_id"`
	EndpointID    string `json:"endpoint_id"`
	Status        int    `json:"status"`
	DurationMS    int64  `json:"duration_ms"`
	MockHit       bool   `json:"mock_hit"`
	OutputPreview string `json:"output_preview"`
}

type dryRunMock struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
	Error  string          `json:"error,omitempty"`
}

type ideDryRunFlowReq struct {
	APISources      map[string]string     `json:"api_sources"`
	FnSources       map[string]string     `json:"fn_sources,omitempty"`
	FlowSources     map[string]string     `json:"flow_sources,omitempty"`
	ModuleConfig    *ModuleConfig         `json:"module_config,omitempty"`
	FlowName        string                `json:"flow_name"`
	FlowSource      string                `json:"flow_source"`
	Inputs          map[string]any        `json:"inputs"`
	Env             map[string]any        `json:"env"`
	Mocks           map[string]dryRunMock `json:"mocks"`
	CapabilityMocks map[string]any        `json:"capability_mocks,omitempty"`
	ExternFuncs     []FuncManifest        `json:"extern_funcs,omitempty"`
}

func handleIDEDryRunFlow(raw []byte) (map[string]any, []Diagnostic, string) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var req ideDryRunFlowReq
	if err := dec.Decode(&req); err != nil {
		return nil, nil, "invalid dry_run_flow request: " + err.Error()
	}
	flowName := strings.TrimSpace(req.FlowName)
	if flowName == "" {
		flowName = "flow.flow"
	}

	opts, preDiags, err := buildDryRunCheckOptions(flowName, req)
	if err != nil {
		return nil, preDiags, err.Error()
	}
	compiled, diags := CompileFlow(flowName, req.FlowSource, opts)
	diags = append(preDiags, diags...)
	if HasErrors(diags) || compiled == nil {
		return map[string]any{"steps": []DryRunStep{}}, diags, "flow compilation failed"
	}

	transport := newDryRunMockTransport(compiled.Plan(), req.Mocks, req.CapabilityMocks, req.ModuleConfig)
	rt, err := NewRuntime(RuntimeConfig{
		Transport:    transport,
		Capabilities: transport,
		CommitGate:   dryRunAllowCommitGate{},
		Builtins:     opts.Builtins,
	})
	if err != nil {
		return map[string]any{"plan": compiled.Plan(), "steps": []DryRunStep{}}, diags, err.Error()
	}

	meta := map[string]any{}
	if len(req.Env) > 0 {
		meta["env"] = req.Env
	}
	res, runErr := rt.Run(context.Background(), compiled, RunRequest{
		Inputs: req.Inputs,
		Meta:   meta,
	})
	steps := transport.Steps()
	if runErr != nil {
		return map[string]any{
			"plan":  compiled.Plan(),
			"steps": steps,
		}, diags, runErr.Error()
	}
	if res.Status == StatusBlocked {
		return map[string]any{
			"plan":            compiled.Plan(),
			"steps":           steps,
			"rule_violations": res.RuleViolations,
		}, diags, "flow blocked by rules"
	}
	return map[string]any{
		"output": res.Output.ToWireAny(),
		"plan":   compiled.Plan(),
		"steps":  steps,
	}, diags, ""
}

func buildDryRunCheckOptions(flowName string, req ideDryRunFlowReq) (CheckOptions, []Diagnostic, error) {
	opts := CheckOptions{ModuleConfig: req.ModuleConfig}
	if len(req.ExternFuncs) > 0 {
		reg, err := NewManifestOnlyRegistry(req.ExternFuncs)
		if err != nil {
			return opts, nil, err
		}
		opts.Builtins = reg
	}
	merged := mergeSourceMaps(req.APISources, req.FnSources, req.FlowSources)
	if len(merged) == 0 {
		return opts, nil, nil
	}
	opts.SourceLoader = MapSourceLoader{Files: merged}

	ff, _ := ParseFlow(flowName, req.FlowSource)
	if ff != nil && len(ff.Imports) == 0 && len(req.APISources) > 0 {
		keys := make([]string, 0, len(req.APISources))
		for k := range req.APISources {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var apiFiles []*APIFile
		var diags []Diagnostic
		for _, k := range keys {
			af, pDiags := ParseAPIFile(k, req.APISources[k])
			diags = append(diags, pDiags...)
			if af != nil {
				apiFiles = append(apiFiles, af)
			}
		}
		cat, cDiags := BuildCatalog(apiFiles...)
		diags = append(diags, cDiags...)
		opts.Catalog = cat
		return opts, diags, nil
	}
	return opts, nil, nil
}

type dryRunAllowCommitGate struct{}

func (dryRunAllowCommitGate) AuthorizeCommit(_ context.Context, _ CommitGateRequest) error {
	return nil
}

type planCallLoc struct {
	stage  int
	callID string
}

type dryRunMockTransport struct {
	mu       sync.Mutex
	mocks    map[string]dryRunMock
	capMocks map[string]any
	capStubs map[string]CapabilityExportStub
	callLocs map[string][]planCallLoc
	callIdx  map[string]int
	steps    []DryRunStep
}

func newDryRunMockTransport(plan *ExecutionPlan, mocks map[string]dryRunMock, capMocks map[string]any, modCfg *ModuleConfig) *dryRunMockTransport {
	locs := make(map[string][]planCallLoc)
	if plan != nil {
		for stIdx, stage := range plan.Stages {
			for _, call := range stage {
				locs[call.EndpointID] = append(locs[call.EndpointID], planCallLoc{
					stage:  stIdx,
					callID: call.NodeID,
				})
			}
		}
	}
	capStubs := make(map[string]CapabilityExportStub)
	if modCfg != nil {
		for pkgName, capPkg := range modCfg.Capabilities {
			for ek, stub := range capPkg.Exports {
				capStubs[pkgName+"/"+ek] = stub
			}
		}
	}
	return &dryRunMockTransport{
		mocks:    mocks,
		capMocks: capMocks,
		capStubs: capStubs,
		callLocs: locs,
		callIdx:  make(map[string]int),
		steps:    make([]DryRunStep, 0),
	}
}

func (t *dryRunMockTransport) nextCallLoc(epID string) (int, string) {
	list := t.callLocs[epID]
	if len(list) == 0 {
		return 0, epID
	}
	idx := t.callIdx[epID]
	t.callIdx[epID] = idx + 1
	if idx >= len(list) {
		idx = len(list) - 1
	}
	return list[idx].stage, list[idx].callID
}

func (t *dryRunMockTransport) Invoke(ctx context.Context, req TransportRequest) (*TransportResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := time.Now()
	epID := ""
	var outType *Type
	if req.Endpoint != nil {
		epID = req.Endpoint.ID
		outType = req.Endpoint.Output
	}

	t.mu.Lock()
	stage, callID := t.nextCallLoc(epID)
	mock, hit := t.mocks[epID]
	t.mu.Unlock()

	if hit {
		status := mock.Status
		if status == 0 {
			status = 200
		}
		if mock.Error != "" || status >= 400 {
			errMsg := mock.Error
			if errMsg == "" {
				errMsg = fmt.Sprintf("mock HTTP %d", status)
			}
			t.recordStep(DryRunStep{
				Stage:         stage,
				CallID:        callID,
				EndpointID:    epID,
				Status:        status,
				DurationMS:    time.Since(start).Milliseconds(),
				MockHit:       true,
				OutputPreview: truncatePreview(errMsg, 200),
			})
			return nil, HTTPStatusError(status, errMsg)
		}
		val := NullValue()
		if trimmed := bytes.TrimSpace(mock.Body); len(trimmed) > 0 {
			decoded, err := DecodeJSONValue(trimmed)
			if err != nil {
				return nil, fmt.Errorf("flowlang: invalid mock body for %q: %w", epID, err)
			}
			val = decoded
		}
		t.recordStep(DryRunStep{
			Stage:         stage,
			CallID:        callID,
			EndpointID:    epID,
			Status:        status,
			DurationMS:    time.Since(start).Milliseconds(),
			MockHit:       true,
			OutputPreview: previewValue(val),
		})
		return &TransportResponse{Data: val}, nil
	}

	val := defaultValueForType(outType, 0)
	t.recordStep(DryRunStep{
		Stage:         stage,
		CallID:        callID,
		EndpointID:    epID,
		Status:        200,
		DurationMS:    time.Since(start).Milliseconds(),
		MockHit:       false,
		OutputPreview: previewValue(val),
	})
	return &TransportResponse{Data: val}, nil
}

func (t *dryRunMockTransport) InvokeCapability(ctx context.Context, pkg, exportKey string, _ map[string]any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := time.Now()
	fullRef := pkg + "/" + exportKey

	t.mu.Lock()
	stage, callID := t.nextCallLoc(fullRef)
	rawMock, hit := t.capMocks[fullRef]
	stub, hasStub := t.capStubs[fullRef]
	t.mu.Unlock()

	var result any
	mockHit := hit
	if hit {
		result = rawMock
	} else if hasStub && stub.ExampleMock != nil {
		result = stub.ExampleMock
		mockHit = true
	} else if hasStub {
		result = defaultValueForType(stubOutputToType(stub), 0).ToWireAny()
	}

	preview := ""
	if val, err := FromGo(result); err == nil {
		preview = previewValue(val)
	}
	t.recordStep(DryRunStep{
		Stage:         stage,
		CallID:        callID,
		EndpointID:    fullRef,
		Status:        200,
		DurationMS:    time.Since(start).Milliseconds(),
		MockHit:       mockHit,
		OutputPreview: preview,
	})
	return result, nil
}

func (t *dryRunMockTransport) recordStep(st DryRunStep) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.steps = append(t.steps, st)
}

func (t *dryRunMockTransport) Steps() []DryRunStep {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]DryRunStep, len(t.steps))
	copy(out, t.steps)
	return out
}

func defaultValueForType(t *Type, depth int) Value {
	if t == nil || depth > 4 || t.Nullable {
		return NullValue()
	}
	switch t.Kind {
	case KindString:
		return StringValue("")
	case KindInt:
		return IntValue(0)
	case KindDecimal:
		return DecimalValue(DecimalFromInt(0))
	case KindBool:
		return BoolValue(false)
	case KindList:
		return ListValue([]Value{})
	case KindMap:
		return MapValue(map[string]Value{})
	case KindObject:
		m := make(map[string]Value, len(t.Fields))
		for k, f := range t.Fields {
			if f.Optional {
				m[k] = NullValue()
			} else {
				m[k] = defaultValueForType(f.Type, depth+1)
			}
		}
		return MapValue(m)
	default:
		return NullValue()
	}
}

func previewValue(v Value) string {
	b, err := v.MarshalWireJSON()
	if err != nil {
		return ""
	}
	return truncatePreview(string(b), 256)
}

func truncatePreview(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
