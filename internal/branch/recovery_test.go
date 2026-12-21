package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func TestConcurrentPreviews(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"}))
	path := filepath.Join(f.work, p.dir(), "previews")
	must(t, os.MkdirAll(filepath.Join(path, "1"), 0700))
	versions := make(chan int, 2)
	for range 2 {
		go func() {
			v, e := f.Preview(p.ID)
			if e != nil {
				t.Error(e)
				versions <- 0
				return
			}
			versions <- v.Version
		}()
	}
	x, y := <-versions, <-versions
	if min(x, y) != 2 || max(x, y) != 3 {
		t.Fatal(x, y)
	}
	index := read(t, filepath.Join(path, "index.json"))
	if string(index) != "[2,3]" {
		t.Fatal(string(index))
	}
	if _, e := os.Stat(filepath.Join(path, "1", "interrupted")); e != nil {
		t.Fatal(e)
	}
	a, e := f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: 2}}, 1)
	must(t, e)
	req := Request{Authorization: a.ID, Proposal: p.ID, RequestID: "run1"}
	for _, rel := range []string{"proposal.json", "previews/2/preview.json", "previews/2/out/membership.csv"} {
		file := filepath.Join(f.work, p.dir(), rel)
		raw := read(t, file)
		must(t, os.WriteFile(file, append(raw, ' '), 0600))
		_, e = f.Run(req)
		denied(t, e)
		must(t, os.WriteFile(file, raw, 0600))
	}
	f.execute(t, req, 0)
}
func TestReservationRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, stage := range []string{"reserved", "published", "lostUse", "multiple"} {
		t.Run(stage, func(t *testing.T) {
			in := input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"})
			in.RequestID = stage
			req := f.authorize(t, f.propose(t, in))
			f.interrupt = func(s string) error {
				if stage == s || s == "published" && (stage == "lostUse" || stage == "multiple") {
					return errors.New("crash")
				}
				return nil
			}
			_, e := f.Run(req)
			denied(t, e)
			f.interrupt = nil
			if stage == "reserved" {
				file := filepath.Join(f.work, "authorizations", req.Authorization, "uses", "0", req.RequestID+".json")
				must(t, os.WriteFile(file, []byte("{"), 0600))
			}
			if stage == "lostUse" {
				must(t, os.Remove(filepath.Join(f.work, "authorizations", req.Authorization, "uses", "0", req.RequestID+".json")))
			}
			if stage == "multiple" {
				// A second directory with the same binding cannot be chosen by order.
				dirs, err := os.ReadDir(f.runs)
				must(t, err)
				for _, dir := range dirs {
					if dir.IsDir() && dir.Name() != f.base && valid(dir.Name()) {
						raw := read(t, filepath.Join(f.runs, dir.Name(), "run.json"))
						if bytes.Contains(raw, []byte(req.RequestID)) {
							copyDir := filepath.Join(f.runs, "copy")
							must(t, os.Mkdir(copyDir, 0700))
							must(t, os.WriteFile(filepath.Join(copyDir, "run.json"), raw, 0600))
							break
						}
					}
				}
				_, e = f.Run(req)
				if !errors.Is(e, ErrConflict) {
					t.Fatal("competing bindings", e)
				}
				u, e := readJSON[Reservation](f.Dispatcher.work, Binding{Authorization: req.Authorization, RequestID: req.RequestID}.use())
				must(t, e)
				if u.Result == nil || u.Result.Status != "conflict" {
					t.Fatal(u.Result)
				}
				return
			}
			ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
			before := read(t, ledger)
			r, e := f.Run(req)
			must(t, e)
			if stage == "reserved" && r.Status != "interrupted" || stage != "reserved" && r.Status != "succeeded" {
				t.Fatal(r)
			}
			req.RequestID += "2"
			_, e = f.Run(req)
			denied(t, e)
			if !bytes.Equal(before, read(t, ledger)) {
				t.Fatal("ran twice")
			}
		})
	}
}
func patch(t *testing.T, src, file, old, newText string) {
	root := filepath.Join(src, "t01")
	p := filepath.Join(root, file)
	raw := string(read(t, p))
	if !strings.Contains(raw, old) {
		t.Fatal(old)
	}
	updated := []byte(strings.Replace(raw, old, newText, 1))
	must(t, os.WriteFile(p, updated, 0600))
	manifest := filepath.Join(root, "base.manifest.json")
	var m map[string]any
	must(t, json.Unmarshal(read(t, manifest), &m))
	for _, v := range m["files"].([]any) {
		f := v.(map[string]any)
		if f["path"] == file {
			f["sha256"] = sum(updated)
		}
	}
	save(t, manifest, m)
}
func TestScopeDrift(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", func(src string) {
		patch(t, src, "scripts/clean.py", "restored = set(args.restore_record)", "restored = set(args.restore_record)\n    if restored: restored.add('c00651')")
	})
	p := f.propose(t, input(f.base, "record", f.selection(t, "c00650"), Change{Lever: "restore_record", Add: []string{"c00650"}}))
	v, e := f.Preview(p.ID)
	must(t, e)
	if v.InScope || len(v.Outside) == 0 {
		t.Fatal("scope drift not reported")
	}
	_, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
	denied(t, e)
}
func TestAdoptionRefusals(t *testing.T) {
	t.Parallel()
	for name, edit := range map[string]string{
		"unrestored":      "restored.clear()",
		"weight":          "pass",
		"reason":          "pass",
		"rule":            "pass",
		"unit":            "pass",
		"previewMismatch": "pass",
		"batchMismatch":   "pass",
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "t01", "base", func(src string) {
				script := "scripts/clean.py"
				patch(t, src, script, "restored = set(args.restore_record)", "restored = set(args.restore_record)\n    if restored: "+edit)
				if name == "batchMismatch" {
					patch(t, src, script, "months.append(month)", "if args.with_batch and restored and key.endswith('-07'):\n            members[-1][4] = '批次漂移'\n        months.append(month)")
				} else if name != "unrestored" {
					change := map[string]string{"weight": "m[5] = '2'", "reason": "m[3] = 'kept'", "rule": "m[9] = 'all'", "unit": "month[4] = '9'", "previewMismatch": "if not args.preview: m[4] = '漂移'"}[name]
					if name == "rule" {
						var l Levers
						must(t, json.Unmarshal(read(t, filepath.Join(src, "t01", "levers.json")), &l))
						patch(t, src, "base.lineage.json", `"rules": {`, `"rules": {"all":`+string(encode(l.Levers[0].Values["all"].Rule))+",")
					}
					patch(t, src, script, "months.append(month)", "for m in members:\n            if m[0] in restored and m[1] == key:\n                "+change+"\n        months.append(month)")
				}
			})
			p := f.propose(t, input(f.base, "record", f.selection(t, "c00650"), Change{Lever: "restore_record", Add: []string{"c00650"}}))
			res, e := f.Run(f.authorize(t, p))
			must(t, e)
			if name == "previewMismatch" {
				checkMismatch(t, f, res, "c00650")
			} else if res.Status != "succeeded" {
				t.Fatal(res)
			}
			if l := lineage.Open(filepath.Join(f.runs, res.Run)); !l.Eligibility.OK() {
				t.Fatal(l.Eligibility)
			}
			_, e = f.Adopt(p.ID, res.Run, "tester")
			denied(t, e)
		})
	}
}

func TestOppositeAdoptions(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", func(src string) {
		raw := read(t, filepath.Join(src, "t01", "levers.json"))
		var l Levers
		must(t, json.Unmarshal(raw, &l))
		l.Batch = nil
		patch(t, src, "levers.json", string(raw), string(encode(l)))
	})
	var first string
	for i, c := range []Change{{Lever: "restore", Add: []string{focus}}, {Lever: "restore", Base: []string{focus}, Remove: []string{focus}}} {
		p := f.propose(t, input(f.base, "group", f.selection(t, "c00650"), c))
		r := f.execute(t, f.authorize(t, p), 0)
		a, e := f.Adopt(p.ID, r.Run, "tester")
		must(t, e)
		if a.Batch != "not_applicable" {
			t.Fatal(a)
		}
		if i == 0 {
			first = a.ID
			f.base = r.Run
		} else if a.Status != "undetermined" || len(a.Conflicts) != 1 || a.Conflicts[0] != first {
			t.Fatal("opposite decisions", a.Status, a.Conflicts)
		}
	}
	old, e := f.Adoptions()
	must(t, e)
	if len(old) != 2 {
		t.Fatal(len(old))
	}
}
