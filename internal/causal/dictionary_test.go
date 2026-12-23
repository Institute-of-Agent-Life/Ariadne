package causal

import (
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func (l *lab) entry(t testing.TB, id string) Entry {
	t.Helper()
	all, err := l.Dictionary(study)
	must(t, err)
	i := slices.IndexFunc(all, func(e Entry) bool { return e.Ref.ID == id })
	if i < 0 {
		t.Fatal("not in the dictionary", id)
	}
	return all[i]
}

func TestP10_R05_01_Temporary(t *testing.T) {
	l := fixture(t)
	first := l.define(t, "closeness", 0, Meaning{Name: "亲近感"})
	if !decode[Construct](t, first).Temporary {
		t.Fatal("a bare name is not a finished construct")
	}
	equal(t, l.entry(t, "closeness").Gaps, []string{"no_definition", "no_theory", "no_measure"})

	second := l.define(t, "closeness", 1, Meaning{Name: "亲近感", Definition: &Definition{Text: "彼此熟悉的程度", Passage: &l.passage}, Theories: []string{"社会临场感"}})
	if decode[Construct](t, second).Temporary {
		t.Fatal("still temporary")
	}
	equal(t, l.entry(t, "closeness").Gaps, []string{"no_measure"})
	old, err := l.Journal.Resolve(first.Ref)
	must(t, err)
	equal(t, old.Content, first.Content)

	_, err = l.SaveConstruct(study, me, ConstructRequest{l.head("empty", 0), Meaning{Name: " "}})
	is(t, err, refs.ErrInvalid)
	_, err = l.SaveConstruct(study, bot, ConstructRequest{l.head("theirs", 0), Meaning{Name: "x"}})
	is(t, err, refs.ErrIdentity)
	_, err = l.SaveConstruct(study, me, ConstructRequest{l.head("closeness", 1), Meaning{Name: "x"}})
	if stale := (*refs.Stale)(nil); !asStale(err, &stale) || stale.Latest.Ref != second.Ref {
		t.Fatal(err)
	}
}

func TestP10_R05_02_Column(t *testing.T) {
	l := fixture(t)
	run := stocked.run["full"]
	p, err := l.PreviewColumn(study, run, "data/panel.csv", "copy")
	must(t, err)
	if p.Key != "unit" || len(p.Cells) == 0 || p.Missing.Of != len(p.Cells) || p.Window == nil {
		t.Fatalf("%+v", p)
	}
	// The other file has its rows in another order.
	q, err := l.PreviewColumn(study, run, "data/shuffled.csv", "copy")
	must(t, err)
	equal(t, q.Cells, p.Cells)

	p, err = l.PreviewColumn(study, run, "data/panel.csv", "inside")
	must(t, err)
	empty := []string{}
	for _, c := range p.Cells {
		if c.Value == "" {
			empty = append(empty, c.Key)
		}
	}
	if !slices.Contains(empty, "p04-01") || p.Missing.N != len(empty) {
		t.Fatal(p.Missing, empty)
	}
	equal(t, p.Constructs, []refs.Ref{l.construct["inside"]})

	o, err := l.Journal.Resolve(l.measure["inside"])
	must(t, err)
	m := decode[Measure](t, o)
	equal(t, m.Column.Source, Source{Kind: "column", Table: "data/panel.csv", Column: "inside"})
	equal(t, m.Missing, p.Missing)
	if m.Meta.Window.From != FromLineage || m.Meta.Unit.From != Unknown || m.Meta.Unit.Value != nil {
		t.Fatalf("%+v", m.Meta)
	}
	m = decode[Measure](t, l.gauge(t, "inside", 1, MeasureRequest{Construct: l.construct["inside"], Kind: "column", Column: column("data/panel.csv", "inside"), Unit: new("分")}))
	if m.Meta.Unit.From != FromResearcher || *m.Meta.Unit.Value != "分" {
		t.Fatalf("%+v", m.Meta.Unit)
	}

	save := func(c ColumnRequest) error {
		_, err := l.SaveMeasure(study, me, MeasureRequest{Head: l.head("bad", 0), Construct: l.construct["inside"], Kind: "column", Column: &c})
		return err
	}
	is(t, save(ColumnRequest{Run: run, File: "data/panel.csv", Column: "nothing"}), refs.ErrInvalid)
	is(t, save(ColumnRequest{Run: run, File: "estimate.py", Column: "inside"}), refs.ErrInvalid)
	is(t, save(ColumnRequest{Run: run, File: "data/panel.csv", Column: "inside", Variable: "speed"}), refs.ErrInvalid)
	wrong := run
	wrong.SHA256 = stocked.run["reduced"].SHA256
	is(t, save(ColumnRequest{Run: wrong, File: "data/panel.csv", Column: "inside"}), refs.ErrDigest)
	wrong = run
	wrong.ID = "another"
	if save(ColumnRequest{Run: wrong, File: "data/panel.csv", Column: "inside"}) == nil {
		t.Fatal("an unknown run was read")
	}
}

func TestP10_Independent(t *testing.T) {
	l := fixture(t)
	s, err := script()
	must(t, err)
	for id, want := range s.Expected.Independent {
		got, err := l.Independent(study, l.measure["warmth"], l.measure[id])
		must(t, err)
		if got.State != want {
			t.Errorf("%s: got %+v, want %s", id, got, want)
		}
	}
	// Without the items, values that differ are not enough.
	l.gauge(t, "bare", 0, MeasureRequest{Construct: l.construct["ability"], Kind: "column", Column: column("data/panel.csv", "ability")})
	got, err := l.Independent(study, l.measure["warmth"], l.measure["bare"])
	must(t, err)
	if got.State != Unknown {
		t.Fatal(got)
	}
	// The same values are the same measurement whatever the items are called.
	l.gauge(t, "bare-copy", 0, MeasureRequest{Construct: l.construct["ability"], Kind: "column", Column: column("data/shuffled.csv", "copy")})
	got, err = l.Independent(study, l.measure["warmth"], l.measure["bare-copy"])
	must(t, err)
	equal(t, got.Basis, "same_values")
	if plain("关怀 程度！") != plain("关怀程度") || plain("Ｗarm-1") != "warm1" {
		t.Fatal("wording")
	}
	if got := compare(map[string]string{"a": "1"}, map[string]string{"a": "2"}); got.State != Unknown {
		t.Fatal(got)
	}
}

func TestP10_Q222_Import(t *testing.T) {
	l := fixture(t)
	q := ImportRequest{RequestID: l.request(), Name: "speed", Definition: &Definition{Text: "回覆所需的时间", Passage: &l.passage}, Scale: &Scale{Name: "原量表", Items: []string{"对方回复很快"}, Passage: &l.passage}}
	got, err := l.ImportVariable(study, me, q)
	must(t, err)
	if c := decode[Construct](t, got.Construct); c.Temporary || c.Definition.Passage == nil {
		t.Fatalf("%+v", c)
	}
	m := decode[Measure](t, *got.Measure)
	equal(t, []any{m.Construct, m.Scale.Items}, []any{got.Construct.Ref, q.Scale.Items})
	equal(t, got.Relations, []refs.Ref{l.claim})
	must(t, l.read(study, func(r *reader) error {
		ids, err := r.IDs("model")
		if len(ids) > 0 {
			t.Fatal("the import drew a model", ids)
		}
		return err
	}))
	q.RequestID, q.Definition = l.request(), &Definition{Text: "没有出处"}
	_, err = l.ImportVariable(study, me, q)
	is(t, err, refs.ErrInvalid)
}

func TestP10_Definition_Needs_Evidence(t *testing.T) {
	l := fixture(t)
	gone := l.passage
	gone.SHA256 = l.claim.SHA256
	save := func(m Meaning) error {
		m.Name = "x"
		_, err := l.SaveConstruct(study, me, ConstructRequest{l.head("x", 0), m})
		return err
	}
	is(t, save(Meaning{Definition: &Definition{Text: "x", Passage: &gone}}), refs.ErrDigest)
	is(t, save(Meaning{Definition: &Definition{Text: "x", Passage: &l.claim}}), refs.ErrInvalid)
	// The claim is adopted, but nobody said that it is about a measure.
	if save(Meaning{Evidence: []Evidence{{Claim: l.claim, Use: "measurement"}}}) == nil {
		t.Fatal("inadmissible evidence was taken")
	}
	must(t, save(Meaning{Evidence: []Evidence{{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}}}}}))
}

