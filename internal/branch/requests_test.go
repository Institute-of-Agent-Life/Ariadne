package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

func TestHTTPRequestRecovery(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"judgment", "preview", "authorization", "sweep", "adoption"} {
		for _, stage := range []string{"http-indexed", "http-published"} {
			t.Run(kind+"/"+stage, func(t *testing.T) {
				var f *fixture
				if kind == "sweep" {
					f = smallSweep(t)
				} else {
					f = setup(t, "t01", "base", nil)
				}
				const req = "stable"
				var send func(bool) (any, error)
				var cli func() (any, error)
				var path func(string, int) string
				var pattern string
				switch kind {
				case "sweep":
					send = func(bad bool) (any, error) {
						base := f.base
						if bad {
							base = "other"
						}
						return f.CreateSweepRequest(req, base, "restore", "unit")
					}
					cli = func() (any, error) { return f.CreateSweep(f.base, "restore", "unit") }
					path = func(id string, _ int) string { return "sweeps/" + id + "/sweep.json" }
					pattern = path("*", 0)
				case "judgment":
					in := JudgmentInput{Selection: f.selection(t, "c00638", "c00650"), Answers: map[string]Answer{}}
					for _, q := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
						in.Answers[q] = Answer{"undetermined", "有待核验"}
					}
					send = func(bad bool) (any, error) {
						x := in
						if bad {
							x.MissingEvidence = []string{"changed"}
						}
						return f.JudgeRequest(req, x)
					}
					cli = func() (any, error) { x := in; x.Supersedes = 1; return f.Judge(x) }
					path = judgmentPath
					pattern = "judgments/*/v*.json"
				default:
					p := f.propose(t, input(f.base, "group", f.selection(t, "c00650"), Change{Lever: "restore", Add: []string{focus}}))
					switch kind {
					case "preview":
						send = func(bad bool) (any, error) {
							id := p.ID
							if bad {
								id = "other"
							}
							return f.PreviewRequest(req, id)
						}
						cli = func() (any, error) { return f.Preview(p.ID) }
						path = func(id string, v int) string { return previewPath(id, v) + "/preview.json" }
						pattern = p.dir() + "/previews/*/preview.json"
					case "authorization":
						v, e := f.Preview(p.ID)
						must(t, e)
						items := []Item{{Proposal: p.ID, Version: v.Version}}
						send = func(bad bool) (any, error) { return f.AuthorizeRequest(req, "tester", fmt.Sprint(bad), items, 1) }
						cli = func() (any, error) { return f.Authorize("tester", "false", items, 1) }
						path = func(id string, _ int) string { return "authorizations/" + id + "/authorization.json" }
						pattern = path("*", 0)
					case "adoption":
						res := f.execute(t, f.authorize(t, p), 592)
						send = func(bad bool) (any, error) {
							by := "tester"
							if bad {
								by = "other"
							}
							return f.AdoptRequest(req, p.ID, res.Run, by)
						}
						cli = func() (any, error) { return f.Adopt(p.ID, res.Run, "tester") }
						path = func(id string, _ int) string { return "adoptions/" + id + ".json" }
						pattern = path("*", 0)
					}
				}
				count := func(want int) {
					t.Helper()
					files, e := filepath.Glob(filepath.Join(f.work, pattern))
					must(t, e)
					if kind == "adoption" {
						files = slices.DeleteFunc(files, func(name string) bool { return strings.HasPrefix(filepath.Base(name), "._") })
					}
					if len(files) != want {
						t.Fatalf("expected %d published objects, got %v", want, files)
					}
				}
				index := "http-requests/" + kind + "/" + req + ".json"
				f.interrupt = stopAt(stage)
				_, err := send(false)
				if !errors.Is(err, errStopped) {
					t.Fatalf("fault did not fire: %v", err)
				}
				rec, e := readJSON[httpIndex](f.Dispatcher.work, index)
				must(t, e)
				if rec.Complete || rec.RequestID != req || rec.Digest == "" || rec.ID == "" {
					t.Fatal(rec)
				}
				object := filepath.Join(f.work, path(rec.ID, rec.Version))
				if stage == "http-indexed" {
					count(0)
					if _, e = os.Stat(object); !os.IsNotExist(e) {
						t.Fatalf("published before index: %v", e)
					}
				} else {
					count(1)
				}
				f.reopen(t)
				if _, err = send(true); !errors.Is(err, ErrConflict) {
					t.Fatal("conflict before completion", err)
				}
				got, e := send(false)
				must(t, e)
				if string(read(t, object)) != string(encode(got)) {
					t.Fatal("wrong identity")
				}
				after, e := readJSON[httpIndex](f.Dispatcher.work, index)
				must(t, e)
				if !after.Complete || rec.ID != after.ID || rec.Version != after.Version {
					t.Fatal(after)
				}
				count(1)
				different, e := cli()
				must(t, e)
				if string(encode(different)) == string(encode(got)) {
					t.Fatal("CLI identity not distinct")
				}
				f.reopen(t)
				again, e := send(false)
				must(t, e)
				if string(encode(again)) != string(encode(got)) {
					t.Fatal("retry picked CLI result")
				}
				if _, err = send(true); !errors.Is(err, ErrConflict) {
					t.Fatal("rebound", err)
				}
				count(2)
			})
		}
	}
}

