package refs

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// A proposal of a published change is pending until the dispatcher answers.
const (
	Pending  = "pending"
	Proposed = "proposed"
	Failed   = "failed"
)

// BindingPending says that a proposal exists while its binding does not yet.
const BindingPending = "binding_pending"

// Receipt identifies a proposal of the dispatcher.
type Receipt struct {
	ID            string `json:"id"`
	ContentSHA256 string `json:"content_sha256"`
}

// Proposer is the dispatcher. ProposeIf takes dispatch.lock. It returns the
// proposal that a request id already made, and otherwise makes one if cond
// allows it. An error of cond comes back so that errors.As still finds it.
type Proposer interface {
	ProposeIf(input json.RawMessage, requestID string, cond func() error) (Receipt, error)
}

// Baseline reads what a recalculation starts from. It is called under
// dispatch.lock. A quarantined run is a Refusal.
type Baseline interface {
	Declarations(run Ref) (levers, model string, err error)
}

// Refusal is a reason that does not go away by trying again.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return "重算提案未建立：" + r.Reason }

// Checks are the digests that must still hold when a proposal is made.
type Checks struct {
	BaseRun      Ref    `json:"base_run"`
	LeversSHA256 string `json:"levers_sha256"`
	ModelSHA256  string `json:"model_sha256"`
}

// Binding is published once the proposal exists, with its receipt added.
type Binding struct {
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
}

type Proposal struct {
	ChildRequestID string          `json:"child_request_id"`
	Input          json.RawMessage `json:"input"`
	Checks         Checks          `json:"checks"`
	Binding        Binding         `json:"binding"`
	State          string          `json:"state"`
	Reason         string          `json:"reason,omitempty"`
	Proposal       *Receipt        `json:"proposal"`
}

func bindingFile(s Study, model, proposal string) string {
	return path.Join("models", s.Dir(), model, "bindings", proposal+".json")
}

func (p *Proposal) bound() (json.RawMessage, error) {
	var content map[string]json.RawMessage
	if json.Unmarshal(p.Binding.Content, &content) != nil || content == nil || content["proposal"] != nil {
		return nil, ErrInvalid
	}
	receipt, err := json.Marshal(p.Proposal)
	if err != nil {
		return nil, err
	}
	content["proposal"] = receipt
	return json.Marshal(content)
}

// Propose plans a proposal. It is made after the outputs are published and the
// locks are released.
func (t *Tx) Propose(p Proposal) error {
	p.State, p.Reason, p.Proposal = Pending, "", nil
	if _, err := p.bound(); err != nil || !fs.ID(p.ChildRequestID) || !objectID.MatchString(p.Binding.Model) || !t.holds(Models) ||
		slices.ContainsFunc(t.it.Proposals, func(q Proposal) bool { return q.ChildRequestID == p.ChildRequestID }) {
		return ErrInvalid
	}
	t.it.Proposals = append(t.it.Proposals, p)
	return nil
}

// Binding reads what a proposal was bound to. While the proposal of a request
// exists without its binding, the state is BindingPending.
func (v *View) Binding(model string, proposal Receipt, request string) (json.RawMessage, string, error) {
	if !v.holds(Models) {
		return nil, "", errUnlocked
	}
	if !objectID.MatchString(model) || !fs.ID(proposal.ID) {
		return nil, "", ErrInvalid
	}
	b, err := read(v.journal.Root, bindingFile(v.Study, model, proposal.ID))
	if !errors.Is(err, os.ErrNotExist) {
		return b, "", err
	}
	open, err := v.journal.open(v.Study)
	if err != nil {
		return nil, "", err
	}
	for _, it := range open {
		for _, p := range it.Proposals {
			if p.ChildRequestID == request && p.State == Pending {
				return nil, BindingPending, nil
			}
		}
	}
	return nil, "", ErrNotFound
}

// Settle asks the dispatcher for every proposal that is still pending. An error
// that may pass leaves its proposal pending.
func (j *Journal) Settle(s Study) error {
	if j.Proposer == nil {
		return nil
	}
	// Every write comes here. It looks without a lock, because intents are replaced
	// as a whole and never removed, and so seldom has to wait for the models.
	open, err := j.open(s)
	if err != nil || len(open) == 0 {
		return err
	}
	if err = j.hold(s, []Lock{Models}, func() (err error) { open, err = j.open(s); return err }); err != nil {
		return err
	}
	var failed error
	for _, it := range open {
		for i, p := range it.Proposals {
			if p.State != Pending {
				continue
			}
			receipt, err := j.Proposer.ProposeIf(p.Input, p.ChildRequestID, func() error { return j.stands(it.name(), i) })
			var no *Refusal
			if err != nil && !errors.As(err, &no) {
				failed = errors.Join(failed, err)
				continue
			}
			j.point("answered")
			if err = j.answer(it, i, receipt, no); err != nil {
				return errors.Join(failed, err)
			}
		}
	}
	return failed
}

// stands decides under dispatch.lock whether a proposal may still be made. The
// intent is replaced as a whole, so it can be read without the study's locks.
func (j *Journal) stands(name string, i int) error {
	it, err := j.load(name)
	if err != nil {
		return err
	}
	if it.State != committed && it.State != published {
		return &Refusal{"not_committed"}
	}
	if j.Baseline == nil {
		return ErrKind
	}
	want := it.Proposals[i].Checks
	levers, model, err := j.Baseline.Declarations(want.BaseRun)
	switch {
	case errors.Is(err, ErrDigest), errors.Is(err, ErrNotFound):
		return &Refusal{"base_run_changed"}
	case err != nil:
		return err
	case levers != want.LeversSHA256:
		return &Refusal{"levers_changed"}
	case model != want.ModelSHA256:
		return &Refusal{"model_changed"}
	}
	return nil
}

// answer records the outcome of one proposal. The binding comes first: until
// the proposal is marked, a repeat gets the same receipt and publishes it again.
func (j *Journal) answer(it *intent, i int, receipt Receipt, no *Refusal) error {
	return j.hold(it.Study, []Lock{Models}, func() error {
		it, err := j.load(it.name())
		if err != nil {
			return err
		}
		p := &it.Proposals[i]
		if p.State != Pending {
			return nil
		}
		if no != nil {
			p.State, p.Reason = Failed, no.Reason
		} else {
			p.State, p.Proposal = Proposed, &receipt
			content, err := p.bound()
			if err != nil || !fs.ID(receipt.ID) {
				return errors.Join(err, ErrInvalid)
			}
			if err = publish(j.Root, bindingFile(it.Study, p.Binding.Model, receipt.ID), content); err != nil {
				return err
			}
			j.point("bound")
		}
		if err = j.save(it); err != nil {
			return err
		}
		j.point("marked-proposal")
		return j.settled(it)
	})
}
