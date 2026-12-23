package simulate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// begin makes a work that can run single replicates.
func (l *lab) begin(plan refs.Ref) *work {
	l.t.Helper()
	x, err := l.load(plan)
	must(l.t, err)
	w := &work{setup: x, store: l.Store, job: l.dispatch(plan)}
	w.scripts, err = l.scripts(x)
	must(l.t, err)
	return w
}

// uses makes the analysis run another script.
func (l *lab) uses(text string) func(*design.Analysis) {
	sha := l.script("other.py", text)
	return func(a *design.Analysis) {
		a.Manifest = edit(l.t, a.Manifest, map[string]string{"path": "other.py", "role": "script", "sha256": sha}, "files", 3)
		a.Manifest = edit(l.t, a.Manifest, []string{"/usr/bin/python3", "-I", "other.py"}, "steps", 0, "pipeline", 0)
		a.Decl = edit(l.t, a.Decl, []string{"other.py"}, "engines", "python", "files")
	}
}

func empty(t testing.TB, l *lab) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(l.root().Name(), "simulations", "*", "*", "work"))
	if err != nil || len(left) > 0 {
		t.Fatal(left, err)
	}
	for _, g := range l.office.groups {
		if !gone(g) {
			t.Fatal("a process is left in group", g)
		}
	}
}

// The real command runs on generated files and its report is read back. It finds
// what the arithmetic of the other tests finds.
func TestReplicate(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	w := l.begin(l.save(plan(t, "simulation.json", l.analyse(nil)), 0))
	check := func(w *work, key string, rep int, offset float64) {
		t.Helper()
		got, err := w.replicate(context.Background(), w.at(key), rep)
		must(t, err)
		want, err := team(offset)(w.setup, w.at(key), rep)
		must(t, err)
		if got.Outcome != want.Outcome || got.Class != want.Class || len(got.Terms) != len(want.Terms) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		for i, g := range got.Terms {
			w := want.Terms[i]
			near(t, "estimate", g.Estimate, w.Estimate)
			near(t, "se", g.SE, w.SE)
			near(t, "low", g.CI[0], w.CI[0])
			near(t, "high", g.CI[1], w.CI[1])
			if g.Term != w.Term || g.DF != nil {
				t.Fatal(g, w)
			}
		}
		empty(t, l)
	}
	check(w, "known", 1, 0)
	check(w, "loss", 7, 0)
	check(w, "unequal", 3, 0)
	check(w, "bad", 1, 0)

	b, err := os.ReadFile(examples + "inflated.py")
	must(t, err)
	ref := l.analyse(func(a *design.Analysis) {
		l.uses(string(b))(a)
		var files []any
		var m struct{ Files []any }
		must(t, json.Unmarshal(a.Manifest, &m))
		var old struct{ Files []any }
		must(t, json.Unmarshal(analysis(t).Manifest, &old))
		files = append(m.Files, old.Files[3])
		a.Manifest = edit(t, a.Manifest, files, "files")
	})
	check(l.begin(l.save(plan(t, "simulation.json", ref), 1)), "known", 1, 2)
}

const sleeper = `import subprocess,sys,time,os
child = subprocess.Popen(["/bin/sleep","600"],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
open(os.environ["SLEEPERS"],"w").write(str(child.pid))
time.sleep(600)
`

// alive reports whether the grandchild that the script wrote down still runs.
func alive(t testing.TB, file string) bool {
	b, err := os.ReadFile(file)
	must(t, err)
	pid, err := strconv.Atoi(string(b))
	must(t, err)
	return syscall.Kill(pid, 0) == nil
}

