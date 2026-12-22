package causal

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// panel is a run in memory. Its first columns are the unit, the person and the
// month.
func panel(names []string, rows [][]string, effects ...string) *Run {
	r := &Run{Ref: refs.Ref{Study: study, Kind: "run", ID: "panel"}, Keys: []string{}, key: "unit", units: map[string]pair{},
		archive:  &baseline.VerifiedRun{Manifest: baseline.Manifest{Files: []baseline.Source{{Path: "data/panel.csv", SHA256: "panel", Role: "input"}}}},
		tables:   map[string]*table{"data/panel.csv": {file: "data/panel.csv", sha256: "panel", header: append([]string{"unit", "person", "month"}, names...), rows: rows}},
		Estimate: &Estimate{Settings: estmodel.Settings{FixedEffects: effects}, sources: map[string]string{"panel": "data/panel.csv"}}}
	r.Estimate.Declaration.Variables = map[string]estmodel.Variable{"site": {Source: "panel", Column: "site"}}
	r.audit.Candidates.Entity, r.audit.Candidates.Time = "person", "month"
	for _, row := range rows {
		r.Keys = append(r.Keys, row[0])
		r.units[row[0]] = pair{row[1], row[2]}
	}
	slices.Sort(r.Keys)
	return r
}

func inPanel(name string) Factor {
	return Factor{Node: name, Name: name, column: &ColumnAt{File: "data/panel.csv", Column: name, SHA256: "panel", Name: name, Source: Source{Kind: "column", Table: "data/panel.csv", Column: name}}}
}

// explaining asks for y by some terms, each a list of variables.
func explaining(terms ...[]string) Equation {
	e := Equation{Outcome: inPanel("y")}
	for _, names := range terms {
		t := Term{Term: fmt.Sprint(names)}
		for _, name := range names {
			t.Factors = append(t.Factors, inPanel(name))
		}
		e.Terms = append(e.Terms, t)
	}
	return e
}

func whole(n int) string { return strconv.Itoa(n) }

// rank counts independent columns without any rounding.
func rank(columns [][]*big.Rat) (n int) {
	for len(columns) > 0 {
		c := columns[0]
		at := slices.IndexFunc(c, func(x *big.Rat) bool { return x.Sign() != 0 })
		if columns = columns[1:]; at < 0 {
			continue
		}
		n++
		for _, other := range columns {
			by := new(big.Rat).Quo(other[at], c[at])
			for i := range other {
				other[i] = new(big.Rat).Sub(other[i], new(big.Rat).Mul(by, c[i]))
			}
		}
	}
	return n
}

func exact(t testing.TB, s string) *big.Rat {
	t.Helper()
	x, ok := new(big.Rat).SetString(s)
	if !ok {
		t.Fatal(s)
	}
	return x
}

// solvable works out from the cells whether the effects leave the terms apart.
func solvable(t testing.TB, r *Run, e Equation) bool {
	rows := r.tables["data/panel.csv"].rows
	header := r.tables["data/panel.csv"].header
	base := [][]*big.Rat{}
	for i := range len(r.Estimate.Settings.FixedEffects) + 1 {
		seen := map[string]bool{}
		for _, row := range rows {
			group := []string{"", row[1], row[2]}[i]
			if seen[group] {
				continue
			}
			seen[group] = true
			c := []*big.Rat{}
			for _, other := range rows {
				in := int64(0)
				if []string{"", other[1], other[2]}[i] == group {
					in = 1
				}
				c = append(c, big.NewRat(in, 1))
			}
			base = append(base, c)
		}
	}
	terms := [][]*big.Rat{}
	for _, term := range e.Terms {
		c := []*big.Rat{}
		for _, row := range rows {
			x := big.NewRat(1, 1)
			for _, f := range term.Factors {
				x.Mul(x, exact(t, row[slices.Index(header, f.Name)]))
			}
			c = append(c, x)
		}
		terms = append(terms, c)
	}
	copied := func(list [][]*big.Rat) (out [][]*big.Rat) {
		for _, c := range list {
			out = append(out, slices.Clone(c))
		}
		return out
	}
	return rank(append(copied(base), copied(terms)...)) == rank(copied(base))+len(terms)
}

