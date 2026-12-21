package contrast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

// Record the actual file and archive calls, including a positive control
// on unchanged evidence. The CLI exercises the same path without wrappers.
func observe(t *testing.T, f *fixture, raw []byte) ([]string, []string) {
	t.Helper()
	diff, reads, err := observeReplay(f, raw)
	check(t, err)
	return diff, reads
}

func observeReplay(f *fixture, raw []byte) ([]string, []string, error) {
	src := newReader()
	file, open := src.file, src.open
	var reads []string
	src.file = func(root, name string) ([]byte, error) {
		reads = append(reads, name)
		return file(root, name)
	}
	src.open = func(path string) (*baseline.VerifiedRun, error) {
		reads = append(reads, "archive/"+filepath.Base(path))
		return open(path)
	}
	diff, err := src.verify(f.runs, f.work, raw)
	return diff, reads, err
}

func verifier(t *testing.T, f *fixture) func(*testing.T, []byte, string) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ariadne")
	if log, e := exec.Command("go", "build", "-o", bin, "../../cmd/ariadne").CombinedOutput(); e != nil {
		t.Fatalf("build: %s %v", log, e)
	}
	return func(t *testing.T, raw []byte, field string) {
		t.Helper()
		path := filepath.Join(dir, "table.json")
		check(t, os.WriteFile(path, raw, 0600))
		cmd := exec.Command(bin, "contrast", "-runs", f.runs, "-workspace", f.work, "-verify", path)
		log, e := cmd.CombinedOutput()
		if field == "" {
			if e != nil || !bytes.Contains(log, []byte(`"verified":true`)) {
				t.Fatalf("%v %s", e, log)
			}
			return
		}
		t.Logf("verify exit=%d %s", cmd.ProcessState.ExitCode(), bytes.TrimSpace(log))
		if cmd.ProcessState.ExitCode() != 1 || !bytes.Contains(log, []byte(field)) {
			t.Errorf("want exit 1 at %s, exit=%d %s", field, cmd.ProcessState.ExitCode(), log)
		}
	}
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	check(t, e)
	return b
}
func replaceFile(t *testing.T, path string, b []byte) {
	orig := readBytes(t, path)
	check(t, os.WriteFile(path, b, 0600))
	t.Cleanup(func() { check(t, os.WriteFile(path, orig, 0600)) })
}

func canonicalHash(t *testing.T, v any) string {
	var obj any
	check(t, json.Unmarshal(jsonBytes(t, v), &obj))
	return sha(jsonBytes(t, obj))
}

func TestReplayRows(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base, other, replacement := f.base("t01", "base"), f.base("t01", "interaction"), f.base("v86", "merge")
	raw := jsonBytes(t, f.table(Request{Base: base, Against: []string{other}}))
	cli := verifier(t, f)
	for _, tc := range []struct{ name, field string }{
		{"request", "$.request.against[0]"}, {"sha", "$.rows[1].run_sha256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v Table
			check(t, json.Unmarshal(raw, &v))
			var want []string
			if tc.name == "request" {
				v.Request.Against[0] = replacement
			} else {
				v.Rows[1].RunSHA256 = strings.Repeat("0", 64)
				want = []string{base + "/run.json", other + "/run.json"}
			}
			bad := jsonBytes(t, v)
			diff, reads := observe(t, f, bad)
			t.Logf("%s diff=%v reads=%v", tc.name, diff, reads)
			if !slices.Contains(diff, tc.field) || !slices.Equal(reads, want) {
				t.Errorf("field=%s reads=%v diff=%v", tc.field, reads, diff)
			}
			cli(t, bad, tc.field)
		})
	}
	cli(t, raw, "")
}

