package decision

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Entry is one thing that happened to a result: who proposed it, who carried it
// out and who decided, with the versions of that moment.
type Entry struct {
	At string `json:"at"`
	// Action is proposed, previewed, authorized, ran, reused, requested for work
	// that never ran, unverified for what the records cannot show, or the kind of
	// a decision.
	Action     string       `json:"action"`
	Object     record.Ref   `json:"object"`
	ProposedBy string       `json:"proposed_by"`
	ExecutedBy string       `json:"executed_by"`
	DecidedBy  string       `json:"decided_by"`
	Inputs     []record.Ref `json:"inputs"`
	Outputs    []record.Ref `json:"outputs"`
	Evidence   []record.Ref `json:"evidence"`
	Reason     string       `json:"reason"`
	Status     string       `json:"status"`
	JobID      string       `json:"job_id,omitempty"`
	Run        string       `json:"run,omitempty"`
	// ReusedFrom is the job whose result was taken instead of running again.
	ReusedFrom string       `json:"reused_from,omitempty"`
	Seen       *record.Seen `json:"seen"`
	Entry      string       `json:"entry,omitempty"`
	// WithdrawnBy is the withdrawal of a decision, if any.
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

// subject is what an object leads to.
type subject struct {
	proposal record.Ref    // the name, and the digest if that is on record
	run      record.Ref    // with the digest that is on record for it
	facts    *branch.Facts // of the run, if the archive has that very one
	self     record.Ref    // the proposal, if this workspace has that very one
	refs     []record.Ref  // that name the object itself
	preview  record.Ref    // that the run was made with, if this workspace does not have that very one
}

// History joins the records about one object, oldest first. The object is
// written as kind:id. For a note the id is study/branch/node, and for a mainline
// it is the name of the directory of the study, such as t01@real.
func History(d *branch.Dispatcher, object string) ([]Entry, error) {
	kind, id, _ := strings.Cut(object, ":")
	log, e := record.All(d.Workspace())
	if e != nil {
		return nil, e
	}
	s, e := find(d, log, kind, id)
	if e != nil {
		return nil, e
	}
	out, e := work(d, s)
	if e != nil {
		return nil, e
	}
	touched := map[string]bool{}
	for _, x := range log {
		// The log is in order, so a withdrawal comes after its target.
		if !s.touches(x) && !(x.Withdraw != nil && touched[x.Withdraw.TargetDecision]) {
			continue
		}
		touched[x.ID] = true
		y := Entry{At: x.At, Action: x.Kind, Object: record.Ref{Kind: "decision", ID: x.ID}, ProposedBy: x.ProposedBy, ExecutedBy: x.ExecutedBy, DecidedBy: x.DecidedBy,
			Inputs: x.Inputs, Outputs: x.Outputs, Evidence: x.Evidence, Reason: x.Reason, Status: "effective", Seen: x.Seen, Entry: x.Entry, WithdrawnBy: log.WithdrawnBy(x.ID)}
		if x.Exception != nil {
			y.Run = x.Exception.Run
			a, e := adoption(d, x.Output("adoption").ID)
			if e != nil {
				return nil, e
			}
			y.Status = a.Status
		}
		if x.Mainline != nil {
			y.Run = x.Mainline.Run
		}
		if y.WithdrawnBy != "" {
			y.Status = "withdrawn"
		}
		out = append(out, y)
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		x, _ := time.Parse(time.RFC3339Nano, a.At)
		y, _ := time.Parse(time.RFC3339Nano, b.At)
		return x.Compare(y)
	})
	return out, nil
}

func adoption(d *branch.Dispatcher, id string) (*branch.AdoptionState, error) {
	all, e := d.AdoptionHistory()
	if e != nil {
		return nil, e
	}
	for _, a := range all {
		if a.ID == id {
			return &a, nil
		}
	}
	return nil, os.ErrNotExist
}

