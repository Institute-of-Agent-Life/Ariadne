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
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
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

// Every stored duration stays below a century, and every stored time below
// farthest. Their sums and differences then always fit a time.Duration.
const century = 36525 * 24 * int64(time.Hour/time.Millisecond)

const longest = time.Duration(century) * time.Millisecond

var farthest = time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)

func plausible(t time.Time) bool { return !t.Before(time.Unix(0, 0)) && t.Before(farthest) }

// The user interface reads versions as JSON numbers, which are exact to here.
const maxVersion = 1 << 53

// Anchor pairs a raw system wall time with the monotonic reading taken with it.
type Anchor struct {
	Wall        time.Time `json:"wall"`
	MonoMS      int64     `json:"mono_ms"`
	BootSession string    `json:"boot_session"`
}

// Nap is one complete sleep. Sleep and Wake are wall times as the system
// recorded them. MS is the length after removing a clock change during it.
type Nap struct {
	Sleep time.Time `json:"sleep"`
	Wake  time.Time `json:"wake"`
	MS    int64     `json:"ms"`
}

// Seen is the latest sample that any process stored. Sleep and Wake name the
// last complete sleep found, so that it is counted once. Pending sleeps wait for
// a Tick. Delivered are the ones that the last Tick with any sleep returned.
type Seen struct {
	At        Anchor    `json:"at"`
	Sleep     time.Time `json:"sleep"`
	Wake      time.Time `json:"wake"`
	Pending   []Nap     `json:"pending"`
	Delivered []Nap     `json:"delivered"`
}

// State is night/clock.json. OffsetMS is the correction the researcher last
// confirmed. SleepMS only records sleep since the anchor. Version names one
// state for Confirm. It grows by one, but starts from a new random number when
// a damaged or missing file is replaced.
type State struct {
	Trusted  bool   `json:"trusted"`
	Anchor   Anchor `json:"anchor"`
	Seen     Seen   `json:"seen"`
	SleepMS  int64  `json:"sleep_ms"`
	OffsetMS int64  `json:"offset_ms"`
	Version  int    `json:"version"`
}

func (st State) equal(other State) bool { return reflect.DeepEqual(st, other) }

// restart returns a version that no earlier state of the workspace had. What
// they were cannot be read from a damaged file, and a confirmation for one of
// them may still be on its way.
func restart() int { return 1<<32 + rand.IntN(1<<52) }

