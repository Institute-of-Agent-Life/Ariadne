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

// Position says how far a version had come.
type Position struct {
	Target
	Events int `json:"events"`
}

// Preview is what a look would cost. Token stands for exactly what would be
// shown, and Positions are those of the versions that it belongs to and of the
// ones that it affects, so that no agreement outlives what it was about.
type Preview struct {
	Item      Item       `json:"item"`
	Scope     string     `json:"scope"`
	Identity  string     `json:"identity"`
	Token     string     `json:"ref_token"`
	Impacts   []Impact   `json:"impacts"`
	Positions []Position `json:"positions"`
	SHA256    string     `json:"preview_sha256"`
}

// PreviewPeek says what a look would cost, and shows nothing.
func (s *Store) PreviewPeek(study refs.Study, by refs.Actor, item Item, scope string) (Preview, error) {
	if !by.IsResearcher() {
		return Preview{}, refs.ErrIdentity
	}
	var out Preview
	err := s.read(study, func(o *op) (err error) {
		out, _, _, err = o.preview(identity(by), item, scope)
		return err
	})
	return out, err
}

func (o *op) preview(who string, item Item, scope string) (Preview, Exposure, *Use, error) {
	out := Preview{Item: item, Scope: scope, Identity: who, Impacts: []Impact{}, Positions: []Position{}}
	e, u, token, err := o.look(who, item, scope)
	if err != nil {
		return out, e, nil, err
	}
	out.Token = token
	err = o.each(func(x *state) error {
		n, err := o.latest(x.id)
		if err != nil {
			return err
		}
		owner := x.p.Data.Snapshot != nil && x.p.Data.Snapshot.ID == item.Snapshot
		if s := item.Slot; s != nil {
			owner = x.id == s.Protocol && x.version == s.Version
		}
		if x.secret() || x.phase == Drafted && x.version == n {
			i, err := o.impact(x, e)
			if err != nil {
				return err
			}
			if i != nil {
				out.Impacts, owner = append(out.Impacts, *i), true
			}
		}
		if owner {
			out.Positions = append(out.Positions, Position{Target{x.id, x.version}, len(x.events)})
		}
		return nil
	})
	if err != nil {
		return out, e, nil, err
	}
	out.SHA256, err = digest([]any{out.Item, out.Scope, out.Identity, out.Token, out.Impacts, out.Positions})
	return out, e, u, err
}

// look finds what an item would show, whatever its run came to.
func (o *op) look(who string, item Item, scope string) (e Exposure, u *Use, token string, err error) {
	e = Exposure{View: View{Identity: who, What: "peek", Via: "peek"}}
	if o.store.Seals == nil || o.store.Origins == nil {
		return e, nil, "", design.ErrNotWired
	}
	if (item.Slot == nil) == (item.Snapshot == "") || scope != ScopeContent && (scope != ScopeStatus || item.Slot == nil) {
		return e, nil, "", invalid("item, scope")
	}
	if item.Slot == nil {
		x, err := o.Version("snapshot", item.Snapshot, 0)
		if err != nil {
			return e, nil, "", err
		}
		if err = o.unsealed(who, x.Ref); err != nil {
			return e, nil, "", err
		}
		if by, err := o.closed(who, x.Ref); err != nil || len(by) == 0 {
			return e, nil, "", errors.Join(refs.ErrNotFound, err)
		}
		if ok, err := o.untouched(x.Ref); err != nil || !ok {
			return e, nil, "", errors.Join(refuse("snapshot_changed"), err)
		}
		e.Content = Content{Everything: true, Snapshot: &x.Ref, Use: "peek"}
		public, err := o.public(x.Ref)
		return e, nil, public.Token, err
	}
	x, err := o.state(item.Slot.Protocol, item.Slot.Version)
	if err != nil {
		return e, nil, "", err
	}
	a := x.arm(armOf(item.Slot.Slot))
	if !x.secret() || a == nil {
		return e, nil, "", refs.ErrNotFound
	}
	i := slices.IndexFunc(a.uses, func(u Use) bool { return u.Slot == item.Slot.Slot && !u.open() })
	if i < 0 {
		return e, nil, "", refs.ErrNotFound
	}
	u = &a.uses[i]
	if o.now.At.Before(u.PublishAt) {
		return e, nil, "", &NotYet{u.PublishAt}
	}
	if err = o.unsealed(who, *x.p.Data.Snapshot); err != nil {
		return e, nil, "", err
	}
	e.Content = Content{Status: item.Slot}
	if scope == ScopeContent {
		e.Content, err = o.shownBy(*u)
	}
	return e, u, u.Token, err
}

