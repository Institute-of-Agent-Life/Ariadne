package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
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
	if must(t, e); old.State != Gap || old.Pin.SHA256 != w.runs["r1"].SHA256 || old.Status != "succeeded" || string(old.Uses) != `[1]` || string(old.Bindings) != `[{"proposal":"p"}]` {
		t.Fatalf("%+v", old)
	}
	base, e := s.Bases("r2")
	if must(t, e); !slices.Equal(base, []BasePin{{"r2", "r1", old.Pin.SHA256, 7, old.Commands}}) {
		t.Errorf("%+v", base)
	}
	if none, e := s.Bases("r1"); none != nil || e != nil {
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
	if old, _ = s.Erased("r1"); old.State != Gap {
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
			if old, e := next.Erased("r1"); old.State != Gap || e != nil {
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
		"the content":    {func(_ *Store, w *world) { w.write(mayFile, "改过\n") }, changed},
		"taken away":     {func(_ *Store, w *world) { os.Remove(w.name(mayFile)) }, deleted},
		"its folder too": {func(_ *Store, w *world) { os.RemoveAll(filepath.Dir(w.name(mayFile))) }, deleted},
		"needed again":   {func(_ *Store, w *world) { w.holders[mayFile] = []refs.Ref{may, june} }, nowShared},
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
		var got loose
		must(t, s.kept(requestDir(t01, "e1")+"/files.json", &got))
		if last := got.Events[len(got.Events)-1]; last.State != c.want || w.there(mayFile) != (c.want != deleted) || c.want != deleted && w.text(mayFile) != text {
			t.Errorf("%s: %s, want %s", name, last.State, c.want)
		}
		_, e := s.history()
		must(t, e)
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
	explained := func(name string, s *Store, run, want string) {
		t.Helper()
		if x, e := s.Erased(run); e != nil || x.State != want {
			t.Errorf("%s: %s %v, want %s", name, x.State, e, want)
		}
	}
	s, w, p := start()
	explained("whole", s, "r1", Untouched)
	must(t, os.Remove(w.name(tableFile)))
	explained("a file lost without a record", s, "r1", Untouched)

	s, w, p = start()
	_, e := erase(s, "e1", p, inputFile)
	must(t, e)
	explained("one file", s, "r1", Gap)
	explained("another run", s, "r2", Untouched)
	must(t, os.Remove(w.name(tableFile)))
	explained("one more is lost", s, "r1", Damaged)

	for _, at := range []Place{inputFile, recordFile} {
		s, w, p = start()
		_, e = erase(s, "e1", p, at)
		must(t, e)
		explained("the only one", s, "r1", Gap)
		w.write(recordFile, "别的")
		explained("another record", s, "r1", Damaged)
	}

	// Chosen, but the file was not what it should be.
	s, w, p = start()
	interrupt(t, s, "wrote r1.json", 2, func() { erase(s, "e1", p, tableFile) })
	w.write(tableFile, "改过")
	must(t, w.open().ResumeLocked())
	explained("not erased", s, "r1", Damaged)
	must(t, os.Remove(w.name(tableFile)))
	explained("lost later", s, "r1", Damaged)

	s, _, p = start()
	_, e = erase(s, "e1", p, inputFile)
	must(t, e)
	raw, e := s.Work.ReadFile("erasures/r1.json")
	must(t, e)
	must(t, s.Work.WriteFile("erasures/r1.json", raw[:len(raw)/2], 0600))
	if x, e := s.Erased("r1"); x.State != Damaged || e == nil {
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
	if must(t, e); old.State != Gap || len(old.Planned) != 3 || len(old.Events) != 6 || old.Status != "succeeded" {
		raw, _ := json.Marshal(old)
		t.Fatalf("%s", raw)
	}
	for i, v := range old.Events {
		if v.Seq != i+1 {
			t.Error(v)
		}
	}
	if !slices.ContainsFunc(old.Events, func(v Event) bool {
		return v.Request == Request{t01, "e1"} && v.Place == inputFile && v.State == deleted
	}) {
		t.Error("the first erasure is not on record any more")
	}
}

// The last look at a file comes after everything is written down.
func TestS01_R18_08_ChangedAtTheLastMoment(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(w *world) error{
		"the content": func(w *world) error { w.write(mayFile, "新的内容\n"); return nil },
		"another file": func(w *world) error {
			return errors.Join(os.Remove(w.name(mayFile)), os.WriteFile(w.name(mayFile), []byte("新的内容\n"), 0600))
		},
		"its folder": func(w *world) error {
			dir := filepath.Dir(w.name(mayFile))
			return errors.Join(os.Rename(dir, dir+"-old"), os.Mkdir(dir, 0700), os.WriteFile(w.name(mayFile), []byte("新的内容\n"), 0600))
		},
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		p, n := planned(t, s, x.Seq), 0
		s.fault = func(at string) {
			if at == "wrote files.json" {
				if n++; n == 2 {
					must(t, change(w))
				}
			}
		}
		out, e := erase(s, "e1", p, mayFile)
		if must(t, e); out.state(mayFile) != changed || w.text(mayFile) != "新的内容\n" {
			t.Errorf("%s: %s, %q", name, out.state(mayFile), w.text(mayFile))
		}
	}
}

// Somebody can begin to need a file while the ones before it are erased.
func TestS01_R18_08_NeededMeanwhile(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(s *Store, w *world){
		"needed": func(_ *Store, w *world) {
			for _, at := range []Place{mayFile, quoteFile} {
				w.holders[at] = append(w.holders[at], june)
			}
		},
		"nobody can tell": func(_ *Store, w *world) { w.fails = "Holders" },
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		s.fault = func(at string) {
			if at == "removed" {
				change(s, w)
			}
		}
		out, e := erase(s, "e1", planned(t, s, x.Seq), mayFile, quoteFile)
		if w.there(mayFile) == w.there(quoteFile) {
			t.Error(name, "both or none are gone")
		}
		if name == "needed" {
			left := map[bool]Place{true: mayFile, false: quoteFile}[w.there(mayFile)]
			if must(t, e); out.state(left) != nowShared {
				t.Error(out.state(left))
			}
		} else {
			is(t, name, e, ErrUnknown)
		}
	}
}

// A run needs to know of each erased run that it was derived from, not only of
// the last one.
func TestS01_R18_08_Ancestors(t *testing.T) {
	t.Parallel()
	start := func() (*Store, *world, *Plan) {
		s, w := lab(t)
		sha := w.write(Place{inRuns, "r3/run.json"}, "r3")
		w.runs["r3"] = Run{ID: "r3", SHA256: sha, Study: &t01, Base: "r2"}
		w.rests(second, refs.Ref{Study: t01, Kind: "run", ID: "r3"}, Derived)
		x := withdraw(t, s, "q1", may, Keep{})
		return s, w, planned(t, s, x.Seq)
	}
	of := func(s *Store, run string) (out []string) {
		list, e := s.Bases(run)
		must(t, e)
		for _, b := range list {
			out = append(out, b.Base)
		}
		return out
	}
	s, _, p := start()
	_, e := erase(s, "e1", p, tableFile)
	must(t, e)
	if a, b := of(s, "r2"), of(s, "r3"); !slices.Equal(a, []string{"r1"}) || !slices.Equal(b, []string{"r1"}) {
		t.Error(a, b)
	}
	_, e = erase(s, "e2", planned(t, s, p.Seq), childFile)
	must(t, e)
	if a, b := of(s, "r2"), of(s, "r3"); !slices.Equal(a, []string{"r1"}) || !slices.Equal(b, []string{"r1", "r2"}) {
		t.Error(a, b)
	}

	// What is on record already says something else.
	s, w, p := start()
	must(t, s.keep(baseName("r3"), &bases{Run: "r3", Erased: []BasePin{{"r3", "r1", named("x", "x").SHA256, 7, named("x", "x").SHA256}}}))
	_, e = erase(s, "e1", p, tableFile)
	if is(t, "another base", e, refs.ErrDamaged); !w.there(tableFile) || w.there(Place{inWork, requestDir(t01, "e1")}) {
		t.Error("it was begun")
	}
	s, w, p = start()
	_, e = erase(s, "e1", p, inputFile)
	must(t, e)
	x := w.runs["r1"]
	x.Outputs = nil
	w.runs["r1"] = x
	_, e = erase(s, "e2", planned(t, s, p.Seq), tableFile)
	if is(t, "another run", e, ErrUnknown); !w.there(tableFile) {
		t.Error("it is gone")
	}
	s, w, p = start()
	s.Archive = altered{w, func(x *Pin) { x.Ancestors = append(x.Ancestors, Ancestor{"r0", files.Hash(nil)}) }}
	_, e = erase(s, "e1", p, childFile)
	if is(t, "another line", e, ErrUnknown); !w.there(childFile) {
		t.Error("it is gone")
	}
}

// Two studies can give a request the same id.
func TestS01_R18_08_SameRequestID(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	other := refs.Study{ID: "t02", Synthetic: true}
	batch := refs.Ref{Study: other, Kind: kindBatch, ID: "b2"}
	x, y := withdraw(t, s, "q1", may, Keep{}), withdraw(t, s, "q1", batch, Keep{})
	w.rests(batch, first, Derived)
	interrupt(t, s, "wrote r1.json", 1, func() { erase(s, "e1", planned(t, s, x.Seq), tableFile) })
	w.holders[tableFile] = []refs.Ref{first, june}
	must(t, w.open().ResumeLocked())
	w.holders[tableFile] = []refs.Ref{first}
	p, e := s.PlanLocked(other, y.Seq)
	must(t, e)
	out, e := s.EraseLocked(other, refs.Researcher(), EraseRequest{"e1", y.Seq, p.SHA256, choose(p, tableFile)})
	if must(t, e); out.state(tableFile) != deleted || w.there(tableFile) {
		t.Error(out.state(tableFile))
	}
	old, e := s.Erased("r1")
	if must(t, e); old.State != Gap || len(old.Planned) != 2 {
		t.Errorf("%+v", old)
	}
}

// Files that nobody erased and that are not as they were are damage, whatever was
// erased beside them.
func TestS01_R18_08_ChangedBesideErased(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(w *world) error{
		"a file": func(w *world) error { w.write(tableFile, "改过"); return nil },
		"a folder": func(w *world) error {
			return errors.Join(os.Remove(w.name(tableFile)), os.Mkdir(w.name(tableFile), 0700))
		},
		"a link": func(w *world) error {
			return errors.Join(os.Remove(w.name(tableFile)), os.Symlink(w.name(mayFile), w.name(tableFile)))
		},
		"it is back":  func(w *world) error { w.write(inputFile, "合成五月\n"); return nil },
		"the record":  func(w *world) error { w.write(recordFile, "别的"); return nil },
		"the archive": func(w *world) error { return os.RemoveAll(filepath.Join(w.dir, "runs/r1")) },
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		must(t, e)
		must(t, change(w))
		if old, e := s.Erased("r1"); old.State != Damaged || e != nil {
			t.Error(name, old.State, e)
		}
		_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
		must(t, e)
		w.fails = "Run"
		for _, id := range []string{"r1", "r2"} {
			is(t, name+", "+id, s.Check(&t01, Rerun, Target{Run: id}), ErrUnknown)
		}
		w.fails = ""
		is(t, name+", rerun", s.CheckRun(&t01, Rerun, Run{Study: &t01, Base: "r2"}), ErrUnknown)
	}

	// The record is about another file than the archive had.
	s, _ := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
	must(t, e)
	old, e := s.erasure("r1")
	must(t, e)
	old.Planned[0].SHA256, old.Events[0].SHA256, old.Events[1].SHA256 = old.Pin.SHA256, old.Pin.SHA256, old.Pin.SHA256
	must(t, s.keep(erasureName("r1"), old))
	if old, e := s.Erased("r1"); old.State != Damaged || e != nil {
		t.Error("another content", old.State, e)
	}

	// It was only chosen, and nothing of it is gone yet.
	s, w := lab(t)
	x = withdraw(t, s, "q1", may, Keep{})
	interrupt(t, s, "wrote r1.json", 1, func() { erase(s, "e1", planned(t, s, x.Seq), inputFile) })
	_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
	must(t, e)
	must(t, s.Check(&t01, Rerun, Target{Run: "r1"}))
	w.fails = "Run"
	is(t, "only chosen", s.Check(&t01, Original, Target{Run: "r1"}), ErrUnknown)
}

// Nothing is written before all that is needed is there.
func TestS01_R18_08_Unwired(t *testing.T) {
	t.Parallel()
	acts := map[string]func(*Store) error{
		"license": func(s *Store) error {
			_, e := s.LicenseLocked(t01, refs.Researcher(), LicenseRequest{RequestID: "a", Subject: about(june), Basis: "x"})
			return e
		},
		"revoke": func(s *Store) error {
			_, e := s.RevokeLocked(t01, refs.Researcher(), RevokeRequest{RequestID: "a", Subject: about(june)})
			return e
		},
		"license a run": func(s *Store) error {
			_, e := s.LicenseLocked(t01, refs.Researcher(), LicenseRequest{RequestID: "a", Subject: about(first), Basis: "x"})
			return e
		},
		"revoke a run": func(s *Store) error {
			_, e := s.RevokeLocked(t01, refs.Researcher(), RevokeRequest{RequestID: "a", Subject: about(first)})
			return e
		},
		"restore": func(s *Store) error {
			_, e := s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"a", 1})
			return e
		},
		"log":     func(s *Store) error { _, e := s.LogLocked(t01); return e },
		"check":   func(s *Store) error { return s.Check(&t01, Original, capture(junes)) },
		"run":     func(s *Store) error { return s.CheckRun(&t01, Rerun, Run{Study: &t01}) },
		"version": func(s *Store) error { _, e := s.CheckVersion(&t01, Original, junes); return e },
		"study":   func(s *Store) error { _, e := s.Study("r1"); return e },
		"begin": func(s *Store) error {
			_, e := s.BeginLocked(LeaseRequest{Kind: "run", Study: &t01, Needs: []Need{{Copy, capture(junes)}}})
			return e
		},
		"sweep": func(s *Store) error { _, e := s.SweepLocked(); return e },
		"mark":  (*Store).MarkLocked,
		"plan":  func(s *Store) error { _, e := s.PlanLocked(t01, 1); return e },
		"erase": func(s *Store) error {
			_, e := s.EraseLocked(t01, refs.Researcher(), EraseRequest{"a", 1, "x", []string{"x"}})
			return e
		},
		"resume": (*Store).ResumeLocked,
		"erased": func(s *Store) error { _, e := s.Erased("r1"); return e },
		"bases":  func(s *Store) error { _, e := s.Bases("r1"); return e },
	}
	all := slices.Sorted(maps.Keys(acts))
	origins := []string{"license a run", "revoke a run", "check", "run", "version", "study", "begin", "plan", "erase", "resume"}
	for name, c := range map[string]struct {
		take func(*Store)
		who  []string
	}{
		"work":    {func(s *Store) { s.Work = nil }, all},
		"runs":    {func(s *Store) { s.Runs = nil }, []string{"check", "run", "version", "begin", "sweep", "mark", "plan", "erase", "resume", "erased"}},
		"origins": {func(s *Store) { s.Origins = nil }, origins},
		"hold":    {func(s *Store) { s.Hold = nil }, []string{"plan", "erase", "resume"}},
		"jobs":    {func(s *Store) { s.Jobs = nil }, []string{"plan", "erase", "resume"}},
		"archive": {func(s *Store) { s.Archive = nil }, []string{"erase"}},
	} {
		for _, act := range c.who {
			s, w := lab(t)
			withdraw(t, s, "q1", may, Keep{})
			until := day.Add(time.Hour)
			permit(t, s, "q2", june, &until, Keep{})
			w.now = until // so that there is something to write down
			before := w.listing()
			c.take(s)
			if is(t, name+", "+act, acts[act](s), ErrUnwired); w.listing() != before {
				t.Error(name, act, "left something")
			}
		}
	}
}

// listing tells every file with its content.
func (w *world) listing() string {
	var out strings.Builder
	must(w.t, filepath.WalkDir(w.dir, func(name string, d fs.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			raw, _ := os.ReadFile(name)
			fmt.Fprintf(&out, "%s %q\n", name, raw)
		}
		return e
	}))
	return out.String()
}
