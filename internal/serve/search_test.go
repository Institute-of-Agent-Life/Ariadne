package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var v86 = refs.Study{ID: "v86", Synthetic: true}

func saveJSON(t *testing.T, file string, v any) {
	t.Helper()
	raw, e := json.Marshal(v)
	must(t, e)
	must(t, os.MkdirAll(filepath.Dir(file), 0700))
	must(t, os.WriteFile(file, raw, 0600))
}

// databases installs one scripted database that can be asked again and one that
// cannot.
func databases(t *testing.T, work string) {
	t.Helper()
	found := library.Results{Hits: []library.Hit{{Title: "合成文章", DOI: "10.1/a", Access: "abstract"}}, Usage: map[string]int64{"requests": 1}, ProviderRequestID: "p-1"}
	for id, lookup := range map[string]bool{"one": true, "offline": false} {
		saveJSON(t, filepath.Join(work, "library-scripts", id+".json"), script{Schema: "ariadne.library-script/v1",
			About:   library.Describe{ID: id, Disciplines: []string{"psychology"}, Lookup: lookup, Price: 3},
			Answers: map[string]library.Results{"reply speed": found, "lost": found}, Lose: []string{"lost"}})
	}
}

// allow grants the researcher two databases, at a known price.
func allow(t *testing.T, s *jobs.Store, study refs.Study) {
	t.Helper()
	raw, e := json.Marshal(map[string]any{"study": study, "run": nil, "libraries": []any{
		map[string]any{"id": "one", "disciplines": []string{"psychology"}}, map[string]any{"id": "offline", "disciplines": []string{"psychology"}}}})
	must(t, e)
	must(t, policy.Publish(s, policy.Policy{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Grants: []policy.Grant{{ID: "search", Fingerprint: policy.Local(), Action: "search_library",
		Object: policy.Object{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Runless: raw}, ExpiresAt: time.Now().Add(time.Hour)}}}, true, 0))
	must(t, budget.Publish(s, budget.Config{Prices: map[string]int64{"local/search_library": 3}}, true, 0))
}

func asking(id, database, words string) library.SearchRequest {
	return library.SearchRequest{RequestID: id, Query: library.Query{Library: database, Discipline: "psychology", Query: words}}
}

