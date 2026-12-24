package tree

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What the researcher can owe.
const (
	RunAuthorization = "run_authorization"
	ToolGrant        = "tool_grant"
	ResearcherInput  = "researcher_input"
	BudgetConfirm    = "budget_confirm"
	RiskApproval     = "risk_approval"
	RoundReveal      = "round_reveal"
	Dispute          = "dispute"
	PlanConflict     = "conflict"
	Deadline         = "deadline"
)

// Identity is what makes two questions the same one. All four have to agree.
type Identity struct {
	Obligation    string   `json:"obligation"`
	Object        refs.Ref `json:"object"`
	OriginStep    string   `json:"origin_step"`
	BindingSHA256 string   `json:"binding_sha256"`
}

func (i Identity) id() string {
	d, _ := refs.Digest(i)
	return "item-" + d[:32]
}

type Option struct {
	Label      string `json:"label"`
	Difference string `json:"difference"`
	Reason     string `json:"reason"`
}

// Asked is what a source says about a question. What it does not say is null.
// Nothing here is made up in its place.
type Asked struct {
	Question *string    `json:"question"`
	Original *string    `json:"original"`
	Options  []Option   `json:"options"`
	Reason   *string    `json:"reason"`
	Delay    *string    `json:"delay"`
	DecideBy *string    `json:"decide_by"`
	Price    *int64     `json:"price"`
	Evidence []refs.Ref `json:"evidence"`
}

// Origin is the record that a question comes from. Read says that a notice was
// seen, which settles nothing.
type Origin struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Read   bool   `json:"read"`
}

// Voice is one source of a question, with what it says itself. Asked is null if
// it only points to the question.
type Voice struct {
	Origin
	Asked *Asked `json:"asked"`

	node []Key
	at   string
	// rank puts the record of the duty itself before what only refers to it.
	rank int
}

// Duty is something that only the researcher can do. A source goes on reporting
// one that ended, so that a late notice of it is not taken for a new question.
type Duty struct {
	Identity
	Asked
	From  Origin
	Nodes []Key
	At    string
	// Settled says that it is done, whoever else asks for the same.
	Settled bool
	// Dropped says only that this one does not ask any more. The duty goes on as
	// long as somebody else does.
	Dropped bool
}

// Notice points to a duty. Decision and Important say why it was sent.
type Notice struct {
	Origin
	RefersTo  *Identity `json:"refers_to"`
	Asked     Asked     `json:"asked"`
	Nodes     []Key     `json:"nodes"`
	At        string    `json:"at"`
	Decision  bool      `json:"decision"`
	Important bool      `json:"important"`
}

type Item struct {
	ID string `json:"id"`
	Identity
	// Version changes with anything that the researcher bases an answer on.
	Version string `json:"source_version"`
	// Asked is what all sources say together. Where they say different things, it
	// has the words of the first one, and AlsoFrom those of the others.
	Asked
	Nodes    []Key   `json:"nodes"`
	At       string  `json:"at"`
	From     Origin  `json:"from"`
	AlsoFrom []Voice `json:"also_from"`
	// OriginUnknown marks a notice that points to nothing on record.
	OriginUnknown bool       `json:"origin_unknown"`
	RefersTo      *Identity  `json:"refers_to"`
	Kept          bool       `json:"kept"`
	Later         *time.Time `json:"later"`
	Remind        bool       `json:"remind"`
}

type Pending struct {
	Basis
	Items []Item `json:"items"`
}

// Pending lists each open question once, also those that the researcher put off.
func (v *View) Pending() Pending {
	return Pending{v.basis(v.sight()), append([]Item{}, v.items...)}
}

// question collects all that is said about one identity.
type question struct {
	Item
	voices []Voice
}

const (
	owing  = iota // a step that waits, or the record of the duty
	behind        // the proposal of a step that waits
	notice
)

