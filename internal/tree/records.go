package tree

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Records reads the archived runs and what the workspace has about them. Nothing
// in it writes, takes over a job or completes what another writer left.
type Records struct {
	Dispatcher *branch.Dispatcher
	Runs       string         // the directory of the archived runs
	Library    *library.Store // optional

	mu       sync.Mutex
	archives map[string]*archive
	previews map[string]previewed // by proposal
}

// previewed is the latest preview of a proposal, read again like an archive.
type previewed struct {
	stamp string
	pin   pin
}

// readers verify archives at the same time.
const readers = 4

// archive is what the tree needs of one run. An archive never changes once it is
// published, so it is verified again only if its files look different. Whoever
// uses a run as evidence still verifies all of it.
type archive struct {
	id, stamp string
	study     *refs.Study // nil if the run does not say
	question  string
	branch    lineage.Branch
	target    lineage.Target
	origin    *baseline.Derivation
	sha256    string
	ended     string
	ineligible,
	problem string
}

// reading is one pass over all records. References come before what they refer
// to, so a record that was just written is not taken for a missing one.
type reading struct {
	*Records
	study     refs.Study
	log       record.Log
	chosen    []decision.Mainline // the last one applies
	lost      error               // why these cannot be read
	work      work
	proposals map[string]*branch.Proposal
	broken    map[string]error      // proposals that cannot be read
	runs      []*archive            // the newest first
	results   map[string][]*archive // by proposal
	// told says which study a run or a proposal belongs to, by any record that
	// names both.
	told map[Key]refs.Study
	pins map[string]pin
}

func (r *Records) Read(study refs.Study) []Part {
	x := &reading{Records: r, study: study, told: map[Key]refs.Study{}, proposals: map[string]*branch.Proposal{}, broken: map[string]error{}, results: map[string][]*archive{}, pins: map[string]pin{}}
	decisions, jobs := x.decisions(), x.readJobs()
	proposals := x.readProposals()
	runs := x.readRuns()
	x.assign()
	x.runParts(&runs)
	x.proposalParts(&proposals)
	x.decisionParts(&decisions)
	x.jobParts(&jobs)
	out := []Part{runs, proposals, decisions, jobs}
	if r.Library != nil {
		out = append(out, x.libraryPart())
	}
	return out
}

// names lists the records of a directory of the workspace.
func (r *Records) names(dir string) ([]string, error) {
	all, e := files.Names(r.Dispatcher.Workspace(), dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	all = slices.DeleteFunc(all, func(n string) bool { return !files.ID(n) })
	slices.Sort(all)
	return all, e
}

func (x *reading) readRuns() Part {
	p := Part{Source: Runs}
	dirs, e := os.ReadDir(x.Runs)
	if e != nil {
		p.Unreadable = e.Error()
		return p
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	known := x.archives
	x.archives = map[string]*archive{}
	dirs = slices.DeleteFunc(dirs, func(d os.DirEntry) bool { return !d.IsDir() || !files.ID(d.Name()) })
	slices.Reverse(dirs)
	x.runs = make([]*archive, len(dirs))
	var all sync.WaitGroup
	room := make(chan bool, readers)
	for i, d := range dirs {
		room <- true
		all.Go(func() {
			defer func() { <-room }()
			now, e := stamp(os.DirFS(x.Runs), d.Name())
			a := known[d.Name()]
			if e != nil || a == nil || a.stamp != now {
				a = verify(filepath.Join(x.Runs, d.Name()))
				a.stamp = now
			}
			x.runs[i] = a
		})
	}
	all.Wait()
	for _, a := range x.runs {
		x.archives[a.id] = a
	}
	return p
}

// stamp is what can be seen of the files in a directory without reading them.
func stamp(in fs.FS, dir string) (string, error) {
	var b strings.Builder
	e := fs.WalkDir(in, dir, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		i, e := d.Info()
		if e != nil {
			return e
		}
		size := i.Size()
		if i.IsDir() {
			size = 0
		}
		b.WriteString(path + "\n" + i.Mode().String() + files.Digest([]int64{size, i.ModTime().UnixNano()}) + "\n")
		return nil
	})
	return files.Hash([]byte(b.String())), e
}

func verify(dir string) *archive {
	r := lineage.Open(dir)
	a := &archive{id: r.ID}
	if q := r.Eligibility; !q.Archive.OK {
		a.problem = "封存无法核验：" + *q.Archive.Reason
		return a
	} else if d := r.Declaration; d == nil {
		a.problem = "运行没有可用的来源声明"
		if q.Lineage.Reason != nil {
			a.problem += "：" + *q.Lineage.Reason
		}
	} else {
		a.study = &refs.Study{ID: d.Study.ID, Synthetic: d.Synthetic}
		a.question, a.branch, a.target = d.Study.Question, d.Branch, d.Coefficient
		for _, c := range []lineage.Check{q.Run.Check, q.Extract, q.Lineage} {
			if !c.OK && c.Reason != nil && a.ineligible == "" {
				a.ineligible = *c.Reason
			}
		}
	}
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return &archive{id: r.ID, problem: "封存无法核验：" + e.Error()}
	}
	defer v.Close()
	a.origin, a.sha256, a.ended = v.Record.Derivation, v.RunSHA256(), v.Record.EndedAt
	return a
}

