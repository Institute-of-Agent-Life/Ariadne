package verify

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Item is what somebody wants to see early: the data, or what one run gave.
type Item struct {
	Snapshot string `json:"snapshot"`
	Slot     *Slot  `json:"slot"`
}

const (
	ScopeContent = "content"
	ScopeStatus  = "status"
)

// Impact is a protocol that would no longer be independent.
type Impact struct {
	Protocol     string     `json:"protocol"`
	Version      int        `json:"version"`
	Arms         []string   `json:"arms"`
	Kinds        []string   `json:"kinds"`
	Independence string     `json:"independence"`
	Pending      []Required `json:"pending"` // judgments that are not in yet
}

type Preview struct {
	Item     Item     `json:"item"`
	Scope    string   `json:"scope"`
	Identity string   `json:"identity"`
	Token    string   `json:"ref_token"`
	Impacts  []Impact `json:"impacts"`
	Events   []int    `json:"events"` // how far each of these protocols had come
	SHA256   string   `json:"preview_sha256"`
}

// PreviewPeek says what a look would cost, and shows nothing.
func (s *Store) PreviewPeek(study refs.Study, by refs.Actor, item Item, scope string) (Preview, error) {
	if !by.IsResearcher() {
		return Preview{}, refs.ErrIdentity
	}
	var out Preview
	err := s.read(study, func(o *op) (err error) {
		out, _, err = o.preview(identity(by), item, scope)
		return err
	})
	return out, err
}

func (o *op) preview(who string, item Item, scope string) (Preview, *Use, error) {
	out := Preview{Item: item, Scope: scope, Identity: who, Impacts: []Impact{}, Events: []int{}}
	e, u, at, err := o.look(who, item, scope)
	if err != nil {
		return out, nil, err
	}
	token, err := o.tokened(at)
	if err != nil {
		return out, nil, err
	}
	if token != nil {
		out.Token = token.Token
	}
	err = o.each(func(x *state) error {
		n, err := o.latest(x.id)
		if err != nil || !x.secret() && (x.phase != Drafted || x.version != n) {
			return err
		}
		i, err := o.impact(x, e)
		if err == nil && i != nil {
			out.Impacts, out.Events = append(out.Impacts, *i), append(out.Events, len(x.events))
		}
		return err
	})
	if err != nil {
		return out, nil, err
	}
	out.SHA256, err = digest([]any{out.Item, out.Scope, out.Identity, out.Token, out.Impacts, out.Events})
	return out, u, err
}

// look finds what an item would show, whatever its run came to.
func (o *op) look(who string, item Item, scope string) (e Exposure, u *Use, at refs.Ref, err error) {
	e = Exposure{View: View{Identity: who, What: "peek", Via: "peek"}}
	if o.store.Seals == nil || o.store.Origins == nil {
		return e, nil, at, design.ErrNotWired
	}
	if (item.Slot == nil) == (item.Snapshot == "") || scope != ScopeContent && (scope != ScopeStatus || item.Slot == nil) {
		return e, nil, at, invalid("item, scope")
	}
	if item.Slot == nil {
		x, err := o.Version("snapshot", item.Snapshot, 0)
		if err != nil {
			return e, nil, at, err
		}
		if err = o.unsealed(who, x.Ref); err != nil {
			return e, nil, at, err
		}
		if by, err := o.closed(who, x.Ref); err != nil || len(by) == 0 {
			return e, nil, at, errors.Join(refs.ErrNotFound, err)
		}
		e.Content = Content{Everything: true, Snapshot: &x.Ref, Use: "peek"}
		return e, nil, x.Ref, nil
	}
	x, err := o.state(item.Slot.Protocol, item.Slot.Version)
	if err != nil {
		return e, nil, at, err
	}
	a := x.arm(armOf(item.Slot.Slot))
	if !x.secret() || a == nil {
		return e, nil, at, refs.ErrNotFound
	}
	i := slices.IndexFunc(a.uses, func(u Use) bool { return u.Slot == item.Slot.Slot && !u.open() })
	if i < 0 {
		return e, nil, at, refs.ErrNotFound
	}
	u, at = &a.uses[i], x.ref
	if o.now.At.Before(u.PublishAt) {
		return e, nil, at, &NotYet{u.PublishAt}
	}
	if err = o.unsealed(who, *x.p.Data.Snapshot); err != nil {
		return e, nil, at, err
	}
	e.Content.Status = item.Slot
	if scope == ScopeContent {
		e.Content, err = o.shownBy(x, a.id)
		e.Content.Status = item.Slot
	}
	return e, u, at, err
}

