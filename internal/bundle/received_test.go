package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	t04.Must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil || strings.HasPrefix(d.Name(), "._") {
			return e
		}
		out[p] = "dir"
		if !d.IsDir() {
			out[p] = t04.SHA(t04.Read(t, p))
		}
		return nil
	}))
	return out
}

// Every lost or altered record a run came from takes away its proof.
func damageTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	// The synthetic isolation record of a run whose preview did not match.
	mark := w + "/quarantine/" + f.Derived + ".json"
	record := t04.Read(t, f.Runs+"/"+f.Derived+"/run.json")
	t04.Write(t, mark, t04.JSON(t, object{"run": f.Derived, "run_sha256": t04.SHA(record), "reason": "preview_mismatch", "keys": []string{"n0008"}}))
	file, a := emit(t, f.Runs, w, q, "isolated")
	t04.Must(t, os.Remove(mark))
	target := t.TempDir() + "/received"
	rep, e := Open(file, target)
	t04.Must(t, e)
	level := func(name string, rep *Report, readable, more bool) {
		t.Helper()
		if x := runCheck(t, rep, f.Derived); x.Readable != readable || x.Recheckable != more || x.Rerunnable != more {
			t.Fatalf("%s %+v", name, x)
		}
	}
	level("isolated", rep, true, false)
	if x := runCheck(t, rep, f.Derived); !slices.ContainsFunc(x.Issues, func(i Issue) bool { return i.Reason == Isolated }) {
		t.Fatalf("%+v", x)
	}
	var marks []string
	for _, x := range a.m.Items {
		if x.Class == Quarantine && x.Decision == Include {
			marks = append(marks, x.Path)
		}
	}
	if len(marks) == 0 {
		t.Fatal("no isolation mark exported")
	}
	for _, p := range marks {
		b := t04.Read(t, target+"/"+p)
		t04.Must(t, os.Remove(target+"/"+p))
		rep, e = Check(target, nil)
		t04.Must(t, e)
		level("mark removed", rep, true, false)
		t04.Write(t, target+"/"+p, append(slices.Clone(b), ' '))
		rep, e = Check(target, nil)
		t04.Must(t, e)
		level("mark altered", rep, true, false)
		t04.Write(t, target+"/"+p, b)
	}
	// A second preview made after the run is not what the run came from.
	basis := func() (n int) {
		c, e := scan(f.Runs, w, q.Study, false)
		t04.Must(t, e)
		on := c.depends(f.Derived)
		for p, f := range c.files {
			if on[f.member(p)] {
				n++
			}
		}
		return n
	}
	before := basis()
	d, e := branch.Open(f.Runs, w)
	t04.Must(t, e)
	late, e := d.PreviewRequest("preview-late", f.Proposal)
	t04.Must(t, e)
	d.Close()
	if late.Version != 2 {
		t.Fatal("version", late.Version)
	}
	if after := basis(); after != before {
		t.Fatal("a later preview changed what the run rests on", before, after)
	}
	file, a = emit(t, f.Runs, w, q, "whole")
	target = t.TempDir() + "/received"
	rep, e = Open(file, target)
	t04.Must(t, e)
	level("whole", rep, true, true)
	job := jobs.ID("exec-" + f.Proposal)
	// Losing any member that led to the run is enough, also one that the
	// verification of the run itself does not read.
	var proposal struct{ Judgment struct{ ID string } }
	t04.Must(t, json.Unmarshal(t04.Read(t, w+"/proposals/"+f.Proposal+"/proposal.json"), &proposal))
	first := jobs.ID("preview-" + t04.SHA([]byte(f.IDs["A"]))[:32])
	dirs := []string{"proposals/" + f.Proposal, "authorizations/" + f.Auth, "jobs/" + job, "requests/exec-" + f.Proposal, "jobs/" + first, "requests/preview-" + t04.SHA([]byte(f.IDs["A"]))[:32]}
	if proposal.Judgment.ID != "" {
		dirs = append(dirs, "judgments/"+proposal.Judgment.ID)
	}
	var made jobs.Job
	t04.Must(t, json.Unmarshal(t04.Read(t, w+"/jobs/"+first+"/job.json"), &made))
	dirs = append(dirs, "tasks/"+made.TaskID+"/", "http-requests/preview/")
	lost, later, steps, indexes := 0, 0, 0, 0
	for _, x := range a.m.Items {
		led := false
		for _, dir := range dirs {
			led = led || strings.HasPrefix(x.Path, "workspace/"+dir)
		}
		if !led || x.Decision != Include {
			continue
		}
		b := t04.Read(t, target+"/"+x.Path)
		other := strings.Contains(x.Path, "previews/2/") || strings.HasSuffix(x.Path, "/previews/index.json") || strings.HasSuffix(x.Path, "/preview-late.json")
		if strings.Contains(x.Path, "/steps/") {
			other = bytes.Contains(b, []byte(jobs.ID("preview-late")))
			steps++
		} else if strings.Contains(x.Path, "/http-requests/") {
			indexes++
		}
		if other {
			later++
		} else {
			lost++
		}
		t04.Must(t, os.Remove(target+"/"+x.Path))
		rep, e = Check(target, nil)
		t04.Must(t, e)
		level("lost "+x.Path, rep, true, other)
		t04.Write(t, target+"/"+x.Path, append(slices.Clone(b), ' '))
		rep, e = Check(target, nil)
		t04.Must(t, e)
		level("altered "+x.Path, rep, true, other)
		t04.Write(t, target+"/"+x.Path, b)
	}
	if lost < 15 || later < 4 || steps < 3 || indexes != 2 {
		t.Fatal("members", lost, later, steps, indexes)
	}
	base := target + "/runs/" + f.IDs["A"]
	t04.Must(t, os.Rename(base, base+"-gone"))
	rep, e = Check(target, nil)
	t04.Must(t, e)
	level("lost base run", rep, true, false)
	t04.Must(t, os.Rename(base+"-gone", base))
	for _, p := range []string{
		"selections/" + selectionOf(t, w, f.Proposal) + "/selection.json", "proposals/" + f.Proposal + "/proposal.json",
		"authorizations/" + f.Auth + "/authorization.json", "jobs/" + job + "/job.json", "jobs/" + job + "/receipt.json",
	} {
		p = target + "/workspace/" + p
		b := t04.Read(t, p)
		for _, broken := range [][]byte{nil, append(slices.Clone(b), ' ')} {
			if broken == nil {
				t04.Must(t, os.Remove(p))
			} else {
				t04.Write(t, p, broken)
			}
			rep, e = Check(target, nil)
			t04.Must(t, e)
			level(p, rep, true, false)
			if x := runCheck(t, rep, f.IDs["A"]); !x.Rerunnable {
				t.Fatalf("damage to %s reached an independent run %+v", p, x)
			}
		}
		t04.Write(t, p, b)
	}
}

