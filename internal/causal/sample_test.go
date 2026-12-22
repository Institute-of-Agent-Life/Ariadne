package causal

import (
	"maps"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// edited opens some runs as a test changed them. A nil one is quarantined.
type edited struct {
	Runs
	run map[refs.Ref]*Run
}

func (e edited) Open(ref refs.Ref) (*Run, error) {
	x, ok := e.run[ref]
	if !ok {
		return e.Runs.Open(ref)
	}
	if x == nil {
		return nil, refs.ErrNotFound
	}
	return x, nil
}

// edit lets a run read as a changed copy of another from now on.
func (l *lab) edit(t testing.TB, id, like string, fn func(*Run)) {
	t.Helper()
	x, err := stocked.kept.Open(stocked.run[like])
	must(t, err)
	y := *x
	y.Ref = stocked.run[id]
	fn(&y)
	all := map[refs.Ref]*Run{stocked.run[id]: &y}
	if e, ok := l.Runs.(edited); ok {
		maps.Copy(all, e.run)
		all[stocked.run[id]], l.Runs = &y, e.Runs
	}
	l.Runs = edited{l.Runs, all}
}

func (l *lab) link(t testing.TB, model string, base int, run, equation string, elements ...string) {
	t.Helper()
	_, err := l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: model, BaseVersion: base, Kind: "run", Elements: elements, Ref: stocked.run[run], Equation: equation})
	must(t, err)
}

// Whether a run can be repeated for a changed equation is judged on its own
// units. Another run with the same columns does not speak for it.
func TestEveryRunForItself(t *testing.T) {
	few := []string{"p00-01", "p01-01", "p02-01", "p03-01", "p16-01", "p17-01", "p19-01"}
	var before map[string]string
	for _, order := range [][]string{{"reduced", "missing"}, {"missing", "reduced"}} {
		l := fixture(t)
		l.edit(t, "missing", "reduced", func(r *Run) { r.Keys, r.rules = few, &rules{units: few} })
		l.base(t)
		l.change(t, "story", 1, op(t, "add_moderation", object{"node": l.node("urgency"), "edge": "speed-resp"}))
		for _, id := range order {
			l.link(t, "story", 2, id, "resp", "speed-resp")
		}
		p := l.preview(t, "story", 2, op(t, "add_moderation", object{"node": l.node("trust"), "edge": "speed-resp"}))
		got := map[string]string{}
		for _, x := range p.After[0].Reruns {
			got[x.Run.ID] = text(t, x)
			switch x.Run {
			case stocked.run["reduced"]:
				if x.State != Ready || len(x.Options) != 1 || x.Options[0].Lever.Value != "full" || x.Estimable.State != Yes || *x.Estimable.N != 34 || *x.Estimable.Run != x.Run {
					t.Errorf("%v: %+v", order, x)
				}
			case stocked.run["missing"]:
				if x.State != NotExecutable || len(x.Options) != 0 || !slices.Equal(x.Reasons, []string{"collinear"}) || *x.Estimable.N != 7 || *x.Estimable.Run != x.Run {
					t.Errorf("%v: %+v", order, x)
				}
			}
		}
		if len(got) != 3 {
			t.Fatal(len(got))
		}
		if before != nil {
			equal(t, got, before)
		}
		before = got
	}
}

// A run that does not list its units has a sample that nobody knows, and not an
// empty one.
func TestNoSampleList(t *testing.T) {
	l := fixture(t)
	two := l.full(t).Ref
	for name, c := range map[string]struct {
		keys   []string
		state  string
		reason string
		n      *int
	}{
		"no list":    {nil, Unknown, "sample_unknown", nil},
		"empty list": {[]string{}, No, "no_units", new(0)},
	} {
		l.edit(t, "full", "full", func(r *Run) { r.Keys, r.rules = c.keys, nil })
		x, err := l.Read(study, two)
		must(t, err)
		e := find(x.Equations, "resp").Estimable
		equal(t, []any{e.State, e.Reasons, e.N}, []any{c.state, []string{c.reason}, c.n})
		p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
		s := p.After[0].Sample[slices.IndexFunc(p.After[0].Sample, func(s SampleChange) bool { return s.Outcome == "resp" })]
		equal(t, []any{s.State == "known", s.Before, s.After}, []any{c.n != nil, c.n, c.n})
		if name == "no list" && s.Reason != "sample_unknown" {
			t.Fatalf("%+v", s)
		}
	}

	// A list of something else than units is no list of units.
	run, err := stocked.kept.Open(stocked.run["full"])
	must(t, err)
	again := *run
	again.tables, again.Keys, again.Scripts = maps.Clone(run.tables), nil, nil
	must(t, again.load())
	equal(t, again.Keys, run.Keys)
	other := *again.tables["outputs/out/sample.csv"]
	other.rows = append(slices.Clone(other.rows[1:]), []string{"somebody"})
	again.tables["outputs/out/sample.csv"], again.Keys = &other, nil
	must(t, again.load())
	if again.Keys != nil {
		t.Fatal(again.Keys)
	}
}

// Two versions of a measure are compared in a run that has the columns of both.
func TestBothMeasures(t *testing.T) {
	l := fixture(t)
	l.gauge(t, "elsewhere", 0, MeasureRequest{Construct: l.construct["trust"], Kind: "column", Column: column("data/shuffled.csv", "copy")})
	l.full(t)
	// Two runs have another file where the new version was read from.
	for _, id := range []string{"full", "missing"} {
		l.edit(t, id, id, func(r *Run) {
			v := *r.archive
			v.Manifest.Files = slices.Clone(v.Manifest.Files)
			at := slices.IndexFunc(v.Manifest.Files, func(f baseline.Source) bool { return f.Path == "data/shuffled.csv" })
			v.Manifest.Files[at].SHA256 = "another file"
			r.archive = &v
		})
	}
	// The third knows both, with a gap in the old column and another in the new.
	l.edit(t, "reduced", "full", func(r *Run) {
		r.tables = maps.Clone(r.tables)
		for _, gap := range []struct{ file, column, unit string }{{"data/panel.csv", "trust", "p10-01"}, {"data/shuffled.csv", "copy", "p11-01"}} {
			old, err := r.table(gap.file)
			must(t, err)
			next := *old
			next.rows = slices.Clone(old.rows)
			unit, at := slices.Index(old.header, "unit"), slices.Index(old.header, gap.column)
			i := slices.IndexFunc(next.rows, func(row []string) bool { return row[unit] == gap.unit })
			next.rows[i] = slices.Clone(next.rows[i])
			next.rows[i][at] = ""
			r.tables[gap.file] = &next
		}
	})
	l.link(t, "story", 2, "reduced", "resp", "speed-resp")
	l.link(t, "story", 2, "missing", "resp", "speed-resp")
	p := l.preview(t, "story", 2, op(t, "redefine", object{"element": "trust", "fields": object{"measure": l.measure["elsewhere"]}}))
	s := p.After[0].Sample[slices.IndexFunc(p.After[0].Sample, func(s SampleChange) bool { return s.Outcome == "resp" })]
	if s.Run == nil || *s.Run != stocked.run["reduced"] {
		t.Fatalf("%+v", s)
	}
	equal(t, []any{s.State, s.Before, s.After, s.Excluded, s.Readmitted}, []any{"known", 33, 33, []Exit{{"p11-01", []string{"copy"}}}, []string{"p10-01"}})
}
