package flowlang

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// IDECompletionItem represents a single autocomplete suggestion returned by the "complete" op.
type IDECompletionItem struct {
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Detail     string `json:"detail"`
	InsertText string `json:"insert_text"`
}

type ideFormatReq struct {
	Source string `json:"source"`
	Src    string `json:"src"`
}

type ideImportAPIReq struct {
	Format  string `json:"format"`
	Content string `json:"content"`
	Module  string `json:"module"`
}

type ideCompleteReq struct {
	FileKind     string            `json:"file_kind"`
	APISources   map[string]string `json:"api_sources"`
	FnSources    map[string]string `json:"fn_sources,omitempty"`
	FlowSources  map[string]string `json:"flow_sources,omitempty"`
	ModuleConfig *ModuleConfig     `json:"module_config,omitempty"`
	FlowSource   string            `json:"flow_source"`
	EnvKeys      []string          `json:"env_keys"`
	ExternFuncs  []FuncManifest    `json:"extern_funcs,omitempty"`
	Prefix       string            `json:"prefix"`
	Line         int               `json:"line"`
	Col          int               `json:"col"`
}

type ideHoverReq struct {
	Symbol       string            `json:"symbol"`
	APISources   map[string]string `json:"api_sources"`
	FnSources    map[string]string `json:"fn_sources,omitempty"`
	FlowSources  map[string]string `json:"flow_sources,omitempty"`
	FlowSource   string            `json:"flow_source,omitempty"`
	ModuleConfig *ModuleConfig     `json:"module_config,omitempty"`
	EnvKeys      []string          `json:"env_keys"`
	ExternFuncs  []FuncManifest    `json:"extern_funcs,omitempty"`
}

func handleIDEOpFlat(op string, raw []byte) []byte {
	payload, diags, errMsg := dispatchIDEOp(op, raw)
	if errMsg != "" {
		resp := map[string]any{"ok": false, "error": errMsg}
		if len(diags) > 0 {
			resp["diagnostics"] = diags
		}
		for k, v := range payload {
			resp[k] = v
		}
		return marshalFlatJSON(resp)
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["ok"] = true
	if len(diags) > 0 {
		payload["diagnostics"] = diags
	}
	return marshalFlatJSON(payload)
}

func handleIDEOpEnvelope(method string, raw json.RawMessage) []byte {
	payload, diags, errMsg := dispatchIDEOp(method, raw)
	if errMsg != "" {
		return marshalProtoResp(ProtocolResponse{
			Version:     "v1",
			OK:          false,
			Result:      payload,
			Diagnostics: diags,
			Error:       errMsg,
		})
	}
	return marshalProtoResp(ProtocolResponse{
		Version:     "v1",
		OK:          true,
		Result:      payload,
		Diagnostics: diags,
	})
}

func dispatchIDEOp(op string, raw []byte) (map[string]any, []Diagnostic, string) {
	switch op {
	case "format":
		return handleIDEFormat(raw)
	case "import_api":
		return handleIDEImportAPI(raw)
	case "complete":
		return handleIDEComplete(raw)
	case "hover":
		return handleIDEHover(raw)
	case "dry_run_flow":
		return handleIDEDryRunFlow(raw)
	default:
		return nil, nil, fmt.Sprintf("unknown protocol op %q", op)
	}
}

func handleIDEFormat(raw []byte) (map[string]any, []Diagnostic, string) {
	var req ideFormatReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, nil, "invalid format request: " + err.Error()
	}
	src := req.Source
	if src == "" {
		src = req.Src
	}
	return map[string]any{"formatted": FormatSource(src)}, nil, ""
}

func handleIDEImportAPI(raw []byte) (map[string]any, []Diagnostic, string) {
	var req ideImportAPIReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, nil, "invalid import_api request: " + err.Error()
	}
	apiSrc, err := TranspileToAPI(req.Format, req.Content, req.Module)
	if err != nil {
		return nil, nil, err.Error()
	}
	af, _ := ParseAPIFile("imported.api", apiSrc)
	count := 0
	if af != nil {
		count = len(af.Endpoints)
	}
	return map[string]any{
		"api_source":     apiSrc,
		"endpoint_count": count,
	}, nil, ""
}

