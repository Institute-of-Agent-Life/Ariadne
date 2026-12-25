package policy

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// silence takes away all that says by which version some work went.
func (w twins) silence(t *testing.T, j *jobs.Job) {
	t.Helper()
	for _, name := range []string{"jobs/" + j.ID + "/job.json", "requests/" + j.RequestID + ".json", "active/" + j.ID} {
		if e := w.Root.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
	}
	log, e := w.Root.ReadFile("events.jsonl")
	requireOK(t, e)
	if !strings.Contains(string(log), j.ID) {
		t.Fatal(string(log))
	}
	requireOK(t, w.Root.WriteFile("events.jsonl", []byte(strings.ReplaceAll(string(log), `"job_id":"`+j.ID+`"`, `"job_id":""`)), 0600))
}

// ended is a call that was paid for.
func (w twins) ended(t *testing.T, task, id string, version int) *jobs.Job {
	t.Helper()
	j, e := w.used(task, id, version)
	requireOK(t, e)
	requireOK(t, w.Settle(j.ID, "provider", 0))
	return j
}

// begin starts work that some process holds, so that no other program ends it.
func (w twins) begin(t *testing.T, id string, version int) {
	t.Helper()
	b := jobs.Binding{Kind: "preview", TaskID: "synthetic-local", RequestID: id, StepKey: id, OriginStep: id, Executor: Local()}
	of := jobs.Task{ID: "synthetic-local", Study: "study", Synthetic: jobs.Synthetic, Channel: "local"}
	if !strings.HasPrefix(id, "local") {
		b.Kind, b.TaskID, b.Executor, b.PolicyVersion = "model_turn", "synthetic", w.agent, version
		b.GrantIDs, b.ContextID, b.ContextSHA256 = []string{"call"}, "c", "hash"
		of = jobs.Task{ID: "synthetic", Study: "study", Synthetic: jobs.Synthetic, Channel: "a"}
	}
	requireOK(t, w.Locked(func() error { _, _, e := w.Begin(b, of, "", 1, nil); return e }))
	if b.Kind == "model_turn" {
		requireOK(t, w.Accept(jobs.ID(id), "provider"))
	}
	f, e := w.Root.OpenFile("jobs/"+jobs.ID(id)+"/run.lock", os.O_CREATE|os.O_RDWR, 0600)
	requireOK(t, e)
	requireOK(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	t.Cleanup(func() { errors.Join(syscall.Flock(int(f.Fd()), syscall.LOCK_UN), f.Close()) })
}

// reopened is the same workspace in another program, which has not seen anything of it.
func (w twins) reopened(t *testing.T) twins {
	t.Helper()
	dir := t.TempDir() + "/again"
	requireOK(t, os.Symlink(w.Root.Name(), dir))
	root, e := os.OpenRoot(dir)
	requireOK(t, e)
	t.Cleanup(func() { root.Close() })
	s := &jobs.Store{Root: root}
	Attach(s, func(j *jobs.Job) (Object, error) { return twinObject(j.TaskID != "real"), nil })
	return twins{s, w.agent}
}

func names(t *testing.T, e error, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if e == nil || !strings.Contains(e.Error(), part) {
			t.Fatalf("want %q in: %v", part, e)
		}
	}
}

