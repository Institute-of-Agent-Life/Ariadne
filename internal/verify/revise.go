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

// stood finds when a criterion of one version was first locked in the same words about
// the same analysis, and compares that with what was seen of the data that it judges,
// which are those of version x. Where the standard was never given up between the two,
// it has one age and faces every version from the first one to x, whichever it is
// cited from. Otherwise it is as old as in its own line of versions, and faces these
// and x. The worst of them counts.
func (o *op) stood(from *state, k Criterion, x *state, judged ...Protocol) (string, error) {
	mine, err := o.standard(from, k)
	if err != nil {
		return "", err
	}
	line, err := o.keeps(from, mine)
	if err != nil {
		return "", err
	}
	own, err := o.keeps(x, mine)
	if err != nil {
		return "", err
	}
	first := line[len(line)-1]
	has := func(list []*state, version int) bool {
		return slices.ContainsFunc(list, func(y *state) bool { return y.version == version })
	}
	if has(line, x.version) || has(own, from.version) {
		line = own
	} else if x.p.arm(k.Arm) != nil {
		line = append(line, x)
	}
	for _, y := range line {
		judged = append(judged, y.p)
	}
	out := Before
	for _, p := range judged {
		order, err := o.precedes(x.id, p, k.Arm, first.lock.Order, first.lock.Moment)
		if err != nil {
			return "", err
		}
		out = later(out, order)
	}
	return out, nil
}

// keeps lists a version and those that it amends, as far back as all of them have a
// standard.
func (o *op) keeps(x *state, standard refs.Ref) ([]*state, error) {
	out := []*state{}
	for {
		has := false
		for _, k := range x.p.RevisionCriteria {
			c, err := o.standard(x, k)
			if err != nil {
				return nil, err
			}
			has = has || c.SHA256 == standard.SHA256
		}
		if !has {
			return out, nil
		}
		out = append(out, x)
		if x.p.Amends == nil {
			return out, nil
		}
		var err error
		if x, err = o.state(x.id, x.p.Amends.Version); err != nil {
			return nil, err
		}
	}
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
// not revealed, so no digest that covers it is in here.
type PublicRevision struct {
	Protocol    PublicRef     `json:"protocol"`
	Cites       []PublicCited `json:"cites"`
	Evidence    []PublicRef   `json:"evidence"`
	Current     []Criterion   `json:"current"`
	NewEvidence bool          `json:"new_evidence"`
	Reason      string        `json:"reason"`
	Kind        string        `json:"kind"`
	Moment
	By refs.Actor `json:"by"`
}

type PublicCited struct {
	Cite
	Ref          refs.Ref   `json:"ref"`
	Met          *bool      `json:"met"`
	Order        string     `json:"order"`
	Confirmation *PublicRef `json:"confirmation"`
}

func (o *op) publicRevision(r Revision) (out PublicRevision, err error) {
	out = PublicRevision{Cites: []PublicCited{}, Current: r.Current, NewEvidence: r.NewEvidence, Reason: r.Reason, Kind: r.Kind, Moment: r.Moment, By: r.By}
	if out.Protocol, err = o.public(r.Protocol); err != nil {
		return PublicRevision{}, err
	}
	if out.Evidence, err = o.publics(r.Evidence); err != nil {
		return PublicRevision{}, err
	}
	for _, c := range r.Cites {
		d, err := o.publicOr(c.Confirmation)
		if err != nil {
			return PublicRevision{}, err
		}
		out.Cites = append(out.Cites, PublicCited{c.Cite, c.Ref, c.Met, c.Order, d})
	}
	return out, nil
}

// Revise writes down why a conclusion should change. Which standard came first
// is for the core to say.
func (s *Store) Revise(study refs.Study, by refs.Actor, q RevisionRequest) (PublicRef, PublicRevision, error) {
	id := name(q.Head, "revision")
	if !partID.MatchString(id) {
		return PublicRef{}, PublicRevision{}, invalid("id")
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
		last, err := o.newest(q.Protocol + "/" + id)
		if err != nil && !errors.Is(err, refs.ErrNotFound) {
			return err
		}
		if last.Version != q.BaseVersion {
			return ErrVersion // the journal would show the stored one, with its digests
		}
		ref, err := o.put("revision", q.Protocol+"/"+id, q.BaseVersion, out)
		if err != nil {
			return err
		}
		return o.enter(Order{Op: reviseOp, Stored: &ref})
	})
	if err != nil {
		return PublicRef{}, PublicRevision{}, err
	}
	x, ref, err := output[Revision](r, "revision")
	if err != nil {
		return PublicRef{}, PublicRevision{}, err
	}
	var name PublicRef
	out, err := answer(s, study, func(o *op) (PublicRevision, error) {
		out, err := o.publicRevision(x)
		if err == nil {
			name, err = o.public(ref)
		}
		return out, err
	})
	if err != nil {
		return PublicRef{}, PublicRevision{}, err
	}
	return name, out, nil
}

// enter puts something that was stored in this change into the order of the study.
func (o *op) enter(x Order) error {
	h, err := o.history()
	if err != nil {
		return err
	}
	x.Moment = o.now
	h.next(x)
	return o.sync()
}

