package engine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	maxDLPDepth         = 64
	dlpRedactedSentinel = "***"
	truncatedSuffix     = "...[truncated]"
)

type dlpPolicy struct {
	sensitive map[string]bool
	opaque    map[string]bool
}

func buildDLPPolicy(p *bizpack.Pack, targetObjectID string, extraSchema *bizpack.SchemaDef) dlpPolicy {
	pol := dlpPolicy{
		sensitive: make(map[string]bool),
		opaque:    make(map[string]bool),
	}
	if p == nil {
		if extraSchema != nil {
			collectSchemaDLP("", *extraSchema, nil, &pol, map[string]bool{})
		}
		return pol
	}
	sharedTypes := make(map[string]bizpack.SchemaDef)
	for _, s := range p.Shared {
		for name, def := range s.Types {
			sharedTypes[bizpack.SharedCanonicalID(s.ID, name)] = def
		}
	}
	for _, obj := range p.Objects {
		for fieldName, schema := range obj.Fields {
			collectSchemaDLP(fieldName, schema, sharedTypes, &pol, map[string]bool{})
		}
	}
	if targetObjectID != "" {
		for _, obj := range p.Objects {
			if obj.ID == targetObjectID {
				for fieldName, schema := range obj.Fields {
					collectSchemaDLP(fieldName, schema, sharedTypes, &pol, map[string]bool{})
				}
			}
		}
	}
	if extraSchema != nil {
		collectSchemaDLP("", *extraSchema, sharedTypes, &pol, map[string]bool{})
	}
	return pol
}

func collectSchemaDLP(fieldName string, schema bizpack.SchemaDef, sharedTypes map[string]bizpack.SchemaDef, pol *dlpPolicy, visited map[string]bool) {
	if fieldName != "" {
		sens := strings.ToLower(strings.TrimSpace(schema.Sensitivity))
		if sens == "confidential" || sens == "pii" {
			pol.sensitive[fieldName] = true
		}
		if schema.OpaqueToLLM {
			pol.opaque[fieldName] = true
		}
	}
	if strings.HasPrefix(schema.Ref, "type:") {
		refID := strings.TrimPrefix(schema.Ref, "type:")
		if !visited[refID] {
			if target, ok := sharedTypes[refID]; ok {
				visited[refID] = true
				collectSchemaDLP(fieldName, target, sharedTypes, pol, visited)
				delete(visited, refID)
			}
		}
	}
	for k, prop := range schema.Properties {
		collectSchemaDLP(k, prop, sharedTypes, pol, visited)
	}
	if schema.Items != nil {
		collectSchemaDLP("", *schema.Items, sharedTypes, pol, visited)
	}
}

// sanitizeForLLM returns a deep-copied, recursively DLP-redacted, row-capped, and byte-bounded
// preview safe to include in LLM context. The original data is never mutated.
func sanitizeForLLM(data any, policy dlpPolicy, maxRows int, maxBytes int) any {
	if maxRows <= 0 {
		maxRows = DefaultLLMMaxRows
	}
	if maxBytes <= 0 {
		maxBytes = DefaultLLMMaxBytes
	}
	redacted := redactValue(data, policy, 0)
	capped := capTopLevelRows(redacted, maxRows)
	return trimToByteBudget(capped, maxBytes)
}

func redactValue(v any, policy dlpPolicy, depth int) any {
	if v == nil {
		return nil
	}
	if depth > maxDLPDepth {
		return dlpRedactedSentinel
	}
	switch val := v.(type) {
	case map[string]any:
		return redactMap(val, policy, depth)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = redactValue(elem, policy, depth+1)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(val))
		for i, elem := range val {
			if elem != nil {
				out[i] = redactMap(elem, policy, depth+1)
			}
		}
		return out
	case string, bool, int, int64, int32, int16, int8, uint, uint64, uint32, uint16, uint8, float64, float32, json.Number:
		return val
	default:
		return redactReflect(v, policy, depth)
	}
}

func redactMap(m map[string]any, policy dlpPolicy, depth int) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if v != nil && policy.sensitive[k] {
			out[k] = dlpRedactedSentinel
			continue
		}
		if v != nil && policy.opaque[k] {
			out[k] = formatOpaqueSummary(v)
			continue
		}
		out[k] = redactValue(v, policy, depth+1)
	}
	return out
}

func redactReflect(v any, policy dlpPolicy, depth int) any {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice:
		if rv.IsNil() {
			return nil
		}
		if b, ok := v.([]byte); ok {
			cp := make([]byte, len(b))
			copy(cp, b)
			return cp
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = redactValue(rv.Index(i).Interface(), policy, depth+1)
		}
		return out
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			k := fmt.Sprint(iter.Key().Interface())
			elem := iter.Value().Interface()
			if elem != nil && policy.sensitive[k] {
				out[k] = dlpRedactedSentinel
				continue
			}
			if elem != nil && policy.opaque[k] {
				out[k] = formatOpaqueSummary(elem)
				continue
			}
			out[k] = redactValue(elem, policy, depth+1)
		}
		return out
	default:
		return deepCloneValue(v)
	}
}

