package night

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/clock"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/hostprobe"
)

type probe struct {
	Samples []struct {
		Wall      time.Time
		Mono      int64                            `json:"mono_ms"`
		Boot      string                           `json:"boot_session"`
		Sleep     *struct{ Sleep, Wake time.Time } `json:"sleep_wake"`
		Network   bool
		Idle      int64 `json:"idle_seconds"`
		Volumes   map[string]string
		Workspace *Workspace
	}
	Volume    string `json:"volume_uuid"`
	Progress  []time.Time
	Deadlines []struct {
		ID   string
		Hard bool
		At   time.Time
	}
	Pause struct {
		At          time.Time
		Reason, Job string
	}
	Request struct {
		ID  string `json:"request_id"`
		Job string
	}
	Receipts []struct {
		Wall time.Time
		ID   string `json:"request_id"`
		Body string
		Boot string `json:"boot_session"`
		Mono int64  `json:"mono_ms"`
	}
	Concurrency Concurrency
	Window      Span
	Confirmed   time.Time `json:"confirmed_at"`
	Runs        []CoreRun `json:"core_runs"`
	Writer      Workspace
	Buffered    []string
	Periods     []Period
	Charges     []struct {
		At     time.Time
		Micros int64
		State  string `json:"cost_state"`
	}
}

// device shows the clock package one recorded sample at a time.
type device struct {
	hostprobe.Probe
	now hostprobe.Sample
}

func (d *device) Sample() (hostprobe.Sample, error) { return d.now, nil }

// ticks decides about the recorded samples with the real clock.
func ticks(t *testing.T, name string) (probe, []clock.Tick) {
	t.Helper()
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { root.Close() })
	for _, dir := range []string{"night", "jobs"} {
		if e = root.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	d := &device{}
	c, p := clock.Open(root, d), script[probe](t, "probe/"+name)
	var out []clock.Tick
	for _, s := range p.Samples {
		d.now = hostprobe.Sample{Wall: s.Wall, Mono: time.Duration(s.Mono) * time.Millisecond, BootSession: s.Boot}
		if s.Sleep != nil {
			d.now.Sleep = hostprobe.Sleep{Sleep: s.Sleep.Sleep, Wake: s.Sleep.Wake}
		}
		k, e := c.Tick()
		if e != nil {
			t.Fatal(name, e)
		}
		out = append(out, k)
	}
	return p, out
}

// follow goes through a recorded script and returns every event.
func follow(t *testing.T, name string) (probe, []clock.Tick, []Event) {
	t.Helper()
	p, list := ticks(t, name)
	var anchors []Anchor
	for _, d := range p.Deadlines {
		if d.Hard {
			anchors = append(anchors, Anchor{d.ID, d.At})
		}
	}
	var events []Event
	var before *Observation
	for n, k := range list {
		s := p.Samples[n]
		o := Observation{Tick: k, Network: s.Network, Volumes: map[string]string{}, Workspace: s.Workspace, Progress: map[string]time.Time{}}
		if p.Volume != "" {
			o.Watched = []string{p.Volume}
		}
		for path, id := range s.Volumes {
			o.Volumes[id] = path
		}
		for _, x := range p.Progress {
			if !x.After(k.Reading.At) {
				o.Progress["$remote"] = x
			}
		}
		events = append(events, Observe(events, before, o, anchors)...)
		before = &o
	}
	return p, list, events
}

func observe(t *testing.T, name string) []Event {
	t.Helper()
	_, _, events := follow(t, name)
	return events
}