// Reproduce a stop between Mkdir and recording Allocated. The directory
// reserves n for HTTP even if the CLI completes another version first.
func TestPreviewAllocationRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	f.interrupt = stopAt("http-preview-created")
	_, err := f.PreviewRequest("pending", p.ID)
	if !errors.Is(err, errStopped) {
		t.Fatal(err)
	}
	index := "http-requests/preview/pending.json"
	r, err := readJSON[httpIndex](f.Dispatcher.work, index)
	must(t, err)
	if r.Allocated || r.Complete || r.Version != 1 {
		t.Fatal(r)
	}
	f.reopen(t)
	other, err := f.Preview(p.ID)
	must(t, err)
	v, err := f.PreviewRequest("pending", p.ID)
	must(t, err)
	versions, err := f.PreviewVersions(p.ID)
	must(t, err)
	if v.Version != 1 || other.Version != 2 || fmt.Sprint(versions) != "[1 2]" {
		t.Fatal(v.Version, other.Version, versions)
	}
	assertJob(t, f, "pending", "exited", 1)
	f.interrupt = stopAt("intent")
	_, err = f.PreviewRequest("abandon", p.ID)
	if !errors.Is(err, errStopped) {
		t.Fatal(err)
	}
	f.reopen(t)
	_, err = f.PreviewRequest("abandon", p.ID)
	if !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	assertJob(t, f, "abandon", "abandoned", 0)
	fresh, err := f.PreviewRequest("redo", p.ID)
	must(t, err)
	if fresh.Version != 4 {
		t.Fatal(fresh.Version)
	}
}

