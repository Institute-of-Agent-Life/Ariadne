package specdiff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func weights(t *testing.T, f *t04.Suite) {
	for _, tc := range []struct{ name, value, path string }{
		{"null", "null", ""}, {"complete", `"w"`, ""}, {"missing", `"w"`, "missing_column"},
		{"undeclared", `"w"`, "base.weights"}, {"wrong", `"w"`, "value_mismatch"},
		{"empty", `""`, "base.weights"}, {"object", `{"column":"w"}`, "base.weights"}, {"array", `["w"]`, "base.weights"},
		{"report", "null", "report.weights"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			var ids []string
			for _, name := range []string{"A", "hc1"} {
				ids = append(ids, g.Add(t, name, name, func(t *testing.T, s t04.Source) {
					s.Replace(t, "model.json", `"weights": null`, `"weights": `+tc.value)
					if tc.name != "undeclared" {
						s.Replace(t, "model.json", `"variables": {`, `"variables": {"w":{"source":"panel","column":"y"},`)
					}
					s.Script(t, `weights=None,`, `weights=state["weights"],`)
					if tc.name != "missing" {
						s.Script(t, `        frame.append(row)`, `        if state["weights"]=="w":
            row["w"]=r["y"]
        frame.append(row)`)
					}
					if tc.name == "wrong" {
						s.Script(t, `row["w"]=r["y"]`, `row["w"]="999" if key=="a01-2025-01" else r["y"]`)
					}
					if tc.name == "report" {
						s.Report(t, `report["weights"]=["w"]`)
					}
				}))
			}
			x, e := Inference(g.Runs, g.Work, InferenceRequest{Runs: ids})
			t04.Must(t, e)
			verified(t, g.Runs, g.Work, x)
			for i, id := range ids {
				r, e := audit.Run(g.Runs, id)
				row := x.Rows[i]
				switch tc.path {
				case "":
					t04.Must(t, e)
					if !r.OK() || row.Status != OK || row.Statistics == nil {
						t.Fatal(row.Status, r.Checks[3])
					}
					continue
				case "missing_column", "value_mismatch":
					t04.Must(t, e)
					items := r.Checks[3].Items
					if len(items) != 1 || items[0].Variable != "w" || items[0].Reason != tc.path || tc.name == "wrong" && (items[0].Key != "a01-2025-01" || items[0].Actual != "999" || items[0].Expected == "") {
						t.Fatalf("want %s w, got %v", tc.path, items)
					}
				default:
					rejected(t, e, "model_mismatch", tc.path)
					if !slices.Contains(x.Evidence[i].Fields, tc.path) || tc.path == "base.weights" && x.Evidence[i].AuditSHA256 != "" {
						t.Fatal(x.Evidence[i].Fields)
					}
				}
				if row.Status != Invalid || row.Statistics != nil || row.WidthChange != nil {
					t.Fatal(row)
				}
			}
		})
	}
	for _, name := range []string{"joint", "joint-absent", "joint-control"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			id := g.Add(t, name, "joint-sample", func(t *testing.T, s t04.Source) {
				if name == "joint-absent" {
					s.Report(t, `del report["joint"]["cells"][1]["settings"]["weights"]`)
				}
				if name == "joint" {
					s.Report(t, `report["joint"]["cells"][1]["settings"]["weights"]="unknown"`)
				}
			})
			_, e := estmodel.Open(g.Runs, id)
			if name != "joint-control" {
				rejected(t, e, "model_mismatch", "report.joint.cells[1].settings.weights")
			} else {
				t04.Must(t, e)
			}
		})
	}
}

// Offset only the two reported joint cells. Keep the independent fits and
// the P01 extraction untouched, even on machines with different last digits.
func jointShift(a, b, delta, ci string) string {
	return fmt.Sprintf(`from decimal import Decimal
        left=str(Decimal(str(j["cells"][0]["estimate"]))+Decimal("%s"))
        right=str(Decimal(str(j["cells"][1]["estimate"]))+Decimal("%s"))
        j["cells"][0]=dict(j["cells"][0],estimate="LEFT")
        j["cells"][1]["estimate"]="RIGHT"
        j.update(delta=%s,ci=%s)`, a, b, delta, ci)
}