func (o *op) unsealed(who string, r refs.Ref) error {
	code, err := o.store.Seals.Sealed(who, r)
	switch {
	case err != nil:
		return err
	case code == ErrSealedRound.Code:
		return ErrSealedRound
	case code != "":
		return ErrSealedSet
	}
	return nil
}

// shownBy is what the report of an arm shows: each of its comparisons on the
// units of the snapshot.
func (o *op) shownBy(x *state, arm string) (Content, error) {
	c := Content{Snapshot: x.p.Data.Snapshot, Use: "confirm"}
	a, err := o.analysis(*x.p.arm(arm).Analysis)
	if err != nil {
		return c, err
	}
	c.Comparisons = []Named{{a.Primary.Outcome, a.Primary.Contrast.Term}}
	for _, k := range a.Comparisons {
		c.Comparisons = append(c.Comparisons, Named{k.Outcome, k.Contrast.Term})
	}
	return c, nil
}

// impact compares a protocol with and without one more view.
func (o *op) impact(x *state, e Exposure) (*Impact, error) {
	before, err := o.current(x)
	if err != nil {
		return nil, err
	}
	after, err := o.eligibility(x.id, x.version, x.p, &e)
	if err != nil || !after.worse(before) {
		return nil, err
	}
	out := &Impact{Protocol: x.id, Version: x.version, Arms: []string{}, Kinds: []string{}, Independence: after.Independence, Pending: []Required{}}
	for _, a := range after.Affected {
		if slices.ContainsFunc(before.Affected, func(b Affected) bool { return same(a, b) }) {
			continue
		}
		if !slices.Contains(out.Arms, a.Arm) {
			out.Arms = append(out.Arms, a.Arm)
		}
		if !slices.Contains(out.Kinds, a.Kind) {
			out.Kinds = append(out.Kinds, a.Kind)
		}
	}
	for _, r := range x.p.Reveal.Required {
		y, err := o.round(r.Round)
		if err != nil {
			return nil, err
		}
		if seats := y.pending(r.Seats); len(seats) > 0 {
			out.Pending = append(out.Pending, Required{r.Round, seats})
		}
	}
	return out, nil
}

type PeekRequest struct {
	RequestID     string `json:"request_id"`
	Item          Item   `json:"item"`
	Scope         string `json:"scope"`
	PreviewSHA256 string `json:"preview_sha256"`
}

// Peeked is what the look gave. For a snapshot it only says that the data may
// be read now.
type Peeked struct {
	Exposure int     `json:"exposure"`
	Status   *Status `json:"status"`
	Report   *Report `json:"report"`
}

// Peek shows something early. That it was seen is on record before anything
// comes back.
func (s *Store) Peek(study refs.Study, by refs.Actor, q PeekRequest) (Peeked, error) {
	if s.Reports == nil {
		return Peeked{}, design.ErrNotWired
	}
	r, err := s.write(study, by, q.RequestID, "peek", q, func(o *op) error {
		p, u, err := o.preview(identity(by), q.Item, q.Scope)
		if err != nil {
			return err
		}
		if p.SHA256 != q.PreviewSHA256 {
			return ErrChanged
		}
		e, _, _, err := o.look(identity(by), q.Item, q.Scope)
		if err != nil {
			return err
		}
		if u != nil && q.Scope == ScopeContent {
			e.Content = u.saw(e.Content)
		}
		return o.expose(e)
	})
	if err != nil {
		return Peeked{}, err
	}
	out := Peeked{}
	var use *Use
	err = s.read(study, func(o *op) error {
		for _, x := range r.Outputs {
			if x.Ref.Kind == "exposure" {
				e, err := refs.Read[Exposure](x)
				if err != nil {
					return err
				}
				out.Exposure = e.Seq
			}
		}
		if q.Item.Slot == nil {
			return nil
		}
		x := *q.Item.Slot
		use, err = o.find(func(u Use) bool { return u.Protocol == x.Protocol && u.Version == x.Version && u.Slot == x.Slot })
		return err
	})
	if err != nil || use == nil {
		return out, err
	}
	out.Status = use.status()
	if q.Scope == ScopeContent && use.Result {
		x, err := s.Reports.Report(study, use.Run)
		if err != nil {
			return Peeked{}, err
		}
		out.Report = &x
	}
	return out, nil
}

// saw is what was seen of a use in the end. One without a result showed only
// that there is none.
func (u Use) saw(c Content) Content {
	status := &Slot{u.Protocol, u.Version, u.Slot}
	if !u.Result {
		return Content{Status: status}
	}
	c.Status, c.Runs = status, []string{u.Run}
	return c
}