func formatOpaqueSummary(v any) string {
	switch tv := v.(type) {
	case string:
		return fmt.Sprintf("[opaque: %d bytes]", len(tv))
	case []byte:
		return fmt.Sprintf("[opaque: %d bytes]", len(tv))
	default:
		raw, err := json.Marshal(tv)
		if err != nil {
			return "[opaque: 0 bytes]"
		}
		return fmt.Sprintf("[opaque: %d bytes]", len(raw))
	}
}

func capTopLevelRows(v any, maxRows int) any {
	switch s := v.(type) {
	case []any:
		if len(s) > maxRows {
			return s[:maxRows]
		}
		return s
	case []map[string]any:
		if len(s) > maxRows {
			return s[:maxRows]
		}
		return s
	default:
		return v
	}
}

func jsonByteLen(v any) int {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(raw)
}

func trimToByteBudget(v any, maxBytes int) any {
	if jsonByteLen(v) <= maxBytes {
		return v
	}
	switch s := v.(type) {
	case []any:
		return trimAnySliceToBudget(s, maxBytes)
	case []map[string]any:
		asAny := make([]any, len(s))
		for i, item := range s {
			asAny[i] = item
		}
		trimmed := trimAnySliceToBudget(asAny, maxBytes)
		out := make([]map[string]any, 0, len(trimmed))
		for _, item := range trimmed {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case map[string]any:
		return trimMapToBudget(s, maxBytes)
	case string:
		return truncateStringToJSONBudget(s, maxBytes)
	default:
		return truncatedSuffix
	}
}

func trimAnySliceToBudget(s []any, maxBytes int) []any {
	if len(s) == 0 {
		return s
	}
	lo, hi := 0, len(s)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if jsonByteLen(s[:mid]) <= maxBytes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo > 0 {
		return s[:lo]
	}
	// Even a single row exceeds maxBytes: shrink that row to fit inside [].
	if maxBytes > 4 {
		single := trimToByteBudget(s[0], maxBytes-2)
		cand := []any{single}
		if jsonByteLen(cand) <= maxBytes {
			return cand
		}
	}
	return []any{}
}

func trimMapToBudget(m map[string]any, maxBytes int) map[string]any {
	cur := m
	for _, capLen := range []int{2048, 512, 128, 32} {
		cur = capStringsInValue(cur, capLen).(map[string]any)
		if jsonByteLen(cur) <= maxBytes {
			return cur
		}
	}
	keys := make([]string, 0, len(cur))
	for k := range cur {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]any, len(cur))
	for _, k := range keys {
		out[k] = cur[k]
		if jsonByteLen(out) > maxBytes {
			delete(out, k)
		}
	}
	return out
}

func capStringsInValue(v any, maxRunes int) any {
	switch tv := v.(type) {
	case string:
		if utf8.RuneCountInString(tv) <= maxRunes {
			return tv
		}
		return truncateRunes(tv, maxRunes) + truncatedSuffix
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, elem := range tv {
			out[k] = capStringsInValue(elem, maxRunes)
		}
		return out
	case []any:
		limit := len(tv)
		if limit > DefaultLLMMaxRows {
			limit = DefaultLLMMaxRows
		}
		out := make([]any, limit)
		for i := 0; i < limit; i++ {
			out[i] = capStringsInValue(tv[i], maxRunes)
		}
		return out
	case []map[string]any:
		limit := len(tv)
		if limit > DefaultLLMMaxRows {
			limit = DefaultLLMMaxRows
		}
		out := make([]map[string]any, limit)
		for i := 0; i < limit; i++ {
			if tv[i] != nil {
				out[i] = capStringsInValue(tv[i], maxRunes).(map[string]any)
			}
		}
		return out
	default:
		return tv
	}
}

func truncateStringToJSONBudget(s string, maxBytes int) string {
	if maxBytes <= len(truncatedSuffix)+2 {
		return ""
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := string(runes[:mid]) + truncatedSuffix
		if jsonByteLen(cand) <= maxBytes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + truncatedSuffix
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCloneValue(v)
	}
	return out
}

func deepCloneValue(v any) any {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string, bool, int, int64, int32, int16, int8, uint, uint64, uint32, uint16, uint8, float64, float32, json.Number:
		return val
	case []byte:
		cp := make([]byte, len(val))
		copy(cp, val)
		return cp
	case []string:
		cp := make([]string, len(val))
		copy(cp, val)
		return cp
	case []any:
		cp := make([]any, len(val))
		for i, elem := range val {
			cp[i] = deepCloneValue(elem)
		}
		return cp
	case []map[string]any:
		cp := make([]map[string]any, len(val))
		for i, elem := range val {
			cp[i] = deepCloneMap(elem)
		}
		return cp
	case map[string]any:
		return deepCloneMap(val)
	default:
		return val
	}
}
