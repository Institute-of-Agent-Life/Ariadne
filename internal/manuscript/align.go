package manuscript

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	Same      = "same"
	Edited    = "edited"
	Rewritten = "rewritten" // only their places say that two sentences belong together
	Split     = "split"
	Merged    = "merged"

	Inherited = "inherited"
	Reconfirm = "needs_reconfirm"
)

// match pairs a part of an old sentence with a part of a new one.
type match struct {
	old, new       int
	source, target Span
	how            string
}

const (
	shortestPart = 8    // code points of a part of a split sentence
	coverage     = 80   // percent of the sentence that its parts have to make up
	likeness     = 60   // percent of the runs that two versions of a sentence share
	mostCompared = 4000 // sentences without a partner that are compared with each other
)

type compared struct {
	text string // normalized
	at   []Span
	size int
	lang string
}

func compare(list []string) []compared {
	out := []compared{}
	for _, s := range list {
		text, at := normalized(s)
		out = append(out, compared{string(text), at, len([]rune(s)), language(s)})
	}
	return out
}

func (c compared) whole() Span { return Span{0, c.size} }

// align finds the sentences of the old version in the new one. The steps have a
// fixed order: equal texts, parts and joins, then the pairs that the researcher
// tied together, texts that differ only in numbers, then likeness, and last the place between two sure neighbours.
func align(before, after []string, tied [][2]int) (out []match, whole bool) {
	old, now := compare(before), compare(after)
	a := &aligner{old: old, new: now, left: make([]bool, len(old)), right: make([]bool, len(now))}
	at := map[string][]int{}
	for j, x := range now {
		at[x.text] = append(at[x.text], j)
	}
	for i, x := range old {
		if list := at[x.text]; len(list) > 0 && x.text != "" {
			a.pair(i, list[0], Same)
			at[x.text] = list[1:]
		}
	}
	a.parts(old, now, a.left, a.right, func(whole, part int, s Span) { a.add(match{whole, part, s, now[part].whole(), Split}) })
	a.parts(now, old, a.right, a.left, func(whole, part int, s Span) { a.add(match{part, whole, old[part].whole(), s, Merged}) })
	for _, t := range tied {
		if !a.left[t[0]] && !a.right[t[1]] {
			a.pair(t[0], t[1], Edited)
		}
	}
	a.numbered()
	a.alike()
	a.between()
	slices.SortFunc(a.out, func(x, y match) int { return cmp.Or(x.old-y.old, x.new-y.new) })
	return a.out, !a.cut
}

type aligner struct {
	old, new    []compared
	left, right []bool // those that have a partner
	out         []match
	cut         bool // more was left than is compared
}

func (a *aligner) add(m match) {
	a.out, a.left[m.old], a.right[m.new] = append(a.out, m), true, true
}

func (a *aligner) pair(i, j int, how string) {
	a.add(match{i, j, a.old[i].whole(), a.new[j].whole(), how})
}

// parts looks for sentences whose text was divided among several others. The
// parts may stand anywhere.
func (a *aligner) parts(wholes, pieces []compared, used, taken []bool, found func(whole, part int, at Span)) {
	heads := map[string][]int{} // by the shortest part that can begin with them
	for j, x := range pieces {
		if !taken[j] && len(x.at) >= shortestPart {
			head := string([]rune(x.text)[:shortestPart])
			heads[head] = append(heads[head], j)
		}
	}
	type part struct {
		piece int
		at    Span
	}
	for i, whole := range wholes {
		if used[i] {
			continue
		}
		text := []rune(whole.text)
		take, covered := []part{}, 0
		for at := 0; at+shortestPart <= len(text); at++ {
			for _, j := range heads[string(text[at:at+shortestPart])] {
				n := len(pieces[j].at)
				if taken[j] || at+n > len(text) || string(text[at:at+n]) != pieces[j].text || slices.ContainsFunc(take, func(p part) bool { return p.piece == j }) {
					continue
				}
				take, covered = append(take, part{j, Span{whole.at[at][0], whole.at[at+n-1][1]}}), covered+n
				at += n - 1
				break
			}
		}
		if len(take) > 1 && covered*100 >= coverage*len(text) {
			for _, p := range take {
				found(i, p.piece, p.at)
			}
		}
	}
}

var digits = regexp.MustCompile(`[0-9][0-9.,]*`)

// numbered pairs what differs only in its numbers. A short sentence with another
// number shares too few runs to be found by likeness.
func (a *aligner) numbered() {
	words := func(list []compared, used []bool) map[string][]int {
		out := map[string][]int{}
		for i, x := range list {
			if text := digits.ReplaceAllString(x.text, "#"); !used[i] && text != x.text && len([]rune(strings.ReplaceAll(text, "#", ""))) >= 3 {
				out[text] = append(out[text], i)
			}
		}
		return out
	}
	old, now := words(a.old, a.left), words(a.new, a.right)
	for _, text := range slices.Sorted(maps.Keys(old)) {
		if i, j := old[text], now[text]; len(i) == 1 && len(j) == 1 {
			a.pair(i[0], j[0], Edited)
		}
	}
}

// alike pairs what is left by the runs of five characters that two sentences
// share, the most alike first.
func (a *aligner) alike() {
	type pair struct {
		both, all int // of the runs
		i, j      int
	}
	holds, sizes := map[string][]int{}, map[int]int{}
	n := 0
	for j, x := range a.new {
		if a.right[j] {
			continue
		}
		if n == mostCompared {
			a.cut = true
			break
		}
		g := grams(x.text)
		n, sizes[j] = n+1, len(g)
		for k := range g {
			holds[k] = append(holds[k], j)
		}
	}
	list := []pair{}
	n = 0
	for i, x := range a.old {
		if a.left[i] {
			continue
		}
		if n == mostCompared {
			a.cut = true
			break
		}
		n++
		g, both := grams(x.text), map[int]int{}
		for k := range g {
			for _, j := range holds[k] {
				both[j]++
			}
		}
		for j, k := range both {
			if all := len(g) + sizes[j] - k; k*100 >= likeness*all {
				list = append(list, pair{k, all, i, j})
			}
		}
	}
	slices.SortFunc(list, func(x, y pair) int { return cmp.Or(y.both*x.all-x.both*y.all, x.i+x.j-y.i-y.j, x.i-y.i) })
	for _, p := range list {
		if !a.left[p.i] && !a.right[p.j] {
			a.pair(p.i, p.j, Edited)
		}
	}
}

// between pairs a sentence with the one that stands in its place, between the
// same two neighbours. It never pairs two languages: that is for the researcher.
func (a *aligner) between() {
	partner := make([]int, len(a.old))
	for i := range partner {
		partner[i] = -1
	}
	for _, m := range a.out {
		if m.how == Same || m.how == Edited {
			partner[m.old] = m.new
		}
	}
	after := make([]int, len(a.old)+1) // the partner of the next one that has any
	after[len(a.old)] = -1
	for i := len(a.old) - 1; i >= 0; i-- {
		if after[i] = after[i+1]; partner[i] >= 0 {
			after[i] = partner[i]
		}
	}
	before := -1
	for i := range a.old {
		if partner[i] >= 0 {
			before = partner[i]
			continue
		}
		if a.left[i] || before < 0 {
			continue
		}
		for j := before + 1; j < after[i+1]; j++ {
			if !a.right[j] {
				if a.old[i].lang == a.new[j].lang {
					a.pair(i, j, Rewritten)
				}
				break
			}
		}
	}
}
