package audit

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestAudit(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	f.Load(t, "A", "B", "C", "D", "variants/swap-months/C", "variants/swap-values/C", "variants/zero-fill/D", "variants/zero-fill-silent/D", "variants/drop-one/B", "variants/drop-one/C", "variants/frame-missing/C", "variants/frame-dup/C")
	for name, repl := range map[string]string{"missing_source": "", "duplicate_source": "a02,59.51306\na02,59.51306\n"} {
		f.Add(t, name, "A", func(t *testing.T, s t04.Source) { s.Replace(t, "data/exports/2025-03.csv", "a02,59.51306\n", repl) })
	}
	f.Add(t, "extra", "C", func(t *testing.T, s t04.Source) {
		s.Report(t, `(OUT/"frame.csv").open("a").write("a13-2025-02,a13,2025-02,0,0,0\n")`)
	})
	f.Add(t, "scale", "A", func(t *testing.T, s t04.Source) {
		s.Script(t, `float(units[key]["x"])*scale`, `float(units[key]["x"])`)
	})
	for name, id := range f.IDs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, e := Run(f.Runs, id)
			t04.Must(t, e)
			if a.Schema != "ariadne.audit-result/v1" || len(a.Checks) != 4 {
				t.Fatal("shape")
			}
			for i, k := range []Kind{Source, Sample, List, Frame} {
				if a.Checks[i].Kind != k {
					t.Fatal("check order")
				}
			}
			if len(name) == 1 {
				want := f.Oracle.Samples["base"][name]
				if !a.OK() || !slices.Equal(a.Keys, want.Keys) || len(a.Excluded) != len(want.Excluded) {
					t.Fatalf("%s sample=%d excluded=%d checks=%.600s", name, len(a.Keys), len(a.Excluded), t04.JSON(t, a.Checks))
				}
				for _, x := range a.Excluded {
					w := want.Excluded[x.Key]
					if x.Reason != w.Reason || !reflect.DeepEqual(x.Missing, w.Missing) || x.Key != x.Product+"-"+x.Month {
						t.Fatalf("%s got %v want %v", name, x, w)
					}
				}
				if name == "B" {
					t.Logf("audit %s excluded=%d", t04.JSON(t, a.Checks), len(a.Excluded))
				}
				return
			}
			if a.OK() {
				t.Fatal("mismatch missed", name)
			}
			items := func(i, n int, reason string) []Item {
				t.Helper()
				c := a.Checks[i]
				if c.Status != Mismatch || len(c.Items) != n {
					t.Fatalf("want %s %d got %.500s", reason, n, t04.JSON(t, c))
				}
				for _, x := range c.Items {
					if x.Reason != reason {
						t.Fatal(x)
					}
				}
				return c.Items
			}
			switch name {
			case "variants/swap-months/C", "variants/swap-values/C":
				for i, x := range items(0, 2, "value_mismatch") {
					month := []string{"2025-03", "2025-06"}[i]
					vals := []string{"59.51306", "55.47597"}
					if x.Key != "a02-"+month || x.Month != month || x.Product != "a02" || x.File != "data/exports/"+month+".csv" || x.Row != 3 || x.Expected != vals[i] || x.Actual != vals[1-i] {
						t.Fatal(x)
					}
				}
			case "variants/zero-fill/D", "variants/zero-fill-silent/D":
				for i, x := range items(3, 12, "zero_filled") {
					if x.Key != fmt.Sprintf("a%02d-2025-01", i+1) || x.Variable != "lag_active" {
						t.Fatal(x)
					}
				}
			case "variants/drop-one/B", "variants/drop-one/C":
				if x := items(2, 1, "sample_mismatch")[0]; x.Key != "a02-2025-04" {
					t.Fatal(x)
				}
			case "variants/frame-missing/C":
				if x := items(3, 1, "missing")[0]; x.Key != "a01-2025-02" {
					t.Fatal(x)
				}
			case "variants/frame-dup/C":
				if x := items(3, 1, "duplicate")[0]; x.Key != "a01-2025-02" {
					t.Fatal(x)
				}
			case "missing_source", "duplicate_source":
				n := 1
				if name == "duplicate_source" {
					n = 2
				}
				for i, x := range items(0, n, name) {
					if x.Key != "a02-2025-03" || x.File != "data/exports/2025-03.csv" || n == 2 && x.Row != 3+i || x.Actual != "59.51306" {
						t.Fatal(x)
					}
				}
			case "extra":
				if a.Checks[3].Counts["extra"] != 1 || a.Checks[3].Items[0].Key != "a13-2025-02" {
					t.Fatal(a.Checks[3])
				}
			case "scale":
				for _, x := range items(3, 96, "value_mismatch") {
					if x.Variable != "x" {
						t.Fatal(x)
					}
				}
			}
		})
	}
}

func TestOtherColumns(t *testing.T) {
	t.Parallel()
	s := sourceSpec{ID: "sales", Key: []string{"firm", "period"}}
	c := candidates{Entity: "firm", Time: "period", Key: "code"}
	src, e := indexSource(s, c, []row{{data: map[string]string{"firm": "p", "period": "2024-12", "qty": "41"}}})
	t04.Must(t, e)
	data := panel{sources: map[string]*source{"sales": src}}
	val, why := data.value(unit{Product: "p", Month: "2025-02"}, estmodel.Variable{Lag: &estmodel.Lag{Source: "sales", Value: "qty", Step: 2}})
	if val != "41" || why != "" {
		t.Fatal(val, why)
	}
	list, e := selectProducts(estmodel.Products{Key: "firm", Lists: map[string]estmodel.ProductList{"top": {RankBy: "qty", Top: 1}}}, "top", []row{{data: map[string]string{"firm": "z", "qty": "4"}}, {data: map[string]string{"firm": "b", "qty": "4"}}})
	t04.Must(t, e)
	if len(list) != 1 || !list["b"] {
		t.Fatal(list)
	}
}