func handleIDEComplete(raw []byte) (map[string]any, []Diagnostic, string) {
	var req ideCompleteReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, nil, "invalid complete request: " + err.Error()
	}
	if impPrefix, isImport := detectImportPathContext(req); isImport {
		items := collectImportPathCompletions(req)
		filtered := filterAndSortCompletions(items, impPrefix)
		return map[string]any{"items": filtered}, nil, ""
	}
	prefix := strings.TrimSpace(req.Prefix)
	if prefix == "" && req.Line > 0 && req.Col > 0 && req.FlowSource != "" {
		prefix = extractPrefixAtPos(req.FlowSource, req.Line, req.Col)
	}

	items := collectIDECompletions(req)
	filtered := filterAndSortCompletions(items, prefix)
	return map[string]any{"items": filtered}, nil, ""
}

func collectIDECompletions(req ideCompleteReq) []IDECompletionItem {
	var items []IDECompletionItem
	kind := strings.ToLower(strings.TrimSpace(req.FileKind))

	// 1) Parsed .api endpoints, types, connectors
	apiNames := make([]string, 0, len(req.APISources))
	for name := range req.APISources {
		apiNames = append(apiNames, name)
	}
	sort.Strings(apiNames)
	for _, name := range apiNames {
		af, _ := ParseAPIFile(name, req.APISources[name])
		if af == nil {
			continue
		}
		for _, ep := range af.Endpoints {
			items = append(items, IDECompletionItem{
				Label:      ep.ID,
				Kind:       "endpoint",
				Detail:     formatEndpointSummary(ep),
				InsertText: ep.ID,
			})
		}
		for _, td := range af.Types {
			items = append(items, IDECompletionItem{
				Label:      td.Name,
				Kind:       "type",
				Detail:     "type " + td.Name,
				InsertText: td.Name,
			})
		}
		if kind == "api" {
			for _, cd := range af.Connectors {
				items = append(items, IDECompletionItem{
					Label:      cd.Name,
					Kind:       "connector",
					Detail:     fmt.Sprintf("connector (%s)", cd.Protocol),
					InsertText: cd.Name,
				})
			}
		}
	}

	// 2) env.<key>
	for _, key := range req.EnvKeys {
		k := strings.TrimSpace(key)
		if k == "" {
			continue
		}
		lbl := "env." + k
		items = append(items, IDECompletionItem{
			Label:      lbl,
			Kind:       "env",
			Detail:     "environment variable",
			InsertText: lbl,
		})
	}

	// 3) Core builtins + registered platform extern_funcs from func_registry
	items = append(items, collectBuiltinCompletions(req.ExternFuncs)...)

	// 4) Imported module symbols (alias.<fn>, alias.<Type>, sub-flow aliases)
	items = append(items, collectImportedModuleSymbolCompletions(req)...)

	// 5) Flow-local symbols
	if req.FlowSource != "" {
		items = append(items, collectFlowLocalCompletions(req.FlowSource)...)
	}

	// 6) Keywords
	items = append(items, collectKeywordCompletions(kind)...)
	return items
}

func collectBuiltinCompletions(externs []FuncManifest) []IDECompletionItem {
	var items []IDECompletionItem
	for name, bf := range builtinFuncs {
		items = append(items, IDECompletionItem{
			Label:      name,
			Kind:       "function",
			Detail:     describeBuiltinSignature(name, bf),
			InsertText: name + "()",
		})
	}
	items = append(items, IDECompletionItem{
		Label:      "has",
		Kind:       "function",
		Detail:     "fn has(obj.field) -> bool",
		InsertText: "has()",
	})
	if len(externs) > 0 {
		if reg, err := NewManifestOnlyRegistry(externs); err == nil {
			for _, m := range reg.Manifests() {
				items = append(items, IDECompletionItem{
					Label:      m.Name,
					Kind:       "function",
					Detail:     formatManifestSignature(m),
					InsertText: m.Name + "()",
				})
			}
		}
	}
	return items
}

