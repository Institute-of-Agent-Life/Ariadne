package baseline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictJSON(t *testing.T) {
	for name, change := range map[string]func(string) string{
		"broken":            func(s string) string { return s[:len(s)-2] },
		"extra":             func(s string) string { return s + " true" },
		"unknown_field":     func(s string) string { return strings.Replace(s, "\"term\":", "\"extra\":0,\"term\":", 1) },
		"wrong_case":        func(s string) string { return strings.Replace(s, "\"term\":", "\"TERM\":", 1) },
		"duplicate":         func(s string) string { return strings.Replace(s, "\"term\":", "\"term\":\"x\",\"term\":", 1) },
		"utf8":              func(s string) string { return strings.Replace(s, "群", "\xff", 1) },
		"invalid_surrogate": func(s string) string { return strings.Replace(s, "群", "\\ud800", 1) },
		"separator":         func(s string) string { return strings.Replace(s, "群", "\u2028", 1) },
		"escaped_separator": func(s string) string { return strings.Replace(s, "群", "\\u2029", 1) },
		"fraction":          func(s string) string { return strings.Replace(s, "\"field\":4", "\"field\":4.1", 1) },
		"null_field":        func(s string) string { return strings.Replace(s, "\"term\":\"坡度\"", "\"term\":null", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.save()
			write(t, f.manifest, change(read(t, f.manifest)))
			r := f.check("refused", "invalid_manifest")
			if name == "unknown_field" && !strings.Contains(r.Refusal.Reason, "target.extra") {
				t.Fatal(r.Refusal)
			}
		})
	}
}

func TestMissingManifestFields(t *testing.T) {
	for _, field := range []string{
		"study", "synthetic", "target.term", "spec.model", "files[0].role", "env_probes[0].argv",
		"steps[0].outputs", "extract.block.start", "extract.block.end", "extract.block.require",
		"extract.n.line", "extract.fit[0].line", "extract.estimate.term_field", "tolerance",
		"tolerance.se_abs", "reference.kind", "reference.commands", "reference.env",
	} {
		t.Run(field, func(t *testing.T) {
			f := setup(t)
			marker := filepath.Join(f.external, "started")
			f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", "touch \"$1\"", "sh", marker}
			f.save()
			var obj map[string]any
			must(t, json.Unmarshal([]byte(read(t, f.manifest)), &obj))
			parent := obj
			parts := strings.Split(field, ".")
			for _, part := range parts[:len(parts)-1] {
				if key, indexed := strings.CutSuffix(part, "[0]"); indexed {
					parent = parent[key].([]any)[0].(map[string]any)
				} else {
					parent = parent[key].(map[string]any)
				}
			}
			delete(parent, parts[len(parts)-1])
			b, err := json.Marshal(obj)
			must(t, err)
			write(t, f.manifest, string(b))
			if got, err := Digest(f.manifest); got != "" || err == nil || !strings.Contains(err.Error(), "$."+field) {
				t.Errorf("digest accepted missing %s or omitted its path: %q %v", field, got, err)
			}
			r := f.check("refused", "invalid_manifest")
			if !strings.Contains(r.Refusal.Reason, "$."+field) {
				t.Fatal(r.Refusal)
			}
			absent(t, marker)
		})
	}
}

func TestOptionalManifestFields(t *testing.T) {
	f := setup(t)
	f.m.Steps[0].Outputs = []string{result}
	f.body("echo value > out/r.txt")
	f.save()
	var obj map[string]any
	must(t, json.Unmarshal([]byte(read(t, f.manifest)), &obj))
	delete(obj, "confirmation")
	delete(obj["steps"].([]any)[0].(map[string]any), "stdout")
	delete(obj["extract"].(map[string]any), "fit")
	delete(obj["extract"].(map[string]any), "sample")
	delete(obj["reference"].(map[string]any), "image")
	b, err := json.Marshal(obj)
	must(t, err)
	write(t, f.manifest, string(b))
	_, err = Digest(f.manifest)
	must(t, err)
	f.check("succeeded", "")
}

func TestToleranceKind(t *testing.T) {
	t.Run("transcribed_object", func(t *testing.T) {
		f := setup(t)
		tol := f.m.Tolerance
		f.photo()
		f.m.Tolerance = tol
		f.refuse("invalid_manifest")
		if _, err := Digest(f.manifest); err == nil {
			t.Fatal("digest accepted tolerance object")
		}
	})
	t.Run("output_null", func(t *testing.T) {
		f := setup(t)
		f.m.Tolerance = nil
		f.refuse("invalid_manifest")
		if _, err := Digest(f.manifest); err == nil {
			t.Fatal("digest accepted null tolerance")
		}
	})
}

