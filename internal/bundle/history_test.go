package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func historyTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	log := t04.Read(t, w+"/events.jsonl")
	lines := bytes.SplitAfter(log, []byte("\n"))
	lines = lines[:len(lines)-1]
	without := func(i int) []byte { return bytes.Join(slices.Delete(slices.Clone(lines), i, i+1), nil) }
	last := len(lines) - 1
	var final jobs.Event
	t04.Must(t, json.Unmarshal(lines[last], &final))
	own := "workspace/jobs/" + final.JobID + "/job.json"
	gap := func(name, path string) {
		t.Helper()
		_, e := Preview(f.Runs, w, q)
		if e == nil {
			t.Fatal("accepted ", name)
		}
		refused(t, e, Unavailable, path)
		rows, e := Changes(f.Runs, w, q.Study, 0, 1000)
		if refused(t, e, Unavailable, path); rows != nil {
			t.Fatal(name, rows)
		}
	}
	for name, tc := range map[string]struct {
		data []byte
		path string
	}{
		"middle":   {without(3), journal},
		"terminal": {bytes.Join(lines[:last], nil), own}, // the numbers alone still look complete
		"torn":     {log[:len(log)-1], journal},
		"empty":    {[]byte{}, journal},
	} {
		t04.Write(t, w+"/events.jsonl", tc.data)
		gap(name, tc.path)
	}
	// The job files still match, but no event of this kind ends a job.
	for i, line := range lines {
		var ev object
		t04.Must(t, json.Unmarshal(line, &ev))
		if kind := ev["type"]; kind == "exited" || kind == "settled" {
			ev["type"] = "started"
			mixed := slices.Clone(lines)
			mixed[i] = append(t04.JSON(t, ev), '\n')
			t04.Write(t, w+"/events.jsonl", bytes.Join(mixed, nil))
			gap("type", journal)
			// These also end a job, but never in this state.
			for _, other := range []string{"abandoned", "blocked", "reused", "resolved", "settled", "exited"} {
				if other == kind {
					continue
				}
				ev["type"] = other
				mixed[i] = append(t04.JSON(t, ev), '\n')
				t04.Write(t, w+"/events.jsonl", bytes.Join(mixed, nil))
				gap(fmt.Sprint(kind, " as ", other), journal)
			}
			if kind != "exited" {
				continue
			}
			// The numbers run on, but the job ends without its event.
			var left [][]byte
			for k, line := range slices.Delete(slices.Clone(lines), i, i+1) {
				var x jobs.Event
				t04.Must(t, json.Unmarshal(line, &x))
				x.Seq = int64(k + 1)
				left = append(left, append(t04.JSON(t, x), '\n'))
			}
			t04.Write(t, w+"/events.jsonl", bytes.Join(left, nil))
			gap("removed", journal)
		}
	}
	t04.Must(t, os.Remove(w+"/events.jsonl"))
	gap("absent", journal)
	t04.Write(t, w+"/events.jsonl", log)
	for _, p := range []string{"/jobs/" + final.JobID + "/job.json", "/tasks/" + final.TaskID + "/task.json"} {
		b := t04.Read(t, w+p)
		t04.Must(t, os.Remove(w+p))
		gap("lost "+p, "workspace"+p)
		t04.Write(t, w+p, b)
	}
	restore := edit(t, w+"/tasks/"+final.TaskID+"/task.json", func(v object) { v["goal"] = "另一個目標" })
	gap("changed task", "workspace/tasks/"+final.TaskID+"/task.json")
	restore()
	before, e := Changes(f.Runs, w, q.Study, 0, 1000)
	t04.Must(t, e)

	file, _ := emit(t, f.Runs, w, q, "history")
	target := t.TempDir() + "/received"
	_, e = Open(file, target)
	t04.Must(t, e)
	runs, work := target+"/runs", target+"/workspace"
	after, e := Changes(runs, work, q.Study, 0, 1000)
	if e != nil || !slices.Equal(before, after) || len(after) == 0 || len(after) == len(lines) {
		t.Fatal(len(before), len(after), e)
	}
	_, e = Changes(runs, work, Study{"t01", true}, 0, 1000)
	refused(t, e, Empty, "study")
	sent, index := t04.Read(t, work+"/events.jsonl"), t04.Read(t, work+"/events-index.json")
	var idx EventIndex
	t04.Must(t, json.Unmarshal(index, &idx))
	cut := bytes.SplitAfter(sent, []byte("\n"))
	shorter, fewer := bytes.Join(cut[:len(idx)-1], nil), t04.JSON(t, idx[:len(idx)-1])
	for name, tc := range map[string]struct {
		log, index []byte
		path       string
	}{
		"log": {shorter, index, journal}, "index": {sent, fewer, journalIndex}, "both": {shorter, fewer, journal},
		"no log": {nil, index, journal}, "no index": {sent, nil, journalIndex},
	} {
		for p, b := range map[string][]byte{"/events.jsonl": tc.log, "/events-index.json": tc.index} {
			t04.Must(t, os.Remove(work+p))
			if b != nil {
				t04.Write(t, work+p, b)
			}
		}
		rows, e := Changes(runs, work, q.Study, 0, 1000)
		if refused(t, e, Unavailable, tc.path); rows != nil {
			t.Fatal(name, rows)
		}
		rep, e := Check(target, nil)
		t04.Must(t, e)
		if !slices.ContainsFunc(rep.Gaps, func(g Gap) bool { return g.Path == tc.path }) {
			t.Fatal(name, "gap not reported", rep.Gaps)
		}
		t04.Write(t, work+"/events.jsonl", sent)
		t04.Write(t, work+"/events-index.json", index)
	}
	// Both files can be intact and still not belong together.
	b := t04.Read(t, target+"/bundle.json")
	var m Manifest
	t04.Must(t, json.Unmarshal(b, &m))
	t04.Write(t, work+"/events-index.json", fewer)
	for i := range m.Items {
		if m.Items[i].Path == journalIndex {
			m.Items[i].SHA256 = t04.SHA(fewer)
		}
	}
	m.PreviewSHA256 = digest(m.Index)
	t04.Write(t, target+"/bundle.json", t04.JSON(t, m))
	_, e = Changes(runs, work, q.Study, 0, 1000)
	refused(t, e, Unavailable, journalIndex)
	rep, e := Check(target, nil)
	t04.Must(t, e)
	if !slices.Contains(rep.Gaps, Gap{journalIndex, Tampered, t04.SHA(fewer)}) {
		t.Fatal(rep.Gaps)
	}
}

// A workspace in which nothing ever ran has no history to miss.
func idleTest(t *testing.T, f *study.Fixture, q Request) {
	w := t.TempDir()
	for _, b := range [][]byte{nil, {}} {
		if b != nil {
			t04.Write(t, w+"/events.jsonl", b)
		}
		plan, e := Preview(f.Runs, w, q)
		if e != nil {
			// The derived runs of the fixture have no proposal here, but nothing needs one.
			t.Fatal(e)
		}
		if !slices.ContainsFunc(plan.Items, func(x Item) bool { return x.Path == journal && x.Decision == Include }) {
			t.Fatal("no log listed")
		}
		rows, e := Changes(f.Runs, w, q.Study, 0, 1000)
		if e != nil || len(rows) != 0 {
			t.Fatal(rows, e)
		}
	}
}
