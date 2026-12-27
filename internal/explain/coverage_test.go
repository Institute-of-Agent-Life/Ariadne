package explain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type coverageCase struct {
	Constraints  []Constraint
	Observations []map[string]any
}

// examplesOfCoverage turns the observations of the example into what reading a
// run gives: the value of the lever, and everything else to compare.
func examplesOfCoverage(t *testing.T) (map[string]*Coverage, map[string][]observation) {
	var doc struct {
		Term   string
		Levers []LeverSpec
		Flags  map[string]struct{ Terms []string }
		Fixed  map[string]any
		Cases  map[string]coverageCase
	}
	must(t, json.Unmarshal(get[[]byte](t)(os.ReadFile(examples+"coverage.json")), &doc))
	fixed := func(x map[string]any) profile {
		p := profile{"term": text(x["term"])}
		for k := range doc.Fixed {
			p[k] = text(x[k])
		}
		return p
	}
	declared, seen := map[string]*Coverage{}, map[string][]observation{}
	for name, c := range doc.Cases {
		base := map[string]any{"term": doc.Term}
		for k, v := range doc.Fixed {
			base[k] = v
		}
		d := &Coverage{Term: doc.Term, Levers: []Lever{{LeverSpec: doc.Levers[0]}}, Constraints: c.Constraints, Fixed: fixed(base)}
		for i, o := range c.Observations {
			value := o["argv"].([]any)[1].(string)
			x := observation{run: fmt.Sprint(i), at: Combination{value}, profile: fixed(o)}
			if text(o["terms"]) != text(doc.Flags[value].Terms) {
				x.off = append(x.off, "terms")
			}
			x.estimate, x.se = exact(text(o["estimate"])), exact(o["se"].(string))
			if i == 0 {
				d.Direction = [3]string{Negative, None, Positive}[x.estimate.Sign()+1]
			}
			seen[name] = append(seen[name], x)
		}
		declared[name] = d
	}
	return declared, seen
}

func TestCoverageExamples(t *testing.T) {
	var want struct {
		Coverage map[string]struct {
			Legal, Checked int
			Enumerated     bool
			States         map[string]string
			Incomparable   []struct {
				Index  int
				Fields []string
			} `json:"not_comparable"`
			Counts       map[string]int
			Uncovered    []string
			WorstChecked *float64 `json:"worst_checked"`
			WorstOverall *float64 `json:"worst_overall"`
			Bounds       *[2]float64
		}
	}
	must(t, json.Unmarshal(get[[]byte](t)(os.ReadFile(examples+"expected.json")), &want))
	declared, seen := examplesOfCoverage(t)
	sentences := map[string]string{
		"middle":      "已查 4 种，其中 1 种反向、0 种为零",
		"all":         "全部允许情形同向",
		"ends":        "已查 2 种均同向；允许的 4 种中有 2 种没有结果，未查完",
		"zero":        "已查 4 种，其中 0 种反向、1 种为零",
		"missing":     "已查 3 种均同向；允许的 4 种中有 1 种没有结果，未查完",
		"conflict":    "已查 3 种均同向；允许的 4 种中有 1 种结果互相冲突，未查完",
		"constrained": "全部允许情形同向",
		"period":      "已查 3 种均同向；允许的 4 种中有 1 种没有结果，未查完",
		"neutral":     "已查 4 种，其中 1 种为正、1 种为负、2 种为零；基准估计为零，不判断方向",
	}
	if len(want.Coverage) != len(sentences) {
		t.Fatal(len(want.Coverage))
	}
	for name, w := range want.Coverage {
		x := get[*Covered](t)(declared[name].tally(seen[name]))
		if x.Legal != w.Legal || x.Checked != w.Checked || x.Enumerated != w.Enumerated || text(x.Counts) != text(w.Counts) {
			t.Fatalf("%s %+v", name, x)
		}
		states, uncovered := map[string]string{}, []string{}
		for _, c := range x.Combinations {
			states[c.At[0]] = c.State
		}
		for _, c := range x.Uncovered {
			uncovered = append(uncovered, c[0])
		}
		if text(states) != text(w.States) || !slices.Equal(uncovered, w.Uncovered) {
			t.Fatal(name, states, uncovered)
		}
		if text([]any{x.WorstChecked, x.WorstOverall, x.Bounds}) != text([]any{w.WorstChecked, w.WorstOverall, w.Bounds}) {
			t.Fatal(name, text(x))
		}
		if (x.WorstOverall == nil && x.Bounds == nil) != (x.Note == "未查完") {
			t.Fatal(name, x.Note)
		}
		if len(x.NotComparable) != len(w.Incomparable) {
			t.Fatal(name, x.NotComparable)
		}
		for i, n := range w.Incomparable {
			if x.NotComparable[i].Run != fmt.Sprint(n.Index) || !slices.Equal(x.NotComparable[i].Fields, n.Fields) {
				t.Fatal(name, x.NotComparable)
			}
		}
		if x.Sentence != sentences[name] {
			t.Fatal(name, x.Sentence)
		}
	}
}

// many declares levers with this many values each.
func many(sizes ...int) *Coverage {
	c := &Coverage{Direction: Positive, Fixed: profile{}}
	for i, n := range sizes {
		l := Lever{LeverSpec: LeverSpec{ID: fmt.Sprintf("l%d", i)}}
		for v := range n {
			l.Values = append(l.Values, fmt.Sprint(v))
		}
		c.Levers = append(c.Levers, l)
	}
	return c
}

func seenAt(run string, estimate, se string, at ...string) observation {
	return observation{run: run, at: at, profile: profile{}, estimate: exact(estimate), se: exact(se)}
}

