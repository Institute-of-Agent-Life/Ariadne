// Package clock decides what time it is for one workspace. All processes that
// open the workspace share night/clock.json, so a jump of the system clock
// changes no deadline until the researcher says which time is right.
//
// The package does not fence off writers from an earlier generation of the
// workspace. Every process must install that check with BeforeWrite before the
// clock is used for real decisions.
package clock

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/hostprobe"
)

var (
	ErrStale  = errors.New("clock: state has another version")
	ErrChoice = errors.New("clock: choice not accepted in this state")
	ErrState  = errors.New("clock: state damaged or not accessible")
)

// Largest difference between wall and monotonic time that is not a jump.
const tolerance = 30_000

// Anchor pairs a raw system wall time with the monotonic reading taken with it.
type Anchor struct {
	Wall        time.Time `json:"wall"`
	MonoMS      int64     `json:"mono_ms"`
	BootSession string    `json:"boot_session"`
}

// State is night/clock.json. OffsetMS is the correction the researcher last
// confirmed. SleepMS only records sleep since the anchor.
type State struct {
	Trusted  bool   `json:"trusted"`
	Anchor   Anchor `json:"anchor"`
	SleepMS  int64  `json:"sleep_ms"`
	OffsetMS int64  `json:"offset_ms"`
	Version  int    `json:"version"`
}

// Reading is one decision. At is the time to act on. When Lost is set nothing
// can be derived any more, and At is the raw wall clock, for display only.
type Reading struct {
	Wall, At      time.Time
	Trusted, Lost bool
	DriftMS       int64
	State         State
}

// lost is what callers get with every error, so ignoring the error still
// leaves all permissions expired.
func lost(st State) Reading { return Reading{Lost: true, State: st} }

func (r Reading) Expired(until time.Time) bool { return r.Lost || !r.At.Before(until) }

// Tick is one periodic sample compared with the previous one. Sleep is set
// once per sleep in each process. After a restart during an untrusted period
// the same interval can be returned again, so record it by its two times.
// Jumped is true only for the call that found the jump.
type Tick struct {
	Reading Reading
	Sleep   *hostprobe.Sleep
	SleepMS int64
	JumpMS  int64
	Jumped  bool
}

type Clock struct {
	root  *os.Root
	probe hostprobe.Probe
	check func() error
	stage func(string) // tests stop the process between two steps of a write

	mu    sync.Mutex
	last  *Anchor         // previous Tick of this process
	slept hostprobe.Sleep // latest sleep this process has seen
}

func Open(root *os.Root, p hostprobe.Probe) *Clock {
	return &Clock{root: root, probe: p, stage: func(string) {}}
}

// BeforeWrite installs a check that runs under night/clock.lock before any
// write. Its error cancels the write and is returned unchanged. Call it before
// sharing the Clock between goroutines.
func (c *Clock) BeforeWrite(check func() error) { c.check = check }

// Effective compares a new sample with the anchor. It writes only when the
// state has to change.
func (c *Clock) Effective() (Reading, error) {
	// Read the state before sampling. A newer anchor than sample would look
	// like a monotonic clock that ran backwards.
	st, _, e := c.load()
	if errors.Is(e, os.ErrNotExist) {
		return c.update(false)
	}
	if e != nil {
		return lost(State{}), e
	}
	s, e := c.sample()
	if e != nil {
		return lost(st), e
	}
	if next, r := judge(st, s); next == st {
		return r, nil
	}
	return c.update(false)
}

func (c *Clock) update(advance bool) (Reading, error) {
	t, e := c.locked(advance)
	return t.Reading, e
}

// Tick makes the decision of Effective and, while the clock is trusted, moves
// the anchor to this sample.
func (c *Clock) Tick() (Tick, error) { return c.locked(true) }

func (c *Clock) locked(advance bool) (t Tick, err error) {
	release, e := c.lock()
	if e != nil {
		return Tick{Reading: lost(State{})}, e
	}
	defer release()
	st, _, e := c.load()
	fresh := errors.Is(e, os.ErrNotExist)
	if e != nil && !fresh {
		return Tick{Reading: lost(State{})}, e
	}
	s, e := c.sample()
	if e != nil {
		return Tick{Reading: lost(st)}, e
	}
	if fresh {
		st = State{Trusted: true, Anchor: anchor(s), Version: 1}
	}
	next, r := judge(st, s)
	t.Reading = r
	if st.Trusted && !next.Trusted && !r.Lost {
		t.Jumped, t.JumpMS = true, r.DriftMS
	}
	if advance {
		t.Sleep, t.SleepMS = c.sleep(st.Anchor, s)
		next.SleepMS += t.SleepMS
		if next.Trusted {
			next.Anchor, next.SleepMS = anchor(s), 0
		}
	}
	if fresh || next != st {
		if e = c.write(next); e != nil {
			return Tick{Reading: lost(st)}, e
		}
	}
	if advance {
		now := anchor(s)
		c.last = &now
		if !s.Sleep.Sleep.IsZero() {
			c.slept = s.Sleep
		}
	}
	t.Reading.State = next
	return t, nil
}

