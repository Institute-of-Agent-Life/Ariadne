package baseline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLogIdentityAfterWrite(t *testing.T) {
	for _, mode := range []string{"written", "empty", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			must(t, err)
			defer root.Close()
			s := session{archive: destination{Root: root}, evidence: map[string]string{}}
			const name = "logs/stream"
			f, err := s.archive.create(name)
			must(t, err)
			data := ""
			if mode != "empty" {
				data = "probe output\n"
				_, err = f.WriteString(data)
				must(t, err)
			}
			if mode == "replaced" {
				must(t, root.Rename(name, "logs/previous"))
				must(t, root.WriteFile(name, []byte(data), 0600))
			}
			err = s.finishLog(f, name)
			if mode == "replaced" {
				if err == nil || !strings.Contains(err.Error(), "log replaced") {
					t.Fatal(err)
				}
				return
			}
			must(t, err)
			if s.evidence[name] != sum(data) {
				t.Fatal(s.evidence)
			}
		})
	}
}

func TestMissingProgram(t *testing.T) {
	for _, where := range []string{"probe", "stage"} {
		t.Run(where, func(t *testing.T) {
			f := setup(t)
			if where == "probe" {
				f.m.EnvProbes[0].Argv[0] = "unavailable-tool-xyz"
			} else {
				f.adapter("true")
				f.m.Steps[1].Pipeline[0][0] = "unavailable-tool-xyz"
			}
			f.refuse("missing_program")
		})
	}
}

func TestNonzeroKeepsStderr(t *testing.T) {
	f := setup(t)
	f.body("echo problem >&2; exit 17")
	f.adapter("true")
	r := f.run("failed")
	if len(r.Steps) != 1 || *r.Steps[0].Stages[0].ExitCode != 17 || read(t, f.file(r, "logs/step.core.0.stderr")) != "problem\n" {
		t.Fatal(r)
	}
}

func TestPipelineEarlyFailure(t *testing.T) {
	f := setup(t)
	f.body("echo hello; exit 9")
	f.m.Steps[0].Pipeline = append(f.m.Steps[0].Pipeline, []string{"/bin/sh", "-c", "cat"})
	r := f.run("failed")
	s := r.Steps[0].Stages
	if len(s) != 2 || *s[0].ExitCode != 9 || *s[1].ExitCode != 0 || read(t, f.file(r, "outputs/"+result)) != "hello\n" {
		t.Fatal(s)
	}
}

func TestStepTimeoutKillsGrandchild(t *testing.T) {
	f := setup(t)
	f.m.Steps[0].TimeoutSeconds = 1
	f.adapter("true")
	f.body(`/bin/sh -c 'sleep 1.4; echo survived >&2' & wait`)
	f.m.Steps[0].Pipeline = append(f.m.Steps[0].Pipeline, []string{"/bin/sh", "-c", "sleep 8"})
	r := f.run("timed_out")
	if len(r.Steps) != 1 || !r.Steps[0].TimedOut || len(r.Steps[0].Stages) != 2 {
		t.Fatal(r)
	}
	for _, stage := range r.Steps[0].Stages {
		if stage.ExitCode == nil || *stage.ExitCode != -1 {
			t.Fatal(stage)
		}
	}
	time.Sleep(650 * time.Millisecond)
	if read(t, f.file(r, "logs/step.core.0.stderr")) != "" {
		t.Fatal("descendant survived")
	}
}

func TestProbeTimeoutContinues(t *testing.T) {
	f := setup(t)
	f.m.EnvProbes[0].TimeoutSeconds = 1
	f.m.EnvProbes[0].Argv[2] = "sleep 8"
	r := f.run("succeeded")
	if !r.EnvProbes[0].TimedOut || len(r.Steps) != 1 {
		t.Fatal(r)
	}
}