func TestFixedEffects(t *testing.T) {
	chain := func(n int) (rows [][]string) {
		for i := range n {
			for _, month := range []int{i, i + 1} {
				if month < n {
					rows = append(rows, []string{fmt.Sprintf("%d-%d", i, month), whole(i), whole(month), whole(month), whole(i * i % 7)})
				}
			}
		}
		return rows
	}
	// Every person links two months and nothing else does. The month explains x.
	r := panel([]string{"x", "y"}, chain(100), "person", "month")
	if len(r.Keys) != 199 {
		t.Fatal(len(r.Keys))
	}
	got, err := r.estimable(explaining([]string{"x"}), nil)
	must(t, err)
	equal(t, []any{got.State, got.Reasons, got.N, got.FixedEffects}, []any{Unknown, []string{"not_converged"}, 199, []string{"person", "month"}})
	r = panel([]string{"x", "y"}, chain(12), "person", "month")
	if got, err = r.estimable(explaining([]string{"x"}), nil); err != nil || got.State != No {
		t.Fatalf("a short chain can be followed to its end: %+v", got)
	}

	rows := [][]string{}
	for i := range 40 {
		rows = append(rows, []string{whole(100 + i), whole(i / 8), whole(i % 8), whole(i * i % 11), whole(i * 7 % 13), "s" + whole(i%3)})
	}
	for _, effects := range [][]string{nil, {"person"}, {"person", "month"}, {"person", "month", "site"}} {
		if got, err = panel([]string{"x", "y", "site"}, rows, effects...).estimable(explaining([]string{"x"}), nil); err != nil || got.State != Yes || *got.N != 40 {
			t.Fatalf("%v: %+v", effects, got)
		}
	}
	// A unit without its site is in no group, and not in a group of its own.
	rows[3][5] = ""
	got, err = panel([]string{"x", "y", "site"}, rows, "site").estimable(explaining([]string{"x"}), nil)
	must(t, err)
	equal(t, []any{got.State, got.Reasons}, []any{Unknown, []string{"fixed_effects_unknown"}})
	got, err = panel([]string{"x", "y", "site"}, rows, "nowhere").estimable(explaining([]string{"x"}), nil)
	must(t, err)
	equal(t, []any{got.State, got.Reasons}, []any{Unknown, []string{"fixed_effects_unknown"}})
	for _, cell := range []string{"NaN", "Inf", "-inf", "word", "1e999"} {
		rows[5][3] = cell
		got, err = panel([]string{"x", "y", "site"}, rows).estimable(explaining([]string{"x"}), nil)
		must(t, err)
		equal(t, []any{got.State, got.Reasons}, []any{Unknown, []string{"values_unknown"}})
	}
}

// What only the rounding of the cells tells apart is not told apart.
func TestRoundedCells(t *testing.T) {
	rows := [][]string{}
	for i := range 30 {
		x := 1e12 + float64(i*i%17)
		rows = append(rows, []string{whole(100 + i), "p", "m", strconv.FormatFloat(x, 'f', -1, 64), strconv.FormatFloat(x/3, 'f', -1, 64), "0"})
	}
	got, err := panel([]string{"x", "z", "y"}, rows).estimable(explaining([]string{"x"}, []string{"z"}), nil)
	must(t, err)
	equal(t, []any{got.State, got.Reasons, len(got.Dependent)}, []any{Unknown, []string{"rounding"}, 2})
}

