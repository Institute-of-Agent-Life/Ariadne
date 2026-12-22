package layout

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// archive makes a real run of the sample study yi under another id.
func archive(t *testing.T, runs, id string) *lineage.Run {
	t.Helper()
	src := t.TempDir()
	must(t, os.CopyFS(src, os.DirFS(samples+"baseline")))
	swap := func(name, old, new string) string {
		file := filepath.Join(src, name)
		raw, err := os.ReadFile(file)
		must(t, err)
		text := strings.ReplaceAll(string(raw), old, new)
		must(t, os.WriteFile(file, []byte(text), 0600))
		return fmt.Sprintf("%x", sha256.Sum256(raw)) + " " + fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	}
	sums := strings.Fields(swap("yi-a.lineage.json", `"id": "yi"`, `"id": "`+id+`"`))
	swap("yi-a.manifest.json", sums[0], sums[1])
	line, code, err := baseline.Run(filepath.Join(src, "yi-a.manifest.json"), runs)
	must(t, err)
	if code != 0 {
		t.Fatal(line)
	}
	run := lineage.Open(filepath.Join(runs, strings.Fields(line)[1]))
	if !run.Eligibility.OK() || run.Declaration.Study.ID != id {
		reason, _ := json.Marshal(run.Eligibility)
		t.Fatalf("%s: %s", id, reason)
	}
	return run
}

func jobEvent(seq int64, kind, id, exec string, waiting jobs.Wait) jobs.Event {
	raw, _ := json.Marshal(jobs.Job{Binding: jobs.Binding{TaskID: "task"}, Schema: jobSchema, ID: id, Exec: exec, Waiting: waiting})
	return jobs.Event{Seq: seq, TaskID: "task", JobID: id, Type: kind, Data: raw}
}

