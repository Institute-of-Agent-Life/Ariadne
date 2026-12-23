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

// Received lists the numbers that a co-author changed. One is no gap any more
// when it agrees with a result that it is bound to.
type Received struct {
	Document   refs.Ref    `json:"document"`
	Ancestor   refs.Ref    `json:"ancestor"`
	Latest     bool        `json:"latest"`            // the ancestor is still the newest main version
	NoRun      []NewNumber `json:"no_run"`            // stays as it was sent, and as a gap
	Renumbered []NewNumber `json:"renumbered"`        // names of tables, figures and sections
	Partial    bool        `json:"partial,omitempty"` // too much for all the words before to be shown
	Restricted string      `json:"restricted,omitempty"`
}

type NewNumber struct {
	Sentence string `json:"sentence"`
	Was      string `json:"was"` // the words before, or empty in a new sentence
	Number   Number `json:"number"`
	Note     string `json:"note,omitempty"`
	// Check is what became of the number at the result that it was bound to.
	Check *Checked `json:"check,omitempty"`
}

const (
	noRunText    = "找不到运行来源"
	notShownText = "绑定的结果没有证实这个数字"
)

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
	if err := d.writable(d.heads[document]); err != nil {
		return nil, err
	}
	out := &Inbox{Received: []Received{}, Conflicts: []Clash{}}
	edits := map[refs.Ref]map[string][]Edit{}
	order := []refs.Ref{}
	for _, id := range sortedKeys(d.heads) {
		if !strings.HasPrefix(id, document+"@") {
			continue
		}
		ref := d.heads[id]
		if state, err := d.closed(ref); err != nil {
			return nil, err
		} else if state != open {
			ref.SHA256 = ""
			out.Received = append(out.Received, Received{Document: ref, NoRun: []NewNumber{}, Renumbered: []NewNumber{}, Restricted: hidden(state)})
			continue
		}
		t, err := d.text(ref)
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
	out, runes := map[string]Edit{}, map[string][]rune{}
	for _, p := range t.since().Pairs {
		if p.How == Same {
			continue
		}
		if runes[p.New] == nil {
			runes[p.New] = []rune(t.said(p.New))
		}
		e, ok := out[p.Old]
		if part := string(runes[p.New][p.Target[0]:p.Target[1]]); ok {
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
	was, parts, read := map[string][]string{}, map[string][]meaning{}, map[string]reading{}
	for _, p := range t.since().Pairs {
		if _, ok := read[p.Old]; !ok {
			read[p.Old] = readingOf(old.said(p.Old))
		}
		was[p.New] = append(was[p.New], old.said(p.Old))
		parts[p.New] = append(parts[p.New], read[p.Old].in(p.Source)...)
	}
	checked, err := d.numbersOf(t, &[]Written{})
	if err != nil {
		return r, err
	}
	of := map[string][]Checked{}
	for _, c := range checked {
		of[c.Sentence.ID] = append(of[c.Sentence.ID], c)
	}
	size := 0
	for _, x := range t.placed() {
		id := t.Document.at(x).ID
		before, checked := strings.Join(was[id], " "), of[t.ofSentence(id).ID]
		for _, n := range changed(parts[id], x.text) {
			if size += len(before); size > mostShown && before != "" {
				before, r.Partial = "…", true
			}
			i := slices.IndexFunc(checked, func(c Checked) bool { return c.Number.Span == n.Span })
			switch {
			case n.Kind == Label:
				if before != "" {
					r.Renumbered = append(r.Renumbered, NewNumber{Sentence: id, Was: before, Number: n})
				}
			case i < 0: // a date
			case checked[i].State == Unsourced:
				r.NoRun = append(r.NoRun, NewNumber{Sentence: id, Was: before, Number: n, Note: noRunText})
			case checked[i].State != Agrees || checked[i].Pending:
				r.NoRun = append(r.NoRun, NewNumber{id, before, n, notShownText, &checked[i]})
			}
		}
	}
	return r, nil
}

// changed lists the numbers of a sentence that are not what the old one says of
// the same thing.
func changed(old []meaning, now string) []Number {
	r, at := readingOf(now), map[Span]bool{}
	_, is := contrast(old, r.in(r.whole()))
	for _, w := range is {
		at[w.Span] = true
	}
	return slices.DeleteFunc(r.numbers, func(n Number) bool { return !at[n.all()] })
}
