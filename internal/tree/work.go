package tree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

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
	// claimed is what the record of a job says if the log does not bear it out.
	claimed map[string]*jobs.Job
	split   map[string][]string // tasks whose two records name different studies, with the ids
	at      map[string]string   // of the last state
	order   []string            // of the jobs, the oldest first
	// torn has the jobs whose last state the log does not say, and cut that this
	// can be any of them. gaps has those with any event that says too little.
	torn, gaps map[string]error
	cut        bool
}

// stateful are the events that have to say the state of their job.
var stateful = []string{"registered", "waiting", "reserved", "intent", "started", "paused", "resumed", "stop_requested", "unverified", "exited", "settled",
	"blocked", "abandoned", "reused", "resolved", "budget_confirmed", "risk_approved", "researcher_answered"}

// readJobs looks twice if the log lacks something, since work goes on meanwhile.
func (x *reading) readJobs() Part {
	p := x.scan()
	if len(x.work.torn) > 0 {
		p = x.scan()
	}
	return p
}

func (x *reading) scan() Part {
	p := Part{Source: Jobs}
	s := &jobs.Store{Root: x.Dispatcher.Workspace()}
	// A job is in the log before it has a record of its own.
	recorded, e := x.names("jobs")
	events, bad := s.Read(&jobs.Cursor{})
	w := work{events: events, states: make([]*jobs.Job, len(events)), tasks: map[string]jobs.Task{}, last: map[string]*jobs.Job{}, claimed: map[string]*jobs.Job{}, split: map[string][]string{}, at: map[string]string{}, torn: map[string]error{}, gaps: map[string]error{}}
	if errors.Is(bad, jobs.ErrUnverified) {
		p.damaged(jobLog, nil, fmt.Errorf("第 %d 条以后无法读取：%w", len(events), bad))
		w.cut = true
	} else if e = errors.Join(e, bad); e != nil {
		p.Unreadable = e.Error()
	}
	for i, ev := range events {
		var t jobs.Task
		if ev.Type == "task" && json.Unmarshal(ev.Data, &t) == nil {
			w.tasks[t.ID] = t
		}
		if _, e := time.Parse(time.RFC3339Nano, ev.At); e != nil || ev.Type == "" {
			w.gaps[ev.JobID] = fmt.Errorf("第 %d 条没有写明时间或种类", ev.Seq)
		}
		var j jobs.Job
		if json.Unmarshal(ev.Data, &j) != nil || j.Schema != "ariadne.job/v1" || j.ID != ev.JobID {
			if slices.Contains(stateful, ev.Type) {
				w.gaps[ev.JobID] = fmt.Errorf("第 %d 条没有写明工作的状态", ev.Seq)
				w.torn[ev.JobID] = w.gaps[ev.JobID]
			}
			continue
		}
		if !slices.Contains(stateful, ev.Type) {
			w.gaps[j.ID] = fmt.Errorf("第 %d 条的种类无法识别", ev.Seq)
		}
		delete(w.torn, j.ID)
		if w.last[j.ID] == nil {
			w.order = append(w.order, j.ID)
		}
		w.states[i], w.last[j.ID], w.at[j.ID] = &j, &j, ev.At
	}
	for _, id := range recorded {
		old := w.last[id]
		// Only what still waits or was refused has a duty that the log could lack.
		if old != nil && w.torn[id] == nil && stateOf(old) == Done && len(old.Required) == 0 && old.Outcome != "blocked" {
			continue
		}
		var j jobs.Job
		raw, e := s.Root.ReadFile("jobs/" + id + "/job.json")
		if errors.Is(e, os.ErrNotExist) {
			continue // no job, or one that got no further than its first files
		} else if e != nil || json.Unmarshal(raw, &j) != nil || j.ID != id {
			if old == nil {
				p.damaged("jobs/"+id, nil, jobs.ErrUnverified)
			}
			continue // the log has every state
		}
		if slices.ContainsFunc(events, func(ev jobs.Event) bool { return ev.JobID == id && bytes.Equal(ev.Data, raw) }) {
			continue
		}
		w.torn[id] = errors.New("工作日志不完整，缺少工作记录里已有的状态")
		if w.claimed[id] = &j; old == nil {
			w.last[id], w.order = &j, append(w.order, id)
		}
	}
	looked := map[string]bool{}
	for _, j := range w.last {
		if !looked[j.TaskID] {
			looked[j.TaskID] = true
			w.compare(s, j.TaskID)
		}
	}
	x.work = w
	return p
}

// compare looks at the record that a task has besides the log. One that is lost
// takes nothing away, but the two must not name different studies.
func (w *work) compare(s *jobs.Store, id string) {
	var t jobs.Task
	raw, e := s.Root.ReadFile("tasks/" + id + "/task.json")
	if e != nil || json.Unmarshal(raw, &t) != nil || t.ID != id {
		return
	}
	if old := w.tasks[id]; old.ID == "" {
		w.tasks[id] = t
	} else if old.Study != t.Study || old.Synthetic != t.Synthetic {
		w.split[id] = []string{old.Study, t.Study}
	}
}

