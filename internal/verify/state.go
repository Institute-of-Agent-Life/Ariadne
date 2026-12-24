package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Event is what the researcher did with one version of a protocol. How a run
// went is in the ledger of its uses. Prev is the digest of the line before.
type Event struct {
	Seq  int    `json:"seq"`
	Prev string `json:"prev"`
	Op   string `json:"op"`
	Arm  string `json:"arm,omitempty"`
	Moment
	By            refs.Actor   `json:"by"`
	Authorization string       `json:"authorization,omitempty"`
	Reason        string       `json:"reason,omitempty"`
	Launch        *refs.Ref    `json:"launch,omitempty"`
	Received      *refs.Ref    `json:"received,omitempty"`
	Eligibility   *Eligibility `json:"eligibility,omitempty"` // what the researcher knows of
	Version       int          `json:"superseded_by,omitempty"`
	// Bound is what was stored with the event: the lock, the authorization or the
	// reveal. Its digest keeps that from changing on its own.
	Bound *refs.Ref `json:"bound,omitempty"`
}

// States of an arm.
const (
	ready      = "ready"
	authorized = "authorized"
	running    = "running"
	done       = "done"
	abandoned  = "abandoned"
)

// Phases of a version.
const (
	Drafted   = "draft"
	Locked    = "locked"
	Running   = "running"
	Completed = "completed"
	Revealed  = "revealed"
	Closed    = "closed"
)

// moves are the only things that can happen to an arm.
var moves = map[string][]string{
	ready:      {"authorize", "abandon"},
	authorized: {"dispatch", "abandon"},
	running:    {"release", "settle"},
	done:       {},
	abandoned:  {},
}

// steps are the only things that can happen to a version as a whole. An arm
// moves in the first three phases after the lock.
var steps = map[string][]string{
	Drafted:   {"lock"},
	Locked:    {"arm", "bind", "acknowledge", "supersede", "close"},
	Running:   {"arm", "acknowledge", "supersede", "reveal", "close"},
	Completed: {"arm", "acknowledge", "supersede", "reveal"},
	Revealed:  {"supersede", "close"},
	Closed:    {"supersede"},
}

type armState struct {
	id            string
	state         string
	authorization *Authorization // the last one, unless it was revoked
	uses          []Use
	reason        string // for giving it up
}

// last is the use that hides how the arm stands. One that ended before the data
// were opened hides nothing.
func (a *armState) last() *Use {
	if n := len(a.uses); n > 0 && !a.uses[n-1].open() {
		return &a.uses[n-1]
	}
	return nil
}

type state struct {
	id        string
	version   int
	ref       refs.Ref
	p         Protocol
	phase     string
	lock      *Lock
	reveal    *Reveal
	shown     refs.Ref // of the reveal
	events    []Event
	arms      []*armState
	confirmed *Eligibility // what the researcher last agreed to go on with
	launch    *refs.Ref
	received  *refs.Ref
	now       *Eligibility
}

func (x *state) arm(id string) *armState {
	i := slices.IndexFunc(x.arms, func(a *armState) bool { return a.id == id })
	if i < 0 {
		return nil
	}
	return x.arms[i]
}

func (x *state) can(op string) error {
	if !slices.Contains(steps[x.phase], op) {
		return ErrPhase
	}
	return nil
}

// secret says that a version is locked and its results are not shown yet. That
// it was superseded, or that somebody looked, changes nothing about it.
func (x *state) secret() bool { return !slices.Contains([]string{Drafted, Revealed, Closed}, x.phase) }

func (o *op) state(id string, version int) (*state, error) {
	key := versioned(id, version)
	if x := o.states[key]; x != nil {
		return x, nil
	}
	x := &state{id: id, version: version, phase: Drafted}
	var err error
	if x.p, x.ref, err = o.protocol(id, version); err != nil {
		return nil, err
	}
	x.launch, x.received = x.p.Launch, x.p.Received
	for _, a := range x.p.Arms {
		x.arms = append(x.arms, &armState{id: a.ID, state: ready})
	}
	var places []int
	if x.events, places, err = o.events(id, version); err != nil {
		return nil, err
	}
	for i, e := range x.events {
		if err = o.follow(x, e, places[i]); err != nil {
			return nil, err
		}
	}
	for kind, has := range map[string]bool{"protocol_lock": x.lock != nil, "reveal": x.reveal != nil} {
		_, err := o.Version(kind, key, 0)
		if err != nil && !errors.Is(err, refs.ErrNotFound) {
			return nil, err
		}
		if (err == nil) != has {
			return nil, refs.ErrDamaged
		}
	}
	o.states[key] = x
	if x.phase == Drafted {
		return x, nil
	}
	all, err := o.uses(id)
	if err != nil {
		return nil, err
	}
	for _, u := range all {
		if u.Version != version {
			continue
		}
		if !slices.ContainsFunc(x.events, func(e Event) bool { return e.Op == "authorize" && e.Authorization == u.Authorization && e.Arm == u.Arm }) {
			return nil, refs.ErrDamaged
		}
		a := x.arm(u.Arm)
		a.uses = append(a.uses, u)
	}
	for _, a := range x.arms {
		a.settle()
	}
	if x.phase == Locked {
		x.phase = x.progress()
	}
	return x, nil
}

