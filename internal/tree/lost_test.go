package tree

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	papers "github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Whatever is taken away from the records, the last line of a log, a file or a
// folder, the tree either shows the same as before or says that something is wrong,
// in general or about a node. Two folders are named by nothing else: that of an
// authorization that was not used, which is then asked for again, and that of what
// the tree itself keeps.
func TestNothingLostUnnoticed(t *testing.T) {
	t.Parallel()
	d := setup(t)
	me := refs.Researcher()
	start, e := d.from.Library.SaveStart(t01, me, papers.StartRequest{RequestID: "s", Kind: "question", Original: "起点的问题"})
	must(t, e)
	_, e = d.from.Library.SaveIdea(t01, me, papers.IdeaRequest{Head: papers.Head{RequestID: "i", ID: "i"}, Idea: papers.Idea{Text: "念头", Anchor: start.Ref, Kind: "note"}})
	must(t, e)
	p, idle, asked := d.previewed(t, d.restore(t)), d.propose(t, users), d.previewed(t, d.propose(t, every))
	made := d.run(t, p)
	d.decide(t, record.AdoptException, func(q *decision.Request) { q.Exception = &record.Exception{Proposal: p.ID, Run: made} })
	d.reject(t, idle)
	unused := "work/authorizations/" + d.authorize(t, asked)
	d.ask(t, jobs.Synthetic, "task-1", asked)
	_, e = d.Tree.Act(t01, me, Action{RequestID: "a", Kind: Archive, Target: proposal(asked).String()})
	must(t, e)
	_, e = d.Tree.Global(t01)
	must(t, e)

	var v *View
	look := func() (string, int) {
		d.from.previews, d.from.archives = nil, nil
		v = d.see(t, t01)
		told := len(v.Problems)
		for _, n := range v.nodes {
			if n.Problem != "" {
				told++
			}
		}
		raw, e := json.Marshal([]any{v.Graph(), v.Pending(), v.global()})
		must(t, e)
		return string(raw), told
	}
	whole, problems := look()
	if problems != 0 {
		t.Fatal(problems, "problems")
	}
	check := func(what string) {
		t.Helper()
		now, problems := look()
		if what == unused {
			if !slices.Contains(v.asks(asked.ID), RunAuthorization) {
				t.Errorf("%s is lost, and nobody asks for another one", what)
			}
		} else if now != whole && problems == 0 && what != "work/"+stateDir {
			t.Errorf("%s is lost, and nobody is told", what)
		}
	}
	names := []string{}
	for _, dir := range []string{d.work, d.runs} {
		must(t, filepath.WalkDir(dir, func(name string, _ os.DirEntry, e error) error {
			if name != dir {
				names = append(names, name)
			}
			return e
		}))
	}
	gone := t.TempDir() + "/gone"
	for _, name := range names {
		short := strings.TrimPrefix(name, filepath.Dir(d.work)+"/")
		must(t, os.Rename(name, gone))
		check(short)
		os.RemoveAll(name) // a lock that was made again
		must(t, os.Rename(gone, name))
		if strings.HasSuffix(name, ".jsonl") {
			raw, e := os.ReadFile(name)
			must(t, e)
			must(t, os.WriteFile(name, raw[:strings.LastIndex(string(raw[:len(raw)-1]), "\n")+1], 0600))
			check("the last line of " + short)
			must(t, os.WriteFile(name, raw, 0600))
		}
	}
	if now, problems := look(); now != whole || problems != 0 {
		t.Error("the records did not come back", problems)
	}
}

// A handoff that was really made and opened shows what its sender saw.
func TestOpenedHandoff(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, idle := d.previewed(t, d.restore(t)), d.propose(t, users)
	made := d.run(t, p)
	d.decide(t, record.AdoptException, func(q *decision.Request) { q.Exception = &record.Exception{Proposal: p.ID, Run: made} })
	d.reject(t, idle)
	q := bundle.Request{Profile: bundle.Handoff, Study: bundle.Study(t01), Settings: bundle.Settings{IncludeRaw: true}}
	plan, e := bundle.Preview(d.runs, d.work, q)
	must(t, e)
	_, e = bundle.Export(d.runs, d.work, bundle.ExportRequest{Request: q, RequestID: "h", PreviewSHA256: plan.PreviewSHA256})
	must(t, e)
	to := t.TempDir() + "/opened"
	_, e = bundle.Open(d.work+"/bundles/h.zip", to)
	must(t, e)
	got := &desk{runs: to + "/runs", work: to + "/workspace", base: d.base}
	got.Dispatcher, e = branch.Open(got.runs, got.work)
	must(t, e)
	t.Cleanup(func() { got.Dispatcher.Close() })
	got.Tree = &Tree{Root: got.Workspace(), Sources: []Source{&Records{Dispatcher: got.Dispatcher, Runs: got.runs, Library: &papers.Store{Journal: &refs.Journal{Root: got.Workspace()}}}}}
	before := everything(t, to)
	ours, theirs := d.see(t, t01), got.see(t, t01)
	same(t, "nodes", len(theirs.nodes), len(ours.nodes))
	for k, n := range ours.nodes {
		if x := theirs.nodes[k]; x == nil || x.state != n.state || x.Problem != "" || x.Mainline != n.Mainline {
			t.Errorf("%v %+v", k, x)
		}
	}
	if len(theirs.Problems) != 0 {
		t.Errorf("%+v", theirs.Problems)
	}
	same(t, "files", everything(t, to), before)
}