func TestRecordedSleep(t *testing.T) {
	p, list, events := follow(t, "sleep")
	got := object{"events": [][]string{}, "missed": []string{}, "late": []object{}}
	rows := [][]string{}
	for _, x := range events {
		rows = append(rows, []string{x.Track, x.Kind, stamp(x.Wall), stamp(x.At)})
		switch x.Kind {
		case "wake":
			got["sleep_minutes"] = x.MS / 60000
		case "clock_jump":
			got["offset_ms"] = x.MS
		case missed:
			got["missed"] = append(got["missed"].([]string), x.Target)
		}
	}
	got["events"] = rows
	var held []string
	var replies []Reply
	late := []object{}
	for n, k := range list {
		if s := p.Samples[n]; s.Wall.Equal(p.Pause.At) {
			held = append(held, p.Pause.Reason)
		}
		// Each wake pauses the job until it was checked again.
		held = Pauses(held, Needs{}, Host{}, false, len(k.Sleeps) > 0)
		if len(k.Sleeps) > 0 && !slices.Equal(held, []string{"researcher", "sleep"}) {
			t.Fatalf("paused for %v", held)
		}
		for _, r := range p.Receipts {
			if r.Mono != p.Samples[n].Mono || r.Boot != p.Samples[n].Boot {
				continue
			}
			x, added, e := Late(replies, p.Request.Job, r.ID, []byte(r.Body), k.Reading)
			if e != nil {
				t.Fatal(e)
			}
			if added {
				replies = append(replies, x)
				late = append(late, object{"status": x.Status, "job": x.Job, "request_id": x.RequestID, "at": stamp(x.At), "sha256": x.SHA256})
			}
		}
	}
	last := list[len(list)-1].Reading
	got["late"], got["pause_reasons"], got["pause_at"] = late, Pauses(held, Needs{}, Host{}, false, false), stamp(p.Pause.At)
	plan := planOf(t, "t09")
	d, e := Next(plan, State{Phase: "active", Clock: last, Results: Fresh(plan), Estimates: Estimates(plan, nil), Host: Host{Workspace: true, Network: true, Limit: 1}, Needs: map[string]Needs{"i1": {}, "i2": {}, "i3": {}}})
	if e != nil {
		t.Fatal(e)
	}
	got["reboot_dispatch"] = len(d.Dispatch) > 0
	compare(t, got, "tracks", "sleep")
}

func TestRecordedNetworkAndVolume(t *testing.T) {
	_, _, events := follow(t, "link")
	rows, got := [][]string{}, object{"lost": false, "remount": nil}
	for _, x := range events {
		rows = append(rows, []string{x.Track, x.Kind, stamp(x.At)})
		got["lost"] = got["lost"].(bool) || x.Kind == "heartbeat_lost"
		if x.Kind == "volume_online" {
			if got["remount"] = "unchanged"; x.Path != x.Was {
				got["remount"] = "different_path"
			}
		}
	}
	got["events"] = rows
	for _, v := range Interruptions(events) {
		if v.Reason == "network_offline" {
			got["network_minutes"] = int(v.To.Sub(v.From) / time.Minute)
		}
	}
	compare(t, got, "tracks", "link")
}

func TestRecordedYield(t *testing.T) {
	p, list := ticks(t, "active")
	limits, yielding, since := []int{}, false, ""
	least := p.Concurrency.Max
	for n, k := range list {
		var limit int
		was := yielding
		limit, yielding = Limit(p.Concurrency, yielding, p.Samples[n].Idle)
		if yielding && !was {
			since = stamp(k.Reading.At)
		}
		limits, least = append(limits, limit), min(least, limit)
	}
	compare(t, object{"cap": least, "at": since, "limits": limits}, "tracks", "active")
}

func TestRecordedWorkspace(t *testing.T) {
	for _, name := range []string{"same", "moved"} {
		p := script[probe](t, "probe/"+name)
		before, now := *p.Samples[0].Workspace, *p.Samples[2].Workspace
		r := Returned(before, now, p.Buffered, nil)
		if !before.CanWrite(now) {
			t.Fatal("the writer was shut out too early")
		}
		now.Generation = r.Generation
		got := object{"reopen": r.Reopen, "generation": r.Generation, "applied": r.Apply, "old_writer": r.Reopen && before.CanWrite(now)}
		compare(t, got, "tracks", name)
		if again := Returned(before, *p.Samples[2].Workspace, p.Buffered, r.Apply); len(again.Apply) != 0 {
			t.Fatalf("applied twice: %+v", again)
		}
	}
}

