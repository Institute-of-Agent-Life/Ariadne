package specdiff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func frameColumns(t *testing.T, f *t04.Suite) {
	control := loadSet(t, f, "python", "", func(t *testing.T, s t04.Source) { s.M.Steps[0].Pipeline[0][9] = "python" })
	if x := seq(t, f, control); len(x.Steps) != 2 || x.Cells[1].N != 83 {
		t.Fatal("control", x.Cells[1].Fields)
	}
	q := loadSet(t, f, "extra", "", func(t *testing.T, s t04.Source) {
		s.M.Steps[0].Pipeline[0][9] = "python"
		s.Script(t, `    report, cell, boot = estimate(state, frame, draws)`, `    if args.spec=="old" and args.sample=="common_lag":
        frame = make_frame(dict(state, terms=["x","lag_active"]), units)
        assert frame[0]["unit"]=="a01-2025-02"
        frame[0]["lag_active"]="69.94861"
    report, cell, boot = estimate(state, frame, draws)`)
	})
	t.Run("extra", func(t *testing.T) {
		t.Parallel()
		r, e := audit.Run(f.Runs, q.CommonOld)
		t04.Must(t, e)
		a := seq(t, f, q)
		items := r.Checks[3].Items
		if len(items) != 2 || items[0].Reason != "unexpected_variable" || items[0].Variable != "lag_active" || items[1].Reason != "value_mismatch" || items[1].Variable != "lag_active" || items[1].Key != "a01-2025-02" || items[1].Expected != "59.94861" || items[1].Actual != "69.94861" || a.Cells[1].Status != Invalid || a.Total != nil || len(a.Steps) != 0 {
			t.Fatalf("B frame=%s items=%v B=%s steps=%d", r.Checks[3].Status, items, a.Cells[1].Status, len(a.Steps))
		}
		noRoute(t, f, a, 1)
	})
}
func checkProbes(t *testing.T, f *t04.Suite) {
	f.Load(t, "python-A")
	clean, e := Engines(f.Runs, f.Work, EnginesRequest{A: f.IDs["A"], B: f.IDs["python-A"]})
	t04.Must(t, e)
	if clean.Status != "agree" {
		t.Fatal(clean.Status)
	}
	for _, field := range []string{"probe", "argv", "both"} {
		edit := func(t *testing.T, s t04.Source) {
			var d estmodel.Declaration
			path := s.Dir + "/model.json"
			t04.Must(t, json.Unmarshal(t04.Read(t, path), &d))
			a, b := d.Engines["r"], d.Engines["python"]
			if field == "probe" {
				b.Probe = a.Probe
			} else {
				a.Argv = b.Argv
				a.Version = b.Version
				s.M.EnvProbes[0].Argv = b.Argv
				s.Report(t, `if args.engine=="r": report["engine"]["version"]=sys.version.split()[0]`)
				if field == "both" {
					a.Probe = b.Probe
				}
			}
			d.Engines["r"], d.Engines["python"] = a, b
			t04.Write(t, path, t04.JSON(t, d))
		}
		q := EnginesRequest{A: f.Add(t, field+"R", "A", edit), B: f.Add(t, field+"P", "python-A", edit)}
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			key := field
			if key == "both" {
				key = "probe"
			}
			for _, id := range []string{q.A, q.B} {
				_, e := estmodel.Open(f.Runs, id)
				rejected(t, e, "model_mismatch", "engines.r."+key, "engines.python."+key)
			}
			a, e := Engines(f.Runs, f.Work, q)
			t04.Must(t, e)
			if a.Status != "invalid" || len(a.Checks)+len(a.Results) != 0 {
				t.Fatal(a.Status)
			}
			for _, ev := range a.Evidence {
				p := strings.Join(ev.Fields, ",")
				if ev.Status != Invalid || !strings.Contains(p, "engines.r."+key) || !strings.Contains(p, "engines.python."+key) {
					t.Fatal(ev)
				}
			}
			verified(t, f.Runs, f.Work, a)
		})
	}
}
func inputRows(t *testing.T, f *t04.Suite) {
	edit := func(t *testing.T, s t04.Source) {
		for i, file := range s.M.Files {
			if file.Path == "data/panel.csv" {
				s.M.Files[i].Rows = nil
			}
		}
	}
	f.Load(t, "python-A")
	r := f.Add(t, "r", "A", edit)
	p := f.Add(t, "p", "python-A", edit)
	changed := f.Add(t, "changed", "variants/y-edit/A", edit)
	for _, tc := range []struct{ name, a, b string }{{"registered", f.IDs["A"], f.IDs["python-A"]}, {"one", r, f.IDs["python-A"]}, {"both", r, p}, {"edited", changed, p}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, e := Engines(f.Runs, f.Work, EnginesRequest{A: tc.a, B: tc.b})
			t04.Must(t, e)
			if tc.name == "edited" {
				if a.Status != "not_comparable" || a.FirstDivergence != "輸入原始行" {
					t.Fatal(a.Status, a.FirstDivergence)
				}
				return
			}
			first := a.Checks[0]
			for _, side := range []any{first.A, first.B} {
				n := side.(map[string]rawInput)["data/panel.csv"].Rows
				if n == nil || *n != 120 || a.Status != "agree" || first.Status != "same" {
					t.Fatalf("panel rows=%v input=%s status=%s", n, first.Status, a.Status)
				}
			}
		})
	}
}
func invalidTables(t *testing.T, f *t04.Suite) {
	for _, bad := range []bool{false, true} {
		prefix := fmt.Sprint(bad)
		for _, name := range []string{"A", "hc1", "iid", "reselect", "python-A"} {
			f.Add(t, prefix+name, name, func(t *testing.T, s t04.Source) {
				if bad {
					s.Script(t, `write_text(encode(frame))`, `write_text(encode(frame + (frame[:1] if args.engine=="python" or args.products=="reselect" or args.vcov=="hc1" else [])))`)
				}
			})
		}
	}
	for _, kind := range []string{"inference", "lists", "engines"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			for _, bad := range []bool{false, true} {
				id := func(name string) string { return f.IDs[fmt.Sprint(bad)+name] }
				var table any
				var evidence []Evidence
				switch kind {
				case "inference":
					x, e := Inference(f.Runs, f.Work, InferenceRequest{Runs: []string{id("A"), id("hc1"), id("iid")}})
					t04.Must(t, e)
					table = x
					evidence = x.Evidence
					if bad {
						t.Logf("invalid rows %s", t04.JSON(t, x.Rows))
						var rows []map[string]any
						t04.Must(t, json.Unmarshal(t04.JSON(t, x.Rows), &rows))
						if len(rows[1]) != 3 || rows[1]["run"] != id("hc1") || rows[1]["status"] != "invalid" || rows[1]["reason"] != "audit_failed" || rows[2]["width_change"] == nil {
							t.Fatal(rows)
						}
						y, e := Inference(f.Runs, f.Work, InferenceRequest{Runs: []string{id("hc1"), id("iid")}})
						t04.Must(t, e)
						if bytes.Contains(t04.JSON(t, y.Rows), []byte("width_change")) {
							t.Fatal("only one valid row")
						}
						z, e := Inference(f.Runs, f.Work, InferenceRequest{Runs: []string{id("hc1"), id("iid"), id("A")}})
						t04.Must(t, e)
						if !bytes.Contains(t04.JSON(t, z.Rows[1]), []byte(`"width_change":0`)) {
							t.Fatal("wrong reference")
						}
					}
				case "lists":
					x, e := Lists(f.Runs, f.Work, ListsRequest{A: id("A"), B: id("reselect"), By: "product"})
					t04.Must(t, e)
					table = x
					evidence = x.Evidence
					if bad {
						raw := t04.JSON(t, x)
						if x.Status != Invalid || !bytes.Contains(raw, []byte(`"status":"invalid"`)) || bytes.Contains(raw, []byte(`"a_list"`)) || bytes.Contains(raw, []byte(`"estimates"`)) {
							t.Fatal("invalid lists published")
						}
					}
				case "engines":
					x, e := Engines(f.Runs, f.Work, EnginesRequest{A: id("A"), B: id("python-A")})
					t04.Must(t, e)
					table = x
					evidence = x.Evidence
					if bad && (x.Status != "invalid" || len(x.Checks)+len(x.Results) != 0 || x.FirstDivergence != "") {
						t.Fatal(x.Status)
					}
				}
				raw := verified(t, f.Runs, f.Work, table)
				if !bad {
					for _, v := range evidence {
						if v.Status != OK {
							t.Fatal(v)
						}
					}
					continue
				}
				v := evidence[1]
				if evidence[0].Status != OK || v.Status != Invalid || v.Audit == nil || v.ModelSHA256 == "" || v.AuditSHA256 == "" || len(v.Fields) == 0 || v.Audit.Checks[3].Items[0].Reason != "duplicate" {
					t.Fatal(v)
				}
				for before, path := range map[string]string{`"reason":"duplicate"`: "evidence[1].audit.checks[3].items[0].reason", `"status":"invalid"`: "evidence[1].status"} {
					diff, e := Verify(f.Runs, f.Work, bytes.Replace(raw, []byte(before), bytes.Replace([]byte(before), []byte(`":"`), []byte(`":"bad`), 1), 1))
					t04.Must(t, e)
					if !strings.Contains(strings.Join(diff, ","), path) {
						t.Fatal(diff, path)
					}
				}
			}
		})
	}
}

