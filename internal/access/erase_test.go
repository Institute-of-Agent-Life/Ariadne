package access

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func choose(p *Plan, list ...Place) []string {
	out := []string{}
	for _, at := range list {
		out = append(out, p.at(at).ID)
	}
	return out
}

func erase(s *Store, request string, p *Plan, list ...Place) (*Erased, error) {
	return s.EraseLocked(t01, refs.Researcher(), EraseRequest{request, p.Seq, p.SHA256, choose(p, list...)})
}

func (x *Erased) state(at Place) string {
	for _, i := range x.Items {
		if i.Place == at {
			return i.State
		}
	}
	return ""
}

var chosenFiles = []Place{recordFile, listFile, mayFile, quoteFile, inputFile, tableFile}

func TestS01_R18_08_Erase(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	out, e := erase(s, "e1", p, chosenFiles...)
	must(t, e)
	for _, at := range chosenFiles {
		if w.there(at) || out.state(at) != deleted {
			t.Error(at.Path, out.state(at))
		}
	}
	for _, at := range []Place{bothFile, mixedFile, otherFile, scriptFile, childFile} {
		if !w.there(at) {
			t.Error("not chosen, but gone:", at.Path)
		}
	}
	again, e := erase(w.open(), "e1", p, chosenFiles...)
	if must(t, e); !reflect.DeepEqual(again, out) {
		t.Errorf("%+v", again)
	}
	_, e = erase(s, "e1", p, mayFile)
	is(t, "the same request for less", e, refs.ErrConflict)
	_, e = erase(s, "e2", p, mayFile)
	is(t, "the list is another one now", e, ErrStale)
	if i := planned(t, s, x.Seq).at(mayFile); i.ID != "" {
		t.Error("still listed:", i)
	}
	is(t, "still withdrawn", s.Check(&t01, Original, capture(mays)), ErrRevoked)
	is(t, "the run", s.Check(&t01, Original, Target{Run: "r1"}), ErrRevoked)

	// What the accounts and the derived run need was written down.
	old, e := s.Erased("r1")
	if must(t, e); old == nil || old.Pin.SHA256 != w.runs["r1"].SHA256 || old.Status != "succeeded" || string(old.Uses) != `[1]` || string(old.Bindings) != `[{"proposal":"p"}]` {
		t.Fatalf("%+v", old)
	}
	base, e := s.Base("r2")
	if must(t, e); base == nil || base.Base != "r1" || base.SHA256 != old.Pin.SHA256 || base.GapExit != 7 || base.Commands != old.Commands {
		t.Errorf("%+v", base)
	}
	if none, e := s.Base("r1"); none != nil || e != nil {
		t.Error(none, e)
	}
	// It cannot come back, only the permission can.
	_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
	must(t, e)
	must(t, s.Check(&t01, Original, Target{Run: "r1"}))
	for _, id := range []string{"r1", "r2"} {
		is(t, "build on "+id, s.Check(&t01, Rerun, Target{Run: id}), ErrErased)
		is(t, "derive from "+id, s.CheckRun(&t01, Rerun, Run{Base: id}), ErrErased)
	}
	if old, _ = s.Erased("r1"); old == nil {
		t.Error("the gap is not explained any more")
	}
}

