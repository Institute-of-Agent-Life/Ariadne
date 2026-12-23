package library

import (
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// A value may leave out the zero before the decimal point, as many journals do.
var numeral = regexp.MustCompile(`^([-−－+＋]?)((?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?|\.[0-9]+)([%％]?)$`)

const (
	signs  = "-−－+＋"
	dashes = "–—‐‑﹣" // print uses these for a minus sign too, and for a range
)

type number struct {
	sign    string // "", "-" or "+"
	size    *big.Rat
	percent bool
}

func parseNumber(s string) (number, bool) {
	m := numeral.FindStringSubmatch(s)
	if m == nil {
		return number{}, false
	}
	size, ok := new(big.Rat).SetString(strings.ReplaceAll(m[2], ",", ""))
	sign := m[1]
	switch sign {
	case "−", "－":
		sign = "-"
	case "＋":
		sign = "+"
	}
	return number{sign, size, m[3] != ""}, ok
}

func (a number) equal(b number) bool {
	return a.sign == b.sign && a.size.Cmp(b.size) == 0 && a.percent == b.percent
}

// word reports a character that joins a number to a longer token. Chinese text
// has no spaces around numbers, so its characters do not.
func word(r rune) bool {
	return unicode.IsDigit(r) || r == '_' || unicode.IsLetter(r) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// numberAt reads the number that fills the range exactly. A range that leaves
// out a sign, a digit or a percent sign of the number is not one.
func numberAt(text []rune, at Span) (number, bool) {
	from, to := at[0], at[1]
	if from < 0 || to <= from || to > len(text) {
		return number{}, false
	}
	near := func(i int) rune {
		if i < 0 || i >= len(text) {
			return ' '
		}
		return text[i]
	}
	before, after, next := near(from-1), near(to), near(to+1)
	if word(before) || strings.ContainsRune(".,"+signs+dashes, before) {
		return number{}, false
	}
	if word(after) || strings.ContainsRune("%％"+signs, after) || strings.ContainsRune(".,"+dashes, after) && (word(next) || strings.ContainsRune(signs, next)) {
		return number{}, false
	}
	return parseNumber(string(text[from:to]))
}

// intervalAt reads [a, b], (a, b), "a 至 b" or "a to b". Full-width brackets and
// commas count as the plain ones.
func intervalAt(text []rune, at Span) (low, high number, ok bool) {
	from, to := at[0], at[1]
	if from < 0 || to-from < 3 || to > len(text) {
		return low, high, false
	}
	switch string(text[from]) + string(text[to-1]) {
	case "[]", "()", "（）":
		inner := strings.ReplaceAll(string(text[from+1:to-1]), "，", ",")
		if _, single := parseNumber(inner); single {
			return low, high, false // 1,234 is one number and not a range
		}
		for i, r := range inner {
			if r != ',' {
				continue
			}
			low, ok = parseNumber(strings.TrimSpace(inner[:i]))
			if high, two := parseNumber(strings.TrimSpace(inner[i+1:])); ok && two {
				return low, high, true
			}
		}
		return low, high, false
	}
	for _, middle := range [][]rune{[]rune("至"), []rune("to")} {
		for i := from + 1; i+len(middle) < to; i++ {
			if !slices.Equal(text[i:i+len(middle)], middle) {
				continue
			}
			a, b := i, i+len(middle)
			for a > from && unicode.IsSpace(text[a-1]) {
				a--
			}
			for b < to && unicode.IsSpace(text[b]) {
				b++
			}
			low, ok = numberAt(text, Span{from, a})
			if high, two := numberAt(text, Span{b, to}); ok && two {
				return low, high, true
			}
		}
	}
	return low, high, false
}

// matches compares a registered statistic with the text that it points to.
// text is the whole paragraph, because the characters around a quote decide
// whether the quote cut a number. Offsets in the statistic count from start.
func (x Statistic) matches(text []rune, start int) bool {
	shift := func(a Span) Span { return Span{a[0] + start, a[1] + start} }
	same := func(got number, value string) bool {
		want, ok := parseNumber(value)
		if want.percent && x.Unit != "percent" {
			return false
		}
		want.percent = x.Unit == "percent"
		return ok && got.equal(want)
	}
	got, ok := numberAt(text, shift(x.ValueSpan))
	if !ok || !same(got, x.Value) {
		return false
	}
	if x.Interval == nil || x.IntervalSpan == nil {
		return x.Interval == nil && x.IntervalSpan == nil
	}
	low, high, ok := intervalAt(text, shift(*x.IntervalSpan))
	return ok && same(low, x.Interval[0]) && same(high, x.Interval[1])
}
