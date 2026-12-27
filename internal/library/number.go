package library

import (
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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

// intervalAt reads [a, b], (a, b), "a 至 b" or "a to b" and returns the ends as they
// are printed. Full-width brackets and commas count as the plain ones.
func intervalAt(text []rune, at Span) (low, high string, ok bool) {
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
			low, high = strings.TrimSpace(inner[:i]), strings.TrimSpace(inner[i+1:])
			_, left := parseNumber(low)
			if _, right := parseNumber(high); left && right {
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
			_, left := numberAt(text, Span{from, a})
			if _, right := numberAt(text, Span{b, to}); left && right {
				return string(text[from:a]), string(text[b:to]), true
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
	ends := [2]number{}
	low, high, ok := intervalAt(text, shift(*x.IntervalSpan))
	ends[0], _ = parseNumber(low)
	ends[1], _ = parseNumber(high)
	return ok && same(ends[0], x.Interval[0]) && same(ends[1], x.Interval[1])
}

// Figure is a number of a quote as it is printed, and Interval a range of two.
// Spans count from the start of the quote.
type Figure struct {
	Value   string `json:"value"`
	Span    Span   `json:"span"`
	Percent bool   `json:"percent"`
}

type Interval struct {
	Values  [2]string `json:"values"`
	Span    Span      `json:"span"`
	Percent bool      `json:"percent"`
}

type Figures struct {
	Numbers   []Figure   `json:"numbers"`
	Intervals []Interval `json:"intervals"`
}

// Figures finds the numbers that a claim may take from a passage. They are the ones
// that its statistics are checked by, so none is offered that would be refused.
func (r *Reader) Figures(ref refs.Ref) (Figures, error) {
	out := Figures{[]Figure{}, []Interval{}}
	p, err := r.Passage(ref)
	if err != nil || p.Check != OK {
		return out, err
	}
	source, err := r.Source(p.Source)
	if err != nil {
		return out, err
	}
	text, err := r.reading(source.File)
	if err != nil {
		return out, err
	}
	if _, around, ok := text.place(p.Excerpt, source.File.Kind); ok {
		out = figures(around, p.Span)
	}
	return out, nil
}

func figures(text []rune, quote Span) Figures {
	out := Figures{[]Figure{}, []Interval{}}
	start := quote[0]
	add := func(at Span) {
		low, high, ok := intervalAt(text, at)
		a, _ := parseNumber(low)
		if b, _ := parseNumber(high); ok && a.percent == b.percent {
			out.Intervals = append(out.Intervals, Interval{[2]string{low, high}, Span{at[0] - start, at[1] - start}, a.percent})
		}
	}
	for from := start; from < quote[1]; from++ {
		if strings.ContainsRune("[(（", text[from]) {
			for to := from + 3; to <= quote[1]; to++ {
				add(Span{from, to})
			}
		}
		for to := from + 1; to <= quote[1]; to++ {
			if n, ok := numberAt(text, Span{from, to}); ok {
				out.Numbers = append(out.Numbers, Figure{string(text[from:to]), Span{from - start, to - start}, n.percent})
				break
			}
		}
	}
	for i, a := range out.Numbers {
		for _, b := range out.Numbers[i+1:] {
			add(Span{a.Span[0] + start, b.Span[1] + start})
		}
	}
	return out
}
