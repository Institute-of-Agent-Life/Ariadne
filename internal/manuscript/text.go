package manuscript

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
)

// Span is a half-open range of code points in the text of one version.
type Span = library.Span

func cut(text string, s Span) string { return string([]rune(text)[s[0]:s[1]]) }

func inside(a, b Span) bool { return b[0] <= a[0] && a[1] <= b[1] }
func meets(a, b Span) bool  { return max(a[0], b[0]) < min(a[1], b[1]) }

// joined says whether a character belongs to the one before it, as an accent or
// a variation selector does.
func joined(r rune) bool { return unicode.In(r, unicode.Mn, unicode.Me) || r == '\u200d' }

// quoted checks a range that a request names: it has to hold the words that the
// request shows, and may cut neither a number nor a character with its accents.
func quoted(text string, s Span, words string) error {
	runes := []rune(text)
	if s[0] < 0 || s[1] <= s[0] || s[1] > len(runes) || string(runes[s[0]:s[1]]) != words {
		return refuse(library.QuoteMismatch)
	}
	for _, at := range s {
		if at < len(runes) && at > 0 && (joined(runes[at]) || runes[at-1] == '\u200d') {
			return refuse("span_cuts_character")
		}
		for _, n := range numbers(text) {
			if n.digits[0] < at && at < n.digits[1] || at == n.digits[0] && n.negative && at == s[0] {
				return refuse("span_cuts_number")
			}
		}
	}
	return nil
}

