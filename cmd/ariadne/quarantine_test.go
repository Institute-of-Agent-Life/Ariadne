package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func (f *jobFixture) record(t *testing.T) *branch.Proposal {
	sum := func(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
	r := lineage.Open(filepath.Join(f.runs, f.base))
	v, e := r.Record("c00650")
	require(t, e)
	req := sum("c00650")[:32]
	id := "sel-" + sum(f.base + "\n" + req)[:32]
	item := map[string]any{"run": f.base, "record": "c00650", "unit": v.Unit, "start": 0, "end": 1, "text": string([]rune(*v.Text)[:1]), "record_sha256": sum(*v.Text)}
	sel := map[string]any{"schema": "ariadne.selection/v1", "synthetic": true, "id": id, "request_id": req, "context": map[string]string{"run": f.base, "study": r.Declaration.Study.ID, "branch": r.Declaration.Branch.ID}, "items": []any{item}}
	dir := filepath.Join(f.work, "selections", id)
	require(t, os.MkdirAll(dir, 0700))
	require(t, os.WriteFile(filepath.Join(dir, "selection.json"), encodeTest(sel), 0600))
	p, e := f.Propose(branch.Input{RequestID: "record", Base: branch.Base{Run: f.base}, Selection: &branch.Reference{ID: id}, Scope: "record", Changes: []branch.Change{{Lever: "restore_record", Add: []string{"c00650"}}}, Label: "record", Purpose: "test", Reason: "test", CreatedBy: "tester"})
	require(t, e)
	return p
}
func TestQuarantine(t *testing.T) {
	for _, mode := range []string{"outside", "independent"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := jobSetup(t, func(m *baseline.Manifest, src string) {
				if mode == "outside" {
					file := filepath.Join(src, "scripts/clean.py")
					old := []byte(`    write("out/membership.csv", header, members)`)
					require(t, os.WriteFile(file, bytes.Replace(data(t, file), old, append([]byte("    if restored and not args.preview: members[0][4]='changed'\n"), old...), 1), 0600))
				}
			})
			p := f.record(t)
			a := f.authorize(t, p)
			r, e := f.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"})
			require(t, e)
			archive, e := baseline.OpenVerified(filepath.Join(f.runs, r.Run))
			require(t, e)
			archive.Close()
			api := f.serve(t)
			table := filepath.Join(t.TempDir(), "table.json")
			compare := func(replay bool) ([]byte, error) {
				args := []string{"contrast", "-base", f.base, "-against", r.Run}
				if replay {
					args = []string{"contrast", "-verify", table}
				}
				c := f.command(args...)
				c.Stderr = nil
				return c.CombinedOutput()
			}
			request := map[string]any{"base": f.base, "against": []string{r.Run}}
			file := filepath.Join(f.work, "quarantine", r.Run+".json")
			if mode == "independent" {
				if r.Status != "succeeded" {
					t.Fatal(r)
				}
				_, e = f.Adopt(p.ID, r.Run, "tester")
				require(t, e)
				raw, e := compare(false)
				require(t, e)
				require(t, os.WriteFile(table, raw, 0600))
				_, e = compare(true)
				require(t, e)
				status, e := api.call("contrast", request, nil)
				require(t, e)
				if status != 200 {
					t.Fatal(status)
				}
				require(t, os.MkdirAll(filepath.Dir(file), 0700))
				require(t, os.WriteFile(file, encodeTest(struct {
					Run    string   `json:"run"`
					SHA    string   `json:"run_sha256"`
					Reason string   `json:"reason"`
					Keys   []string `json:"keys"`
				}{r.Run, r.RunSHA256, "preview_mismatch", []string{"c00001"}}), 0600))
			} else if r.Reason != "preview_mismatch" || r.Status != "failed" || r.Differences != "c00001" || !bytes.Contains(data(t, file), []byte("c00001")) {
				t.Fatal(r)
			}
			for _, replay := range []bool{false, true} {
				if replay && mode == "outside" {
					continue
				}
				t.Run(fmt.Sprint("replay=", replay), func(t *testing.T) {
					raw, e := compare(replay)
					if e == nil || !bytes.Contains(raw, []byte("隔离")) {
						t.Fatalf("accepted quarantined run: %.100s", raw)
					}
				})
			}
			t.Run("http", func(t *testing.T) {
				status, e := api.call("contrast", request, nil)
				require(t, e)
				if status != 400 {
					t.Fatal(status)
				}
			})
			t.Run("adopt", func(t *testing.T) {
				if _, e := f.Adopt(p.ID, r.Run, "tester"); !errors.Is(e, branch.ErrQuarantine) {
					t.Fatal(e)
				}
			})
		})
	}
}
func TestQuarantinedSweep(t *testing.T) {
	t.Parallel()
	f := jobSetup(t, func(m *baseline.Manifest, src string) {
		var levers branch.Levers
		require(t, json.Unmarshal(data(t, filepath.Join(src, "levers.json")), &levers))
		decl := filepath.Join(src, "base.lineage.json")
		require(t, os.WriteFile(decl, bytes.Replace(data(t, decl), []byte(`"rules": {`), []byte(`"rules": {"all":`+string(encodeTest(levers.Levers[0].Values["all"].Rule))+","), 1), 0600))
		units := bytes.Fields(data(t, filepath.Join(src, "reference/base/sample.csv")))
		for _, unit := range units[2:] {
			m.Steps[0].Pipeline[0] = append(m.Steps[0].Pipeline[0], "--restore", string(unit))
		}
	})
	s, e := f.CreateSweep(f.base, "restore", "unit")
	require(t, e)
	a, e := f.Authorize("tester", "", []branch.Item{{Sweep: s.ID}}, 1)
	require(t, e)
	summary, e := f.RunSweep(s.ID, a.ID, "scan")
	require(t, e)
	if len(summary.Rows) != 1 {
		t.Fatal(summary)
	}
	r := summary.Rows[0]
	p := f.proposal(t, "batch")
	auth := f.authorize(t, p)
	other, e := f.Run(branch.Request{Proposal: p.ID, Authorization: auth.ID, RequestID: "other", RequestedBy: "tester"})
	require(t, e)
	run := func() ([]byte, error) {
		cmd := f.command("contrast", "-base", f.base, "-against", other.Run, "-sweep", fmt.Sprintf("%s:%d", s.ID, summary.Version))
		cmd.Stderr = nil
		return cmd.CombinedOutput()
	}
	if b, e := run(); e != nil {
		t.Fatal(e, string(b))
	}
	require(t, os.MkdirAll(filepath.Join(f.work, "quarantine"), 0700))
	require(t, os.WriteFile(filepath.Join(f.work, "quarantine", r.Run+".json"), encodeTest(map[string]any{"run": r.Run, "run_sha256": r.RunSHA256, "reason": "preview_mismatch", "keys": []string{r.Key}}), 0600))
	if b, e := run(); e == nil || !bytes.Contains(b, []byte("隔离")) {
		t.Fatalf("sweep accepted quarantined run %.80s", b)
	}
}
