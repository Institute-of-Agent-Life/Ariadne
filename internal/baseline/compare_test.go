package baseline

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	table      = "Model A\ncount 3\nx 8 .4\nother 7\nfit .8\nEnd\n"
	roster     = "key\nA\nB\nC\n"
	members    = "out/people.csv"
	oldMembers = "old/people.csv"
)

func model(t *testing.T, actual, reference, people, prior string) *fixture {
	t.Helper()
	f := setup(t)
	f.m.Target.Term = "x"
	f.m.Extract = &Extract{
		Block:    Block{File: result, Start: "^Model ", StartOccurrence: 1, End: "^End$", Require: []string{"^Model "}},
		Estimate: Estimate{Occurrence: 1, TermField: 1, EstimateField: 2, SEField: 3},
		N:        Field{Line: "^count ", Occurrence: 1, Field: 2},
		Fit:      []Fit{{Name: "quality", Line: "^fit ", Occurrence: 1, Field: 2, ToleranceAbs: ".0002"}},
		Sample:   &Sample{File: members, KeyCols: []string{"key"}},
	}
	f.m.Tolerance = &Tolerance{EstimateAbs: ".000004", SEAbs: ".00002", BlockAbs: ".0002"}
	f.m.Steps[0].Outputs = []string{members}
	f.body(fmt.Sprintf("printf '%%s' '%s' > %s\nprintf '%%s' '%s'\n", people, members, actual))
	f.m.Reference.SampleFile = ptr(oldMembers)
	write(t, f.src(oldMembers), prior)
	write(t, f.src(old), reference)
	spec := *f.m.Spec
	f.m.Reference.Spec = &spec
	f.m.Reference.Commands = map[string]Command{"core": {Workdir: ".", Pipeline: [][]string{{"/bin/sh", script}}}}
	f.m.Reference.FileSHA256 = map[string]string{script: f.m.Files[0].SHA256, input: f.m.Files[1].SHA256}
	confirmTest(f)
	return f
}

func complete(t *testing.T) *fixture { return model(t, table, table, roster, roster) }

func confirmTest(f *fixture) {
	f.t.Helper()
	f.save()
	d, e := Digest(f.manifest)
	must(f.t, e)
	f.m.Confirmation = &Confirmation{By: "synthetic-reviewer", Digest: d}
}

func compareTest(t *testing.T, dir string) *Comparison {
	t.Helper()
	got, e := Compare(dir, io.Discard)
	must(t, e)
	var disk Comparison
	must(t, json.Unmarshal([]byte(read(t, filepath.Join(dir, "comparison.json"))), &disk))
	if got.Reproduced != disk.Reproduced || disk.Schema != "ariadne.comparison/v1" || len(disk.ResidualRisks) != 4 {
		t.Fatal(disk)
	}
	if !disk.Reproduced && len(disk.Gaps) == 0 {
		t.Fatal("missing reasons")
	}
	return &disk
}

func compareRun(f *fixture, status string) *Comparison {
	f.t.Helper()
	return compareTest(f.t, f.file(f.run(status), ""))
}

func TestReproductionFromArchive(t *testing.T) {
	f := complete(t)
	r := f.run("succeeded")
	dir := f.file(r, "")
	must(t, os.Rename(f.root, f.root+".gone"))
	c := compareTest(t, dir)
	if !c.Reproduced || c.Runs != "pass" || c.Numeric != "pass" || c.Provenance != "pass" || c.Membership != "pass" || len(c.Gaps) != 0 {
		t.Fatal(c)
	}
	v := c.NumericDetails.Estimate
	if v.Run.Raw != "8" || v.Run.Line != 3 || v.Run.Text != "x 8 .4" || v.Run.File != "outputs/"+result || v.Reference.File != "evidence/reference/"+old || v.Difference != "0" {
		t.Fatal(v)
	}
	if c.RunJSONSHA256 != sum(read(t, f.file(r, "run.json"))) || c.ManifestSHA256 != r.ManifestSHA256 {
		t.Fatal("digest mismatch")
	}
}

