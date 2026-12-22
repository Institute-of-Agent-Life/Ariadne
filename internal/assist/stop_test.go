package assist

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// at runs do once when the store reaches a named boundary.
func (f *fixture) at(point string, do func()) {
	done := false
	f.s.Fault = func(name string) error {
		if name == point && !done {
			done = true
			do()
		}
		return nil
	}
}

func TestWithdrawnBeforeStart(t *testing.T) {
	var cases []string
	for _, point := range []string{"external-delivered", "assist-copied", "assist-ready"} {
		cases = append(cases, point+" revoke", point+" cancel")
	}
	rounds(t, cases, func(f *fixture, name string) {
		t := f.T
		point, how, _ := strings.Cut(name, " ")
		f.body("agent edit_pipeline")
		f.at(point, func() {
			if how == "revoke" {
				f.publish(false)
			} else {
				must(t, f.s.Control(jobs.ID(f.binding.RequestID), "stop"))
			}
		})
		_, e := f.r.Start(f.binding)
		j := f.job()
		st, err := budget.Status(f.s, "t01", "")
		must(t, err)
		if !errors.Is(e, ErrStopped) || j.Exec != "abandoned" || !j.StopRequested || j.Accepted != "" || len(f.lines("launches")) != 0 || st.Count != 0 {
			t.Fatal(e, j.Exec, j.Accepted, f.lines("launches"), st)
		}
		_, e = f.s.Root.Lstat(copyDir(j.ID))
		if (point == "external-delivered") != errors.Is(e, os.ErrNotExist) {
			t.Fatal("copy", e)
		}
		if len(f.changeFiles()) != 0 || !slices.Contains(f.result().codes(), "stopped") {
			t.Fatal(f.result())
		}
		// A new grant does not bring the old job back.
		f.publish(true)
		if again, e := f.r.Start(f.binding); e != nil || again.Exec != "abandoned" || len(f.lines("launches")) != 0 {
			t.Fatal(e)
		}
	})
}

func TestStopRunning(t *testing.T) {
	const busy = "echo '# n' >>scripts/clean.py; echo up >\"$T/up\"; while :; do sleep 0.05; done"
	cases := map[string]struct {
		body, how, state, outcome, signal string
	}{
		"revoked":            {busy, "revoke", "stopped", "stopped", "terminated"},
		"cancelled":          {busy, "cancel", "stopped", "stopped", "terminated"},
		"ignores the signal": {"trap '' TERM; " + busy, "cancel", "stopped", "stopped", "killed"},
		"child ignores it":   {"(trap '' TERM; echo up >\"$T/up\"; while :; do sleep 0.05; done) & wait", "cancel", "stopped", "stopped", "terminated"},
		"exits with zero":    {"trap 'exit 0' TERM; " + busy, "cancel", "stopped", "stopped", ""},
		"suspended":          {"echo '# n' >>scripts/clean.py; echo up >\"$T/up\"; kill -STOP $$", "cancel", "stopped", "stopped", "terminated"},
		"too long":           {"trap '' TERM; " + busy, "", "timeout", "failed", "killed"},
		"killed":             {"echo '# n' >>scripts/clean.py; kill -9 $$", "", "killed", "failed", "killed"},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		c := cases[name]
		f.body(c.body)
		os.Remove(f.tools + "/up")
		f.r.Channel.Limit = 40 * time.Second
		if name == "too long" {
			f.r.Channel.Limit = time.Second
		}
		asked := make(chan error, 1)
		if c.how == "" {
			asked <- nil
		} else {
			go func() {
				for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
					if _, e := os.Stat(f.tools + "/up"); e == nil {
						if c.how == "cancel" {
							asked <- f.s.Control(jobs.ID(f.binding.RequestID), "stop")
							return
						}
						root, e := os.OpenRoot(f.ws)
						if e == nil {
							defer root.Close()
							other := attached(root)
							var p policy.Policy
							if p, e = policy.Current(other, "t01"); e == nil {
								p.Grants = nil
								e = policy.Publish(other, p, true, p.Version)
							}
						}
						asked <- e
						return
					}
				}
				asked <- errors.New("the assistant never came up")
			}()
		}
		began := time.Now()
		j, r := f.start()
		must(f.T, <-asked)
		if j.Outcome != c.outcome || r.Exit.State != c.state || r.CodeChange != "" || len(f.changeFiles()) != f.kept || r.Exit.Signal != c.signal {
			f.Fatalf("%s %+v", j.Outcome, r)
		}
		if name != "child ignores it" && len(r.Changes) != 1 {
			f.Fatal("the edits are not listed", r.Changes)
		}
		if took := time.Since(began); took > 25*time.Second {
			f.Fatal("too slow", took)
		}
		f.finished()
		if c.how == "revoke" {
			f.publish(true)
		}
	})
}

// session starts a child in its own session. The leader exits at once.
const session = `
import os, sys, time
if os.fork():
    os._exit(0)
os.setsid()
with open(sys.argv[1], "w") as f:
    f.write(str(os.getpid()))
mode = sys.argv[2]
end = time.time() + 60
stream = open("scripts/clean.py", "a") if mode == "open" else None
if mode == "elsewhere":
    for fd in range(3):
        os.close(fd)
    path = os.path.abspath("scripts/clean.py")
    os.chdir("/")
while time.time() < end:
    if mode == "elsewhere":
        with open(path, "a") as f:
            f.write("# late\n")
    time.sleep(0.01)
`

