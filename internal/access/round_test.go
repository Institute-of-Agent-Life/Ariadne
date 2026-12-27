package access

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Where no permission was ever recorded, nothing is refused because nobody knows
// where it came from. Any trace of a record ends that.
func TestS01_R18_08_NothingRecorded(t *testing.T) {
	t.Parallel()
	lost := Target{Run: "lost"} // no record says what it was made from
	file := func(name string) func(*Store, *world) {
		return func(_ *Store, w *world) { w.write(Place{inWork, name}, "{}") }
	}
	folder := func(name string) func(*Store, *world) {
		return func(_ *Store, w *world) { must(w.t, os.MkdirAll(filepath.Join(w.dir, inWork, name), 0700)) }
	}
	for name, tc := range map[string]struct {
		put  func(*Store, *world)
		want error
	}{
		"nothing":    {func(*Store, *world) {}, nil},
		"the marker": {func(s *Store, _ *world) { must(t, s.MarkLocked()) }, nil},
		"work in progress": {func(s *Store, _ *world) {
			l, e := s.BeginLocked(LeaseRequest{Kind: "export", Study: &t01, Needs: []Need{{Original, Target{Capture: &mays}}}})
			must(t, e)
			must(t, l.Close())
		}, nil},
		"a license of another study": {func(s *Store, _ *world) {
			_, e := s.LicenseLocked(actual, refs.Researcher(), LicenseRequest{RequestID: "q1", Subject: Subject{Kind: kindFile, SHA256: empty}, Basis: "合成许可"})
			must(t, e)
		}, ErrUnknown},
		"an end":              {file("access-ends/t01.synthetic/end.json"), refs.ErrDamaged},
		"a folder for ends":   {folder(endDir), ErrUnknown},
		"an erasure":          {file("erasures/r1.json"), ErrUnknown},
		"a clock":             {file("access/" + t01.Dir() + "/clock.json"), ErrUnknown},
		"half a file":         {file("access/.tmp-log"), ErrUnknown},
		"half a file inside":  {file("access/" + t01.Dir() + "/.tmp-log"), ErrUnknown},
		"a study of no kind":  {folder("access/t01"), ErrUnknown},
		"no folder":           {file("access"), ErrUnknown},
		"a file for a study":  {file("access/" + t01.Dir()), ErrUnknown},
		"no permission to it": {func(_ *Store, w *world) { closed(w, "access") }, ErrUnknown},
		"a file for leases":   {file("access/" + t01.Dir() + "/leases"), ErrUnknown},
		"leases out of reach": {func(s *Store, w *world) {
			folder("access/"+t01.Dir())(s, w)
			closed(w, "access/"+t01.Dir()+"/leases")
		}, ErrUnknown},
		"a folder for the marker": {folder(identity), ErrUnknown},
		"a damaged marker":        {file(identity), ErrUnknown},
	} {
		s, w := blank(t)
		tc.put(s, w)
		e := s.Check(nil, Original, lost)
		if tc.want == refs.ErrDamaged {
			tc.want = ErrUnknown
		}
		is(t, name, e, tc.want)
		is(t, name+", a rerun", s.Check(&t01, Rerun, lost), tc.want)
		is(t, name+", one to start", s.CheckRun(&t01, Rerun, Run{ID: "next", Base: "lost"}), tc.want)
	}
	s, _ := blank(t)
	is(t, "no use", s.Check(nil, "any", lost), refs.ErrInvalid)
	is(t, "no target", s.Check(nil, Original, Target{}), refs.ErrInvalid)
	s.Origins = nil
	is(t, "not wired", s.Check(nil, Original, lost), ErrUnwired)
}

func closed(w *world, name string) {
	at := filepath.Join(w.dir, inWork, name)
	must(w.t, os.Mkdir(at, 0))
	w.t.Cleanup(func() { must(w.t, os.Chmod(at, 0700)) })
}

// asked counts the questions about where things came from.
type asked struct {
	*world
	n map[string]int
}

func (a asked) Round() Origins             { a.n["round"]++; return a }
func (a asked) Run(id string) (Run, error) { a.n["run "+id]++; return a.world.Run(id) }
func (a asked) Contents(r refs.Ref) ([]string, error) {
	a.n["contents "+r.ID]++
	return a.world.Contents(r)
}

