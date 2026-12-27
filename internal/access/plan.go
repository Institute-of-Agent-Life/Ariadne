package access

import (
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Needed names every source that can hold or refer to a copy. As long as one of
// them is missing, nobody can tell that a file is not needed any more. The
// journal keeps a second copy of every object in its intents.
var Needed = []string{
	"journal", "library", "rawdata", "coding", "causal", "design", "simulate", "suggest", "reasoning",
	"runs", "branch", "contrast", "trial", "decision", "inventory", "explain", "manuscript",
	"jobs", "egress", "assist", "agent", "ideas", "discussions", "policy", "bundle",
	"selection", "requests", "notes", "session",
	"verify", "ruleset", "measure", "layout", "night", "search-egress", "library-uploads", "core-requests",
}

// Source is one package that keeps files or refers to those of others. It is
// asked with the locks that Hold takes, and takes none itself. An erased run is
// not damaged for it, see Erased. It gives every path as it is spelled on disk,
// and is asked with that spelling.
type Source interface {
	// Uses lists what rests directly on an object, in any study: the dataset of a
	// batch, the run on a dataset, what was derived from a run, an excerpt of it.
	// A reference to a source, a batch or a run means all versions of it.
	Uses(of refs.Ref) ([]Dependent, error)
	// Files lists the files that hold content of an object, as it is on record.
	Files(of refs.Ref) ([]Stored, error)
	// Holders lists the objects that need a file, also those that have nothing to do
	// with what was withdrawn. No other answer tells of them, and a file goes if none
	// is left whose permission still runs.
	Holders(of Place) ([]refs.Ref, error)
	// Same lists the files with one of these digests, each with all that Files would
	// say of it. It does not tell who else needs them.
	Same(sha256 []string) ([]Stored, error)
	// Cited tells what else would lose its ground with a run: the mainline, an
	// adoption, a decision, a manuscript.
	Cited(run refs.Ref) ([]Reliance, error)
	// Outside describes the copies that have left this computer.
	Outside(of refs.Ref) ([]string, error)
	// Untraced lists the files of a study with text that somebody typed. Such a text
	// has no reference, so nobody can tell whether it quotes anything. Something that
	// no record gives a study is asked about without an id, and then the files of all
	// studies count.
	Untraced(study refs.Study) ([]Place, error)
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
	// Via tells how it rests on the subject, step by step, for each object of the
	// plan that it is stored for. It is one of the shortest ways and there can be
	// others, which change nothing: all that needs the file is in Holders.
	Via [][]refs.Ref `json:"via"`
	// Ends are all that lie on its content, whoever needs it.
	Ends    []End    `json:"ends"`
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
	// Others are the inputs that were not withdrawn. Scripts stay anyway.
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
	// Untraced lists the free text of the study by its source. It is not erased, and
	// keeps no other file from it, so the digest leaves it out. A file that also has
	// something of the plan is an item, and cannot be chosen.
	Untraced map[string][]Place `json:"untraced"`
	// InFlight must be empty before anything is erased. It changes all the time
	// and is not part of the digest.
	InFlight []Flight `json:"in_flight"`
}

func itemID(p Place) string { return "f-" + fs.Hash([]byte(p.Root + "/" + p.Path))[:24] }

// own are the records of this package, which no source can offer for erasure. The
// disk may not tell letter case apart.
func own(p Place) bool {
	top, _, _ := strings.Cut(p.Path, "/")
	mine := slices.ContainsFunc([]string{"access", endDir, "erasures", "leases"}, func(dir string) bool { return strings.EqualFold(dir, top) })
	return p.Root == inWork && mine || strings.EqualFold(path.Base(p.Path), Marker) || registers(p)
}

// registers says whether a file is what tells where the content beside it, which was
// put aside, came from.
func registers(p Place) bool {
	dir, name := path.Split(strings.ToLower(p.Path))
	above, id := path.Split(path.Clean(dir))
	return above == quarantine(p.Root, "") && strings.HasPrefix(id, "lease-") && (name == "lease.json" || name == ".tmp-lease.json")
}

// PlanLocked lists what is stored of a withdrawn material and what may be erased
// of it. It takes the locks of Hold.
func (s *Store) PlanLocked(study refs.Study, seq int) (*Plan, error) {
	if e := s.wired(s.Runs != nil, s.Origins != nil, s.Hold != nil, s.Jobs != nil); e != nil {
		return nil, e
	}
	var out *Plan
	e := s.Hold(func() (e error) { out, _, e = s.plan(study, seq); return e })
	return out, e
}

func (s *Store) plan(study refs.Study, seq int) (*Plan, *planner, error) {
	past, e := s.history()
	if e != nil {
		return nil, nil, e
	}
	books, e := s.all()
	if e != nil {
		return nil, nil, e
	}
	var ends []End
	i := -1
	for _, b := range books {
		if e = s.note(b); e != nil {
			return nil, nil, e
		}
		if b.study == study {
			if i = b.basis(seq); i >= 0 {
				i += len(ends)
			}
		}
		ends = append(ends, b.ends()...)
	}
	if i < 0 {
		return nil, nil, refs.ErrNotFound
	}
	// First what a dead holder left is put aside, where the files are looked for.
	flights, e := s.inFlight()
	if e != nil {
		return nil, nil, e
	}
	p := &planner{s: s, round: s.Round(), reach: map[mark][]End{}, from: map[mark]refs.Ref{}, erased: past.erased, typed: map[refs.Study]map[string][]Place{}}
	for _, name := range Needed {
		if s.Sources[name] == nil {
			p.fail(name)
		}
	}
	for _, x := range ends {
		p.spread(x, x.is(ends[i]))
		if x.Subject.Kind == kindFile {
			p.content = append(p.content, x)
		}
	}
	untraced := map[string][]Place{}
	for _, r := range p.scope {
		if _, twice := p.typed[r.Study]; !twice {
			for name, list := range p.texts(r.Study) {
				untraced[name] = append(untraced[name], list...)
			}
		}
	}
	out := &Plan{Study: study, Seq: seq, Basis: ends[i], Items: []Item{}, Affected: []Loss{}, Outside: []string{}, Missing: []string{}}
	if e = p.files(out); e != nil {
		return nil, nil, e
	}
	for _, r := range p.scope {
		if r.Kind == kindRun {
			x, e := p.loss(r)
			if e != nil {
				return nil, nil, e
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
		return nil, nil, e
	}
	out.InFlight, out.Untraced, p.items, p.affected = flights, untraced, out.Items, out.Affected
	return out, p, nil
}

// basis finds the end that a line stands for. A date that has passed counts under a
// later withdrawal of the same subject, which says what may stay.
func (b *book) basis(seq int) int {
	ends := b.ends()
	i := slices.IndexFunc(ends, func(x End) bool { return x.Seq == seq && seq > 0 })
	if lifted, e := b.lifted(seq); i >= 0 || lifted || e != nil || b.lines[seq-1].Type != expired {
		return i
	}
	about := markOf(b.lines[b.lines[seq-1].License-1].Subject.ref(b.study))
	return slices.IndexFunc(ends, func(x End) bool { return markOf(x.ref()) == about })
}

// inFlight lists the jobs that read something withdrawn, and every lease: they
// are short, and what they still publish could belong to anything.
func (s *Store) inFlight() ([]Flight, error) {
	out, e := s.SweepLocked()
	if e != nil {
		return nil, e
	}
	jobs, e := s.Jobs.InFlight()
	if e != nil {
		return nil, unknown("在途工作", e)
	}
	o := s.Round()
	for _, j := range jobs {
		concerned := len(j.Targets) == 0
		for _, t := range j.Targets {
			// What cannot be told counts as concerned.
			ends, e := o.against(j.Study, t)
			concerned = concerned || e != nil || len(ends) > 0
		}
		if concerned {
			out = append(out, j)
		}
	}
	return out, nil
}

type planner struct {
	s        *Store
	round    *Round
	reach    map[mark][]End    // which ends lie on an object
	content  []End             // those of a content, wherever it is stored
	scope    []refs.Ref        // what the plan is about, the subject first
	from     map[mark]refs.Ref // the step before, for each but the subject
	erased   map[Place]bool
	items    []Item
	affected []Loss
	missing  []string
	typed    map[refs.Study]map[string][]Place // the files with free text, by their source
}

func (p *planner) fail(name string) {
	if !slices.Contains(p.missing, name) {
		p.missing = append(p.missing, name)
	}
}

// ask goes through the sources in a fixed order. One that fails or is not there makes
// everything unsure, and the others still show what they have.
func (p *planner) ask(fn func(Source) error) {
	for _, name := range Needed {
		if x := p.s.Sources[name]; x == nil || fn(x) != nil {
			p.fail(name)
		}
	}
}

// texts lists the files of a study with free text.
func (p *planner) texts(study refs.Study) map[string][]Place {
	if out, ok := p.typed[study]; ok {
		return out
	}
	out := map[string][]Place{}
	for _, name := range Needed {
		x := p.s.Sources[name]
		if x == nil {
			p.fail(name)
			continue
		}
		list, e := x.Untraced(study)
		if e != nil {
			p.fail(name)
		}
		if len(list) > 0 {
			out[name] = list
		}
	}
	p.typed[study] = out
	return out
}

// written says whether somebody typed text into a file, in any study that has to do
// with it. Such a text keeps the file that it is in, and only that.
func (p *planner) written(x *Item) bool {
	about := append(slices.Clone(p.scope), x.Holds...)
	for _, h := range x.Holders {
		about = append(about, h.Ref)
	}
	found := false
	for _, r := range about { // all of them, so that each that cannot answer is known
		for _, list := range p.texts(r.Study) {
			// The disk may not tell letter case apart.
			found = found || slices.ContainsFunc(list, func(f Place) bool { return f.Root == x.Root && strings.EqualFold(f.Path, x.Path) })
		}
	}
	return found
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
					if mine {
						p.from[at(d.Ref)] = r
					}
					todo = append(todo, d.Ref)
				}
			}
			return e
		})
	}
}

