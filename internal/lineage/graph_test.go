package lineage

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDeclaration(t *testing.T) {
	e := standard()
	inv := map[string]bool{"outputs/out/sample.csv": true, "outputs/out/product_month.csv": true, "outputs/out/membership.csv": true, "evidence/files/data/comments.csv": true, "evidence/files/data/units.csv": true}
	parse := func(d string) error {
		_, err := ParseDeclaration([]byte(d), true, "x", "outputs/out/sample.csv", "unit", inv)
		return err
	}
	check(t, parse(e.decl))
	for _, tc := range []struct{ old, new, path string }{
		{`"study":`, `"extra":1,"study":`, "extra"},
		{`"synthetic":true,`, ``, "synthetic"},
		{`"id":"t01"`, `"id":"UPPER"`, "study.id"},
		{`"id":"base"`, `"id":"aa","id":"base"`, "branch.id"},
		{`"parent":null`, `"parent":3`, "branch.parent"},
		{`"label":"同月同文只计一次"`, `"label":" "`, "rules.text.label"},
		{`"order":"seq",`, "", "levels.record.columns.order"},
		{`"source":"source_batch"`, `"x":"source_batch"`, "levels.record.columns.x"},
		{`"id":"a"`, `"id":"x"`, "theory.nodes[2].id"},
		{`"kind":"effect"`, `"kind":"moderation"`, "theory.edges[0].to"},
		{`"level":"unit"`, `"level":"other"`, "flow.nodes[2].level"},
		{`"file":"evidence/files/data/units.csv"`, `"file":"outputs/unknown"`, "flow.nodes[3].file"},
		{`"kind":"input"`, `"kind":"transform"`, "flow.nodes[3].detail"},
		{`"(Intercept)","x"`, `"y"`, "flow.nodes[5].terms"},
		{`"to":"f-clean"`, `"to":"absent"`, "flow.edges[0].to"},
		{`"flow":"f-agg"`, `"flow":"no"`, "binds[0].flow"},
		{`"relation":"cleaned_by"`, `"relation":"guess"`, "binds[3].relation"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if err := parse(strings.Replace(e.decl, tc.old, tc.new, 1)); err == nil || !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("%s: %v", tc.path, err)
			}
		})
	}
	check(t, parse(strings.Replace(e.decl, `,"source":"source_batch"`, "", 1)))
}

