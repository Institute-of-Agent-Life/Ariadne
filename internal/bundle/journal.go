package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

const (
	journal      = "workspace/events.jsonl"
	journalIndex = "workspace/events-index.json"
)

func job(f source) (jobs.Job, error) {
	var j jobs.Job
	if json.Unmarshal(f.data, &j) != nil || j.ID != f.id || jobs.ID(j.RequestID) != j.ID {
		return j, errors.New("invalid job")
	}
	return j, nil
}

func atLine(r Reason, p string, line int) error { return &Error{r, []string{p}, line} }

// closes lists the events that may bring a job to its end. A log in which some
// other event does so has lost or changed the real one.
var closes = map[string][]string{
	"exited":    {"exited", "reused", "blocked", "resolved"},
	"abandoned": {"abandoned"},
	"settled":   {"settled", "reused", "blocked", "abandoned"},
}

// leaves lists the state that the store writes with each of these events.
// An empty value is not fixed. atOnce marks events that end the execution and
// the costs together, so neither may have ended before.
var leaves = map[string]struct {
	exec, outcome, cost string
	atOnce              bool
}{
	"exited":    {"exited", "", "", false},
	"settled":   {"", "", "settled", false},
	"reused":    {"exited", "succeeded", "settled", true},
	"blocked":   {"exited", "blocked", "settled", true},
	"abandoned": {"abandoned", "abandoned", "settled", true},
}

// lifecycle reports whether an event of this type can lead from old to next.
func lifecycle(old, next jobs.Job, kind string) bool {
	ends := func(before, after string) bool {
		return before == after || closes[after] == nil || slices.Contains(closes[after], kind)
	}
	is := func(got, want string) bool { return want == "" || got == want }
	left := leaves[kind]
	return ends(old.Exec, next.Exec) && ends(old.CostState, next.CostState) && (kind != "resolved" || next.Resolution != nil) &&
		(!left.atOnce || old.Exec != next.Exec) && is(next.Exec, left.exec) && is(next.Outcome, left.outcome) && is(next.CostState, left.cost)
}

// history proves that the log is whole. Numbers alone do not show that its end
// is missing, so every job and task that is not part of another study must also
// match its last event. The numbers of a received log were checked before.
func (c *catalog) history() error {
	last := map[string]jobs.Job{}
	registered := map[string]bool{}
	tasks := map[string][]byte{}
	log := c.files[journal].data
	n := 0
	for line := range bytes.SplitAfterSeq(log, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		n++
		var ev jobs.Event
		if json.Unmarshal(line, &ev) != nil || ev.Seq != int64(n) && !c.imported || line[len(line)-1] != '\n' {
			return atLine(Unavailable, journal, n)
		}
		if ev.Type == "task" {
			tasks[ev.TaskID] = ev.Data
		}
		if ev.JobID != "" {
			var j jobs.Job
			if json.Unmarshal(ev.Data, &j) == nil && j.ID == ev.JobID {
				if !lifecycle(last[ev.JobID], j, ev.Type) {
					return atLine(Unavailable, journal, n)
				}
				last[ev.JobID] = j
			}
			registered[ev.JobID] = registered[ev.JobID] || ev.Type == "registered"
		}
	}
	mine := func(kind, id string) bool { return c.owner(node{refs: []ref{{kind, id}}}) != foreign }
	for p, f := range c.files {
		if f.class == Unknown {
			continue
		}
		switch p {
		case "workspace/jobs/" + f.id + "/job.json":
			j, e := job(f)
			if e != nil {
				return fail(Unclassified, p)
			}
			ev, ok := last[j.ID]
			if mine("job", j.ID) && (!ok || !registered[j.ID] || ev.Exec != j.Exec || ev.Outcome != j.Outcome || ev.CostState != j.CostState) {
				return fail(Unavailable, journal, p)
			}
			delete(last, j.ID)
		case "workspace/tasks/" + f.id + "/task.json":
			if mine("task", f.id) && !bytes.Equal(tasks[f.id], f.data) {
				return fail(Unavailable, journal, p)
			}
			delete(tasks, f.id)
		}
	}
	for id := range last {
		return fail(Unavailable, "workspace/jobs/"+id+"/job.json")
	}
	for id := range tasks {
		return fail(Unavailable, "workspace/tasks/"+id+"/task.json")
	}
	return nil
}

