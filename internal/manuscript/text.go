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
	for i, r := range []rune(text) {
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
	skip := brackets(text)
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

// signs is what makes two similar sentences say different things.
func signs(text string) []string {
	type sign struct {
		at   int
		what string
	}
	all := []sign{}
	for _, w := range turns(text) {
		all = append(all, sign{w.Span[0], w.Kind})
	}
	for _, n := range numbers(text) {
		all = append(all, sign{n.Span[0], n.key()})
	}
	slices.SortStableFunc(all, func(a, b sign) int { return a.at - b.at })
	out := []string{}
	for _, s := range all {
		out = append(out, s.what)
	}
	return out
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
