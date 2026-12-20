package baseline

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const synthetic = `{
 "schema":"ariadne.baseline/v1","study":"風速","synthetic":true,"confirmation":null,
 "target":{"label":"合成<&>\t\n","term":"坡度"},"spec":{"sample":"群","model":"線","parameters":"甲"},
 "files":[{"role":"script","path":"bin/calc.sh","sha256":""},{"role":"input","path":"data/in.csv","sha256":"","rows":{"format":"csv"}}],
 "env_probes":[{"name":"tool","argv":["/bin/sh","-c","echo ready"],"timeout_seconds":8}],
 "steps":[{"name":"core","role":"original","workdir":".","pipeline":[["/bin/sh","bin/calc.sh"]],"stdout":"out/r.txt","outputs":[],"timeout_seconds":8}],
 "extract":{"block":{"file":"out/r.txt","start":"^open","start_occurrence":1,"end":"^stop","require":["x"]},
 "estimate":{"occurrence":1,"term_field":4,"estimate_field":5,"se_field":6},
 "n":{"line":"^count","occurrence":1,"field":4},"fit":[{"name":"score","line":"^fit","occurrence":1,"field":4,"tolerance_abs":"0"}],"sample":null},
 "tolerance":{"estimate_abs":".04","se_abs":"8e-4","block_abs":"0"},
 "reference":{"kind":"output","files":{"out/r.txt":"old/result"},"sample_file":null,"spec":null,
 "commands":{},"file_sha256":{},"env":{"tool":"ready"},"values":null,"image":null}
}`

const script = "bin/calc.sh"
const input = "data/in.csv"
const result = "out/r.txt"
const old = "old/result"
const receiptPath = "RECEIPTS.jsonl"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func read(t *testing.T, p string) string {
	t.Helper()
	b, e := os.ReadFile(p)
	must(t, e)
	return string(b)
}

func write(t *testing.T, p, s string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(p), 0700))
	must(t, os.WriteFile(p, []byte(s), 0600))
}

func absent(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected absent %s: %v", p, err)
	}
}

func fifo(t *testing.T, p string) {
	t.Helper()
	err := syscall.Mkfifo(p, 0600)
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
		t.Skipf("test volume does not support FIFO creation: %v", err)
	}
	must(t, err)
}

func requireHardLinks(t *testing.T) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "probe")
	write(t, p, "data")
	err := os.Link(p, p+".link")
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
		t.Skipf("test volume does not support hard links: %v", errors.Unwrap(err))
	}
	must(t, err)
}

func makeUnreadable(t *testing.T, p string) {
	t.Helper()
	must(t, os.Chmod(p, 0))
	if _, err := os.ReadFile(p); err == nil {
		t.Skipf("test volume permits reading after chmod 000")
	} else if !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
}

type fixture struct {
	t                              *testing.T
	root, runs, manifest, external string
	m                              Manifest
	r                              runner
}

func setup(t *testing.T) *fixture {
	base := t.TempDir()
	f := &fixture{t: t, root: filepath.Join(base, "study"), runs: filepath.Join(base, "runs"), external: filepath.Join(base, "other")}
	f.manifest = f.src("study.json")
	must(t, os.MkdirAll(f.external, 0700))
	must(t, json.Unmarshal([]byte(synthetic), &f.m))
	f.body("echo hello")
	data := "a,b\r\n\"cold\r\nsnap\",8\r\nwarm,9\r\n"
	write(t, f.src(input), data)
	f.m.Files[1].SHA256 = sum(data)
	write(t, f.src(old), "previous")
	return f
}

func (f *fixture) src(p string) string { return filepath.Join(f.root, p) }
func (f *fixture) ledger() string      { return filepath.Join(f.runs, receiptPath) }
func (f *fixture) body(s string)       { write(f.t, f.src(script), s); f.m.Files[0].SHA256 = sum(s) }
func (f *fixture) adapter(s string) {
	f.m.Steps = append(f.m.Steps, Step{Name: "next", Role: "adapter", Workdir: ".", Pipeline: [][]string{{"/bin/sh", "-c", s}}, Stdout: ptr("later/log"), Outputs: []string{}, TimeoutSeconds: 8})
}

