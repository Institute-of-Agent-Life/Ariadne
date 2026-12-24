package access

import (
	"errors"
	"fmt"
	"slices"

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
	// Under lists every source, batch, run and file that a dataset, a capture or a
	// passage was taken from, however many steps lie between. A file is named by
	// File. For one capture that is the file with its row and not the whole batch.
	Under(Target) ([]refs.Ref, error)
	// Run tells what a run says of itself.
	Run(id string) (Run, error)
	// Contents lists the digests of the files of a source or a batch, or of the
	// outputs of a run, with every export of them, also of those that are erased.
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
	Inputs   []Input      `json:"inputs"`
	Outputs  []Input      `json:"outputs"`
}

// Input is a file of a run. Of lists what it is on record to have been taken
// from. An input without it is known by its content only.
type Input struct {
	Path   string     `json:"path"`
	SHA256 string     `json:"sha256"`
	Of     []refs.Ref `json:"of"`
}

// run also knows a run whose own record has been erased.
func (s *Store) run(id string) (Run, error) {
	x, e := s.Origins.Run(id)
	if e == nil {
		if x.ID != id {
			return Run{}, unknown("运行来源", refs.ErrDamaged)
		}
		return x, nil
	}
	old, broken := s.erasure(id)
	if old != nil {
		return old.Made, nil
	}
	return Run{}, unknown("运行来源", errors.Join(e, broken))
}

