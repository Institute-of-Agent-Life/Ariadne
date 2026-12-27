package access

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	files "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	draft   = Place{inWork, "egress/.tmp-e1"}
	product = Place{inWork, "egress/e1"}
	draftIn = Place{inRuns, ".tmp-r9"}
)

func lease(t testing.TB, s *Store, needs ...Target) *Lease {
	t.Helper()
	q := LeaseRequest{Kind: "egress", Study: &t01, Temps: []Temp{{draft, "copy"}, {draftIn, "derived"}}}
	for _, x := range needs {
		q.Needs = append(q.Needs, Need{Copy, x})
	}
	l, e := s.BeginLocked(q)
	must(t, e)
	t.Cleanup(func() { runtime.KeepAlive(l) }) // or the collector ends it
	return l
}

func leasesLeft(w *world) int {
	list, _ := os.ReadDir(filepath.Join(w.dir, "work/access/t01@synthetic/leases"))
	return len(list)
}

func TestS01_R18_08_Lease(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	l := lease(t, s, capture(mays))
	w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
	live, e := w.open().SweepLocked()
	if must(t, e); len(live) != 1 || live[0].ID != l.ID() || !w.there(draft) {
		t.Fatal("a live holder was cleared", live)
	}
	must(t, l.PublishLocked(func() error { return s.Work.Rename(draft.Path, product.Path) }))
	must(t, l.Close())
	must(t, l.Close())
	if !w.there(product) || leasesLeft(w) != 0 || w.there(Place{inWork, "quarantine"}) {
		t.Error("it did not end cleanly")
	}
	is(t, "after its end", l.PublishLocked(func() error { t.Error("published"); return nil }), refs.ErrInvalid)

	withdraw(t, s, "q1", may, Keep{})
	_, e = s.BeginLocked(LeaseRequest{Kind: "egress", Study: &t01, Needs: []Need{{Copy, capture(mays)}}})
	is(t, "start after a withdrawal", e, ErrRevoked)
	_, e = s.BeginLocked(LeaseRequest{Kind: "run", Study: &t01, Run: new(w.runs["r1"])})
	is(t, "start a run after it", e, ErrRevoked)
	for name, q := range map[string]LeaseRequest{
		"nothing read": {Kind: "egress"}, "no kind": {Needs: []Need{{Copy, capture(junes)}}},
		"published place": {Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Temp{{product, "copy"}}},
		"outside":         {Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Temp{{Place{inWork, "../.tmp-x"}, "copy"}}},
		"own records":     {Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Temp{{Place{inWork, "access/.tmp-x"}, "copy"}}},
	} {
		_, e = s.BeginLocked(q)
		is(t, name, e, refs.ErrInvalid)
	}
}

func TestS01_R18_08_WithdrawnBeforePublishing(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	l := lease(t, s, capture(junes), capture(mays))
	w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
	w.write(Place{inRuns, draftIn.Path + "/out.txt"}, "合成结果")
	x := withdraw(t, s, "q1", may, Keep{})
	if p := planned(t, s, x.Seq); len(p.InFlight) != 1 || p.InFlight[0].ID != l.ID() {
		t.Error("in flight:", p.InFlight)
	}
	is(t, "publish", l.PublishLocked(func() error { t.Error("published"); return nil }), ErrRevoked)
	moved := []Place{{inWork, "quarantine/" + l.ID() + "/0/content.json"}, {inRuns, ".quarantine/" + l.ID() + "/1/out.txt"}}
	if w.there(draft) || w.there(draftIn) || w.there(product) || !w.there(moved[0]) || !w.there(moved[1]) || leasesLeft(w) != 0 {
		t.Fatal("the content is not put aside")
	}
	p := planned(t, s, x.Seq)
	// What it read of june can be in there too.
	verdict(t, p, moved[0], Mixed)
	verdict(t, p, moved[1], Erasable)
	y := withdraw(t, s, "q2", june, Keep{Original: true})
	verdict(t, planned(t, s, x.Seq), moved[0], Retained)
	verdict(t, planned(t, s, y.Seq), moved[0], Retained)
}

