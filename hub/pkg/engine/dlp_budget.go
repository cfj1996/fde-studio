package engine

import (
	"encoding/json"
	"sort"
)

func jsonByteLen(v any) (int, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	return len(raw), nil
}

func jsonEntryLen(key string, val any) (int, error) {
	kb, err := json.Marshal(key)
	if err != nil {
		return 0, err
	}
	vb, err := json.Marshal(val)
	if err != nil {
		return 0, err
	}
	return len(kb) + 1 + len(vb), nil
}

func jsonKeyOverhead(key string) int {
	kb, err := json.Marshal(key)
	if err != nil {
		return len(key) + 3
	}
	return len(kb) + 1
}

func capRowsRecursive(v any, maxRows int, depth int) any {
	if v == nil || depth > maxDLPDepth {
		return v
	}
	switch s := v.(type) {
	case []any:
		limit := min(len(s), maxRows)
		out := make([]any, limit)
		for i := 0; i < limit; i++ {
			out[i] = capRowsRecursive(s[i], maxRows, depth+1)
		}
		return out
	case []map[string]any:
		limit := min(len(s), maxRows)
		out := make([]map[string]any, limit)
		for i := 0; i < limit; i++ {
			if s[i] != nil {
				out[i] = capRowsRecursive(s[i], maxRows, depth+1).(map[string]any)
			}
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(s))
		for k, elem := range s {
			out[k] = capRowsRecursive(elem, maxRows, depth+1)
		}
		return out
	default:
		return v
	}
}

func trimToByteBudget(v any, maxRows int, maxBytes int) any {
	if n, err := jsonByteLen(v); err == nil && n <= maxBytes {
		return v
	}
	switch s := v.(type) {
	case []any:
		return trimAnySliceToBudget(s, maxRows, maxBytes)
	case []map[string]any:
		return trimMapSliceToBudget(s, maxRows, maxBytes)
	case map[string]any:
		return trimMapToBudget(s, maxRows, maxBytes)
	case string:
		return truncateStringToJSONBudget(s, maxBytes)
	default:
		return safeTruncatedFallback(maxBytes)
	}
}

func safeTruncatedFallback(maxBytes int) string {
	if n, err := jsonByteLen(truncatedSuffix); err == nil && n <= maxBytes {
		return truncatedSuffix
	}
	return ""
}

func trimMapSliceToBudget(s []map[string]any, maxRows int, maxBytes int) []map[string]any {
	asAny := make([]any, len(s))
	for i, item := range s {
		asAny[i] = item
	}
	trimmed := trimAnySliceToBudget(asAny, maxRows, maxBytes)
	out := make([]map[string]any, 0, len(trimmed))
	for _, item := range trimmed {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func trimAnySliceToBudget(s []any, maxRows int, maxBytes int) []any {
	if len(s) == 0 {
		return s
	}
	if len(s) > maxRows {
		s = s[:maxRows]
	}
	lo, hi := 0, len(s)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if n, err := jsonByteLen(s[:mid]); err == nil && n <= maxBytes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo > 0 {
		return s[:lo]
	}
	// Even a single row exceeds maxBytes or failed marshaling: shrink that row to fit inside [].
	if maxBytes > 4 {
		single := trimToByteBudget(s[0], maxRows, maxBytes-2)
		cand := []any{single}
		if n, err := jsonByteLen(cand); err == nil && n <= maxBytes {
			return cand
		}
	}
	return []any{}
}

func trimMapToBudget(m map[string]any, maxRows int, maxBytes int) map[string]any {
	keys := orderedMapKeysForBudget(m)
	out := make(map[string]any)
	added := make([]string, 0, min(len(keys), 64))
	used := 2 // "{}"

	for _, k := range keys {
		comma := 0
		if len(out) > 0 {
			comma = 1
		}
		if maxBytes-used-comma < 4 {
			break
		}
		val := m[k]
		entryLen, err := jsonEntryLen(k, val)
		if err == nil && used+comma+entryLen <= maxBytes {
			out[k] = val
			added = append(added, k)
			used += comma + entryLen
			continue
		}
		rem := maxBytes - used - comma - jsonKeyOverhead(k)
		if rem < 2 {
			continue
		}
		trimmed := trimToByteBudget(val, maxRows, rem)
		childLen, childErr := jsonEntryLen(k, trimmed)
		if childErr == nil && used+comma+childLen <= maxBytes {
			out[k] = trimmed
			added = append(added, k)
			used += comma + childLen
		}
	}
	for len(added) > 0 {
		if n, err := jsonByteLen(out); err == nil && n <= maxBytes {
			break
		}
		last := added[len(added)-1]
		added = added[:len(added)-1]
		delete(out, last)
	}
	return out
}

func orderedMapKeysForBudget(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 64 {
		return keys
	}
	scalars := make([]string, 0, len(keys))
	containers := make([]string, 0, len(keys))
	for _, k := range keys {
		switch m[k].(type) {
		case map[string]any, []any, []map[string]any:
			containers = append(containers, k)
		default:
			scalars = append(scalars, k)
		}
	}
	return append(scalars, containers...)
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
		if n, err := jsonByteLen(cand); err == nil && n <= maxBytes {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + truncatedSuffix
}
