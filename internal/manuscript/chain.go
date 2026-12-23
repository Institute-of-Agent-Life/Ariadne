package manuscript

import (
	"errors"
	"slices"
	"strings"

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
		key, err := refs.Digest([]any{last.Kind, last.Ref, last.Result})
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
		out := []Link{}
		for _, r := range more {
			out = append(out, Link{Kind: r.Kind, Ref: r})
		}
		return out, err
	}
	return nil, nil
}

// basis lists the evidence of a sentence, from the claims that stand on it.
func (d *desk) basis(sentence refs.Ref) ([]Link, error) {
	document, id, _ := cutSentence(sentence)
	to, ok := d.version(document)
	if !ok {
		return nil, nil
	}
	out := []Link{}
	for _, c := range d.claims {
		places, err := d.follow(c.Is.Anchor, to)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(places, func(p Place) bool { return p.Sentence == id && p.State == Confirmed }) {
			continue
		}
		for _, a := range c.Is.Assertions {
			for _, e := range a.Evidence {
				if e.Relation == DoesNotAddress {
					continue
				}
				x := Link{Kind: e.Ref.Kind, Ref: e.Ref, Assertion: a.ID}
				if x.Hidden, err = d.hiddenText(e.Ref); err != nil {
					return nil, err
				}
				if x.Hidden != "" {
					x.Ref = refs.Ref{}
				} else if e.Locator != nil {
					l := e.loc()
					x.Result = &l
				} else if e.Ref.Kind == "sentence" {
					if x.Label, err = d.reads(e.Ref); err != nil {
						return nil, err
					}
				}
				out = append(out, x)
			}
		}
	}
	return out, nil
}

func (d *desk) hiddenText(ref refs.Ref) (string, error) {
	state, err := d.hides(ref)
	return hidden(state), err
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
			if !slices.ContainsFunc(c.Places, func(x Place) bool { return x.Sentence == p.New && x.State == Confirmed }) {
				continue
			}
			for _, a := range c.Assertions {
				if a.Restricted == "" && a.State == Supported {
					r.Evidence = append(r.Evidence, a.Remaining...)
				}
			}
		}
		r.Gap = len(r.Evidence) == 0
		out = append(out, r)
	}
	return out, nil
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