// A holder that is gone leaves its file without the lock.
func TestS01_R18_08_LostHolder(t *testing.T) {
	t.Parallel()
	for _, stop := range []string{"", "wrote lease.json", "aside"} {
		s, w := lab(t)
		l := lease(t, s, capture(mays))
		w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
		w.write(Place{inRuns, draftIn.Path + "/out.txt"}, "合成结果")
		w.write(Place{inWork, "access/t01@synthetic/leases/.tmp-lease-x.json"}, "{")
		must(t, l.file.Close())
		if stop != "" {
			interrupt(t, s, stop, 1, func() { s.SweepLocked() })
		}
		live, e := w.open().SweepLocked()
		if must(t, e); len(live) != 0 || leasesLeft(w) != 0 {
			t.Error(stop, live)
		}
		for _, at := range []string{"work/quarantine/" + l.ID() + "/0/content.json", "runs/.quarantine/" + l.ID() + "/1/out.txt"} {
			if _, e = os.Lstat(filepath.Join(w.dir, at)); e != nil {
				t.Error(stop, e)
			}
		}
		if w.there(draft) || w.there(draftIn) {
			t.Error(stop, "the content is still where it was")
		}
	}
}

type stopped struct{}

// interrupt ends fn right after the nth step of that name, as a crash would.
func interrupt(t testing.TB, s *Store, step string, n int, fn func()) {
	t.Helper()
	s.fault = func(at string) {
		if at == step {
			if n--; n == 0 {
				panic(stopped{})
			}
		}
	}
	defer func() {
		s.fault = nil
		if r := recover(); r == nil {
			t.Fatal("never came to", step)
		} else if _, ok := r.(stopped); !ok {
			panic(r)
		}
	}()
	fn()
}

func TestS01_R18_08_DamagedLease(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	x := withdraw(t, s, "q1", may, Keep{})
	at := Place{inWork, "access/t01@synthetic/leases/lease-x.json"}
	w.write(at, "{")
	_, e := s.PlanLocked(t01, x.Seq)
	is(t, "plan", e, ErrUnknown)
	if !w.there(at) || strings.Contains(e.Error(), "may") {
		t.Error(e)
	}
}

// What the caller does with its own values after it has registered changes nothing.
func TestS01_R18_08_LeaseKeepsItsOwn(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	target := mays
	q := LeaseRequest{Kind: "run", Study: new(t01), Needs: []Need{{Copy, Target{Capture: &target}}}, Temps: []Temp{{draft, "copy"}},
		Run: &Run{Study: new(t01), Inputs: []Input{{Path: "a", SHA256: files.Hash([]byte("a")), Of: []refs.Ref{may}}}}}
	l, e := s.BeginLocked(q)
	must(t, e)
	withdraw(t, s, "q1", may, Keep{})
	target, q.Needs[0] = junes, Need{Copy, capture(junes)}
	q.Run.Inputs[0].Of[0], *q.Study = june, actual
	is(t, "check", l.CheckLocked(), ErrRevoked)
	is(t, "publish", l.PublishLocked(func() error { t.Error("published"); return nil }), ErrRevoked)
}

// An erasure can have counted on nothing being under way.
func TestS01_R18_08_AlteredRegistration(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(w *world, at Place){
		"cut": func(w *world, at Place) { w.write(at, "{}") }, "longer": func(w *world, at Place) { w.write(at, w.text(at)+" ") },
		"gone": func(w *world, at Place) { w.lose("work/" + at.Path) },
		"another file": func(w *world, at Place) {
			text := w.text(at)
			w.lose("work/" + at.Path)
			w.write(at, text)
		},
	} {
		s, w := lab(t)
		l := lease(t, s, capture(mays))
		must(t, l.CheckLocked())
		change(w, Place{inWork, l.name})
		is(t, name, l.CheckLocked(), ErrUnknown)
		is(t, name+", publish", l.PublishLocked(func() error { t.Error("published"); return nil }), ErrUnknown)
		is(t, name+", after its end", l.CheckLocked(), refs.ErrInvalid)
	}
}

