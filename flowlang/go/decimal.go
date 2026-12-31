package flowlang

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// RoundingMode configures deterministic decimal rounding on division and Round().
type RoundingMode string

const (
	RoundHalfUp   RoundingMode = "half_up"
	RoundHalfEven RoundingMode = "half_even"
)

var (
	// ErrDivisionByZero is returned when dividing or taking modulo by zero.
	ErrDivisionByZero = errors.New("flowlang: division by zero")
	// ErrInvalidDecimal is returned when parsing an invalid decimal string.
	ErrInvalidDecimal = errors.New("flowlang: invalid decimal")

	bigZero = big.NewInt(0)
	bigOne  = big.NewInt(1)
	bigTwo  = big.NewInt(2)
	bigTen  = big.NewInt(10)
)

// Decimal is an immutable arbitrary-precision base-10 number represented as coeff * 10^(-scale).
type Decimal struct {
	coeff *big.Int
	scale int32
}

// DecimalFromInt constructs an exact Decimal from an int64.
func DecimalFromInt(n int64) Decimal {
	return Decimal{coeff: big.NewInt(n), scale: 0}
}

// ParseDecimal parses a base-10 decimal string (e.g. "10.00", "-0.5", "42") without float64.
func ParseDecimal(raw string) (Decimal, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Decimal{}, fmt.Errorf("%w: empty string", ErrInvalidDecimal)
	}
	neg := false
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		neg = true
		s = s[1:]
	}
	if s == "" {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}
	intPart, fracPart, hasDot := strings.Cut(s, ".")
	if hasDot && strings.Contains(fracPart, ".") {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}
	if (intPart == "" && fracPart == "") || !isAllDigits(intPart) || !isAllDigits(fracPart) {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}
	if hasDot && fracPart == "" {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}
	digits := intPart + fracPart
	coeff, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return Decimal{}, fmt.Errorf("%w: %q", ErrInvalidDecimal, raw)
	}
	if neg && coeff.Sign() != 0 {
		coeff.Neg(coeff)
	}
	return Decimal{coeff: coeff, scale: int32(len(fracPart))}, nil
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (d Decimal) normCoeff() *big.Int {
	if d.coeff == nil {
		return bigZero
	}
	return d.coeff
}

// Scale returns the fractional digit count of d.
func (d Decimal) Scale() int32 { return d.scale }

// Sign returns -1, 0, or +1.
func (d Decimal) Sign() int { return d.normCoeff().Sign() }

// IsZero reports whether d equals 0.
func (d Decimal) IsZero() bool { return d.Sign() == 0 }

// Neg returns -d.
func (d Decimal) Neg() Decimal {
	c := new(big.Int).Neg(d.normCoeff())
	return Decimal{coeff: c, scale: d.scale}
}

// Abs returns |d|.
func (d Decimal) Abs() Decimal {
	c := new(big.Int).Abs(d.normCoeff())
	return Decimal{coeff: c, scale: d.scale}
}

// Add returns the exact sum d + other.
func (d Decimal) Add(other Decimal) Decimal {
	a, b, sc := alignDecimals(d, other)
	return Decimal{coeff: new(big.Int).Add(a, b), scale: sc}
}

// Sub returns the exact difference d - other.
func (d Decimal) Sub(other Decimal) Decimal {
	a, b, sc := alignDecimals(d, other)
	return Decimal{coeff: new(big.Int).Sub(a, b), scale: sc}
}

// Mul returns the exact product d * other.
func (d Decimal) Mul(other Decimal) Decimal {
	c := new(big.Int).Mul(d.normCoeff(), other.normCoeff())
	return Decimal{coeff: c, scale: d.scale + other.scale}
}

// Cmp compares d and other numerically (-1, 0, +1).
func (d Decimal) Cmp(other Decimal) int {
	if d.scale == other.scale {
		return d.normCoeff().Cmp(other.normCoeff())
	}
	a, b, _ := alignDecimals(d, other)
	return a.Cmp(b)
}

// Div computes d / other with target scale at least minScale using mode rounding.
func (d Decimal) Div(other Decimal, minScale int32, mode RoundingMode) (Decimal, error) {
	if other.IsZero() {
		return Decimal{}, ErrDivisionByZero
	}
	targetScale := minScale
	if targetScale < 1 {
		targetScale = 8
	}
	if d.scale > targetScale {
		targetScale = d.scale
	}
	if other.scale > targetScale {
		targetScale = other.scale
	}
	// Want (d.coeff * 10^(targetScale - d.scale + other.scale)) / other.coeff
	shift := int64(targetScale) - int64(d.scale) + int64(other.scale)
	num := new(big.Int).Set(d.normCoeff())
	den := new(big.Int).Set(other.normCoeff())
	if shift > 0 {
		num.Mul(num, pow10Big(shift))
	} else if shift < 0 {
		den.Mul(den, pow10Big(-shift))
	}
	q := divRoundBig(num, den, mode)
	return Decimal{coeff: q, scale: targetScale}.trimTrailingZeros(0), nil
}

