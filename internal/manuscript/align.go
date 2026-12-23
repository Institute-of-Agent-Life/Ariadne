package manuscript

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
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
	shortestPart = 8       // code points of a part of a split sentence
	coverage     = 80      // percent of the sentence that its parts have to make up
	likeness     = 60      // percent of the runs that two versions of a sentence share
	mostCompared = 4000    // sentences without a partner that are compared with each other
	mostAlike    = 1 << 21 // pairs that are alike enough to be put in order
	mostSteps    = 1 << 28 // of looking for parts and for likeness, each
)

type compared struct {
	text  string // normalized
	runes []rune
	at    []Span
	size  int
	lang  string
}

func compare(list []string) []compared {
	out := []compared{}
	for _, s := range list {
		text, at := normalized(s)
		out = append(out, compared{string(text), text, at, len([]rune(s)), language(s)})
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
	// Of several equal sentences the one that the researcher tied to other words
	// comes last.
	apart := map[int]bool{}
	for _, t := range tied {
		apart[t[0]] = old[t[0]].text != now[t[1]].text
	}
	for _, last := range []bool{false, true} {
		for i, x := range old {
			if list := at[x.text]; apart[i] == last && len(list) > 0 && x.text != "" {
				a.pair(i, list[0], Same)
				at[x.text] = list[1:]
			}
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
			head := string(x.runes[:shortestPart])
			heads[head] = append(heads[head], j)
		}
	}
	type part struct{ piece, from, to int }
	steps, of := 0, make([]int, len(pieces)) // the last sentence that a piece was found in, from one
	for i, whole := range wholes {
		if used[i] {
			continue
		}
		text := whole.runes
		take, covered := []part{}, 0
		for at := 0; at+shortestPart <= len(text); at++ {
			for _, j := range heads[string(text[at:at+shortestPart])] {
				n := len(pieces[j].at)
				if steps += n; steps > mostSteps {
					a.cut = true
					return
				}
				if taken[j] || of[j] == i+1 || at+n > len(text) || !slices.Equal(text[at:at+n], pieces[j].runes) {
					continue
				}
				of[j] = i + 1
				take, covered = append(take, part{j, at, at + n}), covered+n
				at += n - 1
				break
			}
		}
		if len(take) > 1 && covered*100 >= coverage*len(text) {
			// The words that no part has go with the part beside them, in the same
			// clause if there is one, so that somebody looks at them.
			says := func(from, to int) bool {
				return slices.ContainsFunc(text[from:to], func(r rune) bool { return !unicode.IsSpace(r) && !unicode.IsPunct(r) })
			}
			last, all := len(take)-1, numbers(whole.text)
			// The sign, the unit and the comparison of a number go with its digits.
			belongs := func(from, to int, ahead bool) Span {
				i, _ := slices.BinarySearchFunc(all, from, func(n Number, at int) int { return cmp.Compare(n.Span[1], at+1) })
				for ; i < len(all) && all[i].lead < to; i++ {
					if n := all[i]; ahead && n.digits[0] >= to || !ahead && n.digits[1] <= from {
						return n.all()
					}
				}
				return Span{to, from}
			}
			for k := range take {
				from, next := 0, &take[k]
				if k > 0 {
					from = take[k-1].to
				}
				cut := from
				for at := from; k > 0 && at < next.from; at++ {
					if strings.ContainsRune(marksOfClauses, text[at]) {
						cut = at + 1
					}
				}
				if says(from, cut) {
					take[k-1].to = cut
				}
				if says(cut, next.from) {
					next.from = cut
				}
				if k > 0 {
					take[k-1].to = max(take[k-1].to, min(next.from, belongs(from, next.from, false)[1]))
					from = take[k-1].to
				}
				next.from = min(next.from, max(from, belongs(from, next.from, true)[0]))
			}
			if says(take[last].to, len(text)) {
				take[last].to = len(text)
			}
			take[last].to = max(take[last].to, belongs(take[last].to, len(text), false)[1])
			for _, p := range take {
				found(i, p.piece, Span{whole.at[p.from][0], whole.at[p.to-1][1]})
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
// share, the most alike first. A translation is never found this way, although it
// can share all its numbers.
func (a *aligner) alike() {
	type pair struct {
		both, all int32 // of the runs
		i, j      int32
	}
	holds, sizes := map[string][]int32{}, make([]int, len(a.new))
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
			holds[k] = append(holds[k], int32(j))
		}
	}
	list, steps := []pair{}, 0
	both, met := make([]int, len(a.new)), []int32{}
	n = 0
	for i, x := range a.old {
		if a.left[i] {
			continue
		}
		g := grams(x.text)
		for k := range g {
			steps += len(holds[k])
		}
		if n == mostCompared || steps > mostSteps || len(list) > mostAlike {
			a.cut = true
			break
		}
		n++
		met = met[:0]
		for k := range g {
			for _, j := range holds[k] {
				if both[j]++; both[j] == 1 {
					met = append(met, j)
				}
			}
		}
		for _, j := range met {
			k := both[j]
			both[j] = 0
			if all := len(g) + sizes[j] - k; k*100 >= likeness*all && x.lang == a.new[j].lang {
				list = append(list, pair{int32(k), int32(all), int32(i), j})
			}
		}
	}
	slices.SortFunc(list, func(x, y pair) int {
		return cmp.Or(cmp.Compare(int64(y.both)*int64(x.all), int64(x.both)*int64(y.all)), cmp.Compare(x.i+x.j, y.i+y.j), cmp.Compare(x.i, y.i))
	})
	for _, p := range list {
		if !a.left[p.i] && !a.right[p.j] {
			a.pair(int(p.i), int(p.j), Edited)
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
