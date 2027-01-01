package flowlang

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func transpileOpenAPI(content string) ([]transpiledEndpoint, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return nil, errors.New("flowlang: empty OpenAPI document")
	}
	var doc map[string]any
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
			return nil, fmt.Errorf("flowlang: invalid OpenAPI JSON: %w", err)
		}
	} else {
		parsed, err := parseSimpleYAMLDoc(trimmed)
		if err != nil {
			return nil, fmt.Errorf("flowlang: invalid OpenAPI YAML: %w", err)
		}
		m, ok := parsed.(map[string]any)
		if !ok {
			return nil, errors.New("flowlang: OpenAPI YAML root must be a mapping")
		}
		doc = m
	}

	pathsObj, ok := doc["paths"].(map[string]any)
	if !ok || len(pathsObj) == 0 {
		return nil, errors.New("flowlang: OpenAPI document missing non-empty paths")
	}

	schemas := extractOpenAPISchemas(doc)
	pathKeys := sortedAnyMapKeys(pathsObj)
	methodOrder := []string{"get", "post", "put", "patch", "delete", "head", "options"}

	var out []transpiledEndpoint
	for _, pKey := range pathKeys {
		pathItem, ok := pathsObj[pKey].(map[string]any)
		if !ok {
			continue
		}
		pathParams := extractOpenAPIParams(pathItem["parameters"], schemas)
		for _, mLower := range methodOrder {
			opObj, ok := pathItem[mLower].(map[string]any)
			if !ok {
				continue
			}
			out = append(out, buildOpenAPIEndpoint(pKey, mLower, pathParams, opObj, schemas))
		}
	}
	return out, nil
}

func extractOpenAPISchemas(doc map[string]any) map[string]map[string]any {
	res := make(map[string]map[string]any)
	comps, ok := doc["components"].(map[string]any)
	if !ok {
		return res
	}
	sc, ok := comps["schemas"].(map[string]any)
	if !ok {
		return res
	}
	for name, raw := range sc {
		if m, ok := raw.(map[string]any); ok {
			res[name] = m
		}
	}
	return res
}

func buildOpenAPIEndpoint(rawPath, methodLower string, pathParams []transpiledField, op map[string]any, schemas map[string]map[string]any) transpiledEndpoint {
	method := strings.ToUpper(methodLower)
	name := stringVal(op["operationId"])
	if name == "" {
		name = endpointNameFromMethodPath(method, rawPath)
	}
	doc := stringVal(op["summary"])
	if doc == "" {
		doc = stringVal(op["description"])
	}
	fields := mergeTranspiledFields(pathParams, extractOpenAPIParams(op["parameters"], schemas))
	fields = mergeTranspiledFields(fields, extractOpenAPIRequestBody(op["requestBody"], schemas))
	outType := extractOpenAPIResponseType(op["responses"], schemas)
	relPath := rawPath
	if !strings.HasPrefix(relPath, "/") {
		relPath = "/" + relPath
	}
	return transpiledEndpoint{
		Name:   sanitizeIdent(name, endpointNameFromMethodPath(method, relPath)),
		Doc:    doc,
		Method: method,
		Path:   relPath,
		Effect: methodToEffect(method),
		Inputs: fields,
		Output: outType,
	}
}

func extractOpenAPIParams(raw any, schemas map[string]map[string]any) []transpiledField {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out []transpiledField
	for _, item := range list {
		pm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		inLoc := strings.ToLower(stringVal(pm["in"]))
		rawName := stringVal(pm["name"])
		if inLoc == "header" || inLoc == "cookie" || isSensitiveHeader(rawName) {
			continue
		}
		name := sanitizeIdent(rawName, "")
		if name == "" {
			continue
		}
		required := boolVal(pm["required"]) || inLoc == "path"
		schema, _ := pm["schema"].(map[string]any)
		ft := openAPISchemaToFlowType(schema, schemas, 0)
		out = append(out, transpiledField{Name: name, Type: ft, Optional: !required})
	}
	return out
}

