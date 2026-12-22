package branch

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// Decide records one decision of the researcher. plan runs under dispatch.lock,
// after everything that was interrupted has been settled, and returns all that
// the decision writes. Work that the decision holds is asked to stop before the
// lock is released.
func (d *Dispatcher) Decide(request string, input any, plan func(*Dispatcher) (*decisions.Intent, error)) (*decisions.Decision, error) {
	var planned *decisions.Intent
	return indexed(d, "decision", request, input, operation[decisions.Decision]{
		plan: func(r *httpIndex) (e error) {
			if planned, e = d.newDecision(request, r, plan); e != nil {
				return e
			}
			r.ID, r.Planned = planned.Decision.ID, []string{}
			for _, f := range planned.Files {
				r.Planned = append(r.Planned, f.Path)
			}
			return nil
		},
		file: func(r httpIndex) string { return decisions.Path(r.ID) },
		load: func(r httpIndex) (*decisions.Decision, error) { return decisions.Load(d.work, r.ID) },
		publish: func(d *Dispatcher, r httpIndex) (*decisions.Decision, error) {
			if planned == nil {
				in, e := plan(d)
				if e != nil {
					return nil, e
				}
				planned = in
			}
			return &planned.Decision, d.commit("decision", r, planned, planned.Decision)
		},
		done: d.closed,
	})
}

// newDecision refuses a request that already led to a decision of another kind.
func (d *Dispatcher) newDecision(request string, r *httpIndex, plan func(*Dispatcher) (*decisions.Intent, error)) (*decisions.Intent, error) {
	if known, e := decisions.Known(d.work, request); e != nil {
		return nil, e
	} else if known {
		return nil, ErrConflict
	}
	return plan(d)
}

func (d *Dispatcher) commit(kind string, r httpIndex, in *decisions.Intent, result any) error {
	r.Complete, r.ResultSHA256 = true, hash(encode(result))
	in.Index = &decisions.File{Path: "http-requests/" + kind + "/" + r.RequestID + ".json", Data: encode(r)}
	if e := decisions.Commit(d.work, in, d.stage); e != nil || in.Decision.Hold == nil {
		return e
	}
	return d.store().StopHeldLocked()
}

// closed is called when the request index is complete as well.
func (d *Dispatcher) closed() error {
	if e := d.stage("decision-indexed"); e != nil {
		return e
	}
	return decisions.Close(d.work)
}

// stage is a fault point that callers in other packages reach through Configure.
func (d *Dispatcher) stage(name string) error {
	if d.interrupt == nil {
		if fault := d.store().Fault; fault != nil {
			return fault(name)
		}
	}
	return d.httpStage(name)
}

// PlanAdoption checks an adoption and returns the decision that records it. The
// caller holds dispatch.lock.
func (d *Dispatcher) PlanAdoption(identity, request, proposal, run, by string) (*Adoption, *decisions.Intent, error) {
	a, e := d.adopt(identity, proposal, run, by)
	if e != nil {
		return nil, nil, e
	}
	a.DecisionRequestID = request
	x, e := d.adoptionRecord(a, request)
	if e != nil {
		return nil, nil, e
	}
	if x.Seen, e = decisions.See(d.work, a.Study); e != nil {
		return nil, nil, e
	}
	in := decisions.NewIntent(x)
	in.Add("adoptions/"+a.ID+".json", encode(a))
	return a, in, nil
}

func (d *Dispatcher) adoptionRecord(a *Adoption, request string) (decisions.Decision, error) {
	x := decisions.Decision{RequestID: request, Kind: decisions.AdoptException, Study: decisions.Study{ID: a.Study, Synthetic: a.Synthetic}, At: a.At, Entry: decisions.EntryLegacy, DecidedBy: a.By, Reason: a.Reason,
		Exception: &decisions.Exception{Proposal: a.Proposal, Run: a.Run},
		Inputs:    []decisions.Ref{{Kind: "run", ID: a.Run, SHA256: a.RunSHA256}},
		Outputs:   []decisions.Ref{{Kind: "adoption", ID: a.ID, SHA256: hash(encode(a))}}}
	p, e := d.Proposal(a.Proposal)
	if e != nil {
		return x, e
	}
	x.ProposedBy = p.CreatedBy
	if x.ExecutedBy, e = d.Executor(a.Run); e != nil {
		return x, e
	}
	refs := []*Reference{p.Selection, p.Judgment}
	for i, kind := range []string{"selection", "judgment"} {
		if refs[i] != nil {
			x.Evidence = append(x.Evidence, decisions.Ref{Kind: kind, ID: refs[i].ID, Version: refs[i].Version, SHA256: refs[i].SHA256})
		}
	}
	in, e := d.Pin(decisions.Ref{Kind: "proposal", ID: p.ID})
	x.Inputs = append(x.Inputs, in)
	return x, e
}