func collectFlowLocalCompletions(flowSrc string) []IDECompletionItem {
	ff, _ := ParseFlow("buffer.flow", flowSrc)
	if ff == nil {
		return nil
	}
	var items []IDECompletionItem
	for _, fn := range ff.Functions {
		items = append(items, IDECompletionItem{
			Label:      fn.Name,
			Kind:       "function",
			Detail:     fmt.Sprintf("fn %s(...) -> %s", fn.Name, typeRefToString(fn.ReturnType)),
			InsertText: fn.Name + "()",
		})
	}
	if ff.Flow != nil {
		for _, in := range ff.Flow.Inputs {
			lbl := "input." + in.Name
			items = append(items, IDECompletionItem{
				Label:      lbl,
				Kind:       "variable",
				Detail:     typeRefToString(in.Type),
				InsertText: lbl,
			})
		}
		for _, f := range ff.Flow.Fetches {
			items = append(items, IDECompletionItem{
				Label:      f.ID,
				Kind:       "variable",
				Detail:     "fetch " + f.EndpointID,
				InsertText: f.ID,
			})
		}
		for _, st := range ff.Flow.Steps {
			if st.Kind == "use" && st.Use != nil {
				items = append(items, IDECompletionItem{
					Label:      st.Use.ID,
					Kind:       "variable",
					Detail:     "use " + st.Use.SubflowRef,
					InsertText: st.Use.ID,
				})
			}
		}
	}
	return items
}

func collectKeywordCompletions(fileKind string) []IDECompletionItem {
	var kws []string
	if fileKind == "api" {
		kws = []string{
			"import", "from", "connector", "endpoint", "type", "protocol", "effect", "method",
			"path", "input", "output", "body", "pagination", "envelope",
			"read", "write", "destructive", "string", "int", "decimal", "bool", "list", "map", "any",
		}
	} else {
		kws = []string{
			"import", "from", "type", "fn", "flow", "inputs", "fetch", "use", "parallel",
			"let", "view", "rules", "return", "output", "commit", "with", "when",
			"on_error", "paginate", "for_each_batch", "transform", "where",
			"attach", "attach_many", "on", "as", "derive", "select", "omit",
			"distinct", "by", "sort", "asc", "desc", "take", "skip", "group_by",
			"flatten", "window", "in", "true", "false", "null",
		}
	}
	out := make([]IDECompletionItem, 0, len(kws))
	for _, kw := range kws {
		out = append(out, IDECompletionItem{
			Label:      kw,
			Kind:       "keyword",
			Detail:     "FlowLang keyword",
			InsertText: kw,
		})
	}
	return out
}

func filterAndSortCompletions(items []IDECompletionItem, prefix string) []IDECompletionItem {
	lowerPrefix := strings.ToLower(prefix)
	seen := make(map[string]bool, len(items))
	out := make([]IDECompletionItem, 0, len(items))
	for _, it := range items {
		if seen[it.Label] {
			continue
		}
		if lowerPrefix != "" && !strings.HasPrefix(strings.ToLower(it.Label), lowerPrefix) {
			continue
		}
		seen[it.Label] = true
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Label < out[j].Label
	})
	return out
}

func extractPrefixAtPos(src string, line, col int) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	ln := lines[line-1]
	idx := col - 1
	if idx < 0 {
		idx = 0
	}
	if idx > len(ln) {
		idx = len(ln)
	}
	start := idx
	for start > 0 {
		ch := ln[start-1]
		isWord := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.'
		if !isWord {
			break
		}
		start--
	}
	return ln[start:idx]
}

func marshalFlatJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

