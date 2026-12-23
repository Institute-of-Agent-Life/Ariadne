package tree

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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
		args, e := json.Marshal(branch.Binding{Authorization: authorization, RequestID: request})
		must(t, e)
		raw, e := json.Marshal(jobs.Job{ID: jobs.ID(request), Schema: "ariadne.job/v1", Exec: "registered", Binding: jobs.Binding{RequestID: request, Kind: "run", Args: args}})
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