func await(t testing.TB, file string) {
	t.Helper()
	for range 3000 {
		if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the script did not start")
}

// A script that never ends is counted as such, and takes its children along. One
// that is cut off from outside is not counted at all.
func TestNothingKeepsRunning(t *testing.T) {
	note := filepath.Join(t.TempDir(), "child")
	t.Setenv("SLEEPERS", note)
	l := fresh(t)
	ref := l.analyse(func(a *design.Analysis) {
		l.uses(sleeper)(a)
		a.Manifest = edit(t, a.Manifest, 3, "steps", 0, "timeout_seconds")
	})
	w := l.begin(l.save(plan(t, "simulation.json", ref), 0))
	r, err := w.replicate(context.Background(), w.at("zero"), 1)
	must(t, err)
	if r.Outcome != TimedOut || alive(t, note) {
		t.Fatal(r)
	}
	empty(t, l)

	must(t, os.Remove(note))
	w = l.begin(l.save(plan(t, "simulation.json", l.analyse(l.uses(sleeper))), 1))
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan time.Time, 1)
	go func() { await(t, note); stopped <- time.Now(); cancel() }()
	_, err = l.Run(ctx, w.job, w.ref)
	is(t, err, context.Canceled)
	if alive(t, note) || time.Since(<-stopped) > 30*time.Second { // the script has a minute
		t.Fatal("the child outlived the cancellation")
	}
	empty(t, l)
	reps, _, err := l.reps(w.setup, w.at("zero"))
	must(t, err)
	if _, err = l.finished(w.ref); len(reps) > 0 || !errors.Is(err, os.ErrNotExist) {
		t.Fatal(reps, err)
	}

	// Whatever is left in the group stops the work, whoever was to end it.
	l.script("other.py", "raise SystemExit('quick: done')\n")
	w = l.begin(ref2(l, w.ref))
	l.office.leave = true
	_, err = w.replicate(context.Background(), w.at("zero"), 2)
	is(t, err, ErrRunning)
	l.office.leave = false
	must(t, end(l.office.groups[len(l.office.groups)-1]))
}

// A process that dies while a script runs leaves the script behind. The next one
// ends it before it goes on.
func TestAfterACrash(t *testing.T) {
	const home = "SIMULATE_CRASH"
	if dir := os.Getenv(home); dir != "" {
		root, err := os.OpenRoot(filepath.Join(dir, "workspace"))
		must(t, err)
		l := &lab{t: t, folder: filepath.Join(dir, "scripts"), office: &office{dir: dir, jobs: map[string]Task{}, asked: map[string]string{}}}
		l.Store = &Store{Design: &design.Store{Journal: &refs.Journal{Root: root}, Causal: graph{}}, Jobs: l.office,
			Files: func(refs.Study) (*os.Root, error) { return os.OpenRoot(l.folder) }}
		var ref refs.Ref
		must(t, json.Unmarshal([]byte(os.Getenv("SIMULATE_PLAN")), &ref))
		_, err = l.Run(context.Background(), l.dispatch(ref), ref)
		t.Fatal("it was meant to be killed", err)
	}
	dir := t.TempDir()
	note := filepath.Join(dir, "child")
	t.Setenv("SLEEPERS", note)
	l := fresh(t)
	ref := l.save(plan(t, "simulation.json", l.analyse(l.uses(sleeper))), 0)
	must(t, os.Symlink(l.root().Name(), filepath.Join(dir, "workspace")))
	must(t, os.Symlink(l.folder, filepath.Join(dir, "scripts")))
	name, err := json.Marshal(ref)
	must(t, err)
	c := exec.Command(os.Args[0], "-test.run=^TestAfterACrash$")
	c.Env = append(os.Environ(), "SIMULATE_CRASH="+dir, "SIMULATE_PLAN="+string(name))
	must(t, c.Start())
	await(t, note)
	must(t, c.Process.Kill())
	_ = c.Wait()
	if !alive(t, note) {
		t.Fatal("nothing was left behind, so this shows nothing")
	}
	l.office.dir = dir
	l.dispatch(ref) // another job goes on
	l.script("other.py", "raise SystemExit('quick: done')\n")
	next := ref2(l, ref)
	l.office.price = 1
	l.office.at = func(int) {
		if alive(t, note) {
			t.Error("the next script started beside the old one")
		}
	}
	job := l.dispatch(next)
	if job == "job-1" {
		t.Fatal("the same job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_, err = l.Run(ctx, job, next)
	is(t, err, context.DeadlineExceeded)
	if alive(t, note) {
		t.Fatal("the old script still runs")
	}
	_, old := l.used(ref)
	if !slices.Equal(l.office.cleared, []string{"job-1"}) || old.cost != 0 || old.ms < 1 || old.ms > 60_000 {
		t.Fatal(l.office.cleared, old)
	}
	empty(t, l)
}

// ref2 saves the next version of a plan for the script as it is now.
func ref2(l *lab, old refs.Ref) refs.Ref {
	b, err := os.ReadFile(filepath.Join(l.folder, "other.py"))
	must(l.t, err)
	return l.save(plan(l.t, "simulation.json", l.analyse(l.uses(string(b)))), old.Version)
}
