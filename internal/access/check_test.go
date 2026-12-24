package access

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func TestS01_R18_08_Uses(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keep    Keep
		allowed []Use
	}{
		"nothing": {Keep{}, []Use{}}, "original": {Keep{Original: true}, []Use{}},
		"derived": {Keep{Derived: true}, []Use{Derived}}, "citation": {Keep{Citation: true}, []Use{Citation}},
	} {
		s, _ := lab(t)
		withdraw(t, s, "q1", may, c.keep)
		// The run rests on the batch, and so do its files and what was derived from it.
		for _, target := range []Target{capture(mays), {Dataset: &dataset}, {Dataset: &dataset, Item: &mays}, {Run: "r1"}, {Run: "r1", Path: "out/table.txt"}, {Run: "r2"}} {
			for _, use := range uses {
				e := s.Check(&t01, use, target)
				if slices.Contains(c.allowed, use) {
					is(t, name+" "+string(use), e, nil)
					continue
				}
				var why *Revoked
				if !errors.As(e, &why) || !slices.Equal(why.Allowed, c.allowed) || !why.At.Equal(day) || why.Reason != withdrawn {
					t.Errorf("%s %s %+v: %v", name, use, target, e)
				} else if s := e.Error(); strings.Contains(s, "may") || strings.Contains(s, "r1") {
					t.Error("the refusal names what was withdrawn:", s)
				}
			}
		}
		must(t, s.Check(&t01, Original, Target{Dataset: &dataset, Item: &junes}))
		is(t, "no such use", s.Check(&t01, "look", capture(junes)), refs.ErrInvalid)
	}
}

// One text that both batches brought stays readable by the one that remains.
func TestS01_R18_08_Version(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	text := named("record", "may:0:1")
	by, e := s.CheckVersion(&t01, Original, text)
	if must(t, e); by != mays {
		t.Error(by)
	}
	withdraw(t, s, "q1", may, Keep{})
	by, e = s.CheckVersion(&t01, Original, text)
	if must(t, e); by != junes {
		t.Error(by)
	}
	withdraw(t, s, "q2", june, Keep{})
	_, e = s.CheckVersion(&t01, Original, text)
	is(t, "both are over", e, ErrRevoked)
}

func TestS01_R18_08_Literature(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	paper, passage := named("source", "paper"), named("passage", "p1")
	sha := files.Hash([]byte("pdf"))
	w.under[passage.ID], w.under[paper.ID] = []refs.Ref{paper, File(t01, sha)}, []refs.Ref{File(t01, sha)}
	newer := paper
	newer.Version = 2
	must(t, s.Check(&t01, Fragment, Target{Source: &paper, Passage: &passage}))
	withdraw(t, s, "q1", paper, Keep{Citation: true})
	is(t, "its passage", s.Check(&t01, Fragment, Target{Source: &paper, Passage: &passage}), ErrRevoked)
	is(t, "a later version", s.Check(&t01, Original, Target{Source: &newer}), ErrRevoked)
	must(t, s.Check(&t01, Citation, Target{Source: &paper, Passage: &passage}))
}