func pairwise(t *testing.T, f *t04.Suite) {
	for _, c := range []struct {
		name, shift string
		strict      bool
	}{{"wide", "0.75e-9", false}, {"near", "0.4e-9", false}, {"strict", "0.5e-9", true}} {
		var ids []string
		for _, name := range []string{"A", "hc1", "iid"} {
			ids = append(ids, f.Add(t, c.name+name, name, func(t *testing.T, s t04.Source) {
				s.Script(t, `    b, se, df, critical = float(b), float(se), int(df), float(critical)`, `    b, se, df, critical = float(b), float(se), int(df), float(critical)
    b += {"hc1":1, "iid":-1, "cluster_app":0}[args.vcov]*`+c.shift)
				if c.strict && name == "hc1" {
					s.M.Tolerance.EstimateAbs = "1e-10"
				}
			}))
		}
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.strict {
				for _, order := range [][]string{ids[:2], {ids[1], ids[0]}} {
					q := InferenceRequest{Runs: order}
					_, e := Inference(f.Runs, f.Work, q)
					rejected(t, e, "not_inference_only", ids[0], ids[1], "inference.estimate")
					q.Tolerance = &Tolerance{"7e-10", "1e-9"}
					_, e = Inference(f.Runs, f.Work, q)
					rejected(t, e, "precondition", "tolerance.estimate_abs")
				}
				return
			}
			for _, p := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
				q := InferenceRequest{Runs: []string{ids[p[0]], ids[p[1]], ids[p[2]]}}
				x, e := Inference(f.Runs, f.Work, q)
				if c.name == "wide" {
					rejected(t, e, "not_inference_only", ids[1], ids[2], "inference.estimate")
				} else {
					t04.Must(t, e)
					if len(x.Rows) != 3 {
						t.Fatal(x.Rows)
					}
				}
			}
		})
		if c.name == "near" {
			t.Run("duplicate", func(t *testing.T) {
				t.Parallel()
				_, e := Inference(f.Runs, f.Work, InferenceRequest{Runs: []string{ids[0], ids[1], ids[1]}})
				rejected(t, e, "not_inference_only", ids[1], "--vcov")
				if strings.Count(e.Error(), ids[1]) != 2 {
					t.Fatal(e)
				}
			})
		}
	}
}