func TestChangedWorkFiles(t *testing.T) {
	for name, cmd := range map[string]string{
		"rewrite_next_script": "echo other > bin/next.sh",
		"prewrite_output":     "mkdir later; echo x > later/log",
		"rewrite_self":        "echo changed > bin/calc.sh",
		"fifo":                "rm data/in.csv; mkfifo data/in.csv",
		"stdout_parent_link":  "ln -s ../../other later",
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			if name == "fifo" {
				fifo(t, filepath.Join(f.external, "probe"))
			}
			f.body(cmd)
			f.adapter("true")
			if name == "rewrite_next_script" {
				write(t, f.src("bin/next.sh"), "echo before")
				f.m.Files = append(f.m.Files, Source{Role: "script", Path: "bin/next.sh", SHA256: sum("echo before")})
				f.m.Steps[1].Pipeline[0] = []string{"/bin/sh", "bin/next.sh"}
			}
			r := f.run("failed")
			if len(r.Steps) > 1 && len(r.Steps[1].Stages) > 0 {
				t.Fatal("next executed")
			}
			if read(t, f.file(r, "evidence/files/"+script)) != read(t, f.src(script)) {
				t.Fatal("evidence overwritten")
			}
			if name == "rewrite_self" && (len(r.Steps[0].After) == 0 || r.Steps[0].After[0].AfterSHA256 != sum("changed\n")) {
				t.Fatal(r.Steps)
			}
			absent(t, filepath.Join(f.external, "log"))
		})
	}
}

func TestCollectRejectsNonRegular(t *testing.T) {
	for name, cmd := range map[string]string{"symlink": "ln -s data/in.csv generated", "directory": "mkdir generated", "fifo": "mkfifo generated", "missing": "true"} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			if name == "fifo" {
				fifo(t, filepath.Join(f.external, "probe"))
			}
			f.m.Steps[0].Outputs = []string{"generated"}
			f.body(cmd)
			r := f.run("failed")
			if len(r.Outputs) != 2 || r.Outputs[1].Error == "" {
				t.Fatal(r.Outputs)
			}
			absent(t, f.file(r, "outputs/generated"))
		})
	}
}

func TestWorkDirectoryReplaced(t *testing.T) {
	for _, mode := range []string{"before_original", "before_probe", "before_cleanup"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			marker := filepath.Join(f.external, "started")
			t.Setenv("TEST_MARKER", marker)
			const replace = "here=$PWD; mv \"$here\" \"$here.old\" && mkdir \"$here\" && echo keep > \"$here/sentinel\""
			switch mode {
			case "before_original":
				f.r.beforeOriginal = func(work *os.Root) {
					name := work.Name()
					must(t, os.Rename(name, name+".old"))
					write(t, filepath.Join(name, script), "echo started > \"$TEST_MARKER\"")
					write(t, filepath.Join(name, "sentinel"), "keep\n")
				}
			case "before_probe":
				f.m.EnvProbes[0].Argv[2] = replace
				f.m.EnvProbes = append(f.m.EnvProbes, Probe{Name: "second", Argv: []string{"/bin/sh", "-c", "echo started > \"$TEST_MARKER\""}, TimeoutSeconds: 8})
			case "before_cleanup":
				f.adapter(replace)
			}
			f.save()
			r := f.checkRecord("failed", "")
			absent(t, marker)
			if mode == "before_original" && (len(r.Steps) != 1 || len(r.Steps[0].Stages) != 0 || r.Steps[0].Error == "") {
				t.Fatal(r.Steps)
			}
			if mode == "before_probe" && (len(r.EnvProbes) != 1 || len(r.Steps) != 0) {
				t.Fatal(r.EnvProbes, r.Steps)
			}
			sentinel := filepath.Join(f.runs, ".work-"+r.RunID, "sentinel")
			if len(r.Errors) == 0 || read(t, sentinel) != "keep\n" {
				t.Fatal(r.Errors)
			}
			f.r = runner{}
			f.m.Steps = f.m.Steps[:1]
			f.m.EnvProbes = f.m.EnvProbes[:1]
			f.m.EnvProbes[0].Argv[2] = "echo ready"
			if f.run("succeeded").RunID == r.RunID || read(t, sentinel) != "keep\n" {
				t.Fatal("retry reused work directory")
			}
		})
	}
}

func TestWorkMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, file, data string
		valid            bool
	}{
		{"paired", "._estimate.R", appleSample, true},
		{"finder", ".DS_Store", finderSample, true},
		{"orphan", "._orphan", appleSample, false},
		{"wrong_magic", "._estimate.R", "x", false},
		{"bad_finder", ".DS_Store", "x", false},
		{"directory", "._dir/plain", "x", false},
		{"empty_directory", "._dir", "", false},
		{"symlink", ".DS_Store", "", false},
		{"case_mismatch", "._Estimate.R", appleSample, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			write(t, f.src("estimate.R"), finderSample)
			f.m.Files = append(f.m.Files, Source{Path: "estimate.R", Role: "support", SHA256: sum(finderSample)})
			f.r.beforeOriginal = func(work *os.Root) {
				switch tc.name {
				case "empty_directory":
					must(t, work.Mkdir(tc.file, 0700))
					return
				case "directory":
					must(t, work.Mkdir("._dir", 0700))
				case "symlink":
					must(t, work.Symlink("estimate.R", tc.file))
					return
				case "case_mismatch":
					if _, err := work.Lstat("._estimate.R"); err == nil {
						must(t, work.Remove("._estimate.R"))
					}
				}
				must(t, work.WriteFile(tc.file, []byte(tc.data), 0600))
			}
			if tc.valid {
				r := f.run("succeeded")
				if len(r.UndeclaredFiles) != 0 || len(r.Outputs) != 1 || r.Outputs[0].Path != result {
					t.Fatal(r)
				}
				return
			}
			r := f.run("failed")
			if len(r.Steps[0].Stages) != 0 || !slices.Contains(r.UndeclaredFiles, tc.file) {
				t.Fatal(r.UndeclaredFiles)
			}
		})
	}
}