// The default handoff leaves raw data out and stays readable.
func leanTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	q.Settings.IncludeRaw = false
	file, _ := emit(t, f.Runs, w, q, "lean")
	target := t.TempDir() + "/received"
	rep, e := Open(file, target)
	t04.Must(t, e)
	for _, x := range rep.Runs {
		if !x.Readable || x.Recheckable || x.Rerunnable || !slices.ContainsFunc(x.Issues, func(i Issue) bool { return i.Level == Recheckable && i.Reason == ExcludedRaw }) {
			t.Fatalf("%+v", x)
		}
	}
	// It can be previewed as it is and names what was left out.
	omitted := func(p *Plan) (out []Item) {
		for _, x := range p.Items {
			if x.Reason == ExcludedRaw {
				out = append(out, x)
			}
		}
		return out
	}
	runs, work := target+"/runs", target+"/workspace"
	source, e := Preview(f.Runs, w, q)
	t04.Must(t, e)
	before := tree(t, target)
	plan, e := Preview(runs, work, q)
	if e != nil {
		t.Fatalf("%#v", e)
	}
	if want := omitted(source); len(want) == 0 || !slices.Equal(want, omitted(plan)) {
		t.Fatal(want, omitted(plan))
	}
	_, e = Preview(runs, work, sharing(0))
	refused(t, e, ExcludedRaw, omitted(plan)[0].Path)
	_, e = Export(runs, work, ExportRequest{q, "again", plan.PreviewSHA256})
	refused(t, e, Invalid, "storage")
	d, e := branch.Open(runs, work)
	t04.Must(t, e)
	if _, e = d.PreviewRequest("preview-lean", f.Proposal); !errors.Is(e, jobs.ErrReceived) {
		t.Fatal(e)
	}
	d.Close()
	if !maps.Equal(before, tree(t, target)) {
		t.Fatal("preview wrote to a received copy")
	}
	index := t04.Read(t, work+"/events-index.json")
	t04.Write(t, work+"/events-index.json", append(bytes.Clone(index), ' '))
	_, e = Preview(runs, work, q)
	refused(t, e, Unavailable, journalIndex)
	t04.Write(t, work+"/events-index.json", index)
	dir := target + "/runs/" + f.IDs["A"]
	raw := map[string]string{}
	var script, input string
	v, e := baseline.OpenVerified(f.Runs + "/" + f.IDs["A"])
	t04.Must(t, e)
	for _, x := range v.Record.Files {
		switch x.Role {
		case "input":
			input = "evidence/files/" + x.Path
			raw[input] = x.SHA256
		case "script":
			script = "evidence/files/" + x.Path
		}
	}
	v.Close()
	open := func(dir string, raw map[string]string) ([]string, error) {
		v, absent, e := baseline.OpenPartial(dir, raw)
		if e == nil {
			v.Close()
		}
		return absent, e
	}
	absent, e := open(dir, raw)
	if e != nil || len(absent) != len(raw) {
		t.Fatal(absent, e)
	}
	if absent, e = open(f.Runs+"/"+f.IDs["A"], raw); e != nil || len(absent) != 0 {
		t.Fatal("complete run", absent, e)
	}
	with := func(p, digest string) map[string]string {
		m := maps.Clone(raw)
		m[p] = digest
		return m
	}
	for name, list := range map[string]map[string]string{
		"digest": with(input, strings.Repeat("0", 64)), "empty digest": with(input, ""), "unregistered": with("evidence/files/other.csv", raw[input]),
		"script": with(script, t04.SHA(t04.Read(t, dir+"/"+script))), "nothing": nil,
	} {
		if _, e := open(dir, list); e == nil {
			t.Fatal("accepted", name)
		}
	}
	t04.Write(t, dir+"/"+input, []byte("altered"))
	if _, e := open(dir, raw); e == nil {
		t.Fatal("accepted altered input")
	}
	rep, e = Check(target, nil)
	t04.Must(t, e)
	if runCheck(t, rep, f.IDs["A"]).Readable {
		t.Fatal("altered input is readable")
	}
	_, e = Preview(runs, work, q)
	refused(t, e, Invalid, "runs/"+f.IDs["A"])
	t04.Must(t, os.Remove(dir+"/"+input))
	b := t04.Read(t, dir+"/"+script)
	t04.Must(t, os.Remove(dir+"/"+script))
	if _, e := open(dir, raw); e == nil {
		t.Fatal("accepted missing script")
	}
	_, e = Preview(runs, work, q)
	refused(t, e, Invalid, "runs/"+f.IDs["A"])
	t04.Write(t, dir+"/"+script, b)
	if _, e := baseline.OpenVerified(dir); e == nil {
		t.Fatal("full verification accepted a partial copy")
	}
}