func TestS01_R18_08_File(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	withdraw(t, s, "q1", File(t01, files.Hash([]byte("合成五月\n"))), Keep{})
	is(t, "its row", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	is(t, "a run on it", s.Check(&t01, Original, Target{Run: "r1"}), ErrRevoked)
	must(t, s.Check(&t01, Original, capture(junes)))

	s, w := lab(t)
	other := w.write(Place{inRuns, "r2/out/other.txt"}, "0.7\n")
	child := w.runs["r2"]
	child.Outputs = append(child.Outputs, Input{Path: "out/other.txt", SHA256: other})
	w.runs["r2"] = child
	withdraw(t, s, "q1", File(t01, files.Hash([]byte("0.5\n"))), Keep{})
	is(t, "an output", s.Check(&t01, Original, Target{Run: "r1", Path: "out/table.txt"}), ErrRevoked)
	must(t, s.Check(&t01, Original, Target{Run: "r1", Path: "evidence/june.csv"}))
	is(t, "what was derived", s.Check(&t01, Original, Target{Run: "r2", Path: "out/table.txt"}), ErrRevoked)
	is(t, "all that was derived", s.Check(&t01, Original, Target{Run: "r2", Path: "out/other.txt"}), ErrRevoked)

	// A study can withdraw content that it reads from another one.
	s, _ = lab(t)
	mine := refs.Study{ID: "t02", Synthetic: true}
	withdraw(t, s, "q1", File(mine, files.Hash([]byte("合成五月\n"))), Keep{})
	is(t, "used there", s.Check(&mine, Original, capture(mays)), ErrRevoked)
	must(t, s.Check(&t01, Original, capture(mays)))
}

func TestS01_R18_08_RunSubject(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", first, Keep{})
	is(t, "itself", s.Check(&t01, Rerun, Target{Run: "r1"}), ErrRevoked)
	is(t, "what was derived", s.Check(&t01, Rerun, Target{Run: "r2"}), ErrRevoked)
	// A run with the same result, or with an empty file too, has nothing to do with it.
	w.write(Place{inRuns, "r3/run.json"}, "r3")
	table := files.Hash([]byte("0.5\n"))
	w.runs["r3"] = Run{ID: "r3", Study: &t01, Inputs: []Input{{Path: "evidence/none", SHA256: empty}}, Outputs: []Input{{Path: "out/table.txt", SHA256: table}}}
	must(t, s.Check(&t01, Rerun, Target{Run: "r3"}))
	other := first
	other.Study = refs.Study{ID: "t02", Synthetic: true}
	_, e := s.RevokeLocked(other.Study, refs.Researcher(), RevokeRequest{RequestID: "q1", Subject: about(other)})
	is(t, "withdrawn in another study", e, ErrStudy)
	is(t, "a run on its table", s.CheckRun(&t01, Rerun, Run{Study: &t01, Inputs: []Input{{Path: "evidence/table.txt", SHA256: table}}}), ErrRevoked)
}

func TestS01_R18_08_Study(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	other := refs.Study{ID: "t02", Synthetic: true}
	put := func(x Run) Target {
		w.write(Place{inRuns, x.ID + "/run.json"}, x.ID)
		w.runs[x.ID] = x
		return Target{Run: x.ID}
	}
	table := Input{Path: "evidence/a.csv", SHA256: files.Hash([]byte("合成五月\n"))}
	for name, x := range map[string]Run{
		"declared":  {ID: "a1", Study: &t01},
		"of a base": {ID: "a2", Base: "r1"},
		"measured":  {ID: "a3", Measured: []refs.Study{t01}},
	} {
		target := put(x)
		must(t, s.Check(&t01, Original, target))
		is(t, name+", another study", s.Check(&other, Original, target), ErrStudy)
		is(t, name+", the real one", s.Check(&actual, Original, target), ErrStudy)
		if got, e := s.Study(x.ID); e != nil || got == nil || *got != t01 {
			t.Error(name, got, e)
		}
	}
	for name, x := range map[string]Run{
		"base": {ID: "b1", Study: &other, Base: "r1"}, "measurement": {ID: "b2", Study: &other, Measured: []refs.Study{t01}},
		"two measurements": {ID: "b3", Measured: []refs.Study{t01, actual}},
	} {
		is(t, name+" disagrees", s.Check(nil, Original, put(x)), ErrStudy)
	}

	old := put(Run{ID: "c1", Inputs: []Input{table}})
	if got, e := s.Study("c1"); got != nil || e != nil {
		t.Error("nobody names it", got, e)
	}
	must(t, s.Check(nil, Rerun, old))
	withdraw(t, s, "q1", may, Keep{})
	is(t, "without a study", s.Check(nil, Rerun, old), ErrRevoked)
	is(t, "another study given", s.Check(&other, Rerun, old), ErrRevoked)
	is(t, "about to start", s.CheckRun(nil, Rerun, Run{Inputs: []Input{table}}), ErrRevoked)
	// A run on record in another study has permissions of its own.
	must(t, s.Check(&other, Rerun, put(Run{ID: "c2", Study: &other, Inputs: []Input{table}})))
}

func TestS01_R18_08_NoAnswerIsRefusal(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", june, Keep{})
	w.write(Place{inRuns, "r4/run.json"}, "r4")
	w.runs["r4"] = Run{ID: "r4", Study: &t01, Inputs: []Input{{Path: "a", SHA256: files.Hash([]byte("a"))}}}
	version := named("record", "x")
	must(t, s.Check(&t01, Original, capture(mays)))
	must(t, s.Check(&t01, Original, Target{Run: "r4"}))
	for method, ask := range map[string]func() error{
		"Under":    func() error { return s.Check(&t01, Original, capture(mays)) },
		"Run":      func() error { return s.Check(&t01, Original, Target{Run: "r4"}) },
		"Contents": func() error { return s.Check(&t01, Original, Target{Run: "r4"}) },
		"Captures": func() error { _, e := s.CheckVersion(&t01, Original, version); return e },
	} {
		w.fails = method
		e := ask()
		if is(t, method, e, ErrUnknown); strings.Contains(e.Error(), errAsked.Error()) {
			t.Error("the refusal tells what the package said:", e)
		}
	}
	w.fails = ""
	is(t, "no such run", s.Check(&t01, Original, Target{Run: "none"}), ErrUnknown)
	w.under[mays.ID] = nil
	is(t, "no origin", s.Check(&t01, Original, capture(mays)), ErrUnknown)
	w.captures = nil
	_, e := s.CheckVersion(&t01, Original, version)
	is(t, "no capture", e, ErrUnknown)
	w.runs["r1"] = Run{ID: "r1", Base: "r2"}
	is(t, "a circle", s.Check(nil, Original, Target{Run: "r1"}), ErrUnknown)

	wrong, passage := may, named("passage", "p1")
	for name, x := range map[string]Target{
		"none": {}, "two": {Run: "r1", Capture: &mays}, "item alone": {Item: &mays}, "path alone": {Path: "x"}, "passage alone": {Passage: &excerpt},
		"a version": {Capture: &version}, "a batch": {Source: &wrong}, "run id": {Run: "../r1"},
		"row of a capture": {Capture: &mays, Item: &mays}, "path of a capture": {Capture: &mays, Path: "x"}, "passage of a run": {Run: "r1", Passage: &passage},
	} {
		is(t, name, s.Check(&t01, Original, x), refs.ErrInvalid)
	}

	s.Origins = nil
	is(t, "not wired", s.Check(&t01, Original, capture(junes)), ErrUnwired)
	is(t, "not wired, run", s.CheckRun(&t01, Original, Run{}), ErrUnwired)
	_, e = s.CheckVersion(&t01, Original, version)
	is(t, "not wired, version", e, ErrUnwired)
	_, e = s.Study("r1")
	is(t, "not wired, study", e, ErrUnwired)
}

// A derived run that names a study says nothing about its base.
func TestS01_R18_08_StudyOfEachBase(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	other := refs.Study{ID: "t02", Synthetic: true}
	old := w.runs["r1"]
	old.Study, old.Inputs = nil, []Input{{Path: "evidence/may.csv", SHA256: old.Inputs[0].SHA256}}
	child := w.runs["r2"]
	child.Study = &other
	w.write(Place{inRuns, "r3/run.json"}, "r3")
	w.runs["r1"], w.runs["r2"], w.runs["r3"] = old, child, Run{ID: "r3", Base: "r2"}
	must(t, s.Check(nil, Original, Target{Run: "r3"}))
	withdraw(t, s, "q1", may, Keep{})
	for _, id := range []string{"r1", "r2", "r3"} {
		is(t, id, s.Check(nil, Original, Target{Run: id}), ErrRevoked)
	}
	for id, want := range map[string]*refs.Study{"r1": nil, "r2": &other, "r3": &other} {
		if got, e := s.Study(id); e != nil || (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Error(id, got, e)
		}
	}
}

// Two batches can have a file with the same content. Where it is on record which
// one it came from, only that one counts.
func TestS01_R18_08_RecordBeforeContent(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	both, own := files.Hash([]byte("两批共有\n")), files.Hash([]byte("合成五月\n"))
	of := func(list ...refs.Ref) Run {
		return Run{Study: &t01, Inputs: []Input{{Path: "a", SHA256: both, Of: list}}}
	}
	w.under["loose"] = []refs.Ref{File(t01, own)}
	loose := capture(named("capture", "loose"))
	withdraw(t, s, "q1", may, Keep{})
	must(t, s.CheckRun(&t01, Original, of(june)))
	must(t, s.CheckRun(&t01, Original, of(june, File(t01, both))))
	must(t, s.Check(&t01, Original, capture(junes)))
	is(t, "of the other", s.CheckRun(&t01, Original, of(may)), ErrRevoked)
	is(t, "of both", s.CheckRun(&t01, Original, of(june, may)), ErrRevoked)
	is(t, "of a file", s.CheckRun(&t01, Original, of(File(t01, both))), ErrRevoked)
	is(t, "of nothing", s.CheckRun(&t01, Original, of()), ErrRevoked)
	is(t, "a capture of a file", s.Check(&t01, Original, loose), ErrRevoked)

	// The content itself can be withdrawn. Then no record helps.
	s, _ = lab(t)
	withdraw(t, s, "q1", File(t01, both), Keep{})
	is(t, "the content", s.CheckRun(&t01, Original, of(june)), ErrRevoked)
	is(t, "a capture", s.Check(&t01, Original, capture(junes)), ErrRevoked)
}

func TestS01_R18_08_NotOneFile(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	is(t, "no digest", s.CheckRun(&t01, Original, Run{Study: &t01, Inputs: []Input{{Path: "a"}}}), ErrUnknown)
	is(t, "a wrong digest", s.CheckRun(&t01, Original, Run{Study: &t01, Outputs: []Input{{Path: "a", SHA256: "x"}}}), ErrUnknown)
	for name, of := range map[string]refs.Ref{"a dataset": dataset, "no digest": {Study: t01, Kind: kindFile}, "no id": {Study: t01, Kind: kindBatch}, "no study": {Kind: kindBatch, ID: "may"}} {
		w.under["odd"] = []refs.Ref{of}
		is(t, "from "+name, s.Check(&t01, Original, capture(named("capture", "odd"))), ErrUnknown)
	}
	for _, at := range []string{"out/table.txt", "evidence/may.csv", "run.json"} {
		must(t, s.Check(&t01, Original, Target{Run: "r1", Path: at}))
	}
	for _, at := range []string{"out/./table.txt", "none"} {
		is(t, at, s.Check(&t01, Original, Target{Run: "r1", Path: at}), ErrUnknown)
	}
	x := w.runs["r1"]
	x.Outputs = append(slices.Clone(x.Outputs), Input{Path: "evidence/may.csv", SHA256: empty})
	w.runs["r1"] = x
	is(t, "two files", s.Check(&t01, Original, Target{Run: "r1", Path: "evidence/may.csv"}), ErrUnknown)
}
