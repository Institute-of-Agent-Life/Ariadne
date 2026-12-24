package verify

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Confirm is the only purpose that an authorization can have.
const Confirm = "confirm"

// Binding is what an authorization covers, as the researcher sees it.
type Binding struct {
	Study    refs.Study `json:"study"`
	Protocol PublicRef  `json:"protocol"`
	Content  string     `json:"protocol_sha256"`
	Arm      string     `json:"arm"`
	Snapshot PublicRef  `json:"snapshot"`
	Analysis refs.Ref   `json:"analysis"`
	Launch   *refs.Ref  `json:"launch"`
	Received *refs.Ref  `json:"received"`
	Purpose  string     `json:"purpose"`
	Caps     Caps       `json:"caps"`
}

// bound is the same with all the digests. Only the core compares it.
type bound struct {
	Protocol refs.Ref  `json:"protocol"`
	Arm      string    `json:"arm"`
	Snapshot refs.Ref  `json:"snapshot"`
	Analysis refs.Ref  `json:"analysis"`
	Launch   *refs.Ref `json:"launch"`
	Received *refs.Ref `json:"received"`
	Purpose  string    `json:"purpose"`
	Caps     Caps      `json:"caps"`
}

type Authorization struct {
	ID string `json:"id"`
	bound
	BindingSHA256 string      `json:"binding_sha256"`
	Eligibility   Eligibility `json:"eligibility"`
	Moment
	By refs.Actor `json:"by"`
}

func (x *state) bound(a Arm, c Caps) bound {
	return bound{x.ref, a.ID, *x.p.Data.Snapshot, *a.Analysis, x.launch, x.received, Confirm, c}
}

func (o *op) binding(x *state, a Arm, c Caps) (Binding, string, error) {
	out := Binding{Study: o.Study, Arm: a.ID, Analysis: *a.Analysis, Launch: x.launch, Received: x.received, Purpose: Confirm, Caps: c}
	var err error
	if out.Protocol, err = o.public(x.ref); err != nil {
		return Binding{}, "", err
	}
	if out.Content, err = o.seal(x.p); err != nil {
		return Binding{}, "", err
	}
	if out.Snapshot, err = o.public(*x.p.Data.Snapshot); err != nil {
		return Binding{}, "", err
	}
	sha, err := digest(out)
	if err != nil {
		return Binding{}, "", err
	}
	return out, sha, nil
}

type BindRequest struct {
	RequestID string    `json:"request_id"`
	ID        string    `json:"id"`
	Version   int       `json:"version"`
	Launch    *refs.Ref `json:"launch"`
	Received  *refs.Ref `json:"received"`
}

// Bind adds who was assigned to what, and what they got, once each and before
// any authorization. Neither says anything about a result.
func (s *Store) Bind(study refs.Study, by refs.Actor, q BindRequest) error {
	_, err := s.write(study, by, q.RequestID, "bind", q, func(o *op) error {
		x, err := o.state(q.ID, q.Version)
		if err != nil {
			return err
		}
		if err = x.can("bind"); err != nil {
			return err
		}
		if slices.ContainsFunc(x.events, func(e Event) bool { return e.Op == "authorize" }) {
			return ErrPhase
		}
		if q.Launch == nil && q.Received == nil || q.Launch != nil && x.launch != nil || q.Received != nil && x.received != nil {
			return invalid("launch, received")
		}
		launch, received := x.launch, x.received
		if q.Launch != nil {
			launch = q.Launch
		}
		if q.Received != nil {
			received = q.Received
		}
		reasons, err := o.launching(x.p, x.version, launch, received)
		if err != nil {
			return err
		}
		if len(reasons) > 0 {
			return refuse(reasons...)
		}
		return o.happen(x, Event{Op: "bind", Launch: q.Launch, Received: q.Received})
	})
	return err
}

type AuthorizeRequest struct {
	RequestID         string `json:"request_id"`
	ID                string `json:"id"`
	Version           int    `json:"version"`
	Arm               string `json:"arm"`
	Caps              Caps   `json:"caps"`
	BindingSHA256     string `json:"binding_sha256"`
	EligibilitySHA256 string `json:"eligibility_sha256"`
}

type Authorized struct {
	ID string `json:"id"`
	Moment
	BindingSHA256     string `json:"binding_sha256"`
	EligibilitySHA256 string `json:"eligibility_sha256"`
}