func TestCoverageSizes(t *testing.T) {
	// A product that would overflow is refused before anything is made.
	big := []int{}
	for range 40 {
		big = append(big, 64)
	}
	_, err := many(big...).count()
	refused(t, err, "too_many_combinations")
	_, err = many(1024, 1025).count()
	refused(t, err, "too_many_combinations")

	x := get[*Covered](t)(many(64, 64).tally(nil))
	if !x.Enumerated || x.Legal != 4096 || len(x.Uncovered) != 4096 {
		t.Fatal(x.Legal, x.Enumerated)
	}
	c := many(4097)
	x = get[*Covered](t)(c.tally([]observation{seenAt("a", "2", "1", "0")}))
	if x.Enumerated || x.Legal != 4097 || x.Checked != 1 || len(x.Uncovered) != 0 || x.WorstOverall != nil || x.Note != "未查完" || strings.Contains(x.Sentence, "全部") {
		t.Fatalf("%+v", x)
	}
	// Even a complete one is not called unanimous when it was not listed.
	all := []observation{}
	for _, v := range c.Levers[0].Values {
		all = append(all, seenAt(v, "2", "1", v))
	}
	against := slices.Clone(all)
	for _, v := range c.Levers[0].Values {
		against = append(against, seenAt("again "+v, "3", "1", v))
	}
	for name, w := range map[string]struct {
		seen                        []observation
		checked, conflict, noResult int
	}{"all": {all, 4097, 0, 0}, "conflicts": {against, 0, 4097, 0}, "some": {against[:5000], 4097 - 903, 903, 0}, "few": {all[:7], 7, 0, 4090}} {
		x = get[*Covered](t)(c.tally(w.seen))
		if x.Enumerated || len(x.Combinations)+len(x.Uncovered) > 0 || x.WorstOverall != nil || strings.Contains(x.Sentence, "全部") {
			t.Fatal(name, x.Sentence, len(x.Combinations), len(x.Uncovered))
		}
		if x.Checked != w.checked || x.Conflict != w.conflict || x.NoResult != w.noResult || x.Counts[NoResult] != w.noResult || (x.WorstChecked != nil) != (w.checked > 0) {
			t.Fatal(name, x.Counts, x.Checked)
		}
	}
	// What counts is what the constraints leave.
	c = many(16, 512)
	c.Constraints = []Constraint{{When: map[string]string{"l0": "0"}, Allow: map[string][]string{"l1": {"0"}}}}
	for i := 9; i < 16; i++ {
		c.Constraints = append(c.Constraints, Constraint{When: map[string]string{"l0": fmt.Sprint(i)}, Allow: map[string][]string{"l1": {"0"}}})
	}
	c.Constraints[0].Allow["l1"] = c.Levers[1].Values[:504]
	for i := 1; i < 8; i++ {
		c.Constraints[i].Allow["l1"] = c.Levers[1].Values[:1]
	}
	c.Constraints = append(c.Constraints, Constraint{When: map[string]string{"l0": "8"}, Allow: map[string][]string{"l1": c.Levers[1].Values[:1]}})
	x = get[*Covered](t)(c.tally(nil))
	if x.Legal != 504+7*512+8 || !x.Enumerated || len(x.Uncovered) != x.Legal {
		t.Fatal(x.Legal, x.Enumerated)
	}
}

func TestCoverageConflicts(t *testing.T) {
	c := many(1)
	for _, o := range []observation{seenAt("b", "2.0000000001", "1", "0"), seenAt("b", "2", "1.1", "0")} {
		x := get[*Covered](t)(c.tally([]observation{seenAt("a", "2", "1", "0"), o}))
		if x.Conflict != 1 || x.Checked != 0 || x.WorstChecked != nil || x.Combinations[0].Estimate != nil || !strings.Contains(x.Sentence, "没有可用的已查情形") {
			t.Fatalf("%+v", x)
		}
	}
	// The same number written in another way is no conflict.
	x := get[*Covered](t)(c.tally([]observation{seenAt("a", "2", "1", "0"), seenAt("b", "2.0", "1e0", "0")}))
	if x.Checked != 1 || len(x.Combinations[0].Runs) != 2 || x.Sentence != "全部允许情形同向" {
		t.Fatalf("%+v", x)
	}
	c.Direction = Negative
	x = get[*Covered](t)(c.tally([]observation{seenAt("a", "2", "1", "0")}))
	if *x.WorstChecked != -2 || x.Counts[Opposite] != 1 {
		t.Fatalf("%+v", x)
	}
	// A run without a number of its own never counts as checked.
	none := seenAt("a", "2", "1", "0")
	none.reason, none.estimate = OutputMissing, nil
	x = get[*Covered](t)(c.tally([]observation{none}))
	if x.Checked != 0 || x.NoResult != 1 || len(x.Unused) != 1 {
		t.Fatalf("%+v", x)
	}
}

// A number that is only rounding has no sign to count.
func TestSignOfAlmostNothing(t *testing.T) {
	j := &refs.Journal{Root: get[*os.Root](t)(os.OpenRoot(t.TempDir()))}
	defer j.Root.Close()
	ask := CoverageRequest{RequestID: "zero", ID: "zero", Term: "xw", Levers: []LeverSpec{{ID: "spec", Target: CommandFlag, Name: "--spec", Values: []string{"main"}}}}
	runs, id := archive(t, "base", level)
	s := &study{&Store{Runs: runs, Gate: &open{}, Journal: j}, map[string]string{"zero": id}}
	ask.Base = s.run(t, "zero")
	o := get[refs.Object](t)(s.Declare(synthetic, refs.Researcher(), ask))
	if c := get[Coverage](t)(refs.Read[Coverage](o)); c.Direction != None {
		t.Fatalf("%+v", c)
	}
	tiny := edit{name: "tiny", files: map[string]func(string) string{"estimate.py": func(s string) string {
		return strings.Replace(s, "    scores = {a:[0.]*k", "    beta = [b+1.234567e-13 for b in beta]\n    scores = {a:[0.]*k", 1)
	}}}
	_, s.ids["tiny"] = archive(t, "base", level, tiny)
	ask.RequestID, ask.ID, ask.Base = "tiny", "tiny", s.run(t, "tiny")
	_, err := s.Declare(synthetic, refs.Researcher(), ask)
	refused(t, err, "base_unusable", "sign_undetermined")

	m := tableModel{columns: map[string][]float64{"x": {-1, -1, 1, 1}, "y": {1, 2, 2, 1 + 1e-12}}, labels: map[string][]string{}, terms: []estmodel.Term{linearTerm("x")}, se: "iid", constant: true}
	if v := m.verify(t); !v.negligible() || *v.Estimate == 0 {
		t.Fatal(*v.Estimate)
	}
	m.columns["y"][3] = 1 + 1e-9
	if m.verify(t).negligible() {
		t.Fatal("a real number was called rounding")
	}
}

