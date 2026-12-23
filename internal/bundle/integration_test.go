package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

func verifyErr(t *testing.T, e error, r Reason, p string) {
	t.Helper()
	var x *Error
	if !errors.As(e, &x) || x.Code != r || !slices.Contains(x.Paths, p) {
		t.Fatalf("want %s at %s got %#v", r, p, e)
	}
}

func copyWork(t *testing.T, f *study.Fixture) string {
	t.Helper()
	w := t.TempDir()
	t04.Copy(t, w, f.Work)
	return w
}

func emit(t *testing.T, runs, w string, q Request, id string) (string, *archive) {
	t.Helper()
	plan, e := Preview(runs, w, q)
	if e != nil {
		t.Fatalf("preview %#v", e)
	}
	result, e := Export(runs, w, ExportRequest{q, id, plan.PreviewSHA256})
	if e != nil {
		t.Fatalf("export %#v", e)
	}
	file := w + "/bundles/" + id + ".zip"
	raw := t04.Read(t, file)
	a, e := unpack(raw)
	t04.Must(t, e)
	if a.m.PreviewSHA256 != plan.PreviewSHA256 || result.SHA256 != t04.SHA(raw) {
		t.Fatal("published bytes changed")
	}
	return file, a
}

func runCheck(t *testing.T, report *Report, id string) RunCheck {
	t.Helper()
	for _, x := range report.Runs {
		if x.Run == id {
			return x
		}
	}
	t.Fatal("missing run", id)
	return RunCheck{}
}

func replaceMember(t *testing.T, src, dst, member string, remove bool) {
	t.Helper()
	z, e := zip.OpenReader(src)
	t04.Must(t, e)
	defer z.Close()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	found := false
	for _, f := range z.File {
		if f.Name != member {
			t04.Must(t, w.Copy(f))
			continue
		}
		found = true
		if !remove {
			m, e := w.Create(member)
			t04.Must(t, e)
			_, e = m.Write([]byte("altered"))
			t04.Must(t, e)
		}
	}
	if !found {
		t.Fatal(member)
	}
	t04.Must(t, w.Close())
	t04.Write(t, dst, buf.Bytes())
}