// A received copy never executes, whatever is left of it.
func receivedTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	d, e := branch.Open(f.Runs, w)
	t04.Must(t, e)
	auth, e := d.Authorize("tester", "未使用的授權", []branch.Item{{Proposal: f.Proposal, Version: 1}}, 1)
	t04.Must(t, e)
	d.Close()
	file, _ := emit(t, f.Runs, w, q, "received")
	attempts := func(t *testing.T, runs, work string) {
		t.Helper()
		before := tree(t, filepath.Dir(work))
		d, e := branch.Open(runs, work)
		t04.Must(t, e)
		defer d.Close()
		_, authorize := d.Authorize("tester", "接收端", []branch.Item{{Proposal: f.Proposal, Version: 1}}, 1)
		_, run := d.Run(branch.Request{Proposal: f.Proposal, Authorization: auth.ID, RequestID: "exec-received", RequestedBy: "tester"})
		_, preview := d.PreviewRequest("preview-received", f.Proposal)
		s, closeStore, e := branch.RecoveryStore(work, runs)
		t04.Must(t, e)
		defer closeStore()
		for name, e := range map[string]error{"authorize": authorize, "run": run, "preview": preview, "register": s.Locked(func() error { return s.Task(jobs.Task{ID: "received"}) }), "recover": s.Recover()} {
			// An unpacked workspace without any work has nothing to recover.
			if _, none := os.Stat(work + "/jobs"); name == "recover" && e == nil && none != nil {
				continue
			}
			if !errors.Is(e, jobs.ErrReceived) {
				t.Fatalf("%s: %v", name, e)
			}
		}
		if after := tree(t, filepath.Dir(work)); !maps.Equal(before, after) {
			t.Fatal("received copy changed")
		}
	}
	target := t.TempDir() + "/received"
	_, e = Open(file, target)
	t04.Must(t, e)
	runs, work := target+"/runs", target+"/workspace"
	attempts(t, runs, work)
	marks := []string{"workspace/relocation.json", "workspace/events-index.json", "bundle.json"}
	for _, kept := range marks {
		data := map[string][]byte{}
		for _, p := range marks {
			if p != kept {
				data[p] = t04.Read(t, target+"/"+p)
				t04.Must(t, os.Remove(target+"/"+p))
			}
		}
		attempts(t, runs, work)
		for p, b := range data {
			t04.Write(t, target+"/"+p, b)
		}
	}
	rep, e := Check(target, nil)
	t04.Must(t, e)
	if !runCheck(t, rep, f.Derived).Rerunnable {
		t.Fatal("complete handoff")
	}
	if rows, e := Changes(runs, work, q.Study, 0, 1000); e != nil || len(rows) == 0 {
		t.Fatal(rows, e)
	}
	// It can be previewed and shared without a trace. Only that is allowed.
	before := tree(t, target)
	plan, e := Preview(runs, work, q)
	if e != nil {
		t.Fatalf("%#v", e)
	}
	if !slices.ContainsFunc(plan.Items, func(x Item) bool { return x.Path == journal && x.Decision == Include }) {
		t.Fatal("no log listed")
	}
	if _, e = Preview(runs, work, sharing(0)); e != nil {
		t.Fatalf("%#v", e)
	}
	_, e = Export(runs, work, ExportRequest{q, "again", plan.PreviewSHA256})
	refused(t, e, Invalid, "storage")
	if !maps.Equal(before, tree(t, target)) {
		t.Fatal("preview wrote to a received copy")
	}
	sent := t04.Read(t, work+"/events.jsonl")
	t04.Write(t, work+"/events.jsonl", sent[:bytes.LastIndexByte(sent[:len(sent)-1], '\n')+1])
	_, e = Preview(runs, work, q)
	refused(t, e, Unavailable, journal)
	t04.Write(t, work+"/events.jsonl", sent)
	index := t04.Read(t, work+"/events-index.json")
	t04.Write(t, work+"/events-index.json", append(bytes.Clone(index), ' '))
	_, e = Preview(runs, work, q)
	refused(t, e, Unavailable, journalIndex)
	t04.Write(t, work+"/events-index.json", index)
	// Stop before every step. Only marked workspaces may exist.
	var steps []string
	count := func(s string) error { steps = append(steps, s); return nil }
	t04.Must(t, place(file, t.TempDir()+"/count", count))
	stop := errors.New("stop")
	seen := map[bool]int{}
	for i := range steps {
		if i > 8 && i < len(steps)-3 && i%7 != 0 {
			continue // the members in between repeat the same step
		}
		target := t.TempDir() + "/stopped"
		n := -1
		if e := place(file, target, func(string) error {
			if n++; n == i {
				return stop
			}
			return nil
		}); !errors.Is(e, stop) {
			t.Fatal(i, e)
		}
		_, e := os.Stat(target + "/workspace")
		seen[e == nil]++
		if e == nil {
			attempts(t, target+"/runs", target+"/workspace")
		}
	}
	if seen[true] == 0 || seen[false] == 0 {
		t.Fatal(seen)
	}
	dir := t.TempDir()
	const mark = "workspace/relocation.json"
	for _, gone := range []bool{true, false} {
		replaceMember(t, file, dir+"/broken.zip", mark, gone)
		_, e := Open(dir+"/broken.zip", dir+"/target")
		refused(t, e, Invalid, "relocation")
		if _, e := os.Lstat(dir + "/target"); !errors.Is(e, fs.ErrNotExist) {
			t.Fatal("target created")
		}
	}
	// The same calls work in an ordinary workspace.
	d, e = branch.Open(f.Runs, w)
	t04.Must(t, e)
	defer d.Close()
	_, e = d.PreviewRequest("preview-ordinary", f.Proposal)
	t04.Must(t, e)
}

