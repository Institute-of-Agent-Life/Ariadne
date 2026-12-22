package coding

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Tools of an assistant.
const (
	SuggestLabel   = "suggest_label"
	SuggestSimilar = "suggest_similar"
	SuggestSample  = "suggest_sample"
)

// Proposal is what an assistant thinks about one item. Which members it has
// depends on the tool: labels with a confidence, other items that are like it
// or unlike it, or what the item is good for in a first set.
type Proposal struct {
	Item       string       `json:"item"`
	Labels     []LabelClaim `json:"labels,omitempty"`
	Confidence string       `json:"confidence,omitempty"` // from 0 to 1, as a decimal
	Similar    []Similar    `json:"similar,omitempty"`
	Kind       string       `json:"kind,omitempty"` // of the stratum that the item would stand for
	Reason     string       `json:"reason"`
	Quote      string       `json:"quote"`
}

type Similar struct {
	Item     string `json:"item"`
	Relation string `json:"relation"` // similar or counter
	Reason   string `json:"reason"`
	Quote    string `json:"quote"`
}

type SuggestionRequest struct {
	RequestID  string     `json:"request_id"`
	Tool       string     `json:"tool"`
	Dataset    refs.Ref   `json:"dataset"`
	Set        *refs.Ref  `json:"set"`
	Definition refs.Ref   `json:"definition"`
	Proposals  []Proposal `json:"proposals"`
}

// Suggestion is all that may be known of the proposals before somebody opens
// them. Void are the items whose proposal broke a rule. Which rule would tell
// something about the proposal, so nobody is told.
type Suggestion struct {
	Schema       string     `json:"schema"`
	Tool         string     `json:"tool"`
	Dataset      refs.Ref   `json:"dataset"`
	Set          *refs.Ref  `json:"set"`
	Definition   refs.Ref   `json:"definition"`
	ProposedBy   refs.Actor `json:"proposed_by"`
	Items        []string   `json:"items"`
	Void         []string   `json:"void"`
	SealedSHA256 string     `json:"sealed_sha256"`
}

type proposals struct {
	Salt string     `json:"salt"`
	List []Proposal `json:"list"`
}

var share = regexp.MustCompile(`^(0(\.[0-9]{1,9})?|1(\.0{1,9})?)$`)

