package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// view records that the researcher opened a run.
func (f *jobFixture) view(t *testing.T, id, run string) {
	t.Helper()
	x, e := f.Facts(run)
	require(t, e)
	at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256},
		Context: lineage.Context{Study: "t01", Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}}
	s := session.Store{Workspace: f.work, Study: refs.Study{ID: "t01", Synthetic: true}}
	_, e = s.Append(session.Event{Actor: "researcher", Type: "view", RequestID: id, Pos: &session.Position{Place: at, Viewport: session.Viewport{Map: "tree", Zoom: 1}, Filters: map[string]json.RawMessage{}}})
	require(t, e)
}

// The command is killed at each step of an adoption, and an unrelated writer has the
// lock next. Sending it again twice at once, together with another request of that id,
// leaves one decision, with what had been seen before the first try.
func TestAdoptCommand(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, nil)
	p := f.record(t)
	a := f.authorize(t, p)
	r, e := f.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"})
	require(t, e)
	instrument(t, f)
	adopt := func(more ...string) (*exec.Cmd, *bytes.Buffer) {
		c := f.command(append([]string{"branch", "adopt", "-proposal", p.ID, "-run", r.Run, "-by", "tester"}, more...)...)
		var said bytes.Buffer
		c.Stderr = &said
		return c, &said
	}
	log := func() record.Log {
		all, e := record.All(f.Workspace())
		require(t, e)
		return all
	}
	f.view(t, "view", f.base)
	views := int64(1)
	for _, stage := range []string{"http-indexed", "decision-intent", "decision-output", "decision-recorded", "decision-indexed"} {
		for _, entry := range []string{record.EntryLegacy, record.EntryCLI} {
			before := len(log())
			var more []string
			if entry == record.EntryCLI {
				c, said := adopt("-preview", strings.Repeat("0", 64))
				out, e := c.Output()
				var failed *exec.ExitError
				var shown decision.Preview
				if !errors.As(e, &failed) || failed.ExitCode() != 2 || json.Unmarshal(out, &shown) != nil || len(shown.SHA256) != 64 || len(log()) != before {
					t.Fatal(e, string(out), said)
				}
				more = []string{"-preview", shown.SHA256}
			}
			// The command says its request before it writes anything.
			c, said := adopt(more...)
			stopPoint(t, c, stage)
			killCore(t, c)
			_, request, ok := strings.Cut(strings.TrimSpace(said.String()), "-request-id ")
			if !ok || strings.ContainsAny(request, " \n") {
				t.Fatal(stage, said)
			}
			f.view(t, request, r.Run)
			f.proposal(t, "unrelated-"+request)
			type result struct {
				other     bool
				out, said string
				e         error
			}
			results := make(chan result, 3)
			require(t, f.Jobs().Locked(func() error {
				for i := range cap(results) {
					again := slices.Concat(more, []string{"-request-id", request})
					if i == 1 {
						again = append(again, "-by", "somebody")
					}
					go func() {
						c, said := adopt(again...)
						out, e := c.Output()
						results <- result{i == 1, string(out), said.String(), e}
					}()
				}
				time.Sleep(500 * time.Millisecond) // they come while somebody else has the lock
				return nil
			}))
			var outputs []string
			for range cap(results) {
				switch x := <-results; {
				case x.other:
					if x.e == nil || !strings.Contains(x.said, branch.ErrConflict.Error()) {
						t.Fatal(stage, entry, x)
					}
				case x.e != nil || x.said != "":
					t.Fatal(stage, entry, x)
				default:
					outputs = append(outputs, x.out)
				}
			}
			now := log()
			x := now.Find(record.ID(request))
			if outputs[0] != outputs[1] || len(now) != before+1 || x == nil || x.Entry != entry || (x.PreviewSHA256 != nil) != (entry == record.EntryCLI) || x.DecidedBy != "tester" {
				t.Fatal(stage, entry, outputs, len(now), x)
			}
			seen := views
			if stage == "http-indexed" {
				seen++ // nothing was decided yet, so what was looked at since counts too
			}
			if views++; x.Seen.Events != seen {
				t.Fatal(stage, entry, x.Seen.Events, seen)
			}
			list, e := f.Adoptions()
			require(t, e)
			if len(list) != 1 || list[0].ID != x.Output("adoption").ID {
				t.Fatal(stage, list)
			}
			back := decision.Request{RequestID: branch.NewRequestID(), Study: x.Study, Kind: record.Withdraw, By: "tester", Reason: "synthetic", Withdraw: &decision.Withdraw{TargetDecision: x.ID}}
			v, e := decision.Examine(f.Dispatcher, back)
			require(t, e)
			back.PreviewSHA256 = v.SHA256
			_, e = decision.Decide(f.Dispatcher, back)
			require(t, e)
		}
	}
	// A flag without a usable value is refused. It is not taken for a flag that was
	// left out, and nothing is written.
	written := func() (all []string) {
		for _, dir := range []string{"adoptions", "decisions", "decisions/intents", "http-requests/adoption", "http-requests/decision"} {
			list, e := os.ReadDir(f.work + "/" + dir)
			require(t, e)
			for _, x := range list {
				all = append(all, dir+"/"+x.Name())
			}
		}
		return all
	}
	before := written()
	for _, bad := range [][]string{{"-preview", ""}, {"-preview="}, {"-preview", "short"}, {"-preview", strings.Repeat("0", 64)}, {"-request-id", ""}, {"-request-id="}} {
		c, said := adopt(bad...)
		if out, e := c.Output(); e == nil || !slices.Equal(written(), before) {
			t.Fatal(bad, string(out), said)
		}
	}
	// An id that went through with a preview means nothing else without one, and
	// the other way round.
	c, said := adopt("-preview", strings.Repeat("0", 64))
	out, _ := c.Output()
	var shown decision.Preview
	require(t, json.Unmarshal(out, &shown))
	all := log()
	for _, entry := range []string{record.EntryLegacy, record.EntryCLI} {
		x := all[slices.IndexFunc(all, func(x record.Decision) bool { return x.Entry == entry })]
		again := []string{"-request-id", x.RequestID}
		if entry == record.EntryLegacy {
			again = append(again, "-preview", shown.SHA256)
		}
		c, said = adopt(again...)
		if out, e := c.Output(); e == nil || !strings.Contains(said.String(), branch.ErrConflict.Error()) || !slices.Equal(written(), before) {
			t.Fatal(entry, string(out), said)
		}
	}
	// Neither does it at the entry that is not the command line.
	x := all[slices.IndexFunc(all, func(x record.Decision) bool { return x.Entry == record.EntryCLI })]
	same := decision.Request{RequestID: x.RequestID, Study: x.Study, Kind: x.Kind, By: x.DecidedBy, Reason: x.Reason, PreviewSHA256: *x.PreviewSHA256, Exception: x.Exception}
	if got, e := decision.Decide(f.Dispatcher, same); !errors.Is(e, branch.ErrConflict) || !slices.Equal(written(), before) {
		t.Fatal(got, e)
	}
	// Nobody could finish an adoption whose id was not shown.
	if _, e := branchAction([]string{"adopt", "-runs", f.runs, "-workspace", f.work, "-proposal", p.ID, "-run", r.Run, "-by", "tester"}, broken{}); !errors.Is(e, errBroken) || !slices.Equal(written(), before) {
		t.Fatal(e)
	}
}