// Two columns that a float cannot hold apart are one column to the script that
// reads them, and still two measurements.
func TestSameAsFloats(t *testing.T) {
	x := []string{}
	z, line := []string{}, []string{}
	for i := range 12 {
		x = append(x, "100000000000"+whole(i%3))
		z = append(z, x[i]+".0000"+whole(i%2))
		line = append(line, "200000000000"+whole(i%3*2)+".00001")
	}
	judge := func(a, b []string) (Independence, Estimable) {
		t.Helper()
		p, q, rows := map[string]string{}, map[string]string{}, [][]string{}
		for i := range a {
			k := whole(100 + i)
			p[k], q[k] = a[i], b[i]
			rows = append(rows, []string{k, "p", "m", a[i], b[i], "0"})
		}
		got, err := panel([]string{"x", "z", "y"}, rows).estimable(explaining([]string{"x"}, []string{"z"}), nil)
		must(t, err)
		return compare(p, q), got
	}
	apart, est := judge(x, z)
	equal(t, apart, Independence{Yes, "distinct", 12})
	equal(t, []any{est.State, est.Reasons}, []any{No, []string{"collinear"}})
	// What is a line in the very cells is one.
	apart, est = judge(x, line)
	equal(t, apart, Independence{No, "linear", 12})
	equal(t, []any{est.State, est.Reasons}, []any{No, []string{"collinear"}})
	apart, _ = judge(x, x)
	equal(t, apart, Independence{No, "same_values", 12})
	// A column can also vary where a float does not.
	tiny := []string{}
	for i := range 12 {
		tiny = append(tiny, "1000000000000.0000"+whole(i*i%7))
	}
	apart, _ = judge(x, tiny)
	equal(t, apart, Independence{Yes, "distinct", 12})
	// Nobody writes such a number, and it must not take for ever.
	low := []string{}
	for i := range 12 {
		low = append(low, whole(i%3))
	}
	again := slices.Clone(low)
	for _, cell := range []string{"1e-5000", "1e-999999999"} {
		again[0] = cell
		apart, _ = judge(low, again)
		equal(t, apart, Independence{Unknown, "rounding", 12})
	}
}

// TestExactRank compares the answer with one that is free of rounding, on uneven
// panels, with values that are huge next to their differences.
func TestExactRank(t *testing.T) {
	seen := map[string]int{}
	terms := [][]string{{"x"}, {"z"}, {"x", "z"}}
	for seed := range uint64(600) {
		r := rand.New(rand.NewPCG(seed, 2))
		offset := []int{0, 0, 1_000_000, 1_000_000_000_000}[r.IntN(4)]
		persons, months, how := 3+r.IntN(4), 3+r.IntN(4), r.IntN(6)
		rows := [][]string{}
		for i := range persons {
			for m := range months {
				if r.IntN(4) == 0 {
					continue
				}
				x, z := r.IntN(6), r.IntN(6)
				switch how {
				case 0:
					z = 3*x + 2
				case 1:
					z = i
				case 2:
					x = 2*i + 5*m
				case 3:
					x = r.IntN(2)
				}
				rows = append(rows, []string{fmt.Sprintf("%d-%d", i, m), whole(i), whole(m), whole(x), whole(offset + z), whole(r.IntN(9))})
			}
		}
		effects := [][]string{nil, {"person"}, {"person", "month"}}[r.IntN(3)]
		run := panel([]string{"x", "z", "y"}, rows, effects...)
		e := explaining(terms...)
		got, err := run.estimable(e, nil)
		must(t, err)
		want := solvable(t, run, e)
		if got.State == Yes && !want || got.State == No && want {
			t.Fatalf("seed %d, offset %d, case %d, effects %v: %+v, exactly %v", seed, offset, how, effects, got, want)
		}
		seen[fmt.Sprint(offset > 1_000_000)+" "+got.State]++
		r.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		again, err := panel([]string{"x", "z", "y"}, rows, effects...).estimable(e, nil)
		must(t, err)
		equal(t, again, got)
	}
	if seen["false unknown"] > 0 || seen["true yes"] < 20 || seen["true no"] < 5 {
		t.Fatal("too often without an answer: ", seen)
	}
}

func TestLineOfHugeValues(t *testing.T) {
	x, y := map[string]string{}, map[string]string{}
	for i := range 11 {
		x[fmt.Sprintf("u%02d", i)] = whole(1_000_000_000_000 + i)
		y[fmt.Sprintf("u%02d", i)] = whole(2*(1_000_000_000_000+i) + 3)
	}
	for range 200 {
		equal(t, compare(x, y), Independence{No, "linear", 11})
	}
	for _, cell := range []string{"NaN", "+Inf", "1e999"} {
		x["u03"] = cell
		equal(t, compare(x, y), Independence{Unknown, "not_numeric", 11})
	}
}

