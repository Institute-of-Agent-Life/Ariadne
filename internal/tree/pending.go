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
	Evidence []refs.Ref `json:"evidence"`
}

// Origin is the record that a question comes from. Read says that a notice was
// seen, which settles nothing.
type Origin struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Read   bool   `json:"read"`
}

// Duty is something that only the researcher can do. A source goes on reporting
// a settled one, so that a late notice of it is not taken for a new question.
type Duty struct {
	Identity
	Asked
	From    Origin
	Nodes   []Key
	At      string
	Settled bool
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
	Asked
	Nodes    []Key    `json:"nodes"`
	At       string   `json:"at"`
	From     Origin   `json:"from"`
	AlsoFrom []Origin `json:"also_from"`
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
func (v *View) Pending() Pending { return Pending{v.Basis, append([]Item{}, v.items...)} }

func (v *View) pending() []Item {
	items := map[string]*Item{}
	settled := map[string]bool{}
	add := func(x Item) {
		x.ID = x.Identity.id()
		if old := items[x.ID]; old == nil {
			x.AlsoFrom = []Origin{}
			items[x.ID] = &x
		} else {
			old.join(x.From, x.Nodes)
		}
	}
	for _, d := range v.duties {
		if d.Settled || v.settles(d.Identity, d.Nodes) {
			settled[d.id()] = true
			continue
		}
		add(Item{Identity: d.Identity, Asked: d.Asked, Nodes: d.Nodes, At: d.At, From: d.From})
	}
	for _, n := range v.notices {
		if !n.Decision {
			continue
		}
		to := n.RefersTo
		switch {
		case to != nil && (settled[to.id()] || v.settles(*to, n.Nodes)):
		case to != nil && (items[to.id()] != nil || to.Obligation == Deadline || to.Obligation == PlanConflict):
			// Only the notice of these two knows about them.
			add(Item{Identity: *to, Asked: n.Asked, Nodes: n.Nodes, At: n.At, From: n.Origin})
		default:
			self := Identity{Object: refs.Ref{Study: v.Study, Kind: "notice", ID: n.Source + "/" + n.ID}}
			add(Item{Identity: self, Asked: n.Asked, Nodes: n.Nodes, At: n.At, From: n.Origin, OriginUnknown: true, RefersTo: to})
		}
	}
	out := []Item{}
	steps := firstSteps(items)
	for _, x := range items {
		if step := steps[x.Identity]; step != nil {
			step.join(x.From, x.Nodes)
		}
	}
	for _, x := range items {
		if steps[x.Identity] == nil {
			out = append(out, *x)
		}
	}
	for i := range out {
		v.finish(&out[i])
	}
	slices.SortFunc(out, func(a, b Item) int {
		return cmp.Or(cmp.Compare(a.Obligation, b.Obligation), cmp.Compare(a.Object.ID, b.Object.ID), cmp.Compare(a.OriginStep, b.OriginStep),
			cmp.Compare(a.BindingSHA256, b.BindingSHA256), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func (x *Item) join(from Origin, nodes []Key) {
	if from != x.From && !slices.Contains(x.AlsoFrom, from) {
		x.AlsoFrom = append(x.AlsoFrom, from)
	}
	for _, k := range nodes {
		if !slices.Contains(x.Nodes, k) {
			x.Nodes = append(slices.Clone(x.Nodes), k)
		}
	}
}

// firstSteps finds for a proposal that waits for its authorization the first step
// that asked for the very same one. The proposal itself names no step.
func firstSteps(items map[string]*Item) map[Identity]*Item {
	out := map[Identity]*Item{}
	for _, x := range items {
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
// about the proposal, a decision rests on the object, or it has a new version.
func (v *View) settles(d Identity, nodes []Key) bool {
	switch d.Obligation {
	case RunAuthorization, ToolGrant:
		if slices.ContainsFunc(nodes, func(k Key) bool {
			x := v.nodes[k].verdict
			return k.ID == d.Object.ID && k.Kind == Proposal && x != nil && x.State != Adopted
		}) {
			return true
		}
	case ResearcherInput:
		if v.cited[d.Object] {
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
	slices.SortFunc(x.Nodes, compare)
	slices.SortFunc(x.AlsoFrom, func(a, b Origin) int {
		return cmp.Or(strings.Compare(a.Source, b.Source), strings.Compare(a.ID, b.ID))
	})
	x.Version, _ = refs.Digest([]any{x.Identity, x.Asked})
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