// newest is the last version of a revision. The order knows of a later one that is
// gone.
func (o *op) newest(id string) (refs.Ref, error) {
	h, err := o.history()
	if err != nil {
		return refs.Ref{}, err
	}
	var last refs.Ref
	for _, l := range h.order {
		if l.Op == reviseOp && l.Stored.ID == id {
			last = *l.Stored
		}
	}
	x, err := o.Latest("revision", id)
	if last.ID != "" && (errors.Is(err, refs.ErrNotFound) || err == nil && x.Ref != last) || err == nil && last.ID == "" {
		err = refs.ErrDamaged
	}
	return x.Ref, err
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

// matter is what a decision is about: an object, and the result by which it was judged
// if there is one. Decisions about one matter take the place of each other.
type matter struct {
	Kind   string    `json:"kind"`
	Target refs.Ref  `json:"target"`
	Reveal *refs.Ref `json:"reveal"`
}

func (m matter) same(x matter) bool {
	return m.Kind == x.Kind && m.Target.Kind == x.Target.Kind && m.Target.ID == x.Target.ID && same(m.Reveal, x.Reveal)
}

// decided finds the decision that stands, and holds it to the order of the study.
// Without the last one the one before it would stand again.
func (o *op) decided(m matter) (*refs.Decided, error) {
	var about func(json.RawMessage) bool
	if m.Reveal != nil {
		about = confirmation{Reveal: *m.Reveal}.same
	}
	d, err := o.Standing(m.Kind, m.Target, about)
	if err != nil {
		return nil, err
	}
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	var last *refs.Ref
	for _, l := range h.order {
		if l.Op == decideOp && l.Matter.same(m) {
			last = l.Stored
		}
	}
	if (d == nil) != (last == nil) || d != nil && d.Ref != *last {
		return nil, refs.ErrDamaged
	}
	return d, nil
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
		out.Order, err = o.stood(y, k, x)
		return out, err
	}
	if x.reveal == nil {
		return out, ErrPhase
	}
	shown := x.reveal.Outcomes
	j := slices.IndexFunc(shown, func(a Outcome) bool { return a.Arm == k.Arm && a.Report != nil })
	if j < 0 { // nothing came out that could meet it
		out.Order, err = o.stood(y, k, x)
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
	if out.Order, err = o.stood(y, k, x, judged); err != nil {
		return out, err
	}
	if !fits {
		return out, nil
	}
	if k.Kind == Mechanical {
		out.Met = k.met(shown[j].Report.Results)
		return out, nil
	}
	d, err := o.decided(matter{"criterion_confirmed", out.Ref, &x.shown})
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
	Revision  *Target   `json:"revision"` // its digest is not known outside

	Value      bool       `json:"value"`
	Basis      []refs.Ref `json:"basis"`
	Reason     string     `json:"reason"`
	Supersedes *string    `json:"supersedes"`
}

// Decide records what only the researcher can judge: that the evidence is enough
// for a criterion, what it means for a mechanism, and that a revision holds.
func (s *Store) Decide(study refs.Study, by refs.Actor, q DecideRequest) (PublicRef, error) {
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
		m := matter{Kind: q.Kind, Target: target}
		var content any = q.Value
		var same func(json.RawMessage) bool
		if q.Kind == "criterion_confirmed" {
			c := confirmation{q.Value, x.shown}
			m.Reveal, content, same = &x.shown, c, c.same
		}
		if _, err = o.decided(m); err != nil {
			return err
		}
		value, err := json.Marshal(content)
		if err != nil {
			return err
		}
		ref, err := o.tx.Decide(refs.Decision{Kind: q.Kind, Target: target, Value: value, Basis: q.Basis, Reason: q.Reason, Supersedes: q.Supersedes}, same)
		if err != nil {
			return err
		}
		return o.enter(Order{Op: decideOp, Stored: &ref, Matter: &m, Supersedes: q.Supersedes})
	})
	if err != nil {
		return PublicRef{}, err
	}
	return answer(s, study, func(o *op) (PublicRef, error) { return o.public(r.Decisions[0].Ref) })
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
	case q.Kind == "revision_adopted" && q.Revision != nil:
		last, err := o.newest(q.Revision.ID)
		if err != nil {
			return refs.Ref{}, err
		}
		r, err := load[Revision](o, "revision", last)
		if err == nil && (r.Protocol != x.ref || last.Version != q.Revision.Version) {
			err = invalid("revision")
		}
		if err != nil {
			return refs.Ref{}, err
		}
		return last, nil
	}
	return refs.Ref{}, invalid("kind")
}

// Adopted reports whether a version of a revision is what the researcher goes by.
func (s *Store) Adopted(study refs.Study, revision Target) (bool, error) {
	return answer(s, study, func(o *op) (bool, error) {
		x, err := o.Version("revision", revision.ID, revision.Version)
		if err != nil {
			return false, err
		}
		h, err := o.history()
		if err != nil {
			return false, err
		}
		if !slices.ContainsFunc(h.order, func(l Order) bool { return l.Op == reviseOp && *l.Stored == x.Ref }) {
			return false, refs.ErrDamaged // the order knows another one by this name
		}
		d, err := o.decided(matter{Kind: "revision_adopted", Target: x.Ref})
		return d != nil && d.Target == x.Ref && string(d.Value) == "true", err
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
// it may not go back to what that run used, or to its branch, and keeps the arm of
// that run under its name.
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
	b := p.arm(arm)
	if b == nil {
		return invalid("arms." + arm)
	}
	// What counts is what the run really used, and not what was locked.
	if b.Analysis != nil && p.Data.Snapshot != nil && p.inputs(*b) == *a.uses[i].Used {
		return refuse("same_analysis")
	}
	return nil
}
