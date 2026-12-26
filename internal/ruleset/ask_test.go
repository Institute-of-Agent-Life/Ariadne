package ruleset

import (
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
)

// Another package gets the answer that a step of a ruleset would get.
func TestAsk(t *testing.T) {
	l := fresh(t)
	dataset := l.data("id,text,app\na,闪退了,1.0\nb,还行,\n")
	knows := func(is Truth) func(string) Truth { return func(string) Truth { return is } }
	found := func() ([]string, bool) { return []string{"t1"}, true }
	for name, x := range map[string]struct {
		e         Expr
		item      string
		templates func() ([]string, bool)
		label     func(string) Truth
		is        Truth
		lacks     []string
	}{
		"field":            {field("app", "1.0"), "a", nil, nil, Yes, nil},
		"no field":         {field("app", "1.0"), "b", nil, nil, Unknown, []string{"field:app"}},
		"turned around":    {not(field("app", "1.0")), "b", nil, nil, Unknown, []string{"field:app"}},
		"decided anyway":   {Expr{Any: []Expr{field("app", "1.0"), words("还行")}}, "b", nil, nil, Yes, nil},
		"label":            {Expr{Label: "slow"}, "a", nil, knows(No), No, nil},
		"nobody labelled":  {Expr{Label: "slow"}, "a", nil, nil, Unknown, []string{"label"}},
		"template":         {Expr{Template: "t1"}, "a", found, nil, Yes, nil},
		"nobody looked":    {Expr{Template: "t1"}, "a", nil, nil, Unknown, []string{"template"}},
		"both are missing": {Expr{All: []Expr{{Label: "slow"}, field("app", "1.0")}}, "b", nil, nil, Unknown, []string{"field:app", "label"}},
	} {
		t.Run(name, func(t *testing.T) {
			must(t, x.e.Check(nil))
			is, lacks, err := x.e.Ask(l.item(dataset, x.item), x.templates, x.label)
			must(t, err)
			equal(t, []any{is, lacks}, []any{x.is, x.lacks})
		})
	}
}

func TestAskChecks(t *testing.T) {
	e := Expr{Any: []Expr{words("慢"), {Label: "slow"}}}
	must(t, e.Check([]string{"slow"}))
	refusedFor(t, e.Check([]string{"crash"}), "unknown_label:slow")
	bad := Expr{Matches: "("}
	names(t, bad.Check(nil), "expr.matches")
	names(t, (&Expr{}).Check(nil), "expr")
	if _, _, err := (&Expr{}).Ask(&coding.Item{}, nil, nil); err == nil {
		t.Fatal("asked nothing")
	}
}
