package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	papers "github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var t01 = refs.Study{ID: "t01", Synthetic: true}

// desk is a workspace with real records of the synthetic study t01.
type desk struct {
	*Tree
	*branch.Dispatcher
	from       *Records
	runs, work string
	base       string
	n          int
}

var archiveDir string

// The base is archived once. Every test works on its own copy.
var archived = sync.OnceValues(func() (string, error) {
	dir, e := os.MkdirTemp("", "tree-archive-")
	if e != nil {
		return "", e
	}
	archiveDir = dir
	src := dir + "/source"
	if e = os.CopyFS(src, os.DirFS("../../examples/p02-three-maps/t01")); e != nil {
		return "", e
	}
	line, code, e := baseline.Run(src+"/base.manifest.json", dir+"/runs")
	if e != nil || code != 0 {
		return "", errors.Join(e, errors.New(line))
	}
	return strings.Fields(line)[1], nil
})

func TestMain(m *testing.M) {
	code := m.Run()
	if archiveDir != "" {
		os.RemoveAll(archiveDir)
	}
	os.Exit(code)
}

func setup(t testing.TB) *desk {
	t.Helper()
	base, e := archived()
	must(t, e)
	tmp := t.TempDir()
	d := &desk{runs: tmp + "/runs", work: tmp + "/work", base: base}
	must(t, os.CopyFS(d.runs, os.DirFS(archiveDir+"/runs")))
	must(t, os.Mkdir(d.work, 0700))
	d.Dispatcher, e = branch.Open(d.runs, d.work)
	must(t, e)
	t.Cleanup(func() { d.Dispatcher.Close() })
	root := d.Workspace()
	d.from = &Records{Dispatcher: d.Dispatcher, Runs: d.runs, Library: &papers.Store{Journal: &refs.Journal{Root: root}}}
	d.Tree = &Tree{Root: root, Sources: []Source{d.from}}
	return d
}

func (d *desk) id(what string) string { d.n++; return fmt.Sprintf("%s-%d", what, d.n) }

func (d *desk) propose(t testing.TB, change branch.Change, parents ...string) *branch.Proposal {
	t.Helper()
	in := branch.Input{RequestID: d.id("propose"), Base: branch.Base{Run: d.base}, Scope: "batch", Changes: []branch.Change{change}, Reason: "合成提案理由", Label: "合成", Purpose: "核对另一种做法", CreatedBy: "proposer"}
	if len(parents) > 0 {
		in.Scope, in.Changes, in.Parents = "cell", nil, parents
	}
	p, e := d.Propose(in)
	must(t, e)
	return p
}

// restore is a proposal about one unit, which can be adopted as an exception.
func (d *desk) restore(t testing.TB) *branch.Proposal {
	t.Helper()
	r := lineage.Open(d.runs + "/" + d.base)
	x, e := r.Record("c00650")
	must(t, e)
	hash := fs.Hash([]byte("c00650"))[:32]
	id := "sel-" + fs.Hash([]byte(d.base + "\n" + hash))[:32]
	raw, e := json.Marshal(map[string]any{"schema": "ariadne.selection/v1", "id": id, "request_id": hash, "synthetic": true, "question": r.Declaration.Study.Question, "note": "合成", "status": "ok", "created_at": clock,
		"context": lineage.Context{Study: t01.ID, Branch: r.Declaration.Branch.ID, Run: d.base, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}},
		"items":   []any{map[string]any{"run": d.base, "record": "c00650", "start": 0, "end": 1, "text": string([]rune(*x.Text)[:1]), "record_sha256": fs.Hash([]byte(*x.Text)), "unit": x.Unit, "state": "ok", "path_up": x.PathUp, "stop": x.Stop, "source": x.Source, "rule_version": x.Membership.RuleVersion, "label_version": x.Membership.LabelVersion}}})
	must(t, e)
	must(t, os.MkdirAll(d.work+"/selections/"+id, 0700))
	must(t, os.WriteFile(d.work+"/selections/"+id+"/selection.json", raw, 0600))
	p, e := d.Propose(branch.Input{RequestID: d.id("propose"), Base: branch.Base{Run: d.base}, Scope: "group", Changes: []branch.Change{{Lever: "restore", Add: []string{"08-2025-05"}}}, Selection: &branch.Reference{ID: id},
		Reason: "合成提案理由", Label: "合成", Purpose: "核对另一种做法", CreatedBy: "proposer"})
	must(t, e)
	return p
}

