package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func externalTurn(id string) jobs.Binding {
	return jobs.Binding{Kind: "model_turn", TaskID: "external", RequestID: id, OriginStep: id, StepKey: id, ContextID: "ctx", ContextSHA256: sum(nil)}
}

func TestSweepRelock(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"preview", "run"} {
		for _, kind := range []string{"settled", "stop_requested"} {
			t.Run(phase+"/"+kind, func(t *testing.T) {
				f := smallSweep(t)
				var sweep *Sweep
				var a *Authorization
				var e error
				if phase == "run" {
					sweep, e = f.CreateSweep(f.base, "restore", "unit")
					must(t, e)
					a, e = f.Authorize("t", "", []Item{{Sweep: sweep.ID}}, 1)
					must(t, e)
				}
				other := f.Jobs()
				calls := 0
				other.Charge = func(*jobs.Job, string, int64) error { calls++; return nil }
				id := jobs.ID("parallel")
				apply := func() error {
					if kind == "settled" {
						return other.Settle(id, "P", 8)
					}
					return other.Control(id, "stop")
				}
				hits := 0
				f.interrupt = func(point string) error {
					if point != "before-relock" {
						return nil
					}
					hits++
					if hits != 1 {
						return nil
					}
					j, e := other.Dispatch(externalTurn("parallel"))
					must(t, e)
					// Keep the executor alive through the second key.
					lease, e := os.OpenFile(filepath.Join(f.work, "jobs", id, "run.lock"), os.O_CREATE|os.O_RDWR, 0600)
					must(t, e)
					t.Cleanup(func() { lease.Close() })
					must(t, syscall.Flock(int(lease.Fd()), syscall.LOCK_EX))
					must(t, other.Accept(j.ID, "P"))
					if kind == "settled" {
						must(t, other.FinishExternal(id, jobs.Receipt{Outcome: "succeeded"}))
					}
					other.Fault = stopAt(kind + "-synced")
					if !errors.Is(apply(), errStopped) {
						t.Fatal("missed crash")
					}
					other.Fault = nil
					return nil
				}
				if phase == "preview" {
					_, e = f.CreateSweepRequest("create", f.base, "restore", "unit")
				} else {
					var m *Summary
					m, e = f.RunSweep(sweep.ID, a.ID, "run")
					if e == nil && m.Status != "complete" {
						t.Fatal(m)
					}
				}
				must(t, e)
				if hits != 2 {
					t.Fatal("expected two deliveries", hits)
				}
				got, e := other.Get(id)
				must(t, e)
				if kind == "stop_requested" && !got.StopRequested {
					t.Error("lost stop flag")
				}
				ch := make(chan error, 2)
				for range 2 {
					go func() { ch <- apply() }()
				}
				for range 2 {
					must(t, <-ch)
				}
				events, e := other.Read(&jobs.Cursor{})
				must(t, e)
				n := 0
				for _, event := range events {
					if event.JobID == id && event.Type == kind {
						n++
					}
				}
				got, e = other.Get(id)
				must(t, e)
				t.Logf("charges=%d cost=%d %s=%d", calls, got.Cost, kind, n)
				if n != 1 || kind == "settled" && (calls != 1 || got.Cost != 8) {
					t.Error("duplicate effects")
				}
			})
		}
	}
}
func TestOnlyOwner(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"other", "run", "execute", "dispatch", "sweep", "resume", "race"} {
		t.Run(kind, func(t *testing.T) {
			f := smallSweep(t)
			a, b := previewPair(t, f)
			const id = "legacy-owner"
			var sw *Sweep
			var auth *Authorization
			var e error
			if kind == "sweep" {
				sw, e = f.CreateSweep(f.base, "restore", "unit")
				must(t, e)
				auth, e = f.Authorize("tester", "", []Item{{Sweep: sw.ID}}, 1)
				must(t, e)
			}
			if kind == "run" {
				v, e := f.Preview(b)
				must(t, e)
				auth, e = f.Authorize("tester", "", []Item{{Proposal: b, Version: v.Version}}, 1)
				must(t, e)
			}
			claim := filepath.Join(f.work, "preview-claims", id+".json")
			owner := filepath.Join(f.work, httpPreviewPath(a, 1), "owner.json")
			prepare := func() {
				f.interrupt = stopAt("owner-published")
				_, e = f.PreviewRequest(id, a)
				f.interrupt = nil
				if !errors.Is(e, errStopped) {
					t.Fatal(e)
				}
				must(t, os.Remove(claim))
				if len(read(t, owner)) == 0 {
					t.Fatal("owner missing")
				}
				for _, file := range []string{claim, filepath.Join(f.work, "requests", id+".json"), filepath.Join(f.work, "http-requests", "preview", id+".json")} {
					if _, e := os.Stat(file); !os.IsNotExist(e) {
						t.Fatal("unexpected registration", file, e)
					}
				}
			}
			if kind == "race" {
				other, e := Open(f.runs, f.work)
				must(t, e)
				defer other.Close()
				other.interrupt = func(k string) error {
					if k == "http-prechecked" {
						prepare()
					}
					return nil
				}
				_, e = other.PreviewRequest(id, b)
				if !errors.Is(e, ErrConflict) {
					t.Error("locked check", e)
				}
			} else {
				prepare()
				f.reopen(t)
				switch kind {
				case "other":
					before := requestSnapshot(t, f.work, f.runs)
					_, e = f.PreviewRequest(id, b)
					if !errors.Is(e, ErrConflict) || !reflect.DeepEqual(before, requestSnapshot(t, f.work, f.runs)) {
						t.Error("preflight", e)
					}
				case "run":
					_, e = f.Run(Request{Proposal: b, Authorization: auth.ID, RequestID: id})
					if !errors.Is(e, ErrConflict) {
						t.Error("run", e)
					}
				case "sweep":
					_, e = f.RunSweep(sw.ID, auth.ID, id)
					if !errors.Is(e, ErrConflict) {
						t.Error("sweep", e)
					}
				case "execute", "dispatch":
					if kind == "execute" {
						_, e = f.Jobs().ExecuteExternal(externalTurn(id), func(*jobs.Job) error { t.Error("called executor"); return nil })
					} else {
						_, e = f.Jobs().Dispatch(externalTurn(id))
					}
					if !errors.Is(e, jobs.ErrConflict) {
						t.Error("external", e)
					}
				case "resume":
					ch := make(chan error, 2)
					for range 2 {
						go func() {
							v, e := f.PreviewRequest(id, a)
							if e == nil && v.Version != 1 {
								e = ErrConflict
							}
							ch <- e
						}()
					}
					for range 2 {
						must(t, <-ch)
					}
					if bytes.Count(read(t, filepath.Join(f.work, "jobs", jobs.ID(id), "stages.jsonl")), []byte(`"role":"preview"`)) != 1 {
						t.Fatal("preview launches")
					}
					if _, e = os.Stat(claim); e != nil {
						t.Fatal("reverse claim not repaired", e)
					}
					return
				}
			}
			for _, file := range []string{"requests/" + id + ".json", "http-requests/preview/" + id + ".json", "jobs/" + jobs.ID(id), "ledger/" + id + ".jsonl"} {
				if _, e = os.Stat(filepath.Join(f.work, file)); !os.IsNotExist(e) {
					t.Errorf("new binding %s", file)
				}
			}
			if auth != nil {
				if _, e = os.Stat(filepath.Join(f.work, "authorizations", auth.ID, "uses")); !os.IsNotExist(e) {
					t.Error("debited")
				}
			}
		})
	}
}

