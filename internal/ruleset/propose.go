package ruleset

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Tools of an assistant.
const (
	SuggestRule = "suggest_rule"
	FlagRisky   = "flag_risky"
)

// Risk is an item that an assistant thinks a ruleset got wrong.
type Risk struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
	Quote  string `json:"quote"`
}

// ProposalRequest is what an assistant hands in: a rule with cases that tell its
// two readings apart, or risky items of a run.
type ProposalRequest struct {
	RequestID  string    `json:"request_id"`
	Tool       string    `json:"tool"`
	Dataset    refs.Ref  `json:"dataset"`
	Definition refs.Ref  `json:"definition"`
	Rule       *Wording  `json:"rule"`
	Ruleset    *refs.Ref `json:"ruleset"`
	Risks      []Risk    `json:"risks"`
}

// Suggestion says that there is a proposal, and of what kind. What it says is kept
// apart, and only Suggested shows it.
type Suggestion struct {
	Schema        string     `json:"schema"`
	Tool          string     `json:"tool"`
	Dataset       refs.Ref   `json:"dataset"`
	Definition    refs.Ref   `json:"definition"`
	Ruleset       *refs.Ref  `json:"ruleset"`
	ProposedBy    refs.Actor `json:"proposed_by"`
	ContentSHA256 string     `json:"content_sha256"`
}

// Content is what a proposal says.
type Content struct {
	Rule  *Wording `json:"rule"`
	Risks []Risk   `json:"risks"`
}