func TestRecordedCoreRuns(t *testing.T) {
	plan := planOf(t, "t09")
	for _, name := range []string{"down", "night"} {
		p := script[probe](t, "probe/"+name)
		gaps, e := Gaps(p.Window, p.Confirmed, p.Runs, p.Window.End.Add(time.Hour))
		if e != nil {
			t.Fatal(e)
		}
		var total time.Duration
		rows := [][]string{}
		for _, v := range gaps {
			total += v.To.Sub(v.From)
			rows = append(rows, []string{stamp(v.From), stamp(v.To)})
		}
		compare(t, object{"minutes": int(total / time.Minute), "intervals": rows}, "tracks", name)
		if name == "night" {
			compare(t, unstarted(t, plan, gaps), "interruptions", "down")
		}
	}
	_, _, events := follow(t, "asleep")
	compare(t, unstarted(t, plan, Interruptions(events)), "interruptions", "sleep")
}

// unstarted is the state of an item that never ran that night.
func unstarted(t *testing.T, p Plan, gaps []Interval) object {
	t.Helper()
	r, e := assess(t, p, map[string]Activity{"i1": {}, "i2": {}, "i3": {}}, output{}, Scene{Phase: "active", Now: p.Window.End, Interruptions: gaps})
	if e != nil {
		t.Fatal(e)
	}
	return object{"status": r["i1"].Status, "reason": r["i1"].reason()}
}

func TestRecordedPeriods(t *testing.T) {
	p, list := ticks(t, "period")
	got, states := object{}, object{}
	for _, period := range p.Periods {
		var charges []Charge
		for _, c := range p.Charges {
			for n, s := range p.Samples {
				if s.Wall.Equal(c.At) {
					charges = append(charges, Charge{list[n].Reading.At, c.Micros, c.State})
				}
			}
		}
		use, e := period.Use(charges)
		if e != nil || len(charges) != len(p.Charges) {
			t.Fatal(e, len(charges))
		}
		totals := object{}
		for id, m := range use {
			var sum int64
			for _, v := range m {
				sum += v
			}
			totals[id] = sum
		}
		got[period.Reset], states[period.Reset] = totals, use
	}
	got["states"] = states
	compare(t, got, "tracks", "period")
}

func look(minute int, change func(*Observation)) Observation {
	o := Observation{
		Tick: clock.Tick{Reading: clock.Reading{At: after(minute), Wall: after(minute), Trusted: true}}, Network: true,
		Volumes: map[string]string{"disk": "/disk"}, Watched: []string{"disk"}, Workspace: &Workspace{}, Progress: map[string]time.Time{"job": after(minute)},
	}
	if change != nil {
		change(&o)
	}
	return o
}

func kinds(events []Event) string {
	var out []string
	for _, x := range events {
		out = append(out, strings.TrimSpace(x.Kind+" "+x.Target))
	}
	return strings.Join(out, ", ")
}

func TestChangesAreRecordedOnce(t *testing.T) {
	for name, x := range map[string]struct {
		change func(*Observation)
		want   string
	}{
		"nothing":         {nil, ""},
		"network":         {func(o *Observation) { o.Network = false }, "offline"},
		"volume":          {func(o *Observation) { o.Volumes = nil }, "volume_offline disk"},
		"workspace":       {func(o *Observation) { o.Workspace = nil }, "workspace_offline"},
		"yield":           {func(o *Observation) { o.Yielding = true }, "yield"},
		"silent supplier": {func(o *Observation) { o.Progress["job"] = o.Tick.Reading.At.Add(-121 * time.Second) }, "heartbeat_lost job"},
		"slow supplier":   {func(o *Observation) { o.Progress["job"] = o.Tick.Reading.At.Add(-120 * time.Second) }, ""},
	} {
		first := look(0, nil)
		events := Observe(nil, &first, look(1, x.change), nil)
		if got := kinds(events); got != x.want {
			t.Errorf("%s: %q", name, got)
		}
		if again := Observe(events, nil, look(2, x.change), nil); len(again) != 0 {
			t.Errorf("%s: recorded again: %s", name, kinds(again))
		}
		if x.want == "" {
			continue
		}
		open := Interruptions(events)
		if len(open) != 1 || !open[0].To.IsZero() || !open[0].From.Equal(after(1)) {
			t.Errorf("%s: %+v", name, open)
		}
		back := Observe(events, nil, look(3, nil), nil)
		if closed := Interruptions(append(events, back...)); len(back) != 1 || len(closed) != 1 || !closed[0].To.Equal(after(3)) {
			t.Errorf("%s: back with %s, %+v", name, kinds(back), closed)
		}
	}
	// Nothing can be dated after a restart with an untrusted clock.
	lost := look(5, func(o *Observation) { o.Network = false; o.Tick.Reading.Lost = true })
	if x := Observe(nil, nil, lost, nil); len(x) != 1 || !x[0].At.IsZero() || !x[0].Wall.Equal(after(5)) {
		t.Errorf("%+v", x)
	}
}

