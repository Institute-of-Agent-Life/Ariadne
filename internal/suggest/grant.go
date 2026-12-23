package suggest

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A study can begin without a run. These are the objects of the four grants
// that an assistant may get there. Run is always null, and every other grant
// still has to name a run.
type (
	ModelCall struct {
		Study   refs.Study        `json:"study"`
		Run     *refs.Ref         `json:"run"`
		Starts  []refs.Ref        `json:"starts"`
		Models  []string          `json:"models"`
		Sources []library.Allowed `json:"sources"`
	}
	Propose struct {
		Study  refs.Study `json:"study"`
		Run    *refs.Ref  `json:"run"`
		Models []string   `json:"models"`
		Tools  []string   `json:"tools"`
	}
	ReadSource struct {
		Study   refs.Study        `json:"study"`
		Run     *refs.Ref         `json:"run"`
		Sources []library.Allowed `json:"sources"`
	}
	SearchLibrary struct {
		Study     refs.Study `json:"study"`
		Run       *refs.Ref  `json:"run"`
		Libraries []Scope    `json:"libraries"`
	}
	Scope struct {
		ID          string   `json:"id"`
		Disciplines []string `json:"disciplines"`
	}
)

// ParseObject reads the object of a grant without a run. A missing member is as
// wrong as an unknown one: nobody should have to guess what was granted.
func ParseObject(action string, raw []byte) (any, error) {
	switch action {
	case "model_call":
		return object(raw, func(x ModelCall) (refs.Study, *refs.Ref, bool) {
			starts := !slices.ContainsFunc(x.Starts, func(r refs.Ref) bool { return r.Kind != "start" || r.Study != x.Study })
			return x.Study, x.Run, starts && len(x.Starts) > 0 && sources(x.Study, x.Sources)
		})
	case "propose":
		return object(raw, func(x Propose) (refs.Study, *refs.Ref, bool) {
			known := !slices.ContainsFunc(x.Tools, func(t string) bool { return Tools[t] == nil })
			return x.Study, x.Run, known && len(x.Tools) > 0
		})
	case "read_source":
		return object(raw, func(x ReadSource) (refs.Study, *refs.Ref, bool) {
			return x.Study, x.Run, len(x.Sources) > 0 && sources(x.Study, x.Sources)
		})
	case "search_library":
		return object(raw, func(x SearchLibrary) (refs.Study, *refs.Ref, bool) {
			empty := slices.ContainsFunc(x.Libraries, func(s Scope) bool { return s.ID == "" || len(s.Disciplines) == 0 })
			return x.Study, x.Run, len(x.Libraries) > 0 && !empty
		})
	}
	return nil, invalid("action")
}

func object[T any](raw []byte, check func(T) (refs.Study, *refs.Ref, bool)) (any, error) {
	x, err := parse[T](raw)
	if err != nil {
		return nil, err
	}
	var got, want map[string]json.RawMessage
	b, err := json.Marshal(x)
	if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal(b, &want) != nil {
		return nil, invalid("object")
	}
	study, run, ok := check(x)
	if !ok || run != nil || study.ID == "" || !slices.Equal(slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want))) {
		return nil, invalid("object")
	}
	return x, nil
}

func sources(study refs.Study, list []library.Allowed) bool {
	return !slices.ContainsFunc(list, func(a library.Allowed) bool {
		foreign := func(r refs.Ref, kind string) bool { return r.Kind != kind || r.Study != study }
		return foreign(a.Source, "source") || !slices.Contains([]string{"metadata", "passages", "full"}, a.Level) ||
			slices.ContainsFunc(a.Passages, func(r refs.Ref) bool { return foreign(r, "passage") })
	})
}