func requestSnapshot(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, root := range roots {
		must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			i, e := d.Info()
			if e != nil {
				return e
			}
			rel, e := filepath.Rel(root, p)
			if e != nil {
				return e
			}
			key := filepath.Join(filepath.Base(root), rel)
			m[key] = i.ModTime().String()
			if i.Mode().IsRegular() {
				m[key] += sum(read(t, p))
			}
			return nil
		}))
	}
	return m
}
func changedPaths(before, after map[string]string) []string {
	var out []string
	for p, v := range before {
		if after[p] != v {
			out = append(out, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}
func previewPair(t *testing.T, f *fixture) (string, string) {
	in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
	a := f.propose(t, in)
	in.RequestID = "another"
	return a.ID, f.propose(t, in).ID
}
func TestHTTPPreviewOwnership(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	for i, stage := range []string{"http-index-synced", "http-recovery-reset", "http-manifest", "http-preview-json", "http-marker-ready", "http-marker-renamed", "empty", "short"} {
		t.Run(stage, func(t *testing.T) {
			in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
			in.RequestID = fmt.Sprint("plan", i)
			p := f.propose(t, in)
			req := fmt.Sprint("preview", i)
			stop := func(at string) {
				t.Helper()
				f.interrupt = stopAt(at)
				_, e := f.PreviewRequest(req, p.ID)
				if !errors.Is(e, errStopped) {
					t.Fatalf("%s not interrupted: %v", at, e)
				}
				f.reopen(t)
			}
			dir := filepath.Join(f.work, previewPath(p.ID, 1))
			switch stage {
			case "http-recovery-reset":
				stop("http-indexed")
				stop(stage)
			case "empty", "short":
				stop("http-preview-json")
				mark := []byte{}
				if stage == "short" {
					mark = []byte("ab12")
				}
				must(t, os.WriteFile(filepath.Join(dir, "complete"), mark, 0600))
			default:
				stop(stage)
			}
			if stage == "http-marker-ready" {
				tmp, e := filepath.Glob(filepath.Join(dir, ".tmp-*"))
				must(t, e)
				if len(tmp) != 1 || string(read(t, tmp[0])) != sum(read(t, filepath.Join(dir, "preview.json"))) {
					t.Error("missing staged completion digest")
				}
				if _, e := os.Stat(filepath.Join(dir, "complete")); !errors.Is(e, os.ErrNotExist) {
					t.Errorf("complete visible before rename: %v", e)
				}
			}
			idx, e := readJSON[httpIndex](f.Dispatcher.work, "http-requests/preview/"+req+".json")
			must(t, e)
			if idx.Version != 1 || idx.Complete {
				t.Fatal(idx)
			}
			var committed map[string]string
			if stage == "http-marker-renamed" {
				committed = requestSnapshot(t, dir)
			}
			cli, e := f.Preview(p.ID)
			must(t, e)
			cliDir := filepath.Join(f.work, previewPath(p.ID, cli.Version))
			before := requestSnapshot(t, cliDir)
			v, e := f.PreviewRequest(req, p.ID)
			if stage != "http-marker-renamed" && stage != "http-index-synced" {
				if !errors.Is(e, ErrStale) || v != nil {
					t.Fatal("expected no retry", e)
				}
				starts := 1
				if stage == "http-recovery-reset" || stage == "http-manifest" {
					starts = 0
				}
				assertJob(t, f, req, "unverified", starts)
				if _, e = f.PreviewRequest(req, p.ID); !errors.Is(e, ErrStale) {
					t.Fatal(e)
				}
				versions, err := f.PreviewVersions(p.ID)
				must(t, err)
				if cli.Version != 2 || !slices.Equal(versions, []int{2}) || !reflect.DeepEqual(before, requestSnapshot(t, cliDir)) {
					t.Fatal(versions)
				}
				return
			}
			assertJob(t, f, req, "exited", 1)
			if e != nil {
				t.Fatalf("promised=1 CLI=%d retry=%v", cli.Version, e)
			}
			if cli.Version != 2 || v.Version != 1 || v.Status != "succeeded" || !reflect.DeepEqual(v.Outputs, cli.Outputs) || len(v.Outputs) != 3 {
				t.Fatalf("promised=1 CLI=%d HTTP=%d status=%s", cli.Version, v.Version, v.Status)
			}
			if string(read(t, filepath.Join(dir, "complete"))) != sum(read(t, filepath.Join(dir, "preview.json"))) {
				t.Fatal("invalid marker")
			}
			if committed != nil && !reflect.DeepEqual(committed, requestSnapshot(t, dir)) {
				t.Error("published preview was rewritten")
			}
			published := requestSnapshot(t, dir)
			again, e := f.PreviewRequest(req, p.ID)
			must(t, e)
			versions, e := f.PreviewVersions(p.ID)
			must(t, e)
			if !reflect.DeepEqual(published, requestSnapshot(t, dir)) || !reflect.DeepEqual(v, again) || !slices.Equal(versions, []int{1, 2}) || !reflect.DeepEqual(before, requestSnapshot(t, cliDir)) {
				t.Fatal("versions or CLI files changed", versions)
			}
			t.Logf("HTTP=%d CLI=%d status=%s outputs=%d versions=%v", v.Version, cli.Version, v.Status, len(v.Outputs), versions)
		})
	}
}

func TestHTTPSweepResume(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"http-sweep-proposal", "http-sweep-first", "http-sweep-last"} {
		t.Run(stage, func(t *testing.T) {
			f := smallSweep(t)
			send := func() (*Sweep, error) { return f.CreateSweepRequest("scan", f.base, "restore", "unit") }
			f.interrupt = stopAt(stage)
			_, e := send()
			if !errors.Is(e, errStopped) {
				t.Fatalf("no interruption %v", e)
			}
			f.reopen(t)
			idx, e := readJSON[httpIndex](f.Dispatcher.work, "http-requests/sweep/scan.json")
			must(t, e)
			ps, e := f.Proposals()
			must(t, e)
			if idx.Complete || len(ps) == 0 {
				t.Fatal(idx, ps)
			}
			if stage == "http-sweep-proposal" {
				v, e := f.Preview(ps[0].ID)
				must(t, e)
				if v.Version != 1 {
					t.Fatal(v)
				}
			}
			prior := map[string]map[string]string{}
			for _, p := range ps {
				dir := filepath.Join(f.work, previewPath(p.ID, 1))
				prior[p.ID] = requestSnapshot(t, dir)
			}
			s, e := send()
			must(t, e)
			if s.ID != idx.ID || len(s.Entries) != 2 {
				t.Fatal(s)
			}
			for i, row := range s.Entries {
				want := 1
				if i == 0 && stage == "http-sweep-proposal" {
					want = 2
				}
				versions, e := f.PreviewVersions(row.Proposal)
				must(t, e)
				if row.Version != want || len(versions) != want {
					t.Errorf("key=%s version=%d previews=%v want=%d", row.Key, row.Version, versions, want)
				}
				p, e := f.Proposal(row.Proposal)
				must(t, e)
				v, e := f.ReadPreview(row.Proposal, row.Version)
				must(t, e)
				if row.Proposal != proposalID(f.base, hash([]byte(s.ID + "\n" + row.Key))[:32]) || row.ContentSHA256 != p.ContentSHA256 || row.PreviewSHA256 != hash(encode(v)) || v.Status != "succeeded" {
					t.Fatal(row)
				}
				if saved := prior[p.ID]; saved != nil && !reflect.DeepEqual(saved, requestSnapshot(t, filepath.Join(f.work, previewPath(p.ID, 1)))) {
					t.Error("rewrote v1", p.ID)
				}
				t.Logf("key=%s version=%d previews=%v", row.Key, row.Version, versions)
			}
			before := requestSnapshot(t, filepath.Join(f.work, "proposals"), filepath.Join(f.work, "sweeps"))
			again, e := send()
			must(t, e)
			ps, e = f.Proposals()
			must(t, e)
			if len(ps) != 2 || !reflect.DeepEqual(again, s) || !reflect.DeepEqual(before, requestSnapshot(t, filepath.Join(f.work, "proposals"), filepath.Join(f.work, "sweeps"))) {
				t.Fatal("sweep replay wrote objects")
			}
		})
	}
}

func TestHTTPConflictReadOnly(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"http-indexed", "reserved"} {
		t.Run(stage, func(t *testing.T) {
			f := setup(t, "t01", "base", nil)
			a, b := previewPair(t, f)
			if stage == "http-indexed" {
				f.interrupt = stopAt(stage)
				if _, e := f.PreviewRequest("same", a); !errors.Is(e, errStopped) {
					t.Fatal(e)
				}
			} else {
				_, e := f.PreviewRequest("same", a)
				must(t, e)
				p, e := f.Proposal(b)
				must(t, e)
				req := f.authorize(t, p)
				f.interrupt = stopAt(stage)
				if _, e = f.Run(req); !errors.Is(e, errStopped) {
					t.Fatal(e)
				}
			}
			f.reopen(t)
			before := requestSnapshot(t, f.work, f.runs)
			_, e := f.PreviewRequest("same", b)
			if !errors.Is(e, ErrConflict) {
				t.Fatal(e)
			}
			changes := changedPaths(before, requestSnapshot(t, f.work, f.runs))
			t.Log("conflict changed", changes)
			if len(changes) != 0 {
				t.Fatal("conflict wrote files")
			}
		})
	}
}
func TestHTTPConflictRace(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	a, b := previewPair(t, f)
	second, e := Open(f.runs, f.work)
	must(t, e)
	defer second.Close()
	ready := make(chan struct{}, 2)
	gate := make(chan struct{})
	done := make(chan error, 1)
	second.interrupt = func(s string) error {
		if s == "http-prechecked" {
			ready <- struct{}{}
			<-gate
		}
		return nil
	}
	f.interrupt = func(s string) error {
		if s == "http-prechecked" {
			ready <- struct{}{}
		}
		return stopAt("http-indexed")(s)
	}
	go func() { _, e := second.PreviewRequest("race", b); done <- e }()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		close(gate)
		t.Fatal("missing precheck")
	}
	_, e = f.PreviewRequest("race", a)
	if !errors.Is(e, errStopped) || len(ready) != 1 {
		close(gate)
		<-done
		t.Fatal(e)
	}
	index := filepath.Join(f.work, "http-requests/preview/race.json")
	raw := read(t, index)
	before := requestSnapshot(t, f.work, f.runs)
	close(gate)
	if e = <-done; !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	diff := changedPaths(before, requestSnapshot(t, f.work, f.runs))
	t.Log("race changed", diff)
	prefix := "work/proposals/" + a + "/previews"
	for _, p := range diff {
		switch p {
		case "work/dispatch.lock", prefix, prefix + "/1", prefix + "/1/interrupted", prefix + "/index.json":
		case prefix + "/._index.json", prefix + "/1/._interrupted":
			// macOS on exFAT writes AppleDouble metadata for these two
			// reconciliation files. Require both the header and companion.
			companion := filepath.Join(filepath.Dir(p), filepath.Base(p)[2:])
			meta := read(t, filepath.Join(filepath.Dir(f.work), p))
			if !slices.Contains(diff, companion) || !bytes.HasPrefix(meta, []byte{0, 5, 0x16, 7}) {
				t.Errorf("unexpected metadata %s: %x", p, meta[:min(len(meta), 8)])
			}
		default:
			t.Error(p)
		}
	}
	if string(read(t, filepath.Join(f.work, previewPath(a, 1), "interrupted"))) != "interrupted" ||
		string(read(t, filepath.Join(f.work, "proposals", a, "previews/index.json"))) != "[]" {
		t.Fatal("unexpected reconciliation contents")
	}
	if !bytes.Equal(raw, read(t, index)) {
		t.Fatal("index replaced")
	}
}

