package specdiff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestStudy(t *testing.T) {
	t.Parallel()
	if d := studyDiff(Study{"one", true}, Study{"two", true}); !slices.Equal(d, []string{"study.id"}) {
		t.Fatalf("study.id ignored: %v", d)
	}
	if d := studyDiff(Study{"one", true}, Study{"one", false}); !slices.Equal(d, []string{"study.synthetic"}) {
		t.Fatal(d)
	}
}
func loadSet(t *testing.T, f *t04.Suite, prefix, fixture string, edit t04.Edit) SequenceRequest {
	ids := []string{}
	for _, name := range []string{"A", "B", "C", "D"} {
		ids = append(ids, f.Add(t, prefix+name, fixture+name, edit))
	}
	return SequenceRequest{OriginalOld: ids[0], CommonOld: ids[1], CommonNew: ids[2], OriginalNew: ids[3]}
}
func seq(t *testing.T, f *t04.Suite, q SequenceRequest) *SequenceTable {
	t.Helper()
	tbl, e := Sequence(f.Runs, f.Work, q)
	t04.Must(t, e)
	return tbl
}
func TestTables(t *testing.T) {
	t.Parallel()
	base := t04.New(t)
	base.Load(t, "A", "B", "C")
	for _, group := range []struct {
		name string
		run  func(*testing.T, *t04.Suite)
	}{
		{"R13-F1", exactSequence}, {"R13-T2", missingD},
		{"R11-F2", weights}, {"R11-F5", levels}, {"R11-F6", csvCounts}, {"R11-F7", maskedSamples}, {"R11-F8", invalidRoute},
		{"F1", frameColumns}, {"F2", multipleRestores}, {"F11", inheritedFlags}, {"F3", checkProbes}, {"F5", jointFields},
		{"F6", pairwise}, {"F7", inputRows}, {"F7-other", otherInput}, {"F8", literals},
		{"F9", invalidTables}, {"F10", sampleExplanation}, {"I2", direction}, {"I5", workdir},
		{"Comparisons", comparisons}, {"Derived", derived}, {"Joint", joint}, {"D", fourthCell}, {"Models", models}, {"Labels", labels},
	} {
		t.Run(group.name, func(t *testing.T) {
			t.Parallel()
			f := *base
			f.Runs = t.TempDir()
			f.Work = t.TempDir()
			f.IDs = maps.Clone(base.IDs)
			switch group.name {
			case "R13-F1", "Comparisons", "Derived", "Joint", "F3", "F7", "F10", "Models":
				t04.Copy(t, f.Runs, base.Runs)
			}
			group.run(t, &f)
		})
	}
}

