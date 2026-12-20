package branch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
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