func TestLibrarySearch(t *testing.T) {
	runs, _ := fixture(t)
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, runs, work)
	s, me := b.d.Jobs(), refs.Researcher()
	run := func(b *Bench, q library.SearchRequest) (library.Outcome, error) {
		return b.Search().Run(t.Context(), v86, me, q)
	}
	requests := func(id string) int { return b.adapters[id].(*library.Scripted).Requests() }

	if _, e := run(b, asking("early", "one", "reply speed")); !errors.Is(e, policy.ErrDenied) {
		t.Fatal(e)
	}
	allow(t, s, v86)
	out, e := run(b, asking("first", "one", "reply speed"))
	must(t, e)
	j, e := s.Get(out.Job)
	must(t, e)
	if out.State != library.Finished || out.Record == nil || j.Outcome != "succeeded" || j.CostState != "settled" || j.Cost != 3 {
		t.Fatalf("%+v %+v", out, j)
	}
	again, e := run(b, asking("first", "one", "reply speed"))
	must(t, e)
	if again.Job != out.Job || again.State != library.Finished || requests("one") != 1 {
		t.Fatalf("%+v %d", again, requests("one"))
	}
	if _, e = run(b, asking("first", "one", "lost")); !errors.Is(e, refs.ErrConflict) {
		t.Fatal(e)
	}

	// Nothing of the records or of the library leaves in a query.
	text := "只有这一句原文不能随检索式离开这台电脑，标题可以。"
	sha, e := b.Library.AddFile(v86, me, []byte(text))
	must(t, e)
	_, e = b.Library.AddSource(v86, me, library.SourceRequest{Head: library.Head{RequestID: "source-a", ID: "a"},
		Article: library.Article{Title: "合成标题", Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
	must(t, e)
	for i, words := range []string{"自动保存覆盖了草稿，我只好重写", "c00001", "01-2025-03/u1", "api_key=x", "原文不能随检索式离开这台电脑"} {
		_, e = run(b, asking("no-"+string(rune('a'+i)), "one", words))
		if no := (*library.Refused)(nil); !errors.Is(e, egress.ErrRestricted) && !errors.As(e, &no) {
			t.Errorf("%s: %v", words, e)
		}
	}
	filtered := asking("no-filter", "one", "reply speed")
	filtered.Filters = map[string]string{"account": "01-2025-03/u1"}
	if _, e = run(b, filtered); !errors.Is(e, egress.ErrRestricted) {
		t.Error(e)
	}
	left, e := entriesOf(b.root, "search-egress")
	must(t, e)
	if requests("one") != 1 || len(left) != 2 { // the denied one passed the check first
		t.Fatal(requests("one"), left)
	}
	if _, e = run(b, asking("title", "one", "合成标题")); e != nil {
		t.Error(e)
	}
	// The scripts are not for a real study of the same name.
	_, e = b.Search().Run(t.Context(), refs.Study{ID: "v86"}, me, asking("real", "one", "reply speed"))
	if no := (*library.Refused)(nil); !errors.As(e, &no) || no.Reasons[0] != "synthetic_library" {
		t.Error("a synthetic answer in a real study", e)
	}

	// Lost ones are looked up by the next core, and never sent again.
	for id, want := range map[string]string{"one": library.Finished, "offline": library.Unverified} {
		before := requests(id)
		out, e := run(b, asking("lost-"+id, id, "lost"))
		must(t, e)
		if out.State != library.Unverified {
			t.Fatalf("%+v", out)
		}
		next := openBench(t, runs, work)
		must(t, next.Reconcile(t.Context()))
		out, e = run(next, asking("lost-"+id, id, "lost"))
		must(t, e)
		j, e := s.Get(out.Job)
		must(t, e)
		if out.State != want || (j.CostState == "settled") != (want == library.Finished) || requests(id) != before+1 || next.adapters[id].(*library.Scripted).Requests() != 0 {
			t.Fatalf("%s: %+v %+v", id, out, j)
		}
	}

	// One that never reached the database costs nothing.
	sent := func(id string) string {
		t.Helper()
		search := b.Search()
		search.Adapters = map[string]library.Searcher{"one": interrupted{b.adapters["one"]}}
		func() {
			defer func() { recover() }()
			search.Run(t.Context(), v86, me, asking(id, "one", "reply speed"))
		}()
		j, e := s.Searched(id)
		must(t, e)
		if state(j) != library.Sent {
			t.Fatalf("%+v", j)
		}
		return j.ID
	}
	never := sent("never")
	proof := library.LookupNotFound{Adapter: "one", ClientToken: never, At: time.Now(), ResponseSHA256: strings.Repeat("a", 64)}
	for name, spoil := range map[string]func(*library.LookupNotFound){"another database": func(x *library.LookupNotFound) { x.Adapter = "offline" },
		"another request": func(x *library.LookupNotFound) { x.ClientToken = out.Job }, "no time": func(x *library.LookupNotFound) { x.At = time.Time{} },
		"no reply": func(x *library.LookupNotFound) { x.ResponseSHA256 = "" }} {
		x := proof
		spoil(&x)
		if _, e := b.Search().Ledger.NotRun(never, x); !errors.Is(e, jobs.ErrUnverified) {
			t.Errorf("%s: %v", name, e)
		}
	}
	must(t, openBench(t, runs, work).Reconcile(t.Context()))
	if j, e = s.Get(never); e != nil || state(j) != library.NotRun || j.CostState != "settled" || j.Cost != 0 {
		t.Fatalf("%+v %v", j, e)
	}
	// Without the database nobody can tell, and nothing is given back.
	waiting := sent("waiting")
	must(t, os.Remove(filepath.Join(work, "library-scripts", "one.json")))
	without := openBench(t, runs, work)
	must(t, without.Reconcile(t.Context()))
	if j, e = s.Get(waiting); e != nil || state(j) != library.Sent || j.CostState != "committed" {
		t.Fatalf("%+v %v", j, e)
	}
	list, _, e := without.Searches(v86)
	must(t, e)
	if !slices.ContainsFunc(list, func(v SearchView) bool { return v.Job == waiting && v.State == library.AwaitingAdapter }) {
		t.Fatalf("%+v", list)
	}
}

// interrupted ends the process right before a request leaves.
type interrupted struct{ library.Searcher }

func (interrupted) Search(context.Context, string, library.Query) (library.Results, error) {
	panic("interrupted")
}

// A search whose price nobody knows waits, however often it is asked for.
func TestSearchWaitsForItsPrice(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	s := b.d.Jobs()
	allow(t, s, v86)
	must(t, budget.Publish(s, budget.Config{}, true, 1))
	run := func() (library.Outcome, error) {
		return b.Search().Run(t.Context(), v86, refs.Researcher(), asking("first", "one", "reply speed"))
	}
	for range 2 {
		if _, e := run(); !errors.Is(e, jobs.ErrBudget) {
			t.Fatal(e)
		}
	}
	before, e := s.Read(&jobs.Cursor{})
	must(t, e)
	_, e = run()
	after, bad := s.Read(&jobs.Cursor{})
	must(t, bad)
	if !errors.Is(e, jobs.ErrBudget) || len(after) != len(before) {
		t.Fatal(e, len(before), len(after))
	}
	must(t, budget.Confirm(s, jobs.ID("first"), 3, true))
	if out, e := run(); e != nil || out.State != library.Finished {
		t.Fatal(out, e)
	}
}

// Nobody can say what the records of such a run hold, so no query leaves.
func TestSearchNeedsRecordFields(t *testing.T) {
	runs, id := fixture(t)
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, runs, work)
	q := library.Query{Library: "one", Discipline: "psychology", Query: "reply speed"}
	must(t, b.clean(v86, q))
	// The same process has read the run by now, and looks again.
	for name, spoil := range map[string]func(string) error{"run.json": os.Remove, "../RECEIPTS.jsonl": func(file string) error { return os.WriteFile(file, nil, 0600) },
		"evidence/files/data/comments.csv": func(file string) error {
			raw, e := os.ReadFile(file)
			at, bad := os.Stat(file)
			if e = errors.Join(e, bad); e != nil {
				return e
			}
			raw[len(raw)/2]++ // as long as before, and as old
			return errors.Join(os.WriteFile(file, raw, 0600), os.Chtimes(file, at.ModTime(), at.ModTime()))
		}} {
		file := filepath.Join(runs, id, name)
		whole, e := os.ReadFile(file)
		must(t, e)
		must(t, os.Chmod(file, 0600))
		must(t, spoil(file))
		if e := b.clean(v86, q); !errors.Is(e, egress.ErrRestricted) || !strings.Contains(e.Error(), id) {
			t.Error(name, e)
		}
		if _, e := b.catalog(id); e == nil {
			t.Error(name, "the records are still read from memory")
		}
		if runs, e := b.Shown.of(v86); e != nil || len(runs.whole) > 0 {
			t.Error(name, "the run still counts as usable", runs, e)
		}
		if _, e := b.Shown.Archived(id); e == nil {
			t.Error(name, "its result may still be shown")
		}
		must(t, os.WriteFile(file, whole, 0600))
		must(t, b.clean(v86, q))
	}
}

// A study without runs has no records to protect, and still tells no secrets.
func TestSearchWithoutRuns(t *testing.T) {
	x := newSearching(t)
	for i, words := range []string{"api_key=x", "Bearer abc"} {
		if _, e := x.ask(fmt.Sprint("words-", i), "one", words); !errors.Is(e, egress.ErrRestricted) {
			t.Error(words, e)
		}
		q := asking(fmt.Sprint("filter-", i), "one", "reply speed")
		q.Filters = map[string]string{"note": words}
		if _, e := x.Ask(t.Context(), v86, q); !errors.Is(e, egress.ErrRestricted) {
			t.Error("in a filter:", words, e)
		}
	}
	left, e := entriesOf(x.root, "search-egress")
	must(t, e)
	if x.requests("one") != 0 || len(left) != 0 {
		t.Fatal(x.requests("one"), left)
	}
	if out, e := x.ask("plain", "one", "reply speed"); e != nil || out.State != library.Finished {
		t.Fatal(out, e)
	}
}

// What a search went by when it was registered may not hold when it leaves.
func TestSearchIsCheckedAsItLeaves(t *testing.T) {
	words := "原文不能随检索式离开这台电脑"
	add := func(x searching, text string) {
		sha, e := x.Library.AddFile(v86, refs.Researcher(), []byte(text))
		must(x.T, e)
		_, e = x.Library.AddSource(v86, refs.Researcher(), library.SourceRequest{Head: library.Head{RequestID: "source-a", ID: "a"},
			Article: library.Article{Title: "合成标题", Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
		must(x.T, e)
	}
	record := func(x searching) string {
		return filepath.Join(x.work, outgoingFile(x.task("first", "one", words).Egress))
	}
	for name, c := range map[string]struct {
		between func(searching)
		want    error // nil if it may leave
	}{
		"nothing new":      {func(searching) {}, nil},
		"other literature": {func(x searching) { add(x, "这是另一篇完全无关的合成文章，谈的是别的事情。") }, nil},
		"its text is ours": {func(x searching) {
			add(x, "只有这一句原文不能随检索式离开这台电脑，标题可以。")
		}, new(library.Refused)},
		"a doubtful run":   {func(x searching) { must(x.T, os.Mkdir(filepath.Join(x.runs, "broken"), 0700)) }, egress.ErrRestricted},
		"no such database": {func(x searching) { delete(x.adapters, "one") }, new(library.Refused)},
		"no record":        {func(x searching) { must(x.T, os.Remove(record(x))) }, jobs.ErrUnverified},
		"grant withdrawn": {func(x searching) {
			must(x.T, policy.Publish(x.s, policy.Policy{Study: v86.ID, Synthetic: jobs.KindOf(v86.Synthetic)}, true, 1))
		}, jobs.ErrStopped},
		"record of another": {func(x searching) {
			o, e := ledger{x.Bench, x.s}.outgoing(x.task("first", "one", words).Egress)
			must(x.T, e)
			o.Query.Query = "reply speed"
			saveJSON(x.T, record(x), o)
		}, jobs.ErrUnverified},
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			scripted := x.adapters["one"].(*library.Scripted)
			l := ledger{x.Bench, x.s}
			job, state, e := l.Register(t.Context(), x.task("first", "one", words))
			if e != nil || state != library.Prepared {
				t.Fatal(state, e)
			}
			c.between(x)
			release, e := l.Send(t.Context(), job)
			j := x.job("first")
			if c.want == nil {
				if e != nil || release == nil || j.Exec != "started" {
					t.Fatalf("%v %+v", e, j)
				}
				release()
				return
			}
			refused := errors.Is(e, c.want)
			if no := (*library.Refused)(nil); errors.As(c.want, &no) {
				refused = errors.As(e, &no)
			}
			if release != nil || !refused || !j.NeverRan() || j.Cause == nil || scripted.Requests() != 0 {
				t.Fatalf("%v %+v", e, j)
			}
			if used, held := x.spent(); used != 0 || held != 0 {
				t.Fatal(used, held)
			}
		})
	}
}

// Two studies have an open search, and the record of what left for one is
// damaged. The other goes on.
func TestOneDamagedRecord(t *testing.T) {
	other := refs.Study{ID: "other", Synthetic: true}
	for name, spoil := range map[string]func(t *testing.T, file string){
		"missing": func(t *testing.T, file string) { must(t, os.Remove(file)) },
		"cut off": func(t *testing.T, file string) { must(t, os.WriteFile(file, []byte(`{"schema"`), 0600)) },
		"another query": func(t *testing.T, file string) {
			tamper(t, file, func(o *outgoing) { o.Query.Query = "reply speed" })
		},
		"another filter": func(t *testing.T, file string) {
			tamper(t, file, func(o *outgoing) { o.Query.Filters = map[string]string{"year": "2026"} })
		},
		"the other study": func(t *testing.T, file string) { tamper(t, file, func(o *outgoing) { o.Study = other }) },
		"the real study":  func(t *testing.T, file string) { tamper(t, file, func(o *outgoing) { o.Study.Synthetic = false }) },
		"another request": func(t *testing.T, file string) { tamper(t, file, func(o *outgoing) { o.RequestID = "x" }) },
		"an assistant":    func(t *testing.T, file string) { tamper(t, file, func(o *outgoing) { o.Job = "job-x" }) },
	} {
		t.Run(name, func(t *testing.T) {
			x := newSearching(t)
			raw, e := json.Marshal(map[string]any{"study": other, "run": nil, "libraries": []any{map[string]any{"id": "one", "disciplines": []string{"psychology"}}}})
			must(t, e)
			must(t, policy.Publish(x.s, policy.Policy{Study: other.ID, Synthetic: jobs.Synthetic, Grants: []policy.Grant{{ID: "search", Fingerprint: policy.Local(), Action: "search_library",
				Object: policy.Object{Study: other.ID, Synthetic: jobs.Synthetic, Runless: raw}, ExpiresAt: time.Now().Add(time.Hour)}}}, true, 0))
			for _, study := range []refs.Study{v86, other} {
				if out, e := x.Ask(t.Context(), study, asking("lost-"+study.ID, "one", "lost")); e != nil || out.State != library.Unverified {
					t.Fatal(out, e)
				}
			}
			j := x.job("lost-v86")
			bound, e := j.Search()
			must(t, e)
			spoil(t, filepath.Join(x.work, outgoingFile(bound.Egress)))
			if list, _, e := x.Searches(v86); e != nil || len(list) != 1 || list[0].State != library.Unverified || list[0].Problem == "" || list[0].Query.Query != "" {
				t.Errorf("%+v %v", list, e)
			}
			if list, _, e := x.Searches(other); e != nil || len(list) != 1 || list[0].Problem != "" || list[0].Query.Query != "lost" {
				t.Errorf("%+v %v", list, e)
			}
			if e := x.Reconcile(t.Context()); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), j.ID) {
				t.Error("nobody hears of it:", e)
			}
			if j := x.job("lost-other"); j.Cost != 3 || j.CostState != "settled" {
				t.Errorf("%+v", j)
			}
			if list, _, e := x.Searches(other); e != nil || len(list) != 1 || list[0].State != library.Finished {
				t.Errorf("%+v %v", list, e)
			}
			list, _, e := x.Searches(v86)
			if j := x.job("lost-v86"); e != nil || len(list) != 1 || list[0].Record != nil || j.Exec != "unverified" {
				t.Errorf("it has a result now: %+v %+v %v", list, j, e)
			}
			// The researcher can still settle it.
			must(t, x.s.Resolve(j.ID, paid("p-1", 3)))
		})
	}
}

