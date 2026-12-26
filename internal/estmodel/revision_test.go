package estmodel

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestRevisionModels(t *testing.T) {
	t.Parallel()
	base := t04.New(t)
	base.Load(t, "A")
	_, e := Open(base.Runs, base.IDs["A"])
	t04.Must(t, e)
	run := func(name string, edit t04.Edit, fields ...string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := *base
			f.Runs = t.TempDir()
			f.IDs = map[string]string{}
			id := f.Add(t, name, "A", edit)
			_, e := Open(f.Runs, id)
			if len(fields) == 0 {
				t04.Must(t, e)
				return
			}
			var bad *Error
			if !errors.As(e, &bad) || bad.Code != "model_mismatch" {
				t.Fatalf("want model_mismatch %v got %v", fields, e)
			}
			for _, s := range fields {
				if !slices.Contains(bad.Fields, s) {
					t.Fatalf("missing %s in %v", s, e)
				}
			}
		})
	}
	splitStages := func(p [][]string) {
		p[1] = p[0]
		p[0] = []string{"/usr/bin/python3", "-c", `import argparse
p=argparse.ArgumentParser()
p.add_argument('--restore-record',action='append')
p.add_argument('--spec')
p.add_argument('--local-option')
p.add_argument('--preview',nargs='?',const=True)
p.add_argument('--with-batch')
p.parse_args()`}
	}
	for _, c := range []struct {
		name  string
		args  []string
		field string
	}{
		{"hidden-clean", []string{"--restore-record", "n0008"}, "--restore-record"},
		{"hidden-duplicate", []string{"--spec", "old"}, "--spec"},
		{"separate", []string{"--restore-record", "n0008"}, "--restore-record"},
		{"equals", []string{"--restore-record=n0008"}, "--restore-record"},
		{"mixed", []string{"--restore-record", "n0008", "--restore-record=n0008"}, "--restore-record"},
		{"mixed-spec", []string{"--spec=old"}, "--spec"},
		{"legal", nil, ""},
		{"abbrev", []string{"--restore-rec", "n0008"}, "--restore-rec"},
		{"abbrev-equals", []string{"--restore-rec=n0008"}, "--restore-rec"},
		{"model-prefix", []string{"--spe=old"}, "--spe"},
		{"unrelated", []string{"--local-option", "yes"}, ""},
	} {
		var fields []string
		if c.field != "" {
			fields = []string{"steps[0].pipeline[0].argv." + c.field}
		}
		run("F2/"+c.name, func(t *testing.T, s t04.Source) {
			p := s.M.Steps[0].Pipeline
			if c.name != "mixed-spec" {
				s.Replace(t, "model.json", `"stage": 0`, `"stage": 1`)
				if !strings.HasPrefix(c.name, "hidden") {
					splitStages(p)
				}
			}
			p[0] = append(p[0], c.args...)
		}, fields...)
	}
	for _, tc := range []struct {
		name                     string
		args                     []string
		batch, preview, conflict string
	}{
		{"legal", nil, "--with-batch", "--preview", ""},
		{"unrelated", []string{"--local-option", "yes"}, "--with-batch", "--preview", ""},
		{"preview-prefix", []string{"--prev"}, "--with-batch", "--preview", ""},
		{"batch-prefix", []string{"--with-ba", "data/panel.csv"}, "--with-batch", "--preview", ""},
		{"batch-prefix-equals", []string{"--with-ba=data/panel.csv"}, "--with-batch", "--preview", ""},
		{"preview", []string{"--preview"}, "--with-batch", "--preview", ""},
		{"preview-equals", []string{"--preview=on"}, "--with-batch", "--preview", ""},
		{"batch", []string{"--with-batch", "data/panel.csv"}, "--with-batch", "--preview", ""},
		{"batch-equals", []string{"--with-batch=data/panel.csv"}, "--with-batch", "--preview", ""},
		{"batch-model", nil, "--spec", "--preview", "levers.batch.flag"},
		{"batch-lever", nil, "--restore-record", "--preview", "levers.batch.flag"},
		{"preview-model", nil, "--with-batch", "--spec", "levers.preview.append.--spec"},
		{"preview-lever", nil, "--with-batch", "--restore-record=n0008", "levers.preview.append.--restore-record"},
		{"preview-batch", nil, "--with-batch", "--with-batch=data/panel.csv", "levers.preview.append.--with-batch"},
	} {
		var fields []string
		if tc.conflict != "" {
			fields = []string{tc.conflict}
		} else if len(tc.args) != 0 && tc.name != "unrelated" {
			flag, _, _ := strings.Cut(tc.args[0], "=")
			fields = []string{"steps[0].pipeline[0].argv." + flag}
		}
		run("R13-F2/"+tc.name, func(t *testing.T, s t04.Source) {
			s.Replace(t, "model.json", `"stage": 0`, `"stage": 1`)
			s.Replace(t, "levers.json", `"levers": [`, `"batch":{"flag":"`+tc.batch+`","file":"data/panel.csv","units":["a01-2025-09"]},"levers": [`)
			s.Replace(t, "levers.json", "--preview", tc.preview)
			p := s.M.Steps[0].Pipeline
			splitStages(p)
			p[0] = append(p[0], tc.args...)
		}, fields...)
	}
	run("R11-F1/collision", func(t *testing.T, s t04.Source) {
		s.Replace(t, "levers.json", "--restore-record", "--spec")
	}, "levers.restore_record.flag")
	levers := func(edit func(map[string]any)) t04.Edit {
		return func(t *testing.T, s t04.Source) {
			var l map[string]any
			t04.Must(t, json.Unmarshal(t04.Read(t, s.Dir+"/levers.json"), &l))
			edit(l)
			t04.Write(t, s.Dir+"/levers.json", t04.JSON(t, l))
		}
	}
	// A lever of the model says what model.json does.
	lever := func(edit func(map[string]any)) t04.Edit {
		return levers(func(l map[string]any) {
			i := slices.IndexFunc(l["levers"].([]any), func(x any) bool { return x.(map[string]any)["id"] == "spec" })
			edit(l["levers"].([]any)[i].(map[string]any))
		})
	}
	run("model/no label", lever(func(x map[string]any) { delete(x, "label") }))
	run("model/value", lever(func(x map[string]any) { delete(x["values"].(map[string]any), "new") }), "levers.spec")
	run("model/word", lever(func(x map[string]any) { x["values"].(map[string]any)["new"] = map[string]any{"argv": "new"} }), "levers.spec")
	run("model/default", lever(func(x map[string]any) { x["default"] = "new" }), "levers.spec")
	run("model/flag of another", lever(func(x map[string]any) { x["flag"] = "--sample" }), "levers.spec")
	run("model/twice", func(t *testing.T, s t04.Source) {
		s.Replace(t, "levers.json", `"levers": [`, `"levers": [{"id":"again","kind":"model","flag":"--spec","values":{"old":{"argv":["old"]},"new":{"argv":["new"]}},"default":"old"},`)
	}, "levers.spec")
	run("model/one name for two", lever(func(x map[string]any) { x["id"] = "sample" }), "levers.sample")
	for name, at := range map[string]int{"before": 0, "after": 6} {
		run("model/name of the cleaning "+name, levers(func(l map[string]any) {
			l["levers"] = slices.Insert(l["levers"].([]any), at, any(map[string]any{"id": "spec", "kind": "set", "flag": "--other"}))
		}), "levers.spec")
	}
	// With one lever of the model, each flag of model.json has one, and what a preview or a
	// batch adds is none of them, not even cut off. The levers of a cleaning stay as they were.
	model := func(x any) bool { return x.(map[string]any)["kind"] == "model" }
	drop := func(l map[string]any, lose func(any) bool) {
		l["levers"] = slices.DeleteFunc(l["levers"].([]any), lose)
	}
	adds := func(l map[string]any, words ...string) { l["preview"].(map[string]any)["append"] = words }
	run("model/not covered", levers(func(l map[string]any) {
		drop(l, func(x any) bool { return x.(map[string]any)["id"] == "sample" })
	}), "levers.--sample")
	run("model/no such stage", levers(func(l map[string]any) {
		drop(l, func(x any) bool { return !model(x) })
		l["stage"] = 7
	}), "levers.stage")
	run("model/preview cut off", levers(func(l map[string]any) { adds(l, "--preview", "--spe", "new") }), "levers.preview.append.--spe")
	run("model/preview cut off, one word", levers(func(l map[string]any) { adds(l, "--preview", "--spe=new") }), "levers.preview.append.--spe")
	batch := func(flag string) t04.Edit {
		return levers(func(l map[string]any) {
			l["batch"] = map[string]any{"flag": flag, "file": "data/panel.csv", "units": []string{"a01-2025-09"}}
		})
	}
	run("model/batch cut off", batch("--sam"), "levers.batch.flag")
	run("model/batch, a value", batch("--spec=new"), "levers.batch.flag")
	run("model/batch cut off, a value", batch("--spe=new"), "levers.batch.flag")
	run("model/batch without a flag", batch(""), "levers.batch.flag")
	restore := func(l map[string]any, flag string) { l["levers"].([]any)[0].(map[string]any)["flag"] = flag }
	run("model/cleaning cut off", levers(func(l map[string]any) { restore(l, "--spe") }), "levers.restore_record.flag")
	run("model/cleaning cut off, joint", levers(func(l map[string]any) { restore(l, "--joi") }), "levers.restore_record.flag")
	run("cleaning/cut off", levers(func(l map[string]any) {
		drop(l, model)
		restore(l, "--spe")
	}))
	// Without levers of the model, a stage that nobody names is the first one.
	for name, edit := range map[string]func(map[string]any){
		"no stage":   func(l map[string]any) { delete(l, "stage") },
		"null stage": func(l map[string]any) { l["stage"] = nil },
	} {
		run("model/"+name, levers(edit), "levers.stage")
		run("cleaning/"+name, levers(func(l map[string]any) {
			drop(l, model)
			edit(l)
		}))
	}
	run("model/value without a name", lever(func(x map[string]any) {
		values := x["values"].(map[string]any)
		values[""] = values["new"]
		delete(values, "new")
	}), "levers.spec")
	run("cleaning/preview", levers(func(l map[string]any) {
		drop(l, model)
		adds(l, "--preview", "--spec=new")
	}), "levers.preview.append.--spec")
	run("cleaning/preview cut off", levers(func(l map[string]any) {
		drop(l, model)
		adds(l, "--preview", "--spe=new")
	}))
	run("model/other spelling", func(t *testing.T, s t04.Source) {
		s.Replace(t, "levers.json", `"default": "old"`, `"default": "old", "Default": "old"`)
	}, "levers.json")
	run("model/left out", func(t *testing.T, s t04.Source) {
		s.Script(t, `required=flag!="--joint"`, `required=False`)
		p := s.M.Steps[0].Pipeline
		i := slices.Index(p[0], "--spec")
		p[0] = slices.Delete(p[0], i, i+2)
	})
	run("R11-F2/override", func(t *testing.T, s t04.Source) {
		s.Replace(t, "model.json", `"new": {`, `"new": {"weights":["w"],`)
	}, "flags.--spec.new.weights")
	run("R11-F2/absent", func(t *testing.T, s t04.Source) {
		s.Replace(t, "model.json", `"weights": null,`, "")
	}, "base.weights")
	for _, extra := range []bool{false, true} {
		name := "control"
		var fields []string
		if extra {
			name = "substring"
			fields = []string{"env_probes.r_version.stdout"}
		}
		run("I1/"+name, func(t *testing.T, s t04.Source) {
			s.Replace(t, "model.json", "^R version", "R version")
			s.Replace(t, "model.json", `\\)$"`, `\\)"`)
			if extra {
				p := s.M.EnvProbes[0].Argv
				s.Replace(t, "model.json", p[3], "cat(R.version.string,1)")
				p[3] = "cat(R.version.string,1)"
			}
		}, fields...)
	}
	for _, field := range []string{"estimate", "se"} {
		for _, c := range []struct {
			name, tol, offset string
			bad               bool
		}{
			{"equal", "1e-9", "1e-9", false}, {"inside", "1e-9", "0.99999999e-9", false}, {"outside", "1e-9", "1.00000001e-9", true}, {"zero", "0", "1e-17", true}, {"exact", "0", "0", false},
		} {
			var fields []string
			if c.bad {
				fields = []string{"report.inference." + field}
			}
			run("F8/"+field+"/"+c.name, func(t *testing.T, s t04.Source) {
				s.M.Tolerance.EstimateAbs = c.tol
				s.M.Tolerance.SEAbs = c.tol
				s.Report(t, `from decimal import Decimal
    literal = str(Decimal(str(cell["`+field+`"]))+Decimal("`+c.offset+`"))
    report["inference"]["`+field+`"]="LITERAL"`)
				s.Script(t, `allow_nan=False)`, `allow_nan=False).replace('"LITERAL"',literal)`)
			}, fields...)
		}
	}
	const normal = `report["inference"]["df"]="normal"`
	run("normal", func(t *testing.T, s t04.Source) { s.Report(t, normal) })
	run("normal/version", func(t *testing.T, s t04.Source) { s.Report(t, normal+`;report["engine"]["version"]="0"`) }, "report.engine.version")
	run("normal/algorithm", func(t *testing.T, s t04.Source) { s.Report(t, normal+`;del report["engine"]["algorithm"]`) }, "report.engine.algorithm")
	run("normal/escaped", func(t *testing.T, s t04.Source) {
		s.Report(t, normal)
		s.Script(t, `allow_nan=False)`, `allow_nan=False).replace('"normal"','"n'+chr(92)+'u006frmal"')`)
	})
	for _, other := range []string{"12", "Normal", "normal ", "", "z"} {
		run("normal/"+strconv.Quote(other), func(t *testing.T, s t04.Source) { s.Report(t, `report["inference"]["df"]="`+other+`"`) }, "report.inference.df")
	}
	for _, field := range []string{"df", "groups", "estimate", "se", "level"} {
		for _, mode := range []string{"null", "missing", "string"} {
			code := `report["inference"]["` + field + `"]=None`
			if mode == "missing" {
				code = `del report["inference"]["` + field + `"]`
			}
			if mode == "string" {
				code = `report["inference"]["` + field + `"]="0"`
			}
			run("F5/"+field+"/"+mode, func(t *testing.T, s t04.Source) { s.Report(t, code) }, "report.inference."+field)
		}
	}
}

func TestFreedom(t *testing.T) {
	for _, text := range []string{`"normal"`, "12", "12.50", "1e3", "0"} {
		var s Statistics
		if err := json.Unmarshal([]byte(`{"df":`+text+`}`), &s); err != nil {
			t.Fatal(text, err)
		}
		b, err := json.Marshal(s.DF)
		if err != nil || string(b) != text {
			t.Fatal(text, string(b), err)
		}
	}
	var escaped Freedom
	if err := json.Unmarshal([]byte(`"n\u006frmal"`), &escaped); err != nil || escaped != Normal {
		t.Fatal(escaped, err)
	}
	for _, text := range []string{`"x"`, `"12"`, `""`, "null", "true", "{}", "[1]"} {
		var s Statistics
		if json.Unmarshal([]byte(`{"df":`+text+`}`), &s) == nil {
			t.Fatal(text)
		}
	}
}
