package baseline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestE2E(t *testing.T) {
	for _, tool := range []string{"/usr/bin/python3", "Rscript", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Errorf("missing required tool %s: %v", tool, err)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// Keep the CLI on the executable test volume. Each subtest gets its
	// own TempDir on the requested data volume, including exFAT.
	exe, err := os.Executable()
	must(t, err)
	tmp := os.Getenv("GOTMPDIR")
	t.Setenv("GOTMPDIR", filepath.Dir(exe))
	bin := filepath.Join(t.TempDir(), "ariadne")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./cmd/ariadne")
	build.Dir = "../.."
	build.Env = gitProbeEnv(build.Environ())
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build ariadne: %v\n%s", err, out)
	}
	t.Setenv("GOTMPDIR", tmp)

	const examples = "../../examples/p01-synthetic"
	// snapshotTree includes the parent of its argument.
	source := filepath.Join(examples, "correct")
	before := snapshotTree(t, source)
	defer assertUnchanged(t, source, before)

	t.Run("git-env-scope", func(t *testing.T) {
		f := setup(t)
		const show = `printf '%s' "$GIT_PREFIX"`
		f.body(show)
		f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", show}
		f.save()
		cli := e2eCLI{bin: bin, manifest: f.manifest, runs: f.runs, extraEnv: []string{"GIT_PREFIX=synthetic/"}}
		dir, _ := cli.run(t, 0, "succeeded")
		for _, p := range []string{"logs/probe.tool.stdout", "outputs/" + result} {
			if got := read(t, filepath.Join(dir, p)); got != "synthetic/" {
				t.Fatalf("%s lost the caller's GIT_PREFIX: %q", p, got)
			}
		}
	})

	for _, name := range []string{"correct", "wrong-script", "transcribed", "tampered-input", "tracked-modified"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			fixture := name
			if name == "tampered-input" || name == "tracked-modified" {
				fixture = "correct"
			}
			study := filepath.Join(base, fixture)
			must(t, os.CopyFS(study, os.DirFS(filepath.Join(examples, fixture))))
			manifest := filepath.Join(study, "manifest.json")
			var m Manifest
			must(t, json.Unmarshal([]byte(read(t, manifest)), &m))
			if !m.Synthetic {
				t.Fatal("expected a synthetic fixture")
			}
			cli := e2eCLI{bin: bin, manifest: manifest, runs: filepath.Join(base, "runs")}
			switch name {
			case "tampered-input":
				p := filepath.Join(study, "data/panel.csv")
				data := read(t, p)
				write(t, p, "!"+data[1:])
				dir, r := cli.run(t, 2, "refused")
				if r.Refusal == nil || r.Refusal.Kind != "hash_mismatch" || !slices.Equal(r.Refusal.Paths, []string{"data/panel.csv"}) ||
					len(r.Steps) != 0 || len(r.EnvProbes) != 0 || len(r.Outputs) != 0 {
					t.Fatal(r)
				}
				absent(t, filepath.Join(dir, "logs"))
				write(t, p, data)
				if _, retry := cli.run(t, 0, "succeeded"); retry.RunID == r.RunID {
					t.Fatal("reused refused run")
				}
			case "tracked-modified":
				cli.modifiedScript(t, m)
			case "transcribed":
				img := "reference/table.png"
				want := read(t, filepath.Join(study, img))
				dir, r := cli.run(t, 0, "not_run")
				if len(r.Steps) != 0 || want == "" || read(t, filepath.Join(dir, "evidence/reference", img)) != want {
					t.Fatal("expected a pinned image and no steps")
				}
				c := cli.compare(t, dir)
				if c.Reproduced || c.Runs != "missing" || c.Numeric != "missing" || c.Provenance != "missing" || c.Membership != "missing" {
					t.Fatal(c)
				}
				for _, gap := range []string{"原分析腳本", "輸入檔", "樣本名單"} {
					if !strings.Contains(strings.Join(c.Gaps, "\n"), gap) {
						t.Fatalf("missing %s in %v", gap, c.Gaps)
					}
				}
			default:
				digest := cli.command(t, 0, "digest", "-manifest", manifest)
				if m.Confirmation == nil || digest != m.Confirmation.Digest+"\n" {
					t.Fatalf("digest %q differs from the Python fixture", digest)
				}
				dir, r := cli.run(t, 0, "succeeded")
				panel := e2eFile(t, r, "data/panel.csv")
				if panel.Role != "input" || panel.Rows == nil || *panel.Rows != 240 || panel.RowsReason != "" {
					t.Fatal(panel)
				}
				t.Logf("input rows=%d digest=%s", *panel.Rows, m.Confirmation.Digest)
				c := cli.compare(t, dir)
				if name == "wrong-script" {
					checkWrongScript(t, c)
					return
				}
				if !c.Reproduced || c.Runs != "pass" || c.Numeric != "pass" || c.Provenance != "pass" || c.Membership != "pass" || len(c.Gaps) != 0 {
					t.Fatal(c)
				}
				cli.command(t, 0, "accept", dir, "-by", "synthetic-e2e")
				var a Acceptance
				must(t, json.Unmarshal([]byte(read(t, adopted(dir))), &a))
				if a.By != "synthetic-e2e" || !a.Reproduced || a.ComparisonSHA256 != sum(read(t, report(dir))) ||
					!cli.compare(t, dir).Reproduced {
					t.Fatal(a)
				}
			}
		})
	}
}

