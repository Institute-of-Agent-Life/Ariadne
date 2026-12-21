package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func TestLeverValidation(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	for _, tc := range []struct{ name, old, newText string }{
		{"unregistered", "data/batch-2025-07.csv", "other.csv"},
		{"unknown", "\"gap_exit\": 3", "\"gap_exit\": 3, \"x\": true"},
		{"duplicate", "\"stage\": 0", "\"stage\": 9, \"stage\": 0"},
		{"stage", "\"stage\": 0,", ""},
		{"wrongStep", "\"step\": \"estimate\"", "\"step\": \"other\""},
		{"badPosition", "\"position\": 2", "\"position\": 0"},
		{"wrongDomain", "\"domain\": \"unit\"", "\"domain\": \"record\""},
		{"flag", "\"--restore-record\"", "\"--restore\""},
		{"unregisteredOutput", "out/sample.csv", "unregistered.csv"},
		{"noAppend", "\"--preview\"", "\"--restore\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := *b
			x.levers = map[string]Lever{}
			x.commands = Levers{}
			x.files = map[string][]byte{}
			for k, v := range b.files {
				x.files[k] = v
			}
			raw := string(b.files["levers.json"])
			if !strings.Contains(raw, tc.old) {
				t.Fatal(tc.old)
			}
			x.files["levers.json"] = []byte(strings.Replace(raw, tc.old, tc.newText, 1))
			denied(t, x.parseLevers())
		})
	}
}
func TestInvalidScopeAndBindings(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	sel := f.selection(t, "c00650")
	in := input(f.base, "group", sel, Change{Lever: "restore", Add: []string{focus}})
	bad := in
	bad.Selection = &Reference{ID: f.selection(t, "c00001", "c00650")}
	_, e := f.Propose(bad)
	denied(t, e)
	bad = in
	bad.Selection = nil
	_, e = f.Propose(bad)
	denied(t, e)
	bad = in
	bad.Scope = "sweep"
	bad.Selection = nil
	_, e = f.Propose(bad)
	denied(t, e)
	bad = in
	bad.Scope = "class"
	_, e = f.Propose(bad)
	denied(t, e)
	bad = input(f.base, "batch", "", Change{Lever: "dedupe", Old: "user", New: "all"})
	_, e = f.Propose(bad)
	denied(t, e)
	p := f.propose(t, in)
	req := f.authorize(t, p)
	v, e := f.ReadPreview(p.ID, 1)
	must(t, e)
	if v.UnchangedCount != 47 || len(v.NearMisses) == 0 || v.Counts["entered"] == 0 || len(v.Downstream) < 2 {
		t.Fatal(v.UnchangedCount, v.NearMisses, v.Counts)
	}
	_, e = f.Authorize(" ", "", []Item{{Proposal: p.ID, Version: 1}}, 1)
	denied(t, e)
	_, e = f.Authorize("t", "", []Item{{Proposal: p.ID, Version: 1, PreviewSHA256: strings.Repeat("0", 64)}}, 1)
	denied(t, e)
	ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
	before := read(t, ledger)
	for _, file := range []string{filepath.Join(f.runs, f.base, "manifest.json"), filepath.Join(f.work, "selections", sel, "selection.json"), filepath.Join(f.work, p.source(), "scripts", "pipeline.py"), filepath.Join(f.work, "authorizations", req.Authorization, "authorization.json")} {
		raw := read(t, file)
		must(t, os.WriteFile(file, append(raw, ' '), 0600))
		_, e = f.Run(req)
		denied(t, e)
		must(t, os.WriteFile(file, raw, 0600))
	}
	if !bytes.Equal(before, read(t, ledger)) {
		t.Fatal("refusal wrote run")
	}
	r := f.execute(t, req, 0)
	bad = in
	bad.Base = Base{Run: r.Run}
	bad.Changes = []Change{{Lever: "restore", Base: []string{focus}, Remove: []string{focus}}}
	_, e = f.Propose(bad)
	if !errors.Is(e, ErrScope) {
		t.Fatalf("cross run: %v", e)
	}
	_, e = f.Adopt(p.ID, f.base, "tester")
	denied(t, e)
	_, e = f.Adopt(p.ID, r.Run, " ")
	denied(t, e)
}
func TestPreviewFailure(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"absent", "failed"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, "t01", "base", func(src string) {
				if mode == "absent" {
					raw := read(t, filepath.Join(src, "t01", "levers.json"))
					var l Levers
					must(t, json.Unmarshal(raw, &l))
					l.Preview = nil
					patch(t, src, "levers.json", string(raw), string(encode(l)))
				} else {
					patch(t, src, "scripts/pipeline.py", "clean.clean(args)", "if args.preview: sys.exit(8)\n    clean.clean(args)")
				}
			})
			p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "user"}))
			ledger := filepath.Join(f.runs, "RECEIPTS.jsonl")
			before := read(t, ledger)
			v, e := f.Preview(p.ID)
			must(t, e)
			if v.Status != "failed" || v.Error == "" || v.InScope {
				t.Fatal(v)
			}
			_, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: 1}}, 1)
			denied(t, e)
			if !bytes.Equal(before, read(t, ledger)) {
				t.Fatal("preview wrote run")
			}
		})
	}
}
func TestReservationGate(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "merge", New: "keep"}))
	req := f.authorize(t, p)
	f.execute(t, req, 0)
	for _, file := range []string{p.source() + "/manifest.json", previewPath(p.ID, 1) + "/manifest.json", p.source() + "/run-" + req.RequestID + ".json"} {
		called := false
		runs := filepath.Join(t.TempDir(), "blocked")
		_, code, e := baseline.RunDerived(filepath.Join(f.work, file), runs, func(x *baseline.Derivation, digest string) error { called = true; return ErrUnauthorized })
		if code != 2 || e == nil || called != strings.Contains(file, "/run-") {
			t.Fatal(file, code, e, called)
		}
		if _, e = os.Stat(runs); !os.IsNotExist(e) {
			t.Fatal("callback too late")
		}
	}
}

func TestCellRecordRule(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", nil)
	rec := f.propose(t, input(f.base, "record", f.selection(t, "c00650"), Change{Lever: "restore_record", Add: []string{"c00650"}}))
	batch := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	in := input(f.base, "cell", "", Change{})
	in.Parents = []string{rec.ID, batch.ID}
	in.Changes = nil
	p := f.propose(t, in)
	res := f.execute(t, f.authorize(t, p), 0)
	run := lineage.Open(filepath.Join(f.runs, res.Run))
	u, e := run.Unit(focus)
	must(t, e)
	if u.Status != "verified" || len(run.Declaration.Exceptions) != 1 || run.Declaration.Exceptions[0].Rule != "all" {
		t.Fatal(u.Status, run.Declaration.Exceptions, u.Conflicts)
	}
}
