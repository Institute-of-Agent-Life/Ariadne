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
	Kind      string     `json:"kind"` // sentence, run, comparison, measurement, claim, passage, source, sample or model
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
	text, err := d.reads(sentence)
	if err != nil {
		return nil, err
	}
	// What its evidence hides is said at the evidence.
	if state, err := d.shown(Fragment, sentence); err != nil {
		return nil, err
	} else if state != open {
		return []Link{{Kind: "sentence", Hidden: hidden(state)}}, nil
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
	all, of := []Support{}, []string{}
	for _, c := range d.claims {
		for _, a := range c.Is.Assertions {
			here, err := d.meet(c.Is.at(a), at)
			if err != nil {
				return nil, err
			}
			for _, e := range a.Evidence {
				if here == Confirmed {
					all, of = append(all, e), append(of, a.ID)
				}
			}
		}
	}
	list, err := d.weigh(all)
	if err != nil {
		return nil, err
	}
	out := []Link{}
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
	Evidence []refs.Ref `json:"evidence"` // that supports the new one
	Gap      bool       `json:"gap"`      // nothing supports it
}

// Reversals lists what the newest version of a document says differently from the
// one before.
func (s *Store) Reversals(study refs.Study, paper, document string) ([]Reversal, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	head, ok := d.heads[document]
	if !ok {
		return nil, refs.ErrNotFound
	}
	t, err := d.text(head)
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
	for _, p := range t.Alignment.Pairs {
		if !p.MeaningChanged {
			continue
		}
		r := Reversal{Old: old.ofSentence(p.Old), New: t.ofSentence(p.New), OldText: cut(old.said(p.Old), p.Source), NewText: cut(t.said(p.New), p.Target), Evidence: []refs.Ref{}}
		r.Was, r.Is = apart(r.OldText, r.NewText)
		for _, c := range all.Claims {
			for _, a := range c.Assertions {
				covers := func(x Place) bool { return x.Sentence == p.New && x.State == Confirmed && r.covered(p, x.Span) }
				if c.Anchor.Document.ID == t.ref.ID && a.Restricted == "" && a.State == Supported && slices.ContainsFunc(a.places, covers) {
					r.Evidence = append(r.Evidence, a.backed...)
				}
			}
		}
		r.Gap = len(r.Evidence) == 0
		out = append(out, r)
	}
	return out, nil
}

// covered says whether some words of the new sentence hold everything that it says
// differently. If it only lost a word they have to hold all that is left.
func (r Reversal) covered(p Pair, at Span) bool {
	for _, w := range r.Is {
		if !inside(Span{p.Target[0] + w.Span[0], p.Target[0] + w.Span[1]}, at) {
			return false
		}
	}
	if len(r.Is) > 0 {
		return true
	}
	for i, c := range []rune(r.NewText) {
		if i += p.Target[0]; (i < at[0] || i >= at[1]) && (unicode.IsLetter(c) || unicode.IsNumber(c)) {
			return false
		}
	}
	return true
}

// apart lists the words and numbers with a meaning that only one of two texts has.
func apart(a, b string) (was, is []Word) {
	words := func(s string) []Word {
		out := turns(s)
		for _, n := range numbers(s) {
			out = append(out, Word{"number:" + n.key(), n.Span, n.Text})
		}
		slices.SortStableFunc(out, func(x, y Word) int { return x.Span[0] - y.Span[0] })
		return out
	}
	only := func(x, y []Word) []Word {
		left := slices.Clone(y)
		out := []Word{}
		for _, w := range x {
			if i := slices.IndexFunc(left, func(v Word) bool { return v.Kind == w.Kind }); i >= 0 {
				left = slices.Delete(left, i, i+1)
			} else {
				out = append(out, w)
			}
		}
		return out
	}
	x, y := words(a), words(b)
	return only(x, y), only(y, x)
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