// items are the cases that a proposal says something about.
func (c *Content) items() []string {
	out := []string{}
	add := func(item string) {
		if !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	for _, x := range c.Risks {
		add(x.Item)
	}
	if c.Rule != nil {
		for _, x := range c.Rule.Discriminating {
			add(x.Item)
		}
		for _, x := range c.Rule.Exceptions {
			add(x.Item)
		}
	}
	return out
}

func proposalFile(sha string) string { return "rule-proposals/" + sha }

// Propose stores what an assistant hands in within its grant. It has no effect: a
// rule is a draft only when the researcher saves it, and an item is sampled only
// when they accept it.
func (s *Store) Propose(study refs.Study, by refs.Actor, g coding.Excerpts, q ProposalRequest) (refs.Object, error) {
	if by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	beside := []refs.Study{}
	if q.Ruleset != nil {
		beside = append(beside, q.Ruleset.Study)
	}
	if res, known, err := s.Journal.Answered(asked(study, by, q.RequestID, "rule_suggestion", q, beside)); err != nil || known {
		return saved(res, err)
	}
	content := Content{q.Rule, append([]Risk{}, q.Risks...)}
	b, err := json.Marshal(content)
	if err != nil {
		return refs.Object{}, refs.ErrInvalid
	}
	// What is not allowed is not even kept.
	if err = s.Read(study, beside, func(r *Reader) error { return r.proposable(g, &q, &content) }); err != nil {
		return refs.Object{}, err
	}
	sha := fs.Hash(b)
	if err = s.Journal.Keep(study, proposalFile(sha), b); err != nil {
		return refs.Object{}, err
	}
	return saved(s.submit(study, by, q.RequestID, "rule_suggestion", q, beside, func(r *Reader, tx *refs.Tx) error {
		if err := r.proposable(g, &q, &content); err != nil {
			return err
		}
		_, err := r.put(tx, "rule_suggestion", name(library.Head{RequestID: q.RequestID}, "suggestion"), 0,
			Suggestion{"ariadne.rule-suggestion/v1", q.Tool, q.Dataset, q.Definition, q.Ruleset, by, sha})
		return err
	}))
}

func (r *Reader) proposable(g coding.Excerpts, q *ProposalRequest, c *Content) error {
	if g.Study != r.Study || g.Dataset != q.Dataset {
		return refuse("not_granted")
	}
	if _, err := r.Release(g, q.Definition, "excerpt"); err != nil {
		return err
	}
	if slices.ContainsFunc(c.items(), func(i string) bool { return !slices.Contains(g.Items, i) }) {
		return refuse("not_granted")
	}
	switch q.Tool {
	case SuggestRule:
		return r.proposableRule(g, q)
	case FlagRisky:
		return r.proposableRisks(q)
	}
	return invalid("tool")
}

func (r *Reader) proposableRule(g coding.Excerpts, q *ProposalRequest) error {
	if q.Rule == nil || q.Ruleset != nil || len(q.Risks) > 0 || q.Rule.Definition != q.Definition {
		return invalid("rule")
	}
	if len(q.Rule.Discriminating) == 0 {
		return refuse("discriminating_missing")
	}
	x := Rule{Wording: *q.Rule}
	if err := r.checkRule(&x); err != nil {
		return err
	}
	for _, e := range x.Exceptions {
		if e.Dataset != q.Dataset {
			return refuse("not_granted")
		}
	}
	for _, c := range x.Discriminating {
		if c.Dataset != q.Dataset {
			return refuse("not_granted")
		}
	}
	if _, err := r.origins(&x); err != nil {
		return err
	}
	l, err := r.Log(q.Dataset)
	if err != nil {
		return err
	}
	about := map[string]string{}
	for _, e := range l.Events {
		about[e.ID] = e.Item
	}
	for _, j := range x.Origin.Judgments {
		if !slices.Contains(g.Items, about[j.ID]) {
			return refuse("not_granted")
		}
	}
	return nil
}

func (r *Reader) proposableRisks(q *ProposalRequest) error {
	if q.Rule != nil || q.Ruleset == nil || len(q.Risks) == 0 {
		return invalid("risks")
	}
	_, b, err := r.batch(*q.Ruleset, q.Dataset)
	if err != nil {
		return err
	}
	if b.Definition != q.Definition {
		return invalid("definition")
	}
	f, err := r.Frame(q.Dataset)
	if err != nil {
		return err
	}
	applied, items := map[string]bool{}, []string{}
	for _, p := range b.Items {
		applied[p.Item] = p.Destination == Applied
	}
	for _, x := range q.Risks {
		i, err := f.Item(x.Item)
		if err != nil {
			return err
		}
		if items = append(items, x.Item); !applied[x.Item] {
			return refuse("not_applied:" + x.Item)
		}
		if blank(x.Reason) || blank(x.Quote) || !utf8.ValidString(x.Reason) || !strings.Contains(i.Text, x.Quote) {
			return invalid("risks")
		}
	}
	if twice(items) {
		return invalid("risks")
	}
	return nil
}

func (r *Reader) proposal(ref refs.Ref) (Suggestion, *Content, error) {
	x, err := load[Suggestion](r, "rule_suggestion", ref)
	if err != nil {
		return x, nil, err
	}
	b, err := r.store.Journal.Kept(r.Study, proposalFile(x.ContentSHA256))
	if isMissing(err) || err == nil && fs.Hash(b) != x.ContentSHA256 {
		return x, nil, refs.ErrDamaged
	}
	if err != nil {
		return x, nil, err
	}
	c := new(Content)
	return x, c, fs.Decode(b, c)
}

// tells is what somebody learns who hears that a proposal has some items or not. Only
// what its ruleset has labelled can be risky.
func (x *Suggestion) tells(ref refs.Ref, said any) []part {
	out := []part{{said, about{x.Dataset, x.Definition, ref, ""}}}
	if x.Ruleset != nil {
		out = append(out, part{said, about{x.Dataset, x.Definition, *x.Ruleset, ""}})
	}
	return out
}

// Suggested shows a proposal: a rule in words first, then the cases for which its
// readings differ, then how it is computed.
func (s *Store) Suggested(study refs.Study, by refs.Actor, ref refs.Ref) (out *Content, err error) {
	err = s.show(study, by, nil, func(r *Reader) ([]part, error) {
		x, c, err := r.proposal(ref)
		if err != nil {
			return nil, err
		}
		out = c
		return x.tells(ref, c), nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// follows notes the proposal that a rule comes from. Its cases were looked at even
// if the researcher left them out, and the rule says so.
func (r *Reader) follows(tx *refs.Tx, x *Rule, suggestion refs.Ref) error {
	s, c, err := r.proposal(suggestion)
	if err != nil {
		return err
	}
	if c.Rule == nil {
		return invalid("suggestion")
	}
	from, err := r.origins(&Rule{Wording: *c.Rule})
	if err != nil {
		return err
	}
	for _, ref := range from {
		if !slices.Contains(x.MadeFrom, ref) {
			x.MadeFrom = append(x.MadeFrom, ref)
		}
	}
	x.Suggested = &suggestion
	_, err = r.note(tx, s.tells(suggestion, c)...)
	return err
}

// ReviewRequest is what the researcher makes of a proposal. Accept are risky items
// to sample. Without any the proposal is rejected. A rule is accepted by saving one
// that names the proposal.
type ReviewRequest struct {
	RequestID  string   `json:"request_id"`
	Suggestion refs.Ref `json:"suggestion"`
	Accept     []string `json:"accept"`
	Reason     string   `json:"reason"`
}

// Review records it. Whether an item is taken or refused says what the assistant
// named.
func (s *Store) Review(study refs.Study, by refs.Actor, q ReviewRequest) error {
	_, err := s.write(study, by, q.RequestID, "rule_suggestion_review", q, nil, func(r *Reader, tx *refs.Tx) error {
		x, c, err := r.proposal(q.Suggestion)
		if err != nil {
			return err
		}
		if blank(q.Reason) {
			return refuse("reason_missing")
		}
		if len(q.Accept) == 0 {
			return r.decide(tx, "suggestion_reject", q.Suggestion, nil, q.Reason)
		}
		if x.Tool != FlagRisky {
			return invalid("accept") // of any item
		}
		told := x.tells(q.Suggestion, q.Accept)
		if twice(q.Accept) || slices.ContainsFunc(q.Accept, func(i string) bool {
			return !slices.ContainsFunc(c.Risks, func(x Risk) bool { return x.Item == i })
		}) {
			return &telling{invalid("accept"), told}
		}
		if _, err = r.note(tx, told...); err != nil {
			return err
		}
		return r.decide(tx, "suggestion_adopt", q.Suggestion, q.Accept, q.Reason)
	})
	return err
}

// decide records what the researcher makes of a proposal. A rule that was saved
// from one is there, whatever they think of the proposal later.
func (r *Reader) decide(tx *refs.Tx, kind string, suggestion refs.Ref, value any, reason string) error {
	x, err := load[Suggestion](r, "rule_suggestion", suggestion)
	if err != nil {
		return err
	}
	old, err := r.standing(suggestion, x.Ruleset, x.Dataset)
	if err != nil {
		return err
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	d := refs.Decision{Kind: kind, Target: suggestion, Value: b, Reason: reason}
	if old != nil {
		d.Supersedes = &old.Ref.ID
	}
	ref, err := tx.Decide(d, nil)
	if err != nil {
		return err
	}
	return r.enlist(tx, Stored{Ref: ref, Ruleset: x.Ruleset, Dataset: &x.Dataset})
}

// standing finds the word of the researcher about a proposal. Without one that is lost
// the word before it would stand again, or none, and so it would if a copy of it lay
// beside the others.
func (r *Reader) standing(suggestion refs.Ref, ruleset *refs.Ref, dataset refs.Ref) (*refs.Decided, error) {
	all, err := r.list(r.Study)
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if x.Ref.Kind != decisionKind || *x.Dataset != dataset || digest(x.Ruleset) != digest(ruleset) {
			continue
		}
		if _, err = load[refs.Decision](r, decisionKind, x.Ref); err != nil {
			return nil, err
		}
	}
	there, err := r.Decisions(suggestion.Kind, suggestion.ID)
	if err != nil {
		return nil, err
	}
	for _, d := range there {
		if _, err = r.held(r.Study, decisionKind, d.Ref.ID, d.Ref.Version, refs.Object{Ref: d.Ref}, nil); err != nil {
			return nil, err
		}
	}
	return r.Standing("suggestion_adopt", suggestion, nil)
}
