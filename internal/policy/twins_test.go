package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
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
	rewrite(t, w.Store, "policy/study@synthetic/v1.json", "policy/study@real/v1.json", func(p map[string]any) { delete(p, "listed") })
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

// The files and the list can go back together, to an earlier backup or to nothing.
// Work that went by a later version still tells of it, also when what is kept about
// that work is damaged.
func TestLostVersionThatWorkUsed(t *testing.T) {
	const v1, v2 = "policy/study@synthetic/v1.json", "policy/study@synthetic/v2.json"
	for what, x := range map[string]struct {
		damage  func(t *testing.T, w twins, job *jobs.Job) error
		missing string
	}{
		"an earlier list": {func(t *testing.T, w twins, _ *jobs.Job) error {
			return errors.Join(w.Root.WriteFile(latestFile, []byte(`{"study@synthetic":1}`), 0600), w.Root.Remove(v2))
		}, v2},
		"no list": {func(t *testing.T, w twins, _ *jobs.Job) error {
			rewrite(t, w.Store, v1, v1, func(p map[string]any) { delete(p, "listed") }) // as from before the list
			return errors.Join(w.Root.Remove(latestFile), w.Root.Remove(v2))
		}, v2},
		"nothing at all": {func(t *testing.T, w twins, _ *jobs.Job) error { return w.Root.RemoveAll("policy") }, "第 1、2 版"},
		"a damaged job": {func(t *testing.T, w twins, j *jobs.Job) error {
			return errors.Join(w.Root.RemoveAll("policy"), w.Root.WriteFile("jobs/"+j.ID+"/job.json", []byte("{"), 0600))
		}, "第 1、2 版"},
		"a damaged job without a log": {func(t *testing.T, w twins, j *jobs.Job) error {
			return errors.Join(w.Root.RemoveAll("policy"), w.Root.WriteFile("jobs/"+j.ID+"/job.json", []byte("{"), 0600), w.Root.Remove("events.jsonl"))
		}, "第 1、2 版"},
		"no log": {func(t *testing.T, w twins, j *jobs.Job) error {
			return errors.Join(w.Root.RemoveAll("policy"), w.Root.Remove("events.jsonl"))
		}, "第 1、2 版"},
		"work that does not say the kind": {func(t *testing.T, w twins, j *jobs.Job) error {
			rewrite(t, w.Store, "tasks/synthetic/task.json", "tasks/synthetic/task.json", func(x map[string]any) { delete(x, "synthetic") })
			return errors.Join(w.Root.RemoveAll("policy"), w.Root.Remove("events.jsonl"))
		}, "第 1、2 版"},
	} {
		t.Run(what, func(t *testing.T) {
			w := openTwins(t)
			requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
			requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
			j, e := w.used("synthetic", "one", 2)
			requireOK(t, e)
			requireOK(t, w.Settle(j.ID, "provider", 0))
			whole, e := w.Root.ReadFile("jobs/" + j.ID + "/job.json")
			requireOK(t, e)
			keep, e := w.Root.ReadFile("policy/executors/" + w.agent + ".json")
			requireOK(t, e)
			if p, e := Current(w.Store, practice); e != nil || p.Version != 2 {
				t.Fatal(p, e)
			}
			requireOK(t, x.damage(t, w, j))
			bare := &jobs.Store{Root: w.Root}
			// Without the list nobody knows of the other study either.
			if _, e := w.Root.Stat(latestFile); e != nil {
				if p, e := Current(bare, real); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), latestFile) {
					t.Fatal("looks as if it never had a policy", p, e)
				}
			}
			for range 2 {
				if p, e := Current(bare, practice); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), x.missing) || len(p.Grants) != 0 {
					t.Fatal(p, e)
				}
			}
			requireOK(t, w.Root.MkdirAll("policy/executors", 0700))
			requireOK(t, w.Root.WriteFile("policy/executors/"+w.agent+".json", keep, 0600))
			for base := range 3 {
				if e := Publish(w.Store, w.allowing(practice), true, base); !errors.Is(e, jobs.ErrUnverified) {
					t.Fatal("published over it", base, e)
				}
			}
			lost, e := Lost(w.Store, practice)
			if requireOK(t, e); lost == nil || lost.Last != 2 {
				t.Fatalf("%+v", lost)
			}
			requireOK(t, w.Root.WriteFile("jobs/"+j.ID+"/job.json", whole, 0600))
			requireOK(t, Republish(w.Store, w.allowing(practice), true, 2))
			if p, e := Current(w.Store, practice); e != nil || p.Version != 3 {
				t.Fatal(p, e)
			}
			_, e = w.used("synthetic", "two", 3)
			requireOK(t, e)
		})
	}
	// Work that was refused may name any version, and tells nothing.
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	if _, e := w.used("synthetic", "refused", 7); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
	if p, e := Current(w.Store, practice); e != nil || p.Version != 1 {
		t.Fatal(p, e)
	}
	// One that is missing before the last one brings nothing back.
	w = openTwins(t)
	for base := range 3 {
		requireOK(t, Publish(w.Store, w.allowing(practice), true, base))
		_, e := w.used("synthetic", "by-"+string(rune('a'+base)), base+1)
		requireOK(t, e)
	}
	requireOK(t, w.Root.Remove(v2))
	if p, e := Current(w.Store, practice); e != nil || p.Version != 3 {
		t.Fatal(p, e)
	}
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 3))
}