func TestSleepAloneIsNoClockChange(t *testing.T) {
	o := look(100, func(o *Observation) {
		o.Tick.Sleeps = []clock.Nap{{Sleep: after(10), Wake: after(100), MS: 90 * 60000}}
	})
	anchors := []Anchor{{"before", after(10)}, {"during", after(11)}, {"at the wake", after(100)}, {"after", after(101)}}
	events := Observe(nil, nil, o, anchors)
	if got := kinds(events); got != "sleep, wake, missed_while_asleep during, missed_while_asleep at the wake" {
		t.Errorf("%s", got)
	}
	if v := Interruptions(events); len(v) != 1 || v[0].Reason != "asleep" || !v[0].From.Equal(after(10)) || !v[0].To.Equal(after(100)) {
		t.Errorf("%+v", v)
	}
}

func TestDeadlinesPassWhileTheCoreIsDown(t *testing.T) {
	p := night(t, func(p *Plan) {
		p.Deadlines = []Deadline{{"h", "submission", true, after(30)}, {"s", "meeting", false, after(30)}}
	}, item("a"))
	runs := []CoreRun{{Start: after(-10), LastHeartbeat: after(20)}, {Start: after(600), LastHeartbeat: after(600)}}
	gaps, e := Gaps(p.Window, after(-60), runs, after(600))
	if e != nil {
		t.Fatal(e)
	}
	r := clock.Reading{At: after(600), Wall: after(600), Trusted: true}
	events := Restarted(nil, gaps, Anchors(p), r)
	if got := kinds(events); got != "missed_while_asleep h, missed_while_asleep window.end" {
		t.Errorf("%s", got)
	}
	if again := Restarted(events, gaps, Anchors(p), r); len(again) != 0 {
		t.Errorf("told again: %s", kinds(again))
	}
}

