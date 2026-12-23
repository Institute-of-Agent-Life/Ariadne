package layout

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type Allow struct {
	Mode string   `json:"mode"`
	When []string `json:"when"`
}

// Quiet is a situation in which nothing is suggested.
type Quiet struct {
	Surface  string `json:"surface"`
	Activity string `json:"activity"`
}

// Settings holds the fields that one layer states. A nil field is not stated.
type Settings struct {
	Preview     string            `json:"preview,omitzero"`
	IdleSeconds int               `json:"idle_seconds,omitzero"`
	Allow       *Allow            `json:"allow,omitzero"`
	Scenarios   map[string]string `json:"scenarios,omitzero"`
	Quiet       []Quiet           `json:"quiet,omitzero"`
}

func defaults() Settings {
	return Settings{"icon", 5, &Allow{"default", []string{}}, map[string]string{}, []Quiet{}}
}

var (
	tasks    = []string{"compare_tables", "read_source", "write_draft", "discuss", "browse"}
	triggers = []string{"difficulty", "after_decision", "after_end_discussion", "after_close_editor", "after_node_switch"}
)

func validScenario(s string) bool {
	task, trigger, _ := strings.Cut(s, "/")
	return slices.Contains(tasks, task) && slices.Contains(triggers, trigger)
}

func (s Settings) valid() bool {
	if s.Preview != "" && !slices.Contains([]string{"icon", "immediate", "after_idle", "after_send"}, s.Preview) || s.IdleSeconds < 0 || s.IdleSeconds > 3600 {
		return false
	}
	if a := s.Allow; a != nil && (a.Mode != "default" && a.Mode != "only" || slices.ContainsFunc(a.When, func(w string) bool { return !slices.Contains(triggers, w) })) {
		return false
	}
	for k, v := range s.Scenarios {
		if !validScenario(k) || v != "allow" && v != "off" {
			return false
		}
	}
	return !slices.ContainsFunc(s.Quiet, func(q Quiet) bool {
		return !slices.Contains([]string{"canvas", "table", "discussion", "source"}, q.Surface) || !slices.Contains([]string{"read", "type", "compare"}, q.Activity)
	})
}

// over puts the stated fields on top of the lower layer. Scenarios are
// combined one by one, because each can be set and removed on its own.
func (s Settings) over(low Settings) Settings {
	if s.Preview != "" {
		low.Preview = s.Preview
	}
	if s.IdleSeconds != 0 {
		low.IdleSeconds = s.IdleSeconds
	}
	if s.Allow != nil {
		low.Allow = s.Allow
	}
	if s.Scenarios != nil {
		all := map[string]string{}
		maps.Copy(all, low.Scenarios)
		maps.Copy(all, s.Scenarios)
		low.Scenarios = all
	}
	if s.Quiet != nil {
		low.Quiet = s.Quiet
	}
	return low
}

// remove takes one field away. It reports false for an unknown field.
func (s *Settings) remove(field string) bool {
	switch field {
	case "preview":
		s.Preview = ""
	case "idle_seconds":
		s.IdleSeconds = 0
	case "allow":
		s.Allow = nil
	case "scenarios":
		s.Scenarios = nil
	case "quiet":
		s.Quiet = nil
	default:
		name, ok := strings.CutPrefix(field, "scenarios.")
		if !ok || !validScenario(name) {
			return false
		}
		s.Scenarios = maps.Clone(s.Scenarios)
		delete(s.Scenarios, name)
	}
	return true
}

type SetSettings struct {
	RequestID   string   `json:"request_id"`
	Target      string   `json:"target"`
	Study       *Study   `json:"study,omitempty"`
	BaseVersion int      `json:"base_version"`
	Set         Settings `json:"set"`
	Remove      []string `json:"remove"`
}

// change is one stored version. A layer is the sum of its changes.
type change struct {
	SetSettings
	At string `json:"at"`
}

func (w SetSettings) valid() bool {
	if w.Target == "researcher" && w.Study != nil || w.Target == "study" && w.Study == nil || w.Target != "researcher" && w.Target != "study" {
		return false
	}
	stated := Settings{}
	for _, field := range w.Remove {
		if !stated.remove(field) {
			return false
		}
	}
	return w.BaseVersion >= 0 && fs.ID(w.RequestID) && w.Set.valid()
}

// Layer is what one layer states, without the layers below it.
type Layer struct {
	Version  int      `json:"version"`
	Settings Settings `json:"settings"`
}

// folder is that of the study, or of the researcher for a change to no study.
func (w SetSettings) folder() string {
	if w.Study == nil {
		return researcher
	}
	return w.Study.folder()
}

func (rm *room) changes() ([]change, error) {
	return history(rm, "settings", func(c change, n int) string {
		if !c.valid() || c.BaseVersion != n-1 || !moment(c.At) || c.folder() != rm.name {
			return ""
		}
		return c.RequestID
	})
}

func sum(list []change) Layer {
	l := Layer{Version: len(list)}
	for _, c := range list {
		for _, field := range c.Remove {
			l.Settings.remove(field)
		}
		l.Settings = c.Set.over(l.Settings)
	}
	return l
}

// Set changes one layer only.
func (s *Store) Set(w SetSettings) (Layer, error) {
	if !w.valid() {
		return Layer{}, ErrInvalid
	}
	var out Layer
	err := s.write(w.folder(), w.RequestID, func(rm *room, known any) error {
		list := rm.settings
		if old, ok := known.(change); ok {
			same := w
			same.BaseVersion = old.BaseVersion
			if fs.Digest(same) == fs.Digest(old.SetSettings) {
				out = sum(list[:old.BaseVersion+1])
				return nil
			}
		}
		if known != nil || len(list) != w.BaseVersion {
			return &Conflict{sum(list)}
		}
		c := change{w, now()}
		body, err := json.Marshal(c)
		if err != nil {
			return err
		}
		out = sum(append(list, c))
		return rm.commit(pending{File: fs.Name("settings", len(list)+1), Body: body})
	})
	return out, err
}

// Effective is the merged result. The study wins over the researcher.
type Effective struct {
	Settings   Settings `json:"settings"`
	Researcher Layer    `json:"researcher"`
	Study      Layer    `json:"study"`
}

func (s *Store) Settings(study Study) (Effective, error) {
	layer := func(rm *room) (Layer, error) {
		list, err := rm.changes()
		return sum(list), err
	}
	var out Effective
	var err error
	if out.Study, err = look(s, study.folder(), layer); err != nil {
		return out, err
	}
	if out.Researcher, err = look(s, researcher, layer); err != nil {
		return out, err
	}
	out.Settings = out.Study.Settings.over(out.Researcher.Settings.over(defaults()))
	return out, nil
}