// Work that does not say its version may know of a later one than anybody else. So no
// publication goes on before the researcher has seen that.
func TestUnreadWork(t *testing.T) {
	for _, warm := range []bool{true, false} {
		w := openTwins(t)
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
		requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
		j := w.ended(t, "synthetic", "ended", 2)
		file := "jobs/" + j.ID + "/job.json"
		whole, e := w.Root.ReadFile(file)
		requireOK(t, e)
		request, e := w.Root.ReadFile("requests/ended.json")
		requireOK(t, e)
		log, e := w.Root.ReadFile("events.jsonl")
		requireOK(t, e)

		// As long as one record of it says the version, nothing is wrong.
		requireOK(t, w.Root.WriteFile(file, []byte("{"), 0600))
		if gone, e := Lost(w.Store, practice); gone != nil || e != nil {
			t.Fatal("the log says it", gone, e)
		}
		requireOK(t, w.Root.Remove("events.jsonl"))
		if gone, e := Lost(w.Store, practice); gone != nil || e != nil {
			t.Fatal("the request says it", gone, e)
		}
		requireOK(t, w.Root.WriteFile("events.jsonl", log, 0600))
		w.silence(t, j)
		w = w.reopened(t)

		for study, version := range map[refs.Study]int{practice: 2, real: 1} {
			e := Publish(w.Store, w.allowing(study), true, version)
			if !errors.Is(e, jobs.ErrUnverified) {
				t.Fatal("published", e)
			}
			names(t, e, j.ID)
			// What is in force stays so.
			if p, e := Current(w.Store, study); e != nil || p.Version != version {
				t.Fatal(p, e)
			}
		}
		if warm { // what this process found out before does not outlive the repair
			requireOK(t, w.Root.WriteFile(file, whole, 0600))
			requireOK(t, Publish(w.Store, w.allowing(practice), true, 2))
			continue
		}
		requireOK(t, w.Root.WriteFile("requests/ended.json", request, 0600))
		if gone, e := Lost(w.Store, practice); gone != nil || e != nil {
			t.Fatal(gone, e)
		}
		requireOK(t, w.Root.Remove("requests/ended.json"))
		w = w.reopened(t)
		if gone, e := Lost(w.Store, practice); e != nil || gone == nil || gone.Last != 2 || gone.Missing != nil || !slices.Equal(gone.Unread, []string{j.ID}) {
			t.Fatalf("%+v %v", gone, e)
		}
		_, e = w.call("synthetic", "open", func() {
			requireOK(t, Republish(w.Store, w.allowing(practice), true, 2))
			if j, e := w.Get(jobs.ID("open")); e != nil || !j.StopRequested {
				t.Error("goes on", e)
			}
		})
		requireOK(t, e)
		p, e := Current(w.Store, practice)
		if e != nil || p.Version != 3 || !slices.Equal(p.Repaired.Unread, []string{j.ID}) {
			t.Fatalf("%+v %v", p, e)
		}
		// It is in the way of no other publication, now and later.
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 3))
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 4))
		// The other study has not said anything about it yet.
		if e := Publish(w.Store, w.allowing(real), true, 1); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(e)
		}
	}
}

// unkind makes a task one from before the kind of its study was recorded, in the log
// as well. What was set aside for its work says it, or does not either.
func (w twins) unkind(t *testing.T, task string, held bool, work ...*jobs.Job) {
	t.Helper()
	forget := func(x map[string]any) { delete(x, "synthetic") }
	rewrite(t, w.Store, "tasks/"+task+"/task.json", "tasks/"+task+"/task.json", forget)
	for _, j := range work {
		if name := "jobs/" + j.ID + "/commitment.json"; held {
			rewrite(t, w.Store, name, name, forget)
		}
	}
	log, e := w.Root.ReadFile("events.jsonl")
	requireOK(t, e)
	lines := strings.SplitAfter(string(log), "\n")
	for i, line := range lines {
		if strings.Contains(line, `"type":"task"`) && strings.Contains(line, `"task_id":"`+task+`"`) {
			lines[i] = strings.Replace(line, `"synthetic":true,`, "", 1)
			if lines[i] == line {
				t.Fatal(line)
			}
		}
	}
	requireOK(t, w.Root.WriteFile("events.jsonl", []byte(strings.Join(lines, "")), 0600))
}

