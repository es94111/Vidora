package pricing

import (
	"math/big"
	"strings"
)

// decimal is the subset of Python's Decimal the catalog needs: an exact
// mantissa and base-10 exponent, so prices round the same way as the reference
// implementation instead of inheriting float error.
type decimal struct {
	mantissa *big.Int
	exponent int
}

var (
	bigTen  = big.NewInt(10)
	zeroInt = big.NewInt(0)
	// maxPrice is MAX_PRICE = Decimal("1000000000").
	maxPrice = decimal{mantissa: big.NewInt(1000000000)}
)

// decimalSyntax accepts what Decimal(str) accepts for the finite values a price
// source can carry: an optional sign, digits with an optional point, and an
// optional exponent.
func parseDecimal(text string) (decimal, bool) {
	// Decimal() ignores underscores anywhere in a numeric string.
	text = strings.ReplaceAll(text, "_", "")
	if text == "" {
		return decimal{}, false
	}
	index := 0
	negative := false
	if text[0] == '+' || text[0] == '-' {
		negative = text[0] == '-'
		index++
	}
	digits := strings.Builder{}
	seenDigit := false
	for index < len(text) && text[index] >= '0' && text[index] <= '9' {
		digits.WriteByte(text[index])
		index++
		seenDigit = true
	}
	exponent := 0
	if index < len(text) && text[index] == '.' {
		index++
		for index < len(text) && text[index] >= '0' && text[index] <= '9' {
			digits.WriteByte(text[index])
			exponent--
			index++
			seenDigit = true
		}
	}
	if !seenDigit {
		return decimal{}, false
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
			return decimal{}, false
		}
		value := 0
		for ; index < len(text); index++ {
			if text[index] < '0' || text[index] > '9' {
				return decimal{}, false
			}
			value = value*10 + int(text[index]-'0')
			if value > 1<<20 {
				return decimal{}, false
			}
		}
		exponent += sign * value
	}
	if index != len(text) {
		return decimal{}, false
	}
	mantissa, ok := new(big.Int).SetString(digits.String(), 10)
	if !ok {
		return decimal{}, false
	}
	if negative {
		mantissa.Neg(mantissa)
	}
	return normalizeDecimal(decimal{mantissa: mantissa, exponent: exponent}), true
}

// normalizeDecimal strips the trailing zeros of the mantissa so equality and
// exponent checks see one representation per value.
func normalizeDecimal(value decimal) decimal {
	if value.mantissa.Sign() == 0 {
		return decimal{mantissa: big.NewInt(0)}
	}
	mantissa := new(big.Int).Set(value.mantissa)
	remainder := new(big.Int)
	exponent := value.exponent
	for {
		quotient := new(big.Int)
		quotient.QuoRem(mantissa, bigTen, remainder)
		if remainder.Sign() != 0 {
			break
		}
		mantissa = quotient
		exponent++
	}
	return decimal{mantissa: mantissa, exponent: exponent}
}

// compareDecimals orders two values exactly.
func compareDecimals(left, right decimal) int {
	if left.exponent == right.exponent {
		return left.mantissa.Cmp(right.mantissa)
	}
	// Scale the side with the larger exponent up to the smaller one.
	leftValue, rightValue := new(big.Int).Set(left.mantissa), new(big.Int).Set(right.mantissa)
	if left.exponent > right.exponent {
		leftValue.Mul(leftValue, pow10(left.exponent-right.exponent))
	} else {
		rightValue.Mul(rightValue, pow10(right.exponent-left.exponent))
	}
	return leftValue.Cmp(rightValue)
}

func pow10(exponent int) *big.Int {
	return new(big.Int).Exp(bigTen, big.NewInt(int64(exponent)), nil)
}

// roundToMicro rounds to six decimal places with ROUND_HALF_EVEN, the mode
// Decimal.quantize uses by default.
func roundToMicro(value decimal) *big.Int {
	shift := value.exponent + 6
	scaled := new(big.Int).Set(value.mantissa)
	if shift >= 0 {
		return scaled.Mul(scaled, pow10(shift))
	}
	divisor := pow10(-shift)
	quotient, remainder := new(big.Int).QuoRem(scaled, divisor, new(big.Int))
	half := new(big.Int).Rsh(new(big.Int).Set(divisor), 1)
	sign := scaled.Sign()
	absoluteRemainder := new(big.Int).Abs(remainder)
	comparison := absoluteRemainder.Cmp(half)
	roundUp := comparison > 0 || (comparison == 0 && quotient.Bit(0) == 1)
	if roundUp {
		if sign < 0 {
			quotient.Sub(quotient, big.NewInt(1))
		} else {
			quotient.Add(quotient, big.NewInt(1))
		}
	}
	return quotient
}

// formatMicro renders a value from roundToMicro the way format(..., "f") does:
// six decimals, no exponent, no trailing sign gymnastics.
func formatMicro(scaled *big.Int) string {
	text := new(big.Int).Abs(scaled).String()
	if len(text) <= 6 {
		text = strings.Repeat("0", 7-len(text)) + text
	}
	whole, fraction := text[:len(text)-6], text[len(text)-6:]
	if scaled.Sign() < 0 && (whole != "0" || fraction != "000000") {
		return "-" + whole + "." + fraction
	}
	return whole + "." + fraction
}

// formatDecimal renders an exact decimal in Python's format(value, "f") style.
func formatDecimal(value decimal) string {
	scaled := roundToMicro(value)
	return formatMicro(scaled)
}

func decZero(value decimal) bool { return value.mantissa.Sign() == 0 }

func decNegative(value decimal) bool { return value.mantissa.Sign() < 0 }

func decAboveMax(value decimal) bool { return compareDecimals(value, maxPrice) > 0 }

func decIsZeroInt(value *big.Int) bool { return value.Cmp(zeroInt) == 0 }