// Authorize lets one arm use the data within its caps. It starts nothing.
func (s *Store) Authorize(study refs.Study, by refs.Actor, q AuthorizeRequest) (Authorized, error) {
	r, err := s.write(study, by, q.RequestID, "authorize", q, func(o *op) error {
		x, _, err := o.act(q.ID, q.Version, q.Arm, "authorize")
		if err != nil {
			return err
		}
		if err = o.mayStart(x); err != nil {
			return err
		}
		c, most := q.Caps, x.p.Caps
		if c.Attempts < 1 || c.Minutes < 1 || c.CostMicros < 0 || c.Attempts > most.Attempts || c.Minutes > most.Minutes || c.CostMicros > most.CostMicros {
			return invalid("caps")
		}
		arm := *x.p.arm(q.Arm)
		_, sha, err := o.binding(x, arm, c)
		if err != nil {
			return err
		}
		if sha != q.BindingSHA256 {
			return ErrChanged
		}
		e, err := o.current(x)
		if err != nil {
			return err
		}
		if e.SHA256 != q.EligibilitySHA256 {
			return ErrEligibility
		}
		if err = o.open(q.ID); err != nil {
			return err
		}
		id := "a-" + fs.Hash([]byte(q.RequestID))[:32]
		a := Authorization{id, x.bound(arm, c), sha, e, o.now, by}
		ref, err := o.put("authorization", q.ID+"/"+id, 0, a)
		if err != nil {
			return err
		}
		if err = o.hide(ref); err != nil {
			return err
		}
		return o.happen(x, Event{Op: "authorize", Arm: q.Arm, Authorization: id, Bound: &ref})
	})
	if err != nil {
		return Authorized{}, err
	}
	a, _, err := output[Authorization](r, "authorization")
	if err != nil {
		return Authorized{}, err
	}
	return Authorized{a.ID, a.Moment, a.BindingSHA256, a.Eligibility.SHA256}, nil
}

// mayStart checks once more all that a version refers to, and lists what is
// missing before the data may be used at all.
func (o *op) mayStart(x *state) error {
	p := x.p
	p.Launch, p.Received = x.launch, x.received
	if err := o.resolves(p.links()); err != nil {
		return err
	}
	reasons, err := o.launching(p, x.version, x.launch, x.received)
	if err != nil {
		return err
	}
	if x.p.Design != nil && x.launch == nil {
		reasons = append(reasons, "launch")
	}
	if x.p.Design != nil && x.received == nil {
		reasons = append(reasons, "received")
	}
	ok, err := o.untouched(*x.p.Data.Snapshot)
	if err != nil {
		return err
	}
	if !ok {
		reasons = append(reasons, "snapshot_changed")
	}
	if len(reasons) > 0 {
		return refuse(reasons...)
	}
	return nil
}

type RevokeRequest struct {
	RequestID     string `json:"request_id"`
	ID            string `json:"id"`
	Version       int    `json:"version"`
	Authorization string `json:"authorization"`
	Reason        string `json:"reason"`
}

// Revoke takes an authorization back. The answer is the same however the run
// stands. The caller holds the dispatch lock, or a run could start in between.
func (s *Store) Revoke(study refs.Study, by refs.Actor, q RevokeRequest) error {
	_, err := s.record(s.journal().WriteLocked, request(study, by, q.RequestID, "revoke", q), func(o *op) error {
		x, err := o.state(q.ID, q.Version)
		if err != nil {
			return err
		}
		if err = x.can("arm"); err != nil {
			return err
		}
		if blank(q.Reason) {
			return invalid("reason")
		}
		arm, ok := x.granted(q.Authorization)
		if !ok {
			return ErrStale
		}
		return o.happen(x, Event{Op: "revoke", Arm: arm, Authorization: q.Authorization, Reason: q.Reason})
	})
	return err
}

// granted finds the arm of an authorization that stands.
func (x *state) granted(id string) (arm string, ok bool) {
	for _, a := range x.arms {
		if a.authorization != nil && a.authorization.ID == id {
			return a.id, true
		}
	}
	return "", false
}

type AbandonRequest struct {
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Arm       string `json:"arm"`
	Reason    string `json:"reason"`
}

// Abandon gives up one arm for good.
func (s *Store) Abandon(study refs.Study, by refs.Actor, q AbandonRequest) error {
	_, err := s.write(study, by, q.RequestID, "abandon", q, func(o *op) error {
		x, _, err := o.act(q.ID, q.Version, q.Arm, "abandon")
		if err != nil {
			return err
		}
		if blank(q.Reason) {
			return invalid("reason")
		}
		return o.happen(x, Event{Op: "abandon", Arm: q.Arm, Reason: q.Reason})
	})
	return err
}

type CloseRequest struct {
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Reason    string `json:"reason"`
}

// Close ends a version that was revealed, or whose arms were all given up.
func (s *Store) Close(study refs.Study, by refs.Actor, q CloseRequest) error {
	_, err := s.write(study, by, q.RequestID, "close", q, func(o *op) error {
		x, err := o.state(q.ID, q.Version)
		if err != nil {
			return err
		}
		if err = x.can("close"); err != nil {
			return err
		}
		if x.phase != Revealed && slices.ContainsFunc(x.arms, func(a *armState) bool { return a.state != abandoned }) {
			return ErrPhase
		}
		return o.happen(x, Event{Op: "close", Reason: q.Reason})
	})
	return err
}