func levels(t *testing.T, f *t04.Suite) {
	for _, tc := range []struct {
		name, literal string
		ok            bool
	}{
		{"common", "0.95", true}, {"trailing", "0.950", true}, {"decimal", "0.95000000000000001", false}, {"ninety", "0.90", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			var ids []string
			for _, name := range []string{"A", "hc1", "iid"} {
				ids = append(ids, g.Add(t, name, name, func(t *testing.T, s t04.Source) {
					s.Report(t, `if args.vcov=="hc1": report["inference"]["level"]="LEVEL"`)
					s.Script(t, `allow_nan=False)`, `allow_nan=False).replace('"LEVEL"','`+tc.literal+`')`)
					if tc.name == "ninety" {
						s.Replace(t, "scripts/estimate.R", "qt(.975, df)", `qt(if (commandArgs(trailingOnly=TRUE)[1]=="hc1") .95 else .975, df)`)
					}
				}))
			}
			m, e := estmodel.Open(g.Runs, ids[1])
			t04.Must(t, e)
			if string(m.Report.Inference.Level) != tc.literal {
				t.Fatal(m.Report.Inference.Level)
			}
			for _, p := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
				order := []string{ids[p[0]], ids[p[1]], ids[p[2]]}
				x, e := Inference(g.Runs, g.Work, InferenceRequest{Runs: order})
				if tc.ok {
					t04.Must(t, e)
					for _, r := range x.Rows {
						if r.Status != OK || r.WidthChange == nil {
							t.Fatal(r)
						}
					}
				} else {
					other := order[0]
					if other == ids[1] {
						other = order[1]
					}
					rejected(t, e, "not_inference_only", ids[1], other, "inference.level")
				}
			}
		})
	}
}

const onlyOrder = "只有一種比較順序可算，換樣本與換設定的交互作用無法分開"

func noRoute(t *testing.T, f *t04.Suite, x *SequenceTable, i int) {
	t.Helper()
	verified(t, f.Runs, f.Work, x)
	if x.Cells[i].Status != Invalid || x.Cells[i].Audit == nil || x.Cells[i].Reason != "audit_failed" || len(x.Cells[i].Fields) == 0 || len(x.Steps) != 0 || x.Total != nil || x.Alternative != nil || x.Order != "" || x.Mixed != "" {
		t.Fatalf("cell %s status=%s steps=%d order=%q mixed=%q", x.Cells[i].Cell, x.Cells[i].Status, len(x.Steps), x.Order, x.Mixed)
	}
	x.Mixed = onlyOrder
	diff, e := Verify(f.Runs, f.Work, t04.JSON(t, x))
	t04.Must(t, e)
	if !slices.Contains(diff, "$.mixed") {
		t.Fatal(diff)
	}
}

func invalidRoute(t *testing.T, f *t04.Suite) {
	for i, cond := range map[int]string{0: `args.sample=="original"`, 2: `args.spec=="new"`} {
		t.Run(string("ABC"[i]), func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			for _, name := range []string{"A", "B", "C"} {
				g.Add(t, name, name, func(t *testing.T, s t04.Source) {
					s.Script(t, `write_text(encode(frame))`, `write_text(encode(frame + (frame[:1] if `+cond+` else [])))`)
				})
			}
			x := seq(t, &g, SequenceRequest{OriginalOld: g.IDs["A"], CommonOld: g.IDs["B"], CommonNew: g.IDs["C"]})
			for j, c := range x.Cells[:3] {
				if j != i && c.Status != OK {
					t.Fatal(c.Fields)
				}
			}
			noRoute(t, &g, x, i)
		})
	}
}

