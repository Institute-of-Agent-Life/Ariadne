package causal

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

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/p10-literature/"

var (
	study = refs.Study{ID: "p10-literature", Synthetic: true} // as the archived runs say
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
	var r *library.Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func text(t testing.TB, x any) string {
	t.Helper()
	b, err := json.Marshal(x)
	must(t, err)
	return string(b)
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	if a, b := text(t, got), text(t, want); a != b {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func decode[T any](t testing.TB, o refs.Object) T {
	t.Helper()
	x, err := refs.Read[T](o)
	must(t, err)
	return x
}
func sorted(list []string) []string {
	return slices.AppendSeq([]string{}, slices.Values(slices.Sorted(slices.Values(list))))
}

// scripts of the synthetic study.
type scripts struct {
	Graph struct {
		Time    map[string]*int
		Items   map[string]string
		Initial []string
		Steps   []struct {
			ID, Parent string
			Op         map[string]any
		}
	}
	Expected struct {
		Models map[string]struct {
			Gap *struct {
				Missing_Terms, Extra_Terms []string
			}
			Added, Removed, Blocked, Retime, Options, Excluded, Readmitted []string
			Pending                                                        []struct{ ID, Was string }
			Equations, Roles                                               map[string][]string
			Proposal                                                       string
			Before, After                                                  int
		}
		Match map[string]struct {
			State          string
			Missing, Extra []string
		}
		Independent map[string]string
	}
}

func (s scripts) scale(id string) *Scale {
	if s.Graph.Items[id] == "" {
		return nil
	}
	return &Scale{Name: id, Items: []string{s.Graph.Items[id]}}
}

var script = sync.OnceValues(func() (s scripts, err error) {
	for name, out := range map[string]any{"graph.json": &s.Graph, "expected.json": &s.Expected} {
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
	dir                string
	construct, measure map[string]refs.Ref
	claim              refs.Ref
	passage            refs.Ref
	calls              int
}

// newest names the last version of an object.
func (l *lab) newest(t testing.TB, kind, id string) (ref refs.Ref) {
	t.Helper()
	must(t, l.read(study, func(r *reader) error {
		o, err := r.Latest(kind, id)
		ref = o.Ref
		return err
	}))
	return ref
}

// The archive and the dictionary of the synthetic study, made once.
var stocked struct {
	sync.Once
	*lab
	runs string
	run  map[string]refs.Ref
	kept *kept
	stop []func()
}

func open(t testing.TB, dir string) *Store {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { root.Close() })
	return store(root)
}

func store(root *os.Root) *Store {
	archive := Archive{Archive: refs.Archive{Runs: stocked.runs, Trust: func(s refs.Study, run, _ string) error {
		if s != study || !slices.ContainsFunc(slices.Collect(maps.Values(stocked.run)), func(r refs.Ref) bool { return r.ID == run }) {
			return refs.ErrNotFound
		}
		return nil
	}}}
	if stocked.kept == nil {
		stocked.kept = &kept{Archive: archive, open: map[refs.Ref]*Run{}}
	}
	j := &refs.Journal{Root: root, External: archive.Archive}
	return &Store{Journal: j, Library: &library.Store{Journal: j}, Runs: stocked.kept}
}

// kept opens every run once, because verifying an archive takes much reading.
type kept struct {
	Archive
	sync.Mutex
	open map[refs.Ref]*Run
}

func (k *kept) Open(ref refs.Ref) (*Run, error) {
	k.Lock()
	defer k.Unlock()
	if x := k.open[ref]; x != nil {
		return x, nil
	}
	x, err := k.Archive.Open(ref)
	if err != nil {
		return nil, err
	}
	stocked.stop = append(stocked.stop, x.close)
	x.close = func() {}
	k.open[ref] = x
	return x, nil
}

func archived(t testing.TB, manifest string) refs.Ref {
	t.Helper()
	said, exit, err := baseline.Run(manifest, stocked.runs)
	if err != nil || exit != 0 {
		t.Fatal(manifest, exit, err)
	}
	id := strings.Fields(said)[1]
	v, err := baseline.OpenVerified(filepath.Join(stocked.runs, id))
	must(t, err)
	defer v.Close()
	return refs.Ref{Study: study, Kind: "run", ID: id, SHA256: v.RunSHA256()}
}

func fixture(t *testing.T) *lab {
	t.Helper()
	stocked.Do(func() {
		dir, err := os.MkdirTemp("", "causal-fixture-")
		must(t, err)
		stocked.lab = &lab{dir: dir, construct: map[string]refs.Ref{}, measure: map[string]refs.Ref{}}
		stocked.runs, stocked.run = filepath.Join(dir, "runs"), map[string]refs.Ref{}
		for id, manifest := range map[string]string{"full": "p10-literature/full", "reduced": "p10-literature/reduced", "missing": "p10-literature/missing",
			"app": "p06-app/python-A", "derived": "p02-three-maps/t01/interaction"} {
			stocked.run[id] = archived(t, "../../examples/"+manifest+".manifest.json")
		}
		must(t, os.Mkdir(filepath.Join(dir, "study"), 0o700))
		root, err := os.OpenRoot(filepath.Join(dir, "study"))
		must(t, err)
		defer root.Close()
		stocked.Store = store(root)
		stocked.stock(t)
	})
	if stocked.lab == nil || stocked.claim == (refs.Ref{}) {
		t.Fatal("no fixture")
	}
	l := &lab{dir: t.TempDir(), claim: stocked.claim, passage: stocked.passage, calls: stocked.calls}
	must(t, os.CopyFS(l.dir, os.DirFS(filepath.Join(stocked.dir, "study"))))
	l.Store = open(t, l.dir)
	l.construct, l.measure = maps.Clone(stocked.construct), maps.Clone(stocked.measure)
	return l
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, stop := range stocked.stop {
		stop()
	}
	if stocked.lab != nil && strings.Contains(stocked.dir, "causal-fixture-") {
		os.RemoveAll(stocked.dir)
	}
	os.Exit(code)
}

// request names a new request.
func (l *lab) request() string {
	l.calls++
	return fmt.Sprintf("r-%d", l.calls)
}

func (l *lab) head(id string, base int) library.Head {
	return library.Head{RequestID: l.request(), ID: id, BaseVersion: base}
}

func (l *lab) define(t testing.TB, id string, base int, m Meaning) refs.Object {
	t.Helper()
	o, err := l.SaveConstruct(study, me, ConstructRequest{l.head(id, base), m})
	must(t, err)
	l.construct[id] = o.Ref
	return o
}

func (l *lab) gauge(t testing.TB, id string, base int, q MeasureRequest) refs.Object {
	t.Helper()
	q.Head = l.head(id, base)
	o, err := l.SaveMeasure(study, me, q)
	must(t, err)
	l.measure[id] = o.Ref
	return o
}

func column(file, name string) *ColumnRequest {
	return &ColumnRequest{Run: stocked.run["full"], File: file, Column: name}
}

func (l *lab) stock(t testing.TB) {
	s, err := script()
	must(t, err)
	l.literature(t)
	for _, id := range slices.Sorted(maps.Keys(s.Graph.Time)) {
		switch id {
		case "blank":
			l.define(t, id, 0, Meaning{Name: id})
			continue
		case "scale":
			l.define(t, id, 0, Meaning{Name: id, Definition: &Definition{Text: "原文量表"}})
			l.gauge(t, id, 0, MeasureRequest{Construct: l.construct[id], Kind: "scale", Scale: &Scale{Name: "原文量表", Items: []string{"题项"}}})
			continue
		}
		l.define(t, id, 0, Meaning{Name: id, Definition: &Definition{Text: id + " 的定义"}})
		l.gauge(t, id, 0, MeasureRequest{Construct: l.construct[id], Kind: "column", Column: column("data/panel.csv", id), Scale: s.scale(id)})
	}
	for id, file := range map[string]string{"copy": "data/panel.csv", "linear": "data/panel.csv", "shuffled": "data/shuffled.csv"} {
		name := id
		if id == "shuffled" {
			name = "copy"
		}
		l.gauge(t, id, 0, MeasureRequest{Construct: l.construct["ability"], Kind: "column", Column: column(file, name), Scale: s.scale(name)})
	}
}

// literature stores one adopted claim about speed and responsiveness.
func (l *lab) literature(t testing.TB) {
	t.Helper()
	quote := "更快的回覆提高了預期的響應性。"
	sha, err := l.Library.AddFile(study, me, []byte(quote+"\n"))
	must(t, err)
	src, err := l.Library.AddSource(study, me, library.SourceRequest{Head: l.head("article", 0), Article: library.Article{Title: "合成文章", Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
	must(t, err)
	p, err := l.Library.AddPassage(study, me, library.PassageRequest{Head: l.head("passage", 0), Excerpt: library.Excerpt{Source: src.Ref, Loc: library.Loc{Page: 1, Paragraph: 1}, Quote: quote, Span: library.Span{0, len([]rune(quote))}}})
	must(t, err)
	l.passage = p.Ref
	l.claim = l.assert(t, "claim", "causal")
}

func (l *lab) assert(t testing.TB, id, relation string) refs.Ref {
	t.Helper()
	x := library.Statement{Text: "主张", Relation: relation, Constructs: []library.RefOrText{{Text: "speed"}}, Scope: library.Scope{Design: "experiment"}, Strength: "unclear", Measurable: "pending", Passages: []library.Cited{{Ref: l.passage, Role: "support"}}}
	_, err := l.Library.AddClaim(study, me, library.ClaimRequest{Head: l.head(id, 0), Statement: x})
	must(t, err)
	o, err := l.Library.AdoptClaim(study, me, library.AdoptRequest{Head: l.head(id, 1), Reason: "理由"})
	must(t, err)
	return o.Ref
}

func (l *lab) node(id string) Node {
	s, _ := script()
	n := Node{ID: id, Construct: l.construct[id], Time: s.Graph.Time[id]}
	if m, ok := l.measure[id]; ok {
		n.Measure = &m
	}
	return n
}

// base stores the first model of the study.
func (l *lab) base(t testing.TB) refs.Object {
	t.Helper()
	q := ModelRequest{RequestID: l.request(), ID: "story", Nodes: []Node{l.node("speed"), l.node("resp"), l.node("intent")},
		Edges: []Edge{{ID: "speed-resp", From: "speed", To: "resp", Expected: "+"}, {ID: "resp-intent", From: "resp", To: "intent", Expected: "+"}}}
	o, err := l.CreateModel(study, me, q)
	must(t, err)
	return o
}
