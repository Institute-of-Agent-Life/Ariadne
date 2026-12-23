package manuscript

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Number is a number as a manuscript writes it. Span takes in the sign and the
// unit.
type Number struct {
	Span Span   `json:"span"`
	Text string `json:"text"`
	Kind string `json:"kind"` // value, bound, label, date or unclear
	Unit string `json:"unit"` // "", percent or point

	digits   Span // without sign and unit
	plain    string
	negative bool
	relative bool // the clause says that it is a relative change
	bound    rune
}

const (
	Value   = "value"
	Bound   = "bound"
	Label   = "label"
	Date    = "date"
	Unclear = "unclear"

	Percent = "percent"
	Point   = "point"
)

var (
	numeral  = regexp.MustCompile(`[0-9０-９]+(?:(?:,|\{,\})[0-9０-９]{3})*(?:[.．][0-9０-９]+)?|[.．][0-9０-９]+|\p{Nd}+|百分之[零〇一二三四五六七八九十百点點两兩]+|[一二三四五六七八九两兩]成`)
	unit     = regexp.MustCompile(`^\s*(?:(\\?%|％|﹪)|([个個]?百分[点點]|percentage[- ]points?\b|pct\.? points?\b|pp\b))`)
	counting = regexp.MustCompile(`(?i)(?:表|图|圖|式|附[录錄]|第|[节節]|章|假[设設]|模型|研究|步[骤驟]|版本|\b(?:tables?|figures?|figs?\.|eqs?\.|equations?|sections?|appendix|models?|study|studies|hypothes[ie]s|panels?|chapters?|columns?|steps?|version))\s*$`)
	calendar = regexp.MustCompile(`^\s*[年月日号號]`)
	relation = regexp.MustCompile(`(?i)相[对對]|\brelative(?:ly)?\b`)
	isoDate  = regexp.MustCompile(`\b(?:19|20)[0-9]{2}[-/.][0-9]{1,2}[-/.][0-9]{1,2}\b`)
	outOf    = regexp.MustCompile(`百分之\s*$`)
)

const (
	minuses = "-−－﹣"
	dashes  = "–—‐‑"
)

func plain(digits string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９' || strings.ContainsRune("．＜＞", r):
			return r - 0xfee0
		case strings.ContainsRune(",{}", r):
			return -1
		}
		return r
	}, digits)
}

// numbers reads every number of a text. One that cannot be read for certain is
// listed as unclear and never guessed. What is given to an unknown command is none.
func numbers(text string) []Number {
	out := []Number{}
	runes, at := []rune(text), counter(text)
	near := func(i int) rune {
		if i < 0 || i >= len(runes) {
			return ' '
		}
		return runes[i]
	}
	skip := func(i int) int {
		for i > 0 && unicode.IsSpace(near(i)) {
			i--
		}
		return i
	}
	digit := func(r rune) bool { return r >= '0' && r <= '9' || r >= '０' && r <= '９' }
	letter := func(r rune) bool {
		return r == '_' || unicode.IsLetter(r) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}
	odd := func(r rune) bool {
		return unicode.Is(unicode.Cf, r) || unicode.IsMark(r) || strings.ContainsRune("^/", r)
	}
	dates := []Span{}
	for _, m := range isoDate.FindAllStringIndex(text, -1) {
		dates = append(dates, Span{at(m[0]), at(m[1])})
	}
	hidden := strange(text)
	for _, m := range numeral.FindAllStringIndex(text, -1) {
		for len(hidden) > 0 && hidden[0][1] <= m[0] && strings.TrimSpace(text[hidden[0][1]:m[0]]) != "" {
			hidden = hidden[1:]
		}
		if len(hidden) > 0 && hidden[0][0] <= m[0] && m[0] < hidden[0][1] {
			continue
		}
		a, b := at(m[0]), at(m[1])
		n := Number{Span: Span{a, b}, Kind: Value, digits: Span{a, b}, plain: plain(text[m[0]:m[1]])}
		before, after := near(a-1), near(b)
		if letter(before) || strings.ContainsRune(minuses+dashes, before) && letter(near(a-2)) {
			continue // part of a name, such as H1
		}
		if strings.ContainsRune(minuses+"+＋", before) && !digit(near(a-2)) && !strings.ContainsRune("%％", near(a-2)) {
			n.Span[0], n.negative = a-1, strings.ContainsRune(minuses, before)
		}
		if whole, _, _ := strings.Cut(strings.ReplaceAll(text[m[0]:m[1]], "{,}", ","), "."); strings.Contains(whole, ",") && len([]rune(whole[:strings.Index(whole, ",")])) > 3 {
			n.Kind = Unclear
		}
		_, readable := new(big.Rat).SetString(n.plain)
		switch {
		case len(hidden) > 0 && hidden[0][1] <= m[0], len(hidden) > 0 && m[1] <= hidden[0][0] && strings.TrimSpace(text[m[1]:hidden[0][0]]) == "",
			!readable, odd(before), odd(after), odd(near(n.Span[0] - 1)),
			strings.ContainsRune(dashes, before) && !digit(near(a-2)) && !strings.ContainsRune("%％", near(a-2)),
			strings.ContainsRune(".．,，", after) && digit(near(b+1)) && (after != '，' || digit(near(b+2)) && digit(near(b+3)) && !digit(near(b+4))),
			strings.ContainsRune(".．,", before) && digit(near(a-2)), n.plain[0] == '.' && digit(before):
			n.Kind = Unclear
		}
		if u := unit.FindStringSubmatchIndex(text[m[1]:]); u != nil {
			n.Span[1] = at(m[1] + u[1])
			if n.Unit = Percent; u[2] < 0 {
				n.Unit = Point
			}
		} else if letter(after) {
			n.Kind = Unclear
		}
		head := lastBytes(text[:m[0]])
		if p := outOf.FindStringIndex(head[max(0, len(head)-around/4):]); p != nil && n.Unit == "" {
			p[0] += max(0, len(head)-around/4)
			n.Unit, n.Span[0] = Percent, a-len([]rune(head[p[0]:]))
		}
		n.context(head, text[m[1]:min(len(text), m[1]+around)], near)
		for len(dates) > 0 && dates[0][1] <= n.digits[0] {
			dates = dates[1:]
		}
		if len(dates) > 0 && inside(n.digits, dates[0]) {
			n.Kind = Date
		}
		if n.Kind == Value && n.Span[0] == n.digits[0] && unicode.IsSpace(before) {
			i := skip(a - 1)
			// A minus with a space can be a sign or a dash. Between two numbers it is a range.
			if from := near(skip(i - 1)); strings.ContainsRune(minuses+dashes, near(i)) && !digit(from) && !strings.ContainsRune("%％", from) {
				n.Kind = Unclear
			}
		}
		n.Text = string(runes[n.Span[0]:n.Span[1]])
		out = append(out, n)
	}
	return out
}

