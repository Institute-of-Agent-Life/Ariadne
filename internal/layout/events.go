package layout

import (
	"encoding/json"
	"errors"
	"os"
	"slices"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Event is one row of the layout journal.
type Event struct {
	Seq       int64           `json:"seq"`
	At        string          `json:"at"`
	RequestID string          `json:"request_id"`
	Type      string          `json:"type"`
	Env       string          `json:"env"`
	Actor     string          `json:"actor"`
	Data      json.RawMessage `json:"data"`
}

type (
	appliedData struct {
		Version int    `json:"version"`
		Source  string `json:"source"`
	}
	presetApplied struct {
		Name string `json:"name"`
	}
	envChanged struct {
		Old      string    `json:"old"`
		New      string    `json:"new"`
		Displays []Display `json:"displays"`
	}
	fitted struct {
		Container string `json:"container"`
		Activity  string `json:"activity"`
	}
	windowState struct {
		Role      string `json:"role"`
		Display   int    `json:"display"`
		Bounds    [4]int `json:"bounds"`
		Container string `json:"container"`
		Geometry  string `json:"geometry"`
	}
	windowsMoved struct {
		Windows []windowState `json:"windows"`
	}
	handoff struct {
		State   string `json:"state"`
		Epoch   int64  `json:"epoch"`
		Version int    `json:"version"`
	}
	rejected struct {
		BaseVersion int    `json:"base_version"`
		Source      string `json:"source"`
		Arrangement
	}
	suggested struct {
		SuggestionID string    `json:"suggestion_id"`
		Container    string    `json:"container"`
		Targets      []Visible `json:"targets,omitzero"`
	}
	answered struct {
		SuggestionID string `json:"suggestion_id"`
		Response     string `json:"response"`
	}
)

// Visible says whether a suggested layout shows one compared cell.
type Visible struct {
	ID      string `json:"id"`
	Visible bool   `json:"visible"`
}

func event(seq int64, at, request, kind, env, actor string, data any) Event {
	raw, _ := json.Marshal(data)
	return Event{seq, at, request, kind, env, actor, raw}
}

// shape returns the data in the order of the fields of T, so that a repeat
// with another order of keys is still the same.
func shape[T any](ok func(string, T) bool) func(string, json.RawMessage) any {
	return func(env string, raw json.RawMessage) any {
		v, err := Parse[T](raw)
		if err != nil || !ok(env, v) {
			return nil
		}
		return v
	}
}

// reported lists what a window may log. Each type has a fixed shape, so no
// text from the research can enter. The core alone logs the other types,
// together with the record they describe.
var reported = map[string]func(string, json.RawMessage) any{
	"env_changed": shape(func(env string, v envChanged) bool {
		return (v.Old == "" || fs.ID(v.Old)) && v.New == env && validDisplays(v.Displays) && Env(v.Displays) == env
	}),
	"fit": shape(func(_ string, v fitted) bool {
		return slices.Contains(containers, v.Container) && slices.Contains([]string{"type", "read", "other"}, v.Activity)
	}),
	"window": shape(func(_ string, v windowsMoved) bool {
		return len(v.Windows) > 0 && !slices.ContainsFunc(v.Windows, func(w windowState) bool {
			return w.Role != "main" && w.Role != "discussion" || w.Display < 0 || w.Display >= maxDisplays || !(Box{w.Bounds[0], w.Bounds[1], w.Bounds[2], w.Bounds[3]}).within() ||
				!slices.Contains(containers, w.Container) || w.Geometry != "physical" && w.Geometry != "simulated"
		})
	}),
	"handoff": shape(func(_ string, v handoff) bool {
		return slices.Contains([]string{"start", "done", "cancelled"}, v.State) && v.Epoch >= 0 && v.Version >= 0
	}),
	"rejected_write": shape(func(env string, v rejected) bool {
		name, preset := cutPreset(v.Source)
		return v.BaseVersion >= 0 && v.Arrangement.valid() && v.Env == env && (v.Source == "used" || preset && validName(name))
	}),
}

func (rm *room) event(request string) *Event {
	if i := slices.IndexFunc(rm.events, func(e Event) bool { return e.RequestID == request }); i >= 0 {
		return &rm.events[i]
	}
	return nil
}

// Report is something that the program did to the windows on its own.
type Report struct {
	RequestID string          `json:"request_id"`
	Study     Study           `json:"study"`
	Type      string          `json:"type"`
	Env       string          `json:"env"`
	Data      json.RawMessage `json:"data"`
}

func (s *Store) Report(r Report) (Event, error) {
	check := reported[r.Type]
	if check == nil || !fs.ID(r.Env) {
		return Event{}, ErrInvalid
	}
	data := check(r.Env, r.Data)
	if data == nil {
		return Event{}, ErrInvalid
	}
	var out Event
	err := s.write(r.Study.folder(), r.RequestID, func(rm *room, known any) error {
		out = event(int64(len(rm.events))+1, now(), r.RequestID, r.Type, r.Env, "system", data)
		if known != nil {
			old, _ := known.(Event)
			out.Seq, out.At = old.Seq, old.At
			if fs.Digest(out) != fs.Digest(old) {
				return &Conflict{known}
			}
			return nil
		}
		var p pending
		if err := rm.add(&p, eventLog, int(out.Seq), out); err != nil {
			return err
		}
		return rm.commit(p)
	})
	return out, err
}

// Events returns the rows after a sequence number, zero for all.
func (s *Store) Events(study Study, after int64) ([]Event, error) {
	if after < 0 {
		return nil, ErrInvalid
	}
	return look(s, study.folder(), func(rm *room) ([]Event, error) {
		return append([]Event{}, rm.events[min(after, int64(len(rm.events))):]...), nil
	})
}

// names lists a directory. A missing one is empty.
func (rm *room) names(dir string) ([]string, error) {
	if rm.root == nil {
		return nil, nil
	}
	names, err := fs.Names(rm.root, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	slices.Sort(names)
	return names, err
}