func ptr(s string) *string { return &s }
func (f *fixture) photo() {
	f.m.Extract = nil
	f.m.Tolerance = nil
	f.m.Steps = []Step{}
	must(f.t, json.Unmarshal([]byte(`{"kind":"transcribed","values":{"estimate":"-7.8"},"image":"photo"}`), &f.m.Reference))
	f.m.Reference.Files = nil
	f.m.Reference.Env = nil
	write(f.t, f.src("photo"), "pixels")
}

func (f *fixture) save() {
	b, e := json.Marshal(f.m)
	must(f.t, e)
	write(f.t, f.manifest, string(b))
}

func (f *fixture) invoke(code int) string {
	f.t.Helper()
	start := time.Now()
	line, got, err := f.r.run(f.manifest, f.runs)
	if got != code || (line == "") != (err != nil) {
		f.t.Fatalf("want exit %d got %d, %q %v", code, got, line, err)
	}
	if time.Since(start) > 5*time.Second {
		f.t.Fatal("operation exceeded five seconds")
	}
	return line
}

func (f *fixture) noRecord() {
	f.t.Helper()
	if f.invoke(2) != "" {
		f.t.Fatal("unexpected run")
	}
	entries, e := os.ReadDir(f.runs)
	if e != nil && !os.IsNotExist(e) {
		f.t.Fatal(e)
	}
	for _, x := range entries {
		if strings.HasPrefix(x.Name(), ".tmp-") || strings.HasPrefix(x.Name(), ".work-") {
			f.t.Fatal(x.Name())
		}
		if x.IsDir() {
			absent(f.t, filepath.Join(f.runs, x.Name(), "run.json"))
		}
	}
}

func (f *fixture) check(status, kind string) *Record {
	f.t.Helper()
	rec := f.checkRecord(status, kind)
	absent(f.t, filepath.Join(f.runs, ".work-"+rec.RunID))
	return rec
}

func (f *fixture) checkRecord(status, kind string) *Record {
	f.t.Helper()
	code := map[string]int{"refused": 2, "failed": 1, "timed_out": 1}[status]
	fields := strings.Fields(f.invoke(code))
	if len(fields) != 4 || fields[0] != "run" || fields[2] != "sha256" {
		f.t.Fatalf("bad summary %q", fields)
	}
	dir := filepath.Join(f.runs, fields[1])
	data := read(f.t, filepath.Join(dir, "run.json"))
	var rec Record
	must(f.t, json.Unmarshal([]byte(data), &rec))
	if rec.Schema != "ariadne.run/v1" || rec.RunID != fields[1] || sum(data) != fields[3] || rec.Status != status || rec.ManifestSHA256 != sum(read(f.t, filepath.Join(dir, "manifest.json"))) {
		f.t.Fatalf("want %s: %s", status, data)
	}
	if kind != "" && (rec.Refusal == nil || rec.Refusal.Kind != kind || len(rec.Steps) != 0 || len(rec.EnvProbes) != 0) {
		f.t.Fatalf("want %s without execution: %s", kind, data)
	}
	lines := strings.Split(strings.TrimSpace(read(f.t, f.ledger())), "\n")
	var receipt map[string]string
	must(f.t, json.Unmarshal([]byte(lines[len(lines)-1]), &receipt))
	if receipt["type"] != "run" || receipt["run_id"] != rec.RunID || receipt["run_json_sha256"] != sum(data) || receipt["manifest_sha256"] != rec.ManifestSHA256 || receipt["status"] != status || receipt["ended_at"] != rec.EndedAt {
		f.t.Fatal(receipt)
	}
	return &rec
}