// The command starts no preview of a new batch while the decisions cannot be read.
func TestUnreadableAdopt(t *testing.T) {
	t.Parallel()
	log := filepath.Join(t.TempDir(), "starts")
	f := jobSetup(t, func(_ *baseline.Manifest, src string) {
		file, first := filepath.Join(src, "scripts/pipeline.py"), []byte("import subprocess\nimport sys\n")
		mark := fmt.Appendf(bytes.Clone(first), "if '--with-batch' in sys.argv: open(%q, 'a').write('x')\n", log)
		require(t, os.WriteFile(file, bytes.Replace(data(t, file), first, mark, 1), 0600))
	})
	p := f.record(t)
	a := f.authorize(t, p)
	r, e := f.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"})
	require(t, e)
	adopt := func(request string) (string, error) {
		c := f.command("branch", "adopt", "-proposal", p.ID, "-run", r.Run, "-by", "tester", "-request-id", request)
		c.Stderr = nil
		out, e := c.CombinedOutput()
		return string(out), e
	}
	out, e := adopt("first")
	require(t, e)
	intent := filepath.Join(f.work, "decisions/intents/first.json")
	whole := data(t, intent)
	require(t, os.WriteFile(intent, whole[:len(whole)/2], 0600))
	if out, e = adopt("second"); e == nil || !strings.Contains(out, record.ErrDamaged.Error()) || string(data(t, log)) != "xx" {
		t.Fatal(e, out, string(data(t, log)))
	}
	require(t, os.WriteFile(intent, whole, 0600))
	if out, e = adopt("second"); e != nil || string(data(t, log)) != "xxxx" {
		t.Fatal(e, out, string(data(t, log)))
	}
}

var errBroken = errors.New("broken")

// broken is an output that nobody reads any more.
type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errBroken }
