package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// edit changes one JSON file and returns a function that restores its bytes.
func edit(t *testing.T, file string, change func(object)) func() {
	t.Helper()
	old := t04.Read(t, file)
	var v object
	t04.Must(t, json.Unmarshal(old, &v))
	change(v)
	t04.Write(t, file, t04.JSON(t, v))
	return func() { t04.Write(t, file, old) }
}

func refused(t *testing.T, e error, r Reason, p string) *Error {
	t.Helper()
	var x *Error
	if !errors.As(e, &x) || x.Code != r || !slices.Contains(x.Paths, p) {
		t.Fatalf("want %s at %s, got %#v", r, p, e)
	}
	return x
}

func selectionOf(t *testing.T, work, proposal string) string {
	t.Helper()
	var p struct{ Selection struct{ ID string } }
	t04.Must(t, json.Unmarshal(t04.Read(t, work+"/proposals/"+proposal+"/proposal.json"), &p))
	return p.Selection.ID
}

// earlierTest hands over a workspace whose tasks are from before they said which
// kind of study they are for. The same files go along as otherwise.
func earlierTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	before, e := Preview(f.Runs, w, q)
	t04.Must(t, e)
	kind := regexp.MustCompile(`"synthetic":(true|false),`)
	tasks, e := filepath.Glob(w + "/tasks/*/task.json")
	t04.Must(t, e)
	for _, p := range tasks {
		b := t04.Read(t, p)
		if len(kind.FindAll(b, -1)) != 1 {
			t.Fatal(string(b))
		}
		t04.Write(t, p, kind.ReplaceAll(b, nil))
	}
	lines, n := bytes.SplitAfter(t04.Read(t, w+"/events.jsonl"), []byte("\n")), 0
	for i, b := range lines {
		if bytes.Contains(b, []byte(`"type":"task"`)) {
			lines[i] = kind.ReplaceAll(b, nil)
			n++
		}
	}
	if n == 0 || n != len(tasks) {
		t.Fatal(n, len(tasks))
	}
	t04.Write(t, w+"/events.jsonl", bytes.Join(lines, nil))
	_, a := emit(t, f.Runs, w, q, "earlier")
	paths := func(items []Item) (out []string) {
		for _, it := range items {
			out = append(out, fmt.Sprint(it.Path, it.Class, it.Decision, it.Reason))
		}
		return out
	}
	if !slices.Equal(paths(before.Items), paths(a.m.Items)) {
		t.Fatal(paths(before.Items), paths(a.m.Items))
	}
}

func ownershipTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	mine := "selections/" + selectionOf(t, w, f.Proposal) + "/selection.json"
	open := q
	open.Settings.ExcludeShared = true
	absent := func(t *testing.T, marks ...string) {
		t.Helper()
		_, a := emit(t, f.Runs, w, open, strings.ToLower(filepath.Base(t.Name())))
		for p, data := range a.members {
			for _, m := range marks {
				if strings.Contains(p, m) || bytes.Contains(data, []byte(m)) {
					t.Fatalf("%s in %s", m, p)
				}
			}
		}
	}
	items := func(change func(object)) func(object) {
		return func(v object) { change(v["items"].([]any)[1].(object)) }
	}
	for name, change := range map[string]func(object){
		"other run":       items(func(x object) { x["run"] = f.IDs["t01"] }),
		"twin run":        items(func(x object) { x["run"] = f.IDs["twin"] }),
		"other context":   func(v object) { v["context"].(object)["run"] = f.IDs["t01"] },
		"other synthetic": func(v object) { v["synthetic"] = false },
	} {
		t.Run("selection-"+strings.ReplaceAll(name, " ", "-"), func(t *testing.T) {
			restore := edit(t, w+"/"+mine, change)
			defer restore()
			_, e := Preview(f.Runs, w, q)
			refused(t, e, Shared, "workspace/"+mine)
			absent(t, f.IDs["t01"], f.IDs["twin"], selectionOf(t, w, f.Proposal)+`","items`)
			restore()
			_, e = Preview(f.Runs, w, q)
			t04.Must(t, e)
		})
	}
	t.Run("selection-unknown", func(t *testing.T) {
		defer edit(t, w+"/"+mine, items(func(x object) { x["run"] = "nowhere" }))()
		_, e := Preview(f.Runs, w, open)
		refused(t, e, Unclassified, "workspace/"+mine)
	})
	log := t04.Read(t, w+"/events.jsonl")
	lines := bytes.SplitAfter(log, []byte("\n"))
	var other jobs.Event
	at := -1
	for i, line := range lines[:len(lines)-1] {
		var ev jobs.Event
		t04.Must(t, json.Unmarshal(line, &ev))
		if ev.Type == "registered" && bytes.Contains(ev.Data, []byte(f.Other)) {
			other = ev
		}
		if ev.Type == "reserved" && at < 0 && bytes.Contains(ev.Data, []byte(f.Proposal)) {
			at = i
		}
	}
	for _, field := range []string{"task_id", "job_id", "proposal", "run"} {
		t.Run("event-"+field, func(t *testing.T) {
			defer t04.Write(t, w+"/events.jsonl", log)
			var ev, data object
			t04.Must(t, json.Unmarshal(lines[at], &ev))
			data = ev["data"].(object)
			data[field] = map[string]string{"task_id": other.TaskID, "job_id": other.JobID, "proposal": f.Other, "run": f.IDs["t01"]}[field]
			mixed := slices.Clone(lines)
			mixed[at] = append(t04.JSON(t, ev), '\n')
			t04.Write(t, w+"/events.jsonl", bytes.Join(mixed, nil))
			_, e := Preview(f.Runs, w, q)
			if x := refused(t, e, Shared, "workspace/events.jsonl"); x.Line != at+1 {
				t.Fatal("line", x.Line, at+1)
			}
			absent(t, other.TaskID, other.JobID, f.Other, f.IDs["t01"])
		})
	}
}