func csvCounts(t *testing.T, f *t04.Suite) {
	// Keep the single- and multi-column probes in the same runs.
	for _, kind := range []string{"blank-lines", "unreadable", "repaired"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			files := []string{"a\n1\n\n2\n", "a,b\n1,x\n\n2,y\n"}
			if kind == "unreadable" {
				files = []string{"a,b\n1,x\n2,\"y\n"}
			}
			if kind == "repaired" {
				files = []string{"a,b\n1,x\n2,\"y\"\n"}
			}
			path := func(i int) string { return fmt.Sprintf("data/aux%d.csv", i) }
			for _, mode := range []string{"off", "on"} {
				if mode == "on" && kind != "blank-lines" {
					continue
				}
				for _, name := range []string{"A", "B", "C", "hc1", "python-A"} {
					g.Add(t, mode+name, name, func(t *testing.T, s t04.Source) {
						for i, csv := range files {
							file := path(i)
							b := []byte(csv)
							t04.Write(t, s.Dir+"/"+file, b)
							v := baseline.Source{Path: file, Role: "input", SHA256: t04.SHA(b)}
							if mode == "on" {
								v.Rows = &baseline.Rows{Format: "csv"}
							}
							s.M.Files = append(s.M.Files, v)
							s.M.Reference.FileSHA256[file] = v.SHA256
						}
					})
				}
			}
			for _, pair := range [][2]string{{"off", "off"}, {"on", "off"}, {"on", "on"}} {
				a := g.IDs[pair[0]+"A"]
				if a == "" {
					continue
				}
				id := func(name string) string { return g.IDs[pair[1]+name] }
				t.Run(strings.Join(pair[:], "-"), func(t *testing.T) {
					t.Parallel()
					x, e := Engines(g.Runs, g.Work, EnginesRequest{A: a, B: id("python-A")})
					t04.Must(t, e)
					if x.Status != "agree" || x.Checks[0].Status != "same" {
						t.Fatal(x.Status)
					}
					for _, side := range []any{x.Checks[0].A, x.Checks[0].B} {
						for i := range files {
							info := side.(map[string]rawInput)[path(i)]
							if kind == "unreadable" {
								if info.Rows != nil || info.Reason != "unreadable_csv" {
									t.Fatal(info)
								}
							} else if info.Rows == nil || *info.Rows != 2 || info.Reason != "" {
								t.Fatalf("%s: want 2 rows, got %s", path(i), t04.JSON(t, info))
							}
						}
					}
					seqTable := seq(t, &g, SequenceRequest{OriginalOld: a, CommonOld: id("B"), CommonNew: id("C")})
					list, e := Lists(g.Runs, g.Work, ListsRequest{A: a, B: id("B"), By: "time"})
					t04.Must(t, e)
					inf, e := Inference(g.Runs, g.Work, InferenceRequest{Runs: []string{a, id("hc1")}})
					t04.Must(t, e)
					if len(seqTable.Steps) != 2 || list.Status != OK || inf.Rows[1].WidthChange == nil {
						t.Fatal("invalid comparison")
					}
					for _, table := range []any{x, seqTable, list, inf} {
						verified(t, g.Runs, g.Work, table)
					}
				})
			}
		})
	}
}

// Rebind only replay inputs on a known good table. An outdated request or
// run hash would turn a refusal into an ordinary field difference.
func rebind[Q any](t *testing.T, f *t04.Suite, h *Header[Q], q Q) {
	t.Helper()
	h.Request = q
	h.RequestSHA256 = digest(q)
	ids, _ := bindings(q)
	for i, id := range ids {
		v, e := estmodel.Archive(f.Runs, id)
		t04.Must(t, e)
		h.Evidence[i].Run = id
		h.Evidence[i].RunSHA256 = v.RunSHA256()
		v.Close()
	}
}