// After any interruption the same request, or the next start, comes to the same end.
func TestS01_R18_08_EraseInterrupted(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	list, steps := planned(t, s, x.Seq), 0
	s.fault = func(string) { steps++ }
	want, e := erase(s, "e1", list, chosenFiles...)
	must(t, e)
	if steps < 3*len(chosenFiles) {
		t.Fatal("steps:", steps)
	}
	for n := 1; n <= steps; n++ {
		for _, resume := range []bool{false, true} {
			s, w = lab(t)
			withdraw(t, s, "q1", may, Keep{})
			p := planned(t, s, x.Seq)
			left, last := n, ""
			s.fault = func(at string) {
				if left--; left == 0 {
					last = at
					panic(stopped{})
				}
			}
			func() {
				defer func() { _ = recover().(stopped) }()
				erase(s, "e1", p, chosenFiles...)
			}()
			next := w.open()
			if resume {
				must(t, next.ResumeLocked())
				if w.there(mayFile) {
					t.Fatalf("step %d (%s): the next start did not go on", n, last)
				}
			}
			got, e := erase(next, "e1", p, chosenFiles...)
			if e != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("step %d (%s): %+v, %v", n, last, got, e)
			}
			for _, at := range chosenFiles {
				if w.there(at) {
					t.Fatalf("step %d (%s): %s is still there", n, last, at.Path)
				}
			}
			if !w.there(bothFile) || !w.there(otherFile) || !w.there(scriptFile) {
				t.Fatalf("step %d (%s): too much is gone", n, last)
			}
			if old, e := next.Erased("r1"); old == nil || e != nil {
				t.Fatalf("step %d (%s): %v", n, last, e)
			}
		}
	}
}

// interrupted erases until the first file is about to go.
func interrupted(t *testing.T, s *Store, p *Plan, list ...Place) {
	t.Helper()
	interrupt(t, s, "wrote files.json", 2, func() { erase(s, "e1", p, list...) })
}

func TestS01_R18_08_ChangedSince(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*Store, *world)
		want   string
	}{
		"the content":  {func(_ *Store, w *world) { w.write(mayFile, "改过\n") }, changed},
		"taken away":   {func(_ *Store, w *world) { os.Remove(w.name(mayFile)) }, deleted},
		"needed again": {func(_ *Store, w *world) { w.holders[mayFile] = []refs.Ref{may, june} }, nowShared},
		"permitted again": {func(s *Store, _ *world) {
			_, e := s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", 1})
			must(t, e)
		}, nowShared},
		"nothing": {func(*Store, *world) {}, deleted},
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		interrupted(t, s, planned(t, s, x.Seq), mayFile)
		c.change(s, w)
		text := w.text(mayFile)
		must(t, w.open().ResumeLocked())
		var got ledger
		must(t, load(s.Work, requestDir(t01, "e1")+"/files.json", &got))
		if last := got.Events[len(got.Events)-1]; last.State != c.want || w.there(mayFile) != (c.want != deleted) || c.want != deleted && w.text(mayFile) != text {
			t.Errorf("%s: %s, want %s", name, last.State, c.want)
		}
	}
	// It was changed before its turn came.
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	p := planned(t, s, x.Seq)
	interrupt(t, s, "wrote intent.json", 1, func() { erase(s, "e1", p, mayFile) })
	w.write(mayFile, "改过\n")
	out, e := erase(w.open(), "e1", p, mayFile)
	if must(t, e); out.state(mayFile) != changed || !w.there(mayFile) {
		t.Error("before its turn:", out.state(mayFile))
	}
	// A source that cannot answer is no reason to call the file needed.
	s, w = lab(t)
	x = withdraw(t, s, "q1", may, Keep{})
	interrupted(t, s, planned(t, s, x.Seq), mayFile)
	next := w.open()
	next.Sources["notes"] = nil
	is(t, "a source is missing", next.ResumeLocked(), ErrUnknown)
	if !w.there(mayFile) {
		t.Error("it is gone")
	}
	must(t, w.open().ResumeLocked())
	if w.there(mayFile) {
		t.Error("it is still there")
	}
}