// around is how much of the text beside a number says what the number is.
const around = 200

func lastBytes(s string) string {
	for len(s) > around {
		s = s[len(s)-around:]
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	return s
}

// context tells the numbers that count tables, name years or bound a value from
// those that state a result.
func (n *Number) context(head, tail string, near func(int) rune) {
	clause := head[strings.LastIndexAny(head, "，,。；;：:！？!?、")+1:]
	n.relative = (strings.Contains(clause, "相") || strings.Contains(strings.ToLower(clause), "relative")) && relation.MatchString(clause)
	integer := !strings.Contains(n.plain, ".") && n.Unit == "" && n.Span[0] == n.digits[0]
	last, _ := utf8.DecodeLastRuneInString(strings.TrimSpace(head))
	if integer && ((unicode.IsLetter(last) || last == '.') && counting.MatchString(head) || cited(head, tail)) {
		n.Kind = Label
	}
	year, _ := strconv.Atoi(n.plain)
	inBrackets := strings.LastIndexAny(head, "(（") > strings.LastIndexAny(head, ")）") && len(tail) > 0
	if integer && (calendar.MatchString(tail) || year >= 1900 && year < 2100 && len(n.plain) == 4 && inBrackets && yearEnd.MatchString(tail)) {
		n.Kind = Date
	}
	i := n.Span[0] - 1
	for near(i) == ' ' && i > 0 {
		i--
	}
	if r := near(i); strings.ContainsRune("<>≤≥＜＞", r) && n.Kind == Value {
		n.Kind, n.bound = Bound, r
	}
}

var (
	yearEnd  = regexp.MustCompile(`^[a-z]?\s*[)）;；,，]`)
	citation = regexp.MustCompile(`\[[0-9,，\s–-]*$`)
	citedEnd = regexp.MustCompile(`^[0-9,，\s–-]*\]`)
)

// cited recognises [12] and [3, 5], which number the literature.
func cited(head, tail string) bool {
	return strings.LastIndexByte(head, '[') > strings.LastIndexByte(head, ']') && citation.MatchString(head) && citedEnd.MatchString(tail)
}

// key is the number without the manner of writing it.
func (n Number) key() string {
	out := strings.TrimLeft(n.plain, "0")
	if out == "" || out[0] == '.' {
		out = "0" + out
	}
	if n.negative {
		out = "-" + out
	}
	return out + n.Unit
}

// says is the number with the sign of comparison before it and with what it counts.
func (n Number) says() string {
	switch n.Kind {
	case Label, Date:
		return n.Kind + ":" + n.key()
	case Bound:
		return "number:" + plain(string(n.bound)) + n.key()
	}
	return "number:" + n.key()
}

func (n Number) decimals() int {
	if _, after, ok := strings.Cut(n.plain, "."); ok {
		return len(after)
	}
	return 0
}

func (n Number) rat() *big.Rat {
	x, ok := new(big.Rat).SetString(n.plain)
	if ok && n.negative {
		x.Neg(x)
	}
	return x
}

// decimal reads a stored number exactly. One that is not finite, or whose
// exponent would take for ever, gives nothing.
func decimal(s string) *big.Rat {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		if e, err := strconv.Atoi(s[i+1:]); err != nil || max(e, -e) > 1000 {
			return nil
		}
	}
	if strings.ContainsAny(s, "/pPxX_") {
		return nil
	}
	x, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return x
}

// rounded writes a value with a fixed number of decimals. Halves go away from
// zero, on the exact decimal and not on a float.
func rounded(x *big.Rat, digits int) string {
	s := x.FloatString(digits)
	if strings.Trim(s, "-0.") == "" {
		return strings.TrimPrefix(s, "-")
	}
	return s
}
