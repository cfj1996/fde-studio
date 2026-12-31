package flowlang

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type conformanceFixture struct {
	ID                 string                     `json:"id"`
	Kind               string                     `json:"kind"`
	Description        string                     `json:"description"`
	Method             string                     `json:"method"`
	Filename           string                     `json:"filename"`
	Src                string                     `json:"src"`
	Files              map[string]string          `json:"files"`
	ExpectOK           bool                       `json:"expect_ok"`
	ExpectDiagCodes    []string                   `json:"expect_diag_codes"`
	ExpectFirstErrSpan *conformanceSpanExpect     `json:"expect_first_error_span"`
	Cases              []conformanceCase          `json:"cases"`
	Inputs             map[string]any             `json:"inputs"`
	TransportResponses map[string]json.RawMessage `json:"transport_responses"`
	ExpectOutput       json.RawMessage            `json:"expect_output"`
	WriteEndpointID    string                     `json:"write_endpoint_id"`
	WriteCases         []conformanceWriteCase     `json:"write_cases"`
}

type conformanceWriteCase struct {
	Name                  string                     `json:"name"`
	Mode                  string                     `json:"mode"` // "run" | "dry_run"
	Gate                  string                     `json:"gate"` // "none" | "deny" | "allow"
	Inputs                map[string]any             `json:"inputs"`
	TransportResponses    map[string]json.RawMessage `json:"transport_responses"`
	ExpectViolations      int                        `json:"expect_violations"`
	ExpectPlannedEndpoint string                     `json:"expect_planned_endpoint"`
	ExpectError           bool                       `json:"expect_error"`
	ExpectWriteCalls      int                        `json:"expect_write_calls"`
	ExpectOutput          json.RawMessage            `json:"expect_output"`
}

type conformanceSpanExpect struct {
	Line     int `json:"line"`
	Col      int `json:"col"`
	UTF16Col int `json:"utf16_col"`
}

type conformanceCase struct {
	Name                string            `json:"name"`
	Filename            string            `json:"filename"`
	Src                 string            `json:"src"`
	Env                 map[string]string `json:"env"`
	Expected            string            `json:"expected"`
	Vars                map[string]any    `json:"vars"`
	Policy              json.RawMessage   `json:"policy"`
	ExpectOK            bool              `json:"expect_ok"`
	ExpectDiagCodes     []string          `json:"expect_diag_codes"`
	ExpectWorstReads    int               `json:"expect_worst_read_calls"`
	DigestGroup         string            `json:"digest_group"`
	ExpectWireValue     json.RawMessage   `json:"expect_wire_value"`
}

