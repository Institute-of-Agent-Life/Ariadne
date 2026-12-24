package reasoning

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/reqid"
)

// Novelty says what a material adds to a work that was considered before.
type Novelty struct {
	Evidence string `json:"evidence"`
	Note     string `json:"note"`
}

type ConfirmRequest struct {
	RequestID string    `json:"request_id"`
	Confirmed []string  `json:"confirmed"`
	Novelty   []Novelty `json:"novelty"`
}

func (q ConfirmRequest) same(c *Confirmation) bool {
	return slices.Equal(q.Confirmed, c.Confirmed) && slices.Equal(q.Novelty, c.Novelty)
}

// Output is what a confirmation leads to: a proposal, another version of the
// hypothesis, or another explanation or finding. A proposal has no id before the
// dispatcher makes it, so it is known by its request.
type Output struct {
	Kind           string          `json:"kind"`
	ID             string          `json:"id,omitempty"`
	Version        int             `json:"version,omitempty"`
	ChildRequestID string          `json:"child_request_id,omitempty"`
	Input          json.RawMessage `json:"input,omitempty"`
}

// Confirmation is written once and never changes.
type Confirmation struct {
	placed
	Confirmed []string  `json:"confirmed"`
	Novelty   []Novelty `json:"novelty"`
	Reopens   string    `json:"reopens"` // the decision, which stays as it is
	Output    Output    `json:"output"`
	At        time.Time `json:"at"`
	// Proposal and the rest are only part of an answer, never of the record.
	State    string        `json:"state,omitempty"`
	Proposal *refs.Receipt `json:"proposal,omitempty"`
	Lacks    *Lack         `json:"lacks,omitempty"`
	HeldBy   string        `json:"held_by,omitempty"`
	Text     string        `json:"text,omitempty"`
}

// What a confirmation has come to.
const (
	Prepared = "prepared"
	Created  = "created"
)

// Lack is the grant without which a reopened proposal is not made.
type Lack struct {
	Action   string        `json:"action"`
	Executor string        `json:"executor_fingerprint"`
	Object   policy.Object `json:"object"`
}

// linked ties a proposal to the rejection that it reopens.
type linked struct {
	placed
	Proposal  refs.Receipt `json:"proposal"`
	Reopening string       `json:"reopening"`
	Reopens   string       `json:"reopens"`
}

// confirmation reads what the researcher confirmed, and what came of it.
func (o *op) confirmation(id string) (Confirmation, error) {
	c, _, err := load[Confirmation](o, confirmed, id, 1)
	if err == nil && (c.State+c.HeldBy+c.Text != "" || c.Proposal != nil || c.Lacks != nil) {
		err = refs.ErrDamaged
	}
	if err != nil {
		return c, err
	}
	if c.Output.Kind != "proposal" {
		c.State = Created
		return c, nil
	}
	var lost error
	for _, p := range o.ids(link) {
		x, _, err := load[linked](o, link, p, 1)
		if err != nil {
			// The proposal still says which request made it, so a damaged link of
			// another confirmation is no matter here.
			if y, bad := o.store.Dispatcher.Proposal(p); bad != nil || y.RequestID == c.Output.ChildRequestID {
				lost = err
			}
		} else if x.Reopening == id {
			c.Proposal = &x.Proposal
		}
	}
	if c.Proposal == nil && lost != nil {
		return c, lost
	}
	return c, o.store.explain(o.Study, &c)
}

// explain says how far a reopened proposal got and what the researcher can do.
func (s *Store) explain(study refs.Study, c *Confirmation) error {
	r, _, withdrawn, err := s.rejected(study, c.Reopens)
	if err != nil {
		return err
	}
	if c.Proposal != nil {
		c.State, c.Text = Created, "提案已建立。"
		var in branch.Input
		if json.Unmarshal(c.Output.Input, &in) != nil {
			return refs.ErrDamaged
		}
		// Only a rejection of the whole branch reaches the new proposal.
		if h := r.Hold.Impact; withdrawn == "" && h.Scope == "branch" && h.ID == in.Base.Branch {
			c.HeldBy, c.Text = r.ID, "提案已建立，原否决仍挡住运行，撤回后才能跑。"
		}
		return nil
	}
	c.State = Prepared
	if c.Lacks, err = s.lacks(study, r.Hold.Target.ID); err != nil {
		c.Text = fmt.Sprintf("已确认，提案尚未建立（%v）。原因消除后重新提交这次确认即可。", err)
		return nil
	}
	c.Text = "已确认，提案尚未建立。重新提交这次确认即可。"
	if c.Lacks != nil {
		c.Text = fmt.Sprintf("已确认，提案尚未建立：缺少对研究 %s、所列基准运行与范围的“提出方案”（propose）授予。在授权中为本人加上这一项后，重新提交这次确认；也可以用所附输入自行新建提案。", study.ID)
	}
	return nil
}

