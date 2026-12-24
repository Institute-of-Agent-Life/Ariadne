package access

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (w *world) lose(rel string) {
	w.t.Helper()
	name := filepath.Join(w.dir, rel)
	_, e := os.Lstat(name)
	must(w.t, e)
	must(w.t, os.RemoveAll(name))
}

// What rests on two materials may only be used as both allow.
func TestS01_R18_08_TwoEnds(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	withdraw(t, s, "q1", may, Keep{Derived: true, Citation: true})
	must(t, s.Check(&t01, Derived, Target{Run: "r1"}))
	withdraw(t, s, "q2", june, Keep{Citation: true})
	e := s.Check(&t01, Derived, Target{Run: "r1"})
	var why *Revoked
	if !errors.As(e, &why) || len(why.Allowed) != 1 || why.Allowed[0] != Citation {
		t.Errorf("%+v", e)
	}
}

// The record of where an input came from counts, also when its content is new.
func TestS01_R18_08_RunOf(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	withdraw(t, s, "q1", may, Keep{})
	export := Input{Path: "a.csv", SHA256: files.Hash([]byte("an export")), Of: []refs.Ref{may}}
	is(t, "an export", s.CheckRun(&t01, Rerun, Run{Study: &t01, Inputs: []Input{export}}), ErrRevoked)
	export.Of = []refs.Ref{june}
	must(t, s.CheckRun(&t01, Rerun, Run{Study: &t01, Inputs: []Input{export}}))
}

func TestS01_R18_08_AlteredLog(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", may, Keep{})
	withdraw(t, s, "q2", june, Keep{})
	text := w.text(logFile)
	w.write(logFile, strings.Replace(text, `"keep_derived":false`, `"keep_derived":true`, 1))
	is(t, "another answer", s.Check(&t01, Derived, capture(mays)), ErrUnknown)
	w.write(logFile, text)
	is(t, "as it was", s.Check(&t01, Derived, capture(mays)), ErrRevoked)
	w.lose("work/" + endFile(t01))
	is(t, "nothing says where it ends", s.Check(&t01, Original, capture(junes)), ErrUnknown)
}

func TestS01_R18_08_EndShape(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", may, Keep{})
	sha := files.Hash([]byte(w.text(logFile)))
	for name, bad := range map[string]string{
		"no lines": `{"lines":0,"sha256":"` + sha + `","erasures":0}`, "less than none": `{"lines":1,"sha256":"` + sha + `","erasures":-1}`,
		"cut": `{"lines":1`, "empty": "",
	} {
		w.write(Place{inWork, endFile(t01)}, bad)
		is(t, name, s.Check(&t01, Original, capture(junes)), ErrUnknown)
	}
	w.write(Place{inWork, endFile(t01)}, `{"lines":1,"sha256":"`+sha+`","erasures":0}`)
	must(t, s.Check(&t01, Original, capture(junes)))
}

func TestS01_R18_08_ZeroClock(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	withdraw(t, s, "q1", may, Keep{})
	w.write(Place{inWork, "access/t01@synthetic/clock.json"}, `{"high_water":"0001-01-01T00:00:00Z"}`)
	is(t, "no time", s.Check(&t01, Original, capture(junes)), ErrUnknown)
}

// Nobody names the study of an old run, so all of them have to be known.
func TestS01_R18_08_LostFolder(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	w.write(Place{inRuns, "r5/run.json"}, "r5")
	w.runs["r5"] = Run{ID: "r5"}
	withdraw(t, s, "q1", may, Keep{})
	must(t, s.Check(nil, Original, Target{Run: "r5"}))
	w.lose("work/access")
	is(t, "an old run", s.Check(nil, Original, Target{Run: "r5"}), ErrUnknown)
	is(t, "the material", s.Check(&t01, Original, capture(mays)), ErrUnknown)
	_, e := s.PlanLocked(t01, 1)
	is(t, "the plan", e, ErrUnknown)
}

