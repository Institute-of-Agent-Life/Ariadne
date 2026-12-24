package verify

import (
	"fmt"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	New        = "new"
	Seen       = "overlap"
	Unverified = "unverified"
)

// Affected is one reason why an arm is no longer independent: units that were
// seen with the outcome, a result, or a judgment that was still closed. Without an
// arm it is about all of them. Keys lists only units that somebody was shown.
type Affected struct {
	Kind     string    `json:"kind"`
	Arm      string    `json:"arm"`
	Exposure int       `json:"exposure"`
	Identity Identity  `json:"identity"`
	Source   PublicRef `json:"source"`
	Count    int       `json:"count"`
	Keys     []string  `json:"keys"`
}

const (
	bySample   = "sample"
	byResult   = "result"
	byJudgment = "judgment"
	byPilot    = "pilot"
)

// Basis says how far each log had been read.
type Basis struct {
	Log  string `json:"log"`
	From int    `json:"from_seq"`
	To   int    `json:"to_seq"`
}

// Reason is why something cannot be verified, for one arm or for all of them.
type Reason struct {
	Code string `json:"code"`
	Arm  string `json:"arm"`
}

// Eligibility says whether a protocol still confirms anything on units that were
// new. Clear lists the arms that nothing has touched.
type Eligibility struct {
	Independence string     `json:"independence"`
	Affected     []Affected `json:"affected"`
	Clear        []string   `json:"clear"`
	Reasons      []Reason   `json:"reasons"`
	Status       []string   `json:"status_known"`
	Basis        []Basis    `json:"basis"`
	SHA256       string     `json:"eligibility_sha256"`
}

type independence struct {
	design.Independence
	sample *design.Sample // nil when the units cannot be compared with anything
	whole  bool           // no row of the data is without a unit
}

func (x independence) overlaps() []Overlap {
	out := []Overlap{}
	for _, b := range x.Batches {
		if b.Count > 0 {
			out = append(out, Overlap{b.Source, b.Domain, b.Count, b.Decision})
		}
	}
	return out
}

// independence compares the units of a protocol with the pilots, and with the
// views that say something about the outcomes of these arms.
func (o *op) independence(p Protocol, arms []Arm, extra *Exposure) (independence, error) {
	out := independence{Independence: design.Independence{State: Unverified}}
	if p.Data.Snapshot == nil {
		return out, nil
	}
	i, x, err := o.index(*p.Data.Snapshot)
	if err != nil {
		return independence{}, gone(err)
	}
	if i == nil || x.Domain == nil {
		return out, nil
	}
	if out.sample = o.samples[p.Data.Snapshot.ID]; out.sample == nil {
		if out.sample, err = o.Sample(*x.Domain, x.Source, i.Keys); err != nil {
			return independence{}, err
		}
		o.samples[p.Data.Snapshot.ID] = out.sample
	}
	main, err := o.primaries(arms)
	if err != nil {
		return independence{}, err
	}
	list, err := o.views(extra)
	if err != nil {
		return independence{}, err
	}
	seen := []design.Batch{}
	for _, e := range list {
		if !slices.ContainsFunc(main, func(c design.Comparison) bool { return e.Content.about(c) }) {
			continue
		}
		b, err := o.batch(e)
		if err != nil {
			return independence{}, err
		}
		seen = append(seen, b)
	}
	if out.Independence, err = out.sample.Independence(seen, true); err != nil {
		return independence{}, err
	}
	if out.whole = i.Complete; !out.whole {
		out.State = Unverified
	}
	return out, nil
}

// views lists all that was shown, with one more view that is only considered.
func (o *op) views(extra *Exposure) ([]Exposure, error) {
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	for _, e := range h.exposures[len(h.reached):] {
		list, err := o.reach(e)
		if err != nil {
			return nil, err
		}
		h.reached = append(h.reached, list)
	}
	out := slices.Concat(h.reached...)
	if extra != nil {
		e := *extra
		e.Seq, e.Moment = len(h.exposures)+1, o.now
		out = append(out, e)
	}
	return out, nil
}

func (o *op) primaries(arms []Arm) ([]design.Comparison, error) {
	out := []design.Comparison{}
	for _, a := range arms {
		if a.Analysis == nil {
			continue
		}
		x, err := o.analysis(*a.Analysis)
		if err != nil {
			return nil, err
		}
		out = append(out, x.Primary)
	}
	return out, nil
}

// touch says what one view means for one arm. Known is false when nobody can
// tell.
type touch struct {
	kinds []string
	count int
	keys  []string
	known bool
}

