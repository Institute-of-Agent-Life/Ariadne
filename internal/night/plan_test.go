package night

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var start = at("2026-12-21T22:00:00Z")

func after(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }

func run(name string) Unit { return Unit{Kind: "run", Run: "run-" + name, RunSHA256: hash(name)} }

func pick(u Unit, id string) Unit {
	u.Selection = &Selection{id, hash(id)}
	return u
}

func estimate(name string) Field { return Field{"out/model.json", []string{"inference"}, name} }

// item is a cheap check of the base run without dependencies or a deadline.
func item(id string, change ...func(*Item)) Item {
	b := run("base")
	i := Item{
		ID: id, Kind: "counterexample", Goal: "合成", Scope: Scope{[]Unit{b}},
		Checks:    []Check{{"c1", estimate("estimate"), "sign_differs", Baseline{b.Run, b.RunSHA256, "out/model.json", []string{"inference"}, "estimate"}}},
		Precision: &Precision{estimate("se"), "at_most", "0.20"},
		Forbidden: []string{}, Budget: Limits{10, 5}, Exit: []Exit{{Kind: "tool_calls", Max: 60}}, DependsOn: []string{}, OnDependency: "block",
		Value: 1, Channel: "model-a", Executor: hash("executor"), Deferrable: true,
	}
	for _, f := range change {
		f(&i)
	}
	return i
}

func takes(minutes, micros int64) func(*Item) {
	return func(i *Item) { i.Budget = Limits{micros, minutes} }
}
func follows(ids ...string) func(*Item) { return func(i *Item) { i.DependsOn = ids } }
func due(id string) func(*Item)         { return func(i *Item) { i.DeliverBy = &id } }
func reserved(i *Item)                  { i.Reserve = true }
func onward(i *Item)                    { i.OnDependency = "continue" }

// night is a window of nine hours with one place.
func night(t *testing.T, change func(*Plan), items ...Item) Plan {
	t.Helper()
	p := Plan{
		Schema: Schema, ID: "np-0123456789abcdef", Version: 1, Study: study, Window: Span{start, after(540)}, Budget: Budget{1000, 0},
		Concurrency: Concurrency{1, 1}, Devices: []string{"local"}, Deadlines: []Deadline{}, Items: items, Risk: "medium",
		Slots: []Span{}, Hours: Hours{"09:00", "22:00", "UTC"}, Egress: Egress{"summary", "scope"},
	}
	if change != nil {
		change(&p)
	}
	b, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	q, e := DecodePlan(b)
	if e != nil {
		t.Fatal(e)
	}
	return q
}

// paths lists every member of a JSON value.
func paths(v any, at ...any) [][]any {
	var out [][]any
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			here := append(slices.Clone(at), k)
			out = append(append(out, here), paths(x, here...)...)
		}
	case []any:
		for n, x := range v {
			out = append(out, paths(x, append(slices.Clone(at), n)...)...)
		}
	}
	return out
}