func tamper(t *testing.T, file string, f func(*outgoing)) {
	t.Helper()
	raw, e := os.ReadFile(file)
	must(t, e)
	var o outgoing
	must(t, json.Unmarshal(raw, &o))
	f(&o)
	saveJSON(t, file, o)
}

// rerun archives the example once more, after a change to its folder.
func rerun(t *testing.T, runs string, change func(dir string, m *baseline.Manifest)) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "v86")
	must(t, os.CopyFS(dir, os.DirFS("../../examples/p02-three-maps/v86")))
	file := filepath.Join(dir, "merge.manifest.json")
	raw, e := os.ReadFile(file)
	must(t, e)
	var m baseline.Manifest
	must(t, json.Unmarshal(raw, &m))
	change(dir, &m)
	saveJSON(t, file, m)
	line, _, e := baseline.Run(file, runs)
	must(t, e)
	return strings.Fields(line)[1]
}

// What cannot be verified may hold any text, also in a process that never saw it
// whole. It only matters to its own study, if it says which one that is.
func TestSearchNeedsVerifiedRuns(t *testing.T) {
	whole, id := fixture(t)
	work := t.TempDir()
	databases(t, work)
	quote := library.Query{Library: "one", Discipline: "psychology", Query: "自动保存覆盖了草稿，我只好重写"}
	plain := library.Query{Library: "one", Discipline: "psychology", Query: "reply speed"}
	other := refs.Study{ID: "other", Synthetic: true}
	copied := func(t *testing.T) string {
		runs := filepath.Join(t.TempDir(), "runs")
		must(t, os.CopyFS(runs, os.DirFS(whole)))
		return runs
	}
	// passes says that only text of the records is refused.
	passes := func(t *testing.T, runs string) {
		t.Helper()
		b := openBench(t, runs, work)
		if e := errors.Join(b.clean(v86, plain), b.clean(other, quote)); e != nil {
			t.Error(e)
		}
		if e := b.clean(v86, quote); !errors.Is(e, egress.ErrRestricted) {
			t.Error("records of a whole run may leave:", e)
		}
	}
	refused := func(t *testing.T, runs, id string, study refs.Study) {
		t.Helper()
		for _, q := range []library.Query{quote, plain} {
			e := openBench(t, runs, work).clean(study, q)
			text, more := detail(e)
			if code, name := status(e); code != 403 || name != "restricted" || !strings.Contains(text, id) || !reflect.DeepEqual(more["runs"], []string{id}) {
				t.Errorf("%s: %v, told: %s", q.Query, e, text)
			}
		}
	}
	// runsOf says what the starts and the log of shown results take from the runs.
	runsOf := func(t *testing.T, runs string, study refs.Study, has, older bool) {
		t.Helper()
		if got, e := openBench(t, runs, work).hasRuns(study); e != nil || got != has {
			t.Errorf("%+v has runs: %v %v", study, got, e)
		}
		log, _, e := OpenShownLog(runs, t.TempDir()).Events(study)
		if e != nil || len(log) != 1 || log[0].Older != older {
			t.Errorf("%+v had runs before: %+v %v", study, log, e)
		}
	}
	passes(t, whole)

	edit := func(dir string, m *baseline.Manifest, change func(string) string) {
		file := filepath.Join(dir, "merge.lineage.json")
		raw, e := os.ReadFile(file)
		must(t, e)
		text := change(string(raw))
		if text == string(raw) {
			t.Fatal("nothing changed")
		}
		must(t, os.WriteFile(file, []byte(text), 0600))
		for i := range m.Files {
			if m.Files[i].Path == "merge.lineage.json" {
				m.Files[i].SHA256 = hashed([]byte(text))
			}
		}
	}
	ends := baseline.Step{Name: "check", Role: "adapter", Workdir: ".", Pipeline: [][]string{{"/usr/bin/false"}}, Outputs: []string{}, TimeoutSeconds: 5}
	for name, x := range map[string]struct {
		status string
		change func(string, *baseline.Manifest)
	}{
		"failed before its results": {"failed", func(_ string, m *baseline.Manifest) { m.Steps[0].Pipeline = ends.Pipeline }},
		"failed after its results":  {"failed", func(_ string, m *baseline.Manifest) { m.Steps = append(m.Steps, ends) }},
		"refused": {"refused", func(dir string, _ *baseline.Manifest) {
			must(t, os.WriteFile(filepath.Join(dir, "data/units.csv"), []byte("unit\n"), 0600))
		}},
		"declares an output that is missing": {"succeeded", func(dir string, m *baseline.Manifest) {
			edit(dir, m, func(s string) string {
				return strings.Replace(s, "outputs/out/membership.csv", "outputs/out/none.csv", 1)
			})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			runs := filepath.Join(t.TempDir(), "runs")
			bad := rerun(t, runs, x.change)
			if q := lineage.Open(filepath.Join(runs, bad)).Eligibility; q.OK() || q.Run.Status != x.status {
				t.Fatalf("%+v", q)
			}
			refused(t, runs, bad, v86)
			runsOf(t, runs, v86, true, true)
			if e := openBench(t, runs, work).clean(other, quote); e != nil {
				t.Error("a run of another study:", e)
			}
			runsOf(t, runs, other, false, false)
		})
	}

	// Whose run it is nobody can say, so it matters to every study.
	for name, spoil := range map[string]func(string) error{"no record": os.Remove, "damaged record": func(file string) error { return os.WriteFile(file, []byte("{"), 0600) },
		"changed evidence": func(file string) error {
			return os.WriteFile(filepath.Join(filepath.Dir(file), "evidence/files/data/comments.csv"), nil, 0600)
		}} {
		t.Run(name, func(t *testing.T) {
			runs := copied(t)
			must(t, spoil(filepath.Join(runs, id, "run.json")))
			for _, study := range []refs.Study{v86, other} {
				refused(t, runs, id, study)
				runsOf(t, runs, study, false, true)
			}
		})
	}

	// What the refusal advises is enough, and nothing less is.
	t.Run("way out", func(t *testing.T) {
		runs := filepath.Join(t.TempDir(), "runs")
		undeclared := rerun(t, runs, func(_ string, m *baseline.Manifest) {
			m.Files = slices.DeleteFunc(m.Files, func(f baseline.Source) bool { return f.Path == "merge.lineage.json" })
		})
		refused(t, runs, undeclared, other)
		again := rerun(t, runs, func(string, *baseline.Manifest) {})
		refused(t, runs, undeclared, v86)
		must(t, os.Rename(filepath.Join(runs, undeclared), filepath.Join(t.TempDir(), undeclared)))
		passes(t, runs)
		if !lineage.Open(filepath.Join(runs, again)).Eligibility.OK() {
			t.Fatal("the other run suffered")
		}
	})
}