func TestSpecSchemasAreValidJSON(t *testing.T) {
	schemas := []string{"ir.schema.json", "plan.schema.json", "protocol.schema.json"}
	for _, name := range schemas {
		raw, err := os.ReadFile(filepath.Join("..", "spec", name))
		if err != nil {
			t.Fatalf("read schema %s: %v", name, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("invalid JSON in schema %s: %v", name, err)
		}
		if doc["$schema"] == nil {
			t.Fatalf("schema %s missing $schema header", name)
		}
	}
}

func TestCrossLanguageConformanceSuite(t *testing.T) {
	root := filepath.Join("..", "spec", "conformance")
	var fixturePaths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
			fixturePaths = append(fixturePaths, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk conformance dir: %v", err)
	}
	if len(fixturePaths) < 6 {
		t.Fatalf("expected at least 6 conformance fixtures, found %d", len(fixturePaths))
	}

	for _, path := range fixturePaths {
		path := path
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read fixture %s: %v", path, err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var fx conformanceFixture
		if err := dec.Decode(&fx); err != nil {
			t.Fatalf("decode fixture %s: %v", path, err)
		}
		t.Run(fx.ID, func(t *testing.T) {
			switch fx.Kind {
			case "syntax":
				runSyntaxConformance(t, fx)
			case "check":
				runCheckConformance(t, fx)
			case "eval_expr":
				runEvalExprConformance(t, fx)
			case "runtime_flow":
				runRuntimeFlowConformance(t, fx)
			case "runtime_write_flow":
				runRuntimeWriteFlowConformance(t, fx)
			default:
				t.Fatalf("unknown conformance fixture kind %q", fx.Kind)
			}
		})
	}
}

func runSyntaxConformance(t *testing.T, fx conformanceFixture) {
	t.Helper()
	reqBytes, _ := json.Marshal(map[string]any{
		"version": "v1",
		"method":  fx.Method,
		"params":  map[string]any{"filename": fx.Filename, "src": fx.Src},
	})
	var resp ProtocolResponse
	if err := json.Unmarshal(HandleProtocolJSON(reqBytes), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.OK != fx.ExpectOK {
		t.Fatalf("expected ok=%v, got ok=%v (diags=%v)", fx.ExpectOK, resp.OK, resp.Diagnostics)
	}
	for _, code := range fx.ExpectDiagCodes {
		if !hasDiagCode(resp.Diagnostics, code) {
			t.Fatalf("expected diagnostic %s, got %v", code, resp.Diagnostics)
		}
	}
	if fx.ExpectFirstErrSpan != nil {
		if len(resp.Diagnostics) == 0 {
			t.Fatal("expected at least one diagnostic for span check")
		}
		sp := resp.Diagnostics[0].Span
		if sp.Line != fx.ExpectFirstErrSpan.Line || sp.Col != fx.ExpectFirstErrSpan.Col || sp.UTF16Col != fx.ExpectFirstErrSpan.UTF16Col {
			t.Fatalf("span mismatch: got line=%d col=%d utf16_col=%d, want line=%d col=%d utf16_col=%d (diag=%v)",
				sp.Line, sp.Col, sp.UTF16Col, fx.ExpectFirstErrSpan.Line, fx.ExpectFirstErrSpan.Col, fx.ExpectFirstErrSpan.UTF16Col, resp.Diagnostics[0])
		}
	}
}

func runCheckConformance(t *testing.T, fx conformanceFixture) {
	t.Helper()
	digestGroups := make(map[string]string)
	for _, tc := range fx.Cases {
		tc := tc
		t.Run(tc.Name, func(t *testing.T) {
			params := map[string]any{
				"filename": tc.Filename,
				"src":      tc.Src,
				"files":    fx.Files,
			}
			if len(tc.Policy) > 0 {
				params["policy"] = tc.Policy
			}
			reqBytes, _ := json.Marshal(map[string]any{"version": "v1", "method": "compile_flow", "params": params})
			var resp ProtocolResponse
			if err := json.Unmarshal(HandleProtocolJSON(reqBytes), &resp); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			if resp.OK != tc.ExpectOK {
				t.Fatalf("expected ok=%v, got ok=%v (diags=%v, err=%s)", tc.ExpectOK, resp.OK, resp.Diagnostics, resp.Error)
			}
			for _, code := range tc.ExpectDiagCodes {
				if !hasDiagCode(resp.Diagnostics, code) {
					t.Fatalf("expected diagnostic %s, got %v", code, resp.Diagnostics)
				}
			}
			if !tc.ExpectOK {
				return
			}
			resMap, _ := resp.Result.(map[string]any)
			digest, _ := resMap["digest"].(string)
			if !strings.HasPrefix(digest, "sha256:") {
				t.Fatalf("expected sha256: digest, got %q", digest)
			}
			if tc.DigestGroup != "" {
				if prev, exists := digestGroups[tc.DigestGroup]; exists && prev != digest {
					t.Fatalf("digest group %q mismatch: %s vs %s", tc.DigestGroup, prev, digest)
				}
				digestGroups[tc.DigestGroup] = digest
			}
			if tc.ExpectWorstReads > 0 {
				planMap, _ := resMap["plan"].(map[string]any)
				gotReads := int(planMap["worst_case_read_calls"].(float64))
				if gotReads != tc.ExpectWorstReads {
					t.Fatalf("worst_case_read_calls = %d, want %d", gotReads, tc.ExpectWorstReads)
				}
			}
		})
	}
}

func runEvalExprConformance(t *testing.T, fx conformanceFixture) {
	t.Helper()
	for _, tc := range fx.Cases {
		tc := tc
		t.Run(tc.Name, func(t *testing.T) {
			params := map[string]any{
				"filename": tc.Name + ".expr",
				"src":      tc.Src,
				"env":      tc.Env,
				"expected": tc.Expected,
				"vars":     tc.Vars,
			}
			if len(tc.Policy) > 0 {
				params["policy"] = tc.Policy
			}
			reqBytes, _ := json.Marshal(map[string]any{"version": "v1", "method": "eval_expr", "params": params})
			rawResp := HandleProtocolJSON(reqBytes)
			dec := json.NewDecoder(bytes.NewReader(rawResp))
			dec.UseNumber()
			var resp struct {
				OK     bool           `json:"ok"`
				Result map[string]any `json:"result"`
				Error  string         `json:"error"`
			}
			if err := dec.Decode(&resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if !resp.OK {
				t.Fatalf("eval_expr failed: %s (raw=%s)", resp.Error, string(rawResp))
			}
			gotBytes, _ := json.Marshal(resp.Result["value"])
			gotJCS, err := canonicalizeJCS(gotBytes)
			if err != nil {
				t.Fatalf("canonicalize got: %v", err)
			}
			wantJCS, err := canonicalizeJCS(tc.ExpectWireValue)
			if err != nil {
				t.Fatalf("canonicalize want: %v", err)
			}
			if string(gotJCS) != string(wantJCS) {
				t.Fatalf("wire value mismatch: got %s, want %s", string(gotJCS), string(wantJCS))
			}
		})
	}
}

func runRuntimeFlowConformance(t *testing.T, fx conformanceFixture) {
	t.Helper()
	compiled, diags := CompileFlow(fx.Filename, fx.Src, CheckOptions{
		SourceLoader: MapSourceLoader{Files: fx.Files},
	})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile failed: %v", diags)
	}
	handlers := make(map[string]func(context.Context, TransportRequest) (*TransportResponse, error), len(fx.TransportResponses))
	for epID, rawResp := range fx.TransportResponses {
		val, err := DecodeJSONValue(rawResp)
		if err != nil {
			t.Fatalf("decode mock transport %s: %v", epID, err)
		}
		vCopy := val
		handlers[epID] = func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
			return &TransportResponse{Data: vCopy}, nil
		}
	}
	rt, err := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{Handlers: handlers}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: fx.Inputs})
	if err != nil {
		t.Fatalf("runtime Run failed: %v", err)
	}
	gotWire, err := res.Output.MarshalWireJSON()
	if err != nil {
		t.Fatal(err)
	}
	gotJCS, err := canonicalizeJCS(gotWire)
	if err != nil {
		t.Fatal(err)
	}
	wantJCS, err := canonicalizeJCS(fx.ExpectOutput)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJCS) != string(wantJCS) {
		t.Fatalf("runtime output mismatch:\n got: %s\nwant: %s", string(gotJCS), string(wantJCS))
	}
}

