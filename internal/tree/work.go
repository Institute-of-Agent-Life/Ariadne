package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const jobLog = "events.jsonl"

// work is the event log of the jobs. It has every state of every job, so one
// damaged projection is no matter.
type work struct {
	events []jobs.Event
	states []*jobs.Job // of each event, if it has one
	tasks  map[string]jobs.Task
	last   map[string]*jobs.Job
	at     map[string]string // of the last state
	order  []string          // of the jobs, the oldest first
}

func (x *reading) readJobs() Part {
	p := Part{Source: Jobs}
	s := &jobs.Store{Root: x.Dispatcher.Workspace()}
	events, e := s.Read(&jobs.Cursor{})
	if errors.Is(e, jobs.ErrUnverified) {
		p.damaged(jobLog, nil, fmt.Errorf("第 %d 条以后无法读取：%w", len(events), e))
	} else if e != nil {
		p.Unreadable = e.Error()
	}
	w := work{events: events, states: make([]*jobs.Job, len(events)), tasks: map[string]jobs.Task{}, last: map[string]*jobs.Job{}, at: map[string]string{}}
	for i, ev := range events {
		var t jobs.Task
		if ev.Type == "task" && json.Unmarshal(ev.Data, &t) == nil {
			w.tasks[t.ID] = t
		}
		var j jobs.Job
		if json.Unmarshal(ev.Data, &j) != nil || j.Schema != "ariadne.job/v1" || j.ID != ev.JobID {
			continue
		}
		if w.last[j.ID] == nil {
			w.order = append(w.order, j.ID)
		}
		w.states[i], w.last[j.ID], w.at[j.ID] = &j, &j, ev.At
	}
	x.work = w
	return p
}

// studyOf finds the study of a job. A task gives only the id, which a real and a
// synthetic study can share. Then the job counts for neither, and it is said so.
func (x *reading) studyOf(j *jobs.Job) (refs.Study, error) {
	keys := []Key{{Proposal, j.Proposal}}
	if j.Receipt != nil {
		keys = append(keys, Key{Run, j.Receipt.Run})
	}
	for _, k := range keys {
		if s, ok := x.told[k]; ok {
			return s, nil
		}
	}
	switch id := x.work.tasks[j.TaskID].Study; {
	case id == "":
		return refs.Study{}, errors.New("没有写明属于哪个研究")
	case id != x.study.ID:
		return refs.Study{ID: id}, nil
	case x.twin():
		return refs.Study{ID: id}, errors.New("没有写明属于真实研究还是同编号的合成研究")
	}
	return x.study, nil
}

// twin says whether the id of this study may also mean the other kind.
func (x *reading) twin() bool {
	other := refs.Study{ID: x.study.ID, Synthetic: !x.study.Synthetic}
	for _, s := range x.told {
		if s == other {
			return true
		}
	}
	if x.Library == nil {
		return false
	}
	all, e := x.Library.Journal.Studies("start")
	return e != nil || slices.Contains(all, other)
}

func (x *reading) jobParts(p *Part) {
	mine := map[string][]Key{}
	studies := map[string]refs.Study{} // of tasks, which many jobs share
	for _, id := range x.work.order {
		j := x.work.last[id]
		s, known := studies[j.TaskID]
		if !known || j.Proposal != "" {
			var e error
			if s, e = x.studyOf(j); e != nil {
				// Only work that is not over needs somebody to look at it.
				if stateOf(j) != Done && (s.ID == "" || s.ID == x.study.ID) {
					p.damaged("jobs/"+id, nil, e)
				}
				continue
			}
			if j.Proposal == "" {
				studies[j.TaskID] = s
			}
		}
		if s == x.study {
			mine[id] = x.nodesOf(j)
			x.jobPart(p, j, mine[id])
		}
	}
	for i, ev := range x.work.events {
		nodes, ok := mine[ev.JobID]
		if !ok {
			continue
		}
		m := Moment{Nodes: nodes, Event: ev.Type, By: x.work.tasks[ev.TaskID].Channel, At: ev.At, Log: jobLog, Seq: ev.Seq}
		if j := x.work.states[i]; j != nil {
			m.Event = eventOf(ev.Type, j)
			if m.Event == Result {
				m.Object = Key{Run, j.Receipt.Run}
			}
		}
		p.Moments = append(p.Moments, m)
	}
}

