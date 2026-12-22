package proofread

import (
	"strings"
)

var hanDigit = map[rune]byte{
	'零': '0', '〇': '0', '一': '1', '二': '2', '兩': '2', '两': '2', '三': '3', '四': '4',
	'五': '5', '六': '6', '七': '7', '八': '8', '九': '9',
}

// hanPower is the number of zeros a Chinese unit adds.
var hanPower = map[rune]int{'十': 1, '百': 2, '千': 3, '萬': 4, '万': 4, '億': 8, '亿': 8}

// hanNumber reads a run of Chinese numerals (二百四十, 十二點五, 二零二六) as a
// plain decimal. It reports false for text that only looks like a number.
func hanNumber(text string) (string, bool) {
	whole, fraction, pointed := strings.Cut(strings.ReplaceAll(text, "点", "點"), "點")
	decimals := ""
	for _, r := range fraction {
		digit, ok := hanDigit[r]
		if !ok {
			return "", false
		}
		decimals += string(digit)
	}
	if pointed && (decimals == "" || whole == "") {
		return "", false
	}
	runes := []rune(whole)
	units := false
	for _, r := range runes {
		if _, ok := hanPower[r]; ok {
			units = true
		} else if _, ok := hanDigit[r]; !ok {
			return "", false
		}
	}
	if !units {
		digits := ""
		for _, r := range runes {
			digits += string(hanDigit[r])
		}
		return plainNumber(digits, decimals), digits != ""
	}
	var total, section, current int64
	pending := false
	for i, r := range runes {
		if digit, ok := hanDigit[r]; ok {
			current, pending = int64(digit-'0'), true
			continue
		}
		power := hanPower[r]
		if power < 4 {
			if !pending {
				if i > 0 && r != '十' {
					return "", false
				}
				current = 1
			}
			section += current * tens(power)
			current, pending = 0, false
			continue
		}
		if i == 0 {
			return "", false // 萬一, 億萬 are words
		}
		total = (total + section + current) * tens(power)
		section, current, pending = 0, 0, false
	}
	return plainNumber(formatInt(total+section+current), decimals), true
}

func tens(power int) int64 {
	value := int64(1)
	for range power {
		value *= 10
	}
	return value
}

func formatInt(value int64) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for ; value > 0; value /= 10 {
		digits = string(rune('0'+value%10)) + digits
	}
	return digits
}

// plainNumber drops the zeros that do not change a value: 007 and 1.50 become
// 7 and 1.5.
func plainNumber(whole, decimals string) string {
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	if decimals = strings.TrimRight(decimals, "0"); decimals != "" {
		return whole + "." + decimals
	}
	return whole
}

// scaleNumber moves the decimal point, so 12.8萬 and 128000 share one key.
func scaleNumber(value string, power int) string {
	whole, decimals, _ := strings.Cut(value, ".")
	if len(decimals) < power {
		decimals += strings.Repeat("0", power-len(decimals))
	}
	return plainNumber(whole+decimals[:power], decimals[power:])
}

const spokenDigits = "零一二三四五六七八九"

// readNumber spells a numeric key the way it is said in Mandarin.
func readNumber(key string) string {
	value, percent := strings.CutSuffix(key, "%")
	whole, decimals, _ := strings.Cut(value, ".")
	digits := []rune(spokenDigits)
	said := ""
	if len(whole) > 12 {
		for _, r := range whole {
			said += string(digits[r-'0'])
		}
	} else {
		said = readWhole(whole, digits)
	}
	if decimals != "" {
		said += "點"
		for _, r := range decimals {
			said += string(digits[r-'0'])
		}
	}
	if percent {
		return "百分之" + said
	}
	return said
}

func readWhole(whole string, digits []rune) string {
	if whole == "0" {
		return "零"
	}
	names := []string{"", "十", "百", "千"}
	groups := []string{"", "萬", "億"}
	said, gap := "", false
	for i, r := range whole {
		place := len(whole) - 1 - i
		if r == '0' {
			gap = said != ""
		} else {
			if gap {
				said += "零"
				gap = false
			}
			if !(r == '1' && place%4 == 1 && said == "") {
				said += string(digits[r-'0'])
			}
			said += names[place%4]
		}
		if place%4 == 0 && place > 0 && strings.Trim(whole[max(0, i-3):i+1], "0") != "" {
			said += groups[place/4]
			gap = false
		}
	}
	return said
}