// Confirm ends an untrusted period. system uses the wall clock as it is,
// derived keeps the time the workspace has been acting on, and manual sets the
// current time to at. Version 0 confirms a damaged or missing state file, which
// is never rebuilt on its own.
func (c *Clock) Confirm(version int, choice string, at time.Time) (State, error) {
	switch choice {
	case "system", "derived":
	case "manual":
		if at.IsZero() {
			return State{}, ErrChoice
		}
	default:
		return State{}, ErrChoice
	}
	release, e := c.lock()
	if e != nil {
		return State{}, e
	}
	defer release()
	st, damaged, e := c.load()
	broken := errors.Is(e, ErrState)
	switch {
	case errors.Is(e, os.ErrNotExist):
		return State{}, ErrStale
	case broken && version != 0:
		return State{}, e
	case broken && choice == "derived":
		return State{}, ErrChoice
	case e != nil && !broken:
		return State{}, e
	case !broken && st.Version != version:
		return st, ErrStale
	}
	s, e := c.sample()
	if e != nil {
		return st, e
	}
	next := State{Trusted: true, Anchor: anchor(s), Version: st.Version + 1}
	switch choice {
	case "manual":
		// A time centuries away does not fit an offset and would be stored as
		// another time.
		offset := at.Sub(next.Anchor.Wall)
		if !next.Anchor.Wall.Add(offset).Equal(at) {
			return st, ErrChoice
		}
		next.OffsetMS = offset.Milliseconds()
	case "derived":
		_, r := judge(st, s)
		if r.Lost {
			return st, ErrChoice
		}
		next.OffsetMS = r.At.Sub(r.Wall).Milliseconds()
	}
	if damaged != nil {
		if e = c.keep(damaged); e != nil {
			return State{}, e
		}
	}
	if e = c.write(next); e != nil {
		return st, e
	}
	return next, nil
}

func (c *Clock) sample() (hostprobe.Sample, error) {
	s, e := c.probe.Sample()
	if e != nil {
		return s, e
	}
	if s.Wall.IsZero() || s.Mono < 0 || s.BootSession == "" {
		return s, fmt.Errorf("clock: incomplete sample")
	}
	// Milliseconds are the unit of the state file. Rounding here once keeps
	// every later difference exact.
	s.Wall = s.Wall.UTC().Truncate(time.Millisecond)
	return s, nil
}

func anchor(s hostprobe.Sample) Anchor {
	return Anchor{Wall: s.Wall, MonoMS: s.Mono.Milliseconds(), BootSession: s.BootSession}
}

// judge applies one sample to a state. It returns the state to store, equal to
// st when nothing has to be written, and the decision that follows from it.
func judge(st State, s hostprobe.Sample) (State, Reading) {
	now := anchor(s)
	r := Reading{Wall: now.Wall, At: now.Wall}
	elapsed := now.MonoMS - st.Anchor.MonoMS
	switch {
	case st.Anchor.BootSession != now.BootSession:
		// After a restart the old monotonic reading means nothing. A trusted
		// clock starts again from here, an untrusted one cannot be derived.
		if st.Trusted {
			st.Anchor, st.SleepMS = now, 0
		} else {
			r.Lost = true
		}
	case elapsed < 0:
		// The baseline is gone. Clear its session so that it stays lost when
		// the counter later passes the old value again.
		if st.Trusted {
			st.Trusted = false
			st.Version++
		}
		st.Anchor.BootSession = ""
		r.Lost = true
	default:
		r.DriftMS = now.Wall.Sub(st.Anchor.Wall).Milliseconds() - elapsed
		if st.Trusted && (r.DriftMS > tolerance || r.DriftMS < -tolerance) {
			st.Trusted = false
			st.Version++
		}
	}
	r.Trusted, r.State = st.Trusted, st
	offset := time.Duration(st.OffsetMS) * time.Millisecond
	if st.Trusted {
		r.At = now.Wall.Add(offset)
	} else if !r.Lost {
		r.At = st.Anchor.Wall.Add(offset + time.Duration(elapsed)*time.Millisecond)
	}
	return st, r
}

// sleep returns a sleep that ended since the previous sample. Its length comes
// from monotonic time: a clock change during the sleep moves the recorded wall
// times apart, and the same change appears as drift between the two samples.
func (c *Clock) sleep(from Anchor, s hostprobe.Sample) (*hostprobe.Sleep, int64) {
	now := anchor(s)
	known := c.last != nil && c.last.BootSession == now.BootSession && c.last.MonoMS >= from.MonoMS
	if known {
		from = *c.last
	}
	if from.BootSession != now.BootSession || s.Sleep.Sleep.IsZero() || s.Sleep.Wake.IsZero() {
		return nil, 0
	}
	if known && s.Sleep == c.slept || !known && !s.Sleep.Wake.After(from.Wall) {
		return nil, 0
	}
	elapsed := now.MonoMS - from.MonoMS
	drift := now.Wall.Sub(from.Wall).Milliseconds() - elapsed
	length := min(s.Sleep.Wake.Sub(s.Sleep.Sleep).Milliseconds()-drift, elapsed)
	if length <= 0 {
		return nil, 0
	}
	out := s.Sleep
	return &out, length
}