func (x *reading) readProposals() Part {
	p := Part{Source: Proposals}
	ids, e := x.names("proposals")
	if e != nil {
		p.Unreadable = e.Error()
	}
	for _, id := range ids {
		if x.proposal(id) == nil && x.broken[id] == nil {
			x.broken[id] = ErrNotFound
		}
	}
	return p
}

// proposal reads one proposal once. It returns nil if there is none to read.
func (x *reading) proposal(id string) *branch.Proposal {
	if q, ok := x.proposals[id]; ok || x.broken[id] != nil {
		return q
	}
	q, e := x.Dispatcher.Proposal(id)
	if e == nil {
		x.proposals[id] = q
		return q
	}
	if !errors.Is(e, os.ErrNotExist) {
		x.broken[id] = e
	}
	return nil
}

// made says whether a run was made from the proposal of this workspace. Another
// one can have given the same name to something else. For a proposal that cannot
// be read there is only the word of the run.
func (x *reading) made(a *archive) bool {
	if a.origin == nil {
		return false
	}
	q := x.proposal(a.origin.Proposal)
	return x.broken[a.origin.Proposal] != nil || q != nil && a.origin.ContentSHA256 == q.ContentSHA256
}

// assign finds the study of every record that does not state one itself.
func (x *reading) assign() {
	for _, a := range x.runs {
		if a.study == nil {
			continue
		}
		x.told[Key{Run, a.id}] = *a.study
	}
	for _, a := range x.runs {
		if a.study == nil || a.origin == nil {
			continue
		}
		if x.made(a) {
			x.results[a.origin.Proposal] = append(x.results[a.origin.Proposal], a)
			x.tell(Key{Proposal, a.origin.Proposal}, *a.study)
		}
		x.tell(Key{Run, a.origin.BaseRun}, *a.study)
	}
	for id, q := range x.proposals {
		if s, ok := x.told[Key{Run, q.Base.Run}]; ok {
			x.told[Key{Proposal, id}] = s
		}
	}
	// The other way round, for a base that cannot be read.
	for _, id := range slices.Sorted(maps.Keys(x.proposals)) {
		if s, ok := x.told[Key{Proposal, id}]; ok {
			x.tell(Key{Run, x.proposals[id].Base.Run}, s)
		}
	}
}

func (x *reading) tell(k Key, s refs.Study) {
	if _, ok := x.told[k]; !ok {
		x.told[k] = s
	}
}

func (x *reading) ours(k Key) bool { return x.told[k] == x.study }

func (x *reading) ref(kind, id string, version int, sha string) refs.Ref {
	return refs.Ref{Study: x.study, Kind: kind, ID: id, Version: version, SHA256: sha}
}

