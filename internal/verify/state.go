package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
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
	Eligibility   *Eligibility `json:"eligibility,omitempty"`
	Version       int          `json:"superseded_by,omitempty"`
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
	if x.events, err = o.events(key); err != nil {
		return nil, err
	}
	for _, e := range x.events {
		if err = o.follow(x, e); err != nil {
			return nil, err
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
		if a := x.arm(u.Arm); u.Version == version && a != nil {
			a.uses = append(a.uses, u)
		}
	}
	for _, a := range x.arms {
		if err = o.settle(x, a); err != nil {
			return nil, err
		}
	}
	if x.phase == Locked {
		x.phase = x.progress()
	}
	return x, nil
}

func (o *op) events(key string) ([]Event, error) {
	list, err := o.Lines("protocol_event", key)
	if err != nil {
		return nil, err
	}
	out, prev := []Event{}, ""
	for _, line := range list {
		e, err := refs.Read[Event](refs.Object{Content: line})
		if err != nil {
			return nil, err
		}
		if e.Prev != prev {
			return nil, refs.ErrDamaged
		}
		out, prev = append(out, e), fs.Hash(line)
	}
	return out, nil
}

// follow applies what the researcher did.
func (o *op) follow(x *state, e Event) error {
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
		l, err := o.Version("protocol_lock", versioned(x.id, x.version), 0)
		if err != nil {
			return errors.Join(refs.ErrDamaged, err)
		}
		lock, err := refs.Read[Lock](l)
		x.lock = &lock
		return err
	case "authorize":
		y, err := o.authorization(x.id, e.Authorization)
		a.authorization = y
		return err
	case "revoke":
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
	case "close":
		x.phase = Closed
	}
	return nil
}

// settle derives how an arm stands from its uses and its authorization.
func (o *op) settle(x *state, a *armState) error {
	if a.state == abandoned {
		return nil
	}
	for _, u := range a.uses {
		switch {
		case u.State == reserved || u.State == consumed:
			a.state = running
			return nil
		case u.State == settled && u.Result:
			a.state = done
			return nil
		}
	}
	if a.authorization == nil || a.left() <= 0 {
		return nil
	}
	now, err := o.current(x)
	if err == nil && !now.worse(a.authorization.Eligibility) {
		a.state = authorized
	}
	return err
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
			return e, err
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

// happen adds an event to a version.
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
	_, err = o.tx.Append("protocol_event", key, func(seq int) any { e.Seq = seq; return e })
	return err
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

// known reports whether the researcher looked at how a run ended.
func (o *op) known(x *state, slot string) (bool, error) {
	h, err := o.history()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(h.exposures, func(e Exposure) bool {
		return e.Content.Status != nil && *e.Content.Status == Slot{x.id, x.version, slot}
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
	return LockReceipt{q.ID, q.BaseVersion, l.Moment, l.Eligibility}, err
}

func (o *op) lock(x *state) error {
	reasons, err := o.lacks(x.p)
	if err != nil {
		return err
	}
	now, err := o.independence(x.p, nil)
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
	if err = o.ordered("lock", x.id, x.version); err != nil {
		return err
	}
	h, err := o.history()
	if err != nil {
		return err
	}
	for _, k := range x.p.RevisionCriteria {
		body, err := o.criterion(x.id, x.p, k)
		if err != nil {
			return err
		}
		content, err := refs.Canonical(body)
		if err != nil {
			return err
		}
		if _, err = o.put("criterion", criterionID(x.id, x.version, k), 0, json.RawMessage(content)); err != nil {
			return err
		}
	}
	if _, err = o.put("protocol_lock", versioned(x.id, x.version), 0, Lock{x.ref, len(h.order), o.now, e, overlaps}); err != nil {
		return err
	}
	if err = o.happen(x, Event{Op: "lock", Eligibility: &e}); err != nil || x.p.Amends == nil {
		return err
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
// analysis, or in another protocol, are another standard.
type standard struct {
	Root       string            `json:"root"`
	Arm        string            `json:"arm"`
	Primary    string            `json:"primary_sha256"`
	Comparison design.Comparison `json:"comparison"`
	Criterion  map[string]any    `json:"criterion"`
}

func (o *op) criterion(id string, p Protocol, k Criterion) (standard, error) {
	out := standard{Root: id, Arm: k.Arm, Criterion: map[string]any{"arm": k.Arm, "comparison": k.Comparison, "kind": k.Kind, "test": k.Test,
		"evidence": k.Evidence, "would_change": k.WouldChange}}
	a := p.arm(k.Arm)
	if a == nil || a.Analysis == nil {
		return out, invalid("revision_criteria." + k.ID)
	}
	x, err := o.analysis(*a.Analysis)
	if err != nil {
		return out, err
	}
	out.Comparison = x.Primary
	for _, c := range x.Comparisons {
		if c.ID == k.Comparison {
			out.Comparison = c.Comparison
		}
	}
	out.Primary, err = refs.Digest(x.Primary)
	return out, err
}
