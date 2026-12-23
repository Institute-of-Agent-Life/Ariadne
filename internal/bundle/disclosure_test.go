package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

// only copies the named runs with their receipts.
func only(t *testing.T, f *study.Fixture, names ...string) string {
	t.Helper()
	runs := t.TempDir()
	var kept []byte
	for line := range bytes.SplitAfterSeq(t04.Read(t, f.Runs+"/RECEIPTS.jsonl"), []byte("\n")) {
		for _, name := range names {
			if bytes.Contains(line, []byte(f.IDs[name])) {
				kept = append(kept, line...)
			}
		}
	}
	for _, name := range names {
		t04.Copy(t, runs+"/"+f.IDs[name], f.Runs+"/"+f.IDs[name])
	}
	t04.Write(t, runs+"/RECEIPTS.jsonl", kept)
	return runs
}

func sharing(bits int) Request {
	return Request{Share, Study{"t04", true}, Settings{SmallCellK: 5, SampleKeys: bits&1 != 0, ProductNames: bits&2 != 0, FileNames: bits&4 != 0, Scripts: bits&8 != 0}, "合法 0 1"}
}

// One month of B and C lacks a single product. The published sample alone would
// show it, without any comparison.
func holesTest(t *testing.T, f *study.Fixture, _ Request) {
	for _, names := range [][]string{{"B"}, {"C"}, {"B", "C"}, {"A"}} {
		t.Run(strings.Join(names, ""), func(t *testing.T) {
			t.Parallel()
			runs, w := only(t, f, names...), t.TempDir()
			t04.Must(t, os.Mkdir(w+"/comparisons", 0700))
			for bits := range 16 {
				q := sharing(bits)
				if q.Settings.Scripts && !q.Settings.FileNames {
					_, e := Preview(runs, w, q)
					var bad *Error
					if !errors.As(e, &bad) || bad.Code != Restricted {
						t.Fatalf("%#v", e)
					}
					continue
				}
				_, a := emit(t, runs, w, q, fmt.Sprintf("share-%d", bits))
				docs := map[string]json.RawMessage{}
				for p, b := range a.members {
					docs[p] = b
				}
				if names[0] != "A" {
					assertSuppressed(t, t04.JSON(t, []any{a.m, docs}))
					continue
				}
				var run struct {
					N    int
					Keys []string
				}
				t04.Must(t, json.Unmarshal(a.members["runs/run-1.json"], &run))
				if want := bits&3 == 3; run.N != 96 || len(run.Keys) != 96 || strings.HasPrefix(run.Keys[0], "unit-") == want {
					t.Fatal(bits, run)
				}
			}
		})
	}
}

// Values outside the sample are restricted like those in it.
func sourcesTest(t *testing.T, f *study.Fixture, _ Request) {
	runs, w := only(t, f, "A"), t.TempDir()
	const inside = "a01-2025-01"
	product, unit := sharing(4), sharing(4)
	product.Settings.SampleKeys = true
	unit.Settings.ProductNames = true
	for _, tc := range []struct {
		word string
		q    Request
		stop bool
	}{
		{"a13", product, true}, {"a13-2025-01", product, true}, {inside, product, true}, {"a13-2025-01", unit, true}, {inside, unit, true},
		{"n0008", sharing(15), true}, {"a13", unit, false}, {"a13", sharing(15), false}, {"a13-2025-01", sharing(15), false}, {inside, sharing(15), false}, {"0", product, false},
	} {
		tc.q.Question = tc.word
		_, e := Preview(runs, w, tc.q)
		if tc.stop {
			verifyErr(t, e, Restricted, "question")
		} else if e != nil {
			t.Fatalf("%s %#v", tc.word, e)
		}
	}
	for _, word := range []string{"a13", "a13-2025-01", inside, "plain"} {
		t.Run("script-"+word, func(t *testing.T) {
			t.Parallel()
			g := t04.Suite{Bin: f.Bin, Runs: t.TempDir(), Work: t.TempDir(), IDs: map[string]string{}, Oracle: f.Oracle}
			g.Add(t, "marked", "A", func(t *testing.T, s t04.Source) {
				s.Script(t, "import argparse", "# "+word+"\nimport argparse")
			})
			q := sharing(12)
			_, e := Preview(g.Runs, g.Work, q)
			var bad *Error
			if word == "plain" {
				t04.Must(t, e)
			} else if !errors.As(e, &bad) || bad.Code != Restricted || bad.Line != 2 {
				t.Fatalf("%#v", e)
			}
			q.Settings.ProductNames, q.Settings.SampleKeys = true, true
			_, e = Preview(g.Runs, g.Work, q)
			t04.Must(t, e)
		})
	}
}