// TestExactCorrelation compares the answer with the correlation of the very
// numbers in the cells.
func TestExactCorrelation(t *testing.T) {
	seen := map[string]int{}
	bound := new(big.Rat).Sub(big.NewRat(1, 1), big.NewRat(1, 1_000_000_000_000))
	bound.Mul(bound, bound)
	for seed := range uint64(1500) {
		r := rand.New(rand.NewPCG(seed, 3))
		n := 10 + r.IntN(30)
		offset := []float64{0, 1, 1e6, 1e12, 1e15}[r.IntN(5)]
		spread := []float64{1, 1e-3, 1e-9, 1e6}[r.IntN(4)]
		off := []float64{0, 0, 1e-9, 1e-7, 1e-5, 1e-2, 1}[r.IntN(7)]
		slope := []float64{2, -3, 1.0 / 3, 1e-8, -7e9}[r.IntN(5)]
		x, y := map[string]string{}, map[string]string{}
		a, b := []*big.Rat{}, []*big.Rat{}
		for i := range n {
			v := offset + spread*float64(r.IntN(50))
			w := slope*v + off*slope*spread*float64(r.IntN(50))
			k := whole(100 + i)
			x[k], y[k] = strconv.FormatFloat(v, 'g', -1, 64), strconv.FormatFloat(w, 'g', -1, 64)
			a, b = append(a, exact(t, x[k])), append(b, exact(t, y[k]))
		}
		got := compare(x, y)
		mean := func(list []*big.Rat) *big.Rat {
			s := new(big.Rat)
			for _, x := range list {
				s.Add(s, x)
			}
			return s.Quo(s, big.NewRat(int64(len(list)), 1))
		}
		ma, mb := mean(a), mean(b)
		aa, bb, ab := new(big.Rat), new(big.Rat), new(big.Rat)
		for i := range a {
			p, q := new(big.Rat).Sub(a[i], ma), new(big.Rat).Sub(b[i], mb)
			aa.Add(aa, new(big.Rat).Mul(p, p))
			bb.Add(bb, new(big.Rat).Mul(q, q))
			ab.Add(ab, new(big.Rat).Mul(p, q))
		}
		if aa.Sign() == 0 || bb.Sign() == 0 {
			equal(t, []string{got.State, got.Basis}, []string{Unknown, "constant"})
			continue
		}
		line := new(big.Rat).Mul(ab, ab).Cmp(new(big.Rat).Mul(bound, new(big.Rat).Mul(aa, bb))) >= 0
		if got.State == Yes && line || got.State == No && !line || got.State == Unknown {
			t.Fatalf("seed %d, offset %g, spread %g, off %g, slope %g: %+v, exactly a line: %v", seed, offset, spread, off, slope, got, line)
		}
		seen[got.State]++
		back := compare(y, x)
		equal(t, back, got)
	}
	if seen[Yes] < 300 || seen[No] < 200 {
		t.Fatal("too often without an answer: ", seen)
	}
}

