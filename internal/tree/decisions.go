package tree

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// decisions reads the log and the mainlines that it chose. If the log as a whole
// does not hold together, what is sound in it still counts, and each record that
// is not is a problem.
func (x *reading) decisions() Part {
	p := Part{Source: Decisions}
	root := x.Dispatcher.Workspace()
	var e error
	// A mainline is there a moment before the decision that chose it.
	patiently(func() error {
		if x.log, e = record.All(root); e != nil {
			return e
		}
		x.chosen, x.lost = decision.Chosen(root, x.log, x.study)
		return x.lost
	})
	if e != nil {
		if !errors.Is(e, record.ErrDamaged) {
			p.Unreadable = e.Error()
			return p
		}
		p.damaged("decisions", nil, e)
		x.log = x.sound(&p)
		x.chosen, x.lost = decision.Chosen(root, x.log, x.study)
	}
	if x.lost != nil {
		p.damaged("mainline", nil, x.lost)
	}
	for _, d := range x.log {
		for _, k := range concerned(d) {
			x.tell(k, d.Study)
		}
	}
	return p
}

func (x *reading) sound(p *Part) record.Log {
	list, e := x.names("decisions")
	if e != nil {
		p.damaged("decisions", nil, e)
	}
	var out record.Log
	for _, name := range list {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok {
			continue
		}
		if d, e := record.Load(x.Dispatcher.Workspace(), id); e == nil {
			out = append(out, *d)
		} else {
			p.damaged("decisions/"+id, nil, e)
		}
	}
	slices.SortFunc(out, func(a, b record.Decision) int {
		if before(a.At, b.At) {
			return -1
		} else if before(b.At, a.At) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// concerned lists the nodes that a decision itself names.
func concerned(d record.Decision) []Key {
	switch {
	case d.Exception != nil:
		return []Key{{Proposal, d.Exception.Proposal}, {Run, d.Exception.Run}}
	case d.Mainline != nil:
		return []Key{{Run, d.Mainline.Run}}
	case d.Hold != nil && d.Hold.Impact.Scope == "branch" && d.Hold.Impact.ID != d.Hold.Target.ID:
		return []Key{{Proposal, d.Hold.Target.ID}, {Branch, d.Hold.Impact.ID}}
	case d.Hold != nil:
		return []Key{{Proposal, d.Hold.Target.ID}}
	case d.Text != nil:
		return []Key{{Branch, d.Text.TargetNote.Branch}}
	}
	return nil
}

func (x *reading) decisionParts(p *Part) {
	log := x.log.Of(x.study)
	for _, d := range log {
		nodes := concerned(d)
		if d.Withdraw != nil {
			if of := log.Find(d.Withdraw.TargetDecision); of != nil {
				nodes = concerned(*of)
			}
		}
		p.Moments = append(p.Moments, Moment{Nodes: nodes, Event: Decision, By: d.DecidedBy, At: d.At, Object: Key{Decision, d.ID}})
	}
	x.adoptions(p, log)
	x.mainline(p, log)
	for _, d := range log.Effective() {
		for _, r := range slices.Concat(d.Inputs, d.Evidence) {
			p.Cited = append(p.Cited, x.ref(r.Kind, r.ID, r.Version, r.SHA256))
		}
		if d.Hold == nil {
			continue
		}
		state := map[string]string{record.Reject: Rejected, record.Defer: Deferred}[d.Kind]
		for _, k := range concerned(d) {
			v := verdict(k, state, d)
			v.Reopen = d.Hold.ReopenCondition
			p.Verdicts = append(p.Verdicts, v)
		}
	}
	// A run puts what it was made from in a branch of the same name.
	for _, v := range p.Verdicts {
		if v.Node.Kind == Proposal && len(x.results[v.Node.ID]) > 0 {
			v.Node.Kind = Branch
			p.Verdicts = append(p.Verdicts, v)
		}
	}
}

func verdict(k Key, state string, d record.Decision) Verdict {
	return Verdict{Node: k, State: state, Reason: d.Reason, By: d.DecidedBy, At: d.At, Decision: d.ID}
}

// adoptions takes those that apply, also from before decisions existed. If their
// history cannot be read as a whole, the decisions that can be read stand for it.
func (x *reading) adoptions(p *Part, log record.Log) {
	all, e := x.Dispatcher.AdoptionHistory()
	if e != nil {
		if len(p.Problems) == 0 {
			p.damaged("adoptions", nil, e)
		}
		for _, d := range log.Effective() {
			if d.Exception != nil {
				for _, k := range concerned(d) {
					p.Verdicts = append(p.Verdicts, verdict(k, Adopted, d))
				}
			}
		}
		return
	}
	for _, a := range all {
		if a.Study != x.study.ID || a.Synthetic != x.study.Synthetic || !a.Effective() {
			continue
		}
		v := x.adopted(a, log)
		for _, v.Node = range []Key{{Proposal, a.Proposal}, {Run, a.Run}} {
			p.Verdicts = append(p.Verdicts, v)
		}
	}
}

func (x *reading) adopted(a branch.AdoptionState, log record.Log) Verdict {
	v := Verdict{State: Adopted, Reason: a.Reason, By: a.By, At: a.At}
	if d := log.Made("adoption", a.ID); d != nil {
		v = verdict(Key{}, Adopted, *d)
	}
	return v
}

// mainline marks the run that the study rests on now. Before the first choice
// that is one which the researcher never adopted.
func (x *reading) mainline(p *Part, log record.Log) {
	if x.lost != nil {
		return
	}
	run, e := x.implicit()
	var by *record.Decision
	if n := len(x.chosen); n > 0 {
		run = x.chosen[n-1].Run
		if !x.neverChosen() {
			by = log.Find(record.ID(x.chosen[n-1].DecisionRequestID))
		}
	}
	if e != nil {
		p.damaged("mainline", &Key{Kind: "mainline"}, e)
	}
	if run == "" {
		return
	}
	k := Key{Run, run}
	p.Facts = append(p.Facts, Fact{Key: k, Label: run, Mainline: true, Problem: "没有这个运行的记录"})
	if by != nil {
		p.Verdicts = append(p.Verdicts, verdict(k, Adopted, *by))
	}
}

// implicit finds what applies while nothing was chosen. An opened handoff has it
// on record from its sender.
func (x *reading) implicit() (string, error) {
	if len(x.chosen) > 0 {
		return "", nil
	}
	if errors.Is(jobs.Received(x.Dispatcher.Workspace()), jobs.ErrReceived) {
		now, _, e := decision.Mainlines(x.Dispatcher, x.study)
		return now.Run, e
	}
	f, e := x.Dispatcher.Baseline(x.study)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	} else if e != nil {
		return "", e
	}
	return f.Run, nil
}

// neverChosen says whether withdrawals led back to what applied before the first
// choice. That one was written down by the request of the first choice.
func (x *reading) neverChosen() bool {
	m := x.chosen[len(x.chosen)-1]
	for m.FromVersion > 0 && m.FromVersion < m.Version {
		m = x.chosen[m.FromVersion-1]
	}
	return m.Version == 1 && len(x.chosen) > 1 && x.chosen[1].DecisionRequestID == m.DecisionRequestID
}
