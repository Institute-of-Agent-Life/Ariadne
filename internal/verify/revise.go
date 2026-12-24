package verify

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Before and After say whether a standard was locked before anything was seen
// that speaks about it.
const (
	Before = "before"
	After  = "after"
)

// stood finds when a criterion was first locked in the same words about the same
// analysis, and compares that with what was seen: of the version where it began,
// of this one, and of the data that it judges. The worst of them counts. Only the
// versions that this one amends can vouch for it.
func (o *op) stood(x *state, k Criterion, judged ...Protocol) (string, error) {
	first, err := o.first(x, k)
	if err != nil {
		return "", err
	}
	out := Before
	for _, p := range append([]Protocol{first.p, x.p}, judged...) {
		order, err := o.precedes(x.id, p, k.Arm, first.lock.Order, first.lock.Moment)
		if err != nil {
			return "", err
		}
		out = later(out, order)
	}
	return out, nil
}

func (o *op) first(x *state, k Criterion) (*state, error) {
	mine, err := o.standard(x, k)
	if err != nil {
		return nil, err
	}
	first := x
	for at := x; at.p.Amends != nil; {
		if at, err = o.state(x.id, at.p.Amends.Version); err != nil {
			return nil, err
		}
		found := false
		for _, old := range at.p.RevisionCriteria {
			c, err := o.standard(at, old)
			if err != nil {
				return nil, err
			}
			found = found || c.SHA256 == mine.SHA256
		}
		if !found {
			break
		}
		first = at
	}
	return first, nil
}

// precedes compares something that was written with every view that speaks about
// an arm. It takes the worst that can be: a view that may have come first leaves
// the order open.
func (o *op) precedes(id string, p Protocol, arm string, place int, at Moment) (string, error) {
	h, err := o.history()
	if err != nil {
		return "", err
	}
	units, err := o.independence(p, nil, nil)
	if err != nil {
		return "", err
	}
	list, err := o.views(nil)
	if err != nil {
		return "", err
	}
	places := map[int]int{}
	for _, l := range h.order {
		if l.Op == seenOp {
			places[l.Exposure] = l.Seq
		}
	}
	out := Before
	if len(h.gaps) > 0 || !at.Trusted {
		out = Unverified
	}
	for _, e := range list {
		t, err := o.touches(id, p, *p.arm(arm), units, e)
		if err != nil {
			return "", err
		}
		if t.known && len(t.kinds) == 0 {
			continue
		}
		when, sure := e.when()
		// Without its time nobody knows whether a judgment was still closed.
		told := slices.ContainsFunc(t.kinds, func(kind string) bool { return kind != byJudgment || sure })
		// One that was noted without its time was seen before it was noted.
		first := places[e.Seq] < place || at.Trusted && e.Trusted && (e.At.Before(at.At) || sure && !when.After(at.At))
		if first && told {
			return After, nil
		}
		if first || !sure {
			out = Unverified
		}
	}
	return out, nil
}

// Cite names a criterion of a locked version.
type Cite struct {
	Version int    `json:"version"`
	Arm     string `json:"arm"`
	ID      string `json:"id"`
	SHA256  string `json:"criterion_sha256"`
}

type RevisionRequest struct {
	design.Head
	Protocol string      `json:"protocol"`
	Version  int         `json:"version"`
	Cites    []Cite      `json:"cites"`
	Evidence []refs.Ref  `json:"evidence"`
	Current  []Criterion `json:"current"`
	// NewEvidence says that there is more to go by now, with the same standard.
	NewEvidence bool   `json:"new_evidence"`
	Reason      string `json:"reason"`
}

// Cited is a criterion with what the core found out about it.
type Cited struct {
	Cite
	Ref          refs.Ref  `json:"ref"`
	Met          *bool     `json:"met"`
	Order        string    `json:"order"`
	Confirmation *refs.Ref `json:"confirmation"`
}

const (
	CriteriaMet     = "criteria_met"
	CriteriaAdded   = "criteria_added"
	Both            = "both"
	OrderUnverified = "order_unverified"
	Undetermined    = "undetermined"
)

// Revision sets the standard of before, the evidence and the standard of now
// side by side. It changes no conclusion until the researcher adopts it.
type Revision struct {
	Protocol    refs.Ref    `json:"protocol"`
	Cites       []Cited     `json:"cites"`
	Evidence    []refs.Ref  `json:"evidence"`
	Current     []Criterion `json:"current"`
	NewEvidence bool        `json:"new_evidence"`
	Reason      string      `json:"reason"`
	Kind        string      `json:"kind"`
	Moment
	By refs.Actor `json:"by"`
}