func TestS01_R18_08_LostRequest(t *testing.T) {
	t.Parallel()
	for _, lost := range []string{"", "/" + "intent.json"} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		p := planned(t, s, x.Seq)
		before := w.text(Place{inWork, endFile(t01)})
		_, e := erase(s, "e1", p, quoteFile)
		must(t, e)
		if w.lose("work/" + requestDir(t01, "e1") + lost); lost != "" {
			counted := w.text(Place{inWork, endFile(t01)})
			w.write(Place{inWork, endFile(t01)}, before) // also if nothing counted it
			is(t, "not counted", w.open().ResumeLocked(), refs.ErrDamaged)
			w.write(Place{inWork, endFile(t01)}, counted)
		}
		for range 2 { // asking does not make it right
			is(t, "the next start", w.open().ResumeLocked(), refs.ErrDamaged)
			_, e = s.PlanLocked(t01, x.Seq)
			is(t, "the plan", e, refs.ErrDamaged)
		}
		_, e = erase(s, "e1", p, mayFile)
		if is(t, "sent again", e, refs.ErrDamaged); !w.there(mayFile) {
			t.Error("more is gone")
		}
	}
}

// An answer that nothing bears out any more is not given again.
func TestS01_R18_08_LostLedger(t *testing.T) {
	t.Parallel()
	for i := range 3 {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		p := planned(t, s, x.Seq)
		first, e := erase(s, "e1", p, quoteFile, inputFile)
		must(t, e)
		if i == 0 {
			again, e := erase(w.open(), "e1", p, quoteFile, inputFile)
			if must(t, e); !reflect.DeepEqual(again, first) {
				t.Errorf("%+v, was %+v", again, first)
			}
			continue
		}
		name := []string{requestDir(t01, "e1") + "/files.json", "erasures/r1.json"}[i-1]
		w.lose("work/" + name)
		_, e = erase(w.open(), "e1", p, quoteFile, inputFile)
		is(t, name, e, refs.ErrDamaged)
		if w.there(Place{inWork, name}) {
			t.Error(name, "was made up again")
		}
		if x, e := s.Erased("r1"); i == 2 && (x != nil || e != nil) {
			t.Error("a run without its record is damaged", x, e)
		}
	}
}

func TestS01_R18_08_WrongLease(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(x *registration){
		"another name": func(x *registration) { x.ID = "lease-other" }, "another study": func(x *registration) { x.Study = &actual },
		"no needs":  func(x *registration) { x.Needs, x.Run = nil, &Run{} },
		"no places": func(x *registration) { x.Temps = nil }, "a published place": func(x *registration) { x.Temps[0].Place = product },
		"no content": func(x *registration) { x.Temps[0].Holds = "" },
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", june, Keep{})
		l := lease(t, s, capture(mays))
		w.write(draft, "合成副本")
		w.write(product, "已发布")
		must(t, l.file.Close())
		bad := l.x
		bad.Temps = append([]Temp{}, bad.Temps...)
		change(&bad)
		raw, e := json.Marshal(bad)
		must(t, e)
		// Its holder still lives, and then it does not.
		held, e := s.Work.OpenFile(l.name, os.O_RDWR, 0)
		must(t, e)
		must(t, errors.Join(held.Truncate(0), syscall.Flock(int(held.Fd()), syscall.LOCK_EX)))
		_, e = held.WriteAt(raw, 0)
		must(t, e)
		_, e = s.PlanLocked(t01, x.Seq)
		is(t, name+", alive", e, ErrUnknown)
		must(t, held.Close())
		_, e = s.PlanLocked(t01, x.Seq)
		if is(t, name, e, ErrUnknown); !w.there(draft) || !w.there(product) || !w.there(Place{inWork, l.name}) {
			t.Error(name, "was cleared")
		}

		// The same record beside content that was put aside.
		if name == "another study" || name == "a published place" {
			continue
		}
		s, w = lab(t)
		l = lease(t, s, capture(mays))
		w.write(draft, "合成副本")
		must(t, l.Close())
		x = withdraw(t, s, "q1", june, Keep{})
		must(t, s.save(s.Work, "quarantine/"+l.ID()+"/lease.json", bad))
		_, e = s.PlanLocked(t01, x.Seq)
		is(t, name+", aside", e, ErrUnknown)
	}
}

func TestS01_R18_08_LostQuarantineRecord(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	l := lease(t, s, capture(mays))
	w.write(Place{inRuns, draftIn.Path + "/out.txt"}, "合成结果")
	must(t, l.Close())
	x := withdraw(t, s, "q1", may, Keep{})
	verdict(t, planned(t, s, x.Seq), Place{inRuns, ".quarantine/" + l.ID() + "/1/out.txt"}, Erasable)
	w.lose("work/quarantine")
	_, e := s.PlanLocked(t01, x.Seq)
	is(t, "nobody knows what it is of", e, ErrUnknown)
}

