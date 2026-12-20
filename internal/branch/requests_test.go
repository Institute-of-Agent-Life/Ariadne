package branch

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestHTTPRequestRecovery(t *testing.T) {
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
