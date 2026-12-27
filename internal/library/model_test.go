package library

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// The tests here play every sequence of a few steps on a small library, and
// compare each state with a plain model. The steps are only planned, never
// written, so that a sequence can go on in many ways.

var errPlayed = errors.New("played")

// play gives fn a write that is not carried out.
func (l *lab) play(t *testing.T, fn func(*refs.Tx)) {
	t.Helper()
	_, err := l.Journal.Write(refs.Request{Study: study, ID: "play", By: me, Locks: []refs.Lock{refs.Library}}, func(tx *refs.Tx) error {
		fn(tx)
		return errPlayed
	})
	is(t, err, errPlayed)
}

func subsets(n int) (out [][]int) {
	for bits := range 1 << n {
		list := []int{}
		for i := range n {
			if bits>>i&1 == 1 {
				list = append(list, i)
			}
		}
		out = append(out, list)
	}
	return out
}

// ruling is the model of one adoption: which of its parts were let go, and
// which reviews wait.
type ruling struct {
	target   refs.Ref
	passages []int // the paragraphs that it cites, by their place in the claim
	numbers  int   // how many equal numbers stand in its second passage
	open     []int
	lost     [4]bool // passages, then numbers
	revised  bool
}

type world struct {
	corrected [3]bool
	of        [2]ruling
	lines     int
}

func (w *world) holds(j ruling, i int) bool { return !w.corrected[j.passages[i]] && !j.lost[i] }

func (w *world) correct(p int) {
	w.corrected[p] = true
	for k := range w.of {
		j := &w.of[k]
		if slices.Contains(j.passages, p) {
			w.lines++
			j.open = append(slices.Clone(j.open), w.lines)
		}
	}
}

// settle says whether some reviews may keep these parts, and lets the others go.
func (w *world) settle(k int, seq []int, state string, keep Parts) bool {
	j := &w.of[k]
	if state == Kept {
		good := len(keep.Passages) > 0
		for _, i := range keep.Passages {
			good = good && w.holds(*j, i)
		}
		for _, n := range keep.Statistics {
			good = good && !j.lost[2+n] && slices.Contains(keep.Passages, 1)
		}
		if !good {
			return false
		}
	}
	for i := range j.passages {
		j.lost[i] = j.lost[i] || !slices.Contains(keep.Passages, i)
	}
	for n := range j.numbers {
		j.lost[2+n] = j.lost[2+n] || !slices.Contains(keep.Statistics, n)
	}
	w.lines++
	j.open = slices.DeleteFunc(slices.Clone(j.open), func(n int) bool { return slices.Contains(seq, n) })
	j.revised = j.revised || state == Revised
	return true
}