func TestDetachedChildren(t *testing.T) {
	codes := map[string]string{"same group": "", "idle": "process_in_copy", "open": "process_in_copy", "elsewhere": "still_changing"}
	rounds(t, slices.Collect(keys(codes)), func(f *fixture, mode string) {
		t := f.T
		if mode == "same group" {
			f.body("(while :; do sleep 0.02; done) & agent edit_pipeline")
			if j, r := f.start(); j.Outcome != "succeeded" || r.CodeChange == "" {
				t.Fatalf("%+v", r)
			}
			f.finished()
			return
		}
		os.Remove(f.tools + "/child")
		f.body(`/usr/bin/python3 -I "$T/session.py" "$T/child" ` + mode + `
while [ ! -s "$T/child" ]; do sleep 0.02; done
agent edit_pipeline`)
		must(t, os.WriteFile(f.tools+"/session.py", []byte(session), 0600))
		defer func() {
			f.sweep("child")
			for _, pid := range f.lines("child") {
				for end := time.Now().Add(3 * time.Second); exec.Command("ps", "-p", pid).Run() == nil; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Error("child still running", pid)
						break
					}
				}
			}
		}()
		j, r := f.start()
		f.refused(j, r, codes[mode])
		f.finished()
	})
}

func TestSharedOrigin(t *testing.T) {
	t.Parallel()
	f := setup(t, "agent edit_pipeline")
	yuki := jobs.Binding{Kind: "yuki", RequestID: "remote", TaskID: "task", StepKey: "remote", OriginStep: "origin", Executor: f.fp, GrantIDs: []string{"edit"}, PolicyVersion: 1,
		Yuki: &jobs.YukiBinding{Origin: "https://example.invalid", Operation: "message", PayloadHash: digest(nil)}}
	// Without policy the job layer alone must refuse the second executor.
	root, e := os.OpenRoot(f.ws)
	must(t, e)
	defer root.Close()
	bare := &jobs.Store{Root: root}
	tried := false
	f.at("assist-started", func() {
		tried = true
		_, e := bare.ExecuteExternal(yuki, func(*jobs.Job) error { t.Error("delegated twice"); return nil })
		if !errors.Is(e, jobs.ErrConflict) {
			t.Error(e)
		}
	})
	if j, _ := f.start(); !tried || j.Outcome != "succeeded" {
		t.Fatal(tried, j.Outcome)
	}
}

func TestWaitingForPrice(t *testing.T) {
	t.Parallel()
	f := setup(t, "agent edit_pipeline")
	must(t, budget.Publish(f.s, budget.Config{Prices: map[string]int64{}}, true, 1))
	j, e := f.r.Start(f.binding)
	must(t, e)
	if j.Waiting != "budget_confirm" || len(f.lines("launches")) != 0 {
		t.Fatal(j.Exec, j.Waiting)
	}
	must(t, budget.Confirm(f.s, j.ID, 9, true))
	if j, e = f.s.ContinueExternal(j.ID, f.r.Execute); e != nil || j.Outcome != "succeeded" || len(f.lines("launches")) != 1 {
		t.Fatal(e, j)
	}
}

var crashPoints = map[string]int{"assist-copied": 0, "assist-started": 1, "assist-exited": 1, "assist-content": 1, "assist-change": 1}

// crashChild is the core in another process. It dies at one boundary.
func crashChild() {
	study.source, study.runs, study.run = os.Getenv("ASSIST_SOURCE"), os.Getenv("ASSIST_RUNS"), os.Getenv("ASSIST_RUN")
	fail := func(e error) {
		if e != nil {
			fmt.Println(e)
			os.Exit(2)
		}
	}
	fail(openStudy())
	root, e := os.OpenRoot(os.Getenv("ASSIST_WORK"))
	fail(e)
	s := attached(root)
	var b jobs.Binding
	fail(decode(os.Getenv("ASSIST_BINDING"), &b))
	s.Fault = func(name string) error {
		if name == os.Getenv("ASSIST_CRASH") {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			<-time.After(10 * time.Second)
		}
		return nil
	}
	_, e = newRunner(s).Start(b)
	fail(e)
	fail(errors.New("not interrupted"))
}