// A round says the same as the store, and reads each record once as long as nothing
// changes.
func TestS01_R18_08_Round(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", may, Keep{Derived: true})
	q := asked{w, map[string]int{}}
	s.Origins = q
	o := s.Round()
	bare := Run{ID: "next", Inputs: []Input{{Path: "a.csv", SHA256: w.contents[markOf(june)][0]}}}
	for range 3 {
		is(t, "the original", o.Check(&t01, Original, Target{Capture: &mays}), ErrRevoked)
		is(t, "of june", o.Check(&t01, Original, Target{Capture: &junes}), nil)
		is(t, "a run", o.Check(&t01, Rerun, Target{Run: "r2"}), ErrRevoked)
		is(t, "a result", o.Check(&t01, Derived, Target{Run: "r2"}), nil)
		is(t, "what has its content", o.CheckRun(&t01, Rerun, bare), ErrRevoked)
		c, e := o.CheckVersion(&t01, Original, named("text", "x"))
		if must(t, e); c != junes {
			t.Error(c)
		}
	}
	for what, n := range q.n {
		if n != 1 {
			t.Error(what, n)
		}
	}
	if len(q.n) != 4 {
		t.Error(q.n)
	}
	withdraw(t, s, "q2", june, Keep{})
	is(t, "after the next withdrawal", o.Check(&t01, Original, Target{Capture: &junes}), ErrRevoked)
}

// A round can last long. Whatever is over by the time of a question is refused, also if
// nothing was on record or all was permitted when the round began.
func TestS01_R18_08_RoundIsNow(t *testing.T) {
	t.Parallel()
	ask := func(o *Round, r refs.Ref) error { return o.Check(&t01, Original, Target{Capture: &r}) }
	s, w := blank(t)
	o := s.Round()
	must(t, ask(o, mays))
	withdraw(t, s, "q1", may, Keep{})
	is(t, "the first permission of all", ask(o, mays), ErrRevoked)
	must(t, ask(o, junes))
	interrupt(t, s, "wrote log.jsonl", 1, func() { withdraw(t, s, "q2", june, Keep{}) })
	is(t, "before its end is written", ask(o, junes), ErrRevoked)
	_, e := s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{RequestID: "q3", Settles: 1})
	must(t, e)
	must(t, ask(o, mays))

	for name, damage := range map[string]func(){
		"the log is damaged": func() { w.write(logFile, strings.Replace(w.text(logFile), `"q1"`, `"q9"`, 1)) },
		"the log is lost":    func() { must(t, os.Remove(w.name(logFile))) },
		"the log is a link": func() {
			must(t, os.Rename(w.name(logFile), w.name(logFile)+".old"))
			must(t, os.Symlink("log.jsonl.old", w.name(logFile)))
			if _, e := s.stamp(t01); e == nil {
				t.Error("a link has a state")
			}
		},
		"the end is lost":    func() { must(t, os.Remove(w.name(Place{inWork, endFile(t01)}))) },
		"the end is damaged": func() { w.write(Place{inWork, endFile(t01)}, "{}") },
		"the end is out of reach": func() {
			at := w.name(Place{inWork, filepath.Dir(endFile(t01))})
			must(t, os.Chmod(at, 0))
			t.Cleanup(func() { must(t, os.Chmod(at, 0700)) })
		},
	} {
		log, end := w.text(logFile), w.text(Place{inWork, endFile(t01)})
		o = s.Round()
		must(t, ask(o, mays))
		beside := s.Round()
		must(t, ask(beside, mays))
		damage()
		must(t, beside.CheckRun(&actual, Original, Run{Study: &actual}))
		is(t, name, ask(o, mays), ErrUnknown)
		must(t, os.Chmod(w.name(Place{inWork, filepath.Dir(endFile(t01))}), 0700))
		must(t, os.RemoveAll(w.name(logFile)))
		w.write(logFile, log)
		w.write(Place{inWork, endFile(t01)}, end)
	}
	next := Run{Study: &actual}
	must(t, o.CheckRun(&actual, Original, next))
	must(t, os.MkdirAll(w.name(Place{inWork, endFile(actual)}), 0700))
	is(t, "a study that had no records", o.CheckRun(&actual, Original, next), ErrUnknown)
}

