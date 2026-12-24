package night

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
)

// turn is one answer of the synthetic model.
type turn struct {
	Response struct {
		ToolCalls []struct {
			ID        string
			Name      string
			Arguments json.RawMessage
		} `json:"tool_calls"`
	}
}

type control struct {
	Until     time.Time
	Volume    string `json:"volume_uuid"`
	ToolError string `json:"tool_error"`
	Found     string
}

// rehearsal plays one recorded night. It starts what Next says, and every item
// keeps its place until its time limit, as in the script.
type rehearsal struct {
	t        *testing.T
	name     string
	p        Plan
	ev       Evidence
	controls map[string]control
	gaps     []Interval
	work     map[string]Activity
	finish   map[string]time.Time
	order    []string
	now      time.Time
	force    []Stop
	stops    []Stop
	last     Decision
}

func rehearse(t *testing.T, name string, gaps []Interval) *rehearsal {
	t.Helper()
	r := &rehearsal{t: t, name: name, p: planOf(t, name), ev: outputs(t), gaps: gaps, work: map[string]Activity{}, finish: map[string]time.Time{}}
	r.controls = script[struct{ Actions map[string]control }](t, "drivers/"+name).Actions
	r.now = r.p.Window.Start
	for _, i := range r.p.Items {
		r.work[i.ID] = Activity{}
	}
	return r
}

func (r *rehearsal) results() map[string]Result {
	r.t.Helper()
	out, e := Assess(r.p, r.work, r.ev, Scene{Phase: "active", Now: r.now, Interruptions: r.gaps, Stops: r.stops, Force: r.force})
	if e != nil {
		r.t.Fatal(e)
	}
	return out
}

func (r *rehearsal) next(results map[string]Result) Decision {
	r.t.Helper()
	needs := map[string]Needs{}
	for id := range r.work {
		needs[id] = Needs{Network: true}
	}
	d, e := Next(r.p, State{
		Phase: "active", Clock: clock.Reading{At: r.now, Wall: r.now, Trusted: true}, Results: results, Estimates: Estimates(r.p, nil),
		Host: Host{Workspace: true, Network: true, Limit: r.p.Concurrency.Max}, Needs: needs, Force: r.force,
	})
	if e != nil {
		r.t.Fatal(e)
	}
	if len(d.Items) != len(r.p.Items) || slices.ContainsFunc(d.Items, func(c Choice) bool { return c.Do == "" }) {
		r.t.Fatalf("an item without a decision: %+v", d)
	}
	r.force, r.stops = d.Force, append(r.stops, d.Record...)
	return d
}

func (r *rehearsal) play() {
	r.t.Helper()
	for {
		r.last = r.next(r.results())
		for _, id := range r.last.Dispatch {
			r.order = append(r.order, id)
			r.act(id)
		}
		if len(r.last.Dispatch) > 0 {
			continue
		}
		later := time.Time{}
		for _, at := range r.finish {
			if at.After(r.now) && (later.IsZero() || at.Before(later)) {
				later = at
			}
		}
		if later.IsZero() {
			return
		}
		r.now = later
		for id, at := range r.finish {
			if a := r.work[id]; !at.After(r.now) && a.Calls[0].Exec == "started" {
				a.Calls[0].Exec, a.Calls[0].Outcome, a.Calls[0].End = "exited", "succeeded", at
				if r.controls[id].ToolError != "" {
					a.Closed = true
				}
				r.work[id] = a
			}
		}
	}
}

// act runs the whole script of an item at once. The model turn that carries it
// stays under way until the time limit.
func (r *rehearsal) act(id string) {
	r.t.Helper()
	i, _ := r.p.item(id)
	c := r.controls[id]
	a := Activity{Start: r.now, Calls: []Call{{Job: id, Role: "model_turn", Exec: "started", Start: r.now}}}
	if c.Volume != "" {
		a.Calls[0].Needs.Volumes = []string{c.Volume}
		r.work[id], r.now = a, c.Until
		return
	}
	r.finish[id] = r.now.Add(time.Duration(i.Budget.MaxMinutes) * time.Minute)
	for _, t := range script[struct{ Turns []turn }](r.t, "model/"+r.name+"/"+id).Turns {
		x := t.Response.ToolCalls[0]
		var args struct {
			Unit *Unit
			As   string
		}
		call := Call{Job: x.ID, Role: "tool_call", Tool: x.Name, Exec: "exited", Outcome: "succeeded", Start: r.now, End: r.now}
		if e := json.Unmarshal(x.Arguments, &args); e != nil && x.Name != "report" {
			r.t.Fatal(e)
		}
		switch {
		case c.ToolError != "":
			call.Outcome, call.Error = "failed", c.ToolError
		case x.Name == "report":
			report, e := DecodeReport(x.Arguments)
			if e != nil {
				r.t.Fatal(e)
			}
			a.Report = &report
		case x.Name == "propose":
			call.Proposal = "$" + args.As
		default:
			call.Units = []Unit{*args.Unit}
			call.Response = hash("answer")
		}
		if a.Calls = append(a.Calls, call); call.Outcome == "failed" {
			break
		}
		a.Cost.Settled++
	}
	r.work[id] = a
}