func (f *fixture) run(status string) *Record { f.t.Helper(); f.save(); return f.check(status, "") }
func (f *fixture) refuse(kind string) *Record {
	f.t.Helper()
	f.save()
	return f.check("refused", kind)
}

func (f *fixture) file(r *Record, p string) string { return filepath.Join(f.runs, r.RunID, p) }

const appleSample = "\x00\x05\x16\x07extra"
const finderSample = "\x00\x00\x00\x01Bud1extra"

func TestOpenRegularReplacement(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer root.Close()
	d := destination{Root: root}
	must(t, d.write("original", []byte("same")))
	must(t, d.write("other", []byte("same")))
	f, _, err := openRegularChecked(root, "original", func() {
		must(t, root.Rename("other", "original"))
	})
	if f != nil {
		f.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "expected same regular file") {
		t.Fatalf("same-content replacement between Lstat and open was not rejected: %v", err)
	}
}

func TestSuccessInventoryCSVAndSeparateWork(t *testing.T) {
	f := setup(t)
	f.body("pwd; cat data/in.csv")
	r := f.run("succeeded")
	got := read(t, f.file(r, "outputs/"+result))
	parent, err := filepath.EvalSymlinks(f.runs)
	must(t, err)
	want := filepath.Join(parent, ".work-"+r.RunID) + "\n" + read(t, f.src(input))
	if got != want || r.Files[1].Rows == nil || *r.Files[1].Rows != 2 {
		t.Fatal(got, r.Files)
	}
	if read(t, f.file(r, "logs/probe.tool.stdout")) != "ready\n" || len(r.Outputs) != 1 || r.Outputs[0].SHA256 != sum(got) {
		t.Fatal(r)
	}
	inv := map[string]string{}
	for _, i := range r.Inventory {
		inv[i.Path] = i.SHA256
	}
	dir := f.file(r, "")
	write(t, filepath.Join(dir, "._run.json"), appleSample)
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		name, e := filepath.Rel(dir, p)
		must(t, e)
		if name == "run.json" || filesystemMetadata(root, name) {
			return nil
		}
		if inv[name] != sum(read(t, p)) {
			t.Fatal(name)
		}
		delete(inv, name)
		return nil
	}))
	if len(inv) > 0 {
		t.Fatal(inv)
	}
}

func TestInventoryMetadata(t *testing.T) {
	for _, tc := range []struct{ name, file, data string }{
		{"valid", "", ""},
		{"orphan", "._sidecar", appleSample},
		{"wrong_magic", "._manifest.json", "x"},
		{"bad_finder", ".DS_Store", "x"},
		{"directory", "._scratch/report", "x"},
		{"empty_directory", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := complete(t)
			f.r.beforeCreate = func(archive *os.Root, name string) {
				if name != "logs/probe.tool.stdout" {
					return
				}
				must(t, archive.WriteFile("._manifest.json", []byte(appleSample), 0600))
				must(t, archive.WriteFile(".DS_Store", []byte(finderSample), 0600))
				if tc.name == "directory" || tc.name == "empty_directory" {
					must(t, archive.Mkdir("._scratch", 0700))
				}
				if tc.file != "" {
					must(t, archive.WriteFile(tc.file, []byte(tc.data), 0600))
				}
			}
			want := "succeeded"
			if tc.name != "valid" {
				want = "failed"
			}
			r := f.run(want)
			if tc.file != "" && (!slices.Contains(r.Inventory, Entry{tc.file, sum(tc.data)}) ||
				!slices.ContainsFunc(r.EvidenceChanged, func(c Change) bool { return c.Path == tc.file })) {
				t.Fatal(r.Inventory, r.EvidenceChanged)
			}
			for _, e := range r.Inventory {
				if e.Path != tc.file && (e.Path == ".DS_Store" || e.Path == "._manifest.json") {
					t.Fatal(e)
				}
			}
			dir := f.file(r, "")
			if tc.name == "directory" || tc.name == "empty_directory" {
				if c := compareTest(t, dir); c.Runs != "fail" || c.Reproduced {
					t.Fatal(c)
				}
				parent := filepath.Join(dir, "._scratch")
				if tc.name == "directory" {
					write(t, filepath.Join(parent, "extra"), "new")
					rejectBoth(t, dir, "清冊以外的檔案")
					must(t, os.Remove(filepath.Join(parent, "extra")))
					write(t, filepath.Join(dir, tc.file), "edited")
					rejectBoth(t, dir, "清冊雜湊不符")
				} else {
					must(t, os.Remove(parent))
					rejectBoth(t, dir, "._scratch")
				}
			}
			if tc.name == "valid" {
				if !compareTest(t, dir).Reproduced {
					t.Fatal("metadata affected comparison")
				}
				must(t, Accept(dir, "synthetic", "", nil))
				compareTest(t, dir)
			}
		})
	}
}