// chain is a run with every run that it was derived from.
func (s *Store) chain(x Run) ([]Run, error) {
	out := []Run{x}
	for x.Base != "" {
		if slices.ContainsFunc(out, func(r Run) bool { return r.ID == x.Base }) {
			return nil, unknown("运行来源", refs.ErrDamaged)
		}
		var e error
		if x, e = s.run(x.Base); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, nil
}

// studyOf is the study that the records name. All that name one have to agree,
// and so does the caller. It is nil if none does: what the caller says is no
// record.
func studyOf(chain []Run, named *refs.Study) (*refs.Study, error) {
	var out *refs.Study
	for _, x := range chain {
		list := x.Measured
		if x.Study != nil {
			list = append([]refs.Study{*x.Study}, list...)
		}
		for _, study := range list {
			if out == nil {
				out = &study
			} else if *out != study {
				return nil, ErrStudy
			}
		}
	}
	if out != nil && named != nil && *out != *named {
		return nil, ErrStudy
	}
	return out, nil
}

// Study is the study of an archived run, or nil if no record names one.
func (s *Store) Study(run string) (*refs.Study, error) {
	if s.Origins == nil {
		return nil, ErrUnwired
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
	return studyOf(chain, nil)
}

// Check refuses a use of something that rests on a material whose permission is
// over. Study is where it is used, or nil if the caller cannot tell.
func (s *Store) Check(study *refs.Study, use Use, t Target) error {
	if !slices.Contains(uses, use) {
		return fmt.Errorf("%w：use", refs.ErrInvalid)
	}
	ends, e := s.against(study, t)
	if e == nil {
		e = refusal(ends, use)
	}
	if e != nil || t.Run == "" || use != Rerun {
		return e
	}
	return s.complete(Run{Base: t.Run})
}

// complete refuses to build on a run if files of it or of what it was derived
// from were erased, also after the permission was given again.
func (s *Store) complete(x Run) error {
	chain, e := s.chain(x)
	if e != nil {
		return e
	}
	for _, r := range chain[1:] {
		if old, e := s.Erased(r.ID); e != nil {
			return unknown("删除记录", e)
		} else if old != nil {
			return ErrErased
		}
	}
	return nil
}

// CheckRun is Check for a run that is not archived yet.
func (s *Store) CheckRun(study *refs.Study, use Use, x Run) error {
	if !slices.Contains(uses, use) {
		return fmt.Errorf("%w：use", refs.ErrInvalid)
	}
	w, e := s.walk(study)
	if e == nil {
		e = w.run(x, "", study)
	}
	if e == nil {
		e = refusal(w.found, use)
	}
	if e != nil || use != Rerun {
		return e
	}
	return s.complete(x)
}

// CheckVersion allows a version of a text as long as one capture that shows it
// may be used, and names that capture.
func (s *Store) CheckVersion(study *refs.Study, use Use, version refs.Ref) (refs.Ref, error) {
	if s.Origins == nil {
		return refs.Ref{}, ErrUnwired
	}
	list, e := s.Origins.Captures(version)
	if e != nil {
		return refs.Ref{}, unknown("采集记录", e)
	}
	e = unknown("采集记录", refs.ErrNotFound)
	for _, c := range list {
		if e = s.Check(study, use, Target{Capture: &c}); e == nil {
			return c, nil
		} else if !errors.Is(e, ErrRevoked) {
			break
		}
	}
	return refs.Ref{}, e
}

// against lists the ends that lie on whatever the target rests on.
func (s *Store) against(study *refs.Study, t Target) ([]End, error) {
	w, e := s.walk(study)
	if e != nil {
		return nil, e
	}
	if e = t.check(); e != nil {
		return nil, e
	}
	if t.Run != "" {
		x, e := s.run(t.Run)
		if e == nil {
			e = w.run(x, t.Path, study)
		}
		return w.found, e
	}
	under, e := s.Origins.Under(t)
	if e != nil {
		return nil, unknown("来源", e)
	}
	if len(under) == 0 {
		return nil, unknown("来源", refs.ErrNotFound)
	}
	if t.Source != nil {
		under = append(under, *t.Source)
	}
	for _, r := range under {
		if e = w.ref(r); e != nil {
			return nil, e
		}
	}
	return w.found, nil
}

// walk follows a target down to what it was taken from.
type walk struct {
	s     *Store
	study *refs.Study
	known map[refs.Study][]End
	seen  map[mark]bool
	found []End
}

func (s *Store) walk(study *refs.Study) (*walk, error) {
	if s.Origins == nil || s.Work == nil {
		return nil, ErrUnwired
	}
	if study != nil && !fs.ID(study.ID) {
		return nil, refs.ErrInvalid
	}
	return &walk{s: s, study: study, known: map[refs.Study][]End{}, seen: map[mark]bool{}}, nil
}

// in lists what is over in some studies. Only their logs are read, so that one
// that is damaged stops nothing but its own study. Without any it is all of them.
func (w *walk) in(list ...refs.Study) (out []End, e error) {
	if len(list) == 0 {
		if list, e = w.s.studies(); e != nil {
			return nil, unknown("许可记录", e)
		}
	}
	for _, study := range list {
		if _, ok := w.known[study]; !ok {
			b, e := w.s.open(study)
			if e != nil {
				return nil, e
			}
			w.known[study] = b.ends()
		}
		out = append(out, w.known[study]...)
	}
	return out, nil
}

func (w *walk) hit(e End) {
	if !slices.ContainsFunc(w.found, func(x End) bool { return x == e }) {
		w.found = append(w.found, e)
	}
}

func (w *walk) ref(r refs.Ref) error {
	m := markOf(r)
	if w.seen[m] {
		return nil
	}
	w.seen[m] = true
	where := []refs.Study{r.Study}
	if w.study != nil && *w.study != r.Study {
		where = append(where, *w.study)
	}
	ends, e := w.in(where...)
	if e != nil {
		return e
	}
	for _, e := range ends {
		at := markOf(e.ref())
		// Content that is used in one study can be withdrawn there too.
		if at == m || r.Kind == kindFile && w.study != nil && at == markOf(File(*w.study, r.SHA256)) {
			w.hit(e)
		}
	}
	if r.Kind != kindRun {
		return nil
	}
	x, e := w.s.run(r.ID)
	if e != nil {
		return e
	}
	return w.run(x, "", nil)
}

// run compares a run with everything that is over in its study: what its inputs
// are on record to come from, and their content. If no record names the study,
// the content is compared with what is over in any, whatever the caller says.
func (w *walk) run(x Run, only string, named *refs.Study) error {
	chain, e := w.s.chain(x)
	if e != nil {
		return e
	}
	study, e := studyOf(chain, named)
	if e != nil {
		return e
	}
	var where []refs.Study
	if study != nil {
		where = append(where, *study)
	}
	ends, e := w.in(where...)
	if e != nil {
		return e
	}
	var used, made []string
	for i, x := range chain {
		for _, e := range ends {
			if e.Subject.Kind == kindRun && e.Subject.Ref.ID == x.ID {
				w.hit(e)
			}
		}
		for _, in := range x.Inputs {
			used = append(used, in.SHA256)
			for _, r := range in.Of {
				if e = w.ref(r); e != nil {
					return e
				}
			}
		}
		for _, out := range x.Outputs {
			// One of its own files is not made from the others. What was derived from
			// a run can be made from any of them.
			if i > 0 || only == "" || out.Path == only {
				made = append(made, out.SHA256)
			}
		}
	}
	for _, e := range ends {
		list, err := w.s.contents(e.ref())
		if err != nil {
			return err
		}
		for _, sha := range list {
			if slices.Contains(used, sha) || e.Subject.Kind == kindFile && slices.Contains(made, sha) {
				w.hit(e)
			}
		}
	}
	return nil
}

// Every run has files without content, which come from nowhere.
const empty = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func (s *Store) contents(r refs.Ref) ([]string, error) {
	if r.Kind == kindFile {
		return []string{r.SHA256}, nil
	}
	list, e := s.Origins.Contents(r)
	if e != nil {
		return nil, unknown("所撤内容的摘要", e)
	}
	return slices.DeleteFunc(slices.Clone(list), func(sha string) bool { return sha == empty }), nil
}