func TestTree(t *testing.T) {
	e := standard()
	a := open(t, e)
	e.decl = strings.Replace(e.decl, "固定 48", "固定 49", 1)
	e.decl = strings.Replace(e.decl, "AI", "Other", 1)
	b := open(t, e)
	e.mode = "real"
	e.decl = strings.Replace(e.decl, "true", "false", 1)
	real := open(t, e)
	e = standard()
	e.decl = ""
	orphan := Open(e.run(t))
	tree := BuildTree([]*Run{a, real, b, orphan})
	if len(tree.Studies) != 2 || len(tree.Unassigned) != 1 || tree.Unassigned[0].RunID != orphan.ID {
		t.Fatal(tree)
	}
	for _, s := range tree.Studies {
		list := s.Branches[0].Runs
		if s.Synthetic {
			if len(list) != 2 || len(s.Conflicts) != 1 || len(s.Branches[0].Conflicts) != 1 || list[0].RunID < list[1].RunID || !slices.Equal(list[0].ComparableRuns, []string{list[1].RunID}) {
				t.Fatal(s)
			}
		} else if len(list) != 1 || len(list[0].ComparableRuns) != 0 {
			t.Fatal(s)
		}
	}
}
func contextFor(r *Run, k, id string) Context {
	return Context{Study: "t01", Branch: "base", Run: r.ID, Map: "tree", Object: Object{k, id}, Sample: []string{"A"}, Time: &TimeRange{"2025-01", "2025-02"}}
}
func TestLocate(t *testing.T) {
	e := standard()
	e.term = "x:nc"
	e.decl = strings.Replace(e.decl, `"term":"x"`, `"term":"x:nc"`, 1)
	e.decl = strings.Replace(e.decl, `{"id":"x","label"`, `{"id":"n","label":"比例","kind":"moderator"},{"id":"x","label"`, 1)
	e.decl = strings.Replace(e.decl, `"term":"a"}`, `"term":"a"},{"id":"m-n-exy","from":"n","to":"e-x-y","kind":"moderation","term":"x:nc"}`, 1)
	e.decl = strings.Replace(e.decl, `"x","a"]`, `"x","a","x:nc"]`, 1)
	e.decl = strings.Replace(e.decl, `"binds":[`, `"binds":[{"theory":"m-n-exy","flow":"f-cov","relation":"measured_by"},{"theory":"m-n-exy","flow":"f-est","relation":"estimated_by"},`, 1)
	r := open(t, e)
	for _, tc := range []struct {
		kind, id, to, want string
		anchor             bool
	}{
		{"coefficient", "x:nc", "theory", "m-n-exy", true}, {"coefficient", "x:nc", "flow", "f-est", true},
		{"flow_node", "f-est", "theory", "m-n-exy", true}, {"flow_node", "f-est", "theory", "m-n-exy,e-x-y,e-a-y", false},
		{"theory_edge", "m-n-exy", "flow", "f-cov,f-est", true}, {"theory_node", "x", "flow", "f-agg,f-clean", false},
		{"flow_node", "f-raw", "theory", "", false}, {"record", "r1", "theory", "x", false}, {"unit", "A", "flow", "f-agg", false},
		{"unit", "A", "theory", "x", false}, {"run", r.ID, "theory", "m-n-exy", false}, {"theory_edge", "e-x-y", "tree", r.ID, false},
		{"flow_node", "f-est", "tree", "x:nc", true}, {"flow_node", "f-est", "tree", r.ID, false},
	} {
		ctx := contextFor(r, tc.kind, tc.id)
		if tc.anchor {
			ctx.Anchor = &Anchor{"x:nc"}
		}
		loc, err := r.Locate(ctx, tc.to, nil)
		check(t, err)
		if !reflect.DeepEqual(loc.Back, ctx) || strings.Join(loc.Highlight, ",") != tc.want || loc.Context.Map != tc.to {
			t.Fatal(tc, loc)
		}
		if len(loc.Highlight) == 1 && loc.Context.Object.ID != tc.want || len(loc.Highlight) != 1 && loc.Context.Object != ctx.Object {
			t.Fatal(tc, loc)
		}
		if len(loc.Highlight) > 1 && (len(loc.Candidates) != len(loc.Highlight) || loc.Candidates[0].Relation == "") {
			t.Fatal(tc, loc)
		}
		if tc.want == "" && (len(loc.Missing) == 0 || len(loc.Missing[0].Actions) == 0) {
			t.Fatal(loc)
		}
		restored := loc.Context
		restored.Map = ctx.Map
		restored.Object = ctx.Object
		if !reflect.DeepEqual(restored, ctx) {
			t.Fatal(loc)
		}
	}
	if _, err := r.Locate(contextFor(r, "record", "none"), "tree", nil); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
func TestReturn(t *testing.T) {
	for _, bad := range []string{"c", "r1"} {
		e := standard()
		if bad == "r1" {
			e.units = strings.Replace(e.units, "50,1,2", "51,1,2", 1)
		}
		r := open(t, e)
		s := contextFor(r, "selection", "s1")
		for _, items := range [][]string{{"b", bad}, {bad, "b"}} {
			loc, err := r.Locate(s, "tree", items)
			check(t, err)
			if loc.Context.Object.Kind != "run" || len(loc.Missing) != 1 || !strings.Contains(loc.Missing[0].Detail, bad) {
				t.Fatal(loc)
			}
		}
		loc, err := r.Locate(contextFor(r, "record", bad), "tree", nil)
		check(t, err)
		if loc.Context.Object.Kind == "coefficient" || len(loc.Missing) == 0 {
			t.Fatal(loc)
		}
		if bad == "c" {
			loc, err = r.Locate(s, "tree", []string{"r2", "b"})
			check(t, err)
			if loc.Context.Object.Kind != "coefficient" {
				t.Fatal(loc)
			}
		}
	}
}
func TestLocateTable(t *testing.T) {
	r := open(t, standard())
	cases := []struct {
		from               Object
		theory, flow, tree Object
	}{
		{Object{"run", r.ID}, Object{"theory_edge", "e-x-y"}, Object{"flow_node", "f-est"}, Object{"run", r.ID}},
		{Object{"coefficient", "x"}, Object{"theory_edge", "e-x-y"}, Object{"flow_node", "f-est"}, Object{"coefficient", "x"}},
		{Object{"theory_edge", "e-x-y"}, Object{"theory_edge", "e-x-y"}, Object{"flow_node", "f-est"}, Object{"coefficient", "x"}},
		{Object{"theory_node", "a"}, Object{"theory_node", "a"}, Object{"flow_node", "f-cov"}, Object{"run", r.ID}},
		{Object{"flow_node", "f-clean"}, Object{"theory_node", "x"}, Object{"flow_node", "f-clean"}, Object{"run", r.ID}},
		{Object{"unit", "A"}, Object{"theory_node", "x"}, Object{"flow_node", "f-agg"}, Object{"coefficient", "x"}},
		{Object{"record", "r2"}, Object{"theory_node", "x"}, Object{"flow_node", "f-raw"}, Object{"coefficient", "x"}},
		{Object{"selection", "s"}, Object{"theory_node", "x"}, Object{"flow_node", "f-raw"}, Object{"coefficient", "x"}},
	}
	for _, tc := range cases {
		ctx := contextFor(r, tc.from.Kind, tc.from.ID)
		for to, want := range map[string]Object{"theory": tc.theory, "flow": tc.flow, "tree": tc.tree} {
			l, err := r.Locate(ctx, to, []string{"r2", "b"})
			check(t, err)
			if l.Context.Object != want || !slices.Equal(l.Highlight, []string{want.ID}) || len(l.Missing)+len(l.Candidates) != 0 {
				t.Fatal(tc.from, to, l)
			}
		}
	}
	for _, obj := range []Object{{"record", "c"}, {"unit", "C"}} {
		loc, err := r.Locate(contextFor(r, obj.Kind, obj.ID), "tree", nil)
		check(t, err)
		if loc.Context.Object != (Object{"unit", "C"}) || len(loc.Missing) != 1 {
			t.Fatal(loc)
		}
	}
	ctx := contextFor(r, "record", "r1")
	ctx.Run = "other"
	if _, err := r.Locate(ctx, "tree", nil); !errors.Is(err, ErrBadRequest) {
		t.Fatal(err)
	}
}
func TestTreeComparability(t *testing.T) {
	e := standard()
	a := open(t, e)
	e.decl = strings.Replace(e.decl, `"id":"base"`, `"id":"second"`, 1)
	b := open(t, e)
	e.mode = "original"
	bad := Open(e.run(t))
	e = standard()
	e.term = "a"
	e.decl = strings.Replace(e.decl, `"term":"x"`, `"term":"a"`, 1)
	other := open(t, e)
	tree := BuildTree([]*Run{a, b, bad, other})
	if len(tree.Unassigned) != 0 || len(tree.Studies) != 1 || len(tree.Studies[0].Branches) != 2 {
		t.Fatal(tree)
	}
	for _, branch := range tree.Studies[0].Branches {
		for _, entry := range branch.Runs {
			var want []string
			switch entry.RunID {
			case a.ID:
				want = []string{b.ID}
			case b.ID:
				want = []string{a.ID}
			case bad.ID:
				if entry.Coefficient != nil || entry.Eligibility.OK() {
					t.Fatal(entry)
				}
			}
			if !slices.Equal(entry.ComparableRuns, want) {
				t.Fatal(entry)
			}
		}
	}
}
