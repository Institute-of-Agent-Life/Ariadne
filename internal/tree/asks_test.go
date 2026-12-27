package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	papers "github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (v *View) asks(object string) []string {
	out := []string{}
	for _, x := range v.items {
		if x.Object.ID == object {
			out = append(out, x.Obligation)
		}
	}
	return out
}

// An authorization that was used up allows nothing more. What asks for another run
// needs another one, or one that allows several.
func TestAuthorizationUsedUp(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	d.run(t, p) // with an authorization for one run
	same(t, "nobody asks", d.see(t, t01).asks(p.ID), []string{})
	d.ask(t, jobs.Synthetic, "task-1", p)
	same(t, "used up", d.see(t, t01).asks(p.ID), []string{RunAuthorization, ToolGrant})
	d.authorize(t, p)
	same(t, "authorized again", d.see(t, t01).asks(p.ID), []string{ToolGrant})

	// One of two runs is left, but none can start as long as the other is damaged.
	d = setup(t)
	p = d.previewed(t, d.propose(t, every))
	a, e := d.Authorize("authorizer", "合成授权", []branch.Item{{Proposal: p.ID, Version: 1}}, 2)
	must(t, e)
	r, e := d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "one", RequestedBy: "authorizer"})
	must(t, e)
	d.ask(t, jobs.Synthetic, "task-1", p)
	same(t, "one is left", d.see(t, t01).asks(p.ID), []string{ToolGrant})
	mend := d.spoil(t, d.runs+"/"+r.Run+"/run.json")
	same(t, "its run is damaged", d.see(t, t01).asks(p.ID), []string{RunAuthorization, ToolGrant})
	mend()
	same(t, "mended", d.see(t, t01).asks(p.ID), []string{ToolGrant})
}

// binding is what a run registers before it takes a place of an authorization.
func (d *desk) binding(t *testing.T, p *branch.Proposal, authorization, request string) branch.Binding {
	t.Helper()
	a, e := d.Authorization(authorization)
	must(t, e)
	i := a.Items[0]
	return branch.Binding{RequestID: request, Authorization: authorization, Proposal: p.ID, ContentSHA256: i.ContentSHA256, BaseRun: p.Base.Run, BaseRunSHA256: i.BaseRunSHA256,
		Preview: baseline.PreviewBinding{Version: i.Version, SHA256: i.PreviewSHA256}}
}

// A run that was cut short right after it reserved its place leaves only its journal
// behind, and still nobody gets that place. What was missing is looked up each time.
func TestReservedPlaces(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	d.request(t, jobs.Synthetic, "task-1", "step", p, "run_derived")
	check := func(when string, want ...string) {
		t.Helper()
		v := d.see(t, t01)
		same(t, when, v.asks(p.ID), want)
		if len(v.Problems) != 0 {
			t.Errorf("%s: %+v", when, v.Problems)
		}
	}
	check("never authorized", RunAuthorization, ToolGrant)
	one := d.authorize(t, p)
	check("authorized since", ToolGrant)
	stage := func(authorization, request string, stages ...string) (back func()) {
		t.Helper()
		all := ""
		for _, at := range stages {
			raw, e := json.Marshal(struct {
				branch.Binding
				Stage string `json:"stage"`
			}{d.binding(t, p, authorization, request), at})
			must(t, e)
			all += string(raw) + "\n"
		}
		name := d.work + "/ledger/" + request + ".jsonl"
		must(t, os.MkdirAll(filepath.Dir(name), 0700))
		must(t, os.WriteFile(name, []byte(all), 0600))
		return func() { must(t, os.Remove(name)) }
	}
	back := stage(one, "cut", "registered")
	check("registered only", ToolGrant)
	back()
	back = stage(one, "cut", "registered", "reserved")
	check("the only place is reserved", RunAuthorization, ToolGrant)
	d.authorize(t, p)
	check("another authorization", ToolGrant)
	back()

	// Nobody can count what does not hold together, so nothing is settled by it.
	d = setup(t)
	p = d.previewed(t, d.propose(t, every))
	d.request(t, jobs.Synthetic, "task-1", "step", p, "run_derived")
	one = d.authorize(t, p)
	dir := d.work + "/authorizations/" + one + "/uses/0"
	must(t, os.MkdirAll(dir, 0700))
	must(t, os.WriteFile(dir+"/x.json", []byte("{}"), 0600))
	v := d.see(t, t01)
	if same(t, "not to be counted", v.asks(p.ID), []string{RunAuthorization, ToolGrant}); !v.tells("authorizations/" + one) {
		t.Errorf("%+v", v.Problems)
	}
	must(t, os.Remove(dir+"/x.json"))
	must(t, os.MkdirAll(d.work+"/jobs/conflicts", 0700))
	must(t, os.WriteFile(d.work+"/jobs/conflicts/"+jobs.ID("x")+".json", []byte("{}"), 0600))
	v = d.see(t, t01)
	if same(t, "no count at all", v.asks(p.ID), []string{RunAuthorization, ToolGrant}); !v.tells("authorizations") {
		t.Errorf("%+v", v.Problems)
	}
}