func (o *op) touches(id string, p Protocol, a Arm, x independence, e Exposure) (touch, error) {
	t, c := touch{known: !e.Content.Unknown}, e.Content
	an, err := o.analysis(*a.Analysis)
	if err != nil {
		return touch{}, err
	}
	mine := false
	if s := c.Status; s != nil && s.Protocol == id && (c.tells() || c.Unknown) {
		wrong, err := o.corrected(id, p)
		if err != nil {
			return touch{}, err
		}
		mine = armOf(s.Slot) == a.ID || slices.Contains(wrong, *s)
	}
	if mine || c.Snapshot != nil && same(c.Snapshot, p.Data.Snapshot) && c.shows(an.Primary) {
		t.kinds = append(t.kinds, byResult)
	}
	for _, j := range c.Judgments {
		early, known, err := o.unopened(p, j, e)
		if err != nil {
			return touch{}, err
		}
		t.known = t.known && known
		if early && !slices.Contains(t.kinds, byJudgment) {
			t.kinds = append(t.kinds, byJudgment)
		}
	}
	if !c.about(an.Primary) {
		return t, nil
	}
	if x.sample == nil {
		t.known = false
		return t, nil
	}
	b, err := o.batch(e)
	if err != nil {
		return touch{}, err
	}
	found, whole, err := x.sample.Compare(b)
	if err != nil {
		return touch{}, err
	}
	if t.count, t.keys = found.Count, found.Keys; t.count > 0 {
		t.kinds = append(t.kinds, bySample)
	}
	t.known = t.known && whole && x.whole
	return t, nil
}

// corrected lists the runs that a version or one before it corrects. They count as
// seen for each of its arms, or a new arm would know nothing of them.
func (o *op) corrected(id string, p Protocol) ([]Slot, error) {
	out := []Slot{}
	for {
		if w := p.Corrects; w != nil {
			out = append(out, Slot{id, w.Protocol.Version, w.Slot})
		}
		if p.Amends == nil {
			return out, nil
		}
		x, err := o.state(id, p.Amends.Version)
		if err != nil {
			return nil, err
		}
		p = x.p
	}
}

// unopened reports whether a judgment that belongs to a protocol may have been
// seen before its round was opened. Known is false when it may be one of a round that
// the protocol waits for, and nobody can tell: it has the name of that and is not the
// same, or leads nowhere.
func (o *op) unopened(p Protocol, j Judged, e Exposure) (early, known bool, err error) {
	awaits := func(is func(refs.Ref) bool) bool {
		return slices.ContainsFunc(p.Reveal.Required, func(r Required) bool { return is(r.Round) })
	}
	if !awaits(func(r refs.Ref) bool { return r == j.Round }) {
		if len(p.Reveal.Required) == 0 {
			return false, true, nil
		}
		if err = o.resolves([]link{{&j.Round, "round", ""}}); err != nil && !dead(err) {
			return false, false, err
		}
		return false, err == nil && !awaits(func(r refs.Ref) bool { return r.ID == j.Round.ID }), nil
	}
	r, err := o.round(j.Round)
	if err != nil {
		return false, false, err
	}
	at, sure := e.when()
	return r.Opened == nil || !sure || at.Before(*r.Opened), true, nil
}