type AcknowledgeRequest struct {
	RequestID         string `json:"request_id"`
	ID                string `json:"id"`
	Version           int    `json:"version"`
	EligibilitySHA256 string `json:"eligibility_sha256"`
	Reason            string `json:"reason"`
}

// Acknowledge says that the researcher knows what has been seen since. It allows
// no run, whether or not one is still open.
func (s *Store) Acknowledge(study refs.Study, by refs.Actor, q AcknowledgeRequest) error {
	_, err := s.write(study, by, q.RequestID, "acknowledge", q, func(o *op) error {
		x, err := o.state(q.ID, q.Version)
		if err != nil {
			return err
		}
		if err = x.can("acknowledge"); err != nil {
			return err
		}
		e, err := o.current(x)
		if err != nil {
			return err
		}
		if blank(q.Reason) {
			return invalid("reason")
		}
		if e.SHA256 != q.EligibilitySHA256 {
			return ErrEligibility
		}
		return o.happen(x, Event{Op: "acknowledge", Reason: q.Reason, Eligibility: &e})
	})
	return err
}

// Readiness is everything to know before asking for a run of one arm. It comes
// from what was there before the data were sealed.
type Readiness struct {
	Binding       Binding           `json:"binding"`
	BindingSHA256 string            `json:"binding_sha256"`
	Eligibility   Eligibility       `json:"eligibility"`
	Changed       bool              `json:"eligibility_changed"`
	Simulation    design.SimSummary `json:"simulation"`
	Inputs        []string          `json:"inputs"`
	Scripts       []design.Input    `json:"scripts"`
	PublishedN    int               `json:"published_n"`
	Risks         []design.Note     `json:"risks"`
}

func (s *Store) Readiness(study refs.Study, id string, version int, arm string, caps *Caps) (Readiness, error) {
	return answer(s, study, func(o *op) (Readiness, error) {
		var out Readiness
		x, err := o.state(id, version)
		if err != nil {
			return Readiness{}, err
		}
		if !x.secret() {
			return Readiness{}, ErrPhase
		}
		a := x.p.arm(arm)
		if a == nil {
			return Readiness{}, invalid("arm")
		}
		if caps == nil {
			caps = &x.p.Caps
		}
		if out.Binding, out.BindingSHA256, err = o.binding(x, *a, *caps); err != nil {
			return Readiness{}, err
		}
		if out.Eligibility, err = o.current(x); err != nil {
			return Readiness{}, err
		}
		out.PublishedN, out.Changed = x.p.Data.PublishedN, x.confirmed != nil && out.Eligibility.of(arm).worse(x.confirmed.of(arm))
		if s.Design.Simulated == nil {
			return Readiness{}, design.ErrNotWired
		}
		if out.Simulation, err = s.Design.Simulated.At(o.Reader, *a.SimulationResult); err != nil {
			return Readiness{}, err
		}
		y, err := o.analysis(*a.Analysis)
		if err != nil {
			return Readiness{}, err
		}
		if out.Inputs, out.Scripts, err = reads(y); err != nil {
			return Readiness{}, err
		}
		out.Risks = []design.Note{note("checked_when_sealed")}
		if out.Eligibility.Independence != New {
			out.Risks = append(out.Risks, note("independence_"+out.Eligibility.Independence))
		}
		if out.Changed {
			out.Risks = append(out.Risks, note("eligibility_changed"))
		}
		if err = o.mayStart(x); err != nil {
			out.Risks = append(out.Risks, note("not_ready"))
		}
		return out, nil
	})
}

var texts = map[string]string{
	"checked_when_sealed":     "数据内容最后核验于封存时；同样大小的替换要到执行前才能发现",
	"independence_overlap":    "这些单位已被看过，不能再称为独立新样本",
	"independence_unverified": "独立性未证实",
	"eligibility_changed":     ErrEligibility.Text,
	"not_ready":               "还缺少分配名单或实际曝光的记录，或封存的文件已改变",
	"shared_exposure":         "共同暴露风险",
}

func note(code string) design.Note { return design.Note{Code: code, Text: texts[code]} }

// reads lists the files that an analysis reads and the scripts that it runs.
func reads(a design.Analysis) (inputs []string, scripts []design.Input, err error) {
	var m baseline.Manifest
	if err = fs.Decode(a.Manifest, &m); err != nil {
		return nil, nil, err
	}
	for _, f := range m.Files {
		if f.Role == "input" {
			inputs = append(inputs, f.Path)
		} else {
			scripts = append(scripts, design.Input{Path: f.Path, SHA256: f.SHA256})
		}
	}
	return inputs, scripts, nil
}