// Another task goes on with the step of one that was stopped. That it does not ask
// any more is no answer to the other one.
func TestHandedOver(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		used        bool
		first, last string
	}{{false, "old", "new"}, {true, "old", "new"}, {false, "new", "old"}} {
		used := c.used
		d := setup(t)
		p := d.previewed(t, d.propose(t, every))
		if used {
			d.run(t, p)
		}
		d.request(t, jobs.Synthetic, "old", "step", p, "authorization", "run_derived")
		first := d.see(t, t01).asks(p.ID)
		d.request(t, jobs.Synthetic, "new", "step", p, "authorization", "run_derived")
		g, to := given{}, item(t, d.see(t, t01), ToolGrant).Identity
		g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &to, Decision: true}}
		d.Tree.Sources = append(d.Tree.Sources, g)
		stop := func(task string) { must(t, os.WriteFile(d.work+"/"+jobs.TaskStopFile(task), []byte("{}"), 0600)) }
		stop(c.first)
		v := d.see(t, t01)
		same(t, "the other task still asks", v.asks(p.ID), first)
		if x := item(t, v, ToolGrant); len(x.AlsoFrom) != 1 || x.OriginUnknown {
			t.Errorf("its notice is lost: %+v", x)
		}
		stop(c.last)
		want := []string{RunAuthorization} // by the proposal itself, if nobody ever answered
		if used {
			want = []string{}
		}
		v = d.see(t, t01)
		if same(t, "nobody asks", v.asks(p.ID), want); slices.ContainsFunc(v.items, func(x Item) bool { return x.OriginUnknown }) {
			t.Errorf("a late notice is a new question: %+v", v.items)
		}
	}
}

// Whoever keeps a question at one price is asked again at another.
func TestPriceChanges(t *testing.T) {
	t.Parallel()
	d := setup(t)
	s := &jobs.Store{Root: d.Workspace(), Reserve: func(*jobs.Job) error { return jobs.ErrBudget }}
	x := jobs.SearchBinding{Library: "one", QuerySHA256: "q", FiltersSHA256: "f", Disciplines: []string{"d"}, Egress: "e", Price: 3}
	x.Study.ID, x.Study.Synthetic = t01.ID, jobs.Synthetic
	raw, e := json.Marshal(x)
	must(t, e)
	b := jobs.Binding{RequestID: "find", Kind: jobs.LibrarySearch, TaskID: "find", StepKey: "find", OriginStep: "find", Executor: strings.Repeat("1", 64), Args: raw, ArgumentsSHA256: fs.Hash(raw)}
	j, e := s.PrepareSearch(t.Context(), b, jobs.Task{ID: "find", Study: t01.ID, Synthetic: jobs.Synthetic, Branch: "base", Goal: "合成检索", Channel: "me", By: "me"})
	must(t, e)
	if j.Waiting != "budget_confirm" {
		t.Fatalf("%+v", j)
	}
	quote := func(n int64) Item {
		t.Helper()
		_, e := s.QuoteSearch(j.ID, func() (int64, error) { return n, nil })
		must(t, e)
		x := item(t, d.see(t, t01), BudgetConfirm)
		raw, e := json.Marshal(x)
		must(t, e)
		if !strings.Contains(string(raw), fmt.Sprintf(`"price":%d,`, n)) {
			t.Errorf("%d is not said: %s", n, raw)
		}
		return x
	}
	later := clock.Add(time.Hour)
	for _, kind := range []string{KeepAll, Later} {
		for _, n := range []int64{5, 1, 0} {
			old := quote(3)
			a := Action{RequestID: d.id("hold"), Kind: kind, Target: old.ID, SourceVersion: old.Version}
			if d.Tree.Now = func() time.Time { return clock }; kind == Later {
				a.Until = &later
			}
			_, e = d.Tree.Act(t01, refs.Researcher(), a)
			must(t, e)
			if again := quote(3); again.Remind || again.Version != old.Version {
				t.Errorf("the same price counts as a new one: %+v", again)
			}
			if now := quote(n); !now.Remind || now.Version == old.Version || now.ID != old.ID {
				t.Errorf("%s at 3, and nobody hears of %d: %+v", kind, n, now)
			}
			a.RequestID = d.id("hold")
			if _, e = d.Tree.Act(t01, refs.Researcher(), a); !errors.Is(e, ErrChanged) {
				t.Error("held at a price that is no more", e)
			}
		}
	}
	// Its own binding says for which study it searches.
	task := d.work + "/tasks/find/task.json"
	back := edit(t, task, func(m map[string]any) { m["synthetic"] = false })
	if v := d.see(t, t01); len(v.items) != 0 || !v.tells("jobs/"+j.ID) {
		t.Errorf("%+v %+v", v.items, v.Problems)
	}
	back()
}

// edit changes the members of a JSON file until it is put back.
func edit(t *testing.T, name string, change func(map[string]any)) (back func()) {
	t.Helper()
	raw, e := os.ReadFile(name)
	must(t, e)
	var m map[string]any
	must(t, json.Unmarshal(raw, &m))
	change(m)
	now, e := json.Marshal(m)
	must(t, e)
	must(t, os.WriteFile(name, now, 0600))
	return func() { must(t, os.WriteFile(name, raw, 0600)) }
}