func spellingTest(t *testing.T, f *study.Fixture, q Request) {
	roots := []string{""}
	if dir := os.Getenv("BUNDLE_CASE_DIR"); dir != "" {
		roots = append(roots, dir)
	}
	for _, root := range roots {
		w, e := os.MkdirTemp(root, "spelling-")
		t04.Must(t, e)
		defer os.RemoveAll(w)
		t04.Copy(t, w, f.Work)
		t04.Write(t, w+"/probe", nil)
		_, e = os.Stat(w + "/PROBE")
		t.Logf("volume ignores case: %v", e == nil)
		t04.Must(t, os.Remove(w+"/probe"))
		emit(t, f.Runs, w, q, "first")
		plan, e := Preview(f.Runs, w, q)
		t04.Must(t, e)
		before := tree(t, w)
		for _, id := range []string{"FIRST", "First", "x.SAVED", "x.SAVING", "a/b", ""} {
			if _, e := Export(f.Runs, w, ExportRequest{q, id, plan.PreviewSHA256}); e == nil {
				t.Fatal("accepted", id)
			}
			if !maps.Equal(before, tree(t, w)) {
				t.Fatal("wrote for", id)
			}
		}
		if !bytes.HasPrefix(t04.Read(t, w+"/bundles/first.zip"), []byte("PK")) {
			t.Fatal("first result lost")
		}
	}
}
