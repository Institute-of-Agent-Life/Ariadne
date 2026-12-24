package estmodel

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestModels(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	f.Load(t, "A", "B", "variants/report-lies/C", "C", "variants/fe-smuggle/B", "bad-probe")
	report := func(code string) t04.Edit { return func(t *testing.T, s t04.Source) { s.Report(t, code) } }
	probe := func(code string) t04.Edit {
		return func(t *testing.T, s t04.Source) {
			p := s.M.EnvProbes[0].Argv
			s.Replace(t, "model.json", p[3], code)
			p[3] = code
		}
	}
	cases := []struct {
		name, field string
		edit        t04.Edit
	}{
		{"variants/report-lies/C", "formula.terms", nil}, {"variants/fe-smuggle/B", "fixed_effects", nil}, {"bad-probe", "env_probes.r_version.argv", nil},
		{"estimate", "inference.estimate", report(`report["inference"]["estimate"] += 0.01`)},
		{"se", "inference.se", report(`report["inference"]["se"] += 0.1`)},
		{"n", "report.n", report(`report["n"] -= 1`)},
		{"empty", "engine.version", report(`report["engine"]["version"] = ""`)},
		{"null-ci", "inference.ci", report(`report["inference"]["ci"][0] = None`)},
		{"weights", "report.weights", report(`report["weights"] = "count"`)},
		{"term", "report.term", report(`report["term"] = "other"`)},
		{"engine", "engine.name", report(`report["engine"]["name"] = "python"`)},
		{"sample", "report.sample", report(`report["sample"] = "common_lag"`)},
		{"products", "report.products", report(`report["products"] = "reselect"`)},
		{"cluster", "inference.cluster", report(`report["inference"]["cluster"] = None`)},
		{"vcov", "inference.se_type", report(`report["inference"]["se_type"] = "hc1"`)},
		{"program", "env_probes.r_version.argv", func(_ *testing.T, s t04.Source) {
			s.M.EnvProbes[0].Argv = []string{"/usr/bin/python3", "-c", "print('4.5.3')"}
		}},
		{"bad-value", "--sample", func(t *testing.T, s t04.Source) {
			s.Script(t, "choices=options,", "choices=None,")
			p := s.M.Steps[0].Pipeline[0]
			p[5] = "unknown"
			s.Script(t, "if value and flag", "if value in options and flag")
		}},
		{"ci", "inference.ci", report(`report["inference"]["ci"].reverse()`)},
		{"level", "inference.level", report(`report["inference"]["level"] = 1`)},
		{"missing-probe", "env_probes.r_version", func(_ *testing.T, s t04.Source) {
			s.M.EnvProbes = s.M.EnvProbes[1:]
			delete(s.M.Reference.Env, "r_version")
		}},
		{"failed-probe", "env_probes.r_version.exit", probe("quit(status=1)")},
		{"partial-version", "env_probes.r_version.stdout", probe("cat(substr(R.version.string,1,13))")},
		{"two-lines", "env_probes.r_version.stdout", probe("cat(R.version.string);cat(intToUtf8(10));cat(R.version.string)")},
		{"extra-version", "env_probes.r_version.stdout", probe("cat(R.version.string,1)")},
		{"other-engine", "engine.version", report(`report["engine"]["version"] = sys.version.split()[0]`)},
		{"flag", "--alien", func(t *testing.T, s t04.Source) {
			s.Script(t, "args = parser.parse_args()", `parser.add_argument("--alien")
    args = parser.parse_args()`)
			p := s.M.Steps[0].Pipeline
			p[0] = append(p[0], "--alien", "yes")
		}},
		{"duplicate", "--spec", func(_ *testing.T, s t04.Source) { p := s.M.Steps[0].Pipeline; p[0] = append(p[0], "--spec", "old") }},
		{"cleaning", "--restore-record", func(_ *testing.T, s t04.Source) {
			p := s.M.Steps[0].Pipeline
			p[0] = append(p[0], "--restore-record", "n0008")
		}},
		{"duplicate-key", "sample.duplicates", report(`(OUT/"sample.csv").open("a").write(frame[0]["unit"]+"\n")`)},
		{"key-count", "sample.n", func(t *testing.T, s t04.Source) {
			s.Script(t, `[dict(unit=r["unit"]) for r in frame]`, `[dict(unit=r["unit"]) for r in frame[1:]]`)
		}},
		{"two-spellings", "model.json", func(t *testing.T, s t04.Source) {
			const at = "\"cluster_app\": {\n        \"inference\": {"
			s.Replace(t, "model.json", at, at+`"SE_TYPE": "iid",`)
		}},
		{"smuggle", "flags.--spec.new.sample", func(t *testing.T, s t04.Source) {
			s.Replace(t, "model.json", `"new": {`, `"new": {"sample":"common_lag",`)
		}},
	}
	for _, tc := range cases {
		if tc.edit != nil {
			f.Add(t, tc.name, "A", tc.edit)
		}
	}
	for _, id := range []string{"A", "B", "C"} {
		m, e := Open(f.Runs, f.IDs[id])
		t04.Must(t, e)
		v, e := Archive(f.Runs, f.IDs[id])
		t04.Must(t, e)
		got, e := Expected(v)
		v.Close()
		t04.Must(t, e)
		if !reflect.DeepEqual(got, m.Expected) {
			t.Fatal(got, m.Expected)
		}
		want := f.Oracle.Cells["base-"+id]
		t04.Near(t, t04.Float(t, m.Report.Inference.Estimate), want.Estimate)
		t04.Near(t, t04.Float(t, m.Report.Inference.SE), want.SE["cluster_app"])
		if !slices.Equal(m.Keys, f.Oracle.Samples["base"][id].Keys) || m.Report.N != want.N {
			t.Fatal(id, "sample")
		}
	}
	t.Run("paths", func(t *testing.T) {
		t.Parallel()
		for _, path := range []string{"../A", filepath.Join(f.Runs, f.IDs["A"]), ".."} {
			if _, err := Open(f.Runs, path); err == nil || strings.Contains(err.Error(), f.Runs) {
				t.Fatal(err)
			}
		}
		root := t.TempDir()
		t04.Must(t, os.Symlink(f.Runs, filepath.Join(root, "linked")))
		if _, err := Open(filepath.Join(root, "linked"), f.IDs["A"]); err == nil || strings.Contains(err.Error(), root) {
			t.Fatal(err)
		}
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, e := Open(f.Runs, f.IDs[tc.name])
			var bad *Error
			if !errors.As(e, &bad) || bad.Code != "model_mismatch" || !strings.Contains(strings.Join(bad.Fields, ","), tc.field) {
				t.Fatalf("want model_mismatch %s got %v", tc.field, e)
			}
		})
	}
}
func TestExpected(t *testing.T) {
	t.Parallel()
	decl := Declaration{Base: Settings{Outcome: "price", Terms: []string{"cost"}, Sample: "all", Products: "p", Engine: "calc", Inference: Inference{SEType: "robust"}}, Flags: map[string]map[string]Patch{
		"--spec": {"extended": {"terms": []byte(`["cost","area","trend"]`)}},
		"--vcov": {"one": {"inference": []byte(`{"se_type":"iid","cluster":null}`)}}}}
	argv := []string{"calc", "--spec", "extended", "--vcov", "one"}
	got, _, _, e := derive(decl, []baseline.Step{{Pipeline: [][]string{argv}}}, branch.Levers{}, nil)
	t04.Must(t, e)
	if !slices.Equal(got.Terms, []string{"cost", "area", "trend"}) || got.Inference.SEType != "iid" {
		t.Fatal(got)
	}
	decl.Flags["--spec"]["extended"]["sample"] = []byte(`"all"`)
	if _, _, _, e = derive(decl, []baseline.Step{{Pipeline: [][]string{argv}}}, branch.Levers{}, nil); e == nil || !strings.Contains(e.Error(), "--spec.extended.sample") {
		t.Fatalf("spec changed sample: %v", e)
	}
}