// Two shared units always lie on a line, which says nothing.
// A measure keeps the source of its scale while it is that scale of that
// construct. Another one needs a source that can be used.
func TestScaleKeepsItsSource(t *testing.T) {
	l := fixture(t)
	ask := func(base int, construct, name string) error {
		_, err := l.SaveMeasure(study, me, MeasureRequest{Head: l.head("quoted", base), Construct: l.construct[construct], Kind: "scale", Scale: &Scale{Name: name, Items: []string{"题项"}, Passage: &l.passage}})
		return err
	}
	must(t, ask(0, "warmth", "量表"))
	l.withdraw(t)
	must(t, ask(1, "warmth", "量表"))
	refused(t, ask(2, "ability", "量表"), "passage_affected")
	refused(t, ask(2, "warmth", "另一份量表"), "passage_affected")
}

func TestFewSharedUnits(t *testing.T) {
	got := compare(map[string]string{"a": "1", "b": "2", "c": ""}, map[string]string{"a": "5", "b": "3", "d": "1"})
	equal(t, got, Independence{Unknown, "few_units", 2})
}

func TestNotATable(t *testing.T) {
	fixture(t)
	run, err := stocked.kept.Open(stocked.run["full"])
	must(t, err)
	for _, file := range []string{"data/nowhere.csv", "outputs/out/model.json"} {
		_, err := run.table(file)
		is(t, err, refs.ErrInvalid)
	}
}