// Old work of one study does not pass for that of the other as long as anything tells
// the two apart.
func TestVersionsOfOldWork(t *testing.T) {
	const v1, v2 = "policy/study@synthetic/v1.json", "policy/study@synthetic/v2.json"
	for _, how := range []string{"its base run says", "what was set aside says", "nothing says"} {
		for _, log := range []bool{true, false} {
			for _, warm := range []bool{true, false} {
				w := openTwins(t)
				requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
				none := w.allowing(practice)
				none.Grants = append(none.Grants, none.Grants[0])
				none.Grants[1].ID = "other"
				requireOK(t, Publish(w.Store, none, true, 1))
				requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
				requireOK(t, Publish(w.Store, w.allowing(real), true, 1))
				j := w.ended(t, "synthetic", "old", 2)
				w.unkind(t, "synthetic", how != "what was set aside says", j)
				if how == "its base run says" {
					w.Identify = func(of jobs.Task) jobs.Task {
						if of.ID == "synthetic" {
							of.Synthetic = jobs.Synthetic
						}
						return of
					}
				}
				if !log {
					requireOK(t, w.Root.Remove("events.jsonl"))
				}
				bare := &jobs.Store{Root: w.Root} // cannot ask the run
				if warm {
					_, e := bare.Uses()
					requireOK(t, e)
				}
				// An older backup.
				requireOK(t, errors.Join(w.Root.Remove(v2), w.Root.WriteFile(latestFile, []byte(`{"study@synthetic":1,"study@real":2}`), 0600)))
				p, e := Current(w.Store, practice)
				if how == "nothing says" {
					// Then it is taken for work of the study that has the version. The number
					// is not used again all the same.
					if e != nil || p.Version != 1 {
						t.Fatal(how, p, e)
					}
					requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
				} else {
					if !errors.Is(e, jobs.ErrUnverified) || len(p.Grants) != 0 {
						t.Fatal(how, log, warm, "the earlier grants are back", p, e)
					}
					names(t, e, v2)
					if gone, e := Lost(w.Store, practice); e != nil || gone.Last != 2 {
						t.Fatal(gone, e)
					}
					requireOK(t, Republish(w.Store, w.allowing(practice), true, 2))
				}
				if p, e = Current(w.Store, practice); e != nil || p.Version != 3 {
					t.Fatal(how, log, warm, p, e)
				}
				if next, e := Next(w.Store, practice, 1); e != nil || next.Version != 3 {
					t.Fatal(next, e)
				}
			}
		}
	}
}

// Local work that needs a grant needs the version that it goes by, like that of anyone
// else.
func TestLostVersionOfLocalWork(t *testing.T) {
	exact(t)
	const v1 = "policy/s@synthetic/v1.json"
	s := searches(t)
	requireOK(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"local/search_library": 2}}, true, 0))
	p := granted("search_library", libraries)
	requireOK(t, Publish(s, p, true, 0))
	begun := map[string]*jobs.Job{}
	for _, id := range []string{"kept", "lost"} {
		b, task := searching(id)
		j, e := s.PrepareSearch(t.Context(), b, task)
		requireOK(t, e)
		begun[id] = j
	}
	requireOK(t, Publish(s, p, true, 1))
	release, e := s.SendSearch(t.Context(), begun["kept"].ID, ready)
	requireOK(t, e)
	release()
	requireOK(t, s.Root.Remove(v1))
	if release, e = s.SendSearch(t.Context(), begun["lost"].ID, ready); release != nil || !errors.Is(e, ErrDenied) {
		t.Fatal("sent", e)
	}
	names(t, e, "第 1 版")
	if j, e := s.Get(begun["lost"].ID); e != nil || !j.NeverRan() {
		t.Fatal(j, e)
	}

	// Nor does it go on if it does not say the version at all.
	b, task := searching("unsaid")
	b.PolicyVersion = 0
	if j, e := s.PrepareSearch(t.Context(), b, task); !errors.Is(e, ErrDenied) {
		t.Fatal("prepared", j, e)
	} else {
		names(t, e, jobs.ID("unsaid"))
	}

	// So does a try of changed code on this machine.
	for _, kind := range []string{"preview", "run"} {
		s := flowStore(t, t.TempDir())
		o := flowObject()
		o.Excerpt, o.Scripts, o.ChangeSHA256 = false, []string{"script"}, "change"
		Attach(s, func(*jobs.Job) (Object, error) { return o, nil })
		p := Policy{Study: "study", Synthetic: jobs.Synthetic, Grants: []Grant{{ID: "g", Fingerprint: Local(), Action: Action(&jobs.Job{Binding: jobs.Binding{Kind: kind}}, false), Object: o, ExpiresAt: p.Grants[0].ExpiresAt}}}
		requireOK(t, Publish(s, p, true, 0))
		requireOK(t, Publish(s, p, true, 1))
		j := &jobs.Job{ID: "job-x", Exec: "registered", Binding: jobs.Binding{Kind: kind, Executor: Local(), CodeChange: "change", GrantIDs: []string{"g"}, PolicyVersion: 1}}
		requireOK(t, s.CheckGrant(j))
		unsaid := *j
		unsaid.PolicyVersion = 0
		if e := s.CheckGrant(&unsaid); !errors.Is(e, ErrDenied) {
			t.Fatal(kind, "let through", e)
		} else {
			names(t, e, j.ID)
		}
		unsaid.CodeChange, unsaid.GrantIDs = "", nil // such work needs no grant
		requireOK(t, s.CheckGrant(&unsaid))
		requireOK(t, s.Root.Remove("policy/study@synthetic/v1.json"))
		e := s.CheckGrant(j)
		if !errors.Is(e, ErrDenied) {
			t.Fatal(kind, e)
		}
		names(t, e, "第 1 版")
	}
}