func sampleExplanation(t *testing.T, f *t04.Suite) {
	q := loadSet(t, f, "prior", "variants/with-prior/", nil)
	x := seq(t, f, q)
	if x.Mixed != "" || x.Alternative == nil {
		t.Fatal("unexpected order restriction", x.Mixed)
	}
	for _, s := range []Step{x.Steps[0], x.Alternative.Steps[1]} {
		if len(s.Exits.Items) != 0 || strings.Contains(s.Mixed, "固定效應") || !strings.Contains(s.Mixed, "退出 0") {
			t.Errorf("%s%s exits=%d %s", s.From, s.To, len(s.Exits.Items), s.Mixed)
		}
	}
	a := seq(t, f, SequenceRequest{OriginalOld: f.IDs["A"], CommonOld: f.IDs["B"], CommonNew: f.IDs["C"]})
	if a.Mixed != onlyOrder {
		t.Fatal(a.Mixed)
	}
	s := a.Steps[0]
	if !strings.Contains(s.Mixed, "固定效應") || !strings.Contains(s.Mixed, "month 退出 1 組") || len(s.Exits.Items) != 13 {
		t.Fatal(s.Mixed)
	}
}

func jointFields(t *testing.T, f *t04.Suite) {
	const prior = "variants/with-prior/"
	for _, tc := range []struct{ name, code, path string }{
		{"R11-forward", jointShift("-9e-10", "9e-10", "1.8e-9", "[1.8e-9,1.8e-9]"), "both"},
		{"R11-reverse", jointShift("9e-10", "-9e-10", "-1.8e-9", "[-1.8e-9,-1.8e-9]"), "both"},
		{"R11-delta", jointShift("-9e-10", "9e-10", "1.8e-9", "[0,1.8e-9]"), "joint.delta"},
		{"R11-ci", jointShift("0", "5e-10", "5e-10", "[5e-10,5e-10]"), "joint.ci"},
		{"R11-boundary", jointShift("-5e-10", "5e-10", "1e-9", "[0,1e-9]"), "boundary"},
		{"zero", "pass", ""}, {"missing", `del j["delta"]`, "joint.delta"}, {"null", `j["delta"]=None`, "joint.delta"}, {"cluster", `j["method"]["cluster"]="month"`, "joint.method.cluster"},
		{"string", `j["delta"]="0"`, "joint.delta"}, {"estimate", `j["cells"][0]["estimate"]=None`, "joint.cells[0].estimate"}, {"se", `del j["cells"][1]["se"]`, "joint.cells[1].se"},
		{"I3-n0", `j["cells"][0]["n"]+=1`, "joint.cells[0].n"}, {"I3-n1", `j["cells"][1]["n"]+=1`, "joint.cells[1].n"}, {"I3-level", `j["level"]=0.9`, "joint.level"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			add := func(name string) string {
				return g.Add(t, name, prior+name[:1], func(t *testing.T, s t04.Source) {
					if name == "Ajoint" {
						p := s.M.Steps[0].Pipeline
						p[0] = append(p[0], "--joint", "sample")
					}
					s.Report(t, `left=right=""
    if args.joint:
        j=report["joint"]
        `+tc.code)
					if strings.HasPrefix(tc.name, "R11-") {
						s.Script(t, `allow_nan=False)`, `allow_nan=False).replace('"LEFT"',left).replace('"RIGHT"',right)`)
					}
				})
			}
			q := SequenceRequest{OriginalOld: add("A"), CommonOld: add("B"), CommonNew: add("C"), JointSample: add("Ajoint")}
			x := seq(t, &g, q)
			v := x.Steps[0].Interval
			verified(t, g.Runs, g.Work, x)
			if strings.HasPrefix(tc.name, "R11-") {
				if x.Steps[0].Delta != "0" {
					t.Fatal("reference delta", x.Steps[0].Delta)
				}
				switch tc.path {
				case "boundary":
					if v.Status != Estimated || len(v.CI) != 2 || t04.Float(t, v.CI[0]) != 0 || t04.Float(t, v.CI[1]) != 1e-9 {
						t.Fatal(v)
					}
				case "both":
					if v.Status != Inconsistent || !strings.Contains(strings.Join(v.Fields, ","), "joint.") {
						t.Fatal("expected inconsistent", v)
					}
				default:
					if v.Status != Inconsistent || len(v.Fields) != 1 || v.Fields[0] != tc.path {
						t.Fatalf("want only %s got %v", tc.path, v)
					}
				}
				return
			}
			if tc.path == "" {
				if v.Status != Estimated || x.Steps[0].Delta != "0" || len(v.CI) != 2 || t04.Float(t, v.CI[0]) != 0 || t04.Float(t, v.CI[1]) != 0 {
					t.Fatal(v)
				}
				m, e := estmodel.Open(g.Runs, q.JointSample)
				t04.Must(t, e)
				if !bytes.Equal(t04.JSON(t, m.Report.Joint.CI), t04.JSON(t, v.CI)) {
					t.Fatal("changed CI literals")
				}
				t.Log("zero interval", string(t04.JSON(t, v)))
			} else if v.Status != Inconsistent || !strings.Contains(strings.Join(v.Fields, ","), tc.path) {
				t.Fatalf("want inconsistent %s got %v", tc.path, v)
			}
		})
	}
}