// projection gives what happened in the form of the expected dispatch.
func (r *rehearsal) projection(results map[string]Result) object {
	start, finish, skipped := object{}, object{}, object{}
	done, flying, stopped := []string{}, []string{}, []string{}
	for _, i := range r.p.Items {
		x := results[i.ID]
		if !x.Dispatched() {
			skipped[i.ID] = x.reason()
			continue
		}
		start[i.ID], finish[i.ID] = minutes(r.p, x.Start), nil
		if x.ended() {
			finish[i.ID] = minutes(r.p, r.finish[i.ID])
		}
	}
	for _, id := range r.order {
		switch x := results[id]; {
		case x.ended():
			done = append(done, id)
		case x.active():
			flying = append(flying, id)
		default:
			stopped = append(stopped, id)
		}
	}
	l := Tally(r.p, results)
	return object{
		"order": r.order, "start": start, "finish": finish, "completed": done, "in_flight": flying, "stopped": stopped,
		"not_dispatched": skipped, "committed": l.Committed, "spent": l.Settled,
	}
}

func TestRecordedNights(t *testing.T) {
	volume := Interruptions(observe(t, "link"))
	for _, name := range []string{"t09", "v284", "claims", "failed", "thirty"} {
		t.Run(name, func(t *testing.T) {
			r := rehearse(t, name, volume)
			r.play()
			results := r.results()
			compare(t, r.projection(results), "dispatch", name)
			got := object{}
			for id, x := range results {
				got[id] = resultOf(r.p, x)
			}
			compare(t, got, "results", name)
			// The script of t09 looks at i3 again after its five minutes, when the
			// volume is still away. That records a stop and leaves it offline.
			want := map[string]string{"v284": "plan window_end [queued]", "t09": "item budget_exhausted []"}[name]
			var stops []string
			for _, x := range r.stops {
				stops = append(stops, fmt.Sprint(x.Scope, " ", x.Reason, " ", x.Pending))
			}
			if strings.Join(stops, ", ") != want {
				t.Fatalf("stops %+v", r.stops)
			}
		})
	}
}

func TestRecordedForecasts(t *testing.T) {
	want := answer(t, "schedule").(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(want)) {
		t.Run(name, func(t *testing.T) {
			if name == "cycle" {
				if _, e := DecodePlan(load(t, "plans/cycle.json")); !errors.Is(e, ErrCycle) {
					t.Fatalf("a cycle gives %v", e)
				}
				return
			}
			p := planOf(t, name)
			compare(t, forecastOf(p, forecast(t, p)), "schedule", name)
		})
	}
}

func TestRecordedConflict(t *testing.T) {
	a, b := planOf(t, "t09"), planOf(t, "alternative")
	c, e := Compare(a, b, Estimates(b, nil), Fresh(a), Ledger{}, a.Window.Start)
	if e != nil {
		t.Fatal(e)
	}
	event := script[struct {
		ID, Proposal string
		Choice       *string
	}](t, "conflict")
	incomplete := []string{}
	option := func(o Option) object {
		late := object{}
		for _, d := range o.Dues {
			for _, x := range d.Late {
				late[d.Deadline.ID] = int(d.By() / time.Minute)
				incomplete = append(incomplete, x.Item)
			}
		}
		return object{"order": o.Forecast.Order, "late": late, "finish": offsets(a, o.Forecast.Finish)}
	}
	list, e := ConflictNotices(a, c)
	if e != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, e)
	}
	choice, alternative := "A", "prepared"
	if event.Choice != nil && *event.Choice == "B" {
		choice, alternative = "B", "draft"
	}
	got := object{"A": option(c.A), "B": option(c.B), "common": c.Common, "choice": choice, "alternative": alternative, "proposal": event.Proposal}
	got["incomplete"], got["notification"] = incomplete, list[0].Kind
	compare(t, got, "conflict")
	if len(Broken(c.A.Dues))+len(Broken(c.B.Dues)) != 0 {
		t.Fatal("a hard deadline is broken")
	}

	// The researcher answered to the first version, and there is a second one.
	says := script[struct {
		Conflict struct {
			Ack struct{ Version int }
		}
	}](t, "notifications").Conflict
	second := list[0]
	second.Content = hash("other")
	n, changed := Post(&list[0], second)
	if !changed || n.Version != 2 {
		t.Fatalf("%+v", n)
	}
	if n, e = Ack(n, says.Ack.Version); e != nil {
		t.Fatal(e)
	}
	compare(t, object{"id": n.ID, "kind": n.Kind, "state": n.State}, "notifications", "conflict")
	if n, e = Ack(n, 2); e != nil || n.State != "delivered" {
		t.Fatalf("the latest version stays pending: %+v %v", n, e)
	}
}