// edit changes the member at path of a fresh copy.
func edit(t *testing.T, raw []byte, path []any, change func(m map[string]any, k string)) []byte {
	t.Helper()
	var v any
	if e := json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	x := v
	for _, k := range path[:len(path)-1] {
		if n, ok := k.(int); ok {
			x = x.([]any)[n]
		} else {
			x = x.(map[string]any)[k.(string)]
		}
	}
	change(x.(map[string]any), path[len(path)-1].(string))
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestPlanNeedsEveryMember(t *testing.T) {
	raw := load(t, "plans/t09.json")
	var v any
	if e := json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	optional := []string{"calendar", "deliver_by", "precision", "selection"}
	list := paths(v)
	if len(list) < 100 {
		t.Fatalf("only %d members", len(list))
	}
	for _, path := range list {
		_, e := DecodePlan(edit(t, raw, path, func(m map[string]any, k string) { delete(m, k) }))
		if !errors.Is(e, ErrPlan) {
			t.Errorf("without %v: %v", path, e)
		}
		_, e = DecodePlan(edit(t, raw, path, func(m map[string]any, k string) { m[k] = nil }))
		if null := slices.Contains(optional, path[len(path)-1].(string)); null != (e == nil) {
			t.Errorf("null in %v: %v", path, e)
		}
	}
	_, e := DecodePlan(edit(t, raw, []any{"extra"}, func(m map[string]any, k string) { m[k] = 1 }))
	if !errors.Is(e, ErrPlan) {
		t.Errorf("an unknown member: %v", e)
	}
	for _, x := range [][2]string{
		{`"version": 1`, `"version": 1, "version": 2`}, {`"version": 1`, `"version": 1.0`}, {`"version": 1`, `"version": true`},
		{`22:00:00Z`, `22:00:00.000Z`}, {`"2026-12-21T22:00:00Z"`, `"2026-12-21T22:00:00"`}, {`"kind": "tool_calls"`, `"kind": "tool_calls", "count": 0`},
		{`"kind": "run"`, `"kind": "run", "job": ""`},
	} {
		if s := string(raw); !strings.Contains(s, x[0]) {
			t.Errorf("%s is not in the plan", x[0])
		} else if _, e := DecodePlan([]byte(strings.Replace(s, x[0], x[1], 1))); !errors.Is(e, ErrPlan) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestPlanRefuses(t *testing.T) {
	submit := Deadline{"submit", "submission", true, after(20)}
	for name, change := range map[string]func(*Plan){
		"schema":                 func(p *Plan) { p.Schema = "ariadne.nightplan/v2" },
		"plan id":                func(p *Plan) { p.ID = "np-1" },
		"version zero":           func(p *Plan) { p.Version = 0 },
		"study":                  func(p *Plan) { p.Study.ID = "../x" },
		"window backwards":       func(p *Plan) { p.Window.End = p.Window.Start },
		"no place":               func(p *Plan) { p.Concurrency = Concurrency{0, 0} },
		"more when active":       func(p *Plan) { p.Concurrency.WhenActive = 2 },
		"reserve above all":      func(p *Plan) { p.Budget.ReservePermille = 1001 },
		"negative budget":        func(p *Plan) { p.Budget.MaxMicros = -1 },
		"overflowing budget":     func(p *Plan) { p.Budget.MaxMicros = 1 << 62 },
		"no device":              func(p *Plan) { p.Devices = []string{} },
		"risk":                   func(p *Plan) { p.Risk = "none" },
		"negative review":        func(p *Plan) { p.ReviewMinutes = -1 },
		"slot backwards":         func(p *Plan) { p.Slots = []Span{{after(2), after(1)}} },
		"egress full":            func(p *Plan) { p.Egress.Level = "full" },
		"egress of other data":   func(p *Plan) { p.Egress.Data = "all" },
		"hours backwards":        func(p *Plan) { p.Hours.End = "08:00" },
		"hours in no form":       func(p *Plan) { p.Hours.Start = "9:00" },
		"zone":                   func(p *Plan) { p.Hours.TZ = "Mars/Base" },
		"zone of this computer":  func(p *Plan) { p.Hours.TZ = "Local" },
		"zone without a name":    func(p *Plan) { p.Hours.TZ = "" },
		"deadline twice":         func(p *Plan) { p.Deadlines = []Deadline{submit, submit} },
		"kind of deadline":       func(p *Plan) { d := submit; d.Kind = "party"; p.Deadlines = []Deadline{d} },
		"no items":               func(p *Plan) { p.Items = []Item{} },
		"same id twice":          func(p *Plan) { p.Items = append(p.Items, p.Items[0]) },
		"kind":                   func(p *Plan) { p.Items[0].Kind = "run" },
		"blank goal":             func(p *Plan) { p.Items[0].Goal = " " },
		"unknown tool":           func(p *Plan) { p.Items[0].Forbidden = []string{"-propose"} },
		"no time":                func(p *Plan) { p.Items[0].Budget.MaxMinutes = 0 },
		"depends on itself":      func(p *Plan) { p.Items[0].DependsOn = []string{"a"} },
		"depends on nothing":     func(p *Plan) { p.Items[0].DependsOn = []string{"z"} },
		"depends twice":          func(p *Plan) { p.Items[0].DependsOn = []string{"b", "b"} },
		"on failure":             func(p *Plan) { p.Items[0].OnDependency = "" },
		"negative value":         func(p *Plan) { p.Items[0].Value = -1 },
		"executor":               func(p *Plan) { p.Items[0].Executor = "x" },
		"no exit":                func(p *Plan) { p.Items[0].Exit = []Exit{} },
		"exit without a limit":   func(p *Plan) { p.Items[0].Exit = []Exit{{Kind: "tool_calls"}} },
		"exit with both limits":  func(p *Plan) { p.Items[0].Exit = []Exit{{"verified_claims", 1, 1}} },
		"exit of another kind":   func(p *Plan) { p.Items[0].Exit = []Exit{{Kind: "tokens", Max: 1}} },
		"deadline unknown":       func(p *Plan) { p.Items[0].DeliverBy = &submit.ID },
		"deadline before window": func(p *Plan) { d := submit; d.At = start; p.Deadlines, p.Items[0].DeliverBy = []Deadline{d}, &d.ID },
		"no units":               func(p *Plan) { p.Items[0].Scope.Units = []Unit{} },
		"unit twice":             func(p *Plan) { p.Items[0].Scope.Units = []Unit{run("base"), run("base")} },
		"unit without digest":    func(p *Plan) { p.Items[0].Scope.Units[0].RunSHA256 = "" },
		"preview with a run":     func(p *Plan) { p.Items[0].Scope.Units[0].Kind = "preview" },
		"no checks":              func(p *Plan) { p.Items[0].Checks = []Check{} },
		"check twice":            func(p *Plan) { p.Items[0].Checks = append(p.Items[0].Checks, p.Items[0].Checks[0]) },
		"operator":               func(p *Plan) { p.Items[0].Checks[0].Op = "~" },
		"baseline elsewhere":     func(p *Plan) { p.Items[0].Checks[0].Baseline.Run = "run-other" },
		"path out of the run":    func(p *Plan) { p.Items[0].Checks[0].Field.Path = "out/../../x" },
		"threshold":              func(p *Plan) { p.Items[0].Precision.Threshold = "1e-3" },
		"direction":              func(p *Plan) { p.Items[0].Precision.Direction = "near" },
	} {
		p := night(t, nil, item("a"), item("b"))
		change(&p)
		b, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = DecodePlan(b); !errors.Is(e, ErrPlan) {
			t.Errorf("%s is accepted: %v", name, e)
		}
	}
}

func TestDigestCoversThePlan(t *testing.T) {
	raw := load(t, "plans/t09.json")
	p := planOf(t, "t09")
	first, e := p.Digest()
	if e != nil {
		t.Fatal(e)
	}
	q := p
	q.Study.Synthetic = false
	if d, _ := q.Digest(); d == first {
		t.Fatal("a real study has the digest of the synthetic one")
	}
	q, e = DecodePlan([]byte(strings.Replace(string(raw), `"forbidden": []`, `"forbidden": ["note"]`, 1)))
	if d, _ := q.Digest(); e != nil || d == first {
		t.Fatal("the digest does not cover the items", e)
	}
	again, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	if q, e = DecodePlan(again); e != nil {
		t.Fatal(e)
	}
	if d, _ := q.Digest(); d != first {
		t.Fatal("writing the plan again changes its digest")
	}
}

func TestGrantsStayInsideThePlan(t *testing.T) {
	p := night(t, func(p *Plan) { p.Egress.Level = "excerpt" },
		item("find"),
		item("check", func(i *Item) { i.Kind = "check" }),
		item("open", func(i *Item) { i.Kind, i.Forbidden = "explore", []string{"preview", "describe_unit", "request_run"} }))
	want := map[string]string{
		"find":  "background model_call night_note night_report read_excerpt read_summary",
		"check": "background model_call night_note night_report preview read_excerpt read_summary",
		"open":  "background model_call night_note night_report propose read_summary",
	}
	for channel, level := range map[string]string{"none": "none", "summary": "summary", "excerpt": "excerpt", "full": "excerpt"} {
		got := map[string]string{}
		for _, g := range Grants(p, map[string]string{"model-a": channel}) {
			got[g.Night.Item] = strings.TrimSpace(got[g.Night.Item] + " " + g.Action)
			if g.Egress != level || !g.StartsAt.Equal(p.Window.Start) || !g.Expires.Equal(p.Window.End) || (g.Limits != nil) != (g.Action == "model_call") {
				t.Errorf("channel at %s: %+v", channel, g)
			}
		}
		for id, actions := range want {
			if got[id] != actions {
				t.Errorf("%s may %s", id, got[id])
			}
		}
	}
	if g := Grants(p, nil); g[0].Egress != "none" {
		t.Errorf("a channel without a policy may send %s", g[0].Egress)
	}
}

// Whoever changes one grant changes neither the plan nor another grant.
func TestGrantsShareNothing(t *testing.T) {
	p := night(t, nil, item("a", func(i *Item) { i.Scope.Units = []Unit{pick(run("base"), "s1"), run("other")} }), item("b"))
	digest, e := p.Digest()
	if e != nil {
		t.Fatal(e)
	}
	policy := map[string]string{"model-a": "full"}
	grants, whole := Grants(p, policy), Grants(p, policy)
	third, n := run("third"), slices.IndexFunc(grants, func(g Grant) bool { return g.Action == "read_summary" })
	grants[n].Units[1], grants[n].Devices[0], grants[n].Units[0].Selection.SHA256 = third, "remote", hash("x")
	m := slices.IndexFunc(grants, func(g Grant) bool { return g.Limits != nil })
	grants[m].Limits.MaxMicros = 999
	if now, e := p.Digest(); e != nil || now != digest {
		t.Errorf("the plan changed: %v", e)
	}
	for k := range grants {
		if k != n && k != m && text(grants[k]) != text(whole[k]) {
			t.Errorf("%s changed: %s", grants[k].ID, text(grants[k]))
		}
	}
	mine := slices.DeleteFunc(slices.Clone(grants), func(g Grant) bool { return g.Night.Item != "a" })
	w := Work{&Binding{p.ID, 1, "a"}, "read_summary", "active", after(1), &third, "model-a", "remote", hash("executor"), "summary"}
	if got := strings.Join(Refusals(p, mine, w), " "); got != "device unit" {
		t.Errorf("refused for %q", got)
	}
}

func TestWorkNeedsItsOwnGrant(t *testing.T) {
	p := night(t, nil, item("a"), item("b"))
	of := func(id string) []Grant {
		return slices.DeleteFunc(Grants(p, map[string]string{"model-a": "full"}), func(g Grant) bool { return g.Night.Item != id })
	}
	u := run("base")
	w := Work{&Binding{p.ID, 1, "a"}, "read_summary", "active", after(1), &u, "model-a", "local", hash("executor"), "summary"}
	for name, x := range map[string]struct {
		change func(*Work)
		want   string
	}{
		"right":             {func(*Work) {}, ""},
		"nothing sent":      {func(w *Work) { w.Egress = "none" }, ""},
		"other item":        {func(w *Work) { w.Night.Item = "b" }, "item"},
		"other plan":        {func(w *Work) { w.Night.PlanID = "np-ffffffffffffffff" }, "plan_id"},
		"proposal":          {func(w *Work) { w.Action = "propose" }, "action"},
		"replaced version":  {func(w *Work) { w.State = "superseded" }, "state"},
		"channel":           {func(w *Work) { w.Channel = "model-b" }, "channel"},
		"executor":          {func(w *Work) { w.Executor = hash("x") }, "executor"},
		"device":            {func(w *Work) { w.Device = "other" }, "device"},
		"part of the run":   {func(w *Work) { v := pick(u, "s1"); w.Unit = &v }, "unit"},
		"unknown egress":    {func(w *Work) { w.Egress = "" }, "egress"},
		"before the window": {func(w *Work) { w.At = after(-1) }, "window"},
		"end of the window": {func(w *Work) { w.At = after(540) }, "window"},
	} {
		mine := w
		mark := *w.Night
		mine.Night = &mark
		x.change(&mine)
		if got := strings.Join(Refusals(p, of("a"), mine), " "); got != x.want {
			t.Errorf("%s: refused for %q, want %q", name, got, x.want)
		}
	}
	if got := Refusals(p, nil, w); len(got) == 0 {
		t.Error("work without any grant is allowed")
	}
}

func TestCarryKeepsEvidenceOnly(t *testing.T) {
	old := night(t, nil, item("a"), item("b"))
	done := Result{Batch: old.Batch(), Item: "a", Status: "evidence", Calls: 3, End: after(4), Reads: []Judgment{{Unit: run("base")}}}
	idle := Result{Batch: old.Batch(), Item: "b", Status: "stopped"}
	results := map[string]Result{"a": done, "b": idle}
	jobs := map[string][]string{"a": {"exited"}, "b": {"abandoned"}}
	next := old
	next.Version = 2
	got, e := Carry([]Past{{old, results, jobs}}, next)
	if e != nil || len(got) != 1 || got["a"].From != old.Batch() || got["a"].Calls != 3 || !got["a"].End.Equal(after(4)) || len(got["a"].Reads) != 1 {
		t.Fatalf("%+v %v", got, e)
	}
	for name, change := range map[string]func(*Item){
		"kind": func(i *Item) { i.Kind = "check" }, "scope": func(i *Item) { i.Scope.Units = append(i.Scope.Units, run("other")) },
		"checks": func(i *Item) { i.Checks[0].Op = "<" }, "precision": func(i *Item) { i.Precision = nil }, "goal": func(i *Item) { i.Goal = "x" },
		"forbidden": func(i *Item) { i.Forbidden = []string{"note"} }, "executor": func(i *Item) { i.Executor = hash("x") }, "channel": func(i *Item) { i.Channel = "b" },
	} {
		p := night(t, func(p *Plan) { p.Version = 2 }, item("a", change), item("b"))
		if got, e = Carry([]Past{{old, results, jobs}}, p); e != nil || len(got) != 0 {
			t.Errorf("another %s is carried: %+v %v", name, got, e)
		}
	}
	for state, want := range map[string]string{"unverified": "prior_unverified", "started": "prior_running", "registered": "prior_running"} {
		if got, e = Carry([]Past{{old, results, map[string][]string{"a": {"exited", state}, "b": {}}}}, next); e != nil || got["a"].Blocked != want || got["a"].Reads != nil {
			t.Errorf("%s: %+v %v", state, got, e)
		}
	}
	real := next
	real.Study.Synthetic = false
	for name, f := range map[string]func() (map[string]Carried, error){
		"the real study of that name": func() (map[string]Carried, error) { return Carry([]Past{{old, results, jobs}}, real) },
		"an older version":            func() (map[string]Carried, error) { return Carry([]Past{{next, results, jobs}}, old) },
		"the same version":            func() (map[string]Carried, error) { return Carry([]Past{{old, results, jobs}}, old) },
		"a lost result": func() (map[string]Carried, error) {
			return Carry([]Past{{old, map[string]Result{"b": idle}, jobs}}, next)
		},
		"lost jobs": func() (map[string]Carried, error) {
			return Carry([]Past{{old, results, map[string][]string{"a": {}}}}, next)
		},
		"an unknown state": func() (map[string]Carried, error) {
			return Carry([]Past{{old, results, map[string][]string{"a": {"gone"}, "b": {}}}}, next)
		},
	} {
		if got, e := f(); !errors.Is(e, ErrState) {
			t.Errorf("%s: %+v %v", name, got, e)
		}
	}
}