// Every field that names another record is followed, wherever it stands.
func edgesTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	job := "/jobs/" + jobs.ID("exec-"+f.Proposal) + "/job.json"
	var j jobs.Job
	t04.Must(t, json.Unmarshal(t04.Read(t, w+job), &j))
	other := jobs.ID("exec-" + f.Other)
	var foreign jobs.Job
	t04.Must(t, json.Unmarshal(t04.Read(t, w+"/jobs/"+other+"/job.json"), &foreign))
	var x struct{ Judgment struct{ ID string } }
	t04.Must(t, json.Unmarshal(t04.Read(t, w+"/proposals/"+f.Other+"/proposal.json"), &x))
	judged := x.Judgment.ID
	if judged == "" {
		// The fixture judges a selection without naming the judgment.
		for _, id := range names(t, w+"/judgments") {
			if bytes.Contains(t04.Read(t, w+"/judgments/"+id+"/v1.json"), []byte(selectionOf(t, w, f.Other))) {
				judged = id
			}
		}
	}
	proposal, task := "/proposals/"+f.Proposal+"/proposal.json", "/tasks/"+j.TaskID+"/task.json"
	try := func(file, field string, value any, want Reason, change func(object)) {
		t.Helper()
		defer edit(t, w+file, change)()
		_, e := Preview(f.Runs, w, q)
		var bad *Error
		if !errors.As(e, &bad) || bad.Code != want || !slices.Contains(bad.Paths, "workspace"+file) {
			t.Fatalf("%s=%v: want %s, got %#v", field, value, want, e)
		}
	}
	for _, tc := range []struct {
		file, field string
		value       any
	}{
		{proposal, "parents", []string{f.Other}}, {proposal, "judgment", object{"id": judged}},
		{job, "continues", other}, {job, "reuse_from", other}, {job, "origin_step", other}, {job, "parent", other},
	} {
		try(tc.file, tc.field, tc.value, Shared, func(v object) { v[tc.field] = tc.value })
	}
	for _, field := range []string{"continues", "reuse_from", "parent"} {
		try(job, field, "lost", Unclassified, func(v object) { v[field] = "job-lost" })
	}
	// The log repeats a task word for word, so both have to change.
	orig := t04.Read(t, w+"/events.jsonl")
	kept := t04.Read(t, w+task)
	next := t04.JSON(t, func() (v object) {
		t04.Must(t, json.Unmarshal(kept, &v))
		v["continues_from"] = foreign.TaskID
		return v
	}())
	t04.Write(t, w+task, next)
	t04.Write(t, w+"/events.jsonl", bytes.Replace(orig, bytes.TrimSpace(kept), next, 1))
	_, e := Preview(f.Runs, w, q)
	refused(t, e, Shared, "workspace"+task)
	t04.Write(t, w+task, kept)
	t04.Write(t, w+"/events.jsonl", orig)
	const table = "/comparisons/sequence.json"
	for _, field := range []string{"original_old", "common_old", "common_new", "original_new", "joint_sample", "joint_spec", "a", "b", "base", "against", "grid"} {
		var value any = f.IDs["t01"]
		if field == "against" || field == "grid" {
			value = []string{f.IDs["t01"]}
		}
		try(table, field, value, Shared, func(v object) {
			request, _ := v["request"].(object)
			if request == nil {
				request = object{}
				v["request"] = request
			}
			request[field] = value
		})
	}
	c := newCatalog(q.Study)
	whole := t04.Read(t, w+table)
	for text, bad := range map[string]bool{string(whole): false, string(whole) + "{}": true} {
		if n := c.own("workspace"+table, classify("workspace"+table, []byte(text))); (n.owner&unknown != 0) != bad {
			t.Fatal("second value", bad, n.owner)
		}
	}
}