func (o *op) unsealed(who string, r refs.Ref) error {
	code, err := o.store.Seals.Sealed(o.View, who, r)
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

// impact compares a protocol with and without one more view.
func (o *op) impact(x *state, e Exposure) (*Impact, error) {
	before, err := o.current(x)
	if err != nil {
		return nil, err
	}
	after, err := o.eligibility(x.id, x.version, x.p, &e)
	more, doubts := after.since(before)
	if err != nil || len(more)+len(doubts) == 0 {
		return nil, err
	}
	out := &Impact{Protocol: x.id, Version: x.version, Arms: []string{}, Kinds: []string{}, Independence: after.Independence, Pending: []Required{}}
	for _, a := range more {
		out.Arms = append(out.Arms, a.Arm)
		if !slices.Contains(out.Kinds, a.Kind) {
			out.Kinds = append(out.Kinds, a.Kind)
		}
	}
	for _, r := range doubts {
		out.Arms = append(out.Arms, r.Arm)
	}
	slices.Sort(out.Arms)
	out.Arms = slices.Compact(out.Arms)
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
	Exposure int           `json:"exposure"`
	Status   *Status       `json:"status"`
	Report   *PublicReport `json:"report"`
}

// Peek shows something early. That it was seen is on record before anything
// comes back. The answer is made from that record, so a repeated request shows
// what the first one did, also when the run has gone on since.
func (s *Store) Peek(study refs.Study, by refs.Actor, q PeekRequest) (Peeked, error) {
	if s.Reports == nil {
		return Peeked{}, design.ErrNotWired
	}
	r, err := s.write(study, by, q.RequestID, "peek", q, func(o *op) error {
		p, e, u, err := o.preview(identity(by), q.Item, q.Scope)
		if err != nil {
			return err
		}
		if p.SHA256 != q.PreviewSHA256 {
			return ErrChanged
		}
		e.Shown = &Shown{}
		if u != nil {
			if e.Content, e.Shown, _, err = o.disclose(*u, q.Scope == ScopeContent); err != nil {
				return err
			}
		}
		return o.expose(e)
	})
	if err != nil {
		return Peeked{}, err
	}
	e, err := exposed(r)
	if err != nil {
		return Peeked{}, err
	}
	out := Peeked{Exposure: e.Seq, Status: e.Shown.Status}
	if e.Shown.ReportSHA256 == "" {
		return out, nil
	}
	err = s.read(study, func(o *op) error {
		u, err := o.find(func(u Use) bool { return slices.Contains(e.Content.Runs, u.Run) })
		if err != nil {
			return err
		}
		if u == nil || u.ReportSHA256 != e.Shown.ReportSHA256 {
			return refs.ErrDamaged
		}
		y, _, err := o.report(*u)
		if err != nil {
			return err
		}
		out.Report, err = o.publicReport(y)
		return err
	})
	if err != nil {
		return Peeked{}, err
	}
	return out, nil
}

// disclose is what somebody learns of a use as it stands: how it ended, and what
// it gave if they ask for that and there is something. A use without a result
// shows only that there is none.
func (o *op) disclose(u Use, content bool) (Content, *Shown, *Report, error) {
	c, shown := Content{Status: &Slot{u.Protocol, u.Version, u.Slot}}, &Shown{Status: u.status()}
	if !content || !u.Result {
		return c, shown, nil, nil
	}
	r, sha, err := o.report(u)
	if err != nil {
		return c, nil, nil, err
	}
	shown.ReportSHA256 = sha
	c, err = o.shownBy(u)
	c.Runs = []string{u.Run}
	return c, shown, &r, err
}
