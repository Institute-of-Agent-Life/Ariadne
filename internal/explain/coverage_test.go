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
	_, err := many(big...).combinations()
	refused(t, err, "too_many_combinations")
	_, err = many(1024, 1025).combinations()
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
	if x = get[*Covered](t)(c.tally(all)); x.WorstOverall != nil || strings.Contains(x.Sentence, "全部") {
		t.Fatalf("%+v", x)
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
		_, err := c.combinations()
		refused(t, err, "invalid_constraint")
	}
	c = many(1)
	c.Constraints = []Constraint{{When: map[string]string{"l0": "0"}, Allow: map[string][]string{"l0": {"0"}}}}
	get[[]Combination](t)(c.combinations())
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

// level makes y change only between two rows of a product with the same x, so
// that no term with x has any effect.
var level = edit{name: "level", files: map[string]func(string) string{"panel.csv": func(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	header := strings.Split(strings.TrimSpace(lines[0]), ",")
	x, y, app := slices.Index(header, "x"), slices.Index(header, "y"), slices.Index(header, "app")
	first := map[string]int{}
	paired := map[string]bool{}
	rows := [][]string{}
	for i, l := range lines[1:] {
		row := strings.Split(strings.TrimSpace(l), ",")
		rows = append(rows, row)
		if row[y] == "" {
			continue
		}
		row[y] = "5"
		key := row[app] + " " + row[x]
		if j, ok := first[key]; ok && !paired[row[app]] {
			paired[row[app]], row[y], rows[j][y] = true, "6", "4"
		}
		first[key] = i
	}
	out := []string{strings.Join(header, ",")}
	for _, row := range rows {
		out = append(out, strings.Join(row, ","))
	}
	return strings.Join(out, "\n") + "\n"
}}}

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
	// The same request again changes nothing.
	if again := get[refs.Object](t)(s.Declare(synthetic, refs.Researcher(), ask)); again.Ref != o.Ref {
		t.Fatal(again.Ref)
	}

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

// The record of a derived run has to tell the same as its command.
func TestDerivedChangesFollowTheCommand(t *testing.T) {
	x := &source{VerifiedRun: &baseline.VerifiedRun{}}
	at := map[string]string{"dedupe": "text"}
	if got := x.changes(at); len(got) != 0 {
		t.Fatal(got)
	}
	for _, c := range []struct {
		change baseline.LeverChange
		want   int
	}{
		{baseline.LeverChange{Lever: "dedupe", Old: "exclude", New: "text"}, 0},
		{baseline.LeverChange{Lever: "dedupe", Old: "text", New: "exclude"}, 1},
		{baseline.LeverChange{Lever: "definition", New: "review"}, 1},
		{baseline.LeverChange{Lever: "restore", Add: []string{"u"}}, 1},
	} {
		x.Manifest.Derivation = &baseline.Derivation{Changes: []baseline.LeverChange{c.change}}
		if got := x.changes(at); len(got) != c.want {
			t.Fatal(c.change, got)
		}
	}
	x.Manifest.Derivation = &baseline.Derivation{CodeChange: &baseline.CodeChange{}}
	if got := x.changes(at); len(got) != 1 {
		t.Fatal(got)
	}
}