func TestCoverageConstraints(t *testing.T) {
	c := many(2, 3)
	c.Constraints = []Constraint{{When: map[string]string{"l0": "1"}, Allow: map[string][]string{"l1": {"0", "2"}}}}
	x := get[*Covered](t)(c.tally([]observation{seenAt("a", "2", "1", "1", "1"), seenAt("b", "2", "1", "1", "2"), seenAt("c", "2", "1", "1", "9")}))
	if x.Legal != 5 || x.Checked != 1 || len(x.NotComparable) != 2 || x.NotComparable[0].Fields[0] != "constraints" || x.NotComparable[1].Fields[0] != "levers.l1" {
		t.Fatalf("%+v", x)
	}
	for _, bad := range []Constraint{
		{},
		{When: map[string]string{"l0": "1"}},
		{When: map[string]string{"l0": "7"}, Allow: map[string][]string{"l1": {"0"}}},
		{When: map[string]string{"l9": "0"}, Allow: map[string][]string{"l1": {"0"}}},
		{When: map[string]string{"l0": "1"}, Allow: map[string][]string{"l1": {}}},
		{When: map[string]string{"l0": "1"}, Allow: map[string][]string{"l1": {"7"}}},
	} {
		c.Constraints = []Constraint{bad}
		_, err := c.count()
		refused(t, err, "invalid_constraint")
	}
	c = many(1)
	c.Constraints = []Constraint{{When: map[string]string{"l0": "0"}, Allow: map[string][]string{"l0": {"0"}}}}
	get[int](t)(c.count())
}

// study holds runs of one study that differ in what is changed.
type study struct {
	*Store
	ids map[string]string
}

// onX makes x the target, which both sets of terms of the example have.
var onX = edit{name: "x", files: map[string]func(string) string{
	"study.lineage.json": func(s string) string {
		s = strings.Replace(s, `"term": "xw",`, `"term": "x",`, 1)
		return strings.Replace(s, `"term": "xw"`, `"term": "x"`, 1)
	},
	"levers.json": func(s string) string {
		return strings.Replace(s, `"levers": [`, `"levers": [{"id": "restore_record", "kind": "set", "domain": "record", "flag": "--restore-record", "label": "合成"},`, 1)
	},
}, m: func(m *baseline.Manifest) { m.Target.Term = "x" }}

// level makes y follow x in one product and go against it in another that has the
// same x and w. Together they give no term with x any effect, not even rounding,
// but each of them moves, so that there is a standard error.
var level = edit{name: "level", files: map[string]func(string) string{"panel.csv": func(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	header := strings.Split(strings.TrimSpace(lines[0]), ",")
	x, y, app, month := slices.Index(header, "x"), slices.Index(header, "y"), slices.Index(header, "app"), slices.Index(header, "month")
	x2, w, xw, z, xz := slices.Index(header, "x2"), slices.Index(header, "w"), slices.Index(header, "xw"), slices.Index(header, "z"), slices.Index(header, "xz")
	for i, l := range lines[1:] {
		row := strings.Split(strings.TrimSpace(l), ",")
		if row[y] != "" {
			row[y] = "5"
		}
		if a := row[app]; a == "a0" || a == "a1" {
			// Eight months, so that every mean is exact.
			var m int
			fmt.Sscanf(row[month], "2025-%d", &m)
			row[x], row[x2], row[y] = fmt.Sprint(m), fmt.Sprint(m*m), "5"
			row[xw], row[xz] = product(row[x], row[w]), product(row[x], row[z])
			if a == "a0" && m == 1 || a == "a1" && m == 8 {
				row[y] = "4"
			} else if a == "a0" && m == 8 || a == "a1" && m == 1 {
				row[y] = "6"
			}
		}
		lines[i+1] = strings.Join(row, ",")
	}
	return strings.Join(lines, "\n") + "\n"
}}}

func product(a, b string) string {
	x, _ := number(a)
	y, _ := number(b)
	return shortest(x * y)
}

// derive runs a proposal as a branch does, from proposal to receipt.
func (s *study) derive(t *testing.T, work, name, scope string, c branch.Change) {
	t.Helper()
	d := get[*branch.Dispatcher](t)(branch.Open(s.Runs, work))
	defer d.Close()
	p := get[*branch.Proposal](t)(d.Propose(branch.Input{RequestID: "p-" + name, Base: branch.Base{Run: s.ids["main"]}, Scope: scope, Changes: []branch.Change{c},
		CreatedBy: "tester", Label: "合成", Purpose: "合成", Reason: "合成"}))
	v := get[*branch.Preview](t)(d.Preview(p.ID))
	a := get[*branch.Authorization](t)(d.Authorize("tester", "合成", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1))
	r := get[*branch.Result](t)(d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "r-" + name, RequestedBy: "tester"}))
	if r.Status != "succeeded" {
		t.Fatalf("%+v", r)
	}
	s.ids[name] = r.Run
}

func coverageStudy(t *testing.T) *study {
	t.Helper()
	runs := t.TempDir()
	out := &study{&Store{Runs: runs, Gate: &open{}}, map[string]string{}}
	for name, edits := range map[string][]edit{
		"main":    {onX},
		"simple":  {onX, {name: "simple", m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][5] = "simple" }}},
		"rewrite": {onX, {name: "rewrite", files: map[string]func(string) string{"estimate.py": func(s string) string { return s + "\n" }}}},
		"other":   {onX, {name: "study", files: map[string]func(string) string{"study.lineage.json": func(s string) string { return strings.Replace(s, `"id": "s01"`, `"id": "s02"`, 1) }}}},
	} {
		out.ids[name] = produce(t, runs, "base", edits...)
	}
	work := t.TempDir()
	out.derive(t, work, "text", "batch", branch.Change{Lever: "dedupe", Old: "exclude", New: "text"})
	out.derive(t, work, "review", "definition", branch.Change{Lever: "definition", Old: "standard", New: "review"})
	root := get[*os.Root](t)(os.OpenRoot(work))
	t.Cleanup(func() { root.Close() })
	out.Journal = &refs.Journal{Root: root}
	return out
}

func (s *study) run(t *testing.T, name string) refs.Ref {
	t.Helper()
	v := get[*baseline.VerifiedRun](t)(baseline.OpenVerified(filepath.Join(s.Runs, s.ids[name])))
	defer v.Close()
	return refs.Ref{Study: synthetic, Kind: "run", ID: s.ids[name], SHA256: v.RunSHA256()}
}