// Without the list nobody knows what was published last. Only a workspace from
// before there was one goes on as it is.
func TestLostList(t *testing.T) {
	another := refs.Study{ID: "another"}
	for what, damage := range map[string]func(twins){
		"gone": func(w twins) { requireOK(t, w.Root.Remove(latestFile)) },
		"null": func(w twins) { requireOK(t, w.Root.WriteFile(latestFile, []byte("null"), 0600)) },
		"half": func(w twins) { requireOK(t, w.Root.WriteFile(latestFile, []byte(`{"study@`), 0600)) },
		"not a number": func(w twins) {
			requireOK(t, w.Root.WriteFile(latestFile, []byte(`{"study@real":1,"study@synthetic":"2"}`), 0600))
		},
		"half, and no version": func(w twins) {
			requireOK(t, errors.Join(w.Root.WriteFile(latestFile, []byte(`{"study@`), 0600), w.Root.RemoveAll("policy/study@synthetic"), w.Root.RemoveAll("policy/study@real")))
		},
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

// lose publishes three versions for the synthetic study and one for the real one, and
// then takes files away, as an older backup does that has only some of them.
func (w twins) lose(t *testing.T, gone ...string) {
	t.Helper()
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
	none := w.allowing(practice)
	none.Grants = nil
	requireOK(t, Publish(w.Store, none, true, 1))
	requireOK(t, Publish(w.Store, none, true, 2))
	for _, name := range gone {
		requireOK(t, w.Root.Remove(name))
	}
}

// used sends one call that says which version it went by.
func (w twins) used(task, id string, version int) (*jobs.Job, error) {
	b := jobs.Binding{Kind: "model_turn", TaskID: task, RequestID: id, StepKey: id, OriginStep: id, GrantIDs: []string{"call"}, Executor: w.agent, PolicyVersion: version, ContextID: "c", ContextSHA256: "hash"}
	return w.ExecuteExternal(b, func(j *jobs.Job) error {
		return errors.Join(w.Accept(j.ID, "provider"), w.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}))
	})
}

