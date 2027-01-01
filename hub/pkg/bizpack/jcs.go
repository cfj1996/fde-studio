package bizpack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// CanonicalBundleJSON returns the deterministic RFC 8785 (JCS) JSON bytes for p
// without mutating the caller's Pack.
func CanonicalBundleJSON(p *Pack) ([]byte, error) {
	norm, err := normalizePackClone(p)
	if err != nil {
		return nil, err
	}
	return marshalJCS(norm)
}

func normalizePackClone(p *Pack) (*Pack, error) {
	if p == nil {
		return nil, errors.New("bizpack: pack is nil")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("bizpack: marshal pack for canonical clone: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var clone Pack
	if err := dec.Decode(&clone); err != nil {
		return nil, fmt.Errorf("bizpack: decode pack clone: %w", err)
	}
	if err := normalizePackInPlace(&clone); err != nil {
		return nil, err
	}
	return &clone, nil
}

func normalizePackInPlace(p *Pack) error {
	p.Sources = nil
	p.Manifest.Includes = nil
	p.Manifest.Auth.RequiredScopes = dedupSortStrings(p.Manifest.Auth.RequiredScopes)
	if err := sortSliceByID(p.Manifest.Scope, func(s ScopeItem) string { return s.ID }); err != nil {
		return err
	}
	for k, exp := range p.Manifest.Exports {
		exp.Symbols = dedupSortStrings(exp.Symbols)
		p.Manifest.Exports[k] = exp
	}

	p.Shared = ensureNonNil(p.Shared)
	p.Requests = ensureNonNil(p.Requests)
	p.UploadChannels = ensureNonNil(p.UploadChannels)
	p.ValueSets = ensureNonNil(p.ValueSets)
	p.Objects = ensureNonNil(p.Objects)
	p.Mappings = ensureNonNil(p.Mappings)
	p.Operations = ensureNonNil(p.Operations)
	p.UISections = ensureNonNil(p.UISections)
	p.Evidence = ensureNonNil(p.Evidence)
	p.Conflicts = ensureNonNil(p.Conflicts)

	normalizeLayerResources(p)

	if err := sortTopLevelLayers(p); err != nil {
		return err
	}
	return nil
}

func normalizeLayerResources(p *Pack) {
	for i := range p.Shared {
		for k, t := range p.Shared[i].Types {
			normalizeSchema(&t)
			p.Shared[i].Types[k] = t
		}
	}
	for i := range p.Requests {
		p.Requests[i].Evidence = dedupSortStrings(p.Requests[i].Evidence)
		normalizeSchema(p.Requests[i].Params)
		if p.Requests[i].Response != nil {
			normalizeSchema(p.Requests[i].Response.DataSchema)
		}
	}
	for i := range p.UploadChannels {
		p.UploadChannels[i].Accept = dedupSortStrings(p.UploadChannels[i].Accept)
		p.UploadChannels[i].Evidence = dedupSortStrings(p.UploadChannels[i].Evidence)
	}
	for i := range p.ValueSets {
		p.ValueSets[i].Evidence = dedupSortStrings(p.ValueSets[i].Evidence)
	}
	for i := range p.Objects {
		p.Objects[i].Evidence = dedupSortStrings(p.Objects[i].Evidence)
		for k, f := range p.Objects[i].Fields {
			normalizeSchema(&f)
			p.Objects[i].Fields[k] = f
		}
	}
	for i := range p.Mappings {
		p.Mappings[i].Evidence = dedupSortStrings(p.Mappings[i].Evidence)
	}
	for i := range p.Operations {
		normalizeOperation(&p.Operations[i])
	}
}

func normalizeOperation(op *Operation) {
	op.PermissionKeys.AllOf = dedupSortStrings(op.PermissionKeys.AllOf)
	op.PermissionKeys.AnyOf = dedupSortStrings(op.PermissionKeys.AnyOf)
	op.Evidence = dedupSortStrings(op.Evidence)
	normalizeSchema(op.Input)
	normalizeSchema(op.OutputSchema)
	for i := range op.Effects {
		op.Effects[i].Aspects = dedupSortStrings(op.Effects[i].Aspects)
	}
	for i := range op.Rules {
		op.Rules[i].Evidence = dedupSortStrings(op.Rules[i].Evidence)
	}
	if op.Commit != nil {
		op.Commit.DependsOn = dedupSortStrings(op.Commit.DependsOn)
		op.Commit.PreserveAssert = dedupSortStrings(op.Commit.PreserveAssert)
	}
	for i := range op.Compose {
		op.Compose[i].DependsOn = dedupSortStrings(op.Compose[i].DependsOn)
	}
}

func normalizeSchema(s *SchemaDef) {
	if s == nil {
		return
	}
	s.Required = dedupSortStrings(s.Required)
	for k, prop := range s.Properties {
		normalizeSchema(&prop)
		s.Properties[k] = prop
	}
	if s.Items != nil {
		normalizeSchema(s.Items)
	}
}

func sortTopLevelLayers(p *Pack) error {
	if err := sortSliceByID(p.Shared, func(v Shared) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.Requests, func(v Request) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.UploadChannels, func(v UploadChannel) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.ValueSets, func(v ValueSet) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.Objects, func(v Object) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.Mappings, func(v Mapping) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.Operations, func(v Operation) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.UISections, func(v UISection) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.UIViews, func(v UIView) string { return v.ID }); err != nil {
		return err
	}
	if err := sortSliceByID(p.Evidence, func(v Evidence) string { return v.ID }); err != nil {
		return err
	}
	return sortSliceByID(p.Conflicts, func(v Conflict) string { return v.ID })
}

func ensureNonNil[T any](s []T) []T {
	if s == nil {
		return make([]T, 0)
	}
	return s
}

func dedupSortStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	cp := make([]string, len(in))
	copy(cp, in)
	sort.Strings(cp)
	out := cp[:0]
	for _, s := range cp {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

func sortSliceByID[T any](items []T, idFn func(T) string) error {
	if len(items) <= 1 {
		return nil
	}
	sort.SliceStable(items, func(i, j int) bool {
		return idFn(items[i]) < idFn(items[j])
	})
	hasTie := false
	for i := 1; i < len(items); i++ {
		if idFn(items[i-1]) == idFn(items[i]) {
			hasTie = true
			break
		}
	}
	if !hasTie {
		return nil
	}
	type keyed struct {
		item T
		id   string
		jcs  []byte
	}
	wrapped := make([]keyed, len(items))
	for i, it := range items {
		b, err := marshalJCS(it)
		if err != nil {
			return err
		}
		wrapped[i] = keyed{item: it, id: idFn(it), jcs: b}
	}
	sort.Slice(wrapped, func(i, j int) bool {
		if wrapped[i].id != wrapped[j].id {
			return wrapped[i].id < wrapped[j].id
		}
		return bytes.Compare(wrapped[i].jcs, wrapped[j].jcs) < 0
	})
	for i, w := range wrapped {
		items[i] = w.item
	}
	return nil
}

// marshalJCS encodes any JSON-compatible Go value according to RFC 8785 (JCS).
func marshalJCS(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("bizpack: jcs marshal: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, fmt.Errorf("bizpack: jcs decode AST: %w", err)
	}
	var buf bytes.Buffer
	if err := writeJCSValue(&buf, generic); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJCSValue(buf *bytes.Buffer, v any) error {
	switch val := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if val {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeJCSString(buf, val)
	case json.Number:
		return writeJCSNumber(buf, string(val))
	case float64:
		s, err := formatJCSFloat(val)
		if err != nil {
			return err
		}
		buf.WriteString(s)
	case []any:
		buf.WriteByte('[')
		for i, elem := range val {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJCSValue(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareUTF16(keys[i], keys[j]) < 0
		})
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJCSString(buf, k)
			buf.WriteByte(':')
			if err := writeJCSValue(buf, val[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("bizpack: unsupported JCS value type %T", v)
	}
	return nil
}

func writeJCSString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r >= 0 && r < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

const maxSafeJCSInt int64 = (1 << 53) - 1 // 9007199254740991

func writeJCSNumber(buf *bytes.Buffer, numStr string) error {
	if !strings.ContainsAny(numStr, ".eE") {
		iv, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return fmt.Errorf("bizpack: integer %q exceeds IEEE 754 safe integer range: %w", numStr, err)
		}
		if iv > maxSafeJCSInt || iv < -maxSafeJCSInt {
			return fmt.Errorf("bizpack: integer %q exceeds IEEE 754 safe integer range [-(2^53-1), 2^53-1]", numStr)
		}
		if iv == 0 {
			buf.WriteByte('0')
			return nil
		}
		buf.WriteString(strconv.FormatInt(iv, 10))
		return nil
	}
	f, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return fmt.Errorf("bizpack: invalid JCS number %q: %w", numStr, err)
	}
	formatted, err := formatJCSFloat(f)
	if err != nil {
		return err
	}
	buf.WriteString(formatted)
	return nil
}

// formatJCSFloat formats an IEEE 754 binary64 number per RFC 8785 §3.2.2.3 (ES2015 Number::toString).
func formatJCSFloat(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("bizpack: non-finite number %v not allowed in JCS", f)
	}
	if f == 0 {
		return "0", nil
	}
	neg := f < 0
	if neg {
		f = -f
	}
	raw := strconv.FormatFloat(f, 'e', -1, 64)
	eIdx := strings.IndexByte(raw, 'e')
	mantissa := raw[:eIdx]
	exp, err := strconv.Atoi(raw[eIdx+1:])
	if err != nil {
		return "", fmt.Errorf("bizpack: parse float exponent %q: %w", raw, err)
	}
	digits := strings.ReplaceAll(mantissa, ".", "")
	k := len(digits)
	n := exp + 1

	var body string
	switch {
	case k <= n && n <= 21:
		body = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		body = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		body = "0." + strings.Repeat("0", -n) + digits
	default:
		expSign := "+"
		absExp := exp
		if absExp < 0 {
			expSign = "-"
			absExp = -absExp
		}
		if k == 1 {
			body = digits + "e" + expSign + strconv.Itoa(absExp)
		} else {
			body = digits[:1] + "." + digits[1:] + "e" + expSign + strconv.Itoa(absExp)
		}
	}
	if neg {
		return "-" + body, nil
	}
	return body, nil
}

func compareUTF16(a, b string) int {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	limit := len(ua)
	if len(ub) < limit {
		limit = len(ub)
	}
	for i := 0; i < limit; i++ {
		if ua[i] != ub[i] {
			if ua[i] < ub[i] {
				return -1
			}
			return 1
		}
	}
	if len(ua) < len(ub) {
		return -1
	}
	if len(ua) > len(ub) {
		return 1
	}
	return 0
}