// PublicRevision is one as others see it. The evidence may be of a protocol that is
// not revealed.
type PublicRevision struct {
	Revision
	Evidence []PublicRef `json:"evidence"`
}

// Revise writes down why a conclusion should change. Which standard came first
// is for the core to say.
func (s *Store) Revise(study refs.Study, by refs.Actor, q RevisionRequest) (refs.Ref, PublicRevision, error) {
	id := name(q.Head, "revision")
	if !partID.MatchString(id) {
		return refs.Ref{}, PublicRevision{}, invalid("id")
	}
	r, err := s.write(study, by, q.RequestID, "revise", q, func(o *op) error {
		x, err := o.uncovered(q.Protocol, q.Version)
		if err != nil {
			return err
		}
		if len(q.Cites) == 0 || blank(q.Reason) {
			return invalid("cites, reason")
		}
		out := Revision{Protocol: x.ref, Cites: []Cited{}, Evidence: append([]refs.Ref{}, q.Evidence...), Current: append([]Criterion{}, q.Current...),
			NewEvidence: q.NewEvidence, Reason: q.Reason, Moment: o.now, By: by}
		for _, r := range out.Evidence {
			if _, err := o.Resolve(r); err != nil {
				return err
			}
		}
		for _, c := range q.Cites {
			y, err := o.cite(x, c)
			if err != nil {
				return err
			}
			out.Cites = append(out.Cites, y)
		}
		out.Kind = classify(out.Cites, q.NewEvidence)
		_, err = o.put("revision", q.Protocol+"/"+id, q.BaseVersion, out)
		return err
	})
	if err != nil {
		return refs.Ref{}, PublicRevision{}, err
	}
	x, ref, err := output[Revision](r, "revision")
	if err != nil {
		return refs.Ref{}, PublicRevision{}, err
	}
	evidence, err := answer(s, study, func(o *op) ([]PublicRef, error) { return o.publics(x.Evidence) })
	if err != nil {
		return refs.Ref{}, PublicRevision{}, err
	}
	x.Evidence = nil
	return ref, PublicRevision{x, evidence}, nil
}

// uncovered finds a version whose results the researcher may know.
func (o *op) uncovered(id string, version int) (*state, error) {
	x, err := o.state(id, version)
	if err != nil {
		return nil, err
	}
	if x.reveal == nil {
		return nil, ErrPhase
	}
	return x, nil
}

// later takes the worse of two orders.
func later(a, b string) string {
	all := []string{Before, Unverified, After}
	return all[max(slices.Index(all, a), slices.Index(all, b))]
}

// confirmation is about one criterion and one result. Another result needs its
// own, also where the criterion is the same.
type confirmation struct {
	Holds  bool     `json:"holds"`
	Reveal refs.Ref `json:"reveal"`
}

func (c confirmation) same(value json.RawMessage) bool {
	x, err := refs.Read[confirmation](refs.Object{Content: value})
	return err == nil && x.Reveal == c.Reveal
}