// Executor returns the identity that a derived run was dispatched under. Work
// from before the job log was always local. A run that nobody derived has none.
func (d *Dispatcher) Executor(run string) (string, error) {
	x, e := d.origin(run)
	if e != nil || x == nil {
		return "", e
	}
	j, e := d.store().Get(jobs.ID(x.RequestID))
	if errors.Is(e, os.ErrNotExist) {
		return policy.Local(), nil
	}
	if e != nil {
		return "", e
	}
	return j.Executor, nil
}

func (d *Dispatcher) origin(run string) (*baseline.Derivation, error) {
	if !valid(run) {
		return nil, ErrInvalid
	}
	raw, e := readFile(d.runs, run+"/run.json")
	if e != nil {
		return nil, e
	}
	var x baseline.Record
	if json.Unmarshal(raw, &x) != nil {
		return nil, ErrStale
	}
	return x.Derivation, nil
}

// Pin completes a reference with the digest of the file that it names. A digest
// that is given has to match. The files of jobs and tasks go on changing.
func (d *Dispatcher) Pin(ref decisions.Ref) (decisions.Ref, error) {
	name, e := ref.Path()
	if e != nil {
		return ref, e
	}
	root := d.work
	if ref.Kind == "run" {
		root, name = d.runs, strings.TrimPrefix(name, "runs/")
	}
	raw, e := readFile(root, name)
	if e != nil {
		return ref, e
	}
	if ref.Kind == "job" || ref.Kind == "task" {
		ref.SHA256 = ""
		return ref, nil
	}
	if ref.SHA256 != "" && ref.SHA256 != hash(raw) {
		return ref, ErrStale
	}
	ref.SHA256 = hash(raw)
	return ref, nil
}

// migrate gives the adoptions from before decisions existed one each. Nobody
// recorded what had been seen, so that stays open.
func (d *Dispatcher) migrate() error {
	files, e := list(d.work, "adoptions")
	if e != nil {
		return e
	}
	for _, file := range files {
		a, e := readJSON[Adoption](d.work, "adoptions/"+file)
		if e != nil || a.ID+".json" != file || a.DecisionRequestID != "" {
			continue // whoever reads the adoptions reports damage
		}
		request := "migrated-" + a.ID
		if known, e := decisions.Known(d.work, request); e != nil {
			return e
		} else if known {
			continue
		}
		x, e := d.adoptionRecord(a, request)
		if e != nil {
			continue // its proposal or its run is lost, so there is nothing to decide on
		}
		x.Entry = decisions.EntryMigrated
		if e = decisions.Commit(d.work, decisions.NewIntent(x), d.stage); errors.Is(e, decisions.ErrDamaged) {
			return nil // new work is refused until the damage is gone
		} else if e != nil {
			return e
		}
		if e = decisions.Close(d.work); e != nil {
			return e
		}
	}
	return nil
}

// withdrawn returns what ended the decision of an adoption. ok is false while
// the decision of a new adoption is not recorded yet.
func (a *Adoption) withdrawn(log decisions.Log) (by string, ok bool) {
	request := a.DecisionRequestID
	if request == "" {
		return log.WithdrawnBy(decisions.ID("migrated-" + a.ID)), true
	}
	id := decisions.ID(request)
	return log.WithdrawnBy(id), log.Find(id) != nil
}