// lacks looks for the grant of the researcher that covers a proposal like the
// rejected one. It returns nil if there is one.
func (s *Store) lacks(study refs.Study, proposal string) (*Lack, error) {
	p, err := s.Dispatcher.Proposal(proposal)
	if err != nil {
		return nil, err
	}
	// A preview is work that the researcher does without a channel, like this.
	j := &jobs.Job{Binding: jobs.Binding{Kind: "preview", Executor: policy.Local(), Proposal: p.ID, ContentSHA256: p.ContentSHA256}}
	if p.Code != nil {
		j.CodeChange = p.Code.ID
	}
	store := s.Dispatcher.Jobs()
	raw, err := store.ResourceObject(j)
	if err != nil {
		return nil, err
	}
	var o policy.Object
	if json.Unmarshal(raw, &o) != nil || o.Study != study.ID {
		return nil, refs.ErrStudy
	}
	if p.Code == nil {
		o.Scripts = nil // a proposal that keeps the scripts runs none
	}
	rules, err := policy.Current(store, study.ID)
	if err != nil {
		return nil, err
	}
	j.GrantIDs, j.PolicyVersion = rules.Given(policy.Local(), "propose"), rules.Version
	_, err = rules.Authorize(j, o, "propose")
	if errors.Is(err, policy.ErrDenied) {
		return &Lack{"propose", policy.Local(), o}, nil
	}
	return nil, err
}

// agree checks a confirmation against everything that can have changed since the
// request was made. Dispatch.lock is held, so no rejection is withdrawn meanwhile.
func (o *op) agree(id string, q ConfirmRequest) (Reopened, Rejection, error) {
	x, err := o.reopening(id)
	if err != nil {
		return x, Rejection{}, err
	}
	if one(x.Status, Declined, Withdrawn) {
		return x, Rejection{}, ErrSettled
	}
	if x.Confirmation != nil && !q.same(x.Confirmation) {
		return x, Rejection{}, ErrSettled
	}
	r, err := o.stands(x.Rejection)
	if err != nil {
		return x, r, err
	}
	if err = o.answered(x, r, q); err != nil {
		return x, r, err
	}
	for _, p := range x.Evidence {
		m, sha, err := load[Evidence](o, evidence, p.ID, p.Version)
		if err == nil && sha != p.SHA256 {
			err = refs.ErrDigest
		}
		if err == nil {
			err = o.store.present(o.Study, m)
		}
		if err != nil && gone(err) {
			err = fmt.Errorf("%w：%s：%w", ErrEvidence, p.ID, err)
		}
		if err != nil {
			return x, r, err
		}
	}
	return x, r, nil
}

// answered makes sure that every confirmed ground has a new material, and that the
// researcher said what a known work adds.
func (o *op) answered(x Reopened, r Rejection, q ConfirmRequest) error {
	_, works, err := o.considered(r.Decision)
	if err != nil {
		return err
	}
	notes := map[string]bool{}
	for _, n := range q.Novelty {
		if blank(n.Note) || notes[n.Evidence] || !slices.Contains(x.Material.New, n.Evidence) {
			return invalid("novelty")
		}
		notes[n.Evidence] = true
	}
	seen := map[string]bool{}
	for _, reason := range q.Confirmed {
		i := slices.IndexFunc(x.Addresses, func(a Address) bool { return a.Reason == reason })
		if i < 0 || seen[reason] {
			return invalid("confirmed")
		}
		seen[reason] = true
		found := false
		for _, e := range x.Addresses[i].Evidence {
			if !slices.Contains(x.Material.New, e) {
				continue
			}
			found = true
			// The researcher may have corrected the work since the request.
			m, err := o.material(e)
			if err != nil {
				return err
			}
			if (works[m.Work.ID] || slices.Contains(x.Material.SameWork, e)) && !notes[e] {
				return fmt.Errorf("%w：%s", ErrNovelty, e)
			}
		}
		if !found {
			return fmt.Errorf("%w：%s", ErrNotAnswered, reason)
		}
	}
	if len(seen) == 0 {
		return invalid("confirmed")
	}
	return nil
}

// Confirm is the researcher's word that grounds of a rejection are answered. It
// makes one output, however often it is sent, and leaves the rejection alone.
// Everything is checked again under dispatch.lock, which a withdrawal and a change
// of the grants need too.
func (s *Store) Confirm(study refs.Study, by refs.Actor, id string, q ConfirmRequest) (Confirmation, error) {
	if !by.IsResearcher() {
		return Confirmation{}, refs.ErrIdentity
	}
	if q.Novelty == nil {
		q.Novelty = []Novelty{}
	}
	x, err := s.Reopening(study, id)
	if err != nil {
		return Confirmation{}, err
	}
	if c := x.Confirmation; c != nil {
		if !q.same(c) {
			return Confirmation{}, ErrSettled
		}
		if c.State == Created {
			return *c, nil // whatever became of the rejection since
		}
	}
	r, err := s.Rejection(study, x.Rejection.Decision)
	if err != nil {
		return Confirmation{}, err
	}
	child := reqid.Child(id, "reopen", study.Dir())
	if target := r.Scope.Target; target.Kind == "proposal" {
		err = s.repropose(study, by, id, child, target.ID, q)
	} else {
		var seen *runs
		if target.Kind == "hypothesis" {
			if seen, err = s.scan(study); err != nil {
				return Confirmation{}, err
			}
		}
		err = s.Dispatcher.Transact(func(*branch.Dispatcher) error {
			return s.settle(study, by, id, q, func(o *op, r Rejection) (Output, error) { return o.again(r, child, by, seen) })
		})
	}
	if err != nil {
		return Confirmation{}, err
	}
	if x, err = s.Reopening(study, id); err != nil {
		return Confirmation{}, err
	}
	if x.Confirmation == nil {
		return Confirmation{}, refs.ErrDamaged
	}
	return *x.Confirmation, nil
}

