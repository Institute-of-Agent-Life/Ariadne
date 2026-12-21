package branch

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestBudgetInterrupt(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, at := range []string{"cost-reserved", "after-debit", "issued", "before-reserved"} {
		t.Run(at, func(t *testing.T) {
			req := f.independent(t, at)
			confirmed := false
			reserves, releases := 0, 0
			hooks := func(s *jobs.Store) {
				s.Reserve = func(j *jobs.Job) error {
					if !confirmed {
						return jobs.ErrBudget
					}
					reserves++
					return nil
				}
				s.Release = func(j *jobs.Job) error {
					if j.RequestID == at {
						releases++
					}
					return nil
				}
			}
			f.Configure = hooks
			r, e := f.Run(req)
			must(t, e)
			if r.Status != "registered" {
				t.Fatal(r)
			}
			confirmed = true
			f.interrupt = stopAt(at)
			if _, e = f.Jobs().Continue(jobs.ID(at)); !errors.Is(e, errStopped) {
				t.Fatal("missed", at, e)
			}
			f.reopen(t)
			f.Configure = hooks
			results := make(chan string, 2)
			for range 2 {
				go func() {
					r, e := f.Run(req)
					if e != nil {
						results <- e.Error()
						return
					}
					results <- r.Status
				}()
			}
			a, b := <-results, <-results
			j, e := f.Jobs().Get(jobs.ID(at))
			must(t, e)
			t.Logf("state=%s waiting=%s retries=%s,%s reserved=%d released=%d", j.Exec, j.Waiting, a, b, reserves, releases)
			if a != "abandoned" || a != b || j.Waiting != "" || reserves != 1 || releases != 1 || len(j.Usage) > 0 {
				t.Fatal("stuck confirmation")
			}
			f.Configure = nil
			req.RequestID += "-fresh"
			f.execute(t, req, 0)
			req.RequestID += "-extra"
			if _, e = f.Run(req); !errors.Is(e, ErrUnauthorized) {
				t.Fatal(e)
			}
		})
	}
}

func TestSweepMismatchReplay(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", func(src string) {
		units := strings.Fields(string(read(t, filepath.Join(src, "t01/reference/base/sample.csv"))))
		var args []string
		for _, u := range units[2:] {
			args = append(args, "--restore", u)
		}
		addArgs(t, src, args...)
		patch(t, src, "scripts/clean.py", `    write("out/membership.csv", header, members)`, `    if len(args.restore)==48 and not args.preview: members[0][4]="changed"
    write("out/membership.csv", header, members)`)
	})
	s, e := f.CreateSweep(f.base, "restore", "unit")
	must(t, e)
	a, e := f.Authorize("tester", "", []Item{{Sweep: s.ID}}, 1)
	must(t, e)
	send := func() (*Summary, error) { return f.RunSweep(s.ID, a.ID, "mismatch") }
	m, e := send()
	must(t, e)
	if m.Status != "partial" || len(m.Failed) != 1 || m.Failed[0].Differences != "c00001" {
		t.Fatal(m)
	}
	f.reopen(t)
	snapshot := func() map[string]string {
		return requestSnapshot(t, f.runs, filepath.Join(f.work, "jobs"), filepath.Join(f.work, "authorizations"), filepath.Join(f.work, "sweeps"), filepath.Join(f.work, "events.jsonl"))
	}
	before := snapshot()
	ch := make(chan error, 2)
	for range 2 {
		go func() {
			next, e := send()
			if e == nil && !reflect.DeepEqual(next, m) {
				e = errors.New("summary changed")
			}
			ch <- e
		}()
	}
	for range 2 {
		if e := <-ch; e != nil {
			t.Error("partial replay", e)
		}
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("replayed effects")
	}
	t.Logf("partial version=%d sha=%s differences=%s", m.Version, m.SummarySHA256, m.Failed[0].Differences)
	must(t, os.Remove(filepath.Join(f.work, "quarantine", m.Failed[0].Run+".json")))
	if _, e = send(); e == nil {
		t.Fatal("missing quarantine accepted")
	}
}