func (x *state) has(op string) bool {
	return slices.ContainsFunc(x.events, func(e Event) bool { return e.Op == op })
}

// events reads the log of a version and holds it to the order of the study, in
// which each event has its place.
func (o *op) events(id string, version int) (out []Event, places []int, err error) {
	h, err := o.history()
	if err != nil {
		return nil, nil, err
	}
	digests, err := entries(o, "protocol_event", versioned(id, version), &out)
	if err != nil {
		return nil, nil, err
	}
	n, prev := 0, ""
	for _, x := range h.order {
		if x.Protocol != id || x.Version != version {
			continue
		}
		if n == len(out) || x.Lines != n+1 || x.SHA256 != digests[n] || out[n].Prev != prev || x.Op != out[n].Op || !same(x.Moment, out[n].Moment) {
			return nil, nil, refs.ErrDamaged
		}
		n, prev, places = n+1, digests[n], append(places, x.Seq)
	}
	if n != len(out) {
		return nil, nil, refs.ErrDamaged
	}
	return out, places, nil
}

// attached reads what was stored with an event. It has to be the very thing, from
// the same moment and about the same version.
func attached[T any](o *op, x *state, e Event, kind, id string, about func(T) (refs.Ref, Moment)) (*T, error) {
	v, err := o.Version(kind, id, 0)
	if err != nil {
		return nil, errors.Join(refs.ErrDamaged, err)
	}
	out, err := refs.Read[T](v)
	if err != nil {
		return nil, err
	}
	if of, at := about(out); e.Bound == nil || *e.Bound != v.Ref || of != x.ref || !same(at, e.Moment) {
		return nil, refs.ErrDamaged
	}
	return &out, nil
}

// follow applies what the researcher did. Place is that of the event in the order.
func (o *op) follow(x *state, e Event, place int) (err error) {
	if e.Eligibility != nil {
		x.confirmed = e.Eligibility
	}
	a := x.arm(e.Arm)
	if e.Arm != "" && a == nil {
		return refs.ErrDamaged
	}
	switch e.Op {
	case "lock":
		x.phase = Locked
		x.lock, err = attached(o, x, e, "protocol_lock", versioned(x.id, x.version), func(l Lock) (refs.Ref, Moment) { return l.Protocol, l.Moment })
		if err == nil && x.lock.Order != place {
			err = refs.ErrDamaged
		}
	case "authorize":
		a.authorization, err = attached(o, x, e, "authorization", x.id+"/"+e.Authorization, func(g Authorization) (refs.Ref, Moment) { return g.Protocol, g.Moment })
		if err == nil && (a.authorization.ID != e.Authorization || a.authorization.Arm != e.Arm) {
			err = refs.ErrDamaged
		}
	case "revoke":
		if a.authorization == nil || a.authorization.ID != e.Authorization {
			return refs.ErrDamaged
		}
		a.authorization = nil
	case "abandon":
		a.state, a.reason = abandoned, e.Reason
	case "bind":
		if e.Launch != nil {
			x.launch = e.Launch
		}
		if e.Received != nil {
			x.received = e.Received
		}
	case "reveal":
		x.phase = Revealed
		x.reveal, err = attached(o, x, e, "reveal", versioned(x.id, x.version), func(r Reveal) (refs.Ref, Moment) { return r.Protocol, r.Moment })
		if err == nil {
			x.shown = *e.Bound
		}
	case "close":
		x.phase = Closed
	}
	return err
}

// settle derives how an arm stands from its uses and its authorization. Whether
// that one still holds is asked only after the guard, because it can fail, and a
// failure that depends on how a run went would show that.
func (a *armState) settle() {
	if a.state == abandoned {
		return
	}
	for _, u := range a.uses {
		switch {
		case u.State == reserved || u.State == consumed:
			a.state = running
			return
		case u.State == settled && u.Result:
			a.state = done
			return
		}
	}
	if a.authorization != nil && a.left() > 0 {
		a.state = authorized
	}
}

// unchanged reports whether an arm is as it was when it was authorized. What was
// seen of another arm does not matter.
func (o *op) unchanged(x *state, a *armState) error {
	now, err := o.current(x)
	if err == nil && now.of(a.id).worse(a.authorization.Eligibility.of(a.id)) {
		err = ErrEligibility
	}
	return err
}