// After a loss the researcher can publish again. The number comes after all that
// anything knows of, and the version says what was gone.
func TestRepublish(t *testing.T) {
	const v1, v2, v3 = "policy/study@synthetic/v1.json", "policy/study@synthetic/v2.json", "policy/study@synthetic/v3.json"
	for what, x := range map[string]struct {
		gone []string
		want jobs.Loss
		says string
		half string // what the list says when only half of the last file is there
	}{
		"the last ones":  {[]string{v2, v3}, jobs.Loss{Last: 3, Missing: []int{2, 3}}, "第 2、3 版遗失或读不懂（" + v2 + "、" + v3 + "）", ""},
		"all of them":    {[]string{v1, v2, v3}, jobs.Loss{Last: 3, Missing: []int{1, 2, 3}}, "第 1、2、3 版", ""},
		"the list":       {[]string{latestFile}, jobs.Loss{Last: 3, List: latestFile}, latestFile + " 遗失、读不懂或已过时，第 3 版之后可能还有", ""},
		"list and last":  {[]string{latestFile, v3}, jobs.Loss{Last: 2, List: latestFile}, "第 2 版之后可能还有", ""},
		"list and all":   {[]string{latestFile, v1, v2, v3}, jobs.Loss{List: latestFile}, "不知道发布过哪些版本", ""},
		"half of a file": {nil, jobs.Loss{Last: 3, Missing: []int{3}}, "第 3 版遗失或读不懂（" + v3 + "）", `{"study@synthetic":3,"study@real":1}`},
		// Its number is taken all the same, though nothing else tells of it.
		"half, and an old list": {nil, jobs.Loss{Last: 3, Missing: []int{3}}, "第 3 版遗失或读不懂（" + v3 + "）", `{"study@synthetic":2,"study@real":1}`},
		"half, and no list":     {[]string{latestFile}, jobs.Loss{Last: 3, Missing: []int{3}, List: latestFile}, "第 3 版", "none"},
	} {
		t.Run(what, func(t *testing.T) {
			w := openTwins(t)
			w.lose(t, x.gone...)
			if x.half != "" {
				requireOK(t, w.Root.WriteFile(v3, []byte("{"), 0600))
			}
			if strings.HasPrefix(x.half, "{") {
				requireOK(t, w.Root.WriteFile(latestFile, []byte(x.half), 0600))
			}
			lost, e := Lost(w.Store, practice)
			requireOK(t, e)
			x.want.Of, x.want.Dir = "研究 study（合成）的策略", "policy/study@synthetic"
			if !reflect.DeepEqual(lost, &x.want) || !strings.Contains(lost.Error(), x.want.Of) || !strings.Contains(lost.Error(), x.says) {
				t.Fatalf("%+v %v", lost, lost)
			}
			next := w.allowing(practice)
			if e := Republish(w.Store, next, false, lost.Last); !errors.Is(e, ErrDenied) {
				t.Fatal("not confirmed", e)
			}
			for base := range 5 {
				if e := Publish(w.Store, next, true, base); e == nil {
					t.Fatal("published over it", base)
				}
				if e := Republish(w.Store, next, true, base); base != lost.Last && !errors.Is(e, jobs.ErrConflict) {
					t.Fatal("from another version", base, e)
				} else if base == lost.Last {
					requireOK(t, e)
					break
				}
			}
			p, e := Current(w.Store, practice)
			requireOK(t, e)
			x.want.Of, x.want.Dir = "", ""
			if p.Version != lost.Last+1 || !reflect.DeepEqual(p.Repaired, &x.want) || len(p.Grants) != 1 {
				t.Fatalf("%+v", p)
			}
			_, e = w.used("synthetic", "after", p.Version)
			requireOK(t, e)
			if raw, _ := w.Root.ReadFile(v3); x.half != "" && string(raw) != "{" {
				t.Fatal("one number for two contents", string(raw))
			}
			// From here on it is as before.
			requireOK(t, Publish(w.Store, next, true, p.Version))
			if p, e = Current(w.Store, practice); e != nil || p.Version != lost.Last+2 || p.Repaired != nil {
				t.Fatalf("%+v %v", p, e)
			}
			if e := Republish(w.Store, next, true, p.Version); !errors.Is(e, jobs.ErrConflict) {
				t.Fatal("nothing is missing", e)
			}
			// What was in a lost list for the other study is still not known.
			if _, e := Current(w.Store, real); (e == nil) != (x.want.List == "") {
				t.Fatal(e)
			}
		})
	}
}

