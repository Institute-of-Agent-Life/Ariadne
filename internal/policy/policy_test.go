package policy

import (
	"os"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestGrantCoverage(t *testing.T) {
	for _, kind := range []string{"preview", "run"} {
		t.Run(kind, func(t *testing.T) {
			r, _ := os.OpenRoot(t.TempDir())
			defer r.Close()
			s := &jobs.Store{Root: r}
			o := Object{Study: "s", Synthetic: jobs.Synthetic, ChangeSHA256: "changed", Scripts: []string{"one", "added"}, Scopes: []string{"code"}}
			j := &jobs.Job{ID: "j", Binding: jobs.Binding{Kind: kind, Executor: Local(), CodeChange: "change", GrantIDs: []string{"g"}, PolicyVersion: 1}}
			g := Grant{ID: "g", Fingerprint: j.Executor, ExpiresAt: time.Now().Add(time.Hour), Object: o, Action: "preview"}
			if kind == "preview" {
				g.Object.ChangeSHA256 = "other"
			} else {
				g.Action = "run_derived"
				g.Object.Scripts = []string{"one"}
			}
			p := Policy{Study: "s", Synthetic: jobs.Synthetic, Grants: []Grant{g}}
			if Publish(s, p, false, 0) == nil {
				t.Fatal("no confirmation")
			}
			if e := Publish(s, p, true, 0); e != nil {
				t.Fatal(e)
			}
			Attach(s, func(*jobs.Job) (Object, error) { return o, nil })
			if e := s.Check(j); e == nil {
				t.Error("code change exempted", kind)
			} else {
				t.Log(e)
			}
			p.Grants[0].Object = o
			if e := Publish(s, p, true, 1); e != nil {
				t.Fatal(e)
			}
			if e := s.Check(j); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestActionCoverage(t *testing.T) {
	for kind, expected := range map[string]string{"model_turn": "model_call", "preview": "preview", "run": "run_derived", "assist": "assist_code", "yuki": "yuki_delegate"} {
		if Action(&jobs.Job{Binding: jobs.Binding{Kind: kind}}, false) != expected {
			t.Fatal(kind)
		}
	}
	for tool, expected := range map[string]string{"describe_run": "read_summary", "contrast": "read_summary", "describe_unit": "read_summary", "note": "propose", "propose": "propose", "preview": "preview", "request_run": "run_derived", "authorize": ""} {
		j := &jobs.Job{Binding: jobs.Binding{Kind: "tool_call", Tool: tool}}
		if Action(j, false) != expected || tool == "describe_unit" && Action(j, true) != "read_excerpt" {
			t.Fatal(tool)
		}
	}
}

func TestRevocationState(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	s := &jobs.Store{Root: root}
	o := Object{Study: "s", Synthetic: jobs.Synthetic}
	Attach(s, func(j *jobs.Job) (Object, error) { return o, nil })
	fp := testIdentity(t, s, Executor{}).Fingerprint()
	p := Policy{Study: "s", Synthetic: jobs.Synthetic, Channels: map[string]Channel{"c": {fp, "trial", "summary"}}, Grants: []Grant{{ID: "g", Action: "model_call", Object: o, Fingerprint: fp, ExpiresAt: time.Now().Add(time.Hour)}}}
	must(Publish(s, p, true, 0))
	must(s.Locked(func() error {
		return s.Task(jobs.Task{Study: "s", Synthetic: jobs.Synthetic, ID: "task", Channel: "c"})
	}))
	b := jobs.Binding{Kind: "model_turn", TaskID: "task", Executor: fp, GrantIDs: []string{"g"}, PolicyVersion: 1, ContextID: "context", ContextSHA256: "hash", RequestID: "waiting", StepKey: "waiting", OriginStep: "waiting"}
	waiting, e := s.Dispatch(b)
	must(e)
	if waiting.Waiting != "budget_confirm" {
		t.Fatal(waiting)
	}
	must(budget.Publish(s, budget.Config{Prices: map[string]int64{"c/model_call": 1}}, true, 0))
	b.RequestID = "active"
	b.StepKey = "active"
	b.OriginStep = "active"
	active, e := s.Dispatch(b)
	must(e)
	must(s.Accept(active.ID, "provider"))
	revoked := p
	revoked.Grants = nil
	must(Publish(s, revoked, true, 1))
	for i := range 2 {
		a, e := s.Get(active.ID)
		must(e)
		w, e := s.Get(waiting.ID)
		must(e)
		if !a.StopRequested || w.Outcome != "blocked" {
			t.Fatal("revocation missed", a.StopRequested, w.Outcome)
		}
		must(Publish(s, p, true, 2+i))
		list, e := Withdrawn(s, refs.Study{ID: "s", Synthetic: true})
		must(e)
		if len(list) != 2 || list[0].ContextID != "context" || list[1].ContextID != "context" {
			t.Fatal(list)
		}
	}
}

func TestLostHold(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	obj := Object{Study: "s", Synthetic: jobs.Synthetic}
	Attach(s, func(*jobs.Job) (Object, error) { return obj, nil })
	fp := testIdentity(t, s, Executor{}).Fingerprint()
	p := Policy{Study: "s", Synthetic: jobs.Synthetic, Channels: map[string]Channel{"c": {fp, "trial", "summary"}}, Grants: []Grant{{ID: "g", Fingerprint: fp, Action: "preview", Object: obj, ExpiresAt: time.Now().Add(time.Hour)}}}
	if e = Publish(s, p, true, 0); e != nil {
		t.Fatal(e)
	}
	j, e := s.Dispatch(jobs.Binding{Kind: "preview", TaskID: "t", RequestID: "lost", Executor: fp, PolicyVersion: 1, GrantIDs: []string{"g"}, OriginStep: "o", StepKey: "s"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Root.Remove("budget/reservations/" + j.ID + ".json"); e != nil {
		t.Fatal(e)
	}
	if e = s.Check(j); e != nil {
		t.Fatal("recoverable projection", e)
	}
	if e = s.Root.Remove("jobs/" + j.ID + "/commitment.json"); e != nil {
		t.Fatal(e)
	}
	if e = s.Check(j); e == nil {
		t.Error("missing authoritative hold accepted at grant consumption")
	}
}

func TestAlwaysAsk(t *testing.T) {
	s := &jobs.Store{}
	r, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	s.Root = r
	fp := testIdentity(t, s, Executor{}).Fingerprint()
	o := Object{Study: "study", Synthetic: jobs.Synthetic}
	p := Policy{Study: o.Study, Synthetic: o.Synthetic, Channels: map[string]Channel{"c": {fp, "trial", "summary"}}}
	if err := Publish(s, p, true, 0); err != nil {
		t.Fatal(err)
	}
	p, e = Current(s, refs.Study{ID: o.Study, Synthetic: true})
	if e != nil || len(p.AlwaysAsk) != 7 {
		t.Fatal(p, e)
	}
	j := &jobs.Job{Binding: jobs.Binding{Kind: "model_turn", Executor: fp, PolicyVersion: 1, GrantIDs: []string{"g"}}}
	for _, action := range p.AlwaysAsk {
		p.Grants = []Grant{{ID: "g", Fingerprint: fp, Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)}}
		if _, e = p.Authorize(j, o, action); e == nil {
			t.Error("automatic approval", action)
		}
	}
}

func testIdentity(t *testing.T, s *jobs.Store, x Executor) Executor {
	t.Helper()
	x.Kind = "cli"
	x.Workdir = t.TempDir()
	x.Tool.Path = t.TempDir() + "/tool"
	if e := os.WriteFile(x.Tool.Path, []byte("test"), 0700); e != nil {
		t.Fatal(e)
	}
	x, e := Measure(x, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = ConfirmExecutor(s, x, true); e != nil {
		t.Fatal(e)
	}
	return x
}