func TestNumericFields(t *testing.T) {
	for _, tc := range []struct{ name, from, to, item, want, block, total string }{
		{"exact_term", "x 8", "zx 8", "estimate", "missing", "pass", "missing"},
		{"n_exponent", "count 3", "count 2e3", "n", "missing", "pass", "missing"},
		{"n_fraction", "count 3", "count 2.5", "n", "missing", "pass", "missing"},
		{"n_suffix", "count 3", "count 2abc", "n", "missing", "pass", "missing"},
		{"bad_estimate", "x 8", "x 8abc", "estimate", "missing", "pass", "missing"},
		{"bad_se", ".4", "1.0x", "se", "missing", "fail", "fail"},
		{"short_row", " .4", "", "se", "missing", "fail", "fail"},
		{"both_short", " .4", "", "se", "missing", "pass", "missing"},
		{"missing_n", "count 3\n", "", "n", "missing", "pass", "missing"},
		{"missing_fit", "fit .8\n", "", "quality", "missing", "fail", "fail"},
		{"bad_fit", "fit .8", "fit Infinity", "quality", "missing", "pass", "missing"},
		{"over_estimate", "x 8", "x 8.000004000001", "estimate", "fail", "pass", "fail"},
		{"boundary", "x 8", "x 8.000004", "estimate", "pass", "pass", "pass"},
		{"over_se", ".4", ".40003", "se", "fail", "pass", "fail"},
		{"over_fit", "fit .8", "fit .81", "quality", "fail", "fail", "fail"},
		{"exact_n", "count 3", "count 4", "n", "fail", "pass", "fail"},
		{"columns", "other 7", "other 7 4", "estimate", "pass", "fail", "fail"},
		{"lines", "other 7\n", "", "estimate", "pass", "fail", "fail"},
		{"whitespace", "x 8 .4", "x\t8.0   4e-1\r", "estimate", "pass", "pass", "pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actual := strings.Replace(table, tc.from, tc.to, 1)
			reference := table
			if tc.block == "pass" && tc.want == "missing" {
				reference = actual
			}
			f := model(t, actual, reference, roster, roster)
			if tc.name == "exact_n" {
				f.m.Tolerance.BlockAbs = "4"
				confirmTest(f)
			}
			c := compareRun(f, "succeeded")
			d := c.NumericDetails
			v := map[string]Metric{"estimate": d.Estimate, "se": d.SE, "n": d.N, "quality": d.Fit["quality"]}[tc.item]
			if c.Numeric != tc.total || v.Status != tc.want || d.Block.Status != tc.block || c.Reproduced != (tc.total == "pass") {
				t.Fatalf("%+v %+v %v", v, d.Block, c.Gaps)
			}
			if tc.want == "missing" && v.Run.Reason == "" {
				t.Fatal("missing reason")
			}
			if tc.block == "fail" && (d.Block.FirstDifference == nil || d.Block.FirstDifference.Column < 1) {
				t.Fatal(d.Block)
			}
			if tc.name == "boundary" && (decimal(v.Difference) == nil || decimal(v.Difference).Cmp(decimal(v.Tolerance)) != 0) {
				t.Fatal(v)
			}
		})
	}
}

func TestBlockIdentity(t *testing.T) {
	second := strings.NewReplacer("Model A", "Model B", "other 7", "other 9").Replace(table)
	for _, tc := range []struct {
		name, actual, ref, block, total string
		count                           int
	}{
		{"swapped", second + table, table + second, "fail", "fail", 2},
		{"extra", table + second + table, table + second, "missing", "missing", 3},
		{"inserted", table + table + second, table + second, "missing", "missing", 3},
		{"no_target", strings.Replace(table, "x 8", "zx 8", 1) + table, strings.Replace(table, "x 8", "zx 8", 1) + table, "pass", "missing", 2},
		{"no_fallback", strings.Replace(table, "x 8 .4", "x 8\nx 8 .4", 1), table, "fail", "fail", 1},
		{"later_fit", strings.Replace(table, "fit .8\n", "", 1) + table, table + table, "fail", "fail", 2},
		{"later_equal", strings.Replace(table, "x 8", "x 12", 1) + table, table + table, "fail", "fail", 2},
		{"require", table, table, "missing", "missing", 1},
		{"occurrence", second + table, second + table, "pass", "pass", 2},
		{"empty", "", table, "missing", "missing", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := model(t, tc.actual, tc.ref, roster, roster)
			if tc.name == "require" {
				f.m.Extract.Block.Require = []string{"^absent"}
			}
			if tc.name == "occurrence" {
				f.m.Extract.Block.StartOccurrence = 2
			}
			confirmTest(f)
			c := compareRun(f, "succeeded")
			d := c.NumericDetails
			if d.Block.Status != tc.block || c.Numeric != tc.total || d.Block.RunCount != tc.count || d.Block.ReferenceCount != strings.Count(tc.ref, "Model ") || c.Reproduced != (tc.total == "pass") {
				t.Fatalf("%+v %v", d, c.Gaps)
			}
			switch tc.name {
			case "no_fallback":
				if d.SE.Status != "missing" || d.SE.Run.Line != 3 {
					t.Fatal(d.SE)
				}
			case "no_target":
				if d.Estimate.Status != "missing" {
					t.Fatal(d.Estimate)
				}
			case "later_equal":
				if d.Estimate.Status != "fail" || d.Estimate.Run.Raw != "12" || d.Estimate.Run.Line != 3 {
					t.Fatal(d.Estimate)
				}
			case "later_fit":
				if d.Fit["quality"].Status != "missing" {
					t.Fatal(d.Fit)
				}
			case "occurrence":
				if d.Estimate.Run.Line != 9 {
					t.Fatal(d.Estimate)
				}
			}
		})
	}
}