type e2eCLI struct {
	bin, manifest, runs string
	extraEnv            []string
}

func (cli e2eCLI) command(t *testing.T, code int, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), cli.bin, append([]string{"baseline"}, args...)...)
	cmd.Dir = filepath.Dir(cli.manifest)
	cmd.Env = append(gitProbeEnv(cmd.Environ()), cli.extraEnv...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
		t.Fatalf("baseline %v: %v, want exit %d\n%s%s", args, err, code, out, stderr.String())
	}
	return string(out)
}

func (cli e2eCLI) run(t *testing.T, code int, status string) (string, Record) {
	t.Helper()
	line := cli.command(t, code, "run", "-manifest", cli.manifest, "-runs", cli.runs)
	parts := strings.Fields(line)
	if len(parts) != 4 || parts[0] != "run" || parts[2] != "sha256" || !filepath.IsLocal(parts[1]) {
		t.Fatalf("invalid run summary: %q", line)
	}
	dir := filepath.Join(cli.runs, parts[1])
	raw := read(t, filepath.Join(dir, "run.json"))
	var r Record
	must(t, json.Unmarshal([]byte(raw), &r))
	if r.RunID != parts[1] || sum(raw) != parts[3] || r.Status != status {
		t.Fatalf("summary %q, status %s, refusal %+v, errors %v", line, r.Status, r.Refusal, r.Errors)
	}
	t.Logf("run exit=%d status=%s", code, status)
	return dir, r
}

func (cli e2eCLI) compare(t *testing.T, dir string) Comparison {
	t.Helper()
	out := cli.command(t, 0, "compare", dir)
	var c Comparison
	must(t, json.Unmarshal([]byte(read(t, report(dir))), &c))
	want := fmt.Sprintf("runs %s\nnumeric %s\nprovenance %s\nmembership %s\nreproduced %t\n", c.Runs, c.Numeric, c.Provenance, c.Membership, c.Reproduced)
	if !strings.HasPrefix(out, want) {
		t.Fatal(out)
	}
	t.Log(strings.TrimSpace(out))
	return c
}

func e2eFile(t *testing.T, r Record, name string) FileRecord {
	t.Helper()
	for _, f := range r.Files {
		if f.Path == name {
			return f
		}
	}
	t.Fatalf("missing file %q in run %s", name, r.RunID)
	return FileRecord{}
}

func checkWrongScript(t *testing.T, c Comparison) {
	t.Helper()
	n, m := c.NumericDetails, c.MembershipDetails
	if c.Reproduced || c.Runs != "pass" || c.Numeric != "fail" || c.Provenance != "fail" || c.Membership != "fail" ||
		c.ProvenanceDetails["files"] != "fail" || !strings.Contains(strings.Join(c.Gaps, "\n"), "estimate.R 的雜湊與歷史記錄不同") ||
		n == nil || n.Estimate.Status != "fail" || n.N.Status != "fail" || n.N.Run.Raw != "234" || n.N.Reference.Raw != "240" {
		t.Fatal(c)
	}
	actual, ok := new(big.Rat).SetString(n.Estimate.Run.Raw)
	ref, valid := new(big.Rat).SetString(n.Estimate.Reference.Raw)
	if !ok || !valid {
		t.Fatal(n.Estimate)
	}
	diff := new(big.Rat).Sub(actual, ref)
	if diff.Abs(diff).Cmp(big.NewRat(1, 20)) >= 0 || diff.Sign() == 0 {
		t.Fatal(n.Estimate)
	}
	if m == nil || m.AddedCount != 0 || m.RemovedCount != 6 || len(m.Removed) != 6 || m.Run.Rows != 234 || m.Reference.Rows != 240 {
		t.Fatal(m)
	}
	for month := 1; month <= 6; month++ {
		if !slices.ContainsFunc(m.Removed, func(key []string) bool {
			return slices.Equal(key, []string{"P40", fmt.Sprint(month)})
		}) {
			t.Fatal(m.Removed)
		}
	}
	t.Logf("estimate delta=%s removed=%v", diff.FloatString(9), m.Removed)
}