// standing is the state of an arm for somebody who may know it.
func (o *op) standing(x *state, a *armState) (string, error) {
	if a.state != authorized {
		return a.state, nil
	}
	err := o.unchanged(x, a)
	if err == ErrEligibility {
		return ready, nil
	}
	if err != nil {
		return "", err
	}
	return a.state, nil
}

// left counts the uses that the authorization still allows.
func (a *armState) left() int {
	n := a.authorization.Caps.Attempts
	for _, u := range a.uses {
		if u.Authorization == a.authorization.ID && u.State != released {
			n--
		}
	}
	return n
}

func (o *op) current(x *state) (Eligibility, error) {
	if x.now == nil {
		e, err := o.eligibility(x.id, x.version, x.p, nil)
		if err != nil {
			return Eligibility{}, err
		}
		x.now = &e
	}
	return *x.now, nil
}

func (x *state) progress() string {
	started, ended, results := false, true, false
	for _, a := range x.arms {
		started = started || len(a.uses) > 0
		ended = ended && (a.state == done || a.state == abandoned)
		results = results || a.state == done
	}
	switch {
	case ended && results:
		return Completed
	case started:
		return Running
	}
	return Locked
}

// happen adds an event to a version, and gives it its place among the views.
func (o *op) happen(x *state, e Event) error {
	key, prev := versioned(x.id, x.version), ""
	list, err := o.Lines("protocol_event", key)
	if err != nil {
		return err
	}
	if len(list) > 0 {
		prev = fs.Hash(list[len(list)-1])
	}
	e.Prev, e.Moment, e.By = prev, o.now, o.tx.By()
	delete(o.states, key)
	if _, err = o.tx.Append("protocol_event", key, func(seq int) any { e.Seq = seq; return e }); err != nil {
		return err
	}
	sha, err := refs.Digest(e)
	if err != nil {
		return err
	}
	h, err := o.history()
	if err != nil {
		return err
	}
	h.next(Order{Op: e.Op, Protocol: x.id, Version: x.version, Lines: e.Seq, SHA256: sha, Moment: o.now})
	return o.sync()
}

// guard hides how a run went: until it is published every question gets one
// answer, and afterwards another one, unless somebody chose to know.
func (o *op) guard(x *state, a *armState) error {
	u := a.last()
	if u == nil {
		return nil
	}
	if o.now.At.Before(u.PublishAt) {
		return &NotYet{u.PublishAt}
	}
	if known, err := o.known(x, u.Slot); err != nil || known {
		return err
	}
	return ErrProtected
}

// NotYet says when to ask again.
type NotYet struct {
	PublishAt time.Time `json:"publish_at"`
}

func (e *NotYet) Error() string        { return ErrNotYet.Text }
func (e *NotYet) Is(target error) bool { return target == ErrNotYet }

// known reports whether the core has shown how a run ended.
func (o *op) known(x *state, slot string) (bool, error) {
	h, err := o.history()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(h.exposures, func(e Exposure) bool {
		return e.Shown != nil && e.Shown.Status != nil && e.Content.Status != nil && *e.Content.Status == Slot{x.id, x.version, slot}
	}), nil
}

// act finds an arm that may do something now.
func (o *op) act(id string, version int, arm, op string) (*state, *armState, error) {
	x, err := o.state(id, version)
	if err != nil {
		return nil, nil, err
	}
	if err = x.can("arm"); err != nil {
		return nil, nil, err
	}
	a := x.arm(arm)
	if a == nil {
		return nil, nil, invalid("arm")
	}
	if err = o.guard(x, a); err != nil {
		return nil, nil, err
	}
	if a.state, err = o.standing(x, a); err != nil {
		return nil, nil, err
	}
	if !slices.Contains(moves[a.state], op) {
		return nil, nil, ErrPhase
	}
	return x, a, nil
}

func armOf(slot string) string { return slot[:max(0, strings.LastIndexByte(slot, '-'))] }

// Lock is what was fixed, and what was known, when a version was locked.
type Lock struct {
	Protocol     refs.Ref    `json:"protocol"`
	Order        int         `json:"order"`
	Moment                   // when
	Eligibility  Eligibility `json:"eligibility"`
	PilotOverlap []Overlap   `json:"pilot_overlap"`
}

type LockRequest struct {
	RequestID      string `json:"request_id"`
	ID             string `json:"id"`
	BaseVersion    int    `json:"base_version"`
	ProtocolSHA256 string `json:"protocol_sha256"`
}

type LockReceipt struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Moment
	Eligibility Eligibility `json:"eligibility"`
}

