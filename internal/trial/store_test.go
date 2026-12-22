package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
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

func remove(t *testing.T, name string) { t.Helper(); t04.Must(t, os.Remove(name)) }

func TestMissingStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, gap string
		drop      []string
	}{
		{"journal and end", "sessions/one/start.json", []string{"sessions/one/start.json"}},
		{"end only", "sessions/one/start.json", []string{"requests/first.json", "sessions/one/start.json"}},
		{"journal only", "sessions/one/start.json", []string{"sessions/one/end.json", "requests/finish.json", "sessions/one/start.json", "sessions/one"}},
		{"journal of the end only", "sessions/one/end.json", []string{"sessions/one/end.json", "requests/first.json", "sessions/one/start.json", "sessions/one"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			x := first(t, s)
			a, e := s.Start("first", "one", x)
			t04.Must(t, e)
			_, e = s.End("finish", "one", End{EndedAt: "2025-09-02T10:00:00Z"})
			t04.Must(t, e)
			start := t04.Read(t, file(s, "sessions/one/start.json"))
			finish := t04.Read(t, file(s, "sessions/one/end.json"))
			journal := t04.Read(t, file(s, "requests/first.json"))
			for _, p := range tc.drop {
				remove(t, file(s, p))
			}
			// The interrupted reservation of another session is no evidence.
			t04.Must(t, os.MkdirAll(file(s, "sessions/interrupted"), 0700))
			gap := tc.gap
			_, e = s.Criteria("late", 1, Criteria{ChosenBy: "observer"})
			expect(t, e, EvidenceMissing, gap)
			_, e = s.Start("second", "two", x)
			expect(t, e, EvidenceMissing, gap)
			_, e = s.Start("first", "one", x)
			expect(t, e, EvidenceMissing, gap)
			_, e = s.Sessions()
			expect(t, e, EvidenceMissing, gap)
			for _, p := range []string{"criteria/v2.json", "sessions/two/start.json"} {
				if _, e = os.Stat(file(s, p)); !os.IsNotExist(e) {
					t.Fatal("published over a gap", p)
				}
			}
			t04.Write(t, file(s, "sessions/one/start.json"), start)
			if slices.Contains(tc.drop, "requests/first.json") {
				t04.Write(t, file(s, "sessions/one/end.json"), finish)
			}
			t04.Write(t, file(s, "requests/first.json"), journal)
			c, e := s.Criteria("late", 1, Criteria{ChosenBy: "observer"})
			t04.Must(t, e)
			b, e := s.Start("second", "two", x)
			t04.Must(t, e)
			if !c.AfterStart || b.Seq != 2 || b.CriteriaLock != a.CriteriaLock {
				t.Fatal(c, b)
			}
		})
	}
}

func TestResend(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	x := first(t, s)
	v := Materials{Materials: []Material{{"one", "a", 2}}}
	a, e := s.Materials("m1", 0, v)
	t04.Must(t, e)
	_, e = s.Materials("m2", 1, Materials{Materials: []Material{{"two", "a", 2}}})
	t04.Must(t, e)
	// A replaced registry is not a loss. Anything outside the journal is.
	again, e := s.Materials("m1", 0, v)
	t04.Must(t, e)
	if a.Version != 1 || again.Version != 1 {
		t.Fatal(a, again)
	}
	resend := func(reason Reason) func() {
		return func() { t.Helper(); _, e := s.Materials("m1", 0, v); expect(t, e, reason, "materials.json") }
	}
	disturb(t, file(s, "materials.json"), swap(`"two"`, `"six"`), resend(WrongDigest))
	disturb(t, file(s, "materials.json"), func([]byte) []byte { return t04.JSON(t, a) }, resend(WrongDigest))
	_, e = s.Start("go", "one", x)
	t04.Must(t, e)
	disturb(t, file(s, "sessions/one/start.json"), swap(`"order_index":1`, `"order_index":2`), func() {
		_, e := s.Start("go", "one", x)
		expect(t, e, WrongDigest, "sessions/one/start.json")
	})
	_, e = s.Start("go", "one", x)
	t04.Must(t, e)
	_, e = s.End("done", "one", End{EndedAt: "2025-09-02T10:00:00Z"})
	t04.Must(t, e)
	end := t04.Read(t, file(s, "sessions/one/end.json"))
	remove(t, file(s, "sessions/one/end.json"))
	_, e = s.Sessions()
	expect(t, e, EvidenceMissing, "sessions/one/end.json")
	t04.Write(t, file(s, "sessions/one/end.json"), end)
	_, e = s.Sessions()
	t04.Must(t, e)
}