func TestTranscribedNoSteps(t *testing.T) {
	for _, mode := range []string{"image_only", "with_sources"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			f.photo()
			if mode == "image_only" {
				f.m.Files = []Source{}
				f.m.EnvProbes = []Probe{}
			}
			r := f.run("not_run")
			if read(t, f.file(r, "evidence/reference/photo")) != "pixels" || len(r.Steps) != 0 ||
				len(r.Files) != len(f.m.Files) || len(r.EnvProbes) != len(f.m.EnvProbes) {
				t.Fatal(r)
			}
		})
	}
}

func TestHashMismatchAll(t *testing.T) {
	f := setup(t)
	write(t, f.src(input), "X"+read(t, f.src(input))[1:])
	write(t, f.src(script), "Echo hello")
	r := f.refuse("hash_mismatch")
	if !slices.Contains(r.Refusal.Paths, input) || !slices.Contains(r.Refusal.Paths, script) {
		t.Fatal(r.Refusal)
	}
}

func TestSourceUnreadable(t *testing.T) {
	for _, p := range []string{input, script, old, "photo"} {
		for _, why := range []string{"missing", "unreadable", "fifo"} {
			t.Run(p+"/"+why, func(t *testing.T) {
				f := setup(t)
				if p == "photo" {
					f.photo()
				}
				file := f.src(p)
				if why == "unreadable" {
					makeUnreadable(t, file)
				} else {
					must(t, os.Remove(file))
					if why == "fifo" {
						fifo(t, file)
					}
				}
				r := f.refuse("source_unreadable")
				if !slices.Contains(r.Refusal.Paths, p) || len(r.Files) == 0 {
					t.Fatal(r)
				}
			})
		}
	}
}

func TestPreflight(t *testing.T) {
	for name, change := range map[string]func(*fixture){
		"missing_manifest":    func(f *fixture) { must(f.t, os.Remove(f.manifest)) },
		"unreadable_manifest": func(f *fixture) { makeUnreadable(f.t, f.manifest) },
		"fifo_manifest":       func(f *fixture) { must(f.t, os.Remove(f.manifest)); fifo(f.t, f.manifest) },
		"runs_inside":         func(f *fixture) { f.runs = f.src("nested") },
		"runs_equal":          func(f *fixture) { f.runs = f.root },
		"runs_contains":       func(f *fixture) { f.runs = filepath.Dir(f.root) },
		"runs_symlink":        func(f *fixture) { must(f.t, os.Symlink(f.root, f.runs)); f.runs = filepath.Join(f.runs, "sub") },
		"runs_readonly": func(f *fixture) {
			must(f.t, os.Mkdir(f.runs, 0500))
			f.t.Cleanup(func() { os.Chmod(f.runs, 0700) })
			if err := os.WriteFile(filepath.Join(f.runs, "probe"), nil, 0600); err == nil {
				f.t.Skipf("test volume permits writing in a mode 0500 directory")
			} else if !errors.Is(err, fs.ErrPermission) {
				f.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.save()
			change(f)
			f.noRecord()
			if strings.Contains(name, "runs_") {
				absent(t, f.ledger())
			}
		})
	}
}