func TestCurrentProbe(t *testing.T) {
	dep := t.TempDir()
	t.Setenv("R_LIBS_USER", dep)
	set := func(file, value string) { must(t, os.WriteFile(filepath.Join(dep, file), []byte(value), 0600)) }
	set("version", "v1")
	set("seed", "42")
	f := setup(t, "t01", "base", func(src string) {
		script := "scripts/pipeline.py"
		srcCode := string(read(t, filepath.Join(src, "t01", script)))
		patch(t, src, script, srcCode, `import os,random
random.seed(int(open(os.path.join(os.environ["R_LIBS_USER"],"seed")).read()))
`+srcCode)
		path := filepath.Join(src, "t01/base.manifest.json")
		var m map[string]any
		must(t, json.Unmarshal(read(t, path), &m))
		probes := m["env_probes"].([]any)
		for _, name := range []string{"version", "seed"} {
			probes = append(probes, map[string]any{"name": name, "argv": []string{"/usr/bin/python3", "-c", `import fcntl,os,sys
root=os.environ["R_LIBS_USER"]
if os.path.exists(root+"/lock"):
    assert not os.listdir(".")
    with open(open(root+"/lock").read()) as f:
        fcntl.flock(f,fcntl.LOCK_EX|fcntl.LOCK_NB)
    with open(root+"/checks","a") as f: f.write(os.getcwd()+"\n")
    if os.path.exists(root+"/fail"): sys.exit(3)
print(open(os.path.join(root,'` + name + `')).read())`}, "timeout_seconds": 30})
		}
		m["env_probes"] = probes
		save(t, path, m)
	})
	req := f.authorize(t, f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})))
	opt := RunOptions{Deterministic: true, Random: "seed=42"}
	first, e := f.RunWithOptions(req, opt)
	must(t, e)
	j, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	if first.Status != "succeeded" || j.Conditions == nil {
		t.Fatal(first)
	}
	if !bytes.Contains(encode(j.Conditions), []byte(`"random_basis":"observed"`)) {
		t.Error("seed probe missing observed basis")
	}
	t.Run("direct", func(t *testing.T) {
		set("version", "v2")
		defer set("version", "v1")
		s := f.Jobs()
		var task jobs.Task
		must(t, json.Unmarshal(read(t, filepath.Join(f.work, "tasks", j.TaskID, "task.json")), &task))
		before := requestSnapshot(t, f.runs, filepath.Join(f.work, "jobs"), filepath.Join(f.work, "authorizations"), filepath.Join(f.work, "events.jsonl"))
		for _, entry := range []string{"dispatch", "begin", "external"} {
			b := j.Binding
			b.GrantNonceSHA256 = ""
			b.RequestID = entry
			b.StepKey = entry
			b.OriginStep = entry
			b.ReuseFrom = j.ID
			var err error
			switch entry {
			case "dispatch":
				_, err = s.Dispatch(b)
			case "begin":
				err = s.Locked(func() error { _, _, e := s.Begin(b, task, f.runs, j.Version, nil); return e })
			case "external":
				_, err = s.ExecuteExternal(b, func(*jobs.Job) error { t.Fatal("executed"); return nil })
			}
			if !errors.Is(err, jobs.ErrUnverified) {
				t.Errorf("%s bypass err=%v", entry, err)
			}
		}
		if !reflect.DeepEqual(before, requestSnapshot(t, f.runs, filepath.Join(f.work, "jobs"), filepath.Join(f.work, "authorizations"), filepath.Join(f.work, "events.jsonl"))) {
			t.Error("reuse wrote evidence")
		}
	})
	opt.Expected = j.Conditions
	opt.ReuseFrom = j.ID
	set("lock", filepath.Join(f.work, "dispatch.lock"))
	for _, key := range []string{"version", "seed", "fail"} {
		t.Run(key, func(t *testing.T) {
			before := requestSnapshot(t, f.runs, filepath.Join(f.work, "authorizations"), filepath.Join(f.work, "jobs"), filepath.Join(f.work, "events.jsonl"))
			req.RequestID = "reuse-" + key
			set(key, "91")
			defer func() { set("version", "v1"); set("seed", "42"); os.Remove(filepath.Join(dep, "fail")) }()
			got, e := f.RunWithOptions(req, opt)
			if !errors.Is(e, ErrConflict) || got != nil || !reflect.DeepEqual(before, requestSnapshot(t, f.runs, filepath.Join(f.work, "authorizations"), filepath.Join(f.work, "jobs"), filepath.Join(f.work, "events.jsonl"))) {
				t.Errorf("%s changed but reuse=%+v err=%v", key, got, e)
			}
		})
	}
	t.Run("recheck", func(t *testing.T) {
		req.RequestID = "revoke"
		before := filepath.Join(dep, "checks")
		os.Remove(before)
		f.Configure = func(s *jobs.Store) {
			s.Check = func(j *jobs.Job) error {
				if _, e := os.Stat(before); e == nil {
					return ErrUnauthorized
				}
				return nil
			}
		}
		defer func() { f.Configure = nil }()
		if got, e := f.RunWithOptions(req, opt); e == nil || got != nil {
			t.Errorf("reuse accepted after revocation %v", got)
		}
		if _, e := os.Stat(before); e != nil {
			t.Errorf("probe not executed %v", e)
		}
		if _, e := os.Stat(filepath.Join(f.work, "requests", "revoke.json")); !os.IsNotExist(e) {
			t.Error("registered revoked reuse")
		}
	})
	req.RequestID = "verified"
	os.Remove(filepath.Join(dep, "checks"))
	got, e := f.RunWithOptions(req, opt)
	must(t, e)
	if !bytes.Contains(encode(got), []byte(`"random_basis":"observed"`)) {
		t.Error("missing observed result")
	}
	if got.Run != first.Run {
		t.Fatal(got)
	}
	dirs := bytes.Fields(read(t, filepath.Join(dep, "checks")))
	if len(dirs) != 2 {
		t.Fatalf("probe count %d", len(dirs))
	}
	for _, dir := range dirs {
		if _, err := os.Stat(string(dir)); !os.IsNotExist(err) {
			t.Fatal("probe directory not removed")
		}
	}
}

