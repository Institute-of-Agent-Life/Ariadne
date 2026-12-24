package coding

import (
	"errors"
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
	Labels     []LabelClaim `json:"labels,omitzero"`      // an empty list says that none applies
	Confidence string       `json:"confidence,omitempty"` // from 0 to 1, as a decimal
	Similar    []Similar    `json:"similar,omitzero"`
	Kind       string       `json:"kind,omitempty"` // of the stratum that the item would stand for
	Reason     string       `json:"reason"`
	Quote      string       `json:"quote"`
}

// Similar is an item that is like another one, or only looks like it. Category
// says in what an assistant found them alike, and Difference what sets them apart.
type Similar struct {
	Item       string `json:"item"`
	Relation   string `json:"relation"` // similar or counter
	Reason     string `json:"reason"`
	Quote      string `json:"quote"`
	Category   string `json:"category,omitempty"` // semantic, event or phenomenon
	Difference string `json:"difference,omitempty"`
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
		kept, items, granted := proposals{s.salt(), []Proposal{}}, []string{}, map[string]bool{}
		for _, item := range g.Items {
			granted[item] = true
		}
		for _, a := range q.Proposals {
			items = append(items, a.Item)
			if !granted[a.Item] || slices.ContainsFunc(a.Similar, func(b Similar) bool { return !granted[b.Item] }) {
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
		slices.SortFunc(kept.List, func(a, b Proposal) int { return strings.Compare(a.Item, b.Item) })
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
// badly, so it may leave the place of a quote empty if there is only one where it
// can be.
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
			if !one(b.Relation, "similar", "counter") || !one(b.Category, "", "semantic", "event", "phenomenon") || blank(b.Reason) || !within(d, f.at[b.Item], b.Quote) {
				return false
			}
			others = append(others, b.Item)
		}
		return !labels && a.Kind == "" && len(others) > 1 && !twice(others)
	}
	return !labels && !similar && kindOfStratum(a.Kind)
}

func within(d *Definition, x *Item, quote string) bool {
	return len(d.Judgeable(x)) == 0 && !blank(quote) && strings.Contains(x.Text, quote)
}