// A review belongs to one adoption, and what it keeps to one part of it. The
// first adoption cites paragraphs 0 and 1 and gives the number of the second
// one twice. The other adoption cites 0 and 2.
func TestEveryReview(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.number(t)
	coef := Statistic{Kind: "coef", Value: "0.42", Unit: "raw", Passage: l.passage["p1"], ValueSpan: Span{3, 7}}
	l.draft(t, "c", 0, statement("association", l.cite("support", "p0", "p1")...), coef, coef)
	l.adopt(t, "c")
	adopted := l.claim["c"]
	o, err := l.SetMeasurable(study, me, MeasurableRequest{l.head("c", 2), new("量表"), "yes"})
	must(t, err)
	l.draft(t, "c", 3, statement("association", l.cite("support", "p0", "p2")...))
	l.adopt(t, "c")
	first := world{of: [2]ruling{{target: o.Ref, passages: []int{0, 1}, numbers: 2}, {target: l.claim["c"], passages: []int{0, 2}}}}
	states := 0
	var step func(tx refs.Tx, w world, said string, depth int)
	check := func(r *Reader, w world, said string) {
		states++
		ask := func(ref refs.Ref, p Parts, want bool) {
			v, err := r.Admissible(ref, "support", p)
			if err != nil || v.OK != want {
				t.Fatalf("%s: version %d, %v: %+v %v, want %v", said, ref.Version, p, v, err, want)
			}
		}
		for k, j := range w.of {
			usable := len(j.open) == 0 && !j.revised
			versions := []refs.Ref{j.target}
			if k == 0 {
				versions = append(versions, adopted)
			}
			for _, ref := range versions {
				for i := range j.passages {
					ask(ref, Parts{Passages: []int{i}}, usable && w.holds(j, i))
				}
				for n := range j.numbers {
					ask(ref, Parts{[]int{1}, []int{n}}, usable && w.holds(j, 1) && !j.lost[2+n])
				}
			}
		}
	}
	step = func(tx refs.Tx, w world, said string, depth int) {
		check(l.At(&tx.View), w, said)
		if depth == 0 {
			return
		}
		for p := range 3 {
			ref := l.passage[fmt.Sprint("p", p)]
			for _, status := range []string{Amended, Active} {
				if status == Active && !w.corrected[p] {
					continue
				}
				next, now := tx, w
				must(t, l.At(&next.View).mark(&next, StatusRequest{ID: "paper", Status: status, Reason: "理由", Affected: Affected{Passages: []refs.Ref{ref}}}))
				if status == Active {
					now.corrected[p] = false
				} else {
					now.correct(p)
					now.lines++ // the claim of the helper cites all three
				}
				step(next, now, fmt.Sprintf("%s; %s %d", said, status, p), depth-1)
			}
		}
		for k, j := range w.of {
			settle := func(seq []int, state string, keep Parts) {
				next, now := tx, w
				does := fmt.Sprintf("%s; reviews %d of adoption %d %s %v", said, seq, k, state, keep)
				want := now.settle(k, seq, state, keep)
				err := l.At(&next.View).settle(&next, ReviewRequest{Target: j.target, BaseSeq: w.lines, Settles: seq, State: state, Keep: keep, Reason: "理由"})
				if (err == nil) != want {
					t.Fatalf("%s: %v, want %v", does, err, want)
				}
				if want {
					step(next, now, does, depth-1)
				}
			}
			for _, some := range subsets(len(j.open))[1:] {
				for i := range some {
					some[i] = j.open[some[i]]
				}
				settle(some, Revised, Parts{})
				for _, passages := range subsets(len(j.passages)) {
					for _, numbers := range subsets(j.numbers) {
						settle(some, Kept, Parts{passages, numbers})
					}
				}
			}
		}
	}
	l.play(t, func(tx *refs.Tx) { step(*tx, first, "adopted", 4) })
	t.Log(states, "states")
}

// The state of a source is the worst of its places. Only a restoration of a
// place lifts what was said about it.
func TestEveryState(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	source := l.write(t, "s", 0, []byte("甲\n乙\n"), "text", "other")
	about := []Affected{{All: true}}
	for i, x := range []string{"甲", "乙"} {
		l.quote(t, x, Excerpt{Source: source, Loc: Loc{Page: 1, Paragraph: i + 1}, Quote: x, Span: Span{0, 1}})
		about = append(about, Affected{Passages: []refs.Ref{l.passage[x]}})
	}
	// Place 0 is the whole file.
	type model struct {
		state [3]string
		void  [3]bool
	}
	states := 0
	var step func(tx refs.Tx, m model, said string, depth int)
	step = func(tx refs.Tx, m model, said string, depth int) {
		states++
		r, want := l.At(&tx.View), Active
		for _, s := range []string{Amended, Retracted} {
			if slices.Contains(m.state[:], s) {
				want = s
			}
		}
		got, err := r.States(study, []refs.Ref{source})
		if err != nil || got[source] != want {
			t.Fatalf("%s: %s %v, want %s", said, got[source], err, want)
		}
		if _, err = r.Visible([]Allowed{{Source: source, Level: "metadata"}}, "excerpt"); (err == nil) != (want != Retracted) {
			t.Fatalf("%s: the source is %s, and to send it gives %v", said, want, err)
		}
		for i, x := range []string{"甲", "乙"} {
			v, err := r.Admissible(l.passage[x], "", Parts{})
			if err != nil || v.OK == m.void[i+1] {
				t.Fatalf("%s: %s is %+v %v", said, x, v, err)
			}
			_, err = r.Visible([]Allowed{{source, "passages", []refs.Ref{l.passage[x]}}}, "excerpt")
			if (err == nil) != (want != Retracted && !m.void[i+1]) {
				t.Fatalf("%s: to send %s gives %v", said, x, err)
			}
		}
		if depth == 0 {
			return
		}
		for place, a := range about {
			for _, status := range []string{Active, Amended, Retracted} {
				next, now := tx, m
				must(t, l.At(&next.View).mark(&next, StatusRequest{ID: "s", Target: &source, Status: status, Reason: "理由", Affected: a}))
				for i := range 3 {
					if i != place && place != 0 {
						continue
					}
					if status == Active {
						now.state[i] = ""
					} else if i == place && now.state[i] != Retracted {
						now.state[i] = status
					}
					now.void[i] = status != Active
				}
				step(next, now, fmt.Sprintf("%s; %s %d", said, status, place), depth-1)
			}
		}
	}
	l.play(t, func(tx *refs.Tx) { step(*tx, model{}, "imported", 4) })
	t.Log(states, "states")
}

