package session

import (
	"crypto/rand"
	"errors"
	"os"
	"path"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type scope struct {
	write bool
	all   bool
	id    string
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

func (tx *transaction) conflicts(id string) (*fs.Conflicts[Version], error) {
	if c := tx.copies[id]; c != nil {
		return c, nil
	}
	c, err := fs.ReadConflicts(tx.root, path.Join(tx.dir, "breakpoints", id), func(v Version) bool {
		return v.BPID == id && v.Version > 0 && fs.ID(v.RequestID) && v.SHA256 == v.digest() && v.Breakpoint.valid(tx.Study, v.Version)
	})
	if err != nil {
		return nil, err
	}
	if tx.copies == nil {
		tx.copies = make(map[string]*fs.Conflicts[Version])
	}
	tx.copies[id] = c
	return c, nil
}

type pending struct {
	keep    func() error // In-memory plan only, never part of the serialized intent.
	Path    string       `json:"path"`
	Version Version      `json:"version"`
	Event   Event        `json:"event"`
	SHA256  string       `json:"sha256,omitempty"`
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
	for i, p := range entries {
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
			copies, err := tx.conflicts(v.BPID)
			if err != nil {
				return nil, err
			}
			entries[i].keep = copies.Plan(tx.root, v)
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
		if p.keep != nil {
			if err := p.keep(); err != nil {
				return err
			}
		} else if p.Event.Seq > int64(committed) {
			if err := tx.writeLine(p.Event); err != nil {
				return err
			}
			tx.phase("pending-appended")
		}
	}
	if err := fs.Remove(tx.root, tx.pendingPath()); err != nil {
		return err
	}
	tx.phase("pending-cleared")
	return nil
}

// A repair has a durable identity before truncation, but does not claim a
// sequence number until any earlier pending event has reached the log.
type repairMarker struct {
	RequestID string `json:"request_id"`
	SHA256    string `json:"sha256"`
}

func (tx *transaction) phase(name string) {
	if tx.stage != nil {
		tx.stage(name)
	}
}
func (tx *transaction) repairPath() string { return path.Join(tx.dir, "repair.json") }

func (tx *transaction) readRepair() (string, error) {
	var marker repairMarker
	err := fs.Read(tx.root, tx.repairPath(), &marker)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	id := marker.RequestID
	if !fs.ID(id) || marker.SHA256 != fs.Digest(id) {
		return "", ErrDamaged
	}
	if old, ok := tx.requests[id]; ok && old.Type != "log_repaired" {
		return "", ErrDamaged
	}
	return id, nil
}

func (tx *transaction) startRepair() (string, error) {
	id := rand.Text()
	var hook func(string)
	if tx.stage != nil {
		hook = func(at string) { tx.phase("repair-" + at) }
	}
	err := fs.Publish(tx.root, tx.repairPath(), repairMarker{id, fs.Digest(id)}, hook)
	return id, err
}

func (tx *transaction) finishRepair(id string) error {
	if _, exists := tx.requests[id]; !exists {
		e := tx.stamp(Event{Actor: "system", Type: "log_repaired", RequestID: id})
		if err := tx.appendLine(e); err != nil {
			return err
		}
		tx.phase("repaired")
	}
	return fs.Remove(tx.root, tx.repairPath())
}
