package night

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Notice tells the researcher something once. ID follows from the study, batch,
// item and reason, so the same item on another night is another notice. Content
// is the digest of what it is about. State is pending or delivered.
type Notice struct {
	ID      string     `json:"id"`
	Study   refs.Study `json:"study"`
	Batch   string     `json:"batch"`
	Item    string     `json:"item"`
	Reason  string     `json:"reason"`
	Kind    string     `json:"kind"`
	Content string     `json:"content"`
	Version int        `json:"version"`
	State   string     `json:"state"`
}

func notice(p Plan, kind, item, reason string, content any) (Notice, error) {
	n := Notice{Study: p.Study, Batch: p.Batch(), Item: item, Reason: reason, Kind: kind, Version: 1, State: "pending"}
	var e error
	if n.ID, e = refs.Digest(map[string]any{"study": n.Study, "batch": n.Batch, "item": item, "reason": reason}); e != nil {
		return Notice{}, e
	}
	n.Content, e = refs.Digest(content)
	return n, e
}

// Anomalous tells whether the usual local causes have to be looked for first.
func (r Result) Anomalous() bool {
	return r.Status == "failed" || slices.Contains(r.Flags, "no_valid_claim")
}

// Troubleshooting lists those causes. Looking for them costs nothing, so it goes
// on when the budget is used up.
var Troubleshooting = []string{"verification", "input", "probe"}

// ResultNotice is what the outcome of an item is worth telling. found names the
// cause that troubleshooting found, and then nothing is sent, except evidence
// against the core of the study. It is false also for an item that has not come
// to an end.
func ResultNotice(p Plan, r Result, found string) (Notice, bool, error) {
	i, ok := p.item(r.Item)
	if ok && r.Batch == p.Batch() {
		r = p.result(i, map[string]Result{i.ID: r})
	}
	if !ok || r.Batch != p.Batch() || found != "" && !slices.Contains(Troubleshooting, found) {
		return Notice{}, false, ErrState
	}
	shaken := r.Status == "evidence" && i.ShakeCore >= 2
	if r.Status == "queued" || r.Status == "running" || r.Anomalous() && found != "" && !shaken {
		return Notice{}, false, nil
	}
	kind := "progress"
	if r.Anomalous() || r.Status == unreadable || shaken {
		kind = "important"
	}
	n, e := notice(p, kind, r.Item, r.Status, []any{r.Status, r.Reasons, r.Flags, r.Hits, r.Failure})
	return n, e == nil, e
}

// StopNotices asks for the decisions that items are waiting for.
func StopNotices(p Plan, stops []Stop) ([]Notice, error) {
	return collect(func(add func(kind, item, reason string, content any)) {
		for _, x := range stops {
			if x.Batch == p.Batch() && x.Reason == "needs_decision" {
				add("decision", x.Target, x.Reason, x.At)
			}
		}
	}, p)
}

// ConflictNotices asks which of two options to take, once for each new item. Its
// content is all that the choice rests on: when everything would end, and how late.
func ConflictNotices(p Plan, c Conflict) ([]Notice, error) {
	return collect(func(add func(kind, item, reason string, content any)) {
		if c.Decide() {
			for _, id := range c.New {
				add("decision", id, "deadline_conflict", []any{c.BaseVersion, c.New, c.A.Forecast.Finish, c.A.Dues, c.B.Forecast.Finish, c.B.Dues})
			}
		}
	}, p)
}

// HostNotices reports what happened to the computer: a hard deadline or the end
// of the window that passed while nothing could run, a clock that cannot be
// trusted, and a workspace that is gone.
func HostNotices(p Plan, events []Event, r clock.Reading, workspace bool) ([]Notice, error) {
	return collect(func(add func(kind, item, reason string, content any)) {
		for _, v := range events {
			if v.Kind == missed {
				add("important", v.Target, missed, v.At)
			}
		}
		if !r.Trusted || r.Lost {
			add("important", "", "clock_untrusted", r.State.Version)
		}
		if !workspace {
			add("important", "", "workspace_offline", nil)
		}
	}, p)
}

