package refs

import (
	"encoding/json"
	"errors"
	"os"
	"path"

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
// proposal that a request id already made, and otherwise calls cond and makes one
// if that allows it, both before it releases the lock. An error of cond comes
// back so that errors.As still finds it.
//
// Only what cond refuses is final, because cond writes it down before the lock is
// released. A refusal that does not come from cond leaves the proposal pending,
// and it is asked for again. A dispatcher with a lasting reason of its own calls
// cond all the same and gives the reason through its Baseline.
type Proposer interface {
	ProposeIf(input json.RawMessage, requestID string, cond func() error) (Receipt, error)
}

// Baseline reads what a recalculation starts from. It is called under
// dispatch.lock, by the condition of ProposeIf. A quarantined run is a Refusal,
// and so is every other lasting reason of the dispatcher against a proposal.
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

// Proposal asks for a recalculation. The journal writes the child request id and
// everything from the state on.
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
// locks are released. The dispatcher knows it by the change and its place there,
// so no two changes can get the same proposal, and a caller cannot name one.
func (t *Tx) Propose(p Proposal) error {
	if p.ChildRequestID != "" {
		return ErrInvalid
	}
	id, err := Digest([]any{t.Study, t.it.RequestID, len(t.it.Proposals)})
	if err != nil {
		return err
	}
	p.ChildRequestID, p.State, p.Reason, p.Proposal = "c-"+id[:32], Pending, "", nil
	if _, err := p.bound(); err != nil || !objectID.MatchString(p.Binding.Model) || !t.holds(Models) {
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
			if p.ChildRequestID == request && p.Binding.Model == model && p.State == Pending {
				return nil, BindingPending, nil
			}
		}
	}
	return nil, "", ErrNotFound
}

// Settle asks the dispatcher for every proposal that is still pending. An error
// that may pass leaves its proposal pending. So does a refusal that was not
// written down under dispatch.lock: somebody may have got the proposal since.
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
	if err = j.hold(s, []Lock{Models}, nil, func() (err error) { open, err = j.open(s); return err }); err != nil {
		return err
	}
	var failed error
	for _, it := range open {
		for i, p := range it.Proposals {
			if p.State != Pending {
				continue
			}
			refused := false
			receipt, err := j.Proposer.ProposeIf(p.Input, p.ChildRequestID, func() (err error) { refused, err = j.stands(it, i); return err })
			if err == nil {
				j.point("answered")
				err = j.bind(it, i, receipt)
			} else if refused {
				err = nil
			}
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// stands decides under dispatch.lock whether a proposal may still be made. It
// writes a refusal down before that lock is released. Afterwards somebody else
// could still get the proposal, which the change would then not know of.
func (j *Journal) stands(it *intent, i int) (refused bool, err error) {
	err = j.due(it.name(), i)
	if no := (*Refusal)(nil); errors.As(err, &no) {
		if e := j.fail(it, i, no); e != nil {
			return false, e
		}
		refused = true
	}
	return refused, err
}

// due compares the change and its base run with what they were. The intent is
// replaced as a whole, so it can be read without the study's locks.
func (j *Journal) due(name string, i int) error {
	it, err := j.load(name)
	if err != nil {
		return err
	}
	if it.Proposals[i].State != Pending {
		return &Refusal{"settled"}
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

// fail records that a proposal will not be made.
func (j *Journal) fail(it *intent, i int, no *Refusal) error {
	return j.outcome(it, i, func(p *Proposal) error {
		if p.State == Pending {
			p.State, p.Reason = Failed, no.Reason
		}
		return nil
	})
}

// bind records that a proposal exists, whatever was said of it before. The
// binding comes first: until the proposal is marked, a repeat gets the same
// receipt and publishes it again.
func (j *Journal) bind(it *intent, i int, receipt Receipt) error {
	return j.hold(it.Study, []Lock{Models}, nil, func() error {
		return j.outcome(it, i, func(p *Proposal) error {
			p.State, p.Reason, p.Proposal = Proposed, "", &receipt
			content, err := p.bound()
			if err != nil || !fs.ID(receipt.ID) {
				return errors.Join(err, ErrInvalid)
			}
			if err = publish(j.Root, bindingFile(it.Study, p.Binding.Model, receipt.ID), content); err != nil {
				return err
			}
			j.point("bound")
			return nil
		})
	})
}

// outcome changes one proposal of a published intent. Two of them can be settled
// at the same time by different processes.
func (j *Journal) outcome(it *intent, i int, change func(*Proposal) error) error {
	return j.alone(it.Study, func() error {
		now, err := j.load(it.name())
		if err != nil {
			return err
		}
		if err = change(&now.Proposals[i]); err != nil {
			return err
		}
		if err = j.save(now); err != nil {
			return err
		}
		j.point("marked-proposal")
		return j.settled(now)
	})
}
