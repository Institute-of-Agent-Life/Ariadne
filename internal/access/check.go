package access

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Target is what is about to be read or used: a dataset or one capture in it, a
// capture, a run or one of its files, or a source or a passage of it. A version
// of a text belongs to every capture that shows it, so it is no target. See
// CheckVersion.
type Target struct {
	Dataset *refs.Ref `json:"dataset,omitempty"`
	Item    *refs.Ref `json:"item,omitempty"`
	Capture *refs.Ref `json:"capture,omitempty"`
	Run     string    `json:"run,omitempty"`
	Path    string    `json:"path,omitempty"`
	Source  *refs.Ref `json:"source,omitempty"`
	Passage *refs.Ref `json:"passage,omitempty"`
}

func (t Target) check() error {
	is := func(r *refs.Ref, kind string) bool {
		return r == nil || r.Kind == kind && fs.ID(r.Study.ID) && r.ID != ""
	}
	n := 0
	for _, given := range []bool{t.Dataset != nil, t.Capture != nil, t.Run != "", t.Source != nil} {
		if given {
			n++
		}
	}
	switch {
	case n != 1, t.Item != nil && t.Dataset == nil, t.Path != "" && t.Run == "", t.Passage != nil && t.Source == nil,
		t.Run != "" && !fs.ID(t.Run),
		!is(t.Dataset, kindDataset), !is(t.Item, kindCapture), !is(t.Capture, kindCapture), !is(t.Source, kindSource), !is(t.Passage, "passage"):
		return fmt.Errorf("%w：target", refs.ErrInvalid)
	}
	return nil
}

// Origins tells what a thing was taken from. It is asked while locks of the
// workspace and of a study may be held, so it must take none.
type Origins interface {
	// Round answers the same by one look at whatever tells of many things. It serves
	// one Round of the store.
	Round() Origins
	// Under lists every source, batch, run and file that a dataset, a capture or a
	// passage was taken from, however many steps lie between. A file is named by
	// File. For one capture that is the file with its row and not the whole batch.
	Under(Target) ([]refs.Ref, error)
	// Run tells what a run says of itself.
	Run(id string) (Run, error)
	// Trace adds to a run that is not archived yet what its inputs were taken from, by
	// the same records and with the same refusals as Run. What the caller says of them
	// stays.
	Trace(Run) (Run, error)
	// Contents lists the digests of the files of a source or a batch, or of the
	// outputs of a run, also of those that are erased. A table that was made of a batch
	// is not among them: its own study does not have to be the one that uses it, so Run
	// and Trace follow it back to the batch.
	Contents(refs.Ref) ([]string, error)
	// Captures lists the captures that show a version of a text.
	Captures(version refs.Ref) ([]refs.Ref, error)
}

// Run is what an archived run, or one that is about to start, was made from.
type Run struct {
	ID     string `json:"run"`
	SHA256 string `json:"run_sha256"`
	// Study is what the lineage declaration says, and Measured what the
	// measurements among the inputs say. A run from before either has none.
	Study    *refs.Study  `json:"study"`
	Measured []refs.Study `json:"measured"`
	Base     string       `json:"base"` // of a derived run
	// Inputs and Outputs are all files of the archive but its own record.
	Inputs  []Input `json:"inputs"`
	Outputs []Input `json:"outputs"`
}

// Input is a file of a run. Of lists the sources, batches, runs and files that it
// is on record to have been taken from. An input that names no source, batch or run
// is known by its content only.
type Input struct {
	Path   string     `json:"path"`
	SHA256 string     `json:"sha256"`
	Of     []refs.Ref `json:"of"`
	// Script marks what the researcher wrote.
	Script bool `json:"script"`
}

func (s *Store) run(id string) (Run, error) { return s.Round().run(id) }

// read also knows a run whose record cannot be read because files of it were
// erased. That is so only if nothing else is wrong with it.
func (o *Round) read(id string) (Run, error) {
	x, e := o.origins().Run(id)
	if e == nil {
		if x.ID != id {
			return Run{}, unknown("运行来源", refs.ErrDamaged)
		}
		return x, nil
	}
	old, broken := o.s.Erased(id)
	if broken == nil && old.State == Gap {
		return old.Made, nil
	}
	if errors.Is(e, ErrStudy) {
		return Run{}, ErrStudy
	}
	return Run{}, unknown("运行来源", errors.Join(e, broken))
}