func runRuntimeWriteFlowConformance(t *testing.T, fx conformanceFixture) {
	t.Helper()
	compiled, diags := CompileFlow(fx.Filename, fx.Src, CheckOptions{
		SourceLoader: MapSourceLoader{Files: fx.Files},
	})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile failed: %v", diags)
	}
	for _, tc := range fx.WriteCases {
		tc := tc
		t.Run(tc.Name, func(t *testing.T) {
			writeCalls := 0
			handlers := make(map[string]func(context.Context, TransportRequest) (*TransportResponse, error), len(tc.TransportResponses))
			for epID, rawResp := range tc.TransportResponses {
				val, err := DecodeJSONValue(rawResp)
				if err != nil {
					t.Fatalf("decode mock transport %s: %v", epID, err)
				}
				epKey, vCopy := epID, val
				handlers[epKey] = func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
					if epKey == fx.WriteEndpointID {
						writeCalls++
					}
					return &TransportResponse{Data: vCopy}, nil
				}
			}
			var gate CommitGate
			switch tc.Gate {
			case "allow":
				gate = &stubCommitGate{}
			case "deny":
				gate = &stubCommitGate{err: context.Canceled}
			}
			rt, err := NewRuntime(RuntimeConfig{Transport: &MemoryTransport{Handlers: handlers}, CommitGate: gate})
			if err != nil {
				t.Fatal(err)
			}
			if tc.Mode == "dry_run" {
				dr, err := rt.DryRun(context.Background(), compiled, RunRequest{Inputs: tc.Inputs})
				if err != nil {
					t.Fatalf("DryRun failed: %v", err)
				}
				if tc.ExpectPlannedEndpoint != "" && (dr.PlannedCommit == nil || dr.PlannedCommit.EndpointID != tc.ExpectPlannedEndpoint) {
					t.Fatalf("expected PlannedCommit %q, got %+v", tc.ExpectPlannedEndpoint, dr.PlannedCommit)
				}
			} else {
				res, err := rt.Run(context.Background(), compiled, RunRequest{Inputs: tc.Inputs})
				if tc.ExpectError {
					if err == nil {
						t.Fatal("expected Run error, got nil")
					}
				} else {
					if err != nil {
						t.Fatalf("Run failed: %v", err)
					}
					if len(res.RuleViolations) != tc.ExpectViolations {
						t.Fatalf("violations = %d, want %d", len(res.RuleViolations), tc.ExpectViolations)
					}
					if len(tc.ExpectOutput) > 0 {
						gotWire, _ := res.Output.MarshalWireJSON()
						gotJCS, _ := canonicalizeJCS(gotWire)
						wantJCS, _ := canonicalizeJCS(tc.ExpectOutput)
						if string(gotJCS) != string(wantJCS) {
							t.Fatalf("output mismatch: got %s, want %s", string(gotJCS), string(wantJCS))
						}
					}
				}
			}
			if writeCalls != tc.ExpectWriteCalls {
				t.Fatalf("write calls = %d, want %d", writeCalls, tc.ExpectWriteCalls)
			}
		})
	}
}
