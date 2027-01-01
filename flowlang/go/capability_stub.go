package flowlang

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// StubFieldSpec describes one input or output field in a zero-source capability contract stub.
type StubFieldSpec struct {
	Type        string                   `json:"type"`
	Required    bool                     `json:"required,omitempty"`
	Sensitivity string                   `json:"sensitivity,omitempty"` // "" | "pii" | "confidential" | "opaque"
	Fields      map[string]StubFieldSpec `json:"fields,omitempty"`
	Elem        *StubFieldSpec           `json:"elem,omitempty"`
}

// CapabilityExportStub is a pure type-declaration contract for one exported read-only capability flow.
type CapabilityExportStub struct {
	Effect             string                   `json:"effect"`
	Inputs             map[string]StubFieldSpec `json:"inputs,omitempty"`
	Output             map[string]StubFieldSpec `json:"output,omitempty"`
	OutputType         string                   `json:"output_type,omitempty"`
	WorstCaseReadCalls int                      `json:"worst_case_read_calls"`
	Deprecated         string                   `json:"deprecated,omitempty"`
	Summary            string                   `json:"summary,omitempty"`
	ExampleMock        any                      `json:"example_mock,omitempty"`
}

// CapabilityPackageStub holds zero-source exported capability contracts for a remote or installed pack.
type CapabilityPackageStub struct {
	PackID                 string                          `json:"pack_id"`
	Version                string                          `json:"version,omitempty"`
	BundleSHA256           string                          `json:"bundle_sha256,omitempty"`
	ExportedContractSHA256 string                          `json:"exported_contract_sha256,omitempty"`
	Exports                map[string]CapabilityExportStub `json:"exports"`
}

type compiledCapability struct {
	Package            string
	ExportKey          string
	Stub               CapabilityExportStub
	ContractSHA256     string
	WorstCaseReadCalls int
}

// ExtractFlowContractStub extracts a zero-source CapabilityExportStub from a read-only CompiledFlow.
// Any flow containing a commit block is rejected with E_SUBFLOW_WRITE_FORBIDDEN.
func ExtractFlowContractStub(cf *CompiledFlow, summary, deprecated string) (CapabilityExportStub, error) {
	if cf == nil || cf.file == nil || cf.file.Flow == nil {
		return CapabilityExportStub{}, errors.New("flowlang: nil compiled flow")
	}
	fl := cf.file.Flow
	if fl.Commit != nil || (cf.plan != nil && cf.plan.HasCommit) {
		return CapabilityExportStub{}, fmt.Errorf("%s: flow %q contains a commit block; write flows cannot be exported as capabilities", CodeSubflowWriteForbidden, fl.Name)
	}
	outFields, outTypeStr := extractStubOutput(cf.outputType)
	worst := 0
	if cf.plan != nil && cf.plan.WorstCaseReadCalls > 0 {
		worst = cf.plan.WorstCaseReadCalls
	}
	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = strings.TrimSpace(fl.Doc)
	}
	return CapabilityExportStub{
		Effect:             string(EffectRead),
		Inputs:             extractStubFields(cf.inputType, true),
		Output:             outFields,
		OutputType:         outTypeStr,
		WorstCaseReadCalls: worst,
		Deprecated:         strings.TrimSpace(deprecated),
		Summary:            sum,
		ExampleMock:        synthesizeRedactedMock(cf.outputType, "", 0),
	}, nil
}

// ComputeContractStubDigest computes the canonical RFC 8785 JCS SHA-256 digest ("sha256:<hex>")
// of stub, ignoring any pre-populated ExportedContractSHA256 field for idempotent verification.
func ComputeContractStubDigest(stub CapabilityPackageStub) (string, error) {
	stub.ExportedContractSHA256 = ""
	return hashCanonicalJSON(stub)
}

func computeExportStubDigest(pkgName, exportKey string, stub CapabilityExportStub) string {
	d, err := hashCanonicalJSON(struct {
		Package   string               `json:"package"`
		ExportKey string               `json:"export_key"`
		Stub      CapabilityExportStub `json:"stub"`
	}{Package: pkgName, ExportKey: exportKey, Stub: stub})
	if err != nil {
		return ""
	}
	return d
}

func hashCanonicalJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("flowlang: marshal capability stub: %w", err)
	}
	jcs, err := CanonicalizeJCS(raw)
	if err != nil {
		return "", fmt.Errorf("flowlang: canonicalize capability stub: %w", err)
	}
	sum := sha256.Sum256(jcs)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func extractStubFields(obj *ObjectType, isInput bool) map[string]StubFieldSpec {
	if obj == nil || len(obj.Fields) == 0 {
		return nil
	}
	out := make(map[string]StubFieldSpec, len(obj.Fields))
	for k, f := range obj.Fields {
		req := !f.Optional && !f.HasDefault
		if !isInput {
			req = !f.Optional && (f.Type == nil || !f.Type.Nullable)
		}
		out[k] = typeToStubFieldSpec(f.Type, req, f.Sensitivity, f.Opaque, 0)
	}
	return out
}