func TestMembership(t *testing.T) {
	for _, tc := range []struct{ name, a, b, want string }{
		{"duplicates", "key\nA\nA\nB\n", "key\nA\nB\nB\n", "fail"},
		{"empty", "key,v\nA,1\n,2\nC,3\n", roster, "fail"},
		{"row_count", "key\nA\nB\n", "key\nB\nA\n", "fail"},
		{"no_n", roster, roster, "missing"},
		{"different", "key\nA\nB\nD\n", roster, "fail"},
		{"no_sample", roster, roster, "missing"},
		{"no_reference", roster, roster, "missing"},
		{"duplicate_header", "key,key\nA,C\n", roster, "missing"},
		{"missing_header", roster, "other\nA\n", "missing"},
		{"compound_empty", "key,v\nA,1\nB,\nC,3\n", "key,v\nA,1\nB,2\nC,3\n", "fail"},
		{"bad_csv", "key\n\"open\n", roster, "missing"},
		{"permutation", "key\nC\nB\nA\n", roster, "pass"},
		{"compound_quoted", "key,v\n\"A,B\",C\nA,\"B,C\"\n\"B\nZ\",D\n", "key,v\nA,\"B,C\"\n\"A,B\",C\n\"B\nZ\",D\n", "pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := table
			if tc.name == "no_n" {
				text = strings.Replace(table, "count 3\n", "", 1)
			}
			f := model(t, text, text, tc.a, tc.b)
			if strings.HasPrefix(tc.name, "compound") {
				f.m.Extract.Sample.KeyCols = []string{"key", "v"}
			}
			if tc.name == "no_sample" {
				f.m.Extract.Sample = nil
			}
			if tc.name == "no_sample" || tc.name == "no_reference" {
				f.m.Reference.SampleFile = nil
			}
			confirmTest(f)
			c := compareRun(f, "succeeded")
			if c.Membership != tc.want || c.Reproduced != (tc.want == "pass") {
				t.Fatal(c.Membership, c.Gaps)
			}
			if tc.name == "compound_empty" && (len(c.MembershipDetails.Run.EmptyKeys) != 1 || !slices.Equal(c.MembershipDetails.Run.EmptyKeys[0], []string{"B", ""})) {
				t.Fatal(c.MembershipDetails)
			}
			if tc.name == "duplicates" && (len(c.MembershipDetails.Run.Duplicates) != 1 || len(c.MembershipDetails.Reference.Duplicates) != 1) {
				t.Fatal(c.MembershipDetails)
			}
			if tc.name == "different" && (c.MembershipDetails.AddedCount != 1 || c.MembershipDetails.RemovedCount != 1) {
				t.Fatal(c.MembershipDetails)
			}
			if tc.want != "pass" && !strings.Contains(strings.Join(c.Gaps, "\n"), "membership") {
				t.Fatal(c.Gaps)
			}
		})
	}
}

