package night

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestGrantWorkAndPlanNameTheSame(t *testing.T) {
	wide := night(t, func(p *Plan) { p.Version = 1 }, item("a", both))
	p := night(t, func(p *Plan) { p.Version = 2 }, item("a"))
	other := p
	other.ID = "np-ffffffffffffffff"
	grants := func(p Plan) []Grant { return Grants(p, map[string]string{"model-a": "full"}) }
	base, x := run("base"), run("other")
	w := Work{&Binding{p.ID, 2, "a"}, "read_summary", "active", after(1), &base, "model-a", "local", hash("executor"), "summary"}
	bare := func(action string) Work { v := w; v.Unit, v.Action = nil, action; return v }
	beyond := w
	beyond.Unit = &x
	widened := grants(p)
	for n := range widened {
		widened[n].Units = append(slices.Clone(widened[n].Units), x)
	}
	for name, c := range map[string]struct {
		grants []Grant
		work   Work
		want   string
	}{
		"right":                       {grants(p), w, ""},
		"grant of the version before": {grants(wide), w, "version"},
		"and what only that allowed":  {grants(wide), beyond, "version unit"},
		"grant of another plan":       {grants(other), w, "plan_id"},
		"more than the plan has":      {widened, beyond, "unit"},
		"reads a summary of nothing":  {grants(p), bare("read_summary"), "unit"},
		"reads an excerpt of nothing": {grants(p), bare("read_excerpt"), "unit"},
		"a note reads nothing":        {grants(p), bare("night_note"), ""},
	} {
		if got := strings.Join(Refusals(p, c.grants, c.work), " "); got != c.want {
			t.Errorf("%s: refused for %q, want %q", name, got, c.want)
		}
	}
}

// unreachable gives the fields, but not the files, of some runs.
type unreachable struct {
	output
	run  string
	path string // all when empty
	err  error
}

func (u unreachable) File(x Unit, path string) (string, error) {
	if x.Run == u.run && (u.path == "" || u.path == path) {
		return "", u.err
	}
	return u.output.File(x, path)
}

func TestFieldsNeedTheirFile(t *testing.T) {
	a := Activity{Start: start, Calls: []Call{call("contrast", run("base"), run("other"))}, Report: says("no_hit")}
	single := Activity{Start: start, Calls: []Call{call("describe_run", run("base"))}, Report: says("no_hit")}
	for name, x := range map[string]struct {
		i    Item
		a    Activity
		ev   Evidence
		want string
	}{
		"file away":              {item("a"), single, unreachable{facts(nil), "run-base", "", ErrAway}, "offline evidence_offline"},
		"one of two away":        {item("a", both), a, unreachable{facts(nil), "run-other", "", ErrAway}, "offline evidence_offline"},
		"file broken":            {item("a"), single, unreachable{facts(nil), "run-base", "", io.ErrUnexpectedEOF}, "insufficient undecidable"},
		"no digest":              {item("a"), single, files{hash: "x"}, "insufficient undecidable"},
		"hit in a broken file":   {item("a", both), a, unreachable{facts(nil), "run-other", "", io.ErrUnexpectedEOF}, "insufficient undecidable"},
		"compared with a broken": {item("a", both), a, unreachable{facts(nil), "run-base", "", io.ErrUnexpectedEOF}, "insufficient undecidable"},
		"another file broken":    {item("a", both, func(i *Item) { i.Precision.Field.Path = "out/ci.csv" }), a, unreachable{facts(nil), "run-other", "out/ci.csv", io.ErrUnexpectedEOF}, "insufficient undecidable"},
		"everything there":       {item("a", both), a, facts(nil), "evidence"},
	} {
		r := one(t, x.i, x.a, x.ev, Scene{})
		if got := strings.Join(append([]string{r.Status}, r.Reasons...), " "); got != x.want {
			t.Errorf("%s: %s, want %s", name, got, x.want)
		}
	}
	p := night(t, nil, item("a"))
	if e := Ground(p, unreachable{facts(nil), "run-base", "", ErrAway}); !errors.Is(e, ErrAway) {
		t.Errorf("a plan is wrong because a volume is away: %v", e)
	}
}

