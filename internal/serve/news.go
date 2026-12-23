package serve

import (
	"encoding/json"
	"errors"
	"os"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// entry is an event of the job journal that a returning researcher looks for.
type entry struct {
	Seq  int64  `json:"seq"`
	At   string `json:"at"`
	Kind string `json:"kind"`
	Task string `json:"task_id"`
	Job  string `json:"job_id"`

	proposal string
}

// news keeps what was read of the journal, so that a request reads only the rest.
type news struct {
	mu    sync.Mutex
	at    jobs.Cursor
	list  []entry
	ended map[string]bool
}

// entries returns the news of all studies, and the last event that was read.
func (d *desk) entries() ([]entry, int64, error) {
	n := &d.news
	n.mu.Lock()
	defer n.mu.Unlock()
	log, e := d.s.Read(&n.at)
	for _, ev := range log {
		n.take(ev)
	}
	return n.list[:len(n.list):len(n.list)], n.at.Seq, e
}

func (n *news) take(ev jobs.Event) {
	var j jobs.Job
	if json.Unmarshal(ev.Data, &j) != nil || j.ID == "" || j.ID != ev.JobID {
		return
	}
	x := entry{Seq: ev.Seq, At: ev.At, Task: j.TaskID, Job: j.ID, proposal: j.Proposal}
	if ev.Type == "exited" && !n.ended[j.ID] {
		if n.ended == nil {
			n.ended = map[string]bool{}
		}
		n.ended[j.ID] = true
		if j.Tool == "suggest" && j.Outcome == "succeeded" {
			x.Kind = "hint"
			n.list = append(n.list, x)
		}
	}
}

// about reports whether a task works in a study. The run that it started from says
// whether that is the synthetic one. If the run is gone only the name is known, and
// the task shows in both rather than in neither.
func (d *desk) about(s record.Study, x entry) (bool, error) {
	var t jobs.Task
	if e := d.stored("tasks/"+x.Task+"/task.json", &t); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil || t.Study != s.ID {
		return false, e
	}
	var from struct {
		Base string `json:"base_run"`
	}
	for _, name := range []string{"agent", "delegation"} {
		if e := d.stored("tasks/"+x.Task+"/"+name+".json", &from); e != nil && !errors.Is(e, os.ErrNotExist) {
			return false, e
		}
	}
	if from.Base == "" && x.proposal != "" {
		p, e := d.branches.Proposal(x.proposal)
		if e != nil {
			return false, e
		}
		from.Base = p.Base.Run
	}
	of := d.owner(from.Base)
	return of == nil || *of == s, nil
}

func (d *desk) stored(name string, x any) error {
	raw, e := d.work.ReadFile(name)
	if e == nil && json.Unmarshal(raw, x) != nil {
		e = jobs.ErrUnverified
	}
	return e
}

// of keeps the news of one study.
func (d *desk) of(s record.Study, list []entry) ([]entry, error) {
	out, known := []entry{}, map[string]bool{}
	for _, x := range list {
		mine, seen := known[x.Task]
		if !seen {
			var e error
			if mine, e = d.about(s, x); e != nil {
				return nil, e
			}
			known[x.Task] = mine
		}
		if mine {
			out = append(out, x)
		}
	}
	return out, nil
}

// hintView is a hint of a model. Damaged says that its content cannot be proven
// any more; that there was one still can.
type hintView struct {
	entry
	*agent.Hint
	Damaged bool `json:"damaged,omitempty"`
}

func (d *desk) hint(x entry) (hintView, error) {
	h, e := d.Hint(x.Job)
	if h == nil && e == nil || errors.Is(e, jobs.ErrUnverified) || errors.Is(e, os.ErrNotExist) {
		return hintView{entry: x, Damaged: true}, nil
	}
	return hintView{entry: x, Hint: h}, e
}

// hints lists what the models pointed out in a study, oldest first.
func (d *desk) hints(s record.Study) ([]hintView, error) {
	out := []hintView{}
	list, _, e := d.entries()
	if e == nil {
		list, e = d.of(s, list)
	}
	for _, x := range list {
		if x.Kind != "hint" {
			continue
		}
		h, e := d.hint(x)
		if e != nil {
			return nil, e
		}
		out = append(out, h)
	}
	return out, e
}
