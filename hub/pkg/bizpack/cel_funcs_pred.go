package bizpack

import (
	"encoding/json"
	"fmt"
	"strings"
)

func isValueJSON(native any) bool {
	if native == nil {
		return false
	}
	switch v := native.(type) {
	case map[string]any:
		return isRespMapJSON(v)
	case string:
		trimmed := strings.TrimSpace(v)
		return trimmed != "" && json.Valid([]byte(trimmed))
	case []byte:
		trimmed := strings.TrimSpace(string(v))
		return trimmed != "" && json.Valid([]byte(trimmed))
	default:
		return false
	}
}

func isRespMapJSON(resp map[string]any) bool {
	if explicit, ok := resp["is_json"].(bool); ok {
		return explicit
	}
	ct, hasCT := extractRespContentType(resp)
	if hasCT && !strings.Contains(strings.ToLower(ct), "json") {
		return false
	}
	body, hasBody := resp["body"]
	if !hasBody || body == nil {
		return false
	}
	switch b := body.(type) {
	case map[string]any, []any:
		return true
	case string:
		if !hasCT {
			return false
		}
		trimmed := strings.TrimSpace(b)
		return trimmed != "" && json.Valid([]byte(trimmed))
	case []byte:
		if !hasCT {
			return false
		}
		trimmed := strings.TrimSpace(string(b))
		return trimmed != "" && json.Valid([]byte(trimmed))
	default:
		return hasCT
	}
}

func extractRespContentType(resp map[string]any) (string, bool) {
	if ct, ok := resp["content_type"].(string); ok && strings.TrimSpace(ct) != "" {
		return ct, true
	}
	hdrs, ok := resp["headers"].(map[string]any)
	if !ok {
		return "", false
	}
	for k, v := range hdrs {
		if !strings.EqualFold(k, "content-type") {
			continue
		}
		switch hv := v.(type) {
		case string:
			if strings.TrimSpace(hv) != "" {
				return hv, true
			}
		case []any:
			if len(hv) > 0 {
				return fmt.Sprint(hv[0]), true
			}
		case []string:
			if len(hv) > 0 {
				return hv[0], true
			}
		}
	}
	return "", false
}