func TestCoverageOfRuns(t *testing.T) {
	s := coverageStudy(t)
	spec := LeverSpec{ID: "spec", Target: CommandFlag, Name: "--spec", Values: []string{"main", "simple"}}
	ask := CoverageRequest{RequestID: "r1", ID: "c1", Base: s.run(t, "main"), Term: "x", Levers: []LeverSpec{spec}}
	o := get[refs.Object](t)(s.Declare(synthetic, refs.Researcher(), ask))
	c := get[Coverage](t)(refs.Read[Coverage](o))
	if o.Ref.Kind != "coverage" || c.Legal != 2 || c.Direction == None || !slices.Equal(c.Levers[0].Settings, []string{"terms"}) {
		t.Fatalf("%+v", c)
	}
	x := get[*Covered](t)(s.Coverage(o.Ref))
	if x.Legal != 2 || x.Checked != 2 || len(x.Unused) != 0 || len(x.NotComparable) != 3 {
		t.Fatalf("%s", text(x))
	}
	want := map[string]string{s.ids["text"]: "sample.rules", s.ids["review"]: "command.estimate.0", s.ids["rewrite"]: "files.script.estimate.py"}
	for _, n := range x.NotComparable {
		if !slices.Contains(n.Fields, want[n.Run]) {
			t.Fatalf("%+v", n)
		}
	}
	// The same request again changes nothing, and passes the gate again.
	if again := get[refs.Object](t)(s.Declare(synthetic, refs.Researcher(), ask)); again.Ref != o.Ref {
		t.Fatal(again.Ref)
	}
	admits := s.Gate
	s.Gate = closed{errWithdrawn}
	if again, err := s.Declare(synthetic, refs.Researcher(), ask); err != errWithdrawn || again.Content != nil {
		t.Fatal(again, err)
	}
	s.Gate = nil
	_, err := s.Declare(synthetic, refs.Researcher(), ask)
	refused(t, err, "no_gate")
	s.Gate = admits

	// Named by the setting it changes, the lever is the same one.
	field := ask
	field.RequestID, field.ID = "r2", "c2"
	field.Levers = []LeverSpec{{ID: "spec", Target: ModelField, Name: "terms", Values: spec.Values}}
	y := get[*Covered](t)(s.Coverage(get[refs.Object](t)(s.Declare(synthetic, refs.Researcher(), field)).Ref))
	if text(y.Combinations) != text(x.Combinations) {
		t.Fatal(text(y))
	}

	// With the levers of branches, their runs become comparable.
	wide := ask
	wide.RequestID, wide.ID = "r3", "c3"
	wide.Levers = []LeverSpec{spec, {ID: "rule", Target: SampleRule, Name: "dedupe", Values: []string{"exclude", "text"}},
		{ID: "label", Target: CommandFlag, Name: "--definition", Values: []string{"standard", "review"}}}
	z := get[*Covered](t)(s.Coverage(get[refs.Object](t)(s.Declare(synthetic, refs.Researcher(), wide)).Ref))
	if z.Legal != 8 || z.Checked != 4 || z.NoResult != 4 || len(z.Uncovered) != 4 || len(z.NotComparable) != 1 || z.WorstOverall != nil {
		t.Fatalf("%s", text(z))
	}

	// A run that the gate refuses is listed and does not count.
	s.Gate = barring{s.ids["simple"]}
	x = get[*Covered](t)(s.Coverage(o.Ref))
	if x.Checked != 1 || x.NoResult != 1 || len(x.Unused) != 1 || x.Unused[0].Run != s.ids["simple"] {
		t.Fatalf("%s", text(x))
	}
	s.Gate = barring{s.ids["main"]}
	if _, err := s.Coverage(o.Ref); err != errWithdrawn {
		t.Fatal(err)
	}
}

var errWithdrawn = errors.New("withdrawn")

type barring struct{ run string }

func (g barring) Archive(_ refs.Study, run, _ string) error {
	if run == g.run {
		return errWithdrawn
	}
	return nil
}

func TestDeclarationsThatAreRefused(t *testing.T) {
	s := coverageStudy(t)
	good := CoverageRequest{ID: "c", Base: s.run(t, "main"), Term: "x", Levers: []LeverSpec{{ID: "spec", Target: CommandFlag, Name: "--spec", Values: []string{"main", "simple"}}}}
	if _, err := s.Declare(synthetic, refs.Assistant("j1", "s1"), good); err != refs.ErrIdentity {
		t.Fatal(err)
	}
	lever := func(l LeverSpec) func(*CoverageRequest) {
		return func(r *CoverageRequest) { r.Levers = []LeverSpec{l} }
	}
	for i, c := range []struct {
		code   string
		change func(*CoverageRequest)
	}{
		{"unknown_term", func(r *CoverageRequest) { r.Term = "w" }},
		{"invalid_lever", func(r *CoverageRequest) { r.Levers = nil }},
		{"invalid_lever", func(r *CoverageRequest) { r.Levers = append(r.Levers, r.Levers[0]) }},
		{"invalid_lever", lever(LeverSpec{"spec", CommandFlag, "--spec", []string{"main", "main"}})},
		{"invalid_lever", lever(LeverSpec{"spec", CommandFlag, "--spec", []string{"main", "full"}})},
		{"invalid_lever", lever(LeverSpec{"sp\u200bec", CommandFlag, "--spec", []string{"main", "simple"}})},
		{"unknown_lever", lever(LeverSpec{"spec", CommandFlag, "--unknown", []string{"main"}})},
		{"unsupported_lever", lever(LeverSpec{"set", SampleRule, "restore_record", []string{"a"}})},
		{"unknown_lever", lever(LeverSpec{"spec", "period", "--spec", []string{"main"}})},
		{"unknown_lever", lever(LeverSpec{"spec", ModelField, "outcome", []string{"main"}})},
		{"base_unusable", lever(LeverSpec{"spec", CommandFlag, "--spec", []string{"simple"}})},
		{"base_unusable", func(r *CoverageRequest) {
			r.Constraints = []Constraint{{When: map[string]string{"spec": "main"}, Allow: map[string][]string{"spec": {"simple"}}}}
		}},
	} {
		r := good
		r.RequestID = fmt.Sprintf("q%d", i)
		c.change(&r)
		_, err := s.Declare(synthetic, refs.Researcher(), r)
		refused(t, err, c.code)
	}
	r := good
	r.RequestID, r.Base.SHA256 = "sha", strings.Repeat("0", 64)
	if _, err := s.Declare(synthetic, refs.Researcher(), r); err != refs.ErrDigest {
		t.Fatal(err)
	}
	// Without an estimate there is no direction to cover.
	for _, model := range []string{"absorbed", "script_failed", "inflated"} {
		runs, id := archive(t, model)
		x := &study{&Store{Runs: runs, Gate: &open{}, Journal: s.Journal}, map[string]string{model: id}}
		r := good
		r.RequestID, r.Base = model, x.run(t, model)
		if r.Term = "xw"; model == "absorbed" {
			r.Term = "w"
		}
		_, err := x.Declare(synthetic, refs.Researcher(), r)
		refused(t, err, "base_unusable")
	}
}

