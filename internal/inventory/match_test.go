package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type sampleColumn struct {
	Spec          string
	Sample_Period []string
	Script        string
	Source        string
	File, Column  string
	Values        []string
}

func (c sampleColumn) statement() Statement {
	return Statement{Spec: c.Spec, SamplePeriod: c.Sample_Period, Script: c.Script, Source: c.Source}
}

func (c sampleColumn) request() Import {
	r := Import{Head: Head{RequestID: "import"}, File: c.File, Outcome: "y", Focal: "xw", Columns: []ColumnImport{{Label: c.Column, Statement: c.statement()}}}
	switch {
	case c.Values != nil:
		r.Columns[0].Values = &Values{Terms: []TermValues{{"xw", c.Values[0], c.Values[1]}}, N: c.Values[2]}
	case strings.HasSuffix(c.File, ".tex"): // it has no header, so the cells are named
		r.Columns[0].Cells = &Layout{Terms: []TermAt{{"xw", &Spot{1, 2}, &Spot{1, 3}}}, N: &Spot{1, 4}}
	}
	return r
}

func sampleColumns(t testing.TB) map[string]sampleColumn {
	t.Helper()
	b, err := os.ReadFile(samples + "tables.json")
	must(t, err)
	var x struct{ Columns map[string]sampleColumn }
	must(t, json.Unmarshal(b, &x))
	return x.Columns
}

func (l *lab) imported(t testing.TB, r Import, dir string) (refs.Object, OldTable) {
	t.Helper()
	o, err := l.Import(context.Background(), study, me, r, dir)
	return o, decode[OldTable](t, o, err)
}

// confirm previews and confirms one column.
func (l *lab) confirm(t testing.TB, table refs.Ref, column string, run refs.Ref, dir string) (Preview, Column) {
	t.Helper()
	ctx := context.Background()
	r := MatchRequest{Head: Head{RequestID: "match", ID: table.ID, BaseVersion: table.Version}, Column: column, Run: run}
	p, err := l.Preview(ctx, study, r, dir)
	must(t, err)
	r.PreviewSHA256 = p.SHA256
	o, err := l.Confirm(ctx, study, me, r, dir)
	x := decode[OldTable](t, o, err)
	return p, x.Columns[slices.IndexFunc(x.Columns, func(c Column) bool { return c.Label == column })]
}

func (l *lab) now(t testing.TB, id, dir, column string) (Status, []string) {
	t.Helper()
	v, err := l.Table(context.Background(), study, id, dir)
	must(t, err)
	c := v.Table.Columns[slices.IndexFunc(v.Table.Columns, func(c Column) bool { return c.Label == column })]
	return c.Status, c.Reasons
}

func TestSampleTables(t *testing.T) {
	t.Parallel()
	want := answers(t).Old
	var gaps map[string][]string
	must(t, json.Unmarshal(want["gaps"], &gaps))
	columns := sampleColumns(t)
	if len(columns) != len(want)-1 {
		t.Fatal("cases without an answer")
	}
	before := state(t, samples+"project")
	for name, c := range columns {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			run, _ := withRuns(t, l, false)
			archived := state(t, l.Runs)
			o, x := l.imported(t, c.request(), samples+"project")
			if got := x.Columns[slices.IndexFunc(x.Columns, func(k Column) bool { return k.Label == c.Column })]; got.Status != Candidate || got.Match != nil {
				t.Fatal("matched before anybody confirmed", got)
			}
			_, col := l.confirm(t, o.Ref, c.Column, run, samples+"project")
			var status Status
			must(t, json.Unmarshal(want[name], &status))
			if col.Status != status {
				t.Fatal(col.Status, col.Reasons)
			}
			// The sample groups what is not stated and what was copied by hand.
			var got []string
			for _, r := range col.Reasons {
				if r == "transcribed" || slices.Contains([]string{"spec", "sample_period", "script", "source"}, r) {
					r = "metadata"
				}
				got = append(got, r)
			}
			slices.Sort(got)
			slices.Sort(gaps[name])
			if status == NumericMatch && !slices.Equal(slices.Compact(got), gaps[name]) {
				t.Fatal(got, gaps[name])
			}
			if again, reasons := l.now(t, o.Ref.ID, samples+"project", c.Column); again != status || !slices.Equal(reasons, col.Reasons) {
				t.Fatal(again, reasons)
			}
			equal(t, state(t, l.Runs), archived)
		})
	}
	t.Cleanup(func() { equal(t, state(t, samples+"project"), before) })
}

