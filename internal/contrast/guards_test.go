package contrast

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

// Change a single comparison input in a private copy of the actual derived
// archive. Keep inventory and receipt hashes consistent so P01 and P02 pass.
func mismatch(t *testing.T, f *fixture, id, field string) string {
	t.Helper()
	runs := filepath.Join(t.TempDir(), "runs")
	check(t, os.CopyFS(runs, os.DirFS(f.runs)))
	dir := filepath.Join(runs, id)
	runFile := filepath.Join(dir, "run.json")
	old := readBytes(t, runFile)
	var rec baseline.Record
	check(t, json.Unmarshal(old, &rec))
	var manifest map[string]any
	check(t, json.Unmarshal(readBytes(t, filepath.Join(dir, "manifest.json")), &manifest))
	save := func(name string, b []byte) string {
		h := sha(b)
		for i := range rec.Inventory {
			if rec.Inventory[i].Path == name {
				rec.Inventory[i].SHA256 = h
				check(t, os.WriteFile(filepath.Join(dir, name), b, 0600))
				return h
			}
		}
		t.Fatalf("not inventoried %s", name)
		return ""
	}
	switch field {
	case "model":
		manifest["spec"].(map[string]any)["model"] = "another model"
	case "argv":
		argv := append(rec.Steps[0].Stages[0].Argv, "--interaction")
		rec.Steps[0].Stages[0].Argv = argv
		manifest["steps"].([]any)[0].(map[string]any)["pipeline"] = [][]string{argv}
	case "input", "unit":
		name := "data/comments_export.csv"
		if field == "unit" {
			name = "base.lineage.json"
			path := "out/product_month.csv"
			data := readBytes(t, filepath.Join(dir, "outputs", path))
			data = bytes.Replace(data, []byte("unit,"), []byte("code,"), 1)
			hash := save("outputs/"+path, data)
			for i := range rec.Outputs {
				if rec.Outputs[i].Path == path {
					rec.Outputs[i].SHA256 = hash
				}
			}
			for i := range rec.Steps[0].Outputs {
				if rec.Steps[0].Outputs[i].Path == path {
					rec.Steps[0].Outputs[i].SHA256 = hash
				}
			}
		}
		path := "evidence/files/" + name
		data := readBytes(t, filepath.Join(dir, path))
		if field == "unit" {
			var decl map[string]any
			check(t, json.Unmarshal(data, &decl))
			decl["levels"].(map[string]any)["unit"].(map[string]any)["key"] = "code"
			data = jsonBytes(t, decl)
		} else {
			data = bytes.Replace(data, []byte("c00001"), []byte("z00001"), 1)
		}
		h := save(path, data)
		for i := range rec.Files {
			if rec.Files[i].Path == name {
				rec.Files[i].SHA256 = h
				rec.Files[i].Size = int64(len(data))
			}
		}
		for _, file := range manifest["files"].([]any) {
			item := file.(map[string]any)
			if item["path"] == name {
				item["sha256"] = h
			}
		}
	}
	prev := rec.ManifestSHA256
	rec.ManifestSHA256 = save("manifest.json", jsonBytes(t, manifest))
	updated := jsonBytes(t, rec)
	check(t, os.WriteFile(runFile, updated, 0600))
	ledger := filepath.Join(runs, "RECEIPTS.jsonl")
	receipts := bytes.Replace(readBytes(t, ledger), []byte(sha(old)), []byte(sha(updated)), 1)
	receipts = bytes.Replace(receipts, []byte(prev), []byte(rec.ManifestSHA256), 1)
	check(t, os.WriteFile(ledger, receipts, 0600))
	return runs
}

func TestArchiveGuards(t *testing.T) {
	t.Parallel()
	f := setup(t)
	base := f.base("t01", "base")
	a := f.derive(base, "group", "c00001", branch.Change{Lever: "restore", Add: []string{"01-2025-03"}})
	b := f.derive(base, "record", "c00650", branch.Change{Lever: "restore_record", Add: []string{"c00650"}})
	ab := f.derive(base, "cell", "", branch.Change{}, a.proposal, b.proposal)
	ids := []string{a.run, b.run, ab.run}
	q := Request{Base: base, Against: ids, Grid: ids}
	if f.table(q).Grid.Interaction == nil {
		t.Fatal("control grid rejected")
	}
	for field, reason := range map[string]string{"argv": "估計命令不同", "input": "輸入檔不同", "unit": "單位鍵定義不同", "model": "模型不同"} {
		t.Run(field, func(t *testing.T) {
			runs := mismatch(t, f, a.run, field)
			plain := q
			plain.Grid = nil
			v, err := Generate(runs, f.work, plain)
			check(t, err)
			row := v.Rows[1]
			if !row.Eligibility.OK() || !slices.Equal(row.Reasons, []string{reason}) || row.Delta != nil || !slices.Contains(row.Status, "ineligible") || v.Rows[2].Delta == nil {
				t.Errorf("%s reasons=%v delta_available=%t eligibility=%v", field, row.Reasons, row.Delta != nil, row.Eligibility.OK())
			}
			if _, e := Generate(runs, f.work, q); e == nil || !strings.Contains(e.Error(), a.run) {
				t.Errorf("%s grid rejection=%v", field, e)
			}
		})
	}
}
