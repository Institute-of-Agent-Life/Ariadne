package access

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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

// A round says the same as the store, and reads each record once.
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
	is(t, "the same round", o.Check(&t01, Original, Target{Capture: &junes}), nil)
	is(t, "the next one", s.Round().Check(&t01, Original, Target{Capture: &junes}), ErrRevoked)
}

// What could not be read is asked again.
func TestS01_R18_08_RoundFails(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"Run", "Contents"} {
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