func find(d *branch.Dispatcher, log record.Log, kind, id string) (subject, error) {
	s := subject{refs: []record.Ref{{Kind: kind, ID: id}}}
	made := func(x *record.Decision) {
		if x != nil && x.Exception != nil {
			s.run, s.proposal = x.Input("run"), x.Input("proposal")
		}
	}
	switch kind {
	case "run":
		ref, e := d.Pin(record.Ref{Kind: kind, ID: id})
		if e != nil {
			return s, e
		}
		s.run, s.refs = ref, nil // another run can have had its name
	case "proposal":
		s.proposal = s.refs[0]
		s.refs = nil
	case "adoption":
		a, e := adoption(d, id)
		if e != nil {
			return s, e
		}
		s.run = record.Ref{Kind: "run", ID: a.Run, SHA256: a.RunSHA256}
		made(log.Made(kind, id))
	case "job":
		j, e := records(d).Get(id)
		if e != nil {
			return s, e
		}
		p, e := d.Proposal(j.Proposal)
		if e != nil || j.ContentSHA256 == "" || j.ContentSHA256 == p.ContentSHA256 {
			s.proposal = record.Ref{Kind: "proposal", ID: j.Proposal}
		}
		if j.Receipt != nil && j.Receipt.Run != "" && (j.ReuseFrom == "" || reused(d, j)) {
			s.run = record.Ref{Kind: "run", ID: j.Receipt.Run, SHA256: j.Receipt.RunSHA256}
		}
	case "decision":
		x := log.Find(id)
		if x == nil {
			return s, os.ErrNotExist
		}
		made(x)
	case "note":
		ref := record.Ref{Kind: kind, File: "notes/" + id + "/v1.json", Version: 1}
		if _, e := ref.Path(); e != nil || strings.Count(id, "/") != 2 {
			return s, branch.ErrInvalid
		}
		s.refs = []record.Ref{ref}
	case "mainline":
		study, ok := record.StudyOf(id)
		if !ok {
			return s, branch.ErrInvalid
		}
		s.refs = []record.Ref{{Kind: kind, File: record.MainlineFile(study, 1), Version: 1}}
	default:
		return s, fmt.Errorf("%w：%s", branch.ErrInvalid, kind)
	}
	if s.run.ID != "" {
		s.refs = append(s.refs, s.run)
		if _, e := d.Pin(s.run); e == nil {
			if s.facts, e = d.Facts(s.run.ID); e != nil {
				return s, e
			}
		} else if !errors.Is(e, os.ErrNotExist) && !errors.Is(e, branch.ErrStale) {
			return s, e
		}
	}
	if s.facts != nil && s.facts.Origin != nil {
		x := s.facts.Origin
		p, v, e := d.Source(x)
		if e != nil {
			return s, e
		}
		if s.proposal = (record.Ref{}); p != nil {
			s.proposal = record.Ref{Kind: "proposal", ID: p.ID}
			if v == nil {
				s.preview = record.Ref{Kind: "preview", ID: p.ID, Version: x.Preview.Version, SHA256: x.Preview.SHA256}
			}
		}
	}
	if s.proposal.ID != "" {
		ref, e := d.Pin(s.proposal)
		if e == nil {
			s.self = ref
		} else if !errors.Is(e, os.ErrNotExist) && !errors.Is(e, branch.ErrStale) {
			return s, e
		}
		if s.run.ID == "" {
			s.refs = append(s.refs, cmp.Or(s.self, s.proposal))
		}
	}
	return s, nil
}

// touches reports whether a decision rests on the object, produced it or was
// made about it.
func (s subject) touches(x record.Decision) bool {
	if x.Hold != nil && s.self.ID != "" && x.Hold.Target == s.self {
		return true
	}
	// The proposal of an earlier adoption can be lost, so that only its name is left.
	if x.Exception != nil && s.run.ID == "" && s.proposal.ID != "" && s.self.ID == "" && x.Exception.Proposal == s.proposal.ID {
		return true
	}
	refs := append(slices.Concat(x.Inputs, x.Outputs), record.Ref{Kind: "decision", ID: x.ID})
	return slices.ContainsFunc(refs, func(a record.Ref) bool {
		return slices.ContainsFunc(s.refs, func(b record.Ref) bool {
			if a.Kind != b.Kind || a.ID != b.ID {
				return false
			}
			if a.File == "" && b.File == "" {
				return a.SHA256 == "" || b.SHA256 == "" || a.SHA256 == b.SHA256
			}
			return a.File != "" && b.File != "" && sameFile(a, b)
		})
	})
}