func extractOpenAPIRequestBody(raw any, schemas map[string]map[string]any) []transpiledField {
	rb, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	schema := extractJSONContentSchema(rb["content"])
	if schema == nil {
		return nil
	}
	schema = resolveOpenAPIRef(schema, schemas)
	props, ok := schema["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return []transpiledField{{
			Name:     "body",
			Type:     openAPISchemaToFlowType(schema, schemas, 0),
			Optional: !boolVal(rb["required"]),
		}}
	}
	reqSet := stringSetFromSlice(schema["required"])
	keys := sortedAnyMapKeys(props)
	out := make([]transpiledField, 0, len(keys))
	for _, k := range keys {
		name := sanitizeIdent(k, "")
		if name == "" {
			continue
		}
		propSchema, _ := props[k].(map[string]any)
		out = append(out, transpiledField{
			Name:     name,
			Type:     openAPISchemaToFlowType(propSchema, schemas, 1),
			Optional: !reqSet[k],
		})
	}
	return out
}

func extractOpenAPIResponseType(raw any, schemas map[string]map[string]any) string {
	resps, ok := raw.(map[string]any)
	if !ok {
		return "any"
	}
	for _, code := range []string{"200", "201", "202", "default"} {
		rObj, ok := resps[code].(map[string]any)
		if !ok {
			continue
		}
		if schema := extractJSONContentSchema(rObj["content"]); schema != nil {
			return openAPISchemaToFlowType(schema, schemas, 0)
		}
	}
	return "any"
}

func extractJSONContentSchema(rawContent any) map[string]any {
	content, ok := rawContent.(map[string]any)
	if !ok {
		return nil
	}
	for _, ct := range []string{"application/json", "application/problem+json", "*/*"} {
		if media, ok := content[ct].(map[string]any); ok {
			if sc, ok := media["schema"].(map[string]any); ok {
				return sc
			}
		}
	}
	return nil
}

func resolveOpenAPIRef(schema map[string]any, schemas map[string]map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	ref := stringVal(schema["$ref"])
	if strings.HasPrefix(ref, "#/components/schemas/") {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		if target, ok := schemas[name]; ok {
			return target
		}
	}
	return schema
}

func openAPISchemaToFlowType(schema map[string]any, schemas map[string]map[string]any, depth int) string {
	if schema == nil || depth > 4 {
		return "any"
	}
	schema = resolveOpenAPIRef(schema, schemas)
	switch strings.ToLower(stringVal(schema["type"])) {
	case "integer":
		return "int"
	case "number":
		return "decimal"
	case "string":
		return "string"
	case "boolean":
		return "bool"
	case "array":
		items, _ := schema["items"].(map[string]any)
		return "list<" + openAPISchemaToFlowType(items, schemas, depth+1) + ">"
	case "object", "":
		props, ok := schema["properties"].(map[string]any)
		if !ok || len(props) == 0 || len(props) > 20 {
			if addProps, okA := schema["additionalProperties"].(map[string]any); okA {
				return "map<string, " + openAPISchemaToFlowType(addProps, schemas, depth+1) + ">"
			}
			return "any"
		}
		reqSet := stringSetFromSlice(schema["required"])
		keys := sortedAnyMapKeys(props)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			name := sanitizeIdent(k, "")
			if name == "" {
				continue
			}
			ps, _ := props[k].(map[string]any)
			opt := ""
			if !reqSet[k] {
				opt = "?"
			}
			parts = append(parts, fmt.Sprintf("%s%s: %s", name, opt, openAPISchemaToFlowType(ps, schemas, depth+1)))
		}
		if len(parts) == 0 {
			return "any"
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	default:
		return "any"
	}
}

func sortedAnyMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func stringVal(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func boolVal(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func stringSetFromSlice(v any) map[string]bool {
	out := make(map[string]bool)
	list, ok := v.([]any)
	if !ok {
		return out
	}
	for _, it := range list {
		if s, ok := it.(string); ok {
			out[s] = true
		}
	}
	return out
}

// --- Minimal Deterministic OpenAPI 3.x YAML Subset Parser (Zero Third-Party Dependencies) ---

type yamlLine struct {
	indent int
	text   string
}

func parseSimpleYAMLDoc(src string) (any, error) {
	lines := lexYAMLLines(src)
	if len(lines) == 0 {
		return nil, errors.New("empty YAML document")
	}
	val, _ := parseYAMLNode(lines, 0, lines[0].indent)
	return val, nil
}

func lexYAMLLines(src string) []yamlLine {
	normalized := strings.ReplaceAll(src, "\r\n", "\n")
	var out []yamlLine
	for _, raw := range strings.Split(normalized, "\n") {
		cleaned := stripYAMLComment(raw)
		trimmed := strings.TrimSpace(cleaned)
		if trimmed == "" || trimmed == "---" || trimmed == "..." {
			continue
		}
		indent := 0
		for indent < len(cleaned) && cleaned[indent] == ' ' {
			indent++
		}
		out = append(out, yamlLine{indent: indent, text: trimmed})
	}
	return out
}

func stripYAMLComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return line[:i]
		}
	}
	return line
}

func parseYAMLNode(lines []yamlLine, idx, minIndent int) (any, int) {
	if idx >= len(lines) {
		return nil, idx
	}
	if strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-" {
		return parseYAMLSeq(lines, idx, lines[idx].indent)
	}
	return parseYAMLMap(lines, idx, minIndent)
}

func parseYAMLSeq(lines []yamlLine, idx, seqIndent int) ([]any, int) {
	var items []any
	for idx < len(lines) && lines[idx].indent == seqIndent {
		t := lines[idx].text
		if t != "-" && !strings.HasPrefix(t, "- ") {
			break
		}
		rest := strings.TrimSpace(strings.TrimPrefix(t, "-"))
		if rest == "" {
			idx++
			if idx < len(lines) && lines[idx].indent > seqIndent {
				var v any
				v, idx = parseYAMLNode(lines, idx, lines[idx].indent)
				items = append(items, v)
			}
			continue
		}
		if k, vStr, ok := splitYAMLKV(rest); ok {
			m := map[string]any{}
			if vStr == "" {
				idx++
				if idx < len(lines) && lines[idx].indent > seqIndent+1 {
					m[k], idx = parseYAMLNode(lines, idx, lines[idx].indent)
				}
			} else {
				m[k] = parseYAMLScalar(vStr)
				idx++
			}
			for idx < len(lines) && lines[idx].indent > seqIndent {
				childMap, nextIdx := parseYAMLMap(lines, idx, lines[idx].indent)
				for ck, cv := range childMap {
					m[ck] = cv
				}
				idx = nextIdx
			}
			items = append(items, m)
			continue
		}
		items = append(items, parseYAMLScalar(rest))
		idx++
	}
	return items, idx
}

func parseYAMLMap(lines []yamlLine, idx, mapIndent int) (map[string]any, int) {
	m := make(map[string]any)
	for idx < len(lines) && lines[idx].indent == mapIndent {
		if strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-" {
			break
		}
		k, vStr, ok := splitYAMLKV(lines[idx].text)
		if !ok {
			idx++
			continue
		}
		if vStr == "" {
			idx++
			if idx < len(lines) && lines[idx].indent > mapIndent {
				m[k], idx = parseYAMLNode(lines, idx, lines[idx].indent)
			} else {
				m[k] = nil
			}
			continue
		}
		m[k] = parseYAMLScalar(vStr)
		idx++
	}
	return m, idx
}

func splitYAMLKV(line string) (string, string, bool) {
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ':' && (i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t') {
			k := unquoteYAML(strings.TrimSpace(line[:i]))
			v := strings.TrimSpace(line[i+1:])
			return k, v, true
		}
	}
	return "", "", false
}

func unquoteYAML(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseYAMLScalar(s string) any {
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err == nil {
			return v
		}
	}
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	switch s {
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	case "null", "Null", "NULL", "~":
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return float64(n)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}