// Once small cells are suppressed, a key that is missing from the sample would
// give the cell away, although keys and names are open.
func absentTest(t *testing.T, f *study.Fixture, _ Request) {
	const missing = "a01-2025-06"
	for _, tc := range []struct {
		names []string
		stop  bool
	}{{[]string{"B"}, true}, {[]string{"C"}, true}, {[]string{"B", "C"}, true}, {[]string{"A"}, false}} {
		t.Run(strings.Join(tc.names, ""), func(t *testing.T) {
			t.Parallel()
			runs, w := only(t, f, tc.names...), t.TempDir()
			q := sharing(3)
			q.Question = missing
			_, e := Preview(runs, w, q)
			if tc.stop {
				verifyErr(t, e, Restricted, "question")
			} else if e != nil {
				t.Fatalf("%#v", e)
			}
		})
	}
	t.Run("script", func(t *testing.T) {
		t.Parallel()
		g := t04.Suite{Bin: f.Bin, Runs: t.TempDir(), Work: t.TempDir(), IDs: map[string]string{}, Oracle: f.Oracle}
		g.Add(t, "marked", "B", func(t *testing.T, s t04.Source) {
			s.Script(t, "import argparse", "# "+missing+"\nimport argparse")
		})
		_, e := Preview(g.Runs, g.Work, sharing(15))
		var bad *Error
		if !errors.As(e, &bad) || bad.Code != Restricted || bad.Line != 2 {
			t.Fatalf("%#v", e)
		}
	})
}

func boundariesTest(t *testing.T, f *study.Fixture, _ Request) {
	w := copyWork(t, f)
	find := func(a *archive, name string) Boundary {
		t.Helper()
		for _, b := range a.m.Boundary {
			if b.Conclusion == name {
				return b
			}
		}
		t.Fatal("no boundary", name)
		return Boundary{}
	}
	classes := func(b Boundary) (out []Class) {
		for _, o := range b.Omitted {
			out = append(out, o.Class)
		}
		return out
	}
	_, a := emit(t, f.Runs, w, sharing(15), "scoped")
	order := []string{f.IDs["A"], f.IDs["B"], f.IDs["C"], f.Derived}
	slices.Sort(order)
	name := func(id string) string { return fmt.Sprintf("run-%d", slices.Index(order, id)+1) }
	plain, derived, table := find(a, name(f.IDs["A"])), find(a, name(f.Derived)), find(a, "comparison-1")
	if len(plain.Runs) != 1 || plain.Runs[0].Run != name(f.IDs["A"]) || plain.Branch != plain.Runs[0].Branch || plain.Sample == "" || plain.Model == "" {
		t.Fatalf("%+v", plain)
	}
	var on []string
	for _, x := range table.Runs {
		on = append(on, x.Run)
	}
	slices.Sort(on)
	want := []string{name(f.IDs["A"]), name(f.IDs["B"]), name(f.IDs["C"])}
	slices.Sort(want)
	// B and C share an engine and a sample. Only a term separates them.
	b, c := find(a, name(f.IDs["B"])), find(a, name(f.IDs["C"]))
	if b.Sample != c.Sample || b.Model == c.Model || !strings.Contains(c.Model, "lag_active") {
		t.Fatalf("%+v %+v", b, c)
	}
	if !slices.Equal(on, want) || table.Sample != "" || table.Model != "" || bytes.Contains(t04.JSON(t, a.m), []byte("compared")) {
		t.Fatalf("%+v", table)
	}
	// The plain run rests on no proposal. The derived one does. Neither lacks
	// the scripts, which are published.
	if x := classes(plain); slices.Contains(x, Proposal) || slices.Contains(x, Script) || !slices.Contains(x, Raw) {
		t.Fatal(x)
	}
	if x := classes(derived); !slices.Contains(x, Proposal) || !slices.Contains(x, Selection) || !slices.Contains(x, Job) || slices.Contains(x, Script) {
		t.Fatal(x)
	}
	if slices.Contains(classes(table), Comparison) {
		t.Fatal("published table listed as missing")
	}
	_, a = emit(t, f.Runs, w, sharing(7), "unscripted")
	if !slices.Contains(classes(find(a, name(f.IDs["A"]))), Script) {
		t.Fatal("scripts not listed as missing")
	}
	// Nothing is suppressed for A alone, so the audit shows both numbers.
	alone, empty := only(t, f, "A"), t.TempDir()
	_, a = emit(t, alone, empty, sharing(0), "alone")
	var doc struct {
		Audit []struct {
			Kind       string
			Total      map[string]int
			Mismatches *int
		}
	}
	t04.Must(t, json.Unmarshal(a.members["runs/run-1.json"], &doc))
	totals := map[string]int{}
	for _, x := range doc.Audit {
		if x.Mismatches == nil || *x.Mismatches != 0 {
			t.Fatal(x)
		}
		for k, n := range x.Total {
			totals[k] = max(totals[k], n)
		}
	}
	if len(doc.Audit) == 0 || totals["candidates"] != 120 || totals["included"] != 96 {
		t.Fatal(string(a.members["runs/run-1.json"]))
	}
}
