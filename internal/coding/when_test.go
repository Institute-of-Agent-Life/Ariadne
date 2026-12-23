package coding

import (
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Some captures of a record have no time and take that of another one. Whether
// one of them is new does not follow from what is known of the others.
func TestTimesOfOthers(t *testing.T) {
	t.Parallel()
	at := day("2025-05-01")
	capture := func(id string) refs.Ref { return refs.Ref{Kind: "capture", ID: id} }
	frame := func(id string, captures ...string) *Frame {
		f := &Frame{Dataset: refs.Ref{ID: id}, of: map[string][]*Item{}}
		for _, id := range captures {
			x := &Item{Record: "x", Version: 1, Capture: capture(id)}
			if id == "timed" {
				x.EventAt = &at
			}
			f.of["x"] = append(f.of["x"], x)
		}
		return f
	}
	now := []*Frame{frame("then", "a", "b", "timed"), frame("later", "a", "c", "timed")}
	e, all := edition{"x", 1}, refs.Ref{}
	shown := look(now, e)
	rule := func(capture refs.Ref) origin {
		o := origin{edition: e, capture: capture, shown: shown}
		o.frames, o.when = o.shown.of(capture)
		return o
	}
	example := func(name string, at *time.Time) origin {
		return origin{edition: e, capture: capture(name), when: []moment{momentOf(at)}}
	}
	d := &drawn{Draw: Draw{Datasets: []string{"then"}}}
	for name, c := range map[string]struct {
		before, fresh []origin
		new           bool
	}{
		"nothing before":         {nil, []origin{rule(capture("a"))}, true},
		"the same capture":       {[]origin{rule(capture("a"))}, []origin{rule(capture("a"))}, false},
		"another capture":        {[]origin{rule(capture("a"))}, []origin{rule(capture("b"))}, true},
		"all, after one":         {[]origin{rule(capture("a"))}, []origin{rule(all)}, true},
		"all, after two":         {[]origin{rule(capture("a")), rule(capture("timed"))}, []origin{rule(all)}, true},
		"one, after all":         {[]origin{rule(all)}, []origin{rule(capture("b"))}, false},
		"all, after all":         {[]origin{rule(all)}, []origin{rule(all)}, false},
		"a later one, after all": {[]origin{rule(all)}, []origin{rule(capture("c"))}, true},
		"both, after all":        {[]origin{rule(all)}, []origin{rule(all), rule(capture("c"))}, true},
		"both the other way":     {[]origin{rule(all)}, []origin{rule(capture("c")), rule(all)}, true},
		"the example again":      {[]origin{example("timed", &at)}, []origin{example("timed", &at)}, false},
		"an example, after all":  {[]origin{rule(all)}, []origin{example("timed", &at)}, false},
		"all, after an example":  {[]origin{example("timed", &at)}, []origin{rule(all)}, true},
	} {
		for range 20 { // captures come in any order
			got := (&used{frames: now, origins: c.before}).anew(c.fresh, d)
			if got.unknown || (len(got.list) == 1) != c.new {
				t.Fatal(name, got)
			}
		}
	}

	// What nobody shows has no time.
	none := origin{edition: edition{"y", 1}, shown: look(now, edition{"y", 1})}
	none.frames, none.when = none.shown.of(all)
	got := (&used{frames: now}).anew([]origin{none}, d)
	equal(t, []any{len(got.list), got.unknown}, []any{0, true})

	// An example that says no time was used without one, and the time is new.
	got = (&used{frames: now, origins: []origin{example("a", nil)}}).anew([]origin{example("a", nil)}, d)
	equal(t, []any{len(got.list), got.unknown}, []any{0, false})
	got = (&used{frames: now}).anew([]origin{example("a", nil)}, d)
	equal(t, []any{len(got.list), got.unknown}, []any{0, true})
	got = (&used{frames: now, origins: []origin{example("a", nil)}}).anew([]origin{rule(capture("a"))}, d)
	equal(t, []any{len(got.list), got.unknown}, []any{1, false})
}