func maskedSamples(t *testing.T, f *t04.Suite) {
	for _, mode := range []string{"fixed", "version", "both"} {
		for _, name := range []string{"A", "reselect", "A-hc1-reselect", "A-iid-reselect", "python-A-reselect", "python-A-hc1-reselect", "B-reselect", "C-reselect"} {
			f.Add(t, mode+name, name, func(t *testing.T, s t04.Source) {
				if mode == "both" {
					t04.Write(t, s.Dir+"/scripts/pipeline.py", t04.Read(t, t04.Root+"variants/wrong-product/scripts/pipeline.py"))
				}
				if mode != "fixed" {
					s.Report(t, `if args.products=="reselect" and (args.vcov=="hc1" or (args.vcov=="cluster_app" and args.engine=="r")):
        report["engine"]["version"]="incorrect"`)
				}
			})
		}
	}
	var keys []string
	for _, product := range []string{"a07", "a08"} {
		for m := 1; m <= 8; m++ {
			keys = append(keys, fmt.Sprintf("%s-2025-%02d", product, m))
		}
	}
	for _, tc := range []struct {
		kind, a, b string
		all        bool
	}{
		{"lists", "A", "reselect", false},
		{"inference-one", "A-iid-reselect", "reselect", false},
		{"inference-all", "A-hc1-reselect", "reselect", true},
		{"engines-one", "python-A-reselect", "reselect", false},
		{"engines-all", "python-A-hc1-reselect", "A-hc1-reselect", true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Parallel()
			var good any
			for _, mode := range []string{"fixed", "version", "both"} {
				a, b := f.IDs[mode+tc.a], f.IDs[mode+tc.b]
				var table any
				var evidence []Evidence
				var err error
				switch strings.Split(tc.kind, "-")[0] {
				case "lists":
					q := ListsRequest{A: a, B: b, By: "product"}
					x, e := Lists(f.Runs, f.Work, q)
					table, err = x, e
					if mode == "both" {
						rebind(t, f, &good.(*ListsTable).Header, q)
					} else if e == nil {
						evidence = x.Evidence
						if mode == "version" && (x.Status != Invalid || x.ListResults != nil) {
							t.Fatal("invalid lists exposed results")
						}
					}
				case "inference":
					q := InferenceRequest{Runs: []string{a, b}}
					x, e := Inference(f.Runs, f.Work, q)
					table, err = x, e
					if mode == "both" {
						rebind(t, f, &good.(*InferenceTable).Header, q)
					} else if e == nil {
						evidence = x.Evidence
						if mode == "version" {
							for i, row := range x.Rows {
								if row.WidthChange != nil || (i == 1 || tc.all) && (row.Statistics != nil || row.Reason != "model_mismatch") {
									t.Fatal(row)
								}
							}
						}
					}
				case "engines":
					q := EnginesRequest{A: a, B: b}
					x, e := Engines(f.Runs, f.Work, q)
					table, err = x, e
					if mode == "both" {
						rebind(t, f, &good.(*EnginesTable).Header, q)
					} else if e == nil {
						evidence = x.Evidence
						if mode == "version" && (x.Status != "invalid" || len(x.Results)+len(x.Checks) != 0 || x.FirstDivergence != "") {
							t.Fatal("invalid engines exposed results")
						}
					}
				}
				if mode == "both" {
					diff, replayErr := Verify(f.Runs, f.Work, t04.JSON(t, good))
					if err == nil || replayErr == nil {
						t.Fatalf("want sample_mismatch generation=%v Verify=%v differences=%d", err, replayErr, len(diff))
					}
					for _, e := range []error{err, replayErr} {
						rejected(t, e, "sample_mismatch", keys...)
					}
					continue
				}
				t04.Must(t, err)
				verified(t, f.Runs, f.Work, table)
				if mode == "fixed" {
					good = table
				}
				for i, v := range evidence {
					if mode == "version" && (i == 1 || tc.all) {
						if v.Status != Invalid || !slices.Equal(v.Fields, []string{"report.engine.version"}) {
							t.Fatal(v.Fields)
						}
					} else if v.Status != OK {
						t.Fatal(v.Fields)
					}
				}
			}
		})
	}
	t.Run("sequence", func(t *testing.T) {
		t.Parallel()
		for _, mode := range []string{"fixed", "version", "both"} {
			q := SequenceRequest{OriginalOld: f.IDs[mode+"reselect"], CommonOld: f.IDs[mode+"B-reselect"], CommonNew: f.IDs[mode+"C-reselect"]}
			x := seq(t, f, q)
			verified(t, f.Runs, f.Work, x)
			a := x.Cells[0]
			if mode == "fixed" {
				if a.Status != OK || len(x.Steps) != 2 {
					t.Fatal(a.Fields)
				}
				continue
			}
			if a.Status != Invalid || a.Reason != "model_mismatch" || !slices.Contains(a.Fields, "report.engine.version") || len(x.Steps) > 0 || x.Total != nil {
				t.Fatal(a.Fields)
			}
			if mode == "both" {
				if a.Audit == nil || len(a.Audit.Checks[2].Items) != len(keys) {
					t.Fatalf("missing list details: %v", a.Fields)
				}
				for _, k := range keys {
					if !slices.Contains(a.Fields, "checks.list.sample_mismatch."+k) {
						t.Fatal(k, a.Fields)
					}
				}
			} else if len(a.Fields) != 1 {
				t.Fatal(a.Fields)
			}
		}
	})
}