func TestMembershipLimit(t *testing.T) {
	var a, b strings.Builder
	a.WriteString("key\n")
	b.WriteString("key\n")
	for i := range 58 {
		fmt.Fprintf(&a, "A%d\n", i)
		fmt.Fprintf(&b, "B%d\n", i)
	}
	text := strings.Replace(table, "count 3", "count 58", 1)
	c := compareRun(model(t, text, text, a.String(), b.String()), "succeeded")
	d := c.MembershipDetails
	if d.AddedCount != 58 || d.RemovedCount != 58 || len(d.Added) != 50 || len(d.Removed) != 50 || c.Membership != "fail" {
		t.Fatal(d)
	}
}

func TestProvenance(t *testing.T) {
	for _, tc := range []struct{ name, part, want string }{
		{"zero_probes", "env", "missing"}, {"zero_scripts", "files", "missing"}, {"zero_inputs", "files", "missing"},
		{"unknown_script", "files", "missing"}, {"unknown_command", "commands", "missing"}, {"unknown_env", "env", "missing"},
		{"support", "files", "fail"}, {"wrong_hash", "files", "fail"},
		{"blank_env", "env", "missing"}, {"wrong_env", "env", "fail"}, {"probe_exit", "env", "fail"}, {"probe_timeout", "env", "fail"},
		{"pipeline", "commands", "fail"}, {"workdir", "commands", "fail"},
		{"sample", "spec", "fail"}, {"model", "spec", "fail"}, {"parameters", "spec", "fail"}, {"blank_specs", "spec", "missing"},
		{"draft", "confirmation", "missing"}, {"originals", "originals", "fail"}, {"work", "work_integrity", "fail"}, {"archive", "work_integrity", "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := complete(t)
			m := &f.m
			ref := &m.Reference
			status := "succeeded"
			switch tc.name {
			case "zero_probes":
				m.EnvProbes = []Probe{}
				ref.Env = map[string]string{}
			case "zero_scripts":
				m.Files[0].Role = "support"
			case "zero_inputs":
				m.Files[1].Role = "support"
			case "unknown_script", "support", "workdir":
				role := "script"
				if tc.name == "support" {
					role = "support"
				}
				p := "other/" + script
				write(t, f.src(p), "echo alternative")
				m.Files = append(m.Files, Source{Path: p, Role: role, SHA256: sum("echo alternative")})
				if tc.name == "support" {
					ref.FileSHA256[p] = sum("different")
				}
				if tc.name == "workdir" {
					ref.FileSHA256[p] = sum("echo alternative")
					ref.Commands["core"] = Command{"other", m.Steps[0].Pipeline}
				}
			case "wrong_hash":
				ref.FileSHA256[input] = sum("old")
			case "unknown_command":
				delete(ref.Commands, "core")
			case "unknown_env":
				delete(ref.Env, "tool")
			case "blank_env":
				ref.Env["tool"] = " "
				m.EnvProbes[0].Argv[2] = "echo"
			case "wrong_env":
				ref.Env["tool"] = "other"
			case "probe_exit":
				m.EnvProbes[0].Argv[2] = "echo ready; exit 1"
			case "probe_timeout":
				m.EnvProbes[0].TimeoutSeconds = 1
				m.EnvProbes[0].Argv[2] = "echo ready; sleep 4"
			case "pipeline":
				ref.Commands["core"] = Command{".", [][]string{{"/bin/sh", "different"}}}
			case "sample":
				ref.Spec.Sample += "!"
			case "model":
				ref.Spec.Model += "!"
			case "parameters":
				ref.Spec.Parameters += "!"
			case "blank_specs":
				m.Spec = &Spec{}
				ref.Spec = &Spec{}
				confirmTest(f)
			case "draft":
				m.Confirmation = nil
			case "originals":
				f.adapter("echo changed > \"$1\"")
				m.Steps[1].Pipeline[0] = append(m.Steps[1].Pipeline[0], "sh", f.src(input))
			case "work":
				f.adapter("echo changed > data/in.csv")
				status = "failed"
			case "archive":
				f.adapter("for d in \"$1\"/.tmp-*; do echo edited > \"$d/evidence/files/data/in.csv\"; done")
				m.Steps[1].Pipeline[0] = append(m.Steps[1].Pipeline[0], "sh", f.runs)
				status = "failed"
			}
			c := compareRun(f, status)
			if c.ProvenanceDetails[tc.part] != tc.want || c.Provenance != tc.want || c.Reproduced {
				t.Fatal(c.ProvenanceDetails, c.Gaps)
			}
			if tc.name == "unknown_script" && !strings.Contains(strings.Join(c.Gaps, " "), "other/"+script) {
				t.Fatal(c.Gaps)
			}
		})
	}
}