func (e *Evidence) locate(text string) {
	i := strings.Index(text, e.Quote)
	if e.Span != (library.Span{}) || e.Quote == "" || i < 0 {
		return
	}
	_, one := utf8.DecodeRuneInString(text[i:])
	if strings.Contains(text[i+one:], e.Quote) {
		return // two places can overlap
	}
	from := utf8.RuneCountInString(text[:i])
	e.Span = library.Span{from, from + utf8.RuneCountInString(e.Quote)}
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
	// Later are the similar items whose part shows once they are judged. As long
	// as there are any, the reason of the proposal is empty, since it can tell
	// about them.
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
func (s *Store) Open(study refs.Study, by refs.Actor, q OpenRequest) (out Card, err error) {
	_, err = s.write(study, by, q.RequestID, "coding_open", q, func(r *Reader, tx *refs.Tx) error {
		x, err := r.suggestion(q.Suggestion)
		if err != nil {
			return err
		}
		if x.Set != nil && !same(x.Set, q.Set) {
			return invalid("set") // another set can be worked through in another way
		}
		p, err := r.place(x.Dataset, q.Set)
		if err != nil {
			return err
		}
		if _, err = p.item(q.Item); err != nil {
			return err
		}
		c, shown, err := r.card(p, q.Suggestion, x, q.Item, true)
		if err != nil {
			return err
		}
		if c.Withheld {
			return &Early{q.Item}
		}
		if fresh, err := r.Saw(tx, x.Dataset, q.Set, x.Definition, q.Suggestion, shown); fresh || err != nil {
			return err
		}
		return errSeen
	})
	if err != nil && !errors.Is(err, errSeen) {
		return Card{}, err
	}
	// What comes back is what the log says was seen, also when the request was
	// carried out before.
	err = s.Read(study, func(r *Reader) error {
		x, err := r.suggestion(q.Suggestion)
		if err != nil {
			return err
		}
		p, err := r.place(x.Dataset, nil)
		if err == nil {
			out, _, err = r.card(p, q.Suggestion, x, q.Item, false)
		}
		return err
	})
	return out, err
}

// Saw notes that the researcher was shown what a suggestion or a ruleset says
// about some items, so no judgment of their records counts as independent of it
// from now on. It adds nothing about what was seen before, and says whether there
// was anything to add.
func (r *Reader) Saw(tx *refs.Tx, dataset refs.Ref, set *refs.Ref, definition, what refs.Ref, items []string) (bool, error) {
	return r.SawAll(tx, dataset, set, Sight{what, definition, items})
}

// Sight is a suggestion or a ruleset with the items about which somebody was shown
// what it says.
type Sight struct {
	What, Definition refs.Ref
	Items            []string
}

// SawAll notes several of them about one dataset as one event of its log. What is
// shown in a set can be about other items too, such as a similar one.
func (r *Reader) SawAll(tx *refs.Tx, dataset refs.Ref, set *refs.Ref, list ...Sight) (bool, error) {
	p, err := r.place(dataset, set)
	if err != nil {
		return false, err
	}
	type sight struct {
		what refs.Ref
		item string
	}
	fresh, listed := []Act{}, map[sight]bool{}
	for _, s := range list {
		for _, item := range s.Items {
			x, err := p.frame.Item(item)
			if err != nil {
				return false, err
			}
			if at := (sight{s.What, item}); !listed[at] && !p.log.seen(s.What, item) {
				listed[at] = true
				fresh = append(fresh, Act{Item: item, Type: SeenEvent, Body: body(Seen{s.What, s.Definition, x.Record})})
			}
		}
	}
	if len(fresh) == 0 {
		return false, nil
	}
	return true, r.append(tx, dataset, set, fresh...)
}

// errSeen ends a request that shows nothing new, so that the log gets no line
// and the request no result.
var errSeen = errors.New("已经看过")

// Early refuses to show a proposal about an item that was not judged yet.
type Early struct{ Item string }

func (*Early) Error() string        { return "请先判断，再看建议" }
func (*Early) Is(target error) bool { return target == refs.ErrConflict }
func (*Early) Code() string         { return "judge_first" }

// may says whether somebody may see what a suggestion says about an item: what
// was seen before and, when it is asked for, about what the researcher has
// judged or a set shows first. Such a set has a say about its own cases only.
func (p *place) may(ref refs.Ref, x Suggestion, item string, asked bool) bool {
	return p.log.seen(ref, item) || asked && (p.log.State(item, x.Definition).judged() ||
		p.set != nil && p.set.has(item) && p.log.mode(&p.set.ref).Mode == SuggestionFirst)
}

// card is the only way from a sealed proposal to somebody. It reads as much as
// may be seen, and lists the items that this is about.
func (r *Reader) card(p place, ref refs.Ref, x Suggestion, item string, asked bool) (Card, []string, error) {
	if _, ok := slices.BinarySearch(x.Items, item); !ok {
		return Card{}, nil, refs.ErrNotFound
	}
	if !p.may(ref, x, item, asked) {
		return Card{Suggestion: ref, Item: item, Withheld: true}, nil, nil
	}
	all, err := reveal[proposals](r, x.SealedSHA256)
	if err != nil {
		return Card{}, nil, err
	}
	i, ok := slices.BinarySearchFunc(all.List, item, func(a Proposal, item string) int { return strings.Compare(a.Item, item) })
	if !ok {
		return Card{}, nil, refs.ErrDamaged
	}
	a, shown := all.List[i], []string{item}
	out := Card{Suggestion: ref, Item: item, Tool: x.Tool, Proposal: &a}
	others := a.Similar
	a.Similar = nil
	for _, b := range others {
		if p.may(ref, x, b.Item, asked) {
			a.Similar, shown = append(a.Similar, b), append(shown, b.Item)
		} else {
			out.Later = append(out.Later, Card{Suggestion: ref, Item: b.Item, Withheld: true})
		}
	}
	if len(out.Later) > 0 {
		a.Reason = ""
	}
	slices.SortFunc(out.Later, func(a, b Card) int { return strings.Compare(a.Item, b.Item) })
	return out, shown, nil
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
		for _, item := range x.Items {
			c, _, err := r.card(p, ref, x, item, false)
			if err != nil {
				return err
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
	return r.hidden(suggestion, x, item)
}

func (r *Reader) hidden(suggestion refs.Ref, x Suggestion, item string) ([]string, error) {
	p, err := r.place(x.Dataset, nil)
	if err != nil {
		return secret, err
	}
	c, _, err := r.card(p, suggestion, x, item, false)
	switch {
	case isMissing(err) || err == nil && c.Withheld:
		return secret, nil
	case err != nil:
		return secret, err
	case len(c.Later) > 0:
		return []string{"similar", "reason"}, nil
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
			list, err := r.hidden(ref, x, item)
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
