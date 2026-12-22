package jobs

import (
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

// ErrTaken refuses work that others start where the researcher took over.
var ErrTaken = errors.New("研究者已接管這個範圍，不再派發新工作")

// Takeover holds one task, and every other task on the same branch and
// selection, for the researcher. It ends with a Handback.
type Takeover struct {
	Schema     string `json:"schema"`
	ID         string `json:"takeover_id"`
	RequestID  string `json:"request_id"`
	TaskID     string `json:"task_id"`
	Study      string `json:"study"`
	Branch     string `json:"branch"`
	Selection  string `json:"selection"`
	By         string `json:"by"`
	Researcher string `json:"researcher"` // the executor that may go on
	// Step is the last event before the takeover. Drafts are compared with it.
	Step int64    `json:"step"`
	Jobs []string `json:"jobs"` // what had not ended yet
	At   string   `json:"at"`
}

// Handback returns a scope. It keeps what the researcher wants the next
// channel to respect.
type Handback struct {
	Schema     string   `json:"schema"`
	TakeoverID string   `json:"takeover_id"`
	RequestID  string   `json:"request_id"`
	By         string   `json:"by"`
	Changes    []string `json:"changes"`    // drafts and proposals of the researcher
	Exceptions []string `json:"exceptions"` // decisions that stay as they are
	Open       []string `json:"open"`       // questions without an answer
	Next       []string `json:"next"`       // steps that can follow
	At         string   `json:"at"`
}

const takeovers = "takeovers/"

func TakeoverID(request string) string { return "take-" + sum([]byte(request))[:32] }
func handbackFile(id string) string    { return takeovers + id + ".back.json" }

// TakeOver stores the takeover first, so that nothing new starts, and then asks
// the work that has not ended to stop. A retry asks again.
func (s *Store) TakeOver(request, task, by, researcher string) (Takeover, error) {
	t := Takeover{Schema: "ariadne.takeover/v1", ID: TakeoverID(request), RequestID: request, TaskID: task, By: by, Researcher: researcher, Jobs: []string{}}
	if !safe.MatchString(request) || !safe.MatchString(task) || strings.TrimSpace(by) == "" || researcher == "" {
		return t, ErrConflict
	}
	e := s.Locked(func() error {
		if e := s.RepairDirtyLocked(); e != nil {
			return e
		}
		var of Task
		if e := s.load("tasks/"+task+"/task.json", &of); e != nil {
			return e
		}
		t.Study, t.Branch, t.Selection = of.Study, of.Branch, of.Selection
		var old Takeover
		if e := s.load(takeovers+t.ID+".json", &old); e == nil {
			same := t
			same.Step, same.Jobs, same.At = old.Step, old.Jobs, old.At
			if sum(raw(same)) != sum(raw(old)) {
				return ErrConflict
			}
			t = old
			return nil
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		held, e := s.Takeovers()
		if e != nil {
			return e
		}
		if slices.ContainsFunc(held, func(x Takeover) bool { return x.TaskID == task }) {
			return ErrConflict
		}
		active, e := s.Active()
		if e != nil {
			return e
		}
		for _, j := range active {
			if in, e := s.within(t, j); e != nil {
				return e
			} else if in && !j.Terminal() {
				t.Jobs = append(t.Jobs, j.ID)
			}
		}
		events, e := s.Read(&Cursor{})
		if e != nil {
			return e
		}
		if len(events) > 0 {
			t.Step = events[len(events)-1].Seq
		}
		t.At = time.Now().UTC().Format(time.RFC3339Nano)
		if e = s.CreateLocked(takeovers+t.ID+".json", t); e != nil {
			return e
		}
		return s.Emit("taken_over", task, "", map[string]string{"takeover_id": t.ID, "by": by})
	})
	if e != nil {
		return t, e
	}
	if back, e := s.HandedBack(t.ID); e != nil || back != nil {
		return t, e
	}
	for _, id := range t.Jobs {
		if e := s.Control(id, "stop"); e != nil && !errors.Is(e, ErrConflict) {
			return t, e
		}
	}
	return t, nil
}

// HandBack ends a takeover. Work that was stopped stays stopped.
func (s *Store) HandBack(b Handback) (Handback, error) {
	b.Schema, b.At = "ariadne.handback/v1", ""
	for _, list := range []*[]string{&b.Changes, &b.Exceptions, &b.Open, &b.Next} {
		if *list == nil {
			*list = []string{}
		}
	}
	if !safe.MatchString(b.RequestID) || !safe.MatchString(b.TakeoverID) || strings.TrimSpace(b.By) == "" {
		return b, ErrConflict
	}
	e := s.Locked(func() error {
		if e := s.RepairDirtyLocked(); e != nil {
			return e
		}
		var t Takeover
		if e := s.load(takeovers+b.TakeoverID+".json", &t); e != nil {
			return e
		}
		old, e := s.HandedBack(t.ID)
		if e != nil {
			return e
		}
		if old != nil {
			same := b
			same.At = old.At
			if sum(raw(same)) != sum(raw(old)) {
				return ErrConflict
			}
			b = *old
			return nil
		}
		b.At = time.Now().UTC().Format(time.RFC3339Nano)
		if e = s.CreateLocked(handbackFile(t.ID), b); e != nil {
			return e
		}
		return s.Emit("handed_back", t.TaskID, "", map[string]string{"takeover_id": t.ID, "by": b.By})
	})
	return b, e
}

// HandedBack returns the end of a takeover, or nil while it lasts.
func (s *Store) HandedBack(id string) (*Handback, error) {
	var b Handback
	if !safe.MatchString(id) {
		return nil, ErrConflict
	}
	if e := s.load(handbackFile(id), &b); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	if b.Schema != "ariadne.handback/v1" || b.TakeoverID != id {
		return nil, ErrUnverified
	}
	return &b, nil
}

// Takeovers lists those that last. A damaged one is an error: it must not
// open its scope again.
func (s *Store) Takeovers() ([]Takeover, error) {
	names, e := s.names("takeovers")
	if e != nil {
		return nil, e
	}
	out := []Takeover{}
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || strings.HasSuffix(id, ".back") || strings.HasPrefix(name, ".") {
			continue
		}
		var t Takeover
		if e = s.load(takeovers+name, &t); e != nil {
			return nil, e
		}
		if t.Schema != "ariadne.takeover/v1" || t.ID != id || TakeoverID(t.RequestID) != id || t.TaskID == "" || t.Researcher == "" {
			return nil, ErrUnverified
		}
		back, e := s.HandedBack(id)
		if e != nil {
			return nil, e
		}
		if back == nil {
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *Store) names(dir string) ([]string, error) {
	f, e := s.Root.Open(dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	slices.Sort(names)
	return names, e
}

// TakenLocked refuses work of anyone but the researcher inside a takeover.
// Every last check before a start calls it. The caller holds dispatch.lock.
func (s *Store) TakenLocked(j *Job) error {
	list, e := s.Takeovers()
	if e != nil {
		return e
	}
	for _, t := range list {
		if in, e := s.within(t, j); e != nil {
			return e
		} else if in {
			return ErrTaken
		}
	}
	return nil
}

// within reports work of others in a scope: of the task, of one that continues
// it, or of any task on the same branch and selection.
func (s *Store) within(t Takeover, j *Job) (bool, error) {
	if j.Executor == "" || j.Executor == t.Researcher {
		return false, nil
	}
	seen := map[string]bool{}
	for id := j.TaskID; id != "" && !seen[id]; {
		if id == t.TaskID {
			return true, nil
		}
		seen[id] = true
		var of Task
		if e := s.load("tasks/"+id+"/task.json", &of); errors.Is(e, os.ErrNotExist) {
			return false, nil
		} else if e != nil {
			return false, e
		}
		if len(seen) == 1 && of.Study == t.Study && of.Branch == t.Branch && of.Selection == t.Selection {
			return true, nil
		}
		id = of.ContinuesFrom
	}
	return false, nil
}
