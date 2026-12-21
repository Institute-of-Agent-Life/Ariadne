package session

import (
	"errors"
	"os"
	"path"
	"slices"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (v Version) digest() string { v.SHA256 = ""; return fs.Digest(v) }
func (tx *transaction) history(id string, create bool) (string, []Version, error) {
	dir, e := fs.Dir(tx.root, create, "sessions", tx.Study, "breakpoints", id)
	if e != nil {
		return "", nil, e
	}
	vs, e := fs.History(tx.root, dir, func(v Version, n int) string {
		if v.BPID != id || v.Version != n || v.SHA256 != v.digest() || !v.Breakpoint.valid(tx.Study, n) {
			return ""
		}
		return v.RequestID
	})
	return dir, vs, e
}
func references(e Event, v Version) bool {
	p := e.Pos
	return p != nil && p.Breakpoint != nil && *p.Breakpoint == v.BPID && p.Version == v.Version &&
		fs.Digest(p.Place) == fs.Digest(v.Place) && p.Viewport == v.Viewport &&
		(p.Discussion != nil) == (v.Kind == "discussion") && (e.Type != "edit" || e.Surface == v.Editor.Surface)
}

type pending struct {
	Path    string  `json:"path"`
	Version Version `json:"version"`
	Event   Event   `json:"event"`
}

func (tx *transaction) pendingPath() string { return path.Join(tx.dir, "pending.json") }
func (tx *transaction) reconcile() error {
	var entries []pending
	err := fs.Read(tx.root, tx.pendingPath(), &entries)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return ErrDamaged
	}
	for _, p := range entries {
		v, e := p.Version, p.Event
		if !fs.ID(v.BPID) || v.Version < 1 || !v.Breakpoint.valid(tx.Study, v.Version) || v.SHA256 != v.digest() {
			return ErrDamaged
		}
		if _, err := time.Parse(time.RFC3339Nano, e.At); err != nil || !e.valid(tx.Study) || e.Seq < 1 {
			return ErrDamaged
		}
		if e.RequestID != v.RequestID || !references(e, v) || v.EventSHA256 != payload(e) {
			return ErrDamaged
		}
		dir, vs, err := tx.history(v.BPID, false)
		if err != nil || p.Path != fs.Name(dir, v.Version) || v.Version > len(vs)+1 {
			return ErrDamaged
		}
		old, exists := tx.requests[e.RequestID]
		if v.Version > len(vs) {
			if exists {
				return ErrDamaged
			}
			if err = fs.KeepConflict(tx.root, dir, v); err != nil {
				return err
			}
		} else if vs[v.Version-1].SHA256 != v.SHA256 {
			return ErrDamaged
		} else if exists {
			if fs.Digest(old) != fs.Digest(e) {
				return ErrDamaged
			}
		} else if err = tx.appendLine(e); err != nil {
			return err
		}
	}
	return fs.Remove(tx.root, tx.pendingPath())
}

