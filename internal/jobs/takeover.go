package jobs

import (
	"encoding/json"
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
	Schema     string    `json:"schema"`
	ID         string    `json:"takeover_id"`
	RequestID  string    `json:"request_id"`
	TaskID     string    `json:"task_id"`
	Study      string    `json:"study"`
	Synthetic  StudyKind `json:"synthetic,omitzero"`
	Branch     string    `json:"branch"`
	Selection  string    `json:"selection"`
	By         string    `json:"by"`
	Researcher string    `json:"researcher"` // the executor that may go on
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
		t.Study, t.Synthetic, t.Branch, t.Selection = of.Study, of.Synthetic, of.Branch, of.Selection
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
		return s.decide(tookOver, task, takeovers+t.ID+".json", t)
	})
	if e == nil {
		e = s.Locked(s.stopTaken)
	}
	return t, e
}

// Decisions of the researcher follow the order of a job: the log first, and
// then the file that is read. A replay restores a file from the log.
const tookOver, gaveBack, draftSaved = "taken_over", "handed_back", "draft_saved"

func (s *Store) decide(kind, task, file string, v any) error {
	if e := s.Root.MkdirAll("jobs", 0700); e != nil {
		return e
	}
	if e := s.Root.WriteFile("jobs/.dirty", []byte(task), 0600); e != nil {
		return e
	}
	if e := s.Emit(kind, task, "", v); e != nil {
		return e
	}
	if e := s.stage(kind + "-synced"); e != nil {
		return e
	}
	if e := s.project(file, v); e != nil {
		return e
	}
	if e := s.Root.Remove("jobs/.dirty"); e != nil {
		return e
	}
	return s.stage(kind)
}

// decided returns the file of a logged decision, or no name for other events.
func decided(ev Event) (string, error) {
	var name string
	var e error
	switch ev.Type {
	case tookOver:
		var t Takeover
		if e = json.Unmarshal(ev.Data, &t); e == nil && t.TaskID == ev.TaskID && t.ID == TakeoverID(t.RequestID) {
			name = takeovers + t.ID + ".json"
		}
	case gaveBack:
		var b Handback
		if e = json.Unmarshal(ev.Data, &b); e == nil && safe.MatchString(b.TakeoverID) {
			name = handbackFile(b.TakeoverID)
		}
	case draftSaved:
		var d Draft
		if e = json.Unmarshal(ev.Data, &d); e == nil && d.TaskID == ev.TaskID && safe.MatchString(d.ID) && d.Version > 0 {
			name = draftFile(d.ID, d.Version)
		}
	case stopDecided:
		var x Stop
		if e = json.Unmarshal(ev.Data, &x); e == nil && x.TaskID == ev.TaskID && safe.MatchString(x.TaskID) && safe.MatchString(x.JobID) {
			name = stopFile(x.TaskID, x.JobID)
		}
	default:
		return "", nil
	}
	if e != nil || name == "" {
		return "", ErrUnverified
	}
	return name, nil
}

// stopTaken asks what a takeover found running to stop. It also finishes a
// takeover that was cut off before it could ask.
func (s *Store) stopTaken() error {
	list, e := s.Takeovers()
	if e != nil {
		return e
	}
	for _, t := range list {
		if e = s.stopFor(t); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) stopFor(t Takeover) error {
	for _, id := range t.Jobs {
		j, e := s.Get(id)
		if e != nil {
			return e
		}
		if !j.Terminal() {
			if e = s.stopLocked(j, Cause{Kind: CauseTaken}); e != nil {
				return e
			}
		}
	}
	return nil
}

// HandBack ends the takeover of a task. Work that was stopped stays stopped.
func (s *Store) HandBack(task string, b Handback) (Handback, error) {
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
		if t.TaskID != task {
			return ErrConflict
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
		// The takeover may have been cut off before it asked. Afterwards nobody
		// asks for it any more.
		if e = s.stopFor(t); e != nil {
			return e
		}
		b.At = time.Now().UTC().Format(time.RFC3339Nano)
		return s.decide(gaveBack, t.TaskID, handbackFile(t.ID), b)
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

// Returned lists the takeovers of a task that ended, oldest first.
func (s *Store) Returned(task string) ([]string, error) {
	events, e := s.Read(&Cursor{})
	if e != nil {
		return nil, e
	}
	var out []string
	for _, ev := range events {
		var b Handback
		if ev.Type == gaveBack && ev.TaskID == task {
			if json.Unmarshal(ev.Data, &b) != nil || !safe.MatchString(b.TakeoverID) {
				return nil, ErrUnverified
			}
			out = append(out, b.TakeoverID)
		}
	}
	return out, nil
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
		// A scope that does not match its task would let work through.
		var of Task
		if e = s.load("tasks/"+t.TaskID+"/task.json", &of); e != nil || of.ID != t.TaskID || of.Study != t.Study || of.Synthetic != t.Synthetic || of.Branch != t.Branch || of.Selection != t.Selection {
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

// TakenLocked refuses work of anyone but the researcher inside a takeover, and
// all work in a direction that is deferred or rejected. Every last check before
// a start calls it. The caller holds dispatch.lock.
func (s *Store) TakenLocked(j *Job) error {
	if e := s.repairDirty(); e != nil {
		return e
	}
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
	return s.heldLocked(j)
}

// within reports work of others in a scope: of the task, of one that continues
// it, or of any task on the same branch and selection.
func (s *Store) within(t Takeover, j *Job) (bool, error) {
	taken := Task{ID: t.TaskID, Study: t.Study, Synthetic: t.Synthetic}
	if j.Executor == "" || j.Executor == t.Researcher || s.elsewhere(j, taken) {
		return false, nil
	}
	seen := map[string]bool{}
	for id := j.TaskID; id != "" && !seen[id]; {
		if id == t.TaskID {
			return true, nil
		}
		seen[id] = true
		var of Task
		if e := s.load("tasks/"+id+"/task.json", &of); e != nil || of.ID != id {
			return false, ErrUnverified // whose work this is cannot be told
		}
		if len(seen) == 1 && of.Branch == t.Branch && of.Selection == t.Selection {
			if same, e := of.SameStudy(taken); same || e != nil {
				return same, e
			}
		}
		id = of.ContinuesFrom
	}
	return false, nil
}