func TestCoreGaps(t *testing.T) {
	w := Span{start, after(540)}
	stop := after(200)
	early := after(5)
	for name, x := range map[string]struct {
		confirmed, now int
		runs           []CoreRun
		want           string
	}{
		"ran all night":        {-60, 600, []CoreRun{{after(-60), after(600), nil}}, ""},
		"no record at all":     {-60, 600, nil, "0-540"},
		"still running":        {-60, 100, []CoreRun{{after(-60), after(100), nil}}, ""},
		"confirmed late":       {30, 600, []CoreRun{{after(60), after(600), nil}}, "30-60"},
		"crashed":              {-60, 600, []CoreRun{{after(-60), after(90), nil}, {after(120), after(600), nil}}, "90-120"},
		"stopped":              {-60, 600, []CoreRun{{after(-60), after(190), &stop}, {after(220), after(600), nil}}, "200-220"},
		"out of order":         {-60, 600, []CoreRun{{after(120), after(600), nil}, {after(-60), after(90), nil}}, "90-120"},
		"one inside the other": {-60, 600, []CoreRun{{after(-60), after(600), nil}, {after(10), after(20), nil}}, ""},
	} {
		list, e := Gaps(w, after(x.confirmed), x.runs, after(x.now))
		if e != nil {
			t.Fatal(name, e)
		}
		var out []string
		for _, v := range list {
			out = append(out, fmt.Sprintf("%v-%v", v.From.Sub(start).Minutes(), v.To.Sub(start).Minutes()))
		}
		if got := strings.Join(out, ", "); got != x.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	for name, r := range map[string]CoreRun{
		"no start": {LastHeartbeat: after(1)}, "no heartbeat": {Start: after(1)}, "stopped before its heartbeat": {after(1), after(9), &early},
	} {
		if v, e := Gaps(w, start, []CoreRun{r}, after(600)); !errors.Is(e, ErrState) {
			t.Errorf("%s: %+v %v", name, v, e)
		}
	}
}

func TestPausesOfTheResearcherStay(t *testing.T) {
	both := Needs{Network: true, Volumes: []string{"disk"}}
	up := Host{Network: true, Volumes: []string{"disk"}}
	for name, x := range map[string]struct {
		held                 []string
		needs                Needs
		host                 Host
		yielding, recovering bool
		want                 string
	}{
		"all well":              {nil, both, up, false, false, ""},
		"everything at once":    {[]string{"researcher"}, both, Host{}, true, true, "offline researcher sleep volume yield"},
		"local work goes on":    {nil, Needs{}, Host{}, false, false, ""},
		"everything back":       {[]string{"offline", "researcher", "sleep", "volume", "yield"}, both, up, false, false, "researcher"},
		"only the volume needs": {nil, Needs{Volumes: []string{"disk"}}, Host{Volumes: []string{"other"}}, false, false, "volume"},
	} {
		if got := strings.Join(Pauses(x.held, x.needs, x.host, x.yielding, x.recovering), " "); got != x.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestWorkspaceMustBeTheSame(t *testing.T) {
	w := Workspace{"/work", "disk", "id", 3}
	if r := Returned(w, w, []string{"x", "y", "x"}, []string{"y"}); !r.Reopen || r.Generation != 4 || !slices.Equal(r.Apply, []string{"x"}) {
		t.Errorf("%+v", r)
	}
	for name, now := range map[string]Workspace{
		"path": {"/new", "disk", "id", 3}, "volume": {"/work", "x", "id", 3}, "id": {"/work", "disk", "x", 3}, "generation": {"/work", "disk", "id", 4}, "nothing": {},
	} {
		if r := Returned(w, now, []string{"x"}, nil); r.Reopen || len(r.Apply) != 0 || r.Generation != now.Generation {
			t.Errorf("another %s: %+v", name, r)
		}
	}
	if r := Returned(Workspace{}, Workspace{}, nil, nil); r.Reopen {
		t.Error("an unknown workspace is opened")
	}
}

func TestLateRepliesAreKeptOnce(t *testing.T) {
	r := clock.Reading{At: after(1), Wall: after(61)}
	x, added, e := Late(nil, "job", "req", []byte("a"), r)
	if e != nil || !added || !x.At.Equal(after(1)) || !x.Wall.Equal(after(61)) {
		t.Fatalf("%+v %v", x, e)
	}
	if y, added, e := Late([]Reply{x}, "job", "req", []byte("a"), clock.Reading{At: after(9)}); e != nil || added || y != x {
		t.Errorf("%+v %v", y, e)
	}
	if _, added, e := Late([]Reply{x}, "job", "req", []byte("b"), r); !errors.Is(e, ErrReply) || added {
		t.Errorf("other content: %v", e)
	}
	if _, added, e := Late([]Reply{x}, "other", "req", []byte("a"), r); !errors.Is(e, ErrReply) || added {
		t.Errorf("another job: %v", e)
	}
	r.Lost = true
	if y, _, e := Late(nil, "job", "req", nil, r); e != nil || !y.At.IsZero() {
		t.Errorf("a time that cannot be known: %+v %v", y, e)
	}
}

func TestPeriods(t *testing.T) {
	p := Period{"daily", "06:30", "Asia/Shanghai"}
	for when, want := range map[string]string{
		"2026-12-22T06:29:59+08:00": "2026-12-21", "2026-12-22T06:30:00+08:00": "2026-12-22", "2026-12-21T22:30:00Z": "2026-12-22", "2027-01-01T00:00:00+08:00": "2026-12-31",
	} {
		if got, e := p.Of(at(when)); e != nil || got != want {
			t.Errorf("%s belongs to %s, %v", when, got, e)
		}
	}
	for _, bad := range []Period{{"weekly", "00:00", "UTC"}, {"daily", "24:00", "UTC"}, {"daily", "00:00", "Local"}} {
		if got, e := bad.Of(start); e == nil {
			t.Errorf("%+v gives %s", bad, got)
		}
	}
	if _, e := p.Use([]Charge{{start, 1, "paid"}}); !errors.Is(e, ErrState) {
		t.Errorf("an unknown state of a cost: %v", e)
	}
}
