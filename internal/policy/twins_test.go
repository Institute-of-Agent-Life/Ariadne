package policy

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A synthetic study to practise on, and the real one with the same id.
var practice, real = refs.Study{ID: "study", Synthetic: true}, refs.Study{ID: "study"}

type twins struct {
	*jobs.Store
	agent string
}

// openTwins has a task and an object in both studies. The task is named after
// the directory of its study.
func openTwins(t *testing.T) twins {
	s := flowStore(t, t.TempDir())
	Attach(s, func(j *jobs.Job) (Object, error) { return twinObject(strings.Contains(j.TaskID, "synthetic")), nil })
	w := twins{s, testIdentity(t, s, Executor{Model: Model{Vendor: "one", Name: "a"}}).Fingerprint()}
	requireOK(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"a/model_call": 0}}, true, 0))
	requireOK(t, s.Locked(func() error {
		return errors.Join(
			s.Task(jobs.Task{ID: "synthetic", Study: "study", Synthetic: jobs.Synthetic, Channel: "a"}),
			s.Task(jobs.Task{ID: "real", Study: "study", Synthetic: jobs.Real, Channel: "a"}))
	}))
	return w
}

func twinObject(synthetic bool) Object {
	o := flowObject()
	o.Synthetic, o.Excerpt = jobs.KindOf(synthetic), false
	return o
}

// allowing lets the agent call its model in one study.
func (w twins) allowing(study refs.Study) Policy {
	return Policy{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Channels: map[string]Channel{"a": {w.agent, "trial", "summary"}},
		Grants: []Grant{{ID: "call", Action: "model_call", Fingerprint: w.agent, Object: twinObject(study.Synthetic), ExpiresAt: time.Now().Add(time.Hour)}}}
}

// call sends a model call. What run does happens while the call is running.
func (w twins) call(task, id string, run func()) (*jobs.Job, error) {
	b := jobs.Binding{Kind: "model_turn", TaskID: task, RequestID: id, StepKey: id, OriginStep: id, GrantIDs: []string{"call"}, Executor: w.agent, PolicyVersion: 1, ContextID: "c", ContextSHA256: "hash"}
	return w.ExecuteExternal(b, func(j *jobs.Job) error {
		if e := w.Accept(j.ID, "provider"); e != nil {
			return e
		}
		run()
		return w.FinishExternal(j.ID, jobs.Receipt{Outcome: "stopped"})
	})
}

func TestTwinStudies(t *testing.T) {
	names := map[refs.Study]string{practice: "synthetic", real: "real"}
	for study, other := range map[refs.Study]refs.Study{practice: real, real: practice} {
		t.Run("granted in the "+names[study]+" one", func(t *testing.T) {
			w := openTwins(t)
			requireOK(t, Publish(w.Store, w.allowing(study), true, 0))
			if p, e := Current(w.Store, other); e != nil || p.Version != 0 || len(p.Grants) != 0 {
				t.Fatal(p, e)
			}
			if j, e := w.call(names[other], "before", func() { t.Error("the grant serves the other study") }); !errors.Is(e, ErrDenied) {
				t.Fatal(j, e)
			}
			// What one withdraws while both are at work, the other keeps.
			withdraw := func() {
				none := w.allowing(study)
				none.Grants = nil
				requireOK(t, Publish(w.Store, none, true, 1))
				for id, stopped := range map[string]bool{"own": true, "after": false} {
					j, e := w.Get(jobs.ID(id))
					requireOK(t, e)
					if j.Exec != "started" || (j.Note == "授予已撤销") != stopped || j.StopRequested != stopped {
						t.Error(id, j.Exec, j.Note)
					}
				}
			}
			_, e := w.call(names[study], "own", func() {
				requireOK(t, Publish(w.Store, w.allowing(other), true, 0))
				_, e := w.call(names[other], "after", withdraw)
				requireOK(t, e)
			})
			requireOK(t, e)
			for of, n := range map[refs.Study]int{study: 1, other: 0} {
				if list, e := Withdrawn(w.Store, of); e != nil || len(list) != n {
					t.Fatal(names[of], list, e)
				}
			}
		})
	}
	t.Run("publish", func(t *testing.T) {
		w := openTwins(t)
		mixed := w.allowing(real)
		mixed.Grants[0].Object.Synthetic = jobs.Synthetic
		if e := Publish(w.Store, mixed, true, 0); !errors.Is(e, ErrDenied) {
			t.Fatal("a grant for the other study", e)
		}
		p := w.allowing(real)
		p.Synthetic = jobs.Unsaid
		unsaid(t, Publish(w.Store, p, true, 0), "策略")
		p = w.allowing(real)
		p.Grants[0].Object.Synthetic = jobs.Unsaid
		unsaid(t, Publish(w.Store, p, true, 0), "call")
	})
	t.Run("authorize", func(t *testing.T) {
		w := openTwins(t)
		j := &jobs.Job{Binding: jobs.Binding{Kind: "model_turn", GrantIDs: []string{"call"}, Executor: w.agent, PolicyVersion: 1}}
		for name, change := range map[string]func(*Policy){
			"own":                          func(*Policy) {},
			"a policy for the other study": func(p *Policy) { p.Synthetic = jobs.Real },
			"a grant for the other study":  func(p *Policy) { p.Grants[0].Object.Synthetic = jobs.Real },
			"a grant that does not say":    func(p *Policy) { p.Grants[0].Object.Synthetic = jobs.Unsaid },
		} {
			p := w.allowing(practice)
			p.Version = 1
			change(&p)
			if _, e := p.Authorize(j, twinObject(true), "model_call"); (e == nil) != (name == "own") {
				t.Error(name, e)
			}
		}
	})
	t.Run("unfinished", func(t *testing.T) {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		w.Fault = func(stage string) error {
			if stage == "policy-pending" {
				return errors.New("cut")
			}
			return nil
		}
		if e := Publish(w.Store, w.allowing(practice), true, 0); e == nil {
			t.Fatal("not cut")
		}
		bare := &jobs.Store{Root: w.Root} // does not finish it
		if _, e := Current(bare, practice); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(e)
		}
		if p, e := Current(bare, real); e != nil || p.Version != 1 {
			t.Fatal(p, e)
		}
	})
}

