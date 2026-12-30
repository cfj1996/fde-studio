package bizpack

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"time"
	_ "time/tzdata"
)

type compiledCodec interface {
	encode(domainVal any) (any, error)
	decode(wireVal any) (any, error)
}

// Registry indexes all shared codecs and object wire mappings declared in a Pack.
type Registry struct {
	codecs   map[string]compiledCodec
	mappings map[string]Mapping
}

// NewRegistry compiles and indexes all shared codecs and mappings from p.
func NewRegistry(p *Pack) (*Registry, error) {
	reg := &Registry{
		codecs:   make(map[string]compiledCodec),
		mappings: make(map[string]Mapping),
	}
	if p == nil {
		return reg, nil
	}
	for _, s := range p.Shared {
		if err := reg.registerSharedCodecs(s); err != nil {
			return nil, err
		}
	}
	for _, m := range p.Mappings {
		if err := reg.registerMapping(m); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (r *Registry) registerSharedCodecs(s Shared) error {
	for _, subKey := range sortedMapKeys(s.Codecs) {
		id := SharedCanonicalID(s.ID, subKey)
		if _, exists := r.codecs[id]; exists {
			return fmt.Errorf("bizpack: duplicate codec %q", id)
		}
		cc, err := compileCodec(id, s.Codecs[subKey])
		if err != nil {
			return err
		}
		r.codecs[id] = cc
	}
	return nil
}

func (r *Registry) registerMapping(m Mapping) error {
	if m.ID == "" {
		return fmt.Errorf("bizpack: mapping has empty id")
	}
	if _, exists := r.mappings[m.ID]; exists {
		return fmt.Errorf("bizpack: duplicate mapping %q", m.ID)
	}
	seenWire := make(map[string]string, len(m.Fields))
	for _, dk := range sortedMapKeys(m.Fields) {
		fm := m.Fields[dk]
		if fm.Wire == "" {
			return fmt.Errorf("bizpack: mapping %q field %q has empty wire field", m.ID, dk)
		}
		if prev, dup := seenWire[fm.Wire]; dup {
			return fmt.Errorf("bizpack: mapping %q has duplicate wire field %q (domain fields %q and %q)", m.ID, fm.Wire, prev, dk)
		}
		seenWire[fm.Wire] = dk
	}
	r.mappings[m.ID] = m
	return nil
}

// HasCodec reports whether codecID is registered.
func (r *Registry) HasCodec(codecID string) bool {
	return r != nil && r.codecs[codecID] != nil
}

// HasMapping reports whether mappingID is registered.
func (r *Registry) HasMapping(mappingID string) bool {
	if r == nil {
		return false
	}
	_, ok := r.mappings[mappingID]
	return ok
}

// EncodeValue converts a domain value into its wire representation using codecID.
func (r *Registry) EncodeValue(codecID string, domainVal any) (any, error) {
	cc, err := r.lookupCodec(codecID)
	if err != nil {
		return nil, err
	}
	return cc.encode(domainVal)
}

// DecodeValue converts a wire value into its domain representation using codecID.
func (r *Registry) DecodeValue(codecID string, wireVal any) (any, error) {
	cc, err := r.lookupCodec(codecID)
	if err != nil {
		return nil, err
	}
	return cc.decode(wireVal)
}

func (r *Registry) lookupCodec(codecID string) (compiledCodec, error) {
	if r == nil {
		return nil, fmt.Errorf("bizpack: nil codec registry")
	}
	cc, ok := r.codecs[codecID]
	if !ok {
		return nil, fmt.Errorf("bizpack: unknown codec %q", codecID)
	}
	return cc, nil
}

func (r *Registry) lookupMapping(mappingID string) (Mapping, error) {
	if r == nil {
		return Mapping{}, fmt.Errorf("bizpack: nil codec registry")
	}
	m, ok := r.mappings[mappingID]
	if !ok {
		return Mapping{}, fmt.Errorf("bizpack: unknown mapping %q", mappingID)
	}
	return m, nil
}

// EncodeObject converts a domain object map into a wire object map according to mappingID.
func (r *Registry) EncodeObject(mappingID string, domainObj map[string]any) (map[string]any, error) {
	m, err := r.lookupMapping(mappingID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(m.Fields))
	for _, domainField := range sortedMapKeys(m.Fields) {
		fm := m.Fields[domainField]
		rawVal, exists := domainObj[domainField]
		if !exists {
			continue
		}
		converted, err := r.convertFieldValue(mappingID, domainField, fm, rawVal, true)
		if err != nil {
			return nil, err
		}
		out[fm.Wire] = converted
	}
	return out, nil
}

// DecodeObject converts a wire object map into a domain object map according to mappingID.
func (r *Registry) DecodeObject(mappingID string, wireObj map[string]any) (map[string]any, error) {
	m, err := r.lookupMapping(mappingID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(m.Fields))
	for _, domainField := range sortedMapKeys(m.Fields) {
		fm := m.Fields[domainField]
		rawVal, exists := wireObj[fm.Wire]
		if !exists {
			if fm.Default != nil {
				out[domainField] = fm.Default
			}
			continue
		}
		converted, err := r.convertFieldValue(mappingID, domainField, fm, rawVal, false)
		if err != nil {
			return nil, err
		}
		out[domainField] = converted
	}
	return out, nil
}

func (r *Registry) convertFieldValue(mappingID, domainField string, fm FieldMapping, rawVal any, encode bool) (any, error) {
	if fm.Codec == "" {
		return rawVal, nil
	}
	cc, err := r.lookupCodec(fm.Codec)
	if err != nil {
		return nil, fmt.Errorf("bizpack: mapping %q field %q references unknown codec %q", mappingID, domainField, fm.Codec)
	}
	if rawVal == nil {
		return nil, nil
	}
	var out any
	if encode {
		out, err = cc.encode(rawVal)
	} else {
		out, err = cc.decode(rawVal)
	}
	if err != nil {
		return nil, fmt.Errorf("mapping %q field %q (wire %q): %w", mappingID, domainField, fm.Wire, err)
	}
	return out, nil
}

func compileCodec(id string, def CodecDef) (compiledCodec, error) {
	if len(def.Map) > 0 {
		return compileMapCodec(id, def)
	}
	switch {
	case def.Wire == "integer" && def.Domain == "decimal":
		return compileDecimalCodec(id, def)
	case def.Wire == "string" && def.Domain == "string":
		if def.Format != "" || def.TZ != "" || def.Scale != 0 || def.Factor != 0 {
			return nil, fmt.Errorf("bizpack: string identity codec %q cannot specify format/tz/scale/factor", id)
		}
		return &stringIdentityCodec{id: id}, nil
	case def.Wire == "string" && def.Domain == "timestamp":
		return compileDatetimeCodec(id, def)
	default:
		return nil, fmt.Errorf("bizpack: unsupported codec %q (wire=%q, domain=%q)", id, def.Wire, def.Domain)
	}
}

type decimalScaleCodec struct {
	id     string
	scale  int
	factor int64
}

func compileDecimalCodec(id string, def CodecDef) (*decimalScaleCodec, error) {
	if def.Scale < 0 || def.Scale > maxDecimalScale {
		return nil, fmt.Errorf("bizpack: codec %q has invalid scale %d", id, def.Scale)
	}
	if def.Factor < 0 {
		return nil, fmt.Errorf("bizpack: codec %q has negative factor %d", id, def.Factor)
	}
	if def.Format != "" || def.TZ != "" {
		return nil, fmt.Errorf("bizpack: decimal codec %q cannot specify format/tz", id)
	}
	factor := def.Factor
	if factor == 0 {
		p10 := pow10Big(def.Scale)
		if !p10.IsInt64() {
			return nil, fmt.Errorf("bizpack: codec %q default factor overflows int64", id)
		}
		factor = p10.Int64()
	}
	return &decimalScaleCodec{id: id, scale: def.Scale, factor: factor}, nil
}

func (c *decimalScaleCodec) encode(domainVal any) (any, error) {
	var d Decimal
	switch v := domainVal.(type) {
	case Decimal:
		d = v
	case string:
		parsed, err := ParseDecimal(v)
		if err != nil {
			return nil, fmt.Errorf("codec %q: %w", c.id, err)
		}
		d = parsed
	default:
		return nil, fmt.Errorf("codec %q: expected decimal string or Decimal, got %T", c.id, domainVal)
	}
	if _, err := d.FormatScale(c.scale); err != nil {
		return nil, fmt.Errorf("codec %q: %w", c.id, err)
	}
	scaled, err := d.ScaleByInt(c.factor)
	if err != nil {
		return nil, fmt.Errorf("codec %q: %w", c.id, err)
	}
	return scaled, nil
}

func (c *decimalScaleCodec) decode(wireVal any) (any, error) {
	wInt, err := coerceStrictInt64(wireVal)
	if err != nil {
		return nil, fmt.Errorf("codec %q: invalid wire integer: %w", c.id, err)
	}
	scaledNum := new(big.Int).Mul(big.NewInt(wInt), pow10Big(c.scale))
	quo, rem := new(big.Int), new(big.Int)
	quo.QuoRem(scaledNum, big.NewInt(c.factor), rem)
	if rem.Sign() != 0 {
		return nil, fmt.Errorf("codec %q: wire integer %d is not exact at scale %d with factor %d", c.id, wInt, c.scale, c.factor)
	}
	return newNormalizedDecimal(quo, c.scale).FormatScale(c.scale)
}

type biMapCodec struct {
	id           string
	wireType     string
	domainType   string
	wireToDomain map[any]any
	domainToWire map[any]any
}

func compileMapCodec(id string, def CodecDef) (*biMapCodec, error) {
	if !isSupportedMapType(def.Wire) || !isSupportedMapType(def.Domain) {
		return nil, fmt.Errorf("bizpack: codec %q map unsupported types (wire=%q, domain=%q)", id, def.Wire, def.Domain)
	}
	w2d := make(map[any]any, len(def.Map))
	d2w := make(map[any]any, len(def.Map))
	for _, rawKey := range sortedMapKeys(def.Map) {
		wireCanon, err := parseMapKeyByType(def.Wire, rawKey)
		if err != nil {
			return nil, fmt.Errorf("bizpack: codec %q invalid wire map key %q: %w", id, rawKey, err)
		}
		if _, dup := w2d[wireCanon]; dup {
			return nil, fmt.Errorf("bizpack: codec %q duplicate wire map key %v", id, wireCanon)
		}
		domainCanon, err := coerceMapScalar(def.Domain, def.Map[rawKey])
		if err != nil {
			return nil, fmt.Errorf("bizpack: codec %q invalid domain map value for key %q: %w", id, rawKey, err)
		}
		if prevWire, conflict := d2w[domainCanon]; conflict {
			return nil, fmt.Errorf("bizpack: codec %q has ambiguous many-to-one mapping for domain value %v (wire %v and %v)", id, domainCanon, prevWire, wireCanon)
		}
		w2d[wireCanon] = domainCanon
		d2w[domainCanon] = wireCanon
	}
	return &biMapCodec{id: id, wireType: def.Wire, domainType: def.Domain, wireToDomain: w2d, domainToWire: d2w}, nil
}

func (c *biMapCodec) decode(wireVal any) (any, error) {
	key, err := coerceMapScalar(c.wireType, wireVal)
	if err != nil {
		return nil, fmt.Errorf("codec %q: invalid wire value: %w", c.id, err)
	}
	val, ok := c.wireToDomain[key]
	if !ok {
		return nil, fmt.Errorf("codec %q: unmapped wire value %v", c.id, key)
	}
	return val, nil
}

func (c *biMapCodec) encode(domainVal any) (any, error) {
	key, err := coerceMapScalar(c.domainType, domainVal)
	if err != nil {
		return nil, fmt.Errorf("codec %q: invalid domain value: %w", c.id, err)
	}
	val, ok := c.domainToWire[key]
	if !ok {
		return nil, fmt.Errorf("codec %q: unmapped domain value %v", c.id, key)
	}
	return val, nil
}

type stringIdentityCodec struct{ id string }

func (c *stringIdentityCodec) decode(wireVal any) (any, error) {
	return requireString(c.id, "wire", wireVal)
}

func (c *stringIdentityCodec) encode(domainVal any) (any, error) {
	return requireString(c.id, "domain", domainVal)
}

func requireString(codecID, side string, v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("codec %q: expected %s string, got %T", codecID, side, v)
	}
	return s, nil
}

type datetimeCodec struct {
	id     string
	format string
	loc    *time.Location
}

func compileDatetimeCodec(id string, def CodecDef) (*datetimeCodec, error) {
	if def.Format == "" || def.TZ == "" {
		return nil, fmt.Errorf("bizpack: datetime codec %q requires non-empty format and tz", id)
	}
	loc, err := time.LoadLocation(def.TZ)
	if err != nil {
		return nil, fmt.Errorf("bizpack: datetime codec %q invalid tz %q: %w", id, def.TZ, err)
	}
	return &datetimeCodec{id: id, format: def.Format, loc: loc}, nil
}

func (c *datetimeCodec) decode(wireVal any) (any, error) {
	s, err := requireString(c.id, "wire datetime", wireVal)
	if err != nil {
		return nil, err
	}
	t, err := time.ParseInLocation(c.format, s, c.loc)
	if err != nil {
		return nil, fmt.Errorf("codec %q: parse wire datetime %q: %w", c.id, s, err)
	}
	if t.Nanosecond() != 0 {
		return t.Format(time.RFC3339Nano), nil
	}
	return t.Format(time.RFC3339), nil
}

func (c *datetimeCodec) encode(domainVal any) (any, error) {
	s, err := requireString(c.id, "domain RFC3339", domainVal)
	if err != nil {
		return nil, err
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil, fmt.Errorf("codec %q: parse domain RFC3339 timestamp %q: %w", c.id, s, err)
	}
	return t.In(c.loc).Format(c.format), nil
}

func isSupportedMapType(t string) bool {
	return t == "integer" || t == "string" || t == "boolean"
}

func parseMapKeyByType(t, raw string) (any, error) {
	switch t {
	case "string":
		return raw, nil
	case "integer":
		return strconv.ParseInt(raw, 10, 64)
	case "boolean":
		if raw == "true" || raw == "false" {
			return raw == "true", nil
		}
		return nil, fmt.Errorf("expected boolean key 'true' or 'false', got %q", raw)
	default:
		return nil, fmt.Errorf("unsupported map key type %q", t)
	}
}

func coerceMapScalar(t string, v any) (any, error) {
	switch t {
	case "integer":
		return coerceStrictInt64(v)
	case "string":
		if s, ok := v.(string); ok {
			return s, nil
		}
		return nil, fmt.Errorf("expected string, got %T", v)
	case "boolean":
		if b, ok := v.(bool); ok {
			return b, nil
		}
		return nil, fmt.Errorf("expected boolean, got %T", v)
	default:
		return nil, fmt.Errorf("unsupported scalar type %q", t)
	}
}

func coerceStrictInt64(v any) (int64, error) {
	if v == nil {
		return 0, fmt.Errorf("expected integer, got <nil>")
	}
	if n, ok := v.(json.Number); ok {
		parsed, err := strconv.ParseInt(string(n), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("json.Number %q is not an exact int64: %w", string(n), err)
		}
		return parsed, nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if rv.Uint() > math.MaxInt64 {
			return 0, fmt.Errorf("uint %d overflows int64", rv.Uint())
		}
		return int64(rv.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return 0, fmt.Errorf("floating-point %T is forbidden for integer codec", v)
	default:
		return 0, fmt.Errorf("expected integer, got %T", v)
	}
}