func direction(t *testing.T, f *t04.Suite) {
	const prior = "variants/with-prior/"
	q := loadSet(t, f, "prior", prior, nil)
	if a := seq(t, f, q); len(a.Steps) != 2 || a.Alternative == nil {
		t.Fatal("control")
	}
	reversed := SequenceRequest{OriginalOld: q.OriginalNew, CommonOld: q.CommonNew, CommonNew: q.CommonOld}
	divergent := loadSet(t, f, "incomparable", prior, func(t *testing.T, s t04.Source) {
		s.Replace(t, "model.json", `"old": {
        "terms": [
          "x"`, `"old": {
        "terms": [
          "x","value2"`)
		s.Replace(t, "model.json", `"outcome": "y",
    "terms": [
      "x"`, `"outcome": "y",
    "terms": [
      "x","value2"`)
		s.Replace(t, "model.json", `"variables": {`, `"variables": {"value2":{"source":"panel","column":"y"},`)
		s.Script(t, `        frame.append(row)`, `        if "value2" in state["terms"]: row["value2"]=row["y"]
        frame.append(row)`)
	})
	divergent.OriginalNew = ""
	for name, bad := range map[string]SequenceRequest{"reverse": reversed, "incomparable": divergent} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, id := range []string{bad.OriginalOld, bad.CommonOld, bad.CommonNew} {
				r, e := audit.Run(f.Runs, id)
				t04.Must(t, e)
				if !r.OK() {
					t.Fatal(r.Checks)
				}
			}
			_, e := Sequence(f.Runs, f.Work, bad)
			rejected(t, e, "precondition", "expected.terms")
		})
	}
}
func workdir(t *testing.T, f *t04.Suite) {
	edit := func(_ *testing.T, s t04.Source) {
		p := s.M.Steps[0].Pipeline
		p[0] = append([]string{"/usr/bin/python3", "-c", `import os,runpy; os.chdir(".." if os.path.basename(os.getcwd())=="scripts" else "."); runpy.run_path("scripts/pipeline.py", run_name="__main__")`}, p[0][2:]...)
	}
	q := loadSet(t, f, "ctl", "", edit)
	if a := seq(t, f, q); len(a.Steps) != 2 {
		t.Fatal("control")
	}
	q.CommonOld = f.Add(t, "dir", "B", func(t *testing.T, s t04.Source) { edit(t, s); s.M.Steps[0].Workdir = "scripts" })
	r, e := audit.Run(f.Runs, q.CommonOld)
	t04.Must(t, e)
	if !r.OK() {
		t.Fatal(r.Checks)
	}
	_, e = Sequence(f.Runs, f.Work, q)
	rejected(t, e, "precondition", "steps[0].workdir")
}

