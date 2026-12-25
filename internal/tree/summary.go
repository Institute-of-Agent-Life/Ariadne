package tree

import (
	"cmp"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What work does. These are apart, since only one of them is getting somewhere.
const (
	Waiting = "waiting_input"
	Running = "running"
	Queued  = "queued"
	Paused  = "paused"
	Idle    = "idle"
	Done    = "done"
)

// urgent orders the states of several jobs of one node.
var urgent = []string{Waiting, Running, Queued, Paused, Unknown}

func activity(works []Work) string {
	for _, state := range urgent {
		if slices.ContainsFunc(works, func(w Work) bool { return w.State == state }) {
			return state
		}
	}
	return Idle
}

const (
	Receipt    = "receipt"
	Preview    = "preview"
	Result     = "result"
	Decision   = "decision"
	Edit       = "edit"
	Created    = "created"
	Started    = "started"
	Unverified = "unverified"
	Ended      = "ended" // without a receipt
)

// events are those that change a node, and whether the change is progress. Any
// other event, such as a heartbeat, says only that something is still there.
var events = map[string]bool{
	Receipt: true, Preview: true, Result: true, Decision: true, Edit: true,
	Created: false, Queued: false, Started: false, Waiting: false, Paused: false, Unverified: false, Ended: false,
}

// Change is the last event of some kind. At is empty if the record has no time.
type Change struct {
	At    string `json:"at"`
	Event string `json:"event"`
}

type Activity struct {
	State        string  `json:"state"`
	LastProgress *Change `json:"last_progress"`
	Works        []Work  `json:"works"` // unfinished
}

type Evidence struct {
	State string     `json:"state"`
	Refs  []refs.Ref `json:"refs"`
}

// Next is the first thing to do here. The researcher's own list comes first.
type Next struct {
	Kind string  `json:"kind"` // todo or pending
	ID   string  `json:"id"`
	Text *string `json:"text"`
}

type Summary struct {
	Basis
	Node       Key      `json:"node"`
	Who        *string  `json:"who"`
	Testing    *string  `json:"testing"`
	LastChange *Change  `json:"last_change"`
	Evidence   Evidence `json:"evidence"`
	Next       *Next    `json:"next"`
	Activity   Activity `json:"activity"`
}

func told(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (v *View) Summary(k Key) (Summary, error) {
	n := v.nodes[k]
	if n == nil {
		return Summary{}, ErrNotFound
	}
	out := Summary{Basis: v.basis(v.sight()), Node: k, Testing: told(cmp.Or(n.Testing, n.Question)), Evidence: Evidence{cmp.Or(n.Standing, NoEvidence), n.Evidence}, Next: v.next(n)}
	if n.Problem != "" {
		out.Evidence.State = Unreadable
	}
	out.Activity = Activity{State: activity(n.works), Works: []Work{}}
	for _, w := range n.works {
		if w.State != Done {
			out.Activity.Works = append(out.Activity.Works, w)
		}
	}
	out.Who = who(n, out.Activity.Works)
	for _, m := range n.moments {
		progress, changes := events[m.Event]
		if changes {
			out.LastChange = later(out.LastChange, m)
		}
		if progress {
			out.Activity.LastProgress = later(out.Activity.LastProgress, m)
		}
	}
	return out, nil
}

// later keeps the last change. Of two at one time the later one in the log wins.
func later(old *Change, m Moment) *Change {
	if old != nil && before(m.At, old.At) {
		return old
	}
	return &Change{m.At, m.Event}
}

// who is the seat of the latest unfinished work, or the last to decide, which can
// be the one who took a decision back.
func who(n *node, works []Work) *string {
	at, seat := "", ""
	for _, w := range works {
		if w.Seat != "" && (seat == "" || !before(w.At, at)) {
			at, seat = w.At, w.Seat
		}
	}
	if seat != "" {
		return &seat
	}
	if n.verdict != nil {
		at, seat = n.verdict.At, n.verdict.By
	}
	for _, m := range n.moments {
		if m.Object.Kind == Decision && !before(m.At, at) {
			at, seat = m.At, m.By
		}
	}
	return told(seat)
}

func (v *View) next(n *node) *Next {
	if len(n.todos) > 0 {
		return &Next{"todo", n.todos[0].ID, told(n.todos[0].Text)}
	}
	var first *Item
	for i, x := range v.items {
		if slices.Contains(x.Nodes, n.Key) && (first == nil || before(x.At, first.At)) {
			first = &v.items[i]
		}
	}
	if first == nil {
		return nil
	}
	return &Next{"pending", first.ID, first.Question}
}