// sparse checks the log of an opened handoff against its index. Its numbers
// have gaps where events of other studies were.
func sparse(log, index []byte) (EventIndex, [][]byte, bool) {
	var idx EventIndex
	if json.Unmarshal(index, &idx) != nil {
		return nil, nil, false
	}
	lines := bytes.SplitAfter(log, []byte("\n"))
	if len(lines[len(lines)-1]) != 0 || len(lines)-1 != len(idx) {
		return nil, nil, false
	}
	lines = lines[:len(idx)]
	last := int64(0)
	for i, line := range lines {
		var ev jobs.Event
		if json.Unmarshal(line, &ev) != nil || ev.Seq != idx[i] || ev.Seq <= last {
			return nil, nil, false
		}
		last = ev.Seq
	}
	return idx, lines, true
}

// EventDigest retains sequence numbers even when intervening events belong
// to other studies. SHA256 includes the original journal newline.
type EventDigest struct {
	Seq    int64  `json:"seq"`
	SHA256 string `json:"sha256"`
}

// Changes lists the events of a study. A log that is missing, shortened or
// inconsistent gives Unavailable, never a shorter list.
func Changes(runs, work string, s Study, after, until int64) ([]EventDigest, error) {
	if after < 0 || until < after {
		return nil, fail(Invalid, "seq")
	}
	idx, lines, e := Journal(runs, work, s)
	if e != nil {
		return nil, e
	}
	out := []EventDigest{}
	for i, line := range lines {
		if idx[i] > after && idx[i] <= until {
			out = append(out, EventDigest{idx[i], estmodel.SHA(line)})
		}
	}
	return out, nil
}

// Journal returns the events of a study with their original numbers, after the
// same proof that Changes needs.
func Journal(runs, work string, s Study) (EventIndex, [][]byte, error) {
	r, e := os.OpenRoot(work)
	if e != nil {
		return nil, nil, fail(Invalid, "roots")
	}
	defer r.Close()
	var idx EventIndex
	var lines [][]byte
	if e = jobs.Received(r); errors.Is(e, jobs.ErrReceived) {
		_, idx, lines, e = received(work, s)
	} else if e == nil {
		idx, lines, e = original(r, runs, work, s)
	}
	return idx, lines, clean(e)
}

// received reads the log of an opened handoff. bundle.json fixes both files, so
// shortening them together is found as well.
func received(work string, s Study) (*Manifest, EventIndex, [][]byte, error) {
	r, e := os.OpenRoot(filepath.Dir(filepath.Clean(work)))
	if e != nil {
		return nil, nil, nil, e
	}
	defer r.Close()
	m, e := manifest(r)
	if e != nil || filepath.Base(filepath.Clean(work)) != "workspace" {
		return nil, nil, nil, fail(Unavailable, journal)
	}
	if m.Study != s {
		return nil, nil, nil, fail(Empty, "study")
	}
	fixed := map[string]string{}
	for _, it := range m.Items {
		if it.Decision == Include {
			fixed[it.Path] = it.SHA256
		}
	}
	var data [2][]byte
	for i, p := range []string{journal, journalIndex} {
		b, e := storage.Read(r, p)
		if e != nil || fixed[p] != estmodel.SHA(b) {
			return nil, nil, nil, fail(Unavailable, p)
		}
		data[i] = b
	}
	idx, lines, ok := sparse(data[0], data[1])
	if !ok {
		return nil, nil, nil, fail(Unavailable, journalIndex)
	}
	return m, idx, lines, nil
}

// original reads the log of a source workspace while no writer is between an event
// and its projection.
func original(r *os.Root, runs, work string, s Study) (EventIndex, [][]byte, error) {
	l, e := r.OpenFile("dispatch.lock", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e == nil {
		defer l.Close()
		for {
			if e = syscall.Flock(int(l.Fd()), syscall.LOCK_SH); e != syscall.EINTR {
				break
			}
		}
	}
	if e != nil && !errors.Is(e, fs.ErrNotExist) {
		return nil, nil, e
	}
	c, e := scan(runs, work, s, true)
	if e != nil {
		return nil, nil, e
	}
	if e = c.history(); e != nil {
		return nil, nil, e
	}
	b, idx, shared, e := c.lines(journal, c.files[journal])
	if e != nil {
		return nil, nil, e
	}
	if shared != nil {
		return nil, nil, shared
	}
	return idx, bytes.SplitAfter(b, []byte("\n"))[:len(idx)], nil
}