// Submit stores what an assistant proposes within its grant. It is apart from
// everything that a judgment rests on, and only Open shows it.
func (s *Store) Submit(study refs.Study, by refs.Actor, g Excerpts, q SuggestionRequest) (refs.Object, error) {
	if by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	// The request itself goes no further than its digest.
	res, err := s.submit(study, by, q.RequestID, "coding_suggestion", q, func(r *Reader, tx *refs.Tx) error {
		if !one(q.Tool, SuggestLabel, SuggestSimilar, SuggestSample) {
			return invalid("tool")
		}
		if g.Study != study || g.Dataset != q.Dataset || !same(g.Set, q.Set) {
			return refuse("not_granted")
		}
		p, err := r.granted(g)
		if err != nil {
			return err
		}
		d, err := r.Definition(q.Definition)
		if err != nil {
			return err
		}
		x := Suggestion{"ariadne.coding-suggestion/v1", q.Tool, q.Dataset, q.Set, q.Definition, by, []string{}, []string{}, ""}
		kept, items := proposals{s.salt(), []Proposal{}}, []string{}
		for _, a := range q.Proposals {
			items = append(items, a.Item)
			if !slices.Contains(g.Items, a.Item) || slices.ContainsFunc(a.Similar, func(b Similar) bool { return !slices.Contains(g.Items, b.Item) }) {
				return refuse("not_granted")
			}
			if a.sound(q.Tool, &d, p.frame) {
				kept.List, x.Items = append(kept.List, a), append(x.Items, a.Item)
			} else {
				x.Void = append(x.Void, a.Item)
			}
		}
		if len(items) == 0 || twice(items) {
			return invalid("proposals")
		}
		slices.Sort(x.Items)
		slices.Sort(x.Void)
		if x.SealedSHA256, err = s.hide(study, kept); err != nil {
			return err
		}
		_, err = tx.Put("coding_suggestion", name(library.Head{RequestID: q.RequestID}, "suggestion"), 0, x)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

func same(a, b *refs.Ref) bool { return a == b || a != nil && b != nil && *a == *b }

// sound checks a proposal against the text. An assistant counts characters
// badly, so it may leave the place of a quote empty if there is only one.
func (a *Proposal) sound(tool string, d *Definition, f *Frame) bool {
	x := f.at[a.Item]
	if !utf8.ValidString(a.Reason+a.Quote) || blank(a.Reason) || !within(d, x, a.Quote) {
		return false
	}
	labels, similar := a.Labels != nil || a.Confidence != "", a.Similar != nil
	switch tool {
	case SuggestLabel:
		a.Labels = slices.Clone(a.Labels) // the request stays as it came, for the next time that it does
		for i := range a.Labels {
			spans := slices.Clone(a.Labels[i].Spans)
			for j := range spans {
				spans[j].locate(x.Text)
			}
			a.Labels[i].Spans = spans
		}
		return !similar && a.Kind == "" && a.Labels != nil && share.MatchString(a.Confidence) && ValidateLabels(d, x, a.Labels) == nil
	case SuggestSimilar:
		others := []string{a.Item}
		for _, b := range a.Similar {
			if !one(b.Relation, "similar", "counter") || blank(b.Reason) || !within(d, f.at[b.Item], b.Quote) {
				return false
			}
			others = append(others, b.Item)
		}
		return !labels && a.Kind == "" && len(others) > 1 && !twice(others)
	}
	return !labels && !similar && kindOfStratum(a.Kind)
}

func within(d *Definition, x *Item, quote string) bool {
	return len(d.judgeable(x)) == 0 && !blank(quote) && strings.Contains(x.Text, quote)
}

func (e *Evidence) locate(text string) {
	if e.Span == (library.Span{}) && e.Quote != "" && strings.Count(text, e.Quote) == 1 {
		from := utf8.RuneCountInString(text[:strings.Index(text, e.Quote)])
		e.Span = library.Span{from, from + utf8.RuneCountInString(e.Quote)}
	}
}

func (r *Reader) suggestion(ref refs.Ref) (Suggestion, error) {
	return load[Suggestion](r, "coding_suggestion", ref)
}

// Card is a proposal about an item as somebody may see it now. What was not
// opened has nothing but the item.
type Card struct {
	Suggestion refs.Ref  `json:"suggestion"`
	Item       string    `json:"item"`
	Withheld   bool      `json:"withheld"`
	Tool       string    `json:"tool,omitempty"`
	Proposal   *Proposal `json:"proposal,omitempty"`
	// Later are the similar items whose part shows once they are judged.
	Later []Card `json:"later,omitempty"`
}

type OpenRequest struct {
	RequestID  string    `json:"request_id"`
	Set        *refs.Ref `json:"set"`
	Suggestion refs.Ref  `json:"suggestion"`
	Item       string    `json:"item"`
}

// Open is the only way to read what an assistant proposed about an item. The
// log says that it was seen before anybody sees it.
func (s *Store) Open(study refs.Study, by refs.Actor, q OpenRequest) (Card, error) {
	if !by.IsResearcher() {
		return Card{}, refs.ErrIdentity
	}
	for range 2 {
		var out Card
		var fresh []Act
		err := s.Read(study, func(r *Reader) (err error) {
			out, fresh, _, err = r.open(q)
			return err
		})
		if err != nil {
			return Card{}, err
		}
		if len(fresh) == 0 {
			return out, nil
		}
		_, err = s.write(study, by, q.RequestID, "coding_open", q, func(r *Reader, tx *refs.Tx) error {
			_, fresh, x, err := r.open(q)
			if err != nil {
				return err
			}
			return r.append(tx, x.Dataset, q.Set, fresh...)
		})
		if err != nil {
			return Card{}, err
		}
	}
	return Card{}, refs.ErrConflict // the request was used up when there was less to see
}

// open finds what a request may show and which of it was not seen before.
func (r *Reader) open(q OpenRequest) (Card, []Act, Suggestion, error) {
	x, err := r.suggestion(q.Suggestion)
	if err != nil {
		return Card{}, nil, x, err
	}
	p, err := r.place(x.Dataset, q.Set)
	if err != nil {
		return Card{}, nil, x, err
	}
	if _, err = p.item(q.Item); err != nil {
		return Card{}, nil, x, err
	}
	if !slices.Contains(x.Items, q.Item) {
		return Card{}, nil, x, refs.ErrNotFound
	}
	first := q.Set == nil || p.log.mode(q.Set).Mode == ResearcherFirst
	may := func(item string) bool {
		return !first || p.log.seen(q.Suggestion, item) || p.log.State(item, x.Definition).judged()
	}
	if !may(q.Item) {
		return Card{}, nil, x, &Early{q.Item}
	}
	out, shown, err := r.card(q.Suggestion, x, q.Item, may)
	if err != nil {
		return Card{}, nil, x, err
	}
	fresh := []Act{}
	for _, item := range shown {
		if !p.log.seen(q.Suggestion, item) {
			fresh = append(fresh, Act{Item: item, Type: SeenEvent, Body: body(Seen{q.Suggestion, x.Definition, p.frame.at[item].Record})})
		}
	}
	return out, fresh, x, nil
}

// Early refuses to show a proposal about an item that was not judged yet.
type Early struct{ Item string }

func (*Early) Error() string        { return "请先判断，再看建议" }
func (*Early) Is(target error) bool { return target == refs.ErrConflict }
func (*Early) Code() string         { return "judge_first" }

// card reads a proposal as far as its items may be seen, and lists those.
func (r *Reader) card(ref refs.Ref, x Suggestion, item string, may func(string) bool) (Card, []string, error) {
	var all proposals
	if err := r.reveal(x.SealedSHA256, &all); err != nil {
		return Card{}, nil, err
	}
	i := slices.IndexFunc(all.List, func(a Proposal) bool { return a.Item == item })
	if i < 0 {
		return Card{}, nil, refs.ErrDamaged
	}
	a, shown := all.List[i], []string{item}
	out := Card{Suggestion: ref, Item: item, Tool: x.Tool, Proposal: &a}
	others := a.Similar
	a.Similar = nil
	for _, b := range others {
		if may(b.Item) {
			a.Similar, shown = append(a.Similar, b), append(shown, b.Item)
		} else {
			out.Later = append(out.Later, withheld(ref, b.Item))
		}
	}
	slices.SortFunc(out.Later, func(a, b Card) int { return strings.Compare(a.Item, b.Item) })
	return out, shown, nil
}

func withheld(ref refs.Ref, item string) Card {
	return Card{Suggestion: ref, Item: item, Withheld: true}
}

// Cards lists all proposals about a dataset, each by its item. Those that were
// opened show what was seen.
func (r *Reader) Cards(dataset refs.Ref) ([]Card, error) {
	p, err := r.place(dataset, nil)
	if err != nil {
		return nil, err
	}
	out := []Card{}
	err = r.suggestions(func(ref refs.Ref, x Suggestion) error {
		if x.Dataset != dataset {
			return nil
		}
		may := func(item string) bool { return p.log.seen(ref, item) }
		for _, item := range x.Items {
			c := withheld(ref, item)
			if may(item) {
				if c, _, err = r.card(ref, x, item, may); err != nil {
					return err
				}
			}
			out = append(out, c)
		}
		return nil
	})
	return out, err
}

func (r *Reader) suggestions(each func(refs.Ref, Suggestion) error) error {
	ids, err := r.IDs("coding_suggestion")
	if err != nil {
		return err
	}
	for _, id := range ids {
		o, err := r.Latest("coding_suggestion", id)
		if err != nil {
			return err
		}
		x, err := refs.Read[Suggestion](o)
		if err == nil {
			err = each(o.Ref, x)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// secret are the members of a proposal that say what the assistant thinks.
var secret = []string{"labels", "confidence", "similar", "kind", "reason", "quote"}

// Hidden lists the members of a proposal that somebody may not see now,
// wherever a copy of it turns up. An assistant sees what it wrote itself, the
// researcher what was opened. Of what is unknown nobody sees anything.
func (r *Reader) Hidden(by refs.Actor, suggestion refs.Ref, item string) ([]string, error) {
	x, err := r.suggestion(suggestion)
	if isMissing(err) {
		return secret, nil
	}
	if err != nil {
		return secret, err
	}
	if !by.IsResearcher() {
		if mine(by, x) {
			return []string{}, nil
		}
		return secret, nil
	}
	l, err := r.log(x.Dataset)
	if err != nil || !slices.Contains(x.Items, item) || !l.seen(suggestion, item) {
		return secret, err
	}
	c, _, err := r.card(suggestion, x, item, func(other string) bool { return l.seen(suggestion, other) })
	if err != nil {
		return secret, err
	}
	if len(c.Later) > 0 {
		return []string{"similar"}, nil
	}
	return []string{}, nil
}

func mine(by refs.Actor, x Suggestion) bool {
	job, _ := by.Seat()
	author, _ := x.ProposedBy.Seat()
	return job != "" && job == author
}

// HiddenJob says whether what a job that can propose wrote in its own words must
// be kept from somebody. Nothing can tell which item such words are about, so
// the researcher reads them when all that the job proposed was opened. A void
// proposal can never be, and a job that has proposed nothing may still.
func (r *Reader) HiddenJob(by refs.Actor, job string) (bool, error) {
	if !by.IsResearcher() {
		reader, _ := by.Seat()
		return reader != job, nil
	}
	found, hidden := false, false
	err := r.suggestions(func(ref refs.Ref, x Suggestion) error {
		if author, _ := x.ProposedBy.Seat(); author != job {
			return nil
		}
		found, hidden = true, hidden || len(x.Void) > 0
		for _, item := range x.Items {
			list, err := r.Hidden(by, ref, item)
			if err != nil {
				return err
			}
			hidden = hidden || len(list) > 0
		}
		return nil
	})
	return hidden || !found, err
}

// SampleRequest makes a first set of what an assistant proposed for it. Items
// are those that the researcher wants, or all of them.
type SampleRequest struct {
	library.Head
	Suggestion refs.Ref `json:"suggestion"`
	Items      []string `json:"items"`
	Reason     string   `json:"reason"`
	AcceptBurn bool     `json:"accept_burn"`
}

// AcceptSample drafts a set for development of proposed items. They were chosen
// on purpose, so nothing about all items follows from them.
func (s *Store) AcceptSample(study refs.Study, by refs.Actor, q SampleRequest) (refs.Object, error) {
	res, err := s.write(study, by, q.RequestID, "coding_sample_accept", q, func(r *Reader, tx *refs.Tx) error {
		x, err := r.suggestion(q.Suggestion)
		if err != nil {
			return err
		}
		if x.Tool != SuggestSample {
			return invalid("suggestion")
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		items := q.Items
		if items == nil {
			items = x.Items
		}
		if len(items) == 0 || slices.ContainsFunc(items, func(i string) bool { return !slices.Contains(x.Items, i) }) {
			return invalid("items")
		}
		o, err := r.draft(tx, SetRequest{Head: q.Head, Role: Dev, Dataset: x.Dataset, Selection: Selection{Purposive: items}, AcceptBurn: q.AcceptBurn}, &q.Suggestion)
		if err != nil {
			return err
		}
		return decide(tx, "suggestion_adopt", q.Suggestion, map[string]any{"items": items, "set": o.Ref}, q.Reason)
	})
	if err != nil {
		return refs.Object{}, err
	}
	return res.Outputs[0], nil
}

type RejectRequest struct {
	RequestID  string   `json:"request_id"`
	Suggestion refs.Ref `json:"suggestion"`
	Reason     string   `json:"reason"`
}

// Reject records why the researcher does not want a suggestion. It says nothing
// about any item.
func (s *Store) Reject(study refs.Study, by refs.Actor, q RejectRequest) error {
	_, err := s.write(study, by, q.RequestID, "coding_suggestion_reject", q, func(r *Reader, tx *refs.Tx) error {
		if _, err := r.suggestion(q.Suggestion); err != nil {
			return err
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		if old, err := tx.Standing("suggestion_reject", q.Suggestion, nil); err != nil {
			return err
		} else if old != nil && old.Kind == "suggestion_adopt" {
			return refuse("already_adopted")
		}
		return decide(tx, "suggestion_reject", q.Suggestion, nil, q.Reason)
	})
	return err
}

func decide(tx *refs.Tx, kind string, suggestion refs.Ref, value any, reason string) error {
	d := refs.Decision{Kind: kind, Target: suggestion, Value: body(value), Reason: reason}
	old, err := tx.Standing(kind, suggestion, nil)
	if err != nil {
		return err
	}
	if old != nil {
		d.Supersedes = &old.Ref.ID
	}
	_, err = tx.Decide(d, nil)
	return err
}
