package bounds

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestT03(t *testing.T) {
	raw, err := os.ReadFile("../../examples/p03-bounds/t03.json")
	if err != nil {
		t.Fatal(err)
	}
	var s Spec
	if err = json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	for i := range s.Cases {
		s.Cases[i].Expected = nil
	}
	r, err := Calculate(s)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][6]int{"independent": {256, 219, 28, 9, -20, 60}, "fixed-a": {128, 120, 7, 1, -10, 60}, "fixed-b": {64, 42, 15, 7, -20, 40}, "paired": {16, 16, 0, 0, 20, 20}, "exclusive": {192, 156, 27, 9, -20, 50}}
	if len(r.Cases) != len(want) || r.Notice != "賦值數不是各情況的機率；共享賬號本身不是同標的依據" {
		t.Fatal(r)
	}
	for i, c := range r.Cases {
		t.Run(c.ID, func(t *testing.T) {
			w := want[c.ID]
			if c.Legal != w[0] || c.AMore != w[1] || c.Tie != w[2] || c.BMore != w[3] || *c.MinPP != float64(w[4]) || *c.MaxPP != float64(w[5]) {
				t.Fatal(c)
			}
			for j, m := range []map[string]int{c.MinAssignment, c.MaxAssignment} {
				if len(m) != 8 {
					t.Fatal(m)
				}
				for _, x := range s.Cases[i].Constraints {
					if x.Kind == "fixed" && m[x.Item] != *x.Value || x.Kind == "equal" && m[x.Item] != m[x.Other] || x.Kind == "exclusive" && m[x.Item]+m[x.Other] > 1 {
						t.Fatal(m)
					}
				}
				diff := 20
				for _, k := range s.Groups[0].Unknown {
					diff += 10 * m[k]
				}
				for _, k := range s.Groups[1].Unknown {
					diff -= 10 * m[k]
				}
				if diff != w[4+j] {
					t.Fatal(diff, m)
				}
			}
		})
	}
}
func TestLimitAndConstraints(t *testing.T) {
	s := Spec{Schema: "ariadne.bounds/v1", Groups: []Group{{ID: "a", Denominator: 25}, {ID: "b", Denominator: 3, Positive: 1}}, Cases: []Case{{ID: "one"}}}
	for i := 0; i < 21; i++ {
		s.Groups[0].Unknown = append(s.Groups[0].Unknown, fmt.Sprint(i))
	}
	if _, err := Calculate(s); err == nil || !strings.Contains(err.Error(), "20") {
		t.Fatal(err)
	}
	s.Groups[0].Unknown = s.Groups[0].Unknown[:20]
	if r, e := Calculate(s); e != nil || r.Cases[0].Legal != 1<<20 {
		t.Fatal(r, e)
	}
	s.Groups[0].Unknown = []string{"x"}
	s.Groups[0].Denominator = 3
	if r, e := Calculate(s); e != nil || r.Cases[0].Tie != 1 || r.Cases[0].BMore != 1 {
		t.Fatal(r, e)
	}
	for _, c := range []Constraint{{Kind: "fixed", Item: "x"}, {Kind: "equal", Item: "x", Other: "missing"}, {Kind: "other", Item: "x"}} {
		s.Cases[0].Constraints = []Constraint{c}
		if _, e := Calculate(s); e == nil {
			t.Fatal(c)
		}
	}
	zero, one := 0, 1
	s.Cases[0].Constraints = []Constraint{{Kind: "fixed", Item: "x", Value: &zero}, {Kind: "fixed", Item: "x", Value: &one}}
	r, e := Calculate(s)
	if e != nil || r.Cases[0].Legal != 0 || r.Cases[0].MinPP != nil || r.Cases[0].MaxAssignment != nil {
		t.Fatal(r, e)
	}
}
