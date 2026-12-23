package rawdata

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
)

// half turns full-width letters and digits into the usual ones.
func half(r rune) rune {
	if r >= '０' && r <= '９' || r >= 'Ａ' && r <= 'Ｚ' || r >= 'ａ' && r <= 'ｚ' {
		return r - 0xfee0
	}
	return r
}

// Norm is the form in which two texts are compared. No stored text has it.
func Norm(s string) string {
	return strings.ToLower(strings.Map(half, strings.Join(strings.Fields(s), " ")))
}

const gram = 5

func grams(s []rune) map[string]bool {
	out := map[string]bool{}
	for i := range len(s) - gram + 1 {
		out[string(s[i:i+gram])] = true
	}
	return out
}

// Sim is the share of common five-character pieces of two texts. A text that is
// too short for one is either the same or not.
func Sim(a, b string) float64 {
	x, y := []rune(Norm(a)), []rune(Norm(b))
	if min(len(x), len(y)) < gram {
		if slices.Equal(x, y) {
			return 1
		}
		return 0
	}
	p, q := grams(x), grams(y)
	common := 0
	for g := range p {
		if q[g] {
			common++
		}
	}
	return float64(common) / float64(len(p)+len(q)-common)
}

// fold is the form under which two keys look the same to a reader. They stay
// two keys: it only finds candidates for the researcher.
func fold(key string) string {
	s := strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		if r > 0xff00 && r < 0xff5f {
			return r - 0xfee0
		}
		return r
	}, key))
	if s != "" && strings.Trim(s, "0123456789") == "" {
		if s = strings.TrimLeft(s, "0"); s == "" {
			return "0"
		}
	}
	return s
}

// Sentence is a part of a text. The span counts code points.
type Sentence struct {
	Span library.Span `json:"span"`
	Text string       `json:"text"`
}

// sentences cuts a text at the marks that end one. The mark is in no sentence.
func sentences(text string) []Sentence {
	out, runes, from := []Sentence{}, []rune(text), 0
	add := func(to int) {
		if s := string(runes[from:to]); !blank(s) {
			out = append(out, Sentence{library.Span{from, to}, s})
		}
	}
	for i, r := range runes {
		if strings.ContainsRune("。！？；!?;\n", r) {
			add(i)
			from = i + 1
		}
	}
	add(len(runes))
	return out
}

// What became of a sentence in another version.
const (
	Equal     = "equal"
	Rewritten = "rewrite"
	Deleted   = "deleted"
	Added     = "added"
	Unclear   = "ambiguous" // several new sentences are equally close
)

// Pair joins a sentence of the old version with one of the new. Candidates are
// the new sentences between which nobody but the researcher can choose.
type Pair struct {
	Kind       string     `json:"kind"`
	Old        *Sentence  `json:"old"`
	New        *Sentence  `json:"new"`
	Candidates []Sentence `json:"candidates"`
}

// Comparing takes the product of the two numbers of sentences.
const mostPairs = 4_000_000

// Align compares two versions of a text, first the old sentences in their order
// and then what is only in the new version.
func Align(before, after string) ([]Pair, error) {
	a, b := sentences(before), sentences(after)
	if len(a)*len(b) > mostPairs {
		return nil, ErrTooLarge
	}
	out, used := make([]Pair, len(a)), make([]bool, len(b))
	for i := range a {
		out[i] = Pair{Kind: Deleted, Old: &a[i], Candidates: []Sentence{}}
	}
	for _, m := range common(a, b) {
		out[m[0]].Kind, out[m[0]].New, used[m[1]] = Equal, &b[m[1]], true
	}
	rewritten(a, b, out, used)
	for j := range b {
		if !used[j] {
			out = append(out, Pair{Kind: Added, New: &b[j], Candidates: []Sentence{}})
		}
	}
	return out, nil
}

// common finds the longest run of sentences that both versions have in order.
func common(a, b []Sentence) [][2]int {
	x, y := make([]string, len(a)), make([]string, len(b))
	for i := range a {
		x[i] = Norm(a[i].Text)
	}
	for j := range b {
		y[j] = Norm(b[j].Text)
	}
	best := make([][]int32, len(a)+1)
	for i := range best {
		best[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if best[i][j] = max(best[i+1][j], best[i][j+1]); x[i] == y[j] {
				best[i][j] = best[i+1][j+1] + 1
			}
		}
	}
	out := [][2]int{}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case x[i] == y[j]:
			out = append(out, [2]int{i, j})
			i, j = i+1, j+1
		case best[i+1][j] >= best[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

const rewriteFrom = 0.6

// rewritten pairs what is left, the closest first.
func rewritten(a, b []Sentence, out []Pair, used []bool) {
	type near struct {
		i, j int
		sim  float64
	}
	list, of := []near{}, make([][]near, len(a))
	for i := range a {
		for j := range b {
			if out[i].Kind != Equal && !used[j] {
				if s := Sim(a[i].Text, b[j].Text); s >= rewriteFrom {
					list, of[i] = append(list, near{i, j, s}), append(of[i], near{i, j, s})
				}
			}
		}
	}
	slices.SortStableFunc(list, func(x, y near) int { return cmp.Compare(y.sim, x.sim) })
	for _, x := range list {
		if out[x.i].Kind != Deleted || used[x.j] {
			continue
		}
		same := []int{}
		for _, y := range of[x.i] {
			if y.sim == x.sim && !used[y.j] {
				same = append(same, y.j)
			}
		}
		if len(same) == 1 {
			out[x.i].Kind, out[x.i].New, used[x.j] = Rewritten, &b[x.j], true
			continue
		}
		out[x.i].Kind = Unclear
		for _, j := range same {
			out[x.i].Candidates, used[j] = append(out[x.i].Candidates, b[j]), true
		}
	}
}