// The request of a real comparison names its runs and pins a sweep.
func contrastTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	base := f.IDs["A"]
	const scan = "sweep-one"
	t04.Write(t, w+"/sweeps/"+scan+"/sweep.json", t04.JSON(t, branch.Sweep{Schema: "ariadne.sweep/v1", ID: scan, Base: branch.Base{Run: base}}))
	table, e := contrast.Generate(f.Runs, w, contrast.Request{Base: base, Against: []string{f.Derived}, Ref: base})
	t04.Must(t, e)
	file := w + "/comparisons/contrast.json"
	const pin = scan + ":1"
	for name, tc := range map[string]struct {
		ref, sweep string
		want       Reason
	}{
		"whole": {base, pin, ""}, "other ref": {f.IDs["t01"], pin, Shared}, "lost ref": {"lost", pin, Unclassified}, "lost sweep": {base, "sweep-lost:1", Unclassified},
	} {
		table.Request.Ref, table.Request.Sweep = tc.ref, tc.sweep
		t04.Write(t, file, t04.JSON(t, table))
		if _, e = Preview(f.Runs, w, q); tc.want != "" {
			refused(t, e, tc.want, "workspace/comparisons/contrast.json")
		} else if e != nil {
			t.Fatalf("%s %#v", name, e)
		} else {
			emit(t, f.Runs, w, q, "contrast")
		}
	}
}

func names(t *testing.T, dir string) (out []string) {
	t.Helper()
	entries, e := os.ReadDir(dir)
	t04.Must(t, e)
	for _, x := range entries {
		if x.IsDir() {
			out = append(out, x.Name())
		}
	}
	return out
}

// A step of a model turn has a name of its own and is no lost job.
func stepsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	// The turn is only recorded. Whether a policy allows it is not the question.
	root, e := os.OpenRoot(w)
	t04.Must(t, e)
	s := &jobs.Store{Root: root}
	task := jobs.Task{ID: "talk", Study: "t04", Synthetic: jobs.Synthetic, Branch: "base", Selection: selectionOf(t, w, f.Proposal), Goal: "核對", Channel: "local", By: "tester"}
	t04.Must(t, s.Locked(func() error { return s.Task(task) }))
	turn := jobs.Binding{Kind: "model_turn", TaskID: task.ID, RequestID: "turn-one", StepKey: "think", OriginStep: "think", Executor: "fake", ContextID: "ctx", ContextSHA256: t04.SHA(nil)}
	j, e := s.ExecuteExternal(turn, func(j *jobs.Job) error {
		if e := s.Accept(j.ID, j.RequestID); e != nil {
			return e
		}
		return s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"})
	})
	t04.Must(t, e)
	t04.Must(t, root.Close())
	_, a := emit(t, f.Runs, w, q, "steps")
	if a.members["workspace/jobs/"+j.ID+"/job.json"] == nil {
		t.Fatal("turn not exported")
	}
	rows, e := Changes(f.Runs, w, q.Study, 0, 1000)
	t04.Must(t, e)
	last := bytes.TrimSuffix(t04.Read(t, w+"/events.jsonl"), []byte("\n"))
	last = last[bytes.LastIndexByte(last, '\n')+1:]
	if !bytes.Contains(last, []byte(j.ID)) || rows[len(rows)-1].SHA256 != t04.SHA(append(bytes.Clone(last), '\n')) {
		t.Fatal("turn is not among the changes", string(last))
	}
}