func (v *View) pending() []Item {
	all := map[Identity]*question{}
	settled, asked := map[Identity]bool{}, map[Identity]bool{}
	add := func(x Item, asked Asked, from Origin, nodes []Key, at string, rank int) {
		q := all[x.Identity]
		if q == nil {
			q = &question{Item: x}
			all[x.Identity] = q
		}
		q.voices = append(q.voices, Voice{Origin: from, Asked: &asked, node: nodes, at: at, rank: rank})
	}
	for _, d := range v.duties {
		if d.Settled || v.settles(d.Identity, d.Nodes, d.From.Source) {
			settled[d.Identity] = true
		}
		asked[d.Identity] = asked[d.Identity] || !d.Dropped
	}
	for _, d := range v.duties {
		if !asked[d.Identity] {
			settled[d.Identity] = true
		} else if !settled[d.Identity] && !d.Dropped {
			add(Item{Identity: d.Identity}, d.Asked, d.From, d.Nodes, d.At, owing)
		}
	}
	steps := firstSteps(all)
	for i, step := range steps {
		if q := all[i]; q != nil {
			for _, x := range q.voices {
				x.rank = behind
				step.voices = append(step.voices, x)
			}
			delete(all, i)
		}
	}
	for _, n := range v.notices {
		if !n.Decision {
			continue
		}
		to := n.RefersTo
		if to != nil && steps[*to] != nil {
			to = &steps[*to].Identity
		}
		switch {
		case to != nil && (settled[*to] || v.settles(*to, n.Nodes, n.Source)):
		case to != nil && (all[*to] != nil || to.Obligation == Deadline || to.Obligation == PlanConflict):
			// Only the notice of these two knows about them.
			add(Item{Identity: *to}, n.Asked, n.Origin, n.Nodes, n.At, notice)
		default:
			self := Identity{Object: refs.Ref{Study: v.Study, Kind: "notice", ID: n.Source + "/" + n.ID}}
			add(Item{Identity: self, OriginUnknown: true, RefersTo: to}, n.Asked, n.Origin, n.Nodes, n.At, notice)
		}
	}
	out := []Item{}
	for _, q := range all {
		q.join()
		v.finish(&q.Item)
		out = append(out, q.Item)
	}
	slices.SortFunc(out, func(a, b Item) int {
		return cmp.Or(cmp.Compare(a.Obligation, b.Obligation), cmp.Compare(a.Object.ID, b.Object.ID), cmp.Compare(a.OriginStep, b.OriginStep),
			cmp.Compare(a.BindingSHA256, b.BindingSHA256), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// join puts together what the sources say, in an order that does not depend on
// which of them was read first. The version covers all of their words, but not how
// many of them say the same.
func (q *question) join() {
	slices.SortFunc(q.voices, func(a, b Voice) int {
		x, _ := refs.Digest(a.Asked)
		y, _ := refs.Digest(b.Asked)
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.Source, b.Source), strings.Compare(a.ID, b.ID), strings.Compare(x, y))
	})
	q.ID, q.From, q.At, q.AlsoFrom = q.Identity.id(), q.voices[0].Origin, q.voices[0].at, []Voice{}
	said, told := map[string][]string{}, map[Origin][]string{}
	for i, x := range q.voices {
		for _, k := range x.node {
			if !slices.Contains(q.Nodes, k) {
				q.Nodes = append(q.Nodes, k)
			}
		}
		x.Asked.into(&q.Asked, said)
		words, _ := refs.Digest(x.Asked)
		if x.Asked.empty() {
			x.Asked = nil
		}
		old := told[x.Origin]
		told[x.Origin] = append(old, words)
		if i > 0 && !slices.Contains(old, words) && (x.Asked != nil || old == nil) {
			q.AlsoFrom = append(q.AlsoFrom, x)
		}
	}
	slices.SortStableFunc(q.AlsoFrom, func(a, b Voice) int {
		return cmp.Or(strings.Compare(a.Source, b.Source), strings.Compare(a.ID, b.ID))
	})
	slices.SortFunc(q.Nodes, compare)
	for _, words := range said {
		slices.Sort(words)
	}
	q.Version, _ = refs.Digest([]any{q.Identity, said})
}

func (a *Asked) empty() bool {
	return a.Question == nil && a.Original == nil && a.Options == nil && a.Reason == nil && a.Delay == nil && a.DecideBy == nil && a.Price == nil && len(a.Evidence) == 0
}

// into fills in what no earlier source has said, and notes each different thing
// that is said about a field.
func (a *Asked) into(all *Asked, said map[string][]string) {
	note := func(field string, x any) {
		if d, _ := refs.Digest(x); !slices.Contains(said[field], d) {
			said[field] = append(said[field], d)
		}
	}
	for _, x := range []struct {
		field    string
		from, to **string
	}{{"question", &a.Question, &all.Question}, {"original", &a.Original, &all.Original}, {"reason", &a.Reason, &all.Reason}, {"delay", &a.Delay, &all.Delay}, {"decide_by", &a.DecideBy, &all.DecideBy}} {
		if *x.from == nil {
			continue
		}
		if note(x.field, **x.from); *x.to == nil {
			*x.to = *x.from
		}
	}
	if a.Price != nil {
		if note("price", *a.Price); all.Price == nil {
			all.Price = a.Price
		}
	}
	if a.Options != nil {
		if note("options", a.Options); all.Options == nil {
			all.Options = a.Options
		}
	}
	for _, r := range a.Evidence {
		if note("evidence", r); !slices.Contains(all.Evidence, r) {
			all.Evidence = append(slices.Clip(all.Evidence), r)
		}
	}
}

// firstSteps finds for a proposal that waits for its authorization the first step
// that asked for the very same one. The proposal itself names no step.
func firstSteps(all map[Identity]*question) map[Identity]*question {
	out := map[Identity]*question{}
	for _, x := range all {
		if x.Obligation != RunAuthorization || x.OriginStep == "" {
			continue
		}
		bare := x.Identity
		bare.OriginStep = ""
		if old := out[bare]; old == nil || x.OriginStep < old.OriginStep {
			out[bare] = x
		}
	}
	return out
}

// settles says whether the records ended a duty since: the researcher decided
// about the proposal, or the object has a new version. What the night left for the
// researcher also ends when a decision rests on it. Other work can be evidence of
// any decision, and goes on waiting.
func (v *View) settles(d Identity, nodes []Key, source string) bool {
	switch d.Obligation {
	case RunAuthorization, ToolGrant:
		if slices.ContainsFunc(nodes, func(k Key) bool {
			n := v.nodes[k]
			return k.ID == d.Object.ID && k.Kind == Proposal && n.verdict != nil && n.verdict.State != Adopted && v.unverified(n) == ""
		}) {
			return true
		}
	case ResearcherInput:
		if source == Night && d.Object.Kind != "job" && v.cited[d.Object] {
			return true
		}
	}
	return v.latest[object(d.Object)] > d.Object.Version
}

// object is an object without its version.
func object(r refs.Ref) refs.Ref { return refs.Ref{Study: r.Study, Kind: r.Kind, ID: r.ID} }

// finish says whether the researcher is to be reminded now. An item that was kept
// or put off comes back with a new version of what it asks.
func (v *View) finish(x *Item) {
	x.Remind = true
	hold, ok := v.state.holds[x.ID]
	if !ok || hold.SourceVersion != x.Version {
		return
	}
	if hold.Kind == KeepAll {
		x.Kept, x.Remind = true, false
	} else if hold.Until != nil {
		x.Later, x.Remind = hold.Until, !v.now.Before(*hold.Until)
	}
}
