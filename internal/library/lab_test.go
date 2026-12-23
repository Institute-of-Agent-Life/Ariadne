package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/p10-literature/"

var (
	study = refs.Study{ID: "t10", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// refused expects the reasons of a refusal.
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func equal[T any](t testing.TB, got, want T) {
	t.Helper()
	a, err := json.Marshal(got)
	must(t, err)
	b, err := json.Marshal(want)
	must(t, err)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func decode[T any](t testing.TB, o refs.Object) T {
	t.Helper()
	x, err := refs.Read[T](o)
	must(t, err)
	return x
}

type quote struct {
	Source          string
	Page, Paragraph int
	Quote           string
	Span            Span
	Corrected       *Corrected
}

// The scripts of the synthetic study.
var script = sync.OnceValues(func() (s struct {
	Literature struct {
		Sources map[string]struct{ Path, SHA256, Edition, Data_ID string }
		Links   [][3]string
		Quotes  map[string]quote
		Cell    struct {
			CellAt
			Text string
		}
		Stat struct {
			Kind, Value, Unit string
			Interval          *[2]string
			Value_Span        Span
			Interval_Span     *Span
		}
		Claims map[string]struct {
			Support, Background []string
			Relation            string
		}
		Uses        map[string][]string
		Corrections []struct {
			Source, By_Diff, Reason, Status string
			Passages                        []string
		}
		Reviews []struct {
			Settles []int
			Keep    []string
		}
		Interview struct{ Refutes, Form, Inference_Scope string }
	}
	Story struct {
		Starts struct {
			Question struct {
				Original string
				Question *Question
			}
			Phenomenon struct {
				Original   string
				Falsifiers []string
			}
			Literature struct{ Sources []string }
		}
		Direction struct {
			Scene                              string
			Falsifiers, Explanations, Measured []string
			Predictions                        map[string][]string
			Next_Test, Stop_When               string
		}
		Searches []struct {
			ID, Library, Discipline, Query, Lookup string
			Lost                                   bool
			Access                                 []string
		}
		Libraries map[string][]string
	}
	Expected struct {
		Literature struct {
			Articles, Independent int
			Work                  map[string]string
			Changed               map[string][]int
			Changes               []struct {
				Status                                  map[string]string
				Passages, Hints, Direct, Indirect, Kept []string
				Unsettled                               int
			}
		}
		Story struct {
			Direction struct {
				Distinguishes, Both bool
				Supported           []string
			}
			Search []json.RawMessage
		}
	}
}, err error) {
	for name, out := range map[string]any{"literature.json": &s.Literature, "story.json": &s.Story, "expected.json": &s.Expected} {
		b, e := os.ReadFile(examples + name)
		err = errors.Join(err, e)
		if e == nil {
			err = errors.Join(err, json.Unmarshal(b, out))
		}
	}
	return s, err
})

type lab struct {
	*Store
	dir                    string
	source, passage, claim map[string]refs.Ref
	calls                  int
}

func open(t testing.TB, dir string) *Store {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	return &Store{Journal: &refs.Journal{Root: root}}
}

// head names a new request for an object.
func (l *lab) head(id string, base int) Head {
	l.calls++
	return Head{fmt.Sprintf("r-%d-%s", l.calls, id), id, base}
}

func (l *lab) article(t testing.TB, id string, base int, name, kind, edition string, relations ...Relation) refs.Ref {
	t.Helper()
	data, err := os.ReadFile(examples + name)
	must(t, err)
	return l.write(t, id, base, data, kind, edition, relations...)
}

func (l *lab) write(t testing.TB, id string, base int, data []byte, kind, edition string, relations ...Relation) refs.Ref {
	t.Helper()
	sha, err := l.AddFile(study, me, data)
	must(t, err)
	o, err := l.AddSource(study, me, SourceRequest{l.head(id, base), Article{Title: id, Edition: edition, File: File{sha, kind}, Relations: relations}})
	must(t, err)
	l.source[id] = o.Ref
	return o.Ref
}

// quote stores a passage, which the test calls by name.
func (l *lab) quote(t testing.TB, name string, x Excerpt) Passage {
	t.Helper()
	o, err := l.AddPassage(study, me, PassageRequest{l.head("", 0), x})
	must(t, err)
	l.passage[name] = o.Ref
	return decode[Passage](t, o)
}

func (l *lab) cite(role string, names ...string) (out []Cited) {
	for _, n := range names {
		out = append(out, Cited{l.passage[n], role})
	}
	return out
}

func statement(relation string, list ...Cited) Statement {
	return Statement{Text: "主张", Relation: relation, Scope: Scope{Design: "survey"}, Strength: "unclear", Measurable: "pending", Passages: list}
}

func (l *lab) draft(t testing.TB, id string, base int, x Statement, numbers ...Statistic) refs.Object {
	t.Helper()
	o, err := l.AddClaim(study, me, ClaimRequest{l.head(id, base), x, numbers})
	must(t, err)
	l.claim[id] = o.Ref
	return o
}

func (l *lab) adopt(t testing.TB, id string) Claim {
	t.Helper()
	o, err := l.AdoptClaim(study, me, AdoptRequest{l.head(id, l.claim[id].Version), "理由"})
	must(t, err)
	l.claim[id] = o.Ref
	return decode[Claim](t, o)
}

func (l *lab) stat() Statistic {
	s, _ := script()
	x := s.Literature.Stat
	return Statistic{Kind: x.Kind, Value: x.Value, Unit: x.Unit, Interval: x.Interval, Passage: l.passage["survey"], ValueSpan: x.Value_Span, IntervalSpan: x.Interval_Span}
}

func (l *lab) admit(t testing.TB, ref refs.Ref, use string, p Parts) []string {
	t.Helper()
	var v Verdict
	must(t, l.Read(study, func(r *Reader) (err error) { v, err = r.Admissible(ref, use, p); return err }))
	if v.OK != (len(v.Reasons) == 0) {
		t.Fatal(v)
	}
	return v.Reasons
}

func fresh(t testing.TB) *lab {
	dir := t.TempDir()
	return &lab{open(t, dir), dir, map[string]refs.Ref{}, map[string]refs.Ref{}, map[string]refs.Ref{}, 0}
}

// The library of the synthetic study, which each test gets a copy of.
var stocked struct {
	sync.Once
	*lab
}

func fixture(t *testing.T) *lab {
	t.Helper()
	stocked.Do(func() {
		dir, err := os.MkdirTemp("", "library-fixture-")
		must(t, err)
		root, err := os.OpenRoot(dir)
		must(t, err)
		l := &lab{&Store{Journal: &refs.Journal{Root: root}}, dir, map[string]refs.Ref{}, map[string]refs.Ref{}, map[string]refs.Ref{}, 0}
		l.stock(t)
		stocked.lab = l
	})
	if stocked.lab == nil {
		t.Fatal("no fixture")
	}
	l := &lab{dir: t.TempDir(), calls: stocked.calls}
	must(t, os.CopyFS(l.dir, os.DirFS(stocked.dir)))
	l.Store = open(t, l.dir)
	l.source, l.passage, l.claim = maps.Clone(stocked.source), maps.Clone(stocked.passage), maps.Clone(stocked.claim)
	return l
}

func (l *lab) stock(t *testing.T) {
	s, err := script()
	must(t, err)
	x := s.Literature
	relations := map[string][]Relation{}
	// A relation needs the other article first.
	order := slices.Sorted(maps.Keys(x.Sources))
	slices.SortStableFunc(order, func(a, b string) int {
		linked := func(id string) int {
			return map[bool]int{true: 1}[slices.ContainsFunc(x.Links, func(l [3]string) bool { return l[0] == id })]
		}
		return linked(a) - linked(b)
	})
	for _, id := range order {
		for _, link := range x.Links {
			if link[0] == id {
				relations[id] = append(relations[id], Relation{link[1], l.source[link[2]]})
			}
		}
		src := x.Sources[id]
		kind := map[string]string{".pdf": "pdf", ".txt": "text", ".html": "html"}[filepath.Ext(src.Path)]
		if ref := l.article(t, id, 0, src.Path, kind, src.Edition, relations[id]...); l.file(t, ref).SHA256 != src.SHA256 {
			t.Fatal("the stored file is another one", id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(x.Quotes)) {
		q := x.Quotes[id]
		if p := l.quote(t, id, Excerpt{Source: l.source[q.Source], Loc: Loc{Page: q.Page, Paragraph: q.Paragraph}, Quote: q.Quote, Span: q.Span, Corrected: q.Corrected}); p.Check != OK {
			t.Fatal(id, p.Check)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(x.Claims)) {
		c, numbers := x.Claims[id], []Statistic{}
		if id == "survey" {
			numbers = append(numbers, l.stat())
		}
		l.draft(t, id, 0, statement(c.Relation, append(l.cite("support", c.Support...), l.cite("background", c.Background...)...)...), numbers...)
		l.adopt(t, id)
	}
}

func (l *lab) file(t testing.TB, ref refs.Ref) File {
	t.Helper()
	o, err := l.Journal.Resolve(ref)
	must(t, err)
	return decode[Source](t, o).File
}

func TestMain(m *testing.M) {
	code := m.Run()
	if stocked.lab != nil && strings.Contains(stocked.dir, "library-fixture-") {
		os.RemoveAll(stocked.dir)
	}
	os.Exit(code)
}

func names(of map[string]refs.Ref, list []refs.Ref) []string {
	out := []string{}
	for name, ref := range of {
		if slices.Contains(list, ref) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