// Decimal literals closer than one float64 ULP must survive both generation
// and Verify. The comparison limit applies to the report, not a rounded copy.
func literals(t *testing.T, f *t04.Suite) {
	edit := func(t *testing.T, s t04.Source) {
		s.Report(t, `from decimal import Decimal
    literal=str(Decimal(str(cell["estimate"])) + Decimal("1e-17" if args.vcov=="hc1" else "0e-17"))
    report["inference"]["estimate"]="LITERAL"`)
		s.Script(t, `allow_nan=False)`, `allow_nan=False).replace('"LITERAL"',literal)`)
	}
	a := f.Add(t, "a", "A", edit)
	b := f.Add(t, "b", "hc1", edit)
	q := InferenceRequest{Runs: []string{a, b}, Tolerance: &Tolerance{"1e-17", "1e-9"}}
	x, e := Inference(f.Runs, f.Work, q)
	t04.Must(t, e)
	raw := verified(t, f.Runs, f.Work, x)
	if !bytes.Contains(raw, []byte(`"estimate":0.68278330059144641`)) || !bytes.Contains(raw, []byte(`"estimate":0.68278330059144640`)) {
		t.Fatal("rounded estimate", x.Rows)
	}
	for _, limit := range []string{"0", "9.99999999999999999e-18"} {
		q.Tolerance.EstimateAbs = limit
		_, e = Inference(f.Runs, f.Work, q)
		rejected(t, e, "not_inference_only", a, b, "inference.estimate")
	}
	for _, limit := range []string{"1.00000000000000001e-9", "-1e-20", ""} {
		q.Tolerance.EstimateAbs = limit
		_, e = Inference(f.Runs, f.Work, q)
		rejected(t, e, "precondition", "tolerance.estimate_abs")
	}
}

func otherInput(t *testing.T, f *t04.Suite) {
	const file = "data/context.txt"
	add := func(name string, registered bool) string {
		return f.Add(t, name, name, func(t *testing.T, s t04.Source) {
			b := []byte("context\nsynthetic\n")
			t04.Write(t, s.Dir+"/"+file, b)
			v := baseline.Source{Path: file, Role: "input", SHA256: t04.SHA(b)}
			if registered {
				v.Rows = &baseline.Rows{Format: "csv"}
			}
			s.M.Files = append(s.M.Files, v)
			s.M.Reference.FileSHA256[file] = v.SHA256
		})
	}
	q := EnginesRequest{A: add("A", true), B: add("python-A", false)}
	x, e := Engines(f.Runs, f.Work, q)
	t04.Must(t, e)
	l := x.Checks[0].A.(map[string]rawInput)[file]
	r := x.Checks[0].B.(map[string]rawInput)[file]
	if l.Rows == nil || *l.Rows != 1 || r.Rows != nil || r.Reason != "not_registered" || x.Status != "agree" || x.Checks[0].Status != "same" {
		t.Fatal(x.Status, l, r)
	}
	verified(t, f.Runs, f.Work, x)
}