func comparisons(t *testing.T, f *t04.Suite) {
	f.Load(t, "D")
	q := SequenceRequest{OriginalOld: f.IDs["A"], CommonOld: f.IDs["B"], CommonNew: f.IDs["C"], OriginalNew: f.IDs["D"]}
	f.Load(t, "iid", "hc1", "B-iid", "reselect", "python-A", "python-A-iid", "variants/engine-default/A", "variants/wrong-product/A", "variants/cross-study/A", "stage-edit", "variants/y-edit/A")
	f.Add(t, "editedB", "B", func(t *testing.T, s t04.Source) {
		t04.Write(t, s.Dir+"/data/panel.csv", t04.Read(t, t04.Root+"variants/y-edit/data/panel.csv"))
	})
	f.Add(t, "support", "B", func(t *testing.T, s t04.Source) {
		p := s.Dir + "/audit.json"
		t04.Write(t, p, append(t04.Read(t, p), ' '))
	})
	f.Add(t, "wrong-control", "variants/wrong-product/A", func(_ *testing.T, s t04.Source) { p := s.M.Steps[0].Pipeline[0]; p[len(p)-1] = "original" })
	f.Add(t, "script", "python-A", func(t *testing.T, s t04.Source) { s.Script(t, "import csv", "import csv # changed") })
	f.Add(t, "version", "python-A", func(t *testing.T, s t04.Source) {
		s.Replace(t, "scripts/estimate.py", "sys.version.split()[0]", `subprocess.check_output(["Rscript","--vanilla","-e","cat(as.character(getRversion()))"],text=True)`)
		s.Replace(t, "scripts/estimate.py", "import sys", "import sys, subprocess")
	})
	id := f.IDs
	base := q
	base.OriginalNew = ""
	t.Run("sequence", func(t *testing.T) {
		t.Parallel()
		a := seq(t, f, base)
		verified(t, f.Runs, f.Work, a)
		var paper struct{ Cells map[string]float64 }
		t04.Must(t, json.Unmarshal(t04.Read(t, t04.Root+"paper/table.json"), &paper))
		if a.Order != "A→B→C" || a.Alternative != nil || len(a.Cells) != 4 || len(a.Steps) != 2 {
			t.Fatal("shape")
		}
		for i, name := range []string{"A", "B", "C"} {
			cell := a.Cells[i]
			want := f.Oracle.Cells["base-"+name]
			if cell.Cell != name || cell.Status != OK || cell.N != want.N || cell.Groups == nil || *cell.Groups != want.Groups || len(cell.Excluded) != 120-want.N {
				t.Fatal(name, cell.Status, cell.N, len(cell.Excluded))
			}
			t04.Near(t, t04.Float(t, cell.Estimate), want.Estimate)
			t04.Near(t, t04.Float(t, cell.Estimate), paper.Cells[name])
			t04.Near(t, t04.Float(t, cell.SE), want.SE["cluster_app"])
		}
		if slices.Equal(a.Cells[1].CI, a.Cells[2].CI) {
			t.Fatal("unchanged CI")
		}
		for i, k := range []string{"sample", "spec"} {
			step := a.Steps[i]
			if step.Kind != k || step.Interval.Status != NotEstimated || step.Interval.Reason != "兩格共用觀測，不能把兩格的區間當獨立樣本相減" {
				t.Fatal(step.Interval)
			}
			t04.Near(t, t04.Float(t, step.Delta), f.Oracle.Deltas[k])
		}
		t04.Near(t, t04.Float(t, *a.Total), f.Oracle.Deltas["total"])
		t04.Near(t, t04.Float(t, *a.Total), t04.Float(t, a.Steps[0].Delta)+t04.Float(t, a.Steps[1].Delta))
		exits := a.Steps[0].Exits
		if len(exits.Items) != 13 || len(exits.Months.Whole) != 1 || len(exits.Months.Partial) != 1 || exits.Months.Whole[0].Name != "2025-01" || exits.Months.Whole[0].Count != 12 || exits.Months.Partial[0].Name != "2025-06" || exits.Months.Partial[0].Count != 1 || len(exits.Products.Partial) != 12 || len(a.Steps[1].Exits.Items) != 0 {
			t.Fatalf("wrong exits %v", exits)
		}
		for _, x := range exits.Items {
			w := f.Oracle.Exits[x.Key]
			if w.Reason != x.Reason || !slices.Equal(w.Missing, x.Missing) {
				t.Fatal(x, w)
			}
		}
		d := a.Cells[3]
		if d.Status != NotEstimable || len(d.Missing) != 2 || d.Missing[0].Month != "2025-01" || d.Missing[0].Count != 12 || d.Missing[1].Month != "2025-06" || d.Missing[1].Count != 1 || !slices.Equal(d.Missing[1].Variables, []string{"lag_active"}) {
			t.Fatal(d)
		}
		if d := seq(t, f, q).Cells[3]; d.Status != Invalid || d.Reason != "sample_not_original" {
			t.Fatalf("automatic deletion %s %s", d.Status, d.Reason)
		}
		t.Logf("estimates %s %s %s interval %s", a.Cells[0].Estimate, a.Cells[1].Estimate, a.Cells[2].Estimate, t04.JSON(t, a.Steps[0].Interval))
		t.Logf("sequence %s %s %s %s", t04.JSON(t, a.Cells[3]), t04.JSON(t, a.Total), t04.JSON(t, a.Steps[0].Delta), t04.JSON(t, a.Steps[1].Delta))
	})
	t.Run("plain-quarantine", func(t *testing.T) {
		t.Parallel()
		tbl := seq(t, f, base)
		work := t.TempDir()
		t04.Write(t, work+"/quarantine/"+id["A"]+".json", []byte("{}"))
		_, e := Sequence(f.Runs, work, base)
		rejected(t, e, "unverified_derivation", "quarantine")
		_, e = Verify(f.Runs, work, t04.JSON(t, tbl))
		rejected(t, e, "unverified_derivation", "quarantine")
	})
	t.Run("preconditions", func(t *testing.T) {
		t.Parallel()
		seq(t, f, base)
		for _, tc := range []struct{ a, b, c, want string }{
			{"A", "editedB", "C", "input.data/panel.csv"},
			{"variants/cross-study/A", "B", "C", "study.id"},
			{"stage-edit", "B", "C", "steps[0].pipeline[1]"},
			{"A", "support", "C", "support.audit.json"},
			{"C", "B", "A", "--spec"},
			{"A", "B-iid", "C", "--vcov"},
		} {
			sub := base
			sub.OriginalOld = id[tc.a]
			sub.CommonOld = id[tc.b]
			sub.CommonNew = id[tc.c]
			_, e := Sequence(f.Runs, f.Work, sub)
			rejected(t, e, "precondition", tc.want)
		}
	})
	t.Run("inference", func(t *testing.T) {
		t.Parallel()
		req := InferenceRequest{Runs: []string{id["A"], id["hc1"], id["iid"]}}
		a, e := Inference(f.Runs, f.Work, req)
		t04.Must(t, e)
		verified(t, f.Runs, f.Work, a)
		for i, k := range []string{"cluster_app", "hc1", "iid"} {
			row := a.Rows[i]
			t04.Near(t, t04.Float(t, row.Estimate), f.Oracle.Cells["base-A"].Estimate)
			t04.Near(t, t04.Float(t, row.SE), f.Oracle.Cells["base-A"].SE[k])
			if i != 0 && (row.WidthChange == nil || *row.WidthChange == 0) {
				t.Fatal("interval width unchanged")
			}
			for j := 0; j < i; j++ {
				if slices.Equal(row.CI, a.Rows[j].CI) {
					t.Fatal("same CI")
				}
			}
		}
		t.Logf("inference %s", t04.JSON(t, a.Rows))
		_, e = Inference(f.Runs, f.Work, InferenceRequest{Runs: []string{id["B-iid"], id["C"]}})
		rejected(t, e, "not_inference_only", "--spec")
	})
	t.Run("lists", func(t *testing.T) {
		t.Parallel()
		req := ListsRequest{A: id["A"], B: id["reselect"], By: "product"}
		a, e := Lists(f.Runs, f.Work, req)
		t04.Must(t, e)
		verified(t, f.Runs, f.Work, a)
		for k, v := range map[string]GroupList{"original": a.AList, "reselect": a.BList, "common": a.Common, "exited": a.Exited, "entered": a.Entered, "union": a.Union} {
			if v.Count != len(f.Oracle.Lists[k]) || !slices.Equal(v.Names, f.Oracle.Lists[k]) {
				t.Fatalf("wrong %s %v", k, v)
			}
		}
		t.Logf("lists %s %s common=%d exited=%d entered=%d union=%d estimates=%s", t04.JSON(t, a.AList), t04.JSON(t, a.BList), a.Common.Count, a.Exited.Count, a.Entered.Count, a.Union.Count, t04.JSON(t, a.Estimates))
		if len(a.Exited.Whole) != 5 || len(a.Entered.Whole) != 3 {
			t.Fatal("whole products")
		}
		req.B = id["B"]
		req.By = "time"
		a, e = Lists(f.Runs, f.Work, req)
		t04.Must(t, e)
		verified(t, f.Runs, f.Work, a)
		if a.Exited.Count != 1 || len(a.Exited.Whole) != 1 || len(a.Exited.Partial) != 1 || a.Exited.Partial[0].Keys[0] != "a01-2025-06" || len(a.Exited.Items) != 13 {
			t.Fatal(a.Exited)
		}
		for _, x := range a.Exited.Items {
			if f.Oracle.Exits[x.Key].Reason != x.Reason {
				t.Fatal(x)
			}
		}
	})
	t.Run("wrong-product", func(t *testing.T) {
		t.Parallel()
		ok, e := audit.Run(f.Runs, id["wrong-control"])
		t04.Must(t, e)
		if !ok.OK() {
			t.Fatal(ok.Checks)
		}
		_, e = Lists(f.Runs, f.Work, ListsRequest{A: id["wrong-control"], B: id["variants/wrong-product/A"], By: "product"})
		for i := 1; i <= 8; i++ {
			rejected(t, e, "sample_mismatch", fmt.Sprintf("a07-2025-%02d", i), fmt.Sprintf("a08-2025-%02d", i))
		}
	})
	t.Run("engines", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct{ a, b, status, first string }{
			{"A", "python-A", "agree", "演算法"}, {"A", "variants/engine-default/A", "diverged", "預設參數"}, {"variants/y-edit/A", "python-A", "not_comparable", "輸入原始行"},
		} {
			a, e := Engines(f.Runs, f.Work, EnginesRequest{A: id[tc.a], B: id[tc.b]})
			t04.Must(t, e)
			raw := verified(t, f.Runs, f.Work, a)
			if a.Status != tc.status || a.FirstDivergence != tc.first || len(a.Checks) != 9 || len(a.Results) != 2 || bytes.Contains(raw, []byte("recommend")) || bytes.Contains(raw, []byte("建議")) {
				t.Fatal(tc, a.Status, a.FirstDivergence)
			}
			t.Logf("engines %s %s %s", a.Status, a.FirstDivergence, t04.JSON(t, a.Results))
		}
		for name, path := range map[string]string{"python-A-iid": "inference", "script": "script.scripts/pipeline.py", "A": "engine"} {
			_, e := Engines(f.Runs, f.Work, EnginesRequest{A: id["A"], B: id[name]})
			rejected(t, e, "precondition", path)
		}
		bad, e := Engines(f.Runs, f.Work, EnginesRequest{A: id["A"], B: id["version"]})
		t04.Must(t, e)
		if bad.Status != "invalid" || bad.Evidence[0].Status != OK || bad.Evidence[1].Status != Invalid || !slices.Contains(bad.Evidence[1].Fields, "report.engine.version") || len(bad.Results)+len(bad.Checks) != 0 || bad.FirstDivergence != "" {
			t.Fatal(bad)
		}
		verified(t, f.Runs, f.Work, bad)
	})
	t.Run("verify", func(t *testing.T) {
		t.Parallel()
		table := seq(t, f, base)
		raw := verified(t, f.Runs, f.Work, table)
		for path, edit := range map[string]func(map[string]any){
			"tolerance.estimate_abs": func(m map[string]any) { m["tolerance"].(map[string]any)["estimate_abs"] = "1e-12" },
			"request.common_old":     func(m map[string]any) { m["request"].(map[string]any)["common_old"] = id["A"] },
			"request.runs":           func(m map[string]any) { m["request"].(map[string]any)["runs"] = t.TempDir() },
			"request.workspace":      func(m map[string]any) { m["request"].(map[string]any)["workspace"] = t.TempDir() },
			"extra":                  func(m map[string]any) { m["extra"] = true },
			"order":                  func(m map[string]any) { delete(m, "order") },
		} {
			var m map[string]any
			t04.Must(t, json.Unmarshal(raw, &m))
			edit(m)
			diff, e := Verify(f.Runs, f.Work, t04.JSON(t, m))
			if e != nil || !strings.Contains(strings.Join(diff, " "), path) {
				t.Fatalf("Verify missed %s: %v %v", path, diff, e)
			}
		}
		numeric := bytes.Replace(raw, []byte(`"estimate_abs":"1e-9"`), []byte(`"estimate_abs":1e-12`), 1)
		changed, e := Verify(f.Runs, f.Work, numeric)
		t04.Must(t, e)
		if !slices.Contains(changed, "$.tolerance.estimate_abs") {
			t.Fatal("numeric tolerance accepted", changed)
		}
		stricter := base
		stricter.Tolerance = &Tolerance{EstimateAbs: "1e-12", SEAbs: "0"}
		small := seq(t, f, stricter)
		verified(t, f.Runs, f.Work, small)
		if small.Tolerance != *stricter.Tolerance {
			t.Fatal("tighter tolerance lost")
		}
		if _, e := Verify(f.Runs, f.Work, bytes.Replace(raw, []byte(`"order":`), []byte(`"order":"other","order":`), 1)); e == nil {
			t.Fatal("duplicate order")
		}
		loose := base
		loose.Tolerance = &Tolerance{EstimateAbs: "1e-5", SEAbs: "1e-9"}
		_, e = Sequence(f.Runs, f.Work, loose)
		rejected(t, e, "precondition", "tolerance.estimate_abs")
		// Replace the archive with a different valid run under the same id.
		root := t.TempDir()
		for _, name := range []string{"B", "C", "variants/y-edit/A"} {
			dest := id[name]
			if name == "variants/y-edit/A" {
				dest = id["A"]
			}
			t04.Copy(t, filepath.Join(root, dest), filepath.Join(f.Runs, id[name]))
		}
		ledger := t04.Read(t, f.Runs+"/RECEIPTS.jsonl")
		p := filepath.Join(root, id["A"], "run.json")
		old := t04.Read(t, p)
		data := bytes.ReplaceAll(old, []byte(id["variants/y-edit/A"]), []byte(id["A"]))
		t04.Write(t, p, data)
		var lines [][]byte
		for _, b := range bytes.Split(ledger, []byte("\n")) {
			if bytes.Contains(b, []byte(id["A"])) {
				continue
			}
			b = bytes.ReplaceAll(b, []byte(id["variants/y-edit/A"]), []byte(id["A"]))
			lines = append(lines, bytes.ReplaceAll(b, []byte(t04.SHA(old)), []byte(t04.SHA(data))))
		}
		t04.Write(t, root+"/RECEIPTS.jsonl", bytes.Join(lines, []byte("\n")))
		_, e = estmodel.Open(root, id["A"])
		t04.Must(t, e)
		diff, e := Verify(root, f.Work, raw)
		t04.Must(t, e)
		if !strings.Contains(strings.Join(diff, " "), "run_sha256") {
			t.Fatal("same id replaced", diff)
		}
	})
}