func TestCandidates(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	base, _ := withRuns(t, l, true)
	_, x := l.imported(t, sampleColumns(t)["wrong_n"].request(), samples+"project")
	equal(t, x.Candidates, []Likely{{"A", base, []string{"xw.estimate", "xw.se"}, []string{"different:xw.n"}, []string{}}, {"B", base, []string{"xw.estimate", "xw.se", "xw.n"}, []string{}, []string{}}})
	equal(t, x.Missing, []string{"columns[B].spec", "columns[B].sample_period", "columns[B].script", "columns[B].source"})
	l.distrust[base.ID] = true
	r := sampleColumns(t)["wrong_n"].request()
	r.RequestID, r.Focal, r.Outcome = "second", "", ""
	if _, x = l.imported(t, r, samples+"project"); len(x.Candidates) != 0 {
		t.Fatal("a run that is not trusted was offered")
	}
	if !slices.Contains(x.Missing, "outcome") || !slices.Contains(x.Missing, "focal") || !slices.Contains(x.Missing, "columns[A].estimate") {
		t.Fatal(x.Missing)
	}
}

// facts of the sample column that is reproduced, with one thing changed.
func TestStatements(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	c := sampleColumns(t)["confirmed"]
	e, err := l.evidence(study, run, useTable)
	must(t, err)
	p, err := l.open(samples + "project")
	must(t, err)
	defer p.close()
	file, err := p.table(context.Background(), c.File)
	must(t, err)
	for name, k := range map[string]struct {
		edit   func(x *OldTable, c *Column)
		status Status
		reason string
	}{
		"as it is": {func(*OldTable, *Column) {}, Reproduced, ""},
		"all stated": {func(_ *OldTable, c *Column) {
			c.Controls, c.FixedEffects, c.SEType, c.Cluster = []string{"w", "x"}, []string{"app"}, "cluster", "app"
		}, Reproduced, ""},
		"formula as spec":     {func(_ *OldTable, c *Column) { c.Spec = "y ~ x + w + xw | app" }, Reproduced, ""},
		"other outcome":       {func(x *OldTable, _ *Column) { x.Outcome = "z" }, Contradicted, "outcome"},
		"no outcome":          {func(x *OldTable, _ *Column) { x.Outcome = "" }, NumericMatch, "outcome"},
		"other focal term":    {func(x *OldTable, c *Column) { x.Focal, c.Terms[0].Name = "x", "x" }, Contradicted, "focal"},
		"other controls":      {func(_ *OldTable, c *Column) { c.Controls = []string{"x"} }, Contradicted, "controls"},
		"no controls":         {func(_ *OldTable, c *Column) { c.Controls = []string{} }, Contradicted, "controls"},
		"unknown term":        {func(_ *OldTable, c *Column) { c.Terms = append(c.Terms, Term{Name: "other", Estimate: "1"}) }, Contradicted, "controls"},
		"other fixed effects": {func(_ *OldTable, c *Column) { c.FixedEffects = []string{"app", "month"} }, Contradicted, "fixed_effects"},
		"no fixed effects":    {func(_ *OldTable, c *Column) { c.FixedEffects = []string{} }, Contradicted, "fixed_effects"},
		"other errors":        {func(_ *OldTable, c *Column) { c.SEType = "robust" }, Contradicted, "se_type"},
		"other cluster":       {func(_ *OldTable, c *Column) { c.Cluster = "month" }, Contradicted, "cluster"},
		"other spec":          {func(_ *OldTable, c *Column) { c.Spec = "simple" }, Contradicted, "spec"},
		"no spec":             {func(_ *OldTable, c *Column) { c.Spec = "" }, NumericMatch, "spec"},
		"other period":        {func(_ *OldTable, c *Column) { c.SamplePeriod = []string{"2025-01", "2025-09"} }, Contradicted, "sample_period"},
		"period in years":     {func(_ *OldTable, c *Column) { c.SamplePeriod = []string{"2025", "2025"} }, NumericMatch, "sample_period"},
		"no period":           {func(_ *OldTable, c *Column) { c.SamplePeriod = nil }, NumericMatch, "sample_period"},
		"other script":        {func(_ *OldTable, c *Column) { c.Script = "other.py" }, Contradicted, "script"},
		"script elsewhere":    {func(_ *OldTable, c *Column) { c.Script = "old/estimate.py" }, NumericMatch, "script"},
		"other source":        {func(_ *OldTable, c *Column) { c.Source = "other.csv" }, Contradicted, "source"},
		"no source":           {func(_ *OldTable, c *Column) { c.Source = "" }, NumericMatch, "source"},
		"typed in":            {func(_ *OldTable, c *Column) { c.Transcribed = true }, NumericMatch, "transcribed"},
		"no error":            {func(_ *OldTable, c *Column) { c.Terms[0].SE = "" }, Candidate, "absent:se"},
		"no count":            {func(_ *OldTable, c *Column) { c.N = "" }, Candidate, "absent:n"},
		"no estimate":         {func(_ *OldTable, c *Column) { c.Terms[0].Estimate = "" }, Candidate, "absent:estimate"},
		"other estimate":      {func(_ *OldTable, c *Column) { c.Terms[0].Estimate = "0.682733560187" }, Candidate, "different:xw.estimate"},
		"other error":         {func(_ *OldTable, c *Column) { c.Terms[0].SE = "0.12" + "3" + "1" }, Candidate, "different:xw.se"},
		"fewer decimals":      {func(_ *OldTable, c *Column) { c.Terms[0].Estimate = "0.683" }, Reproduced, ""},
		"cut and not rounded": {func(_ *OldTable, c *Column) { c.Terms[0].Estimate = "0.682" }, Candidate, "different:xw.estimate"},
		"an unclear second row": {func(_ *OldTable, c *Column) {
			c.Terms = append(c.Terms, Term{Name: "x"})
			c.Unclear = []Unclear{{"x", fieldEstimate, nil, "?"}}
		}, Candidate, "unclear:x.estimate"},
		"a wrong second row":  {func(_ *OldTable, c *Column) { c.Terms = append(c.Terms, Term{Name: "x", Estimate: "99.0"}) }, Candidate, "different:x.estimate"},
		"an unknown constant": {func(_ *OldTable, c *Column) { c.Terms = append(c.Terms, Term{Name: "Constant", Estimate: "1.0"}) }, Candidate, "unchecked:Constant.estimate"},
		"both wrong":          {func(x *OldTable, c *Column) { x.Outcome = "z"; c.N = "1" }, Contradicted, "outcome"},
	} {
		x, err := p.build(c.request(), file)
		must(t, err)
		k.edit(&x, &x.Columns[0])
		f, _, _ := weigh(x, x.Columns[0], e, file)
		status, reasons := judge(f)
		if status != k.status || k.reason != "" && !slices.Contains(reasons, k.reason) || k.reason == "" && len(reasons) > 0 {
			t.Errorf("%s: %s %v", name, status, reasons)
		}
	}
	// The same numbers prove less when the run was not compared, or not with this
	// file, or did not agree.
	x, err := p.build(c.request(), file)
	must(t, err)
	for reason, edit := range map[string]func(e *evidence){
		"comparison":     func(e *evidence) { e.comparison = nil },
		"not_reproduced": func(e *evidence) { d := *e.comparison; d.Reproduced = false; e.comparison = &d },
		"reference":      func(e *evidence) { e.reference = strings.Repeat("0", 64) },
		"column": func(e *evidence) {
			d := *e.manifest.Extract
			d.Estimate.EstimateField, d.Estimate.SEField, d.N.Field, e.manifest.Extract = 7, 9, 7, &d
		},
		"only the error": func(e *evidence) { d := *e.manifest.Extract; d.Estimate.SEField = 9; e.manifest.Extract = &d },
		"only the count": func(e *evidence) { d := *e.manifest.Extract; d.N.Field = 7; e.manifest.Extract = &d },
		"other lines": func(e *evidence) {
			d, n := *e.comparison, *e.comparison.NumericDetails
			n.Estimate.Reference.Line = 3
			d.NumericDetails, e.comparison = &n, &d
		},
	} {
		k := *e
		edit(&k)
		f, _, _ := weigh(x, x.Columns[0], &k, file)
		if len(reason) > 14 || strings.Contains(reason, " ") {
			reason = "column"
		}
		if status, reasons := judge(f); status != NumericMatch || !slices.Equal(reasons, []string{reason}) {
			t.Error(reason, status, reasons)
		}
	}
	// A count that the comparison read outside the table is made up for here.
	k := *e
	d := *e.manifest.Extract
	d.N.Field, k.manifest.Extract = 2, &d
	f, _, supplement := weigh(x, x.Columns[0], &k, file)
	if status, _ := judge(f); status != Reproduced || !slices.Equal(supplement, []string{"n"}) {
		t.Error(status, supplement)
	}
	k = *e
	k.terms = map[string]estimate{"xw": {"0.7", "0.1"}}
	f, _, _ = weigh(x, x.Columns[0], &k, file)
	if status, _ := judge(f); status != Candidate {
		t.Error("the two reports of the run disagree", status)
	}
	k.model = nil
	f, _, _ = weigh(x, x.Columns[0], &k, file)
	if status, reasons := judge(f); status != Candidate || !slices.Equal(reasons, []string{"model_report"}) {
		t.Error(status, reasons)
	}
}