func TestRunsUnicodeOverlap(t *testing.T) {
	for _, mode := range []string{"same", "new_child", "existing_child", "new_descendant", "contains"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			base := filepath.Dir(f.root)
			named := filepath.Join(base, "\u00e9")
			alias := filepath.Join(base, "e\u0301")
			study := named
			if mode == "contains" {
				must(t, os.Mkdir(named, 0700))
				study = filepath.Join(named, "study")
			}
			must(t, os.Rename(f.root, study))
			// The directory stream can return a different Unicode spelling on
			// exFAT. Restore an ASCII name before TempDir's recursive cleanup.
			t.Cleanup(func() { must(t, os.Rename(named, filepath.Join(base, "cleanup"))) })
			a, err := os.Stat(named)
			must(t, err)
			b, err := os.Stat(alias)
			if os.IsNotExist(err) || err == nil && !os.SameFile(a, b) {
				t.Skip("test volume does not equate composed and decomposed Unicode names")
			}
			must(t, err)
			f.root, f.runs = study, alias
			f.manifest = f.src("study.json")
			f.save()
			switch mode {
			case "new_child":
				f.runs = filepath.Join(alias, "new")
			case "existing_child":
				f.runs = filepath.Join(alias, "data")
			case "new_descendant":
				f.runs = filepath.Join(alias, "data", "new", "runs")
			}
			f.noRecord()
			absent(t, f.ledger())
			absent(t, f.src("new"))
			absent(t, f.src("data/new"))
		})
	}
}

func TestUnsafeReceipt(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "fifo", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			must(t, os.Mkdir(f.runs, 0700))
			original := read(t, f.src(input))
			marker := filepath.Join(f.external, "executed")
			f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", `echo y > "$1"`, "sh", marker}
			switch kind {
			case "symlink":
				must(t, os.Symlink(f.src(input), f.ledger()))
			case "directory":
				must(t, os.Mkdir(f.ledger(), 0700))
			case "fifo":
				fifo(t, f.ledger())
			case "hardlink":
				requireHardLinks(t)
				must(t, os.Link(f.src(input), f.ledger()))
			}
			f.save()
			f.noRecord()
			absent(t, marker)
			if read(t, f.src(input)) != original {
				t.Fatal("source changed")
			}
		})
	}
}

