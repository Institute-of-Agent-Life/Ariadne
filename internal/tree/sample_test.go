package tree

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const sampleDir = "../../examples/s01-details/"

var study = refs.Study{ID: "s01", Synthetic: true}

func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	x, _ := json.Marshal(got)
	y, _ := json.Marshal(want)
	if string(x) != string(y) {
		t.Fatalf("%s\n got %s\nwant %s", what, x, y)
	}
}

func load(t *testing.T, name string, out any) []byte {
	t.Helper()
	b, e := os.ReadFile(sampleDir + name)
	must(t, e)
	must(t, json.Unmarshal(b, out))
	return b
}

// given is a source that says what a test puts into it.
type given map[string]*Part

func (g given) Read(refs.Study) []Part {
	out := []Part{}
	for _, known := range parts {
		if p := g[known.name]; p != nil {
			c := *p
			c.Source = known.name
			out = append(out, c)
		}
	}
	return out
}

func (g given) part(name string) *Part {
	if g[name] == nil {
		g[name] = &Part{}
	}
	return g[name]
}

func open(t *testing.T, sources ...Source) *Tree {
	t.Helper()
	r, e := os.OpenRoot(t.TempDir())
	must(t, e)
	t.Cleanup(func() { r.Close() })
	return &Tree{Root: r, Sources: sources, Now: func() time.Time { return clock }}
}

var clock = time.Date(2025, 5, 2, 0, 0, 0, 0, time.UTC)

func view(t *testing.T, x *Tree) *View {
	t.Helper()
	v, e := x.Open(study)
	must(t, e)
	return v
}

var requests atomic.Int64

func act(t *testing.T, x *Tree, a Action) Record {
	t.Helper()
	a.RequestID = fmt.Sprintf("request-%d", requests.Add(1))
	r, e := x.Act(study, refs.Researcher(), a)
	must(t, e)
	return r
}

type story struct {
	Nodes []struct {
		ID, Question, Kind string
		Parent             *string
	}
	Merge struct {
		Cell       string
		Parents    []string
		CommonBase string `json:"common_base"`
		Produced   []string
	}
	Alternate  struct{ Child, Parent string }
	Archive    []string
	Rejections map[string]string
	Rounds     []struct {
		ID                          string
		Protected, Closed, Expanded bool
		Ruling                      *string
	}
	Decisions []string
	Progress  []map[string]int64
	Away      struct {
		Completions map[string]struct {
			Source string
			Seq    int64
			At     string
		}
	}
	Signals []string
}

type expected struct {
	AncestorPaths [][]string `json:"ancestor_paths"`
	Cycles        []string
	Conflicts     []string
	Rejected      []string
	Archived      []string
	Progress      map[string]int64
	Pending       []string
	Unknown       int
	Groups        []int
	Unseen        []string
	Heartbeat     any
	Details       []struct {
		Obligation string
		Identity   struct {
			Obligation string
			Object     json.RawMessage
			OriginStep string `json:"origin_step"`
			Binding    string `json:"binding_sha256"`
		}
		AlsoFrom []string `json:"also_from"`
		Question *string
		Options  []Option
		Reason   *string
		DecideBy *string `json:"decide_by"`
		Evidence []refs.Ref
	}
}

type sample struct {
	story
	want expected
	keys map[string]Key
	given
}

// example puts the example into stand-ins for the sources.
func example(t *testing.T) *sample {
	t.Helper()
	s := &sample{keys: map[string]Key{}, given: given{}}
	load(t, "story.json", &s.story)
	var want struct{ Tree expected }
	load(t, "expected.json", &want)
	s.want = want.Tree
	for _, n := range s.Nodes {
		s.keys[n.ID] = Key{n.Kind, n.ID}
	}
	runs, proposals := s.part(Runs), s.part(Proposals)
	for _, n := range s.Nodes {
		k := s.keys[n.ID]
		runs.Facts = append(runs.Facts, Fact{Key: k, Label: n.ID, Question: n.Question})
		if n.Parent != nil && !slices.Contains(s.Merge.Produced, n.ID) {
			kind := map[string]string{Proposal: DerivedFrom, Branch: Declared}[n.Kind]
			runs.Edges = append(runs.Edges, Edge{k, s.keys[*n.Parent], kind, "declarations"})
		}
	}
	cell := s.keys[s.Merge.Cell]
	proposals.Edges = []Edge{{cell, s.keys[s.Merge.Parents[0]], MergeLeft, "cell"}, {cell, s.keys[s.Merge.Parents[1]], MergeRight, "cell"}, {cell, s.keys[s.Merge.CommonBase], CommonBase, "cell"},
		{s.keys[s.Alternate.Child], s.keys[s.Alternate.Parent], Declared, "other"}}
	for _, id := range s.Merge.Produced {
		proposals.Edges = append(proposals.Edges, Edge{s.keys[id], cell, Produced, "cell"})
	}
	for id, why := range s.Rejections {
		s.part(Decisions).Verdicts = append(s.part(Decisions).Verdicts, Verdict{Node: s.keys[id], State: Rejected, Reason: why})
	}
	s.pending(t)
	return s
}

