package bizpack

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

const (
	maxDecimalInputLen = 256
	maxDecimalScale    = 128
)

var bigTen = big.NewInt(10)

// Decimal represents an exact base-10 decimal value (coef * 10^-scale) without IEEE-754 float conversion.
type Decimal struct {
	coef  *big.Int
	scale int
}

func mustCheckDecimalScale(scale int) {
	if scale < 0 || scale > maxDecimalScale {
		panic(fmt.Sprintf("bizpack: decimal scale %d out of range [0, %d]", scale, maxDecimalScale))
	}
}

func pow10Big(n int) *big.Int {
	mustCheckDecimalScale(n)
	if n == 0 {
		return big.NewInt(1)
	}
	return new(big.Int).Exp(bigTen, big.NewInt(int64(n)), nil)
}

func newNormalizedDecimal(coef *big.Int, scale int) Decimal {
	mustCheckDecimalScale(scale)
	if coef == nil || coef.Sign() == 0 {
		return Decimal{coef: big.NewInt(0), scale: 0}
	}
	c := new(big.Int).Set(coef)
	quo := new(big.Int)
	rem := new(big.Int)
	for scale > 0 {
		quo.QuoRem(c, bigTen, rem)
		if rem.Sign() != 0 {
			break
		}
		c.Set(quo)
		scale--
	}
	return Decimal{coef: c, scale: scale}
}

func (d Decimal) coefOrZero() (*big.Int, int) {
	mustCheckDecimalScale(d.scale)
	if d.coef == nil || d.coef.Sign() == 0 {
		return big.NewInt(0), 0
	}
	return d.coef, d.scale
}

// ParseDecimal strictly parses an exact decimal string (`^[+-]?[0-9]+(\.[0-9]+)?$`).
// It rejects empty strings, surrounding whitespace, NaN, Inf, scientific notation, and malformed dots.
func ParseDecimal(s string) (Decimal, error) {
	if s == "" {
		return Decimal{}, fmt.Errorf("bizpack: empty decimal string")
	}
	if len(s) > maxDecimalInputLen {
		return Decimal{}, fmt.Errorf("bizpack: decimal string exceeds max length %d", maxDecimalInputLen)
	}

	idx := 0
	neg := false
	switch s[0] {
	case '+':
		idx = 1
	case '-':
		neg = true
		idx = 1
	}
	if idx >= len(s) {
		return Decimal{}, fmt.Errorf("bizpack: invalid decimal %q", s)
	}

	dotPos := -1
	for i := idx; i < len(s); i++ {
		ch := s[i]
		if ch == '.' {
			if dotPos >= 0 {
				return Decimal{}, fmt.Errorf("bizpack: invalid decimal %q (multiple decimal points)", s)
			}
			dotPos = i
			continue
		}
		if ch < '0' || ch > '9' {
			return Decimal{}, fmt.Errorf("bizpack: invalid character %q in decimal %q", ch, s)
		}
	}

	var intPart, fracPart string
	if dotPos < 0 {
		intPart = s[idx:]
	} else {
		intPart = s[idx:dotPos]
		fracPart = s[dotPos+1:]
		if len(fracPart) == 0 {
			return Decimal{}, fmt.Errorf("bizpack: invalid decimal %q (missing fractional digits)", s)
		}
	}
	if len(intPart) == 0 {
		return Decimal{}, fmt.Errorf("bizpack: invalid decimal %q (missing integer digits)", s)
	}
	if len(fracPart) > maxDecimalScale {
		return Decimal{}, fmt.Errorf("bizpack: decimal %q exceeds max scale %d", s, maxDecimalScale)
	}

	coef, ok := new(big.Int).SetString(intPart+fracPart, 10)
	if !ok {
		return Decimal{}, fmt.Errorf("bizpack: failed to parse decimal %q", s)
	}
	if neg && coef.Sign() != 0 {
		coef.Neg(coef)
	}
	return newNormalizedDecimal(coef, len(fracPart)), nil
}

// DecimalFromScaledInt constructs a Decimal equal to v * 10^-scale (e.g., 1999, scale=2 -> 19.99).
// It panics if scale is outside [0, maxDecimalScale].
func DecimalFromScaledInt(v int64, scale int) Decimal {
	mustCheckDecimalScale(scale)
	return newNormalizedDecimal(big.NewInt(v), scale)
}