func TestNeverReproducedByHand(t *testing.T) {
	t.Parallel()
	for _, f := range []facts{{matched: true, transcribed: true}, {matched: true, transcribed: true, unproven: []string{"reference"}}} {
		if status, reasons := judge(f); status != NumericMatch || !slices.Contains(reasons, "transcribed") {
			t.Fatal(status, reasons)
		}
	}
	for want, c := range map[string]Column{"依图标注，尚未复现": {Transcribed: true, Status: Reproduced}, "数值相符，尚未复现": {Status: NumericMatch}} {
		if c.StatusLabel() != want {
			t.Fatal(c.StatusLabel())
		}
	}
	l := fresh(t)
	withRuns(t, l, false)
	c := sampleColumns(t)["image"]
	r := c.request()
	r.Columns[0].Values = nil
	_, err := l.Import(context.Background(), study, me, r, samples+"project")
	is(t, err, refs.ErrInvalid)
	// Numbers of a table come from its cells and from nowhere else.
	r = sampleColumns(t)["confirmed"].request()
	r.Columns[0].Values = &Values{Terms: []TermValues{{"xw", "1", "1"}}, N: "1"}
	_, err = l.Import(context.Background(), study, me, r, samples+"project")
	is(t, err, refs.ErrInvalid)
	// A new version cannot move to a file that is easier to prove.
	o, x := l.imported(t, c.request(), samples+"project")
	if !x.Columns[0].Transcribed || x.Columns[0].TranscribedBy != "researcher" || x.Columns[0].Terms[0].Cell != nil {
		t.Fatal(x.Columns[0])
	}
	r = sampleColumns(t)["confirmed"].request()
	r.Head = Head{RequestID: "swap", ID: o.Ref.ID, BaseVersion: 1}
	_, err = l.Import(context.Background(), study, me, r, samples+"project")
	is(t, err, refs.ErrInvalid)
}