func TestWorkMetadataAfterOriginal(t *testing.T) {
	f := setup(t)
	f.body("printf '\\000\\005\\026\\007' > out/._r.txt; printf '\\000\\000\\000\\001Bud1' > .DS_Store; echo result")
	r := f.run("succeeded")
	if len(r.UndeclaredFiles) != 0 || len(r.Outputs) != 1 || r.Outputs[0].Path != result {
		t.Fatal(r)
	}
}

func TestPreexistingUndeclared(t *testing.T) {
	for _, p := range []string{"extra", "._scratch/generated.sh", "._hidden", ".DS_Store"} {
		t.Run(p, func(t *testing.T) {
			f := setup(t)
			f.r.beforeOriginal = func(work *os.Root) {
				must(t, work.MkdirAll(filepath.Dir(p), 0700))
				must(t, work.WriteFile(p, []byte("x"), 0600))
			}
			r := f.run("failed")
			if len(r.Steps[0].Stages) != 0 || !slices.Contains(r.UndeclaredFiles, p) {
				t.Fatal(r.Steps)
			}
		})
	}
}

func TestGeneratedScriptAndScratch(t *testing.T) {
	t.Run("metadata_directory", func(t *testing.T) {
		f := setup(t)
		f.body("mkdir ._scratch; echo 'echo executed' > ._scratch/generated.sh; echo ._scratch/generated.sh")
		f.m.Steps[0].Pipeline = append(f.m.Steps[0].Pipeline, []string{"/bin/sh", "-c", "read p; /bin/sh \"$p\""})
		r := f.run("failed")
		if !slices.Contains(r.UndeclaredFiles, "._scratch/generated.sh") || read(t, f.file(r, "outputs/"+result)) != "executed\n" {
			t.Fatal(r.UndeclaredFiles)
		}
	})
	f := setup(t)
	f.body("echo 'echo executed' > generated.sh; echo generated.sh; touch scratch")
	f.m.Steps[0].Pipeline = append(f.m.Steps[0].Pipeline, []string{"/bin/sh", "-c", "read p; /bin/sh \"$p\""})
	r := f.run("failed")
	if !slices.Contains(r.UndeclaredFiles, "generated.sh") || !slices.Contains(r.UndeclaredFiles, "scratch") || read(t, f.file(r, "outputs/"+result)) != "executed\n" {
		t.Fatal(r)
	}
	for _, entry := range r.Inventory {
		if strings.Contains(entry.Path, "scratch") {
			t.Fatal(entry)
		}
	}
}

func TestPriorOutputChanged(t *testing.T) {
	for name, cmd := range map[string]string{"modify": "echo bad > out/r.txt", "delete": "rm out/r.txt", "replace": "rm out/r.txt; ln -s ../data/in.csv out/r.txt", "same_bytes": "cp out/r.txt replacement; mv replacement out/r.txt"} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.adapter(cmd)
			r := f.run("failed")
			if len(r.Steps[1].After) == 0 || r.Steps[1].After[0].Path != result || read(t, f.file(r, "outputs/"+result)) != "hello\n" {
				t.Fatal(r)
			}
		})
	}
}

func TestParentSwappedBeforeCreate(t *testing.T) {
	f := setup(t)
	triggered := false
	f.r.beforeCreate = func(root *os.Root, p string) {
		if p == result {
			triggered = true
			must(t, root.Remove("out"))
			must(t, root.Symlink(f.external, "out"))
		}
	}
	f.run("failed")
	if !triggered {
		t.Fatal("hook missed")
	}
	absent(t, filepath.Join(f.external, "r.txt"))
}

