package layout

import (
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path"
	"regexp"
	"slices"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var plainName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// presetDir uses a plain name as it is. Any other name, such as a Chinese
// one, becomes a digest with a dot, which no plain name contains.
func presetDir(name string) string {
	if !plainName.MatchString(name) {
		name = "name." + fs.Hash([]byte(name))[:32]
	}
	return path.Join("presets", name)
}

// saved ties a version of a preset to its name and request. The version file
// itself holds only the layouts.
type saved struct {
	Name      string `json:"name"`
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	At        string `json:"at"`
	SHA256    string `json:"sha256"`
}

// Preset holds one layout for each environment that the researcher saved.
type Preset struct {
	Name    string   `json:"name"`
	Version int      `json:"version"`
	Layouts []Layout `json:"layouts"`
}
type SavePreset struct {
	RequestID   string   `json:"request_id"`
	Study       Study    `json:"study"`
	Name        string   `json:"name"`
	BaseVersion int      `json:"base_version"`
	Layouts     []Layout `json:"layouts"`
}

func validLayouts(study Study, list []Layout) bool {
	envs := map[string]bool{}
	for _, l := range list {
		if !l.valid(study) || envs[l.Env] {
			return false
		}
		envs[l.Env] = true
	}
	return len(list) > 0
}

// preset returns every version under one name, oldest first.
func (rm *room) preset(study Study, name string) ([][]Layout, error) {
	var rows []saved
	for _, r := range rm.presets {
		if r.Name == name {
			rows = append(rows, r)
		}
	}
	list, err := history(rm, presetDir(name), func(l []Layout, n int) string {
		if n > len(rows) || rows[n-1].Version != n || rows[n-1].SHA256 != fs.Digest(l) || !validLayouts(study, l) {
			return ""
		}
		return rows[n-1].RequestID
	})
	if err == nil && len(list) != len(rows) {
		return nil, ErrDamaged
	}
	return list, err
}

func newest(name string, list [][]Layout) Preset {
	p := Preset{Name: name, Version: len(list), Layouts: []Layout{}}
	if len(list) > 0 {
		p.Layouts = list[len(list)-1]
	}
	return p
}

func (s *Store) SavePreset(w SavePreset) (Preset, error) {
	if !validName(w.Name) || w.BaseVersion < 0 || !validLayouts(w.Study, w.Layouts) {
		return Preset{}, ErrInvalid
	}
	var out Preset
	err := s.write(w.Study.folder(), w.RequestID, func(rm *room, known any) error {
		list, err := rm.preset(w.Study, w.Name)
		if err != nil {
			return err
		}
		digest := fs.Digest(w.Layouts)
		if old, ok := known.(saved); ok && old.Name == w.Name && old.SHA256 == digest {
			out = Preset{w.Name, old.Version, w.Layouts}
			return nil
		}
		if known != nil || len(list) != w.BaseVersion {
			return &Conflict{newest(w.Name, list)}
		}
		n := len(list) + 1
		p := pending{File: fs.Name(presetDir(w.Name), n)}
		if p.Body, err = json.Marshal(w.Layouts); err != nil {
			return err
		}
		if err = rm.add(&p, presetLog, len(rm.presets)+1, saved{w.Name, n, w.RequestID, now(), digest}); err != nil {
			return err
		}
		out = Preset{w.Name, n, w.Layouts}
		return rm.commit(p)
	})
	return out, err
}

// Presets lists the newest version of each name, in the order of first use.
func (s *Store) Presets(study Study) ([]Preset, error) {
	return look(s, study.folder(), func(rm *room) ([]Preset, error) {
		out := []Preset{}
		seen := map[string]bool{}
		for _, r := range rm.presets {
			if seen[r.Name] {
				continue
			}
			seen[r.Name] = true
			list, err := rm.preset(study, r.Name)
			if err != nil {
				return nil, err
			}
			out = append(out, newest(r.Name, list))
		}
		return out, nil
	})
}

type ResolvePreset struct {
	Study    Study     `json:"study"`
	Env      string    `json:"env"`
	Displays []Display `json:"displays"`
}

// Resolved has the fields that a Write needs after the windows are in place.
type Resolved struct {
	Source string `json:"source"`
	Arrangement
}

// Resolve chooses and fits a layout of a preset. It stores nothing.
func (s *Store) Resolve(name string, r ResolvePreset) (Resolved, error) {
	if !validName(name) || !validDisplays(r.Displays) || Env(r.Displays) != r.Env {
		return Resolved{}, ErrInvalid
	}
	return look(s, r.Study.folder(), func(rm *room) (Resolved, error) {
		var out Resolved
		list, err := rm.preset(r.Study, name)
		if err != nil {
			return out, err
		}
		if len(list) == 0 {
			return out, os.ErrNotExist
		}
		options := list[len(list)-1]
		recent := map[string]int64{}
		for _, l := range options {
			if recent[l.Env], err = rm.lastUse(r.Study, l); err != nil {
				return out, err
			}
		}
		return Resolved{fromPreset + name, choose(options, r.Displays, recent).fit(r.Displays)}, nil
	})
}

// lastUse is the row of the last use of exactly this arrangement, zero for
// none. Another layout on the same screens does not count.
func (rm *room) lastUse(study Study, l Layout) (int64, error) {
	list, err := rm.used(study, l.Env)
	if err != nil {
		return 0, err
	}
	for _, e := range slices.Backward(rm.events) {
		if e.Type != "applied" || e.Env != l.Env {
			continue
		}
		var data appliedData
		if json.Unmarshal(e.Data, &data) != nil || data.Version < 1 || data.Version > len(list) {
			return 0, ErrDamaged
		}
		if fs.Digest(list[data.Version-1].Arrangement) == fs.Digest(l.Arrangement) {
			return e.Seq, nil
		}
	}
	return 0, nil
}

func abs(n int) int { return max(n, -n) }

// choose takes the same environment first, then the closest sizes among
// layouts with as many screens, then the closest number of screens. The one
// used last wins a tie.
func choose(list []Layout, screens []Display, recent map[string]int64) Layout {
	env := Env(screens)
	rank := func(l Layout) [2]int {
		if l.Env == env {
			return [2]int{}
		}
		if n := abs(len(l.Displays) - len(screens)); n > 0 {
			return [2]int{2, n}
		}
		sum := 0
		for i, d := range l.Displays {
			sum += abs(d.Size[0]-screens[i].Size[0]) + abs(d.Size[1]-screens[i].Size[1])
		}
		return [2]int{1, sum}
	}
	return slices.MinFunc(list, func(a, b Layout) int {
		x, y := rank(a), rank(b)
		if n := slices.Compare(x[:], y[:]); n != 0 {
			return n
		}
		return cmp.Compare(recent[b.Env], recent[a.Env])
	})
}

func share(n int, ratio float64) int { return max(1, int(math.Round(float64(n)*ratio))) }

// inside shrinks a box to the area if it must, then moves it in.
func (b Box) inside(area Box) Box {
	b.W, b.H = min(b.W, area.W), min(b.H, area.H)
	b.X = min(max(b.X, area.X), area.X+area.W-b.W)
	b.Y = min(max(b.Y, area.Y), area.Y+area.H-b.H)
	return b
}

func (d Display) area() Box { return Box{d.WorkArea[0], d.WorkArea[1], d.WorkArea[2], d.WorkArea[3]} }

// reachable is the rule that at least 80% of a window lies on one screen.
func (b Box) reachable(screens []Display) bool {
	return slices.ContainsFunc(screens, func(d Display) bool {
		a := d.area()
		w := min(b.X+b.W, a.X+a.W) - max(b.X, a.X)
		h := min(b.Y+b.H, a.Y+a.H) - max(b.Y, a.Y)
		return w > 0 && h > 0 && 10*w*h >= 8*b.W*b.H
	})
}

// fit carries an arrangement over to the current screens.
func (a Arrangement) fit(screens []Display) Arrangement {
	env, same := Env(screens), a.Env == Env(screens)
	target := func(display int) int {
		if display < len(screens) {
			return display
		}
		return primary(screens)
	}
	move := func(b Box, display int) Box {
		from, to := a.Displays[display], screens[target(display)]
		w, h := float64(to.Size[0])/float64(from.Size[0]), float64(to.Size[1])/float64(from.Size[1])
		return Box{
			to.Origin[0] + int(math.Round(float64(b.X-from.Origin[0])*w)), to.Origin[1] + int(math.Round(float64(b.Y-from.Origin[1])*h)),
			share(b.W, w), share(b.H, h),
		}
	}
	window := func(w Window) Window {
		// The same screens keep the exact place, unless the Dock moved over it.
		if same && w.reachable(screens) {
			return w
		}
		to := target(w.Display)
		return Window{to, move(w.Box, w.Display).inside(screens[to].area())}
	}
	d, old := a.Discussion, a.Main
	a.Main.Window, d.Window = window(old.Window), window(d.Window)
	if a.Main.Window != old.Window || !same {
		// Panels belong to the main window and follow it.
		size := move(Box{0, 0, d.Right.Width, d.Bottom.Height}, old.Display)
		d.Float = move(d.Float, old.Display).inside(a.Main.Box)
		d.Right.Width, d.Bottom.Height = min(size.W, a.Main.W), min(size.H, a.Main.H)
	}
	a.Env, a.Displays, a.Discussion = env, screens, d
	return a
}