// via lists the steps from the subject to an object, or nothing if it does not
// rest on the subject.
func (p *planner) via(r refs.Ref) []refs.Ref {
	out := []refs.Ref{r}
	for at(r) != at(p.scope[0]) {
		before, ok := p.from[at(r)]
		if !ok {
			return nil
		}
		r = before
		out = append(out, r)
	}
	slices.Reverse(out)
	return out
}

// claim is all that the sources say about one file.
type claim struct {
	Stored
	of   []refs.Ref
	tied bool   // it is on record for something of the plan
	only string // why it cannot be judged, or is known by its content only
}

// gather puts together what several sources say about the same file, whichever way
// they were asked. If they do not agree, nobody can tell what it is.
func gather(found, twins []Stored) []claim {
	var out []claim
	for n, f := range slices.Concat(found, twins) {
		i := slices.IndexFunc(out, func(c claim) bool { return c.Place == f.Place })
		if i < 0 {
			f.Holds = slices.Clone(f.Holds)
			out = append(out, claim{Stored: f, of: []refs.Ref{f.Of}, tied: n < len(found)})
			continue
		}
		c := &out[i]
		if c.SHA256 != f.SHA256 || c.Kind != f.Kind {
			c.only = Unsure
		}
		c.Script = c.Script || f.Script
		c.of = append(c.of, f.Of)
		for _, r := range f.Holds {
			if !slices.Contains(c.Holds, r) {
				c.Holds = append(c.Holds, r)
			}
		}
	}
	return out
}

