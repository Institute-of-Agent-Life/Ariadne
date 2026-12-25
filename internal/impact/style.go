package impact

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// effect is what a value of a style may do to a figure.
type effect int

const (
	solid   effect = iota
	faint          // it can make a part of the figure vanish
	strange        // it is not known what it does
)

// looks are the only keys that a change of looks may touch, with the values that
// each of them can have. A figure that is drawn too small, too thin or too pale hides
// what it shows, so every number has a range.
var looks = map[string]func(any) effect{
	"font":       font,
	"size":       oneOr(within(4, 200), 2, within(2, 200)),
	"colour":     colours,
	"width":      within(0.25, 100),
	"resolution": within(72, 2400),
	"margin":     oneOr(within(0.001, 100), 4, within(0.001, 100)),
	"legend":     legend,
}

func look(name string, raw json.RawMessage) effect {
	f := looks[name]
	var v any
	if f == nil || json.Unmarshal(raw, &v) != nil {
		return strange
	}
	if off(v) {
		return faint
	}
	return f(v)
}

// off is any way to say that there is nothing.
func off(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case float64:
		return x == 0
	case string:
		return blank(x) || slices.Contains([]string{"0", "none", "null", "na", "no", "off", "false", "hidden", "transparent", "blank"}, strings.ToLower(strings.TrimSpace(x)))
	}
	return false
}

func within(least, most float64) func(any) effect {
	return func(v any) effect {
		x, ok := v.(float64)
		if !ok {
			return strange
		}
		if x < least || x > most {
			return faint
		}
		return solid
	}
}

// oneOr takes one value, or a list with at most some of another kind.
func oneOr(one func(any) effect, most int, each func(any) effect) func(any) effect {
	return func(v any) effect {
		list, ok := v.([]any)
		if !ok {
			return one(v)
		}
		if len(list) == 0 || len(list) > most {
			return strange
		}
		return worst(list, each)
	}
}

func worst(list []any, f func(any) effect) (out effect) {
	for _, v := range list {
		out = max(out, f(v))
	}
	return out
}

// Fonts of signs show other characters than those that are written.
var signs = regexp.MustCompile(`(?i)symbol|dings|emoji|barcode|blank`)

func font(v any) effect {
	s, ok := v.(string)
	if !ok || signs.MatchString(s) {
		return strange
	}
	return solid
}

var places = []string{"best", "top", "bottom", "left", "right", "center", "upper left", "upper center", "upper right",
	"center left", "center right", "lower left", "lower center", "lower right"}

// legend takes only a place, since anything else could change what the legend says.
func legend(v any) effect {
	if m, ok := v.(map[string]any); ok && len(m) == 1 && m["position"] != nil {
		if v = m["position"]; off(v) {
			return faint
		}
	}
	if s, ok := v.(string); !ok || !slices.Contains(places, s) {
		return strange
	}
	return solid
}

// colours takes one colour, a list, or one for each group. Two groups in one colour
// cannot be told apart, and what a colour that is not solid looks like depends on what
// is below it.
func colours(v any) effect {
	list := []any{v}
	switch x := v.(type) {
	case []any:
		list = x
	case map[string]any:
		list = slices.Collect(maps.Values(x))
	}
	if len(list) == 0 {
		return strange
	}
	seen := map[[3]uint8]bool{}
	return worst(list, func(v any) effect {
		s, ok := v.(string)
		if !ok {
			return strange
		}
		if off(s) {
			return faint
		}
		c, alpha, ok := colour(s)
		if !ok {
			return strange
		}
		if pale := min(c[0], c[1], c[2]) >= 0xe0; pale || alpha < 0xff || seen[c] {
			return faint
		}
		seen[c] = true
		return solid
	})
}

// fits says that a style with a colour for each group names exactly the groups that
// the figure declares, and that a list is long enough for them.
func fits(style, groups json.RawMessage) bool {
	var v any
	var names []string
	known := json.Unmarshal(groups, &names) == nil && len(names) > 0 && !slices.ContainsFunc(names, blank)
	_ = json.Unmarshal(style, &v)
	slices.Sort(names)
	switch x := v.(type) {
	case []any:
		return known && len(slices.Compact(slices.Clone(names))) == len(names) && len(x) >= len(names)
	case map[string]any:
		return known && slices.Equal(slices.Sorted(maps.Keys(x)), names)
	}
	return true // one for all
}

// named are the names that stand for the same colour in R and in matplotlib. With
// another one, such as green, two groups may look the same.
var named = map[string]uint32{
	"black": 0x000000, "red": 0xff0000, "blue": 0x0000ff, "yellow": 0xffff00, "orange": 0xffa500, "brown": 0xa52a2a,
	"pink": 0xffc0cb, "cyan": 0x00ffff, "magenta": 0xff00ff, "navy": 0x000080, "gold": 0xffd700,
	"darkred": 0x8b0000, "darkgreen": 0x006400, "darkblue": 0x00008b, "darkorange": 0xff8c00, "steelblue": 0x4682b4, "firebrick": 0xb22222,
}

// colour reads a name, or three, four, six or eight digits. With four or eight the
// last ones say how solid it is.
func colour(s string) (rgb [3]uint8, alpha uint8, ok bool) {
	s = strings.ToLower(s)
	if n, known := named[s]; known {
		return [3]uint8{uint8(n >> 16), uint8(n >> 8), uint8(n)}, 0xff, true
	}
	s, ok = strings.CutPrefix(s, "#")
	if len(s) == 3 || len(s) == 4 {
		long := ""
		for i := range len(s) {
			long += s[i:i+1] + s[i:i+1]
		}
		s = long
	}
	if len(s) == 6 {
		s += "ff"
	}
	n, err := strconv.ParseUint(s, 16, 32)
	return [3]uint8{uint8(n >> 24), uint8(n >> 16), uint8(n >> 8)}, uint8(n), ok && len(s) == 8 && err == nil
}