// Ended work knows of versions too, so none of them stands for two contents.
func TestRepublishAfterWork(t *testing.T) {
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
	ended, e := w.used("synthetic", "ended", 2)
	requireOK(t, e)
	requireOK(t, w.Settle(ended.ID, "provider", 0)) // nobody waits for it any more
	for base := range 4 {
		requireOK(t, Publish(w.Store, w.allowing(real), true, base))
	}
	_, e = w.used("real", "other", 4)
	requireOK(t, e)
	requireOK(t, errors.Join(w.Root.Remove(latestFile), w.Root.Remove("policy/study@synthetic/v2.json")))
	lost, e := Lost(w.Store, practice)
	if requireOK(t, e); lost.Last != 2 || !slices.Equal(lost.Missing, []int{2}) || lost.Unread != nil {
		t.Fatalf("%+v", lost)
	}
	// Work that nothing tells of any more may know of a later one, and the version says so.
	requireOK(t, errors.Join(w.Root.WriteFile("jobs/"+ended.ID+"/job.json", []byte("{"), 0600), w.Root.Remove("events.jsonl"), w.Root.Remove("requests/ended.json")))
	if lost, e = Lost(w.Store, practice); e != nil || lost.Last != 1 || !slices.Equal(lost.Unread, []string{ended.ID}) || !strings.Contains(lost.Error(), "有 1 项工作读不出") {
		t.Fatalf("%+v %v", lost, e)
	}
	requireOK(t, Republish(w.Store, w.allowing(practice), true, 1))
	if p, e := Current(w.Store, practice); e != nil || p.Version != 2 || !slices.Equal(p.Repaired.Unread, []string{ended.ID}) {
		t.Fatalf("%+v %v", p, e)
	}
}

// All work of the study stops, even if the same is granted again. That of the other
// study goes on.
func TestRepublishStopsWork(t *testing.T) {
	for _, lost := range []bool{true, false} {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		_, e := w.call("synthetic", "own", func() {
			_, e := w.call("real", "other", func() {
				again := Publish
				if lost {
					again = Republish
					requireOK(t, w.Root.WriteFile("policy/study@synthetic/v1.json", nil, 0600))
				}
				// Whose work it is stands in its task, also while what it holds is lost.
				held := "jobs/" + jobs.ID("other") + "/commitment.json"
				requireOK(t, w.Root.Rename(held, held+".away"))
				requireOK(t, again(w.Store, w.allowing(practice), true, 1))
				requireOK(t, w.Root.Rename(held+".away", held))
				for id, stopped := range map[string]bool{"own": lost, "other": false} {
					j, e := w.Get(jobs.ID(id))
					if requireOK(t, e); j.Exec != "started" || j.StopRequested != stopped {
						t.Error(lost, id, j.Exec, j.StopRequested)
					}
				}
			})
			requireOK(t, e)
		})
		requireOK(t, e)
	}
	// The files are all there when only the list is gone, and still nothing goes on.
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	_, e := w.call("synthetic", "own", func() {
		requireOK(t, w.Root.Remove(latestFile))
		requireOK(t, Republish(w.Store, w.allowing(practice), true, 1))
		if j, e := w.Get(jobs.ID("own")); e != nil || !j.StopRequested {
			t.Error("kept", e)
		}
	})
	requireOK(t, e)
}

