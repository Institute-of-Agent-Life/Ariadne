package manuscript

import (
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Edit is what one co-author made of a sentence. The text is empty when the
// sentence was deleted.
type Edit struct {
	Document refs.Ref `json:"document"`
	Sentence string   `json:"sentence"`
	Text     string   `json:"text"`
}

// Clash is a sentence that two people changed in different ways from the same
// start. Nothing here chooses between them.
type Clash struct {
	Ancestor refs.Ref `json:"ancestor"`
	Sentence string   `json:"sentence"`
	Text     string   `json:"text"`
	Versions []Edit   `json:"versions"`
}

// Received lists the numbers that a co-author changed.
type Received struct {
	Document   refs.Ref    `json:"document"`
	Ancestor   refs.Ref    `json:"ancestor"`
	Latest     bool        `json:"latest"`     // the ancestor is still the newest main version
	NoRun      []NewNumber `json:"no_run"`     // stays as it was sent, and as a gap
	Renumbered []NewNumber `json:"renumbered"` // names of tables, figures and sections
}

type NewNumber struct {
	Sentence string `json:"sentence"`
	Was      string `json:"was"` // the words before, or empty in a new sentence
	Number   Number `json:"number"`
	Note     string `json:"note,omitempty"`
}

const noRunText = "找不到运行来源"

type Inbox struct {
	Received  []Received `json:"received"`
	Conflicts []Clash    `json:"conflicts"`
}

// Received compares everything that co-authors sent for a document, each with
// the version that it was made from.
func (s *Store) Received(study refs.Study, paper, document string) (*Inbox, error) {
	d, err := s.desk(study, paper)
	if err != nil {
		return nil, err
	}
	out := &Inbox{Received: []Received{}, Conflicts: []Clash{}}
	edits := map[refs.Ref]map[string][]Edit{}
	order := []refs.Ref{}
	for _, id := range sortedKeys(d.heads) {
		if !strings.HasPrefix(id, document+"@") {
			continue
		}
		t, err := d.text(d.heads[id])
		if err != nil {
			return nil, err
		}
		if t.Ancestor == nil || t.since() == nil || t.since().Against != *t.Ancestor {
			return nil, refs.ErrDamaged
		}
		old, err := d.text(*t.Ancestor)
		if err != nil {
			return nil, err
		}
		r, err := d.receive(t, old)
		if err != nil {
			return nil, err
		}
		out.Received = append(out.Received, r)
		if edits[old.ref] == nil {
			edits[old.ref], order = map[string][]Edit{}, append(order, old.ref)
		}
		for sentence, e := range t.edits() {
			edits[old.ref][sentence] = append(edits[old.ref][sentence], e)
		}
	}
	for _, ref := range order {
		old := d.texts[ref]
		for _, x := range old.spots() {
			id := old.Document.at(x).ID
			list := edits[ref][id]
			if len(list) > 1 && slices.ContainsFunc(list, func(e Edit) bool { return norm(e.Text) != norm(list[0].Text) }) {
				out.Conflicts = append(out.Conflicts, Clash{ref, id, x.text, list})
			}
		}
	}
	return out, nil
}

// edits lists the old sentences that the version changed, with all that became
// of each.
func (t *text) edits() map[string]Edit {
	out := map[string]Edit{}
	for _, p := range t.since().Pairs {
		if p.How == Same {
			continue
		}
		e, ok := out[p.Old]
		if part := cut(t.said(p.New), p.Target); ok {
			e.Text += part
		} else {
			e = Edit{t.ref, p.New, part}
		}
		out[p.Old] = e
	}
	for _, id := range t.since().Deleted {
		out[id] = Edit{Document: t.ref}
	}
	return out
}

func (d *desk) receive(t, old *text) (Received, error) {
	r := Received{Document: t.ref, Ancestor: old.ref, Latest: d.head(old.ref) == old.ref, NoRun: []NewNumber{}, Renumbered: []NewNumber{}}
	was := map[string][]string{}
	for _, p := range t.since().Pairs {
		was[p.New] = append(was[p.New], old.said(p.Old))
	}
	bound := map[string][]Span{}
	for _, b := range d.notes[strings.TrimPrefix(t.ref.ID, d.id+"/")].Is.Numbers {
		places, err := d.follow(b.Anchor, t.ref)
		if err != nil {
			return r, err
		}
		for _, p := range places {
			if p.State == Confirmed {
				bound[p.Sentence] = append(bound[p.Sentence], p.Span)
			}
		}
	}
	for _, x := range t.spots() {
		id := t.Document.at(x).ID
		before := strings.Join(was[id], " ")
		had := map[string]int{}
		for _, text := range was[id] {
			for _, n := range numbers(text) {
				had[n.Kind+n.key()]++
			}
		}
		for _, n := range numbers(x.text) {
			if key := n.Kind + n.key(); had[key] > 0 {
				had[key]--
				continue
			}
			switch {
			case n.Kind == Label:
				if before != "" {
					r.Renumbered = append(r.Renumbered, NewNumber{Sentence: id, Was: before, Number: n})
				}
			case n.Kind != Date && !slices.ContainsFunc(bound[id], func(s Span) bool { return meets(s, n.Span) }):
				r.NoRun = append(r.NoRun, NewNumber{id, before, n, noRunText})
			}
		}
	}
	return r, nil
}