func TestS01_R18_08_EraseRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*Store, *world, *EraseRequest)
		want   error
	}{
		"another list":     {func(_ *Store, _ *world, q *EraseRequest) { q.Plan = named("x", "x").SHA256 }, ErrStale},
		"a new withdrawal": {func(s *Store, _ *world, _ *EraseRequest) { withdraw(t, s, "q2", june, Keep{}) }, ErrStale},
		"not in the list":  {func(_ *Store, _ *world, q *EraseRequest) { q.Items = append(q.Items, "f-x") }, ErrChoice},
		"nothing chosen":   {func(_ *Store, _ *world, q *EraseRequest) { q.Items = nil }, refs.ErrInvalid},
		"no such end":      {func(_ *Store, _ *world, q *EraseRequest) { q.Seq = 7 }, refs.ErrNotFound},
		"no locks":         {func(s *Store, _ *world, _ *EraseRequest) { s.Hold = nil }, ErrUnwired},
		"no jobs":          {func(s *Store, _ *world, _ *EraseRequest) { s.Jobs = nil }, ErrUnwired},
		"no archive":       {func(s *Store, _ *world, _ *EraseRequest) { s.Archive = nil }, ErrUnwired},
		"no pin":           {func(_ *Store, w *world, _ *EraseRequest) { w.fails = "Pin" }, ErrUnknown},
		"jobs do not say":  {func(_ *Store, w *world, _ *EraseRequest) { w.fails = "InFlight" }, ErrUnknown},
		"a job on another withdrawal": {func(s *Store, w *world, q *EraseRequest) {
			y := withdraw(t, s, "q2", june, Keep{})
			w.jobs = []Flight{{"job", "j1", []Target{capture(junes)}, &t01}}
			p, e := s.PlanLocked(t01, y.Seq-1)
			must(t, e)
			q.Plan = p.SHA256
		}, new(InFlightError)},
		"a live lease": {func(s *Store, _ *world, _ *EraseRequest) { lease(t, s, capture(junes)) }, new(InFlightError)},
		"a job on it": {func(_ *Store, w *world, _ *EraseRequest) {
			w.jobs = []Flight{{"job", "j1", []Target{{Run: "r2"}}, &t01}}
		}, new(InFlightError)},
		"a job that is mum": {func(_ *Store, w *world, _ *EraseRequest) { w.jobs = []Flight{{Kind: "job", ID: "j1"}} }, new(InFlightError)},
		"an unknown target": {func(_ *Store, w *world, _ *EraseRequest) {
			w.jobs = []Flight{{"job", "j1", []Target{{Run: "none"}}, nil}}
		}, new(InFlightError)},
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		p := planned(t, s, x.Seq)
		q := EraseRequest{"e1", x.Seq, p.SHA256, choose(p, chosenFiles...)}
		c.change(s, w, &q)
		_, e := s.EraseLocked(t01, refs.Researcher(), q)
		if _, busy := c.want.(*InFlightError); busy {
			var got *InFlightError
			if !errors.As(e, &got) || len(got.Flights) != 1 {
				t.Errorf("%s: %v", name, e)
			}
		} else {
			is(t, name, e, c.want)
		}
		for _, at := range chosenFiles {
			if !w.there(at) {
				t.Error(name, at.Path, "is gone")
			}
		}
		if w.there(Place{inWork, "erasures"}) || w.there(Place{inWork, "access/t01@synthetic/erasures"}) {
			t.Error(name, "left a record")
		}
	}
	// A job on something else does not stand in the way.
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	w.jobs = []Flight{{"job", "j1", []Target{capture(junes)}, &t01}}
	_, e := erase(s, "e1", planned(t, s, x.Seq), mayFile)
	must(t, e)
}

func TestS01_R18_08_Links(t *testing.T) {
	t.Parallel()
	outside := func(t *testing.T) string {
		name := filepath.Join(t.TempDir(), "may.csv")
		must(t, os.WriteFile(name, []byte("合成五月\n"), 0600))
		return name
	}
	for name, change := range map[string]func(w *world, target string) error{
		"the file": func(w *world, target string) error {
			return errors.Join(os.Remove(w.name(mayFile)), os.Symlink(target, w.name(mayFile)))
		},
		"its folder": func(w *world, target string) error {
			dir := filepath.Dir(w.name(mayFile))
			return errors.Join(os.Rename(dir, dir+"-old"), os.Symlink(filepath.Dir(target), dir))
		},
		"a second name": func(w *world, target string) error {
			return errors.Join(os.Remove(target), os.Link(w.name(mayFile), target))
		},
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		p := planned(t, s, x.Seq)
		target := outside(t)
		must(t, change(w, target))
		_, e := erase(s, "e0", p, mayFile)
		is(t, name, e, ErrStale)
		verdict(t, planned(t, s, x.Seq), mayFile, Unsure)

		s, w = lab(t)
		x = withdraw(t, s, "q1", may, Keep{})
		target = outside(t)
		interrupted(t, s, planned(t, s, x.Seq), mayFile)
		must(t, change(w, target))
		must(t, w.open().ResumeLocked())
		if raw, _ := os.ReadFile(target); string(raw) != "合成五月\n" || !w.there(mayFile) {
			t.Error(name, "was followed")
		}
	}
}