// Round rounds d to exactly targetScale fractional digits using mode.
func (d Decimal) Round(targetScale int32, mode RoundingMode) Decimal {
	if targetScale < 0 {
		targetScale = 0
	}
	if d.scale == targetScale {
		return Decimal{coeff: new(big.Int).Set(d.normCoeff()), scale: targetScale}
	}
	if d.scale < targetScale {
		factor := pow10Big(int64(targetScale - d.scale))
		return Decimal{coeff: new(big.Int).Mul(d.normCoeff(), factor), scale: targetScale}
	}
	den := pow10Big(int64(d.scale - targetScale))
	q := divRoundBig(d.normCoeff(), den, mode)
	return Decimal{coeff: q, scale: targetScale}
}

// String renders d as an exact canonical base-10 string without scientific notation.
func (d Decimal) String() string {
	c := d.normCoeff()
	if c.Sign() == 0 {
		if d.scale <= 0 {
			return "0"
		}
		return "0." + strings.Repeat("0", int(d.scale))
	}
	neg := c.Sign() < 0
	absStr := new(big.Int).Abs(c).String()
	var out string
	if d.scale <= 0 {
		out = absStr + strings.Repeat("0", int(-d.scale))
	} else {
		sc := int(d.scale)
		if len(absStr) <= sc {
			out = "0." + strings.Repeat("0", sc-len(absStr)) + absStr
		} else {
			cut := len(absStr) - sc
			out = absStr[:cut] + "." + absStr[cut:]
		}
	}
	if neg {
		return "-" + out
	}
	return out
}

// CanonicalString returns a normalized decimal string with redundant fractional trailing zeros stripped.
func (d Decimal) CanonicalString() string {
	return d.trimTrailingZeros(0).String()
}

func (d Decimal) trimTrailingZeros(minScale int32) Decimal {
	c := new(big.Int).Set(d.normCoeff())
	sc := d.scale
	if c.Sign() == 0 {
		return Decimal{coeff: big.NewInt(0), scale: minScale}
	}
	rem := new(big.Int)
	for sc > minScale {
		q, r := new(big.Int).QuoRem(c, bigTen, rem)
		if r.Sign() != 0 {
			break
		}
		c = q
		sc--
	}
	return Decimal{coeff: c, scale: sc}
}

func alignDecimals(a, b Decimal) (*big.Int, *big.Int, int32) {
	ac := new(big.Int).Set(a.normCoeff())
	bc := new(big.Int).Set(b.normCoeff())
	if a.scale == b.scale {
		return ac, bc, a.scale
	}
	if a.scale < b.scale {
		ac.Mul(ac, pow10Big(int64(b.scale-a.scale)))
		return ac, bc, b.scale
	}
	bc.Mul(bc, pow10Big(int64(a.scale-b.scale)))
	return ac, bc, a.scale
}

var pow10Table = initPow10Table()

func initPow10Table() []*big.Int {
	tbl := make([]*big.Int, 37)
	tbl[0] = big.NewInt(1)
	for i := 1; i < len(tbl); i++ {
		tbl[i] = new(big.Int).Mul(tbl[i-1], bigTen)
	}
	return tbl
}

func pow10Big(n int64) *big.Int {
	if n <= 0 {
		return pow10Table[0]
	}
	if int(n) < len(pow10Table) {
		return pow10Table[n]
	}
	return new(big.Int).Exp(bigTen, big.NewInt(n), nil)
}

func divRoundBig(num, den *big.Int, mode RoundingMode) *big.Int {
	neg := (num.Sign() < 0) != (den.Sign() < 0)
	a := new(big.Int).Abs(num)
	b := new(big.Int).Abs(den)
	q, r := new(big.Int).QuoRem(a, b, new(big.Int))
	if r.Sign() != 0 {
		twiceR := new(big.Int).Mul(r, bigTwo)
		cmp := twiceR.Cmp(b)
		roundUp := false
		if cmp > 0 {
			roundUp = true
		} else if cmp == 0 {
			if mode == RoundHalfEven {
				roundUp = q.Bit(0) == 1
			} else {
				roundUp = true
			}
		}
		if roundUp {
			q.Add(q, bigOne)
		}
	}
	if neg && q.Sign() != 0 {
		q.Neg(q)
	}
	return q
}