func (d *desk) authorize(t testing.TB, p *branch.Proposal) string {
	t.Helper()
	all, e := d.PreviewVersions(p.ID)
	must(t, e)
	a, e := d.Authorize("authorizer", "合成授权", []branch.Item{{Proposal: p.ID, Version: slices.Max(all)}}, 1)
	must(t, e)
	return a.ID
}

func (d *desk) run(t testing.TB, p *branch.Proposal) string {
	t.Helper()
	r, e := d.Run(branch.Request{Proposal: p.ID, Authorization: d.authorize(t, p), RequestID: d.id("run"), RequestedBy: "authorizer"})
	must(t, e)
	if r.Status != "succeeded" {
		t.Fatal(r)
	}
	return r.Run
}

func (d *desk) decide(t *testing.T, kind string, put func(*decision.Request)) *record.Decision {
	t.Helper()
	q := decision.Request{RequestID: d.id("decide"), Study: record.Study(t01), Kind: kind, By: "decider", Reason: "合成理由"}
	put(&q)
	p, e := decision.Examine(d.Dispatcher, q)
	must(t, e)
	q.PreviewSHA256 = p.SHA256
	x, e := decision.Decide(d.Dispatcher, q)
	must(t, e)
	return x
}

func (d *desk) reject(t *testing.T, p *branch.Proposal) *record.Decision {
	return d.decide(t, record.Reject, func(q *decision.Request) {
		q.Hold = &decision.Hold{Proposal: p.ID, Impact: record.Impact{Scope: "proposal", ID: p.ID}}
	})
}

func (d *desk) see(t testing.TB, s refs.Study) *View {
	t.Helper()
	v, e := d.Tree.Open(s)
	must(t, e)
	return v
}

var (
	every = branch.Change{Lever: "dedupe", Old: "text", New: "all"}
	users = branch.Change{Lever: "dedupe", Old: "text", New: "user"}
)

func proposal(p *branch.Proposal) Key { return Key{Proposal, p.ID} }

func TestRecords(t *testing.T) {
	t.Parallel()
	d := setup(t)
	base := Key{Run, d.base}
	idle := d.propose(t, users) // nobody has previewed it
	p := d.restore(t)
	_, e := d.Preview(p.ID)
	must(t, e)

	v := d.see(t, t01)
	if len(v.Problems) != 0 {
		t.Fatalf("%+v", v.Problems)
	}
	x := item(t, v, RunAuthorization)
	if len(v.items) != 1 || x.Object.ID != p.ID || x.Object.SHA256 != p.ContentSHA256 || *x.Original != p.Reason || x.Question != nil || x.Nodes[0] != proposal(p) {
		t.Fatalf("%+v", v.items)
	}
	if n := v.nodes[proposal(idle)]; n.state != Open || n.Standing != NoEvidence || n.Testing != idle.Purpose || !slices.Equal(n.parents, []Key{base}) {
		t.Fatalf("%+v", n)
	}
	sum, e := v.Summary(proposal(p))
	must(t, e)
	if sum.Activity.LastProgress == nil || sum.Activity.LastProgress.Event != Preview || sum.Activity.State != Idle || sum.Evidence.State != Previewed || sum.Next.ID != x.ID {
		t.Fatalf("%+v", sum)
	}

	made := Key{Run, d.run(t, p)}
	d.decide(t, record.AdoptException, func(q *decision.Request) { q.Exception = &record.Exception{Proposal: p.ID, Run: made.ID} })
	no := d.reject(t, idle)
	before := hashes(t, filepath.Dir(d.work))
	v = d.see(t, t01)
	if len(v.Problems) != 0 || len(v.items) != 0 {
		t.Fatalf("%+v %+v", v.Problems, v.items)
	}
	if v.nodes[proposal(p)].state != Adopted || v.nodes[made].state != Adopted || v.nodes[Key{Branch, p.ID}].state != Adopted || v.nodes[base].state != Open {
		t.Error("adopted", v.nodes[proposal(p)].state, v.nodes[made].state)
	}
	if n := v.nodes[proposal(idle)]; n.state != Rejected || n.verdict.Reason != "合成理由" || n.verdict.Decision != no.ID {
		t.Errorf("%+v", n.verdict)
	}
	if !slices.Contains(v.nodes[made].parents, proposal(p)) || v.nodes[made].Standing != Resulted || v.nodes[made].Problem != "" {
		t.Errorf("%+v", v.nodes[made])
	}
	if sum, _ = v.Summary(made); sum.Activity.LastProgress.Event != Decision || *sum.Who != "decider" || !strings.Contains(*sum.Testing, "AI") {
		t.Errorf("%+v", sum)
	}
	g := v.Graph()
	if len(g.Groups) != 1 || g.Groups[0].Unread == 0 {
		t.Errorf("%+v", g.Groups)
	}
	f, e := v.Search(Query{Rejection: "合成理由"})
	must(t, e)
	if len(f.Hits) != 1 || f.Hits[0].Node != proposal(idle) {
		t.Errorf("%+v", f.Hits)
	}
	if f, e = v.Search(Query{Variable: "次月留存"}); e != nil || len(f.Hits) != 2 {
		t.Errorf("%v %+v", e, f.Hits)
	}
	unchanged(t, filepath.Dir(d.work), before)

	// The very same id as real research is another tree, and an empty one.
	if other := d.see(t, refs.Study{ID: "t01"}); len(other.nodes) != 0 || len(other.items) != 0 {
		t.Errorf("%+v", other.nodes)
	}

	d.decide(t, record.Withdraw, func(q *decision.Request) { q.Withdraw = &decision.Withdraw{TargetDecision: no.ID} })
	if v = d.see(t, t01); v.nodes[proposal(idle)].state != Open {
		t.Error("a withdrawn rejection counts")
	}
	d.decide(t, record.Mainline, func(q *decision.Request) { q.Mainline = &record.Choice{Run: made.ID, Scope: "整支"} })
	if v = d.see(t, t01); !v.nodes[made].Mainline || v.nodes[base].Mainline {
		t.Error("mainline", v.nodes[made].Mainline)
	}
}