// Work on this machine needs no grant, so a change of the policy leaves it alone.
// After a loss it stops like all the rest.
func TestRepublishStopsLocalWork(t *testing.T) {
	for _, lost := range []bool{true, false} {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		begin := func(task, kind, state string) string {
			id := task + "-" + kind + "-" + state
			w.Fault = func(at string) error {
				if state == "reserved" && at == "reserved" {
					return errors.New("cut")
				}
				return nil
			}
			b := jobs.Binding{Kind: kind, Executor: Local(), TaskID: task, RequestID: id, StepKey: id, OriginStep: id}
			of := jobs.Task{ID: task, Study: "study", Synthetic: jobs.KindOf(task == "synthetic-local"), Channel: "local"}
			e := w.Locked(func() error { _, _, e := w.Begin(b, of, "", 1, nil); return e })
			if w.Fault = nil; (e != nil) != (state == "reserved") {
				t.Fatal(id, e)
			}
			file := "jobs/" + jobs.ID(id) + "/job.json"
			if state == "started" {
				rewrite(t, w.Store, file, file, func(j map[string]any) { j["exec"] = "started" })
			}
			if j, e := w.Get(jobs.ID(id)); e != nil || j.Exec != state {
				t.Fatal(id, j, e)
			}
			return id
		}
		var ids []string
		for _, task := range []string{"synthetic-local", "real-local"} {
			for _, kind := range []string{"preview", "run"} {
				for _, state := range []string{"reserved", "intent", "started"} {
					ids = append(ids, begin(task, kind, state))
				}
			}
		}
		// These tasks name no study, and the work is older than metering. What it reads
		// still tells of two of them.
		nameless := map[string]bool{"nameless-synthetic": lost, "nameless-real": false, "nameless": lost}
		legacy := []string{}
		for task := range nameless {
			b := jobs.Binding{Kind: "preview", Executor: Local(), TaskID: task, RequestID: task, StepKey: task, OriginStep: task}
			requireOK(t, w.Locked(func() error { _, _, e := w.Begin(b, jobs.Task{ID: task}, "", 1, nil); return e }))
			legacy = append(legacy, jobs.ID(task))
		}
		for _, id := range legacy {
			requireOK(t, errors.Join(w.Root.Remove("jobs/"+id+"/commitment.json"), w.Root.RemoveAll("budget/reservations/"+id+".json")))
		}
		rewrite(t, w.Store, "budget/metering.json", "budget/metering.json", func(m map[string]any) { m["legacy"] = legacy })
		read := w.ResourceObject
		w.ResourceObject = func(j *jobs.Job) (json.RawMessage, error) {
			if j.TaskID == "nameless" {
				return nil, ErrDenied
			}
			return read(j)
		}
		again := Publish
		if lost {
			again = Republish
			requireOK(t, w.Root.WriteFile("policy/study@synthetic/v1.json", nil, 0600))
		}
		requireOK(t, again(w.Store, w.allowing(practice), true, 1))
		for _, id := range ids {
			j, e := w.Get(jobs.ID(id))
			requireOK(t, e)
			stopped := j.StopRequested || j.Terminal()
			if stopped != (lost && strings.HasPrefix(id, "synthetic")) || strings.HasSuffix(id, "reserved") && stopped != j.Terminal() {
				t.Error(lost, id, j.Exec, j.Outcome, j.StopRequested)
			}
		}
		for task, want := range nameless {
			if j, e := w.Get(jobs.ID(task)); e != nil || (j.StopRequested || j.Terminal()) != want {
				t.Error(lost, task, j, e)
			}
		}
	}
}

// What was used under a version that is gone still counts, by what the work itself
// kept, and in its own study only. It brings no grant back.
func TestUsesOfLostVersion(t *testing.T) {
	const v1 = "policy/study@synthetic/v1.json"
	count := func(w twins, study refs.Study, want int) {
		t.Helper()
		if x, e := budget.Status(w.Store, study, "a"); e != nil || x.Count != want {
			t.Fatal(study, x, e)
		}
	}
	for _, half := range []bool{false, true} {
		w := openTwins(t)
		requireOK(t, budget.Publish(w.Store, budget.Config{Prices: map[string]int64{"a/model_call": 5}, Studies: map[string]budget.Limits{"study@synthetic": {Count: 2}, "study@real": {Count: 9}}}, true, 1))
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		j, e := w.used("synthetic", "old", 1)
		requireOK(t, e)
		requireOK(t, w.Settle(j.ID, "provider", 5))
		count(w, practice, 1)
		if half {
			requireOK(t, w.Root.WriteFile(v1, []byte("{"), 0600))
		} else {
			requireOK(t, w.Root.Remove(v1))
		}
		requireOK(t, w.Recover()) // the program has to start, so that somebody can publish again
		count(w, real, 0)
		_, e = w.used("real", "other", 1)
		requireOK(t, e)
		if half {
			// The file is there and says something else, until the researcher has seen that.
			if _, e := budget.Status(w.Store, practice, "a"); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), v1) {
				t.Fatal(e)
			}
		} else {
			count(w, practice, 1)
		}
		if _, e = w.used("synthetic", "too-early", 1); !errors.Is(e, jobs.ErrUnverified) && !errors.Is(e, ErrDenied) {
			t.Fatal(e)
		}
		requireOK(t, Republish(w.Store, w.allowing(practice), true, 1))
		requireOK(t, w.Recover())
		count(w, practice, 1)
		if _, e = w.used("synthetic", "by-the-old-one", 1); !errors.Is(e, ErrDenied) {
			t.Fatal("the lost version still grants", e)
		}
		_, e = w.used("synthetic", "new", 2)
		requireOK(t, e)
		count(w, practice, 2)
		if _, e = w.used("synthetic", "over", 2); !errors.Is(e, budget.ErrLimit) {
			t.Fatal(e)
		}
		requireOK(t, w.Recover())
		count(w, practice, 2)
	}
	// A version that is there but does not fit the work is damage, and stays so.
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	j, e := w.used("synthetic", "old", 1)
	requireOK(t, e)
	requireOK(t, w.Settle(j.ID, "provider", 0))
	rewrite(t, w.Store, v1, v1, func(p map[string]any) {
		p["channels"].(map[string]any)["a"].(map[string]any)["executor_fingerprint"] = strings.Repeat("0", 64)
	})
	if _, e := budget.Status(w.Store, practice, "a"); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), "commitment.json") {
		t.Fatal(e)
	}
	// Work that has not ended may still cost something, so it is not let off.
	w = openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
	_, e = w.call("synthetic", "open", func() {
		requireOK(t, w.Root.Remove(v1))
		if _, e := budget.Status(w.Store, practice, "a"); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), v1) {
			t.Fatal(e)
		}
		requireOK(t, w.Recover())
		count(w, real, 0)
		requireOK(t, Republish(w.Store, w.allowing(practice), true, 1))
	})
	requireOK(t, e)
	requireOK(t, w.Settle(jobs.ID("open"), "provider", 0))
	count(w, practice, 1)
}