// One request may withdraw places of several editions, which have several files.
// An edition that came later has only the faults of its own file, as if there had
// been a request for each place. The editions of that time have them all.
func TestEveryEdition(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	texts := map[byte]string{'A': "甲\n乙\n", 'B': "丙\n丁\n", 'C': "戊\n己\n"}
	const files = "ABBAC" // the file of each edition
	editions := []refs.Ref{}
	cite := map[string]Claim{} // a draft for each edition, by its number and paragraph
	for i, f := range []byte(files) {
		ref := l.write(t, "s", i, []byte(texts[f]), "text", "other")
		editions = append(editions, ref)
		for n := range 2 {
			name := fmt.Sprintf("%d%d", i+1, n+1)
			l.quote(t, name, Excerpt{Source: ref, Loc: Loc{Page: 1, Paragraph: n + 1}, Quote: string([]rune(texts[f])[2*n]), Span: Span{0, 1}})
			l.draft(t, "c"+name, 0, statement("association", l.cite("support", name)...))
			must(t, l.Read(study, func(r *Reader) (err error) { cite[name], err = r.Claim(l.claim["c"+name]); return err }))
		}
	}
	// Each place is named after the first passage that was quoted there.
	places := []string{"11", "21"}
	file := func(place string) byte { return files[place[0]-'1'] }
	requests := [][]int{{0}, {1}, {0, 1}}
	type model struct {
		void [2]bool
		of   [len(files)][2]string // what was said about each place, as it counts for an edition
	}
	states := 0
	check := func(r *Reader, m model, said string) {
		states++
		for i, ref := range editions {
			want := Active
			for _, s := range []string{Amended, Retracted} {
				if slices.Contains(m.of[i][:], s) {
					want = s
				}
			}
			got, err := r.States(study, []refs.Ref{ref})
			if err != nil || got[ref] != want {
				t.Fatalf("%s: edition %d is %s %v, want %s", said, i+1, got[ref], err, want)
			}
			if _, err = r.Visible([]Allowed{{Source: ref, Level: "metadata"}}, "excerpt"); (err == nil) != (want != Retracted) {
				t.Fatalf("%s: edition %d is %s, and to send it gives %v", said, i+1, want, err)
			}
			for n := range 2 {
				name, void := fmt.Sprintf("%d%d", i+1, n+1), false
				for k, place := range places {
					void = void || m.void[k] && file(place) == files[i] && place[1] == name[1]
				}
				v, err := r.Admissible(l.passage[name], "", Parts{})
				if err != nil || v.OK == void {
					t.Fatalf("%s: passage %s is %+v %v", said, name, v, err)
				}
				_, err = r.Visible([]Allowed{{ref, "passages", []refs.Ref{l.passage[name]}}}, "excerpt")
				if (err == nil) != (want != Retracted && !void) {
					t.Fatalf("%s: to send passage %s gives %v", said, name, err)
				}
				reasons := []string{}
				if void {
					reasons = append(reasons, "passage_affected")
				}
				if want != Active {
					reasons = append(reasons, "source_"+want)
				}
				if got, err := r.Unadoptable(cite[name]); err != nil || !slices.Equal(got, reasons) {
					t.Fatalf("%s: against a claim from %s there is %v %v, want %v", said, name, got, err, reasons)
				}
			}
		}
	}
	var step func(tx refs.Tx, m model, said string, depth int)
	step = func(tx refs.Tx, m model, said string, depth int) {
		check(l.At(&tx.View), m, said)
		if depth == 0 {
			return
		}
		for _, status := range []string{Active, Amended, Retracted} {
			for _, request := range requests {
				next, now, a := tx, m, Affected{}
				through := 0
				for _, k := range request {
					a.Passages = append(a.Passages, l.passage[places[k]])
					through = max(through, int(places[k][0]-'0'))
				}
				must(t, l.At(&next.View).mark(&next, StatusRequest{ID: "s", Status: status, Reason: "理由", Affected: a}))
				for _, k := range request {
					now.void[k] = status != Active
					for i := range now.of {
						if status == Active {
							now.of[i][k] = ""
						} else if (i < through || files[i] == file(places[k])) && now.of[i][k] != Retracted {
							now.of[i][k] = status
						}
					}
				}
				step(next, now, fmt.Sprintf("%s; %s %v", said, status, request), depth-1)
			}
		}
	}
	l.play(t, func(tx *refs.Tx) { step(*tx, model{}, "imported", 3) })
	t.Log(states, "states")
}
