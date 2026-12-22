package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// view records that the researcher opened a run.
func (f *jobFixture) view(t *testing.T, id, run string) {
	t.Helper()
	x, e := f.Facts(run)
	require(t, e)
	at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256},
		Context: lineage.Context{Study: "t01", Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}}
	s := session.Store{Workspace: f.work, Study: "t01"}
	_, e = s.Append(session.Event{Actor: "researcher", Type: "view", RequestID: id, Pos: &session.Position{Place: at, Viewport: session.Viewport{Map: "tree", Zoom: 1}, Filters: map[string]json.RawMessage{}}})
	require(t, e)
}

// The command is killed at each step of an adoption. Sending it again leaves one
// decision, with what had been seen before the first try.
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
	for i, stage := range []string{"decision-intent", "decision-output", "decision-recorded", "decision-indexed"} {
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
			var outputs []string
			for range 2 {
				c, said := adopt(append(more, "-request-id", request)...)
				out, e := c.Output()
				if e != nil || said.Len() != 0 {
					t.Fatal(stage, entry, e, said)
				}
				outputs = append(outputs, string(out))
			}
			now := log()
			x := now.Find(record.ID(request))
			if outputs[0] != outputs[1] || len(now) != before+1 || x == nil || x.Entry != entry || (x.PreviewSHA256 != nil) != (entry == record.EntryCLI) || x.DecidedBy != "tester" {
				t.Fatal(stage, entry, outputs, len(now), x)
			}
			// Each earlier round added one view.
			if n := int64(2*i + 1); entry == record.EntryLegacy && x.Seen.Events != n || entry == record.EntryCLI && x.Seen.Events != n+1 {
				t.Fatal(stage, entry, x.Seen.Events)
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
	c, said := adopt("-preview", "short")
	if out, e := c.Output(); e == nil || len(out) != 0 {
		t.Fatal(string(out), said)
	}
}