func TestS01_R18_08_ErasedOrDamaged(t *testing.T) {
	t.Parallel()
	start := func() (*Store, *world, *Plan) {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		return s, w, planned(t, s, x.Seq)
	}
	explained := func(name string, s *Store, run string, want bool) {
		t.Helper()
		if x, e := s.Erased(run); e != nil || (x != nil) != want {
			t.Errorf("%s: %v %v", name, x != nil, e)
		}
	}
	s, w, p := start()
	explained("whole", s, "r1", false)
	must(t, os.Remove(w.name(tableFile)))
	explained("a file lost without a record", s, "r1", false)

	s, w, p = start()
	_, e := erase(s, "e1", p, inputFile)
	must(t, e)
	explained("one file", s, "r1", true)
	explained("another run", s, "r2", false)
	must(t, os.Remove(w.name(tableFile)))
	explained("one more is lost", s, "r1", false)

	for _, at := range []Place{inputFile, recordFile} {
		s, w, p = start()
		_, e = erase(s, "e1", p, at)
		must(t, e)
		explained("the only one", s, "r1", true)
		w.write(recordFile, "别的")
		explained("another record", s, "r1", false)
	}

	// Chosen, but the file was not what it should be.
	s, w, p = start()
	interrupt(t, s, "wrote r1.json", 2, func() { erase(s, "e1", p, tableFile) })
	w.write(tableFile, "改过")
	must(t, w.open().ResumeLocked())
	explained("not erased", s, "r1", false)
	must(t, os.Remove(w.name(tableFile)))
	explained("lost later", s, "r1", false)

	s, _, p = start()
	_, e = erase(s, "e1", p, inputFile)
	must(t, e)
	raw, e := s.Work.ReadFile("erasures/r1.json")
	must(t, e)
	must(t, s.Work.WriteFile("erasures/r1.json", raw[:len(raw)/2], 0600))
	if x, e := s.Erased("r1"); x != nil || e == nil {
		t.Error("a damaged record explains it", e)
	}
	_, e = s.Erased("../r1")
	is(t, "name", e, refs.ErrInvalid)
}

// The record of a run only grows.
func TestS01_R18_08_ErasedTwice(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	x := withdraw(t, s, "q1", may, Keep{Derived: true})
	p := planned(t, s, x.Seq)
	verdict(t, p, recordFile, Retained)
	verdict(t, p, listFile, Retained)
	verdict(t, p, childFile, Retained)
	_, e := erase(s, "e1", p, inputFile)
	must(t, e)
	_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
	must(t, e)
	y := withdraw(t, s, "q3", may, Keep{})
	_, e = erase(s, "e2", planned(t, s, y.Seq), tableFile, recordFile)
	must(t, e)
	old, e := s.Erased("r1")
	if must(t, e); old == nil || len(old.Planned) != 3 || len(old.Events) != 6 || old.Status != "succeeded" {
		raw, _ := json.Marshal(old)
		t.Fatalf("%s", raw)
	}
	for i, v := range old.Events {
		if v.Seq != i+1 {
			t.Error(v)
		}
	}
	if !slices.ContainsFunc(old.Events, func(v Event) bool { return v.Request == "e1" && v.Place == inputFile && v.State == deleted }) {
		t.Error("the first erasure is not on record any more")
	}
}
