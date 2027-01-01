package flowlang

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type harDocument struct {
	Log struct {
		Entries []harEntry `json:"entries"`
	} `json:"log"`
}

type harEntry struct {
	Request struct {
		Method  string `json:"method"`
		URL     string `json:"url"`
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
		QueryString []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"queryString"`
		PostData struct {
			MimeType string `json:"mimeType"`
			Text     string `json:"text"`
		} `json:"postData"`
	} `json:"request"`
	Response struct {
		Status  int `json:"status"`
		Content struct {
			MimeType string `json:"mimeType"`
			Text     string `json:"text"`
		} `json:"content"`
	} `json:"response"`
}

func transpileHAR(content string) ([]transpiledEndpoint, error) {
	var doc harDocument
	if err := json.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("flowlang: invalid HAR JSON: %w", err)
	}
	if len(doc.Log.Entries) == 0 {
		return nil, errors.New("flowlang: HAR log.entries is empty")
	}
	seenRoute := make(map[string]bool)
	var out []transpiledEndpoint
	for _, entry := range doc.Log.Entries {
		method := strings.ToUpper(strings.TrimSpace(entry.Request.Method))
		if method == "" {
			method = "GET"
		}
		relPath, query, err := extractRelativePathAndQuery(entry.Request.URL)
		if err != nil {
			continue
		}
		routeKey := method + " " + relPath
		if seenRoute[routeKey] {
			continue
		}
		seenRoute[routeKey] = true

		// Sensitive headers (Authorization, Cookie, X-Api-Key, etc.) are stripped and never emitted.
		for _, h := range entry.Request.Headers {
			_ = isSensitiveHeader(h.Name)
		}
		fields := collectQueryFields(query, entry.Request.QueryString)
		fields = mergeTranspiledFields(fields, inferFieldsFromSampleJSON(entry.Request.PostData.Text))
		outType := inferTypeFromSampleJSON(entry.Response.Content.Text)
		out = append(out, transpiledEndpoint{
			Name:   endpointNameFromMethodPath(method, relPath),
			Method: method,
			Path:   relPath,
			Effect: methodToEffect(method),
			Inputs: fields,
			Output: outType,
		})
	}
	return out, nil
}

func collectQueryFields(uQuery url.Values, harQuery []struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}) []transpiledField {
	byName := make(map[string]string)
	for k, vals := range uQuery {
		if len(vals) > 0 {
			byName[k] = vals[0]
		} else {
			byName[k] = ""
		}
	}
	for _, q := range harQuery {
		if q.Name != "" {
			byName[q.Name] = q.Value
		}
	}
	keys := make([]string, 0, len(byName))
	for k := range byName {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]transpiledField, 0, len(keys))
	seen := make(map[string]bool)
	for _, k := range keys {
		if isSensitiveHeader(k) {
			continue
		}
		name := sanitizeIdent(k, "")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, transpiledField{
			Name:     name,
			Type:     inferScalarParamType(byName[k]),
			Optional: true,
		})
	}
	return out
}

func inferScalarParamType(val string) string {
	v := strings.TrimSpace(val)
	if v == "true" || v == "false" {
		return "bool"
	}
	if _, err := strconv.ParseInt(v, 10, 64); err == nil {
		return "int"
	}
	return "string"
}

func transpileCurl(content string) ([]transpiledEndpoint, error) {
	cmds := splitCurlCommands(content)
	if len(cmds) == 0 {
		return nil, errors.New("flowlang: no curl commands found")
	}
	var out []transpiledEndpoint
	for _, cmd := range cmds {
		ep, err := parseSingleCurlCommand(cmd)
		if err != nil {
			return nil, err
		}
		out = append(out, ep)
	}
	return out, nil
}

func splitCurlCommands(src string) []string {
	joined := strings.ReplaceAll(src, "\r\n", "\n")
	joined = strings.ReplaceAll(joined, "\\\n", " ")
	var cmds []string
	for _, line := range strings.Split(joined, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		cmds = append(cmds, trimmed)
	}
	return cmds
}

func parseSingleCurlCommand(cmd string) (transpiledEndpoint, error) {
	args := tokenizeShellArgs(cmd)
	if len(args) == 0 {
		return transpiledEndpoint{}, errors.New("flowlang: empty curl command")
	}
	if args[0] == "curl" {
		args = args[1:]
	}
	method, rawURL, dataPayloads := extractCurlFlags(args)
	if rawURL == "" {
		return transpiledEndpoint{}, errors.New("flowlang: curl command missing target URL")
	}
	if method == "" {
		if len(dataPayloads) > 0 {
			method = "POST"
		} else {
			method = "GET"
		}
	}
	relPath, query, err := extractRelativePathAndQuery(rawURL)
	if err != nil {
		return transpiledEndpoint{}, err
	}
	fields := collectQueryFields(query, nil)
	for _, body := range dataPayloads {
		if jf := inferFieldsFromSampleJSON(body); len(jf) > 0 {
			fields = mergeTranspiledFields(fields, jf)
		} else if vals, errQ := url.ParseQuery(body); errQ == nil && len(vals) > 0 {
			fields = mergeTranspiledFields(fields, collectQueryFields(vals, nil))
		}
	}
	return transpiledEndpoint{
		Name:   endpointNameFromMethodPath(method, relPath),
		Method: method,
		Path:   relPath,
		Effect: methodToEffect(method),
		Inputs: fields,
		Output: "any",
	}, nil
}

func extractCurlFlags(args []string) (method, rawURL string, dataPayloads []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-X", "--request":
			if i+1 < len(args) {
				i++
				method = strings.ToUpper(args[i])
			}
		case "-G", "--get":
			method = "GET"
		case "--url":
			if i+1 < len(args) {
				i++
				rawURL = args[i]
			}
		case "-H", "--header", "-u", "--user", "-b", "--cookie", "-A", "--user-agent", "-o", "--output", "--max-time":
			if i+1 < len(args) {
				i++ // strip headers (including Authorization/Cookie) and auth flags
			}
		case "-d", "--data", "--data-raw", "--data-binary", "--data-urlencode":
			if i+1 < len(args) {
				i++
				dataPayloads = append(dataPayloads, args[i])
			}
		default:
			if !strings.HasPrefix(arg, "-") && rawURL == "" {
				rawURL = arg
			}
		}
	}
	return method, rawURL, dataPayloads
}

func tokenizeShellArgs(line string) []string {
	var args []string
	var cur strings.Builder
	var quote byte
	inToken := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if quote == '"' && ch == '\\' && i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			inToken = true
			continue
		}
		if ch == ' ' || ch == '\t' {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		inToken = true
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}