func TestCoreDies(t *testing.T) {
	rounds(t, slices.Collect(keys(crashPoints)), func(f *fixture, point string) {
		t, launches := f.T, crashPoints[point]
		f.body("agent edit_pipeline")
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "ASSIST_CRASH="+point, "ASSIST_WORK="+f.ws, "ASSIST_SOURCE="+study.source, "ASSIST_RUNS="+study.runs, "ASSIST_RUN="+study.run, "ASSIST_BINDING="+encode(f.binding))
		out, _ := c.CombinedOutput()
		if ws, ok := c.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGKILL {
			t.Fatal(c.ProcessState, string(out))
		}
		// The assistant outlives the core here. Let it end before the check.
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			started := f.lines("pids")
			if len(started) == launches && !slices.ContainsFunc(started, func(pid string) bool {
				var n int
				fmt.Sscan(pid, &n)
				return syscall.Kill(-n, 0) == nil
			}) {
				break
			}
			if time.Now().After(end) {
				t.Fatal("assistant", started)
			}
		}
		store, runner := f.s, f.r
		defer func() { f.s, f.r = store, runner }()
		for range 2 {
			root, e := os.OpenRoot(f.ws)
			must(t, e)
			defer root.Close()
			f.s = attached(root)
			must(t, f.s.Recover())
			f.r = newRunner(f.s)
			j, e := f.r.Start(f.binding)
			must(t, e)
			if j.Exec != "unverified" || j.Outcome == "succeeded" || j.CostState != "unknown" || len(f.lines("launches")) != launches {
				t.Fatal(j.Exec, j.Outcome, j.CostState, f.lines("launches"))
			}
		}
		stored := f.changeFiles()[f.kept:]
		records := slices.DeleteFunc(slices.Clone(stored), func(n string) bool { return !strings.HasSuffix(n, ".json") })
		if (len(stored) > 0) != (point == "assist-content" || point == "assist-change") || (len(records) == 1) != (point == "assist-change") {
			t.Fatal(stored)
		}
		for _, name := range records {
			raw, e := f.s.Root.ReadFile(name)
			must(t, e)
			base := map[string]string{}
			must(t, scripts(base))
			if _, e = policy.ChangedObject(object(), base, raw); e != nil {
				t.Fatal("half a record", e)
			}
		}
		f.finished()
	})
}

// Every name and value the assistant could echo is kept out of what is saved.
func TestNothingRestrictedIsSaved(t *testing.T) {
	t.Parallel()
	rows := strings.Split(readAll(t, study.source+"/data")["comments.csv"], "\n")
	record := strings.Split(rows[1], ",")
	f := setup(t, `echo '`+record[6]+`'
echo '`+record[0]+`' >&2
echo "$`+secretName+`" >scripts/kept.py
echo "$`+secretName+`" >"scripts/$`+secretName+`.py"
echo 1 >'scripts/`+record[0]+`.txt'
agent edit_pipeline`)
	j, r := f.start()
	f.refused(j, r, "credential")
	for _, code := range []string{"log_withheld", "name_withheld"} {
		if !slices.Contains(r.codes(), code) {
			t.Error("missing", code, r.codes())
		}
	}
	// The assistant's own files in the copy are its business. All that this
	// package writes is searched, and the delivered files as they were sent.
	saved := readAll(t, f.ws+"/"+folder(j.ID))
	for name := range saved {
		if strings.HasPrefix(name, "copy/scripts/"+record[0]) {
			delete(saved, name)
		}
	}
	for _, id := range []string{copyID("request"), textID("request")} {
		for name, text := range readAll(t, f.ws+"/egress/"+id) {
			saved[id+"/"+name] = text
		}
	}
	if len(saved) < 10 {
		t.Fatal("too little to search", len(saved))
	}
	searched := 0
	for _, row := range rows[1:] {
		cells := strings.Split(row, ",")
		if len(cells) < 7 {
			continue
		}
		searched++
		for name, text := range saved {
			for _, value := range []string{cells[0], cells[5], cells[6]} {
				if strings.Contains(name+"\n"+text, value) {
					t.Fatalf("%q in %s", value, name)
				}
			}
		}
	}
	if searched != 980 {
		t.Fatal(searched)
	}
	f.noSecret()

	// The value does not appear in errors either.
	g := setup(t, "true")
	for _, name := range []string{secretValue, "ARIADNE_TEST_UNSET", "HOME"} {
		g.next(t)
		g.r.Channel.Credential = name
		if _, e := g.r.Start(g.binding); !errors.Is(e, ErrSetting) || strings.Contains(e.Error(), secretValue) {
			t.Fatal(e)
		}
		if len(g.lines("launches")) != 0 || g.job().Exec != "abandoned" {
			t.Fatal("started")
		}
	}
	g.noSecret()
}

func (f *fixture) noSecret() {
	f.Helper()
	for name, text := range readAll(f.T, f.ws) {
		if strings.Contains(name+"\n"+text, secretValue) {
			f.Error("credential in", name)
		}
	}
}

func TestOnlyReferences(t *testing.T) {
	t.Parallel()
	f := setup(t, "true")
	for _, ref := range []egress.Reference{{Kind: "copy", Seed: "x"}, {Kind: "status", ID: "x"}, {Kind: "reply", ID: "x"}} {
		if _, _, e := f.r.Prepare("another", f.access, "seed", []egress.Reference{ref}); !errors.Is(e, egress.ErrRestricted) {
			t.Error(ref.Kind, e)
		}
	}
	files, text, e := f.r.Prepare("templated", f.access, "seed", []egress.Reference{{Kind: "template", ID: "system"}})
	if e != nil || files != f.binding.CopySHA256 || text == f.binding.InstructionSHA256 {
		t.Fatal(e)
	}
}