func unsaid(t *testing.T, e error, record string) {
	t.Helper()
	var x *jobs.UnsaidError
	if !errors.As(e, &x) || !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), record) {
		t.Fatalf("want a refusal that names %s, got %v", record, e)
	}
}

// rewrite changes a stored record, as if an earlier version had written it.
func rewrite(t *testing.T, s *jobs.Store, from, to string, change func(map[string]any)) {
	t.Helper()
	raw, e := s.Root.ReadFile(from)
	requireOK(t, e)
	var x map[string]any
	requireOK(t, json.Unmarshal(raw, &x))
	change(x)
	requireOK(t, s.Locked(func() error { return s.SaveLocked(to, x) }))
}

// The directory of an earlier policy does not say whose it is. Once the
// researcher has named it, its versions belong to that study.
func TestEarlierPolicy(t *testing.T) {
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	rewrite(t, w.Store, "policy/study@synthetic/v1.json", "policy/study/v1.json", func(p map[string]any) {
		delete(p, "synthetic")
		delete(p, "listed")
		delete(p["grants"].([]any)[0].(map[string]any)["object"].(map[string]any), "synthetic")
	})
	for _, study := range []refs.Study{practice, real} {
		if _, e := Current(w.Store, study); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), "policy/study ") {
			t.Fatal(study, e)
		}
	}
	if _, e := w.call("synthetic", "a", func() { t.Error("sent") }); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal(e)
	}
	// It is in the way of nobody else.
	if p, e := Current(w.Store, refs.Study{ID: "another"}); e != nil || p.Version != 0 {
		t.Fatal(p, e)
	}
	requireOK(t, w.Root.Rename("policy/study", "policy/study@real"))
	p, e := Current(w.Store, real)
	if e != nil || p.Version != 1 || p.Synthetic != jobs.Real || p.Grants[0].Object.Synthetic != jobs.Real {
		t.Fatal(p, e)
	}
	_, e = w.call("real", "b", func() {})
	requireOK(t, e)
	// One that says what it is cannot be moved to the other study.
	raw, e := w.Root.ReadFile("policy/study@synthetic/v1.json")
	requireOK(t, e)
	requireOK(t, w.Root.WriteFile("policy/study@real/v1.json", raw, 0600))
	if _, e = Current(w.Store, real); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
}

