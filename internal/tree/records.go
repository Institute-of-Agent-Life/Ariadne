package tree

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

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

// previewed is what is known of the previews of a proposal, read again like an
// archive.
type previewed struct {
	stamp    string
	pin      pin
	versions []int
	lost     error // says that the index lacks an earlier one
	// digests has the previews that were verified.
	digests map[int]string
}

// cited is a preview as a job, an authorization, a run or a decision refers to it.
type cited struct {
	version int
	sha256  string
}

// tick is how long the clock of a file system can stand still. A file that was
// written less than this before it was read can change once more without looking
// any different.
const tick = 2 * time.Second

// readers verify archives at the same time.
const readers = 4

// archive is what the tree needs of one run. An archive never changes once it is
// published, so it is verified again only if its files look different. Whoever
// uses a run as evidence still verifies all of it.
type archive struct {
	id, stamp string
	// receipts is what the shared receipts said of it, and ledger the digest of all
	// of them when that was last compared.
	receipts, ledger string

	study    *refs.Study // nil if the run does not say
	question string
	branch   lineage.Branch
	target   lineage.Target
	origin   *baseline.Derivation
	sha256   string
	ended    string
	ineligible,
	problem string
}

// reading is one pass over all records. References come before what they refer
// to, so a record that was just written is not taken for a missing one.
type reading struct {
	*Records
	study     refs.Study
	log       record.Log
	hurt      []hurt
	chosen    []decision.Mainline // the last one applies
	lost      error               // why these cannot be read
	work      work
	proposals map[string]*branch.Proposal
	broken    map[string]error      // proposals that cannot be read
	runs      []*archive            // the newest first
	results   map[string][]*archive // by proposal
	// told says which study a run or a proposal belongs to, by any record that
	// names both.
	told   map[Key]refs.Study
	pins   map[string]pin
	past   map[string][]Identity // what each job ever waited for
	named  map[string][]cited    // by proposal
	waited bool                  // for a preview that was just being published
}

func (r *Records) Read(study refs.Study) []Part {
	x := &reading{Records: r, study: study, told: map[Key]refs.Study{}, proposals: map[string]*branch.Proposal{}, broken: map[string]error{}, results: map[string][]*archive{}, pins: map[string]pin{}, named: map[string][]cited{}}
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
	beside := baseline.ReadReceipts(x.Runs)
	var all sync.WaitGroup
	room := make(chan bool, readers)
	for i, d := range dirs {
		room <- true
		all.Go(func() {
			defer func() { <-room }()
			now := stamp(os.DirFS(x.Runs), d.Name())
			a := known[d.Name()]
			if a == nil || a.stamp == "" || a.stamp != now || a.ledger != beside.SHA256 && a.receipts != beside.Of(a.id) || beside.SHA256 == "" {
				a = verify(filepath.Join(x.Runs, d.Name()))
				a.stamp, a.receipts = now, beside.Of(a.id)
			}
			a.ledger = beside.SHA256
			x.runs[i] = a
		})
	}
	all.Wait()
	for _, a := range x.runs {
		x.archives[a.id] = a
	}
	return p
}

// stamp is what can be seen of the files in a directory without reading them. It
// is empty if that says nothing, and then the files have to be read. A file system
// that keeps no time of change of its own, such as exFAT, cannot show that somebody
// changed a file without changing its size and put its time back.
func stamp(in fs.FS, dir string) string {
	var b strings.Builder
	newest, begun := time.Time{}, time.Now()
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
		changed := time.Time{}
		if s, ok := i.Sys().(*syscall.Stat_t); ok {
			changed = time.Unix(s.Ctimespec.Unix())
		}
		for _, at := range []time.Time{i.ModTime(), changed} {
			if at.After(newest) {
				newest = at
			}
		}
		b.WriteString(path + "\n" + i.Mode().String() + files.Digest([]int64{size, i.ModTime().UnixNano(), changed.UnixNano()}) + "\n")
		return nil
	})
	if e != nil || begun.Sub(newest) < tick {
		return ""
	}
	return files.Hash([]byte(b.String()))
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
	if o := a.origin; o != nil {
		kind := DerivedFrom
		if x.made(a) {
			p.Edges = append(p.Edges, Edge{k, Key{Proposal, o.Proposal}, Produced, from})
			if q := x.proposal(o.Proposal); q != nil && merged(q) {
				kind = CommonBase
			}
		}
		p.Edges = append(p.Edges, Edge{k, Key{Run, o.BaseRun}, kind, from})
	}
	p.Moments = append(p.Moments, Moment{Nodes: []Key{k}, Event: Result, At: a.ended, Object: k})
	for _, text := range []string{a.target.Term, a.target.Label} {
		p.Texts = append(p.Texts, Text{Node: k, Field: InVariable, Value: text})
	}
}