func productFixture(t *testing.T, output string) *fixture {
	return setup(t, "t01", "base", func(src string) {
		root := filepath.Join(src, "t01")
		units := strings.Fields(string(read(t, filepath.Join(root, "reference/base/sample.csv"))))
		var args []string
		for _, k := range units[2:] {
			args = append(args, "--restore", k)
		}
		addArgs(t, src, args...)
		patch(t, src, "scripts/pipeline.py", "    clean.clean(args)", fmt.Sprintf("    clean.clean(args)\n    from pathlib import Path\n    check=Path(%q)\n    check.parent.mkdir(exist_ok=True)\n    check.write_text('check\\n1\\n')", output))
		patch(t, src, "levers.json", "\"out/sample.csv\"", fmt.Sprintf("\"out/sample.csv\", %q", output))
		file := filepath.Join(root, "base.manifest.json")
		var m map[string]any
		must(t, json.Unmarshal(read(t, file), &m))
		step := m["steps"].([]any)[0].(map[string]any)
		step["outputs"] = append(step["outputs"].([]any), output)
		for _, item := range m["files"].([]any) {
			f := item.(map[string]any)
			m["reference"].(map[string]any)["file_sha256"].(map[string]any)[f["path"].(string)] = f["sha256"]
		}
		save(t, file, m)
		digest, e := baseline.Digest(file)
		must(t, e)
		m["confirmation"].(map[string]any)["digest"] = digest
		save(t, file, m)
	})
}

