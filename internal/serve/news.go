package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// entry is an event of the job journal that a returning researcher looks for: a
// hint, something pending, work in an unknown state, or a result.
type entry struct {
	Seq      int64     `json:"seq"`
	At       string    `json:"at"`
	Kind     string    `json:"kind"` // hint, pending, unverified or result
	Task     string    `json:"task_id"`
	Job      string    `json:"job_id"`
	Work     string    `json:"job_kind"`
	Outcome  string    `json:"outcome"`
	Waiting  jobs.Wait `json:"waiting"` // what it waits for
	Required []string  `json:"required,omitempty"`
	Run      string    `json:"run,omitempty"`
}

// news keeps what was read of the journal, so that a request reads only the rest.
type news struct {
	mu   sync.Mutex
	at   jobs.Cursor
	list []entry
	was  map[string]jobs.Job // what the last event said of each job
	// tasks are as they were registered.
	tasks map[string]jobs.Task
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
	if errors.Is(e, jobs.ErrUnverified) {
		e = &told{e, 409, "damaged", fmt.Sprintf("工作日志在第 %d 条之后损坏，后面的提醒和变化读不出来，没有列出", n.at.Seq), map[string]any{"after_seq": n.at.Seq}}
	}
	if e == nil {
		// The journal tells of a change before the job says it. Who writes both holds
		// the lock, so after it the job is as new as the list.
		e = d.s.Locked(func() error { return nil })
	}
	return n.list[:len(n.list):len(n.list)], n.at.Seq, e
}

func (n *news) take(ev jobs.Event) {
	if ev.Type == "turn_blocked" { // the content was refused before there was a job
		n.list = append(n.list, entry{Seq: ev.Seq, At: ev.At, Kind: "result", Task: ev.TaskID, Work: "model_turn", Outcome: "blocked"})
		return
	}
	if ev.Type == "task" {
		var t jobs.Task
		if json.Unmarshal(ev.Data, &t) == nil && t.ID == ev.TaskID {
			if n.tasks == nil {
				n.tasks = map[string]jobs.Task{}
			}
			n.tasks[t.ID] = t
		}
		return
	}
	var j jobs.Job
	if json.Unmarshal(ev.Data, &j) != nil || j.ID == "" || j.ID != ev.JobID {
		return
	}
	if n.was == nil {
		n.was = map[string]jobs.Job{}
	}
	was := n.was[j.ID]
	n.was[j.ID] = jobs.Job{Exec: j.Exec, Waiting: j.Waiting}
	x := entry{Seq: ev.Seq, At: ev.At, Task: j.TaskID, Job: j.ID, Work: j.Kind, Outcome: j.Outcome, Waiting: j.Waiting, Required: j.Required}
	if j.Receipt != nil {
		x.Run = j.Receipt.Run
	}
	switch {
	case j.Exec == "unverified":
		if x.Kind = "unverified"; was.Exec == j.Exec {
			return
		}
	case j.Terminal():
		if was.Exec == j.Exec {
			return // only the costs changed
		}
		x.Kind = "result"
		if j.Kind == "tool_call" {
			switch {
			case j.Tool == "suggest" && ev.Type == "exited" && j.Outcome == "succeeded" && j.Receipt != nil && j.Receipt.JobID == j.ID && j.Receipt.ReplySHA256 != "":
				// Not one that somebody closed by hand. It may have said nothing.
				if x.Kind = "hint"; slices.ContainsFunc(n.list, func(y entry) bool { return y.Kind == x.Kind && y.Job == x.Job }) {
					return
				}
			case agent.Asks(&j):
				x.Kind = "pending"
			default:
				return // the turn that made the call says how it went
			}
		}
	case j.Waiting != "" && j.Waiting != was.Waiting:
		x.Kind = "pending"
	default:
		return
	}
	n.list = append(n.list, x)
}

// belongs reports whether a task was registered in a study, by the journal as far as
// it was read. If the file of the task says something else, the task counts in no
// study, and the file is named in those that the two tell of. A task that the journal
// does not know cannot be told, nor an old one if neither it nor its base run says
// whether its study is the synthetic one.
func (d *desk) belongs(s record.Study, task string) (bool, error) {
	d.news.mu.Lock()
	was, known := d.news.tasks[task]
	d.news.mu.Unlock()
	study := jobs.Task{Study: s.ID, Synthetic: jobs.KindOf(s.Synthetic)}
	is := lineage.Identify(d.work, d.runs, was)
	mine, e := is.SameStudy(study)
	if !known || e != nil {
		return false, &told{errors.Join(jobs.ErrUnverified, e), 409, "unverified", "有旧任务没有写明属于真实研究还是合成研究，无法核实，所以它的提醒和变化没有列出。请到“工作”里逐项查看", nil}
	}
	var t jobs.Task
	name := "tasks/" + task + "/task.json"
	e = d.stored(name, &t)
	if e == nil && t.ID == task && t.Study == was.Study && (t.Synthetic == was.Synthetic || t.Synthetic == is.Synthetic) {
		return mine, nil
	}
	if theirs, _ := lineage.Identify(d.work, d.runs, t).SameStudy(study); mine || theirs {
		return false, agent.Broken(name, "", e)
	}
	return false, nil
}

func (d *desk) stored(name string, x any) error {
	raw, e := d.work.ReadFile(name)
	if e == nil && json.Unmarshal(raw, x) != nil {
		e = jobs.ErrUnverified
	}
	return e
}

// of keeps the news of one study. What an error is about is left out, and the rest
// still counts.
func (d *desk) of(s record.Study, list []entry) ([]entry, error) {
	var bad error
	out, known := []entry{}, map[string]bool{}
	for _, x := range list {
		mine, seen := known[x.Task]
		if !seen {
			var e error
			if mine, e = d.belongs(s, x.Task); bad == nil {
				bad = e
			}
			known[x.Task] = mine
		}
		if mine {
			out = append(out, x)
		}
	}
	return out, bad
}

// hintView is a hint of a model. Damaged says that its job, or what it said, cannot
// be proven any more; that there was one still can.
type hintView struct {
	entry
	*agent.Hint
	Damaged bool `json:"damaged,omitempty"`
}

func (d *desk) hint(x entry) hintView {
	h, e := d.Hint(x.Job)
	return hintView{entry: x, Hint: h, Damaged: h == nil || e != nil}
}

// hints lists what the models pointed out in a study, oldest first.
func (d *desk) hints(s record.Study) ([]hintView, error) {
	out := []hintView{}
	list, _, e := d.entries()
	list, bad := d.of(s, list)
	for _, x := range list {
		if x.Kind != "hint" {
			continue
		}
		out = append(out, d.hint(x))
	}
	return out, errors.Join(e, bad)
}
