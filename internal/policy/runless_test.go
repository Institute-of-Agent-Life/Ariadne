package policy

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

const libraries = `{"study":{"id":"s","synthetic":true},"run":null,"libraries":[{"id":"one","disciplines":["psychology"]}]}`

// exact stands in for the package that knows these objects.
func exact(t *testing.T) {
	Covers = func(_ string, granted, needed json.RawMessage) bool {
		var a, b any
		x, _ := json.Marshal(json.Unmarshal(granted, &a))
		y, _ := json.Marshal(json.Unmarshal(needed, &b))
		one, _ := json.Marshal(a)
		two, _ := json.Marshal(b)
		return string(x) == "null" && string(y) == "null" && string(one) == string(two)
	}
	t.Cleanup(func() { Covers = nil })
}

func granted(action, runless string) Policy {
	return Policy{Study: "s", Synthetic: jobs.Synthetic, Grants: []Grant{{ID: "g", Fingerprint: Local(), Action: action, ExpiresAt: time.Now().Add(time.Hour),
		Object: Object{Study: "s", Synthetic: jobs.Synthetic, Runless: json.RawMessage(runless)}}}}
}

func searching(id string) (jobs.Binding, jobs.Task) {
	args := `{"study":{"id":"s","synthetic":true},"library":"one","query_sha256":"q-` + id + `","filters_sha256":"f","disciplines":["psychology"],"egress":"search-1","price":2}`
	return jobs.Binding{RequestID: id, Kind: jobs.LibrarySearch, TaskID: "search-" + id, StepKey: "search", OriginStep: "search-" + id, Executor: Local(),
		GrantIDs: []string{"g"}, PolicyVersion: 1, Args: json.RawMessage(args), ArgumentsSHA256: digest([]byte(args))}, jobs.Task{ID: "search-" + id, Study: "s", Synthetic: jobs.Synthetic}
}

// ready finds nothing against a search at the last moment.
func ready(*jobs.Job) error { return nil }

func searches(t *testing.T) *jobs.Store {
	t.Helper()
	root, e := os.OpenRoot(t.TempDir())
	requireOK(t, e)
	t.Cleanup(func() { root.Close() })
	s := &jobs.Store{Root: root}
	Attach(s, nil)
	return s
}

func TestRunlessGrants(t *testing.T) {
	s := searches(t)
	p := granted("search_library", libraries)
	if e := Publish(s, p, true, 0); !errors.Is(e, ErrDenied) {
		t.Fatal("published without anyone who can read it", e)
	}
	exact(t)
	requireOK(t, Publish(s, p, true, 0))
	bound := granted("search_library", libraries)
	bound.Grants[0].Object.BaseRunSHA256 = "run"
	other := granted("search_library", strings.Replace(libraries, `"id":"s"`, `"id":"other"`, 1))
	for name, bad := range map[string]Policy{"a run besides": bound, "another study": other,
		"the real study":       granted("search_library", strings.Replace(libraries, `"synthetic":true`, `"synthetic":false`, 1)),
		"no kind of study":     granted("search_library", strings.Replace(libraries, `,"synthetic":true`, "", 1)),
		"an action with a run": granted("read_summary", libraries), "no object": granted("search_library", ""), "no source": granted("read_source", "")} {
		if e := Publish(s, bad, true, 1); !errors.Is(e, ErrDenied) {
			t.Errorf("%s: %v", name, e)
		}
	}

	p.Version = 1
	b, _ := searching("one")
	j := &jobs.Job{Binding: b, ID: jobs.ID("one")}
	o, e := searched(j)
	requireOK(t, e)
	if _, e = p.Authorize(j, o, "search_library"); e != nil {
		t.Fatal(e)
	}
	// Neither form stands in for the other.
	turn := &jobs.Job{Binding: jobs.Binding{Kind: "model_turn", Executor: "model", PolicyVersion: 1, GrantIDs: []string{"g"}}}
	with, without := Object{Study: "s", Synthetic: jobs.Synthetic, BaseRunSHA256: "run"}, Object{Study: "s", Synthetic: jobs.Synthetic, Runless: json.RawMessage(libraries)}
	real := without
	real.Synthetic = jobs.Real
	for name, x := range map[string]struct {
		grant, needed Object
		want          bool
	}{
		"both with a run":       {with, with, true},
		"both without":          {without, without, true},
		"granted without a run": {without, with, false},
		"granted with a run":    {with, without, false},
		"granted for nothing":   {Object{Study: "s", Synthetic: jobs.Synthetic}, without, false},
		"for the real study":    {real, without, false},
	} {
		q := granted("model_call", "")
		q.Version, q.Channels = 1, map[string]Channel{"c": {"model", "suggest", "summary"}}
		q.Grants[0].Fingerprint, q.Grants[0].Object = "model", x.grant
		if _, e := q.Authorize(turn, x.needed, "model_call"); (e == nil) != x.want {
			t.Errorf("%s: %v", name, e)
		}
	}
}

// The files and digests of what was published before stay as they are.
func TestPublishedBytesStay(t *testing.T) {
	raw, e := json.Marshal(Object{Study: "s", BaseRunSHA256: "run", Scopes: []string{"group"}})
	requireOK(t, e)
	if string(raw) != `{"study":"s","base_run_sha256":"run","selection":"","selection_version":0,"scopes":["group"],"scripts":null}` {
		t.Fatal(string(raw))
	}
}

