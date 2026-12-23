package manuscript

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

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
	Latest     bool        `json:"latest"`     // the ancestor is still the newest main version
	NoRun      []NewNumber `json:"no_run"`     // stays as it was sent, and as a gap
	Renumbered []NewNumber `json:"renumbered"` // names of tables, figures and sections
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
	was, parts := map[string][]string{}, map[string][]string{}
	for _, p := range t.since().Pairs {
		was[p.New] = append(was[p.New], old.said(p.Old))
		parts[p.New] = append(parts[p.New], cut(old.said(p.Old), p.Source))
	}
	checked, err := d.numbersOf(t, &[]Written{})
	if err != nil {
		return r, err
	}
	of := map[string][]Checked{}
	for _, c := range checked {
		of[c.Sentence.ID] = append(of[c.Sentence.ID], c)
	}
	for _, x := range t.spots() {
		id := t.Document.at(x).ID
		before, checked := strings.Join(was[id], " "), of[t.ofSentence(id).ID]
		for _, n := range changed(parts[id], x.text) {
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
// the same thing. A thing is known by the words before its number. Those with new
// words are compared in their order.
func changed(old []string, now string) []Number {
	type named struct {
		name string
		Number
	}
	read := func(texts ...string) []named {
		out, times := []named{}, map[string]int{}
		for _, text := range texts {
			last, runes := 0, []rune(text)
			for _, n := range numbers(text) {
				name := norm(strings.TrimFunc(string(runes[last:n.Span[0]]), func(c rune) bool { return !unicode.IsLetter(c) }))
				times[name]++
				out, last = append(out, named{name + "\n" + strconv.Itoa(times[name]), n}), n.Span[1]
			}
		}
		return out
	}
	has := func(list []named, name string) bool {
		return slices.ContainsFunc(list, func(x named) bool { return x.name == name })
	}
	was, is, out := read(old...), read(now), []Number{}
	left := slices.DeleteFunc(slices.Clone(was), func(x named) bool { return has(is, x.name) })
	for _, n := range is {
		from := slices.IndexFunc(was, func(x named) bool { return x.name == n.name })
		list := was
		if from < 0 {
			from, list = 0, left
			left = left[min(1, len(left)):]
		}
		if from >= len(list) || list[from].Kind != n.Kind || list[from].bound != n.bound || list[from].key() != n.key() {
			out = append(out, n.Number)
		}
	}
	return out
}
