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
	Protocol     string    `json:"protocol"`
	Version      int       `json:"version"`
	Arms         []string  `json:"arms"`
	Kinds        []string  `json:"kinds"`
	Independence string    `json:"independence"`
	Pending      []Awaited `json:"pending"` // judgments that are not in yet
}

// byStatus says that somebody learns how a run ended. No estimate comes with that, so
// nothing becomes less independent by it.
const byStatus = "execution_status"

// Position says how far a version had come, as everybody may see it: what the
// researcher did, and every dispatch with its time of publication. How a run went
// is not in it, or the digest of a preview would tell.
type Position struct {
	Target
	Phase  string `json:"phase"`
	Events int    `json:"events"`
	Runs   []Run  `json:"runs"`
}

// Preview is what a look would cost. Token stands for exactly what would be
// shown, and Positions are those of the versions that it belongs to and of the
// ones that it affects, so that no agreement outlives what it was about.
type Preview struct {
	Item      Item       `json:"item"`
	Scope     string     `json:"scope"`
	Identity  Identity   `json:"identity"`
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
	return answer(s, study, func(o *op) (Preview, error) {
		p, _, _, err := o.preview(IdentityOf(by), item, scope)
		return p, err
	})
}

func (o *op) preview(who Identity, item Item, scope string) (Preview, Exposure, *Use, error) {
	out := Preview{Item: item, Scope: scope, Identity: who, Impacts: []Impact{}, Positions: []Position{}}
	e, u, token, err := o.look(who, item, scope)
	if err != nil {
		return Preview{}, Exposure{}, nil, err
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
			out.Positions = append(out.Positions, o.position(x))
		}
		return nil
	})
	if err != nil {
		return Preview{}, Exposure{}, nil, err
	}
	if out.SHA256, err = digest([]any{out.Item, out.Scope, out.Identity, out.Token, out.Impacts, out.Positions}); err != nil {
		return Preview{}, Exposure{}, nil, err
	}
	return out, e, u, nil
}

func (o *op) position(x *state) Position {
	out := Position{Target{x.id, x.version}, o.publicPhase(x), len(x.events), []Run{}}
	for _, a := range x.arms {
		for _, u := range a.uses {
			out.Runs = append(out.Runs, o.shown(u))
		}
	}
	return out
}

// look finds what an item would show, whatever its run came to.
func (o *op) look(who Identity, item Item, scope string) (e Exposure, u *Use, token string, err error) {
	defer func() {
		if err != nil {
			e, u, token = Exposure{}, nil, ""
		}
	}()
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
		if err = o.nameable(x.Ref); err != nil {
			return e, nil, "", err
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
	if err = o.unsealed(who, x.data(*u)...); err != nil {
		return e, nil, "", err
	}
	if err = o.nameable(x.data(*u)...); err != nil {
		return e, nil, "", err
	}
	e.Content = Content{Status: item.Slot}
	if scope == ScopeContent {
		e.Content, err = o.shownBy(*u)
	}
	return e, u, u.Token, err
}

// unsealed asks whether somebody may see all of these snapshots. The answer is the
// same for each of them.
func (o *op) unsealed(who Identity, list ...refs.Ref) error {
	for _, r := range list {
		code, err := o.store.Seals.Sealed(o.View, who, r)
		switch {
		case err != nil:
			return err
		case code == ErrSealedRound.Code:
			return ErrSealedRound
		case code != "":
			return ErrSealedSet
		}
	}
	return nil
}

// nameable makes sure that an answer can name all of these, and what the snapshots
// were made of. It is asked before anything goes on record and whatever came of the
// run, so that a refusal is no look, and the same for every run. An analysis has no
// token that could be lost.
func (o *op) nameable(list ...refs.Ref) error {
	for _, r := range list {
		_, err := o.public(r)
		if err == nil && r.Kind == "snapshot" {
			var x Snapshot
			if x, err = o.snapshot(r); dead(err) {
				continue // it counts as something that nobody knows
			}
			if err == nil {
				_, err = o.public(x.Source)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// data lists the snapshots that a result comes from: the one that was locked, and
// what the runs were really given.
func (x *state) data(uses ...Use) []refs.Ref {
	out := []refs.Ref{*x.p.Data.Snapshot}
	for _, u := range uses {
		if u.Used != nil && !slices.Contains(out, u.Used.Snapshot) {
			out = append(out, u.Used.Snapshot)
		}
	}
	return out
}

// impact compares a protocol with and without one more view.
func (o *op) impact(x *state, e Exposure) (*Impact, error) {
	before, err := o.current(x)
	if err != nil {
		return nil, err
	}
	after, err := o.eligibility(x.id, x.version, x.p, &e)
	if err != nil {
		return nil, err
	}
	learns := false
	if s := e.Content.Status; s != nil && s.Protocol == x.id && s.Version == x.version {
		known, err := o.known(x, s.Slot)
		if err != nil {
			return nil, err
		}
		learns = !known
	}
	more, doubts := after.since(before)
	if len(more)+len(doubts) == 0 && !learns {
		return nil, nil
	}
	out := &Impact{Protocol: x.id, Version: x.version, Arms: []string{}, Kinds: []string{}, Independence: after.Independence, Pending: []Awaited{}}
	for _, a := range more {
		out.Arms = append(out.Arms, a.Arm)
		if !slices.Contains(out.Kinds, a.Kind) {
			out.Kinds = append(out.Kinds, a.Kind)
		}
	}
	for _, r := range doubts {
		out.Arms = append(out.Arms, r.Arm)
	}
	if learns {
		out.Arms, out.Kinds = append(out.Arms, armOf(e.Content.Status.Slot)), append(out.Kinds, byStatus)
	}
	slices.Sort(out.Arms)
	out.Arms = slices.Compact(out.Arms)
	for _, r := range x.p.Reveal.Required {
		y, err := o.round(r.Round)
		if err != nil {
			return nil, err
		}
		if seats := y.pending(r.Seats); len(seats) > 0 {
			out.Pending = append(out.Pending, Awaited{r.Round, seats})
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
		p, e, u, err := o.preview(IdentityOf(by), q.Item, q.Scope)
		if err != nil {
			return err
		}
		if p.SHA256 != q.PreviewSHA256 {
			return ErrChanged
		}
		e.Shown = &Shown{}
		if u != nil {
			if e.Content, e.Shown, _, err = o.disclose(*u, q.Scope == ScopeContent); err != nil {
				// To hear that the report cannot be read is to hear that there is one.
				if e.Content, e.Shown, _, err = o.disclose(*u, false); err != nil {
					return err
				}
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
		if q.Scope == ScopeContent && out.Status != nil && out.Status.Result {
			return Peeked{}, refs.ErrDamaged
		}
		return out, nil
	}
	out.Report, err = answer(s, study, func(o *op) (*PublicReport, error) {
		u, err := o.find(func(u Use) bool { return slices.Contains(e.Content.Runs, u.Run) })
		if err != nil {
			return nil, err
		}
		if u == nil || u.ReportSHA256 != e.Shown.ReportSHA256 {
			return nil, refs.ErrDamaged
		}
		y, _, err := o.report(*u)
		if err != nil {
			return nil, err
		}
		return o.publicReport(y)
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
		return Content{}, nil, nil, err
	}
	shown.ReportSHA256 = sha
	if c, err = o.shownBy(u); err != nil {
		return Content{}, nil, nil, err
	}
	c.Runs = []string{u.Run}
	return c, shown, &r, nil
}
