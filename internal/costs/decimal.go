package costs

import (
	"math/big"
	"strings"
)

// Money in this package is exact decimal text, never float: rates are USD per
// million tokens, so a rate multiplied by a token count already lands in
// microdollars, and the only rounding is the per-request half-up step.
//
// exact is that decimal as a signed mantissa and a base-10 exponent. The
// exponent is kept as written, so "1.50" stays "1.50" instead of collapsing to
// "1.5"; the reference implementation formats Python Decimals, which keep the
// exponent they were built with.
type exact struct {
	mantissa *big.Int
	exponent int
}

var (
	// maxValue is MAX_VALUE = Decimal('1000000000').
	maxValue = exact{mantissa: big.NewInt(1000000000)}
	bigTen   = big.NewInt(10)
	bigTwo   = big.NewInt(2)
)

// String renders the fixed-point form Python's format(value, 'f') produces.
func (v exact) String() string {
	digits := new(big.Int).Abs(v.mantissa).String()
	sign := ""
	if v.mantissa.Sign() < 0 {
		sign = "-"
	}
	if v.exponent >= 0 {
		return sign + digits + strings.Repeat("0", v.exponent)
	}
	places := -v.exponent
	if len(digits) <= places {
		digits = strings.Repeat("0", places-len(digits)+1) + digits
	}
	return sign + digits[:len(digits)-places] + "." + digits[len(digits)-places:]
}

// parseExact reads what Decimal(str) reads for the finite values a price or a
// token count can carry: an optional sign, digits with an optional point, and
// an optional exponent.
func parseExact(text string) (exact, bool) {
	// Decimal() ignores underscores anywhere in a numeric string.
	text = strings.ReplaceAll(text, "_", "")
	if text == "" {
		return exact{}, false
	}
	index := 0
	negative := false
	if text[0] == '+' || text[0] == '-' {
		negative = text[0] == '-'
		index++
	}
	digits := strings.Builder{}
	seen := false
	for index < len(text) && text[index] >= '0' && text[index] <= '9' {
		digits.WriteByte(text[index])
		index++
		seen = true
	}
	exponent := 0
	if index < len(text) && text[index] == '.' {
		index++
		for index < len(text) && text[index] >= '0' && text[index] <= '9' {
			digits.WriteByte(text[index])
			exponent--
			index++
			seen = true
		}
	}
	if !seen {
		return exact{}, false
	}
	if index < len(text) && (text[index] == 'e' || text[index] == 'E') {
		index++
		sign := 1
		if index < len(text) && (text[index] == '+' || text[index] == '-') {
			if text[index] == '-' {
				sign = -1
			}
			index++
		}
		if index >= len(text) {
			return exact{}, false
		}
		value := 0
		for ; index < len(text); index++ {
			if text[index] < '0' || text[index] > '9' {
				return exact{}, false
			}
			if value < 1_000_000 {
				value = value*10 + int(text[index]-'0')
			}
		}
		exponent += sign * value
	}
	if index != len(text) {
		return exact{}, false
	}
	mantissa, ok := new(big.Int).SetString(digits.String(), 10)
	if !ok {
		return exact{}, false
	}
	if negative {
		mantissa.Neg(mantissa)
	}
	return exact{mantissa: mantissa, exponent: exponent}, true
}

// parsePlain reads text that must be a decimal without an exponent, which is
// what every stored rate and total looks like.
func parsePlain(text string) (exact, bool) {
	if strings.ContainsAny(text, "eE") {
		return exact{}, false
	}
	return parseExact(text)
}

func (v exact) aboveMax() bool { return compareExact(v, maxValue) > 0 }

func multiply(v exact, factor *big.Int) exact {
	return exact{mantissa: new(big.Int).Mul(v.mantissa, factor), exponent: v.exponent}
}

// addExact sums two decimals by giving both the smaller exponent.
func addExact(left, right exact) exact {
	exponent := left.exponent
	if right.exponent < exponent {
		exponent = right.exponent
	}
	lhs := new(big.Int).Mul(left.mantissa, pow10(left.exponent-exponent))
	rhs := new(big.Int).Mul(right.mantissa, pow10(right.exponent-exponent))
	return exact{mantissa: new(big.Int).Add(lhs, rhs), exponent: exponent}
}

// divideExact divides two decimals when the quotient terminates, mirroring
// Decimal's ideal exponent: the result keeps the dividend's own exponent when
// the value still needs it, and drops trailing zeros only when it must.
func divideExact(numerator, denominator exact) (exact, bool) {
	if denominator.mantissa.Sign() == 0 {
		return exact{}, false
	}
	ideal := numerator.exponent - denominator.exponent
	mantissa := new(big.Int).Set(numerator.mantissa)
	divisor := new(big.Int).Abs(denominator.mantissa)
	for place := 0; place <= 80; place++ {
		quotient, remainder := new(big.Int).QuoRem(mantissa, divisor, new(big.Int))
		if remainder.Sign() == 0 {
			if denominator.mantissa.Sign() < 0 {
				quotient.Neg(quotient)
			}
			return exact{mantissa: quotient, exponent: ideal - place}, true
		}
		mantissa.Mul(mantissa, bigTen)
	}
	return exact{}, false
}

// compareExact orders two decimals.
func compareExact(left, right exact) int {
	difference := addExact(left, exact{mantissa: new(big.Int).Neg(right.mantissa), exponent: right.exponent})
	return difference.mantissa.Sign()
}

// roundHalfUp rounds to a whole number with halves away from zero, which is
// ROUND_HALF_UP for the nonnegative values billing produces.
func roundHalfUp(value exact) *big.Int {
	if value.exponent >= 0 {
		return new(big.Int).Mul(value.mantissa, pow10(value.exponent))
	}
	divisor := pow10(-value.exponent)
	quotient, remainder := new(big.Int).QuoRem(value.mantissa, divisor, new(big.Int))
	doubled := new(big.Int).Abs(remainder)
	doubled.Mul(doubled, bigTwo)
	if doubled.Cmp(divisor) >= 0 {
		if value.mantissa.Sign() < 0 {
			quotient.Sub(quotient, big.NewInt(1))
		} else {
			quotient.Add(quotient, big.NewInt(1))
		}
	}
	return quotient
}

func pow10(exponent int) *big.Int {
	if exponent <= 0 {
		return big.NewInt(1)
	}
	return new(big.Int).Exp(bigTen, big.NewInt(int64(exponent)), nil)
}

// usd renders microdollars as a USD string with six decimals. The microdollar
// is the smallest unit billing reports, so nothing is rounded here; the split
// floors, exactly like the reference implementation's // and %.
func usd(micro *big.Int) string {
	whole, fraction := new(big.Int).QuoRem(micro, big.NewInt(1000000), new(big.Int))
	if fraction.Sign() < 0 {
		whole.Sub(whole, big.NewInt(1))
		fraction.Add(fraction, big.NewInt(1000000))
	}
	return whole.String() + "." + padLeft(fraction.String(), 6)
}

func padLeft(text string, width int) string {
	if len(text) >= width {
		return text
	}
	return strings.Repeat("0", width-len(text)) + text
}