// cite checks a criterion against the results of the version that is revised.
// The criterion judges that result, so it has to be older than what was seen of
// both versions, and to mean the same in both.
func (o *op) cite(x *state, c Cite) (out Cited, err error) {
	defer func() {
		if err != nil {
			out = Cited{}
		}
	}()
	out.Cite = c
	y, err := o.state(x.id, c.Version)
	if err != nil {
		return out, err
	}
	if y.lock == nil {
		return out, ErrPhase
	}
	i := slices.IndexFunc(y.p.RevisionCriteria, func(k Criterion) bool { return k.ID == c.ID && k.Arm == c.Arm })
	if i < 0 {
		return out, invalid("cites." + c.ID)
	}
	k := y.p.RevisionCriteria[i]
	if out.Ref, err = o.standard(y, k); err != nil {
		return out, err
	}
	if out.Ref.SHA256 != c.SHA256 {
		return out, ErrChanged
	}
	if x.p.arm(k.Arm) == nil {
		out.Order, err = o.stood(y, k)
		return out, err
	}
	if x.reveal == nil {
		return out, ErrPhase
	}
	shown := x.reveal.Outcomes
	j := slices.IndexFunc(shown, func(a Outcome) bool { return a.Arm == k.Arm && a.Report != nil })
	if j < 0 { // nothing came out that could meet it
		out.Order, err = o.stood(y, k, x.p)
		return out, err
	}
	uses := x.arm(k.Arm).uses
	n := slices.IndexFunc(uses, func(u Use) bool { return u.Slot == shown[j].Slot })
	if n < 0 || uses[n].Used == nil {
		return out, refs.ErrDamaged
	}
	// It is judged as it was settled in the ledger, whatever the reveal says.
	sha, err := refs.Digest(shown[j].Report.report(uses[n].Used.Snapshot))
	if err != nil || sha != uses[n].ReportSHA256 {
		return out, errors.Join(refs.ErrDamaged, err)
	}
	judged, fits := x.judged(y, k, uses[n].Used)
	if out.Order, err = o.stood(y, k, x.p, judged); err != nil {
		return out, err
	}
	if !fits {
		return out, nil
	}
	if k.Kind == Mechanical {
		out.Met = k.met(shown[j].Report.Results)
		return out, nil
	}
	d, err := o.Standing("criterion_confirmed", out.Ref, confirmation{Reveal: x.shown}.same)
	yes := false
	if out.Met = &yes; err != nil || d == nil {
		return out, err
	}
	said, err := refs.Read[confirmation](refs.Object{Content: d.Value})
	yes, out.Confirmation = said.Holds, &d.Ref
	return out, err
}

// classify says what kind of change this is, from when each standard was fixed
// and whether it is met.
func classify(list []Cited, more bool) string {
	all := func(is func(Cited) bool) bool {
		return !slices.ContainsFunc(list, func(c Cited) bool { return !is(c) })
	}
	switch {
	case !all(func(c Cited) bool { return c.Order != Unverified }):
		return OrderUnverified
	case all(func(c Cited) bool { return c.Order == After }):
		return CriteriaAdded
	case more || !all(func(c Cited) bool { return c.Order == Before }):
		return Both
	case all(func(c Cited) bool { return c.Met != nil && *c.Met }):
		return CriteriaMet
	}
	return Undetermined
}

type DecideRequest struct {
	RequestID string `json:"request_id"`
	Kind      string `json:"kind"`
	Protocol  string `json:"protocol"`
	Version   int    `json:"version"`
	// One of these is what the decision is about, as the kind says.
	Criterion *Cite     `json:"criterion"`
	Model     *refs.Ref `json:"model"`
	Revision  *refs.Ref `json:"revision"`

	Value      bool       `json:"value"`
	Basis      []refs.Ref `json:"basis"`
	Reason     string     `json:"reason"`
	Supersedes *string    `json:"supersedes"`
}

// Decide records what only the researcher can judge: that the evidence is enough
// for a criterion, what it means for a mechanism, and that a revision holds.
func (s *Store) Decide(study refs.Study, by refs.Actor, q DecideRequest) (refs.Ref, error) {
	r, err := s.write(study, by, q.RequestID, "decide", q, func(o *op) error {
		x, err := o.uncovered(q.Protocol, q.Version)
		if err != nil {
			return err
		}
		if blank(q.Reason) {
			return invalid("reason")
		}
		target, err := o.target(x, q)
		if err != nil {
			return err
		}
		var content any = q.Value
		var same func(json.RawMessage) bool
		if q.Kind == "criterion_confirmed" {
			c := confirmation{q.Value, x.shown}
			content, same = c, c.same
		}
		value, err := json.Marshal(content)
		if err == nil {
			_, err = o.tx.Decide(refs.Decision{Kind: q.Kind, Target: target, Value: value, Basis: q.Basis, Reason: q.Reason, Supersedes: q.Supersedes}, same)
		}
		return err
	})
	if err != nil {
		return refs.Ref{}, err
	}
	return r.Decisions[0].Ref, nil
}