func TestReplayOrder(t *testing.T) {
	t.Parallel()
	f := setup(t)
	// Use a real two-key sweep to isolate each preflight failure cheaply.
	path := filepath.Join(f.src, "t01/restore-one.manifest.json")
	var manifest map[string]any
	check(t, json.Unmarshal(readBytes(t, path), &manifest))
	pipe := manifest["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)
	flags := pipe[0].([]any)[:3]
	for _, unit := range strings.Fields(string(readBytes(t, filepath.Join(f.src, "t01/reference/base/sample.csv"))))[3:] {
		flags = append(flags, "--restore", unit)
	}
	pipe[0] = flags
	check(t, os.WriteFile(path, jsonBytes(t, manifest), 0600))
	base := f.base("t01", "restore-one")
	first := f.scan(base, "original")
	if len(first.Rows) != 2 {
		t.Fatal(first.Status)
	}
	q := Request{Base: base, Against: []string{first.Rows[1].Run}, Sweep: fmt.Sprintf("%s:%d", first.Sweep, first.Version)}
	originalTable := f.table(q)
	raw := jsonBytes(t, originalTable)
	cli := verifier(t, f)
	cli(t, raw, "")
	var reordered map[string]any
	check(t, json.Unmarshal(raw, &reordered))
	pretty, e := json.MarshalIndent(reordered, "", "  ")
	check(t, e)
	cli(t, pretty, "")
	other := f.base("t01", "restore-one")
	second := f.scan(other, "later")
	if len(second.Rows) != 2 || first.Rows[0].Run == second.Rows[0].Run {
		t.Fatal("expected two different scans")
	}
	prefix := "sweeps/" + first.Sweep + "/"
	plan := prefix + "sweep.json"
	summary := prefix + fmt.Sprintf("summary-%d.json", first.Version)
	absolute := func(p string) string { return filepath.Join(f.work, p) }
	diff, reads := observe(t, f, raw)
	t.Logf("unchanged reads=%v", reads)
	if len(diff) != 0 || !slices.Contains(reads, "archive/"+first.Rows[0].Run) {
		t.Fatal(diff, reads)
	}
	cli(t, raw, "")
	for _, tc := range []struct{ name, field string }{
		{"base", "$.sweep.sweep_sha256"},
		{"baseBinding", "$.request.base"},
		{"planDigest", "$.sweep.sweep_sha256"},
		{"summaryDigest", "$.sweep.summary_sha256"},
		{"replacement", "$.sweep.summary_sha256"},
		{"summaryContent", "$.sweep.summary_sha256"},
		{"keyID", "$.sweep.runs[0].run"},
		{"keySHA", "$.sweep.runs[0].run_sha256"},
		{"rowID", "$.request.against[0]"},
		{"rowSHA", "$.rows[1].run_sha256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v Table
			check(t, json.Unmarshal(raw, &v))
			want := []string{plan, summary}
			switch tc.name {
			case "base", "baseBinding", "planDigest":
				var s branch.Sweep
				check(t, json.Unmarshal(readBytes(t, absolute(plan)), &s))
				if tc.name != "planDigest" {
					otherPlan, e := f.d.Sweep(second.Sweep)
					check(t, e)
					s.Base = otherPlan.Base
					s.SweepSHA256 = ""
					s.SweepSHA256 = canonicalHash(t, s)
					if tc.name == "baseBinding" {
						v.Sweep.SweepSHA256 = s.SweepSHA256
					}
				} else {
					s.Entries[0].Proposal = s.Entries[1].Proposal
				}
				replaceFile(t, absolute(plan), jsonBytes(t, s))
				want = want[:1]
			case "summaryDigest":
				v.Sweep.SummarySHA256 = strings.Repeat("0", 64)
			case "replacement", "summaryContent":
				var m branch.Summary
				check(t, json.Unmarshal(readBytes(t, absolute(summary)), &m))
				m.Rows[0].Result = second.Rows[0].Result
				if tc.name == "replacement" {
					m.SummarySHA256 = ""
					m.SummarySHA256 = canonicalHash(t, m)
				}
				replaceFile(t, absolute(summary), jsonBytes(t, m))
			case "keyID":
				v.Sweep.Runs[0].Run = second.Rows[0].Run
			case "keySHA":
				v.Sweep.Runs[0].RunSHA256 = second.Rows[0].RunSHA256
			case "rowID":
				v.Request.Against[0] = other
			case "rowSHA":
				v.Rows[1].RunSHA256 = strings.Repeat("0", 64)
				want = append(want, base+"/run.json", first.Rows[1].Run+"/run.json")
			}
			bad := jsonBytes(t, v)
			diff, reads := observe(t, f, bad)
			t.Logf("%s diff=%v reads=%v", tc.name, diff, reads)
			if !slices.Equal(reads, want) {
				t.Errorf("read beyond %s: got %v", tc.name, reads)
			}
			if !slices.Contains(diff, tc.field) {
				t.Errorf("want %s, got %v", tc.field, diff)
			}
			cli(t, bad, tc.field)
		})
	}
	t.Run("aliases", func(t *testing.T) {
		for _, tc := range []struct{ path, key, value string }{
			{"$.sweep", "summary_sha256", first.SummarySHA256},
			{"$.sweep.runs[0]", "run", first.Rows[0].Run},
			{"$.sweep.runs[0]", "run_sha256", first.Rows[0].RunSHA256},
			{"$.rows[0]", "run", base},
			{"$.rows[0]", "run_sha256", originalTable.Rows[0].RunSHA256},
			{"$.request", "base", base},
		} {
			original := fmt.Sprintf(`%q:%q`, tc.key, tc.value)
			alias := fmt.Sprintf(`%q:%q`, strings.ToUpper(tc.key), tc.value)
			for _, mode := range []string{"pair", "rename"} {
				t.Run(mode+"/"+tc.path+"."+tc.key, func(t *testing.T) {
					replacement := alias
					if mode == "pair" {
						replacement = fmt.Sprintf(`%q:"bad",%s`, tc.key, alias)
					}
					bad := bytes.Replace(raw, []byte(original), []byte(replacement), 1)
					if bytes.Equal(bad, raw) {
						t.Fatalf("missing %s", original)
					}
					checkAlias(t, f, cli, bad, tc.path+"."+strings.ToUpper(tc.key))
				})
			}
		}
		for _, name := range []string{"request", "rows", "sweep", "runs"} {
			t.Run(name, func(t *testing.T) {
				field := "$." + strings.ToUpper(name)
				token := `"` + name + `":`
				if name == "sweep" {
					token += "{"
				}
				if name == "runs" {
					field = "$.sweep." + strings.ToUpper(name)
				}
				bad := bytes.Replace(raw, []byte(token), []byte(strings.ToUpper(token)), 1)
				checkAlias(t, f, cli, bad, field)
			})
		}
	})
	t.Run("dataKeys", func(t *testing.T) {
		bad := bytes.Replace(raw, []byte(`"inputs":{`), []byte(`"inputs":{"RUN":"one","run":"two",`), 1)
		diff, reads := observe(t, f, bad)
		if !slices.Equal(diff, []string{"$.rows[0].inputs.RUN", "$.rows[0].inputs.run"}) || !slices.Contains(reads, "archive/"+base) {
			t.Fatal(diff, reads)
		}
	})
	t.Run("entry", func(t *testing.T) {
		for name, change := range map[string]func(*branch.SweepEntry){
			"proposal":        func(x *branch.SweepEntry) { x.Proposal = "wrong" },
			"content_sha256":  func(x *branch.SweepEntry) { x.ContentSHA256 = "wrong" },
			"base_run_sha256": func(x *branch.SweepEntry) { x.BaseRunSHA256 = "wrong" },
			"version":         func(x *branch.SweepEntry) { x.Version++ },
			"preview_sha256":  func(x *branch.SweepEntry) { x.PreviewSHA256 = "wrong" },
		} {
			t.Run(name, func(t *testing.T) {
				var v Table
				check(t, json.Unmarshal(raw, &v))
				change(&v.Sweep.Runs[0].SweepEntry)
				bad := jsonBytes(t, v)
				field := "$.sweep.runs[0]." + name
				diff, reads := observe(t, f, bad)
				t.Logf("diff=%v reads=%v", diff, reads)
				if !slices.Equal(diff, []string{field}) || !slices.Equal(reads, []string{plan, summary}) {
					t.Errorf("want %s before opening runs", field)
				}
				cli(t, bad, field)
			})
		}
	})
	t.Run("duplicateSummary", func(t *testing.T) {
		b := bytes.Replace(raw, []byte(`"summary_sha256":`), []byte(`"summary_sha256":"bad","summary_sha256":`), 1)
		cli(t, b, "$.sweep.summary_sha256")
	})
	cli(t, raw, "")
}

func checkAlias(t *testing.T, f *fixture, cli func(*testing.T, []byte, string), bad []byte, path string) {
	t.Helper()
	diff, reads, err := observeReplay(f, bad)
	t.Logf("%s diff=%v err=%v reads=%v", path, diff, err, reads)
	if len(reads) != 0 || err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("expected %s to be rejected before reading evidence", path)
	}
	cli(t, bad, path)
}