// onTheWay is a database that a request reaches only after a while.
type onTheWay struct {
	library.Searcher
	left, on chan struct{}
}

func (a onTheWay) Search(ctx context.Context, token string, q library.Query) (library.Results, error) {
	close(a.left)
	<-a.on
	return a.Searcher.Search(ctx, token, q)
}

// A command has sent a search that did not arrive yet, when a core starts, and
// when somebody asks for the same search again.
func TestSearchOnItsWay(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	s, q := b.d.Jobs(), asking("way", "one", "reply speed")
	allow(t, s, v86)
	a := onTheWay{b.adapters["one"], make(chan struct{}), make(chan struct{})}
	b.adapters["one"] = a
	type answer struct {
		library.Outcome
		e error
	}
	done := make(chan answer, 1)
	go func() {
		out, e := b.Ask(t.Context(), v86, q)
		done <- answer{out, e}
	}()
	<-a.left
	other := openBench(t, t.TempDir(), work)
	must(t, s.Recover())
	must(t, other.Reconcile(t.Context()))
	if out, e := other.Ask(t.Context(), v86, q); e != nil || out.State != library.Sent {
		t.Error("asked again:", out, e)
	}
	if list, _, e := other.Searches(v86); e != nil || len(list) != 1 || list[0].State != library.Sent {
		t.Error(list, e)
	}
	if j, e := s.Searched("way"); e != nil || state(j) != library.Sent || j.CostState != "committed" {
		t.Errorf("%+v %v", j, e)
	}
	close(a.on)
	x := <-done
	j, e := s.Searched("way")
	if x.e != nil || x.State != library.Finished || x.Record == nil || e != nil || j.CostState != "settled" || j.Cost != 3 {
		t.Fatalf("%+v %+v %v", x, j, e)
	}
	if n := a.Searcher.(*library.Scripted).Requests(); n != 1 {
		t.Fatal("requests:", n)
	}
}