// R01.16
func TestOverview(t *testing.T) {
	t.Parallel()
	runs := t.TempDir()
	reader := sites{}
	var list []*lineage.Run
	var known []Study
	for _, id := range []string{"one", "two", "three"} {
		run := archive(t, runs, id)
		study := Study{id, true}
		b := bench(t, id)
		b.run = run.ID
		b.jobs = []jobs.Event{
			{Seq: 1, TaskID: "task", Type: "task"},
			jobEvent(2, "started", "job-old", "started", ""), jobEvent(3, "exited", "job-old", "exited", ""),
		}
		b.view("v", "a", Moment{})
		b.event("leave", "leave") // It has seen three job events.
		b.jobs = append(b.jobs,
			jobEvent(4, "started", "job-runs", "started", ""), jobEvent(5, "exited", "job-done", "exited", ""), jobEvent(6, "settled", "job-done", "exited", ""),
			jobEvent(7, "waiting", "job-asks", "registered", "budget_confirm"), jobEvent(8, "unverified", "job-lost", "unverified", ""),
			jobEvent(9, "started", "job-held", "started", ""), jobEvent(10, "paused", "job-held", "started", "paused"),
			jobEvent(11, "registered", "job-new", "registered", ""))
		list, known, reader[study] = append(list, run), append(known, study), b
	}
	before := []map[string]string{}
	for _, study := range known {
		before = append(before, disk(t, reader[study].store.Workspace))
	}
	all := Overview(list, known, reader)
	if len(all.Studies) != 3 || all.Unavailable != 0 {
		t.Fatalf("all readable: %+v", all)
	}
	p := all.Studies[1]
	if p.Study != known[1] || p.Label == "" || p.Place.Run != list[1].ID || p.Unread != 3 || p.Running != 1 || p.PendingDecisions != 2 {
		t.Fatalf("progress %+v", p)
	}

	// Change one archived result. The run then fails its verification.
	id := list[2].ID
	var table string
	for name := range disk(t, filepath.Join(runs, id)) {
		if strings.HasSuffix(name, "tables.csv") {
			table = filepath.Join(runs, id, name)
		}
	}
	raw, err := os.ReadFile(table)
	must(t, err)
	must(t, os.Chmod(table, 0600))
	must(t, os.WriteFile(table, append(raw, "x\n"...), 0600))
	list[2] = lineage.Open(filepath.Join(runs, id))
	if list[2].Eligibility.OK() {
		t.Fatal("the change went unnoticed")
	}
	for name, remembered := range map[string][]Study{"remembered": known, "never opened": nil} {
		some := Overview(list, remembered, reader)
		if !reflect.DeepEqual(some.Studies, all.Studies[:2]) || some.Unavailable != 1 {
			t.Fatalf("%s: %+v", name, some)
		}
		if out, _ := json.Marshal(some); strings.Contains(string(out), "three") || strings.Contains(string(out), id) {
			t.Fatalf("%s: the unreadable study is named: %s", name, out)
		}
	}

	// The session cannot be read, or it points at a run that is not there.
	reader[known[0]].fail = errors.New("unreadable")
	moved := bench(t, "two")
	moved.view("v", "a", Moment{})
	reader[known[1]] = moved
	if none := Overview(list, known, reader); len(none.Studies) != 0 || none.Unavailable != 3 {
		t.Fatalf("unreadable sessions: %+v", none)
	}
	for i, study := range known {
		if i != 1 {
			unchanged(t, reader[study].store.Workspace, before[i])
		}
	}
	one := []*lineage.Run{list[0]}
	overview := func(b *seat) Summary {
		t.Helper()
		before := disk(t, b.store.Workspace)
		out := Overview(one, nil, sites{known[0]: b})
		unchanged(t, b.store.Workspace, before)
		return out
	}
	// Only what is still open or still the last word on a job is news.
	const started, waits = "started", "budget_confirm"
	for name, x := range map[string]struct {
		unread, pending, running int
		log                      []jobs.Event // The researcher left after the first event.
	}{
		"given up":            {0, 0, 0, []jobs.Event{jobEvent(1, "registered", "j", "registered", ""), jobEvent(2, "waiting", "j", "registered", waits), jobEvent(3, "abandoned", "j", "abandoned", "")}},
		"confirmed":           {0, 0, 1, []jobs.Event{jobEvent(1, "registered", "j", "registered", ""), jobEvent(2, "waiting", "j", "registered", waits), jobEvent(3, "budget_confirmed", "j", "registered", ""), jobEvent(4, started, "j", started, "")}},
		"resolved":            {0, 0, 0, []jobs.Event{jobEvent(1, started, "j", started, ""), jobEvent(2, "unverified", "j", "unverified", ""), jobEvent(3, "resolved", "j", "exited", "")}},
		"still waiting":       {1, 1, 0, []jobs.Event{jobEvent(1, "registered", "j", "registered", ""), jobEvent(2, "waiting", "j", "registered", waits), jobEvent(3, "waiting", "j", "registered", waits)}},
		"waited before":       {0, 1, 0, []jobs.Event{jobEvent(1, "waiting", "j", "registered", waits)}},
		"waited, then ended":  {1, 0, 0, []jobs.Event{jobEvent(1, started, "j", started, ""), jobEvent(2, "waiting", "j", "registered", waits), jobEvent(3, "blocked", "j", "exited", "")}},
		"blocked, then runs":  {0, 0, 1, []jobs.Event{jobEvent(1, "registered", "j", "registered", ""), jobEvent(2, "blocked", "j", "exited", ""), jobEvent(3, started, "j", started, "")}},
		"reused":              {1, 0, 0, []jobs.Event{jobEvent(1, "registered", "j", "registered", ""), jobEvent(2, "reused", "j", "exited", "")}},
		"ended, then settled": {0, 0, 0, []jobs.Event{jobEvent(1, "exited", "j", "exited", ""), jobEvent(2, "settled", "j", "exited", "")}},
	} {
		b := bench(t, "one")
		b.run = list[0].ID
		b.jobs = x.log[:1]
		b.event("leave", "leave")
		b.jobs = x.log
		got := overview(b)
		if len(got.Studies) != 1 {
			t.Fatalf("%s: %+v", name, got)
		}
		if p := got.Studies[0]; p.Unread != x.unread || p.PendingDecisions != x.pending || p.Running != x.running {
			t.Errorf("%s: %+v", name, p)
		}
	}
	// Notes do no harm, whatever they carry. A job event that is not what the
	// job store writes hides the whole study.
	good := jobEvent(1, started, "j", started, "")
	for _, x := range []struct {
		name  string
		ok    bool
		event jobs.Event
	}{
		{"state", true, good},
		{"question asked", true, jobs.Event{TaskID: "task", JobID: "j", Type: "researcher_asked", Data: json.RawMessage(`{"job_id":"j","asked_by":"agent"}`)}},
		{"tool blocked", true, jobs.Event{TaskID: "task", JobID: "j", Type: "tool_blocked", Data: json.RawMessage(`{"job_id":"j"}`)}},
		{"log repaired", true, jobs.Event{Type: "log_repaired", Data: json.RawMessage(`null`)}},
		{"unknown note on a task", true, jobs.Event{TaskID: "task", Type: "later", Data: json.RawMessage(`{}`)}},
		{"unknown event of a job", false, jobs.Event{TaskID: "task", JobID: "j", Type: "later", Data: json.RawMessage(`{}`)}},
		{"unknown state", false, jobs.Event{TaskID: "task", JobID: "j", Type: "later", Data: good.Data}},
		{"note with a state", false, jobs.Event{TaskID: "task", JobID: "j", Type: "tool_blocked", Data: good.Data}},
		{"empty", false, jobs.Event{TaskID: "task", JobID: "j", Type: started, Data: json.RawMessage(`{}`)}},
		{"null", false, jobs.Event{TaskID: "task", JobID: "j", Type: started, Data: json.RawMessage(`null`)}},
		{"text", false, jobs.Event{TaskID: "task", JobID: "j", Type: started, Data: json.RawMessage(`"x"`)}},
		{"empty without a job", false, jobs.Event{TaskID: "task", Type: started, Data: json.RawMessage(`{}`)}},
		{"other schema", false, jobs.Event{TaskID: "task", JobID: "j", Type: started, Data: json.RawMessage(strings.Replace(string(good.Data), jobSchema, "ariadne.job/v2", 1))}},
		{"other job", false, jobs.Event{TaskID: "task", JobID: "k", Type: started, Data: good.Data}},
		{"no job", false, jobs.Event{TaskID: "task", Type: started, Data: good.Data}},
		{"other task", false, jobs.Event{TaskID: "k", JobID: "j", Type: started, Data: good.Data}},
		{"no task", false, jobs.Event{JobID: "j", Type: started, Data: json.RawMessage(strings.Replace(string(good.Data), `"task_id":"task"`, `"task_id":""`, 1))}},
		{"odd exec", false, jobEvent(1, started, "j", "odd", "")},
		{"no exec", false, jobEvent(1, started, "j", "", "")},
	} {
		b := bench(t, "one")
		b.run = list[0].ID
		b.view("v", "a", Moment{})
		x.event.Seq = 1
		b.jobs = []jobs.Event{x.event}
		got := overview(b)
		if x.ok != (len(got.Studies) == 1) || x.ok != (got.Unavailable == 0) {
			t.Errorf("%s: %+v", x.name, got)
		}
		if !x.ok && jsonOf(got) != `{"studies":[],"unavailable":1}` {
			t.Errorf("%s tells more than the number: %s", x.name, jsonOf(got))
		}
	}
	// The overview does not mend a session, whatever state it is in.
	broken := bench(t, "one")
	broken.run = list[0].ID
	broken.view("v", "a", Moment{})
	log := filepath.Join(broken.store.Workspace, "sessions/one/activity.jsonl")
	whole, err := os.ReadFile(log)
	must(t, err)
	must(t, os.WriteFile(log, append(whole, `{"seq":2,`...), 0600))
	must(t, os.WriteFile(filepath.Join(filepath.Dir(log), "pending.json"), []byte(`[{"path":"sessions/one/breakpoints/b/v1.json","event":{"seq":2}}]`), 0600))
	sealed(t, broken.store.Workspace, func() {
		if got := overview(broken); len(got.Studies) != 1 || got.Studies[0].Place.Run != list[0].ID {
			t.Fatalf("interrupted session: %+v", got)
		}
	})
	if got := overview(bench(t, "one")); len(got.Studies) != 1 || got.Studies[0].Place != nil {
		t.Fatalf("no session yet: %+v", got)
	}

	// The archive is whole but the run did not pass.
	failed := *list[0]
	failed.Eligibility.Run.OK = false
	if none := Overview([]*lineage.Run{&failed}, nil, sites{}); len(none.Studies) != 0 || none.Unavailable != 1 {
		t.Fatalf("failed run: %+v", none)
	}
	// A study nobody opened has no place yet, but it can be read.
	if fresh := Overview(list[:1], nil, sites{}); len(fresh.Studies) != 1 || fresh.Studies[0].Place != nil {
		t.Fatalf("not opened: %+v", fresh)
	}
	if empty, _ := json.Marshal(Overview(nil, nil, reader)); string(empty) != `{"studies":[],"unavailable":0}` {
		t.Fatalf("empty: %s", empty)
	}
}

