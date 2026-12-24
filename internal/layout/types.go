// Package layout remembers where the researcher put windows and panels, by
// study and by set of screens. It never stores the research itself.
package layout

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const Schema = "ariadne.layout/v1"

var (
	ErrInvalid = fs.Invalid
	ErrDamaged = fs.Damaged
)

// Conflict carries what is already stored, so that a window can show it.
type Conflict struct {
	Latest any `json:"latest"`
}

func (*Conflict) Error() string { return "layout version or request conflict" }

type Study struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
}

func (s *Study) UnmarshalJSON(raw []byte) error { return (*refs.Study)(s).UnmarshalJSON(raw) }

// The folder of an unusable id is empty, which no operation accepts.
func (s Study) folder() string {
	if !fs.ID(s.ID) {
		return ""
	}
	return fs.StudyName(s.ID, s.Synthetic)
}

// NamedStudy reads the two query parameters. Neither has a default.
func NamedStudy(id, synthetic string) (Study, error) {
	if !fs.ID(id) || synthetic != "true" && synthetic != "false" {
		return Study{}, ErrInvalid
	}
	return Study{id, synthetic == "true"}, nil
}

// Parse accepts exactly the fields of T. Unknown fields are refused, which
// keeps drafts, carets and selections out of a layout, and so are missing
// ones, which would otherwise read as false or zero.
func Parse[T any](body []byte) (T, error) {
	var v T
	var given, kept any
	if fs.Decode(body, &v) != nil || json.Unmarshal(body, &given) != nil {
		return v, ErrInvalid
	}
	raw, err := json.Marshal(v)
	if err != nil || json.Unmarshal(raw, &kept) != nil || !reflect.DeepEqual(given, kept) {
		return v, ErrInvalid
	}
	return v, nil
}

type Box struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}
type Window struct {
	Display int `json:"display"`
	Box
}
type MainWindow struct {
	Window
	Maximized bool `json:"maximized"`
}
type Right struct {
	Width int `json:"width"`
}
type Bottom struct {
	Height int `json:"height"`
}

// Discussion keeps the size of every container, so that going back to one
// restores its last size.
type Discussion struct {
	Container string `json:"container"`
	Float     Box    `json:"float"`
	Right     Right  `json:"right"`
	Bottom    Bottom `json:"bottom"`
	Window    Window `json:"window"`
}
type Arrangement struct {
	Env        string     `json:"env"`
	Displays   []Display  `json:"displays"`
	Discussion Discussion `json:"discussion"`
	Main       MainWindow `json:"main"`
	FocusMode  bool       `json:"focus_mode"`
}

var containers = []string{"node", "float", "right", "bottom", "window"}

func (a Arrangement) valid() bool {
	d := a.Discussion
	on := func(w Window) bool { return w.within() && w.Display >= 0 && w.Display < len(a.Displays) }
	return validDisplays(a.Displays) && a.Env == Env(a.Displays) && slices.Contains(containers, d.Container) &&
		d.Float.within() && (Box{0, 0, d.Right.Width, d.Bottom.Height}).within() && on(d.Window) && on(a.Main.Window)
}

// Write is a layout that the researcher just used.
type Write struct {
	RequestID   string `json:"request_id"`
	Study       Study  `json:"study"`
	BaseVersion int    `json:"base_version"`
	Source      string `json:"source"`
	Arrangement
}

// Layout is one immutable version.
type Layout struct {
	Schema string `json:"schema"`
	Study  Study  `json:"study"`
	Arrangement
	Source      string `json:"source"`
	At          string `json:"at"`
	RequestID   string `json:"request_id"`
	BaseVersion int    `json:"base_version"`
}

const fromPreset = "preset:"

func cutPreset(source string) (string, bool) { return strings.CutPrefix(source, fromPreset) }

func (l Layout) valid(study Study) bool {
	name, preset := cutPreset(l.Source)
	return l.Schema == Schema && l.Study == study && l.Arrangement.valid() && fs.ID(l.RequestID) && l.BaseVersion >= 0 && moment(l.At) &&
		(l.Source == "used" || l.Source == "first_fit" || preset && validName(name))
}

// text is free text that reaches a stored record.
func text(s string, most int) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= most
}
func validName(s string) bool {
	return text(s, 64) && s == strings.TrimSpace(s) && !strings.ContainsFunc(s, unicode.IsControl)
}