type altered struct {
	*world
	change func(*Pin)
}

func (a altered) Pin(run string) (Pin, error) {
	x, e := a.world.Pin(run)
	a.change(&x)
	return x, e
}

// What nobody wrote down before the erasure could never be found out.
func TestS01_R18_08_PinIncomplete(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Pin){
		"another run": func(x *Pin) { x.SHA256 = files.Hash(nil) }, "status": func(x *Pin) { x.Status = "" }, "uses": func(x *Pin) { x.Uses = nil },
		"bindings": func(x *Pin) { x.Bindings = nil }, "results": func(x *Pin) { x.Results = []byte("null") },
		"ancestors": func(x *Pin) { x.Ancestors = nil }, "files": func(x *Pin) { x.Inventory = nil },
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		s.Archive = altered{w, change}
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		if is(t, name, e, ErrUnknown); !w.there(inputFile) || w.there(Place{inWork, "access/t01@synthetic/erasures"}) {
			t.Error(name, "went on")
		}
	}
}

func TestS01_R18_08_WrongIntent(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(it *intent){
		"of another request": func(it *intent) { it.RequestID = "e2" },
		"another file":       func(it *intent) { it.Items[0].Place = bothFile },
		"not erasable":       func(it *intent) { it.Items[0].Verdict = Shared },
		"nobody":             func(it *intent) { it.By = refs.Assistant("j", "s") },
		"nothing":            func(it *intent) { it.Items = []Item{} },
		"no runs":            func(it *intent) { it.Runs = nil },
		"no bases":           func(it *intent) { it.Bases = nil },
	} {
		s, w := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		interrupt(t, s, "wrote intent.json", 1, func() { erase(s, "e1", planned(t, s, x.Seq), mayFile) })
		dir := requestDir(t01, "e1")
		it, e := s.intent(dir)
		must(t, e)
		change(it)
		must(t, s.save(s.Work, dir+"/intent.json", it))
		if is(t, name, w.open().ResumeLocked(), refs.ErrDamaged); !w.there(mayFile) || !w.there(bothFile) {
			t.Error(name, "was carried out")
		}
		if w.there(Place{inWork, requestDir(t01, "e2")}) || w.there(Place{inWork, dir + "/files.json"}) {
			t.Error(name, "was begun")
		}
	}
}

// Work that began after the decision can still publish a copy.
func TestS01_R18_08_ResumeInFlight(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	interrupted(t, s, planned(t, s, x.Seq), mayFile)
	w.jobs = []Flight{{Kind: "job", ID: "j1"}}
	var busy *InFlightError
	if e := w.open().ResumeLocked(); !errors.As(e, &busy) || !w.there(mayFile) {
		t.Error("went on:", e)
	}
	w.jobs = nil
	must(t, w.open().ResumeLocked())
	if w.there(mayFile) {
		t.Error("did not go on")
	}
}

func TestS01_R18_08_WrongLedger(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(x *Erasure){
		"an event lost": func(x *Erasure) { x.Events = x.Events[1:] }, "never chosen": func(x *Erasure) { x.Planned = []Planned{} },
		"another file": func(x *Erasure) { x.Events[1].Place = tableFile }, "another run": func(x *Erasure) { x.Run = "r2" },
		"no list of events": func(x *Erasure) { x.Events = nil },
	} {
		s, _ := lab(t)
		x := withdraw(t, s, "q1", may, Keep{})
		_, e := erase(s, "e1", planned(t, s, x.Seq), inputFile)
		must(t, e)
		old, e := s.erasure("r1")
		must(t, e)
		change(old)
		must(t, s.save(s.Work, "erasures/r1.json", old))
		_, e = s.Erased("r1")
		is(t, name, e, refs.ErrDamaged)
		is(t, name+", rerun", s.Check(&t01, Rerun, Target{Run: "r1"}), ErrRevoked)
		_, e = s.RestoreLocked(t01, refs.Researcher(), RestoreRequest{"q2", x.Seq})
		must(t, e)
		is(t, name+", rerun later", s.Check(&t01, Rerun, Target{Run: "r1"}), ErrUnknown)
	}
	s, _ := lab(t)
	must(t, s.save(s.Work, baseName("r2"), BasePin{Run: "r1", Base: "r0"}))
	_, e := s.Base("r2")
	is(t, "of another run", e, refs.ErrDamaged)
}
