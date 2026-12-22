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
	At         string       `json:"at"`
	Action     string       `json:"action"` // proposed, previewed, authorized, ran, or the kind of a decision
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
	Seen       *record.Seen `json:"seen"`
	Entry      string       `json:"entry,omitempty"`
	// WithdrawnBy is the withdrawal of a decision, if any.
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

// subject is what an object leads to.
type subject struct {
	run, proposal string
	refs          []record.Ref // that name the object itself
}

// History joins the records about one object, oldest first. The object is
// written as kind:id. For a note the id is study/branch/node, and for a mainline
// it is the study.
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
	out := []Entry{}
	if s.proposal != "" {
		if out, e = work(d, s); e != nil {
			return nil, e
		}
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
	switch kind {
	case "run":
		if _, e := d.Pin(record.Ref{Kind: kind, ID: id}); e != nil {
			return s, e
		}
		f, e := d.Facts(id)
		if e != nil {
			return s, e
		}
		if s.run = id; f.Origin != nil {
			s.proposal = f.Origin.Proposal
		}
	case "proposal":
		s.proposal = id
	case "adoption":
		a, e := adoption(d, id)
		if e != nil {
			return s, e
		}
		s.run, s.proposal = a.Run, a.Proposal
	case "job":
		j, e := d.Jobs().Get(id)
		if e != nil {
			return s, e
		}
		if s.proposal = j.Proposal; j.Receipt != nil {
			s.run = j.Receipt.Run
		}
	case "decision":
		x := log.Find(id)
		if x == nil {
			return s, os.ErrNotExist
		}
		if x.Exception != nil {
			s.run, s.proposal = x.Exception.Run, x.Exception.Proposal
		}
	case "note", "mainline":
		dir := map[string]string{"note": "notes/", "mainline": "mainline/"}[kind] + id + "/"
		ref := record.Ref{Kind: kind, File: dir + "v1.json", Version: 1}
		if _, e := ref.Path(); e != nil || strings.Count(id, "/") != map[string]int{"note": 2}[kind] {
			return s, branch.ErrInvalid
		}
		s.refs = []record.Ref{ref}
	default:
		return s, fmt.Errorf("%w：%s", branch.ErrInvalid, kind)
	}
	if s.run != "" {
		s.refs = append(s.refs, record.Ref{Kind: "run", ID: s.run})
	} else if s.proposal != "" {
		s.refs = append(s.refs, record.Ref{Kind: "proposal", ID: s.proposal})
	}
	return s, nil
}

// touches reports whether a decision rests on the object, produced it or was
// made about it.
func (s subject) touches(x record.Decision) bool {
	refs := append(slices.Concat(x.Inputs, x.Outputs), record.Ref{Kind: "decision", ID: x.ID})
	if x.Hold != nil && x.Hold.Target.ID == s.proposal && s.proposal != "" {
		return true
	}
	// The proposal of an earlier adoption can be lost.
	if x.Exception != nil && x.Exception.Proposal == s.proposal && (s.run == "" || s.run == x.Exception.Run) {
		return true
	}
	return slices.ContainsFunc(refs, func(a record.Ref) bool {
		return slices.ContainsFunc(s.refs, func(b record.Ref) bool {
			if a.Kind != b.Kind || a.ID != b.ID {
				return false
			}
			return a.File == "" && b.File == "" || a.File != "" && b.File != "" && sameFile(a, b)
		})
	})
}

// work tells how a proposal became a result. For one run it only takes what that
// run rests on: its preview, its authorization and its own job.
func work(d *branch.Dispatcher, s subject) ([]Entry, error) {
	p, e := d.Proposal(s.proposal)
	if errors.Is(e, os.ErrNotExist) {
		return []Entry{}, nil // the run was made in another workspace
	}
	if e != nil {
		return nil, e
	}
	self, e := d.Pin(record.Ref{Kind: "proposal", ID: p.ID})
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
	digest := ""
	if s.run != "" {
		if _, e = d.Pin(record.Ref{Kind: "run", ID: s.run}); e == nil {
			f, e := d.Facts(s.run)
			if e != nil {
				return nil, e
			}
			if digest = f.RunSHA256; f.Origin != nil {
				origin = *f.Origin
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	mine := func(j *jobs.Job) bool {
		r := j.Receipt
		if s.run == "" || r == nil {
			return s.run == ""
		}
		if j.Kind == "preview" {
			return r.Version == origin.Preview.Version && r.PreviewSHA256 == origin.Preview.SHA256
		}
		return r.Run == s.run && (digest == "" || r.RunSHA256 == digest)
	}
	list, e := d.Jobs().Jobs("")
	if e != nil {
		return nil, e
	}
	for _, j := range list {
		if j.Proposal != p.ID || j.Kind != "preview" && j.Kind != "run" || !mine(j) {
			continue
		}
		out = append(out, ran(j, self))
	}
	status := &branch.ProposalState{}
	if s.run == "" || origin.Authorization != "" {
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
		if s.run != "" && x.ID != origin.Authorization {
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

func ran(j *jobs.Job, proposal record.Ref) Entry {
	x := Entry{At: cmp.Or(j.Ended, j.Began), Action: map[string]string{"preview": "previewed", "run": "ran"}[j.Kind], Object: record.Ref{Kind: "job", ID: j.ID}, ExecutedBy: j.Executor, JobID: j.ID, Status: cmp.Or(j.Outcome, state(j)), Reason: j.Note, Inputs: []record.Ref{proposal}}
	if r := j.Receipt; r != nil && r.Run != "" {
		x.Run = r.Run
		x.Outputs = []record.Ref{{Kind: "run", ID: r.Run, SHA256: r.RunSHA256}}
	} else if r != nil && r.Version > 0 {
		x.Outputs = []record.Ref{{Kind: "preview", ID: j.Proposal, Version: r.Version, SHA256: r.PreviewSHA256}}
	}
	return x
}
