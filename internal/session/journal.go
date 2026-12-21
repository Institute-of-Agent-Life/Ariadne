package session

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type transaction struct {
	*Store
	root     *os.Root
	dir      string
	file     *os.File
	events   []Event
	requests map[string]Event
	state    State
}

// Read only committed lines. Never truncate malformed *complete* records.
func (tx *transaction) readLog() (int64, bool, error) {
	reader := bufio.NewReader(tx.file)
	var end int64
	for {
		line, e := reader.ReadBytes('\n')
		if e == io.EOF {
			return end, len(line) > 0, nil
		}
		if e != nil {
			return 0, false, e
		}
		var ev Event
		if fs.Decode(line, &ev) != nil || ev.Seq != int64(len(tx.events))+1 || tx.requests[ev.RequestID].Seq != 0 {
			return 0, false, ErrDamaged
		}
		if _, err := time.Parse(time.RFC3339Nano, ev.At); err != nil {
			return 0, false, ErrDamaged
		}
		if ev.Type == "log_repaired" {
			if ev.Actor != "system" || !fs.ID(ev.RequestID) || fs.Digest(ev) != fs.Digest(Event{Type: ev.Type, Actor: ev.Actor, RequestID: ev.RequestID, Seq: ev.Seq, At: ev.At}) {
				return 0, false, ErrDamaged
			}
		} else if !ev.valid(tx.Study) {
			return 0, false, ErrDamaged
		}
		tx.record(ev)
		end += int64(len(line))
	}
}
func repairTail(f *os.File, end int64) error {
	if e := f.Truncate(end); e != nil {
		return e
	}
	return f.Sync()
}
func (tx *transaction) record(e Event) {
	tx.events = append(tx.events, e)
	tx.requests[e.RequestID] = e
}
func (tx *transaction) stamp(e Event) Event {
	e.Seq = int64(len(tx.events)) + 1
	e.At = time.Now().UTC().Format(time.RFC3339Nano)
	return e
}
func (tx *transaction) appendLine(e Event) error {
	if e.Seq != int64(len(tx.events))+1 || tx.requests[e.RequestID].Seq != 0 {
		return ErrDamaged
	}
	b, err := json.Marshal(e)
	if err != nil {
		return ErrInvalid
	}
	if _, err = tx.file.Write(append(b, '\n')); err != nil {
		return err
	}
	if err = tx.file.Sync(); err != nil {
		return err
	}
	tx.record(e)
	return nil
}

// All entry points (including reads after a restart) reconcile before
// checking control versions. A pending line owns the next seq even when
// only part of it reached disk.
func (s *Store) locked(fn func(*transaction) error) error {
	if !fs.ID(s.Study) {
		return ErrInvalid
	}
	r, e := fs.Root(s.Workspace)
	if e != nil {
		return e
	}
	defer r.Close()
	dir, e := fs.Dir(r, true, "sessions", s.Study)
	if e != nil {
		return e
	}
	l, e := fs.Lock(r, path.Join(dir, "session.lock"))
	if e != nil {
		return e
	}
	defer l.Close()
	f, e := fs.File(r, path.Join(dir, "activity.jsonl"), os.O_CREATE|os.O_APPEND|os.O_RDWR)
	if e != nil {
		return e
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil {
		return err
	} else if i.Size() == 0 {
		if err = fs.Sync(r, dir); err != nil {
			return err
		}
	}
	tx := &transaction{Store: s, root: r, dir: dir, file: f, requests: map[string]Event{}}
	end, torn, e := tx.readLog()
	if e != nil {
		return e
	}
	if torn {
		if e = repairTail(f, end); e != nil {
			return e
		}
	}
	if e = fs.Clean(r, dir); e != nil {
		return e
	}
	if e = fs.CleanTree(r, path.Join(dir, "breakpoints"), 1); e != nil {
		return e
	}
	if e = tx.reconcile(); e != nil {
		return e
	}
	if torn {
		if e = tx.appendLine(tx.stamp(Event{Actor: "system", Type: "log_repaired", RequestID: rand.Text()})); e != nil {
			return e
		}
	}
	tx.state = Fold(nil)
	for _, ev := range tx.events {
		if tx.state.check(ev) != nil {
			return ErrDamaged
		}
		tx.state.apply(ev)
	}
	return fn(tx)
}

func (s *Store) Events() ([]Event, error) {
	var log []Event
	err := s.locked(func(tx *transaction) error { log = tx.events; return nil })
	return log, err
}
func (s *Store) ReadState() (State, error) {
	var state State
	err := s.locked(func(tx *transaction) error { state = tx.state; return nil })
	return state, err
}
func payload(e Event) string { e.Seq = 0; e.At = ""; return fs.Digest(e) }

// Append assigns seq and at under session.lock and returns the stored event.
func (s *Store) Append(e Event) (Event, error) {
	var out Event
	err := s.locked(func(tx *transaction) error {
		if !e.valid(s.Study) {
			return ErrInvalid
		}
		if old, ok := tx.requests[e.RequestID]; ok {
			if payload(old) != payload(e) {
				return tx.state.conflict()
			}
			out = old
			return nil
		}
		if e.At != "" || e.Seq != 0 {
			return ErrInvalid
		}
		if err := tx.state.check(e); err != nil {
			return err
		}
		id := e.Breakpoint
		if e.Pos != nil && e.Pos.Breakpoint != nil {
			id = *e.Pos.Breakpoint
		}
		if id != "" {
			_, vs, err := tx.history(id, false)
			if errors.Is(err, os.ErrNotExist) {
				return ErrInvalid
			}
			if err != nil {
				return err
			}
			if len(vs) == 0 || e.Pos != nil && (e.Pos.Version > len(vs) || !references(e, vs[e.Pos.Version-1])) {
				return ErrInvalid
			}
		}
		out = tx.stamp(e)
		return tx.appendLine(out)
	})
	return out, err
}