// What is cleared later is only what the work alone wrote.
func TestS01_R18_08_TempPlaces(t *testing.T) {
	t.Parallel()
	s, _ := lab(t)
	begin := func(temps ...Temp) error {
		l, e := s.BeginLocked(LeaseRequest{Kind: "run", Study: &t01, Needs: []Need{{Copy, capture(junes)}}, Temps: temps})
		if e == nil {
			t.Cleanup(func() { runtime.KeepAlive(l) })
		}
		return e
	}
	for _, at := range []Place{{inRuns, "r1/evidence/.tmp-data"}, {inRuns, "r1/.work-x"}, {inRuns, ".tmp-x/out"}, {inRuns, ".staging/x"}, {inRuns, "r1"},
		{inWork, "trial/.tmp-x/file"}, {inWork, ".work-x/file"}, {inWork, "bundle/.staging"}, {inWork, "bundle/.staging/x/archive.zip"}, {inWork, "erasures/.tmp-x"}} {
		is(t, at.Path, begin(Temp{at, "copy"}), refs.ErrInvalid)
	}
	for _, holds := range []string{"", "original", "run"} { // which run is not said
		is(t, "holds "+holds, begin(Temp{draft, holds}), refs.ErrInvalid)
	}
	inner := Place{inWork, "Egress/.TMP-e1/.tmp-x"}
	is(t, "one in the other", begin(Temp{draft, "copy"}, Temp{inner, "copy"}), refs.ErrInvalid)
	must(t, begin(Temp{draft, "copy"}, Temp{draftIn, "derived"}, Temp{Place{inWork, "bundle/.staging/x"}, "copy"}))
	for _, at := range []Place{draft, draftIn, inner} {
		is(t, "taken: "+at.Path, begin(Temp{at, "copy"}), refs.ErrConflict)
	}
	must(t, begin(Temp{Place{inWork, "egress/.tmp-e12"}, "copy"}))
}

// Whoever held a place and is gone does not keep it, and its content goes first.
func TestS01_R18_08_PlaceOfTheDead(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	l := lease(t, s, capture(mays))
	w.write(Place{inWork, draft.Path + "/content.json"}, "合成副本")
	must(t, l.file.Close())
	lease(t, s, capture(junes))
	if w.there(draft) || !w.there(Place{inWork, "quarantine/" + l.ID() + "/0/content.json"}) {
		t.Error("the new holder has the content of the old one")
	}
}

// The folder of a run that never ended has copies, scripts and results.
func TestS01_R18_08_RunPutAside(t *testing.T) {
	t.Parallel()
	s, w := lab(t)
	made := w.runs["r1"]
	made.ID, made.SHA256 = "r9", ""
	made.Inputs = append(slices.Clone(made.Inputs), Input{Path: "a", SHA256: files.Hash([]byte("来源不明"))}, Input{Path: "t.csv", SHA256: files.Hash([]byte("一张表"))})
	w.made = map[string][]refs.Ref{files.Hash([]byte("一张表")): {may}}
	l, e := s.BeginLocked(LeaseRequest{Kind: "run", Study: &t01, Run: &made, Temps: []Temp{{draftIn, "run"}}})
	must(t, e)
	for name, text := range map[string]string{"may.csv": "合成五月\n", "june.csv": "合成六月\n", "fit.py": "print(1)\n", "a": "来源不明", "t.csv": "一张表", "table.txt": "0.5\n"} {
		w.write(Place{inRuns, draftIn.Path + "/" + name}, text)
	}
	must(t, l.Close())
	x := withdraw(t, s, "q1", may, Keep{})
	at := func(name string) Place { return Place{inRuns, ".quarantine/" + l.ID() + "/0/" + name} }
	p := planned(t, s, x.Seq)
	verdict(t, p, at("may.csv"), Erasable)
	verdict(t, p, at("t.csv"), Erasable) // only the records of the tables say that it is of may
	verdict(t, p, at("table.txt"), Erasable)
	verdict(t, p, at("fit.py"), Retained)
	verdict(t, p, at("a"), Unsure)
	if i := p.at(at("june.csv")); i.ID != "" {
		t.Error("nothing of it was withdrawn:", i)
	}
	y := withdraw(t, s, "q2", may, Keep{Derived: true})
	p = planned(t, s, y.Seq)
	verdict(t, p, at("may.csv"), Erasable)
	verdict(t, p, at("table.txt"), Retained)
	// The folder rests on all that the work read, and what may stay of any stays.
	withdraw(t, s, "q3", june, Keep{Original: true})
	z := withdraw(t, s, "q4", may, Keep{})
	verdict(t, planned(t, s, z.Seq), at("may.csv"), Retained)

	// Nobody can tell what lies where the registration names no place.
	w.write(Place{inRuns, ".quarantine/" + l.ID() + "/1/x"}, "x")
	_, e = s.PlanLocked(t01, x.Seq)
	is(t, "another place", e, ErrUnknown)
}