// The researcher's drafts and notes at a handback stay here, though the log
// holds a copy of them.
func wordsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	root, e := os.OpenRoot(w)
	t04.Must(t, e)
	s := &jobs.Store{Root: root}
	task := jobs.Task{ID: "talk", Study: "t04", Synthetic: jobs.Synthetic, Branch: "base", Selection: selectionOf(t, w, f.Proposal), Goal: "核對", Channel: "local", By: "tester"}
	t04.Must(t, s.Locked(func() error { return s.Task(task) }))
	const draft, note = "只在草稿裡的句子", "只在交還說明裡的句子"
	held, e := s.TakeOver("take", task.ID, "tester", "researcher")
	t04.Must(t, e)
	// A draft may look like any record, also one of another study.
	content := map[string]json.RawMessage{"rule": t04.JSON(t, draft), "study": t04.JSON(t, object{"id": "none", "synthetic": true, "kind": "run"})}
	_, e = s.SaveDraft(jobs.Draft{ID: "draft", RequestID: "one", TaskID: task.ID, By: "tester", Content: content})
	t04.Must(t, e)
	_, e = s.HandBack(task.ID, jobs.Handback{TakeoverID: held.ID, RequestID: "back", By: "tester", Exceptions: []string{note}})
	t04.Must(t, e)
	// The next channel gets a copy of the note as an input. What the researcher
	// typed for a task goes along as before.
	const typed = "研究者直接輸入的句子"
	kept, e := egress.RecordInput(s, task.ID, "tester", typed)
	t04.Must(t, e)
	_, e = egress.RecordDecision(s, task.ID, "tester", "保留的例外："+note, held.ID)
	t04.Must(t, e)
	t04.Must(t, root.Close())
	log := t04.Read(t, w+"/events.jsonl")
	_, a := emit(t, f.Runs, w, q, "words")
	for _, text := range []string{draft, note} {
		if !bytes.Contains(log, []byte(text)) {
			t.Fatal("the log does not hold", text)
		}
		for p, data := range a.members {
			if bytes.Contains(data, []byte(text)) {
				t.Error(text, "left in", p)
			}
		}
	}
	if !bytes.Contains(a.members["workspace/events.jsonl"], []byte(`"taken_over"`)) {
		t.Fatal("the takeover itself is missing")
	}
	if !bytes.Contains(a.members["workspace/tasks/talk/inputs/"+kept+".json"], []byte(typed)) {
		t.Fatal("an ordinary input is missing")
	}
	for _, name := range []string{"takeovers", "drafts", "tasks/talk/inputs"} {
		if !slices.ContainsFunc(a.m.Items, func(it Item) bool {
			return strings.HasPrefix(it.Path, "workspace/"+name+"/") && it.Decision == Withhold
		}) {
			t.Error("not listed as withheld", name)
		}
	}
}

