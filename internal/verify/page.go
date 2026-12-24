package verify

import (
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Phases of a slot, as others see it.
const (
	waiting    = "waiting"
	ended      = "ended"
	notStarted = "not_started"
)

// Run is the only thing that may be seen of a run before it is revealed. When a
// slot ends was fixed when it began, whatever happened in between.
type Run struct {
	Slot      string    `json:"slot"`
	Kind      string    `json:"kind"`
	Phase     string    `json:"phase"`
	Note      string    `json:"note"`
	PublishAt time.Time `json:"publish_at"`
}

// PublicArm shows an arm. Once data were given out for it, it only says that the
// slot is running or has ended.
type PublicArm struct {
	ID            string     `json:"id"`
	State         string     `json:"state"`
	Authorization *PublicRef `json:"authorization"`
	Runs          []Run      `json:"runs"`
	Status        *Status    `json:"status"`
	Reason        string     `json:"reason"`
}

// Status is how a run ended, without any estimate.
type Status struct {
	Slot   string `json:"slot"`
	Result bool   `json:"result"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// Page is a version of a protocol before and after the lock.
type Page struct {
	ID             string            `json:"id"`
	Version        int               `json:"version"`
	Ref            PublicRef         `json:"ref"`
	Phase          string            `json:"phase"`
	Protocol       PublicProtocol    `json:"protocol"`
	ProtocolSHA256 string            `json:"protocol_sha256"`
	Lacks          []string          `json:"lacks"` // what a draft needs before it can be locked
	Locked         *Moment           `json:"locked"`
	SupersededBy   int               `json:"superseded_by"`
	Eligibility    Eligibility       `json:"eligibility"`
	Changed        bool              `json:"eligibility_changed"`
	Criteria       []PublicCriterion `json:"criteria"`
	Launch         *refs.Ref         `json:"launch"`
	Received       *refs.Ref         `json:"received"`
	Arms           []PublicArm       `json:"arms"`
	// Refs are the stored versions with their digests, once they are revealed. Data
	// that another version keeps sealed are not among them.
	Refs []refs.Ref `json:"refs"`
}

func (s *Store) Page(study refs.Study, id string, version int) (Page, error) {
	return answer(s, study, func(o *op) (Page, error) {
		x, err := o.state(id, version)
		if err != nil {
			return Page{}, err
		}
		return o.page(x)
	})
}

func (o *op) page(x *state) (Page, error) {
	out := Page{ID: x.id, Version: x.version, Phase: o.publicPhase(x), Lacks: []string{}, Criteria: []PublicCriterion{}, Launch: x.launch, Received: x.received,
		Arms: []PublicArm{}, Refs: []refs.Ref{}}
	var err error
	if out.Ref, err = o.public(x.ref); err != nil {
		return Page{}, err
	}
	if out.Protocol, err = o.project(x.p); err != nil {
		return Page{}, err
	}
	if out.ProtocolSHA256, err = digest(out.Protocol); err != nil {
		return Page{}, err
	}
	if x.phase == Drafted {
		out.Lacks, err = o.lacks(x.p, x.version)
	} else {
		out.Locked = &x.lock.Moment
		out.Criteria, err = o.standards(x)
	}
	if err != nil {
		return Page{}, err
	}
	if out.Eligibility, err = o.current(x); err != nil {
		return Page{}, err
	}
	out.Changed = x.confirmed != nil && out.Eligibility.worse(*x.confirmed)
	for _, e := range x.events {
		out.SupersededBy = max(out.SupersededBy, e.Version)
	}
	for _, a := range x.arms {
		y, err := o.publicArm(x, a)
		if err != nil {
			return Page{}, err
		}
		out.Arms = append(out.Arms, y)
	}
	if x.phase == Revealed {
		out.Refs = append(out.Refs, x.ref)
		if held, err := o.held(*x.p.Data.Snapshot); err != nil {
			return Page{}, err
		} else if !held {
			out.Refs = append(out.Refs, *x.p.Data.Snapshot)
		}
	}
	return out, nil
}

// held reports whether a version that is still secret has these data too.
func (o *op) held(snapshot refs.Ref) (held bool, err error) {
	err = o.each(func(x *state) error {
		held = held || x.secret() && same(x.p.Data.Snapshot, snapshot)
		return nil
	})
	return held, err
}

// publicPhase goes by the time that was fixed at the dispatch and not by how the
// runs went, until they are revealed.
func (o *op) publicPhase(x *state) string {
	if !x.secret() {
		return x.phase
	}
	phase := Locked
	for _, a := range x.arms {
		if u := a.last(); u != nil && o.now.At.Before(u.PublishAt) {
			return Running
		} else if u != nil {
			phase = ended
		}
	}
	return phase
}

func (o *op) standards(x *state) ([]PublicCriterion, error) {
	out := []PublicCriterion{}
	for _, k := range x.p.RevisionCriteria {
		c, err := o.standard(x, k)
		if err != nil {
			return nil, err
		}
		out = append(out, PublicCriterion{x.id, x.version, k.Arm, k.ID, c})
	}
	return out, nil
}

func (o *op) publicArm(x *state, a *armState) (PublicArm, error) {
	out := PublicArm{ID: a.id, State: a.state, Runs: []Run{}, Reason: a.reason}
	if x.phase == Drafted {
		out.State = waiting
		return out, nil
	}
	if g := a.authorization; g != nil {
		v, err := o.Version("authorization", x.id+"/"+g.ID, 0)
		if err != nil {
			return PublicArm{}, err
		}
		y, err := o.public(v.Ref)
		if err != nil {
			return PublicArm{}, err
		}
		out.Authorization = &y
	}
	for i := range a.uses {
		out.Runs = append(out.Runs, o.shown(a.uses[i]))
	}
	if u := a.last(); u != nil && x.secret() && a.state != abandoned {
		out.State = o.shown(*u).Phase
		known, err := o.known(x, u.Slot)
		if err != nil {
			return PublicArm{}, err
		}
		if !known || out.State != ended {
			return out, nil
		}
		out.Status = u.status()
	}
	var err error
	if out.State, err = o.standing(x, a); err != nil {
		return PublicArm{}, err
	}
	return out, nil
}

func (o *op) shown(u Use) Run {
	out := Run{Slot: u.Slot, Kind: "confirm_run", Phase: ended, Note: "protected", PublishAt: u.PublishAt}
	switch {
	case u.open(): // the data were still closed, so the reason says nothing about them
		out.Phase, out.Note = notStarted, u.Reason
	case o.now.At.Before(u.PublishAt):
		out.Phase = Running
	}
	return out
}

func (u Use) status() *Status { return &Status{u.Slot, u.Result, u.State, u.Reason} }

// List names the versions of all protocols of a study.
func (s *Store) List(study refs.Study) ([]Page, error) {
	return answer(s, study, func(o *op) ([]Page, error) {
		out := []Page{}
		err := o.each(func(x *state) error {
			p, err := o.page(x)
			out = append(out, p)
			return err
		})
		if err != nil {
			return nil, err
		}
		return out, nil
	})
}

// each goes through every version of every protocol.
func (o *op) each(fn func(*state) error) error {
	// The order knows of a protocol whose files are gone.
	if _, err := o.history(); err != nil {
		return err
	}
	ids, err := o.protocols()
	if err != nil {
		return err
	}
	for _, id := range ids {
		n, err := o.latest(id)
		if err != nil {
			return err
		}
		for v := range n {
			x, err := o.state(id, v+1)
			if err == nil {
				err = fn(x)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}