func TestOwnerRace(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	a, b := previewPair(t, f)
	other, e := Open(f.runs, f.work)
	must(t, e)
	defer other.Close()
	ready, release := make(chan struct{}), make(chan struct{})
	other.interrupt = func(k string) error {
		if k == "http-prechecked" {
			close(ready)
			<-release
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { _, e := other.PreviewRequest("race", b); done <- e }()
	<-ready
	f.interrupt = stopAt("owner-published")
	_, e = f.PreviewRequest("race", a)
	f.interrupt = nil
	close(release)
	if !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	if err := <-done; !errors.Is(err, ErrConflict) {
		t.Fatalf("competing proposal acquired request %v", err)
	}
	v, e := f.PreviewRequest("race", a)
	must(t, e)
	if v.Version != 1 {
		t.Fatal(v)
	}
}

func TestDispatcherDuplicate(t *testing.T) {
	f := setup(t, "v86", "merge", nil)
	req := f.independent(t, "first")
	a, e := f.Authorize("tester", "duplicate", []Item{{Proposal: req.Proposal, Version: 1}}, 3)
	must(t, e)
	req.Authorization = a.ID
	opt := RunOptions{Deterministic: true, Random: "none"}
	first, e := f.RunWithOptions(req, opt)
	must(t, e)
	origin, e := f.Jobs().Get(jobs.ID(req.RequestID))
	must(t, e)
	if origin.Conditions == nil || origin.Outcome != "succeeded" {
		t.Fatal(origin)
	}
	req.RequestID = "second"
	second, e := f.RunWithOptions(req, opt)
	if !errors.Is(e, jobs.ErrDuplicate) {
		t.Fatalf("no duplicate prompt: first=%s second=%+v err=%v", first.Run, second, e)
	}
	if second.JobID != origin.ID {
		t.Fatal(second)
	}
	opt.ReuseFrom = origin.ID
	opt.Expected = origin.Conditions
	count := func() map[string]string { return requestSnapshot(t, f.runs, filepath.Join(f.work, "authorizations")) }
	before := count()
	reused, e := f.RunWithOptions(req, opt)
	must(t, e)
	if reused.Run != first.Run || reused.RunSHA256 != first.RunSHA256 || reused.ReuseFrom != origin.ID || reused.JobID != jobs.ID("second") {
		t.Fatal(reused)
	}
	f.reopen(t)
	must(t, f.Jobs().Recover())
	got, e := f.Jobs().Get(reused.JobID)
	must(t, e)
	if got.ID == origin.ID || got.Receipt == nil || got.Receipt.Run != first.Run || got.CostState != "settled" {
		t.Fatal(got)
	}
	if len(got.Usage) != 0 || got.Cost != 0 || got.ReuseFrom != origin.ID {
		t.Fatal(got)
	}
	state, e := f.ProposalStatus(req.Proposal)
	must(t, e)
	for _, auth := range state.Authorizations {
		if auth.ID == a.ID && (auth.Used != 1 || len(auth.Reuses) != 1 || auth.Reuses[0] != *reused) {
			t.Fatal(auth)
		}
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			r, e := f.RunWithOptions(req, opt)
			if e == nil && *r != *reused {
				e = ErrConflict
			}
			results <- e
		}()
	}
	for range 2 {
		must(t, <-results)
	}
	for _, field := range []string{"ReuseFrom", "Rerun", "Random", "Expected", "Deterministic"} {
		bad := opt
		switch field {
		case "ReuseFrom":
			bad.ReuseFrom = ""
		case "Rerun":
			bad.Rerun = true
		case "Random":
			bad.Random = "seed=7"
		case "Expected":
			c := *bad.Expected
			c.Command = "forged"
			bad.Expected = &c
		case "Deterministic":
			bad.Deterministic = false
		}
		_, err := f.RunWithOptions(req, bad)
		if !errors.Is(err, ErrConflict) {
			t.Fatal(field, err)
		}
	}
	p, e := f.Proposal(req.Proposal)
	must(t, e)
	for _, file := range []string{"data/comments.csv", "scripts/pipeline.py"} {
		t.Run(file, func(t *testing.T) {
			path := filepath.Join(f.work, p.source(), file)
			old := read(t, path)
			must(t, os.WriteFile(path, append(old, '\n'), 0600))
			defer func() { must(t, os.WriteFile(path, old, 0600)) }()
			alt := req
			alt.RequestID = "changed-file"
			if _, err := f.RunWithOptions(alt, opt); err == nil {
				t.Fatal("reused changed", file)
			}
		})
	}
	for _, kind := range []string{"environment", "random"} {
		t.Run(kind, func(t *testing.T) {
			alt := req
			alt.RequestID = "changed-" + kind
			bad := opt
			if kind == "environment" {
				t.Setenv("R_LIBS_USER", t.TempDir())
			} else {
				bad.Random = "seed=2"
			}
			if _, err := f.RunWithOptions(alt, bad); !errors.Is(err, ErrConflict) {
				t.Fatal(kind, err)
			}
			bad.Expected = nil
			if _, err := f.RunWithOptions(alt, bad); !errors.Is(err, ErrConflict) {
				t.Fatal("unchecked", err)
			}
		})
	}
	if !reflect.DeepEqual(before, count()) {
		t.Fatal("additional debit or execution")
	}
	if _, err := os.Stat(filepath.Join(f.work, "jobs", got.ID, "stages.jsonl")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	next := req
	next.RequestID = "again"
	rerun, e := f.RunWithOptions(next, RunOptions{Deterministic: true, Random: "none", Rerun: true})
	must(t, e)
	if rerun.Run == first.Run || rerun.Status != "succeeded" {
		t.Fatal(rerun)
	}
	t.Logf("source=%s reused=%s original=%s rerun=%s charges=%d", origin.ID, got.ID, first.Run, rerun.Run, len(got.Usage))
	for _, kind := range []string{"quarantine", "corrupt"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "quarantine" {
				path := filepath.Join(f.work, "quarantine", first.Run+".json")
				save(t, path, quarantine{first.Run, first.RunSHA256, "preview_mismatch", []string{"c00001"}})
				defer func() { must(t, os.Remove(path)) }()
			} else {
				must(t, os.Remove(filepath.Join(f.runs, first.Run, "run.json")))
			}
			if _, e = f.Jobs().Get(got.ID); e == nil {
				t.Fatal("query accepted")
			}
			if _, e = f.RunWithOptions(req, opt); e == nil {
				t.Fatal("retry accepted")
			}
			alt := req
			alt.RequestID = "invalid"
			if _, e = f.RunWithOptions(alt, opt); e == nil {
				t.Fatal("reused invalid evidence")
			}
		})
	}
}
