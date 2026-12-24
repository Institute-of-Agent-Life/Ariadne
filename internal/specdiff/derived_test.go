package specdiff

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func rejected(t *testing.T, e error, code string, paths ...string) {
	t.Helper()
	var bad *estmodel.Error
	if !errors.As(e, &bad) || bad.Code != code {
		t.Fatalf("want %s %v got %v", code, paths, e)
	}
	for _, path := range paths {
		if !strings.Contains(strings.Join(bad.Fields, " "), path) {
			t.Fatalf("missing field %s in %v", path, e)
		}
	}
}
func verified(t *testing.T, runs, work string, x any) []byte {
	t.Helper()
	raw := t04.JSON(t, x)
	diff, e := Verify(runs, work, raw)
	t04.Must(t, e)
	if len(diff) != 0 {
		t.Fatalf("Verify %v", diff)
	}
	return raw
}

func restore(t *testing.T, d *branch.Dispatcher, f *t04.Suite, base string) branch.Request {
	t.Helper()
	return restoreKeys(t, d, f, base, []string{"n0008"})
}
func restoreKeys(t *testing.T, d *branch.Dispatcher, f *t04.Suite, base string, keys []string) branch.Request {
	t.Helper()
	return allowed(t, d, branch.Input{RequestID: "proposal-" + t04.SHA([]byte(base))[:32], Base: branch.Base{Run: base}, Scope: "record", Changes: []branch.Change{{Lever: "restore_record", Add: keys}}, Selection: selected(t, f, base, keys)})
}

// selected keeps a selection of records of a run.
func selected(t *testing.T, f *t04.Suite, base string, keys []string) *branch.Reference {
	t.Helper()
	r := lineage.Open(filepath.Join(f.Runs, base))

	req := t04.SHA([]byte(base))[:32]
	id := "sel-" + t04.SHA([]byte(base + "\n" + req))[:32]
	var items []any
	for _, key := range keys {
		rec, e := r.Record(key)
		t04.Must(t, e)
		item := map[string]any{"run": base, "record": key, "unit": rec.Unit, "start": 0, "end": 1, "text": string([]rune(*rec.Text)[:1]), "record_sha256": t04.SHA([]byte(*rec.Text))}
		items = append(items, item)
	}
	sel := map[string]any{"schema": "ariadne.selection/v1", "synthetic": true, "id": id, "request_id": req, "context": map[string]string{"run": base, "study": "t04", "branch": r.Declaration.Branch.ID}, "items": items}
	t04.Write(t, filepath.Join(f.Work, "selections", id, "selection.json"), t04.JSON(t, sel))
	return &branch.Reference{ID: id}
}

// allowed proposes a change, looks at it and authorizes one run.
func allowed(t *testing.T, d *branch.Dispatcher, in branch.Input) branch.Request {
	t.Helper()
	in.CreatedBy, in.Label, in.Purpose, in.Reason = "tester", "合成恢復", "核對模型框", "合成測試"
	p, e := d.Propose(in)
	t04.Must(t, e)
	v, e := d.Preview(p.ID)
	t04.Must(t, e)
	if !v.InScope || v.Status != "succeeded" || v.Version != 1 {
		t.Fatal("preview", v.Status, v.Error, v.Outside)
	}
	a, e := d.Authorize("tester", "合成測試授權", []branch.Item{{Proposal: p.ID, Version: 1}}, 1)
	t04.Must(t, e)
	return branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "run-" + strings.TrimPrefix(in.RequestID, "proposal-"), RequestedBy: "tester"}
}

func deniedBoth(t *testing.T, runs, work string, q ListsRequest, table []byte, code, path string) {
	t.Helper()
	_, e := Lists(runs, work, q)
	rejected(t, e, code, path)
	_, e = Verify(runs, work, table)
	rejected(t, e, code, path)
}