// typedTest shares a study after the researcher has worked on a task. What they typed
// is not in the share's log of events, and still nothing may repeat it.
func typedTest(t *testing.T, f *study.Fixture, q Request) {
	const goal, draft, note, typed, mixed, theirs = "只在目標裡的句子", "只在草稿裡的句子", "只在交還說明裡的句子", "只在輸入裡的句子", "只在共用事件裡的句子", "只在另一項研究裡的句子"
	w := copyWork(t, f)
	root, e := os.OpenRoot(w)
	t04.Must(t, e)
	defer root.Close()
	s := &jobs.Store{Root: root}
	task := jobs.Task{ID: "talk", Study: "t04", Synthetic: jobs.Synthetic, Branch: "base", Selection: selectionOf(t, w, f.Proposal), Goal: goal, Channel: "local", By: "tester"}
	t04.Must(t, s.Locked(func() error { return s.Task(task) }))
	held, e := s.TakeOver("take", task.ID, "tester", "researcher")
	t04.Must(t, e)
	_, e = s.SaveDraft(jobs.Draft{ID: "draft", RequestID: "one", TaskID: task.ID, By: "tester", Content: map[string]json.RawMessage{"rule": t04.JSON(t, draft)}})
	t04.Must(t, e)
	_, e = s.HandBack(task.ID, jobs.Handback{TakeoverID: held.ID, RequestID: "back", By: "tester", Open: []string{note}})
	t04.Must(t, e)
	_, e = egress.RecordInput(s, task.ID, "tester", typed)
	t04.Must(t, e)
	other := jobs.Task{ID: "other", Study: "t04", Synthetic: jobs.Real, Branch: "base", Selection: selectionOf(t, w, f.Twin), Goal: "別的目標", Channel: "local", By: "tester"}
	t04.Must(t, s.Locked(func() error { return s.Task(other) }))
	_, e = s.SaveDraft(jobs.Draft{ID: "other", RequestID: "two", TaskID: other.ID, By: "tester", Content: map[string]json.RawMessage{"rule": t04.JSON(t, theirs)}})
	t04.Must(t, e)
	// One event is about another study as well.
	lines := bytes.SplitAfter(t04.Read(t, w+"/events.jsonl"), []byte("\n"))
	at := slices.IndexFunc(lines, func(line []byte) bool {
		return bytes.Contains(line, []byte(`"reserved"`)) && bytes.Contains(line, []byte(f.Proposal))
	})
	var ev object
	t04.Must(t, json.Unmarshal(lines[at], &ev))
	ev["data"].(object)["run"], ev["data"].(object)["note"] = f.IDs["t01"], mixed
	lines[at] = append(t04.JSON(t, ev), '\n')
	t04.Write(t, w+"/events.jsonl", bytes.Join(lines, nil))
	share := sharing(0)
	share.Study, share.Settings.ExcludeShared = q.Study, true
	ask := func(at, free string) {
		t.Helper()
		for _, text := range []string{goal, draft, note, typed, mixed} {
			share.Question = "關於" + text
			_, e := Preview(f.Runs, w, share)
			refused(t, e, Restricted, "question")
			_, e = Export(f.Runs, w, ExportRequest{share, at + "-" + t04.SHA([]byte(text))[:8], strings.Repeat("0", 64)})
			refused(t, e, Restricted, "question")
		}
		share.Question = free
		emit(t, f.Runs, w, share, at)
	}
	ask("whole", "合法 0 1")
	// The log of events tells the words of what is gone, and whose they are.
	for _, name := range []string{"/drafts", "/takeovers"} {
		t04.Must(t, os.RemoveAll(w+name))
	}
	ask("log", "關於"+theirs)
}

// archiveRun adds a real run from a changed copy of a manifest.
func archiveRun(t *testing.T, f *t04.Suite, src, status string, change func(*baseline.Manifest)) string {
	t.Helper()
	return archiveRunIn(t, f, src, status, change, func(string) {})
}

func archiveRunIn(t *testing.T, f *t04.Suite, src, status string, change func(*baseline.Manifest), files func(string)) string {
	t.Helper()
	var m baseline.Manifest
	t04.Must(t, json.Unmarshal(t04.Read(t, src), &m))
	dir := t.TempDir()
	t04.Copy(t, dir, filepath.Dir(src))
	files(dir)
	if change != nil {
		change(&m)
	}
	manifest := dir + "/case.manifest.json"
	t04.Write(t, manifest, t04.JSON(t, m))
	if status != "refused" {
		var e error
		m.Confirmation.Digest, e = baseline.Digest(manifest)
		t04.Must(t, e)
		t04.Write(t, manifest, t04.JSON(t, m))
	}
	before := runIDs(t, f.Runs)
	out, _ := exec.Command(f.Bin, "baseline", "run", "-manifest", manifest, "-runs", f.Runs).CombinedOutput()
	for _, id := range runIDs(t, f.Runs) {
		if !slices.Contains(before, id) {
			var r baseline.Record
			t04.Must(t, json.Unmarshal(t04.Read(t, f.Runs+"/"+id+"/run.json"), &r))
			if r.Status != status {
				t.Fatalf("%s: %s", r.Status, out)
			}
			return id
		}
	}
	t.Fatalf("no run: %s", out)
	return ""
}

func runIDs(t *testing.T, runs string) []string {
	t.Helper()
	entries, e := os.ReadDir(runs)
	t04.Must(t, e)
	var out []string
	for _, x := range entries {
		if x.IsDir() {
			out = append(out, x.Name())
		}
	}
	return out
}

func runsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	g := *f.Suite
	g.Runs, g.IDs = t.TempDir(), map[string]string{}
	t04.Copy(t, g.Runs, f.Runs)
	plain := archiveRun(t, &g, "../../examples/p01-synthetic/correct/manifest.json", "succeeded", func(*baseline.Manifest) {})
	// Nothing is archived when the manifest itself is unusable.
	stopped := archiveRun(t, &g, t04.Root+"A.manifest.json", "refused", func(m *baseline.Manifest) { m.Files[0].SHA256 = "none" })
	// After a changed file, the archive holds a declaration.
	drift := func(m *baseline.Manifest) {
		for i := range m.Files {
			m.Files[i].SHA256 = strings.Repeat("0", 64)
		}
	}
	changed := archiveRunIn(t, &g, t04.Root+"A.manifest.json", "refused", nil, func(dir string) {
		p := dir + "/data/notices.csv"
		t04.Write(t, p, append(t04.Read(t, p), '\n'))
	})
	outside := archiveRun(t, &g, "../../examples/p02-three-maps/t01/base.manifest.json", "refused", drift)
	plan, e := Preview(g.Runs, w, q)
	if e != nil {
		t.Fatalf("%#v %s %s", e, plain, stopped)
	}
	for _, id := range []string{plain, stopped} {
		if !slices.ContainsFunc(plan.Items, func(x Item) bool {
			return x.Path == "runs/"+id+"/run.json" && x.Decision == Withhold && x.Reason == Undeclared
		}) {
			t.Fatal("not listed", id)
		}
	}
	raw := "runs/" + changed + "/evidence/files/data/notices.csv"
	if slices.ContainsFunc(plan.Items, func(x Item) bool { return strings.Contains(x.Path, outside) }) {
		t.Fatal("refused run of another study")
	}
	file, a := emit(t, g.Runs, w, q, "undeclared")
	if a.members["runs/"+changed+"/run.json"] == nil || a.members[raw] == nil {
		t.Fatal("refused run of this study")
	}
	lean := q
	lean.Settings.IncludeRaw = false
	if _, a := emit(t, g.Runs, w, lean, "lean"); a.members["runs/"+changed+"/run.json"] == nil || a.members[raw] != nil {
		t.Fatal("changed input of a refused run")
	}
	for p, data := range a.members {
		if strings.Contains(p, plain) || strings.Contains(p, stopped) || bytes.Contains(data, []byte(plain)) || bytes.Contains(data, []byte(stopped)) {
			t.Fatal("undeclared run in", p)
		}
	}
	rows, e := Changes(g.Runs, w, q.Study, 0, 1000)
	if e != nil || len(rows) == 0 {
		t.Fatal(rows, e)
	}
	rep, e := Open(file, t.TempDir()+"/received")
	t04.Must(t, e)
	if x := runCheck(t, rep, changed); len(rep.Runs) != 5 || x.Recheckable || !runCheck(t, rep, f.Derived).Rerunnable {
		t.Fatalf("%+v", rep.Runs)
	}
	// A record of this study may not rest on a run without a study.
	mine := "/selections/" + selectionOf(t, w, f.Proposal) + "/selection.json"
	restore := edit(t, w+mine, func(v object) { v["items"].([]any)[0].(object)["run"] = plain })
	_, e = Preview(g.Runs, w, q)
	refused(t, e, Unclassified, "workspace"+mine)
	restore()
	id := f.IDs["t01"] // damage hides the study, so even another one stops here
	dir := g.Runs + "/" + id
	declared := dir + "/evidence/files/base.lineage.json"
	for name, change := range map[string]func() func(){
		"study": func() func() {
			return edit(t, declared, func(v object) { v["study"].(object)["id"] = "t04" })
		},
		"unlisted": func() func() {
			return edit(t, dir+"/manifest.json", func(v object) {
				v["files"] = slices.DeleteFunc(v["files"].([]any), func(x any) bool { return x.(object)["path"] == "base.lineage.json" })
			})
		},
		"digest": func() func() {
			// Every digest around the manifest agrees. Only the list is wrong.
			manifest := edit(t, dir+"/manifest.json", func(v object) {
				for _, x := range v["files"].([]any) {
					if x := x.(object); x["path"] == "base.lineage.json" {
						x["sha256"] = strings.Repeat("0", 64)
					}
				}
			})
			old := t04.SHA(t04.Read(t, dir+"/run.json"))
			record := edit(t, dir+"/run.json", func(v object) { v["manifest_sha256"] = t04.SHA(t04.Read(t, dir+"/manifest.json")) })
			log := t04.Read(t, g.Runs+"/RECEIPTS.jsonl")
			t04.Write(t, g.Runs+"/RECEIPTS.jsonl", bytes.ReplaceAll(log, []byte(old), []byte(t04.SHA(t04.Read(t, dir+"/run.json")))))
			return func() { manifest(); record(); t04.Write(t, g.Runs+"/RECEIPTS.jsonl", log) }
		},
		"missing": func() func() {
			b := t04.Read(t, declared)
			t04.Must(t, os.Remove(declared))
			return func() { t04.Write(t, declared, b) }
		},
		"receipt": func() func() {
			return edit(t, dir+"/run.json", func(v object) { v["ended_at"] = "2020-01-01T00:00:00Z" })
		},
		"record": func() func() {
			b := t04.Read(t, dir+"/run.json")
			t04.Must(t, os.Remove(dir+"/run.json"))
			return func() { t04.Write(t, dir+"/run.json", b) }
		},
	} {
		restore := change()
		_, e = Preview(g.Runs, w, q)
		refused(t, e, Invalid, "runs/"+id)
		_, e = Export(g.Runs, w, ExportRequest{q, "damaged-" + name, strings.Repeat("0", 64)})
		refused(t, e, Invalid, "runs/"+id)
		_, e = Changes(g.Runs, w, q.Study, 0, 1000)
		refused(t, e, Invalid, "runs/"+id)
		restore()
	}
	// Only a run that was refused for this file may hold it under another digest.
	record := g.Runs + "/" + outside + "/run.json"
	kept, ledger := t04.Read(t, record), t04.Read(t, g.Runs+"/RECEIPTS.jsonl")
	for name, change := range map[string]func(object){
		"kind":   func(v object) { v["refusal"].(object)["kind"] = "other" },
		"paths":  func(v object) { v["refusal"].(object)["paths"] = []string{"base.py"} },
		"status": func(v object) { v["status"] = "succeeded" },
	} {
		restore := edit(t, record, change)
		t04.Write(t, g.Runs+"/RECEIPTS.jsonl", bytes.ReplaceAll(ledger, []byte(t04.SHA(kept)), []byte(t04.SHA(t04.Read(t, record)))))
		_, e = Preview(g.Runs, w, q)
		refused(t, e, Invalid, "runs/"+outside)
		_, e = Export(g.Runs, w, ExportRequest{q, "refusal-" + name, strings.Repeat("0", 64)})
		refused(t, e, Invalid, "runs/"+outside)
		_, e = Changes(g.Runs, w, q.Study, 0, 1000)
		refused(t, e, Invalid, "runs/"+outside)
		restore()
		t04.Write(t, g.Runs+"/RECEIPTS.jsonl", ledger)
	}
	_, e = Preview(g.Runs, w, q)
	t04.Must(t, e)
	// The manifest is archived before anything can be refused.
	manifest := t04.Read(t, g.Runs+"/"+stopped+"/manifest.json")
	t04.Must(t, os.Remove(g.Runs+"/"+stopped+"/manifest.json"))
	_, e = Preview(g.Runs, w, q)
	refused(t, e, Invalid, "runs/"+stopped)
	t04.Write(t, g.Runs+"/"+stopped+"/manifest.json", manifest)
	// A receipt outlives its run.
	t04.Must(t, os.Rename(g.Runs+"/"+plain, g.Runs+"/.tmp-"+plain))
	_, e = Preview(g.Runs, w, q)
	refused(t, e, Unclassified, "runs/"+plain)
	_, e = Changes(g.Runs, w, q.Study, 0, 1000)
	refused(t, e, Unclassified, "runs/"+plain)
	t04.Must(t, os.Rename(g.Runs+"/.tmp-"+plain, g.Runs+"/"+plain))
	receipts := t04.Read(t, g.Runs+"/RECEIPTS.jsonl")
	t04.Write(t, g.Runs+"/RECEIPTS.jsonl", append(slices.Clone(receipts), []byte(`{"type":"run","run_id":"nowhere","run_json_sha256":""}`+"\n")...))
	_, e = Preview(g.Runs, w, q)
	refused(t, e, Unclassified, "runs/RECEIPTS.jsonl")
	t04.Write(t, g.Runs+"/RECEIPTS.jsonl", receipts)
	// Another study only has to be identified. Ours has to be complete.
	t04.Must(t, os.Remove(dir+"/evidence/files/data/comments.csv"))
	_, e = Preview(g.Runs, w, q)
	t04.Must(t, e)
	t04.Must(t, os.Remove(g.Runs+"/"+f.Derived+"/evidence/files/data/notices.csv"))
	_, e = Preview(g.Runs, w, q)
	refused(t, e, Invalid, "runs/"+f.Derived)
}