// A run whose registration was contradicted holds its place until that is resolved.
func TestHeldRuns(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	one := d.authorize(t, p)
	d.ask(t, jobs.Synthetic, "task-1", p)
	hold := func(authorization string) string {
		t.Helper()
		request := d.id("held")
		b := d.binding(t, p, authorization, request)
		args, e := json.Marshal(b)
		must(t, e)
		raw, e := json.Marshal(jobs.Job{ID: jobs.ID(request), Schema: "ariadne.job/v1", Exec: "registered", Runs: "run-held",
			Binding: jobs.Binding{RequestID: request, Kind: "run", Proposal: b.Proposal, ContentSHA256: b.ContentSHA256, Executor: policy.Local(), Args: args}})
		must(t, e)
		must(t, os.MkdirAll(d.work+"/jobs/conflicts", 0700))
		name := d.work + "/jobs/conflicts/" + jobs.ID(request)
		must(t, os.WriteFile(name+".json", raw, 0600))
		return name
	}
	check := func(when string, want ...string) {
		t.Helper()
		v := d.see(t, t01)
		same(t, when, v.asks(p.ID), want)
		if len(v.Problems) != 0 {
			t.Errorf("%s: %+v", when, v.Problems)
		}
	}
	check("authorized", ToolGrant)
	held := hold(one)
	check("held", RunAuthorization, ToolGrant)
	two := d.authorize(t, p)
	check("another authorization", ToolGrant)
	must(t, os.WriteFile(held+".resolution.json", []byte(`{"outcome":"abandoned","reason":"合成","at":"2025-05-01T00:00:00Z"}`), 0600))
	last := hold(two)
	check("the first one is free again", ToolGrant)
	must(t, os.Remove(last+".json"))
	hold(one)
	check("the second one is", ToolGrant)
	hold(two)
	check("both are held", RunAuthorization, ToolGrant)
}

// A rejection that may have been withdrawn does not hide what the proposal waits
// for.
func TestDoubtfulRejection(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	no := d.reject(t, p)
	same(t, "rejected", d.see(t, t01).asks(p.ID), []string{})
	d.spoil(t, d.work+"/decisions/"+d.withdraw(t, no).ID+".json")
	same(t, "nobody knows", d.see(t, t01).asks(p.ID), []string{RunAuthorization})
}

// Only what waits for a decision ends when one refers to it. A decision can take
// anything as evidence.
func TestCitedAndStillWaiting(t *testing.T) {
	t.Parallel()
	g := given{Decisions: {}}
	input := Identity{ResearcherInput, on("job", "j1", 0), "step", "x"}
	g.part(Jobs).Duties = []Duty{{Identity: input, From: Origin{ID: "jobs/j1"}}}
	g[Decisions].Cited = []refs.Ref{input.Object}
	x := open(t, g)
	if v := view(t, x); len(v.items) != 1 {
		t.Errorf("a decision about something else answered it: %+v", v.items)
	}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &input, Decision: true}}
	if v := view(t, x); len(v.items) != 1 || v.items[0].OriginUnknown || len(v.items[0].AlsoFrom) != 1 {
		t.Errorf("%+v", v.items)
	}
}

// A notice can come after the answer. It still points to the question that was
// answered, and is no new one.
func TestLateNotice(t *testing.T) {
	t.Parallel()
	d := setup(t)
	s := &jobs.Store{Root: d.Workspace()}
	must(t, s.Task(jobs.Task{ID: "task", Study: t01.ID, Synthetic: jobs.Synthetic, Branch: "base", Goal: "合成目标", Channel: "assistant-a", By: "me"}))
	turn := func(step string) jobs.Binding {
		return jobs.Binding{RequestID: "turn-" + step, Kind: "model_turn", TaskID: "task", StepKey: step, OriginStep: step, Executor: strings.Repeat("1", 64)}
	}
	first := turn("one")
	first.ContextID, first.ContextSHA256 = "c", strings.Repeat("0", 64)
	do := func(j *jobs.Job) error {
		return errors.Join(s.Accept(j.ID, "synthetic"), s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
	}
	asking, e := s.ExecuteExternal(first, do)
	must(t, e)
	next := turn("two")
	_, e = s.AwaitResearcher(next, asking.ID, nil)
	must(t, e)
	asked := item(t, d.see(t, t01), ResearcherInput).Identity

	g := given{}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &asked, Decision: true}}
	d.Tree.Sources = append(d.Tree.Sources, g)
	if v := d.see(t, t01); len(v.items) != 1 || v.items[0].OriginUnknown {
		t.Errorf("%+v", v.items)
	}
	next.ContextID, next.ContextSHA256 = "c", strings.Repeat("2", 64)
	_, e = s.AwaitResearcher(next, asking.ID, do)
	must(t, e)
	if v := d.see(t, t01); len(v.items) != 0 {
		t.Errorf("an answered question came back: %+v", v.items)
	}
}

