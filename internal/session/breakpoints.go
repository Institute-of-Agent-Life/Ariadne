package session

import (
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func (v Version) digest() string { v.SHA256 = ""; return fs.Digest(v) }

// repeats reports whether a version says the same as one that is stored. Their events
// are compared by themselves.
func (v Version) repeats(old Version) bool {
	v.Version, v.SHA256, v.EventSHA256 = old.Version, old.SHA256, old.EventSHA256
	said := fs.Meaning(v)
	return said != "" && said == fs.Meaning(old)
}
func (v Version) valid(study refs.Study) bool {
	return v.Study == study && v.Breakpoint.valid(study, v.Version)
}
func references(e Event, v Version) bool {
	p := e.Pos
	return p != nil && p.Breakpoint != nil && *p.Breakpoint == v.BPID && p.Version == v.Version &&
		fs.Digest(p.Place) == fs.Digest(v.Place) && p.Viewport == v.Viewport &&
		(p.Discussion != nil) == (v.Kind == "discussion") && (e.Type != "edit" || e.Surface == v.Editor.Surface)
}

// WriteBreakpoint publishes one immutable version. An attached event uses
// the same request_id and references base_version+1. Leave seq and at zero.
func (s *Store) WriteBreakpoint(w Write) (*Version, *Event, error) {
	if err := w.Place.check(s.Study); err != nil {
		return nil, nil, err
	}
	if !w.Editor.validJSON(fs.UniqueJSON) || !w.Editor.validNewFocus() {
		return nil, nil, ErrInvalid
	}
	if w.Event != nil {
		if w.Event.Type == "cursor" && (w.Event.Pos == nil || w.Event.Pos.Version < 2) {
			return nil, nil, ErrInvalid
		}
		if err := w.Event.checkPosition(s.Study); err != nil {
			return nil, nil, err
		}
	}
	var result *Version
	var event *Event
	if !fs.ID(w.BPID) || !fs.ID(w.RequestID) || w.BaseVersion < 0 {
		return nil, nil, ErrInvalid
	}
	err := s.locked(scope{id: w.BPID, write: true}, func(tx *transaction) error {
		vs := tx.versions[w.BPID]
		conflict := tx.state.conflict()
		if len(vs) > 0 {
			conflict.Latest = &vs[len(vs)-1]
		}
		v := Version{BPID: w.BPID, RequestID: w.RequestID, Study: s.Study, Version: w.BaseVersion + 1, Breakpoint: w.Breakpoint}
		var ev Event
		if w.Event != nil {
			ev = *w.Event
			s.sign(&ev)
			if ev.RequestID != v.RequestID || !ev.valid(s.Study) || ev.Pos == nil {
				return ErrInvalid
			}
			v.EventSHA256 = payload(ev)
		}
		// A retried request may have a refreshed base. Compare at the
		// original number, but number any rejected copy from the submitted base.
		var saved *Version
		for i := range vs {
			if vs[i].RequestID == w.RequestID {
				saved = &vs[i]
				old := tx.requests[w.RequestID] // verified by checkHistories
				if v.repeats(*saved) && (w.Event != nil) == (saved.EventSHA256 != "") && (w.Event == nil || ev.repeats(old)) {
					if w.Event != nil {
						event = &old
					}
					result = saved
					return nil
				}
				break
			}
		}
		if v.Version < 1 || !v.valid(s.Study) || len(vs) > 0 && !sameSurface(v, vs[0]) {
			return ErrInvalid
		}
		if w.Event != nil {
			ref := v
			if saved != nil && ev.Pos.Version == saved.Version {
				ref.Version = saved.Version
			}
			if ev.Seq != 0 || ev.At != "" || !references(ev, ref) || ev.Type == "cursor" && !cursorOnly(ref, vs) {
				return ErrInvalid
			}
		}
		v.SHA256 = v.digest()
		_, seen := tx.requests[w.RequestID]
		if saved != nil || seen || w.BaseVersion != len(vs) || w.Event != nil && tx.state.check(ev) != nil {
			if err := tx.copies[w.BPID].KeepConflict(tx.root, v); err != nil {
				return err
			}
			return conflict
		}
		dir, err := fs.Dir(tx.root, true, "sessions", tx.Study.Dir(), "breakpoints", w.BPID)
		if err != nil {
			return err
		}
		file := fs.Name(dir, v.Version)
		if w.Event != nil {
			ev = tx.stamp(ev)
			if err = tx.openLog(); err != nil {
				return err
			}
			p := pending{Path: file, Version: v, Event: ev}
			p.SHA256 = p.digest()
			if err = fs.Publish(tx.root, tx.pendingPath(), []pending{p}, nil); err != nil {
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
	err := s.locked(scope{all: true}, func(tx *transaction) error {
		for _, vs := range tx.versions {
			if len(vs) > 0 {
				out = append(out, vs[len(vs)-1])
			}
		}
		slices.SortFunc(out, func(a, b Version) int { return strings.Compare(a.BPID, b.BPID) })
		return nil
	})
	return out, err
}

// ReadBreakpoint uses version zero for the latest published draft.
func (s *Store) ReadBreakpoint(id string, n int) (*Version, error) {
	var out *Version
	if n < 0 || !fs.ID(id) {
		return nil, ErrInvalid
	}
	err := s.locked(scope{id: id}, func(tx *transaction) error {
		vs := tx.versions[id]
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
	// Only "ok" permits automatic placement. Other states preserve the
	// historical focus and latest fields for explicit user selection.
	FocusState    string     `json:"focus_state"`
	Target        Target     `json:"target"`
	Editor        *Editor    `json:"editor"`
	Selection     *Selection `json:"selection"`
	Anchors       []Anchor   `json:"anchors"`
	LatestVersion int        `json:"latest_version"`
}

func (s *Store) Restore() (Restoration, error) {
	out := Restoration{FocusState: "ok"}
	err := s.locked(scope{all: true}, func(tx *transaction) error {
		out.Target = Resolve(tx.state)
		p := out.Target.Pos
		if p == nil || p.Breakpoint == nil {
			return nil
		}
		vs := tx.versions[*p.Breakpoint]
		if p.Version < 1 || p.Version > len(vs) {
			return ErrDamaged
		}
		snapshot, latest := vs[p.Version-1], vs[len(vs)-1]
		// Resolve overlays cursor.Version. The event itself still holds
		// the original research or mark target.
		origin := tx.events[out.Target.Seq-1].Pos
		out.FocusState = restoredFocus(vs[origin.Version-1].Editor, snapshot.Editor, latest.Editor)
		out.Editor = &snapshot.Editor
		out.Editor.Fields = latest.Editor.Fields
		out.Selection = snapshot.Selection
		out.Anchors = latest.Anchors
		out.LatestVersion = latest.Version
		return nil
	})
	return out, err
}
