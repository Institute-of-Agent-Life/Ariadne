package jobs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Uses tells by which versions work went. So they are known also when the versions
// and the lists of them are lost.
type Uses struct {
	// Policies has the versions by directory of the study, in order. Work that does not
	// say the kind of its study counts under the id alone, and work that does not
	// even say the study under "".
	Policies map[string][]int
	Limits   int // the last version
	// Unread is work that does not say its version of the policy any more. Unpriced
	// does not say that of the limits.
	Unread, Unpriced []string
}

// tally is what this process knows of them. Each registration is in the log, also
// that of another process. So only the first look goes through all work, and later
// ones read what the log has gained.
type tally struct {
	sync.Mutex
	at     Cursor
	tasks  map[string]Task // the study of each
	used   map[use]bool
	limits int
	told   map[string]bool  // work that said its version
	unread map[string]bool  // and that did not
	doubt  map[string]bool  // work whose commitment did not
	open   map[string]trace // and that has none so far. The log does not tell when it gets one.
}

// trace is what the log or a record says of a job.
type trace struct {
	Binding
	passed, ended bool
}

// use is a version by the task of the work, or by the study if the work says it.
type use struct {
	task, study string
	version     int
}

var tallies sync.Map // by workspace

func (s *Store) Uses() (Uses, error) {
	name, e := filepath.Abs(s.Root.Name())
	if e != nil {
		return Uses{}, e
	}
	x, _ := tallies.LoadOrStore(name, &tally{})
	t := x.(*tally)
	t.Lock()
	defer t.Unlock()
	size := int64(0)
	if log, e := s.Root.Stat("events.jsonl"); e == nil {
		size = log.Size()
	} else if !errors.Is(e, os.ErrNotExist) {
		return Uses{}, e
	}
	for whole := t.told == nil || size < t.at.Offset; ; whole = true {
		if whole {
			t.at, t.limits, t.tasks, t.used = Cursor{}, 0, map[string]Task{}, map[use]bool{}
			t.told, t.unread, t.doubt, t.open = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]trace{}
		}
		if e = t.read(s); e != nil && !errors.Is(e, ErrUnverified) {
			return Uses{}, e
		}
		if whole { // the directories tell what the log does not
			e = t.search(s)
		}
		if whole && e != nil {
			t.told = nil
			return Uses{}, e
		} else if e == nil {
			return t.uses(s), nil
		}
	}
}

// uses looks again at what could not be read before, as somebody may have mended it.
func (t *tally) uses(s *Store) Uses {
	for _, id := range slices.Collect(maps.Keys(t.doubt)) {
		t.commitment(s, id)
	}
	for id, w := range maps.Clone(t.open) {
		t.add(s, id, w)
	}
	t.look(s, slices.Collect(maps.Keys(t.unread)))
	out := Uses{Policies: map[string][]int{}, Limits: t.limits, Unread: slices.Sorted(maps.Keys(t.unread)), Unpriced: slices.Sorted(maps.Keys(t.doubt))}
	for u := range t.used {
		if u.study == "" {
			u.study = t.task(s, u.task).dir()
		}
		out.Policies[u.study] = append(out.Policies[u.study], u.version)
	}
	for study, versions := range out.Policies {
		slices.Sort(versions)
		out.Policies[study] = slices.Compact(versions)
	}
	return out
}

// task keeps a task once it says the kind of its study, or what it is based on does.
func (t *tally) task(s *Store, id string) Task {
	of, known := t.tasks[id]
	if !known && (s.load("tasks/"+id+"/task.json", &of) != nil || of.ID != id) {
		return Task{}
	}
	if of.Study != "" && of.Synthetic == Unsaid {
		of = s.identify(of)
	}
	t.tasks[id] = Task{ID: id, Study: of.Study, Synthetic: of.Synthetic}
	return of
}

// read goes on in the log.
func (t *tally) read(s *Store) error {
	events, e := s.Read(&t.at)
	named := map[string]trace{}
	for _, ev := range events {
		var of Task
		var j Job
		if ev.Type == "task" && json.Unmarshal(ev.Data, &of) == nil && of.ID == ev.TaskID {
			t.tasks[of.ID] = Task{ID: of.ID, Study: of.Study, Synthetic: of.Synthetic}
		} else if ev.JobID != "" && json.Unmarshal(ev.Data, &j) == nil && j.Schema == "ariadne.job/v1" && j.ID == ev.JobID {
			named[j.ID] = trace{j.Binding, named[j.ID].passed || j.passed(), j.Terminal()}
		}
	}
	for id, w := range named {
		t.add(s, id, w)
	}
	return e
}