// The record of a derived run has to list what differs between the two commands,
// all of it and with the values that they have.
func TestDerivedChangesFollowTheCommand(t *testing.T) {
	levers := []branch.Lever{
		{ID: "dedupe", Kind: "enum", Position: 1, Values: map[string]branch.Value{"exclude": {Argv: branch.Argument{Word: "ex"}}, "text": {Argv: branch.Argument{Word: "tx"}}}},
		{ID: "definition", Kind: "option", Flag: "--definition", Default: "standard"},
		{ID: "restore", Kind: "set", Flag: "--restore"},
	}
	before, declared := []string{"run", "ex"}, map[string]string{"dedupe": "", "definition": ""}
	dedupe := baseline.LeverChange{Lever: "dedupe", Old: "exclude", New: "text"}
	review := baseline.LeverChange{Lever: "definition", Old: "standard", New: "review"}
	for name, c := range map[string]struct {
		after   string
		changes []baseline.LeverChange
		want    []string
	}{
		"right":       {"run tx", []baseline.LeverChange{dedupe}, nil},
		"both":        {"run tx --definition review", []baseline.LeverChange{review, dedupe}, nil},
		"nothing":     {"run ex", nil, nil},
		"missing":     {"run tx --definition=review", []baseline.LeverChange{dedupe}, []string{"definition"}},
		"no record":   {"run tx", nil, []string{"dedupe"}},
		"not done":    {"run tx", []baseline.LeverChange{dedupe, review}, []string{"definition"}},
		"twice":       {"run tx", []baseline.LeverChange{dedupe, dedupe}, []string{"dedupe"}},
		"wrong old":   {"run tx", []baseline.LeverChange{{Lever: "dedupe", Old: "nonsense", New: "text"}}, []string{"dedupe"}},
		"wrong new":   {"run tx", []baseline.LeverChange{{Lever: "dedupe", Old: "exclude", New: "exclude"}}, []string{"dedupe"}},
		"with a set":  {"run ex --restore u", []baseline.LeverChange{{Lever: "restore", Add: []string{"u"}}}, []string{"restore"}},
		"quiet set":   {"run ex --restore u", nil, []string{"restore"}},
		"entries too": {"run tx", []baseline.LeverChange{{Lever: "dedupe", Old: "exclude", New: "text", Add: []string{"u"}}}, []string{"dedupe"}},
	} {
		got := unrecorded(&baseline.Derivation{Changes: c.changes}, levers, before, strings.Fields(c.after), declared)
		if len(got) != len(c.want) || len(got) > 0 && got[0] != "derivation.changes."+c.want[0] {
			t.Fatal(name, got)
		}
	}
	d := &baseline.Derivation{Changes: []baseline.LeverChange{review}}
	if got := unrecorded(d, levers, before, []string{"run", "ex", "--definition", "review"}, map[string]string{"dedupe": ""}); len(got) != 1 {
		t.Fatal("a lever that is not declared", got)
	}
	if got := unrecorded(&baseline.Derivation{CodeChange: &baseline.CodeChange{}}, levers, before, before, declared); len(got) != 1 {
		t.Fatal(got)
	}
}

// Only the lineage declaration is compared by its parts. An input is compared
// whole, whatever its name.
func TestInputsAreComparedWhole(t *testing.T) {
	seen := map[string]observation{}
	for _, text := range []string{"{}", "[]"} {
		runs, id := archive(t, "base", edit{name: "extra " + text, add: map[string]string{"extra.lineage.json": text}})
		x := get[*source](t)((&Store{Runs: runs, Gate: &open{}}).open(synthetic, id))
		defer x.Close()
		seen[text] = x.observe(get[[]Lever](t)(x.resolve([]LeverSpec{{ID: "spec", Target: CommandFlag, Name: "--spec", Values: []string{"main"}}})))
	}
	if d := seen["{}"].profile.differences(seen["[]"].profile); !slices.Equal(d, []string{"files.input.extra.lineage.json"}) {
		t.Fatal(d)
	}
}

// A lever for the engine lets the engine change, but neither of its versions.
func TestEngineAsALever(t *testing.T) {
	a := t04.New(t)
	a.Load(t, "A", "python-A")
	id := refs.Study{ID: "t04", Synthetic: true}
	root := get[*os.Root](t)(os.OpenRoot(t.TempDir()))
	defer root.Close()
	s := &Store{Runs: a.Runs, Gate: &open{}, Journal: &refs.Journal{Root: root}}
	v := get[*baseline.VerifiedRun](t)(baseline.OpenVerified(filepath.Join(a.Runs, a.IDs["A"])))
	base := refs.Ref{Study: id, Kind: "run", ID: a.IDs["A"], SHA256: v.RunSHA256()}
	v.Close()
	ask := CoverageRequest{RequestID: "r1", ID: "c1", Base: base, Term: "x", Levers: []LeverSpec{{ID: "engine", Target: CommandFlag, Name: "--engine", Values: []string{"r", "python"}}}}
	o := get[refs.Object](t)(s.Declare(id, refs.Researcher(), ask))
	if x := get[*Covered](t)(s.Coverage(o.Ref)); len(x.NotComparable) != 0 || x.Checked != 2 {
		t.Fatal(text(x))
	}
	c := get[Coverage](t)(refs.Read[Coverage](o))
	if c.Fixed["engine.r"] == "" || c.Fixed["engine.python"] == "" || c.Fixed["engine.r"] == c.Fixed["engine.python"] {
		t.Fatal(text(c.Fixed))
	}
	ask.RequestID, ask.ID, ask.Levers = "r2", "c2", []LeverSpec{{ID: "sample", Target: CommandFlag, Name: "--sample", Values: []string{"original", "common_lag"}}}
	x := get[*Covered](t)(s.Coverage(get[refs.Object](t)(s.Declare(id, refs.Researcher(), ask)).Ref))
	if len(x.NotComparable) != 1 || !slices.Contains(x.NotComparable[0].Fields, "engine.python") {
		t.Fatal(text(x))
	}
}

