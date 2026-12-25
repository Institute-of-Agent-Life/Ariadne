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
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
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

// archive runs the base of the example once more, after a change to its manifest.
func (d *desk) archive(t *testing.T, edit func(manifest map[string]any)) string {
	t.Helper()
	src := t.TempDir()
	must(t, os.CopyFS(src, os.DirFS("../../examples/p02-three-maps/t01")))
	file := src + "/base.manifest.json"
	raw, e := os.ReadFile(file)
	must(t, e)
	var m map[string]any
	must(t, json.Unmarshal(raw, &m))
	edit(m)
	raw, e = json.Marshal(m)
	must(t, e)
	must(t, os.WriteFile(file, raw, 0600))
	line, _, e := baseline.Run(file, d.runs)
	must(t, e)
	return strings.Fields(line)[1]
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
	return d.exception(t, d.base, branch.Change{Lever: "restore", Add: []string{unit}})
}

const unit = "08-2025-05"

func (d *desk) exception(t testing.TB, run string, change branch.Change) *branch.Proposal {
	t.Helper()
	r := lineage.Open(d.runs + "/" + run)
	x, e := r.Record("c00650")
	must(t, e)
	hash := fs.Hash([]byte("c00650"))[:32]
	id := "sel-" + fs.Hash([]byte(run + "\n" + hash))[:32]
	raw, e := json.Marshal(map[string]any{"schema": "ariadne.selection/v1", "id": id, "request_id": hash, "synthetic": true, "question": r.Declaration.Study.Question, "note": "合成", "status": "ok", "created_at": clock,
		"context": lineage.Context{Study: t01.ID, Branch: r.Declaration.Branch.ID, Run: run, Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Sample: []string{}},
		"items":   []any{map[string]any{"run": run, "record": "c00650", "start": 0, "end": 1, "text": string([]rune(*x.Text)[:1]), "record_sha256": fs.Hash([]byte(*x.Text)), "unit": x.Unit, "state": "ok", "path_up": x.PathUp, "stop": x.Stop, "source": x.Source, "rule_version": x.Membership.RuleVersion, "label_version": x.Membership.LabelVersion}}})
	must(t, e)
	must(t, os.MkdirAll(d.work+"/selections/"+id, 0700))
	must(t, os.WriteFile(d.work+"/selections/"+id+"/selection.json", raw, 0600))
	p, e := d.Propose(branch.Input{RequestID: d.id("propose"), Base: branch.Base{Run: run}, Scope: "group", Changes: []branch.Change{change}, Selection: &branch.Reference{ID: id},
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
}

func TestMainline(t *testing.T) {
	t.Parallel()
	d := setup(t)
	base := Key{Run, d.base}
	p := d.propose(t, every)
	_, e := d.Preview(p.ID)
	must(t, e)
	made := Key{Run, d.run(t, p)}
	check := func(when string, main, other Key, state string) {
		t.Helper()
		before := hashes(t, filepath.Dir(d.work))
		v := d.see(t, t01)
		if !v.nodes[main].Mainline || v.nodes[main].state != state || v.nodes[other].Mainline || v.nodes[other].state != Open || len(v.Problems) != 0 {
			t.Errorf("%s: %v %s, %v %s, %+v", when, v.nodes[main].Mainline, v.nodes[main].state, v.nodes[other].Mainline, v.nodes[other].state, v.Problems)
		}
		unchanged(t, filepath.Dir(d.work), before)
	}
	check("nothing chosen", base, made, Open)
	first := d.decide(t, record.Mainline, func(q *decision.Request) { q.Mainline = &record.Choice{Run: made.ID, Scope: "整支"} })
	check("chosen", made, base, Adopted)

	// Neither the run nor its state can be told without the file.
	name := d.work + "/" + record.MainlineFile(t01, 2)
	raw, e := os.ReadFile(name)
	must(t, e)
	must(t, os.WriteFile(name, []byte("x"), 0600))
	if v := d.see(t, t01); v.nodes[made].state != Unknown || v.nodes[made].Mainline || v.nodes[base].Mainline || len(v.Problems) == 0 {
		t.Errorf("a damaged mainline: %s %+v", v.nodes[made].state, v.Problems)
	}
	must(t, os.WriteFile(name, raw, 0600))

	// The log holds together, but nobody chose this version.
	stray := d.work + "/" + record.MainlineFile(t01, 3)
	var m decision.Mainline
	must(t, json.Unmarshal(raw, &m))
	m.Version = 3
	again, e := json.Marshal(m)
	must(t, e)
	must(t, os.WriteFile(stray, again, 0600))
	if v := d.see(t, t01); v.nodes[made].state != Unknown || v.nodes[made].Mainline || len(v.Problems) != 1 || v.Problems[0].Record != "mainline" {
		t.Errorf("a mainline without a decision: %s %+v", v.nodes[made].state, v.Problems)
	}
	must(t, os.Remove(stray))

	d.decide(t, record.Withdraw, func(q *decision.Request) {
		q.Withdraw = &decision.Withdraw{TargetDecision: first.ID, FromPoint: new(1)}
	})
	check("the choice withdrawn", base, made, Open)
}

// In an opened handoff the sender's record says what applied without a choice.
func TestReceivedMainline(t *testing.T) {
	t.Parallel()
	d := setup(t)
	newer := d.archive(t, func(map[string]any) {})
	if v := d.see(t, t01); !v.nodes[Key{Run, newer}].Mainline {
		t.Fatal("the newest baseline applies")
	}
	m, e := decision.Implicit(d.Dispatcher, t01)
	must(t, e)
	facts, e := d.Facts(d.base)
	must(t, e)
	m.Run, m.RunSHA256 = d.base, facts.RunSHA256
	d.receive(t, t01, &m)
	before := hashes(t, filepath.Dir(d.work))
	if v := d.see(t, t01); !v.nodes[Key{Run, d.base}].Mainline || v.nodes[Key{Run, newer}].Mainline || v.nodes[Key{Run, d.base}].state != Open {
		t.Errorf("%+v", v.Problems)
	}
	unchanged(t, filepath.Dir(d.work), before)

	check := func(when, main, missing string) {
		t.Helper()
		v := d.see(t, t01)
		for _, k := range []Key{{Run, d.base}, {Run, newer}, {Run, "absent"}} {
			if n := v.nodes[k]; n != nil && n.Mainline != (k.ID == main) {
				t.Errorf("%s: %v is the mainline: %v", when, k, n.Mainline)
			}
		}
		if n := v.nodes[Key{Run, main}]; main != "" && (n == nil || n.Problem != missing || n.state != Open) {
			t.Errorf("%s: %+v", when, n)
		}
		if v.tells("mainline") != (main == "") {
			t.Errorf("%s: %+v", when, v.Problems)
		}
	}
	d.receive(t, t01, nil)
	check("the sender names none", newer, "")
	d.receive(t, refs.Study{ID: "t02"}, &m)
	check("the sender speaks of another study", newer, "")
	const missing = "现在的主线依寄件端记录，原件未附"
	other := m
	other.RunSHA256 = strings.Repeat("0", 64)
	d.receive(t, t01, &other)
	check("another run has its name", d.base, missing)
	other.Run = "absent"
	d.receive(t, t01, &other)
	check("the run was left out", "absent", missing)

	manifest := filepath.Dir(d.work) + "/bundle.json"
	raw, e := os.ReadFile(manifest)
	must(t, e)
	must(t, os.WriteFile(manifest, []byte(strings.Replace(string(raw), "absent", d.base, 1)), 0600))
	check("the seal is broken", "", "")
	must(t, os.Remove(manifest))
	check("there is no manifest", "", "")
}

// receive makes the workspace one that came out of a handoff.
func (d *desk) receive(t *testing.T, study refs.Study, m *decision.Mainline) {
	t.Helper()
	pack := map[string]any{"study": study, "mainline": m}
	raw, e := json.Marshal(pack)
	must(t, e)
	pack["preview_sha256"] = storage.Seal(raw)
	raw, e = json.Marshal(pack)
	must(t, e)
	must(t, os.WriteFile(filepath.Dir(d.work)+"/bundle.json", raw, 0600))
	must(t, os.WriteFile(d.work+"/relocation.json", []byte("{}"), 0600))
}

// What a power cut left in a handoff is not for the tree to remove, and a damaged
// decision about something else says nothing about the mainline.
func TestReceivedDamage(t *testing.T) {
	t.Parallel()
	d := setup(t)
	idle, base := d.propose(t, users), Key{Run, d.base}
	no := d.reject(t, idle)
	m, e := decision.Implicit(d.Dispatcher, t01)
	must(t, e)
	d.receive(t, t01, &m)
	left := d.work + "/notes/" + t01.Dir() + "/base/x"
	must(t, os.MkdirAll(left, 0700))
	must(t, os.WriteFile(left+"/.tmp-v1.json", []byte("{"), 0600))
	for _, when := range []string{"whole", "damaged"} {
		if when == "damaged" {
			d.spoil(t, d.work+"/decisions/"+no.ID+".json")
		}
		before := everything(t, filepath.Dir(d.work))
		v := d.see(t, t01)
		if !v.nodes[base].Mainline || v.nodes[base].Problem != "" || v.tells("mainline") || (v.nodes[proposal(idle)].state == Unknown) != (when == "damaged") {
			t.Errorf("%s: %+v", when, v.Problems)
		}
		same(t, when, everything(t, filepath.Dir(d.work)), before)
	}
}

// A sweep is one question, however many proposals it made.
func TestSweep(t *testing.T) {
	t.Parallel()
	d := setup(t)
	raw, e := os.ReadFile("../../examples/p02-three-maps/t01/reference/base/sample.csv")
	must(t, e)
	base := d.archive(t, func(m map[string]any) {
		command := m["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)
		for _, unit := range strings.Fields(string(raw))[3:] {
			command[0] = append(command[0].([]any), "--restore", unit)
		}
	})
	s, e := d.CreateSweep(base, "restore", "unit")
	must(t, e)
	v := d.see(t, t01)
	if len(s.Entries) < 2 || len(v.items) != 1 {
		t.Fatalf("%d entries, %+v", len(s.Entries), v.items)
	}
	if x := v.items[0]; x.Obligation != RunAuthorization || x.Object.Kind != "sweep" || x.Object.ID != s.ID || !slices.Equal(x.Nodes, []Key{{Run, base}}) {
		t.Errorf("%+v", x)
	}
	if n := v.nodes[Key{Proposal, s.Entries[0].Proposal}]; n == nil || !n.Generated || n.Standing != Previewed {
		t.Errorf("%+v", n)
	}
	_, e = d.Authorize("authorizer", "", []branch.Item{{Sweep: s.ID}}, 1)
	must(t, e)
	if v = d.see(t, t01); len(v.items) != 0 || len(v.Problems) != 0 {
		t.Errorf("%+v %+v", v.items, v.Problems)
	}
	d.away(t, d.work+"/sweeps/"+s.ID)
	if v = d.see(t, t01); !v.tells("sweeps/" + s.ID) {
		t.Errorf("an authorized sweep is lost: %+v", v.Problems)
	}
}

func TestIneligible(t *testing.T) {
	t.Parallel()
	d := setup(t)
	k := Key{Run, d.archive(t, func(m map[string]any) {
		m["extract"].(map[string]any)["estimate"].(map[string]any)["se_field"] = 9 // there is no such field
	})}
	v := d.see(t, t01)
	sum, e := v.Summary(k)
	must(t, e)
	if sum.Evidence.State != Ineligible || v.nodes[k].Problem != "" || v.nodes[Key{Run, d.base}].Standing != Resulted {
		t.Errorf("%+v %+v", sum.Evidence, v.Problems)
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

func (d *desk) spoil(t *testing.T, name string) (mend func()) {
	t.Helper()
	raw, e := os.ReadFile(name)
	must(t, e)
	must(t, os.WriteFile(name, append([]byte("x"), raw...), 0600))
	return func() { must(t, os.WriteFile(name, raw, 0600)) }
}

// One damaged decision does not take back an adoption that can be read.
func TestDamagedDecisions(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, other := d.restore(t), d.propose(t, users)
	_, e := d.Preview(p.ID)
	must(t, e)
	made := d.run(t, p)
	d.decide(t, record.AdoptException, func(q *decision.Request) { q.Exception = &record.Exception{Proposal: p.ID, Run: made} })
	no := d.reject(t, other)
	d.spoil(t, d.work+"/decisions/"+no.ID+".json")
	v := d.see(t, t01)
	for _, k := range []Key{proposal(p), {Run, made}, {Branch, p.ID}} {
		if n := v.nodes[k]; n.state != Adopted || n.verdict.Reason != "合成理由" || v.unverified(n) != "" {
			t.Errorf("%v %+v", k, n)
		}
	}
	if v.nodes[proposal(other)].state != Unknown {
		t.Error("open, although its decision cannot be read")
	}
}

// Without the authorization nobody knows that there is one, so the question is
// open again, and it is said why.
func TestDamagedAuthorization(t *testing.T) {
	t.Parallel()
	d := setup(t)
	p, other := d.propose(t, every), d.propose(t, users)
	for _, q := range []*branch.Proposal{p, other} {
		_, e := d.Preview(q.ID)
		must(t, e)
	}
	id := d.authorize(t, p)
	d.authorize(t, other)
	if v := d.see(t, t01); len(v.items) != 0 {
		t.Fatalf("%+v", v.items)
	}
	d.spoil(t, d.work+"/authorizations/"+id+"/authorization.json")
	v := d.see(t, t01)
	if len(v.items) != 1 || v.items[0].Object.ID != p.ID || len(v.Problems) != 1 || v.Problems[0].Record != "authorizations/"+id {
		t.Errorf("%+v %+v", v.items, v.Problems)
	}
	if v.nodes[proposal(p)].state != Open || v.nodes[proposal(p)].Problem != "" {
		t.Errorf("%+v", v.nodes[proposal(p)])
	}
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
	spoil := func(name string) func() { t.Helper(); return d.spoil(t, name) }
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
	if n := v.nodes[proposal(good)]; len(v.nodes) != count || n.Problem == "" || !slices.Equal(v.nodes[made].parents, []Key{{Branch, good.ID}, {Run, d.base}, proposal(good)}) {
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
	if len(v.nodes) != count || v.nodes[proposal(good)].state != Open || v.nodes[proposal(bad)].state != Unknown || len(v.Problems) != 1 {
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
func (d *desk) ask(t *testing.T, kind jobs.StudyKind, task string, p *branch.Proposal) *jobs.Job {
	t.Helper()
	return d.request(t, kind, task, task+"-step", p, "authorization", "run_derived")
}

// request is ask for a step that can have begun in another task, with what the
// request lacked at the time.
func (d *desk) request(t *testing.T, kind jobs.StudyKind, task, step string, p *branch.Proposal, lacks ...string) *jobs.Job {
	t.Helper()
	s := &jobs.Store{Root: d.Workspace()}
	x := jobs.Task{ID: task, Study: t01.ID, Synthetic: kind, Branch: "base", Goal: "合成目标", Channel: "assistant-a", By: "me"}
	if kind == jobs.Unsaid { // no task is made like this any more
		raw, e := json.Marshal(x)
		must(t, e)
		must(t, s.Emit("task", task, "", x))
		must(t, os.MkdirAll(d.work+"/tasks/"+task, 0700))
		must(t, os.WriteFile(d.work+"/tasks/"+task+"/task.json", raw, 0600))
	}
	must(t, s.Task(x))
	b := jobs.Binding{RequestID: task + "-turn", Kind: "model_turn", TaskID: task, StepKey: "turn", OriginStep: task + "-turn", Executor: strings.Repeat("1", 64), ContextID: "c", ContextSHA256: strings.Repeat("0", 64)}
	parent, e := s.ExecuteExternal(b, func(j *jobs.Job) error {
		must(t, s.Accept(j.ID, "synthetic"))
		return s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"})
	})
	must(t, e)
	j, e := s.BlockRun(jobs.Binding{RequestID: task + "-tool", Kind: "tool_call", TaskID: task, Parent: parent.ID, StepKey: "tool", OriginStep: step, Executor: b.Executor, Proposal: p.ID, ContentSHA256: p.ContentSHA256, Tool: "request_run", CallID: "call", ArgumentsSHA256: strings.Repeat("2", 64)},
		lacks)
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

	call := d.ask(t, jobs.Synthetic, "task-1", p)
	d.ask(t, jobs.Synthetic, "task-2", allowed)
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

// A real and a synthetic study have the same id. A task says which one it means.
// An old one does not, and then its work counts for neither, and both say so.
func TestTwins(t *testing.T) {
	t.Parallel()
	d := setup(t)
	real := refs.Study{ID: "t01"}
	_, e := d.from.Library.SaveStart(real, refs.Researcher(), papers.StartRequest{RequestID: "s", Kind: "question", Original: "真实的问题"})
	must(t, e)
	p := d.propose(t, every)
	d.ask(t, jobs.Synthetic, "synthetic", p)
	d.ask(t, jobs.Unsaid, "old", p)
	wrong := d.ask(t, jobs.Real, "real", p) // which a real task cannot ask for
	for s, own := range map[refs.Study]string{real: "real", t01: "synthetic"} {
		v := d.see(t, s)
		budget := []string{}
		for _, x := range v.items {
			if x.Obligation == BudgetConfirm {
				budget = append(budget, x.OriginStep)
			}
			if x.From.ID == "jobs/"+wrong.ID {
				t.Errorf("%v took what contradicts itself: %+v", s, x)
			}
		}
		same(t, "work of "+own, budget, []string{own + "-budget"})
		tells := func(what string) bool {
			return slices.ContainsFunc(v.Problems, func(p Problem) bool { return p.Source == Jobs && strings.Contains(p.Reason, what) })
		}
		if !tells("任务 old 没有写明研究 t01") {
			t.Errorf("%+v", v.Problems)
		}
	}
	// A task is on record twice. If the two name different studies, its work belongs
	// to neither, and both hear of it.
	name := d.work + "/" + jobLog
	raw, e := os.ReadFile(name)
	must(t, e)
	lines := strings.SplitAfter(string(raw), "\n")
	for i, line := range lines {
		if strings.Contains(line, `"type":"task"`) && strings.Contains(line, `"task_id":"synthetic"`) {
			lines[i] = strings.Replace(line, `"synthetic":true`, `"synthetic":false`, 1)
		}
	}
	changed := strings.Join(lines, "")
	if changed == string(raw) {
		t.Fatal("nothing to change")
	}
	must(t, os.WriteFile(name, []byte(changed), 0600))
	apart := func(when string) {
		t.Helper()
		for _, s := range []refs.Study{real, t01} {
			v := d.see(t, s)
			if slices.ContainsFunc(v.items, func(x Item) bool { return strings.HasPrefix(x.OriginStep, "synthetic") }) || !v.tells("jobs/") {
				t.Errorf("%s, %v: %+v %+v", when, s, v.items, v.Problems)
			}
		}
	}
	apart("the log was changed")
	must(t, os.WriteFile(name, raw, 0600))
	back := edit(t, d.work+"/tasks/synthetic/task.json", func(m map[string]any) { m["synthetic"] = false })
	apart("the record of the task was changed")
	back()
	// The old task is not lost where its proposal says which study it is.
	if v := d.see(t, t01); !slices.ContainsFunc(v.items, func(x Item) bool { return x.OriginStep == "old-step" }) {
		t.Errorf("%+v", v.items)
	}
	if v := d.see(t, real); len(v.nodes) != 2 { // the start and the branch of the task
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

	// So is an original that is damaged: who may not see it does not hear of it.
	found, e := filepath.Glob(d.work + "/library/*/passages/q1/v1.json")
	must(t, e)
	mend := d.spoil(t, found[0])
	for _, c := range []struct {
		a    Access
		told int
	}{{nil, 0}, {asked{map[string]bool{"q1": true}, &calls}, 0}, {asked{nil, &calls}, 1}} {
		d.Access = c.a
		v = d.see(t, t01)
		raw, _ := json.Marshal([]any{v.Graph(), v.Pending()})
		if len(v.Graph().Problems) != c.told || strings.Contains(string(raw), "q1") != (c.told > 0) {
			t.Errorf("%+v", v.Problems)
		}
	}
	mend()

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
	for range 1000 {
		d.propose(b, users)
	}
	time.Sleep(tick)
	d.see(b, t01) // what is read too soon after it was written is not kept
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

// A rejected hypothesis, explanation or finding is no proposal, and the tree does
// not make one up, whether the rejection is in force or not.
func TestRejectedThoughts(t *testing.T) {
	t.Parallel()
	d := setup(t)
	before := d.see(t, t01)
	for _, kind := range []string{"hypothesis", "explanation", "finding"} {
		raw := []byte("{}\n")
		x := record.Thought(record.Study(t01), kind, "h-1", 1, fs.Hash(raw))
		must(t, os.MkdirAll(filepath.Dir(d.work+"/"+x.File), 0700))
		must(t, os.WriteFile(d.work+"/"+x.File, raw, 0600))
		no := d.decide(t, record.Reject, func(q *decision.Request) {
			q.Hold = &decision.Hold{Target: &x, Impact: record.Impact{Scope: kind, ID: x.ID}}
		})
		same := func(when string) {
			if v := d.see(t, t01); !slices.Equal(v.order, before.order) || len(v.Problems) != len(before.Problems) {
				t.Errorf("%s %s: %v, %v", kind, when, v.order, v.Problems)
			}
		}
		same("rejected")
		d.decide(t, record.Withdraw, func(q *decision.Request) { q.Withdraw = &decision.Withdraw{TargetDecision: no.ID} })
		same("withdrawn")
	}
}
