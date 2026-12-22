package clock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

const (
	file   = "night/clock.json"
	backup = file + ".bad-"
)

func broken(what string, e error) error {
	if e == nil {
		return fmt.Errorf("%w: %s", ErrState, what)
	}
	return fmt.Errorf("%w: %s: %w", ErrState, what, e)
}

// load returns os.ErrNotExist only for a workspace that never had a state. The
// raw bytes accompany a damaged file, with whatever version it still shows.
func (c *Clock) load() (State, []byte, error) {
	raw, e := c.root.ReadFile(file)
	if errors.Is(e, os.ErrNotExist) {
		dir, e := c.root.Open("night")
		if errors.Is(e, os.ErrNotExist) {
			return State{}, nil, os.ErrNotExist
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
				return State{}, nil, broken(file+" is missing", nil)
			}
		}
		return State{}, nil, os.ErrNotExist
	}
	if e != nil {
		return State{}, nil, broken(file, e)
	}
	var st State
	e = json.Unmarshal(raw, &st)
	// Only this package writes the file, so any other spelling of the same
	// value, an unknown, repeated or missing field, or trailing text is damage.
	want, _ := json.Marshal(st)
	if e != nil || !bytes.Equal(raw, want) || st.Version < 1 || st.SleepMS < 0 || st.Anchor.MonoMS < 0 || st.Anchor.Wall.IsZero() || st.Trusted && st.Anchor.BootSession == "" {
		return State{Version: max(0, st.Version)}, append([]byte{}, raw...), broken(file, nil)
	}
	return st, nil, nil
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

// write replaces the state in one step. The lock holder owns the single
// temporary name, so an interrupted write leaves nothing to clean up.
func (c *Clock) write(st State) error {
	data, e := json.Marshal(st)
	if e != nil {
		return broken(file, e)
	}
	const tmp = "night/.clock.json.tmp"
	if e = c.put(tmp, data, os.O_TRUNC); e != nil {
		return broken(tmp, e)
	}
	c.stage("temporary")
	if e = c.root.Rename(tmp, file); e != nil {
		return broken(file, e)
	}
	c.stage("renamed")
	if e = c.sync("night"); e != nil {
		return broken("night", e)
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
