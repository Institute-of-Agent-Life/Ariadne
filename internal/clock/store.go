package clock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	file   = "night/clock.json"
	backup = file + ".bad-"
)

// errReplaceable marks the two states that Confirm may replace: content that was
// read and is damaged, and a missing file whose damaged copy is still there.
// After any other failure the file may be intact.
var errReplaceable = fmt.Errorf("%w (confirm version 0 to replace it)", ErrState)

// errVanished is a missing file that this Clock has read before.
var errVanished = fmt.Errorf("%s has disappeared: %w", file, errReplaceable)

func broken(what string, e error) error {
	return fmt.Errorf("%w: %s: %w", ErrState, what, e)
}

// load returns os.ErrNotExist only for a workspace that never had a state. The
// raw bytes accompany every file that was read, also a damaged one.
func (c *Clock) load() (State, []byte, error) {
	raw, e := c.root.ReadFile(file)
	if errors.Is(e, os.ErrNotExist) {
		dir, e := c.root.Open("night")
		if errors.Is(e, os.ErrNotExist) {
			return State{}, nil, c.absent()
		}
		if e != nil {
			return State{}, nil, broken("night", e)
		}
		defer dir.Close()
		names, e := dir.Readdirnames(-1)
		if e != nil {
			return State{}, nil, broken("night", e)
		}
		for _, n := range names {
			if strings.HasPrefix("night/"+n, backup) {
				return State{}, nil, fmt.Errorf("%s is missing: %w", file, errReplaceable)
			}
		}
		return State{}, nil, c.absent()
	}
	if e != nil {
		return State{}, nil, broken(file, e)
	}
	var st State
	e = json.Unmarshal(raw, &st)
	// Only this package writes the file, so any other spelling of the same
	// value, an unknown, repeated or missing field, or trailing text is damage.
	want, _ := json.Marshal(st)
	if e != nil || !bytes.Equal(raw, want) || !st.valid() {
		return State{}, raw, fmt.Errorf("%s: %w", file, errReplaceable)
	}
	c.known.Store(&st)
	return st, raw, nil
}

// current is load for the lock holder.
func (c *Clock) current() (State, []byte, error) {
	st, raw, e := c.load()
	if errors.Is(e, errVanished) {
		e = c.vanished()
	}
	return st, raw, e
}

// vanished leaves a copy of the last known state, so that every process sees a
// lost state and none takes this for a new workspace.
func (c *Clock) vanished() error {
	if st := c.known.Load(); st != nil {
		data, _ := json.Marshal(*st)
		if e := c.keep(data); e != nil {
			return e
		}
	}
	return errVanished
}

func (c *Clock) absent() error {
	if c.known.Load() != nil {
		return errVanished
	}
	return os.ErrNotExist
}

func (st State) valid() bool {
	for _, a := range []Anchor{st.Anchor, st.Seen.At} {
		if a.MonoMS < 0 || !within(a.MonoMS) || !plausible(a.Wall) {
			return false
		}
	}
	v := st.Seen
	for _, t := range []time.Time{v.Sleep, v.Wake} {
		if !t.IsZero() && !plausible(t) {
			return false
		}
	}
	for _, n := range slices.Concat(v.Pending, v.Delivered) {
		if !plausible(n.Sleep) || !plausible(n.Wake) || n.Wake.Before(n.Sleep) || n.MS <= 0 || !within(n.MS) {
			return false
		}
	}
	return st.Version >= 1 && st.Version < maxVersion && st.SleepMS >= 0 && within(st.SleepMS) && within(st.OffsetMS) &&
		(!st.Trusted || st.Anchor.BootSession != "") && st.Seen.At.BootSession != ""
}

// lock serialises writers in all processes and runs the write check.
func (c *Clock) lock() (release func(), err error) {
	c.mu.Lock()
	defer func() {
		if err != nil {
			c.mu.Unlock()
		}
	}()
	if e := c.root.Mkdir("night", 0700); e == nil {
		if e = c.sync("."); e != nil {
			return nil, broken("workspace", e)
		}
	} else if !errors.Is(e, os.ErrExist) {
		return nil, broken("night", e)
	}
	const name, flags = "night/clock.lock", os.O_RDWR | syscall.O_NOFOLLOW
	f, e := c.root.OpenFile(name, flags|os.O_CREATE, 0600)
	if errors.Is(e, os.ErrNotExist) {
		// Darwin can lose the race of several first opens. Join the winner.
		f, e = c.root.OpenFile(name, flags, 0600)
	}
	if e != nil {
		return nil, broken(name, e)
	}
	for {
		if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != syscall.EINTR {
			break
		}
	}
	if e != nil {
		f.Close()
		return nil, broken(name, e)
	}
	if c.check != nil {
		if e = c.check(); e != nil {
			f.Close()
			return nil, e
		}
	}
	return func() { f.Close(); c.mu.Unlock() }, nil
}

func (c *Clock) sync(dir string) error {
	f, e := c.root.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func (c *Clock) put(name string, data []byte, flag int) error {
	f, e := c.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|flag, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}

// write replaces the state in one step. basis is the file that this decision
// was made from, nil for none. The lock holder owns the single temporary name, so
// an interrupted write leaves nothing to clean up.
func (c *Clock) write(st State, basis []byte) error {
	data, e := json.Marshal(st)
	if e != nil {
		return broken(file, e)
	}
	const tmp = "night/.clock.json.tmp"
	if e = c.put(tmp, data, os.O_TRUNC); e != nil {
		return broken(tmp, e)
	}
	c.stage("temporary")
	if e = c.unchanged(basis); e != nil {
		return e
	}
	if e = c.root.Rename(tmp, file); e != nil {
		return broken(file, e)
	}
	c.known.Store(&st)
	c.stage("renamed")
	if e = c.sync("night"); e != nil {
		return broken("night", e)
	}
	return nil
}

// unchanged keeps a write from rebuilding a file that was removed after it was
// read.
func (c *Clock) unchanged(basis []byte) error {
	raw, e := c.root.ReadFile(file)
	switch {
	case errors.Is(e, os.ErrNotExist) && basis == nil:
		return nil
	case errors.Is(e, os.ErrNotExist):
		return c.vanished()
	case e != nil:
		return broken(file, e)
	case basis == nil || !bytes.Equal(raw, basis):
		return broken(file, errors.New("changed by a process without the lock"))
	}
	return nil
}

// keep copies a damaged state file aside. The file itself stays in place until
// write replaces it, so no reader ever finds a fresh workspace here.
func (c *Clock) keep(raw []byte) error {
	c.stage("before-copy")
	for n := 1; ; n++ {
		name := fmt.Sprintf("%s%d", backup, n)
		e := c.put(name, raw, os.O_EXCL)
		if errors.Is(e, os.ErrExist) {
			same, e := c.same(name, raw)
			if e != nil {
				return broken(name, e)
			}
			if !same {
				continue
			}
		} else if e != nil {
			return broken(name, e)
		}
		if e = c.sync("night"); e != nil {
			return broken("night", e)
		}
		c.stage("after-copy")
		return nil
	}
}

// same also flushes an equal copy, whose writer may have stopped before doing so.
func (c *Clock) same(name string, raw []byte) (bool, error) {
	f, e := c.root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return false, e
	}
	defer f.Close()
	have, e := io.ReadAll(f)
	if e != nil || !bytes.Equal(have, raw) {
		return false, e
	}
	return true, f.Sync()
}