// normalized gives the form in which texts are compared: one space for any white
// space, plain letters and digits for full-width ones, and small ASCII letters.
// Every character of it comes with the range of the original that it stands for.
func normalized(text string) (out []rune, at []Span) {
	runes := []rune(text)
	out, at = make([]rune, 0, len(runes)), make([]Span, 0, len(runes))
	for i, r := range runes {
		switch {
		case unicode.IsSpace(r):
			if len(out) == 0 {
				continue
			}
			if out[len(out)-1] == ' ' {
				at[len(at)-1][1] = i + 1
				continue
			}
			r = ' '
		case r >= '０' && r <= '９', r >= 'Ａ' && r <= 'Ｚ', r >= 'ａ' && r <= 'ｚ':
			r -= 0xfee0
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		out, at = append(out, r), append(at, Span{i, i + 1})
	}
	if n := len(out) - 1; n >= 0 && out[n] == ' ' {
		out, at = out[:n], at[:n]
	}
	return out, at
}

func norm(text string) string {
	out, _ := normalized(text)
	return string(out)
}

// grams lists the runs of five characters in a text that is already normalized.
func grams(norm string) map[string]bool {
	runes, out := []rune(norm), map[string]bool{}
	for i := 0; i+5 <= len(runes); i++ {
		out[string(runes[i:i+5])] = true
	}
	return out
}

const (
	sentenceEnds = "。！？!?.．"
	closers      = "”’」』）)]】》\"'*_"
)

var (
	// Periods that end no sentence, and those that end one only before a capital.
	abbreviations = map[string]bool{"e.g": true, "i.e": true, "cf": true, "vs": true, "viz": true, "fig": true, "figs": true, "eq": true, "eqs": true, "tab": true,
		"sec": true, "ch": true, "ref": true, "refs": true, "al": true, "dr": true, "mr": true, "mrs": true, "ms": true, "prof": true, "st": true,
		"no": true, "nos": true, "p": true, "pp": true, "vol": true, "ed": true, "eds": true, "approx": true, "ca": true, "resp": true, "w.r.t": true}
	sometimes = map[string]bool{"etc": true, "inc": true, "ltd": true, "co": true, "corp": true, "u.s": true, "u.k": true, "ph.d": true}
)

const longestBracket = 400

// brackets finds the end of every bracket. What stands inside one is part of the
// sentence around it, as a citation is.
func brackets(text []rune) map[int]int {
	out, open := map[int]int{}, []int{}
	pairs := map[rune]rune{')': '(', '）': '（', ']': '['}
	for i, r := range text {
		if strings.ContainsRune("(（[", r) {
			open = append(open, i)
		} else if start, ok := pairs[r]; ok {
			for n := len(open) - 1; n >= 0 && n >= len(open)-8; n-- {
				if text[open[n]] == start {
					if i-open[n] <= longestBracket {
						out[open[n]] = i
					}
					open = open[:n]
					break
				}
			}
		}
	}
	return out
}

// sentences splits the text of a paragraph.
func sentences(paragraph string) []Span {
	text := []rune(paragraph)
	skip, at := brackets(text), counter(paragraph)
	for _, x := range strange(paragraph) {
		skip[at(x[0])] = at(x[1]) - 1
	}
	out, start := []Span{}, 0
	add := func(end int) {
		s := Span{start, end}
		for s[0] < s[1] && unicode.IsSpace(text[s[0]]) {
			s[0]++
		}
		for s[0] < s[1] && unicode.IsSpace(text[s[1]-1]) {
			s[1]--
		}
		if s[0] < s[1] {
			out = append(out, s)
		}
		start = end
	}
	for i := 0; i < len(text); i++ {
		if end := skip[i]; end > 0 {
			i = end
			continue
		}
		if !strings.ContainsRune(sentenceEnds, text[i]) {
			continue
		}
		end := i + 1
		for end < len(text) && (strings.ContainsRune(sentenceEnds+closers, text[end]) || joined(text[end])) {
			end++
		}
		if ends(text, start, i, end) {
			add(end)
		}
		i = end - 1
	}
	add(len(text))
	return out
}

// ends decides whether the mark at i closes the sentence from start. The next
// sentence would begin at end.
func ends(text []rune, start, i, end int) bool {
	if strings.ContainsRune("。！？", text[i]) || end == len(text) {
		return true
	}
	if next := text[end]; next < unicode.MaxASCII && !unicode.IsSpace(next) || i > 0 && unicode.IsDigit(text[i-1]) && unicode.IsDigit(next) {
		return false // a decimal, an address or the name of a file
	}
	if text[i] != '.' {
		return true
	}
	from := i
	for from > start && !unicode.IsSpace(text[from-1]) && !strings.ContainsRune("(（[,，;；", text[from-1]) && text[from-1] < unicode.MaxASCII {
		from--
	}
	word := strings.ToLower(string(text[from:i]))
	for end < len(text) && unicode.IsSpace(text[end]) {
		end++
	}
	switch {
	case end == len(text):
		return true
	case abbreviations[word], len(word) == 1 && unicode.IsLetter(rune(word[0])):
		return false
	case sometimes[word]:
		return unicode.IsUpper(text[end]) || unicode.Is(unicode.Han, text[end])
	}
	// "1." at the start numbers an item.
	return strings.Trim(word, "0123456789") != "" || strings.TrimSpace(string(text[start:from])) != ""
}

// The fixed words. Longer ones come first, because the first that fits is taken.
const (
	ups      = `正相[关關]|正向|提高|提升|增加|增强|增強|上升|升高|更高|更强|更強|更多|更大|越高|越强|越強|越多|越大|升|\b(?:increas(?:e|es|ed|ing)|higher|greater|stronger|more|rais(?:e|es|ed)|rises?|rose|improv(?:e|es|ed)|positive(?:ly)?)\b`
	downs    = `[负負]相[关關]|[负負]向|降低|[减減]少|[减減]弱|下降|更低|更弱|更少|更小|越低|越弱|越少|越小|降|\b(?:decreas(?:e|es|ed|ing)|lower(?:s|ed)?|weaker|less|fewer|reduc(?:e|es|ed)|falls?|fell|negative(?:ly)?)\b`
	harmless = `非常|[无無][论論]|不[仅僅]|不但`
	denials  = `不|未|没|沒|无|無|非|否|\b(?:not|no|never|without|neither|nor|cannot)\b|n't\b`
	causes   = `[导導]致|促[进進]|促使|引起|引[发發]|造成|致使|使得|\b(?:caus(?:e|es|ed|ing)|leads? to|led to|results? in|resulted in|driv(?:es?|ing)|drove|induc(?:e|es|ed))\b`
	wholes   = `全[样樣]本|全[体體]|所有|整[体體]|全部|\b(?:full sample|whole sample|all (?:participants|respondents|subjects|firms|users)|overall)\b`
)

var (
	turning = regexp.MustCompile(`(?i)(` + harmless + `)|(` + ups + `)|(` + downs + `)|(` + denials + `)`)
	causing = regexp.MustCompile(`(?i)` + causes)
	whole   = regexp.MustCompile(`(?i)` + wholes)
)

// Word is a word in a sentence and what it stands for.
type Word struct {
	Kind string `json:"kind"`
	Span Span   `json:"span"`
	Text string `json:"text"`
}

const (
	up       = "+"
	down     = "-"
	negation = "not"
)

// turns lists the words that give a statement its direction or deny it.
func turns(text string) []Word {
	out, at := []Word{}, counter(text)
	for _, m := range turning.FindAllStringSubmatchIndex(text, -1) {
		for i, kind := range []string{"", up, down, negation} {
			if m[2*i+2] >= 0 && kind != "" {
				out = append(out, Word{kind, Span{at(m[0]), at(m[1])}, text[m[0]:m[1]]})
			}
		}
	}
	return out
}

func find(re *regexp.Regexp, kind, text string) []Word {
	out, at := []Word{}, counter(text)
	for _, m := range re.FindAllStringIndex(text, -1) {
		if m[0] < m[1] {
			out = append(out, Word{kind, Span{at(m[0]), at(m[1])}, text[m[0]:m[1]]})
		}
	}
	return out
}

// counter turns rising byte offsets into code points.
func counter(text string) func(int) int {
	bytes, runes := 0, 0
	return func(to int) int {
		if to < bytes {
			bytes, runes = 0, 0
		}
		for range text[bytes:to] {
			runes++
		}
		bytes = to
		return runes
	}
}

var comparing = regexp.MustCompile(`(?i)(<=|\\leq?\b|至多|最多|\bat most\b)|(>=|\\geq?\b|至少|最少|\bat least\b)|(小[于於]|低[于於]|少[于於]|不足|不到|\b(?:below|under)\b)|(大[于於]|高[于於]|多[于於]|超[过過]|\b(?:above|over|exceed(?:s|ed|ing)?)\b)`)

// meaning is a word or a number that gives a statement its sense, with the words
// that lead to it in its clause. They tell what it is said of.
type meaning struct {
	Word
	of string
}

// reading is a sentence with the words and numbers that give it its sense. It is
// read once and as a whole, so that no part of it loses what belongs to a number.
type reading struct {
	runes   []rune
	numbers []Number
	words   []Word
}

func readingOf(text string) reading {
	r := reading{runes: []rune(text), numbers: numbers(text)}
	all, at := turns(text), counter(text)
	for _, m := range comparing.FindAllStringSubmatchIndex(text, -1) {
		for i, kind := range []string{"≤", "≥", "<", ">"} {
			if m[2*i+2] >= 0 {
				all = append(all, Word{kind, Span{at(m[0]), at(m[1])}, text[m[0]:m[1]]})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b Word) int { return a.Span[0] - b.Span[0] })
	k := 0
	for _, w := range all {
		for k < len(r.numbers) && r.numbers[k].Span[1] <= w.Span[0] {
			k++
		}
		if k == len(r.numbers) || !meets(w.Span, r.numbers[k].all()) { // the number says it
			r.words = append(r.words, w)
		}
	}
	for _, n := range r.numbers {
		r.words = append(r.words, Word{n.says(), n.all(), string(r.runes[n.lead:n.Span[1]])})
	}
	slices.SortStableFunc(r.words, func(a, b Word) int { return a.Span[0] - b.Span[0] })
	return r
}

func (r reading) whole() Span { return Span{0, len(r.runes)} }

// in lists the words and numbers of a range in their order, by their places in it.
// One that the range cuts belongs to it.
func (r reading) in(s Span) []meaning {
	first, _ := slices.BinarySearchFunc(r.words, s[0], func(w Word, at int) int { return w.Span[0] - at })
	for first > 0 && r.words[first-1].Span[1] > s[0] {
		first--
	}
	out, last := []meaning{}, s[0]
	for _, w := range r.words[first:] {
		if w.Span[0] >= s[1] {
			break
		}
		from := max(w.Span[0], s[0])
		lead := r.runes[max(min(last, from), from-around):from]
		for i := len(lead) - 1; i >= 0; i-- {
			if strings.ContainsRune(marksOfClauses, lead[i]) {
				lead = lead[i+1:]
				break
			}
		}
		class, _, _ := strings.Cut(w.Kind, ":")
		if one(class, up, down) {
			class = "way"
		}
		of := strings.TrimFunc(norm(string(lead)), func(r rune) bool { return !unicode.IsLetter(r) })
		if of != "" {
			of = class + " " + of
		}
		if w.Kind != negation {
			last = w.Span[1]
		}
		to := min(w.Span[1], s[1])
		out = append(out, meaning{Word{w.Kind, Span{from - s[0], to - s[0]}, string(r.runes[from:to])}, of})
	}
	return out
}

// mostPaired is how many words of two sentences are set against each other.
const mostPaired = 1 << 16

// contrast lists the words and numbers with a meaning that only one of two texts has.
// First what is said of the same thing belongs together, wherever it stands. The
// rest says the same if it does so place by place. Otherwise only words that say it
// of nothing by name are paired, in their order. Those that lead to nothing else, or
// to two things, have no name.
func contrast(x, y []meaning) (was, is []Word) {
	for _, list := range [][]meaning{x, y} {
		times := map[string]int{}
		for _, m := range list {
			times[m.of]++
		}
		for i, m := range list {
			if times[m.of] > 1 {
				list[i].of = ""
			}
		}
	}
	named := func(list []meaning) map[string]string {
		out := map[string]string{}
		for _, m := range list {
			if m.of != "" {
				out[m.of] = m.Kind
			}
		}
		return out
	}
	old, now := named(x), named(y)
	kept := func(m meaning) bool { return m.of != "" && old[m.of] == m.Kind && now[m.of] == m.Kind }
	x, y = slices.DeleteFunc(x, kept), slices.DeleteFunc(y, kept)
	if slices.EqualFunc(x, y, func(v, w meaning) bool { return v.Kind == w.Kind && now[v.of] == "" && old[w.of] == "" }) {
		return []Word{}, []Word{}
	}
	same := func(v, w meaning) bool { return v.Kind == w.Kind && v.of == w.of }
	for len(x) > 0 && len(y) > 0 && same(x[0], y[0]) {
		x, y = x[1:], y[1:]
	}
	for len(x) > 0 && len(y) > 0 && same(x[len(x)-1], y[len(y)-1]) {
		x, y = x[:len(x)-1], y[:len(y)-1]
	}
	most := make([][]int, len(x)+1) // how many can be paired from two places on
	if len(x)*len(y) > mostPaired {
		same = func(meaning, meaning) bool { return false }
	} else {
		for i := len(x); i >= 0; i-- {
			most[i] = make([]int, len(y)+1)
			for j := len(y) - 1; j >= 0 && i < len(x); j-- {
				if most[i][j] = max(most[i+1][j], most[i][j+1]); same(x[i], y[j]) {
					most[i][j] = 1 + most[i+1][j+1]
				}
			}
		}
	}
	was, is = []Word{}, []Word{}
	for len(x) > 0 || len(y) > 0 {
		i, j := len(most)-1-len(x), 0
		if len(most[0]) > 0 {
			j = len(most[0]) - 1 - len(y)
		}
		switch {
		case len(x) > 0 && len(y) > 0 && same(x[0], y[0]):
			x, y = x[1:], y[1:]
		case len(y) == 0 || len(x) > 0 && (len(most[0]) == 0 || most[i+1][j] >= most[i][j+1]):
			was, x = append(was, x[0].Word), x[1:]
		default:
			is, y = append(is, y[0].Word), y[1:]
		}
	}
	return was, is
}

// language tells Chinese from other text by most of its letters.
func language(text string) string {
	han, other := 0, 0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			han++
		} else if unicode.IsLetter(r) {
			other++
		}
	}
	switch {
	case han == 0 && other == 0:
		return ""
	case han*4 >= other: // a word has some letters more than its Chinese counterpart
		return "han"
	}
	return "other"
}