// A run of a proposal about the model is an example for the lever that it turns,
// and for no other.
func TestRunsOfModelProposals(t *testing.T) {
	a := t04.New(t)
	a.Load(t, "A")
	d := get[*branch.Dispatcher](t)(branch.Open(a.Runs, a.Work))
	defer d.Close()
	runs := map[string]string{}
	for _, c := range []branch.Change{{Lever: "engine", Old: "r", New: "python"}, {Lever: "sample", Old: "original", New: "common_lag"}} {
		p := get[*branch.Proposal](t)(d.Propose(branch.Input{RequestID: "p-" + c.Lever, Base: branch.Base{Run: a.IDs["A"]}, Scope: "model", Changes: []branch.Change{c}, Label: "合成", Purpose: "核对", Reason: "合成", CreatedBy: "tester"}))
		get[*branch.Preview](t)(d.Preview(p.ID))
		auth := get[*branch.Authorization](t)(d.Authorize("tester", "合成", []branch.Item{{Proposal: p.ID, Version: 1}}, 1))
		x := get[*branch.Result](t)(d.Run(branch.Request{Proposal: p.ID, Authorization: auth.ID, RequestID: "r-" + c.Lever, RequestedBy: "tester"}))
		if x.Status != "succeeded" {
			t.Fatalf("%+v", x)
		}
		runs[c.Lever] = x.Run
	}
	id := refs.Study{ID: "t04", Synthetic: true}
	root := get[*os.Root](t)(os.OpenRoot(t.TempDir()))
	defer root.Close()
	s := &Store{Runs: a.Runs, Gate: &open{}, Journal: &refs.Journal{Root: root}}
	v := get[*baseline.VerifiedRun](t)(baseline.OpenVerified(filepath.Join(a.Runs, a.IDs["A"])))
	base := refs.Ref{Study: id, Kind: "run", ID: a.IDs["A"], SHA256: v.RunSHA256()}
	v.Close()
	for lever, other := range map[string]string{"engine": "sample", "sample": "engine"} {
		values := map[string][]string{"engine": {"r", "python"}, "sample": {"original", "common_lag"}}[lever]
		ask := CoverageRequest{RequestID: lever, ID: lever, Base: base, Term: "x", Levers: []LeverSpec{{ID: "l", Target: CommandFlag, Name: "--" + lever, Values: values}}}
		x := get[*Covered](t)(s.Coverage(get[refs.Object](t)(s.Declare(id, refs.Researcher(), ask)).Ref))
		if x.Checked != 2 || len(x.NotComparable) != 1 || x.NotComparable[0].Run != runs[other] || !slices.Contains(x.NotComparable[0].Fields, "derivation.changes."+other) {
			t.Fatal(lever, text(x))
		}
	}
}

// A model that cannot be recalculated keeps its number only for a term it has.
func TestWeightedModelWithoutTheTarget(t *testing.T) {
	v := verified(t, "weighted", edit{name: "simple", m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][5] = "simple" }},
		script("claims", `    if target not in selected:`, `    if False:`, `    result = fit(frame,design,config["weights"])`,
			`    result = fit(frame,dict(design,terms=[terms[n] for n in ("x","w","xw")]),config["weights"])`,
			`    units, frame, exclusions = [], [], []`, `    units, frame, exclusions = [], [], []
    design = dict(design,terms=[terms[n] for n in ("x","w","xw")])`))
	if v.State != NotReproduced || v.Diffs[0].Values[0] != "not_in_model" {
		t.Fatal(text(v))
	}
}

// Places in the command that a lever names are checked before they are used.
func TestLeversOutsideTheCommand(t *testing.T) {
	for name, c := range map[string][2]string{
		"position": {`"position": 2`, `"position": -1`},
		"program":  {`"position": 2`, `"position": 0`},
		"beyond":   {`"position": 2`, `"position": 99`},
		"stage":    {`"stage": 0`, `"stage": 7`},
		"before":   {`"stage": 0`, `"stage": -1`},
		"step":     {`"step": "estimate"`, `"step": "other"`},
		"kind":     {`"kind": "enum"`, `"kind": "list"`},
	} {
		runs, id := archive(t, "base", edit{name: name, files: map[string]func(string) string{"levers.json": func(s string) string { return strings.Replace(s, c[0], c[1], 1) }}})
		x, err := (&Store{Runs: runs, Gate: &open{}}).open(synthetic, id)
		if err != nil {
			// The model declaration names the stage as well, and is checked first.
			refused(t, err, "model_mismatch", "levers.")
			continue
		}
		defer x.Close()
		_, err = x.resolve([]LeverSpec{{ID: "rule", Target: SampleRule, Name: "dedupe", Values: []string{"exclude", "text"}}})
		refused(t, err, "invalid_lever", "levers.json")
		if o := x.observe([]Lever{{LeverSpec: LeverSpec{ID: "rule"}, Slot: &slot{ID: "dedupe"}}}); !slices.Contains(o.off, "levers.json") {
			t.Fatal(name, o.off)
		}
	}
}

// among declares a coverage of the first run and counts all of them.
func among(t *testing.T, runs, base, term string, levers ...LeverSpec) (*Coverage, *Covered, error) {
	t.Helper()
	root := get[*os.Root](t)(os.OpenRoot(t.TempDir()))
	defer root.Close()
	s := &study{&Store{Runs: runs, Gate: &open{}, Journal: &refs.Journal{Root: root}}, map[string]string{"main": base}}
	o, err := s.Declare(synthetic, refs.Researcher(), CoverageRequest{RequestID: "r", ID: "c", Base: s.run(t, "main"), Term: term, Levers: levers})
	if err != nil {
		return nil, nil, err
	}
	c := get[Coverage](t)(refs.Read[Coverage](o))
	x, err := s.Coverage(o.Ref)
	return &c, x, err
}

var bySpec = LeverSpec{ID: "spec", Target: CommandFlag, Name: "--spec", Values: []string{"main", "simple"}}
var byRule = LeverSpec{ID: "rule", Target: SampleRule, Name: "dedupe", Values: []string{"exclude", "text"}}

func inFile(name, file, old, next string) edit {
	return edit{name: name, files: map[string]func(string) string{file: func(s string) string { return strings.Replace(s, old, next, 1) }}}
}

// A run that names its levers in another way is not comparable, and does not
// stop the others from being counted.
func TestCandidatesWithOtherLevers(t *testing.T) {
	runs := t.TempDir()
	base := produce(t, runs, "base", onX)
	others := map[string]string{}
	for name, next := range map[string]string{
		"beyond":     `"kind": "option", "flag": "--dedupe", "default": "exclude", "position": 99`,
		"before":     `"kind": "option", "flag": "--dedupe", "default": "exclude", "position": -1`,
		"same place": `"kind": "option", "flag": "--dedupe", "default": "exclude", "position": 2`,
		"moved":      `"kind": "enum", "position": 3`,
		"a set":      `"kind": "set", "flag": "--dedupe"`,
	} {
		others[name] = produce(t, runs, "base", onX, inFile(name, "levers.json", `"kind": "enum",
      "position": 2`, next))
	}
	_, x, err := among(t, runs, base, "x", byRule)
	must(t, err)
	if x.Checked != 1 || len(x.NotComparable) != len(others) {
		t.Fatal(text(x))
	}
	for _, n := range x.NotComparable {
		if !slices.Contains(n.Fields, "levers.rule") {
			t.Fatal(n)
		}
	}
}

