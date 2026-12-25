package reasoning

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/reqid"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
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
	Unlinked = "unlinked" // the proposal is there, and the record that ties it to this is not
	Created  = "created"
	Lost     = "output_lost" // it was created, and is gone or no longer the same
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
	if out := c.Output; out.Kind != "proposal" {
		c.State = Created
		if _, _, err = o.object(outside[out.Kind], out.ID, out.Version); errors.Is(err, refs.ErrDamaged) || errors.Is(err, refs.ErrNotFound) {
			c.State, c.Text, err = Lost, "已确认，但由它建立的版本已遗失或被改动。这次确认仍在记录中。", nil
		}
		return c, err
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
		if p, err := s.Dispatcher.Proposal(c.Proposal.ID); err != nil || p.ContentSHA256 != c.Proposal.ContentSHA256 {
			c.State, c.Text = Lost, "已确认，但由它建立的提案已遗失或被改动。这次确认仍在记录中。"
			return nil
		}
	} else if p, err := s.made(c.Output.ChildRequestID); err != nil {
		c.State, c.Text = Prepared, fmt.Sprintf("已确认，但无法确定提案是否已经建立（%v）。原因消除后重新提交这次确认即可。", err)
		return nil
	} else if p != nil {
		c.State, c.Text = Unlinked, "提案已建立，连结还没写完，重新提交这次确认即可补上。"
		c.Proposal = &refs.Receipt{ID: p.ID, ContentSHA256: p.ContentSHA256}
	}
	if c.Proposal != nil {
		var in branch.Input
		if json.Unmarshal(c.Output.Input, &in) != nil {
			return refs.ErrDamaged
		}
		// Only a rejection of the whole branch reaches the new proposal.
		if h := r.Hold.Impact; withdrawn == "" && h.Scope == "branch" && h.ID == in.Base.Branch {
			c.HeldBy = r.ID
			c.Text += "原否决仍挡住运行，撤回后才能跑。"
		}
		return nil
	}
	c.State = Prepared
	if c.Lacks, err = s.lacks(study, r.Hold.Target, r.Hold.ClaimSHA256); err != nil {
		c.Text = fmt.Sprintf("已确认，提案尚未建立（%v）。原因消除后重新提交这次确认即可。", err)
		return nil
	}
	c.Text = "已确认，提案尚未建立。重新提交这次确认即可。"
	if c.Lacks != nil {
		c.Text = fmt.Sprintf("已确认，提案尚未建立：缺少对研究 %s、所列基准运行与范围的“提出方案”（propose）授予。在授权中为本人加上这一项后，重新提交这次确认；也可以用所附输入自行新建提案。", study.ID)
	}
	return nil
}

// made finds the proposal that a request led to, or nil. One that cannot be read
// may be the one.
func (s *Store) made(request string) (*branch.Proposal, error) {
	names, err := fs.Names(s.Journal.Root, "proposals")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	for _, name := range names {
		p, bad := s.Dispatcher.Proposal(name)
		if bad != nil {
			err = errors.Join(err, bad)
		} else if p.RequestID == request && !p.Generated {
			return p, nil
		}
	}
	return nil, err
}

// frozen reads the rejected proposal, if it is still the one that the decision was
// about. Another workspace can have made another one of the same id.
func (s *Store) frozen(target record.Ref, claim string) (*branch.Proposal, error) {
	if _, err := s.Dispatcher.Pin(target); err != nil {
		return nil, err
	}
	p, err := s.Dispatcher.Proposal(target.ID)
	if err == nil && p.Claim() != claim {
		err = refs.ErrDigest
	}
	return p, err
}

// lacks looks for the grant of the researcher that covers a proposal like the
// rejected one. It returns nil if there is one.
func (s *Store) lacks(study refs.Study, target record.Ref, claim string) (*Lack, error) {
	p, err := s.frozen(target, claim)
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
	if json.Unmarshal(raw, &o) != nil {
		return nil, refs.ErrStudy
	}
	if owner, err := o.Owner("提案 " + p.ID); err != nil || owner != study {
		return nil, errors.Join(refs.ErrStudy, err)
	}
	if p.Code == nil {
		o.Scripts = nil // a proposal that keeps the scripts runs none
	}
	rules, err := policy.Current(store, study)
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
	if _, _, err := s.Journal.Answered(s.confirming(study, by, id, q)); err != nil {
		return Confirmation{}, err // the request id is not good, or stands for something else
	}
	x, err := s.Reopening(study, id)
	if err != nil {
		return Confirmation{}, err
	}
	if c := x.Confirmation; c != nil {
		if !q.same(c) {
			return Confirmation{}, ErrSettled
		}
		if one(c.State, Created, Lost) { // whatever became of the rejection since
			return s.answer(study, by, id, q)
		}
	}
	r, err := s.Rejection(study, x.Rejection.Decision)
	if err != nil {
		return Confirmation{}, err
	}
	child := reqid.Child(id, "reopen", study.Dir())
	if target := r.Scope.Target; target.Kind == "proposal" {
		err = s.repropose(study, by, id, child, r, q, x.Confirmation)
	} else {
		again := func(seen *runs) error {
			return s.Dispatcher.Transact(func(*branch.Dispatcher) error {
				return s.settle(study, by, id, q, func(o *op, r Rejection) (Output, error) { return o.again(r, child, by, seen) })
			})
		}
		if target.Kind == "hypothesis" {
			err = s.current(study, again)
		} else {
			err = again(nil)
		}
	}
	if err != nil {
		return Confirmation{}, err
	}
	return s.answer(study, by, id, q)
}