// While the evidence is out of reach nobody can tell whether the item is done.
func TestNothingNewWhileEvidenceIsOutOfReach(t *testing.T) {
	hit := func(i *Item) { both(i); i.Exit = []Exit{{Kind: "verified_claims", Count: 1}} }
	p := night(t, nil, item("a", hit), item("b", follows("a")))
	for name, a := range map[string]Activity{
		"carried":    {Carried: &Carried{Item: "a", From: "np-0123456789abcdef@0", Reads: []Unit{run("other")}, Calls: 1}},
		"dispatched": {Start: start, Calls: []Call{call("describe_run", run("other"))}},
	} {
		for how, ev := range map[string]Evidence{"field": away{facts(nil)}, "file": unreachable{facts(nil), "run-other", "", ErrAway}} {
			r := begin(p, map[string]Activity{"a": a})
			r.ev = ev
			if results, d, got := r.at(t, after(1)); got != "a wait evidence_offline, b wait dependency_pending" && got != "a wait evidence_offline, b stop dependency_pending" || len(d.Dispatch) != 0 {
				t.Errorf("%s, %s: %s, %s", name, how, got, results["a"].Status)
			}
			r.ev = facts(nil)
			if _, _, got := r.at(t, after(2)); got != "a done evidence, b dispatch" {
				t.Errorf("%s, %s, back again: %s", name, how, got)
			}
		}
	}
}

func TestImpossibleOutcomesAreNoResults(t *testing.T) {
	p := night(t, nil, item("a"))
	for _, x := range []struct {
		exec, outcome string
		ok            bool
	}{
		{"exited", "succeeded", true}, {"exited", "failed", true}, {"exited", "stopped", true}, {"exited", "blocked", true}, {"abandoned", "abandoned", true},
		{"registered", "", true}, {"reserved", "", true}, {"intent", "", true}, {"started", "", true}, {"unverified", "", true},
		{"exited", "", false}, {"exited", "unknown", false}, {"exited", "abandoned", true}, {"abandoned", "", false}, {"abandoned", "succeeded", false},
		{"started", "succeeded", false}, {"unverified", "failed", true}, {"unverified", "unknown", false}, {"registered", "blocked", false},
	} {
		c := call("describe_run", run("base"))
		c.Exec, c.Outcome = x.exec, x.outcome
		results, e := assess(t, p, map[string]Activity{"a": {Start: start, Closed: true, Calls: []Call{c}, Cost: Cost{Settled: 1}}}, facts(nil), Scene{Phase: "active", Now: after(1)})
		if e != nil {
			t.Fatal(e)
		}
		if ok := results["a"].Status != unreadable; ok != x.ok {
			t.Errorf("%s with %q: %s", x.exec, x.outcome, results["a"].Status)
		}
		if l := Tally(p, results); !x.ok && (l.Committed != 10 || Reconcile(p, results, nil, nil).Complete) {
			t.Errorf("%s with %q counts as a complete record: %+v", x.exec, x.outcome, l)
		}
	}
	// What was refused or given up before it began has no beginning.
	for exec, outcome := range map[string]string{"exited": "blocked", "abandoned": "abandoned"} {
		if r := one(t, item("a"), Activity{Start: start, Calls: []Call{{Role: "tool_call", Tool: "note", Exec: exec, Outcome: outcome}}}, facts(nil), Scene{}); r.Status == unreadable {
			t.Errorf("%s: %s", exec, r.Status)
		}
	}
}

func TestAcceptedLimitsCanBeApplied(t *testing.T) {
	p := night(t, nil, item("a"))
	for threshold, ok := range map[string]bool{"0.20": true, "0": true, "-1.5": true, "00.20": false, "01": false, "-00": false, ".5": false, "1.": false, "1" + strings.Repeat("0", 30): false} {
		q := p
		q.Items = []Item{item("a")}
		q.Items[0].Precision.Threshold = threshold
		b, e := json.Marshal(q)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = DecodePlan(b); (e == nil) != ok {
			t.Errorf("threshold %s: %v", threshold, e)
		}
		if _, readable := parseNumber(threshold); e == nil && !readable {
			t.Errorf("threshold %s is accepted and cannot be read", threshold)
		}
	}
	for minutes, ok := range map[int64]bool{1: true, mostMinutes: true, mostMinutes + 1: false, 200_000_000: false} {
		q := p
		q.Items = []Item{item("a", func(i *Item) { i.Exit = []Exit{{Kind: "minutes", Max: minutes}} })}
		b, e := json.Marshal(q)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = DecodePlan(b); (e == nil) != ok {
			t.Errorf("%d minutes: %v", minutes, e)
		}
	}
}