// Two proposals are put together before either of them ran.
func TestMergedRecords(t *testing.T) {
	t.Parallel()
	d := setup(t)
	left := d.propose(t, every)
	right := d.restore(t)
	cell := d.propose(t, branch.Change{}, left.ID, right.ID)
	v := d.see(t, t01)
	a, e := v.Ancestors(proposal(cell))
	must(t, e)
	if len(a.Paths) != 2 || len(v.nodes[proposal(cell)].parents) != 2 {
		t.Fatalf("%+v", a)
	}
	kinds := []string{}
	for _, x := range v.Graph().Edges {
		if x.Child == proposal(cell) {
			kinds = append(kinds, x.Kind)
		}
	}
	same(t, "edges", kinds, []string{CommonBase, MergeLeft, MergeRight})
}

func TestDamagedRecords(t *testing.T) {
	t.Parallel()
	d := setup(t)
	good, bad := d.propose(t, every), d.propose(t, users)
	_, e := d.Preview(good.ID)
	must(t, e)
	made := Key{Run, d.run(t, good)}
	d.reject(t, bad)
	quiet := d.propose(t, users) // no decision and no run names it
	count := len(d.see(t, t01).nodes)
	spoil := func(name string) func() {
		t.Helper()
		raw, e := os.ReadFile(name)
		must(t, e)
		must(t, os.WriteFile(name, append([]byte("x"), raw...), 0600))
		return func() { must(t, os.WriteFile(name, raw, 0600)) }
	}
	told := func(v *View, record string) bool {
		return slices.ContainsFunc(v.Problems, func(p Problem) bool { return p.Record == record && p.Reason != "" })
	}

	mend := spoil(d.work + "/proposals/" + bad.ID + "/proposal.json")
	v := d.see(t, t01)
	if n := v.nodes[proposal(bad)]; len(v.nodes) != count || n.Problem == "" || n.state != Rejected || !told(v, "proposals/"+bad.ID) {
		t.Errorf("a damaged proposal: %d of %d, %+v", len(v.nodes), count, v.Problems)
	}
	if n := v.nodes[proposal(good)]; n.Problem != "" || n.state != Open {
		t.Errorf("%+v", n)
	}
	mend()

	// A run still says which proposal it was made from.
	mend = spoil(d.work + "/proposals/" + good.ID + "/proposal.json")
	v = d.see(t, t01)
	if n := v.nodes[proposal(good)]; len(v.nodes) != count || n.Problem == "" || !slices.Equal(v.nodes[made].parents, []Key{{Branch, good.ID}, proposal(good)}) {
		t.Errorf("a damaged proposal with a run: %d of %d, %+v", len(v.nodes), count, v.nodes[made].parents)
	}
	mend()

	mend = spoil(d.runs + "/" + made.ID + "/run.json")
	v = d.see(t, t01)
	if v.nodes[made] == nil || v.nodes[made].Problem == "" || !told(v, "runs/"+made.ID) || v.nodes[proposal(good)].Problem != "" {
		t.Errorf("a damaged run: %+v", v.Problems)
	}
	mend()

	// Then only what came from the base says which study it belongs to.
	mend = spoil(d.work + "/proposals/" + good.ID + "/previews/1/preview.json")
	v = d.see(t, t01)
	if n := v.nodes[proposal(good)]; n.Problem == "" || n.Label != "合成" || v.nodes[proposal(bad)].Problem != "" || !told(v, "proposals/"+good.ID+"/previews") {
		t.Errorf("a damaged preview: %+v", v.Problems)
	}
	mend()

	mend = spoil(d.runs + "/" + d.base + "/run.json")
	v = d.see(t, t01)
	if v.nodes[Key{Run, d.base}].Problem == "" || v.nodes[proposal(good)] == nil || v.nodes[proposal(bad)] == nil || v.nodes[proposal(quiet)] == nil || v.nodes[proposal(good)].Label != "合成" {
		t.Errorf("a damaged base: %+v", v.Problems)
	}
	mend()

	all, e := filepath.Glob(d.work + "/decisions/dec-*.json")
	must(t, e)
	mend = spoil(all[0])
	v = d.see(t, t01)
	if len(v.nodes) != count || v.nodes[proposal(good)].state != Unknown || len(v.Problems) == 0 {
		t.Errorf("a damaged decision: %+v", v.Problems)
	}
	mend()

	log := d.work + "/" + jobLog
	raw, e := os.ReadFile(log)
	must(t, e)
	lines := strings.SplitAfter(string(raw), "\n")
	must(t, os.WriteFile(log, []byte(strings.Join(lines[:2], "")+"x\n"+strings.Join(lines[3:], "")), 0600))
	if v = d.see(t, t01); len(v.nodes) != count || !told(v, jobLog) {
		t.Errorf("a damaged log: %+v", v.Problems)
	}
	must(t, os.WriteFile(log, raw, 0600))
	if v = d.see(t, t01); len(v.Problems) != 0 {
		t.Errorf("still damaged: %+v", v.Problems)
	}
}

