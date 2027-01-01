package flowlang

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type transpiledField struct {
	Name     string
	Type     string
	Optional bool
}

type transpiledEndpoint struct {
	Name   string
	Doc    string
	Method string
	Path   string
	Effect string
	Inputs []transpiledField
	Output string
}

// TranspileToAPI deterministically converts an OpenAPI 3.x (JSON/YAML), HAR JSON, or curl command(s)
// into a valid FlowLang .api contract guaranteed to parse via ParseAPIFile.
func TranspileToAPI(format, content, moduleName string) (string, error) {
	mod := sanitizeIdent(moduleName, "imported")
	var endpoints []transpiledEndpoint
	var err error

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "openapi", "openapi3", "swagger":
		endpoints, err = transpileOpenAPI(content)
	case "har":
		endpoints, err = transpileHAR(content)
	case "curl":
		endpoints, err = transpileCurl(content)
	default:
		return "", fmt.Errorf("flowlang: unsupported import format %q (expected openapi, har, or curl)", format)
	}
	if err != nil {
		return "", err
	}
	if len(endpoints) == 0 {
		return "", fmt.Errorf("flowlang: no endpoints extracted from %s input", format)
	}

	apiSrc := renderTranspiledAPI(mod, deduplicateEndpoints(endpoints))
	formatted := FormatSource(apiSrc)
	if _, diags := ParseAPIFile(mod+".api", formatted); HasErrors(diags) {
		return "", fmt.Errorf("flowlang: generated .api failed validation: %s", diags[0].String())
	}
	return formatted, nil
}

func renderTranspiledAPI(mod string, endpoints []transpiledEndpoint) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "connector %s {\n  protocol: http\n}\n", mod)

	for _, ep := range endpoints {
		sb.WriteByte('\n')
		if doc := sanitizeSingleLineDoc(ep.Doc); doc != "" {
			fmt.Fprintf(&sb, "/// %s\n", doc)
		}
		fmt.Fprintf(&sb, "endpoint %s.%s {\n", mod, ep.Name)
		fmt.Fprintf(&sb, "  connector: %s\n", mod)
		fmt.Fprintf(&sb, "  effect: %s\n", ep.Effect)
		fmt.Fprintf(&sb, "  method: %s\n", ep.Method)
		fmt.Fprintf(&sb, "  path: %s\n", strconv.Quote(ep.Path))
		if len(ep.Inputs) > 0 {
			sb.WriteString("  input {\n")
			for _, f := range ep.Inputs {
				opt := ""
				if f.Optional {
					opt = "?"
				}
				fmt.Fprintf(&sb, "    %s%s: %s\n", f.Name, opt, f.Type)
			}
			sb.WriteString("  }\n")
		}
		outType := ep.Output
		if strings.TrimSpace(outType) == "" {
			outType = "any"
		}
		fmt.Fprintf(&sb, "  output: %s\n", outType)
		sb.WriteString("}\n")
	}
	return sb.String()
}

func deduplicateEndpoints(eps []transpiledEndpoint) []transpiledEndpoint {
	used := make(map[string]int, len(eps))
	out := make([]transpiledEndpoint, 0, len(eps))
	for _, ep := range eps {
		base := sanitizeIdent(ep.Name, "endpoint")
		if c := used[base]; c > 0 {
			ep.Name = fmt.Sprintf("%s_%d", base, c+1)
		} else {
			ep.Name = base
		}
		used[base]++
		out = append(out, ep)
	}
	return out
}

func methodToEffect(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case "GET", "HEAD", "OPTIONS":
		return "read"
	case "DELETE":
		return "destructive"
	default:
		return "write"
	}
}

func isSensitiveHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "authorization", "proxy-authorization", "cookie", "set-cookie",
		"x-api-key", "api-key", "apikey", "x-auth-token", "auth-token",
		"x-access-token", "x-secret", "x-session-token", "x-csrf-token":
		return true
	}
	for _, kw := range []string{"secret", "token", "password", "passwd", "credential", "api-key", "apikey"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func sanitizeIdent(raw, fallback string) string {
	var sb strings.Builder
	prevUnder := false
	for _, r := range strings.TrimSpace(raw) {
		isAlpha := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if isAlpha || isDigit {
			sb.WriteRune(r)
			prevUnder = false
		} else if !prevUnder && sb.Len() > 0 {
			sb.WriteByte('_')
			prevUnder = true
		}
	}
	s := strings.Trim(sb.String(), "_")
	if s == "" {
		return fallback
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "_" + s
	}
	return s
}

func sanitizeSingleLineDoc(raw string) string {
	s := strings.ReplaceAll(raw, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func endpointNameFromMethodPath(method, rawPath string) string {
	parts := []string{strings.ToLower(strings.TrimSpace(method))}
	for _, seg := range strings.Split(strings.Trim(rawPath, "/"), "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			parts = append(parts, "by_"+strings.Trim(seg, "{}"))
		} else {
			parts = append(parts, seg)
		}
	}
	return sanitizeIdent(strings.Join(parts, "_"), "call")
}

func extractRelativePathAndQuery(rawURL string) (string, url.Values, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", nil, errors.New("flowlang: empty URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", nil, fmt.Errorf("flowlang: invalid URL %q: %w", trimmed, err)
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p, u.Query(), nil
}

func inferTypeFromSampleJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "any"
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(trimmed)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "any"
	}
	return inferFlowTypeFromValue(v, 0)
}

func inferFieldsFromSampleJSON(raw string) []transpiledField {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(trimmed)))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || len(obj) == 0 {
		return nil
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]transpiledField, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		name := sanitizeIdent(k, "")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, transpiledField{
			Name:     name,
			Type:     inferFlowTypeFromValue(obj[k], 1),
			Optional: false,
		})
	}
	return out
}

func inferFlowTypeFromValue(v any, depth int) string {
	if depth > 3 || v == nil {
		return "any"
	}
	switch x := v.(type) {
	case bool:
		return "bool"
	case string:
		return "string"
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if _, err := strconv.ParseInt(s, 10, 64); err == nil {
				return "int"
			}
		}
		return "decimal"
	case float64:
		if x == float64(int64(x)) {
			return "int"
		}
		return "decimal"
	case []any:
		if len(x) == 0 {
			return "list<any>"
		}
		return "list<" + inferFlowTypeFromValue(x[0], depth+1) + ">"
	case map[string]any:
		return inferInlineObjectType(x, depth)
	default:
		return "any"
	}
}

func inferInlineObjectType(obj map[string]any, depth int) string {
	if len(obj) == 0 || len(obj) > 20 {
		return "map<string, any>"
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		name := sanitizeIdent(k, "")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		parts = append(parts, fmt.Sprintf("%s: %s", name, inferFlowTypeFromValue(obj[k], depth+1)))
	}
	if len(parts) == 0 {
		return "map<string, any>"
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func mergeTranspiledFields(a, b []transpiledField) []transpiledField {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]transpiledField, 0, len(a)+len(b))
	for _, f := range a {
		if !seen[f.Name] {
			seen[f.Name] = true
			out = append(out, f)
		}
	}
	for _, f := range b {
		if !seen[f.Name] {
			seen[f.Name] = true
			out = append(out, f)
		}
	}
	return out
}

