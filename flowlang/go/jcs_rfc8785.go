package flowlang

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// CanonicalizeJCS serializes valid JSON bytes into strict RFC 8785 JSON Canonicalization Scheme (JCS).
// It preserves <, >, & unescaped, sorts object keys by UTF-16 code unit order, and formats numbers
// deterministically per ES6 / RFC 8785 (preserving lossless 64-bit integer literals).
func CanonicalizeJCS(raw []byte) ([]byte, error) {
	return canonicalizeJCS(raw)
}

func canonicalizeJCS(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeJCSValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJCSValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		return writeJCSNumber(buf, x.String())
	case float64:
		s, err := formatES6Float(x)
		if err != nil {
			return err
		}
		buf.WriteString(s)
	case int64:
		buf.WriteString(strconv.FormatInt(x, 10))
	case int:
		buf.WriteString(strconv.Itoa(x))
	case string:
		writeJCSString(buf, x)
	case []any:
		buf.WriteByte('[')
		for i, elem := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJCSValue(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		return writeJCSObject(buf, x)
	default:
		writeJCSString(buf, fmt.Sprint(x))
	}
	return nil
}

func writeJCSObject(buf *bytes.Buffer, obj map[string]any) error {
	keys := make([]string, 0, len(obj))
	for k := range obj {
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
		if err := writeJCSValue(buf, obj[k]); err != nil {
			return err
		}
	}
	buf.WriteByte('}')
	return nil
}

// compareUTF16 compares two UTF-8 strings by their UTF-16 code unit sequence (RFC 8785 Section 3.2.3).
func compareUTF16(a, b string) int {
	u1 := utf16.Encode([]rune(a))
	u2 := utf16.Encode([]rune(b))
	n := len(u1)
	if len(u2) < n {
		n = len(u2)
	}
	for i := 0; i < n; i++ {
		if u1[i] < u2[i] {
			return -1
		}
		if u1[i] > u2[i] {
			return 1
		}
	}
	if len(u1) < len(u2) {
		return -1
	}
	if len(u1) > len(u2) {
		return 1
	}
	return 0
}

// writeJCSString encodes a string strictly per RFC 8785 Section 3.2.2.2 (zero HTML escaping).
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
		case '\t':
			buf.WriteString(`\t`)
		case '\n':
			buf.WriteString(`\n`)
		case '\f':
			buf.WriteString(`\f`)
		case '\r':
			buf.WriteString(`\r`)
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

// writeJCSNumber formats a JSON number deterministically per RFC 8785 Section 3.2.2.3 (ES6 rules),
// while preserving lossless 64-bit integer literals without IEEE-754 float64 truncation.
func writeJCSNumber(buf *bytes.Buffer, raw string) error {
	if !strings.ContainsAny(raw, ".eE") {
		if iv, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if iv == 0 {
				buf.WriteByte('0')
				return nil
			}
			buf.WriteString(strconv.FormatInt(iv, 10))
			return nil
		}
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fmt.Errorf("jcs: invalid number %q: %w", raw, err)
	}
	formatted, err := formatES6Float(f)
	if err != nil {
		return err
	}
	buf.WriteString(formatted)
	return nil
}

// formatES6Float formats an IEEE-754 double per ECMAScript Number::toString(x, 10) / RFC 8785.
func formatES6Float(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("jcs: non-finite number %v is not valid JSON", f)
	}
	if f == 0 {
		return "0", nil
	}
	neg := f < 0
	if neg {
		f = -f
	}
	sci := strconv.FormatFloat(f, 'e', -1, 64)
	mantPart, expPart, _ := strings.Cut(sci, "e")
	digits := strings.ReplaceAll(mantPart, ".", "")
	expVal, err := strconv.Atoi(expPart)
	if err != nil {
		return "", err
	}
	n := expVal + 1 // value = 0.<digits> * 10^n
	k := len(digits)

	var sb strings.Builder
	if neg {
		sb.WriteByte('-')
	}
	switch {
	case k <= n && n <= 21:
		sb.WriteString(digits)
		for i := 0; i < n-k; i++ {
			sb.WriteByte('0')
		}
	case 0 < n && n <= 21:
		sb.WriteString(digits[:n])
		sb.WriteByte('.')
		sb.WriteString(digits[n:])
	case -6 < n && n <= 0:
		sb.WriteString("0.")
		for i := 0; i < -n; i++ {
			sb.WriteByte('0')
		}
		sb.WriteString(digits)
	default:
		sb.WriteByte(digits[0])
		if k > 1 {
			sb.WriteByte('.')
			sb.WriteString(digits[1:])
		}
		sb.WriteByte('e')
		if expVal >= 0 {
			sb.WriteByte('+')
			sb.WriteString(strconv.Itoa(expVal))
		} else {
			sb.WriteString(strconv.Itoa(expVal))
		}
	}
	return sb.String(), nil
}
