package bizpack

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
)

type fieldShape uint8

const (
	fieldShapeDynamic fieldShape = iota
	fieldShapeArray
	fieldShapeScalar
)

type compiledFieldMapping struct {
	domainField string
	wireField   string
	codec       compiledCodec
	shape       fieldShape
	hasDefault  bool
	defaultVal  any
}

type compiledMapping struct {
	id     string
	object string
	fields []compiledFieldMapping
}

func indexObjectFieldShapes(p *Pack) map[string]map[string]fieldShape {
	sharedTypes := make(map[string]SchemaDef)
	for _, s := range p.Shared {
		for typeName, schema := range s.Types {
			sharedTypes[SharedCanonicalID(s.ID, typeName)] = schema
		}
	}
	result := make(map[string]map[string]fieldShape, len(p.Objects))
	for _, obj := range p.Objects {
		if obj.ID == "" {
			continue
		}
		fMap := make(map[string]fieldShape, len(obj.Fields))
		for fieldName, schema := range obj.Fields {
			fMap[fieldName] = resolveSchemaShape(schema, sharedTypes)
		}
		result[obj.ID] = fMap
	}
	return result
}

func resolveSchemaShape(schema SchemaDef, sharedTypes map[string]SchemaDef) fieldShape {
	if schema.Type == "array" {
		return fieldShapeArray
	}
	if schema.Type != "" {
		return fieldShapeScalar
	}
	if strings.HasPrefix(schema.Ref, "type:") {
		if target, ok := sharedTypes[strings.TrimPrefix(schema.Ref, "type:")]; ok {
			if target.Type == "array" {
				return fieldShapeArray
			}
			if target.Type != "" {
				return fieldShapeScalar
			}
		}
	}
	if strings.HasPrefix(schema.Ref, "value_set:") {
		return fieldShapeScalar
	}
	return fieldShapeDynamic
}

func (r *Registry) registerMapping(m Mapping, shapes map[string]map[string]fieldShape) error {
	if m.ID == "" {
		return fmt.Errorf("bizpack: mapping has empty id")
	}
	if _, exists := r.mappings[m.ID]; exists {
		return fmt.Errorf("bizpack: duplicate mapping %q", m.ID)
	}
	objShapes := shapes[m.Object]
	seenWire := make(map[string]string, len(m.Fields))
	compiled := make([]compiledFieldMapping, 0, len(m.Fields))

	for _, dk := range sortedMapKeys(m.Fields) {
		if dk == "" {
			return fmt.Errorf("bizpack: mapping %q has empty domain field name", m.ID)
		}
		fm := m.Fields[dk]
		if fm.Wire == "" {
			return fmt.Errorf("bizpack: mapping %q field %q has empty wire field", m.ID, dk)
		}
		if prev, dup := seenWire[fm.Wire]; dup {
			return fmt.Errorf("bizpack: mapping %q has duplicate wire field %q (domain fields %q and %q)", m.ID, fm.Wire, prev, dk)
		}
		seenWire[fm.Wire] = dk

		shape := fieldShapeDynamic
		if objShapes != nil {
			shape = objShapes[dk]
		}
		var cc compiledCodec
		if fm.Codec != "" {
			found, ok := r.codecs[fm.Codec]
			if !ok {
				return fmt.Errorf("bizpack: mapping %q field %q references unknown codec %q", m.ID, dk, fm.Codec)
			}
			cc = found
		}

		hasDefault := fm.Default != nil
		var normDefault any
		if hasDefault {
			nd, err := normalizeFieldDefault(m.ID, dk, fm.Wire, shape, cc, fm.Default)
			if err != nil {
				return err
			}
			normDefault = nd
		}
		compiled = append(compiled, compiledFieldMapping{
			domainField: dk,
			wireField:   fm.Wire,
			codec:       cc,
			shape:       shape,
			hasDefault:  hasDefault,
			defaultVal:  normDefault,
		})
	}

	r.mappings[m.ID] = compiledMapping{id: m.ID, object: m.Object, fields: compiled}
	return nil
}

