package impact

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const longestDeclaration = 1 << 18

// Figure is one version of a figure: what the step that draws it reads, the
// script, and the two declarations that lie beside it as they were stored.
type Figure struct {
	Data   map[string]string // path to digest
	Script Script
	Spec   json.RawMessage
	Style  json.RawMessage // empty when there is none
}

// spec is what a figure says. Each field has to be stated, if only as null.
type spec struct {
	Variables json.RawMessage `json:"variables"`
	Units     json.RawMessage `json:"units"`
	Scale     json.RawMessage `json:"scale"`
	Direction json.RawMessage `json:"direction"`
	Groups    json.RawMessage `json:"groups"`
	Range     json.RawMessage `json:"range"`
	Title     json.RawMessage `json:"title"`
	Note      json.RawMessage `json:"note"`
}

type field struct {
	name     string
	old, new json.RawMessage
	meaning  bool // whether it changes the values that are shown
}

func (s *spec) fields(t *spec) []field {
	return []field{
		{"variables", s.Variables, t.Variables, true}, {"units", s.Units, t.Units, true}, {"scale", s.Scale, t.Scale, true},
		{"direction", s.Direction, t.Direction, true}, {"groups", s.Groups, t.Groups, true}, {"range", s.Range, t.Range, true},
		{"title", s.Title, t.Title, false}, {"note", s.Note, t.Note, false},
	}
}

// styles are the only keys that a change of looks may touch.
var styles = []string{"font", "size", "colour", "width", "resolution", "margin", "legend"}

// CompareFigures tells whether only the looks of a figure changed.
func CompareFigures(old, new Figure) Verdict {
	parts := []Verdict{compareData(old.Data, new.Data), compareSpec(old.Spec, new.Spec), compareStyle(old.Style, new.Style)}
	// Any other change of the script stays open: it can leave out a group while
	// the declaration still says otherwise.
	v := CompareScripts(old.Script, new.Script)
	if !v.Cosmetic() {
		v = undecided(append(v.Basis, Basis{Part: "script", Rule: "figure_script", Reason: "绘图脚本有注释和空白以外的改动，图的内容可能不同"})...)
	}
	return join(append(parts, v)...)
}

func unsureOf(part, rule, reason string) Verdict {
	return undecided(Basis{Part: part, Rule: rule, Reason: reason})
}
func cosmetic(part, reason string) Verdict {
	return decided([]Basis{{Part: part, Rule: "same", Reason: reason}}, Cosmetic)
}

func compareData(old, new map[string]string) Verdict {
	if len(old) == 0 || len(new) == 0 {
		return unsureOf("data", "missing", "没有绘图步骤的输入资料，无法确定资料是否相同")
	}
	for _, m := range []map[string]string{old, new} {
		for _, name := range slices.Sorted(maps.Keys(m)) {
			if !isDigest(m[name]) {
				return unsureOf("data", "missing", "输入资料缺少有效的摘要")
			}
		}
	}
	if !maps.Equal(old, new) {
		return unsureOf("data", "data", "绘图步骤的输入资料不同")
	}
	return cosmetic("data", "输入资料的摘要相同")
}

func compareSpec(old, new json.RawMessage) Verdict {
	var a, b spec
	if len(old) == 0 || len(new) == 0 {
		return unsureOf("figure_spec", "missing", "缺少图的内容声明")
	}
	if !declared(old, &a) || !declared(new, &b) {
		return unsureOf("figure_spec", "unreadable", "图的内容声明无法识别")
	}
	out := []Verdict{}
	for _, f := range a.fields(&b) {
		part := "figure_spec." + f.name
		x, errX := canonical(f.old)
		y, errY := canonical(f.new)
		switch {
		case f.old == nil && f.new == nil:
			out = append(out, unsureOf(part, "missing", "两版都没有声明这一项"))
		case errX != nil || errY != nil:
			out = append(out, unsureOf(part, "unreadable", "图的内容声明无法识别"))
		case x == y:
		case f.meaning:
			out = append(out, decided([]Basis{
				{Part: part, Side: Old, Token: clip(x), Rule: "figure_spec", Reason: "图的内容声明不同"},
				{Part: part, Side: New, Token: clip(y), Rule: "figure_spec", Reason: "图的内容声明不同"},
			}, Value))
		default:
			out = append(out, unsureOf(part, "wording", "标题或图注的文字不同"))
		}
	}
	if len(out) == 0 {
		return cosmetic("figure_spec", "图的内容声明逐项相同")
	}
	return join(out...)
}

func compareStyle(old, new json.RawMessage) Verdict {
	a, b := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if len(old) > 0 && !declared(old, &a) || len(new) > 0 && !declared(new, &b) || a == nil || b == nil {
		return unsureOf("figure_style", "unreadable", "版式文件无法识别")
	}
	for _, name := range keys(a, b) {
		if !slices.Contains(styles, name) {
			return unsureOf("figure_style."+clip(name), "figure_style", "这一项不在版式清单里")
		}
		x, errX := canonical(a[name])
		y, errY := canonical(b[name])
		if errX != nil || errY != nil {
			return unsureOf("figure_style."+name, "unreadable", "版式文件无法识别")
		}
		if x != y && (hides(a[name]) || hides(b[name])) {
			return unsureOf("figure_style."+name, "figure_style", "这个取值可能把图的一部分隐藏起来")
		}
	}
	return cosmetic("figure_style", "只有版式清单里的项目不同，或完全相同")
}

func declared(raw json.RawMessage, out any) bool {
	return len(raw) <= longestDeclaration && versionfs.Decode(raw, out) == nil
}

func canonical(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", nil
	}
	b, err := refs.Canonical(raw)
	return string(b), err
}

func clip(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// hides says that a style can make something vanish: nothing, zero, or a word
// for either, at any depth.
func hides(raw json.RawMessage) bool {
	var v any
	if raw == nil {
		return false
	}
	if json.Unmarshal(raw, &v) != nil {
		return true
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case string:
			s := strings.ToLower(strings.TrimSpace(x))
			return slices.Contains([]string{"", "0", "none", "null", "na", "no", "off", "false", "hidden", "transparent", "blank"}, s)
		case float64:
			return x <= 0
		case bool:
			return !x
		case []any:
			return len(x) == 0 || slices.ContainsFunc(x, walk)
		case map[string]any:
			return len(x) == 0 || slices.ContainsFunc(slices.Collect(maps.Values(x)), walk)
		}
		return true
	}
	return walk(v)
}