// apart finds names that lead to one file, as on a disk that does not tell letter
// case apart. What the sources say of either is not all that there is to say.
func (s *Store) apart(list []claim) []claim {
	type file struct {
		dev int32
		ino uint64
	}
	seen := map[file]int{}
	for i, c := range list {
		r, e := s.root(c.Place)
		if e != nil {
			continue // it is refused later, as is what cannot be read
		}
		at, e := lstat(r, c.Path)
		if e != nil {
			continue
		}
		x := at.Sys().(*syscall.Stat_t)
		if j, twice := seen[file{x.Dev, x.Ino}]; twice {
			list[i].only, list[j].only = Unsure, Unsure
		}
		seen[file{x.Dev, x.Ino}] = i
	}
	return list
}

// files gathers and judges every file of the scope, and those that have the content
// of an original without any record that connects them.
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
	for _, c := range p.s.apart(gather(found, twins)) {
		// A copy of which nobody knows the origin is known by its content only.
		bare := c.Kind != Derived && len(c.Holds) == 0 && slices.Contains(shas, c.SHA256)
		if c.only == "" && !c.Script && (bare || !c.tied) {
			c.only = SameContent
		}
		x, listed, e := p.item(c)
		if e != nil {
			return e
		}
		if listed {
			out.Items = append(out.Items, x)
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
	x := Item{ID: itemID(c.Place), Stored: c.Stored, Via: [][]refs.Ref{}, Ends: p.ends(c), Holders: []Holder{}, KeptBy: []End{}}
	if !slices.Contains([]Use{Original, Fragment, Derived, Copy}, c.Kind) || !digest(c.SHA256) || own(c.Place) {
		return x, true, refs.ErrDamaged
	}
	mine := func(r refs.Ref) bool {
		return slices.ContainsFunc(p.scope, func(in refs.Ref) bool { return at(in) == at(r) })
	}
	itself := p.scope[0].Kind == kindFile && p.scope[0].SHA256 == c.SHA256
	if c.only == "" && !c.Script && !itself && len(c.Holds) > 0 && !slices.ContainsFunc(c.Holds, mine) {
		return x, false, nil
	}
	state, size, e := p.s.examine(c.Place, c.SHA256)
	if e != nil {
		return x, false, unknown("待删文件", e)
	}
	if state == gone && p.erased[c.Place] {
		return x, false, nil
	}
	x.Bytes = size
	for _, r := range c.of {
		if steps := p.via(r); steps != nil && !slices.ContainsFunc(x.Via, func(v []refs.Ref) bool { return slices.Equal(v, steps) }) {
			x.Via = append(x.Via, steps)
		}
	}
	p.hold(&x, c.of...)
	p.holders(&x)
	x.Verdict, x.Reason = p.verdict(&x, state, c.only)
	return x, true, nil
}

// ends lists what lies on the content of a file: on whatever it has records of, and
// on the content itself, in any study.
func (p *planner) ends(c claim) []End {
	out := []End{}
	add := func(list []End) {
		for _, x := range list {
			if !slices.ContainsFunc(out, x.is) {
				out = append(out, x)
			}
		}
	}
	for _, r := range c.Holds {
		add(p.reach[at(r)])
	}
	for _, x := range p.content {
		if x.of(c.SHA256) {
			add([]End{x})
		}
	}
	return out
}

func (p *planner) hold(x *Item, list ...refs.Ref) {
	for _, r := range list {
		if !slices.ContainsFunc(x.Holders, func(h Holder) bool { return h.Ref == r }) {
			x.Holders = append(x.Holders, Holder{r, append([]End{}, p.reach[at(r)]...)})
		}
	}
}

// holders asks who needs a file.
func (p *planner) holders(x *Item) {
	p.ask(func(src Source) error {
		list, e := src.Holders(x.Place)
		p.hold(x, list...)
		return e
	})
}

// allows asks again who needs a file, and what was typed, right before it is erased.
func (p *planner) allows(at Place) (bool, error) {
	i := slices.IndexFunc(p.items, func(x Item) bool { return x.Place == at })
	if i < 0 || p.items[i].Verdict != Erasable {
		return false, nil
	}
	x := p.items[i]
	x.Holders, x.KeptBy = slices.Clone(x.Holders), []End{}
	p.holders(&x)
	p.typed = map[refs.Study]map[string][]Place{}
	if p.written(&x); len(p.missing) > 0 {
		return false, unknown(strings.Join(p.missing, "、"), ErrUnwired)
	}
	verdict, _ := p.verdict(&x, same, "")
	return verdict == Erasable, nil
}

func (p *planner) verdict(x *Item, state, only string) (string, string) {
	switch {
	case only == Unsure:
		return Unsure, "来源之间的记录不一致，或同一文件有两种写法"
	case only != "":
		return SameContent, "内容相同，但没有记录说明它来自所撤的材料"
	case x.Script:
		return Retained, "研究者的脚本"
	case state != same:
		return Unsure, "文件与记录不符或已不在"
	case x.Kind != Derived && len(x.Holds) == 0:
		return Unsure, "没有记录说明其中内容的来源"
	}
	ends := slices.Clone(x.Ends)
	for _, h := range x.Holders {
		if len(h.Ends) == 0 {
			return Shared, "另有许可仍有效的引用者"
		}
		ends = append(ends, h.Ends...)
	}
	for _, e := range ends {
		keep := e.Keep.Original
		if x.Kind == Derived {
			keep = e.Keep.Derived
		}
		if keep && !slices.ContainsFunc(x.KeptBy, e.is) {
			x.KeptBy = append(x.KeptBy, e)
		}
	}
	if len(x.KeptBy) > 0 {
		return Retained, "许可要求保留"
	}
	if x.Kind != Derived && slices.ContainsFunc(x.Holds, func(r refs.Ref) bool { return len(p.reach[at(r)]) == 0 }) {
		return Mixed, "同一文件还有未撤的记录"
	}
	if p.written(x) {
		return Mixed, "同一文件里有手写的文字"
	}
	return Erasable, ""
}

func (p *planner) loss(r refs.Ref) (Loss, error) {
	out := Loss{Run: r, Others: []Input{}, Cited: []Reliance{}}
	x, e := p.round.run(r.ID)
	if e != nil {
		return out, e
	}
	for _, in := range x.Inputs {
		if !in.Script && !slices.ContainsFunc(in.Of, func(r refs.Ref) bool { return len(p.reach[at(r)]) > 0 }) {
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
		if x.Run != nil {
			made, e := p.round.trace(*x.Run)
			if e != nil {
				return nil, e
			}
			x.Run = &made
		}
		ends, e := x.ends(s)
		if e != nil {
			return nil, e
		}
		if !slices.ContainsFunc(ends, func(e End) bool { return at(e.ref()) == at(p.scope[0]) }) {
			continue
		}
		holder := refs.Ref{Study: p.scope[0].Study, Kind: kindLease, ID: id}
		p.reach[at(holder)], p.from[at(holder)] = ends, p.scope[0]
		known, e := x.files(s)
		if e != nil {
			return nil, e
		}
		read, e := x.read(s)
		if e != nil {
			return nil, e
		}
		if !slices.ContainsFunc(read, func(r refs.Ref) bool { return at(r) == at(p.scope[0]) }) {
			read = append(read, p.scope[0])
		}
		for i, t := range x.Temps {
			files, e := s.under(t.Root, path.Join(quarantine(t.Root, id), strconv.Itoa(i)), nil)
			if e != nil {
				return nil, unknown("隔离区", e)
			}
			for _, f := range files {
				in, ok := known[f.SHA256]
				f.Of, f.Kind, f.Holds, f.Script = holder, Use(t.Holds), read, in.Script
				if t.Holds == kindRun {
					f.Kind = Derived
					if ok {
						f.Kind, f.Holds = Copy, in.Of
					}
				}
				out = append(out, f)
			}
		}
		if e = s.accounted(id, x.Temps); e != nil {
			return nil, unknown("隔离区", e)
		}
	}
	return out, nil
}

// read lists what the work can have copied from. A file with something of it that
// is still permitted is mixed.
func (x registration) read(s *Store) ([]refs.Ref, error) {
	var out []refs.Ref
	add := func(of []refs.Ref) {
		bare := !slices.ContainsFunc(of, func(r refs.Ref) bool { return r.Kind != kindFile })
		for _, r := range of {
			if (bare || r.Kind != kindFile) && !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	for _, n := range x.Needs {
		if n.Target.Run != "" {
			study, e := s.Study(n.Target.Run)
			if e != nil {
				return nil, e
			}
			r := refs.Ref{Kind: kindRun, ID: n.Target.Run}
			if study != nil {
				r.Study = *study
			}
			add([]refs.Ref{r})
			continue
		}
		under, e := s.Origins.Under(n.Target)
		if e != nil {
			return nil, unknown("来源", e)
		}
		if n.Target.Source != nil {
			under = append(slices.Clone(under), *n.Target.Source)
		}
		add(under)
	}
	if x.Run != nil {
		for _, in := range x.Run.Inputs {
			if len(in.Of) == 0 && !in.Script {
				add([]refs.Ref{{Kind: kindFile, SHA256: in.SHA256}})
			}
			add(in.Of)
		}
	}
	return out, nil
}

// files has the inputs of the runs that the work read or made, and of those that they
// were derived from, by content. They tell the copies and the scripts in the folder of
// a run from what it made. If one of several inputs with the same content has no
// origin on record, the copy can be of that one, and then nobody knows where it is from.
func (x registration) files(s *Store) (map[string]Input, error) {
	var runs []Run
	add := func(r Run) error {
		chain, e := s.chain(r)
		runs = append(runs, chain...)
		return e
	}
	if x.Run != nil {
		if e := add(*x.Run); e != nil {
			return nil, e
		}
	}
	for _, n := range x.Needs {
		if n.Target.Run != "" {
			r, e := s.run(n.Target.Run)
			if e == nil {
				e = add(r)
			}
			if e != nil {
				return nil, e
			}
		}
	}
	out := map[string]Input{}
	for _, r := range runs {
		for _, in := range r.Inputs {
			old, twice := out[in.SHA256]
			from := slices.DeleteFunc(slices.Clone(in.Of), func(r refs.Ref) bool { return r.Kind == kindFile })
			if twice && len(old.Of) == 0 {
				from = nil
			}
			if len(from) > 0 {
				from = append(from, old.Of...)
			}
			out[in.SHA256] = Input{SHA256: in.SHA256, Of: from, Script: old.Script || in.Script}
		}
	}
	return out, nil
}

// accounted refuses what was put aside under no place of the registration.
func (s *Store) accounted(id string, temps []Temp) error {
	for root, r := range map[string]*os.Root{inWork: s.Work, inRuns: s.Runs} {
		list, e := names(r, quarantine(root, id))
		if e != nil {
			return e
		}
		for _, name := range list {
			i, e := strconv.Atoi(name)
			if known := e == nil && i >= 0 && i < len(temps) && temps[i].Root == root; !known && (root != inWork || name != "lease.json" && name != ".tmp-lease.json") {
				return refs.ErrDamaged
			}
		}
	}
	return nil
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

// under lists the regular files of a folder, but for some, with the content that
// they have now.
func (s *Store) under(root, dir string, but func(r *os.Root, name string) bool) ([]Stored, error) {
	r, e := s.root(Place{root, dir})
	if e != nil {
		return nil, e
	}
	if _, e = lstat(r, dir); errors.Is(e, os.ErrNotExist) {
		return nil, nil // the work never wrote there
	}
	var out []Stored
	e = iofs.WalkDir(r.FS(), dir, func(name string, d iofs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		if !d.Type().IsRegular() {
			return refs.ErrDamaged
		}
		if but != nil && but(r, name) {
			return nil
		}
		f, e := r.Open(name)
		if e != nil {
			return e
		}
		defer f.Close()
		sha, _, e := sum(f)
		out = append(out, Stored{Place: Place{root, name}, SHA256: sha})
		return e
	})
	return out, e
}