// merged says whether a proposal puts two others together.
func merged(q *branch.Proposal) bool { return q.Scope == "cell" && len(q.Parents) == 2 }

// pin is the preview that a proposal can be authorized with.
type pin struct {
	version int
	sha256  string
	// last is the version of the last preview, also of one that nobody can authorize.
	last int
	grant
}

// grant says whether something was ever authorized, and whether that still allows
// one more run.
type grant struct{ ever, usable bool }

func (x *reading) proposalParts(p *Part) {
	allowed := x.authorizations(p)
	for _, j := range x.work.last {
		if j.Kind == "preview" && j.Receipt != nil && j.Receipt.Version > 0 {
			x.cite(j.Proposal, j.Receipt.Version, j.Receipt.PreviewSHA256)
		}
	}
	for _, d := range x.log.Of(x.study) {
		for _, r := range slices.Concat(d.Inputs, d.Evidence) {
			if r.Kind == "preview" {
				x.cite(r.ID, r.Version, r.SHA256)
			}
		}
	}
	x.sweeps(p, allowed)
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
}

func (x *reading) cite(proposal string, version int, sha256 string) {
	x.named[proposal] = append(x.named[proposal], cited{version, sha256})
}

func (x *reading) proposalPart(p *Part, q *branch.Proposal, k Key, allowed map[branch.Item]grant) {
	from, base := "proposals/"+q.ID, Key{Run, q.Base.Run}
	f := Fact{Key: k, Label: q.Label, Testing: q.Purpose, By: q.CreatedBy, At: q.CreatedAt, Generated: q.Generated, Standing: NoEvidence}
	if f.Testing == "" {
		f.Testing = q.Reason
	}
	if merged(q) {
		p.Edges = append(p.Edges, Edge{k, Key{Proposal, q.Parents[0]}, MergeLeft, from}, Edge{k, Key{Proposal, q.Parents[1]}, MergeRight, from}, Edge{k, base, CommonBase, from})
	} else {
		p.Edges = append(p.Edges, Edge{k, base, DerivedFrom, from})
	}
	for _, a := range x.results[q.ID] {
		x.cite(q.ID, a.origin.Preview.Version, a.origin.Preview.SHA256)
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
		now.ever = now.ever || a.origin.Preview.Version == now.version
	}
	x.pins[q.ID] = now
	p.Facts = append(p.Facts, f)
	p.Moments = append(p.Moments, Moment{Nodes: []Key{k}, Event: Created, By: q.CreatedBy, At: q.CreatedAt, Object: k})
	p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: q.Reason})
	for _, c := range q.Changes {
		p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: c.Lever})
	}
	if q.Generated { // a sweep is authorized as a whole
		return
	}
	duty := Duty{Identity: x.authorization(q, now), Asked: Asked{Original: told(q.Reason), Evidence: f.Evidence},
		From: Origin{ID: from}, Nodes: []Key{k}, At: q.CreatedAt, Settled: now.ever}
	if now.version > 0 {
		p.Duties = append(p.Duties, duty)
	}
	duty.Settled = true
	for _, duty.BindingSHA256 = range x.replaced(q.ID) {
		p.Duties = append(p.Duties, duty)
	}
}

