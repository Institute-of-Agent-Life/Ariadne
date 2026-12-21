package session

import (
	"errors"
	"os"
	"path"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type scope struct {
	all bool
	id  string
}

func (e Event) breakpointID() string {
	if e.Pos != nil && e.Pos.Breakpoint != nil {
		return *e.Pos.Breakpoint
	}
	return e.Breakpoint
}

// Cache exactly the histories inspected under this lock. An absent directory
// is an empty history until checked against all references to that id.
func (tx *transaction) loadHistory(id string) error {
	if _, ok := tx.versions[id]; ok {
		return nil
	}
	dir, err := fs.Dir(tx.root, false, "sessions", tx.Study, "breakpoints", id)
	if errors.Is(err, os.ErrNotExist) {
		tx.versions[id] = nil
		return nil
	}
	if err != nil {
		return err
	}
	vs, err := fs.History(tx.root, dir, func(v Version, n int) string {
		if v.BPID != id || v.Version != n || v.SHA256 != v.digest() || !v.Breakpoint.valid(tx.Study, n) {
			return ""
		}
		return v.RequestID
	})
	if err != nil {
		return err
	}
	tx.versions[id] = vs
	return nil
}

func (tx *transaction) loadAll() error {
	dir, err := fs.Dir(tx.root, false, "sessions", tx.Study, "breakpoints")
	if err == nil {
		ids, err := fs.Names(tx.root, dir)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !fs.ID(id) {
				return ErrDamaged
			}
			if err = tx.loadHistory(id); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, ev := range tx.events {
		if id := ev.breakpointID(); id != "" {
			if err := tx.loadHistory(id); err != nil {
				return err
			}
		}
	}
	return nil
}

func validReference(e Event, vs []Version) bool {
	if len(vs) == 0 {
		return false
	}
	if e.Pos == nil {
		return true
	} // todo_create refers to the breakpoint as a whole.
	n := e.Pos.Version
	if n < 1 || n > len(vs) {
		return false
	}
	v := vs[n-1]
	return references(e, v) && (e.Type != "cursor" || cursorOnly(v, vs))
}

func (tx *transaction) checkHistories() error {
	for _, e := range tx.events {
		vs, loaded := tx.versions[e.breakpointID()]
		if !loaded {
			continue
		}
		if !validReference(e, vs) {
			return ErrDamaged
		}
	}
	for _, vs := range tx.versions {
		for _, v := range vs {
			if !sameSurface(v, vs[0]) {
				return ErrDamaged
			}
			if v.EventSHA256 == "" {
				continue
			}
			e, ok := tx.requests[v.RequestID]
			if !ok || !references(e, v) || payload(e) != v.EventSHA256 {
				return ErrDamaged
			}
		}
	}
	return nil
}

type pending struct {
	Path    string  `json:"path"`
	Version Version `json:"version"`
	Event   Event   `json:"event"`
	SHA256  string  `json:"sha256,omitempty"`
}

// Unlike the retry digest, this binds the assigned sequence and timestamp.
func (p pending) digest() string            { p.SHA256 = ""; return fs.Digest(p) }
func (tx *transaction) pendingPath() string { return path.Join(tx.dir, "pending.json") }

// planPending builds the expected log in memory. No repair, cleanup or
// publication may occur until the whole operation's read set is verified.
func (tx *transaction) planPending() ([]pending, error) {
	var entries []pending
	err := fs.Read(tx.root, tx.pendingPath(), &entries)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, ErrDamaged
	}
	var previous int64
	for _, p := range entries {
		v, e := p.Version, p.Event
		if p.SHA256 == "" || p.SHA256 != p.digest() || e.Seq <= previous {
			return nil, ErrDamaged
		}
		previous = e.Seq
		if !fs.ID(v.BPID) || v.Version < 1 || !v.Breakpoint.valid(tx.Study, v.Version) || v.SHA256 != v.digest() {
			return nil, ErrDamaged
		}
		if _, err := time.Parse(time.RFC3339Nano, e.At); err != nil || !e.valid(tx.Study) {
			return nil, ErrDamaged
		}
		if e.RequestID != v.RequestID || !references(e, v) || v.EventSHA256 != payload(e) {
			return nil, ErrDamaged
		}
		dir := path.Join(tx.dir, "breakpoints", v.BPID)
		if p.Path != fs.Name(dir, v.Version) {
			return nil, ErrDamaged
		}
		if err = tx.loadHistory(v.BPID); err != nil {
			return nil, err
		}
		vs := tx.versions[v.BPID]
		old, exists := tx.requests[e.RequestID]
		if !exists && e.Seq != int64(len(tx.events))+1 {
			return nil, ErrDamaged
		}
		if v.Version > len(vs) {
			if exists || v.Version != len(vs)+1 {
				return nil, ErrDamaged
			}
			continue
		}
		if vs[v.Version-1].SHA256 != v.SHA256 {
			return nil, ErrDamaged
		}
		if exists {
			if fs.Digest(old) != fs.Digest(e) {
				return nil, ErrDamaged
			}
		} else {
			tx.record(e)
		}
	}
	return entries, nil
}

func (tx *transaction) reconcile(entries []pending, committed int) error {
	if len(entries) == 0 {
		return nil
	}
	for _, p := range entries {
		v := p.Version
		if v.Version > len(tx.versions[v.BPID]) {
			if err := fs.KeepConflict(tx.root, path.Dir(p.Path), v); err != nil {
				return err
			}
		} else if p.Event.Seq > int64(committed) {
			if err := tx.writeLine(p.Event); err != nil {
				return err
			}
		}
	}
	return fs.Remove(tx.root, tx.pendingPath())
}
