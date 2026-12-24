package branch

import (
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A formal run that waited only for another job's risk and was interrupted
// while it resumed gives back its single slot and its amount.
func TestInterruptedResume(t *testing.T) {
	for _, at := range []string{"cost-reserved", "after-debit", "issued"} {
		t.Run(at, func(t *testing.T) {
			f, p, a, pol := agentSetup(t)
			pol.Risks = []string{"preview"}
			must(t, policy.Publish(f.Jobs(), pol, true, 0))
			req := f.authorize(t, p)
			f.AgentPreview(a, "watched", p.ID)
			s := f.Jobs()
			id := jobs.ID(req.RequestID)
			must(t, policy.Expand(s, jobs.ID("watched"), []string{id}))
			idle, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			f.AgentRun(a, req)
			j, e := s.Get(id)
			must(t, e)
			if _, e = policy.RiskState(s, id); j.Waiting != "paused" || e == nil {
				t.Fatal(j.Exec, j.Waiting, j.Outcome, e)
			}
			must(t, s.Control(jobs.ID("watched"), "stop"))
			f.interrupt = stopAt(at)
			if _, e = policy.Resume(f.Jobs(), id, policy.Checks{Volumes: func(*jobs.Job) error { return nil }}, false, ""); e == nil {
				t.Fatal("not interrupted")
			}
			f.interrupt = nil
			f.reopen(t)
			defer f.Close()
			s = f.Jobs()
			for range 2 {
				must(t, s.Recover())
			}
			j, e = s.Get(id)
			must(t, e)
			st, e := budget.Status(s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			if j.Exec != "abandoned" || j.Waiting != "" || st != idle {
				t.Fatal(j.Exec, j.Waiting, st, idle)
			}
			noDebit(t, f, req.RequestID)
			req.RequestID = "again"
			_, e = f.AgentRun(a, req)
			must(t, e)
		})
	}
}

// A wait can be long. Whatever ended it, the source is asked again before the
// permission to start is issued.
func TestReplaceWaited(t *testing.T) {
	t.Parallel()
	for _, wait := range []string{"paused", "budget_confirm"} {
		for name, change := range map[string]struct {
			break_ func(f *inputFixture, x *stored)
			want   error
		}{
			"unchanged": {func(*inputFixture, *stored) {}, nil},
			"moved":     {func(_ *inputFixture, x *stored) { x.data = append(x.data[:len(x.data):len(x.data)], '\n') }, ErrStale},
			"revoked":   {func(_ *inputFixture, x *stored) { x.err = fs.ErrPermission }, fs.ErrPermission},
			"gone":      {func(f *inputFixture, _ *stored) { f.Inputs = nil }, ErrNotWired},
		} {
			t.Run(wait+" "+name, func(t *testing.T) {
				t.Parallel()
				f := inputs(t, nil)
				source := f.output("one")
				next := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}})
				p := f.propose(t, f.input("waits", f.put(t, comments, source, next)))
				req := f.authorize(t, p)
				resume := func() (*jobs.Job, error) { return f.Jobs().Continue(jobs.ID(req.RequestID)) }
				if wait == "paused" {
					o := f.object(t, p)
					a := Agent{Executor: confirmedAgent(t, f.Jobs(), policy.Executor{Kind: "cli", Model: policy.Model{Vendor: "synthetic", Name: "fixture", Version: "1"}}).Fingerprint(), GrantIDs: []string{"view", "execute"}, PolicyVersion: 1}
					pol := policy.Policy{Study: "t01", Synthetic: jobs.Synthetic, Risks: []string{"preview"}, Channels: map[string]policy.Channel{"test": {Fingerprint: a.Executor, Autonomy: "trial", Egress: "summary"}}}
					for i, action := range []string{"preview", "run_derived"} {
						pol.Grants = append(pol.Grants, policy.Grant{ID: a.GrantIDs[i], Fingerprint: a.Executor, Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
					}
					must(t, policy.Publish(f.Jobs(), pol, true, 0))
					f.AgentPreview(a, "watched", p.ID)
					must(t, policy.Expand(f.Jobs(), jobs.ID("watched"), []string{jobs.ID(req.RequestID)}))
					f.AgentRun(a, req)
					must(t, f.Jobs().Control(jobs.ID("watched"), "stop"))
					resume = func() (*jobs.Job, error) {
						return policy.Resume(f.Jobs(), jobs.ID(req.RequestID), policy.Checks{Volumes: func(*jobs.Job) error { return nil }}, false, "")
					}
				} else {
					f.Configure = func(s *jobs.Store) { s.Reserve = func(*jobs.Job) error { return jobs.ErrBudget } }
					_, e := f.Run(req)
					must(t, e)
				}
				f.reopen(t)
				idle, e := budget.Status(f.Jobs(), refs.Study{ID: "t01", Synthetic: true}, "")
				must(t, e)
				j, e := f.Jobs().Get(jobs.ID(req.RequestID))
				must(t, e)
				if string(j.Waiting) != wait {
					t.Fatal("does not wait", j.Exec, j.Waiting)
				}
				change.break_(f, f.shelf[canonical(source)])
				_, e = resume()
				j, _ = f.Jobs().Get(j.ID)
				if change.want == nil {
					if e != nil || j.Outcome != "succeeded" {
						t.Fatal(j.Exec, j.Outcome, e)
					}
					// What is finished is read without the source.
					f.Inputs = nil
					must(t, f.Jobs().Recover())
					if r, e := f.result(j.Receipt.Run, bindingOf(t, j), -1); e != nil || r.Status != "succeeded" {
						t.Fatal(r, e)
					}
					return
				}
				if !errors.Is(e, change.want) || j.Exec == "intent" || len(newRuns(t, f.fixture)) != 0 {
					t.Fatal("started", j.Exec, j.Outcome, e)
				}
				t.Log(j.Exec, j.Outcome, j.Waiting, e)
				noDebit(t, f.fixture, req.RequestID)
				if st, e := budget.Status(f.Jobs(), refs.Study{ID: "t01", Synthetic: true}, ""); e != nil || st != idle {
					t.Fatal("amount kept", st, idle, e)
				}
				f.reopen(t)
				must(t, f.Jobs().Recover())
				if again, e := f.Jobs().Get(j.ID); e != nil || again.Exec != j.Exec || again.Outcome != j.Outcome {
					t.Fatal(again, e)
				}
				// Nobody loses the permission to run, only this request.
				if j.Outcome == "blocked" {
					fresh := req
					fresh.RequestID = "after"
					if r, e := f.Run(fresh); name != "gone" && e == nil || name == "gone" && (e != nil || r.Status != "succeeded") {
						t.Fatal(r, e)
					}
				}
			})
		}
	}
}

// The source is asked last, after the wait for the budget and right before the
// permission is issued. If it changed, nothing starts and nothing is kept back.
func TestReplaceLate(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]struct {
		break_ func(x *stored)
		want   error
	}{
		"moved":   {func(x *stored) { x.data = append(x.data[:len(x.data):len(x.data)], '\n') }, ErrStale},
		"revoked": {func(x *stored) { x.err = fs.ErrPermission }, fs.ErrPermission},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := inputs(t, nil)
			source := f.output("one")
			next := recell(t, f.original(t, comments), "comment_id", map[string]map[string]string{"c00650": {"label": "0"}})
			p := f.propose(t, f.input("late", f.put(t, comments, source, next)))
			good := *f.shelf[canonical(source)]
			req := f.authorize(t, p)
			idle, e := budget.Status(f.Jobs(), refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			check := func(kind, request string, e error) {
				t.Helper()
				j, _ := f.Jobs().Get(jobs.ID(request))
				if !errors.Is(e, change.want) || j == nil || j.Outcome != "blocked" || j.Receipt != nil {
					t.Fatal(kind, "started", j, e)
				}
				if _, e := f.Dispatcher.work.Stat("jobs/" + j.ID + "/started"); !os.IsNotExist(e) {
					t.Error(kind, "started", e)
				}
				if now, e := budget.Status(f.Jobs(), refs.Study{ID: "t01", Synthetic: true}, ""); e != nil || now != idle {
					t.Error(kind, "amount kept", now, idle, e)
				}
				f.reopen(t)
				must(t, f.Jobs().Recover())
				if again, e := f.Jobs().Get(j.ID); e != nil || again.Outcome != "blocked" {
					t.Error(again, e)
				}
				*f.shelf[canonical(source)] = good
			}
			spoil := func() { change.break_(f.shelf[canonical(source)]) }
			f.interrupt = at("cost-reserved", spoil)
			_, e = f.PreviewRequest("late-preview", p.ID)
			check("preview", "late-preview", e)
			f.interrupt = at("cost-reserved", spoil)
			_, e = f.Run(req)
			check("run", req.RequestID, e)
			if got := newRuns(t, f.fixture); len(got) != 0 {
				t.Error("archived", got)
			}
			if uses, _ := list(f.Dispatcher.work, "authorizations/"+req.Authorization+"/uses/0"); len(uses) != 0 {
				t.Error("used", uses)
			}
			req.RequestID = "after"
			if r, e := f.Run(req); e != nil || r.Status != "succeeded" {
				t.Fatal(r, e)
			}
		})
	}
}

func bindingOf(t *testing.T, j *jobs.Job) Binding {
	t.Helper()
	x, e := decodeRun(j)
	must(t, e)
	return x.Binding
}