// Scale returns the normalized fractional digit count (>= 0) of d.
func (d Decimal) Scale() int {
	_, sc := d.coefOrZero()
	return sc
}

// String returns the canonical normalized decimal string (trailing fractional zeros stripped, "-0" -> "0").
func (d Decimal) String() string {
	c, sc := d.coefOrZero()
	if c.Sign() == 0 {
		return "0"
	}
	absStr := new(big.Int).Abs(c).String()
	return formatSignedDigits(c.Sign() < 0, absStr, sc)
}

// FormatScale formats d with an exact fixed number of fractional digits.
// If d has more significant fractional digits than scale, an error is returned instead of truncating.
func (d Decimal) FormatScale(scale int) (string, error) {
	if scale < 0 || scale > maxDecimalScale {
		return "", fmt.Errorf("bizpack: invalid decimal scale %d", scale)
	}
	c, sc := d.coefOrZero()
	if sc > scale {
		return "", fmt.Errorf("bizpack: decimal %q exceeds target scale %d", d.String(), scale)
	}
	if c.Sign() == 0 {
		if scale == 0 {
			return "0", nil
		}
		return "0." + strings.Repeat("0", scale), nil
	}
	absStr := new(big.Int).Abs(c).String()
	if pad := scale - sc; pad > 0 {
		absStr += strings.Repeat("0", pad)
	}
	return formatSignedDigits(c.Sign() < 0, absStr, scale), nil
}

func formatSignedDigits(neg bool, absDigits string, scale int) string {
	sign := ""
	if neg {
		sign = "-"
	}
	if scale == 0 {
		return sign + absDigits
	}
	if len(absDigits) <= scale {
		return sign + "0." + strings.Repeat("0", scale-len(absDigits)) + absDigits
	}
	split := len(absDigits) - scale
	return sign + absDigits[:split] + "." + absDigits[split:]
}

// Cmp compares d and other numerically, returning -1 if d < other, 0 if d == other, or +1 if d > other.
func (d Decimal) Cmp(other Decimal) int {
	c1, s1 := d.coefOrZero()
	c2, s2 := other.coefOrZero()
	if s1 == s2 {
		return c1.Cmp(c2)
	}
	if s1 < s2 {
		lhs := new(big.Int).Mul(c1, pow10Big(s2-s1))
		return lhs.Cmp(c2)
	}
	rhs := new(big.Int).Mul(c2, pow10Big(s1-s2))
	return c1.Cmp(rhs)
}

// ScaleByInt computes d * factor as an exact int64 for a positive factor.
// It returns an error if factor <= 0, the product is not an exact integer, or it overflows int64.
func (d Decimal) ScaleByInt(factor int64) (int64, error) {
	if factor <= 0 {
		return 0, fmt.Errorf("bizpack: scale factor must be positive, got %d", factor)
	}
	c, sc := d.coefOrZero()
	num := new(big.Int).Mul(c, big.NewInt(factor))
	if sc > 0 {
		denom := pow10Big(sc)
		rem := new(big.Int)
		num.QuoRem(num, denom, rem)
		if rem.Sign() != 0 {
			return 0, fmt.Errorf("bizpack: decimal %q scaled by %d is not an exact integer", d.String(), factor)
		}
	}
	if !num.IsInt64() {
		return 0, fmt.Errorf("bizpack: decimal %q scaled by %d overflows int64", d.String(), factor)
	}
	return num.Int64(), nil
}

// MarshalJSON serializes Decimal as an exact base-10 JSON string (never "{}" or float).
func (d Decimal) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

// UnmarshalJSON parses Decimal strictly from a quoted JSON decimal string, rejecting floats/numbers/null/objects.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) < 2 || trimmed[0] != '"' || trimmed[len(trimmed)-1] != '"' {
		return fmt.Errorf("bizpack: Decimal JSON value must be a quoted decimal string, got %s", trimmed)
	}
	var raw string
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return fmt.Errorf("bizpack: invalid Decimal JSON string: %w", err)
	}
	parsed, err := ParseDecimal(raw)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}