func following(version int) int {
	if version+1 >= maxVersion {
		return restart()
	}
	return version + 1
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

// Tick is one periodic sample compared with the previous one. Each sleep is
// returned once per workspace, by the first Tick after it. The state keeps them
// in Seen.Delivered, for a caller that stopped before it recorded the result.
// Jumped is true only for the call that found the jump.
type Tick struct {
	Reading Reading
	Sleeps  []Nap
	JumpMS  int64
	Jumped  bool
}

type Clock struct {
	root  *os.Root
	probe hostprobe.Probe
	check func() error
	stage func(string) // tests stop the process between two steps of a write

	mu    sync.Mutex
	known atomic.Pointer[State] // the last state this Clock read or wrote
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
	if errors.Is(e, os.ErrNotExist) || errors.Is(e, errVanished) {
		return c.update(false)
	}
	if e != nil {
		return lost(State{}), e
	}
	s, e := c.sample()
	if e != nil {
		return lost(st), e
	}
	if next, r := judge(st, s); next.equal(st) {
		// The decision holds only if the state was the same on both sides of
		// the sample. Otherwise decide again under the lock.
		if again, _, e := c.load(); e == nil && again.equal(st) {
			return r, nil
		}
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
	st, basis, e := c.current()
	fresh := errors.Is(e, os.ErrNotExist)
	if e != nil && !fresh {
		return Tick{Reading: lost(State{})}, e
	}
	s, e := c.sample()
	if e != nil {
		return Tick{Reading: lost(st)}, e
	}
	if fresh {
		st = State{Trusted: true, Anchor: anchor(s), Seen: first(s), Version: 1}
	}
	next, r := judge(st, s)
	t.Reading = r
	if st.Trusted && !next.Trusted && !r.Lost {
		t.Jumped, t.JumpMS = true, r.DriftMS
	}
	if advance || !next.equal(st) {
		var found int64
		next.Seen, found = st.Seen.observe(s)
		if st.Anchor.BootSession == s.BootSession {
			next.SleepMS = min(next.SleepMS+found, century)
		}
	}
	if advance {
		if v := &next.Seen; len(v.Pending) > 0 {
			t.Sleeps = v.Pending
			v.Pending, v.Delivered = nil, v.Pending
		}
		if next.Trusted {
			next.Anchor, next.SleepMS = anchor(s), 0
		}
	}
	if fresh || !next.equal(st) {
		if e = c.write(next, basis); e != nil {
			return Tick{Reading: lost(st)}, e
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
		if !plausible(at) {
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
	st, basis, e := c.current()
	replace := errors.Is(e, errReplaceable)
	switch {
	case errors.Is(e, os.ErrNotExist):
		return State{}, ErrStale
	case e != nil && (!replace || version != 0):
		return State{}, e
	case replace && choice == "derived":
		return State{}, ErrChoice
	case !replace && st.Version != version:
		return st, ErrStale
	}
	s, e := c.sample()
	if e != nil {
		return st, e
	}
	next := State{Trusted: true, Anchor: anchor(s), Version: following(st.Version)}
	if replace {
		next.Seen, next.Version = first(s), restart()
	} else {
		next.Seen, _ = st.Seen.observe(s)
	}
	switch choice {
	case "manual":
		// Sub returns the longest duration for times further apart than that.
		offset := at.Sub(next.Anchor.Wall)
		if offset < -longest || offset > longest {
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
	if !within(next.OffsetMS) {
		return st, ErrChoice
	}
	if replace && basis != nil {
		if e = c.keep(basis); e != nil {
			return State{}, e
		}
	}
	if e = c.write(next, basis); e != nil {
		return st, e
	}
	return next, nil
}

func (c *Clock) sample() (hostprobe.Sample, error) {
	s, e := c.probe.Sample()
	if e != nil {
		return s, e
	}
	if !plausible(s.Wall) || s.Mono < 0 || s.Mono > longest || s.BootSession == "" {
		return s, fmt.Errorf("clock: incomplete sample")
	}
	for _, t := range []time.Time{s.Sleep.Sleep, s.Sleep.Wake} {
		if !t.IsZero() && !plausible(t) {
			return s, fmt.Errorf("clock: incomplete sample")
		}
	}
	// Milliseconds are the unit of the state file. Rounding here once keeps
	// every later difference exact.
	s.Wall = s.Wall.UTC().Truncate(time.Millisecond)
	s.Sleep.Sleep, s.Sleep.Wake = s.Sleep.Sleep.UTC(), s.Sleep.Wake.UTC()
	return s, nil
}

func within(ms int64) bool { return -century <= ms && ms <= century }

func anchor(s hostprobe.Sample) Anchor {
	return Anchor{Wall: s.Wall, MonoMS: s.Mono.Milliseconds(), BootSession: s.BootSession}
}

// complete reports a sleep that has ended. While the computer falls asleep, the
// system pairs the new start with the previous end.
func complete(s hostprobe.Sleep) bool {
	return !s.Sleep.IsZero() && !s.Wake.IsZero() && !s.Wake.Before(s.Sleep)
}

func first(s hostprobe.Sample) Seen {
	v := Seen{At: anchor(s)}
	if complete(s.Sleep) {
		v.Sleep, v.Wake = s.Sleep.Sleep, s.Sleep.Wake
	}
	return v
}

// observe moves the start of the next measurement to this sample and returns
// the length of a sleep found since the last one. Every stored state passes
// through here, so a clock change that is already known never shortens a later
// sleep.
func (v Seen) observe(s hostprobe.Sample) (Seen, int64) {
	var found int64
	if complete(s.Sleep) && s.Sleep != (hostprobe.Sleep{Sleep: v.Sleep, Wake: v.Wake}) {
		if found = v.measure(s); found > 0 {
			v.Pending = append(slices.Clip(v.Pending), Nap{s.Sleep.Sleep, s.Sleep.Wake, found})
		}
		v.Sleep, v.Wake = s.Sleep.Sleep, s.Sleep.Wake
	}
	v.At = anchor(s)
	return v, found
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
			st.Version = following(st.Version)
		}
		st.Anchor.BootSession = ""
		r.Lost = true
	default:
		r.DriftMS = now.Wall.Sub(st.Anchor.Wall).Milliseconds() - elapsed
		if st.Trusted && (r.DriftMS > tolerance || r.DriftMS < -tolerance) {
			st.Trusted = false
			st.Version = following(st.Version)
		}
	}
	r.Trusted, r.State = st.Trusted, st
	offset := time.Duration(st.OffsetMS) * time.Millisecond
	if st.Trusted {
		r.At = now.Wall.Add(offset)
	} else if !r.Lost {
		r.At = st.Anchor.Wall.Add(offset + time.Duration(elapsed)*time.Millisecond)
	}
	if !plausible(r.At) {
		r.At, r.Trusted, r.Lost = now.Wall, false, true
	}
	return st, r
}

// measure returns the length of a sleep that ended since the stored sample. A
// clock change during the sleep moves its recorded wall times apart, and the same
// change appears as drift between the two samples. When removing that drift gives
// an impossible length, the clock was changed while the computer was awake and
// the recorded length is right. One sample cannot tell the two apart otherwise.
func (v Seen) measure(s hostprobe.Sample) int64 {
	now := anchor(s)
	recorded := s.Sleep.Wake.Sub(s.Sleep.Sleep).Milliseconds()
	elapsed := now.MonoMS - v.At.MonoMS
	if v.At.BootSession != now.BootSession || elapsed < 0 {
		// No sample precedes this sleep. The computer has been on for MonoMS.
		return min(recorded, now.MonoMS)
	}
	drift := now.Wall.Sub(v.At.Wall).Milliseconds() - elapsed
	if length := recorded - drift; length > 0 && length <= elapsed {
		return length
	}
	return min(recorded, elapsed)
}