// A version that is gone does not bring back the one before, nor does it look as if
// nothing had been published yet.
func TestLostVersion(t *testing.T) {
	for _, lost := range []string{"policy/study@synthetic/v2.json", "policy/study@synthetic"} {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		none := w.allowing(practice)
		none.Grants = nil
		requireOK(t, Publish(w.Store, none, true, 1))
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		if _, e := Current(w.Store, practice); e != nil {
			t.Fatal(e)
		}
		requireOK(t, w.Root.RemoveAll(lost))
		if p, e := Current(w.Store, practice); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), "policy/study@synthetic/v2.json") || len(p.Grants) != 0 {
			t.Error(lost, p, e)
		}
		if _, e := w.call("synthetic", "after", func() { t.Error("sent with a grant that was withdrawn") }); !errors.Is(e, jobs.ErrUnverified) {
			t.Error(lost, e)
		}
		for base := range 3 {
			if e := Publish(w.Store, none, true, base); !errors.Is(e, jobs.ErrUnverified) {
				t.Error(lost, "published over it", base, e)
			}
		}
		if p, e := Current(w.Store, real); e != nil || p.Version != 1 {
			t.Error(lost, p, e)
		}
	}
}

// Without the list nobody knows what was published last. Only a workspace from
// before there was one goes on as it is.
func TestLostList(t *testing.T) {
	another := refs.Study{ID: "another"}
	for what, damage := range map[string]func(twins){
		"gone":            func(w twins) { requireOK(t, w.Root.Remove(latestFile)) },
		"null":            func(w twins) { requireOK(t, w.Root.WriteFile(latestFile, []byte("null"), 0600)) },
		"half":            func(w twins) { requireOK(t, w.Root.WriteFile(latestFile, []byte(`{"study@`), 0600)) },
		"without a study": func(w twins) { requireOK(t, w.Root.WriteFile(latestFile, []byte(`{"study@real":1}`), 0600)) },
		"an earlier one": func(w twins) {
			requireOK(t, w.Root.WriteFile(latestFile, []byte(`{"study@real":1,"study@synthetic":1}`), 0600))
		},
		"with the version": func(w twins) {
			requireOK(t, errors.Join(w.Root.Remove(latestFile), w.Root.Remove("policy/study@synthetic/v2.json")))
		},
	} {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		none := w.allowing(practice)
		none.Grants = nil
		requireOK(t, Publish(w.Store, none, true, 1))
		damage(w)
		for range 2 {
			if p, e := Current(w.Store, practice); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), latestFile) || strings.Contains(e.Error(), "real") || len(p.Grants) != 0 {
				t.Error(what, p, e)
			}
		}
		if _, e := w.call("synthetic", "after", func() { t.Error("sent") }); !errors.Is(e, jobs.ErrUnverified) {
			t.Error(what, e)
		}
		for base := range 3 {
			if e := Publish(w.Store, none, true, base); !errors.Is(e, jobs.ErrUnverified) {
				t.Error(what, "published over it", base, e)
			}
		}
		// The list still speaks for the others if it can be read.
		for _, study := range []refs.Study{real, another} {
			if _, e := Current(w.Store, study); (e == nil) != (what == "without a study" || what == "an earlier one") {
				t.Error(what, study, e)
			}
		}
	}
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	rewrite(t, w.Store, "policy/study@synthetic/v1.json", "policy/study@synthetic/v1.json", func(p map[string]any) { delete(p, "listed") })
	requireOK(t, w.Root.Remove(latestFile))
	if p, e := Current(w.Store, practice); e != nil || p.Version != 1 {
		t.Fatal("from before", p, e)
	}
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
	requireOK(t, w.Root.Remove("policy/study@synthetic/v2.json"))
	if _, e := Current(w.Store, practice); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal("not listed", e)
	}
}

// The version and the list are two files. Whatever comes between them, the next one
// to publish or to work finishes it, and until then the old grant is not used.
func TestPublicationCutOff(t *testing.T) {
	cut := errors.New("cut")
	for _, first := range []bool{true, false} {
		for _, stage := range []string{"policy-pending", "policy-version", "policy-stopped", "policy-complete"} {
			w := openTwins(t)
			requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
			base := 0
			if first { // of all, so there is no list yet
				requireOK(t, w.Root.RemoveAll("policy/study@real"))
				requireOK(t, w.Root.Remove(latestFile))
			} else {
				requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
				base = 1
			}
			next := w.allowing(practice)
			if !first {
				next.Grants = nil
			}
			bare := &jobs.Store{Root: w.Root} // cannot finish it
			interrupt := func() {
				w.Fault = func(at string) error {
					if at == stage {
						return cut
					}
					return nil
				}
				e := Publish(w.Store, next, true, base)
				w.Fault = nil
				if (e != nil) != (stage != "policy-stopped" || !first) {
					t.Fatal(first, stage, e)
				}
				if p, now := Current(bare, practice); e != nil && (!errors.Is(now, jobs.ErrUnverified) || len(p.Grants) != 0) {
					t.Fatal(first, stage, p, now)
				}
				if p, e := Current(bare, real); e != nil || (p.Version == 0) != first {
					t.Fatal(first, stage, p, e)
				}
			}
			if first {
				interrupt()
			} else if _, e := w.call("synthetic", "running", interrupt); e != nil {
				t.Log(first, stage, e)
			}
			sent := false
			if _, e := w.call("synthetic", "after", func() { sent = true }); sent != first {
				t.Fatal(first, stage, sent, e)
			}
			if p, e := Current(bare, practice); e != nil || p.Version != base+1 || len(p.Grants) != len(next.Grants) {
				t.Fatal(first, stage, p, e)
			}
			requireOK(t, Publish(w.Store, next, true, base+1))
		}
	}
}