func TestReceiptsAndRerun(t *testing.T) {
	for name, prefix := range map[string]string{
		"truncated":       `{"truncated":`,
		"missing_newline": `{"prior":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			write(t, f.ledger(), prefix)
			a := f.run("succeeded")
			f.body("echo again")
			b := f.run("succeeded")
			lines := strings.Split(read(t, f.ledger()), "\n")
			if len(lines) != 5 || lines[0] != prefix || !json.Valid([]byte(lines[1])) || !json.Valid([]byte(lines[3])) || a.RunID == b.RunID {
				t.Fatal(lines)
			}
			if read(t, f.file(a, "evidence/files/"+script)) != "echo hello" || read(t, f.file(b, "evidence/files/"+script)) != "echo again" {
				t.Fatal("snapshot lost")
			}
		})
	}
}

func TestReceiptFailureRecovery(t *testing.T) {
	for _, mode := range []string{"append", "renamed", "replaced", "short", "sync"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			f.save()
			switch mode {
			case "append", "short":
				f.r.writeReceipt = func(file *os.File, line []byte) (int, error) {
					var v map[string]string
					must(t, json.Unmarshal(line, &v))
					absent(t, filepath.Join(f.runs, v["run_id"]))
					if mode == "short" {
						return file.Write(line[:7])
					}
					return 0, errors.New("injected")
				}
			case "sync":
				f.r.syncReceipt = func(*os.File) error { return errors.New("injected") }
			default:
				cmd := "mv \"$1\" \"$1.old\""
				if mode == "replaced" {
					cmd += "; echo other > \"$1\""
				}
				f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", cmd, "sh", f.ledger()}
				f.save()
			}
			if f.invoke(2) != "" {
				t.Fatal("published")
			}
			entries, e := os.ReadDir(f.runs)
			must(t, e)
			var id string
			for _, entry := range entries {
				if entry.IsDir() {
					if !strings.HasPrefix(entry.Name(), ".tmp-") {
						t.Fatal(entry)
					}
					id = strings.TrimPrefix(entry.Name(), ".tmp-")
				}
			}
			if id == "" {
				t.Fatal("expected incomplete run")
			}
			f.r = runner{}
			f.m.EnvProbes = nil
			f.m.Reference.Env = nil
			if f.run("succeeded").RunID == id {
				t.Fatal("reused id")
			}
		})
	}
}

func TestLedgerLocalSymlink(t *testing.T) {
	f := setup(t)
	p := filepath.Join(f.runs, "other")
	write(t, p, "unchanged")
	must(t, os.Symlink("other", f.ledger()))
	f.save()
	f.noRecord()
	if read(t, p) != "unchanged" {
		t.Fatal("followed ledger symlink")
	}
}

func TestReceiptReadback(t *testing.T) {
	for _, mode := range []string{"before_publish", "corrupt", "hardlink", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			if mode == "hardlink" {
				requireHardLinks(t)
			}
			called := false
			f.r.syncReceipt = func(file *os.File) error {
				called = true
				if err := file.Sync(); err != nil {
					return err
				}
				data := read(t, f.ledger())
				var line map[string]string
				must(t, json.Unmarshal([]byte(data), &line))
				id := line["run_id"]
				absent(t, filepath.Join(f.runs, id))
				if sum(read(t, filepath.Join(f.runs, ".tmp-"+id, "run.json"))) != line["run_json_sha256"] {
					t.Fatal("wrong digest")
				}
				switch mode {
				case "corrupt":
					write(t, f.ledger(), strings.Replace(data, "run_id", "run_ix", 1))
				case "hardlink":
					must(t, os.Link(f.ledger(), f.ledger()+".also"))
				case "redirect":
					must(t, os.Rename(f.ledger(), f.ledger()+".old"))
					must(t, os.Symlink(receiptPath+".old", f.ledger()))
				}
				return nil
			}
			if mode == "before_publish" {
				f.run("succeeded")
			} else {
				f.save()
				if f.invoke(2) != "" {
					t.Fatal("published on failed readback")
				}
			}
			if !called {
				t.Fatal("missing sync")
			}
		})
	}
}

func TestSourceAndManifestLinks(t *testing.T) {
	for _, mode := range []string{"denied", "restored", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			const alias = "data/alias"
			blocked := f.src("data/blocked")
			must(t, os.Mkdir(blocked, 0600))
			t.Cleanup(func() { os.Chmod(blocked, 0700) })
			must(t, os.Symlink("blocked/../in.csv", f.src(alias)))
			if _, err := os.ReadFile(f.src(alias)); err == nil {
				t.Skipf("test volume permits search in a mode 0600 directory")
			} else if !errors.Is(err, syscall.EACCES) {
				t.Fatalf("expected kernel to deny search, got %v", err)
			}
			f.m.Files[1].Path = alias
			marker := filepath.Join(f.external, "started")
			f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", "touch \"$1\"", "sh", marker}
			if mode != "revoked" {
				r := f.refuse("source_unreadable")
				if !slices.Contains(r.Refusal.Paths, alias) {
					t.Fatal(r.Refusal)
				}
				absent(t, marker)
				if mode == "denied" {
					return
				}
			}
			must(t, os.Chmod(blocked, 0700))
			if mode == "revoked" {
				f.adapter("chmod 600 \"$1\"")
				f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", blocked)
			}
			r := f.run("succeeded")
			if read(t, f.file(r, "evidence/files/"+alias)) != read(t, f.src(input)) {
				t.Fatal("wrong snapshot")
			}
			if mode == "revoked" {
				if len(r.OriginalsUnchanged) != 1 || r.OriginalsUnchanged[0].Path != alias || r.OriginalsUnchanged[0].Error == "" {
					t.Fatal(r.OriginalsUnchanged)
				}
			} else if len(r.OriginalsUnchanged) != 0 {
				t.Fatal(r.OriginalsUnchanged)
			}
		})
	}
	t.Run("recheck", func(t *testing.T) {
		f := setup(t)
		const alias = "data/alias"
		must(t, os.Symlink("in.csv", f.src(alias)))
		f.m.Files[1].Path = alias
		f.adapter("rm \"$1\" && ln -s in.csv/. \"$1\"")
		f.m.Steps[1].Pipeline[0] = append(f.m.Steps[1].Pipeline[0], "sh", f.src(alias))
		r := f.run("succeeded")
		if len(r.OriginalsUnchanged) != 1 || r.OriginalsUnchanged[0].Path != alias || r.OriginalsUnchanged[0].Error == "" {
			t.Fatal(r.OriginalsUnchanged)
		}
	})
	for name, target := range map[string]string{"file_parent": "in.csv/../in.csv", "file_dot": "in.csv/."} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			const alias = "data/alias"
			must(t, os.Symlink(target, f.src(alias)))
			f.m.Files[1].Path = alias
			r := f.refuse("source_unreadable")
			if !slices.Contains(r.Refusal.Paths, alias) {
				t.Fatal(r.Refusal)
			}
			absent(t, f.file(r, "evidence/files/"+alias))
		})
	}
	for _, mode := range []string{"manifest", "relative", "absolute"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			f.save()
			if mode == "manifest" {
				link := f.src("alias.json")
				must(t, os.Symlink(f.manifest, link))
				f.manifest = link
			} else {
				newFile := f.src("data/source")
				must(t, os.Rename(f.src(input), newFile))
				if mode == "relative" {
					newFile = "source"
				}
				must(t, os.Symlink(newFile, f.src(input)))
			}
			f.check("succeeded", "")
		})
	}
}

func TestUnreadableAllAndPartialEvidence(t *testing.T) {
	f := setup(t)
	for _, p := range []string{input, old} {
		must(t, os.Remove(f.src(p)))
	}
	r := f.refuse("source_unreadable")
	if len(r.Refusal.Paths) != 2 || !slices.Contains(r.Refusal.Paths, input) || !slices.Contains(r.Refusal.Paths, old) || read(t, f.file(r, "evidence/files/"+script)) != "echo hello" {
		t.Fatal(r.Refusal)
	}
}

func TestMixedSourceFailures(t *testing.T) {
	f := setup(t)
	marker := filepath.Join(f.external, "started")
	f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", "touch \"$1\"", "sh", marker}
	write(t, f.src(input), "X"+read(t, f.src(input))[1:])
	write(t, f.src(script), "Echo hello")
	must(t, os.Remove(f.src(old)))
	r := f.refuse("source_unreadable")
	if !slices.Contains(r.Refusal.Paths, old) {
		t.Fatal(r.Refusal)
	}
	for _, p := range []string{input, script} {
		if !slices.ContainsFunc(r.Errors, func(e string) bool {
			return strings.Contains(e, "hash_mismatch") && strings.Contains(e, p)
		}) {
			t.Errorf("missing hash_mismatch for %s in %v", p, r.Errors)
		}
		if read(t, f.file(r, "evidence/files/"+p)) != read(t, f.src(p)) {
			t.Fatal("snapshot lost", p)
		}
	}
	absent(t, marker)
}

func TestHashMismatchOneByteNoExecution(t *testing.T) {
	f := setup(t)
	marker := filepath.Join(f.external, "started")
	f.m.EnvProbes[0].Argv = []string{"/bin/sh", "-c", "touch \"$1\"", "sh", marker}
	write(t, f.src(input), "X"+read(t, f.src(input))[1:])
	r := f.refuse("hash_mismatch")
	if !slices.Equal(r.Refusal.Paths, []string{input}) {
		t.Fatal(r.Refusal)
	}
	absent(t, marker)
}

func ordinaryEntries(t *testing.T, dir string) []string {
	t.Helper()
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	entries, err := os.ReadDir(dir)
	must(t, err)
	var names []string
	for _, e := range entries {
		if !filesystemMetadata(root, e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestRunParentMetadata(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Mkdir(filepath.Join(dir, ".tmp-example"), 0700))
	write(t, filepath.Join(dir, receiptPath), "record")
	write(t, filepath.Join(dir, "._.tmp-example"), appleSample)
	write(t, filepath.Join(dir, "._"+receiptPath), appleSample)
	want := []string{".tmp-example", receiptPath}
	if got := ordinaryEntries(t, dir); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	write(t, filepath.Join(dir, "._orphan"), appleSample)
	write(t, filepath.Join(dir, "._"+receiptPath), "x")
	want = append(want, "._orphan", "._"+receiptPath)
	slices.Sort(want)
	if got := ordinaryEntries(t, dir); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// Simulate interruption in a separate process after a durable receipt but
// before publication. The next run must neither reuse nor repair that ID.
func TestInterruptedRecovery(t *testing.T) {
	if len(os.Args) > 2 && os.Args[len(os.Args)-3] == "--interrupted-run" {
		r := runner{syncReceipt: func(f *os.File) error {
			if err := f.Sync(); err != nil {
				return err
			}
			os.Exit(73)
			return nil
		}}
		r.run(os.Args[len(os.Args)-2], os.Args[len(os.Args)-1])
		t.Fatal("did not reach receipt sync")
	}
	f := setup(t)
	f.save()
	exe, err := os.Executable()
	must(t, err)
	child := exec.Command(exe, "-test.run=^TestInterruptedRecovery$", "--", "--interrupted-run", f.manifest, f.runs)
	var exit *exec.ExitError
	if err = child.Run(); !errors.As(err, &exit) || exit.ExitCode() != 73 {
		t.Fatalf("unexpected child result %v", err)
	}
	var line map[string]string
	must(t, json.Unmarshal([]byte(read(t, f.ledger())), &line))
	id := line["run_id"]
	entries := ordinaryEntries(t, f.runs)
	if !slices.Equal(entries, []string{".tmp-" + id, receiptPath}) {
		t.Fatal(entries)
	}
	r := f.run("succeeded")
	if r.RunID == id {
		t.Fatal("reused interrupted ID")
	}
	absent(t, filepath.Join(f.runs, id))
	if sum(read(t, filepath.Join(f.runs, ".tmp-"+id, "run.json"))) != line["run_json_sha256"] {
		t.Fatal("interrupted snapshot changed")
	}
}

func TestRefusalStartsNoPrograms(t *testing.T) {
	for _, reason := range []string{"source_unreadable", "hash_mismatch", "missing_program"} {
		t.Run(reason, func(t *testing.T) {
			f := setup(t)
			marker := filepath.Join(f.external, "invoked")
			tool := filepath.Join(f.external, "git")
			write(t, tool, "#!/bin/sh\necho invoked > \"$TEST_MARKER\"\n")
			must(t, os.Chmod(tool, 0700))
			t.Setenv("TEST_MARKER", marker)
			t.Setenv("PATH", f.external)
			switch reason {
			case "source_unreadable":
				must(t, os.Remove(f.src(old)))
			case "hash_mismatch":
				write(t, f.src(input), "changed")
			case "missing_program":
				f.m.Steps[0].Pipeline[0][0] = "unavailable"
			}
			f.refuse(reason)
			absent(t, marker)
		})
	}
}

func TestGitUnavailable(t *testing.T) {
	f := setup(t)
	t.Setenv("PATH", f.external)
	r := f.run("succeeded")
	if r.Files[0].Git != "" || len(r.Errors) == 0 || !strings.Contains(r.Errors[0], "git") {
		t.Fatal("unverified Git state treated as known")
	}
}