func TestGitProbeEnv(t *testing.T) {
	keep := []string{
		"GIT_CEILING_DIRECTORIES=/ceiling",
		"GIT_DISCOVERY_ACROSS_FILESYSTEM=1",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_DIR_SUFFIX=keep",
		"OTHER=GIT_DIR=value",
	}
	for _, key := range []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX",
	} {
		t.Run(key, func(t *testing.T) {
			env := append([]string{key + "=other"}, keep...)
			env = append(env, key+"=")
			if got := gitProbeEnv(env); !slices.Equal(got, keep) {
				t.Fatalf("got %q, want %q", got, keep)
			}
		})
	}
}

func initE2ERepo(t *testing.T, study, name string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = study
		cmd.Env = gitProbeEnv(cmd.Environ())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("add", "--", name)
	git("-c", "user.name=Synthetic", "-c", "user.email=synthetic@example.invalid", "commit", "-qm", "synthetic baseline")
	head := git("rev-parse", "--verify", "HEAD")
	if head == "" {
		t.Fatal("missing initial HEAD")
	}
	return head
}

func (cli e2eCLI) modifiedScript(t *testing.T, m Manifest) {
	t.Helper()
	study := filepath.Dir(cli.manifest)
	const name = "estimate.R"
	head := initE2ERepo(t, study, name)
	t.Logf("initial HEAD=%s", head)
	path := filepath.Join(study, name)
	base := read(t, path)
	versions := []string{base + "\n# first change\n", base + "\n# second change\n"}
	var dirs []string
	for _, version := range versions {
		write(t, path, version)
		for i, f := range m.Files {
			if f.Path == name {
				m.Files[i].SHA256 = sum(version)
			}
		}
		data, err := json.Marshal(m)
		must(t, err)
		write(t, cli.manifest, string(data))
		dirs = append(dirs, cli.checkModified(t, name, head, version))
	}
	// Read both versions after the second run to catch accidental overwrites.
	for i, dir := range dirs {
		if read(t, filepath.Join(dir, "evidence/files", name)) != versions[i] {
			t.Fatalf("wrong script bytes in %s", dir)
		}
	}

	// Reuse the second uncommitted version. Only the CLI receives overrides.
	t.Run("other-repo", func(t *testing.T) {
		other := t.TempDir()
		write(t, filepath.Join(other, name), "# unrelated repository\n")
		otherHead := initE2ERepo(t, other, name)
		if otherHead == head {
			t.Fatal("expected distinct repository HEADs")
		}
		t.Logf("unrelated HEAD=%s", otherHead)
		probe := cli
		probe.extraEnv = []string{"GIT_DIR=" + filepath.Join(other, ".git"), "GIT_WORK_TREE=" + other}
		probe.checkModified(t, name, head, versions[1])
	})
	t.Run("index-only", func(t *testing.T) {
		index := filepath.Join(t.TempDir(), "bad-index")
		write(t, index, "invalid index\n")
		probe := cli
		probe.extraEnv = []string{"GIT_INDEX_FILE=" + index}
		probe.checkModified(t, name, head, versions[1])
	})
}

func (cli e2eCLI) checkModified(t *testing.T, name, head, version string) string {
	t.Helper()
	dir, r := cli.run(t, 0, "succeeded")
	f := e2eFile(t, r, name)
	if f.Git != "tracked_modified" || f.HEAD != head || len(r.Errors) != 0 {
		t.Fatalf("want HEAD=%s tracked_modified, got HEAD=%s git=%q errors=%v", head, f.HEAD, f.Git, r.Errors)
	}
	if f.SHA256 != sum(version) || read(t, filepath.Join(dir, "evidence/files", name)) != version {
		t.Fatalf("wrong script hash or evidence bytes in %s", dir)
	}
	t.Logf("HEAD=%s %s sha256=%s", f.HEAD, f.Git, f.SHA256)
	return dir
}