// Three sources speak of one question, and each of them knows something else.
func TestJoinedQuestion(t *testing.T) {
	t.Parallel()
	g := waiting()
	bare, words := g[Proposals].Duties[0].Identity, func(s string) *string { return &s }
	g[Proposals].Duties[0].Asked = Asked{Original: words("提案的原话"), Reason: words("提案的理由"), Evidence: []refs.Ref{on("preview", "p1", 1)}}
	g[Jobs].Duties[0].Asked = Asked{Reason: words("这一步的理由"), Evidence: []refs.Ref{on("job", "j1", 0)}}
	g[Night].Notices = append(g[Night].Notices, Notice{Origin: Origin{ID: "n2"}, RefersTo: &bare, Decision: true, Nodes: []Key{p1},
		Asked: Asked{Question: words("现在运行吗"), Delay: words("晚一天"), Options: []Option{{Label: "运行"}}, Evidence: []refs.Ref{on("plan", "night", 1)}}})
	x := open(t, g)
	run := func() Item {
		t.Helper()
		v := view(t, x)
		if len(v.items) != 2 {
			t.Fatalf("%+v", v.items)
		}
		return item(t, v, RunAuthorization)
	}
	one := run()
	raw, e := json.Marshal(one)
	must(t, e)
	for _, said := range []string{"提案的原话", "提案的理由", "这一步的理由", "现在运行吗", "晚一天", `"运行"`, `"preview"`, `"plan"`, "jobs/j1", "proposals/p1", "n2"} {
		if !strings.Contains(string(raw), said) {
			t.Errorf("lost %s: %s", said, raw)
		}
	}
	if one.OriginStep != "step" || len(one.Evidence) != 3 || len(one.AlsoFrom) != 2 || one.Question == nil || one.Original == nil || *one.Reason != "这一步的理由" {
		t.Errorf("%s", raw)
	}
	// The order in which the sources come makes no difference.
	slices.Reverse(g[Jobs].Duties)
	slices.Reverse(g[Night].Notices)
	same(t, "in another order", run(), one)

	act(t, x, Action{Kind: KeepAll, Target: one.ID, SourceVersion: one.Version})
	if run().Remind {
		t.Fatal("kept, and still reminds")
	}
	// Telling the same once more is nothing new.
	again := Notice{Origin: Origin{ID: "n3"}, RefersTo: &bare, Decision: true, Nodes: []Key{p1}, Asked: Asked{Question: words("现在运行吗")}}
	g[Night].Notices = append(g[Night].Notices, again)
	if run().Remind {
		t.Error("the same words count as a new version")
	}
	for name, change := range map[string]func(){
		"the notice":   func() { g[Night].Notices[2].Asked.Question = words("改了问法") },
		"the proposal": func() { g[Proposals].Duties[0].Reason = words("改了理由") },
		"the evidence": func() { g[Proposals].Duties[0].Evidence = []refs.Ref{on("preview", "p1", 2)} },
	} {
		old := run()
		act(t, x, Action{Kind: KeepAll, Target: old.ID, SourceVersion: old.Version})
		if change(); !run().Remind {
			t.Errorf("%s changed, and nobody is told", name)
		}
	}
}

// The price is confirmed, and is too high once more. Nothing has moved, and the
// same question is still open.
func TestStoppedAgain(t *testing.T) {
	t.Parallel()
	d := setup(t)
	s := &jobs.Store{Root: d.Workspace()}
	must(t, s.Task(jobs.Task{ID: "task", Study: t01.ID, Synthetic: jobs.Synthetic, Branch: "base", Goal: "合成目标", Channel: "assistant-a", By: "me"}))
	b := jobs.Binding{RequestID: "turn", Kind: "model_turn", TaskID: "task", StepKey: "one", OriginStep: "one", Executor: strings.Repeat("1", 64), ContextID: "c", ContextSHA256: strings.Repeat("0", 64)}
	why := error(jobs.ErrBudget)
	s.Reserve = func(*jobs.Job) error { return why }
	j, e := s.Dispatch(b)
	must(t, e)
	run := func(j *jobs.Job) error { return s.Accept(j.ID, "synthetic") }
	last := func() (Summary, *View) {
		t.Helper()
		v := d.see(t, t01)
		sum, e := v.Summary(Key{Branch, "base"})
		must(t, e)
		return sum, v
	}
	_, v := last()
	first := item(t, v, BudgetConfirm)
	_, e = s.ContinueExternal(j.ID, run)
	must(t, e)
	sum, v := last()
	if sum.Activity.LastProgress != nil || sum.Activity.State != Waiting {
		t.Errorf("%+v", sum.Activity)
	}
	if again := item(t, v, BudgetConfirm); again.ID != first.ID || again.Version != first.Version {
		t.Errorf("another question: %+v", again)
	}

	// Something else stops it now. The researcher did confirm the price.
	why = nil
	s.Check = func(*jobs.Job) error { return jobs.ErrRisk }
	_, e = s.ContinueExternal(j.ID, run)
	must(t, e)
	sum, v = last()
	if sum.Activity.State != Waiting || len(v.items) != 1 || v.items[0].Object.ID != j.ID || v.items[0].Obligation != RiskApproval || sum.Activity.LastProgress == nil {
		t.Errorf("a risk waits for the researcher: %+v %+v", sum.Activity, v.items)
	}
	s.Check = nil
	_, e = s.ContinueRiskExternal(j.ID, func(*jobs.Job) error { return nil }, run)
	must(t, e)
	if sum, v = last(); sum.Activity.State != Running || len(v.items) != 0 || sum.Activity.LastProgress.Event != Decision {
		t.Errorf("%+v %+v", sum.Activity, v.items)
	}
	if a, b := stateOf(&jobs.Job{Exec: "registered", Waiting: "paused"}), stateOf(&jobs.Job{Exec: "started", Waiting: "paused"}); a != Waiting || b != Paused {
		t.Error(a, b)
	}
}