// ask writes the jobs of an assistant that wants to run a proposal.
func (d *desk) ask(t *testing.T, study, task string, p *branch.Proposal) *jobs.Job {
	t.Helper()
	s := &jobs.Store{Root: d.Workspace()}
	must(t, s.Task(jobs.Task{ID: task, Study: study, Branch: "base", Goal: "合成目标", Channel: "assistant-a", By: "me"}))
	b := jobs.Binding{RequestID: task + "-turn", Kind: "model_turn", TaskID: task, StepKey: "turn", OriginStep: task + "-turn", Executor: strings.Repeat("1", 64), ContextID: "c", ContextSHA256: strings.Repeat("0", 64)}
	parent, e := s.ExecuteExternal(b, func(j *jobs.Job) error {
		must(t, s.Accept(j.ID, "synthetic"))
		return s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"})
	})
	must(t, e)
	j, e := s.BlockRun(jobs.Binding{RequestID: task + "-tool", Kind: "tool_call", TaskID: task, Parent: parent.ID, StepKey: "tool", OriginStep: task + "-step", Executor: b.Executor, Proposal: p.ID, ContentSHA256: p.ContentSHA256, Tool: "request_run", CallID: "call", ArgumentsSHA256: strings.Repeat("2", 64)},
		[]string{"authorization", "run_derived"})
	must(t, e)
	b.RequestID, b.StepKey, b.OriginStep = task+"-budget", "budget", task+"-budget"
	s.Reserve = func(*jobs.Job) error { return jobs.ErrBudget }
	_, e = s.Dispatch(b)
	must(t, e)
	return j
}

