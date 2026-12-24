package jobs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Uses tells by which versions work went. So they are known also when the versions
// and the lists of them are lost.
type Uses struct {
	// Policies has the highest version by directory of the study. Work that does not
	// say the kind of its study counts under the id alone, and work that does not
	// even say the study under "".
	Policies map[string]int
	Limits   int
	Unread   []string // work that does not say its version
}

// tally is what this process knows of them. Each registration is in the log, also
// that of another process. So only the first look goes through all work, and later
// ones read what the log has gained.
type tally struct {
	sync.Mutex
	Uses
	at      Cursor
	studies map[string]string // by task
	told    map[string]bool   // work that said its version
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
			t.Uses, t.at, t.studies, t.told = Uses{Policies: map[string]int{}}, Cursor{}, map[string]string{}, map[string]bool{}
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
			return Uses{maps.Clone(t.Policies), t.Limits, slices.Clone(t.Unread)}, nil
		}
	}
}

// read goes on in the log.
func (t *tally) read(s *Store) error {
	events, e := s.Read(&t.at)
	type work struct {
		Binding
		passed bool
	}
	named := map[string]work{}
	for _, ev := range events {
		var of Task
		var j Job
		if ev.Type == "task" && json.Unmarshal(ev.Data, &of) == nil && of.ID == ev.TaskID {
			t.studies[of.ID] = of.dir()
		} else if ev.JobID != "" && json.Unmarshal(ev.Data, &j) == nil && j.Schema == "ariadne.job/v1" && j.ID == ev.JobID {
			named[j.ID] = work{j.Binding, named[j.ID].passed || j.passed()}
		}
	}
	for id, w := range named {
		t.add(s, id, w.Binding, w.passed)
	}
	return e
}

func (t *tally) search(s *Store) error {
	dirs, e := s.names("jobs")
	if e != nil {
		return e
	}
	registered := sync.OnceValue(s.registered)
	for _, id := range dirs {
		if t.told[id] || strings.HasPrefix(id, ".") || id == "conflicts" {
			continue
		}
		if j, e := s.projection(id); e == nil {
			t.add(s, id, j.Binding, j.passed())
		} else if b, ok := registered()[id]; ok {
			t.add(s, id, b, true)
		} else {
			t.commitment(s, id)
			t.Unread = append(t.Unread, id)
		}
	}
	return nil
}

// passed reports work that the policy let through, or did once.
func (j *Job) passed() bool {
	return j.Parked() != nil || j.Exec != "registered" && !j.NeverRan()
}

// add counts the version of some work. One that was refused may name any.
func (t *tally) add(s *Store, id string, b Binding, passed bool) {
	t.told[id] = true
	if !t.commitment(s, id) && !passed {
		return
	}
	study, known := t.studies[b.TaskID]
	if !known {
		var of Task
		if s.load("tasks/"+b.TaskID+"/task.json", &of) == nil && of.ID == b.TaskID {
			study = of.dir()
			t.studies[of.ID] = study
		}
	}
	t.Policies[study] = max(t.Policies[study], b.PolicyVersion)
}

func (t *tally) commitment(s *Store, id string) bool {
	var c struct {
		Version int `json:"budget_version"`
	}
	e := s.load("jobs/"+id+"/commitment.json", &c)
	if e == nil {
		t.Limits = max(t.Limits, c.Version)
	}
	return !errors.Is(e, os.ErrNotExist)
}

// registered finds the bindings of jobs in the requests that made them.
func (s *Store) registered() map[string]Binding {
	out := map[string]Binding{}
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
