package ai

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// A translation may write an amount in other digits, words or units than the
// speaker used. These checks therefore compare values: "a hundred" and 「100」
// are the same amount, "200,000" and 「2 萬」 are not.

type amountWeight int

const (
	// looseAmount only explains a number on the other side. Articles, idioms
	// and approximate words may disappear from a good translation.
	looseAmount amountWeight = iota
	// smallCount is a spelled 2 to 10 with something to count. Leaving it out
	// is normal, replacing it with a different count is not.
	smallCount
	// firmAmount is information the translation has to keep.
	firmAmount
)

type amount struct {
	values  []float64 // any one of these readings is right
	parts   []float64 // or all of these together, as in "nine out of ten"
	lo, hi  float64   // approximate amounts cover a range, hi 0 means none
	weight  amountWeight
	order   bool // "millions of", 上千: only the magnitude is known
	percent bool // a value that was divided by 100
	unit    measureUnit
}

func firm(values ...float64) amount     { return amount{values: values, weight: firmAmount} }
func loose(values ...float64) amount    { return amount{values: values} }
func approximate(lo, hi float64) amount { return amount{lo: lo, hi: hi} }
func magnitude(lo, hi float64) amount   { return amount{lo: lo, hi: hi, order: true} }

func ratio(part, whole float64) amount {
	return amount{values: []float64{part / whole}, parts: []float64{part, whole}, weight: firmAmount}
}

func (a amount) covers(v float64) bool { return a.hi > 0 && a.lo <= v && v <= a.hi }

func (a amount) allows(v float64) bool {
	same := func(w float64) bool { return sameValue(v, w) }
	return slices.ContainsFunc(a.values, same) || slices.ContainsFunc(a.parts, same) || !a.order && a.covers(v)
}

func sameValue(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(math.Abs(a), math.Abs(b))
}

// measureUnit is a unit in terms of the base unit of its dimension. Factor 0 is
// an ambiguous unit such as 尺. Currencies are only numbered, never converted.
type measureUnit struct {
	dimension string
	factor    float64
}

const (
	daySeconds  = 86400
	yearSeconds = 365 * daySeconds
)

var unitNames = []struct {
	dimension string
	factor    float64
	names     string
}{
	{"time", 0.001, "ms|millisecond|毫秒"}, {"time", 1, "sec|second|秒鐘|秒"}, {"time", 60, "min|minute|分鐘"},
	{"time", 3600, "hr|hour|小時|鐘頭"}, {"time", daySeconds, "day|天"}, {"time", 7 * daySeconds, "week|星期|禮拜|週"},
	{"time", yearSeconds / 12.0, "month|個月"}, {"time", yearSeconds, "year|年"}, {"time", 10 * yearSeconds, "decade"},
	{"time", 100 * yearSeconds, "century|centurie|世紀"}, {"time", 1000 * yearSeconds, "millennium|millennia"},
	{"mass", 1, "gram|公克|克"}, {"mass", 1000, "kg|kilo|kilogram|公斤"}, {"mass", 28.35, "ounce|oz|盎司"},
	{"mass", 453.6, "pound|lb|磅|英鎊"}, {"mass", 1e6, "ton|tonne|公噸|噸"},
	{"length", 0.001, "mm|millimeter|millimetre|公釐|毫米"}, {"length", 0.01, "cm|centimeter|centimetre|公分|釐米"},
	{"length", 0.0254, "inch|inche|英吋|英寸|吋"}, {"length", 0.3048, "foot|feet|ft|英尺|英呎|呎"},
	{"length", 0.9144, "yard|碼"}, {"length", 1, "meter|metre|公尺|米"}, {"length", 1000, "km|kilometer|kilometre|公里"},
	{"length", 1609.34, "mile|英里|英哩|哩"}, {"length", 0, "尺|里"},
	{"volume", 0.001, "ml|milliliter|millilitre|毫升"}, {"volume", 1, "liter|litre|公升|升"}, {"volume", 3.785, "gallon|加侖"},
	{"data", 1, "kb|kilobyte"}, {"data", 1e3, "mb|megabyte"}, {"data", 1e6, "gb|gigabyte"}, {"data", 1e9, "tb|terabyte"},
	{"power", 1, "watt|瓦特|瓦"}, {"power", 1e3, "kilowatt|千瓦"}, {"power", 1e6, "megawatt"}, {"power", 1e9, "gigawatt"},
	{"power", 1e12, "terawatt"}, {"power", 0, "兆瓦"},
	{"money", 1, "dollar|美元|美金"}, {"money", 2, "euro|歐元"}, {"money", 3, "yen|日圓|日元"},
}

// measureUnits finds a unit by name, unitPattern matches one after a number.
var measureUnits, unitPattern = func() (map[string]measureUnit, string) {
	units := map[string]measureUnit{}
	var latin, han []string
	for _, unit := range unitNames {
		for _, name := range strings.Split(unit.names, "|") {
			units[name] = measureUnit{unit.dimension, unit.factor}
			if name[0] < 0x80 {
				latin = append(latin, name)
			} else {
				han = append(han, name)
			}
		}
	}
	longestFirst := func(a, b string) int { return len(b) - len(a) }
	slices.SortFunc(latin, longestFirst)
	slices.SortFunc(han, longestFirst)
	return units, `(?:(` + strings.Join(latin, "|") + `)s?\b|個?(` + strings.Join(han, "|") + `))`
}()