func TestAssistantAsks(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, allowed, again := d.propose(t, every), d.propose(t, users), d.restore(t)
	for _, q := range []*branch.Proposal{p, allowed, again} {
		_, e := d.Preview(q.ID)
		must(t, e)
	}
	d.authorize(t, allowed)
	// This preview is made once more, and nobody has authorized the new one.
	d.authorize(t, again)
	_, e := d.Preview(again.ID)
	must(t, e)
	if v := d.see(t, t01); len(v.items) != 2 || slices.ContainsFunc(v.items, func(x Item) bool { return x.Object.ID == allowed.ID }) {
		t.Fatalf("%+v", v.items)
	}

	call := d.ask(t, "t01", "task-1", p)
	d.ask(t, "t01", "task-2", allowed)
	v := d.see(t, t01)
	waits := func(q *branch.Proposal) []string {
		out := []string{}
		for _, x := range v.items {
			if x.Object.ID == q.ID {
				out = append(out, x.Obligation)
			}
		}
		return out
	}
	same(t, "both are missing", waits(p), []string{RunAuthorization, ToolGrant})
	same(t, "the researcher has authorized the run, and nothing else", waits(allowed), []string{ToolGrant})
	i := slices.IndexFunc(v.items, func(x Item) bool { return x.Object.ID == p.ID })
	if x := v.items[i]; x.OriginStep != "task-1-step" || x.From.ID != "jobs/"+call.ID || len(x.AlsoFrom) != 1 || x.AlsoFrom[0].Source != Proposals {
		t.Errorf("%+v", x)
	}
	if x := item(t, v, BudgetConfirm); x.Object.Kind != "job" || !slices.Equal(x.Nodes, []Key{{Branch, "base"}}) {
		t.Errorf("%+v", x)
	}
	sum, e := v.Summary(Key{Branch, "base"})
	must(t, e)
	if sum.Activity.State != Waiting || *sum.Who != "assistant-a" || sum.Activity.LastProgress.Event != Receipt {
		t.Errorf("%+v", sum)
	}
}

// A task gives only the id of its study. Once that means two studies, its work
// counts for neither, and both say so.
func TestTwins(t *testing.T) {
	t.Parallel()
	d := setup(t)
	real := refs.Study{ID: "t01"}
	_, e := d.from.Library.SaveStart(real, refs.Researcher(), papers.StartRequest{RequestID: "s", Kind: "question", Original: "真实的问题"})
	must(t, e)
	d.ask(t, "t01", "task-1", d.propose(t, every))
	for _, s := range []refs.Study{real, t01} {
		v := d.see(t, s)
		if slices.ContainsFunc(v.items, func(x Item) bool { return x.Obligation == BudgetConfirm }) {
			t.Error("took the work of the other study", s)
		}
		if !slices.ContainsFunc(v.Problems, func(p Problem) bool { return p.Source == Jobs && strings.Contains(p.Reason, "合成研究") }) {
			t.Errorf("%+v", v.Problems)
		}
	}
	if v := d.see(t, real); len(v.nodes) != 1 {
		t.Errorf("%+v", v.nodes)
	}
}

