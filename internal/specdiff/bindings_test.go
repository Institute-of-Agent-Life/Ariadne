package specdiff

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func jobFields(t *testing.T, f *t04.Suite, q ListsRequest, raw []byte, id string) {
	for field, edit := range map[string]func(*jobs.Job){
		"request_id":         func(j *jobs.Job) { j.RequestID = "other" },
		"kind":               func(j *jobs.Job) { j.Kind = "preview" },
		"proposal":           func(j *jobs.Job) { j.Proposal = "other" },
		"content_sha256":     func(j *jobs.Job) { j.ContentSHA256 = t04.SHA([]byte("other")) },
		"task_id":            func(j *jobs.Job) { j.TaskID = "other" },
		"step_key":           func(j *jobs.Job) { j.StepKey = "other" },
		"parent":             func(j *jobs.Job) { j.Parent = "other" },
		"executor":           func(j *jobs.Job) { j.Executor = t04.SHA([]byte("other")) },
		"origin_step":        func(j *jobs.Job) { j.OriginStep = "other" },
		"policy_version":     func(j *jobs.Job) { j.PolicyVersion++ },
		"grant_ids":          func(j *jobs.Job) { j.GrantIDs = []string{"other"} },
		"code_change":        func(j *jobs.Job) { j.CodeChange = "other" },
		"usage_conflict":     func(j *jobs.Job) { j.UsageConflict = true },
		"evidence.plan":      func(j *jobs.Job) { j.Evidence["plan"] = "missing" },
		"evidence.command":   func(j *jobs.Job) { j.Evidence["command"] = "missing" },
		"evidence.execution": func(j *jobs.Job) { j.Evidence["execution"] = "missing" },
		"evidence.artifacts": func(j *jobs.Job) { j.Evidence["artifacts"] = "missing" },
	} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			t04.Copy(t, work, f.Work)
			path := filepath.Join(work, "jobs", id, "job.json")
			old := t04.Read(t, path)
			var j jobs.Job
			t04.Must(t, json.Unmarshal(old, &j))
			if !bytes.Equal(t04.JSON(t, j), old) {
				t.Fatal("noncanonical job")
			}
			check := func() {
				t04.Must(t, VerifyDerived(f.Runs, work, q.A))
				a, e := Lists(f.Runs, work, q)
				t04.Must(t, e)
				if !bytes.Equal(t04.JSON(t, a), raw) {
					t.Fatal("changed table")
				}
				diff, e := Verify(f.Runs, work, raw)
				t04.Must(t, e)
				if len(diff) != 0 {
					t.Fatal(diff)
				}
			}
			check()
			edit(&j)
			changed := t04.JSON(t, j)
			if bytes.Equal(old, changed) {
				t.Fatal(field)
			}
			t04.Write(t, path, changed)
			rejected(t, VerifyDerived(f.Runs, work, q.A), "unverified_derivation", "job."+field)
			deniedBoth(t, f.Runs, work, q, raw, "unverified_derivation", "job."+field)
			if !bytes.Equal(changed, t04.Read(t, path)) {
				t.Fatal("job modified by verification")
			}
			t04.Write(t, path, old)
			check()
		})
	}
}