func TestStaleConfirmation(t *testing.T) {
	for _, name := range []string{"target", "spec", "estimate_abs", "se_abs", "block_abs", "fit_tolerance", "extract"} {
		t.Run(name, func(t *testing.T) {
			f := complete(t)
			m := &f.m
			switch name {
			case "target":
				m.Target.Label += "!"
			case "spec":
				m.Spec.Model += "!"
			case "estimate_abs":
				m.Tolerance.EstimateAbs = ".008"
			case "se_abs":
				m.Tolerance.SEAbs = ".008"
			case "block_abs":
				m.Tolerance.BlockAbs = ".008"
			case "fit_tolerance":
				m.Extract.Fit[0].ToleranceAbs = ".008"
			case "extract":
				m.Extract.Block.End = "^End"
			}
			c := compareRun(f, "succeeded")
			if c.ProvenanceDetails["confirmation"] != "fail" || c.Reproduced {
				t.Fatal(c.Gaps)
			}
		})
	}
}

func TestFailedPipelineComparison(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"missing", "true", "missing"}, {"empty", "true", "missing"},
		{"incomplete", "printf '%s' '" + strings.Replace(table, "other 7\n", "", 1) + "'", "fail"},
		{"complete", "", "pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := complete(t)
			s := &f.m.Steps[0]
			original := s.Pipeline[0]
			s.Pipeline = [][]string{{"/bin/sh", "-c", "exit 17"}, {"/bin/sh", "-c", tc.body}}
			if tc.name == "complete" {
				s.Pipeline[1] = original // Emit both the table and the roster.
				f.m.Reference.Commands[s.Name] = Command{Workdir: s.Workdir, Pipeline: s.Pipeline}
			}
			if tc.name == "missing" {
				s.Stdout = nil
				s.Outputs = append(s.Outputs, result)
			}
			r := f.run("failed")
			c := compareTest(t, f.file(r, ""))
			if c.Runs != "fail" || c.Numeric != tc.want || c.Reproduced {
				t.Fatal(c.Runs, c.Numeric, c.Reproduced, c.Gaps)
			}
			if tc.name == "complete" {
				stages := r.Steps[0].Stages
				if len(stages) != 2 || stages[0].ExitCode == nil || *stages[0].ExitCode != 17 || stages[1].ExitCode == nil || *stages[1].ExitCode != 0 {
					t.Fatal(stages)
				}
				if c.Provenance != "pass" || c.Membership != "pass" || len(c.Gaps) != 1 {
					t.Fatal(c.Provenance, c.Membership, c.Gaps)
				}
			}
		})
	}
}

func TestRefusedComparison(t *testing.T) {
	for _, kind := range []string{"invalid_manifest", "path_conflict", "source_unreadable", "hash_mismatch", "missing_program"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			switch kind {
			case "invalid_manifest":
				write(t, f.manifest, "{")
			case "path_conflict":
				f.m.Steps[0].Outputs = []string{script}
			case "source_unreadable":
				must(t, os.Remove(f.src(old)))
			case "hash_mismatch":
				write(t, f.src(input), "x")
			case "missing_program":
				f.m.Steps[0].Pipeline[0][0] = "no-such-utility-xyz"
			}
			if kind != "invalid_manifest" {
				f.save()
			}
			r := f.check("refused", kind)
			c := compareTest(t, f.file(r, ""))
			if c.Runs != "fail" || c.Numeric != "missing" || c.Membership != "missing" || c.Provenance != "missing" || c.Reproduced || !strings.Contains(strings.Join(c.Gaps, " "), kind) {
				t.Fatal(c)
			}
		})
	}
}

func TestTranscribedComparison(t *testing.T) {
	f := setup(t)
	f.photo()
	f.m.Files = []Source{}
	f.m.EnvProbes = []Probe{}
	c := compareRun(f, "not_run")
	if c.Numeric != "missing" || c.Runs != "missing" || c.Reproduced {
		t.Fatal(c)
	}
	for _, key := range []string{"腳本", "輸入", "名單"} {
		if !slices.ContainsFunc(c.Gaps, func(s string) bool { return strings.Contains(s, key) }) {
			t.Fatal(c.Gaps)
		}
	}
}

