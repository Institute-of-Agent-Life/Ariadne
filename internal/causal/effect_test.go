package causal

import (
	"strings"
	"testing"
)

// The conditional effect needs each product with the source that the equation
// has, once, even if two joints ask for the same one.
func TestEffectHasEveryProduct(t *testing.T) {
	m := Model{Nodes: []Node{{ID: "x"}, {ID: "m"}, {ID: "y"}, {ID: "a"}, {ID: "b"}, {ID: "c"}},
		Edges: []Edge{{ID: "xm", From: "x", To: "m"}, {ID: "my", From: "m", To: "y"}}}
	for _, id := range []string{"a", "b", "c"} {
		m.Moderations = append(m.Moderations, Moderation{ID: "w" + id, Moderator: id, Target: new("xm"), Status: Active})
	}
	m.Joints = []Joint{{ID: "three", Moderations: []string{"wa", "wb", "wc"}, Status: Active}, {ID: "two", Moderations: []string{"wb", "wa"}, Status: Active}}
	b := book{}
	for _, n := range m.Nodes {
		b[n.ID] = entry{Node: n}
	}
	all := paths(m, b)
	if len(all) != 1 {
		t.Fatalf("%+v", all)
	}
	step, _, _ := strings.Cut(all[0].Product, " × ")
	got := strings.Split(strings.Trim(step, "()"), " + ")
	n := 0
	for _, term := range find(equations(m, b), "m").names() {
		var by []string
		for _, f := range strings.Split(term, ":") {
			if f != "x" {
				by = append(by, f)
			}
		}
		if len(by) == strings.Count(term, ":")+1 {
			continue // It does not change with x.
		}
		want := strings.Join(append([]string{"β[" + term + "→m]"}, by...), "·")
		count := 0
		for _, x := range got {
			if x == want {
				count++
			}
		}
		if n++; count != 1 {
			t.Fatalf("%s is there %d times: %s", want, count, step)
		}
	}
	if n != 8 || len(got) != n {
		t.Fatal(n, got)
	}
}

func TestChangeWithoutValues(t *testing.T) {
	r := &Run{Keys: []string{"u1", "u2"}}
	got, err := r.change(nil, &Equation{Outcome: Factor{Node: "y", Name: "y"}})
	must(t, err)
	if got.State != Unknown || got.Reason != "sample_unknown" || got.Before != nil {
		t.Fatalf("%+v", got)
	}
}