// Who only reads can do so while another process publishes.
func TestReadWhilePublishing(t *testing.T) {
	w := openTwins(t)
	done := make(chan error, 1)
	go func() {
		var e error
		for base := 0; base < 30 && e == nil; base++ {
			e = Publish(w.Store, w.allowing(practice), true, base)
		}
		done <- e
	}()
	bare := &jobs.Store{Root: w.Root}
	for last, reads := 0, 0; ; reads++ {
		select {
		case e := <-done:
			requireOK(t, e)
			t.Log(reads)
			return
		default:
		}
		p, e := Current(bare, practice)
		if e != nil && !strings.Contains(e.Error(), "策略發布未完成") || e == nil && p.Version < last {
			t.Fatal(last, p.Version, e)
		}
		if e == nil {
			last = p.Version
		}
		if _, e = Current(bare, real); e != nil {
			t.Fatal(e)
		}
	}
}

// risky has a grant for one approval in the synthetic study. A job pauses there,
// is reviewed and waits for the researcher.
func risky(t *testing.T) (s *jobs.Store, paused func(id string) *jobs.Job, approve func(*jobs.Job) error) {
	s, b, peer := setupFlow(t, "count")
	calls := 0
	run := func(b jobs.Binding) (*jobs.Job, error) { return s.ExecuteExternal(b, flowRun(s, &calls)) }
	return s, func(id string) *jobs.Job {
			t.Helper()
			b.RequestID, b.StepKey, b.OriginStep = id, id, id
			j, e := run(b)
			requireOK(t, e)
			requireOK(t, Review(s, j.ID, peer, flowChecks(s).Identify, run))
			recordAgreement(t, s, j.ID)
			return j
		}, func(j *jobs.Job) error {
			_, e := ResumeExternal(s, j.ID, flowChecks(s), true, "ok", flowRun(s, &calls))
			return e
		}
}

// What was approved in one study does not use up the grant with the same id in
// the other one.
func TestTwinRisk(t *testing.T) {
	for _, synthetic := range []bool{true, false} {
		s, paused, approve := risky(t)
		old := paused("old")
		requireOK(t, approve(old))
		rewrite(t, s, riskFile(old.ID), riskFile(old.ID), func(r map[string]any) { r["object"].(map[string]any)["synthetic"] = synthetic })
		if e := approve(paused("next")); synthetic && !errors.Is(e, jobs.ErrRisk) || !synthetic && e != nil {
			t.Error("the first approval is of a synthetic study:", synthetic, e)
		}
	}
}

// An earlier risk belongs to the study of its task. If that does not say the
// kind either, it is not approved, and it counts as a use of both grants.
func TestEarlierRisk(t *testing.T) {
	for _, known := range []bool{true, false} {
		t.Run(map[bool]string{true: "task says", false: "nothing says"}[known], func(t *testing.T) {
			s, paused, approve := risky(t)
			old := paused("old")
			forget := func() {
				rewrite(t, s, riskFile(old.ID), riskFile(old.ID), func(r map[string]any) { delete(r["object"].(map[string]any), "synthetic") })
				if !known {
					rewrite(t, s, "tasks/task/task.json", "tasks/task/task.json", func(x map[string]any) { delete(x, "synthetic") })
				}
			}
			forget()
			r, e := RiskState(s, old.ID)
			requireOK(t, e)
			if want := map[bool]jobs.StudyKind{true: jobs.Synthetic}[known]; r.Object.Synthetic != want {
				t.Fatal(r.Object.Synthetic)
			}
			e = approve(old)
			if !known {
				unsaid(t, e, riskFile(old.ID))
				return
			}
			requireOK(t, e)
			// The grant allows one, and that was it.
			next := paused("next")
			known = false
			forget()
			e = approve(next)
			unsaid(t, e, riskFile(old.ID))
		})
	}
}
