package design

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const examples = "../../examples/p12-experiment/"

var (
	study = refs.Study{ID: "speed", Synthetic: true}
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

// field expects the refusal of one field.
func field(t testing.TB, err error, name string) {
	t.Helper()
	if !errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), "："+name) {
		t.Fatalf("got %v, want a refusal of %s", err, name)
	}
}
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	a, err := refs.Canonical(got)
	must(t, err)
	b, err := refs.Canonical(want)
	must(t, err)
	if string(a) != string(b) {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}
func codes(list []Note) []string {
	out := []string{}
	for _, n := range list {
		out = append(out, n.Code)
		if n.Text == "" {
			out = append(out, "no words for "+n.Code)
		}
	}
	return out
}
func decode[T any](t testing.TB, o refs.Object) T {
	t.Helper()
	x, err := refs.Read[T](o)
	must(t, err)
	return x
}

// sample reads a file of the synthetic study.
func sample[T any](t testing.TB, name string) (x T) {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(name, err)
	}
	return x
}
func lines(t testing.TB, name string) [][]string {
	t.Helper()
	f, err := os.Open(examples + name)
	must(t, err)
	defer f.Close()
	all, err := csv.NewReader(f).ReadAll()
	must(t, err)
	return all[1:]
}

// graph stands for the package that keeps the models.
type graph struct {
	drafts   map[string]Draft
	models   map[string]Model
	measures map[string]Measure
	related  map[[2]string]string // yes unless listed
}

func (g *graph) find(v *refs.View, ref refs.Ref) error { _, err := v.Resolve(ref); return err }
func (g *graph) Draft(v *refs.View, ref refs.Ref) (Draft, error) {
	return g.drafts[ref.ID], g.find(v, ref)
}
func (g *graph) Model(v *refs.View, ref refs.Ref) (Model, error) {
	return g.models[ref.ID], g.find(v, ref)
}
func (g *graph) Measure(v *refs.View, ref refs.Ref) (Measure, error) {
	return g.measures[ref.ID], g.find(v, ref)
}
func (g *graph) Independent(_ *refs.View, a, b refs.Ref) (string, error) {
	for _, k := range [][2]string{{a.ID, b.ID}, {b.ID, a.ID}} {
		if s := g.related[k]; s != "" {
			return s, nil
		}
	}
	return "yes", nil
}

type lab struct {
	*Store
	t     testing.TB
	graph *graph
	calls int
	refs  map[string]refs.Ref
}

func fresh(t testing.TB) *lab {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { root.Close() })
	g := &graph{map[string]Draft{}, map[string]Model{}, map[string]Measure{}, map[[2]string]string{}}
	return &lab{Store: &Store{Journal: &refs.Journal{Root: root}, Causal: g}, t: t, graph: g, refs: map[string]refs.Ref{}}
}

func (l *lab) head(id string, base int) Head {
	l.calls++
	return Head{RequestID: fmt.Sprintf("r%d", l.calls), ID: id, BaseVersion: base}
}

// keep gives an object of another package a real reference.
func (l *lab) keep(kind, id string) refs.Ref {
	l.t.Helper()
	r, err := l.Journal.Write(refs.Request{Study: study, ID: l.head("", 0).RequestID, Op: "put", Body: id, By: me, Locks: locks},
		func(tx *refs.Tx) error { _, err := tx.Put(kind, id, 0, map[string]string{"id": id}); return err })
	must(l.t, err)
	l.refs[id] = r.Outputs[0].Ref
	return l.refs[id]
}