func fourthCell(t *testing.T, f *t04.Suite) {
	const prior = "variants/with-prior/"
	good := loadSet(t, f, "good", prior, nil)
	partial := loadSet(t, f, "partial", "variants/prior-only/", nil)
	zero := loadSet(t, f, "zero", "variants/zero-fill/", nil)
	silent := loadSet(t, f, "silent", "variants/zero-fill-silent/", nil)
	const write = `    (OUT/"frame.csv").write_text(encode(frame))`
	cases := map[string]SequenceRequest{}
	for name, code := range map[string]string{"duplicate": "pass", "value_mismatch": `frame[0]["x"] = 9`, "missing_or_invalid_file": "pass", "model_mismatch": `report["n"] = 1`} {
		cases[name] = loadSet(t, f, name, prior, func(t *testing.T, s t04.Source) {
			stmt := "    if args.spec == 'new' and args.sample == 'original':\n        " + code + "\n" + write
			if name == "duplicate" {
				stmt = write + "\n    if args.spec == 'new' and args.sample == 'original':\n        " + `(OUT/"frame.csv").write_text(encode(frame + frame[:1]))`
			}
			if name == "missing_or_invalid_file" {
				stmt = "    if args.spec != 'new' or args.sample != 'original':\n    " + write
				argv := s.M.Steps[0].Pipeline[0]
				if argv[3] == "new" && argv[5] == "original" {
					s.M.Steps[0].Outputs = slices.DeleteFunc(s.M.Steps[0].Outputs, func(x string) bool { return x == "out/frame.csv" })
				}
			}
			s.Script(t, write, stmt)
		})
	}
	// Keep the output required in a second D so P01 fails before the audit.
	failed := cases["missing_or_invalid_file"]
	failed.OriginalNew = f.Failed(t, "required", prior+"D", func(t *testing.T, s t04.Source) {
		s.Script(t, write, "    if args.spec != 'new' or args.sample != 'original':\n    "+write)
	}, "out/frame.csv")
	t.Run("required-output", func(t *testing.T) {
		t.Parallel()
		tab := seq(t, f, failed)
		d := tab.Cells[3]
		if d.Status != Invalid || d.Reason != "model_mismatch" || !slices.Contains(d.Fields, "run.status") || tab.Alternative != nil {
			t.Fatalf("missing required output: %s %s %v", d.Status, d.Reason, d.Fields)
		}
	})
	changed := f.Add(t, "source", prior+"D", func(t *testing.T, s t04.Source) { s.Replace(t, "data/exports/2025-03.csv", "a02,59.51306", "a02,10") })
	t.Run("absence", func(t *testing.T) {
		t.Parallel()
		a := seq(t, f, good)
		verified(t, f.Runs, f.Work, a)
		if a.Cells[3].Status != OK || a.Alternative == nil || a.Alternative.Order != "A→D→C" || len(a.Alternative.Steps) != 2 {
			t.Fatal("missing alternative", a.Cells[3].Reason)
		}
		t04.Near(t, t04.Float(t, a.Cells[3].Estimate), f.Oracle.Cells["with-prior-D"].Estimate)
		for _, tc := range []struct {
			q    SequenceRequest
			want CellStatus
		}{{good, Absent}, {partial, NotEstimable}} {
			q := tc.q
			q.OriginalNew = ""
			a := seq(t, f, q)
			d := a.Cells[3]
			if d.Status != tc.want || a.Alternative != nil || tc.want == NotEstimable && (len(d.Missing) != 1 || d.Missing[0].Month != "2025-06" || d.Missing[0].Count != 1) {
				t.Fatal(d)
			}
		}
	})
	cases["zero_filled"] = zero
	cases["silent"] = silent
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := seq(t, f, q)
			d := a.Cells[3]
			want := "audit_failed"
			switch name {
			case "model_mismatch":
				want = name
			case "zero_filled", "silent":
				want = "zero_filled"
				name = want
			}
			if d.Status != Invalid || d.Reason != want || a.Alternative != nil || !bytes.Contains(t04.JSON(t, d), []byte(name)) {
				t.Fatalf("D want %s %s got %s %s %v", name, want, d.Status, d.Reason, d.Fields)
			}
			if want == "audit_failed" {
				if d.Audit == nil || len(d.Audit.Checks[3].Items) != 1 || d.Audit.Checks[3].Items[0].Reason != name || d.Audit.Checks[3].Items[0].File != "out/frame.csv" {
					t.Fatal("wrong frame issue", d.Audit)
				}
			}
			if name == "model_mismatch" && !slices.Contains(d.Fields, "report.n") {
				t.Fatal(d.Fields)
			}
			for _, c := range a.Cells[:3] {
				if c.Status != OK {
					t.Fatal("invalid control", c.Cell, c.Reason)
				}
			}
		})
	}
	t.Run("source", func(t *testing.T) {
		t.Parallel()
		result, e := audit.Run(f.Runs, changed)
		t04.Must(t, e)
		items := result.Checks[0].Items
		if len(items) != 1 || items[0].Key != "a02-2025-03" || items[0].File != "data/exports/2025-03.csv" || items[0].Row != 3 {
			t.Fatal(items)
		}
		bad := good
		bad.OriginalNew = changed
		a := seq(t, f, bad)
		if a.Cells[3].Reason != "precondition" || a.Alternative != nil || !strings.Contains(strings.Join(a.Cells[3].Fields, ","), "input.data/exports/2025-03.csv") {
			t.Fatal(a.Cells[3].Fields)
		}
		inputs, e := load(f.Runs, f.Work, []string{good.OriginalOld, good.CommonOld, good.CommonNew, good.OriginalNew}, SequenceSchema)
		t04.Must(t, e)
		x := inputs[3]
		orig := x.audit.Checks[0]
		x.audit.Checks[0] = result.Checks[0]
		if d := decideD(inputs[0], inputs[2], x, nil); d.Reason != "audit_failed" {
			t.Fatalf("source mismatch ignored: %s %s", d.Status, d.Reason)
		}
		x.audit.Checks[0] = orig
		if d := decideD(inputs[0], inputs[2], x, nil); d.Status != OK {
			t.Fatal(d.Reason)
		}
	})
}