func extractStubOutput(outType *Type) (map[string]StubFieldSpec, string) {
	if outType == nil {
		return nil, "any"
	}
	if outType.Kind == KindObject && len(outType.Fields) > 0 {
		return extractStubFields(outType, false), outType.String()
	}
	if outType.Kind == KindList && outType.Elem != nil && outType.Elem.Kind == KindObject && len(outType.Elem.Fields) > 0 {
		return extractStubFields(outType.Elem, false), outType.String()
	}
	return nil, outType.String()
}

func typeToStubFieldSpec(t *Type, required bool, fieldSens Sensitivity, fieldOpaque bool, depth int) StubFieldSpec {
	if t == nil {
		t = AnyType()
	}
	spec := StubFieldSpec{
		Type:        t.String(),
		Required:    required,
		Sensitivity: sensitivityToStubString(MaxSensitivity(fieldSens, t.Sensitivity), fieldOpaque || t.Opaque),
	}
	if depth >= 6 {
		return spec
	}
	if t.Kind == KindObject && len(t.Fields) > 0 {
		spec.Fields = make(map[string]StubFieldSpec, len(t.Fields))
		for k, f := range t.Fields {
			req := !f.Optional && (f.Type == nil || !f.Type.Nullable)
			spec.Fields[k] = typeToStubFieldSpec(f.Type, req, f.Sensitivity, f.Opaque, depth+1)
		}
	} else if (t.Kind == KindList || t.Kind == KindMap) && t.Elem != nil {
		elemSpec := typeToStubFieldSpec(t.Elem, !t.Elem.Nullable, t.Elem.Sensitivity, t.Elem.Opaque, depth+1)
		if elemSpec.Sensitivity != "" || len(elemSpec.Fields) > 0 || elemSpec.Elem != nil {
			spec.Elem = &elemSpec
		}
	}
	return spec
}

func sensitivityToStubString(sens Sensitivity, opaque bool) string {
	switch sens {
	case SensPII:
		return "pii"
	case SensConfidential:
		return "confidential"
	}
	if opaque {
		return "opaque"
	}
	return ""
}

func synthesizeRedactedMock(t *Type, fieldName string, depth int) any {
	if t == nil || depth > 5 {
		return nil
	}
	if red, ok := redactedMockForSensitivity(t.Sensitivity, t.Opaque); ok && t.Kind != KindObject && t.Kind != KindList {
		return red
	}
	switch t.Kind {
	case KindString:
		if fieldName != "" {
			return "sample_" + fieldName
		}
		return "sample"
	case KindInt:
		return int64(1)
	case KindDecimal:
		return json.Number("1.00")
	case KindBool:
		return true
	case KindList:
		if t.Elem == nil || depth >= 4 {
			return []any{}
		}
		return []any{synthesizeRedactedMock(t.Elem, fieldName, depth+1)}
	case KindMap:
		return map[string]any{}
	case KindObject:
		keys := make([]string, 0, len(t.Fields))
		for k := range t.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(keys))
		for _, k := range keys {
			f := t.Fields[k]
			sens := MaxSensitivity(f.Sensitivity, f.Type.Sensitivity)
			opaque := f.Opaque || (f.Type != nil && f.Type.Opaque)
			if red, ok := redactedMockForSensitivity(sens, opaque); ok && (f.Type == nil || (f.Type.Kind != KindObject && f.Type.Kind != KindList)) {
				out[k] = red
			} else {
				out[k] = synthesizeRedactedMock(f.Type, k, depth+1)
			}
		}
		return out
	default:
		return nil
	}
}

func redactedMockForSensitivity(sens Sensitivity, opaque bool) (string, bool) {
	switch sens {
	case SensPII:
		return "[REDACTED_PII]", true
	case SensConfidential:
		return "[REDACTED_CONFIDENTIAL]", true
	}
	if opaque {
		return "[REDACTED_OPAQUE]", true
	}
	return "", false
}