func TestHTTPPreviewProducts(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{".tmp-results", ".attempt-results", ".http-owner.json", ".HTTP-OWNER.JSON"} {
		t.Run(dir, func(t *testing.T) {
			file := dir + "/check.csv"
			f := productFixture(t, file)
			verify := func(t *testing.T, v *Preview) {
				t.Helper()
				got, e := f.ReadPreview(v.Proposal, v.Version)
				if e != nil || !reflect.DeepEqual(got, v) || v.Status != "succeeded" || len(v.Outputs) != 4 || v.Outputs[file] != sum([]byte("check\n1\n")) {
					t.Fatalf("v%d status=%s outputs=%d ReadPreview=%v", v.Version, v.Status, len(v.Outputs), e)
				}
			}
			for _, kind := range []string{"preview", "sweep"} {
				for _, stage := range []string{"first", "http-preview-json", "http-marker-ready"} {
					t.Run(kind+"/"+stage, func(t *testing.T) {
						req := kind + "-" + stage
						var id string
						if kind == "preview" {
							in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"})
							in.RequestID = req
							id = f.propose(t, in).ID
						}
						send := func() (*Preview, error) {
							if kind == "preview" {
								return f.PreviewRequest(req, id)
							}
							s, e := f.CreateSweepRequest(req, f.base, "restore", "unit")
							if e != nil {
								return nil, e
							}
							if len(s.Entries) != 1 {
								t.Fatal(len(s.Entries))
							}
							entry := s.Entries[0]
							v, e := f.ReadPreview(entry.Proposal, entry.Version)
							if e == nil && hash(encode(v)) != entry.PreviewSHA256 {
								t.Fatal("sweep digest")
							}
							return v, e
						}
						if stage != "first" {
							f.interrupt = stopAt(stage)
							if _, e := send(); !errors.Is(e, errStopped) {
								t.Fatalf("before %s: %v", stage, e)
							}
							f.reopen(t)
						}
						v, e := send()
						if stage != "first" {
							if !errors.Is(e, ErrStale) || v != nil {
								t.Fatal(e)
							}
							if kind == "sweep" {
								idx, err := readJSON[httpIndex](f.Dispatcher.work, "http-requests/sweep/"+req+".json")
								must(t, err)
								names, err := list(f.Dispatcher.work, "proposals")
								must(t, err)
								for _, name := range names {
									owner, err := readJSON[previewOwner](f.Dispatcher.work, httpPreviewPath(name, 1)+"/owner.json")
									if err == nil && owner.Sweep == idx.ID {
										id = name
										break
									}
								}
							}
							owner, err := readJSON[previewOwner](f.Dispatcher.work, httpPreviewPath(id, 1)+"/owner.json")
							must(t, err)
							assertJob(t, f, owner.jobRequest(), "unverified", 1)
							cli, err := f.Preview(id)
							must(t, err)
							verify(t, cli)
							dir := filepath.Join(f.work, previewPath(id, cli.Version))
							before := requestSnapshot(t, dir)
							if _, err = send(); !errors.Is(err, ErrStale) || cli.Version != 2 || !reflect.DeepEqual(before, requestSnapshot(t, dir)) {
								t.Fatal(err)
							}
							versions, err := f.PreviewVersions(id)
							must(t, err)
							if !slices.Equal(versions, []int{2}) {
								t.Fatal(versions)
							}
							return
						}
						must(t, e)
						if v.Version != 1 {
							t.Fatal("lost version", v.Version)
						}
						verify(t, v)
						cli, e := f.Preview(v.Proposal)
						must(t, e)
						verify(t, cli)
						if cli.Version != 2 {
							t.Fatal("CLI reused HTTP version")
						}
						dir := filepath.Join(f.work, "proposals", v.Proposal, "previews")
						before := requestSnapshot(t, dir)
						f.reopen(t)
						again, e := send()
						must(t, e)
						verify(t, again)
						if !reflect.DeepEqual(v, again) || !reflect.DeepEqual(before, requestSnapshot(t, dir)) {
							t.Fatal("retry changed preview")
						}
						t.Logf("%s outputs=%d HTTP=%d CLI=%d", file, len(v.Outputs), v.Version, cli.Version)
					})
				}
			}
		})
	}
}