func joint(t *testing.T, f *t04.Suite) {
	f.Load(t, "joint-sample", "joint-spec")
	id := f.IDs
	q := SequenceRequest{OriginalOld: id["A"], CommonOld: id["B"], CommonNew: id["C"], JointSample: id["joint-sample"], JointSpec: id["joint-spec"]}
	again := q
	again.JointSample = f.Add(t, "againSample", "joint-sample", nil)
	again.JointSpec = f.Add(t, "againSpec", "joint-spec", nil)
	other := q
	other.JointSample = f.Add(t, "other", "joint-sample", func(_ *testing.T, s t04.Source) { s.M.Steps[0].Pipeline[0][5] = "common_lag" })
	bad := map[string]SequenceRequest{"cells[0].settings": other}
	for name, code := range map[string]string{"delta": `report["joint"]["delta"] *= -1`, "cells[1].estimate": `report["joint"]["cells"][1]["estimate"] += .01`} {
		edit := func(t *testing.T, s t04.Source) { s.Report(t, "if args.joint: "+code) }
		bad[name] = SequenceRequest{OriginalOld: f.Add(t, name+"A", "A", edit), CommonOld: f.Add(t, name+"B", "B", edit), CommonNew: f.Add(t, name+"C", "C", edit), JointSample: f.Add(t, name+"joint", "joint-sample", edit)}
	}
	a := seq(t, f, q)
	verified(t, f.Runs, f.Work, a)
	b := seq(t, f, again)
	for i, x := range a.Steps {
		v := x.Interval
		if v.Status != Estimated || v.Method == nil || v.Method.Reps != 199 || *v.Method.Seed != 6104 || len(v.CI) != 2 || t04.Float(t, v.CI[0]) > t04.Float(t, x.Delta) || t04.Float(t, v.CI[1]) < t04.Float(t, x.Delta) || !reflect.DeepEqual(v.CI, b.Steps[i].Interval.CI) {
			t.Fatal(i, v)
		}
		t.Logf("joint %s %s", x.Kind, t04.JSON(t, v))
	}
	for field, req := range bad {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			x := seq(t, f, req).Steps[0].Interval
			if x.Status != Inconsistent || !strings.Contains(strings.Join(x.Fields, " "), field) {
				t.Fatalf("want inconsistent %s got %v", field, x)
			}
		})
	}
}