// An earlier version that work went by and that cannot be read keeps the study from its
// uses. The researcher can say that it is gone. One that nothing went by is in nobody's
// way.
func TestDamagedEarlierVersion(t *testing.T) {
	const v1 = "policy/study@synthetic/v1.json"
	for _, both := range []bool{false, true} {
		w := openTwins(t)
		requireOK(t, budget.Publish(w.Store, budget.Config{Prices: map[string]int64{"a/model_call": 5}}, true, 1))
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
		j, e := w.used("synthetic", "old", 1)
		requireOK(t, e)
		requireOK(t, w.Settle(j.ID, "provider", 5))
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
		requireOK(t, w.Root.WriteFile(v1, []byte("{"), 0600))
		missing := []int{1}
		if both {
			missing = append(missing, 2)
			requireOK(t, w.Root.Remove("policy/study@synthetic/v2.json"))
		}
		if _, e = budget.Status(w.Store, practice, "a"); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(e)
		}
		gone, e := Lost(w.Store, practice)
		if e != nil || gone == nil || gone.Last != 2 || !slices.Equal(gone.Missing, missing) {
			t.Fatalf("%+v %v", gone, e)
		}
		if e = Publish(w.Store, w.allowing(practice), true, 2); !errors.Is(e, jobs.ErrUnverified) {
			t.Fatal(e)
		}
		names(t, e, v1)
		requireOK(t, Republish(w.Store, w.allowing(practice), true, 2))
		if p, e := Current(w.Store, practice); e != nil || p.Version != 3 || !slices.Equal(p.Repaired.Missing, missing) {
			t.Fatalf("%+v %v", p, e)
		}
		if x, e := budget.Status(w.Store, practice, "a"); e != nil || x.Consumed != 5 {
			t.Fatal("forgot what was used", x, e)
		}
		if _, e = w.used("synthetic", "by-the-old-one", 1); !errors.Is(e, ErrDenied) {
			t.Fatal(e)
		}
		w.ended(t, "synthetic", "new", 3)
		requireOK(t, Publish(w.Store, w.allowing(practice), true, 3)) // it is said once
	}
	w := openTwins(t)
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 0))
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 1))
	requireOK(t, w.Root.WriteFile(v1, []byte("{"), 0600))
	w.ended(t, "synthetic", "new", 2)
	if gone, e := Lost(w.Store, practice); gone != nil || e != nil {
		t.Fatal(gone, e)
	}
	requireOK(t, Publish(w.Store, w.allowing(practice), true, 2))
}