// Whoever sent a search is gone, and no core runs. Asking again finds out.
func TestSearchOfAnEndedCommand(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	allow(t, b.d.Jobs(), v86)
	one := b.adapters["one"]
	b.adapters["one"] = interrupted{one}
	func() {
		defer func() { recover() }()
		b.Ask(t.Context(), v86, asking("gone", "one", "reply speed"))
	}()
	b.adapters["one"] = one
	out, e := b.Ask(t.Context(), v86, asking("gone", "one", "reply speed"))
	j, bad := b.d.Jobs().Searched("gone")
	if e != nil || bad != nil || out.State != library.NotRun || j.Cost != 0 || j.CostState != "settled" || one.(*library.Scripted).Requests() != 0 {
		t.Fatalf("%+v %v %+v %v", out, e, j, bad)
	}
}

// attentive is a database that looks at the context of each call.
type attentive struct {
	library.Searcher
	meanwhile func() // while a search is under way
	asked     []context.Context
}

func (a *attentive) Search(ctx context.Context, token string, q library.Query) (library.Results, error) {
	a.asked = append(a.asked, ctx)
	if ctx == nil {
		return library.Results{}, errors.New("no context")
	}
	r, e := a.Searcher.Search(ctx, token, q)
	a.meanwhile()
	return r, errors.Join(e, ctx.Err())
}

