package trust

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

const root = "../.."

var set = sync.OnceValues(func() (*app.Set, error) {
	return app.Build(root, map[string]app.Case{
		"base":    {Manifest: "s002"},
		"real":    {Manifest: "s002", Real: true},
		"refused": {Manifest: "s002", Refused: true},
		"failed":  {Manifest: "s002", Failed: true, Files: map[string]func([]byte) []byte{"scripts/pipeline.py": app.Swap("def run(args):\n", "def run(args):\n    raise SystemExit(4)\n")}},
	})
})

func TestMain(m *testing.M) {
	code := m.Run()
	if s, _ := set(); s != nil {
		os.RemoveAll(s.Dir)
	}
	os.Exit(code)
}

func setup(t *testing.T, names ...string) (s *app.Set, runs, work string) {
	t.Helper()
	s, e := set()
	app.Must(t, e)
	runs, work = t.TempDir(), t.TempDir()
	s.Arrive(t, runs, names...)
	return s, runs, work
}

func refused(t *testing.T, e, want error) {
	t.Helper()
	if !errors.Is(e, want) {
		t.Errorf("got %v, want %v", e, want)
	}
}

func TestRun(t *testing.T) {
	s, runs, work := setup(t, "base", "real", "failed")
	ask := func(name, sha string) error { return Run(runs, work, app.Study, s.IDs[name], sha) }
	sha := func(name string) string { return app.SHA(t, runs, s.IDs[name]) }
	app.Must(t, ask("base", sha("base")))
	refused(t, ask("base", strings.Repeat("0", 64)), refs.ErrDigest)
	refused(t, ask("real", sha("real")), refs.ErrStudy)
	app.Must(t, Run(runs, work, refs.Study{ID: app.Study.ID}, s.IDs["real"], sha("real")))
	refused(t, ask("failed", sha("failed")), ErrUntrusted)
	refused(t, Run(runs, work, app.Study, "nobody", sha("base")), refs.ErrNotFound)
	refused(t, Run(runs, work, app.Study, "../"+s.IDs["base"], sha("base")), refs.ErrNotFound)

	app.Quarantine(t, work, s.IDs["base"])
	refused(t, ask("base", sha("base")), ErrUntrusted)

	// None of them is hidden from whoever wants to look.
	for _, name := range []string{"base", "failed"} {
		v, e := baseline.OpenVerified(runs + "/" + s.IDs[name])
		app.Must(t, e)
		v.Close()
	}
}

// A derived run is evidence only while the job that made it says that it ended
// well, and while the authorization is the one that it was run under.
func TestDerived(t *testing.T) {
	s, runs, work := setup(t, "base")
	d, e := branch.Open(runs, work)
	app.Must(t, e)
	defer d.Close()
	r := app.Derive(t, d, s.IDs["base"], "first")
	sha := app.SHA(t, runs, r.Run)
	app.Must(t, Run(runs, work, app.Study, r.Run, sha))

	jobs, e := os.ReadDir(work + "/jobs")
	app.Must(t, e)
	var job string
	for _, x := range jobs {
		if b, e := os.ReadFile(work + "/jobs/" + x.Name() + "/job.json"); e == nil && strings.Contains(string(b), `"request_id":"first-run"`) {
			job = work + "/jobs/" + x.Name() + "/job.json"
		}
	}
	x, e := branch.Open(runs, work)
	app.Must(t, e)
	defer x.Close()
	auths, e := os.ReadDir(work + "/authorizations")
	if e != nil || len(auths) != 1 {
		t.Fatal(auths, e)
	}
	change := func(file, old, next string) {
		t.Helper()
		b, e := os.ReadFile(file)
		app.Must(t, e)
		if !strings.Contains(string(b), old) {
			t.Fatalf("%s has no %s", file, old)
		}
		app.Must(t, os.WriteFile(file, []byte(strings.Replace(string(b), old, next, 1)), 0600))
		refused(t, Run(runs, work, app.Study, r.Run, sha), ErrUntrusted)
		app.Must(t, os.WriteFile(file, b, 0600))
		app.Must(t, Run(runs, work, app.Study, r.Run, sha))
	}
	change(job, `"exec":"exited"`, `"exec":"running"`)
	change(work+"/authorizations/"+auths[0].Name()+"/authorization.json", `"limit":1`, `"limit":2`)
}