func (o *Round) run(id string) (Run, error) {
	x, ok := o.runs[id]
	if ok {
		return x, nil
	}
	x, e := o.read(id)
	if e == nil {
		o.runs[id] = x
	}
	return x, e
}

// chain is a run with every run that it was derived from.
func (s *Store) chain(x Run) ([]Run, error) { return s.Round().chain(x) }

func (o *Round) chain(x Run) ([]Run, error) {
	out := []Run{x}
	for x.Base != "" {
		if slices.ContainsFunc(out, func(r Run) bool { return r.ID == x.Base }) {
			return nil, unknown("运行来源", refs.ErrDamaged)
		}
		var e error
		if x, e = o.run(x.Base); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, nil
}

// studiesOf is the study of each run of a chain, as its own records name it or
// else those of its base. Where neither do it is nil: a derived run that names one
// says nothing about its base. All that name one have to agree, and so does the
// caller. What the caller says is no record.
func studiesOf(chain []Run, named *refs.Study) ([]*refs.Study, error) {
	out := make([]*refs.Study, len(chain))
	var of *refs.Study
	for i, x := range slices.Backward(chain) {
		list := x.Measured
		if x.Study != nil {
			list = append([]refs.Study{*x.Study}, list...)
		}
		for _, study := range list {
			if of == nil {
				of = &study
			} else if *of != study {
				return nil, ErrStudy
			}
		}
		out[i] = of
	}
	if of != nil && named != nil && *of != *named {
		return nil, ErrStudy
	}
	return out, nil
}

// Study is the study of an archived run, or nil if no record names one.
func (s *Store) Study(run string) (*refs.Study, error) {
	if e := s.wired(s.Origins != nil); e != nil {
		return nil, e
	}
	if !fs.ID(run) {
		return nil, refs.ErrInvalid
	}
	x, e := s.run(run)
	if e != nil {
		return nil, e
	}
	chain, e := s.chain(x)
	if e != nil {
		return nil, e
	}
	of, e := studiesOf(chain, nil)
	if e != nil {
		return nil, e
	}
	return of[0], nil
}

// Check refuses a use of something that rests on a material whose permission is
// over. Study is where it is used. It is nil only if no record can tell, because then
// a run that was used by another one is judged for its own study alone.
func (s *Store) Check(study *refs.Study, use Use, t Target) error {
	return s.Round().Check(study, use, t)
}

// Round answers many questions without reading everything again for each. Before each
// it looks whether the permissions that it has read are still those on disk and none
// has run out since. If not it forgets all, so that no withdrawal goes unnoticed.
//
// The permissions are those of the moment of each question. Where things came from and
// what is in them is as it was when the round first read it, as if the request had come
// a little earlier. So every request takes a round of its own, in one goroutine.
type Round struct {
	s    *Store
	busy bool // some permission was recorded, which stays so
	memory
}

// memory is what a round has read.
type memory struct {
	asked    Origins
	known    map[refs.Study]known
	runs     map[string]Run
	contents map[refs.Ref][]string
}

// known is what is over in a study, as long as its records are as they were and the
// next date has not come.
type known struct {
	ends []End
	at   stamp
	next time.Time // zero if there is none
}

func (s *Store) Round() *Round { return &Round{s: s, memory: nothing()} }

func nothing() memory {
	return memory{known: map[refs.Study]known{}, runs: map[string]Run{}, contents: map[refs.Ref][]string{}}
}

func (o *Round) idle() bool { return !o.busy }

func (o *Round) origins() Origins {
	if o.asked == nil {
		o.asked = o.s.Origins.Round()
	}
	return o.asked
}

// begin makes the round fit for one more question. A study of which the records cannot
// be read any more is refused when it is asked about, and stops no other.
//
// It does not write down the time that it sees, as reading the records does. That is
// there so that a date that has passed stays passed after the clock was set back. When
// one has passed the records are read again, and until then no answer hangs on it.
//
// The permissions of each study are read or compared after the question has begun, and
// not all of them at one moment. Whoever withdraws something while a question is under
// way finds the work in the list of what is in flight, as if it had been right after.
func (o *Round) begin() {
	if !o.busy && o.s.idle() {
		return
	}
	o.busy = true
	for study, x := range o.known {
		at, e := o.s.stamp(study)
		over, late := o.s.passed(study, x.next)
		if e != nil || late != nil || at != x.at || over {
			o.memory = nothing()
			return
		}
	}
}

// idle says that no permission was ever recorded here, in any study. Then nothing
// has to be asked about where a thing came from, and one that cannot tell is not
// refused for that. A folder that only registers work in progress counts as none.
// Anything else does not, whether it is known, left over or unreadable, and neither
// does something else by the name of such a folder.
func (s *Store) idle() bool {
	for _, dir := range []string{endDir, "erasures"} {
		if _, e := lstat(s.Work, dir); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	list, e := names(s.Work, "access")
	return e == nil && !slices.ContainsFunc(list, func(name string) bool {
		if path.Join("access", name) == identity {
			id, e := workspaceID(s.Work)
			return e != nil || id == ""
		}
		in, e := names(s.Work, path.Join("access", name))
		_, _, study := fs.ParseStudy(name)
		if e != nil || !study || slices.ContainsFunc(in, func(name string) bool { return name != "leases" }) {
			return true
		}
		_, e = names(s.Work, path.Join("access", name, "leases"))
		return e != nil
	})
}

// Check is that of the store.
func (o *Round) Check(study *refs.Study, use Use, t Target) error {
	if !slices.Contains(uses, use) {
		return fmt.Errorf("%w：use", refs.ErrInvalid)
	}
	w, e := o.follow(study, t)
	if e == nil {
		e = refusal(w.found, use)
	}
	if e != nil || use != Rerun {
		return e
	}
	return o.s.complete(w.runs)
}

// complete refuses to build on runs of which files were erased, also after the
// permission was given again.
func (s *Store) complete(runs []string) error {
	for _, id := range runs {
		old, e := s.Erased(id)
		if e != nil {
			return unknown("删除记录", e)
		}
		switch old.State {
		case Gap:
			return ErrErased
		case Damaged:
			return unknown("运行封存", refs.ErrDamaged)
		}
	}
	return nil
}

// trace makes the answer for a run the same before it is archived and after.
func (o *Round) trace(x Run) (Run, error) {
	x, e := o.origins().Trace(x.filled())
	if e == nil || errors.Is(e, ErrStudy) {
		return x, e
	}
	return x, unknown("运行来源", e)
}

// CheckRun is Check for a run that is not archived yet.
func (s *Store) CheckRun(study *refs.Study, use Use, x Run) error {
	return s.Round().CheckRun(study, use, x)
}

// CheckRun is that of the store.
func (o *Round) CheckRun(study *refs.Study, use Use, x Run) error {
	if !slices.Contains(uses, use) {
		return fmt.Errorf("%w：use", refs.ErrInvalid)
	}
	w, e := o.walk(study)
	if e == nil && !o.idle() {
		x, e = o.trace(x)
	}
	if e == nil {
		e = w.run(x, "", study)
	}
	if e == nil {
		e = refusal(w.found, use)
	}
	if e != nil || use != Rerun || o.idle() {
		return e
	}
	return o.s.complete(w.runs[1:])
}

// CheckVersion allows a version of a text as long as one capture that shows it
// may be used, and names that capture.
func (s *Store) CheckVersion(study *refs.Study, use Use, version refs.Ref) (refs.Ref, error) {
	return s.Round().CheckVersion(study, use, version)
}

// CheckVersion is that of the store.
func (o *Round) CheckVersion(study *refs.Study, use Use, version refs.Ref) (refs.Ref, error) {
	if e := o.s.wired(o.s.Origins != nil); e != nil {
		return refs.Ref{}, e
	}
	list, e := o.origins().Captures(version)
	if e != nil {
		return refs.Ref{}, unknown("采集记录", e)
	}
	e = unknown("采集记录", refs.ErrNotFound)
	for _, c := range list {
		if e = o.Check(study, use, Target{Capture: &c}); e == nil {
			return c, nil
		} else if !errors.Is(e, ErrRevoked) {
			break
		}
	}
	return refs.Ref{}, e
}

// against lists the ends that lie on whatever the target rests on.
func (s *Store) against(study *refs.Study, t Target) ([]End, error) {
	return s.Round().against(study, t)
}

func (o *Round) against(study *refs.Study, t Target) ([]End, error) {
	w, e := o.follow(study, t)
	if e != nil {
		return nil, e
	}
	return w.found, nil
}

func (o *Round) follow(study *refs.Study, t Target) (*walk, error) {
	w, e := o.walk(study)
	if e != nil {
		return nil, e
	}
	if e = t.check(); e != nil {
		return nil, e
	}
	if o.idle() {
		return w, nil
	}
	if t.Run != "" {
		x, e := o.run(t.Run)
		if e == nil {
			e = w.run(x, t.Path, study)
		}
		return w, e
	}
	under, e := o.origins().Under(t)
	if e != nil {
		return nil, unknown("来源", e)
	}
	if len(under) == 0 {
		return nil, unknown("来源", refs.ErrNotFound)
	}
	if t.Source != nil {
		under = append(under, *t.Source)
	}
	var where []refs.Study
	if study != nil {
		where = append(where, *study)
	}
	return w, w.origin(under, nil, where)
}

// walk follows a target down to what it was taken from.
type walk struct {
	*Round
	study *refs.Study
	seen  map[sight]bool
	found []End
	runs  []string // every one that it came to, in that order
}

// sight is something that was looked at for one study. For another one it can be over.
type sight struct {
	mark
	in refs.Study
}

func (s *Store) walk(study *refs.Study) (*walk, error) { return s.Round().walk(study) }

func (o *Round) walk(study *refs.Study) (*walk, error) {
	if e := o.s.wired(o.s.Runs != nil, o.s.Origins != nil); e != nil {
		return nil, e
	}
	if study != nil && !fs.ID(study.ID) {
		return nil, refs.ErrInvalid
	}
	o.begin()
	return &walk{Round: o, study: study, seen: map[sight]bool{}}, nil
}

// in lists what is over in some studies. Only their logs are read, so that one
// that is damaged stops nothing but its own study.
func (w *walk) in(list ...refs.Study) (out []End, _ error) {
	for _, study := range list {
		x, ok := w.known[study]
		if !ok {
			at, e := w.s.stamp(study) // before the log, so that a change meanwhile shows later
			if e != nil {
				return nil, unknown("许可记录", e)
			}
			b, e := w.s.open(study)
			if e != nil {
				return nil, e
			}
			x = known{b.ends(), at, b.next()}
			w.known[study] = x
		}
		out = append(out, x.ends...)
	}
	return out, nil
}

func (w *walk) hit(e End) {
	if !slices.ContainsFunc(w.found, e.is) {
		w.found = append(w.found, e)
	}
}

// origin goes through what something is on record to have been taken from. Where
// that is a source, a batch or a run, those tell whether it is withdrawn, also if
// a batch that is has a file with the same content. Files alone do not tell where
// they came from, so their content is compared, and that of what was made from them
// (shas). It counts in the studies where it is used and in those of the files.
func (w *walk) origin(of []refs.Ref, shas []string, used []refs.Study) error {
	bare, where := true, slices.Clone(used)
	for _, r := range of {
		if e := w.ref(r, used); e != nil {
			return e
		}
		bare = bare && r.Kind == kindFile
		shas, where = append(shas, r.SHA256), append(where, r.Study)
	}
	if !bare {
		return nil
	}
	return w.same(shas, where...)
}

// same compares digests with those of everything that is over in some studies.
func (w *walk) same(shas []string, where ...refs.Study) error {
	if len(shas) == 0 {
		return nil
	}
	ends, e := w.in(where...)
	if e != nil {
		return e
	}
	for _, end := range ends {
		list, e := w.content(end.ref())
		if e != nil {
			return e
		}
		if slices.ContainsFunc(list, func(sha string) bool { return slices.Contains(shas, sha) }) {
			w.hit(end)
		}
	}
	return nil
}

// ref looks at one thing in its own study and in those where it is used.
func (w *walk) ref(r refs.Ref, used []refs.Study) error {
	switch {
	case r.Kind == kindFile && digest(r.SHA256):
	case slices.Contains([]string{kindSource, kindBatch, kindRun}, r.Kind) && fs.ID(r.ID):
	default:
		return unknown("来源", refs.ErrDamaged) // nothing could be on record about it
	}
	m, where := markOf(r), append([]refs.Study{r.Study}, used...)
	again := w.seen[sight{m, r.Study}]
	if w.study != nil {
		where = append(where, *w.study)
	}
	for _, study := range where {
		if w.seen[sight{m, study}] {
			continue
		}
		w.seen[sight{m, study}] = true
		ends, e := w.in(study)
		if e != nil {
			return e
		}
		for _, e := range ends {
			at := markOf(e.ref())
			// Content that is used in one study can be withdrawn there too.
			if at == m || r.Kind == kindFile && at == markOf(File(study, r.SHA256)) {
				w.hit(e)
			}
		}
	}
	if r.Kind != kindRun || again {
		return nil
	}
	x, e := w.Round.run(r.ID)
	if e != nil {
		return e
	}
	return w.run(x, "", nil)
}

// run compares a run, and every run that it was derived from, with everything that
// is over in the study of each. If no record names the study it is all of them,
// whatever the caller says.
func (w *walk) run(x Run, only string, named *refs.Study) error {
	if w.idle() {
		return nil
	}
	chain, e := w.chain(x)
	if e != nil {
		return e
	}
	studies, e := studiesOf(chain, named)
	if e != nil {
		return e
	}
	if only != "" && !x.has(only) {
		return unknown("运行内的文件", refs.ErrNotFound)
	}
	for i, x := range chain {
		if !slices.Contains(w.runs, x.ID) {
			w.runs = append(w.runs, x.ID)
		}
		where := []refs.Study{}
		if studies[i] != nil {
			where = append(where, *studies[i])
		} else if where, e = w.s.studies(); e != nil {
			return unknown("许可记录", e)
		}
		ends, e := w.in(where...)
		if e != nil {
			return e
		}
		var files, bare []string
		for _, in := range x.Inputs {
			if !digest(in.SHA256) {
				return unknown("运行的输入", refs.ErrDamaged)
			}
			files = append(files, in.SHA256)
			// Where no record names a study, only content tells what an input is of, and
			// it can be in several studies.
			if len(in.Of) == 0 || studies[i] == nil {
				bare = append(bare, in.SHA256)
			}
			if len(in.Of) == 0 {
				continue
			}
			if e = w.origin(in.Of, []string{in.SHA256}, where); e != nil {
				return e
			}
		}
		for _, out := range append(x.record(), x.Outputs...) {
			if !digest(out.SHA256) {
				return unknown("运行的输出", refs.ErrDamaged)
			}
			// One of its own files is not made from the others. What was derived from
			// a run can be made from any of them.
			if i > 0 || only == "" || out.Path == only {
				files = append(files, out.SHA256)
			}
		}
		for _, e := range ends {
			if e.Subject.Kind == kindRun && e.Subject.Ref.ID == x.ID || e.Subject.Kind == kindFile && slices.Contains(files, e.Subject.SHA256) {
				w.hit(e)
			}
		}
		if e = w.same(bare, where...); e != nil {
			return e
		}
	}
	return nil
}

// record is the file that describes the run. One that is about to start has none.
func (x Run) record() []Input {
	if x.SHA256 == "" {
		return nil
	}
	return []Input{{Path: "run.json", SHA256: x.SHA256}}
}

// has says whether a path names one file of the run and no other.
func (x Run) has(name string) bool {
	n := 0
	for _, f := range slices.Concat(x.Inputs, x.Outputs, x.record()) {
		if f.Path == name {
			n++
		}
	}
	return n == 1
}

// Every run has files without content, which come from nowhere.
const empty = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func (o *Round) content(r refs.Ref) ([]string, error) {
	if r.Kind == kindFile {
		return []string{r.SHA256}, nil
	}
	if list, ok := o.contents[r]; ok {
		return list, nil
	}
	list, e := o.origins().Contents(r)
	if e != nil {
		return nil, unknown("所撤内容的摘要", e)
	}
	if slices.ContainsFunc(list, func(sha string) bool { return !digest(sha) }) {
		return nil, unknown("所撤内容的摘要", refs.ErrDamaged)
	}
	list = slices.DeleteFunc(slices.Clone(list), func(sha string) bool { return sha == empty })
	o.contents[r] = list
	return list, nil
}