// convertedValue accepts 5 miles as 8 公里 and 90 minutes as 1.5 小時.
func convertedValue(v, w float64, from, to measureUnit) bool {
	return from != to && from.dimension == to.dimension && from.dimension != "" && from.dimension != "money" &&
		math.Abs(v*from.factor-w*to.factor) <= 0.06*math.Abs(v*from.factor)
}

// tolerated lists the ways a translation may state another number for the same
// amount: a converted unit, 151 million as 一億五千萬, or a percent sign the
// speaker left out. A year is never rounded.
func tolerated(spoken, translated amount) bool {
	digits := func(v float64) int {
		mantissa, _, _ := strings.Cut(strconv.FormatFloat(v, 'e', -1, 64), "e")
		return len(mantissa)
	}
	for _, v := range spoken.values {
		for _, w := range translated.values {
			calendarYear := v <= 2100 && v == math.Trunc(v)
			rounded := v > 100 && !calendarYear && digits(w) < digits(v) && math.Abs(v-w) <= 0.02*v
			if rounded || convertedValue(v, w, spoken.unit, translated.unit) || translated.percent && !spoken.percent && sameValue(v, 100*w) {
				return true
			}
		}
	}
	return false
}

// explains reports whether these amounts account for one amount read from the
// other language.
func (r *amountReader) explains(a amount, tolerated func(a, b amount) bool) bool {
	written := func(v float64) bool {
		return slices.ContainsFunc(r.excused, func(e float64) bool { return sameValue(v, e) }) ||
			slices.ContainsFunc(r.found, func(b amount) bool { return b.allows(v) })
	}
	unwritten := func(v float64) bool { return v != 1 && !written(v) }
	if slices.ContainsFunc(a.values, written) || len(a.parts) > 0 && !slices.ContainsFunc(a.parts, unwritten) {
		return true
	}
	return slices.ContainsFunc(r.found, func(b amount) bool {
		overlap := a.hi > 0 && b.hi > 0 && a.lo <= b.hi && b.lo <= a.hi
		return overlap || slices.ContainsFunc(b.values, a.covers) || tolerated(a, b)
	})
}

// unitFault reports a value that kept its number but changed its unit, or lost
// a unit that cannot be guessed from the context.
func (r *amountReader) unitFault(a amount) (wrong, lost bool) {
	if a.unit.dimension == "" || len(a.values) == 0 || a.values[0] == 1 {
		return false, false
	}
	v := a.values[0]
	for _, b := range r.found {
		if len(b.values) == 0 {
			continue
		}
		same := sameValue(v, b.values[0])
		ambiguous := b.unit.factor == 0 && a.unit.dimension == b.unit.dimension
		if same && (a.unit == b.unit || ambiguous) || convertedValue(v, b.values[0], a.unit, b.unit) {
			return false, false
		}
		if same && b.unit.dimension != "" {
			wrong = true
		} else if same {
			// "two feet" may be two feet to stand on.
			lost = v > 10 && a.unit.dimension != "time" && a.unit.dimension != "money"
		}
	}
	return wrong, lost && !wrong
}

const (
	issueQuantity      = "數量或單位"
	issueMeasure       = "計量單位"
	issueQuantityLost  = "數量缺漏"
	issueQuantityAdded = "無依據的數字"
	issueMeasureLost   = "單位缺漏"
)

// amountIssue compares every amount of a cue with its translation. One missing
// and one new number together are a changed number. Either one alone may be a
// paraphrase or a number that moved to the neighbouring cue.
func amountIssue(source, translation string) string {
	src, dst := readAmounts(source), readAmounts(translation)
	unitLost := false
	for _, a := range src.found {
		wrong, lost := dst.unitFault(a)
		if wrong {
			return issueMeasure
		}
		unitLost = unitLost || lost
	}
	missing, added := looseAmount, looseAmount
	orderLost, large := false, false
	for _, a := range src.found {
		if (a.weight > looseAmount || a.order) && !dst.explains(a, tolerated) {
			missing = max(missing, a.weight)
			orderLost = orderLost || a.order
		}
	}
	for _, a := range dst.found {
		if (a.weight > looseAmount || a.hi >= 100) && !src.explains(a, func(a, b amount) bool { return tolerated(b, a) }) {
			added = max(added, a.weight)
			large = large || a.hi >= 100 || a.weight == firmAmount && !smallWhole(a.values[0])
		}
	}
	switch {
	case missing == firmAmount && added == firmAmount, missing == smallCount && added > looseAmount:
		return issueQuantity
	case missing == firmAmount || orderLost && large:
		return issueQuantityLost
	case added == firmAmount && large:
		return issueQuantityAdded
	case unitLost:
		return issueMeasureLost
	}
	return ""
}

func smallWhole(v float64) bool { return v >= 0 && v <= 10 && v == math.Trunc(v) }
