package engine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	maxDLPDepth         = 64
	maxCloneDepth       = 64
	dlpRedactedSentinel = "***"
	dlpCyclicSentinel   = "[cyclic]"
	truncatedSuffix     = "...[truncated]"
)

type dlpPolicy struct {
	sensitive map[string]bool
	opaque    map[string]bool
}

func newDLPPolicy() dlpPolicy {
	return dlpPolicy{
		sensitive: make(map[string]bool),
		opaque:    make(map[string]bool),
	}
}

func buildDLPPolicy(p *bizpack.Pack, targetObjectID string, extraSchema *bizpack.SchemaDef) dlpPolicy {
	pol := newDLPPolicy()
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
	objPolicies := make(map[string]dlpPolicy, len(p.Objects))
	for _, obj := range p.Objects {
		op := newDLPPolicy()
		for fieldName, schema := range obj.Fields {
			collectSchemaDLP(fieldName, schema, sharedTypes, &op, map[string]bool{})
		}
		objPolicies[obj.ID] = op
		mergeDLPPolicy(&pol, op)
	}
	if targetObjectID != "" {
		if op, ok := objPolicies[targetObjectID]; ok {
			mergeDLPPolicy(&pol, op)
		}
	}
	for _, m := range p.Mappings {
		op := objPolicies[m.Object]
		for domainField, fm := range m.Fields {
			if fm.Wire == "" {
				continue
			}
			if op.sensitive[domainField] || pol.sensitive[domainField] {
				pol.sensitive[fm.Wire] = true
			}
			if op.opaque[domainField] || pol.opaque[domainField] {
				pol.opaque[fm.Wire] = true
			}
		}
	}
	if extraSchema != nil {
		collectSchemaDLP("", *extraSchema, sharedTypes, &pol, map[string]bool{})
	}
	return pol
}

func mergeDLPPolicy(dst *dlpPolicy, src dlpPolicy) {
	for k := range src.sensitive {
		dst.sensitive[k] = true
	}
	for k := range src.opaque {
		dst.opaque[k] = true
	}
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
	redacted := redactValue(data, policy, 0, make(map[uintptr]bool))
	capped := capRowsRecursive(redacted, maxRows, 0)
	return trimToByteBudget(capped, maxRows, maxBytes)
}

func redactValue(v any, policy dlpPolicy, depth int, visited map[uintptr]bool) any {
	if v == nil {
		return nil
	}
	if depth > maxDLPDepth {
		return dlpRedactedSentinel
	}
	switch val := v.(type) {
	case map[string]any:
		return redactMap(val, policy, depth, visited)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = redactValue(elem, policy, depth+1, visited)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(val))
		for i, elem := range val {
			if elem != nil {
				out[i] = redactMap(elem, policy, depth+1, visited)
			}
		}
		return out
	case string, bool, int, int64, int32, int16, int8, uint, uint64, uint32, uint16, uint8, float64, float32, json.Number:
		return val
	case bizpack.Decimal:
		return val.String()
	case time.Time:
		return val
	default:
		return redactReflect(v, policy, depth, visited)
	}
}

func redactField(k string, v any, policy dlpPolicy, depth int, visited map[uintptr]bool) any {
	if v != nil && policy.sensitive[k] {
		return dlpRedactedSentinel
	}
	if v != nil && policy.opaque[k] {
		return formatOpaqueSummary(v)
	}
	return redactValue(v, policy, depth+1, visited)
}

func redactMap(m map[string]any, policy dlpPolicy, depth int, visited map[uintptr]bool) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = redactField(k, v, policy, depth, visited)
	}
	return out
}

func redactReflect(v any, policy dlpPolicy, depth int, visited map[uintptr]bool) any {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		ptr := rv.Pointer()
		if visited[ptr] {
			return dlpCyclicSentinel
		}
		visited[ptr] = true
		defer delete(visited, ptr)
		return redactValue(rv.Elem().Interface(), policy, depth+1, visited)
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
			out[i] = redactValue(rv.Index(i).Interface(), policy, depth+1, visited)
		}
		return out
	case reflect.Array:
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = redactValue(rv.Index(i).Interface(), policy, depth+1, visited)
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
			out[k] = redactField(k, iter.Value().Interface(), policy, depth, visited)
		}
		return out
	case reflect.Struct:
		return redactStruct(rv, policy, depth, visited)
	default:
		return deepCloneValue(v)
	}
}

func redactStruct(rv reflect.Value, policy dlpPolicy, depth int, visited map[uintptr]bool) map[string]any {
	rt := rv.Type()
	out := make(map[string]any, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		name, skip := structJSONFieldName(f)
		if skip {
			continue
		}
		fv := rv.Field(i)
		if f.Anonymous && f.Tag.Get("json") == "" {
			if embedded, ok := redactValue(fv.Interface(), policy, depth+1, visited).(map[string]any); ok {
				for ek, ev := range embedded {
					out[ek] = ev
				}
				continue
			}
		}
		out[name] = redactField(name, fv.Interface(), policy, depth, visited)
	}
	return out
}

func structJSONFieldName(f reflect.StructField) (string, bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", true
	}
	if tag == "" {
		return f.Name, false
	}
	name := strings.Split(tag, ",")[0]
	if name == "" {
		return f.Name, false
	}
	return name, false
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

func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return deepCloneMapBounded(m, 0)
}

func deepCloneMapBounded(m map[string]any, depth int) map[string]any {
	if m == nil || depth > maxCloneDepth {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCloneValueBounded(v, depth+1)
	}
	return out
}

func deepCloneValue(v any) any {
	return deepCloneValueBounded(v, 0)
}

func deepCloneValueBounded(v any, depth int) any {
	if v == nil || depth > maxCloneDepth {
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
			cp[i] = deepCloneValueBounded(elem, depth+1)
		}
		return cp
	case []map[string]any:
		cp := make([]map[string]any, len(val))
		for i, elem := range val {
			cp[i] = deepCloneMapBounded(elem, depth+1)
		}
		return cp
	case map[string]any:
		return deepCloneMapBounded(val, depth)
	default:
		return val
	}
}