// eligibility goes through everything that was seen. Extra is a view that is only
// considered.
func (o *op) eligibility(id string, version int, p Protocol, extra *Exposure) (Eligibility, error) {
	out := Eligibility{Affected: []Affected{}, Clear: []string{}, Reasons: []Reason{}, Status: []string{}, Basis: []Basis{}}
	unsure := func(code, arm string) {
		if r := (Reason{code, arm}); !slices.Contains(out.Reasons, r) {
			out.Reasons = append(out.Reasons, r)
		}
	}
	x, err := o.independence(p, nil, nil)
	if err != nil {
		return Eligibility{}, err
	}
	h, err := o.history()
	if err != nil {
		return Eligibility{}, err
	}
	for _, g := range h.gaps {
		unsure("log."+g, "")
	}
	if !o.now.Trusted {
		unsure("clock", "")
	}
	if x.State == Unverified {
		unsure("units", "")
	}
	uses, err := o.uses(id)
	if err != nil {
		return Eligibility{}, err
	}
	list, err := o.views(extra)
	if err != nil {
		return Eligibility{}, err
	}
	for _, b := range x.Batches {
		if b.Use == "pilot" && b.Count > 0 {
			source, err := o.public(b.Source)
			if err != nil {
				return Eligibility{}, err
			}
			out.Affected = append(out.Affected, Affected{Kind: byPilot, Source: source, Count: b.Count, Keys: b.Keys})
		}
	}
	for _, a := range p.Arms {
		if a.Analysis == nil {
			unsure("analysis", a.ID)
			continue
		}
		own, err := o.independence(p, []Arm{a}, extra)
		if err != nil {
			return Eligibility{}, err
		}
		if own.State == Unverified && x.State != Unverified {
			unsure("units", a.ID)
		}
		for _, u := range uses {
			// What came out does not come from the data that were locked.
			if u.Version == version && u.Arm == a.ID && u.Used != nil && *u.Used != p.inputs(a) {
				unsure("inputs."+u.Slot, a.ID)
			}
		}
		n := len(out.Affected)
		for _, e := range list {
			if s := e.Content.Status; s != nil && !e.Content.tells() && !e.Content.Unknown && s.Protocol == id && s.Version == version && armOf(s.Slot) == a.ID && !slices.Contains(out.Status, s.Slot) {
				out.Status = append(out.Status, s.Slot)
			}
			t, err := o.touches(id, p, a, x, e)
			if err != nil {
				return Eligibility{}, err
			}
			if !t.known {
				unsure(fmt.Sprintf("exposure.%d", e.Seq), a.ID)
			}
			if len(t.kinds) == 0 {
				continue
			}
			if _, sure := e.when(); !sure {
				unsure(fmt.Sprintf("time.%d", e.Seq), a.ID)
			}
			b, err := o.batch(e)
			if err != nil {
				return Eligibility{}, err
			}
			source, err := o.public(b.Source)
			if err != nil {
				return Eligibility{}, err
			}
			for _, kind := range t.kinds {
				y := Affected{Kind: kind, Arm: a.ID, Exposure: e.Seq, Identity: e.Identity, Source: source, Keys: []string{}}
				if kind == bySample {
					y.Count, y.Keys = t.count, t.keys
				}
				out.Affected = append(out.Affected, y)
			}
		}
		if len(out.Affected) == n {
			out.Clear = append(out.Clear, a.ID)
		}
	}
	out.Independence = out.sum()
	for _, x := range h.order {
		if x.Op == readOp {
			i := slices.IndexFunc(out.Basis, func(b Basis) bool { return b.Log == x.Log })
			if i < 0 {
				i, out.Basis = len(out.Basis), append(out.Basis, Basis{Log: x.Log, From: 1})
			}
			out.Basis[i].To = x.Lines
		}
	}
	// A log that grows without touching this protocol leaves the digest alone.
	if out.SHA256, err = digest([]any{out.Independence, out.Affected, out.Reasons, out.Status}); err != nil {
		return Eligibility{}, err
	}
	return out, nil
}

func (e Eligibility) sum() string {
	switch {
	case len(e.Reasons) > 0:
		return Unverified
	case len(e.Affected) > 0:
		return Seen
	}
	return New
}

// of is the part that concerns one arm.
func (e Eligibility) of(arm string) Eligibility {
	e.Affected = slices.DeleteFunc(slices.Clone(e.Affected), func(a Affected) bool { return a.Arm != "" && a.Arm != arm })
	e.Reasons = slices.DeleteFunc(slices.Clone(e.Reasons), func(r Reason) bool { return r.Arm != "" && r.Arm != arm })
	e.Independence = e.sum()
	return e
}

// since is what came to light after an earlier look. To know that a run has ended
// is no estimate, and takes nothing away.
func (e Eligibility) since(before Eligibility) (more []Affected, doubts []Reason) {
	for _, a := range e.Affected {
		if !slices.ContainsFunc(before.Affected, func(b Affected) bool { return same(a, b) }) {
			more = append(more, a)
		}
	}
	for _, r := range e.Reasons {
		if !slices.Contains(before.Reasons, r) {
			doubts = append(doubts, r)
		}
	}
	return more, doubts
}

func (e Eligibility) worse(before Eligibility) bool {
	more, doubts := e.since(before)
	return len(more)+len(doubts) > 0
}

// analysis reads an analysis once.
func (o *op) analysis(ref refs.Ref) (design.Analysis, error) {
	if x, ok := o.read[ref]; ok {
		return x, nil
	}
	x, err := o.Analysis(ref)
	if err != nil {
		return design.Analysis{}, err
	}
	o.read[ref] = x
	return x, nil
}
