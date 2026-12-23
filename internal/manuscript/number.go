package manuscript

import (
	"cmp"
	"math/big"
	"regexp"
	"slices"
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
	relation string
	lead     int // where the words of the relation begin, or the number
}

// all is the range of a number with the words or the sign of comparison before it.
func (n Number) all() Span { return Span{n.lead, n.Span[1]} }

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
	unit     = regexp.MustCompile(`(?i)^\s*(?:([个個]?百分[点點]|per ?cent(?:age)?[- ]points?\b|pct\.? points?\b|pp\b)|(\\?%|％|﹪|per ?cent\b|pct\b\.?)|(‰|‱|per mille?\b|basis points?\b|bps?\b|[个個]?基[点點]))`)
	counting = regexp.MustCompile(`(?i)(?:表|图|圖|式|附[录錄]|第|[节節]|章|假[设設]|模型|研究|步[骤驟]|版本|\b(?:tables?|figures?|figs?\.|eqs?\.|equations?|sections?|appendix|models?|study|studies|hypothes[ie]s|panels?|chapters?|columns?|steps?|version))\s*$`)
	calendar = regexp.MustCompile(`^\s*[年月日号號]`)
	relation = regexp.MustCompile(`(?i)相[对對]|\brelative(?:ly)?\b`)
	isoDate  = regexp.MustCompile(`\b(?:19|20)[0-9]{2}[-/.][0-9]{1,2}[-/.][0-9]{1,2}\b`)
	outOf    = regexp.MustCompile(`([百千万萬])分之\s*$`)

	// What comes right after a number and makes it the end of a range.
	ranging = regexp.MustCompile(`(?i)^\s*(?:[+＋]|[^\p{P}\s]{0,2}\s*(?:[及或]?以[上下内內]|或更[多少高低大小])|(?:[a-z]+\s+){0,2}or (?:more|less|fewer|higher|lower|greater|above|below|over|under)\b)`)
)

const (
	minuses = "-−－﹣"
	dashes  = "–—‐‑"
)

func plain(digits string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '０' && r <= '９' || r == '．':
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
			switch {
			case u[2] >= 0:
				n.Unit = Point
			case u[4] >= 0:
				n.Unit = Percent
			default:
				n.Kind = Unclear
			}
		} else if letter(after) {
			n.Kind = Unclear
		}
		head := lastBytes(text[:m[0]])
		if p := outOf.FindStringIndex(head[max(0, len(head)-around/4):]); p != nil && n.Unit == "" {
			p[0] += max(0, len(head)-around/4)
			if n.Unit, n.Span[0] = Percent, a-len([]rune(head[p[0]:])); !strings.HasPrefix(head[p[0]:], "百") {
				n.Unit, n.Kind = "", Unclear
			}
		}
		n.lead = n.Span[0]
		n.context(head, text[m[1]:min(len(text), m[1]+around)])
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
		if n.Kind == Value {
			n.compares(string(runes[max(0, n.lead-farthest):n.lead]), string(runes[n.Span[1]:min(len(runes), n.Span[1]+farthest)]))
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

// context tells the numbers that count tables or name years from those that state a
// result.
func (n *Number) context(head, tail string) {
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
}

const farthest = 50 // code points that the words of a comparison take up

// The words right before a number that compare something with it, and their denials.
// They are written with the characters that likely gives. Nobody can tell what those
// with a question mark say.
var (
	relations = wordsOf(map[string]string{
		"≠": `≠|!=|<>|\ne|\neq|不等于|不同于|not equal to|unequal to|different from|differ from|differs from`,
		"≤": `≤|⩽|<=|\le|\leq|\leqslant|小于等于|小于或等于|等于或小于|至多|最多|at most|less than or equal to|fewer than or equal to|lower than or equal to|smaller than or equal to|equal to or less than`,
		"≥": `≥|⩾|>=|\ge|\geq|\geqslant|大于等于|大于或等于|等于或大于|至少|最少|at least|more than or equal to|greater than or equal to|higher than or equal to|larger than or equal to|equal to or more than|equal to or greater than`,
		"<": `<|＜|小于|低于|少于|不足|不到|不及|未满|less than|fewer than|lower than|smaller than|below`,
		">": `>|＞|大于|高于|多于|超过|超出|逾|more than|greater than|higher than|larger than|above|exceed|exceeds|exceeded|exceeding`,
		"?": `over|under|up to|未达|未达到`,
	})
	opposite = map[string]string{"≠": "?", "≤": ">", "≥": "<", "<": "≥", ">": "≤", "?": "?"}
	denying  = wordsOf(map[string]string{"": "不|未|没|没有|not|no|never|cannot|n't"})
	fillers  = wordsOf(map[string]string{"": `了|约|大约|about|around|approximately|roughly|$|{|}|~|\,|\;|\:|\!`})
)

// listed is a word with what it stands for.
type listed struct{ word, says string }

// wordsOf puts lists of words in one, the longest first, by their last byte.
func wordsOf(lists map[string]string) map[byte][]listed {
	out := map[byte][]listed{}
	for says, list := range lists {
		for _, w := range strings.Split(list, "|") {
			out[w[len(w)-1]] = append(out[w[len(w)-1]], listed{w, says})
		}
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b listed) int { return cmp.Or(len(b.word)-len(a.word), strings.Compare(a.word, b.word)) })
	}
	return out
}

// likely writes a character as the lists of words have it.
func likely(r rune) rune {
	switch {
	case r >= 'A' && r <= 'Z':
		return r + 'a' - 'A'
	case unicode.IsSpace(r):
		return ' '
	}
	if i := slices.Index([]rune("於過達滿約沒"), r); i >= 0 {
		return []rune("于过达满约没")[i]
	}
	return r
}

// ending takes the longest of some words from the end of a text.
func ending(text string, words map[byte][]listed) (rest, says string, ok bool) {
	if text = strings.TrimRight(text, " "); text == "" {
		return text, "", false
	}
	for _, w := range words[text[len(text)-1]] {
		if rest, ok = strings.CutSuffix(text, w.word); ok && !(w.word[0] >= 'a' && w.word[0] <= 'z' && w.word != "n't" && rest != "" && rest[len(rest)-1] >= 'a' && rest[len(rest)-1] <= 'z') {
			return rest, w.says, true
		}
	}
	return text, "", false
}

// compares reads how a value is compared with a number, by the words beside it.
func (n *Number) compares(head, tail string) {
	if ranging.MatchString(tail) {
		n.Kind = Unclear
	}
	rest, found := strings.Map(likely, head), true
	for found {
		rest, _, found = ending(rest, fillers)
	}
	rest, says, ok := ending(rest, relations)
	if !ok {
		return
	}
	if more, _, denied := ending(rest, denying); denied {
		rest, says = more, opposite[says]
	}
	if n.Kind == Value {
		n.Kind = Bound
	}
	if says == "?" {
		n.Kind = Unclear
		return
	}
	n.relation, n.lead = says, n.lead-(utf8.RuneCountInString(head)-utf8.RuneCountInString(rest))
}

// holds says whether a value is what the number says of it, with so many decimals
// if it is stated.
func (n Number) holds(x *big.Rat, decimals int) bool {
	order := x.Cmp(n.rat())
	switch n.relation {
	case "<":
		return order < 0
	case ">":
		return order > 0
	case "≤":
		return order <= 0
	case "≥":
		return order >= 0
	case "≠":
		return order != 0
	}
	return n.decimals() == decimals && decimal(rounded(x, decimals)).Cmp(n.rat()) == 0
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
	}
	return "number:" + n.relation + n.key()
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