// work tells how a proposal became a result. For one run it only takes what that
// run rests on: its preview, its authorization and its own job.
func work(d *branch.Dispatcher, s subject) ([]Entry, error) {
	if s.proposal.ID == "" && s.facts != nil && s.facts.Origin != nil {
		return foreign(d, s)
	}
	if s.self.ID == "" {
		return []Entry{}, nil
	}
	self := s.self
	p, e := d.Proposal(self.ID)
	if e != nil {
		return nil, e
	}
	first := Entry{At: p.CreatedAt, Action: "proposed", Object: self, Inputs: []record.Ref{{Kind: "run", ID: p.Base.Run, SHA256: p.Base.RunSHA256}}, Outputs: []record.Ref{self}, Status: "proposed"}
	if p.Selection != nil {
		first.Evidence = append(first.Evidence, record.Ref{Kind: "selection", ID: p.Selection.ID, SHA256: p.Selection.SHA256})
	}
	if p.Judgment != nil {
		first.Evidence = append(first.Evidence, record.Ref{Kind: "judgment", ID: p.Judgment.ID, Version: p.Judgment.Version, SHA256: p.Judgment.SHA256})
	}
	out := []Entry{first}
	var origin baseline.Derivation // of the run in question. Nothing matches one that is lost
	if s.facts != nil && s.facts.Origin != nil {
		origin = *s.facts.Origin
	}
	mine := func(j *jobs.Job) bool {
		r := j.Receipt
		if s.run.ID == "" || r == nil {
			return s.run.ID == ""
		}
		if j.Kind == "preview" {
			return r.Version == origin.Preview.Version && r.PreviewSHA256 == origin.Preview.SHA256
		}
		return r.Run == s.run.ID && r.RunSHA256 == s.run.SHA256
	}
	list, e := records(d).Jobs("")
	if e != nil {
		return nil, e
	}
	last := map[string]string{} // when something was last recorded about a job
	events, e := d.Jobs().Read(&jobs.Cursor{})
	if e != nil && !errors.Is(e, jobs.ErrUnverified) {
		return nil, e
	}
	for _, x := range events {
		last[x.JobID] = x.At
	}
	for _, j := range list {
		if j.Proposal != p.ID || j.ContentSHA256 != p.ContentSHA256 || j.Kind != "preview" && j.Kind != "run" || !mine(j) {
			continue
		}
		x := ran(d, j, self)
		x.At = cmp.Or(x.At, last[j.ID])
		out = append(out, x)
	}
	if s.preview.ID != "" {
		out = append(out, Entry{At: p.CreatedAt, Action: "unverified", Object: s.preview, Inputs: []record.Ref{self}, Status: record.Unknown,
			Reason: fmt.Sprintf("来源未知：本工作区没有运行所记的预览 %d，或同号预览的内容不同", s.preview.Version)})
	}
	status := &branch.ProposalState{}
	if s.run.ID == "" || origin.Authorization != "" {
		status, e = d.ProposalStatus(p.ID)
	}
	if errors.Is(e, branch.ErrStale) || errors.Is(e, branch.ErrConflict) {
		// Work that an authorization was used for is lost. What is on record is
		// still worth telling, but not how it was authorized.
		out = append(out, Entry{At: p.CreatedAt, Action: "unverified", Object: self, Reason: "授权与工作记录无法核对：" + e.Error(), Status: record.Unknown})
		status, e = &branch.ProposalState{}, nil
	}
	if e != nil {
		return nil, e
	}
	for _, x := range status.Authorizations {
		if s.run.ID != "" && x.ID != origin.Authorization {
			continue
		}
		a, e := d.Authorization(x.ID)
		if e != nil {
			return nil, e
		}
		ref, e := d.Pin(record.Ref{Kind: "authorization", ID: x.ID})
		if e != nil {
			return nil, e
		}
		out = append(out, Entry{At: a.At, Action: "authorized", Object: ref, DecidedBy: x.By, Reason: a.Note, Status: fmt.Sprintf("%d/%d", x.Used, x.Limit),
			Inputs: []record.Ref{self, {Kind: "preview", ID: p.ID, Version: x.Version, SHA256: x.PreviewSHA256}}, Outputs: []record.Ref{ref}})
	}
	for i := range out {
		out[i].ProposedBy, out[i].Reason = p.CreatedBy, cmp.Or(out[i].Reason, p.Reason)
		for _, list := range []*[]record.Ref{&out[i].Inputs, &out[i].Outputs, &out[i].Evidence} {
			if *list == nil {
				*list = []record.Ref{}
			}
		}
	}
	return out, nil
}