func normalizeFieldDefault(mappingID, domainField, wireField string, shape fieldShape, cc compiledCodec, defVal any) (any, error) {
	if cc == nil {
		_, isSlice := asNonByteSlice(defVal)
		if shape == fieldShapeArray && !isSlice {
			return nil, fmt.Errorf("bizpack: mapping %q array field %q default must be a slice, got %T", mappingID, domainField, defVal)
		}
		if shape == fieldShapeScalar && isSlice {
			return nil, fmt.Errorf("bizpack: mapping %q scalar field %q default cannot be a slice", mappingID, domainField)
		}
		return cloneValue(defVal), nil
	}
	wireVal, err := convertWithCodec(mappingID, domainField, wireField, shape, cc, defVal, true)
	if err != nil {
		return nil, fmt.Errorf("bizpack: invalid default on %w", err)
	}
	normVal, err := convertWithCodec(mappingID, domainField, wireField, shape, cc, wireVal, false)
	if err != nil {
		return nil, fmt.Errorf("bizpack: invalid default on %w", err)
	}
	return normVal, nil
}

// HasMapping reports whether mappingID is registered.
func (r *Registry) HasMapping(mappingID string) bool {
	if r == nil {
		return false
	}
	_, ok := r.mappings[mappingID]
	return ok
}

func (r *Registry) lookupMapping(mappingID string) (compiledMapping, error) {
	if r == nil {
		return compiledMapping{}, fmt.Errorf("bizpack: nil codec registry")
	}
	m, ok := r.mappings[mappingID]
	if !ok {
		return compiledMapping{}, fmt.Errorf("bizpack: unknown mapping %q", mappingID)
	}
	return m, nil
}

// EncodeObject converts a domain object map into a newly allocated wire object map according to mappingID.
func (r *Registry) EncodeObject(mappingID string, domainObj map[string]any) (map[string]any, error) {
	m, err := r.lookupMapping(mappingID)
	if err != nil {
		return nil, err
	}
	if domainObj == nil {
		return nil, fmt.Errorf("bizpack: mapping %q: nil domain object", mappingID)
	}
	out := make(map[string]any, len(m.fields))
	for _, fm := range m.fields {
		rawVal, exists := domainObj[fm.domainField]
		if !exists {
			continue
		}
		converted, err := evalFieldMapping(mappingID, fm, rawVal, true)
		if err != nil {
			return nil, err
		}
		out[fm.wireField] = converted
	}
	return out, nil
}

// DecodeObject converts a wire object map into a newly allocated domain object map according to mappingID.
func (r *Registry) DecodeObject(mappingID string, wireObj map[string]any) (map[string]any, error) {
	m, err := r.lookupMapping(mappingID)
	if err != nil {
		return nil, err
	}
	if wireObj == nil {
		return nil, fmt.Errorf("bizpack: mapping %q: nil wire object", mappingID)
	}
	out := make(map[string]any, len(m.fields))
	for _, fm := range m.fields {
		rawVal, exists := wireObj[fm.wireField]
		if !exists {
			if fm.hasDefault {
				out[fm.domainField] = cloneValue(fm.defaultVal)
			}
			continue
		}
		converted, err := evalFieldMapping(mappingID, fm, rawVal, false)
		if err != nil {
			return nil, err
		}
		out[fm.domainField] = converted
	}
	return out, nil
}

func evalFieldMapping(mappingID string, fm compiledFieldMapping, rawVal any, encode bool) (any, error) {
	if rawVal == nil {
		return nil, nil
	}
	if fm.codec == nil {
		return cloneValue(rawVal), nil
	}
	return convertWithCodec(mappingID, fm.domainField, fm.wireField, fm.shape, fm.codec, rawVal, encode)
}