func (st *moduleLoaderState) loadCapabilitySubflow(res *ResolvedImport, span Span) *loadedSubflow {
	if res == nil || res.CapabilityStub == nil {
		return nil
	}
	stub := *res.CapabilityStub
	if eff := strings.ToLower(strings.TrimSpace(stub.Effect)); eff != "" && eff != string(EffectRead) {
		st.diags = append(st.diags, newErrorDiag(
			CodeSubflowWriteForbidden, span,
			fmt.Sprintf("capability %q declares forbidden effect %q (only read-only capabilities may be imported)", res.RawPath, stub.Effect),
			"capabilities must be read-only without commit blocks",
		))
		return nil
	}
	return &loadedSubflow{
		path:          res.ResolvedPath,
		isCapability:  true,
		pkgName:       res.PackageName,
		exportKey:     res.ExportKey,
		capPkg:        res.CapabilityPkg,
		capStub:       &stub,
		capInputType:  stubInputsToObjectType(res.ResolvedPath+".Input", stub.Inputs),
		capOutputType: stubOutputToType(stub),
		deprecated:    res.Deprecated,
	}
}

func stubInputsToObjectType(name string, inputs map[string]StubFieldSpec) *ObjectType {
	fields := make(map[string]FieldSpec, len(inputs))
	for k, spec := range inputs {
		ft, sens, opaque := stubFieldToType(spec, 0)
		if !spec.Required && !ft.Nullable {
			ft = ft.AsNullable()
		}
		fields[k] = FieldSpec{Type: ft, Optional: !spec.Required, Sensitivity: sens, Opaque: opaque}
	}
	return NewObjectType(name, fields)
}

func stubOutputToType(stub CapabilityExportStub) *Type {
	outTypeStr := strings.TrimSpace(stub.OutputType)
	if len(stub.Output) > 0 {
		fields := make(map[string]FieldSpec, len(stub.Output))
		for k, spec := range stub.Output {
			ft, sens, opaque := stubFieldToType(spec, 0)
			fields[k] = FieldSpec{Type: ft, Optional: !spec.Required && ft.Nullable, Sensitivity: sens, Opaque: opaque}
		}
		obj := NewObjectType("", fields)
		if strings.HasPrefix(outTypeStr, "list<") {
			res := ListType(obj)
			if strings.HasSuffix(outTypeStr, "?") {
				res = res.AsNullable()
			}
			return res
		}
		if strings.HasSuffix(outTypeStr, "?") {
			obj = obj.AsNullable()
		}
		return obj
	}
	if outTypeStr != "" {
		return parseStubTypeString(outTypeStr)
	}
	return AnyType()
}

func stubFieldToType(spec StubFieldSpec, depth int) (*Type, Sensitivity, bool) {
	t := parseStubTypeString(spec.Type)
	if depth < 6 {
		if len(spec.Fields) > 0 {
			fields := make(map[string]FieldSpec, len(spec.Fields))
			for k, sub := range spec.Fields {
				st, sSens, sOpaque := stubFieldToType(sub, depth+1)
				fields[k] = FieldSpec{Type: st, Optional: !sub.Required && st.Nullable, Sensitivity: sSens, Opaque: sOpaque}
			}
			nullable := t.Nullable || strings.HasSuffix(strings.TrimSpace(spec.Type), "?")
			t = NewObjectType("", fields)
			t.Nullable = nullable
		} else if spec.Elem != nil && (t.Kind == KindList || t.Kind == KindMap) {
			et, _, _ := stubFieldToType(*spec.Elem, depth+1)
			t.Elem = et
		}
	}
	var sens Sensitivity
	var opaque bool
	switch strings.ToLower(strings.TrimSpace(spec.Sensitivity)) {
	case "pii":
		sens = SensPII
		t = t.WithSensitivity(SensPII)
	case "confidential":
		sens = SensConfidential
		t = t.WithSensitivity(SensConfidential)
	case "opaque":
		opaque = true
		t = t.Clone()
		t.Opaque = true
	}
	return t, sens, opaque
}

func parseStubTypeString(raw string) *Type {
	s := strings.TrimSpace(raw)
	if s == "" {
		return AnyType()
	}
	p := newParser("<stub>", s)
	t, _ := resolveTypeRef(p.parseTypeRef(), nil, DefaultAnnotations())
	if t == nil {
		return AnyType()
	}
	return t
}

func (cf *CheckedFlow) compiledCapabilities() map[string]*compiledCapability {
	if cf == nil || len(cf.usedSubflows) == 0 {
		return nil
	}
	out := make(map[string]*compiledCapability)
	for _, st := range normalizeFlowSteps(cf.file.Flow) {
		if st.Kind == "use" && st.Use != nil {
			if sub, ok := cf.usedSubflows[st.Use.ID]; ok && sub != nil && sub.isCapability && sub.capStub != nil {
				out[st.Use.SubflowRef] = &compiledCapability{
					Package:            sub.pkgName,
					ExportKey:          sub.exportKey,
					Stub:               *sub.capStub,
					ContractSHA256:     sub.capDigest(),
					WorstCaseReadCalls: sub.worstCaseReadCalls(),
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