// The manifest says in words how the sample was made. No lever explains a
// difference there.
func TestSampleOfTheManifest(t *testing.T) {
	runs := t.TempDir()
	simple := func(sample string) edit {
		return edit{name: sample, m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][5], m.Spec.Sample = "simple", sample }}
	}
	base := produce(t, runs, "base", onX)
	produce(t, runs, "base", onX, simple("exclude_A"))
	_, x, err := among(t, runs, base, "x", bySpec)
	must(t, err)
	if x.Checked != 1 || x.NoResult != 1 || x.WorstOverall != nil || len(x.NotComparable) != 1 || !slices.Equal(x.NotComparable[0].Fields, []string{"spec.sample"}) {
		t.Fatal(text(x))
	}
	produce(t, runs, "base", onX, simple("original"))
	if _, x, err = among(t, runs, base, "x", bySpec); err != nil || x.Checked != 2 || x.WorstOverall == nil {
		t.Fatal(text(x), err)
	}
}

// The levers that a run registers have to be readable, also when they are not
// what is asked about.
func TestRegisteredLeversAreRead(t *testing.T) {
	runs := t.TempDir()
	base, id := produce(t, runs, "base", onX), produce(t, runs, "base", onX, edit{name: "simple", m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][5] = "simple" }})
	s := &Store{Runs: runs, Gate: &open{}}
	x := get[*source](t)(s.open(synthetic, id))
	defer x.Close()
	levers := get[[]Lever](t)(x.resolve([]LeverSpec{bySpec}))
	if o := x.observe(levers); len(o.off) > 0 || o.reason != "" {
		t.Fatal(o.off, o.reason)
	}
	file := filepath.Join(runs, id, "evidence/files/levers.json")
	must(t, os.Chmod(file, 0600))
	must(t, os.WriteFile(file, []byte("{}"), 0600))
	if o := x.observe(levers); !slices.Contains(o.off, "levers.json") {
		t.Fatal("a changed file was taken for none", o.off)
	}
	if _, err := x.resolve([]LeverSpec{bySpec}); err == nil {
		t.Fatal("a changed file was taken for none")
	}
	_, seen, err := among(t, runs, base, "x", bySpec)
	must(t, err)
	if seen.Checked != 1 || len(seen.Unused)+len(seen.NotComparable) != 1 {
		t.Fatal(text(seen))
	}
	// What it registers has to be about this study, and say one thing.
	for name, c := range map[string][2]string{
		"another study":  {`"study": "s01"`, `"study": "s02"`},
		"no stage":       {`"stage": 0,`, ``},
		"no exit":        {`"gap_exit": 3,`, ``},
		"exit too large": {`"gap_exit": 3,`, `"gap_exit": 256,`},
		"half a rule":    {`"missing": "complete"`, `"missing": ""`},
		"two in a flag":  {`"flag": "--definition"`, `"flag": "--definition=x"`},
		"no label":       {`"label": "合成去重"`, `"label": ""`},
		"one argument":   {`"argv": "text"`, `"argv": "exclude"`},
		"hidden value":   {`"text": {`, `"te\u0000xt": {`},
		"hidden name":    {`"id": "definition"`, `"id": "defi\u0000nition"`},
		"name twice":     {`"id": "definition"`, `"id": "dedupe"`},
		"no such value":  {`"default": "standard"`, `"default": "other"`},
		"a flag twice":   {`"flag": "--definition"`, `"flag": "--restore-record"`},
		"a short flag":   {`"flag": "--definition"`, `"flag": "--specification"`},
		"place taken":    {`"levers": [`, `"levers": [{"id": "again", "kind": "enum", "position": 2, "label": "合成", "values": {"a": {"argv": "exclude", "rule": {"label": "a", "dedupe": "a", "weights": "a", "missing": "a", "threshold": "a", "restore": "a"}}}},`},
	} {
		runs := t.TempDir()
		base := produce(t, runs, "base", onX)
		id := produce(t, runs, "base", onX, edit{name: "simple", m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][5] = "simple" }}, inFile(name, "levers.json", c[0], c[1]))
		x := get[*source](t)((&Store{Runs: runs, Gate: &open{}}).open(synthetic, id))
		defer x.Close()
		_, err := x.resolve([]LeverSpec{bySpec})
		if err == nil {
			t.Fatal(name)
		}
		refused(t, err, "invalid_lever", "levers.json")
		if _, seen, err := among(t, runs, base, "x", bySpec); err != nil || seen.Checked != 1 {
			t.Fatal(name, text(seen), err)
		}
	}
	// A run can do without.
	runs = t.TempDir()
	base = produce(t, runs, "base", onX, edit{name: "none", m: func(m *baseline.Manifest) {
		m.Files = slices.DeleteFunc(m.Files, func(f baseline.Source) bool { return f.Path == "levers.json" })
		delete(m.Reference.FileSHA256, "levers.json")
	}})
	if _, seen, err = among(t, runs, base, "x", bySpec); err != nil || seen.Checked != 1 {
		t.Fatal(text(seen), err)
	}
}

var noFit = edit{name: "no fit", m: func(m *baseline.Manifest) {
	m.Steps[0].Outputs = slices.DeleteFunc(m.Steps[0].Outputs, func(o string) bool { return o == "out/fit.json" })
}}