// The values decide before any rounding does: which cells are the same number,
// and what is a line among numbers that a float hardly has, or does not have.
func TestExactValues(t *testing.T) {
	of := func(cell func(i int) string) map[string]string {
		out := map[string]string{}
		for i := range 10 {
			out[whole(100+i)] = cell(i + 1)
		}
		return out
	}
	each := func(cell string) map[string]string { return of(func(int) string { return cell }) }
	// but has another first cell.
	but := func(cell string, x map[string]string) map[string]string {
		x["100"] = cell
		return x
	}
	count := of(whole)
	bend := func(i int) string { return whole(i * i % 7) }
	for name, c := range map[string]struct {
		x, y map[string]string
		want Independence
	}{
		"subnormal line":      {count, of(func(i int) string { return whole(i) + "e-324" }), Independence{No, "linear", 10}},
		"subnormal, falling":  {count, of(func(i int) string { return whole(-3*i) + "e-324" }), Independence{No, "linear", 10}},
		"subnormal, apart":    {count, of(func(i int) string { return bend(i) + "e-324" }), Independence{Yes, "distinct", 10}},
		"small and normal":    {count, of(func(i int) string { return whole(i) + "e-300" }), Independence{No, "linear", 10}},
		"below any float":     {count, of(func(i int) string { return whole(i) + "e-400" }), Independence{No, "linear", 10}},
		"below, apart":        {count, of(func(i int) string { return bend(i) + "e-400" }), Independence{Yes, "distinct", 10}},
		"one below":           {count, but("1e-900", of(bend)), Independence{Yes, "distinct", 10}},
		"one out of reach":    {count, but("1e-5000", of(bend)), Independence{Unknown, "rounding", 10}},
		"same constant":       {each("1"), each("1.0"), Independence{No, "same_values", 10}},
		"same, with a power":  {each("0.1"), each("1e-1"), Independence{No, "same_values", 10}},
		"same, and varies":    {count, of(func(i int) string { return whole(i) + ".00" }), Independence{No, "same_values", 10}},
		"same, tiny":          {each("1e-400"), each("10e-401"), Independence{No, "same_values", 10}},
		"other constant":      {each("1"), each("2"), Independence{Unknown, "constant", 10}},
		"other, as floats 1":  {each("1"), each("1.00000000000000000001"), Independence{Unknown, "constant", 10}},
		"other in one unit":   {each("1"), but("2", each("1.0")), Independence{Unknown, "constant", 10}},
		"other, out of reach": {each("1e-5000"), each("1e-5001"), Independence{Unknown, "rounding", 10}},
		"words":               {each("one"), but("two", each("one")), Independence{Unknown, "not_numeric", 10}},
	} {
		for range 2 {
			if got := compare(c.x, c.y); got != c.want {
				t.Errorf("%s: %+v", name, got)
			}
			c.x, c.y = c.y, c.x
		}
	}
}

// A measure in other units has the values that it stands for.
func TestValuesInUnits(t *testing.T) {
	l := fixture(t)
	rows := [][]string{}
	for i := range 10 {
		rows = append(rows, []string{whole(100 + i), "p", "m", "1", "1000", "1.0", whole(i), whole(1000 * i), whole(i) + "/2"})
	}
	l.edit(t, "full", "full", func(r *Run) {
		ref, done := r.Ref, r.close
		*r = *panel([]string{"one", "thousand", "again", "x", "y", "ratio"}, rows)
		r.Ref, r.close = ref, done
	})
	measure := func(name string, scale float64) Measure {
		c := *inPanel(name).column
		c.Run = stocked.run["full"]
		if scale != 0 {
			c.Source = Source{Kind: "unit", Column: name, Scale: scale}
		}
		return Measure{Column: &c}
	}
	must(t, l.read(study, func(r *reader) error {
		for _, c := range []struct {
			a, b Measure
			want Independence
		}{
			{measure("one", 1000), measure("thousand", 0), Independence{No, "same_values", 10}},
			{measure("thousand", 0.001), measure("one", 0), Independence{No, "same_values", 10}},
			{measure("one", 1000), measure("again", 0), Independence{Unknown, "constant", 10}},
			{measure("one", 1), measure("again", 0), Independence{No, "same_values", 10}},
			{measure("x", 1000), measure("y", 0), Independence{No, "same_values", 10}},
			{measure("x", -0.1), measure("y", 0), Independence{No, "linear", 10}},
			{measure("ratio", 2), measure("y", 0), Independence{Unknown, "not_numeric", 10}},
		} {
			got, err := r.independent(c.a, c.b)
			must(t, err)
			if got != c.want {
				t.Errorf("%s %g, %s: %+v", c.a.Column.Column, c.a.Column.Source.Scale, c.b.Column.Column, got)
			}
		}
		return nil
	}))
}