func TestPlanLimitsAWiderGrant(t *testing.T) {
	p := night(t, nil, item("a", func(i *Item) { i.Kind = "check" }))
	policy := map[string]string{"model-a": "full", "model-b": "full"}
	base, x := run("base"), run("other")
	work := Work{&Binding{p.ID, 1, "a"}, "preview", "active", after(1), &base, "model-a", "local", hash("executor"), "summary"}
	for name, c := range map[string]struct {
		grant func(*Grant)
		work  func(*Work)
		want  string
	}{
		"as planned":           {func(*Grant) {}, func(*Work) {}, ""},
		"a preview of nothing": {func(*Grant) {}, func(w *Work) { w.Unit = nil }, "unit"},
		"another unit":         {func(g *Grant) { g.Units = []Unit{base, x} }, func(w *Work) { w.Unit = &x }, "unit"},
		"a formal run":         {func(g *Grant) { g.Action = "run_derived" }, func(w *Work) { w.Action = "run_derived" }, "action"},
		"a proposal":           {func(g *Grant) { g.Action = "propose" }, func(w *Work) { w.Action = "propose" }, "action"},
		"another channel":      {func(g *Grant) { g.Channel = "model-b" }, func(w *Work) { w.Channel = "model-b" }, "channel"},
		"any channel":          {func(g *Grant) { g.Channel = "" }, func(w *Work) { w.Channel = "model-b" }, "channel"},
		"another executor":     {func(g *Grant) { g.Executor = hash("x") }, func(w *Work) { w.Executor = hash("x") }, "executor"},
		"another device":       {func(g *Grant) { g.Devices = []string{"local", "remote"} }, func(w *Work) { w.Device = "remote" }, "device"},
		"more leaves":          {func(g *Grant) { g.Egress = "full" }, func(w *Work) { w.Egress = "excerpt" }, "egress"},
		"after the window":     {func(g *Grant) { g.Expires = after(600) }, func(w *Work) { w.At = after(540) }, "window"},
		"before the window":    {func(g *Grant) { g.StartsAt = after(-60) }, func(w *Work) { w.At = after(-1) }, "window"},
	} {
		grants, w := Grants(p, policy), work
		for n := range grants {
			if grants[n].Action == "preview" {
				c.grant(&grants[n])
			}
		}
		c.work(&w)
		if got := strings.Join(Refusals(p, grants, w), " "); got != c.want {
			t.Errorf("%s: refused for %q, want %q", name, got, c.want)
		}
	}
	// Only these read nothing.
	all := night(t, nil, item("a", func(i *Item) { i.Kind = "explore" }))
	for action, want := range map[string]string{
		"model_call": "", "background": "", "night_note": "", "night_report": "", "propose": "", "preview": "unit", "read_summary": "unit", "read_excerpt": "unit",
	} {
		w := work
		w.Action, w.Unit = action, nil
		if got := strings.Join(Refusals(all, Grants(all, policy), w), " "); got != want {
			t.Errorf("%s without a unit: %q, want %q", action, got, want)
		}
	}
	// The plan says nothing about work of the day.
	day := []Grant{{ID: "wide", Action: "preview", Expires: after(9000), Devices: []string{"remote"}, Executor: hash("x"), Egress: "full"}}
	if got := Refusals(p, day, Work{Action: "preview", State: "active", At: after(700), Channel: "model-b", Device: "remote", Executor: hash("x"), Egress: "excerpt"}); len(got) != 0 {
		t.Errorf("ordinary work: %v", got)
	}
}