func handoff(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	runs := t.TempDir()
	t04.Copy(t, runs, f.Runs)
	journal := t04.Read(t, w+"/events.jsonl")
	var lines []byte
	var seq EventIndex
	var cursor, next int64
	var task string
	for line := range bytes.SplitAfterSeq(journal, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev jobs.Event
		t04.Must(t, json.Unmarshal(line, &ev))
		if bytes.Contains(ev.Data, []byte(f.Proposal)) {
			task = ev.TaskID
		}
	}
	for line := range bytes.SplitAfterSeq(journal, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var ev jobs.Event
		t04.Must(t, json.Unmarshal(line, &ev))
		if ev.TaskID != task {
			if len(seq) > 0 && next == 0 {
				cursor = ev.Seq
			}
			continue
		}
		if cursor != 0 && next == 0 {
			next = ev.Seq
		}
		seq = append(seq, ev.Seq)
		lines = append(lines, line...)
	}
	if cursor == 0 || next == 0 {
		t.Fatal("missing interleaving")
	}
	// Synthetic P04 follow-ups, not job/task/event fixtures.
	for _, p := range []string{"policy/rules.json", "egress/log.json", "budget/prices.json", "tasks/" + task + "/inputs/1.json", "tasks/" + task + "/turns/1.json", "jobs/" + jobs.ID("exec-"+f.Proposal) + "/commitment.json", "unmapped.json", "._ignored", "core.lock", "core.json", "core.token", "core.log"} {
		t04.Write(t, w+"/"+p, []byte("{}"))
	}
	file, a := emit(t, runs, w, q, "handoff")
	t.Logf("manifest %s profile=%s created_at=%s preview_sha256=%s first=%s", a.m.Schema, a.m.Profile, a.m.CreatedAt, a.m.PreviewSHA256, t04.JSON(t, a.m.Items[0]))
	var idx EventIndex
	t04.Must(t, json.Unmarshal(a.members["workspace/events-index.json"], &idx))
	if !slices.Equal(idx, seq) || !bytes.Equal(lines, a.members["workspace/events.jsonl"]) || idx.After(cursor)[0] != next || idx.Cursor(cursor) >= cursor {
		t.Fatal("event bytes or cursor changed")
	}
	for p, data := range a.members {
		for _, other := range []string{f.Other, f.Twin, f.IDs["twin"], f.IDs["t01"]} {
			if strings.Contains(p, other) || bytes.Contains(data, []byte(other)) {
				t.Fatalf("foreign study in %s", p)
			}
		}
		if strings.HasPrefix(p, "workspace/jobs/") || strings.HasPrefix(p, "workspace/tasks/") {
			if !bytes.Equal(data, t04.Read(t, w+"/"+strings.TrimPrefix(p, "workspace/"))) {
				t.Fatal("changed", p)
			}
		}
		if strings.HasPrefix(p, "runs/") && p != "runs/RECEIPTS.jsonl" && !bytes.Equal(data, t04.Read(t, runs+"/"+strings.TrimPrefix(p, "runs/"))) {
			t.Fatal("changed", p)
		}
	}
	for line := range bytes.SplitAfterSeq(a.members["runs/RECEIPTS.jsonl"], []byte("\n")) {
		if !bytes.Contains(t04.Read(t, runs+"/RECEIPTS.jsonl"), line) {
			t.Fatal("receipt changed")
		}
	}
	expected := map[Class]bool{Policy: false, Budget: false, Egress: false, Task: false, Job: false, Judgment: false, Selection: false, Unknown: false, Comparison: false}
	for _, it := range a.m.Items {
		if strings.Contains(it.Path, "._") {
			t.Fatal("metadata included")
		}
		if strings.HasPrefix(it.Path, "workspace/core.") {
			t.Fatal("a bundle names the files of a running core", it.Path)
		}
		switch it.Class {
		case Unknown:
			if it.Reason != Unclassified || it.Decision != Withhold {
				t.Fatal(it)
			}
		case Policy, Budget, Egress:
			if it.Reason != NotTransferable || it.Decision != Withhold {
				t.Fatal(it)
			}
		default:
			if it.Decision == Withhold {
				continue
			}
		}
		expected[it.Class] = true
	}
	for cl, ok := range expected {
		if !ok {
			t.Fatal("missing class", cl)
		}
	}
	// Remove both original roots from the namespace, including on exFAT
	// where chmod cannot make a directory unreadable.
	moved := t.TempDir() + "/export.zip"
	t04.Write(t, moved, t04.Read(t, file))
	for _, p := range []string{w, runs} {
		t04.Must(t, os.Rename(p, p+"-offline"))
		t.Cleanup(func() { t04.Must(t, os.Rename(p+"-offline", p)) })
	}
	target := t.TempDir() + "/received"
	rep, e := Open(moved, target)
	t04.Must(t, e)
	x := runCheck(t, rep, f.Derived)
	t.Logf("opened read_only=%v run=%s", rep.ReadOnly, t04.JSON(t, x))
	if !rep.ReadOnly || len(rep.Runs) != 4 || !x.Readable || !x.Recheckable || !x.Rerunnable || x.EnvOK {
		t.Fatal(x)
	}
	if _, e = Open(moved, target); e == nil {
		t.Fatal("merged into target")
	}
	mapped, e := Relocate(target, w+"/events.jsonl")
	t04.Must(t, e)
	if mapped != target+"/workspace/events.jsonl" {
		t.Fatal(mapped)
	}
	rep, e = Check(target, func(baseline.Probe) ([]byte, []byte, error) { return nil, nil, os.ErrNotExist })
	t04.Must(t, e)
	x = runCheck(t, rep, f.Derived)
	if x.EnvOK || len(x.Issues) == 0 || x.Issues[0].Reason != ProbeFailed {
		t.Fatal(x)
	}
	// Only the two reviewed fixture probes may execute in this explicit check.
	rep, e = Check(target, func(p baseline.Probe) ([]byte, []byte, error) {
		var cmd *exec.Cmd
		switch p.Name {
		case "r_version":
			cmd = exec.Command("Rscript", "--vanilla", "-e", "cat(R.version.string)")
		case "python_version":
			cmd = exec.Command("/usr/bin/python3", "-c", "import sys; print(sys.version.split()[0])")
		default:
			return nil, nil, os.ErrInvalid
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		return data, stderr.Bytes(), err
	})
	t04.Must(t, e)
	if !runCheck(t, rep, f.Derived).EnvOK {
		t.Fatal("reviewed local probes did not restore env_ok")
	}
	for _, tc := range []struct {
		name     string
		readable bool
	}{
		{"runs/RECEIPTS.jsonl", false}, {"workspace/proposals/" + f.Proposal + "/previews/1/out/membership.csv", true}, {"runs/" + f.Derived + "/evidence/files/data/notices.csv", false}, {"workspace/jobs/" + jobs.ID("exec-"+f.Proposal) + "/receipt.json", true},
	} {
		p := target + "/" + tc.name
		data := t04.Read(t, p)
		for _, gap := range []GapKind{Missing, Tampered} {
			if gap == Missing {
				t04.Must(t, os.Remove(p))
			} else {
				t04.Write(t, p, []byte("altered"))
			}
			r, e := Check(target, nil)
			t04.Must(t, e)
			y := runCheck(t, r, f.Derived)
			if y.Readable != tc.readable || y.Recheckable || y.Rerunnable || !slices.Contains(r.Gaps, Gap{tc.name, gap, t04.SHA(data)}) {
				t.Fatalf("%s %s %+v", tc.name, gap, y)
			}
		}
		t04.Write(t, p, data)
		r, e := Check(target, nil)
		t04.Must(t, e)
		if !runCheck(t, r, f.Derived).Recheckable {
			t.Fatal("not restored", p)
		}
	}
}

func rawTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	q.Settings.IncludeRaw = false
	b := t04.Read(t, f.Runs+"/"+f.IDs["A"]+"/evidence/files/data/notices.csv")
	t04.Write(t, w+"/proposals/"+f.Proposal+"/previews/1/copied.bin", b)
	file, a := emit(t, f.Runs, w, q, "raw")
	found := map[string]bool{}
	for _, it := range a.m.Items {
		if it.SHA256 == t04.SHA(b) {
			if it.Class != Raw || it.Decision != Withhold || it.Reason != ExcludedRaw {
				t.Fatal("raw_input escaped", it)
			}
			for _, part := range []string{"runs/", "/source/", "/previews/", "copied.bin"} {
				if strings.Contains(it.Path, part) {
					found[part] = true
				}
			}
		}
	}
	if len(found) != 4 {
		t.Fatal(found)
	}
	for _, data := range a.members {
		if bytes.Equal(data, b) {
			t.Fatal("raw bytes present")
		}
	}
	rep, e := Open(file, t.TempDir())
	t04.Must(t, e)
	if !slices.ContainsFunc(rep.Gaps, func(g Gap) bool { return g.Kind == Withheld && g.SHA256 == t04.SHA(b) }) {
		t.Fatal("withheld not distinguished")
	}
}

func sharedTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	runs := t.TempDir()
	t04.Copy(t, runs, f.Runs)
	d, e := branch.Open(runs, w)
	t04.Must(t, e)
	defer d.Close()
	g := *f.Suite
	g.Work = w
	g.Runs = runs
	prop := study.Propose(t, &g, d, f.IDs["B"])
	id, auth := study.Run(t, d, prop, f.Other)
	_, e = Preview(runs, w, q)
	verifyErr(t, e, Shared, "workspace/authorizations/"+auth+"/authorization.json")
	q.Settings.ExcludeShared = true
	file, a := emit(t, runs, w, q, "shared")
	for p := range a.members {
		if strings.Contains(p, auth) {
			t.Fatal("shared record released")
		}
	}
	rep, e := Open(file, t.TempDir())
	t04.Must(t, e)
	x := runCheck(t, rep, id)
	if !x.Readable || x.Recheckable || x.Rerunnable || len(x.Issues) == 0 || x.Issues[0].Reason != Shared {
		t.Fatal("shared grant", x)
	}
}

func pendingTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	p := "sessions/" + refs.Study(q.Study).Dir() + "/pending.json"
	t04.Write(t, w+"/"+p, []byte("{}"))
	_, e := Preview(f.Runs, w, q)
	verifyErr(t, e, Unfinished, "workspace/"+p)
	t04.Must(t, os.Remove(w+"/"+p))
	_, e = Preview(f.Runs, w, q)
	t04.Must(t, e)
	d, e := branch.Open(f.Runs, w)
	t04.Must(t, e)
	defer d.Close()
	hit := false
	d.Configure = func(s *jobs.Store) {
		s.Fault = func(stage string) error {
			if stage == "receipt" {
				hit = true
				_, e := Preview(f.Runs, w, q)
				verifyErr(t, e, Unfinished, "workspace/jobs/"+jobs.ID("live")+"/job.json")
			}
			return nil
		}
	}
	_, e = d.PreviewRequest("live", f.Proposal)
	t04.Must(t, e)
	if !hit {
		t.Fatal("not paused")
	}
	_, e = Preview(f.Runs, w, q)
	t04.Must(t, e)
}

