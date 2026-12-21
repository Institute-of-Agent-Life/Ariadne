package trial

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func testStore(t *testing.T) Store {
	return Store{Workspace: t.TempDir(), Study: Study{ID: "t04", Synthetic: true}}
}

func expect(t *testing.T, e error, c Reason, field string) {
	t.Helper()
	var bad *Error
	if !errors.As(e, &bad) || bad.Code != c || bad.Field != field {
		t.Fatalf("want %s at %s got %v", c, field, e)
	}
}

func first(t *testing.T, s Store) Start {
	var x Start
	study.Load(t, "sessions/old40/start", &x)
	if _, e := s.Start("before", "one", x); e == nil {
		t.Fatal("started without criteria")
	} else {
		expect(t, e, Unlocked, "criteria")
	}
	_, e := s.Criteria("initial", 0, Criteria{ChosenBy: "observer"})
	t04.Must(t, e)
	return x
}

func TestCriteria(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	x := first(t, s)
	a, e := s.Start("first", "one", x)
	t04.Must(t, e)
	c, e := s.Criteria("change", 1, Criteria{ChosenBy: "observer"})
	t04.Must(t, e)
	if !c.AfterStart {
		t.Fatal("missing after_start")
	}
	x.StartedAt = "2000-01-01T00:00:00Z"
	b, e := s.Start("second", "two", x)
	t04.Must(t, e)
	if a.Seq != 1 || b.Seq != 2 || a.CriteriaLock.Version != 1 || a.CriteriaLock != b.CriteriaLock {
		t.Fatalf("criteria lock drift %+v %+v", a, b)
	}
	_, e = s.Criteria("change", 1, Criteria{ChosenBy: "other"})
	expect(t, e, Conflict, "request_id")
	_, e = s.Criteria("stale", 1, Criteria{ChosenBy: "other"})
	expect(t, e, Conflict, "base_version")
	_, e = s.Criteria("stale", 2, Criteria{ChosenBy: "other"})
	t04.Must(t, e)
	var interest Adoption
	study.Load(t, "adoption/interest", &interest)
	_, e = s.Adoption("observe", "v321", interest)
	t04.Must(t, e)
	var got Adoption
	t04.Must(t, s.Read("adoption/v321.json", &got))
	if got.Budget.Observed != nil || got.Payment.Payer != nil || got.Reuse.Observed == nil || *got.Reuse.Observed {
		t.Fatal("lost tri-state")
	}
}

func TestConcurrentStart(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	x := first(t, s)
	var a *Start
	var c *Criteria
	var e1, e2 error
	var wg sync.WaitGroup
	wg.Go(func() { a, e1 = s.Start("go", "one", x) })
	wg.Go(func() { c, e2 = s.Criteria("choose", 1, Criteria{ChosenBy: "observer"}) })
	wg.Wait()
	t04.Must(t, e1)
	t04.Must(t, e2)
	if (a.CriteriaLock.Version == 1) != c.AfterStart {
		t.Fatal("no serial order")
	}
}

func TestSaveUnknown(t *testing.T) {
	t.Parallel()
	w := t.TempDir()
	raw := []byte(`{"schema":"ariadne.audit-result/v1","run":"test"}`)
	t04.Write(t, w+"/comparisons/a.json", raw)
	_, e := SaveTable(w, "a", Audit, map[string]string{"run": "test"}, raw, nil)
	expect(t, e, TimeUnknown, "saved_at")
	t04.Must(t, os.Remove(w+"/comparisons/a.json"))
	_, e = SaveTable(w, "a", Audit, map[string]string{"run": "test"}, raw, nil)
	t04.Must(t, e)
}