// A date that comes while a round lasts counts, and also when it was seen by another
// one before the clock was set back.
func TestS01_R18_08_RoundExpires(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	soon, late := day.Add(time.Hour), day.Add(2*time.Hour)
	permit(t, s, "q1", june, &late, Keep{})
	permit(t, s, "q2", may, &soon, Keep{})
	o := s.Round()
	ask := func(r refs.Ref) error { return o.Check(&t01, Original, Target{Capture: &r}) }
	must(t, ask(mays))
	w.now = soon
	is(t, "the first date", ask(mays), ErrRevoked)
	must(t, ask(junes))
	w.now = late
	is(t, "the next date", ask(junes), ErrRevoked)

	s, w = lab(t)
	permit(t, s, "q1", may, &soon, Keep{})
	o = s.Round()
	must(t, ask(mays))
	w.now = soon
	is(t, "another round", s.Check(&t01, Original, Target{Capture: &mays}), ErrRevoked)
	w.now = day
	is(t, "seen before", ask(mays), ErrRevoked)

	s, w = lab(t)
	permit(t, s, "q1", may, &soon, Keep{})
	o = s.Round()
	must(t, ask(mays))
	w.lose("work/" + home(t01, "clock.json"))
	is(t, "what was seen is lost", ask(mays), ErrUnknown)
}

// A subject is named by its version and digest, and each of these is compared once.
func TestS01_R18_08_RoundContents(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	q := asked{w, map[string]int{}}
	s.Origins = q
	next := may
	next.Version, next.SHA256 = 2, june.SHA256
	withdraw(t, s, "q1", may, Keep{})
	withdraw(t, s, "q2", next, Keep{})
	bare := Run{ID: "next", Inputs: []Input{{Path: "a.csv", SHA256: empty}}}
	must(t, s.CheckRun(&t01, Rerun, bare))
	if q.n["contents "+may.ID] != 2 {
		t.Error(q.n)
	}
}

// A run that lost a file without an erasure still says what it rests on, so that a
// withdrawal finds it. Nothing is built on one of which more is lost than was erased.
func TestS01_R18_08_LostFile(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{Derived: true})
	_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
	must(t, e)
	must(t, os.Remove(w.name(otherFile)))
	if found, e := s.Erased("r1"); e != nil || found.State != Damaged {
		t.Fatal(found.State, e)
	}
	is(t, "withdrawn", s.Check(&t01, Original, Target{Run: "r1"}), ErrRevoked)
	must(t, s.Check(&t01, Derived, Target{Run: "r1"}))
	_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{RequestID: "q2", Settles: x.Seq})
	must(t, e)
	is(t, "a rerun", s.Check(&t01, Rerun, Target{Run: "r1"}), ErrUnknown)
}

// What could not be read is asked again.
func TestS01_R18_08_RoundFails(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"Run", "Contents", "Trace"} {
		s, w := lab(t)
		withdraw(t, s, "q1", may, Keep{})
		o, next := s.Round(), Run{ID: "next", Base: "r1", Inputs: []Input{{Path: "a.csv", SHA256: w.contents[markOf(june)][0]}}}
		w.fails = method
		is(t, method, o.CheckRun(&t01, Rerun, next), ErrUnknown)
		w.fails = ""
		is(t, method+", then", o.CheckRun(&t01, Rerun, next), ErrRevoked)
		is(t, method+", then the run itself", o.Check(&t01, Original, Target{Run: "r1"}), ErrRevoked)
	}
}

// Nobody publishes between the question and the withdrawal, because all locks are
// held for it. Without them nothing is written.
func TestS01_R18_08_WithdrawalWaits(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	line := withdraw(t, s, "q0", june, Keep{})
	busy, hold := errors.New("busy"), s.Hold
	writes := map[string]func() error{
		"license": func() error {
			_, e := s.LicenseLocked(t01, refs.Researcher(), LicenseRequest{RequestID: "q1", Subject: about(may), Basis: "合成许可"})
			return e
		},
		"withdrawal": func() error {
			_, e := s.RevokeLocked(t01, refs.Researcher(), RevokeRequest{RequestID: "q2", Subject: about(may)})
			return e
		},
		"restoration": func() error {
			_, e := s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{RequestID: "q3", Settles: line.Seq})
			return e
		},
	}
	log := Place{inWork, home(t01, "log.jsonl")}
	for name, write := range writes {
		before := w.text(log)
		s.Hold = func(func() error) error { return busy }
		is(t, name, write(), busy)
		s.Hold = nil
		if is(t, name+", without locks", write(), ErrUnwired); w.text(log) != before {
			t.Error(name, "was written")
		}
		s.Hold = func(fn func() error) error {
			if e := hold(fn); e != nil || w.text(log) == before {
				t.Error(name, "was not written under the locks", e)
			}
			return nil
		}
		must(t, write())
	}
	_, e := s.RevokeLocked(t01, refs.Actor{}, RevokeRequest{RequestID: "q4", Subject: about(may)})
	is(t, "nobody", e, refs.ErrIdentity)
}

