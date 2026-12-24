package access

import (
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Needed names every source that can hold or refer to a copy. As long as one of
// them is missing, nobody can tell that a file is not needed any more. The
// journal keeps a second copy of every object in its intents.
var Needed = []string{
	"journal", "library", "rawdata", "coding", "causal", "design", "simulate", "suggest",
	"runs", "branch", "contrast", "trial", "decision", "inventory", "explain", "manuscript",
	"jobs", "egress", "assist", "agent", "ideas", "policy", "bundle",
	"selection", "requests", "notes", "session",
}

// Source is one package that keeps files or refers to those of others. It is
// asked with the locks that Hold takes, and takes none itself. An erased run is
// not damaged for it, see Erased.
type Source interface {
	// Uses lists what rests directly on an object, in any study: the dataset of a
	// batch, the run on a dataset, what was derived from a run, an excerpt of it.
	// A reference to a source, a batch or a run means all versions of it.
	Uses(of refs.Ref) ([]Dependent, error)
	// Files lists the files that hold content of an object, as it is on record.
	Files(of refs.Ref) ([]Stored, error)
	// Holders lists the objects that need a file.
	Holders(of Place) ([]refs.Ref, error)
	// Same lists the files with one of these digests.
	Same(sha256 []string) ([]Stored, error)
	// Cited tells what else would lose its ground with a run: the mainline, an
	// adoption, a decision, a manuscript.
	Cited(run refs.Ref) ([]Reliance, error)
	// Outside describes the copies that have left this computer.
	Outside(of refs.Ref) ([]string, error)
}

type Dependent struct {
	Kind Use      `json:"kind"` // fragment, copy or derived
	Ref  refs.Ref `json:"ref"`
}

// Stored is a file as its owner has it on record.
type Stored struct {
	Place
	SHA256 string   `json:"sha256"`
	Kind   Use      `json:"kind"` // original, fragment, copy or derived
	Of     refs.Ref `json:"of"`
	// Holds lists the sources, batches and runs of which the file has records or
	// is a copy. Derived content need not say it.
	Holds []refs.Ref `json:"holds"`
	// Script marks what the researcher wrote. It is never erased.
	Script bool `json:"script"`
}

type Reliance struct {
	As string   `json:"as"` // mainline, adopted, decision or manuscript
	By refs.Ref `json:"by"`
}

// What becomes of a file. Only an erasable one can be chosen, and none is chosen
// beforehand.
const (
	Erasable    = "erasable"
	Shared      = "shared"
	Mixed       = "mixed"
	Retained    = "retained"
	SameContent = "same_content"
	Unsure      = "unknown"
)

// Holder is an object that needs a file, with every end that lies on it.
type Holder struct {
	Ref  refs.Ref `json:"ref"`
	Ends []End    `json:"ends"`
}

type Item struct {
	ID string `json:"id"`
	Stored
	Bytes   int64    `json:"bytes"`
	Verdict string   `json:"verdict"`
	Reason  string   `json:"reason"`
	Holders []Holder `json:"referrers"`
	// KeptBy lists the ends that ask to keep it.
	KeptBy []End `json:"kept_by"`
}

// Loss tells what the researcher gives up with a run.
type Loss struct {
	Run refs.Ref `json:"run"`
	// Others are the inputs that were not withdrawn.
	Others []Input    `json:"other_inputs"`
	Cited  []Reliance `json:"cited"`
}

type Plan struct {
	Study refs.Study `json:"study"`
	Seq   int        `json:"seq"`
	// Basis is the end that the plan carries out. What it says about keeping
	// counts, even if the license before said something else.
	Basis    End      `json:"basis"`
	Items    []Item   `json:"items"`
	Affected []Loss   `json:"runs"`
	Outside  []string `json:"outside"` // cannot be called back
	Missing  []string `json:"missing"` // sources that did not answer
	SHA256   string   `json:"plan_sha256"`
	// InFlight must be empty before anything is erased. It changes all the time
	// and is not part of the digest.
	InFlight []Flight `json:"in_flight"`
}

func itemID(p Place) string { return "f-" + fs.Hash([]byte(p.Root + "/" + p.Path))[:24] }

// own are the records of this package, which no source can offer for erasure.
func own(p Place) bool {
	top, _, _ := strings.Cut(p.Path, "/")
	return p.Root == inWork && slices.Contains([]string{"access", endDir, "erasures", "leases"}, top) || path.Base(p.Path) == Marker
}

// PlanLocked lists what is stored of a withdrawn material and what may be erased
// of it. It takes the locks of Hold.
func (s *Store) PlanLocked(study refs.Study, seq int) (*Plan, error) {
	if s.Hold == nil || s.Origins == nil || s.Runs == nil {
		return nil, ErrUnwired
	}
	var out *Plan
	e := s.Hold(func() (e error) { out, e = s.plan(study, seq); return e })
	return out, e
}

func (s *Store) plan(study refs.Study, seq int) (*Plan, error) {
	books, e := s.all()
	if e != nil {
		return nil, e
	}
	var ends []End
	for _, b := range books {
		if e = s.note(b); e != nil {
			return nil, e
		}
		ends = append(ends, b.ends()...)
	}
	i := slices.IndexFunc(ends, func(x End) bool { return x.Study == study && x.Seq == seq && seq > 0 })
	if i < 0 {
		return nil, refs.ErrNotFound
	}
	// First what a dead holder left is put aside, where the files are looked for.
	flights, e := s.inFlight()
	if e != nil {
		return nil, e
	}
	p := &planner{s: s, reach: map[mark][]End{}}
	for _, name := range Needed {
		if s.Sources[name] == nil {
			p.fail(name)
		}
	}
	for _, x := range ends {
		p.spread(x, x.Seq == seq && x.Study == study)
	}
	out := &Plan{Study: study, Seq: seq, Basis: ends[i], Items: []Item{}, Affected: []Loss{}, Outside: []string{}, Missing: []string{}}
	if e = p.files(out); e != nil {
		return nil, e
	}
	for _, r := range p.scope {
		if r.Kind == kindRun {
			x, e := p.loss(r)
			if e != nil {
				return nil, e
			}
			out.Affected = append(out.Affected, x)
		}
	}
	slices.Sort(out.Outside)
	out.Outside = slices.Compact(out.Outside)
	out.Missing = append(out.Missing, p.missing...)
	// A source can fail after some files were judged.
	if len(p.missing) > 0 {
		slices.Sort(out.Missing)
		for i := range out.Items {
			out.Items[i].Verdict, out.Items[i].Reason = Unsure, "这些来源没有接入或无法读取："+strings.Join(out.Missing, "、")
		}
	}
	if out.SHA256, e = refs.Digest(out); e != nil {
		return nil, e
	}
	out.InFlight = flights
	return out, nil
}

// inFlight lists the jobs that read something withdrawn, and every lease: they
// are short, and what they still publish could belong to anything.
func (s *Store) inFlight() ([]Flight, error) {
	out, e := s.SweepLocked()
	if e != nil {
		return nil, e
	}
	if s.Jobs == nil {
		return nil, ErrUnwired
	}
	jobs, e := s.Jobs.InFlight()
	if e != nil {
		return nil, unknown("在途工作", e)
	}
	for _, j := range jobs {
		concerned := len(j.Targets) == 0
		for _, t := range j.Targets {
			// What cannot be told counts as concerned.
			ends, e := s.against(j.Study, t)
			concerned = concerned || e != nil || len(ends) > 0
		}
		if concerned {
			out = append(out, j)
		}
	}
	return out, nil
}

type planner struct {
	s       *Store
	reach   map[mark][]End // which ends lie on an object
	scope   []refs.Ref     // what the plan is about, the subject first
	missing []string
}

func (p *planner) fail(name string) {
	if !slices.Contains(p.missing, name) {
		p.missing = append(p.missing, name)
	}
}

// ask goes through the sources in a fixed order. One that fails makes everything
// unsure, and the others still show what they have.
func (p *planner) ask(fn func(Source) error) {
	for _, name := range Needed {
		if x := p.s.Sources[name]; x != nil && fn(x) != nil {
			p.fail(name)
		}
	}
}

// at names an object. Versions of what has a permission of its own are one, and
// those of anything else are not.
func at(r refs.Ref) mark {
	m := markOf(r)
	if !slices.Contains([]string{kindSource, kindBatch, kindRun, kindFile}, r.Kind) {
		m.id = fmt.Sprintf("%s@%d", r.ID, r.Version)
	}
	return m
}

// spread follows one end to everything that rests on its subject.
func (p *planner) spread(end End, mine bool) {
	todo, seen := []refs.Ref{end.ref()}, map[mark]bool{at(end.ref()): true}
	for len(todo) > 0 {
		r := todo[0]
		todo = todo[1:]
		p.reach[at(r)] = append(p.reach[at(r)], end)
		if mine {
			p.scope = append(p.scope, r)
		}
		p.ask(func(x Source) error {
			list, e := x.Uses(r)
			for _, d := range list {
				if !seen[at(d.Ref)] {
					seen[at(d.Ref)] = true
					todo = append(todo, d.Ref)
				}
			}
			return e
		})
	}
}

// claim is all that the sources say about one file.
type claim struct {
	Stored
	of   []refs.Ref
	only string // why it cannot be judged, or is known by its content only
}

// gather puts together what several sources say about the same file. If they do
// not agree, nobody can tell what it is.
func gather(list []Stored) []claim {
	var out []claim
	for _, f := range list {
		i := slices.IndexFunc(out, func(c claim) bool { return c.Place == f.Place })
		if i < 0 {
			f.Holds = slices.Clone(f.Holds)
			out = append(out, claim{Stored: f, of: []refs.Ref{f.Of}})
			continue
		}
		c := &out[i]
		if c.SHA256 != f.SHA256 || c.Kind != f.Kind {
			c.only = Unsure
		}
		c.Script = c.Script || f.Script
		c.of = append(c.of, f.Of)
		c.Holds = append(c.Holds, f.Holds...)
	}
	return out
}

// files gathers and judges every file of the scope, and then those that have the
// content of an original without any record that connects them.
func (p *planner) files(out *Plan) error {
	var found, twins []Stored
	for _, r := range p.scope {
		p.ask(func(x Source) error {
			list, e := x.Files(r)
			found = append(found, list...)
			away, err := x.Outside(r)
			out.Outside = append(out.Outside, away...)
			return errors.Join(e, err)
		})
	}
	aside, e := p.aside()
	if e != nil {
		return e
	}
	found = append(found, aside...)
	var shas []string
	if out.Basis.Subject.Kind == kindFile {
		shas = append(shas, out.Basis.Subject.SHA256)
	}
	for _, f := range found {
		if f.Kind == Original && f.SHA256 != empty {
			shas = append(shas, f.SHA256)
		}
	}
	if len(shas) > 0 {
		p.ask(func(x Source) error {
			list, e := x.Same(shas)
			twins = append(twins, list...)
			return e
		})
	}
	seen := map[Place]bool{}
	add := func(c claim) error {
		x, listed, e := p.item(c)
		if e == nil && listed && !seen[c.Place] {
			seen[c.Place] = true
			out.Items = append(out.Items, x)
		}
		return e
	}
	for _, c := range gather(found) {
		// A copy of which nobody knows the origin is known by its content only.
		if c.only == "" && c.Kind != Derived && len(c.Holds) == 0 && slices.Contains(shas, c.SHA256) {
			c.only = SameContent
		}
		if e = add(c); e != nil {
			return e
		}
	}
	for _, c := range gather(twins) {
		c.only = SameContent
		if e = add(c); e != nil {
			return e
		}
	}
	slices.SortFunc(out.Items, func(a, b Item) int {
		return strings.Compare(a.Root+"/"+a.Path, b.Root+"/"+b.Path)
	})
	return nil
}

// item judges one file. It is not listed if nothing in it was withdrawn, or if it
// was erased before.
func (p *planner) item(c claim) (Item, bool, error) {
	x := Item{ID: itemID(c.Place), Stored: c.Stored, Holders: []Holder{}, KeptBy: []End{}}
	if !slices.Contains([]Use{Original, Fragment, Derived, Copy}, c.Kind) || !digest(c.SHA256) || own(c.Place) {
		return x, true, refs.ErrDamaged
	}
	mine := func(r refs.Ref) bool {
		return slices.ContainsFunc(p.scope, func(in refs.Ref) bool { return at(in) == at(r) })
	}
	if c.only == "" && len(c.Holds) > 0 && !slices.ContainsFunc(c.Holds, mine) {
		return x, false, nil
	}
	state, size, e := p.s.examine(c.Place, c.SHA256)
	if e != nil {
		return x, false, unknown("待删文件", e)
	}
	if state == gone && p.s.wasErased(c.Place) {
		return x, false, nil
	}
	x.Bytes = size
	hold := func(list []refs.Ref) {
		for _, r := range list {
			if !slices.ContainsFunc(x.Holders, func(h Holder) bool { return h.Ref == r }) {
				x.Holders = append(x.Holders, Holder{r, append([]End{}, p.reach[at(r)]...)})
			}
		}
	}
	hold(c.of)
	p.ask(func(src Source) error {
		list, e := src.Holders(c.Place)
		hold(list)
		return e
	})
	x.Verdict, x.Reason = p.verdict(&x, state, c.only)
	return x, true, nil
}

func (p *planner) verdict(x *Item, state, only string) (string, string) {
	switch {
	case only == Unsure:
		return Unsure, "来源之间的记录不一致"
	case only != "":
		return SameContent, "内容相同，但没有记录说明它来自所撤的材料"
	case x.Script:
		return Retained, "研究者的脚本"
	case state != same:
		return Unsure, "文件与记录不符或已不在"
	case x.Kind != Derived && len(x.Holds) == 0:
		return Unsure, "没有记录说明其中内容的来源"
	}
	for _, h := range x.Holders {
		if len(h.Ends) == 0 {
			return Shared, "另有许可仍有效的引用者"
		}
		for _, e := range h.Ends {
			keep := e.Keep.Original
			if x.Kind == Derived {
				keep = e.Keep.Derived
			}
			if keep && !slices.ContainsFunc(x.KeptBy, func(o End) bool { return o.Seq == e.Seq && o.Study == e.Study }) {
				x.KeptBy = append(x.KeptBy, e)
			}
		}
	}
	if len(x.KeptBy) > 0 {
		return Retained, "许可要求保留"
	}
	if x.Kind != Derived && slices.ContainsFunc(x.Holds, func(r refs.Ref) bool { return len(p.reach[at(r)]) == 0 }) {
		return Mixed, "同一文件还有未撤的记录"
	}
	return Erasable, ""
}

func (p *planner) loss(r refs.Ref) (Loss, error) {
	out := Loss{Run: r, Others: []Input{}, Cited: []Reliance{}}
	x, e := p.s.run(r.ID)
	if e != nil {
		return out, e
	}
	for _, in := range x.Inputs {
		if !slices.ContainsFunc(in.Of, func(r refs.Ref) bool { return len(p.reach[at(r)]) > 0 }) {
			out.Others = append(out.Others, in)
		}
	}
	p.ask(func(src Source) error {
		list, e := src.Cited(r)
		out.Cited = append(out.Cited, list...)
		return e
	})
	return out, nil
}

const kindLease = "lease"

// aside lists what was put aside of work that read something of the subject. It
// rests on everything that the work read.
func (p *planner) aside() ([]Stored, error) {
	s, out := p.s, []Stored{}
	list, e := names(s.Work, "quarantine")
	if e != nil {
		return nil, unknown("隔离区", e)
	}
	more, e := names(s.Runs, ".quarantine")
	if e != nil {
		return nil, unknown("隔离区", e)
	}
	for _, id := range sorted(append(list, more...)) {
		if !strings.HasPrefix(id, "lease-") {
			continue // the runs that were set apart for another reason
		}
		var x registration
		e = load(s.Work, quarantine(inWork, id)+"/lease.json", &x)
		if e == nil && !x.whole(s, id) {
			e = refs.ErrDamaged
		}
		if e != nil {
			return nil, unknown("隔离区", e)
		}
		ends, e := x.ends(s)
		if e != nil {
			return nil, e
		}
		if !slices.ContainsFunc(ends, func(e End) bool { return at(e.ref()) == at(p.scope[0]) }) {
			continue
		}
		holder := refs.Ref{Study: p.scope[0].Study, Kind: kindLease, ID: id}
		p.reach[at(holder)] = ends
		for _, root := range []string{inWork, inRuns} {
			files, e := s.under(root, quarantine(root, id))
			if e != nil {
				return nil, unknown("隔离区", e)
			}
			for _, f := range files {
				f.Of, f.Holds = holder, []refs.Ref{p.scope[0]}
				out = append(out, f)
			}
		}
	}
	return out, nil
}

// ends lists the ends on everything that the work read.
func (x registration) ends(s *Store) ([]End, error) {
	w, e := s.walk(x.Study)
	if e == nil && x.Run != nil {
		e = w.run(*x.Run, "", nil)
	}
	if e != nil {
		return nil, e
	}
	out := w.found
	for _, n := range x.Needs {
		list, e := s.against(x.Study, n.Target)
		if e != nil {
			return nil, e
		}
		out = append(out, list...)
	}
	return out, nil
}

// under lists the regular files of a folder with the content that they have now.
func (s *Store) under(root, dir string) ([]Stored, error) {
	r, e := s.root(Place{root, dir})
	if e != nil {
		return nil, e
	}
	if _, e = lstat(r, dir); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	var out []Stored
	e = iofs.WalkDir(r.FS(), dir, func(name string, d iofs.DirEntry, e error) error {
		if e != nil || d.IsDir() || name == dir+"/lease.json" {
			return e
		}
		if !d.Type().IsRegular() {
			return refs.ErrDamaged
		}
		f, e := r.Open(name)
		if e != nil {
			return e
		}
		defer f.Close()
		sha, _, e := sum(f)
		out = append(out, Stored{Place: Place{root, name}, SHA256: sha, Kind: Copy})
		return e
	})
	return out, e
}
