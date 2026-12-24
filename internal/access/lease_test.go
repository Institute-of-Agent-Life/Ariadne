package access

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var (
	draft   = Place{inWork, "egress/.tmp-e1"}
	product = Place{inWork, "egress/e1"}
	draftIn = Place{inRuns, ".tmp-r9"}
)

func lease(t testing.TB, s *Store, needs ...Target) *Lease {
	t.Helper()
	q := LeaseRequest{Kind: "egress", Study: &t01, Temps: []Place{draft, draftIn}}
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
		"published place": {Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Place{product}},
		"outside":         {Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Place{{inWork, "../.tmp-x"}}},
		"own records":     {Kind: "egress", Needs: []Need{{Copy, capture(junes)}}, Temps: []Place{{inWork, "access/.tmp-x"}}},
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
	for _, at := range moved {
		verdict(t, p, at, Erasable)
	}
	// What it read of june can be in there too.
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