// Somebody looks at everything in the moment after a price was confirmed, before it is
// known whether work goes on. If it does, that is news later on.
func TestSeenBeforeItMoved(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		risk, again bool
		scope       []Key
		news        int
	}{
		"the price":                 {false, false, nil, 1},
		"the price, in its branch":  {false, false, []Key{{Branch, "base"}}, 1},
		"a risk":                    {true, false, nil, 1},
		"the same price once more":  {false, true, nil, 0},
		"the same risk once more":   {true, true, nil, 0},
		"the same risk, one branch": {true, true, []Key{{Branch, "base"}}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := setup(t)
			s := &jobs.Store{Root: d.Workspace()}
			must(t, s.Task(jobs.Task{ID: "task", Study: t01.ID, Synthetic: jobs.Synthetic, Branch: "base", Goal: "合成目标", Channel: "assistant-a", By: "me"}))
			b := jobs.Binding{RequestID: "turn", Kind: "model_turn", TaskID: "task", StepKey: "one", OriginStep: "one", Executor: strings.Repeat("1", 64), ContextID: "c", ContextSHA256: strings.Repeat("0", 64)}
			moment := t.TempDir() + "/moment"
			stops, answer := error(jobs.ErrBudget), func(id string) error {
				_, e := s.ContinueExternal(id, func(j *jobs.Job) error { return s.Accept(j.ID, "synthetic") })
				return e
			}
			hook := &s.Reserve
			if c.risk {
				stops, hook = jobs.ErrRisk, &s.Check
				answer = func(id string) error {
					_, e := s.ContinueRiskExternal(id, func(*jobs.Job) error { return nil }, func(j *jobs.Job) error { return s.Accept(j.ID, "synthetic") })
					return e
				}
			}
			*hook = func(*jobs.Job) error { return stops }
			j, e := s.Dispatch(b)
			must(t, e)
			g, e := d.Tree.Global(t01)
			must(t, e)
			look := func(snapshot string) {
				t.Helper()
				_, e = d.Tree.Act(t01, refs.Researcher(), Action{RequestID: d.id("look"), Kind: Viewed, Snapshot: snapshot, Scope: c.scope})
				must(t, e)
			}
			look(*g.SnapshotID)
			// The answer is on record, and what follows from it is not yet.
			*hook = func(*jobs.Job) error {
				must(t, os.CopyFS(moment, os.DirFS(d.work)))
				if c.again {
					return stops
				}
				return nil
			}
			must(t, answer(j.ID))
			then := d.at(t, moment)
			g, e = then.Tree.Global(t01)
			must(t, e)
			raw, e := os.ReadFile(moment + "/" + snapshotFile(*g.SnapshotID))
			must(t, e)
			must(t, os.WriteFile(d.work+"/"+snapshotFile(*g.SnapshotID), raw, 0600))
			look(*g.SnapshotID)
			decided := func() int {
				t.Helper()
				g, e = d.Tree.Global(t01)
				must(t, e)
				n := 0
				for _, l := range append(g.Lanes, g.Elsewhere) {
					for _, m := range l.News {
						if m.Event == Decision {
							n++
						}
					}
				}
				return n
			}
			same(t, "news", decided(), c.news)
			look(*g.SnapshotID)
			same(t, "seen by now", decided(), 0)
		})
	}
}

// at opens a copy of the workspace.
func (d *desk) at(t *testing.T, work string) *desk {
	t.Helper()
	x := &desk{runs: d.runs, work: work, base: d.base}
	var e error
	x.Dispatcher, e = branch.Open(x.runs, x.work)
	must(t, e)
	t.Cleanup(func() { x.Dispatcher.Close() })
	root := x.Workspace()
	x.from = &Records{Dispatcher: x.Dispatcher, Runs: x.runs, Library: &papers.Store{Journal: &refs.Journal{Root: root}}}
	x.Tree = &Tree{Root: root, Sources: []Source{x.from}}
	return x
}

// Work that nobody could assign to a study was never shown, so a look at everything
// does not cover it.
func TestSeenBeforeItWasOurs(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, q := d.previewed(t, d.propose(t, every)), d.previewed(t, d.propose(t, users))
	d.ask(t, jobs.Synthetic, "first", p)
	d.ask(t, jobs.Synthetic, "second", q)
	news := func() (int, string) {
		t.Helper()
		g, e := d.Tree.Global(t01)
		must(t, e)
		n := 0
		for _, l := range append(g.Lanes, g.Elsewhere) {
			for _, m := range l.News {
				if m.Log != "" {
					n++
				}
			}
		}
		return n, *g.SnapshotID
	}
	all, _ := news()
	back := edit(t, d.work+"/tasks/first/task.json", func(m map[string]any) { m["synthetic"] = false })
	some, shown := news()
	if some == 0 || some >= all {
		t.Fatal(some, all)
	}
	_, e := d.Tree.Act(t01, refs.Researcher(), Action{RequestID: "look", Kind: Viewed, Snapshot: shown})
	must(t, e)
	if left, _ := news(); left != 0 {
		t.Error("seen, and still news:", left)
	}
	back()
	if left, _ := news(); left != all-some {
		t.Errorf("%d of %d were not shown, and %d are news", all-some, all, left)
	}
}