func (o *op) target(x *state, q DecideRequest) (refs.Ref, error) {
	switch {
	case q.Kind == "criterion_confirmed" && q.Criterion != nil:
		c, err := o.cite(x, *q.Criterion)
		if err != nil {
			return refs.Ref{}, err
		}
		if c.Met == nil {
			return refs.Ref{}, ErrPhase
		}
		y, err := o.state(x.id, c.Version)
		if err == nil && !slices.ContainsFunc(y.p.RevisionCriteria, func(k Criterion) bool { return k.ID == c.ID && k.Arm == c.Arm && k.Kind == Judgment }) {
			err = invalid("criterion") // the core judges the mechanical ones
		}
		if err != nil {
			return refs.Ref{}, err
		}
		return c.Ref, nil
	case q.Kind == "mechanism_interpretation" && q.Model != nil && q.Model.Kind == "model":
		return *q.Model, nil
	case q.Kind == "revision_adopted" && q.Revision != nil && q.Revision.Kind == "revision":
		r, err := load[Revision](o, "revision", *q.Revision)
		if err != nil {
			return refs.Ref{}, err
		}
		last, err := o.Latest("revision", q.Revision.ID)
		if err == nil && (r.Protocol != x.ref || last.Ref != *q.Revision) {
			err = invalid("revision")
		}
		if err != nil {
			return refs.Ref{}, err
		}
		return *q.Revision, nil
	}
	return refs.Ref{}, invalid("kind")
}

// Adopted reports whether a version of a revision is what the researcher goes by.
func (s *Store) Adopted(revision refs.Ref) (bool, error) {
	return answer(s, revision.Study, func(o *op) (bool, error) {
		if _, err := load[Revision](o, "revision", revision); err != nil {
			return false, err
		}
		d, err := o.Standing("revision_adopted", revision, nil)
		return d != nil && d.Target == revision && string(d.Value) == "true", err
	})
}

type CorrectRequest struct {
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Slot      string `json:"slot"`
	Reason    string `json:"reason"`
	Branch    string `json:"branch"`
	// What the arm should have used.
	Analysis         refs.Ref  `json:"analysis"`
	SimulationResult *refs.Ref `json:"simulation_result"`
}

// Correct starts a version with the right analysis after a run used a wrong one.
// The run, and that it was seen, stay on record. So the new version cannot pass
// for one on new units.
func (s *Store) Correct(study refs.Study, by refs.Actor, q CorrectRequest) (Saved, error) {
	return s.save(study, by, design.Head{RequestID: q.RequestID, ID: q.ID, BaseVersion: q.Version}, "correct", q, func(o *op) (Protocol, error) {
		x, err := o.uncovered(q.ID, q.Version)
		if err != nil {
			return Protocol{}, err
		}
		arm := armOf(q.Slot)
		a := x.arm(arm)
		if a == nil || blank(q.Reason) || blank(q.Branch) {
			return Protocol{}, invalid("slot, reason, branch")
		}
		i := slices.IndexFunc(a.uses, func(u Use) bool { return u.Slot == q.Slot && u.Run != "" && u.Used != nil })
		if i < 0 {
			return Protocol{}, refs.ErrNotFound
		}
		p := x.p
		p.Arms = slices.Clone(p.Arms)
		p.arm(arm).Analysis, p.arm(arm).SimulationResult = &q.Analysis, q.SimulationResult
		p.Origin.Branch, p.Origin.Reason = q.Branch, q.Reason
		p.Corrects = &Wrong{x.ref, q.Slot, a.uses[i].Run, q.Reason}
		// What was received belongs to one version, and an assignment to one analysis.
		p.Received = nil
		if p.Launch != nil {
			reasons, err := o.launching(p, q.Version+1, p.Launch, nil)
			if err != nil {
				return Protocol{}, err
			}
			if len(reasons) > 0 {
				p.Launch = nil
			}
		}
		return p, nil
	})
}

// corrects holds a draft to the run that it corrects. Whatever else is filled in,
// it may not go back to what that run used, or to its branch.
func (o *op) corrects(p Protocol) error {
	w := p.Corrects
	x, err := o.state(w.Protocol.ID, w.Protocol.Version)
	if err != nil {
		return err
	}
	arm := armOf(w.Slot)
	a := x.arm(arm)
	if a == nil || x.ref != w.Protocol {
		return refs.ErrDamaged
	}
	i := slices.IndexFunc(a.uses, func(u Use) bool { return u.Slot == w.Slot && u.Run == w.Run && u.Used != nil })
	if i < 0 {
		return refs.ErrDamaged
	}
	if p.Origin.Branch == x.p.Origin.Branch {
		return invalid("branch")
	}
	// What counts is what the run really used, and not what was locked.
	if b := p.arm(arm); b != nil && b.Analysis != nil && p.Data.Snapshot != nil && p.inputs(*b) == *a.uses[i].Used {
		return refuse("same_analysis")
	}
	return nil
}