func TestEach(t *testing.T) {
	s, runs, work := setup(t, "base", "real", "failed", "refused") // nothing ran in the last one
	list := func() map[string]Found {
		t.Helper()
		out, order := map[string]Found{}, []string{}
		app.Must(t, Each(runs, work, app.Study, func(f Found) error {
			for name, id := range s.IDs {
				if id == f.ID {
					out[name] = f
				}
			}
			order = append(order, f.ID)
			return nil
		}))
		if !slices.IsSorted(order) || len(order) != len(out) {
			t.Fatal(order)
		}
		return out
	}
	got := list()
	if len(got) != 2 || got["base"].Err != nil || !errors.Is(got["failed"].Err, ErrUntrusted) || !got["failed"].Mine {
		t.Fatal(got)
	}
	// A run that cannot be read any more may have been of any study.
	dir := runs + "/" + s.IDs["base"]
	b, e := os.ReadFile(dir + "/run.json")
	app.Must(t, e)
	app.Must(t, os.WriteFile(dir+"/run.json", append(b, ' '), 0600))
	if got = list(); len(got) != 2 || !errors.Is(got["base"].Err, ErrUnknown) || got["base"].Mine {
		t.Fatal(got)
	}
	// Its receipt still tells that there was one.
	app.Must(t, os.RemoveAll(dir))
	if got = list(); len(got) != 2 || !errors.Is(got["base"].Err, ErrUnknown) {
		t.Fatal(got)
	}
	// The receipt says when, unless there is another one that says something else.
	v, e := baseline.OpenVerified(s.Dir + "/" + s.IDs["base"])
	app.Must(t, e)
	at := v.Record.EndedAt
	v.Close()
	if got["base"].Ended.Format(time.RFC3339Nano) != at {
		t.Error(got["base"].Ended, at)
	}
	name := runs + "/RECEIPTS.jsonl"
	b, e = os.ReadFile(name)
	app.Must(t, e)
	for text, other := range map[string]string{"text": `"2100-01-01T00:00:00Z"`, "number": `7`, "too large": `1e1000`} {
		app.Must(t, os.WriteFile(name, append(slices.Clone(b), bytes.ReplaceAll(b, []byte(`"`+at+`"`), []byte(other))...), 0600))
		if x, ok := list()["base"]; !ok || !x.Ended.IsZero() {
			t.Error(text, ok, x.Ended)
		}
	}
	// A time that no number can hold does not hide the run either.
	app.Must(t, os.WriteFile(name, bytes.ReplaceAll(b, []byte(`"`+at+`"`), []byte(`1e1000`)), 0600))
	if x, ok := list()["base"]; !ok || !errors.Is(x.Err, ErrUnknown) || !x.Ended.IsZero() {
		t.Error("the only receipt", ok, x)
	}
	app.Must(t, os.WriteFile(name, b, 0600))
	stop := errors.New("stop")
	if e := Each(runs, work, app.Study, func(Found) error { return stop }); e != stop {
		t.Fatal(e)
	}
}

// A run is as good as all that it was derived from.
func TestAncestors(t *testing.T) {
	s, runs, work := setup(t, "base")
	d, e := branch.Open(runs, work)
	app.Must(t, e)
	defer d.Close()
	child := app.Derive(t, d, s.IDs["base"], "first")
	grandchild := app.Switch(t, d, child.Run, "second", "all", "text")
	ask := func(id string) error { return Run(runs, work, app.Study, id, app.SHA(t, runs, id)) }
	app.Must(t, ask(child.Run))
	app.Must(t, ask(grandchild.Run))
	app.Quarantine(t, work, child.Run)
	app.Must(t, ask(s.IDs["base"]))
	refused(t, ask(grandchild.Run), ErrUntrusted)
	app.Must(t, os.Remove(work+"/quarantine/"+child.Run+".json"))
	app.Quarantine(t, work, s.IDs["base"])
	refused(t, ask(child.Run), ErrUntrusted)
	refused(t, ask(grandchild.Run), ErrUntrusted)
	app.Must(t, os.Remove(work+"/quarantine/"+s.IDs["base"]+".json"))
	app.Must(t, ask(grandchild.Run))
	app.Must(t, os.RemoveAll(runs+"/"+s.IDs["base"]))
	refused(t, ask(grandchild.Run), ErrUntrusted)
}
