package night

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
)

// Observation is one look at the computer. Volumes maps the ones that are
// mounted to their paths, and Watched lists the ones that matter. Workspace is
// nil while it cannot be reached. Progress holds the last sign of life of each
// job that runs elsewhere. Yielding is the answer of Limit.
type Observation struct {
	Tick      clock.Tick
	Network   bool
	Volumes   map[string]string
	Watched   []string
	Workspace *Workspace
	Progress  map[string]time.Time
	Yielding  bool
}

// Event is a change on one of the tracks host, network, assistant and deadline.
// Wall is the time that the system showed. At is the time to act on and is zero
// when none could be derived.
type Event struct {
	Track  string    `json:"track"`
	Kind   string    `json:"kind"`
	Wall   time.Time `json:"wall"`
	At     time.Time `json:"at"`
	Target string    `json:"target"` // the volume, job or deadline concerned
	Path   string    `json:"path"`   // where a volume was found
	Was    string    `json:"was"`    // and where it had been
	MS     int64     `json:"ms"`     // length of a sleep, or size of a clock change
}

const (
	missed  = "missed_while_asleep"
	silence = 120 * time.Second
)

// Anchor is a time that must not pass unnoticed.
type Anchor struct {
	ID string
	At time.Time
}

// Anchors are the hard deadlines of a plan and the end of its window.
func Anchors(p Plan) []Anchor {
	var out []Anchor
	for _, d := range p.Deadlines {
		if d.Hard {
			out = append(out, Anchor{d.ID, d.At})
		}
	}
	return append(out, Anchor{"window.end", p.Window.End})
}

// Observe lists what changed since the events so far. before is the look before
// this one, or nil after a restart.
func Observe(events []Event, before *Observation, o Observation, anchors []Anchor) []Event {
	r := o.Tick.Reading
	w := watch{events: events, wall: r.Wall}
	if !r.Lost {
		w.at = r.At
	}
	w.sleeps(o.Tick, anchors)
	w.change("network", "offline", "online", "", !o.Network, Event{})
	for _, v := range slices.Sorted(slices.Values(o.Watched)) {
		path, mounted := o.Volumes[v]
		x := Event{Path: path}
		if mounted {
			if n := w.last("host", v, "volume_offline"); n != nil {
				x.Was = n.Was
			}
		} else if before != nil {
			x.Was = before.Volumes[v]
		}
		w.change("host", "volume_offline", "volume_online", v, !mounted, x)
	}
	w.change("host", "workspace_offline", "workspace_online", "", o.Workspace == nil, Event{})
	w.change("host", "yield", "yield_end", "", o.Yielding, Event{})
	if r.Lost {
		return w.found // how long a job was silent cannot be told
	}
	for _, job := range slices.Sorted(maps.Keys(o.Progress)) {
		quiet := r.At.Sub(o.Progress[job]) > silence
		w.change("assistant", "heartbeat_lost", "heartbeat_ok", job, quiet, Event{})
	}
	return w.found
}

type watch struct {
	events, found []Event
	wall, at      time.Time
}

func (w *watch) add(x Event) { w.found = append(w.found, x) }

func (w *watch) last(track, target string, kinds ...string) *Event {
	for n := range slices.Backward(w.events) {
		if x := &w.events[n]; x.Track == track && x.Target == target && slices.Contains(kinds, x.Kind) {
			return x
		}
	}
	return nil
}

// change records a switch between two states. Without an earlier event the good
// state counts as known. What was seen without a time is only a note, so with a
// time the state is compared with the last one that had one too.
func (w *watch) change(track, bad, good, target string, now bool, x Event) {
	seen := *w
	if !w.at.IsZero() {
		seen.events = slices.DeleteFunc(slices.Clone(w.events), func(y Event) bool { return y.At.IsZero() })
	}
	last := seen.last(track, target, bad, good)
	if was := last != nil && last.Kind == bad; was == now {
		return
	}
	x.Track, x.Kind, x.Target, x.Wall, x.At = track, good, target, w.wall, w.at
	if now {
		x.Kind = bad
	}
	w.add(x)
}