func (x *reading) runParts(p *Part) {
	for _, a := range x.runs {
		k := Key{Run, a.id}
		s, known := x.told[k]
		if known && s != x.study {
			continue
		}
		if a.problem != "" {
			p.Problems = append(p.Problems, Problem{Source: Runs, Record: "runs/" + a.id, Reason: a.problem, Node: &k})
			if known {
				p.Facts = append(p.Facts, Fact{Key: k, Label: a.id, Problem: a.problem})
			}
			continue
		}
		x.runPart(p, a, k)
	}
}

func (x *reading) runPart(p *Part, a *archive, k Key) {
	from, in := "runs/"+a.id, Key{Branch, a.branch.ID}
	f := Fact{Key: k, Label: a.id, Question: a.question, At: a.ended, Standing: Resulted, Evidence: []refs.Ref{x.ref(Run, a.id, 0, a.sha256)}}
	if a.ineligible != "" {
		f.Standing = Ineligible
	}
	p.Facts = append(p.Facts, f, Fact{Key: in, Label: a.branch.Label, Testing: a.branch.Purpose, Question: a.question})
	above := Edge{Child: in, Kind: Declared, Source: from}
	if a.branch.Parent != nil {
		above.Parent = Key{Branch, *a.branch.Parent}
	}
	p.Edges = append(p.Edges, Edge{k, in, Declared, from}, above)
	if o := a.origin; o != nil && x.made(a) {
		p.Edges = append(p.Edges, Edge{k, Key{Proposal, o.Proposal}, Produced, from})
	} else if o != nil {
		p.Edges = append(p.Edges, Edge{k, Key{Run, o.BaseRun}, DerivedFrom, from})
	}
	p.Moments = append(p.Moments, Moment{Nodes: []Key{k}, Event: Result, At: a.ended, Object: k})
	for _, text := range []string{a.target.Term, a.target.Label} {
		p.Texts = append(p.Texts, Text{Node: k, Field: InVariable, Value: text})
	}
}

// pin is the preview that a proposal can be authorized with.
type pin struct {
	version    int
	sha256     string
	authorized bool
}

func (x *reading) proposalParts(p *Part) {
	allowed := x.authorizations(p)
	for _, id := range slices.Sorted(maps.Keys(x.broken)) {
		k := Key{Proposal, id}
		if s, known := x.told[k]; !known || s == x.study {
			p.damaged("proposals/"+id, &k, x.broken[id])
			if known {
				p.Facts = append(p.Facts, Fact{Key: k, Label: id, Problem: x.broken[id].Error()})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(x.proposals)) {
		q, k := x.proposals[id], Key{Proposal, id}
		s, known := x.told[k]
		if !known {
			p.damaged("proposals/"+id, &k, errors.New("它的基准运行无法读取，不知道它属于哪个研究"))
		}
		if known && s == x.study {
			x.proposalPart(p, q, k, allowed)
		}
	}
	x.sweeps(p, allowed)
}

func (x *reading) proposalPart(p *Part, q *branch.Proposal, k Key, allowed map[branch.Item]bool) {
	from, base := "proposals/"+q.ID, Key{Run, q.Base.Run}
	f := Fact{Key: k, Label: q.Label, Testing: q.Purpose, By: q.CreatedBy, At: q.CreatedAt, Generated: q.Generated, Standing: NoEvidence}
	if f.Testing == "" {
		f.Testing = q.Reason
	}
	if q.Scope == "cell" && len(q.Parents) == 2 {
		p.Edges = append(p.Edges, Edge{k, Key{Proposal, q.Parents[0]}, MergeLeft, from}, Edge{k, Key{Proposal, q.Parents[1]}, MergeRight, from}, Edge{k, base, CommonBase, from})
	} else {
		p.Edges = append(p.Edges, Edge{k, base, DerivedFrom, from})
	}
	now, e := x.preview(q, allowed)
	if e != nil {
		p.damaged(from+"/previews", &k, e)
	}
	if now.version > 0 {
		f.Standing = Previewed
		f.Evidence = append(f.Evidence, x.ref("preview", q.ID, now.version, now.sha256))
	}
	for _, a := range x.results[q.ID] {
		f.Standing = Resulted
		now.authorized = now.authorized || a.origin.Preview.Version == now.version
	}
	x.pins[q.ID] = now
	p.Facts = append(p.Facts, f)
	p.Moments = append(p.Moments, Moment{Nodes: []Key{k}, Event: Created, By: q.CreatedBy, At: q.CreatedAt, Object: k})
	p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: q.Reason})
	for _, c := range q.Changes {
		p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: c.Lever})
	}
	// A sweep is authorized as a whole.
	if now.version > 0 && !q.Generated {
		p.Duties = append(p.Duties, Duty{Identity: x.authorization(q, now), Asked: Asked{Original: told(q.Reason), Evidence: f.Evidence},
			From: Origin{ID: from}, Nodes: []Key{k}, At: q.CreatedAt, Settled: now.authorized})
	}
}