func (l *lab) project(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"a/old.csv", "scan.pbm"} {
		b, err := os.ReadFile(samples + "project/" + name)
		must(t, err)
		write(t, dir, map[string]string{name: string(b)})
	}
	return dir
}

func TestFallsBack(t *testing.T) {
	t.Parallel()
	for reason, edit := range map[string]func(l *lab, dir string, run refs.Ref) error{
		"table_changed": func(_ *lab, dir string, _ refs.Ref) error {
			f, err := os.OpenFile(dir+"/a/old.csv", os.O_APPEND|os.O_WRONLY, 0)
			if err == nil {
				_, err = f.WriteString("\n")
			}
			return errors.Join(err, f.Close())
		},
		"table_unread":  func(_ *lab, dir string, _ refs.Ref) error { return os.Remove(dir + "/a/old.csv") },
		"run_untrusted": func(l *lab, _ string, r refs.Ref) error { l.distrust[r.ID] = true; return nil },
		"run_changed": func(l *lab, _ string, r refs.Ref) error {
			at := filepath.Join(l.Runs, r.ID, "outputs/out/model.json")
			return errors.Join(os.Chmod(at, 0600), os.WriteFile(at, []byte("{}"), 0600))
		},
		"comparison_changed": func(l *lab, _ string, r refs.Ref) error {
			dir := filepath.Join(l.Runs, r.ID)
			return errors.Join(os.Chmod(dir, 0700), os.Remove(dir+"/comparison.json"))
		},
	} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			run, _ := withRuns(t, l, false)
			dir := l.project(t)
			o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), dir)
			if _, c := l.confirm(t, o.Ref, "A", run, dir); c.Status != Reproduced {
				t.Fatal(c.Status, c.Reasons)
			}
			must(t, edit(l, dir, run))
			if status, reasons := l.now(t, o.Ref.ID, dir, "A"); status != Candidate || !slices.Equal(reasons, []string{reason}) {
				t.Fatal(status, reasons)
			}
			if status, reasons := l.now(t, o.Ref.ID, dir, "B"); status != Candidate || !slices.Equal(reasons, []string{"no_run"}) {
				t.Fatal(status, reasons)
			}
		})
	}
}