func TestRecordedNotices(t *testing.T) {
	for _, name := range []string{"t09", "failed"} {
		r := rehearse(t, name, Interruptions(observe(t, "link")))
		r.play()
		got := object{}
		for id, x := range r.results() {
			found := r.controls[id].Found
			n, send, e := ResultNotice(r.p, x, found)
			if e != nil {
				t.Fatal(e)
			}
			got[id] = object{"id": n.ID, "kind": n.Kind, "state": n.State}
			if !send {
				got[id] = object{"kind": "suppressed", "found": found}
			}
		}
		compare(t, got, "notifications", name)
	}
}

func TestRecordedCarry(t *testing.T) {
	r := rehearse(t, "t09", Interruptions(observe(t, "link")))
	r.play()
	results := r.results()
	got := object{}
	for name, c := range script[map[string]struct {
		Item string
		Exec string `json:"prior_exec"`
	}](t, "carry") {
		p := planOf(t, name)
		jobs := map[string][]string{}
		for _, i := range r.p.Items {
			jobs[i.ID] = []string{"exited", c.Exec}
		}
		carried, e := Carry(r.p, results, jobs, p)
		if e != nil {
			t.Fatal(name, e)
		}
		work := map[string]Activity{}
		x, taken := carried[c.Item]
		if work[c.Item] = (Activity{}); taken {
			work[c.Item] = Activity{Carried: &x}
		}
		now := p.Window.Start
		after, e := Assess(p, work, outputs(t), Scene{Phase: "active", Now: now})
		if e != nil {
			t.Fatal(name, e)
		}
		d, e := Next(p, State{
			Phase: "active", Clock: clock.Reading{At: now, Trusted: true}, Results: after, Estimates: Estimates(p, nil),
			Host: Host{Workspace: true, Limit: 1}, Needs: map[string]Needs{c.Item: {}},
		})
		if e != nil {
			t.Fatal(name, e)
		}
		row := object{"inherited": x.From != "", "continue": slices.Contains(d.Dispatch, c.Item), "carried_from": nil}
		if x.From != "" {
			row["carried_from"] = x.From
		}
		switch one := after[c.Item]; {
		case one.ended():
			row["reason"] = "exit_met"
		case x.Blocked != "":
			row["reason"] = one.reason()
		case !taken:
			row["reason"] = "changed"
		default:
			row["reason"] = "exit_unmet"
		}
		got[name] = row
	}
	compare(t, got, "carry")
}

func TestRecordedIsolation(t *testing.T) {
	type trial struct {
		Work
		Grant string
	}
	p := planOf(t, "t09")
	g := script[struct {
		Ordinary struct {
			ID, Action string
			Object     Scope
			Executor   string    `json:"executor_fingerprint"`
			Expires    time.Time `json:"expires_at"`
		}
		Confirmed Binding
		Level     string `json:"policy_level"`
		Trials    map[string]trial
	}](t, "grants")
	night := slices.DeleteFunc(Grants(p, map[string]string{"model-a": g.Level}), func(x Grant) bool { return x.Night.Item != g.Confirmed.Item })
	o := g.Ordinary
	ordinary := []Grant{{ID: o.ID, Action: o.Action, Units: o.Object.Units, Executor: o.Executor, Expires: o.Expires, Devices: p.Devices, Egress: g.Level}}
	actions := []string{}
	for _, x := range night {
		actions = append(actions, x.Action)
	}
	failed, other := object{}, object{}
	got := object{"actions": actions, "pending": 0, "failed_conditions": failed, "other_side": other}
	for name, x := range g.Trials {
		mine, theirs := night, ordinary
		if x.Grant == "ordinary" {
			mine, theirs = ordinary, night
		}
		refused := Refusals(p, mine, x.Work)
		failed[name], other[name] = refused, Refusals(p, theirs, x.Work)
		if got[name] = "allowed"; len(refused) > 0 {
			got[name] = "night_forbidden"
		}
	}
	compare(t, got, "isolation")
}