func multipleRestores(t *testing.T, f *t04.Suite) {
	base := f.Add(t, "multi", "A", func(t *testing.T, s t04.Source) {
		s.Replace(t, "data/notices.csv", "n0010,a01-2025-03,10,合成通报 a01 2025-03 第3项", "n0010,a01-2025-03,10,合成通报 a01 2025-03 第2项")
	})
	d, e := branch.Open(f.Runs, f.Work)
	t04.Must(t, e)
	defer d.Close()
	req := restoreKeys(t, d, f, base, []string{"n0008", "n0010"})
	x, e := d.Run(req)
	t04.Must(t, e)
	if x.Status != "succeeded" {
		t.Fatal(x)
	}
	v, e := estmodel.Archive(f.Runs, x.Run)
	t04.Must(t, e)
	defer v.Close()
	args := v.Manifest.Steps[0].Pipeline[0]
	first := slices.Index(args, "--restore-record")
	if first < 0 || !slices.Equal(args[first:], []string{"--restore-record", "n0008", "--restore-record", "n0010"}) {
		t.Fatal(args)
	}
	_, e = estmodel.Open(f.Runs, x.Run)
	t04.Must(t, e)
	t04.Must(t, VerifyDerived(f.Runs, f.Work, x.Run))
	a, e := audit.Run(f.Runs, x.Run)
	t04.Must(t, e)
	if !a.OK() {
		t.Fatal(a.Checks)
	}
	work := t.TempDir()
	t04.Copy(t, work, f.Work)
	t04.Write(t, work+"/authorizations/"+req.Authorization+"/authorization.json", []byte("{}"))
	rejected(t, VerifyDerived(f.Runs, work, x.Run), "unverified_derivation", "authorization.item")
	for name, tail := range map[string][]string{
		"wrong":        {"--restore-record", "n0008", "--restore-record", "n0011"},
		"I6-duplicate": {"--restore-record", "n0008", "--restore-record", "n0010", "--restore-record=n0008"},
		"duplicate":    {"--restore-record", "n0008", "--restore-record=n0008"},
		"missing":      {"--restore-record", "n0008"},
		"extra":        {"--restore-record", "n0008", "--restore-record", "n0010", "--restore-record", "n0011"},
		"reordered":    {"--restore-record=n0010", "--restore-record", "n0008"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			t04.Copy(t, root+"/"+x.Run, f.Runs+"/"+x.Run)
			argv := slices.Concat(args[:first], tail)
			// Rebind only the archived command and P01 inventory on this private copy.
			mp := root + "/" + x.Run + "/manifest.json"
			rp := root + "/" + x.Run + "/run.json"
			oldManifest, oldRecord := t04.Read(t, mp), t04.Read(t, rp)
			var m baseline.Manifest
			var r baseline.Record
			t04.Must(t, json.Unmarshal(oldManifest, &m))
			t04.Must(t, json.Unmarshal(oldRecord, &r))
			m.Steps[0].Pipeline[0] = argv
			r.Steps[0].Stages[0].Argv = argv
			manifest := t04.JSON(t, m)
			r.ManifestSHA256 = t04.SHA(manifest)
			for i, v := range r.Inventory {
				if v.Path == "manifest.json" {
					r.Inventory[i].SHA256 = r.ManifestSHA256
				}
			}
			record := t04.JSON(t, r)
			t04.Write(t, mp, manifest)
			t04.Write(t, rp, record)
			ledger := t04.Read(t, f.Runs+"/RECEIPTS.jsonl")
			ledger = bytes.ReplaceAll(ledger, []byte(t04.SHA(oldManifest)), []byte(r.ManifestSHA256))
			ledger = bytes.ReplaceAll(ledger, []byte(t04.SHA(oldRecord)), []byte(t04.SHA(record)))
			t04.Write(t, root+"/RECEIPTS.jsonl", ledger)
			v, e := estmodel.Archive(root, x.Run)
			t04.Must(t, e)
			defer v.Close()
			_, e = estmodel.Expected(v)
			_, openErr := estmodel.Open(root, x.Run)
			if name == "reordered" {
				t04.Must(t, e)
				t04.Must(t, openErr)
				return
			}
			for _, err := range []error{e, openErr} {
				rejected(t, err, "model_mismatch", "steps[0].pipeline[0].argv.--restore-record")
			}
		})
	}
}

func workspaceFiles(t *testing.T, work string) map[string]string {
	t.Helper()
	files := map[string]string{}
	t04.Must(t, filepath.WalkDir(work, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if strings.HasPrefix(d.Name(), "._") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, e := filepath.Rel(work, path)
		if e != nil {
			return e
		}
		files[rel] = d.Type().String()
		if d.Type().IsRegular() {
			files[rel] += t04.SHA(t04.Read(t, path))
		}
		return nil
	}))
	return files
}

func unchanged(t *testing.T, work string, before map[string]string) {
	t.Helper()
	after := workspaceFiles(t, work)
	for _, p := range names(before, after) {
		if before[p] != after[p] {
			t.Fatalf("verification changed workspace: %s", p)
		}
	}
}

func successfulJob(t *testing.T, f *t04.Suite, q ListsRequest, raw []byte, id string) {
	for field, edit := range map[string]func(*jobs.Job){
		"job.executed":       func(j *jobs.Job) { j.Executed = false },
		"job.waiting":        func(j *jobs.Job) { j.Waiting = "budget_confirm" },
		"receipt.exit_codes": func(j *jobs.Job) { j.Receipt.ExitCodes[0]++ },
		"receipt.scripts":    func(j *jobs.Job) { j.Receipt.Scripts["scripts/pipeline.py"] = t04.SHA([]byte("different")) },
	} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			t04.Copy(t, work, f.Work)
			dir := filepath.Join(work, "jobs", id)
			path, receipt := filepath.Join(dir, "job.json"), filepath.Join(dir, "receipt.json")
			old, r := t04.Read(t, path), t04.Read(t, receipt)
			var j jobs.Job
			t04.Must(t, json.Unmarshal(old, &j))
			if !bytes.Equal(old, t04.JSON(t, j)) || !bytes.Equal(r, t04.JSON(t, j.Receipt)) {
				t.Fatal("inconsistent initial job")
			}
			check := func(bad bool) {
				t.Helper()
				before := workspaceFiles(t, work)
				defer unchanged(t, work, before)
				derivedErr := VerifyDerived(f.Runs, work, q.A)
				x, genErr := Lists(f.Runs, work, q)
				diff, verifyErr := Verify(f.Runs, work, raw)
				for _, e := range []error{derivedErr, genErr, verifyErr} {
					if bad {
						rejected(t, e, "unverified_derivation", field)
					} else {
						t04.Must(t, e)
					}
				}
				if !bad && (len(diff) != 0 || x.Status != OK || !bytes.Equal(raw, t04.JSON(t, x))) {
					t.Fatal("changed valid comparison", diff)
				}
			}
			check(false)
			edit(&j)
			if bytes.Equal(old, t04.JSON(t, j)) {
				t.Fatal("edit ineffective")
			}
			t04.Write(t, path, t04.JSON(t, j))
			if strings.HasPrefix(field, "receipt.") {
				t04.Write(t, receipt, t04.JSON(t, j.Receipt))
			}
			check(true)
			t04.Write(t, path, old)
			t04.Write(t, receipt, r)
			check(false)
		})
	}
}