// Keep the wire literals independent of the Go types used for display.
type sequenceNumbers struct {
	Total json.RawMessage `json:"total"`
	Steps []struct {
		Delta    json.RawMessage `json:"delta"`
		Interval Interval        `json:"interval"`
	} `json:"steps"`
}

func rational(t *testing.T, literal string) *big.Rat {
	t.Helper()
	x, ok := new(big.Rat).SetString(literal)
	if !ok {
		t.Fatalf("not a number: %q", literal)
	}
	return x
}

func exactSequence(t *testing.T, f *t04.Suite) {
	t.Run("total", func(t *testing.T) {
		t.Parallel()
		q := SequenceRequest{OriginalOld: f.IDs["A"], CommonOld: f.IDs["B"], CommonNew: f.IDs["C"]}
		raw := verified(t, f.Runs, f.Work, seq(t, f, q))
		var wire sequenceNumbers
		t04.Must(t, json.Unmarshal(raw, &wire))
		estimate := func(id string) *big.Rat {
			m, e := estmodel.Open(f.Runs, id)
			t04.Must(t, e)
			return rational(t, m.Report.Inference.Estimate.String())
		}
		want := new(big.Rat).Sub(estimate(q.CommonNew), estimate(q.OriginalOld))
		places, exact := want.FloatPrec()
		if !exact || len(wire.Steps) != 2 {
			t.Fatal("incomplete reference")
		}
		literal := want.FloatString(places)
		sum := new(big.Rat).Add(rational(t, string(wire.Steps[0].Delta)), rational(t, string(wire.Steps[1].Delta)))
		t.Logf("total=%s want=%s steps=%s + %s", wire.Total, literal, wire.Steps[0].Delta, wire.Steps[1].Delta)
		if string(wire.Total) != literal || sum.Cmp(want) != 0 {
			t.Fatalf("total got %s want %s, step sum %s", wire.Total, literal, sum)
		}
	})
	for _, tc := range []struct{ name, offset string }{
		{"positive", "0.00000000000000001"}, {"negative", "-0.00000000000000001"}, {"zero", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			for _, name := range []string{"A", "B", "C", "Ajoint"} {
				g.Add(t, name, "variants/with-prior/"+name[:1], func(t *testing.T, s t04.Source) {
					p := s.M.Steps[0].Pipeline
					p[0][9] = "python"
					if name == "Ajoint" {
						p[0] = append(p[0], "--joint", "sample")
					}
					// B and the second joint cell get the same unrounded JSON number.
					s.Report(t, `from decimal import Decimal
    offset="`+tc.offset+`"
    shifted=str(Decimal(str(cell["estimate"]))+Decimal(offset))
    if args.sample=="common_lag" and args.spec=="old":
        report["inference"]["estimate"]="SHIFTED"
    if args.joint:
        j=report["joint"]
        j["cells"][1]["estimate"]="SHIFTED"
        j.update(delta="OFFSET",ci=["OFFSET","OFFSET"])`)
					s.Script(t, `allow_nan=False)`, `allow_nan=False).replace('"SHIFTED"',shifted).replace('"OFFSET"',offset)`)
				})
			}
			q := SequenceRequest{OriginalOld: g.IDs["A"], CommonOld: g.IDs["B"], CommonNew: g.IDs["C"], JointSample: g.IDs["Ajoint"]}
			x := seq(t, &g, q)
			raw := verified(t, g.Runs, g.Work, x)
			var wire sequenceNumbers
			t04.Must(t, json.Unmarshal(raw, &wire))
			if len(wire.Steps) != 2 {
				t.Fatal("missing steps")
			}
			v := wire.Steps[0]
			a, b := x.Cells[0].Estimate, x.Cells[1].Estimate
			exact := new(big.Rat).Sub(rational(t, b.String()), rational(t, a.String()))
			if exact.Cmp(rational(t, tc.offset)) != 0 || v.Interval.Status != Estimated || len(v.Interval.CI) != 2 {
				t.Fatalf("bad fixture %s %s %v", a, b, v.Interval)
			}
			legacy := t04.JSON(t, t04.Float(t, b)-t04.Float(t, a))
			t.Logf("A=%s B=%s delta=%s want=%s CI=%v legacy=%s", a, b, v.Delta, tc.offset, v.Interval.CI, legacy)
			if string(v.Delta) != tc.offset || rational(t, v.Interval.CI[0].String()).Cmp(exact) > 0 || rational(t, v.Interval.CI[1].String()).Cmp(exact) < 0 {
				t.Errorf("delta=%s want %s within %v", v.Delta, tc.offset, v.Interval.CI)
			}
			check := func(value string, want ...string) {
				t.Helper()
				changed := bytes.Replace(raw, []byte(`"delta":`+string(v.Delta)), []byte(`"delta":`+value), 1)
				diff, e := Verify(g.Runs, g.Work, changed)
				t04.Must(t, e)
				if !slices.Equal(diff, want) {
					t.Errorf("Verify(delta=%s) got %v want %v", value, diff, want)
				}
			}
			if tc.offset == "0" {
				check(string(legacy))
				check("1e-17", "$.steps[0].delta")
			} else {
				check(string(legacy), "$.steps[0].delta")
			}
		})
	}
}

