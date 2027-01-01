package bizpack

import (
	"strings"

	"github.com/cfj1996/flowlang"
)

// CompileFlowExprWithEnv expands shared macros in rawExpr and compiles it with FlowLang
// using p's domain built-ins and an explicit typed StaticEnv.
func CompileFlowExprWithEnv(p *Pack, rawExpr string, requireBool bool, env flowlang.StaticEnv) (*flowlang.CompiledExpr, error) {
	expanded, err := ExpandMacros(p, rawExpr)
	if err != nil {
		return nil, err
	}
	return compileExpandedFlowExprWithEnv(expanded, NewFlowLangBuiltins(p), requireBool, env)
}

// BuildSchemaFlowType converts a BizPack SchemaDef into a static FlowLang Type,
// resolving shared `type:` references and falling back to AnyType only for truly dynamic fields.
func BuildSchemaFlowType(p *Pack, schema *SchemaDef) *flowlang.Type {
	return schemaToFlowType(schema, buildSharedTypeIndex(p), nil)
}

// BuildObjectFlowType converts a BizPack Object's declared fields into a static FlowLang ObjectType.
func BuildObjectFlowType(p *Pack, obj *Object) *flowlang.Type {
	return objectToFlowType(obj, buildSharedTypeIndex(p))
}

func buildSharedTypeIndex(p *Pack) map[string]SchemaDef {
	out := make(map[string]SchemaDef)
	if p == nil {
		return out
	}
	for _, s := range p.Shared {
		for k, def := range s.Types {
			out[SharedCanonicalID(s.ID, k)] = def
			if !strings.Contains(k, ".") {
				if _, exists := out[k]; !exists {
					out[k] = def
				}
			}
		}
	}
	return out
}

func objectToFlowType(obj *Object, sharedTypes map[string]SchemaDef) *flowlang.Type {
	if obj == nil || len(obj.Fields) == 0 {
		return flowlang.AnyType()
	}
	fields := make(map[string]flowlang.FieldSpec, len(obj.Fields))
	for name, fDef := range obj.Fields {
		fCopy := fDef
		ft := schemaToFlowType(&fCopy, sharedTypes, nil)
		fields[name] = flowlang.FieldSpec{
			Type:        ft,
			Sensitivity: mapSchemaSensitivity(fDef.Sensitivity),
			Opaque:      fDef.OpaqueToLLM,
		}
	}
	return flowlang.NewObjectType(obj.ID, fields)
}

func schemaToFlowType(s *SchemaDef, sharedTypes map[string]SchemaDef, visited map[string]bool) *flowlang.Type {
	if s == nil {
		return flowlang.AnyType()
	}
	if ref := strings.TrimSpace(s.Ref); ref != "" {
		t := resolveSchemaRefType(ref, sharedTypes, visited)
		return applySchemaTypeModifiers(t, s)
	}
	var base *flowlang.Type
	switch strings.ToLower(strings.TrimSpace(s.Type)) {
	case "string":
		base = flowlang.StringType()
	case "integer", "int":
		base = flowlang.IntType()
	case "boolean", "bool":
		base = flowlang.BoolType()
	case "decimal", "number", "money":
		base = flowlang.DecimalType()
	case "array", "list":
		elem := flowlang.AnyType()
		if s.Items != nil {
			elem = schemaToFlowType(s.Items, sharedTypes, visited)
		}
		base = flowlang.ListType(elem)
	case "object":
		if len(s.Properties) == 0 {
			base = flowlang.AnyType()
		} else {
			reqSet := make(map[string]bool, len(s.Required))
			for _, r := range s.Required {
				reqSet[r] = true
			}
			fields := make(map[string]flowlang.FieldSpec, len(s.Properties))
			for k, prop := range s.Properties {
				pCopy := prop
				pt := schemaToFlowType(&pCopy, sharedTypes, visited)
				fields[k] = flowlang.FieldSpec{
					Type:        pt,
					Optional:    !reqSet[k],
					Sensitivity: mapSchemaSensitivity(prop.Sensitivity),
					Opaque:      prop.OpaqueToLLM,
				}
			}
			base = flowlang.NewObjectType("", fields)
		}
	default:
		base = flowlang.AnyType()
	}
	return applySchemaTypeModifiers(base, s)
}

func resolveSchemaRefType(ref string, sharedTypes map[string]SchemaDef, visited map[string]bool) *flowlang.Type {
	if strings.HasPrefix(ref, "value_set:") {
		return flowlang.AnyType()
	}
	target := strings.TrimPrefix(ref, "type:")
	if visited == nil {
		visited = make(map[string]bool)
	}
	if visited[target] {
		return flowlang.AnyType()
	}
	if def, ok := sharedTypes[target]; ok {
		visited[target] = true
		defer delete(visited, target)
		defCopy := def
		return schemaToFlowType(&defCopy, sharedTypes, visited)
	}
	lower := strings.ToLower(target)
	if lower == "money" || lower == "decimal" || strings.HasSuffix(lower, ".money") || strings.HasSuffix(lower, ".decimal") {
		return flowlang.DecimalType()
	}
	return flowlang.AnyType()
}

func paramTypeToFlowType(rawType string, sharedTypes map[string]SchemaDef) *flowlang.Type {
	t := strings.TrimSpace(rawType)
	if t == "" {
		return flowlang.AnyType()
	}
	switch strings.ToLower(t) {
	case "string":
		return flowlang.StringType()
	case "int", "integer":
		return flowlang.IntType()
	case "bool", "boolean":
		return flowlang.BoolType()
	case "decimal", "number", "money":
		return flowlang.DecimalType()
	case "list", "array":
		return flowlang.ListType(flowlang.AnyType())
	case "map":
		return flowlang.MapType(flowlang.AnyType())
	default:
		if strings.HasPrefix(t, "type:") || sharedTypes[t].Type != "" || sharedTypes[t].Ref != "" {
			return resolveSchemaRefType(t, sharedTypes, nil)
		}
		return flowlang.AnyType()
	}
}

func applySchemaTypeModifiers(t *flowlang.Type, s *SchemaDef) *flowlang.Type {
	if t == nil {
		t = flowlang.AnyType()
	}
	out := t.Clone()
	if s.Nullable {
		out = out.AsNullable()
	}
	if sens := mapSchemaSensitivity(s.Sensitivity); sens != "" {
		out = out.WithSensitivity(sens)
	}
	if s.OpaqueToLLM {
		out.Opaque = true
	}
	return out
}

func mapSchemaSensitivity(raw string) flowlang.Sensitivity {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pii":
		return flowlang.SensPII
	case "confidential":
		return flowlang.SensConfidential
	case "internal":
		return flowlang.SensInternal
	case "public":
		return flowlang.SensPublic
	default:
		return ""
	}
}

func mergeStaticEnv(scopeVars []string, overrides flowlang.StaticEnv) flowlang.StaticEnv {
	env := buildFlowStaticEnv(scopeVars)
	for k, t := range overrides {
		if t == nil {
			continue
		}
		if _, exists := env[k]; exists {
			env[k] = t
		}
	}
	return env
}