var errClash = errors.New("任务、提案与运行写明的研究不一致，这个工作没有计入任何一个")

// studyOf finds the study of a job. The task, the proposal and the run each may
// name one, and those that do have to agree. An old task gives only the id, which
// a real and a synthetic study can share. Unless one of the others tells them
// apart, the job counts for neither. In doubt it returns the ids that were named.
func (x *reading) studyOf(j *jobs.Job) (refs.Study, []string, error) {
	if ids := x.work.split[j.TaskID]; ids != nil {
		return refs.Study{}, ids, errClash
	}
	t := x.work.tasks[j.TaskID]
	said, ids, unsaid := []refs.Study{}, []string{}, t.Identified()
	if t.Study != "" {
		ids = append(ids, t.Study)
		if unsaid == nil {
			said = append(said, refs.Study{ID: t.Study, Synthetic: t.Synthetic == jobs.Synthetic})
		}
	}
	// A search has the study in its own binding as well.
	if s, e := j.Search(); e == nil {
		said, ids = append(said, refs.Study(s.Study)), append(ids, s.Study.ID)
	}
	keys := []Key{{Proposal, j.Proposal}}
	if j.Receipt != nil {
		keys = append(keys, Key{Run, j.Receipt.Run})
	}
	for _, k := range keys {
		if s, ok := x.told[k]; ok {
			said, ids = append(said, s), append(ids, s.ID)
		}
	}
	switch {
	case len(ids) == 0:
		return refs.Study{}, nil, errors.New("没有写明属于哪个研究")
	case len(said) == 0:
		return refs.Study{}, ids, unsaid
	case slices.ContainsFunc(said, func(s refs.Study) bool { return s != said[0] || s.ID != ids[0] }):
		return refs.Study{}, ids, errClash
	}
	return said[0], nil, nil
}

// whose finds the study of a job by the log and by its own record, where they differ.
func (x *reading) whose(j *jobs.Job) (refs.Study, []string, error) {
	s, ids, e := x.studyOf(j)
	c := x.work.claimed[j.ID]
	if e != nil || c == nil {
		return s, ids, e
	}
	also, others, bad := x.studyOf(c)
	if bad == nil {
		others = []string{also.ID}
	}
	if bad == errClash || bad == nil && also != s || slices.ContainsFunc(others, func(id string) bool { return id != s.ID }) {
		return refs.Study{}, append(others, s.ID), errClash
	}
	return s, nil, nil
}

func (x *reading) jobParts(p *Part) {
	mine, doubtful := map[string][]Key{}, map[string]bool{}
	x.past = map[string][]Identity{}
	for _, j := range x.work.states {
		if j == nil {
			continue
		}
		if i, waits := x.owed(j); waits && !slices.Contains(x.past[j.ID], i) {
			x.past[j.ID] = append(x.past[j.ID], i)
		}
	}
	for _, id := range x.work.order {
		j := x.work.last[id]
		s, ids, e := x.whose(j)
		if e != nil {
			// Finished work that says too little needs nobody to look at it.
			if ids == nil || slices.Contains(ids, x.study.ID) {
				if e == errClash || stateOf(j) != Done {
					p.damaged("jobs/"+id, nil, e)
				}
				doubtful[id] = true
			}
			continue
		}
		if s == x.study {
			mine[id] = x.nodesOf(j)
			x.jobPart(p, j, mine[id])
		}
	}
	x.tears(p, mine)
	for i, ev := range x.work.events {
		nodes, ok := mine[ev.JobID]
		if !ok {
			if doubtful[ev.JobID] {
				p.undecided(jobLog, ev.Seq)
			}
			continue
		}
		m := Moment{Nodes: nodes, Event: ev.Type, By: x.work.tasks[ev.TaskID].Channel, At: ev.At, Log: jobLog, Seq: ev.Seq}
		if j := x.work.states[i]; j != nil {
			if !slices.Contains(stateful, ev.Type) {
				p.undecided(jobLog, ev.Seq) // it can be progress
			}
			m.Event = eventOf(ev.Type, j)
			if m.Event == Decision {
				moved, known := x.moved(i)
				if !known {
					p.undecided(jobLog, ev.Seq)
				}
				if !moved {
					m.Event = ev.Type
				}
			}
			if m.Event == Result {
				m.Object = Key{Run, j.Receipt.Run}
			}
		} else if slices.Contains(stateful, ev.Type) {
			p.undecided(jobLog, ev.Seq)
		}
		p.Moments = append(p.Moments, m)
	}
}