// Lock fixes the last version of a protocol. Nothing about it changes any more.
// A later thought is a new version that amends it.
func (s *Store) Lock(study refs.Study, by refs.Actor, q LockRequest) (LockReceipt, error) {
	r, err := s.write(study, by, q.RequestID, "lock", q, func(o *op) error {
		x, err := o.state(q.ID, q.BaseVersion)
		if err != nil {
			return err
		}
		if n, err := o.latest(q.ID); err != nil || n != q.BaseVersion {
			return errors.Join(ErrVersion, err)
		}
		if err = x.can("lock"); err != nil {
			return err
		}
		if sha, err := o.seal(x.p); err != nil || sha != q.ProtocolSHA256 {
			return errors.Join(ErrChanged, err)
		}
		return o.lock(x)
	})
	if err != nil {
		return LockReceipt{}, err
	}
	l, _, err := output[Lock](r, "protocol_lock")
	if err != nil {
		return LockReceipt{}, err
	}
	return LockReceipt{q.ID, q.BaseVersion, l.Moment, l.Eligibility}, nil
}

func (o *op) lock(x *state) error {
	if err := o.resolves(x.p.links()); err != nil {
		return err
	}
	reasons, err := o.lacks(x.p, x.version)
	if err != nil {
		return err
	}
	now, err := o.independence(x.p, x.p.Arms, nil)
	if err != nil {
		return err
	}
	if now.Blocked {
		reasons = append(reasons, "overlap_undecided")
	}
	overlaps := now.overlaps()
	if !slices.EqualFunc(overlaps, x.p.PilotOverlap, func(a, b Overlap) bool { return a.Source == b.Source && a.Domain == b.Domain && a.Count == b.Count }) {
		reasons = append(reasons, "pilot_overlap_changed")
	}
	if x.p.Data.Snapshot != nil {
		if ok, err := o.untouched(*x.p.Data.Snapshot); err != nil {
			return err
		} else if !ok {
			reasons = append(reasons, "snapshot_changed")
		}
	}
	if len(reasons) > 0 {
		return refuse(reasons...)
	}
	e, err := o.current(x)
	if err != nil {
		return err
	}
	h, err := o.history()
	if err != nil {
		return err
	}
	// The event names the lock by its digest, so it comes after it, and takes the
	// next place in the order.
	ref, err := o.put("protocol_lock", versioned(x.id, x.version), 0, Lock{x.ref, len(h.order) + 1, o.now, e, overlaps})
	if err != nil {
		return err
	}
	if err = o.happen(x, Event{Op: "lock", Eligibility: &e, Bound: &ref}); err != nil {
		return err
	}
	for _, k := range x.p.RevisionCriteria {
		content, err := refs.Canonical(x.p.standard(x.id, k))
		if err != nil {
			return err
		}
		if _, err = o.put("criterion", criterionID(x.id, x.version, k), 0, json.RawMessage(content)); err != nil {
			return err
		}
	}
	if x.p.Amends == nil {
		return nil
	}
	old, err := o.state(x.id, x.p.Amends.Version)
	if err == nil {
		err = old.can("supersede")
	}
	if err != nil {
		return err
	}
	return o.happen(old, Event{Op: "supersede", Version: x.version})
}

func criterionID(protocol string, version int, k Criterion) string {
	return fmt.Sprintf("%s/%s.%s.v%d", protocol, k.Arm, k.ID, version)
}

// standard is what makes a criterion the one it is. The same words about another
// analysis, or in another protocol, are another standard. Everything in an
// analysis can change an estimate, so all of it counts, and its name does not.
type standard struct {
	Root      string         `json:"root"`
	Arm       string         `json:"arm"`
	Analysis  string         `json:"analysis_sha256"`
	Criterion map[string]any `json:"criterion"`
}

func (p Protocol) standard(id string, k Criterion) standard {
	out := standard{Root: id, Arm: k.Arm, Criterion: map[string]any{"arm": k.Arm, "comparison": k.Comparison, "kind": k.Kind, "test": k.Test,
		"evidence": k.Evidence, "would_change": k.WouldChange}}
	if a := p.arm(k.Arm); a != nil && a.Analysis != nil {
		out.Analysis = a.Analysis.SHA256
	}
	return out
}

// standard finds a criterion as it was stored at the lock. It has to say what the
// protocol says.
func (o *op) standard(x *state, k Criterion) (refs.Ref, error) {
	c, err := o.Version("criterion", criterionID(x.id, x.version, k), 0)
	if errors.Is(err, refs.ErrNotFound) {
		err = refs.ErrDamaged
	}
	if err != nil {
		return refs.Ref{}, err
	}
	sha, err := refs.Digest(x.p.standard(x.id, k))
	if err == nil && sha != c.Ref.SHA256 {
		err = refs.ErrDamaged
	}
	if err != nil {
		return refs.Ref{}, err
	}
	return c.Ref, nil
}