// settle checks a confirmation and stores it with its output, unless it is there.
// The caller holds dispatch.lock.
func (s *Store) settle(study refs.Study, by refs.Actor, id string, q ConfirmRequest, output func(*op, Rejection) (Output, error)) error {
	req := s.request(study, by, q.RequestID, "reopen.confirm", []any{id, q})
	req.Empty = true // it may have been confirmed under another request id
	checked := false
	_, err := s.write(s.Journal.WriteLocked, req, func(o *op) error {
		x, r, err := o.agree(id, q)
		checked = true
		if err != nil || x.Confirmation != nil {
			return err
		}
		out, err := output(o, r)
		if err != nil {
			return err
		}
		return o.put(confirmed, id, 0, Confirmation{placed: o.here(), Confirmed: q.Confirmed, Novelty: q.Novelty, Reopens: r.Decision, Output: out, At: o.now.At})
	})
	if err == nil && !checked {
		err = s.read(study, func(o *op) error { _, _, err := o.agree(id, q); return err })
	}
	return err
}

// errUngranted ends the making of a proposal after the confirmation is stored.
var errUngranted = errors.New("缺少授予")

// repropose asks for the rejected proposal again, as its own request. What was cut
// off after the dispatcher answered gets the same proposal.
func (s *Store) repropose(study refs.Study, by refs.Actor, id, child, proposal string, q ConfirmRequest) error {
	p, err := s.Dispatcher.Proposal(proposal)
	if err != nil {
		return err
	}
	in := p.Input
	in.RequestID = ""
	if len(in.Replace) > 0 {
		in.Code = nil // the dispatcher records the replaced scripts itself
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	receipt, err := s.Dispatcher.ProposeIf(raw, child, func() error {
		f, err := s.Dispatcher.Facts(in.Base.Run)
		if err == nil {
			err = s.Dispatcher.Fit(f)
		}
		if err != nil {
			return err
		}
		lack, err := s.lacks(study, proposal)
		if err != nil {
			return err
		}
		err = s.settle(study, by, id, q, func(*op, Rejection) (Output, error) {
			return Output{Kind: "proposal", ChildRequestID: child, Input: raw}, nil
		})
		if err == nil && lack != nil {
			err = errUngranted
		}
		return err
	})
	if errors.Is(err, errUngranted) {
		return nil
	}
	if err != nil {
		return err
	}
	r := s.request(study, core, reqid.Child(child, "link"), "reopen.link", []any{id, receipt})
	_, err = s.write(s.Journal.Write, r, func(o *op) error {
		c, err := o.confirmation(id)
		if err != nil {
			return err
		}
		return o.put(link, receipt.ID, 0, linked{o.here(), receipt, id, c.Reopens})
	})
	return err
}

// again makes the record that takes up a rejected hypothesis, explanation or
// finding. The rejected version stays, and so does everything known about it.
func (o *op) again(r Rejection, child string, by refs.Actor, seen *runs) (Output, error) {
	t := r.Scope.Target
	switch t.Kind {
	case "hypothesis":
		h, sha, err := load[Hypothesis](o, hypothesis, t.ID, t.Version)
		if err == nil && sha != t.SHA256 {
			err = refs.ErrDigest
		}
		if err != nil {
			return Output{}, err
		}
		n, err := o.register(t.ID, o.latest(hypothesis, t.ID), Hypothesis{Statement: h.Statement, Prediction: h.Prediction, WouldChangeMind: h.WouldChangeMind, By: by, Reopens: r.Decision}, seen)
		return Output{Kind: t.Kind, ID: t.ID, Version: n}, err
	case "explanation":
		x, sha, err := load[Explanation](o, explanation, t.ID, t.Version)
		if err == nil && sha != t.SHA256 {
			err = refs.ErrDigest
		}
		if err != nil {
			return Output{}, err
		}
		id := newID("x", child, o.Study)
		x.placed, x.Moment, x.By, x.Reopens = o.here(), o.now, by, r.Decision
		return Output{Kind: t.Kind, ID: id, Version: 1}, o.put(explanation, id, 0, x)
	case "finding":
		x, sha, err := load[Finding](o, finding, t.ID, t.Version)
		if err == nil && sha != t.SHA256 {
			err = refs.ErrDigest
		}
		if err != nil {
			return Output{}, err
		}
		id := newID("f", child, o.Study)
		x.placed, x.Moment, x.By, x.Reopens, x.Status, x.Established = o.here(), o.now, by, r.Decision, Exploratory, nil
		return Output{Kind: t.Kind, ID: id, Version: 1}, o.put(finding, id, 0, x)
	}
	return Output{}, refs.ErrKind
}
