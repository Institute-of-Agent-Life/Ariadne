package branch

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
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
			if e = d.unclaimed("decision", request); e != nil {
				return e
			}
			if planned, e = plan(d); e != nil {
				return e
			}
			r.ID, r.Planned = planned.Decision.ID, []string{}
			for _, f := range planned.Files {
				r.Planned = append(r.Planned, f.Path)
			}
			return nil
		},
		file: func(r httpIndex) string { return decisions.Path(r.ID) },
		load: func(httpIndex) (*decisions.Decision, error) { return d.promised("decision", request) },
		publish: func(d *Dispatcher, r *httpIndex) (*decisions.Decision, error) {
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

// migrated precedes the id of an adoption from before decisions existed in the
// request of its decision.
const migrated = "migrated-"

// unclaimed refuses a request id that another entry holds, even if it got no
// further than its index there, and one that led to a decision already. The
// caller holds dispatch.lock and has written nothing for the request yet.
func (d *Dispatcher) unclaimed(kind, request string) error {
	if strings.HasPrefix(request, migrated) {
		return ErrConflict
	}
	for _, other := range []string{"decision", "adoption"} {
		if other == kind {
			continue
		}
		if _, e := d.work.Lstat(decisions.IndexFile(other, request)); e == nil {
			return ErrConflict
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	known, e := decisions.Known(d.work, request)
	if known {
		return ErrConflict
	}
	return e
}

// promised returns the decision that a request led to through one entry. Reading
// it compares it with the index of that entry too.
func (d *Dispatcher) promised(kind, request string) (*decisions.Decision, error) {
	x, e := decisions.Load(d.work, decisions.ID(request))
	if errors.Is(e, os.ErrNotExist) || e == nil && (x.Entry == decisions.EntryLegacy) != (kind == "adoption") {
		return nil, ErrConflict
	}
	return x, e
}

func (d *Dispatcher) commit(kind string, r *httpIndex, in *decisions.Intent, result any) error {
	// This request may go on from an index that was left alone for a while.
	if e := d.unclaimed(kind, r.RequestID); e != nil {
		return e
	}
	if kind == "adoption" {
		r.Decision = hash(encode(in.Decision))
	}
	done := *r
	done.Complete, done.ResultSHA256 = true, hash(encode(result))
	in.Index = &decisions.File{Path: decisions.IndexFile(kind, r.RequestID), Data: encode(done)}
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
	data := encode(a)
	x, e := d.adoptionRecord(a, hash(data), request, decisions.EntryLegacy)
	if e != nil {
		return nil, nil, e
	}
	if x.Seen, e = decisions.See(d.work, decisions.Study{ID: a.Study, Synthetic: a.Synthetic}); e != nil {
		return nil, nil, e
	}
	in := decisions.NewIntent(x)
	in.Add("adoptions/"+a.ID+".json", data)
	return a, in, nil
}

// adoptionRecord describes an adoption as a decision. What an earlier adoption
// rested on can be gone. Its own file is enough, and the rest is not known.
func (d *Dispatcher) adoptionRecord(a *Adoption, digest, request, entry string) (decisions.Decision, error) {
	x := decisions.Decision{RequestID: request, Kind: decisions.AdoptException, Study: decisions.Study{ID: a.Study, Synthetic: a.Synthetic}, At: a.At, Entry: entry, DecidedBy: a.By, Reason: a.Reason,
		ProposedBy: decisions.Unknown,
		Exception:  &decisions.Exception{Proposal: a.Proposal, Run: a.Run},
		Inputs:     []decisions.Ref{{Kind: "run", ID: a.Run, SHA256: a.RunSHA256}},
		Outputs:    []decisions.Ref{{Kind: "adoption", ID: a.ID, SHA256: digest}}}
	lost := func(e error) bool {
		var io *fs.PathError
		return e != nil && entry == decisions.EntryMigrated && (errors.Is(e, os.ErrNotExist) || !errors.As(e, &io))
	}
	by := ""
	var made *baseline.Derivation
	_, e := d.Pin(x.Inputs[0])
	if e == nil {
		by, e = d.Executor(a.Run)
	}
	if e == nil {
		made, _, e = d.origin(a.Run)
	}
	if e != nil && !lost(e) {
		return x, e
	}
	x.ExecutedBy = cmp.Or(by, decisions.Unknown)
	if made == nil || made.Proposal != a.Proposal {
		return x, nil // only the run tells which proposal of that name it was
	}
	p, _, e := d.Source(made)
	if e != nil && !lost(e) {
		return x, e
	}
	if p == nil || p.Reason != a.Reason || p.Scope != a.Scope || !reflect.DeepEqual(p.Changes, a.Changes) {
		return x, nil // another proposal of that name is not the one adopted
	}
	x.ProposedBy, x.Evidence = p.CreatedBy, []decisions.Ref{}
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

// Executor returns the identity that a run was dispatched under. A run that
// nobody derived has none. It is decisions.Unknown unless this workspace has the
// record of the dispatch, and that record names this very run.
func (d *Dispatcher) Executor(run string) (string, error) {
	x, digest, e := d.origin(run)
	if e != nil || x == nil {
		return "", e
	}
	j, e := d.store().Get(jobs.ID(x.RequestID))
	if e == nil {
		if r := j.Receipt; j.Kind == "run" && r != nil && r.Run == run && r.RunSHA256 == digest {
			return cmp.Or(j.Executor, decisions.Unknown), nil
		}
		return decisions.Unknown, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	// Work from before the job log was always local. Its registration is in
	// another form, and the count of the authorization names its run.
	b, e := readJSON[Binding](d.work, Binding{RequestID: x.RequestID}.registration())
	if e != nil || !b.matches(x) {
		return decisions.Unknown, nil
	}
	if raw, e := readFile(d.work, b.registration()); e != nil || string(raw) != string(encode(b)) {
		return decisions.Unknown, nil
	}
	use, e := readJSON[Reservation](d.work, b.use())
	if e != nil || use.Binding != *b || use.Result == nil || use.Result.Run != run || use.Result.RunSHA256 != digest {
		return decisions.Unknown, nil
	}
	return policy.Local(), nil
}

// origin returns how a run was derived, and the digest of its record.
func (d *Dispatcher) origin(run string) (*baseline.Derivation, string, error) {
	if !valid(run) {
		return nil, "", ErrInvalid
	}
	raw, e := readFile(d.runs, run+"/run.json")
	if e != nil {
		return nil, "", e
	}
	var x baseline.Record
	if json.Unmarshal(raw, &x) != nil {
		return nil, "", ErrStale
	}
	return x.Derivation, hash(raw), nil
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

// adoption reads one adoption and the digest of its file.
func (d *Dispatcher) adoption(file string) (*Adoption, string, error) {
	a, e := readJSON[Adoption](d.work, "adoptions/"+file)
	if e != nil || a.ID+".json" != file || a.Schema != "ariadne.adoption/v1" || !a.identified() {
		return nil, "", fmt.Errorf("%w：%w：采纳记录 %s", ErrStale, decisions.ErrDamaged, file)
	}
	return a, hash(encode(a)), nil
}

// identified reports whether the file alone tells who adopted what, where and
// when.
func (a *Adoption) identified() bool {
	_, e := time.Parse(time.RFC3339Nano, a.At)
	sum, bad := hex.DecodeString(a.RunSHA256)
	return e == nil && bad == nil && len(sum) == sha256.Size && valid(a.ID) && valid(a.Study) && valid(a.Proposal) && valid(a.Run) && strings.TrimSpace(a.By) != "" && slices.Contains([]string{"adopted", "undetermined"}, a.Status)
}

// migrate gives the adoptions from before decisions existed one each. Nobody
// recorded what had been seen, so that stays open.
func (d *Dispatcher) migrate() error {
	log, e := decisions.All(d.work)
	if errors.Is(e, decisions.ErrDamaged) {
		return nil // new work is refused until the damage is gone
	} else if e != nil {
		return e
	}
	files, e := list(d.work, "adoptions")
	if e != nil {
		return e
	}
	for _, file := range files {
		a, digest, e := d.adoption(file)
		if e != nil || a.DecisionRequestID != "" || log.Made("adoption", a.ID) != nil {
			continue // whoever reads the adoptions reports damage
		}
		x, e := d.adoptionRecord(a, digest, migrated+a.ID, decisions.EntryMigrated)
		if e != nil {
			return e
		}
		if e = decisions.Commit(d.work, decisions.NewIntent(x), d.stage); errors.Is(e, decisions.ErrDamaged) {
			return nil
		} else if e != nil {
			return e
		}
		if e = decisions.Close(d.work); e != nil {
			return e
		}
	}
	return nil
}

// AdoptionState is an adoption with the withdrawal that ended it, if any.
type AdoptionState struct {
	Adoption
	WithdrawnBy string `json:"withdrawn_by,omitempty"`
}

// Effective reports whether an adoption applies. One with a conflict never did.
func (a AdoptionState) Effective() bool { return a.Status == "adopted" && a.WithdrawnBy == "" }

// AdoptionHistory lists every adoption that was decided, also the withdrawn. It
// does not need dispatch.lock.
func (d *Dispatcher) AdoptionHistory() ([]AdoptionState, error) {
	log, e := decisions.All(d.work)
	if e != nil {
		return nil, errors.Join(ErrStale, e)
	}
	files, e := list(d.work, "adoptions")
	if e != nil {
		return nil, e
	}
	out := []AdoptionState{}
	for _, file := range files {
		a, _, e := d.adoption(file)
		if e != nil {
			return nil, e
		}
		x := log.Made("adoption", a.ID)
		if x == nil && a.DecisionRequestID != "" {
			if open, e := d.unfinished(a.DecisionRequestID); e != nil {
				return nil, e
			} else if open {
				continue
			}
			// It can have been finished since the log was read.
			if log, e = decisions.All(d.work); e != nil {
				return nil, errors.Join(ErrStale, e)
			}
			if x = log.Made("adoption", a.ID); x == nil {
				return nil, fmt.Errorf("%w：%w：采纳 %s 没有决定", ErrStale, decisions.ErrDamaged, a.ID)
			}
		}
		state := AdoptionState{Adoption: *a}
		if x != nil {
			state.WithdrawnBy = log.WithdrawnBy(x.ID)
		}
		out = append(out, state)
	}
	return out, nil
}

// unfinished reports whether the decision of a request is being written, or was
// cut off and will be completed by the next holder of dispatch.lock.
func (d *Dispatcher) unfinished(request string) (bool, error) {
	open, e := decisions.Unfinished(d.work)
	if e == nil && open == request {
		_, e = decisions.Promised(d.work, request)
	}
	if e != nil {
		return false, errors.Join(ErrStale, e)
	}
	return open == request, nil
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
	Ended  string // when the run did
	Origin *baseline.Derivation
	data   *baseData
}

// Facts loads a run as it is on record.
func (d *Dispatcher) Facts(run string) (*Facts, error) {
	b, e := d.pastBase(run)
	if e != nil {
		return nil, e
	}
	return &Facts{b.Base, decisions.Study{ID: b.decl.Study.ID, Synthetic: b.decl.Synthetic}, b.ended, b.origin, b}, nil
}

// Source returns the proposal and the preview that a run was made from. Names are
// not enough: workspaces that share an archive can give the same one to different
// proposals. What this workspace does not have, as the run pins it, is nil.
func (d *Dispatcher) Source(x *baseline.Derivation) (*Proposal, *Preview, error) {
	p, e := d.Proposal(x.Proposal)
	if errors.Is(e, os.ErrNotExist) || e == nil && p.ContentSHA256 != x.ContentSHA256 {
		return nil, nil, nil
	}
	if e != nil {
		return nil, nil, e
	}
	v, e := d.PreviewOf(p, x.Preview.Version, x.Preview.SHA256)
	return p, v, e
}

// PreviewOf returns a preview that was made of this very proposal, or nil if this
// workspace has none under that version. If a digest is on record it has to match.
func (d *Dispatcher) PreviewOf(p *Proposal, version int, digest string) (*Preview, error) {
	v, e := d.ReadPreview(p.ID, version)
	if errors.Is(e, os.ErrNotExist) || e == nil && (v.ContentSHA256 != p.ContentSHA256 || digest != "" && hash(encode(v)) != digest) {
		return nil, nil
	}
	return v, e
}

// Fit reports whether new work may start from a run.
func (d *Dispatcher) Fit(f *Facts) error { return d.fit(f.data) }

// Member returns a column of the membership table, such as unit or group.
func (f *Facts) Member(key, column string) string { return f.data.member(key, column) }

// Reaches lists what a proposal can alter in this run, and whether the declared
// flow leads from the change to an estimate. With other inputs it is what the
// preview shows. For any other change it is empty if there is no such way.
func (f *Facts) Reaches(p *Proposal, v *Preview) ([]Reached, bool) {
	out := f.data.reachedBy(p, v)
	if p.Scope == scopeInputs && v != nil {
		out = slices.DeleteFunc(out, func(x Reached) bool {
			return !slices.ContainsFunc(v.Downstream, func(d Downstream) bool { return d.ID == x.ID })
		})
	}
	linked := estimates(out)
	if !linked && p.Scope != scopeInputs {
		out = nil
	}
	return out, linked
}
func estimates(list []Reached) bool {
	return slices.ContainsFunc(list, func(x Reached) bool { return x.Kind == "estimate" })
}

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