// A comparison that is made later does not lift a column by itself.
func TestLaterComparison(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	run, _ := withRuns(t, l, true)
	wrong := run
	wrong.SHA256 = strings.Repeat("0", 64)
	l.runs = append(l.runs, wrong) // trusted under a digest that it does not have
	_, err := l.evidence(study, wrong, useTable)
	is(t, err, ErrRun)
	dir := l.project(t)
	o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), dir)
	_, c := l.confirm(t, o.Ref, "A", run, dir)
	if c.Status != NumericMatch || !slices.Equal(c.Reasons, []string{"comparison"}) {
		t.Fatal(c.Status, c.Reasons)
	}
	must(t, compare(filepath.Join(l.Runs, run.ID)))
	if status, reasons := l.now(t, o.Ref.ID, dir, "A"); status != Candidate || !slices.Equal(reasons, []string{"comparison_changed"}) {
		t.Fatal(status, reasons)
	}
}

func TestConfirm(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	setup := func(t *testing.T) (*lab, refs.Ref, string, MatchRequest) {
		l := fresh(t)
		run, _ := withRuns(t, l, false)
		dir := l.project(t)
		o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), dir)
		r := MatchRequest{Head: Head{RequestID: "m", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}
		p, err := l.Preview(ctx, study, r, dir)
		must(t, err)
		r.PreviewSHA256 = p.SHA256
		return l, run, dir, r
	}
	t.Run("refusals", func(t *testing.T) {
		t.Parallel()
		l, run, dir, good := setup(t)
		try := func(want error, by refs.Actor, edit func(*MatchRequest)) {
			t.Helper()
			r := good
			edit(&r)
			_, err := l.Confirm(ctx, study, by, r, dir)
			is(t, err, want)
			if err != nil && (strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), l.Runs)) {
				t.Fatal(err)
			}
		}
		try(refs.ErrIdentity, refs.Assistant("job", "seat"), func(*MatchRequest) {})
		try(ErrPreview, me, func(r *MatchRequest) { r.PreviewSHA256 = "" })
		try(ErrPreview, me, func(r *MatchRequest) { r.Column = "B" })
		try(refs.ErrInvalid, me, func(r *MatchRequest) { r.Column = "C" })
		try(refs.ErrInvalid, me, func(r *MatchRequest) { r.BaseVersion = 0 })
		try(refs.ErrInvalid, me, func(r *MatchRequest) { r.Run.Kind = "script" })
		try(refs.ErrInvalid, me, func(r *MatchRequest) { r.Run.ID = "../" + run.ID })
		try(errRevoked, me, func(r *MatchRequest) { r.Run.SHA256 = strings.Repeat("0", 64) })
		l.Runs += "/none"
		try(ErrRun, me, func(*MatchRequest) {})
		l.Runs = strings.TrimSuffix(l.Runs, "/none")
		try(nil, me, func(*MatchRequest) {})
		try(nil, me, func(*MatchRequest) {}) // the same request again
		try(refs.ErrConflict, me, func(r *MatchRequest) { r.Column = "B" })
		var stale *refs.Stale
		good.RequestID = "late"
		if _, err := l.Confirm(ctx, study, me, good, dir); !errors.As(err, &stale) {
			t.Fatal(err)
		}
	})
	for name, c := range map[string]struct {
		edit func(l *lab, dir string, run refs.Ref) error
		want error
	}{
		"table": {func(_ *lab, dir string, _ refs.Ref) error {
			return os.WriteFile(dir+"/a/old.csv", []byte("a,b\n"), 0600)
		}, ErrSource},
		"trust": {func(l *lab, _ string, r refs.Ref) error { l.distrust[r.ID] = true; return nil }, errRevoked},
		"access": {func(l *lab, _ string, _ refs.Ref) error {
			l.refuse = func(string, []Target) error { return errRevoked }
			return nil
		}, errRevoked},
		"comparison": {func(l *lab, _ string, r refs.Ref) error {
			dir := filepath.Join(l.Runs, r.ID)
			return errors.Join(os.Chmod(dir, 0700), os.Remove(dir+"/comparison.json"))
		}, ErrPreview},
		"run": {func(l *lab, _ string, r refs.Ref) error {
			at := filepath.Join(l.Runs, r.ID, "run.json")
			return errors.Join(os.Chmod(at, 0600), os.WriteFile(at, []byte("{}"), 0600))
		}, ErrPreview},
	} {
		t.Run("changed before publishing/"+name, func(t *testing.T) {
			t.Parallel()
			l, run, dir, r := setup(t)
			l.pause = func(stage string) {
				if stage == "confirm" {
					must(t, c.edit(l, dir, run))
				}
			}
			_, err := l.Confirm(ctx, study, me, r, dir)
			is(t, err, c.want)
			l.refuse = nil
			if _, x, err := l.stored(study, r.ID, 0); err != nil || x.Columns[0].Match != nil {
				t.Fatal("published all the same", err)
			}
		})
	}
}