func (s *sample) pending(t *testing.T) {
	var d struct {
		Request struct {
			Proposal          string
			Previews          []int `json:"preview_attempts"`
			Needs, Granted    []string
			Amount, Available int
		}
		Notices []*struct {
			Requirement string
			Attempt     *int
			SameStep    bool `json:"same_step"`
		}
	}
	load(t, "dispatch.json", &d)
	var source struct {
		Step string `json:"origin_step"`
	}
	load(t, "sources/pending.json", &source)
	id := d.Request.Proposal
	binding := func(attempt *int) string {
		if attempt == nil {
			return id + "/pending"
		}
		return fmt.Sprintf("%s/preview/%d", id, *attempt)
	}
	duty := func(need string, attempt *int, step string) Identity {
		return Identity{need, refs.Ref{Study: study, Kind: Proposal, ID: id}, step, binding(attempt)}
	}
	jobs := s.part(Jobs)
	last := slices.Max(d.Request.Previews)
	for _, need := range d.Request.Needs {
		attempt := &last
		if need == ToolGrant {
			attempt = nil
		}
		jobs.Duties = append(jobs.Duties, Duty{Identity: duty(need, attempt, source.Step), From: Origin{ID: "call"}, Nodes: []Key{s.keys[id]}})
	}
	if d.Request.Amount > d.Request.Available {
		jobs.Duties = append(jobs.Duties, Duty{Identity: Identity{BudgetConfirm, refs.Ref{Study: study, Kind: "job", ID: "budget"}, "budget", "budget/job"}, From: Origin{ID: "budget"}})
	}
	night := s.part(Night)
	for i, n := range d.Notices {
		x := Notice{Origin: Origin{ID: fmt.Sprint("notice-", i)}, Decision: true}
		if i == 0 {
			x.ID = "exact"
		}
		if n != nil {
			step := source.Step
			if !n.SameStep {
				step = "another"
			}
			to := duty(n.Requirement, n.Attempt, step)
			x.RefersTo = &to
		}
		night.Notices = append(night.Notices, x)
	}
	for _, name := range s.Decisions {
		var n struct {
			ID       string
			RefersTo Identity `json:"refers_to"`
		}
		load(t, "sources/"+name+".notification.json", &n)
		night.Notices = append(night.Notices, Notice{Origin: Origin{ID: n.ID}, RefersTo: &n.RefersTo, Decision: true})
	}
	talks := s.part(Deliberation)
	for _, r := range s.Rounds {
		var file struct{ Question refs.Ref }
		sha := fs.Hash(load(t, "sources/"+r.ID+".round.json", &file))
		x := Duty{From: Origin{ID: r.ID}}
		switch {
		case r.Protected && r.Closed && !r.Expanded:
			x.Identity = Identity{ResearcherInput, refs.Ref{Study: study, Kind: "round", ID: r.ID, SHA256: sha}, "", sha}
		case r.Expanded && r.Ruling == nil:
			x.Identity = Identity{Dispute, file.Question, "", sha}
		default:
			continue
		}
		talks.Duties = append(talks.Duties, x)
	}
}

func ids(list []Key) []string {
	out := []string{}
	for _, k := range list {
		out = append(out, k.ID)
	}
	return out
}

func which(g Graph, fits func(Node) bool) []string {
	out := []string{}
	for _, n := range g.Nodes {
		if fits(n) {
			out = append(out, n.ID)
		}
	}
	return out
}

func TestSample(t *testing.T) {
	s := example(t)
	x := open(t, s)
	for _, id := range s.Archive {
		act(t, x, Action{Kind: Archive, Target: s.keys[id].String()})
	}
	v := view(t, x)
	g := v.Graph()
	if len(g.Nodes) != len(s.Nodes) {
		t.Fatal(len(g.Nodes), "nodes")
	}
	paths := [][]string{}
	for _, id := range s.Merge.Produced {
		a, e := v.Ancestors(s.keys[id])
		must(t, e)
		for _, p := range a.Paths {
			paths = append(paths, ids(p))
		}
	}
	same(t, "paths", paths, s.want.AncestorPaths)
	same(t, "cycles", which(g, func(n Node) bool { return n.Cycle }), s.want.Cycles)
	same(t, "conflicts", which(g, func(n Node) bool { return n.Conflict }), s.want.Conflicts)
	same(t, "rejected", which(g, func(n Node) bool { return n.State == Rejected }), s.want.Rejected)
	same(t, "archived", which(g, func(n Node) bool { return n.State == Archived }), s.want.Archived)
	sizes := []int{}
	for _, group := range g.Groups {
		sizes = append(sizes, len(group.Members))
	}
	same(t, "groups", sizes, s.want.Groups)
	s.compare(t, v.Pending().Items)
}

func (s *sample) compare(t *testing.T, items []Item) {
	t.Helper()
	unknown := 0
	kinds := []string{}
	known := []Item{}
	for _, x := range items {
		if x.OriginUnknown {
			unknown++
		} else {
			kinds, known = append(kinds, x.Obligation), append(known, x)
		}
	}
	same(t, "pending", kinds, s.want.Pending)
	same(t, "unknown", unknown, s.want.Unknown)
	for i, want := range s.want.Details {
		x := known[i]
		var name string
		if json.Unmarshal(want.Identity.Object, &name) == nil {
			same(t, "object", x.Object.ID, name)
		} else {
			var ref refs.Ref
			must(t, json.Unmarshal(want.Identity.Object, &ref))
			same(t, "object", x.Object, ref)
		}
		same(t, "identity", []string{x.Obligation, x.OriginStep, x.BindingSHA256}, []string{want.Identity.Obligation, want.Identity.OriginStep, want.Identity.Binding})
		also := []string{}
		for _, o := range x.AlsoFrom {
			also = append(also, o.ID)
		}
		same(t, "also from", also, want.AlsoFrom)
		same(t, "content", []any{x.Question, x.Options, x.Reason, x.DecideBy, x.Evidence}, []any{want.Question, want.Options, want.Reason, want.DecideBy, want.Evidence})
	}
}

func hashes(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := os.ReadFile(p)
		out[p] = fs.Hash(b)
		return e
	}))
	return out
}

func unchanged(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	if now := hashes(t, dir); !reflect.DeepEqual(now, before) {
		for p, h := range now {
			if before[p] != h {
				t.Error("written", p)
			}
		}
		t.Fatal("files changed")
	}
}
