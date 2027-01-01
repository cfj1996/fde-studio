package flowlang

import (
	"encoding/json"
	"fmt"
	"strings"
)

func handleIDEHover(raw []byte) (map[string]any, []Diagnostic, string) {
	var req ideHoverReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, nil, "invalid hover request: " + err.Error()
	}
	sym := strings.TrimSpace(req.Symbol)
	if sym == "" {
		return nil, nil, "hover requires non-empty symbol"
	}

	if res, ok := lookupHoverFromAPI(sym, req.APISources); ok {
		return res, nil, ""
	}
	if res, ok := lookupHoverFromModuleSources(sym, req); ok {
		return res, nil, ""
	}
	if res, ok := lookupHoverFromEnv(sym, req.EnvKeys); ok {
		return res, nil, ""
	}
	if res, ok := lookupHoverFromFuncs(sym, req.ExternFuncs); ok {
		return res, nil, ""
	}
	if doc, ok := keywordDocs[sym]; ok {
		return map[string]any{
			"title":  sym,
			"detail": "keyword",
			"doc":    doc,
		}, nil, ""
	}
	return nil, nil, fmt.Sprintf("symbol %q not found", sym)
}

func lookupHoverFromAPI(sym string, apiSources map[string]string) (map[string]any, bool) {
	for name, src := range apiSources {
		af, _ := ParseAPIFile(name, src)
		if af == nil {
			continue
		}
		for _, ep := range af.Endpoints {
			if ep.ID == sym {
				doc := ep.Doc
				if doc == "" {
					doc = fmt.Sprintf("External %s endpoint %s %s", ep.Effect, ep.Method, ep.Path)
				}
				return map[string]any{
					"title":  ep.ID,
					"detail": formatEndpointSummary(ep),
					"doc":    doc,
				}, true
			}
		}
		for _, td := range af.Types {
			if td.Name == sym {
				return map[string]any{
					"title":  td.Name,
					"detail": "type " + td.Name,
					"doc":    td.Doc,
				}, true
			}
		}
	}
	return nil, false
}

func lookupHoverFromEnv(sym string, envKeys []string) (map[string]any, bool) {
	if !strings.HasPrefix(sym, "env.") {
		return nil, false
	}
	key := strings.TrimPrefix(sym, "env.")
	for _, k := range envKeys {
		if k == key {
			return map[string]any{
				"title":  sym,
				"detail": "env string",
				"doc":    fmt.Sprintf("Runtime environment variable %s injected by host.", key),
			}, true
		}
	}
	return nil, false
}

func lookupHoverFromFuncs(sym string, externs []FuncManifest) (map[string]any, bool) {
	if len(externs) > 0 {
		if reg, err := NewManifestOnlyRegistry(externs); err == nil {
			for _, m := range reg.Manifests() {
				if m.Name == sym {
					return map[string]any{
						"title":  m.Name,
						"detail": formatManifestSignature(m),
						"doc":    m.Doc,
					}, true
				}
			}
		}
	}
	if bf, ok := builtinFuncs[sym]; ok {
		return map[string]any{
			"title":  sym,
			"detail": describeBuiltinSignature(sym, bf),
			"doc":    describeBuiltinDoc(sym, bf),
		}, true
	}
	return nil, false
}

func formatEndpointSummary(ep EndpointDecl) string {
	return fmt.Sprintf("%s %s [%s] -> %s", strings.ToUpper(ep.Method), ep.Path, ep.Effect, typeRefToString(ep.Output))
}

func formatManifestSignature(m FuncManifest) string {
	sig := fmt.Sprintf("fn %s(%s) -> %s", m.Name, strings.Join(m.Params, ", "), m.Return)
	if m.ClearsTaint {
		sig += " [clears_taint]"
	}
	return sig
}

func describeBuiltinSignature(name string, bf BuiltinFunc) string {
	if bf.Manifest != nil {
		return formatManifestSignature(*bf.Manifest)
	}
	if bf.MaxArgs < 0 {
		return fmt.Sprintf("builtin %s(%d+ args)", name, bf.MinArgs)
	}
	if bf.MinArgs == bf.MaxArgs {
		return fmt.Sprintf("builtin %s(%d args)", name, bf.MinArgs)
	}
	return fmt.Sprintf("builtin %s(%d..%d args)", name, bf.MinArgs, bf.MaxArgs)
}

func describeBuiltinDoc(name string, bf BuiltinFunc) string {
	if bf.Manifest != nil && bf.Manifest.Doc != "" {
		return bf.Manifest.Doc
	}
	if d, ok := builtinDocMap[name]; ok {
		return d
	}
	if bf.ClearsTaint {
		return fmt.Sprintf("Pure FlowLang sanitizer %s() that clears PII/confidential taint.", name)
	}
	return fmt.Sprintf("Pure deterministic FlowLang built-in function %s().", name)
}

var builtinDocMap = map[string]string{
	"mask":           "Masks sensitive string values and clears PII taint.",
	"mask_phone":     "Masks phone numbers (e.g. 138****5678) and clears PII taint.",
	"mask_email":     "Masks email local-part and clears PII taint.",
	"mask_id_card":   "Masks national ID card numbers and clears PII taint.",
	"mask_bank_card": "Masks bank card numbers and clears PII taint.",
	"len":            "Returns the length of a string, list, map, or object.",
	"size":           "Returns the length of a string, list, map, or object.",
	"coalesce":       "Returns the first non-null argument.",
	"sum":            "Sums a list of int or decimal values.",
	"avg":            "Computes the average of a numeric list.",
	"matches":        "Tests whether a string matches a bounded RE2 regular expression.",
}

var keywordDocs = map[string]string{
	"fetch":     "Declares a read-only external endpoint call in a flow.",
	"use":       "Invokes an imported read-only sub-flow (zero writes) and binds its output.",
	"parallel":  "Runs multiple independent read-only fetch calls concurrently with bounded concurrency and timeout.",
	"let":       "Binds an immutable intermediate expression or summary object.",
	"view":      "Defines a pure in-memory pipeline transformation over a fetched list.",
	"rules":     "Declares declarative business validation rules evaluated before commit.",
	"return":    "Conditional early exit (return when <cond> <value>) with zero writes.",
	"output":    "Declares the flow's output object or transformed list.",
	"commit":    "Declares a single top-level write invocation guarded by CommitGate and AuditSink.",
	"endpoint":  "Declares an atomic external API endpoint contract.",
	"connector": "Declares a protocol connector (zero hardcoded URLs or credentials).",
	"type":      "Declares a named object type or structural alias.",
	"fn":        "Declares a pure, non-recursive helper function.",
	"flow":      "Declares a top-level FlowLang orchestration workflow.",
}

func typeRefToString(tr TypeRef) string {
	switch tr.Kind {
	case "list":
		if tr.Elem != nil {
			return "list<" + typeRefToString(*tr.Elem) + ">"
		}
		return "list<any>"
	case "map":
		if tr.Elem != nil {
			return "map<string, " + typeRefToString(*tr.Elem) + ">"
		}
		return "map<string, any>"
	case "object":
		return "{...}"
	default:
		if tr.Name == "" {
			return "any"
		}
		if tr.Nullable {
			return tr.Name + "?"
		}
		return tr.Name
	}
}