func TestSampleBytes(t *testing.T) {
	for _, tc := range []struct{ name, a, b, want string }{
		{"trailing_cr", "key\r\nA\r\nB\r\nC\r", "key\r\nA\r\nB\r\nC\r\n", "missing"},
		{"unquoted_cr", "key\nA\rD\nB\nC\n", "key\n\"A\rD\"\nB\nC\n", "missing"},
		{"reference_cr", roster, "key\nA\nB\nC\r", "missing"},
		{"no_final_newline", "key\r\nA\r\nB\r\nC", roster, "pass"},
		{"quoted_cr", "key\n\"A\rD\"\nB\nC\n", "key\r\n\"A\rD\"\r\nB\r\nC", "pass"},
		{"distinct_cr", "key\n\"A\rD\"\nB\nC\n", "key\n\"A\nD\"\nB\nC\n", "fail"},
		{"blank_single_column", "key\nA\n\nB\nC\n", roster, "fail"},
		{"quoted_crlf", "key\r\n\"A\r\nD\"\r\nB\r\nC\r\n", "key\n\"A\nD\"\nB\nC\n", "fail"},
		{"duplicate_non_key", "key,v,v\nA,b,c\nB,b,c\nC,b,c\n", roster, "missing"},
		{"quoted_blank_line", "key\r\n\"A\r\n\r\nD\"\r\nB\r\nC\r\n", "key\r\n\"A\r\n\r\nD\"\r\nB\r\nC\r\n", "pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := compareRun(model(t, table, table, tc.a, tc.b), "succeeded")
			if c.Membership != tc.want || c.Reproduced != (tc.want == "pass") {
				t.Fatal(c.Membership, c.MembershipDetails, c.Gaps)
			}
			if tc.want == "missing" && tc.name != "duplicate_non_key" && !strings.Contains(strings.Join(c.Gaps, " "), "CSV") {
				t.Fatal(c.Gaps)
			}
			if tc.name == "distinct_cr" {
				d := c.MembershipDetails
				if d.AddedCount != 1 || d.RemovedCount != 1 || d.Added[0][0] != "A\rD" || d.Removed[0][0] != "A\nD" {
					t.Fatal(d)
				}
			}
		})
	}
}

func TestEvidenceLostBeforePublication(t *testing.T) {
	for _, p := range []string{"logs/probe.tool.stdout", "evidence/reference/" + old, "evidence/reference/" + oldMembers} {
		t.Run(p, func(t *testing.T) {
			f := complete(t)
			f.adapter("for d in \"$1\"/.tmp-*; do rm \"$d/$2\"; done")
			f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", f.runs, p)
			c := compareRun(f, "failed")
			if c.ProvenanceDetails["work_integrity"] != "fail" || c.Reproduced {
				t.Fatal(c.Gaps)
			}
		})
	}
}

func TestOccurrenceSelection(t *testing.T) {
	text := "Model A\ncount 66\ncount 3\nx 2 .1\nx 8 .4\nother 7\nfit .6\nfit .8\nEnd\n"
	f := model(t, text, text, roster, roster)
	f.m.Extract.N.Occurrence = 2
	f.m.Extract.Estimate.Occurrence = 2
	f.m.Extract.Fit[0].Occurrence = 2
	confirmTest(f)
	c := compareRun(f, "succeeded")
	d := c.NumericDetails
	if !c.Reproduced || d.N.Run.Line != 3 || d.Estimate.Run.Line != 5 || d.Fit["quality"].Run.Line != 8 {
		t.Fatal(d)
	}
}

func TestReferenceAndRowsGaps(t *testing.T) {
	f := complete(t)
	delete(f.m.Reference.Files, result)
	c := compareRun(f, "succeeded")
	if c.Numeric != "missing" || c.NumericDetails.SE.Reference.Reason != "參考未提供" {
		t.Fatal(c.Gaps)
	}
	f = complete(t)
	f.m.Files[1].Rows = nil
	c = compareRun(f, "succeeded")
	if !c.Reproduced || len(c.Gaps) != 1 || !strings.Contains(c.Gaps[0], input) {
		t.Fatal(c.Gaps)
	}
}