func derived(t *testing.T, originals *t04.Suite) {
	for _, name := range []string{"A", "B"} {
		originals.Add(t, "drift"+name, name, func(t *testing.T, s t04.Source) {
			s.Script(t, `reason=reason,`, `reason="漂移" if key in restored and not args.preview and args.sample == "original" else reason,`)
		})
	}
	for _, stage := range []string{"published", "receipt", "drift", "evidence"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			f := *originals
			f.Runs = t.TempDir()
			f.Work = t.TempDir()
			t04.Copy(t, f.Runs, originals.Runs)
			d, e := branch.Open(f.Runs, f.Work)
			t04.Must(t, e)
			defer d.Close()
			prefix := ""
			if stage == "drift" {
				prefix = "drift"
			}
			b, e := d.Run(restore(t, d, &f, f.IDs[prefix+"B"]))
			t04.Must(t, e)
			if b.Status != "succeeded" {
				t.Fatal(b)
			}
			base := f.IDs[prefix+"A"]
			req := restore(t, d, &f, base)
			jobID := jobs.ID(req.RequestID)
			receipt := "jobs/" + jobID + "/receipt.json"
			q := ListsRequest{B: b.Run, By: "time"}
			stopped := false
			if stage == "receipt" || stage == "published" {
				d.Configure = func(s *jobs.Store) {
					s.Fault = func(point string) error {
						if point != stage {
							return nil
						}
						stopped = true
						job, e := s.Get(jobID)
						t04.Must(t, e)
						_, e = os.Stat(filepath.Join(f.Work, receipt))
						if job.Exec != "started" || stage == "receipt" && e != nil || stage == "published" && !os.IsNotExist(e) {
							t.Fatalf("wrong boundary %s %s %v", stage, job.Exec, e)
						}
						entries, e := os.ReadDir(f.Runs)
						t04.Must(t, e)
						for _, x := range entries {
							if !x.IsDir() || strings.HasPrefix(x.Name(), ".") {
								continue
							}
							v, e := estmodel.Archive(f.Runs, x.Name())
							t04.Must(t, e)
							if dx := v.Record.Derivation; dx != nil && dx.RequestID == req.RequestID {
								q.A = x.Name()
							}
							v.Close()
						}
						if q.A == "" {
							t.Fatal("publication missing")
						}
						deniedBoth(t, f.Runs, f.Work, q, t04.JSON(t, map[string]any{"schema": ListsSchema, "request": q}), "unverified_derivation", "job.exec")
						t.Log("paused at", stage, "exec", job.Exec)
						return fmt.Errorf("interrupt at %s", stage)
					}
				}
			}
			result, e := d.Run(req)
			if stage == "receipt" || stage == "published" {
				if !stopped {
					t.Fatal("fault not reached", e)
				}
				d.Configure = nil
				t04.Must(t, d.Jobs().Recover())
				result, e = d.Run(req)
				t04.Must(t, e)
				if result.Run != q.A {
					t.Fatal("recovery changed run")
				}
			}
			t04.Must(t, e)
			q.A = result.Run
			if stage == "drift" {
				control, e := audit.Run(f.Runs, q.A)
				t04.Must(t, e)
				if !control.OK() {
					t.Fatal("unexpected input failure", control.Checks)
				}
				if result.Status != "failed" || result.Reason != "preview_mismatch" || !strings.Contains(result.Differences, "n0008") {
					t.Fatal(result)
				}
				data := t04.Read(t, filepath.Join(f.Work, "quarantine", q.A+".json"))
				if !strings.Contains(string(data), result.RunSHA256) {
					t.Fatal("unbound quarantine")
				}
				deniedBoth(t, f.Runs, f.Work, q, t04.JSON(t, map[string]any{"schema": ListsSchema, "request": q}), "unverified_derivation", "quarantine")
				return
			}
			if result.Status != "succeeded" {
				t.Fatal(result)
			}
			before := workspaceFiles(t, f.Work)
			t04.Must(t, VerifyDerived(f.Runs, f.Work, q.A))
			unchanged(t, f.Work, before)
			a, e := audit.Run(f.Runs, q.A)
			t04.Must(t, e)
			if !a.OK() {
				t.Fatalf("restored value rejected %v", a.Checks)
			}
			table, e := Lists(f.Runs, f.Work, q)
			t04.Must(t, e)
			raw := verified(t, f.Runs, f.Work, table)
			if stage == "evidence" || stage == "receipt" {
				t.Run("R11-F3", func(t *testing.T) { successfulJob(t, &f, q, raw, jobID) })
			}
			if stage != "evidence" {
				return
			}
			v, e := d.Preview(req.Proposal)
			t04.Must(t, e)
			if v.Version != 2 {
				t.Fatal(v.Version)
			}
			verified(t, f.Runs, f.Work, table)
			deniedBoth(t, f.Runs, "", q, raw, "workspace_required", "workspace")
			t.Run("F4", func(t *testing.T) { jobFields(t, &f, q, raw, jobID) })
			for field, file := range map[string]string{
				"authorization.use":  "authorizations/" + req.Authorization + "/uses/0/" + req.RequestID + ".json",
				"authorization.item": "authorizations/" + req.Authorization + "/authorization.json",
				"request":            "requests/" + req.RequestID + ".json",
				"job.exec":           "jobs/" + jobID + "/job.json",
				"receipt":            receipt,
				"preview":            "proposals/" + req.Proposal + "/previews/1/complete",
			} {
				for _, mode := range []string{"remove", "replace"} {
					t.Run(field+"/"+mode, func(t *testing.T) {
						t.Parallel()
						work := t.TempDir()
						t04.Copy(t, work, f.Work)
						p := filepath.Join(work, file)
						old := t04.Read(t, p)
						if mode == "remove" {
							t04.Must(t, os.Remove(p))
						} else {
							// Preserve canonical encoding and every unrelated field.
							before, after := req.Proposal, "other"
							switch field {
							case "receipt":
								before, after = result.RunSHA256, b.RunSHA256
							case "authorization.item":
								before, after = "合成測試授權", "changed"
							case "preview":
								before, after = string(old), "changed"
							case "job.exec":
								before, after = `"exec":"exited"`, `"exec":"started"`
							}
							updated := bytes.Replace(old, []byte(before), []byte(after), 1)
							if bytes.Equal(updated, old) {
								t.Fatal("replacement did not apply", field)
							}
							t04.Write(t, p, updated)
						}
						deniedBoth(t, f.Runs, work, q, raw, "unverified_derivation", field)
						t04.Write(t, p, old)
						verified(t, f.Runs, work, table)
					})
				}
			}
			t.Run("request-root", func(t *testing.T) {
				t.Parallel()
				// A path inside the table must never redirect quarantine checks.
				work := t.TempDir()
				t04.Copy(t, work, f.Work)
				t04.Write(t, filepath.Join(work, "quarantine", q.A+".json"), []byte("{}"))
				forged := bytes.Replace(raw, []byte(`"request":{`), []byte(`"request":{"workspace":`+string(t04.JSON(t, f.Work))+`,`), 1)
				_, e := Verify(f.Runs, work, forged)
				rejected(t, e, "unverified_derivation", "quarantine")
			})
			t.Run("later-quarantine", func(t *testing.T) {
				t.Parallel()
				work := t.TempDir()
				t04.Copy(t, work, f.Work)
				file := filepath.Join(work, "quarantine", q.A+".json")
				t04.Write(t, file, t04.JSON(t, map[string]any{"run": q.A, "run_sha256": result.RunSHA256, "reason": "preview_mismatch", "keys": []string{"n0008"}}))
				deniedBoth(t, f.Runs, work, q, raw, "unverified_derivation", "quarantine")
				t04.Must(t, os.Remove(file))
				verified(t, f.Runs, work, table)
			})
		})
	}
}
