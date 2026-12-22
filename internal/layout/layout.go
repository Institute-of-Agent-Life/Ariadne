package layout

import (
	"encoding/json"
	"path"
	"slices"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func envDir(env string) string { return path.Join("envs", env) }

// used returns the versions of one environment, oldest first.
func (rm *room) used(study Study, env string) ([]Layout, error) {
	return history(rm, envDir(env), func(l Layout, n int) string {
		if !l.valid(study) || l.Env != env || l.BaseVersion != n-1 {
			return ""
		}
		return l.RequestID
	})
}

// Used is the layout in force. Version zero means that there is none.
type Used struct {
	Version int     `json:"version"`
	Layout  *Layout `json:"layout"`
}

func latest(list []Layout) Used {
	if len(list) == 0 {
		return Used{}
	}
	return Used{len(list), &list[len(list)-1]}
}

// Use stores a layout after the researcher's own action and after the windows
// are in place. The version and its events are written as one operation.
func (s *Store) Use(w Write) (Used, error) {
	name, preset := cutPreset(w.Source)
	if !preset && w.Source != "used" || w.BaseVersion < 0 || !w.Arrangement.valid() {
		return Used{}, ErrInvalid
	}
	var out Used
	err := s.write(w.Study.folder(), w.RequestID, func(rm *room, known any) error {
		list, err := rm.used(w.Study, w.Env)
		if err != nil {
			return err
		}
		l := Layout{Schema, w.Study, w.Arrangement, w.Source, now(), w.RequestID, w.BaseVersion}
		for i, old := range list {
			if old.RequestID != w.RequestID {
				continue
			}
			same := l
			same.At, same.BaseVersion = old.At, old.BaseVersion
			if fs.Digest(same) != fs.Digest(old) {
				break
			}
			out = Used{i + 1, &old}
			return nil
		}
		// A preset gets its own event. Its id is derived, so it repeats too.
		applied := "preset-" + fs.Hash([]byte(w.RequestID))[:32]
		if known != nil || len(list) != w.BaseVersion || preset && rm.claims[applied] != nil {
			return &Conflict{latest(list)}
		}
		var p pending
		if p.Body, err = json.Marshal(l); err != nil {
			return err
		}
		p.File = fs.Name(envDir(l.Env), len(list)+1)
		n := len(rm.events)
		log := func(kind, request string, data any) error {
			n++
			return rm.add(&p, eventLog, n, event(int64(n), l.At, request, kind, l.Env, "researcher", data))
		}
		if preset {
			if !slices.ContainsFunc(rm.presets, func(x saved) bool { return x.Name == name }) {
				return ErrInvalid
			}
			if err = log("preset_applied", applied, presetApplied{name}); err != nil {
				return err
			}
		}
		if err = log("applied", w.RequestID, appliedData{len(list) + 1, l.Source}); err != nil {
			return err
		}
		out = Used{len(list) + 1, &l}
		return rm.commit(p)
	})
	return out, err
}

// Other is an environment in which the study also has a layout.
type Other struct {
	Env      string    `json:"env"`
	Displays []Display `json:"displays"`
	Version  int       `json:"version"`
}

// Opening tells a window how to start in an environment.
type Opening struct {
	State string `json:"state"`
	Used
	Others []Other `json:"other_envs"`
}

func (s *Store) Open(study Study, env string, sessions Snapshots) (Opening, error) {
	if !fs.ID(env) {
		return Opening{}, ErrInvalid
	}
	out, err := look(s, study.folder(), func(rm *room) (Opening, error) {
		out := Opening{State: "first_open", Others: []Other{}}
		envs, err := rm.names("envs")
		if err != nil {
			return out, err
		}
		for _, e := range envs {
			list, err := rm.used(study, e)
			if err != nil {
				return out, err
			}
			switch last := latest(list); {
			case last.Version == 0:
			case e == env:
				out.State, out.Used = "used", last
			default:
				out.Others = append(out.Others, Other{e, last.Layout.Displays, last.Version})
			}
		}
		return out, nil
	})
	if err != nil || out.State == "used" {
		return out, err
	}
	worked := len(out.Others) > 0
	if !worked {
		visit, err := sessions.Snapshot(study)
		if err != nil {
			return out, err
		}
		worked = slices.ContainsFunc(visit.Events, work)
	}
	if worked {
		out.State = "scene_only"
	}
	return out, nil
}