// Whoever withdraws a decision is the last to decide, also for the branch that has
// the name of the proposal.
func TestWhoWithdrew(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	run := d.run(t, p)
	no := d.decide(t, record.Reject, func(q *decision.Request) {
		q.By, q.Hold = "first", &decision.Hold{Proposal: p.ID, Impact: record.Impact{Scope: "proposal", ID: p.ID}}
	})
	check := func(who, state string) {
		t.Helper()
		v := d.see(t, t01)
		for _, k := range []Key{proposal(p), {Branch, p.ID}} {
			sum, e := v.Summary(k)
			must(t, e)
			if sum.Who == nil || *sum.Who != who || sum.Activity.LastProgress == nil || sum.Activity.LastProgress.Event != Decision || v.nodes[k].state != state {
				t.Errorf("%v: %v %+v %s", k, sum.Who, sum.Activity.LastProgress, v.nodes[k].state)
			}
		}
	}
	check("first", Rejected)
	d.decide(t, record.Withdraw, func(q *decision.Request) { q.By, q.Withdraw = "second", &decision.Withdraw{TargetDecision: no.ID} })
	check("second", Open)

	d.ask(t, jobs.Synthetic, "task-1", p) // its budget question is about the branch base
	g := given{}
	g.part(Night).Works = []Work{{ID: "w", Nodes: []Key{proposal(p)}, Seat: "assistant-b", State: Running, At: "2020-01-01T00:00:00Z"}}
	d.Tree.Sources = append(d.Tree.Sources, g)
	sum, e := d.see(t, t01).Summary(proposal(p))
	must(t, e)
	if *sum.Who != "assistant-b" {
		t.Error(*sum.Who, run)
	}
}

// The dispatcher refuses the next run as long as it cannot confirm the last one, and
// so the researcher is still asked. Other authorizations go on.
func TestUnconfirmedUse(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, q := d.previewed(t, d.propose(t, every)), d.previewed(t, d.propose(t, users))
	a, e := d.Authorize("authorizer", "合成授权", []branch.Item{{Proposal: p.ID, Version: 1}}, 2)
	must(t, e)
	_, e = d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "one", RequestedBy: "authorizer"})
	must(t, e)
	d.authorize(t, q)
	d.ask(t, jobs.Synthetic, "task-1", p)
	d.ask(t, jobs.Synthetic, "task-2", q)
	check := func(when string, bad bool) {
		t.Helper()
		want := []string{ToolGrant}
		if bad {
			want = []string{RunAuthorization, ToolGrant}
		}
		if _, e := d.ProposalStatus(p.ID); (e != nil) != bad {
			t.Errorf("%s, the dispatcher: %v", when, e)
		}
		v := d.see(t, t01)
		same(t, when, v.asks(p.ID), want)
		same(t, when+", the other one", v.asks(q.ID), []string{ToolGrant})
		if v.tells("authorizations/"+a.ID) != bad || !bad && len(v.Problems) != 0 {
			t.Errorf("%s: %+v", when, v.Problems)
		}
	}
	check("one is left", false)
	// The dispatcher takes a use only in its own way of writing.
	use := d.work + "/authorizations/" + a.ID + "/uses/0/one.json"
	raw, e := os.ReadFile(use)
	must(t, e)
	var r branch.Reservation
	must(t, json.Unmarshal(raw, &r))
	write := func(change func(*branch.Reservation)) {
		t.Helper()
		x := r
		y := *r.Result
		x.Result = &y
		change(&x)
		now, e := json.Marshal(x)
		must(t, e)
		must(t, os.WriteFile(use, now, 0600))
	}
	write(func(*branch.Reservation) {})
	check("written again", false)
	write(func(x *branch.Reservation) { x.Result.RunSHA256 = strings.Repeat("0", 64) })
	check("another digest", true)
	write(func(x *branch.Reservation) { x.Result.RunSHA256 = "" })
	check("no digest", true)
	write(func(x *branch.Reservation) { x.Result.Status = "failed" })
	check("another end", true)
	// Such a use was cut short, and the job tells the rest.
	write(func(x *branch.Reservation) { x.Result = nil })
	check("no result yet", false)
	must(t, os.WriteFile(use, raw, 0600))
	// All that the workspace has agrees, and only the archive says something else.
	mend := []func(){}
	for _, name := range []string{use, d.work + "/jobs/" + jobs.ID("one") + "/job.json", d.work + "/jobs/" + jobs.ID("one") + "/receipt.json"} {
		raw, e := os.ReadFile(name)
		must(t, e)
		now := strings.ReplaceAll(string(raw), r.Result.RunSHA256, strings.Repeat("0", 64))
		if now == string(raw) {
			t.Fatal("nothing to change in", name)
		}
		must(t, os.WriteFile(name, []byte(now), 0600))
		mend = append(mend, func() { must(t, os.WriteFile(name, raw, 0600)) })
	}
	check("only the archive has another digest", true)
	for _, back := range mend {
		back()
	}
	back := d.away(t, d.work+"/jobs/"+jobs.ID("one")+"/receipt.json")
	check("the receipt is gone", true)
	back()
	check("mended", false)
}