func TestContradictoryLedger(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	r := f.independent(t, "different")
	other := f.independent(t, "other")
	next := f.independent(t, "third")
	wait := r
	wait.RequestID = "waiting"
	f.Configure = func(s *jobs.Store) { s.Reserve = func(*jobs.Job) error { return jobs.ErrBudget } }
	_, e := f.Run(wait)
	must(t, e)
	f.Configure = nil
	f.interrupt = stopAt("step-synced")
	if _, e := f.Run(r); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	var j jobs.Job
	must(t, json.Unmarshal(read(t, filepath.Join(f.work, "jobs/.registering")), &j))
	x, e := decodeRun(&j)
	must(t, e)
	x.Authorization = "another"
	f.interrupt = nil
	must(t, f.appendStage(x.Binding, "registered"))
	pending := read(t, filepath.Join(f.work, "jobs/.registering"))
	ledger := filepath.Join(f.work, "ledger", r.RequestID+".jsonl")
	original := read(t, ledger)
	f.reopen(t)
	if e = f.Jobs().Recover(); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(f.work, "requests", r.RequestID+".json")); !os.IsNotExist(e) {
		t.Fatal("different binding recovered")
	}
	for _, req := range []Request{other, next} {
		if got, e := f.Run(req); e != nil || got.Status != "succeeded" {
			t.Errorf("independent %s: %v", req.RequestID, e)
		}
		f.reopen(t)
		if _, e := f.Run(r); !errors.Is(e, ErrConflict) {
			t.Error("original", e)
		}
	}
	retry := r
	retry.RequestID = "fresh"
	if _, e = f.Run(retry); !errors.Is(e, ErrUnauthorized) {
		t.Error("quota", e)
	}
	if _, e = f.Jobs().Continue(jobs.ID(wait.RequestID)); !errors.Is(e, ErrUnauthorized) {
		t.Error("continue", e)
	}
	state, e := f.ProposalStatus(r.Proposal)
	must(t, e)
	if state.Authorizations[0].Used != 1 {
		t.Errorf("used=%d", state.Authorizations[0].Used)
	}
	if e = f.Jobs().Resolve(j.ID, jobs.Resolution{Outcome: "abandoned"}); e == nil {
		t.Fatal("no reason")
	}
	must(t, f.Jobs().Resolve(j.ID, jobs.Resolution{Outcome: "abandoned", Reason: "reviewed"}))
	if _, e = f.Run(r); !errors.Is(e, ErrConflict) {
		t.Fatal("reclaimed", e)
	}
	got, e := f.Run(retry)
	must(t, e)
	if got.Status != "succeeded" {
		t.Fatal(got)
	}
	if !bytes.Equal(original, read(t, ledger)) || !bytes.Equal(pending, read(t, filepath.Join(f.work, "jobs/conflicts", j.ID+".json"))) {
		t.Fatal("evidence changed")
	}
}

