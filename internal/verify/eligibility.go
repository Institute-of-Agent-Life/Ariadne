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
// seen with the outcome, a result, or a judgment that was still closed. Keys
// lists only units that were seen.
type Affected struct {
	Kind     string    `json:"kind"`
	Arm      string    `json:"arm"`
	Exposure int       `json:"exposure"`
	Identity string    `json:"identity"`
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

// Eligibility says whether a protocol still confirms anything on units that were
// new. Clear lists the arms that nothing has touched.
type Eligibility struct {
	Independence string     `json:"independence"`
	Affected     []Affected `json:"affected"`
	Clear        []string   `json:"clear"`
	Reasons      []string   `json:"reasons"` // why it cannot be verified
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

// independence compares the units of a protocol with the pilots and with the
// views that say something about its outcomes.
func (o *op) independence(p Protocol, extra *Exposure) (independence, error) {
	out := independence{Independence: design.Independence{State: Unverified}}
	if p.Data.Snapshot == nil {
		return out, nil
	}
	i, x, err := o.index(*p.Data.Snapshot)
	if err != nil || i == nil || x.Domain == nil {
		return out, err
	}
	if out.sample, err = o.Sample(*x.Domain, x.Source, i.Keys); err != nil {
		return out, err
	}
	main, err := o.primaries(p)
	if err != nil {
		return out, err
	}
	list, err := o.views(extra)
	if err != nil {
		return out, err
	}
	seen := []design.Batch{}
	for _, e := range list {
		if !slices.ContainsFunc(main, func(c design.Comparison) bool { return e.Content.about(c) }) {
			continue
		}
		b, err := o.batch(e)
		if err != nil {
			return out, err
		}
		seen = append(seen, b)
	}
	out.Independence, err = out.sample.Independence(seen, true)
	if out.whole = i.Complete; !out.whole {
		out.State = Unverified
	}
	return out, err
}

// views lists everything seen, with one more that is only considered.
func (o *op) views(extra *Exposure) ([]Exposure, error) {
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	if extra == nil {
		return h.exposures, nil
	}
	e := *extra
	e.Seq, e.Moment = len(h.exposures)+1, o.now
	return append(slices.Clone(h.exposures), e), nil
}

func (o *op) primaries(p Protocol) ([]design.Comparison, error) {
	out := []design.Comparison{}
	for _, a := range p.Arms {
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
	keys  []string
	known bool
}

func (o *op) touches(id string, p Protocol, a Arm, x independence, e Exposure) (touch, error) {
	t, c := touch{known: !e.Content.Unknown}, e.Content
	an, err := o.analysis(*a.Analysis)
	if err != nil {
		return t, err
	}
	uses, err := o.uses(id)
	if err != nil {
		return t, err
	}
	mine := slices.ContainsFunc(uses, func(u Use) bool { return u.Run != "" && u.Arm == a.ID && slices.Contains(c.Runs, u.Run) })
	if mine || c.Snapshot != nil && same(c.Snapshot, p.Data.Snapshot) && c.shows(an.Primary) {
		t.kinds = append(t.kinds, byResult)
	}
	for _, j := range c.Judgments {
		open, err := o.unopened(p, j, e)
		if err != nil {
			return t, err
		}
		if open {
			t.kinds = append(t.kinds, byJudgment)
			break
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
		return t, err
	}
	found, whole, err := x.sample.Compare(b)
	if t.keys = found.Keys; len(t.keys) > 0 {
		t.kinds = append(t.kinds, bySample)
	}
	t.known = t.known && whole && x.whole
	return t, err
}

// unopened reports whether a judgment that belongs to a protocol was seen before
// its round was opened.
func (o *op) unopened(p Protocol, j Judged, e Exposure) (bool, error) {
	if !slices.ContainsFunc(p.Reveal.Required, func(r Required) bool { return r.Round == j.Round }) {
		return false, nil
	}
	r, err := o.round(j.Round)
	return r.Opened == nil || !e.Trusted || e.At.Before(*r.Opened), err
}

// eligibility goes through everything that was seen. Extra is a view that is only
// considered.
func (o *op) eligibility(id string, version int, p Protocol, extra *Exposure) (Eligibility, error) {
	out := Eligibility{Affected: []Affected{}, Clear: []string{}, Reasons: []string{}, Status: []string{}, Basis: []Basis{}}
	unsure := func(reason string) {
		if !slices.Contains(out.Reasons, reason) {
			out.Reasons = append(out.Reasons, reason)
		}
	}
	x, err := o.independence(p, extra)
	if err != nil {
		return out, err
	}
	h, err := o.history()
	if err != nil {
		return out, err
	}
	for _, g := range h.gaps {
		unsure("log." + g)
	}
	if !o.now.Trusted {
		unsure("clock")
	}
	if x.State == Unverified {
		unsure("units")
	}
	list, err := o.views(extra)
	if err != nil {
		return out, err
	}
	for _, b := range x.Batches {
		if b.Use == "pilot" && b.Count > 0 {
			source, err := o.public(b.Source)
			if err != nil {
				return out, err
			}
			out.Affected = append(out.Affected, Affected{Kind: byPilot, Source: source, Count: b.Count, Keys: b.Keys})
		}
	}
	for _, a := range p.Arms {
		if a.Analysis == nil {
			unsure("analysis." + a.ID)
			continue
		}
		n := len(out.Affected)
		for _, e := range list {
			if s := e.Content.Status; s != nil && len(e.Content.Runs) == 0 && s.Protocol == id && s.Version == version && armOf(s.Slot) == a.ID && !slices.Contains(out.Status, s.Slot) {
				out.Status = append(out.Status, s.Slot)
			}
			t, err := o.touches(id, p, a, x, e)
			if err != nil {
				return out, err
			}
			if !t.known {
				unsure(fmt.Sprintf("exposure.%d", e.Seq))
			}
			if len(t.kinds) == 0 {
				continue
			}
			if !e.Trusted {
				unsure(fmt.Sprintf("clock.%d", e.Seq))
			}
			b, err := o.batch(e)
			if err != nil {
				return out, err
			}
			source, err := o.public(b.Source)
			if err != nil {
				return out, err
			}
			for _, kind := range t.kinds {
				y := Affected{Kind: kind, Arm: a.ID, Exposure: e.Seq, Identity: e.Identity, Source: source, Keys: []string{}}
				if kind == bySample {
					y.Count, y.Keys = len(t.keys), t.keys
				}
				out.Affected = append(out.Affected, y)
			}
		}
		if len(out.Affected) == n {
			out.Clear = append(out.Clear, a.ID)
		}
	}
	switch {
	case len(out.Reasons) > 0:
		out.Independence = Unverified
	case len(out.Affected) > 0:
		out.Independence = Seen
	default:
		out.Independence = New
	}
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
	out.SHA256, err = digest([]any{out.Independence, out.Affected, out.Reasons, out.Status})
	return out, err
}

func rank(state string) int { return slices.Index([]string{New, Seen, Unverified}, state) }

// worse reports whether something came to light since the researcher last looked.
// To know that a run has ended is no estimate, and takes nothing away.
func (e Eligibility) worse(before Eligibility) bool {
	if rank(e.Independence) > rank(before.Independence) {
		return true
	}
	return slices.ContainsFunc(e.Affected, func(a Affected) bool {
		return !slices.ContainsFunc(before.Affected, func(b Affected) bool { return same(a, b) })
	})
}

// analysis reads an analysis once.
func (o *op) analysis(ref refs.Ref) (design.Analysis, error) {
	if x, ok := o.read[ref]; ok {
		return x, nil
	}
	x, err := o.Analysis(ref)
	if err == nil {
		o.read[ref] = x
	}
	return x, err
}