// foreign is all that can be told about a run that was made from a proposal of
// another workspace, also if this one has a proposal of the same name.
func foreign(d *branch.Dispatcher, s subject) ([]Entry, error) {
	by, e := d.Executor(s.run.ID)
	x := s.facts.Origin
	return []Entry{{At: s.facts.Ended, Action: "unverified", Object: s.run, ProposedBy: record.Unknown, ExecutedBy: by, Run: s.run.ID, Status: record.Unknown,
		Inputs: []record.Ref{{Kind: "run", ID: x.BaseRun, SHA256: x.BaseRunSHA256}}, Outputs: []record.Ref{s.run}, Evidence: []record.Ref{},
		Reason: fmt.Sprintf("来源未知：本工作区没有运行所记的提案 %s，或同名提案的内容不同", x.Proposal)}}, e
}

// records reads the jobs as they are on record. A result that was used again and
// cannot be checked any more is for the reader to judge, and hides nothing else.
func records(d *branch.Dispatcher) *jobs.Store { return &jobs.Store{Root: d.Workspace()} }

// reused reports whether a job took a result that can still be checked against
// the job that computed it.
func reused(d *branch.Dispatcher, j *jobs.Job) bool {
	if j.Exec != "exited" || j.Outcome != "succeeded" || j.Receipt == nil {
		return false
	}
	_, e := d.Jobs().Get(j.ID)
	return e == nil
}

// ran tells what became of a job, as far as there is evidence. Work that never
// started was only asked for, and a result that was used again was computed by the
// job that it came from. Of anything else nobody is said to have done it.
func ran(d *branch.Dispatcher, j *jobs.Job, proposal record.Ref) Entry {
	x := Entry{At: cmp.Or(j.Ended, j.Began), Object: record.Ref{Kind: "job", ID: j.ID}, JobID: j.ID, Status: cmp.Or(j.Outcome, state(j)), Reason: j.Note, Inputs: []record.Ref{proposal}}
	switch {
	case j.NeverRan() || j.Unstarted() || j.Exec == "intent":
		x.Action = "requested"
		return x
	case j.ReuseFrom != "" && reused(d, j):
		x.Action, x.ReusedFrom = "reused", j.ReuseFrom
	case j.ReuseFrom == "" && (j.Executed || j.Receipt != nil):
		x.Action, x.ExecutedBy = map[string]string{"preview": "previewed", "run": "ran"}[j.Kind], j.Executor
	default:
		x.Action, x.Reason = "unverified", cmp.Or(j.Note, "没有证据表明它执行过，或重用的结果已无法核对")
		return x
	}
	if r := j.Receipt; r != nil && r.Run != "" {
		x.Run = r.Run
		x.Outputs = []record.Ref{{Kind: "run", ID: r.Run, SHA256: r.RunSHA256}}
	} else if r != nil && r.Version > 0 {
		x.Outputs = []record.Ref{{Kind: "preview", ID: j.Proposal, Version: r.Version, SHA256: r.PreviewSHA256}}
	}
	return x
}
