package jobs

import (
	"errors"
	"fmt"
	"slices"
)

// Cause says why work was stopped or refused. It is written when that happens
// first and stays as it is, whatever comes later. Work that ended without one was
// cut off, or comes from before causes were kept, and nobody can tell which.
type Cause struct {
	Kind      string   `json:"kind"`
	Decisions []string `json:"decisions,omitempty"` // of CauseHeld
}

const (
	CauseHeld      = "held"      // by deferrals or rejections
	CauseTaken     = "taken"     // the researcher took the work over
	CauseStopped   = "stopped"   // somebody asked for it
	CauseWithdrawn = "withdrawn" // another request took its place, or its grant was revoked
	CauseRefused   = "refused"   // by any other check before the start
)

// ErrHeld refuses work in a direction that the researcher deferred or rejected.
var ErrHeld = fmt.Errorf("%w：研究者已暂缓或否决这个范围", ErrConflict)

// Held is ErrHeld with the decisions, so that the researcher can look them up or
// withdraw them.
type Held struct{ Decisions []string }

func (h *Held) Error() string { return fmt.Sprintf("%v（决定 %s）", ErrHeld, h.Decisions[0]) }
func (h *Held) Unwrap() error { return ErrHeld }

// causeOf tells which cause a refusal is.
func causeOf(refusal error) Cause {
	var held *Held
	switch {
	case errors.As(refusal, &held):
		return Cause{CauseHeld, slices.Clone(held.Decisions)}
	case errors.Is(refusal, ErrTaken):
		return Cause{Kind: CauseTaken}
	}
	return Cause{Kind: CauseRefused}
}

// because notes the first cause. Work that was asked to stop without one keeps
// its unknown cause.
func (j *Job) because(c Cause) {
	if j.Cause == nil && !j.StopRequested {
		j.Cause = &c
	}
}

// HeldBy returns the refusal of work that a deferral or a rejection kept from
// starting, also when the decision was withdrawn since. It returns nil if there
// was another cause, or nobody can tell.
func (j *Job) HeldBy() error {
	if c := j.Cause; j.NeverRan() && c != nil && c.Kind == CauseHeld && len(c.Decisions) > 0 {
		return &Held{c.Decisions}
	}
	return nil
}