func collect(list func(add func(kind, item, reason string, content any)), p Plan) ([]Notice, error) {
	out, failed := []Notice{}, error(nil)
	list(func(kind, item, reason string, content any) {
		n, e := notice(p, kind, item, reason, content)
		if e != nil {
			failed = e
		} else if !slices.ContainsFunc(out, func(x Notice) bool { return x.ID == n.ID }) {
			out = append(out, n)
		}
	})
	return out, failed
}

// Post brings the stored notice up to date. The same content changes nothing.
// Other content becomes a new version that has to be delivered again.
func Post(stored *Notice, n Notice) (Notice, bool) {
	if stored == nil {
		return n, true
	}
	if stored.ID != n.ID || stored.Content == n.Content && stored.Kind == n.Kind {
		return *stored, false
	}
	n.Version = stored.Version + 1
	return n, true
}

// Ack marks a notice as delivered when version is the latest one. An answer to
// an older version leaves it pending.
func Ack(n Notice, version int) (Notice, error) {
	if version < 1 || version > n.Version {
		return n, ErrState
	}
	if version == n.Version {
		n.State = "delivered"
	}
	return n, nil
}

// Prompt lists what has to be shown at once. Progress waits for the morning.
func Prompt(list []Notice) []Notice {
	return slices.DeleteFunc(slices.Clone(list), func(n Notice) bool { return n.State != "pending" || n.Kind == "progress" })
}

// Entry is one item of the plan as it was ordered, with what came of it. Result
// is nil when the record cannot be read. That is never the same as not run.
type Entry struct {
	Ordered Item    `json:"ordered"`
	Section string  `json:"section"`
	Result  *Result `json:"result"`
}

// Counterexample is a check that held.
type Counterexample struct {
	Item  string `json:"item"`
	Claim Claim  `json:"claim"`
}

// Reconciliation holds a batch against its own order and no other. Complete is
// false when a record is missing or cannot be true, or when no number holds the sum,
// and then the costs are only a lower bound.
type Reconciliation struct {
	Batch           string           `json:"batch"`
	Study           refs.Study       `json:"study"`
	Window          Span             `json:"window"`
	Complete        bool             `json:"complete"`
	Items           []Entry          `json:"items"`
	Cost            Cost             `json:"cost"`
	Counterexamples []Counterexample `json:"counterexamples"`
	Alternatives    []string         `json:"alternatives"` // proposals that wait for the researcher
	Interruptions   []Interval       `json:"interruptions"`
	Stops           []Stop           `json:"stops"`
}

// Reconcile lists every item that was ordered, whatever happened to it.
func Reconcile(p Plan, results map[string]Result, interruptions []Interval, stops []Stop) Reconciliation {
	out := Reconciliation{
		Batch: p.Batch(), Study: p.Study, Window: p.Window, Complete: true, Items: []Entry{}, Counterexamples: []Counterexample{},
		Alternatives: []string{}, Interruptions: []Interval{}, Stops: []Stop{},
	}
	for _, i := range p.Items {
		r := p.result(i, results)
		if r.Status == unreadable {
			out.Complete = false
			out.Items = append(out.Items, Entry{i, unreadable, nil})
			continue
		}
		out.Items = append(out.Items, Entry{i, section[r.Status], &r})
		for _, x := range [][2]*int64{{&out.Cost.Settled, &r.Cost.Settled}, {&out.Cost.Unknown, &r.Cost.Unknown}, {&out.Cost.Committed, &r.Cost.Committed}} {
			if sum, ok := plus(*x[0], *x[1]); ok {
				*x[0] = sum
			} else {
				out.Complete = false
			}
		}
		for _, c := range r.Hits {
			out.Counterexamples = append(out.Counterexamples, Counterexample{i.ID, c})
		}
		out.Alternatives = append(out.Alternatives, r.Prepared...)
	}
	for _, v := range interruptions {
		if v.meets(p.Window.Start, p.Window.End) {
			out.Interruptions = append(out.Interruptions, v)
		}
	}
	for _, x := range stops {
		if x.Batch == p.Batch() && x.Scope != "place" {
			out.Stops = append(out.Stops, x)
		}
	}
	return out
}

var section = map[string]string{
	"evidence": "delivered", "no_hit": "delivered", "insufficient": "delivered",
	"failed": "fault", "offline": "fault", "running": "running", "stopped": "stopped", "blocked": "blocked",
	"queued": "not_run", "not_started": "not_run", "not_scheduled": "not_run",
}
