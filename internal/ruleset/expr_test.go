package ruleset

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Conditions about a subject that has just one column.
var (
	yes     = field("source", "s")
	no      = field("source", "t")
	unknown = field("nowhere", "x")
	bySense = map[Truth]Expr{Yes: yes, No: no, Unknown: unknown}
)

func ask(t testing.TB, e Expr, x *coding.Item) verdict {
	t.Helper()
	must(t, e.check([]string{"negative"}))
	c, err := e.compile()
	must(t, err)
	return c(subject{x, func() ([]string, bool) { return nil, false }, func(string) Truth { return Unknown }})
}

func TestTruthTables(t *testing.T) {
	t.Parallel()
	x := &coding.Item{Source: "s", Text: "很慢"}
	for of, want := range map[Truth]Truth{Yes: No, No: Yes, Unknown: Unknown} {
		equal(t, ask(t, not(bySense[of]), x).is, want)
		equal(t, ask(t, not(not(bySense[of])), x).is, of)
	}
	for _, c := range []struct{ a, b, all, any Truth }{
		{Yes, Yes, Yes, Yes}, {Yes, No, No, Yes}, {Yes, Unknown, Unknown, Yes},
		{No, Yes, No, Yes}, {No, No, No, No}, {No, Unknown, No, Unknown},
		{Unknown, Yes, Unknown, Yes}, {Unknown, No, No, Unknown}, {Unknown, Unknown, Unknown, Unknown},
	} {
		pair := []Expr{bySense[c.a], bySense[c.b]}
		all, any := ask(t, Expr{All: pair}, x), ask(t, Expr{Any: pair}, x)
		if all.is != c.all || any.is != c.any {
			t.Fatalf("%s and %s: all %s, any %s", c.a, c.b, all.is, any.is)
		}
		// Only what kept the answer open is missing.
		for _, v := range []verdict{all, any} {
			if (v.is == Unknown) != (len(v.missing) == 1) {
				t.Fatalf("%+v: %+v", c, v)
			}
		}
	}
	equal(t, ask(t, Expr{All: []Expr{unknown, unknown, field("other", "x")}}, x).missing, []string{"field:nowhere", "field:other"})
}

// What an item does not have is unknown to every condition, and never false.
func TestUnknown(t *testing.T) {
	t.Parallel()
	at := day("2025-06-01")
	bare := &coding.Item{Missing: "not_collected", CapturedAt: at}
	for want, list := range map[string][]Expr{
		"text":           {words("慢"), {Matches: "慢"}, {Length: &Length{"ge", 0}}},
		"field:app":      {field("app", "1")},
		"template":       {{Template: "t-1"}},
		"label":          {{Label: "negative"}},
		"event_at":       {{Between: &Between{Time: "event_at", From: &at}}},
		"field:event_at": {field("event_at", "2025-06-01T00:00:00Z")},
	} {
		for _, e := range list {
			for _, e := range []Expr{e, not(e)} {
				v := ask(t, e, bare)
				equal(t, []any{v.is, v.missing}, []any{Unknown, []string{want}})
			}
		}
	}
	full := &coding.Item{Text: "", CapturedAt: at}
	for want, list := range map[Truth][]Expr{
		No:  {words("慢"), {Matches: "慢"}, {Length: &Length{"gt", 0}}, {Between: &Between{Time: "captured_at", To: &at}}},
		Yes: {{Length: &Length{"eq", 0}}, {Between: &Between{Time: "captured_at", From: &at}}, {Matches: "^$"}, field("captured_at", "2025-06-01T00:00:00Z")},
	} {
		for _, e := range list {
			equal(t, ask(t, e, full).is, want)
		}
	}
}

func TestLength(t *testing.T) {
	t.Parallel()
	x := &coding.Item{Text: "很慢👍"} // three characters
	for op, want := range map[string]string{"lt": "true false false", "le": "true true false", "eq": "false true false", "ge": "false true true", "gt": "false false true"} {
		got := []string{}
		for _, n := range []int{4, 3, 2} {
			got = append(got, string(ask(t, Expr{Length: &Length{op, n}}, x).is))
		}
		equal(t, strings.Join(got, " "), want)
	}
}

