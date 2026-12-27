package branch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// ProposeIf makes the proposal of a published change of a model. A request that
// was answered gets the same receipt again, whatever cond would say now. Under
// the same id, another input is a conflict, also one about another base run.
func (d *Dispatcher) ProposeIf(input json.RawMessage, requestID string, cond func() error) (refs.Receipt, error) {
	var in Input
	if json.Unmarshal(input, &in) != nil || in.RequestID != "" {
		return refs.Receipt{}, ErrInvalid
	}
	in.RequestID = requestID
	p, e := locked(d, func() (*Proposal, error) {
		if p, e := d.answer(requestID, in.Base.Run); e != nil {
			return nil, e
		} else if p != nil {
			if !p.asked(in) {
				return nil, ErrConflict
			}
			return p, nil
		}
		if e := cond(); e != nil {
			return nil, e
		}
		b, e := d.base(in.Base.Run)
		if e != nil {
			return nil, e
		}
		return d.propose(in, b, false)
	})
	if e != nil {
		return refs.Receipt{}, e
	}
	return refs.Receipt{ID: p.ID, ContentSHA256: p.ContentSHA256}, nil
}

// answer finds the proposal that a request led to, or nil. Its id has the base run
// in it, so all of them have to be looked at if the same one has none.
func (d *Dispatcher) answer(request, base string) (*Proposal, error) {
	if p, e := d.Proposal(proposalID(base, request)); !errors.Is(e, os.ErrNotExist) {
		return p, e
	}
	all, e := d.Proposals()
	for _, p := range all {
		if p.RequestID == request && !p.Generated {
			return &p, nil
		}
	}
	return nil, e
}

// Request names the request that made a proposal. It is empty for one that was
// made in another workspace.
func (d *Dispatcher) Request(proposal string) (string, error) {
	p, e := d.Proposal(proposal)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	return p.RequestID, nil
}

// Trusted says whether a study may use a run as evidence. It takes no lock, so
// it can be asked while the study is locked.
func (d *Dispatcher) Trusted(study refs.Study, run, sha256 string) error {
	got, _, e := d.evidence(study, run)
	if e == nil && got != sha256 {
		return refs.ErrDigest
	}
	return e
}

// evidence verifies a run and returns its digest and those of its declarations.
func (d *Dispatcher) evidence(study refs.Study, run string) (sha256 string, support map[string]string, err error) {
	if !valid(run) {
		return "", nil, refs.ErrNotFound
	}
	dir := filepath.Join(d.runs.Name(), run)
	v, e := baseline.OpenVerified(dir)
	if errors.Is(e, os.ErrNotExist) {
		return "", nil, refs.ErrNotFound
	} else if e != nil {
		return "", nil, fmt.Errorf("%w: %w", ErrStale, e)
	}
	defer v.Close()
	r := lineage.Open(dir)
	if !r.Eligibility.OK() {
		return "", nil, lineage.ErrIneligible
	}
	if r.Declaration.Study.ID != study.ID || r.Declaration.Synthetic != study.Synthetic {
		return "", nil, refs.ErrStudy
	}
	support = map[string]string{}
	for _, f := range v.Record.Files {
		if f.Role == "support" {
			support[f.Path] = f.SHA256
		}
	}
	b := baseData{Base: Base{Run: run, RunSHA256: v.RunSHA256()}, status: v.Record.Status, origin: v.Record.Derivation}
	return b.RunSHA256, support, d.fit(&b)
}

// Declarations is asked under dispatch.lock, before a recalculation is
// proposed. What no later attempt can change is a Refusal.
func (d *Dispatcher) Declarations(run refs.Ref) (levers, model string, err error) {
	sha256, support, e := d.evidence(run.Study, run.ID)
	switch {
	case errors.Is(e, ErrQuarantine):
		return "", "", &refs.Refusal{Reason: "base_run_quarantined"}
	case errors.Is(e, lineage.ErrIneligible), errors.Is(e, refs.ErrStudy):
		return "", "", &refs.Refusal{Reason: "base_run_ineligible"}
	case e != nil:
		return "", "", e
	case sha256 != run.SHA256:
		return "", "", refs.ErrDigest
	}
	dir := filepath.Join(d.runs.Name(), run.ID)
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return "", "", fmt.Errorf("%w: %w", ErrStale, e)
	}
	defer v.Close()
	if e = Turns(v, lineage.Open(dir)); e != nil {
		return "", "", e
	}
	return support["levers.json"], support["model.json"], nil
}

// Turns refuses an archive that no proposal about its model could start from. Whoever
// offers such a change asks this first, because the dispatcher does.
func Turns(v *baseline.VerifiedRun, r *lineage.Run) error {
	b, e := load(v, r)
	if e == nil && b.model.Schema != "" {
		e = b.admitsCommand(&Proposal{})
	}
	switch {
	case errors.Is(e, ErrInvalid):
		return &refs.Refusal{Reason: "model_lever_missing"}
	case errors.Is(e, lineage.ErrIneligible):
		return &refs.Refusal{Reason: "base_run_ineligible"}
	}
	return e
}