// What a notice asked for can be met or dropped. It still points to something that is
// on record.
func TestAnsweredSteps(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(*desk, *branch.Proposal){
		"authorized": func(d *desk, p *branch.Proposal) { d.authorize(t, p) },
		"stopped": func(d *desk, _ *branch.Proposal) {
			must(t, os.WriteFile(d.work+"/"+jobs.TaskStopFile("task-1"), []byte("{}"), 0600))
		},
	} {
		d := setup(t)
		p, other := d.previewed(t, d.propose(t, every)), d.previewed(t, d.propose(t, users))
		d.run(t, p) // which uses up the authorization
		d.request(t, jobs.Synthetic, "task-1", "step", p, "run_derived")
		d.request(t, jobs.Synthetic, "task-2", "step-2", other, "run_derived")
		to := Identity{}
		for _, x := range d.see(t, t01).items {
			if x.Object.ID == p.ID && x.Obligation == RunAuthorization {
				to = x.Identity
			}
		}
		if to.OriginStep != "step" || to.BindingSHA256 == "" {
			t.Fatalf("%+v", to)
		}
		lost := to
		lost.BindingSHA256 = strings.Repeat("0", 64)
		g := given{}
		g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &to, Decision: true}, {Origin: Origin{ID: "lost"}, RefersTo: &lost, Decision: true}}
		d.Tree.Sources = append(d.Tree.Sources, g)
		unknown := func() (out []string) {
			for _, x := range d.see(t, t01).items {
				if x.OriginUnknown {
					out = append(out, x.From.ID)
				}
			}
			return out
		}
		same(t, name+", before", unknown(), []string{"lost"})
		answer(d, p)
		same(t, name, unknown(), []string{"lost"})
		want := map[string][]string{"authorized": {ToolGrant}, "stopped": {}}[name]
		same(t, name+", what is left", d.see(t, t01).asks(p.ID), want)
		same(t, name+", the other step", d.see(t, t01).asks(other.ID), []string{RunAuthorization, ToolGrant})
	}
}

// A notice can be about a preview that is no longer the last, also about one that is
// lost since and that only its authorization names.
func TestReplacedBinding(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	first := d.see(t, t01).nodes[proposal(p)].Evidence[0]
	d.run(t, p)
	d.previewed(t, p)
	d.request(t, jobs.Synthetic, "task-1", "step", p, "run_derived")
	i := slices.IndexFunc(d.see(t, t01).items, func(x Item) bool { return x.Obligation == RunAuthorization && x.OriginStep == "step" })
	to := d.see(t, t01).items[i].Identity
	if first.Kind != "preview" || to.BindingSHA256 == first.SHA256 {
		t.Fatalf("%+v %+v", first, to)
	}
	to.BindingSHA256 = first.SHA256
	g := given{}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &to, Decision: true}}
	d.Tree.Sources = append(d.Tree.Sources, g)
	check := func(when string) {
		t.Helper()
		v := d.see(t, t01)
		if same(t, when, v.asks(p.ID), []string{RunAuthorization, ToolGrant}); slices.ContainsFunc(v.items, func(x Item) bool { return x.OriginUnknown }) {
			t.Errorf("%s: %+v", when, v.items)
		}
	}
	check("the first one was replaced")
	dir := d.work + "/proposals/" + p.ID + "/previews/"
	d.away(t, dir+"1")
	must(t, os.WriteFile(dir+"index.json", []byte("[2]"), 0600))
	check("and is lost")
}

// Night can ask for the authorization of a preview that was replaced since. A later one
// that failed takes its place as well.
func TestReplacedPreview(t *testing.T) {
	for name, tc := range map[string]struct {
		again, fails, unknown bool
		asks                  []string
	}{
		"the last one":      {asks: []string{RunAuthorization}},
		"replaced":          {again: true, asks: []string{RunAuthorization}},
		"replaced, in vain": {again: true, fails: true, asks: []string{}},
		"unknown":           {again: true, unknown: true, asks: []string{RunAuthorization}},
	} {
		t.Run(name, func(t *testing.T) {
			d := setup(t)
			p := d.previewed(t, d.propose(t, every))
			to := d.see(t, t01).items[0].Identity
			if to.Obligation != RunAuthorization || to.OriginStep != "" || to.BindingSHA256 == "" {
				t.Fatalf("%+v", to)
			}
			if tc.unknown {
				to.BindingSHA256 = strings.Repeat("0", 64)
			}
			g := given{}
			g.part(Night).Notices = []Notice{{Origin: Origin{ID: "n"}, RefersTo: &to, Decision: true}}
			d.Tree.Sources = append(d.Tree.Sources, g)
			if tc.fails { // the scripts of the example do not start then
				t.Setenv("PYTHONHOME", t.TempDir())
			}
			if tc.again {
				last, e := d.Preview(p.ID)
				must(t, e)
				if last.Runnable(p) == tc.fails {
					t.Fatalf("%+v", last)
				}
			}
			v := d.see(t, t01)
			same(t, "what is asked", v.asks(p.ID), tc.asks)
			if got := slices.ContainsFunc(v.items, func(x Item) bool { return x.OriginUnknown }); got != tc.unknown {
				t.Errorf("%+v", v.items)
			}
		})
	}
}