func TestHTTPOutputVerification(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"remove", "rewrite"} {
		t.Run(fault, func(t *testing.T) {
			f := setup(t, "t01", "base", nil)
			p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
			dir := filepath.Join(f.work, previewPath(p.ID, 1))
			output := filepath.Join(dir, "out/sample.csv")
			injected := false
			f.interrupt = func(stage string) error {
				if stage == "http-marker-ready" {
					injected = true
					if fault == "remove" {
						must(t, os.Remove(output))
					} else {
						must(t, os.WriteFile(output, []byte("bad\n"), 0600))
					}
				}
				return nil
			}
			v, e := f.PreviewRequest("verify", p.ID)
			idx, err := readJSON[httpIndex](f.Dispatcher.work, "http-requests/preview/verify.json")
			must(t, err)
			_, mark := os.Stat(filepath.Join(dir, "complete"))
			versions, err := f.PreviewVersions(p.ID)
			must(t, err)
			t.Logf("error=%v markerExists=%t Complete=%t versions=%v", e, mark == nil, idx.Complete, versions)
			if !injected || e == nil || v != nil || idx.Complete || idx.Version != 1 || !errors.Is(mark, os.ErrNotExist) || len(versions) != 0 {
				t.Fatal("invalid output published")
			}
			f.reopen(t)
			v, e = f.PreviewRequest("verify", p.ID)
			if !errors.Is(e, ErrStale) || v != nil {
				t.Fatal(e)
			}
			assertJob(t, f, "verify", "unverified", 1)
			v, e = f.PreviewRequest("fresh", p.ID)
			must(t, e)
			got, e := f.ReadPreview(p.ID, 2)
			must(t, e)
			if v.Status != "succeeded" || !reflect.DeepEqual(got, v) {
				t.Fatal("recovery failed")
			}
			t.Logf("retry v%d %s", v.Version, v.Status)
		})
	}
}