func (x *reading) authorization(q *branch.Proposal, now pin) Identity {
	return Identity{Obligation: RunAuthorization, Object: x.ref(Proposal, q.ID, 0, q.ContentSHA256), BindingSHA256: now.sha256}
}

// preview finds the latest preview, if it can be authorized.
func (x *reading) preview(q *branch.Proposal, allowed map[branch.Item]bool) (pin, error) {
	now, e := stamp(x.Dispatcher.Workspace().FS(), "proposals/"+q.ID+"/previews")
	if errors.Is(e, os.ErrNotExist) {
		return pin{}, nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	old := x.previews[q.ID]
	if e != nil || old.stamp != now {
		if old.pin, e = x.latestPreview(q); e != nil {
			return pin{}, e
		}
		if x.previews == nil {
			x.previews = map[string]previewed{}
		}
		x.previews[q.ID] = previewed{now, old.pin}
	}
	old.pin.authorized = allowed[branch.Item{Proposal: q.ID, Version: old.pin.version, PreviewSHA256: old.pin.sha256}]
	return old.pin, nil
}

func (x *reading) latestPreview(q *branch.Proposal) (pin, error) {
	all, e := x.Dispatcher.PreviewVersions(q.ID)
	if e != nil || len(all) == 0 {
		return pin{}, e
	}
	n := slices.Max(all)
	v, e := x.Dispatcher.ReadPreview(q.ID, n)
	if e != nil || v.ContentSHA256 != q.ContentSHA256 || !v.InScope || v.Status != "succeeded" && v.Status != "gap" {
		return pin{}, e
	}
	r, e := x.Dispatcher.Pin(record.Ref{Kind: "preview", ID: q.ID, Version: n})
	return pin{version: n, sha256: r.SHA256}, e
}

// authorizations lists what the researcher has authorized. One that cannot be
// read leaves its proposals waiting, which is the safe side.
func (x *reading) authorizations(p *Part) map[branch.Item]bool {
	ids, e := x.names("authorizations")
	if e != nil {
		p.damaged("authorizations", nil, e)
	}
	out := map[branch.Item]bool{}
	for _, id := range ids {
		a, e := x.Dispatcher.Authorization(id)
		if e != nil {
			p.damaged("authorizations/"+id, nil, e)
			continue
		}
		for _, i := range a.Items {
			out[branch.Item{Proposal: i.Proposal, Version: i.Version, PreviewSHA256: i.PreviewSHA256, Sweep: i.Sweep, SweepSHA256: i.SweepSHA256}] = true
		}
	}
	return out
}

func (x *reading) sweeps(p *Part, allowed map[branch.Item]bool) {
	ids, e := x.names("sweeps")
	if e != nil {
		p.damaged("sweeps", nil, e)
	}
	for _, id := range ids {
		s, e := x.Dispatcher.Sweep(id)
		if e != nil {
			p.damaged("sweeps/"+id, nil, e)
			continue
		}
		if base := (Key{Run, s.Base.Run}); x.ours(base) {
			p.Duties = append(p.Duties, Duty{Identity: Identity{Obligation: RunAuthorization, Object: x.ref("sweep", id, 0, s.SweepSHA256), BindingSHA256: s.SweepSHA256},
				From: Origin{ID: "sweeps/" + id}, Nodes: []Key{base}, Settled: allowed[branch.Item{Sweep: id, SweepSHA256: s.SweepSHA256}]})
		}
	}
}
