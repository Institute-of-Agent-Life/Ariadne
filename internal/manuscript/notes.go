package manuscript

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Handwritten marks a paragraph that no suggestion may touch, in this version
// and wherever its sentences go later.
type Handwritten struct {
	Document  refs.Ref `json:"document"`
	Paragraph string   `json:"paragraph"`
}

// Margin is a note at some words or at a figure. Result says which result is
// meant there, and Claim which claim.
type Margin struct {
	ID     string     `json:"id"`
	Anchor Anchor     `json:"anchor"`
	Text   string     `json:"text"`
	Result *ResultLoc `json:"result"`
	Claim  *refs.Ref  `json:"claim"`
}

func (m Margin) refs() []refs.Ref {
	out := []refs.Ref{}
	if m.Result != nil {
		out = append(out, m.Result.Ref)
	}
	if m.Claim != nil {
		out = append(out, *m.Claim)
	}
	return out
}

// Binding says what a number in the text has to be equal to.
type Binding struct {
	ID     string  `json:"id"`
	Anchor Anchor  `json:"anchor"`
	Value  Formula `json:"value"`
	// Unit is what the results are given in: "" for plain numbers, fraction,
	// percent or point.
	Unit string `json:"unit"`
	// Digits is the number of decimals to write, or nil to accept any.
	Digits  *int    `json:"digits"`
	Context Context `json:"context"`
}

// Context is what a number was computed on. In a binding it is what the text
// says, and the result has to say the same.
type Context struct {
	Denominator string `json:"denominator"`
	Window      string `json:"window"`
	Scale       string `json:"scale"`
}

const Fraction = "fraction"

// Deletion is the reason why a sentence with a contrary finding was taken out.
type Deletion struct {
	Sentence refs.Ref `json:"sentence"`
	Reason   string   `json:"reason"`
}

// Marks is everything the researcher marked in one document.
type Marks struct {
	Handwritten []Handwritten `json:"handwritten"`
	Margins     []Margin      `json:"margins"`
	Numbers     []Binding     `json:"numbers"`
	Deletions   []Deletion    `json:"deletions"`
	CausalWords []string      `json:"causal_words"`
}

type Notes struct {
	Schema string `json:"schema"`
	Marks
}

// NotesRequest replaces all marks of the document that Head names.
type NotesRequest struct {
	library.Head
	Paper string `json:"paper"`
	Marks
}

// Annotate stores the marks beside the document, which itself never changes.
func (s *Store) Annotate(study refs.Study, by refs.Actor, q NotesRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	m := q.Marks
	m.Handwritten, m.Margins, m.Numbers, m.Deletions, m.CausalWords = list(m.Handwritten), list(m.Margins), list(m.Numbers), list(m.Deletions), list(m.CausalWords)
	return s.change(study, by, q.Head, "annotation", q.Paper, q.ID, q, func(d *desk) (any, error) {
		head, ok := d.heads[q.ID]
		if !ok {
			return nil, refs.ErrNotFound
		}
		if err := d.writable(head); err != nil {
			return nil, err
		}
		return Notes{"ariadne.annotation/v1", m}, d.checkMarks(q.ID, m)
	})
}

func (d *desk) checkMarks(id string, m Marks) error {
	document, old := d.id+"/"+id, d.notes[id].Is
	// A mark that was there before stays, even if its result may not be used now.
	// Else one that fell away would stop every other change.
	was := func(x Binding) bool {
		return slices.ContainsFunc(old.Numbers, func(y Binding) bool { return x.ID == y.ID && x.Anchor == y.Anchor && x.Value.same(y.Value) })
	}
	noted := func(x Margin) bool {
		return slices.ContainsFunc(old.Margins, func(y Margin) bool {
			return x.ID == y.ID && x.Anchor == y.Anchor && slices.Equal(x.refs(), y.refs()) && (x.Result == nil || x.Result.same(*y.Result))
		})
	}
	own := func(ref refs.Ref) error {
		if ref.Kind != "document" || ref.ID != document || ref.Study != d.study {
			return invalid("document")
		}
		_, err := d.text(ref)
		return err
	}
	for _, h := range m.Handwritten {
		if err := own(h.Document); err != nil {
			return err
		}
		if d.texts[h.Document].paragraph(h.Paragraph).ID == "" {
			return invalid("handwritten")
		}
	}
	names := []string{}
	anchored := func(id string, a Anchor) error {
		if blank(id) || slices.Contains(names, id) {
			return invalid("id")
		}
		names = append(names, id)
		if err := own(a.Document); err != nil {
			return err
		}
		return d.checkAnchor(a)
	}
	for _, x := range m.Margins {
		if err := anchored(x.ID, x.Anchor); err != nil {
			return err
		}
		if noted(x) {
			continue
		}
		if x.Result != nil {
			if err := d.usable(d.study, Formula{Loc: x.Result}); err != nil {
				return err
			}
		}
		if x.Claim != nil {
			if x.Claim.Kind != "paper_claim" {
				return invalid("claim")
			}
			if err := errors.Join(d.cited(d.study, "claim", *x.Claim), d.permitted(*x.Claim)); err != nil {
				return err
			}
		}
	}
	for _, x := range m.Numbers {
		if err := anchored(x.ID, x.Anchor); err != nil {
			return err
		}
		if x.Anchor.Figure != "" || !one(x.Unit, "", Fraction, Percent, Point) || x.Digits != nil && (*x.Digits < 0 || *x.Digits > 12) {
			return invalid("numbers")
		}
		inside := func(n Number) bool { return meets(n.Span, x.Anchor.Span) }
		if all := slices.DeleteFunc(numbers(d.texts[x.Anchor.Document].said(x.Anchor.Sentence)), func(n Number) bool { return !inside(n) }); len(all) != 1 {
			return invalid("numbers.anchor")
		}
		if was(x) {
			continue
		}
		if err := d.usable(d.study, x.Value); err != nil {
			return err
		}
	}
	for _, x := range m.Deletions {
		if x.Sentence.Kind != "sentence" || blank(x.Reason) {
			return invalid("deletions")
		}
		if err := d.cited(d.study, "deletions", x.Sentence); err != nil {
			return err
		}
	}
	if slices.ContainsFunc(m.CausalWords, blank) {
		return invalid("causal_words")
	}
	return nil
}

// usable admits a result that a mark or a claim names. The gate comes before the
// place is looked up.
func (s *Store) usable(study refs.Study, f Formula) error {
	if err := f.check(); err != nil {
		return err
	}
	if err := s.cited(study, "value", f.refs()...); err != nil {
		return err
	}
	if err := s.permitted(f.refs()...); err != nil {
		return err
	}
	for _, l := range f.places() {
		if _, err := s.value(l); err != nil {
			return err
		}
	}
	return nil
}

// Protected lists the sentences of a version that no suggestion may touch, with
// the marks that they come from.
func (d *desk) protected(to refs.Ref) (map[string]bool, error) {
	out := map[string]bool{}
	for _, n := range d.notes {
		for _, h := range n.Is.Handwritten {
			t, err := d.text(h.Document)
			if err != nil {
				return nil, err
			}
			for _, x := range t.paragraph(h.Paragraph).Sentences {
				places, err := d.follow(Anchor{Document: h.Document, Sentence: x.ID, Span: Span{0, x.Span[1] - x.Span[0]}, Text: t.said(x.ID)}, to)
				if err != nil {
					return nil, err
				}
				for _, p := range places {
					out[p.Sentence] = true
				}
			}
		}
	}
	return out, nil
}