// Whatever was published once cannot be published again after it was lost.
func TestRepublish(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	start := first(t, s)
	_, e := s.Start("go", "one", start)
	t04.Must(t, e)
	end := End{EndedAt: "2025-09-02T10:00:00Z"}
	var adopted Adoption
	study.Load(t, "adoption/interest", &adopted)
	for _, tc := range []struct {
		path    string
		publish func(req string) error
	}{
		{"sessions/one/end.json", func(req string) error { _, e := s.End(req, "one", end); return e }},
		{"sessions/one/corrections/v1.json", func(req string) error {
			_, e := s.Correct(req, "one", 0, Correction{Reason: "timing", Segments: []Segment{}})
			return e
		}},
		{"adoption/v321.json", func(req string) error { _, e := s.Adoption(req, "v321", adopted); return e }},
		{"criteria/v2.json", func(req string) error {
			_, e := s.Criteria(req, 1, Criteria{ChosenBy: "observer"})
			return e
		}},
	} {
		name := strings.ReplaceAll(strings.TrimSuffix(tc.path, ".json"), "/", "-")
		t04.Must(t, tc.publish(name))
		old := t04.Read(t, file(s, tc.path))
		remove(t, file(s, tc.path))
		expect(t, tc.publish(name+"-again"), EvidenceMissing, tc.path)
		if _, e := os.Stat(file(s, tc.path)); !os.IsNotExist(e) {
			t.Fatal("filled the gap", tc.path)
		}
		t04.Write(t, file(s, tc.path), old)
		disturb(t, file(s, tc.path), func(b []byte) []byte { return append(bytes.Clone(b), ' ') }, func() {
			expect(t, tc.publish(name), WrongDigest, tc.path)
		})
		t04.Must(t, tc.publish(name))
	}
	// Older journals may hold two publications of one path. A resend must not
	// confirm the one that is no longer there.
	var x intent
	t04.Must(t, json.Unmarshal(t04.Read(t, file(s, "requests/sessions-one-end.json")), &x))
	x.RequestID, x.Body = "forged", append(bytes.TrimSuffix(bytes.Clone(x.Body), []byte("}")), []byte(`,"note":1}`)...)
	t04.Write(t, file(s, "requests/forged.json"), t04.JSON(t, x))
	t04.Must(t, json.Unmarshal(t04.Read(t, file(s, "requests/forged.json")), &x))
	t04.Write(t, file(s, "sessions/one/end.json"), x.Body)
	_, e = s.End("sessions-one-end", "one", end)
	expect(t, e, WrongDigest, "sessions/one/end.json")
}

func TestEmptyCorrection(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	x := first(t, s)
	end := window(t, s, "one", "2025-09-02T09:00:00Z", "2025-09-02T09:25:00Z", x.Task)
	end.Segments = []Segment{{"hands_on", 20}, {"checking", 5}}
	_, e := s.End("end", "one", end)
	t04.Must(t, e)
	human := func(want int) {
		t.Helper()
		v, e := s.Summary()
		t04.Must(t, e)
		if v.Sessions["one"].Human != want {
			t.Fatal("want", want, "got", v.Sessions["one"])
		}
	}
	human(25)
	for i, segments := range [][]Segment{{}, {{"checking", 9}}, nil, {}} {
		v := Correction{Reason: "timing", Segments: segments}
		want := []int{0, 9, 9, 0}[i]
		if segments == nil {
			_, e = s.Correct("null", "one", i, v)
			expect(t, e, Invalid, "correction")
			v.End = &end
			want = 25
		}
		req := "fix-" + string(rune('a'+i))
		for range 2 {
			got, e := s.Correct(req, "one", i, v)
			t04.Must(t, e)
			if (got.Segments == nil) != (segments == nil) || len(got.Segments) != len(segments) {
				t.Fatal("returned", got.Segments, "for", segments)
			}
		}
		// The same number with the other meaning is another request.
		other := v
		other.End = &end
		if other.Segments = nil; segments == nil {
			other.Segments = []Segment{}
		}
		_, e = s.Correct(req, "one", i, other)
		expect(t, e, Conflict, "request_id")
		human(want)
	}
}