// As long as a preview is there it says itself which digest it has. A record that says
// something else of it settles nothing, and none has to say anything.
func TestReplacedPreviewItself(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	first := d.see(t, t01).items[0].Identity
	d.previewed(t, p)
	now, wrong := d.see(t, t01).items[0].Identity, first
	wrong.BindingSHA256 = strings.Repeat("1", 64)
	if first.BindingSHA256 == now.BindingSHA256 {
		t.Fatal(first)
	}
	g := given{}
	g.part(Night).Notices = []Notice{{Origin: Origin{ID: "x"}, RefersTo: &first, Decision: true}, {Origin: Origin{ID: "y"}, RefersTo: &wrong, Decision: true}}
	d.Tree.Sources = append(d.Tree.Sources, g)
	check := func(when string) {
		t.Helper()
		last, unknown := 0, []string{}
		for _, x := range d.see(t, t01).items {
			if x.BindingSHA256 == now.BindingSHA256 {
				last++
			}
			if x.OriginUnknown {
				unknown = append(unknown, x.RefersTo.BindingSHA256)
			}
		}
		same(t, when+", the last one", last, 1)
		same(t, when+", what nobody knows", unknown, []string{wrong.BindingSHA256})
	}
	check("everything agrees")
	name := d.work + "/" + jobLog
	raw, e := os.ReadFile(name)
	must(t, e)
	other := strings.ReplaceAll(string(raw), first.BindingSHA256, wrong.BindingSHA256)
	if other == string(raw) {
		t.Fatal("no job names it")
	}
	must(t, os.WriteFile(name, []byte(other), 0600))
	check("its job names another digest")
	must(t, os.WriteFile(name, []byte(strings.ReplaceAll(string(raw), first.BindingSHA256, "")), 0600))
	check("nothing names it")
	d.away(t, d.work+"/proposals/"+p.ID+"/previews/1/complete")
	must(t, os.WriteFile(name, []byte(other), 0600))
	left := []string{}
	for _, x := range d.see(t, t01).items {
		if x.OriginUnknown {
			left = append(left, x.RefersTo.BindingSHA256)
		}
	}
	slices.Sort(left)
	want := []string{first.BindingSHA256, wrong.BindingSHA256}
	slices.Sort(want)
	same(t, "a preview that cannot be verified settles nothing", left, want)
}

// An event of a kind that nobody knows can be progress. To have looked at everything
// does not cover it.
func TestSeenBeforeItWasKnown(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p := d.previewed(t, d.propose(t, every))
	d.ask(t, jobs.Synthetic, "first", p)
	d.ask(t, jobs.Synthetic, "second", p)
	news := func() (out []int64, shown string) {
		t.Helper()
		g, e := d.Tree.Global(t01)
		must(t, e)
		for _, l := range append(g.Lanes, g.Elsewhere) {
			for _, m := range l.News {
				if m.Log != "" {
					out = append(out, m.Seq)
				}
			}
		}
		slices.Sort(out)
		return out, *g.SnapshotID
	}
	look := func(request, shown string) {
		t.Helper()
		_, e := d.Tree.Act(t01, refs.Researcher(), Action{RequestID: request, Kind: Viewed, Snapshot: shown})
		must(t, e)
	}
	all, _ := news()
	if len(all) < 2 {
		t.Fatal(all)
	}
	back := amend(t, d.work+"/"+jobLog, func(line string) bool { return strings.Contains(line, fmt.Sprintf(`"seq":%d,`, all[0])) }, func(ev map[string]any) { ev["type"] = "x" + ev["type"].(string) })
	some, shown := news()
	same(t, "one cannot be told", some, all[1:])
	look("look", shown)
	left, _ := news()
	same(t, "seen", len(left), 0)
	back()
	left, _ = news()
	same(t, "the one that was not shown", left, all[:1])
	look("again", shown)
	left, _ = news()
	same(t, "the old snapshot once more", left, all[:1])
}

// amend changes the last line of a log that fits.
func amend(t *testing.T, name string, fits func(string) bool, change func(map[string]any)) (back func()) {
	t.Helper()
	raw, e := os.ReadFile(name)
	must(t, e)
	lines := strings.SplitAfter(string(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if !fits(lines[i]) {
			continue
		}
		var m map[string]any
		must(t, json.Unmarshal([]byte(lines[i]), &m))
		change(m)
		now, e := json.Marshal(m)
		must(t, e)
		lines[i] = string(now) + "\n"
		must(t, os.WriteFile(name, []byte(strings.Join(lines, "")), 0600))
		return func() { must(t, os.WriteFile(name, raw, 0600)) }
	}
	t.Fatal("no line to change")
	return nil
}
