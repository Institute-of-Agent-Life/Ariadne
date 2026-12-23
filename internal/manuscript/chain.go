package manuscript

import (
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Link is one step from a sentence to what it rests on. Every step names a fixed
// version.
type Link struct {
	Kind      string     `json:"kind"` // sentence, run, comparison, measurement, claim, passage, source, sample, model, or evidence that nothing else may be said about
	Ref       refs.Ref   `json:"ref"`
	Assertion string     `json:"assertion,omitempty"`
	Result    *ResultLoc `json:"result,omitempty"`
	Label     string     `json:"label,omitempty"`
	Hidden    string     `json:"hidden,omitempty"`

	parts []int // the passages of a claim in the library that were used
}

// Chain finds the shortest way from a sentence to the sample or the model of a
// run, or to a source. If there is none it ends at the first basis that may not
// be shown, and is empty without such a one.
func (s *Store) Chain(study refs.Study, sentence refs.Ref, to string) ([]Link, error) {
	if !one(to, "sample", "model", "source") {
		return nil, invalid("to")
	}
	if sentence.Study != study {
		return nil, refs.ErrStudy
	}
	paper, _, _ := strings.Cut(sentence.ID, "/")
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	// What its evidence hides is said at the evidence.
	document, _, _ := cutSentence(sentence)
	if state, err := d.closed(document); err != nil {
		return nil, err
	} else if state != open {
		return []Link{{Kind: "sentence", Hidden: hidden(state)}}, nil
	}
	text, err := d.reads(sentence)
	if err != nil {
		return nil, err
	}
	hides := []Link{}
	todo := [][]Link{{{Kind: "sentence", Ref: sentence, Label: text}}}
	seen := map[string]bool{}
	for len(todo) > 0 {
		path := todo[0]
		todo = todo[1:]
		last := path[len(path)-1]
		if last.Kind == to {
			return path, nil
		}
		key, err := refs.Digest([]any{last.Kind, last.Ref, last.Result, last.parts})
		if err != nil {
			return nil, err
		}
		if last.Hidden != "" && len(hides) == 0 {
			hides = path
		}
		if seen[key] || last.Hidden != "" {
			continue
		}
		seen[key] = true
		next, err := d.links(last)
		if err != nil {
			return nil, err
		}
		for _, x := range next {
			todo = append(todo, append(slices.Clone(path), x))
		}
	}
	return hides, nil
}

func (d *desk) reads(sentence refs.Ref) (string, error) {
	return load[string](d.disk(), "sentence", sentence)
}

// links lists what one step rests on, in the order in which it was written down.
func (d *desk) links(at Link) ([]Link, error) {
	switch at.Kind {
	case "sentence":
		return d.basis(at.Ref)
	case "run":
		r, err := d.result(at.Ref)
		if errors.Is(err, ErrNotWired) {
			return nil, err
		} else if err != nil || r.Report == nil {
			return nil, nil // it may not serve as evidence any more
		}
		return []Link{{Kind: "sample", Ref: at.Ref, Label: r.Report.Sample}, {Kind: "model", Ref: at.Ref, Label: r.ModelSHA256}}, nil
	case "comparison", "claim", "passage":
		more, err := d.behind(at.Ref)
		if at.Result != nil {
			more, err = d.runsOf(*at.Result)
		}
		if at.Kind == "claim" {
			used := []refs.Ref{}
			for _, i := range at.parts {
				used = append(used, more[i])
			}
			more = used
		}
		out := []Link{}
		for _, r := range more {
			out = append(out, Link{Kind: r.Kind, Ref: r})
		}
		return out, err
	}
	return nil, nil
}

// basis lists the evidence of a sentence, from the assertions that stand on it.
// What fell away or was not looked at is none.
func (d *desk) basis(sentence refs.Ref) ([]Link, error) {
	at, ok, err := d.whole(sentence)
	if err != nil || !ok {
		return nil, err
	}
	all, of, out := []Support{}, []string{}, []Link{}
	for _, c := range d.claims {
		if state, err := d.itself(c.Ref); err != nil {
			return nil, err
		} else if state != open {
			if here, err := d.meet(c.Is.Anchor, at); err != nil {
				return nil, err
			} else if here == Confirmed {
				out = append(out, Link{Kind: "evidence", Hidden: hidden(state)})
			}
			continue
		}
		for _, a := range c.Is.Assertions {
			here, err := d.meet(c.Is.at(a), at)
			if err != nil {
				return nil, err
			}
			if here != Confirmed {
				continue
			}
			// Nothing else is said about an assertion with something that is blinded.
			state, err := d.hides(a.refs()...)
			if err != nil {
				return nil, err
			} else if state == Protected {
				out = append(out, Link{Kind: "evidence", Assertion: a.ID, Hidden: protectedText})
				continue
			}
			for _, e := range a.Evidence {
				all, of = append(all, e), append(of, a.ID)
			}
		}
	}
	list, err := d.weigh(all)
	if err != nil {
		return nil, err
	}
	for i, e := range list {
		x := Link{Kind: e.Ref.Kind, Ref: e.Ref, Assertion: of[i], Hidden: hidden(e.hidden), parts: e.Parts.Passages}
		switch {
		case e.vote() == "":
			continue
		case x.Hidden != "":
			x.Ref = refs.Ref{}
		case len(e.fallen) > 0 || e.vote() == "U":
			continue
		case e.Locator != nil:
			l := e.loc()
			x.Result = &l
		case e.Ref.Kind == "sentence":
			if x.Label, err = d.reads(e.Ref); err != nil {
				return nil, err
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// Reversal is a sentence whose new version says something else because a word of
// direction, a denial or a number changed.
type Reversal struct {
	Old      refs.Ref   `json:"old"`
	New      refs.Ref   `json:"new"`
	OldText  string     `json:"old_text"`
	NewText  string     `json:"new_text"`
	Was      []Word     `json:"was"` // the words that only the old one has
	Is       []Word     `json:"is"`
	Evidence []refs.Ref `json:"evidence"` // that supports the new one, or a part of it
	Gap      bool       `json:"gap"`      // nothing supports a part of what it says differently
}

// Reversals lists what the newest version of a document says differently from the
// one before.
func (s *Store) Reversals(study refs.Study, paper, document string) ([]Reversal, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	t, err := d.opened(document)
	out := []Reversal{}
	if err != nil || t.Alignment == nil {
		return out, err
	}
	old, err := d.text(t.Alignment.Against)
	if err != nil {
		return nil, err
	}
	all, err := d.assess()
	if err != nil {
		return nil, err
	}
	was, is := map[string]reading{}, map[string]reading{}
	read := func(memory map[string]reading, x *text, id string) reading {
		r, ok := memory[id]
		if !ok {
			r = readingOf(x.said(id))
			memory[id] = r
		}
		return r
	}
	for _, p := range t.Alignment.Pairs {
		if !p.MeaningChanged {
			continue
		}
		a, b := read(was, old, p.Old), read(is, t, p.New)
		before, after := a.runes[p.Source[0]:p.Source[1]], b.runes[p.Target[0]:p.Target[1]]
		r := Reversal{Old: old.ofSentence(p.Old), New: t.ofSentence(p.New), OldText: string(before), NewText: string(after), Evidence: []refs.Ref{}}
		r.Was, r.Is = contrast(a.in(p.Source), b.in(p.Target))
		needs := changedAt(before, after, r.Was, r.Is)
		held := make([]bool, len(needs))
		for _, c := range all.Claims {
			for _, a := range c.Assertions {
				if c.document.ID != t.ref.ID || a.Restricted != "" || a.State != Supported {
					continue
				}
				holds := false
				for _, x := range a.places {
					for i, w := range needs {
						if x.Sentence == p.New && x.State == Confirmed && inside(Span{p.Target[0] + w[0], p.Target[0] + w[1]}, x.Span) {
							held[i], holds = true, true
						}
					}
				}
				if holds {
					r.Evidence = append(r.Evidence, a.backed...)
				}
			}
		}
		r.Gap = slices.Contains(held, false)
		out = append(out, r)
	}
	return out, nil
}

// changedAt lists the ranges of the new text that say what the old one did not:
// every new word, and for one that is only gone the clause that it is gone from. If
// nobody can tell which that is, these are all clauses that are left.
func changedAt(old, now []rune, was, is []Word) []Span {
	type part struct {
		Span
		said string
		at   map[int]bool // how much of what is said stands before each of the words
	}
	clauses := func(text []rune, words []Word) (out []part) {
		x, said, end := part{at: map[int]bool{}}, []rune{}, 0
		add := func() {
			if x.said = norm(string(said)); x.Span[1] > 0 {
				out = append(out, x)
			}
			x, said = part{at: map[int]bool{}}, nil
		}
		for i, r := range text {
			for len(words) > 0 && words[0].Span[0] <= i {
				x.at[len(said)], end, words = true, max(end, words[0].Span[1]), words[1:]
			}
			if i >= end && strings.ContainsRune(marksOfClauses+sentenceEnds, r) {
				add()
				continue
			}
			if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
				continue
			}
			if x.Span[1] == 0 {
				x.Span[0] = i
			}
			if x.Span[1] = i + 1; i >= end {
				said = append(said, r)
			}
		}
		add()
		return out
	}
	out := []Span{}
	for _, w := range is {
		out = append(out, w.Span)
	}
	before, after := clauses(old, was), clauses(now, is)
	times := [2]map[string]int{{}, {}}
	for i, list := range [][]part{before, after} {
		for _, x := range list {
			times[i][x.said]++
		}
	}
	for _, x := range before {
		if len(x.at) == 0 {
			continue
		}
		i := slices.IndexFunc(after, func(y part) bool { return y.said == x.said })
		if i < 0 || times[0][x.said] > 1 || times[1][x.said] > 1 {
			for _, y := range after {
				out = append(out, y.Span)
			}
			break
		}
		for at := range x.at {
			if !after[i].at[at] {
				out = append(out, after[i].Span)
				break
			}
		}
	}
	return out
}

// Changed lists the fields that differ between a result and its next version.
// Only the uncertainty changed when the estimate did not.
type Changed struct {
	Fields          []string `json:"fields"`
	OnlyUncertainty bool     `json:"only_uncertainty"`
}

// Differences compares the same coefficient in two runs or two cells.
func (s *Store) Differences(a, b ResultLoc) (Changed, error) {
	out := Changed{Fields: []string{}}
	steps := func(l ResultLoc) bool { return l.Locator.Comparison != nil && l.Locator.Comparison.Table != "cells" }
	if a.field() == "" || b.field() == "" || a.Ref.Kind != b.Ref.Kind || steps(a) != steps(b) {
		return out, invalid("locator")
	}
	if a.Ref.Study.Synthetic != b.Ref.Study.Synthetic {
		return out, refuse("synthetic_mixed")
	}
	s = s.remembering()
	if err := s.permitted(a.Ref, b.Ref); err != nil {
		return out, err
	}
	fields := cellFields
	if steps(a) {
		fields = stepFields
	}
	for _, f := range fields {
		x, err := s.value(a.with(f))
		if err != nil {
			return out, err
		}
		y, err := s.value(b.with(f))
		if err != nil {
			return out, err
		}
		if x.Reason != y.Reason || x.rat != nil && x.rat.Cmp(y.rat) != 0 {
			out.Fields = append(out.Fields, f)
		}
	}
	out.OnlyUncertainty = len(out.Fields) > 0 && !slices.ContainsFunc(out.Fields, func(f string) bool { return !one(f, "se", "ci.lo", "ci.hi", "interval.lo", "interval.hi") })
	return out, nil
}

func (l ResultLoc) with(field string) ResultLoc {
	if x := l.Locator.Report; x != nil {
		l.Locator.Report = &ReportAt{x.Term, field}
	} else if x := l.Locator.Comparison; x != nil {
		l.Locator.Comparison = &ComparisonAt{x.Table, x.Key, field}
	}
	return l
}