// tears reports once for each reason that the log lacks a state of some jobs.
func (x *reading) tears(p *Part, mine map[string][]Key) {
	reasons := []string{}
	for _, all := range []map[string]error{x.work.gaps, x.work.torn} {
		for _, id := range slices.Sorted(maps.Keys(all)) {
			_, ours := mine[id]
			if why := all[id]; (ours || x.work.last[id] == nil) && !slices.Contains(reasons, why.Error()) {
				reasons = append(reasons, why.Error())
				p.damaged(jobLog, nil, why)
			}
		}
	}
}

// moved says whether work got past what the researcher confirmed. If the very same
// thing stops it again, nothing came of it. Until the next state is there nobody
// knows.
func (x *reading) moved(i int) (moved, known bool) {
	kind := map[string]jobs.Wait{"budget_confirmed": "budget_confirm", "risk_approved": "paused"}[x.work.events[i].Type]
	if kind == "" {
		return true, true
	}
	for n := i + 1; n < len(x.work.events); n++ {
		if j := x.work.states[n]; j != nil && j.ID == x.work.events[i].JobID {
			return j.Waiting != kind, true
		}
	}
	return false, false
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
	case j.Waiting == "paused" && !j.Unstarted():
		return Paused // by the researcher, while a risk stops work before it starts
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

// owed is what a job in this state waits for the researcher to do.
func (x *reading) owed(j *jobs.Job) (Identity, bool) {
	if stateOf(j) != Waiting {
		return Identity{}, false
	}
	kind := ResearcherInput
	switch {
	case j.Waiting == "budget_confirm":
		kind = BudgetConfirm
	case j.Waiting == "paused":
		kind = RiskApproval
	}
	binding, _ := refs.Digest(j.Binding)
	return Identity{Obligation: kind, Object: x.ref("job", j.ID, 0, ""), OriginStep: j.OriginStep, BindingSHA256: binding}, true
}

func (x *reading) jobPart(p *Part, j *jobs.Job, nodes []Key) {
	t, now := x.work.tasks[j.TaskID], stateOf(j)
	if now != Done && x.work.cut || x.work.torn[j.ID] != nil {
		now = Unknown
	}
	p.Works = append(p.Works, Work{ID: j.ID, Kind: j.Kind, Nodes: nodes, Seat: t.Channel, State: now, At: x.work.at[j.ID]})
	add := func(d Duty) {
		d.Evidence, d.From, d.Nodes, d.At = []refs.Ref{x.ref("job", j.ID, 0, "")}, Origin{ID: "jobs/" + j.ID}, nodes, x.work.at[j.ID]
		p.Duties = append(p.Duties, d)
	}
	// Where the log and the record of the job disagree, either may be right, and
	// neither ends what the other waits for.
	said, open := []*jobs.Job{j}, []Identity{}
	if c := x.work.claimed[j.ID]; c != nil && c != j {
		said = append(said, c)
	}
	for _, j := range said {
		if i, waits := x.owed(j); waits {
			open = append(open, i)
			add(Duty{Identity: i, Asked: Asked{Price: price(j)}})
		}
		x.requested(p, j, add)
	}
	for _, i := range x.past[j.ID] {
		if !slices.Contains(open, i) {
			add(Duty{Identity: i, Settled: true})
		}
	}
}

// price is what the job costs as the researcher is asked now. Only a search has
// one of its own.
func price(j *jobs.Job) *int64 {
	if n, ok := j.Asked(); ok {
		return &n
	}
	return nil
}

// requested says what a run that an assistant asked for still needs, and what it
// needed and got. Authorizations are used up by others meanwhile, so that is looked
// up again and not only taken from the refusal.
func (x *reading) requested(p *Part, j *jobs.Job, add func(Duty)) {
	if len(j.Required) == 0 {
		return
	}
	asks, e := (&jobs.Store{Root: x.Dispatcher.Workspace()}).Approvable(j)
	if e != nil {
		p.damaged("jobs/"+j.ID, nil, e)
		asks = true
	}
	lacks, now := []string{}, x.pins[j.Proposal]
	for _, need := range j.Required {
		lacks = append(lacks, needs[need])
	}
	if j.Tool == "request_run" {
		lacks = append(lacks, RunAuthorization)
	}
	slices.Sort(lacks)
	for _, kind := range slices.Compact(lacks) {
		d := Duty{Identity: Identity{Obligation: kind, Object: x.ref(Proposal, j.Proposal, 0, j.ContentSHA256), OriginStep: j.OriginStep}, Dropped: !asks}
		switch kind {
		case RunAuthorization:
			d.BindingSHA256, d.Settled = now.sha256, now.usable
			add(d)
			for _, d.BindingSHA256 = range x.replaced(j.Proposal) {
				d.Settled = true
				add(d)
			}
		case ToolGrant:
			d.BindingSHA256 = j.ArgumentsSHA256
			add(d)
		}
	}
}