func TestS01_R18_08_RemovedFiles(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x, sha := withdraw(t, s, "q1", may, Keep{}), w.contents[markOf(may)][0]
	has := func(what string, want bool, at Place, sha string) {
		t.Helper()
		r, e := s.Removed()
		if must(t, e); r.Has(at, sha) != want {
			t.Error(what, r)
		}
	}
	has("before", false, mayFile, sha)
	p := planned(t, s, x.Seq)
	_, e := s.EraseLocked(t01, refs.Researcher(), EraseRequest{"e1", x.Seq, p.SHA256, []string{p.at(mayFile).ID}})
	must(t, e)
	has("erased", true, mayFile, sha)
	has("another content", false, mayFile, empty)
	has("another file", false, inputFile, sha)
	s.Runs = nil
	_, e = s.Removed()
	is(t, "not wired", e, ErrUnwired)
	s = w.open()
	at := s.folder(t, "e1") + "/files.json"
	w.write(Place{inWork, at}, "{}")
	if _, e = s.Removed(); e == nil {
		t.Error("the record is damaged")
	}
}

func (s *Store) folder(t *testing.T, request string) string {
	t.Helper()
	return requestDir(t01, request)
}

// Free text is listed for the researcher to look through. It keeps nothing from
// being erased, also when some was added since the plan.
func TestS01_R18_08_FreeText(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	note, other := Place{inWork, "notes/n1.json"}, Place{inWork, "notes/n2.json"}
	w.typed = map[refs.Study][]Place{t01: {note}, actual: {other}}
	p := planned(t, s, x.Seq)
	if len(p.Untraced) != 1 || !slices.Equal(p.Untraced["runs"], []Place{note}) {
		t.Error(p.Untraced)
	}
	id := verdict(t, p, mayFile, Erasable).ID
	w.typed[t01] = append(w.typed[t01], other)
	_, e := s.EraseLocked(t01, refs.Researcher(), EraseRequest{"e1", x.Seq, p.SHA256, []string{id}})
	if must(t, e); w.there(mayFile) {
		t.Error("it is still there")
	}
}

// What somebody typed into a file with an excerpt keeps that file, however the disk
// spells its name, and also if it was typed after the choice was made.
func TestS01_R18_08_FreeTextInside(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	upper := Place{inWork, strings.ToUpper(quoteFile.Path)}
	verdict(t, planned(t, s, x.Seq), quoteFile, Erasable)
	for _, at := range []Place{quoteFile, upper} {
		w.typed = map[refs.Study][]Place{t01: {at}}
		p := planned(t, s, x.Seq)
		if got := verdict(t, p, quoteFile, Mixed); got.Reason != "同一文件里有手写的文字" {
			t.Error(got.Reason)
		}
		verdict(t, p, mayFile, Erasable)
		_, e := erase(s, "e1", p, quoteFile)
		is(t, "chosen", e, ErrChoice)
	}
	w.typed = nil
	p := planned(t, s, x.Seq)
	s.fault = func(at string) {
		if at == "removed" {
			w.typed = map[refs.Study][]Place{t01: {mayFile, quoteFile}}
		}
	}
	out, e := erase(s, "e2", p, mayFile, quoteFile)
	must(t, e)
	if w.there(mayFile) == w.there(quoteFile) {
		t.Fatal("both or none are gone")
	}
	left := map[bool]Place{true: mayFile, false: quoteFile}[w.there(mayFile)]
	if out.state(left) != nowShared {
		t.Error(out.state(left))
	}
}

// deaf is a source that cannot tell what was typed in one study.
type deaf struct {
	silent
	to refs.Study
}

func (d deaf) Untraced(study refs.Study) ([]Place, error) {
	if study == d.to {
		return nil, errAsked
	}
	return nil, nil
}