func (a *attentive) Lookup(ctx context.Context, token string) (string, library.Results, error) {
	a.asked = append(a.asked, ctx)
	if ctx == nil || ctx.Err() != nil {
		return "", library.Results{}, errors.New("no context to work in")
	}
	return a.Searcher.Lookup(ctx, token)
}

// A command that is interrupted stops its search too.
func TestSearchOfACommandCanBeStopped(t *testing.T) {
	work := t.TempDir()
	databases(t, work)
	b := openBench(t, t.TempDir(), work)
	allow(t, b.d.Jobs(), v86)
	ctx, cancel := context.WithCancel(t.Context())
	a := &attentive{Searcher: b.adapters["one"], meanwhile: cancel}
	b.adapters["one"] = a
	ask := func(ctx context.Context, id string) (string, error) {
		v, e := b.Do(ctx, "POST", "library/searches", nil, raw(t, object{"study": v86, "request_id": id, "library": "one", "discipline": "psychology", "query": "reply speed", "filters": object{}}))
		if e != nil {
			return "", e
		}
		return v.(library.Outcome).State, nil
	}
	if got, e := ask(ctx, "first"); e != nil || got != library.Unverified {
		t.Fatal("the search did not notice that it was stopped:", got, e)
	}
	// Stopped before it began, it leaves nothing behind.
	if _, e := ask(ctx, "second"); !errors.Is(e, errNotSent) {
		t.Fatal(e)
	}
	if j, e := b.d.Jobs().Searched("second"); j != nil || e != nil || len(a.asked) != 1 {
		t.Fatal("sent or registered:", j, e, len(a.asked))
	}
	a.meanwhile = func() {}
	for _, id := range []string{"first", "second"} {
		if got, e := ask(t.Context(), id); e != nil || got != library.Finished {
			t.Fatal(id, got, e)
		}
	}
	if len(a.asked) != 3 || slices.Contains(a.asked, nil) {
		t.Fatal(a.asked)
	}
	if n := a.Searcher.(*library.Scripted).Requests(); n != 2 {
		t.Fatal("searched again:", n)
	}
}

// Every read of the two tables works without a core, with and without a study.
func TestCommandsNeedNoCore(t *testing.T) {
	b := openBench(t, t.TempDir(), t.TempDir())
	for _, x := range slices.Concat(libraryRoutes, modelRoutes) {
		for _, q := range []url.Values{nil, {"study": {"v86"}, "synthetic": {"true"}}} {
			_, _ = b.Do(t.Context(), x.method, strings.ReplaceAll(x.path, "*", "a"), q, []byte(`{}`)) // must not panic
		}
	}
	if _, e := b.Do(t.Context(), "GET", "ideas", nil, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := b.Do(t.Context(), "POST", "library/uploads", nil, []byte(`{}`)); !errors.Is(e, lineage.ErrNotFound) {
		t.Fatal(e)
	}
}