// AdoptionState is an adoption with the withdrawal that ended it, if any.
type AdoptionState struct {
	Adoption
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

// Effective reports whether an adoption applies. One with a conflict never did.
func (a AdoptionState) Effective() bool { return a.Status == "adopted" && a.WithdrawnBy == "" }

// AdoptionHistory lists every adoption that was decided, also the withdrawn.
func (d *Dispatcher) AdoptionHistory() ([]AdoptionState, error) {
	files, e := list(d.work, "adoptions")
	if e != nil {
		return nil, e
	}
	log, e := decisions.All(d.work)
	if e != nil {
		return nil, errors.Join(ErrStale, e)
	}
	out := []AdoptionState{}
	for _, file := range files {
		a, e := readJSON[Adoption](d.work, "adoptions/"+file)
		if e != nil || a.ID+".json" != file || a.Schema != "ariadne.adoption/v1" {
			return nil, ErrStale
		}
		if by, ok := a.withdrawn(log); ok {
			out = append(out, AdoptionState{*a, by})
		}
	}
	return out, nil
}

// Claim identifies what a proposal asks for, whoever asks and why. A deferral or
// a rejection keeps it.
func (p *Proposal) Claim() string {
	changes := slices.Clone(p.Changes)
	for i := range changes {
		for _, keys := range []*[]string{&changes[i].Base, &changes[i].Add, &changes[i].Remove} {
			*keys = slices.Sorted(slices.Values(*keys))
		}
	}
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Lever, b.Lever) })
	return canonical(struct {
		Base    string
		Changes []Change
		Scope   string
		Code    *Code
	}{p.Base.RunSHA256, changes, p.Scope, p.Code})
}

// PriorDecision is an earlier deferral or rejection of the same claim.
type PriorDecision struct {
	decisions.Decision
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

func (d *Dispatcher) prior(p *Proposal) ([]PriorDecision, error) {
	log, e := decisions.All(d.work)
	if e != nil {
		return nil, e
	}
	var out []PriorDecision
	for _, x := range log {
		if x.Hold != nil && x.Hold.ClaimSHA256 == p.Claim() {
			out = append(out, PriorDecision{x, log.WithdrawnBy(x.ID)})
		}
	}
	return out, nil
}

// Transact runs fn under dispatch.lock after recovery, for a reader that needs
// everything to stand still.
func (d *Dispatcher) Transact(fn func(*Dispatcher) error) error {
	_, e := transaction(d, func(d *Dispatcher, _ conflicts) (*struct{}, error) { return nil, fn(d) })
	return e
}

// Workspace is the open workspace directory.
func (d *Dispatcher) Workspace() *os.Root { return d.work }

// Facts are what a decision needs to know about a run.
type Facts struct {
	Base
	Study  decisions.Study
	Origin *baseline.Derivation
	data   *baseData
}

// Facts loads a run as it is on record.
func (d *Dispatcher) Facts(run string) (*Facts, error) {
	b, e := d.pastBase(run)
	if e != nil {
		return nil, e
	}
	return &Facts{b.Base, decisions.Study{ID: b.decl.Study.ID, Synthetic: b.decl.Synthetic}, b.origin, b}, nil
}

// Fit reports whether new work may start from a run.
func (d *Dispatcher) Fit(f *Facts) error { return d.fit(f.data) }

// Member returns a column of the membership table, such as unit or group.
func (f *Facts) Member(key, column string) string { return f.data.member(key, column) }

// Product returns the product that a unit belongs to.
func (f *Facts) Product(unit string) string { return f.data.product(unit) }

// Baseline returns the newest run on branch base that was not derived. It is the
// mainline until the researcher chooses one.
func (d *Dispatcher) Baseline(study decisions.Study) (*Facts, error) {
	f, e := d.runs.Open(".")
	if e != nil {
		return nil, e
	}
	names, e := f.Readdirnames(-1)
	f.Close()
	if e != nil {
		return nil, e
	}
	var found []baseline.Record
	for _, name := range names {
		var x baseline.Record
		raw, e := readFile(d.runs, name+"/run.json")
		if !valid(name) || e != nil || json.Unmarshal(raw, &x) != nil || x.RunID != name || x.Derivation != nil || x.Status != "succeeded" {
			continue
		}
		found = append(found, x)
	}
	slices.SortFunc(found, func(a, b baseline.Record) int {
		x, _ := time.Parse(time.RFC3339Nano, a.StartedAt)
		y, _ := time.Parse(time.RFC3339Nano, b.StartedAt)
		return cmp.Or(y.Compare(x), strings.Compare(b.RunID, a.RunID))
	})
	for _, x := range found {
		if b, e := d.Facts(x.RunID); e == nil && b.Branch == "base" && b.Study == study && d.Fit(b) == nil {
			return b, nil
		}
	}
	return nil, os.ErrNotExist
}