func (x *reading) authorization(q *branch.Proposal, now pin) Identity {
	return Identity{Obligation: RunAuthorization, Object: x.ref(Proposal, q.ID, 0, q.ContentSHA256), BindingSHA256: now.sha256}
}

// preview finds the latest preview, if it can be authorized. An error says that a
// preview is damaged, which can be an older one.
func (x *reading) preview(q *branch.Proposal, allowed map[branch.Item]grant) (pin, error) {
	dir := "proposals/" + q.ID + "/previews"
	x.mu.Lock()
	defer x.mu.Unlock()
	old := previewed{}
	if _, e := x.Dispatcher.Workspace().Lstat(dir); e == nil {
		now := stamp(x.Dispatcher.Workspace().FS(), dir)
		if now != "" {
			now += q.ContentSHA256
		}
		if old = x.previews[q.ID]; old.stamp == "" || old.stamp != now {
			if old.versions, old.lost, e = x.completed(q.ID, dir); e == nil {
				old.pin, e = x.latestPreview(q, old.versions)
				old.pin.last = slices.Max(append([]int{0}, old.versions...))
			}
			if e != nil {
				return pin{}, e
			}
			if x.previews == nil {
				x.previews = map[string]previewed{}
			}
			old.stamp, old.digests = now, map[int]string{}
			x.previews[q.ID] = old
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return pin{}, e
	}
	old.pin.grant = allowed[branch.Item{Proposal: q.ID, Version: old.pin.version, PreviewSHA256: old.pin.sha256}]
	now, wrong := old.pin, old.lost
	for _, c := range x.named[q.ID] {
		var e error
		if !slices.Contains(old.versions, c.version) {
			e = fmt.Errorf("预览不完整：别的记录提到的第 %d 次预览不见了", c.version)
		} else if sum, bad := x.digest(q.ID, c.version, old.digests); bad != nil {
			e = fmt.Errorf("第 %d 次预览无法核对：%w", c.version, bad)
		} else if c.sha256 != "" && c.sha256 != sum {
			e = fmt.Errorf("第 %d 次预览无法核对：内容与提到它的记录不符", c.version)
		}
		if e == nil {
			continue
		}
		if wrong == nil {
			wrong = e
		}
		if c.version >= old.pin.version { // none before it takes the place of the last
			now = pin{last: old.pin.last}
		}
	}
	return now, wrong
}

func (x *reading) digest(id string, version int, known map[int]string) (string, error) {
	if sum := known[version]; sum != "" {
		return sum, nil
	}
	if _, e := x.Dispatcher.ReadPreview(id, version); e != nil {
		return "", e
	}
	r, e := x.Dispatcher.Pin(record.Ref{Kind: "preview", ID: id, Version: version})
	if e == nil {
		known[version] = r.SHA256
	}
	return r.SHA256, e
}

// replaced has the digests of the previews before the last one, which nobody can
// authorize any more. As long as a preview is there it says itself which digest it has.
// What the jobs that made it and the authorizations say counts only for one that is gone.
func (x *reading) replaced(proposal string) (out []string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	now, known := x.pins[proposal], x.previews[proposal].digests
	add := func(sha256 string) {
		if sha256 != "" && sha256 != now.sha256 && !slices.Contains(out, sha256) {
			out = append(out, sha256)
		}
	}
	for n := 1; n < now.last; n++ {
		if sum, e := x.digest(proposal, n, known); e == nil {
			add(sum)
			continue
		}
		if _, e := x.Dispatcher.Workspace().Lstat(fmt.Sprintf("proposals/%s/previews/%d", proposal, n)); !errors.Is(e, os.ErrNotExist) {
			continue
		}
		for _, c := range x.named[proposal] {
			if c.version == n {
				add(c.sha256)
			}
		}
	}
	return out
}

// completed lists the previews of a proposal. Each says itself that it is complete,
// a moment before the index names it. If the index lacks one, lost says so, and it
// is an error if that is the last.
func (x *reading) completed(id, dir string) (all []int, lost, e error) {
	absent := 0
	missing := func() error {
		if all, e = x.Dispatcher.PreviewVersions(id); e != nil {
			return nil // it will not get better
		}
		var names []string
		if names, e = x.names(dir); e != nil {
			return nil
		}
		absent = 0
		for _, name := range names {
			n, bad := strconv.Atoi(name)
			if bad != nil || slices.Contains(all, n) {
				continue
			}
			if i, bad := x.Dispatcher.Workspace().Lstat(dir + "/" + name + "/complete"); bad == nil && i.Size() == 64 {
				absent = max(absent, n)
			}
		}
		if absent > 0 {
			return fmt.Errorf("预览不完整：第 %d 次预览已经完成，索引里却没有它", absent)
		}
		return nil
	}
	lost = missing()
	if lost != nil && !x.waited {
		x.waited = true // once for all proposals, or many of them would take long
		lost = patiently(missing)
	}
	if e == nil && (len(all) == 0 || absent > slices.Max(all)) {
		e = lost
	}
	return all, lost, e
}

func (x *reading) latestPreview(q *branch.Proposal, all []int) (pin, error) {
	if len(all) == 0 {
		return pin{}, nil
	}
	n := slices.Max(all)
	v, e := x.Dispatcher.ReadPreview(q.ID, n)
	if e != nil || !v.Runnable(q) {
		return pin{}, e
	}
	r, e := x.Dispatcher.Pin(record.Ref{Kind: "preview", ID: q.ID, Version: n})
	return pin{version: n, sha256: r.SHA256}, e
}

// authorizations lists what the researcher has authorized. One that cannot be
// read leaves its proposals waiting, which is the safe side.
func (x *reading) authorizations(p *Part) map[branch.Item]grant {
	ids, e := x.names("authorizations")
	if e != nil {
		p.damaged("authorizations", nil, e)
	}
	out := map[branch.Item]grant{}
	left, e := x.quotas()
	if e != nil {
		p.damaged("authorizations", nil, unsureQuota(e))
	}
	spent := x.spent()
	for _, b := range spent {
		if !slices.Contains(ids, b.Authorization) {
			ids = append(ids, b.Authorization)
		}
	}
	for _, id := range ids {
		a, e := x.Dispatcher.Authorization(id)
		if e != nil {
			var rest branch.Authorization
			x.spoilt(p, "authorizations/"+id+"/authorization.json", "authorizations/"+id, e, &rest, func() (about []Key) {
				for _, i := range rest.Items {
					about = append(about, Key{Proposal, i.Proposal})
				}
				return about
			})
			continue
		}
		for n, i := range a.Items {
			for _, b := range spent {
				if b.Authorization == id && b.Item == n && x.gone(fmt.Sprintf("authorizations/%s/uses/%d/%s", id, n, b.use())) {
					p.aside("authorizations/"+id, []Key{{Proposal, b.Proposal}}, fmt.Errorf("运行 %s 用过这份授权，使用记录却不见了", b.run))
				}
			}
			q := left[place{id, n}]
			if of := (Key{Proposal, i.Proposal}); q.Err != nil && x.told[of] == x.study {
				p.aside("authorizations/"+id, []Key{of}, unsureQuota(q.Err))
			}
			at := branch.Item{Proposal: i.Proposal, Version: i.Version, PreviewSHA256: i.PreviewSHA256, Sweep: i.Sweep, SweepSHA256: i.SweepSHA256}
			out[at] = grant{true, out[at].usable || x.usable(q)}
			if i.Proposal != "" {
				x.cite(i.Proposal, i.Version, i.PreviewSHA256)
				if x.gone("proposals/"+i.Proposal+"/proposal.json") && x.broken[i.Proposal] == nil {
					x.broken[i.Proposal] = ErrNotFound
				}
			} else if x.gone("sweeps/" + i.Sweep + "/sweep.json") {
				p.damaged("sweeps/"+i.Sweep, nil, ErrNotFound)
			}
		}
	}
	return out
}

// place is one item of an authorization.
type place struct {
	authorization string
	index         int
}

// quotas asks the dispatcher how much is left of each authorization. The tree does
// not count for itself.
func (x *reading) quotas() (map[place]branch.Quota, error) {
	all, e := x.Dispatcher.Quotas()
	out := map[place]branch.Quota{}
	for _, q := range all {
		if q.Err == nil && slices.ContainsFunc(x.runs, func(a *archive) bool {
			return a.problem == "" && slices.ContainsFunc(q.Runs, func(r branch.Result) bool { return r.Run == a.id && r.RunSHA256 != "" && r.RunSHA256 != a.sha256 })
		}) {
			q.Err = errors.New("记录的结果与运行的封存不符")
		}
		out[place{q.Authorization, q.Index}] = q
	}
	return out, e
}

func unsureQuota(e error) error { return fmt.Errorf("授权还剩多少次无法确认：%w", e) }

// usable says whether one more run is allowed. The dispatcher starts none as long as
// a run that used the authorization cannot be verified.
func (x *reading) usable(q branch.Quota) bool {
	return q.Err == nil && q.Used < q.Limit && !slices.ContainsFunc(x.runs, func(a *archive) bool {
		return a.problem != "" && slices.ContainsFunc(q.Runs, func(r branch.Result) bool { return r.Run == a.id })
	})
}

func (x *reading) gone(file string) bool {
	_, e := x.Dispatcher.Workspace().Lstat(file)
	return errors.Is(e, os.ErrNotExist)
}

// spent lists the runs of this study that were made here with an authorization, by
// what their jobs say. Each has to be on record with the authorization as well.
func (x *reading) spent() (out []spending) {
	for _, id := range x.work.order {
		j := x.work.last[id]
		var s spending
		if j.Kind != "run" || j.ReuseFrom != "" || j.Receipt == nil || j.Receipt.Run == "" || json.Unmarshal(j.Args, &s.Binding) != nil || s.Authorization == "" {
			continue
		}
		if s.run = j.Receipt.Run; x.told[Key{Proposal, s.Proposal}] == x.study {
			out = append(out, s)
		}
	}
	return out
}

type spending struct {
	branch.Binding
	run string
}

// use is the name of the record of it.
func (s spending) use() string { return cmp.Or(s.SweepKey, s.RequestID) + ".json" }

// spoilt reports a damaged record, unless all that is left of it speaks of another
// study. That one is told of it.
func (x *reading) spoilt(p *Part, file, record string, e error, left any, about func() []Key) {
	raw, bad := x.Dispatcher.Workspace().ReadFile(file)
	if bad == nil && json.Unmarshal(raw, left) == nil {
		nodes := about()
		if len(nodes) > 0 && !slices.ContainsFunc(nodes, func(k Key) bool { s, known := x.told[k]; return !known || s == x.study }) {
			return
		}
	}
	p.damaged(record, nil, e)
}

func (x *reading) sweeps(p *Part, allowed map[branch.Item]grant) {
	ids, e := x.names("sweeps")
	if e != nil {
		p.damaged("sweeps", nil, e)
	}
	for _, id := range ids {
		s, e := x.Dispatcher.Sweep(id)
		if e != nil {
			var left branch.Sweep
			x.spoilt(p, "sweeps/"+id+"/sweep.json", "sweeps/"+id, e, &left, func() []Key { return []Key{{Run, left.Base.Run}} })
			continue
		}
		if base := (Key{Run, s.Base.Run}); x.ours(base) {
			for _, i := range s.Entries {
				x.cite(i.Proposal, i.Version, i.PreviewSHA256)
			}
			p.Duties = append(p.Duties, Duty{Identity: Identity{Obligation: RunAuthorization, Object: x.ref("sweep", id, 0, s.SweepSHA256), BindingSHA256: s.SweepSHA256},
				From: Origin{ID: "sweeps/" + id}, Nodes: []Key{base}, Settled: allowed[branch.Item{Sweep: id, SweepSHA256: s.SweepSHA256}].ever})
		}
	}
}