func TestRunLogsReplaced(t *testing.T) {
	f := setup(t)
	f.adapter(`for d in "$1"/.tmp-*; do mv "$d/logs" "$d/saved"; ln -s "$2" "$d/logs"; done`)
	f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", f.runs, f.external)
	f.adapter("echo wrong")
	f.m.Steps[2].Name = "last"
	f.m.Steps[2].Stdout = ptr("final")
	r := f.run("failed")
	entries, e := os.ReadDir(f.external)
	must(t, e)
	if len(entries) > 0 || len(r.Steps) == 3 && len(r.Steps[2].Stages) > 0 {
		t.Fatal(r)
	}
}

func TestEvidenceChanged(t *testing.T) {
	for _, p := range []string{"outputs/" + result, "evidence/files/" + input} {
		t.Run(p, func(t *testing.T) {
			f := setup(t)
			f.adapter(`for d in "$1"/.tmp-*; do echo edited > "$d/$2"; done`)
			f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", f.runs, p)
			r := f.run("failed")
			if len(r.EvidenceChanged) != 1 {
				t.Fatal(r.EvidenceChanged)
			}
			c := r.EvidenceChanged[0]
			if c.Path != p || c.BeforeSHA256 == "" || c.BeforeSHA256 == c.AfterSHA256 || c.AfterSHA256 != sum("edited\n") {
				t.Fatal(c)
			}
			for _, entry := range r.Inventory {
				if entry.Path == p && entry.SHA256 != c.AfterSHA256 {
					t.Fatal(entry)
				}
			}
		})
	}
}

func TestOriginalChanged(t *testing.T) {
	for _, p := range []string{input, old} {
		t.Run(p, func(t *testing.T) {
			f := setup(t)
			f.adapter("echo altered > \"$1\"")
			f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", f.src(p))
			r := f.run("succeeded")
			if len(r.OriginalsUnchanged) != 1 || r.OriginalsUnchanged[0].Path != p || r.OriginalsUnchanged[0].AfterSHA256 != sum("altered\n") {
				t.Fatal(r.OriginalsUnchanged)
			}
		})
	}
}

func TestAdapterPreflight(t *testing.T) {
	for name, cmd := range map[string]string{
		"existing_product": "mkdir nextdir; echo present > nextdir/file",
		"linked_parent":    "ln -s ../../other nextdir",
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.adapter(cmd)
			f.adapter("echo should-not-run")
			f.m.Steps[2].Name = "last"
			f.m.Steps[2].Stdout = ptr("nextdir/file")
			r := f.run("failed")
			if len(r.Steps) != 3 || len(r.Steps[2].Stages) > 0 || r.Steps[2].Previous != "next" || !strings.Contains(r.Steps[2].Error, "nextdir") {
				t.Fatal(r.Steps)
			}
			absent(t, filepath.Join(f.external, "file"))
		})
	}
}

func TestBeforeStepChanges(t *testing.T) {
	f := setup(t)
	f.adapter("echo should-not-run")
	var work *os.Root
	f.r.beforeOriginal = func(r *os.Root) { work = r }
	f.r.beforeCreate = func(_ *os.Root, p string) {
		if p == "outputs/"+result {
			must(t, work.WriteFile(script, []byte("changed"), 0600))
		}
	}
	r := f.run("failed")
	next := r.Steps[1]
	if next.Previous != "core" || len(next.Stages) != 0 || len(next.Before) != 1 || next.Before[0].AfterSHA256 != sum("changed") {
		t.Fatal(r.Steps)
	}
}

func TestEvidenceFIFO(t *testing.T) {
	f := setup(t)
	fifo(t, filepath.Join(f.external, "probe"))
	f.adapter(`for d in "$1"/.tmp-*; do p="$d/evidence/files/data/in.csv"; rm "$p"; mkfifo "$p"; done`)
	f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", f.runs)
	r := f.run("failed")
	if len(r.EvidenceChanged) != 1 || r.EvidenceChanged[0].Error == "" {
		t.Fatal(r.EvidenceChanged)
	}
}

func TestOutputOnlyAndProbeNonzero(t *testing.T) {
	f := setup(t)
	f.m.EnvProbes[0].Argv[2] = "echo probe-error >&2; exit 19"
	f.m.Steps[0].Stdout = nil
	f.m.Steps[0].Outputs = []string{result}
	f.body("echo result > out/r.txt")
	r := f.run("succeeded")
	if *r.EnvProbes[0].ExitCode != 19 || read(t, f.file(r, "outputs/"+result)) != "result\n" {
		t.Fatal(r)
	}
}