func TestImport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := l.project(t)
	write(t, dir, map[string]string{"stack.csv": ",(1),(2)\nX × W,0.683***,x?\n,(0.123),(0.2)\nN,64,\"1,234\"\nNotes: standard errors in parentheses /home/someone/a b\n",
		"two.html": "<table><tr><td>1</td></tr></table><table><tr><td>2</td></tr></table>", "big.csv": strings.Repeat("a,b\n", 100), "secrets/t.csv": "term,estimate,se\n"})
	r := Import{Head: Head{RequestID: "s"}, File: "stack.csv", Outcome: "y", Focal: "xw", Names: map[string]string{"X × W": "xw"}, Columns: []ColumnImport{{Label: "(1)", Statement: sampleColumns(t)["confirmed"].statement()}}}
	o, x := l.imported(t, r, dir)
	one, two := x.Columns[0], x.Columns[1]
	equal(t, one.Terms, []Term{{"xw", "X × W", "0.683", "0.123", "***", 3, &Spot{2, 2}, &Spot{3, 2}}})
	equal(t, two.Unclear, []Unclear{{"xw", fieldEstimate, &Spot{2, 3}, "x?"}})
	if two.N != "1234" || one.N != "64" || !slices.Contains(x.Missing, "columns[(2)].estimate") || slices.Contains(x.Missing, "columns[(1)].spec") {
		t.Fatal(x)
	}
	if _, c := l.confirm(t, o.Ref, "(1)", run, dir); c.Status != NumericMatch || !slices.Equal(c.Reasons, []string{"reference", "column"}) {
		t.Fatal(c.Status, c.Reasons)
	}
	// The match stays while its column says the same, and goes with any other word.
	r.Head = Head{RequestID: "s2", ID: o.Ref.ID, BaseVersion: 2}
	r.Columns = append(r.Columns, ColumnImport{Label: "(2)", Statement: Statement{Spec: "simple"}})
	if _, x = l.imported(t, r, dir); x.Columns[0].Match == nil || x.Columns[0].Status != NumericMatch || x.Columns[1].Spec != "simple" {
		t.Fatal(x.Columns)
	}
	r.Head = Head{RequestID: "s3", ID: o.Ref.ID, BaseVersion: 3}
	r.Columns[0].Script = ""
	if _, x = l.imported(t, r, dir); x.Columns[0].Match != nil || x.Columns[0].Status != Candidate {
		t.Fatal(x.Columns[0])
	}

	plain := func() Import {
		return Import{Head: Head{RequestID: "bad"}, File: "a/old.csv", Focal: "xw", Columns: []ColumnImport{{Label: "A"}}}
	}
	at := func(e, s Spot) *Layout { return &Layout{Terms: []TermAt{{"xw", &e, &s}}} }
	for name, c := range map[string]struct {
		want error
		edit func(*Import)
	}{
		"hidden":           {ErrHidden, func(r *Import) { r.File = "secrets/t.csv" }},
		"hidden otherwise": {ErrHidden, func(r *Import) { r.File = "Secrets/t.csv" }},
		"absolute":         {refs.ErrInvalid, func(r *Import) { r.File = dir + "/a/old.csv" }},
		"outside":          {refs.ErrInvalid, func(r *Import) { r.File = "../x.csv" }},
		"none":             {ErrMissing, func(r *Import) { r.File = "a/none.csv" }},
		"which table":      {refs.ErrInvalid, func(r *Import) { r.File = "two.html" }},
		"no layout":        {ErrLayout, func(r *Import) { r.File, r.Table = "two.html", 1 }},
		"unknown column":   {refs.ErrInvalid, func(r *Import) { r.Columns[0].Label = "C" }},
		"twice":            {refs.ErrInvalid, func(r *Import) { r.Columns = append(r.Columns, r.Columns[0]) }},
		"cells outside":    {refs.ErrInvalid, func(r *Import) { r.Columns[0].Cells = at(Spot{9, 9}, Spot{2, 3}) }},
		"no cell":          {refs.ErrInvalid, func(r *Import) { r.Columns[0].Cells = &Layout{} }},
		"one cell for two": {refs.ErrInvalid, func(r *Import) {
			r.Columns = []ColumnImport{{Label: "A", Cells: at(Spot{2, 2}, Spot{2, 3})}, {Label: "B", Cells: at(Spot{2, 2}, Spot{2, 5})}}
		}},
		"period":        {refs.ErrInvalid, func(r *Import) { r.Columns[0].SamplePeriod = []string{"2025-13", "2025-14"} }},
		"period turned": {refs.ErrInvalid, func(r *Import) { r.Columns[0].SamplePeriod = []string{"2025-02", "2025-01"} }},
		"script place":  {refs.ErrInvalid, func(r *Import) { r.Columns[0].Script = "/home/x.R" }},
		"spec place":    {refs.ErrInvalid, func(r *Import) { r.Columns[0].Spec = "in " + dir }},
	} {
		r := plain()
		c.edit(&r)
		_, err := l.Import(ctx, study, me, r, dir)
		if !errors.Is(err, c.want) || strings.Contains(err.Error(), dir) {
			t.Error(name, err)
		}
	}
	small := standard
	small.table = 100
	l.limits = &small
	r = plain()
	r.File = "big.csv"
	var limit *Limit
	if _, err := l.Import(ctx, study, me, r, dir); !errors.As(err, &limit) || limit.Path != "big.csv" {
		t.Fatal(err)
	}
	l.limits = nil
	if all := l.written(t); strings.Contains(all, dir) || strings.Contains(all, "someone") {
		t.Fatal("a place on the disk was stored")
	}
	l.pause = func(string) { l.refuse = func(string, []Target) error { return errRevoked } }
	_, err := l.Import(ctx, study, me, plain(), dir)
	is(t, err, errRevoked)
	_, err = l.Table(ctx, study, o.Ref.ID, dir)
	is(t, err, errRevoked)
}

func TestTables(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dir := write(t, t.TempDir(), map[string]string{"t.csv": "a,/home/someone/x\n1,2\n"})
	tables, err := l.Tables(context.Background(), study, dir, "t.csv")
	must(t, err)
	if len(tables) != 1 || tables[0].at(Spot{1, 2}).Text != cut || tables[0].at(Spot{2, 1}).Text != "1" {
		t.Fatal(tables[0].Cells)
	}
	l.refuse = func(_ string, targets []Target) error {
		if len(targets) > 0 {
			return errRevoked
		}
		return nil
	}
	_, err = l.Tables(context.Background(), study, dir, "t.csv")
	is(t, err, errRevoked)
}