func TestLibraryRecords(t *testing.T) {
	t.Parallel()
	d := setup(t)
	l, me := d.from.Library, refs.Researcher()
	text := "前一句。这是一句受保护的原文。后一句。"
	sha, e := l.AddFile(t01, me, []byte(text))
	must(t, e)
	source, e := l.AddSource(t01, me, papers.SourceRequest{Head: papers.Head{RequestID: "a", ID: "s1"}, Article: papers.Article{Title: "合成文献", Edition: "other", File: papers.File{SHA256: sha, Kind: "text"}}})
	must(t, e)
	quote := "这是一句受保护的原文。"
	passage, e := l.AddPassage(t01, me, papers.PassageRequest{Head: papers.Head{RequestID: "b", ID: "q1"}, Excerpt: papers.Excerpt{Source: source.Ref, Loc: papers.Loc{Paragraph: 1}, Quote: quote, Span: papers.Span{4, 15}}})
	must(t, e)
	start, e := l.SaveStart(t01, me, papers.StartRequest{RequestID: "c", Kind: "phenomenon", Original: "起点的问题", Phenomenon: &papers.Observed{Scene: "页面", Falsifiers: []string{"相反的观察"}}})
	must(t, e)
	plan := papers.Plan{Phenomenon: start.Ref, StopWhen: "够了", NextTest: papers.NextTest{What: "再看一次"}, Explanations: []papers.Explanation{{ID: "a", Text: "第一种解释", Support: []papers.Cite{{Ref: passage.Ref}}}}}
	direction, e := l.SaveDirection(t01, me, papers.DirectionRequest{Head: papers.Head{RequestID: "d", ID: "d1"}, Plan: plan})
	must(t, e)
	_, e = l.SaveIdea(t01, me, papers.IdeaRequest{Head: papers.Head{RequestID: "e", ID: "i1"}, Idea: papers.Idea{Text: "一个念头", Anchor: direction.Ref, Kind: "note"}})
	must(t, e)

	before := hashes(t, d.work)
	v := d.see(t, t01)
	unchanged(t, d.work, before)
	k := Key{Direction, "d1"}
	if n := v.nodes[k]; n.Label != "第一种解释" || !slices.Equal(n.parents, []Key{{Start, refs.Sole}}) || len(v.Problems) != 0 {
		t.Fatalf("%+v %+v", n, v.Problems)
	}
	if g := v.Graph().Groups; len(g) != 1 || *g[0].Question != "起点的问题" || !g[0].Differs {
		t.Errorf("%+v", g)
	}
	for _, q := range []Query{{Text: "念头"}, {Text: "再看"}} {
		if f, e := v.Search(q); e != nil || len(f.Hits) != 1 || f.Hits[0].Node != k {
			t.Errorf("%+v %v", f.Hits, e)
		}
	}
	calls := 0
	for _, c := range []struct {
		a    Access
		hits int
	}{{nil, 0}, {asked{map[string]bool{"q1": true}, &calls}, 0}, {asked{nil, &calls}, 1}} {
		d.Access = c.a
		f, e := d.see(t, t01).Search(Query{Sentence: "受保护"})
		if e != nil || len(f.Hits) != c.hits {
			t.Errorf("%+v %v", f.Hits, e)
		}
		raw, _ := json.Marshal(f)
		if c.hits == 0 && strings.Contains(string(raw), quote) {
			t.Error("the original got out")
		}
	}

	name := d.work + "/directions/" + t01.Dir() + "/d1/v1.json"
	raw, e := os.ReadFile(name)
	must(t, e)
	must(t, os.WriteFile(name, raw[:len(raw)/2], 0600))
	v = d.see(t, t01)
	if n := v.nodes[k]; n == nil || n.Problem == "" || v.nodes[Key{Start, refs.Sole}].Problem != "" {
		t.Errorf("a damaged direction: %+v", v.Problems)
	}
}

// A write that is decided and not yet there as a whole is left to its writer.
func TestWriterAtWork(t *testing.T) {
	t.Parallel()
	d := setup(t)
	root := d.Workspace()
	_, e := d.from.Library.SaveStart(t01, refs.Researcher(), papers.StartRequest{RequestID: "a", Kind: "question", Original: "第一版"})
	must(t, e)
	stopped, on, done := make(chan bool, 1), make(chan bool), make(chan error, 1)
	var once sync.Once
	writer := &papers.Store{Journal: &refs.Journal{Root: root, Fault: func(at string) {
		if at == "committed" {
			once.Do(func() { stopped <- true; <-on })
		}
	}}}
	go func() {
		_, e := writer.SaveStart(t01, refs.Researcher(), papers.StartRequest{RequestID: "b", BaseVersion: 1, Kind: "question", Original: "第一版", Question: &papers.Question{}})
		done <- e
	}()
	<-stopped
	before := hashes(t, d.work)
	seen := make(chan *View, 1)
	go func() { v, _ := d.Tree.Open(t01); seen <- v }()
	select {
	case v := <-seen:
		i := slices.IndexFunc(v.Sources, func(s SourceState) bool { return s.Name == Library })
		if v.Sources[i].State != Unreadable || v.nodes[Key{Run, d.base}] == nil {
			t.Errorf("%+v", v.Sources[i])
		}
	case <-time.After(20 * time.Second):
		t.Error("waits for the writer")
	}
	unchanged(t, d.work, before)
	close(on)
	must(t, <-done)
	if v := d.see(t, t01); v.nodes[Key{Start, refs.Sole}] == nil {
		t.Error("not there afterwards")
	}
}

// The first reading verifies every archive. Later ones look at the files only.
func BenchmarkRecords(b *testing.B) {
	d := setup(b)
	p := d.propose(b, every)
	_, e := d.Preview(p.ID)
	must(b, e)
	d.run(b, p)
	for range 300 {
		d.propose(b, users)
	}
	b.Run("first", func(b *testing.B) {
		for b.Loop() {
			d.from.archives = nil
			d.see(b, t01)
		}
	})
	b.Run("preview", func(b *testing.B) {
		x := &reading{Records: d.from}
		for b.Loop() {
			_, e := x.preview(p, nil)
			must(b, e)
		}
	})
	b.Run("again", func(b *testing.B) {
		for b.Loop() {
			d.see(b, t01)
		}
	})
}