// What a run says about a model that nobody can recalculate still has to agree.
func TestWeightedModelThatContradictsItself(t *testing.T) {
	const write = `        write("fit",result)`
	wrong := func(name, code string) edit {
		return script(name, write, "        wrong = json.loads(json.dumps(result))\n        mine = next(t for t in wrong[\"terms\"] if t[\"name\"]==target)\n        at = wrong[\"vcov_order\"].index(target)\n        "+code+"\n        write(\"fit\",wrong)")
	}
	spec := bySpec
	spec.Values = []string{"main"}
	runs := t.TempDir()
	base := produce(t, runs, "weighted")
	for name, code := range map[string]string{
		"sign":       `mine["estimate"] *= -1`,
		"error":      `mine["se"] *= 1.01`,
		"absorbed":   `wrong["terms"].remove(mine); wrong["vcov_order"].remove(target); wrong["vcov"].pop(at); [r.pop(at) for r in wrong["vcov"]]; wrong["absorbed"].append(target); wrong["k"] -= 1; wrong["rank"] -= 1`,
		"incomplete": `del wrong["correction"]`,
		"rows":       `wrong["n"] += 1`,
		"rank":       `wrong["rank"] += 1`,
		"df":         `wrong["df"] += 1`,
		"levels":     `wrong["fixed_effects"][0]["levels"] += 1`,
		"intercept":  `wrong["intercept"] = True`,
		"correction": `wrong["correction"] = "none"`,
		"power":      `mine["factors"][0]["power"] = 2`,
		"another":    `wrong["terms"][0]["name"] = wrong["vcov_order"][0] = "u"`,
		"variance":   `wrong["vcov"][at][at] *= 1.1`,
		"one side":   `wrong["vcov"][0][1] *= 2`,
		"two sides":  `wrong["vcov"][0][1] = wrong["vcov"][1][0] = 1`,
		"both ranks": `wrong["k"] = wrong["rank"] = 3`,
		"swapped":    `other = wrong["terms"][1-at]; wrong["absorbed"] = [other["name"]]; other.update(name="w",factors=[dict(column="w",power=1)]); wrong["vcov_order"][1-at] = "w"`,
	} {
		id := produce(t, runs, "weighted", wrong(name, code))
		_, _, err := among(t, runs, id, "xw", spec)
		refused(t, err, "base_unusable")
	}
	const df = `df=result["df"],`
	for _, e := range [][]edit{
		{script("both df", write, `        write("fit",dict(result,df=-1))`, df, `df=-1,`)},
		{script("no df", write, `        pass`, df, `df=-1,`), noFit},
		{script("no df at all", write, `        pass`, df, `df=0,`), noFit},
	} {
		_, _, err := among(t, runs, produce(t, runs, "weighted", e...), "xw", spec)
		refused(t, err, "base_unusable")
	}
	// The fixed effects leave nothing of w, so that no weights give it a number.
	f := frame(t, "weighted")
	f.Term = "w"
	v := get[*Verification](t)(f.Verify())
	if !slices.ContainsFunc(v.Diffs, func(d Diff) bool {
		return d.What == "estimate" && d.Between == [2]string{"frame", "report"} && d.Values[0] == Absorbed
	}) {
		t.Fatal(text(v))
	}
	c, x, err := among(t, runs, base, "xw", spec)
	must(t, err)
	if x.Checked != 1 || c.Direction != Positive || !slices.Equal(x.Combinations[0].Runs, []string{base}) || len(x.NotComparable)+len(x.Unused) != 20 {
		t.Fatal(text(x))
	}
}

// A report can round a number away. The direction is that of the number that was
// recalculated, not of what is left in the report.
func TestRoundingIsNotZero(t *testing.T) {
	spec := bySpec
	spec.Values = []string{"main"}
	runs := t.TempDir()
	id := produce(t, runs, "rank_drop", script("rounded", `info.update(estimate=b,se=se,ci=[b-margin,b+margin])`, `info.update(estimate=0,se=se,ci=[0,0])`))
	c, x, err := among(t, runs, id, "rare", spec)
	must(t, err)
	if c.Direction != Negative || x.Counts[Same] != 1 || x.Counts[Zero] != 0 {
		t.Fatal(c.Direction, text(x))
	}
	near(t, "worst", *x.WorstChecked, 0.18400261792342582)
	// Without a recalculation nobody knows the sign.
	for b, printed := range map[string]string{"0": "0", "1.25e-17": "1.25e-17", "0.00125": "0.00"} {
		id = produce(t, runs, "weighted", noFit, script("rounded", `info.update(estimate=b,se=se,ci=[b-margin,b+margin])`, `info.update(estimate=`+b+`,se=se,ci=[-margin,margin])`,
			`write("fit",result)`, `pass`, `print(target, ", %.12f , %.12f , %.12f , %.12f"%(b,se,b,se))`, `print(target, ", `+printed+` , %.12f , `+printed+` , %.12f"%(se,se))`))
		_, _, err = among(t, runs, id, "xw", spec)
		refused(t, err, "base_unusable", "sign_undetermined")
	}
}

// Two settings are the same only if every value is.
func TestCombinationsStayApart(t *testing.T) {
	const a, b = "a\x00b", "b\x00standard"
	c := &Coverage{Levers: []Lever{{LeverSpec: LeverSpec{ID: "rule", Values: []string{a, "a"}}}, {LeverSpec: LeverSpec{ID: "definition", Values: []string{"standard", b}}}}, Fixed: profile{}, Direction: Positive,
		Constraints: []Constraint{{When: map[string]string{"rule": a}, Allow: map[string][]string{"definition": {"standard"}}}, {When: map[string]string{"rule": "a"}, Allow: map[string][]string{"definition": {b}}}}}
	x := get[*Covered](t)(c.tally([]observation{seenAt("one", "2", "1", a, "standard")}))
	if x.Legal != 2 || x.Checked != 1 || x.NoResult != 1 || x.WorstOverall != nil {
		t.Fatal(text(x))
	}
}

// What the lineage found wrong with the members makes a run no example of the
// rule that its command names.
func TestMembersAgainstTheirRule(t *testing.T) {
	const right = `kept = counts[group]==1 if args.rule=="exclude" else key==rep`
	rules := edit{name: "rules", files: map[string]func(string) string{"study.lineage.json": func(s string) string {
		return strings.Replace(s, `"rules": {`, `"rules": {"text": {"label": "text", "dedupe": "text", "weights": "unit", "missing": "complete", "threshold": "none", "restore": "none"},`, 1)
	}}}
	asText := edit{name: "text", m: func(m *baseline.Manifest) { m.Steps[0].Pipeline[0][2] = "text" }}
	for name, last := range map[string]edit{
		"wrong":         script("one rule", right, `kept = counts[group]==1`),
		"right":         {name: "as it is"},
		"another panel": script("another panel", "numerator=sum(t),", "numerator=sum(t)+1,"),
	} {
		wrong, edits := name == "wrong", []edit{onX, rules, last}
		runs := t.TempDir()
		base := produce(t, runs, "base", edits...)
		produce(t, runs, "base", append(edits, asText)...)
		_, x, err := among(t, runs, base, "x", byRule)
		must(t, err)
		if wrong && (x.Checked != 1 || x.NoResult != 1 || x.WorstOverall != nil || len(x.NotComparable) != 1 || !slices.Contains(x.NotComparable[0].Fields, "sample.kept")) ||
			!wrong && (x.Checked != 2 || x.WorstOverall == nil) {
			t.Fatal(name, text(x))
		}
	}
}