// speed stores the synthetic study up to its material and returns its design as
// a plan, whose references point at the stored objects.
func speed(t testing.TB) (*lab, Plan) {
	t.Helper()
	l := fresh(t)
	for _, id := range []string{"warm", "skill"} {
		m := sample[struct {
			Edges    []string
			Mediator string
		}](t, id+".json")
		out := Model{Mediator: m.Mediator}
		for _, e := range m.Edges {
			from, to, _ := strings.Cut(e, "-")
			out.Edges = append(out.Edges, Edge{e, from, to})
		}
		l.graph.models[id] = out
		l.keep("model", id)
	}
	l.graph.drafts["draft"] = Draft{Discriminant: Discriminant{"pass", []Measure{{"warmth", []string{"warmth"}, ""}, {"ability", []string{"ability"}, ""}}}, Mentioned: []Mentioned{{"图中既有研究", sample[struct {
		N int `json:"graph_n"`
	}](t, "variants.json").N}}}
	draft := l.keep("experiment", "draft")
	b, err := os.ReadFile(examples + "design.json")
	must(t, err)
	var d Design
	must(t, fs.Decode(b, &d))
	p := d.Plan
	p.Draft, p.Mechanisms = &draft, []refs.Ref{l.refs["warm"], l.refs["skill"]}
	o, err := l.SaveMaterial(study, me, wording(t))
	must(t, err)
	l.refs["material"], p.Material = o.Ref, &o.Ref
	return l, p
}

// wording is the synthetic material. The operations of the levels are the words
// that carry the manipulation.
func wording(t testing.TB) MaterialRequest {
	x := sample[struct {
		Versions []struct {
			Text  string
			Order []string
		}
		Tone struct{ Quote string }
	}](t, "material.json")
	q := MaterialRequest{Head: Head{RequestID: "material", ID: "material"}, Tones: []Tone{{"pushy", x.Tone.Quote}}}
	for i, id := range []string{"slow", "fast", "pushy"} {
		carry := []string{"5 天", "1 天", "1 天"}[i]
		q.Versions = append(q.Versions, Version{id, x.Versions[i].Text, []string{carry}, x.Versions[i].Order})
	}
	return q
}

// manipulated applies the change that the sample describes.
func manipulated(t testing.TB, p Plan) Plan {
	x := sample[struct{ Change struct{ Node, Kind string } }](t, "variants.json")
	p.Factors = slices.Clone(p.Factors)
	for i := range p.Factors {
		if p.Factors[i].Node == x.Change.Node {
			p.Factors[i].Kind = x.Change.Kind
		}
	}
	return p
}

func (l *lab) save(p Plan) refs.Ref {
	l.t.Helper()
	h := l.head("design", l.refs["design"].Version)
	x, err := l.Preview(study, h, p)
	must(l.t, err)
	o, err := l.SaveDesign(study, me, DesignRequest{h, p, x.Digest})
	must(l.t, err)
	l.refs["design"] = o.Ref
	return o.Ref
}

func (l *lab) page(p Plan, id ...string) Page {
	l.t.Helper()
	x, err := l.Preview(study, Head{ID: strings.Join(id, "")}, p)
	must(l.t, err)
	return x
}

func ptr[T any](x T) *T { return &x }

type cost struct {
	Groups   int
	Cost     int64
	Complete bool
	Planned  *int `json:"planned_n"`
	Lost     []string
}

type answers struct {
	Design struct {
		Measured, Cross, Deleted cost
		Split                    map[string][]string
		Copy, Correlation        struct{ Distinguishable bool }
		Unique, Second           observation
		Shared, Unknown          observation
		Speed, Tone              struct {
			Unintended bool
			Diff       [][2]string
			Counts     [5]int
		}
	}
	Power      map[string]json.RawMessage
	Population struct {
		ITT           []string `json:"itt"`
		PerProtocol   []string `json:"per_protocol"`
		Complete      []string
		Imputed       []string
		Ignored       []string
		Deviations    []string
		NAssign       int `json:"n_assign"`
		NObserve      int `json:"n_observe"`
		Contradiction bool
		Comparable    bool
		Differences   []string
	}
}

type observation struct {
	Kind            string
	Results         map[string]string
	Distinguishable bool
}

func expected(t testing.TB) answers { return sample[answers](t, "expected.json") }