// WriteBreakpoint publishes one immutable version. An attached event uses
// the same request_id and references base_version+1. Leave seq and at zero.
func (s *Store) WriteBreakpoint(w Write) (*Version, *Event, error) {
	var result *Version
	var event *Event
	err := s.locked(func(tx *transaction) error {
		if !fs.ID(w.BPID) || !fs.ID(w.RequestID) || w.BaseVersion < 0 {
			return ErrInvalid
		}
		dir, vs, err := tx.history(w.BPID, true)
		if err != nil {
			return err
		}
		conflict := tx.state.conflict()
		if len(vs) > 0 {
			conflict.Latest = &vs[len(vs)-1]
		}
		v := Version{BPID: w.BPID, RequestID: w.RequestID, Version: w.BaseVersion + 1, Breakpoint: w.Breakpoint}
		// A caller may have refreshed its base since the original response
		// was lost. Check the snapshot against the original version first.
		var saved *Version
		for i := range vs {
			if vs[i].RequestID == w.RequestID {
				saved = &vs[i]
				v.Version = saved.Version
				break
			}
		}
		if v.Version < 1 || !v.Breakpoint.valid(s.Study, v.Version) {
			return ErrInvalid
		}
		var ev Event
		if w.Event != nil {
			ev = *w.Event
			if ev.RequestID != v.RequestID || !ev.valid(s.Study) {
				return ErrInvalid
			}
			v.EventSHA256 = payload(ev)
		}
		v.SHA256 = v.digest()
		old, seen := tx.requests[w.RequestID]
		if saved != nil {
			if saved.SHA256 != v.SHA256 {
				return conflict
			}
			if w.Event != nil {
				if !seen || payload(old) != saved.EventSHA256 {
					return ErrDamaged
				}
				event = &old
			}
			result = saved
			return nil
		}
		if seen {
			return conflict
		}
		if w.Event != nil && (ev.Seq != 0 || ev.At != "" || !references(ev, v)) {
			return ErrInvalid
		}
		if w.BaseVersion != len(vs) {
			if err = fs.KeepConflict(tx.root, dir, v); err != nil {
				return err
			}
			return conflict
		}
		file := fs.Name(dir, v.Version)
		if w.Event != nil {
			if err = tx.state.check(ev); err != nil {
				return err
			}
			ev = tx.stamp(ev)
			if err = fs.Publish(tx.root, tx.pendingPath(), []pending{{file, v, ev}}, nil); err != nil {
				return err
			}
		}
		if err = fs.Publish(tx.root, file, v, s.stage); err != nil {
			return err
		}
		if w.Event != nil {
			if err = tx.appendLine(ev); err != nil {
				return err
			}
			if s.stage != nil {
				s.stage("appended")
			}
			if err = fs.Remove(tx.root, tx.pendingPath()); err != nil {
				return err
			}
			event = &ev
		}
		result = &v
		return nil
	})
	return result, event, err
}

func (s *Store) ListBreakpoints() ([]Version, error) {
	out := []Version{}
	err := s.locked(func(tx *transaction) error {
		dir, e := fs.Dir(tx.root, false, "sessions", s.Study, "breakpoints")
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil {
			return e
		}
		ids, e := fs.Names(tx.root, dir)
		if e != nil {
			return e
		}
		slices.Sort(ids)
		for _, id := range ids {
			_, vs, err := tx.history(id, false)
			if err != nil {
				return err
			}
			if len(vs) > 0 {
				out = append(out, vs[len(vs)-1])
			}
		}
		return nil
	})
	return out, err
}

// ReadBreakpoint uses version zero for the latest published draft.
func (s *Store) ReadBreakpoint(id string, n int) (*Version, error) {
	var out *Version
	err := s.locked(func(tx *transaction) error {
		if n < 0 || !fs.ID(id) {
			return ErrInvalid
		}
		_, vs, e := tx.history(id, false)
		if e != nil {
			return e
		}
		if n == 0 {
			n = len(vs)
		}
		if n == 0 || n > len(vs) {
			return os.ErrNotExist
		}
		out = &vs[n-1]
		return nil
	})
	return out, err
}

type Restoration struct {
	Target        Target     `json:"target"`
	Editor        *Editor    `json:"editor"`
	Selection     *Selection `json:"selection"`
	Anchors       []Anchor   `json:"anchors"`
	LatestVersion int        `json:"latest_version"`
}

func (s *Store) Restore() (Restoration, error) {
	var out Restoration
	err := s.locked(func(tx *transaction) error {
		out.Target = Resolve(tx.state)
		p := out.Target.Pos
		if p == nil || p.Breakpoint == nil {
			return nil
		}
		_, vs, e := tx.history(*p.Breakpoint, false)
		if errors.Is(e, os.ErrNotExist) {
			return ErrDamaged
		}
		if e != nil {
			return e
		}
		if p.Version < 1 || p.Version > len(vs) {
			return ErrDamaged
		}
		snapshot, latest := vs[p.Version-1], vs[len(vs)-1]
		out.Editor = &snapshot.Editor
		out.Editor.Fields = latest.Editor.Fields
		out.Selection = snapshot.Selection
		out.Anchors = latest.Anchors
		out.LatestVersion = latest.Version
		return nil
	})
	return out, err
}