// The lists of job events follow what the job store and its users write.
func TestJobEventTypes(t *testing.T) {
	t.Parallel()
	saved := regexp.MustCompile(`\.save\(j, "(\w+)"\)|\.continueWaiting\([^,]+, "\w+", "(\w+)"`)
	noted := regexp.MustCompile(`\.Emit\("(\w+)"|\badd\("(\w+)", "", ""|(?:tookOver, gaveBack, draftSaved|observed, cancelled) = (.+)`)
	exec := regexp.MustCompile(`\bExec(?:, j\.\w+)*(?: =|:) "(\w+)"`)
	found := map[string][]string{}
	files := 0
	for _, dir := range []string{"jobs", "agent", "yuki"} {
		must(t, filepath.WalkDir("../"+dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			files++
			raw, err := os.ReadFile(p)
			for kind, find := range map[string]*regexp.Regexp{"saved": saved, "noted": noted, "exec": exec} {
				for _, m := range find.FindAllStringSubmatch(string(raw), -1) {
					for _, name := range strings.Split(strings.Join(m[1:], ""), ", ") {
						found[kind] = append(found[kind], strings.Trim(name, `"`))
					}
				}
			}
			return err
		}))
	}
	for kind, list := range map[string][]string{"saved": snapshots, "noted": notes, "exec": execs} {
		names := slices.Compact(slices.Sorted(slices.Values(found[kind])))
		want := slices.Sorted(slices.Values(list))
		want = slices.DeleteFunc(want, func(s string) bool { return kind == "saved" && s == "committed" })
		if !slices.Equal(names, want) {
			t.Errorf("%s in %d files: %v, want %v", kind, files, names, want)
		}
	}
}
