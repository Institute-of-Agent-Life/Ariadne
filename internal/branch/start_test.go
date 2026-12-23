package branch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Two programs start outside of a job: the preview of a new batch that an adoption
// is checked with, and the probes before a reuse. Neither starts while the
// decisions cannot be read.
func TestUnreadableStarts(t *testing.T) {
	t.Parallel()
	log := filepath.Join(t.TempDir(), "starts")
	mark := fmt.Sprintf("open(%q, 'a').write('x')\n", log)
	f := setup(t, "t01", "base", func(src string) {
		const script, first = "scripts/pipeline.py", "import subprocess\nimport sys\n"
		patch(t, src, script, first, first+"if '--with-batch' in sys.argv: "+mark)
		path := filepath.Join(src, "t01/base.manifest.json")
		var m map[string]any
		must(t, json.Unmarshal(read(t, path), &m))
		for _, name := range []string{"one", "two"} {
			m["env_probes"] = append(m["env_probes"].([]any), map[string]any{"name": name, "argv": []string{"/usr/bin/python3", "-c", mark}, "timeout_seconds": 30})
		}
		save(t, path, m)
	})
	starts := func() int {
		b, e := os.ReadFile(log)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
		return len(b)
	}
	p := f.propose(t, input(f.base, "record", f.selection(t, "c00650"), Change{Lever: "restore_record", Add: []string{"c00650"}}))
	req, opt := f.authorize(t, p), RunOptions{Deterministic: true, Random: "none"}
	res, e := f.RunWithOptions(req, opt)
	must(t, e)
	count := func(what string, want int, do func() error) error {
		t.Helper()
		before := starts()
		e := do()
		if n := starts() - before; n != want {
			t.Errorf("%s: %d starts, want %d (%v)", what, n, want, e)
		}
		return e
	}
	adopt := func(request string) func() error {
		return func() error { _, e := f.AdoptRequest(request, p.ID, res.Run, "tester"); return e }
	}
	must(t, count("adoption", 2, adopt("first")))
	intent := filepath.Join(f.work, "decisions/intents/first.json")
	whole := read(t, intent)
	damage := func() { must(t, os.WriteFile(intent, whole[:len(whole)/2], 0600)) }
	repair := func() { must(t, os.WriteFile(intent, whole, 0600)) }

	damage()
	for range 2 {
		if e := count("adoption, unreadable", 0, adopt("second")); !errors.Is(e, decisions.ErrDamaged) {
			t.Error(e)
		}
	}
	repair()
	must(t, count("adoption, readable again", 2, adopt("second")))

	// The decisions were readable when the request was reviewed.
	opt.ReuseFrom = jobs.ID(req.RequestID)
	reuse := func(request string, reviewed func()) func() error {
		return func() error {
			f.Configure = func(s *jobs.Store) {
				check := s.Check
				s.Check = func(j *jobs.Job) error {
					if j.RequestID == request && reviewed != nil {
						reviewed()
						reviewed = nil
					}
					return check(j)
				}
			}
			defer func() { f.Configure = nil }()
			next := req
			next.RequestID = request
			got, e := f.RunWithOptions(next, opt)
			if e == nil && got.Run != res.Run {
				t.Error(got)
			}
			return e
		}
	}
	if e := count("reuse, unreadable", 0, reuse("reuse", damage)); !errors.Is(e, jobs.ErrUnverified) || !errors.Is(e, decisions.ErrDamaged) {
		t.Error(e)
	}
	if _, e := os.Stat(filepath.Join(f.work, "requests/reuse.json")); !errors.Is(e, os.ErrNotExist) {
		t.Error("registered", e)
	}
	if said := string(read(t, filepath.Join(f.work, "refusals.jsonl"))); !strings.Contains(said, `"request_id":"reuse"`) {
		t.Error("no refusal", said)
	}
	repair()
	must(t, count("reuse, readable again", 2, reuse("reuse", nil)))
}
