package flowlang

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// ProtocolRequest is the language-neutral JSON dispatch envelope for WASM, FFI, and CLI bridges.
type ProtocolRequest struct {
	Version string          `json:"version"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// ProtocolResponse is the language-neutral JSON response envelope.
type ProtocolResponse struct {
	Version     string       `json:"version"`
	OK          bool         `json:"ok"`
	Result      any          `json:"result,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	Error       string       `json:"error,omitempty"`
	ErrorDetail *FlowError   `json:"error_detail,omitempty"`
}

type protoParseParams struct {
	Filename string `json:"filename"`
	Src      string `json:"src"`
}

type protoFlowParams struct {
	Filename     string            `json:"filename"`
	Src          string            `json:"src"`
	FlowSource   string            `json:"flow_source,omitempty"`
	Files        map[string]string `json:"files,omitempty"`
	APISources   map[string]string `json:"api_sources,omitempty"`
	FnSources    map[string]string `json:"fn_sources,omitempty"`
	FlowSources  map[string]string `json:"flow_sources,omitempty"`
	ModuleConfig *ModuleConfig     `json:"module_config,omitempty"`
	Policy       json.RawMessage   `json:"policy,omitempty"`
	ExternFuncs  []FuncManifest    `json:"extern_funcs,omitempty"`
}

type protoEvalParams struct {
	Filename    string            `json:"filename"`
	Src         string            `json:"src"`
	Env         map[string]string `json:"env,omitempty"`
	Expected    string            `json:"expected,omitempty"`
	Vars        map[string]any    `json:"vars,omitempty"`
	Policy      json.RawMessage   `json:"policy,omitempty"`
	ExternFuncs []FuncManifest    `json:"extern_funcs,omitempty"`
}

func decodeProtocolPolicy(raw json.RawMessage) (*CheckPolicy, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	pol := DefaultCheckPolicy()
	if err := json.Unmarshal(trimmed, &pol); err != nil {
		return nil, err
	}
	return &pol, nil
}

// HandleProtocolJSON processes a stateless cross-language JSON request (zero OS syscalls, WASM-ready).
func HandleProtocolJSON(reqJSON []byte) []byte {
	var probe struct {
		Op      string          `json:"op"`
		Version string          `json:"version"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(reqJSON, &probe); err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: "invalid protocol JSON: " + err.Error()})
	}
	if probe.Op != "" && probe.Method == "" {
		return handleIDEOpFlat(probe.Op, reqJSON)
	}
	if probe.Version != "" && probe.Version != "v1" {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: fmt.Sprintf("unsupported protocol version %q", probe.Version)})
	}
	switch probe.Method {
	case "parse_api":
		return handleProtoParseAPI(probe.Params)
	case "parse_flow":
		return handleProtoParseFlow(probe.Params)
	case "check", "check_flow":
		return handleProtoCheckOrPlan(probe.Params, false, false)
	case "plan":
		return handleProtoCheckOrPlan(probe.Params, true, false)
	case "compile_flow":
		return handleProtoCheckOrPlan(probe.Params, true, true)
	case "eval_expr":
		return handleProtoEvalExpr(probe.Params)
	case "format", "import_api", "complete", "hover", "dry_run_flow":
		return handleIDEOpEnvelope(probe.Method, probe.Params)
	default:
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: fmt.Sprintf("unknown protocol method %q", probe.Method)})
	}
}

func handleProtoParseAPI(raw json.RawMessage) []byte {
	var p protoParseParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	af, diags := ParseAPI(p.Filename, p.Src)
	return marshalProtoResp(ProtocolResponse{
		Version:     "v1",
		OK:          !HasErrors(diags),
		Result:      map[string]any{"connectors": len(af.Connectors), "types": len(af.Types), "endpoints": len(af.Endpoints)},
		Diagnostics: diags,
	})
}

func handleProtoParseFlow(raw json.RawMessage) []byte {
	var p protoParseParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	ff, diags := ParseFlow(p.Filename, p.Src)
	name := ""
	if ff != nil && ff.Flow != nil {
		name = ff.Flow.Name
	}
	return marshalProtoResp(ProtocolResponse{
		Version:     "v1",
		OK:          !HasErrors(diags),
		Result:      map[string]any{"flow_name": name, "imports": len(ff.Imports), "functions": len(ff.Functions)},
		Diagnostics: diags,
	})
}

func handleProtoCheckOrPlan(raw json.RawMessage, withPlan, withIR bool) []byte {
	var p protoFlowParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	pol, err := decodeProtocolPolicy(p.Policy)
	if err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	opts := CheckOptions{Policy: pol, ModuleConfig: p.ModuleConfig}
	if merged := mergeSourceMaps(p.Files, p.APISources, p.FnSources, p.FlowSources); len(merged) > 0 {
		opts.SourceLoader = MapSourceLoader{Files: merged}
	}
	if len(p.ExternFuncs) > 0 {
		reg, err := NewManifestOnlyRegistry(p.ExternFuncs)
		if err != nil {
			return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
		}
		opts.Builtins = reg
	}
	src := p.Src
	if src == "" {
		src = p.FlowSource
	}
	compiled, diags := CompileFlow(p.Filename, src, opts)
	if HasErrors(diags) || compiled == nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Diagnostics: diags})
	}
	res := map[string]any{"digest": compiled.Digest()}
	if withPlan {
		res["plan"] = compiled.Plan()
	}
	if withIR {
		irBytes, _ := compiled.MarshalJCS()
		res["ir"] = json.RawMessage(irBytes)
	}
	return marshalProtoResp(ProtocolResponse{Version: "v1", OK: true, Result: res, Diagnostics: diags})
}

func handleProtoEvalExpr(raw json.RawMessage) []byte {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var p protoEvalParams
	if err := dec.Decode(&p); err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	pol, err := decodeProtocolPolicy(p.Policy)
	if err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	env := make(StaticEnv, len(p.Env))
	for k, ts := range p.Env {
		env[k] = parseSimpleTypeName(ts)
	}
	var expected *Type
	if p.Expected != "" {
		expected = parseSimpleTypeName(p.Expected)
	}
	exprOpts := ExprCheckOptions{Policy: pol}
	if len(p.ExternFuncs) > 0 {
		reg, err := NewManifestOnlyRegistry(p.ExternFuncs)
		if err != nil {
			return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
		}
		exprOpts.Builtins = reg
	}
	ce, diags := CompileExpr(p.Filename, p.Src, env, expected, exprOpts)
	if HasErrors(diags) || ce == nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Diagnostics: diags})
	}
	rt, err := NewRuntime(RuntimeConfig{Builtins: exprOpts.Builtins})
	if err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	val, err := rt.EvalExpr(context.Background(), ce, p.Vars)
	if err != nil {
		return marshalProtoResp(ProtocolResponse{Version: "v1", OK: false, Error: err.Error()})
	}
	return marshalProtoResp(ProtocolResponse{
		Version:     "v1",
		OK:          true,
		Result:      map[string]any{"value": val.ToWireAny(), "type": ce.OutputType().String()},
		Diagnostics: diags,
	})
}

func parseSimpleTypeName(s string) *Type {
	p := newParser("<proto>", s)
	tr := p.parseTypeRef()
	t, _ := resolveTypeRef(tr, nil, DefaultAnnotations())
	return t
}

func marshalProtoResp(r ProtocolResponse) []byte {
	b, _ := json.Marshal(r)
	return b
}