func (t *tally) search(s *Store) error {
	dirs, e := s.names("jobs")
	if e != nil {
		return e
	}
	t.look(s, slices.DeleteFunc(dirs, func(id string) bool {
		return t.told[id] || strings.HasPrefix(id, ".") || id == "conflicts"
	}))
	return nil
}

func (t *tally) look(s *Store, work []string) {
	registered := sync.OnceValue(s.registered)
	for _, id := range work {
		if j, e := s.projection(id); e == nil {
			t.add(s, id, trace{j.Binding, j.passed(), j.Terminal()})
		} else if b, ok := registered()[id]; ok {
			t.add(s, id, trace{b, true, false})
		} else {
			t.unread[id] = true
			if t.commitment(s, id).JobID == "" {
				t.doubt[id] = true
			}
		}
	}
}

// passed reports work that the policy let through, or did once.
func (j *Job) passed() bool {
	return j.Parked() != nil || j.Exec != "registered" && !j.NeverRan()
}

// add counts the version of some work. One that was refused may name any.
func (t *tally) add(s *Store, id string, w trace) {
	t.told[id] = true
	delete(t.unread, id)
	c := t.commitment(s, id)
	delete(t.open, id)
	if c.JobID == "" && !t.doubt[id] {
		if !w.ended {
			t.open[id] = w
		}
		if !w.passed {
			return
		}
	}
	u := use{task: w.TaskID, version: w.PolicyVersion}
	if c.Study != "" && c.Synthetic != Unsaid {
		u = use{study: Task{Study: c.Study, Synthetic: c.Synthetic}.dir(), version: w.PolicyVersion}
	}
	t.used[u] = true
}

// stake is what a commitment says of its work. Earlier ones say no version.
type stake struct {
	Schema    string    `json:"schema"`
	JobID     string    `json:"job_id"`
	Version   int       `json:"budget_version"`
	Study     string    `json:"study"`
	Synthetic StudyKind `json:"synthetic,omitzero"`
}

// commitment is empty if there is none, or none that can be read. That is in doubt.
func (t *tally) commitment(s *Store, id string) (c stake) {
	e := s.load("jobs/"+id+"/commitment.json", &c)
	delete(t.doubt, id)
	if e == nil && c.Schema == "ariadne.commitment/v1" && c.JobID == id {
		t.limits = max(t.limits, c.Version)
		return c
	} else if !errors.Is(e, os.ErrNotExist) {
		t.doubt[id] = true
	} else if s.load("budget/reservations/"+id+".json", &c) == nil { // it was there once
		t.limits = max(t.limits, c.Version)
	}
	return stake{}
}

// registered finds the bindings of jobs in what was written before their own records.
func (s *Store) registered() map[string]Binding {
	out := map[string]Binding{}
	begun := []string{registering}
	for _, dir := range []string{"active", conflictDir} {
		files, _ := fs.ReadDir(s.Root.FS(), path.Clean(dir))
		for _, f := range files {
			begun = append(begun, path.Join(dir, f.Name()))
		}
	}
	for _, name := range begun {
		var j Job
		if s.load(name, &j) == nil && j.Schema == "ariadne.job/v1" && j.ID == ID(j.RequestID) {
			out[j.ID] = j.Binding
		}
	}
	files, _ := fs.ReadDir(s.Root.FS(), "requests")
	for _, f := range files {
		var b Binding
		if s.load("requests/"+f.Name(), &b) == nil && b.RequestID+".json" == f.Name() {
			out[ID(b.RequestID)] = b
		}
	}
	return out
}

// dir names the study of a task as its directories do, or by the id alone if the
// task does not say the kind.
func (t Task) dir() string {
	if t.Study == "" || t.Synthetic == Unsaid {
		return t.Study
	}
	return refs.Study{ID: t.Study, Synthetic: t.Synthetic == Synthetic}.Dir()
}
