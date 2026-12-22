package layout

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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
	raw, _ := json.Marshal(jobs.Job{Schema: jobSchema, ID: id, Exec: exec, Waiting: waiting})
	return jobs.Event{Seq: seq, JobID: id, Type: kind, Data: raw}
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
	// A state that names another job than its event proves nothing. An event
	// that is not a state is no harm.
	for _, id := range []string{"other", ""} {
		b := bench(t, "one")
		e := jobEvent(1, started, "j", started, "")
		e.JobID = id
		b.jobs = []jobs.Event{{Seq: 1, JobID: "j", Type: "researcher_asked", Data: json.RawMessage(`{"job_id":"x"}`)}}
		if got := overview(b); len(got.Studies) != 1 {
			t.Fatalf("a note about a job: %+v", got)
		}
		b.jobs = []jobs.Event{e}
		if got := overview(b); len(got.Studies) != 0 || got.Unavailable != 1 || strings.Contains(jsonOf(got), "one") {
			t.Fatalf("job event under %q: %+v", id, got)
		}
	}
	odd := bench(t, "one")
	odd.jobs = []jobs.Event{{Seq: 1, JobID: "j", Type: started, Data: json.RawMessage(`"x"`)}}
	if got := overview(odd); len(got.Studies) != 0 || got.Unavailable != 1 {
		t.Fatalf("unreadable job event: %+v", got)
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