// sleeps records each sleep apart from a change of the clock, which can happen
// in the same span.
func (w *watch) sleeps(t clock.Tick, anchors []Anchor) {
	var late []Event
	for _, n := range t.Sleeps {
		var start, end time.Time
		if !w.at.IsZero() {
			end = w.at.Add(n.Wake.Sub(w.wall))
			start = end.Add(-time.Duration(n.MS) * time.Millisecond)
		}
		w.add(Event{Track: "host", Kind: "sleep", Wall: n.Sleep, At: start, MS: n.MS})
		w.add(Event{Track: "host", Kind: "wake", Wall: n.Wake, At: end, MS: n.MS})
		if !w.at.IsZero() {
			late = append(late, w.crossed(anchors, Interval{From: start, To: end})...)
		}
	}
	if t.Jumped {
		w.add(Event{Track: "host", Kind: "clock_jump", Wall: w.wall, At: w.at, MS: t.JumpMS})
	}
	w.found = append(w.found, late...)
}

func (w *watch) crossed(anchors []Anchor, v Interval) []Event {
	var out []Event
	for _, a := range anchors {
		if v.From.Before(a.At) && !a.At.After(v.To) {
			out = append(out, Event{Track: "deadline", Kind: missed, Wall: w.wall, At: w.at, Target: a.ID})
		}
	}
	return out
}

// Restarted lists the gaps in which the core did not run and the anchors that
// passed in them. now is the first reading after the start.
func Restarted(events []Event, gaps []Interval, anchors []Anchor, now clock.Reading) []Event {
	w := watch{events: events, wall: now.Wall}
	if !now.Lost {
		w.at = now.At
	}
	for _, v := range gaps {
		for _, x := range w.crossed(anchors, v) {
			if w.last("deadline", x.Target, missed) == nil && !slices.ContainsFunc(w.found, func(y Event) bool { return y.Target == x.Target }) {
				w.add(x)
			}
		}
	}
	return w.found
}

// Interruptions pairs the events that have a time into intervals. One whose end is
// unknown stays open, which stops more work and never less.
func Interruptions(events []Event) []Interval {
	pairs := map[string]string{
		"sleep": "wake", "offline": "online", "volume_offline": "volume_online",
		"workspace_offline": "workspace_online", "heartbeat_lost": "heartbeat_ok", "yield": "yield_end",
	}
	names := map[string]string{"sleep": "asleep", "offline": "network_offline"}
	out := []Interval{}
	for n, x := range events {
		end, begins := pairs[x.Kind]
		if !begins || x.At.IsZero() {
			continue
		}
		v := Interval{Reason: x.Kind, Target: x.Target, From: x.At}
		if names[x.Kind] != "" {
			v.Reason = names[x.Kind]
		}
		for _, y := range events[n+1:] {
			if y.Kind == end && y.Target == x.Target && !y.At.IsZero() {
				v.To = y.At
				break
			}
		}
		out = append(out, v)
	}
	return out
}

// CoreRun is one life of the core. Stop is nil when it did not end properly.
type CoreRun struct {
	Start         time.Time  `json:"start"`
	LastHeartbeat time.Time  `json:"last_heartbeat"`
	Stop          *time.Time `json:"stop"`
}

// Gaps returns the parts of the window, after the plan was confirmed and before
// now, in which no core ran.
func Gaps(window Span, confirmed time.Time, runs []CoreRun, now time.Time) ([]Interval, error) {
	at, end := window.Start, earlier(window.End, now)
	if confirmed.After(at) {
		at = confirmed
	}
	out := []Interval{}
	for _, r := range slices.SortedFunc(slices.Values(runs), func(a, b CoreRun) int { return a.Start.Compare(b.Start) }) {
		until := r.LastHeartbeat
		if r.Stop != nil {
			until = *r.Stop
		}
		if r.Start.IsZero() || r.LastHeartbeat.Before(r.Start) || until.Before(r.LastHeartbeat) {
			return nil, ErrState
		}
		if from := earlier(r.Start, end); from.After(at) {
			out = append(out, Interval{Reason: "core_down", From: at, To: from})
		}
		if until.After(at) {
			at = until
		}
	}
	if at.Before(end) {
		out = append(out, Interval{Reason: "core_down", From: at, To: end})
	}
	return out, nil
}

// Workspace is the identity of the workspace at one look.
type Workspace struct {
	Path       string `json:"path"`
	VolumeUUID string `json:"volume_uuid"`
	ID         string `json:"workspace_id"`
	Generation int    `json:"generation"`
}

// CanWrite reports whether a writer that opened the workspace as w may still
// write to it.
func (w Workspace) CanWrite(now Workspace) bool {
	return w.ID == now.ID && w.Generation == now.Generation
}