// A version that withdraws a grant names the work that it ends. So that work ends also
// if the publication was cut off and its pending file lost, and no other work does.
func TestWithdrawnAndPendingLost(t *testing.T) {
	cut := errors.New("cut")
	for _, stage := range []string{"policy-version", "policy-listed", "policy-stopped"} {
		for _, again := range []bool{false, true} { // another start, or a later publication
			w := openTwins(t)
			mine := w.allowing(practice)
			mine.Grants = append(mine.Grants, mine.Grants[0])
			mine.Grants[1].ID = "kept"
			requireOK(t, Publish(w.Store, mine, true, 0))
			requireOK(t, Publish(w.Store, w.allowing(real), true, 0))
			send := func(task, id, grant string, sent bool) {
				b := jobs.Binding{Kind: "model_turn", TaskID: task, RequestID: id, StepKey: id, OriginStep: id, GrantIDs: []string{grant}, Executor: w.agent, PolicyVersion: 1, ContextID: "c", ContextSHA256: "hash"}
				of := jobs.Task{ID: task, Study: "study", Synthetic: jobs.KindOf(task == "synthetic"), Channel: "a"}
				requireOK(t, w.Locked(func() error { _, _, e := w.Begin(b, of, "", 1, nil); return e }))
				if sent {
					requireOK(t, w.Accept(jobs.ID(id), "provider"))
				}
				f, e := w.Root.OpenFile("jobs/"+jobs.ID(id)+"/run.lock", os.O_CREATE|os.O_RDWR, 0600)
				requireOK(t, e)
				requireOK(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
				t.Cleanup(func() { errors.Join(syscall.Flock(int(f.Fd()), syscall.LOCK_UN), f.Close()) })
			}
			send("synthetic", "one", "call", true)
			send("synthetic", "two", "call", true)
			send("synthetic", "allowed", "kept", true)
			send("real", "other", "call", true)
			mine.Grants = mine.Grants[1:]
			mine.Stopped = []string{jobs.ID("allowed")} // it is not for the caller to say
			w.Fault = func(at string) error {
				if at == stage {
					return cut
				}
				return nil
			}
			if e := Publish(w.Store, mine, true, 1); !errors.Is(e, cut) {
				t.Fatal(stage, e)
			}
			w.Fault = nil
			requireOK(t, w.Root.Remove(pendingFile))
			w = w.reopened(t)
			if again {
				requireOK(t, w.Recover())
				requireOK(t, w.Recover())
			} else {
				requireOK(t, Publish(w.Store, w.allowing(real), true, 1))
			}
			for id, ends := range map[string]bool{"one": true, "two": true, "allowed": false, "other": false} {
				if j, e := w.Get(jobs.ID(id)); e != nil || j.StopRequested != ends {
					t.Errorf("%s: %s stopped %v, %v", stage, id, j.StopRequested, e)
				}
			}
			p, e := Version(w.Store, practice, 2)
			want := []string{jobs.ID("one"), jobs.ID("two")}
			slices.Sort(want)
			if e != nil || !slices.Equal(p.Stopped, want) {
				t.Fatal(p.Stopped, e)
			}
		}
	}
}

// A publication is several files. Whatever comes between two of them, and whichever of
// them is lost then, what was withdrawn does not come back, and nobody is told that all
// is well while something is gone. After a loss no earlier work goes on.
func TestCutOffAndLost(t *testing.T) {
	const dir = "policy/study@synthetic/"
	cut := errors.New("cut")
	for cause, before := range map[string][]string{"nothing": nil, "the last version": {dir + "v2.json"}, "the list": {latestFile}, "both": {latestFile, dir + "v2.json"}, "work": {"?"}} {
		for _, stage := range []string{"policy-pending", "policy-version", "policy-listed", "policy-stopped", "policy-complete", ""} {
			for _, then := range []string{"", pendingFile, latestFile, dir + "v1.json", dir + "v2.json", dir + "v3.json"} {
				t.Run(cause+"/"+stage+"/"+strings.TrimPrefix(then, dir), func(t *testing.T) {
					t.Parallel()
					w := openTwins(t)
					next := w.allowing(practice)
					early := next
					early.Grants = append(slices.Clone(next.Grants), next.Grants[0])
					early.Grants[1].ID = "withdrawn"
					requireOK(t, Publish(w.Store, early, true, 0))
					quiet := w.ended(t, "synthetic", "quiet", 1)
					old := []string{"local-a", "local-b", "agent"}
					for _, id := range old {
						w.begin(t, id, 1)
					}
					requireOK(t, Publish(w.Store, next, true, 1))
					publish, base := Publish, 2
					if cause == "work" {
						w.silence(t, quiet)
					}
					for _, name := range before {
						if name != "?" {
							requireOK(t, w.Root.Remove(name))
						}
					}
					if gone, e := Lost(w.Store, practice); e != nil || (gone != nil) != (cause != "nothing") {
						t.Fatal(gone, e)
					} else if gone != nil {
						publish, base = Republish, gone.Last
					}
					contents := map[string]string{}
					look := func() {
						t.Helper()
						for _, i := range []string{"v1.json", "v2.json", "v3.json", "v4.json", "v5.json"} {
							raw, e := w.Root.ReadFile(dir + i)
							if was, seen := contents[i]; e == nil && seen && was != string(raw) {
								t.Error("one number for two contents", i)
							} else if e == nil {
								contents[i] = string(raw)
							}
						}
					}
					look()
					w.Fault = func(at string) error {
						if at == stage {
							return cut
						}
						return nil
					}
					e := publish(w.Store, next, true, base)
					if stage != "" && !errors.Is(e, cut) && !(stage == "policy-stopped" && cause == "nothing") {
						t.Fatal(e)
					}
					w.Fault = nil
					look()
					stale, _ := w.Root.ReadFile(pendingFile)
					if then != "" {
						if e := w.Root.Remove(then); e != nil && !errors.Is(e, os.ErrNotExist) {
							t.Fatal(e)
						}
					}

					again := w.reopened(t)
					requireOK(t, again.Recover())
					look()
					begun := !(stage == "policy-pending" && then == pendingFile)
					p, e := Current(again.Store, practice)
					if slices.ContainsFunc(p.Grants, func(g Grant) bool { return g.ID == "withdrawn" }) {
						t.Fatal("what was withdrawn is back", p.Version)
					}
					if e != nil && !errors.Is(e, jobs.ErrUnverified) {
						t.Fatal(e)
					}
					gone, bad := Lost(again.Store, practice)
					requireOK(t, bad)
					if !begun && cause != "nothing" && gone == nil {
						t.Fatal("the loss is forgotten")
					}
					if e == nil && begun && p.Version != base+1 {
						t.Fatal("goes by an earlier one", p.Version, base)
					}
					if e != nil && gone == nil {
						t.Fatal("nobody says what is gone", e)
					}
					// The researcher can go on, and whatever happened, a loss that was seen
					// ends all that began before.
					ends := e == nil && p.Repaired != nil
					if gone != nil {
						requireOK(t, Republish(again.Store, next, true, gone.Last))
						ends = true
					} else if !ends {
						requireOK(t, Publish(again.Store, next, true, p.Version))
					}
					look()
					for _, id := range old {
						j, e := again.Get(jobs.ID(id))
						requireOK(t, e)
						if over(j) != ends {
							t.Error(id, "stopped:", over(j), "want", ends)
						}
						free := *j
						free.Exec, free.StopRequested = "registered", false
						bound := id == "agent" && then == dir+"v1.json" // to one that is gone
						if e := again.CheckGrant(&free); errors.Is(e, ErrDenied) != (ends || bound) {
							t.Error(id, "let through", e)
						}
					}
					now, e := Current(again.Store, practice)
					requireOK(t, e)
					// As long as work by a version that is gone may still cost something, nothing
					// new begins.
					requireOK(t, again.FinishExternal(jobs.ID("agent"), jobs.Receipt{Outcome: "stopped"}))
					requireOK(t, again.Settle(jobs.ID("agent"), "provider", 0))
					// Work from now on goes on, also if an old pending file comes back.
					fresh := []string{"local-new", "agent-new"}
					for _, id := range fresh {
						again.begin(t, id, now.Version)
					}
					if len(stale) > 0 && now.Version == base+1 {
						requireOK(t, again.Root.WriteFile(pendingFile, stale, 0600))
					}
					requireOK(t, again.Recover())
					for _, id := range fresh {
						if j, e := again.Get(jobs.ID(id)); e != nil || over(j) {
							t.Error("stopped", id, j, e)
						}
					}
					if after, e := Current(again.Store, practice); e != nil || !reflect.DeepEqual(after, now) {
						t.Error(after, e)
					}
					// Nor does the version after the next one let the earlier work go on.
					requireOK(t, Publish(again.Store, next, true, now.Version))
					j, e := again.Get(jobs.ID("agent"))
					requireOK(t, e)
					j.Exec, j.StopRequested = "registered", false
					if e := again.CheckGrant(j); ends && !errors.Is(e, ErrDenied) {
						t.Error("let through later", e)
					}
				})
			}
		}
	}
}