// answer keeps the id of a request that agrees with the confirmation on record, so
// that it cannot stand for something else later.
func (s *Store) answer(study refs.Study, by refs.Actor, id string, q ConfirmRequest) (Confirmation, error) {
	x, err := s.Reopening(study, id)
	if err != nil {
		return Confirmation{}, err
	}
	if x.Confirmation == nil {
		return Confirmation{}, refs.ErrDamaged
	}
	if !q.same(x.Confirmation) {
		return Confirmation{}, ErrSettled // another one was stored meanwhile
	}
	if _, err = s.Journal.Write(s.confirming(study, by, id, q), func(*refs.Tx) error { return nil }); err != nil {
		return Confirmation{}, err
	}
	return *x.Confirmation, nil
}

func (s *Store) confirming(study refs.Study, by refs.Actor, id string, q ConfirmRequest) refs.Request {
	r := s.request(study, by, q.RequestID, "reopen.confirm", []any{id, q})
	r.Empty = true // it may have been confirmed under another request id
	return r
}

// settle checks a confirmation and stores it with its output, unless it is there.
// The caller holds dispatch.lock.
func (s *Store) settle(study refs.Study, by refs.Actor, id string, q ConfirmRequest, output func(*op, Rejection) (Output, error)) error {
	checked := false
	_, err := s.write(s.Journal.WriteLocked, s.confirming(study, by, id, q), func(o *op) error {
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

// input is what the rejected proposal asked for.
func (s *Store) input(r Rejection) (json.RawMessage, error) {
	p, err := s.frozen(r.Scope.Target, r.Scope.ClaimSHA256)
	if err != nil {
		return nil, err
	}
	in := p.Input
	in.RequestID = ""
	if len(in.Replace) > 0 {
		in.Code = nil // the dispatcher records the replaced scripts itself
	}
	return json.Marshal(in)
}

// repropose asks for the rejected proposal again, as its own request. What was cut
// off after the dispatcher answered gets the same proposal. Once there is a
// confirmation, its input is what the researcher confirmed.
func (s *Store) repropose(study refs.Study, by refs.Actor, id, child string, r Rejection, q ConfirmRequest, done *Confirmation) error {
	var raw json.RawMessage
	var err error
	if done != nil {
		raw, child = done.Output.Input, done.Output.ChildRequestID
	} else if raw, err = s.input(r); err != nil {
		return err
	}
	var in branch.Input
	if json.Unmarshal(raw, &in) != nil {
		return refs.ErrDamaged
	}
	receipt, err := s.Dispatcher.ProposeIf(raw, child, func() error {
		if _, err := s.frozen(r.Scope.Target, r.Scope.ClaimSHA256); err != nil {
			return err
		}
		f, err := s.Dispatcher.Facts(in.Base.Run)
		if err == nil {
			err = s.Dispatcher.Fit(f)
		}
		if err != nil {
			return err
		}
		err = s.settle(study, by, id, q, func(*op, Rejection) (Output, error) {
			return Output{Kind: "proposal", ChildRequestID: child, Input: raw}, nil
		})
		if err != nil {
			return err
		}
		// Storing took its time, and a grant can have run out. What is wrong now is
		// for the confirmation to say, which stands.
		if lack, err := s.lacks(study, r.Scope.Target, r.Scope.ClaimSHA256); err != nil || lack != nil {
			return errUngranted
		}
		return nil
	})
	if errors.Is(err, errUngranted) {
		return nil
	}
	if err != nil {
		return err
	}
	// The link completes the confirmation, so the request that led to it comes first.
	if _, err = s.answer(study, by, id, q); err != nil {
		return err
	}
	req := s.request(study, core, reqid.Child(child, "link"), "reopen.link", []any{id, receipt})
	_, err = s.write(s.Journal.Write, req, func(o *op) error {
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