// nodesOf lists what a job works on, what it made first.
func (x *reading) nodesOf(j *jobs.Job) []Key {
	out := []Key{}
	if j.Receipt != nil && j.Receipt.Run != "" {
		out = append(out, Key{Run, j.Receipt.Run})
	}
	if j.Proposal != "" {
		return append(out, Key{Proposal, j.Proposal})
	}
	if t := x.work.tasks[j.TaskID]; t.Branch != "" {
		out = append(out, Key{Branch, t.Branch})
	}
	return out
}

func stateOf(j *jobs.Job) string {
	switch {
	case j.Exec == "unverified" && j.Resolution == nil:
		return Waiting // only the researcher can say what became of it
	case j.Terminal():
		return Done
	case j.Waiting == "paused":
		return Paused
	case j.Waiting != "":
		return Waiting
	case j.Unstarted():
		return Queued
	}
	return Running
}

func eventOf(kind string, j *jobs.Job) string {
	switch kind {
	case "exited":
		switch {
		case j.Receipt == nil:
			return Ended
		case j.Kind == "run" && j.Receipt.Run != "":
			return Result
		case j.Kind == "preview" && j.Receipt.Version > 0:
			return Preview
		}
		return Receipt
	case "blocked", "abandoned", "reused":
		return Ended
	case "budget_confirmed", "risk_approved", "researcher_answered", "resolved":
		return Decision
	case "registered", "reserved":
		if j.Waiting != "" {
			return Waiting
		}
		return Queued
	case "intent", "started", "resumed":
		return Started
	case "waiting":
		return Waiting
	case "paused":
		return Paused
	case "unverified":
		return Unverified
	}
	return kind
}

// needs says which duty each entry of a refused run request stands for.
var needs = map[string]string{
	"authorization": RunAuthorization, RunAuthorization: RunAuthorization,
	"run_derived": ToolGrant, ToolGrant: ToolGrant,
}

func (x *reading) jobPart(p *Part, j *jobs.Job, nodes []Key) {
	t, now := x.work.tasks[j.TaskID], stateOf(j)
	p.Works = append(p.Works, Work{ID: j.ID, Kind: j.Kind, Nodes: nodes, Seat: t.Channel, State: now, At: x.work.at[j.ID]})
	binding, _ := refs.Digest(j.Binding)
	self := x.ref("job", j.ID, 0, "")
	add := func(i Identity, settled bool) {
		i.OriginStep = j.OriginStep
		p.Duties = append(p.Duties, Duty{Identity: i, Asked: Asked{Evidence: []refs.Ref{self}}, From: Origin{ID: "jobs/" + j.ID}, Nodes: nodes, At: x.work.at[j.ID], Settled: settled})
	}
	if now == Waiting {
		kind := ResearcherInput
		if j.Waiting == "budget_confirm" {
			kind = BudgetConfirm
		}
		add(Identity{Obligation: kind, Object: self, BindingSHA256: binding}, false)
	}
	if len(j.Required) == 0 {
		return
	}
	open, e := (&jobs.Store{Root: x.Dispatcher.Workspace()}).Approvable(j)
	if e != nil {
		p.damaged("jobs/"+j.ID, nil, e)
		open = true
	}
	for _, need := range j.Required {
		on := x.ref(Proposal, j.Proposal, 0, j.ContentSHA256)
		switch needs[need] {
		case RunAuthorization:
			pin := x.pins[j.Proposal]
			add(Identity{Obligation: RunAuthorization, Object: on, BindingSHA256: pin.sha256}, !open || pin.authorized)
		case ToolGrant:
			add(Identity{Obligation: ToolGrant, Object: on, BindingSHA256: j.ArgumentsSHA256}, !open)
		}
	}
}