func projections(t *testing.T, original *study.Fixture) {
	w := copyWork(t, original)
	f := *original.Suite
	f.Work = w
	f.Runs = t.TempDir()
	f.IDs = maps.Clone(f.IDs)
	t04.Copy(t, f.Runs, original.Runs)
	f.Load(t, "iid", "python-A")
	inference, e := specdiff.Inference(f.Runs, w, specdiff.InferenceRequest{Runs: []string{f.IDs["A"], f.IDs["iid"]}})
	t04.Must(t, e)
	engines, e := specdiff.Engines(f.Runs, w, specdiff.EnginesRequest{A: f.IDs["A"], B: f.IDs["python-A"]})
	t04.Must(t, e)
	t04.Write(t, w+"/comparisons/inference.json", t04.JSON(t, inference))
	t04.Write(t, w+"/comparisons/engines.json", t04.JSON(t, engines))
	t04.Write(t, w+"/comparisons/sequence.json", original.Sequence)
	t04.Write(t, w+"/PRIVATE_FILE_445", []byte(`{"error":"PRIVATE_ERROR_991"}`))
	_, e = notes.Save(w, notes.Write{Key: notes.Key{Study: refs.Study{ID: "t04", Synthetic: true}, Branch: "base", Node: "node"}, Note: notes.Note{Text: "PRIVATE_NOTE_207", RequestID: "note"}})
	t04.Must(t, e)
	openDesk(t, f.Runs, w, Study{"t04", true}).decide(t, decisions.Defer, func(r *decision.Request) { deferral(original.Proposal)(r); r.Reason = "PRIVATE_REASON_824" })
	table, e := specdiff.Lists(f.Runs, w, specdiff.ListsRequest{A: f.IDs["A"], B: f.IDs["B"], By: "time"})
	t04.Must(t, e)
	t04.Write(t, w+"/comparisons/list.json", t04.JSON(t, table))
	// Reuse a single verified, immutable source for the settings matrix.
	// The normal Preview/Export route below independently rebuilds it.
	c, e := scan(f.Runs, w, Study{"t04", true}, false)
	t04.Must(t, e)
	_, e = c.filter(Request{Profile: Share, Study: c.study})
	t04.Must(t, e)
	models, e := c.verifiedModels(f.Runs, w)
	t04.Must(t, e)
	for bits := range 16 {
		settings := Settings{SmallCellK: 5, SampleKeys: bits&1 != 0, ProductNames: bits&2 != 0, FileNames: bits&4 != 0, Scripts: bits&8 != 0}
		q := Request{Share, Study{"t04", true}, settings, "合法 0 1"}
		snap := snapshot{members: map[string][]byte{}}
		snap.Index = Index{Profile: Share, Study: q.Study, Settings: settings, Boundary: []Boundary{}}
		e := snap.share(c, models, q)
		if settings.Scripts && !settings.FileNames {
			var bad *Error
			if !errors.As(e, &bad) || bad.Code != Restricted || bad.Line < 1 {
				t.Fatalf("script names %#v", e)
			}
			continue
		}
		t04.Must(t, e)
		snap.PreviewSHA256 = digest(snap.Index)
		var buf bytes.Buffer
		t04.Must(t, snap.encode(&buf))
		a, e := unpack(buf.Bytes())
		t04.Must(t, e)
		t04.Must(t, snap.restrictions.check(a))
		file := fmt.Sprintf("%s/share-%d.zip", t.TempDir(), bits)
		t04.Write(t, file, buf.Bytes())
		if bits == 0 || bits == 15 {
			var published *archive
			file, published = emit(t, f.Runs, w, q, fmt.Sprintf("share-%d", bits))
			if published.m.PreviewSHA256 != snap.PreviewSHA256 {
				t.Fatal("confirmed projection changed")
			}
			a = published
		}
		opened, e := OpenShare(file)
		t04.Must(t, e)
		if opened.PreviewSHA256 != a.m.PreviewSHA256 || len(opened.Documents) != len(a.members) {
			t.Fatal("share reopening")
		}
		if bits == 0 {
			t.Logf("share %s %s %s", a.m.PreviewSHA256, t04.JSON(t, a.m.Items[0]), t04.JSON(t, a.m.Boundary[0]))
		}
		assertSuppressed(t, t04.JSON(t, []any{a.m, opened.Documents}))
		scripts := 0
		for p := range a.members {
			if strings.Contains(p, "scripts/") {
				scripts++
			}
		}
		if (scripts > 0) != settings.Scripts || len(a.m.Boundary) != 10 {
			t.Fatal(bits, scripts, len(a.m.Boundary))
		}
	}
}

func TestInvalidZip(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"/abs", "../x", "runs/../x", "runs/x", "workspace/link", "C:\\test"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		h := &zip.FileHeader{Name: name}
		if name == "workspace/link" {
			h.SetMode(os.ModeSymlink | 0600)
		}
		_, e := z.CreateHeader(h)
		t04.Must(t, e)
		if name == "runs/x" {
			_, e = z.Create(name)
			t04.Must(t, e)
		}
		t04.Must(t, z.Close())
		_, e = unpack(b.Bytes())
		verifyErr(t, e, Invalid, "entry")
	}
	var s Study
	if json.Unmarshal([]byte(`{"id":"t04"}`), &s) == nil {
		t.Fatal("ambiguous study")
	}
	_, e := Preview(t.TempDir(), t.TempDir(), Request{Profile: Handoff, Study: Study{"empty", true}})
	verifyErr(t, e, Empty, "study")
}