// What was typed in another study keeps a file as well, if only the file itself leads
// there: by what it holds, or by who needs it. It is not listed for the researcher, who
// asked about one study.
func TestS01_R18_08_FreeTextOfAnotherStudy(t *testing.T) {
	t.Parallel()
	hers := refs.Ref{Study: actual, Kind: kindBatch, ID: "b9", SHA256: files.Hash([]byte("b9"))}
	for name, tie := range map[string]func(*world){
		"by who needs it":  func(w *world) { w.holders[quoteFile] = append(w.holders[quoteFile], hers) },
		"by what it holds": func(w *world) { w.stored[markOf(excerpt)][0].Holds = []refs.Ref{may, hers} },
	} {
		s, w := lab(t)
		tie(w)
		x := withdraw(t, s, "q1", may, Keep{})
		withdraw(t, s, "q2", hers, Keep{})
		before := planned(t, s, x.Seq)
		verdict(t, before, quoteFile, Erasable)
		w.typed = map[refs.Study][]Place{actual: {quoteFile, mayFile}}
		p := planned(t, s, x.Seq)
		if got := verdict(t, p, quoteFile, Mixed); got.Reason != "同一文件里有手写的文字" || len(p.Untraced) != 0 {
			t.Error(name, got.Reason, p.Untraced)
		}
		verdict(t, p, mayFile, Erasable) // it has nothing to do with that study
		_, e := erase(s, "e1", p, quoteFile)
		is(t, name+", chosen", e, ErrChoice)

		w.typed = nil
		s.Sources["notes"] = deaf{to: actual}
		verdict(t, planned(t, s, x.Seq), quoteFile, Unsure)
		s.Sources["notes"] = silent{}
		p = planned(t, s, x.Seq)
		s.fault = func(at string) {
			if at == "removed" {
				w.typed = map[refs.Study][]Place{actual: {quoteFile}}
			}
		}
		out, e := erase(s, "e2", p, mayFile, quoteFile)
		must(t, e)
		if w.there(mayFile) || !w.there(quoteFile) || out.state(quoteFile) != nowShared {
			t.Error(name, "typed since:", w.there(mayFile), w.there(quoteFile), out.state(quoteFile))
		}

		s, w = lab(t)
		tie(w)
		x = withdraw(t, s, "q1", may, Keep{})
		withdraw(t, s, "q2", hers, Keep{})
		p = planned(t, s, x.Seq)
		s.fault = func(at string) {
			if at == "removed" {
				s.Sources["notes"] = deaf{to: actual}
			}
		}
		_, e = erase(s, "e1", p, mayFile, quoteFile)
		if is(t, name+", nobody can tell any more", e, ErrUnknown); w.there(mayFile) || !w.there(quoteFile) {
			t.Error(name, "nobody can tell any more:", w.there(mayFile), w.there(quoteFile))
		}

		s, w = lab(t)
		tie(w)
		x = withdraw(t, s, "q1", may, Keep{})
		withdraw(t, s, "q2", hers, Keep{})
		p = planned(t, s, x.Seq)
		s.fault = func(at string) {
			if at == "removed" {
				s.Sources["notes"] = nil
			}
		}
		_, e = erase(s, "e1", p, mayFile, quoteFile)
		if is(t, name+", nobody is there to ask", e, ErrUnknown); w.there(mayFile) || !w.there(quoteFile) {
			t.Error(name, "nobody is there to ask:", w.there(mayFile), w.there(quoteFile))
		}
		s.fault, s.Sources["notes"] = nil, silent{}
		out, e = erase(s, "e1", p, mayFile, quoteFile)
		if must(t, e); w.there(quoteFile) || out.state(quoteFile) != deleted {
			t.Error(name, "resumed:", w.there(quoteFile), out.state(quoteFile))
		}
	}
}

// A run that is about to start is traced by the same records as an archived one.
func TestS01_R18_08_Traced(t *testing.T) {
	t.Parallel()
	next := Run{ID: "next", Study: &t01, Inputs: []Input{{Path: "t.csv", SHA256: files.Hash([]byte("一张表"))}}}
	s, w := blank(t)
	w.made, w.fails = map[string][]refs.Ref{next.Inputs[0].SHA256: {may}}, "Trace"
	must(t, s.CheckRun(&t01, Rerun, next)) // nothing was ever recorded, so nobody is asked
	w.fails = ""
	withdraw(t, s, "q1", may, Keep{})
	is(t, "a table of it", s.CheckRun(&t01, Rerun, next), ErrRevoked)
	if len(next.Inputs[0].Of) != 0 {
		t.Error("the caller's run was changed")
	}
	w.mixed = true
	if e := s.CheckRun(&t01, Rerun, next); e != ErrStudy {
		t.Error("of two studies:", e)
	}
}