func TestSweepConflictSlot(t *testing.T) {
	t.Parallel()
	f := smallSweep(t)
	sw, e := f.CreateSweep(f.base, "restore", "unit")
	must(t, e)
	a, e := f.Authorize("tester", "", []Item{{Sweep: sw.ID}}, 1)
	must(t, e)
	f.interrupt = stopAt("step-synced")
	if _, e = f.RunSweep(sw.ID, a.ID, "first"); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	f.interrupt = nil
	var j jobs.Job
	must(t, json.Unmarshal(read(t, filepath.Join(f.work, "jobs/.registering")), &j))
	x, e := decodeRun(&j)
	must(t, e)
	x.Authorization = "other"
	must(t, f.appendStage(x.Binding, "registered"))
	f.reopen(t)
	if e = f.Jobs().Recover(); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	for _, id := range []string{"first", "retry"} {
		sum, e := f.RunSweep(sw.ID, a.ID, id)
		must(t, e)
		if sum.Status != "partial" || len(sum.Rows) != 1 || len(sum.Unrun) != 1 || sum.Unrun[0].Key != x.SweepKey {
			t.Fatal(sum)
		}
	}
	must(t, f.Jobs().Resolve(j.ID, jobs.Resolution{Outcome: "abandoned", Reason: "never started"}))
	sum, e := f.RunSweep(sw.ID, a.ID, "fresh")
	must(t, e)
	if sum.Status != "complete" || len(sum.Rows) != 2 {
		t.Fatal(sum)
	}
}