func TestInvalidManifest(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"DS_Store":    func(f *fixture) { f.m.Files[1].Path = ".DS_Store" },
		"absolute":    func(f *fixture) { f.m.Files[1].Path = "/data" },
		"dotdot":      func(f *fixture) { f.m.Files[1].Path = "sub/../d" },
		"backslash":   func(f *fixture) { f.m.Files[1].Path = "a\\b" },
		"appledouble": func(f *fixture) { f.m.Files[1].Path = "t/._bad/k" },
		"symlink_escape": func(f *fixture) {
			must(f.t, os.Symlink(f.external, f.src("escape")))
			f.m.Files[1].Path = "escape/missing"
		},
		"absolute_argument": func(f *fixture) { f.m.Steps[0].Pipeline[0] = append(f.m.Steps[0].Pipeline[0], "/x") },
		"bare_parent":       func(f *fixture) { f.m.Steps[0].Pipeline[0] = append(f.m.Steps[0].Pipeline[0], "..") },
		"option_parent":     func(f *fixture) { f.m.Steps[0].Pipeline[0] = append(f.m.Steps[0].Pipeline[0], "--input=..") },
		"option_root": func(f *fixture) {
			f.m.Steps[0].Pipeline[0] = append(f.m.Steps[0].Pipeline[0], "--input=../outside.csv")
		},
		"option_nested": func(f *fixture) {
			f.m.Steps[0].Workdir = "bin"
			f.m.Steps[0].Pipeline[0] = []string{"sh", "--input=../../outside.csv"}
		},
		"nested":              func(f *fixture) { f.m.Steps[0].Workdir = "bin"; f.m.Steps[0].Pipeline[0] = []string{"sh", "../../x.R"} },
		"adapter_first":       func(f *fixture) { f.adapter("true"); s := f.m.Steps; s[0], s[1] = s[1], s[0] },
		"two_originals":       func(f *fixture) { f.adapter("true"); f.m.Steps[1].Role = "original" },
		"no_original":         func(f *fixture) { f.m.Steps = nil },
		"adapter_sample":      func(f *fixture) { f.adapter("true"); f.m.Extract.Sample = &Sample{"later/log", []string{"key"}} },
		"empty_keys":          func(f *fixture) { f.m.Extract.Sample = &Sample{result, []string{}} },
		"blank_key":           func(f *fixture) { f.m.Extract.Sample = &Sample{result, []string{""}} },
		"duplicate_keys":      func(f *fixture) { f.m.Extract.Sample = &Sample{result, []string{"k", "k"}} },
		"blank_by":            func(f *fixture) { f.m.Confirmation = &Confirmation{" \t", sum("x")} },
		"field_zero":          func(f *fixture) { f.m.Extract.N.Field = 0 },
		"field_negative":      func(f *fixture) { f.m.Extract.Estimate.TermField = -1 },
		"equal_fields":        func(f *fixture) { f.m.Extract.Estimate.SEField = f.m.Extract.Estimate.EstimateField },
		"occurrence":          func(f *fixture) { f.m.Extract.Block.StartOccurrence = 0 },
		"regex":               func(f *fixture) { f.m.Extract.Block.Require = []string{"["} },
		"negative_tolerance":  func(f *fixture) { f.m.Tolerance.BlockAbs = "-.7" },
		"nondecimal":          func(f *fixture) { f.m.Extract.Fit[0].ToleranceAbs = "NaN" },
		"unknown_mapping":     func(f *fixture) { f.m.Reference.Env["other"] = "abc" },
		"transcribed_value":   func(f *fixture) { f.photo(); f.m.Reference.Values.Estimate = "Inf" },
		"transcribed_mapping": func(f *fixture) { f.photo(); f.m.Reference.Env = map[string]string{"tool": "ok"} },
		"transcribed_extract": func(f *fixture) { x := f.m.Extract; f.photo(); f.m.Extract = x },
	} {
		t.Run(name, func(t *testing.T) { f := setup(t); change(f); f.refuse("invalid_manifest") })
	}
}

func TestConflict(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"slash_name":     func(f *fixture) { f.m.Steps[0].Name = "bad/name" },
		"case_name":      func(f *fixture) { f.adapter("true"); f.m.Steps[1].Name = "CORE" },
		"probe":          func(f *fixture) { f.m.EnvProbes = append(f.m.EnvProbes, f.m.EnvProbes[0]) },
		"fit":            func(f *fixture) { f.m.Extract.Fit = append(f.m.Extract.Fit, f.m.Extract.Fit[0]) },
		"ancestor":       func(f *fixture) { f.m.Steps[0].Outputs = []string{"out"} },
		"case_path":      func(f *fixture) { f.m.Steps[0].Outputs = []string{"OUT/R.txt"} },
		"stdout_script":  func(f *fixture) { f.m.Steps[0].Stdout = ptr(script) },
		"reference_file": func(f *fixture) { f.m.Reference.Files[result] = input },
	} {
		t.Run(name, func(t *testing.T) { f := setup(t); change(f); f.refuse("path_conflict") })
	}
}

func TestLegalRelativeArguments(t *testing.T) {
	f := setup(t)
	f.m.Steps[0].Workdir = "data"
	f.m.Steps[0].Pipeline[0] = []string{"/bin/sh", "../bin/calc.sh", "..", "--input=../data/in.csv"}
	f.body("echo \"$1 $2\"")
	f.m.Confirmation = &Confirmation{"someone", sum("stale")}
	r := f.run("succeeded")
	if read(t, f.file(r, "outputs/"+result)) != ".. --input=../data/in.csv\n" {
		t.Fatal("argument changed")
	}
}

func TestDigest(t *testing.T) {
	f := setup(t)
	f.photo()
	f.save()
	got, e := Digest(f.manifest)
	must(t, e)
	// Python json.dumps(sort_keys=True, separators=(',', ':'), ensure_ascii=False).
	if got != "c47d8545be5e2922d2e521d573db767d3656b2a42842a9e72af2b346f7f50f74" {
		t.Fatal(got)
	}
	absent(t, f.runs)
}

func TestDigestRawExtract(t *testing.T) {
	f := setup(t)
	f.m.Target.Label = "引號\"斜線\\\r\f\b\x01>😺"
	f.m.Extract.Block.File = "out/./r.txt"
	f.save()
	data := strings.Replace(read(t, f.manifest), ",\"sample\":null", "", 1)
	data = strings.Replace(data, "😺", "\\ud83d\\ude3a", 1)
	write(t, f.manifest, data)
	got, err := Digest(f.manifest)
	must(t, err)
	if got != "93c51531bd0c965d6e63bbd602f54e4547cb442abdff29655346aa1c4f0c72e4" || read(t, f.manifest) != data {
		t.Fatal(got)
	}
}