// A publication that was cut off is finished, also if a loss came before it or in
// the middle.
func TestRepublishCutOff(t *testing.T) {
	cut := errors.New("cut")
	for _, lost := range []bool{true, false} {
		for _, stage := range []string{"policy-pending", "policy-version", "policy-complete"} {
			for _, then := range [][]string{nil, {latestFile}, {"policy/study@synthetic/v1.json", "policy/study@synthetic/v2.json"}} {
				w := openTwins(t)
				w.lose(t)
				base, publish := 3, Publish
				if lost {
					publish = Republish
					requireOK(t, w.Root.Remove("policy/study@synthetic/v3.json"))
				}
				w.Fault = func(at string) error {
					if at == stage {
						return cut
					}
					return nil
				}
				if e := publish(w.Store, w.allowing(practice), true, base); !errors.Is(e, cut) {
					t.Fatal(e)
				}
				w.Fault = nil
				for _, name := range then {
					requireOK(t, w.Root.Remove(name))
				}
				requireOK(t, w.Locked(func() error { return nil }))
				p, e := Current(w.Store, practice)
				if e != nil || p.Version != 4 || (p.Repaired != nil) != lost || len(p.Grants) != 1 {
					t.Fatalf("%v %s %v %+v %v", lost, stage, then, p, e)
				}
				requireOK(t, Publish(w.Store, w.allowing(practice), true, 4))
			}
		}
	}
	// One from an older backup does not pass for the last one.
	w := openTwins(t)
	w.Fault = func(at string) error {
		if at == "policy-pending" {
			return cut
		}
		return nil
	}
	if e := Publish(w.Store, w.allowing(practice), true, 0); !errors.Is(e, cut) {
		t.Fatal(e)
	}
	w.Fault = nil
	requireOK(t, w.Root.WriteFile(latestFile, []byte(`{"study@synthetic":3}`), 0600))
	if e := w.Locked(func() error { return nil }); !errors.Is(e, jobs.ErrConflict) || !strings.Contains(e.Error(), "已经有第 3 版") {
		t.Fatal(e)
	}
	// Nor is a version made again that work went by and that is gone.
	w = openTwins(t)
	w.Fault = func(at string) error {
		if at == "policy-pending" {
			return errors.New("cut")
		}
		return nil
	}
	if Publish(w.Store, w.allowing(practice), true, 0) == nil {
		t.Fatal("not cut")
	}
	w.Fault = nil
	begun, e := w.Root.ReadFile(pendingFile)
	requireOK(t, e)
	_, e = w.used("synthetic", "one", 1)
	requireOK(t, e)
	requireOK(t, errors.Join(w.Root.WriteFile(pendingFile, begun, 0600), w.Root.Remove("policy/study@synthetic/v1.json")))
	if e := w.Locked(func() error { return nil }); !errors.Is(e, jobs.ErrConflict) || !strings.Contains(e.Error(), "已经有第 1 版") {
		t.Fatal(e)
	}
}

