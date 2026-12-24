package serve

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestRunlessCoverage(t *testing.T) {
	study := refs.Study{ID: "s", Synthetic: true}
	text := func(v any) string { b, e := json.Marshal(v); must(t, e); return string(b) }
	ref := func(kind, id string) string {
		return text(refs.Ref{Study: study, Kind: kind, ID: id, Version: 1, SHA256: strings.Repeat("a", 64)})
	}
	object := func(rest string) string { return `{"study":` + text(study) + `,"run":null,` + rest + `}` }
	source := func(id, level string, passages ...string) string {
		return `{"source":` + ref("source", id) + `,"level":"` + level + `","passages":[` + strings.Join(passages, ",") + `]}`
	}
	p1, p2 := ref("passage", "p1"), ref("passage", "p2")
	search := func(list string) string { return object(`"libraries":[` + list + `]`) }
	read := func(list string) string { return object(`"sources":[` + list + `]`) }
	propose := func(models, tools string) string { return object(`"models":[` + models + `],"tools":[` + tools + `]`) }
	call := func(start, models, sources string) string {
		return object(`"starts":[` + start + `],"models":[` + models + `],"sources":[` + sources + `]`)
	}
	for _, x := range []struct {
		name, action, granted, needed string
		want                          bool
	}{
		{"one library of two", "search_library", search(`{"id":"a","disciplines":["x","y"]},{"id":"b","disciplines":["x"]}`), search(`{"id":"a","disciplines":["y"]}`), true},
		{"another discipline", "search_library", search(`{"id":"a","disciplines":["x"]}`), search(`{"id":"a","disciplines":["y"]}`), false},
		{"another library", "search_library", search(`{"id":"a","disciplines":["x"]}`), search(`{"id":"b","disciplines":["x"]}`), false},
		{"a run", "search_library", search(`{"id":"a","disciplines":["x"]}`), strings.Replace(search(`{"id":"a","disciplines":["x"]}`), "null", `"r"`, 1), false},
		{"the real namesake", "search_library", search(`{"id":"a","disciplines":["x"]}`), strings.Replace(search(`{"id":"a","disciplines":["x"]}`), "true", "false", 1), false},
		{"another action", "propose", search(`{"id":"a","disciplines":["x"]}`), search(`{"id":"a","disciplines":["x"]}`), false},
		{"a listed passage", "read_source", read(source("a", "passages", p1, p2)), read(source("a", "passages", p1)), true},
		{"an unlisted passage", "read_source", read(source("a", "passages", p1)), read(source("a", "passages", p2)), false},
		{"any passage of a whole text", "read_source", read(source("a", "full")), read(source("a", "passages", p2)), true},
		{"more of a source", "read_source", read(source("a", "metadata")), read(source("a", "full")), false},
		{"another source", "read_source", read(source("a", "full")), read(source("b", "metadata")), false},
		{"a listed tool", "propose", propose(`"m"`, `"suggest_model","extract_claims"`), propose(`"m"`, `"suggest_model"`), true},
		{"an unlisted tool", "propose", propose(`"m"`, `"suggest_model"`), propose(`"m"`, `"extract_claims"`), false},
		{"another model", "propose", propose(`"m"`, `"suggest_model"`), propose(`"n"`, `"suggest_model"`), false},
		{"the same call", "model_call", call(ref("start", "start"), `"m"`, source("a", "full")), call(ref("start", "start"), `"m"`, source("a", "metadata")), true},
		{"a call about another model", "model_call", call(ref("start", "start"), `"m"`, ""), call(ref("start", "start"), `"n"`, ""), false},
		{"a call with another source", "model_call", call(ref("start", "start"), "", ""), call(ref("start", "start"), "", source("a", "metadata")), false},
	} {
		if got := covers(x.action, json.RawMessage(x.granted), json.RawMessage(x.needed)); got != x.want {
			t.Errorf("%s: %v", x.name, got)
		}
	}
}