// Let the first dispatcher replace the index twice while the second is
// reading it. Neither the returned error nor the file identity is mocked.
func TestHTTPIndexReplacements(t *testing.T) {
	t.Parallel()
	for _, different := range []bool{true, false} {
		t.Run(fmt.Sprint("different=", different), func(t *testing.T) {
			f := setup(t, "t01", "base", nil)
			a, b := previewPair(t, f)
			second, e := Open(f.runs, f.work)
			must(t, e)
			defer second.Close()
			index := "http-requests/preview/rotate.json"
			stages := make(chan string, 2)
			next := make(chan struct{})
			defer close(next)
			f.interrupt = func(stage string) error {
				if stage == "http-index-synced" || stage == "http-indexed" {
					stages <- stage
					select {
					case <-next:
					case <-time.After(15 * time.Second):
						return errStopped
					}
				}
				return nil
			}
			var first *Preview
			var writerErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				first, writerErr = f.PreviewRequest("rotate", a)
			}()
			wait := func(want string) {
				t.Helper()
				select {
				case s := <-stages:
					if s != want {
						t.Fatal(s)
					}
				case <-done:
					t.Fatal("writer exited early", writerErr)
				case <-time.After(15 * time.Second):
					t.Fatal("timed out", want)
				}
			}
			wait("http-index-synced")
			var before map[string]string
			reads := 0
			second.interrupt = func(stage string) error {
				if stage != "http-index-stat" {
					return nil
				}
				reads++
				if reads > 2 {
					return nil
				}
				old, err := readJSON[httpIndex](second.work, index)
				must(t, err)
				select {
				case next <- struct{}{}:
				case <-done:
					t.Fatal("writer exited before release", writerErr)
				}
				if reads == 1 {
					wait("http-indexed")
				} else {
					<-done
					must(t, writerErr)
					before = requestSnapshot(t, f.work, f.runs)
				}
				cur, err := readJSON[httpIndex](second.work, index)
				must(t, err)
				if old.Complete || old.Allocated != (reads == 2) || !cur.Allocated || cur.Complete != (reads == 2) || old.Digest != cur.Digest {
					t.Fatal("wrong replacement", old, cur)
				}
				return nil
			}
			id := a
			if different {
				id = b
			}
			v, e := second.PreviewRequest("rotate", id)
			if reads < 2 {
				t.Fatal("did not cross both replacements", reads, e)
			}
			changes := changedPaths(before, requestSnapshot(t, f.work, f.runs))
			t.Logf("reads=%d err=%v writes=%v", reads, e, changes)
			if different {
				if !errors.Is(e, ErrConflict) || len(changes) > 0 {
					t.Fatal("expected write-free conflict")
				}
			} else {
				must(t, e)
				if !reflect.DeepEqual(v, first) {
					t.Fatal("wrong result")
				}
				for _, p := range changes {
					if p != "work/dispatch.lock" {
						t.Error("retry wrote", p)
					}
				}
				versions, err := second.PreviewVersions(a)
				must(t, err)
				if !slices.Equal(versions, []int{1}) {
					t.Fatal(versions)
				}
			}
		})
	}
}

func TestHTTPDamagedIndex(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	a, _ := previewPair(t, f)
	_, e := f.PreviewRequest("damaged", a)
	must(t, e)
	name := filepath.Join(f.work, "http-requests/preview/damaged.json")
	must(t, os.WriteFile(name, append(read(t, name), '\n'), 0600))
	before := requestSnapshot(t, f.work, f.runs)
	_, e = f.PreviewRequest("damaged", a)
	if !errors.Is(e, ErrStale) || len(changedPaths(before, requestSnapshot(t, f.work, f.runs))) != 0 {
		t.Fatal(e)
	}
}