func convertWithCodec(mappingID, domainField, wireField string, shape fieldShape, cc compiledCodec, rawVal any, encode bool) (any, error) {
	rv, isSlice := asNonByteSlice(rawVal)
	switch shape {
	case fieldShapeArray:
		if !isSlice {
			return nil, fmt.Errorf("mapping %q field %q (wire %q): expected array slice, got %T", mappingID, domainField, wireField, rawVal)
		}
		return convertSliceElements(mappingID, domainField, wireField, cc, rv, encode)
	case fieldShapeScalar:
		if isSlice {
			return nil, fmt.Errorf("mapping %q field %q (wire %q): unexpected slice %T for non-array field", mappingID, domainField, wireField, rawVal)
		}
		return applyCodecOnce(mappingID, domainField, wireField, cc, rawVal, encode)
	default:
		if isSlice {
			return convertSliceElements(mappingID, domainField, wireField, cc, rv, encode)
		}
		return applyCodecOnce(mappingID, domainField, wireField, cc, rawVal, encode)
	}
}

func convertSliceElements(mappingID, domainField, wireField string, cc compiledCodec, rv reflect.Value, encode bool) ([]any, error) {
	n := rv.Len()
	out := make([]any, n)
	for i := 0; i < n; i++ {
		elem := rv.Index(i).Interface()
		var converted any
		var err error
		if encode {
			converted, err = cc.encode(elem)
		} else {
			converted, err = cc.decode(elem)
		}
		if err != nil {
			return nil, fmt.Errorf("mapping %q field %q (wire %q)[%d]: %w", mappingID, domainField, wireField, i, err)
		}
		out[i] = converted
	}
	return out, nil
}

func applyCodecOnce(mappingID, domainField, wireField string, cc compiledCodec, val any, encode bool) (any, error) {
	var out any
	var err error
	if encode {
		out, err = cc.encode(val)
	} else {
		out, err = cc.decode(val)
	}
	if err != nil {
		return nil, fmt.Errorf("mapping %q field %q (wire %q): %w", mappingID, domainField, wireField, err)
	}
	return out, nil
}

func asNonByteSlice(v any) (reflect.Value, bool) {
	if v == nil {
		return reflect.Value{}, false
	}
	if _, isBytes := v.([]byte); isBytes {
		return reflect.Value{}, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return reflect.Value{}, false
	}
	return rv, true
}

func cloneValue(v any) any {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string, bool, int, int64, int32, int16, int8, uint, uint64, uint32, uint16, uint8, float64, float32, json.Number:
		return val
	case Decimal:
		if val.coef == nil {
			return Decimal{}
		}
		return Decimal{coef: new(big.Int).Set(val.coef), scale: val.scale}
	case []byte:
		if val == nil {
			return []byte(nil)
		}
		cp := make([]byte, len(val))
		copy(cp, val)
		return cp
	case []any:
		if val == nil {
			return []any(nil)
		}
		cp := make([]any, len(val))
		for i, elem := range val {
			cp[i] = cloneValue(elem)
		}
		return cp
	case map[string]any:
		if val == nil {
			return map[string]any(nil)
		}
		cp := make(map[string]any, len(val))
		for k, elem := range val {
			cp[k] = cloneValue(elem)
		}
		return cp
	}
	return cloneReflectContainer(reflect.ValueOf(v))
}

func cloneReflectContainer(rv reflect.Value) any {
	switch rv.Kind() {
	case reflect.Slice:
		if rv.IsNil() {
			return rv.Interface()
		}
		cp := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			if cloned := cloneValue(rv.Index(i).Interface()); cloned != nil {
				cp.Index(i).Set(reflect.ValueOf(cloned))
			}
		}
		return cp.Interface()
	case reflect.Map:
		if rv.IsNil() {
			return rv.Interface()
		}
		cp := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			kv := reflectElemOrZero(cloneValue(iter.Key().Interface()), rv.Type().Key())
			vv := reflectElemOrZero(cloneValue(iter.Value().Interface()), rv.Type().Elem())
			cp.SetMapIndex(kv, vv)
		}
		return cp.Interface()
	default:
		return rv.Interface()
	}
}

func reflectElemOrZero(v any, t reflect.Type) reflect.Value {
	if v == nil {
		return reflect.Zero(t)
	}
	return reflect.ValueOf(v)
}