// The evidence of a label is where its condition holds, in characters. What two
// conditions hit together is one place.
func TestEvidence(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		e     Expr
		text  string
		want  string
		count int
	}{
		{words("慢"), "👍很慢，真慢", "2-3慢 5-6慢", 2},
		{words("很慢", "慢，"), "👍很慢，真慢", "1-4很慢，", 1},
		{Expr{Matches: "[0-9]+"}, "第12版和第3版", "1-3 12 6-7 3", 2},
		{Expr{All: []Expr{words("慢"), {Matches: "真"}, not(words("快"))}}, "很慢，真慢", "1-2慢 3-4真 4-5慢", 3},
		{Expr{Any: []Expr{words("快"), words("慢")}}, "很慢", "1-2慢", 1},
		{not(words("快")), "很慢", "0-2很慢", 1},
		{Expr{Matches: `\s`}, "很 慢", "0-3很 慢", 1}, // nobody can quote a blank
		{words("a"), strings.Repeat("a b ", 150), "", 150},
	} {
		v := ask(t, c.e, &coding.Item{Text: c.text})
		equal(t, v.is, Yes)
		list, count := evidence(c.text, v.at)
		got := []string{}
		for _, e := range list {
			if string([]rune(c.text)[e.Span[0]:e.Span[1]]) != e.Quote {
				t.Fatalf("%v is not %q", e.Span, e.Quote)
			}
			got = append(got, strings.ReplaceAll(strings.Trim(strings.Join(strings.Fields(strings.Trim(jsonOf(e.Span), "[]")), ""), " "), ",", "-")+gap(e.Quote)+e.Quote)
		}
		if equal(t, count, c.count); c.want == "" {
			equal(t, len(list), mostSpans)
			continue
		}
		equal(t, strings.Join(got, " "), c.want)
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

// gap keeps a number apart from the place before it.
func gap(quote string) string {
	if quote[0] >= '0' && quote[0] <= '9' {
		return " "
	}
	return ""
}

func TestConditionShapes(t *testing.T) {
	t.Parallel()
	a, b := day("2025-01-01"), day("2025-02-01")
	for field, list := range map[string][]string{
		"expr":              {`{}`, `{"all":[]}`, `{"any":[]}`, `{"not":{}}`, `{"all":[{"contains_any":["a"]}],"any":[{"contains_any":["a"]}]}`, `{"matches":"a","label":"negative"}`, `{"field":"a","in":["b"],"template":"t"}`},
		"expr.field":        {`{"field":"a"}`, `{"field":"a","in":[]}`, `{"in":["a"]}`, `{"field":" ","in":["a"]}`},
		"expr.contains_any": {`{"contains_any":[]}`, `{"contains_any":["a"," "]}`},
		"expr.matches":      {`{"matches":"("}`, `{"matches":"(?=a)"}`, `{"matches":"(a)\\1"}`},
		"expr.length":       {`{"length":{"op":"ne","value":1}}`, `{"length":{"op":"gt","value":-1}}`},
		"expr.between":      {`{"between":{"time":"event_at","from":null,"to":null}}`, `{"between":{"time":"arrived_at","from":"2025-01-01T00:00:00Z","to":null}}`, `{"between":{"time":"event_at","from":"2025-01-01T00:00:00Z","to":"2025-01-01T00:00:00Z"}}`},
	} {
		for _, text := range list {
			var e Expr
			must(t, fs.Decode([]byte(text), &e))
			names(t, e.check([]string{"negative"}), field)
			_ = Expr{Between: &Between{"event_at", &a, &b}}
		}
	}
	var e Expr
	if fs.Decode([]byte(`{"now":true}`), &e) == nil {
		t.Fatal("an unknown condition")
	}
	refusedFor(t, (&Expr{Label: "fast"}).check([]string{"negative"}), "unknown_label:fast")

	deep := yes
	for range deepest - 1 {
		deep = not(deep)
	}
	must(t, deep.check(nil))
	deep = not(deep)
	wide, many := Expr{}, make([]string, mostWords+1)
	for range mostParts - 1 {
		wide.Any = append(wide.Any, yes)
	}
	must(t, wide.check(nil))
	wide.Any = append(wide.Any, yes)
	for i := range many {
		many[i] = "x"
	}
	must(t, (&Expr{Field: "a", In: many[1:]}).check(nil))
	must(t, (&Expr{Matches: strings.Repeat("慢", longest)}).check(nil))
	for _, e := range []Expr{deep, wide, {Field: "a", In: many}, {ContainsAny: many}, {Matches: strings.Repeat("慢", longest+1)}} {
		refusedFor(t, e.check(nil), "condition_too_large")
	}
	is(t, refs.ErrInvalid, refs.ErrInvalid)
}