// The only study there is, so without the list nothing else tells that there were
// versions. What the researcher confirmed says it itself.
func TestRepublishCutOffAlone(t *testing.T) {
	for _, stage := range []string{"policy-pending", "policy-version", "policy-stopped", "policy-complete"} {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		stops := 0
		cut := func() {
			requireOK(t, w.Root.Remove("policy/study@synthetic/v1.json"))
			w.Fault = func(at string) error {
				if at == stage {
					return errors.New("cut")
				}
				return nil
			}
			if Republish(w.Store, w.allowing(practice), true, 1) == nil {
				t.Fatal("not cut")
			}
			w.Fault = func(at string) error {
				if at == "policy-stopped" {
					stops++
				}
				return nil
			}
			requireOK(t, w.Root.RemoveAll(latestFile))
			for range 2 { // starts of the program
				if e := w.Recover(); e != nil {
					t.Fatal(stage, e)
				}
				p, e := Current(w.Store, practice)
				if e != nil || p.Version != 2 || p.Repaired == nil || p.Repaired.Last != 1 {
					t.Fatalf("%s %+v %v", stage, p, e)
				}
			}
		}
		if _, e := w.call("synthetic", "running", cut); e != nil {
			t.Log(stage, e)
		}
		if want := map[bool]int{true: 1}[stage == "policy-pending" || stage == "policy-version"]; stops != want {
			t.Error(stage, "stopped again", stops)
		}
		if j, e := w.Get(jobs.ID("running")); e != nil || !j.StopRequested {
			t.Error(stage, "goes on", e)
		}
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 2))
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

// A version that is not the one that the researcher confirmed is not put in force.
func TestPublicationChanged(t *testing.T) {
	const name = "policy/study@synthetic/v1.json"
	w := openTwins(t)
	w.Fault = func(at string) error {
		if at == "policy-version" {
			return errors.New("cut")
		}
		return nil
	}
	if Publish(w.Store, w.allowing(practice), true, 0) == nil {
		t.Fatal("not cut off")
	}
	w.Fault = nil
	raw, e := w.Root.ReadFile(name)
	requireOK(t, e)
	other := bytes.Replace(raw, []byte(`"summary"`), []byte(`"restricted"`), 1)
	if bytes.Equal(raw, other) {
		t.Fatal(string(raw))
	}
	requireOK(t, w.Root.WriteFile(name, other, 0600))
	for range 2 {
		if _, e := w.call("synthetic", "after", func() { t.Error("sent") }); !errors.Is(e, jobs.ErrConflict) {
			t.Fatal(e)
		}
	}
	if p, e := Current(&jobs.Store{Root: w.Root}, practice); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal(p, e)
	}
}

// Who only reads can do so while another process publishes.
func TestReadWhilePublishing(t *testing.T) {
	for _, x := range []struct {
		seen []standing
		want standing
	}{
		{[]standing{{listed: 1, unlisted: true}, {listed: 2, unlisted: true}, {listed: 3, files: []int{3}}}, standing{listed: 3}},
		{[]standing{{listed: 1, unlisted: true}, {listed: 1, unlisted: true}}, standing{listed: 1, unlisted: true}},
		{[]standing{{listed: 2, files: []int{1}}, {listed: 2, files: []int{1, 2}}}, standing{listed: 2}},
	} {
		got, e := settled(func() (now standing, e error) {
			now, x.seen = x.seen[0], x.seen[1:]
			return now, nil
		})
		if e != nil || len(x.seen) != 0 || got.listed != x.want.listed || got.unlisted != x.want.unlisted {
			t.Fatalf("%+v %+v %v", got, x, e)
		}
	}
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
	for how, known := range map[string]bool{"task says": true, "its base run says": true, "nothing says": false} {
		t.Run(how, func(t *testing.T) {
			s, paused, approve := risky(t)
			if based := how == "its base run says"; based {
				known = false
				s.Identify = func(of jobs.Task) jobs.Task { of.Synthetic = jobs.Synthetic; return of }
				defer func() { s.Identify = nil }()
			}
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
			known = how != "nothing says"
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
			known, s.Identify = false, nil
			forget()
			e = approve(next)
			unsaid(t, e, riskFile(old.ID))
		})
	}
}