func TestSearchJobs(t *testing.T) {
	exact(t)
	s := searches(t)
	b, task := searching("early")
	if _, e := s.PrepareSearch(t.Context(), b, task); !errors.Is(e, ErrDenied) {
		t.Fatal("no policy", e)
	}
	limited := granted("search_library", libraries)
	limited.Grants[0].Limits.Count = 4
	requireOK(t, Publish(s, limited, true, 0))

	// An unknown price waits for the researcher, and nothing can leave.
	b, task = searching("priced")
	j, e := s.PrepareSearch(t.Context(), b, task)
	requireOK(t, e)
	if j.Waiting != "budget_confirm" {
		t.Fatal(j.Exec, j.Waiting)
	}
	if release, e := s.SendSearch(t.Context(), j.ID, ready); release != nil || !errors.Is(e, jobs.ErrBudget) {
		t.Fatal(release != nil, e)
	}
	if e = budget.Confirm(s, j.ID, 3, true); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal("the database asks for another price:", e)
	}
	requireOK(t, budget.Confirm(s, j.ID, 2, true))
	j, e = s.ResumeSearch(j.ID)
	requireOK(t, e)
	if j.Exec != "intent" {
		t.Fatal(j.Exec)
	}
	requireOK(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"local/search_library": 2}}, true, 0))

	prepare := func(id string) string {
		t.Helper()
		b, task := searching(id)
		j, e := s.PrepareSearch(t.Context(), b, task)
		requireOK(t, e)
		if j.Exec != "intent" {
			t.Fatal(id, j.Exec, j.Waiting)
		}
		return j.ID
	}
	state := func(id string) *jobs.Job {
		t.Helper()
		requireOK(t, s.Recover())
		j, e := s.Get(id)
		requireOK(t, e)
		return j
	}
	// Recovery neither sends nor drops what is prepared. One caller sends it.
	first := prepare("first")
	if j := state(first); j.Exec != "intent" {
		t.Fatal(j.Exec)
	}
	for _, want := range []bool{true, false} {
		if release, e := s.SendSearch(t.Context(), first, ready); (release != nil) != want || e != nil {
			t.Fatal(release != nil, e)
		}
	}
	if j := state(first); j.Exec != "started" {
		t.Fatal("recovery judged a search that may be under way:", j.Exec)
	}
	amount := int64(2)
	for range 2 {
		requireOK(t, s.FinishSearch(first, "results", "p-1", &amount))
		requireOK(t, s.LoseSearch(first))
		requireOK(t, s.VoidSearch(first, "late"))
	}
	if j := state(first); j.Exec != "exited" || j.Outcome != "succeeded" || j.CostState != "settled" || j.Cost != 2 {
		t.Fatalf("%+v", j)
	}
	if e = s.FinishSearch(first, "other results", "p-1", &amount); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}

	// A lost one keeps its reservation until the database says that it never came.
	second := prepare("second")
	_, e = s.SendSearch(t.Context(), second, ready)
	requireOK(t, e)
	requireOK(t, s.LoseSearch(second))
	if j := state(second); j.Exec != "unverified" || j.CostState != "unknown" {
		t.Fatalf("%+v", j)
	}
	if e = s.Resolve(second, jobs.Resolution{Outcome: "abandoned", NotFound: true, Reason: "一句话"}); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal("not found without evidence:", e)
	}
	requireOK(t, s.VoidSearch(second, map[string]string{"state": "not_accepted"}))
	if j := state(second); j.Exec != "abandoned" || j.CostState != "settled" || j.Cost != 0 {
		t.Fatalf("%+v", j)
	}
	if e = s.FinishSearch(second, "results", "p-2", &amount); !errors.Is(e, jobs.ErrConflict) {
		t.Fatal(e)
	}

	// Stopping it before it leaves ends it.
	third := prepare("third")
	requireOK(t, s.Control(third, "stop"))
	if release, e := s.SendSearch(t.Context(), third, ready); release != nil || e == nil {
		t.Fatal(release != nil, e)
	}
	if j := state(third); !j.NeverRan() {
		t.Fatalf("%+v", j)
	}
	// So does withdrawing the grant.
	fourth := prepare("fourth")
	requireOK(t, Publish(s, Policy{Study: "s", Synthetic: jobs.Synthetic}, true, 1))
	if j := state(fourth); !j.NeverRan() {
		t.Fatalf("%+v", j)
	}
	b, task = searching("fifth")
	if _, e = s.PrepareSearch(t.Context(), b, task); !errors.Is(e, ErrDenied) {
		t.Fatal(e)
	}
}

// The count of a grant holds for searches as for any other work.
func TestSearchLimit(t *testing.T) {
	exact(t)
	s := searches(t)
	p := granted("search_library", libraries)
	p.Grants[0].Limits.Count = 1
	requireOK(t, Publish(s, p, true, 0))
	requireOK(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"local/search_library": 2}}, true, 0))
	b, task := searching("one")
	j, e := s.PrepareSearch(t.Context(), b, task)
	requireOK(t, e)
	again, e := s.PrepareSearch(t.Context(), b, task)
	requireOK(t, e)
	if again.ID != j.ID {
		t.Fatal(again.ID)
	}
	b, task = searching("two")
	if _, e = s.PrepareSearch(t.Context(), b, task); !errors.Is(e, budget.ErrLimit) {
		t.Fatal(e)
	}
}