func missingD(t *testing.T, f *t04.Suite) {
	for i, cond := range map[int]string{0: `args.sample=="original"`, 2: `args.spec=="new"`} {
		t.Run(string("ABC"[i]), func(t *testing.T) {
			t.Parallel()
			g := *f
			g.Runs = t.TempDir()
			g.IDs = map[string]string{}
			for _, name := range []string{"A", "B", "C"} {
				g.Add(t, name, name, func(t *testing.T, s t04.Source) {
					s.Report(t, `if `+cond+`: report["engine"]["version"]="incorrect"`)
				})
			}
			q := SequenceRequest{OriginalOld: g.IDs["A"], CommonOld: g.IDs["B"], CommonNew: g.IDs["C"]}
			x := seq(t, &g, q)
			verified(t, g.Runs, g.Work, x)
			for j, c := range x.Cells[:3] {
				if j != i {
					if c.Status != OK {
						t.Fatal(c.Cell, c.Fields)
					}
				} else if c.Status != Invalid || c.Reason != "model_mismatch" || !slices.Equal(c.Fields, []string{"report.engine.version"}) || c.Audit == nil || !c.Audit.OK() {
					t.Fatal("expected only report.engine.version", c.Fields)
				}
			}
			if d := x.Cells[3]; d.Status != Invalid || d.Reason != "precondition" {
				t.Fatalf("D got %s/%s want invalid/precondition", d.Status, d.Reason)
			}
		})
	}
}