// Return is what to do when the workspace is there again. Apply lists the
// buffered records to add, each once.
type Return struct {
	Reopen     bool     `json:"reopen"`
	Generation int      `json:"generation"`
	Apply      []string `json:"apply"`
}

// Returned compares the workspace with what it was. Only the same one at the
// same place is opened again, under a new generation that shuts out everything
// that opened it before.
func Returned(before, now Workspace, buffered, applied []string) Return {
	r := Return{Generation: now.Generation, Apply: []string{}}
	if before.ID == "" || now != before {
		return r
	}
	r.Reopen, r.Generation = true, now.Generation+1
	for _, id := range buffered {
		if !slices.Contains(applied, id) && !slices.Contains(r.Apply, id) {
			r.Apply = append(r.Apply, id)
		}
	}
	return r
}

// Reply is an answer that arrived after its job was given up. It is evidence for
// the researcher and changes neither the job nor its state.
type Reply struct {
	Status    string    `json:"status"`
	Job       string    `json:"job"`
	RequestID string    `json:"request_id"`
	Wall      time.Time `json:"wall"`
	At        time.Time `json:"at"`
	SHA256    string    `json:"sha256"`
}

var ErrReply = errors.New("同一请求编号收到了内容不同的回应")

// Late records an answer once for each request id of the supplier.
func Late(known []Reply, job, request string, body []byte, r clock.Reading) (Reply, bool, error) {
	x := Reply{"late", job, request, r.Wall, time.Time{}, fmt.Sprintf("%x", sha256.Sum256(body))}
	if !r.Lost {
		x.At = r.At
	}
	for _, y := range known {
		if y.RequestID != request {
			continue
		}
		if y.SHA256 != x.SHA256 || y.Job != job {
			return y, false, ErrReply
		}
		return y, false, nil
	}
	return x, true, nil
}

// Pauses returns the reasons for which a job has to pause. It adds and removes
// only those that follow from the computer, so a pause by the researcher stays.
// recovering is true from a wake until the job and its input were checked again.
func Pauses(held []string, n Needs, h Host, yielding, recovering bool) []string {
	out := slices.DeleteFunc(slices.Clone(held), func(x string) bool {
		return slices.Contains([]string{"yield", "sleep", "offline", "volume"}, x)
	})
	for reason, on := range map[string]bool{
		"yield": yielding, "sleep": recovering, "offline": n.Network && !h.Network,
		"volume": !all(n.Volumes, func(v string) bool { return slices.Contains(h.Volumes, v) }),
	} {
		if on {
			out = append(out, reason)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Period says when a budget starts anew: never, or each day at a local time.
type Period struct {
	Reset string `json:"reset"`
	At    string `json:"at"`
	TZ    string `json:"tz"`
}

// Of names the period that a time belongs to.
func (p Period) Of(t time.Time) (string, error) {
	z, e := location(p.TZ)
	if e != nil || !clockTime.MatchString(p.At) || t.IsZero() {
		return "", refuse("额度周期的时刻或时区不对")
	}
	switch p.Reset {
	case "none":
		return "total", nil
	case "daily":
		// Each date has one reset, so the last one before t names the period.
		date := next(dateOf(t.In(z)), 1)
		for clockAt(date, p.At, z).After(t) {
			date = next(date, -1)
		}
		return date.Format(time.DateOnly), nil
	}
	return "", refuse("额度周期只能是 none 或 daily")
}

// Charge is a cost at the time it was reserved. State is settled, committed,
// reserved or unknown.
type Charge struct {
	At     time.Time
	Micros int64
	State  string
}

// Use adds up charges by period and state. What is not settled stays in the
// period in which it was reserved.
func (p Period) Use(charges []Charge) (map[string]map[string]int64, error) {
	out := map[string]map[string]int64{}
	for _, c := range charges {
		id, e := p.Of(c.At)
		if e != nil {
			return nil, e
		}
		if !slices.Contains([]string{"settled", "committed", "reserved", "unknown"}, c.State) || !between(c.Micros, 0, mostMicros) {
			return nil, ErrState
		}
		if out[id] == nil {
			out[id] = map[string]int64{}
		}
		sum, ok := plus(out[id][c.State], c.Micros)
		if !ok {
			return nil, ErrState
		}
		out[id][c.State] = sum
	}
	return out, nil
}
