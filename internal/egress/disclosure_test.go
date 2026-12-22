package egress

import (
	"fmt"
	"maps"
	"math/bits"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"
)

func span(start, size int) vector {
	m := vector{}
	for i := start; i < start+size; i++ {
		m[fmt.Sprintf("c%05d", i)] = "1"
	}
	return m
}
func union(vs ...vector) vector {
	x := vector{}
	for _, v := range vs {
		maps.Copy(x, v)
	}
	return x
}
func group(unit string, pos, neg vector) aggregate {
	return aggregate{Table: "table", Unit: unit, Positive: pos, Negative: neg}
}
func TestIndependentCounts(t *testing.T) {
	old := group("a", span(1, 2), span(3, 3))
	next := group("a", union(span(1, 2), span(6, 1)), union(span(3, 3), span(7, 4)))
	if n := delta(old.Positive, next.Positive, nil); n != 1 {
		t.Errorf("one identifiable positive out of five additions: %d", n)
	}
	if n := delta(old.Positive, next.Positive, map[string]bool{"c00006": true}); n != 0 {
		t.Error(n)
	}
}
func TestDisclosureOrders(t *testing.T) {
	a, b := group("a", span(1, 5), nil), group("b", span(6, 5), nil)
	one := group("one", span(1, 1), span(2, 11))
	renamed := group("two", union(span(1, 1), span(13, 1)), span(2, 11))
	cross := renamed
	cross.Table = "new"
	if decision(nil, one, nil) != "" {
		t.Fatal("1/12 blocked")
	}
	count := func(n int) aggregate { return aggregate{Count: true, Unit: "added", Positive: span(1, n)} }
	cases := map[string][]aggregate{
		"same": {one, renamed}, "cross": {one, cross},
		"same-batch":        {a, b, group("total", span(1, 10), span(11, 1))},
		"positive":          {a, b, group("total", span(1, 11), nil)},
		"cells":             {group("a", span(1, 5), span(6, 5)), group("b", span(11, 5), span(16, 5)), group("total", union(span(1, 5), span(11, 5), span(22, 1)), span(23, 5))},
		"total-minus-units": {a, b, group("c", span(11, 5), nil), group("total", span(1, 16), nil)},
		"label":             {one, group("other", span(1, 2), span(3, 10))},
		"added":             {count(5), count(6)},
	}
	for name, items := range cases {
		t.Run(name, func(t *testing.T) {
			var permute func(int)
			permute = func(i int) {
				if i < len(items) {
					for j := i; j < len(items); j++ {
						items[i], items[j] = items[j], items[i]
						permute(i + 1)
						items[i], items[j] = items[j], items[i]
					}
					return
				}
				allow := map[string]bool{}
				for _, x := range items {
					for k := range x.members() {
						allow[k] = true
					}
				}
				suppressed := false
				for j, x := range items {
					if v := decision(items[:j], x, nil); v != "" {
						suppressed = true
						if x.Count && v != countReason || !x.Count && v != "抑制：會辨識 1 條記錄" {
							t.Fatalf("wrong message %q", v)
						}
					}
					if decision(nil, x, nil) != "" || decision(items[:j], x, allow) != "" {
						t.Fatal("other recipient or granted record suppressed")
					}
				}
				if !suppressed {
					t.Fatal("released all numbers", items)
				}
			}
			permute(0)
		})
	}
	if decision([]aggregate{count(5)}, count(10), nil) != "" || decision(nil, count(4), nil) != countReason || decision(nil, count(0), nil) != "" {
		t.Fatal("threshold")
	}
	prior := []aggregate{count(5), count(6)}
	if decision(prior[:1], prior[1], map[string]bool{"c00006": true}) != "" || decision(prior, bigger(21), nil) != "" || decision(prior, count(7), nil) == "" {
		t.Fatal("expired grant")
	}
	if decision(nil, group("small", span(1, 1), nil), nil) == "" {
		t.Fatal("small member set passed")
	}
}
func bigger(start int) aggregate { return group("unit", span(start, 5), nil) }

// Independent oracle. Determine the rank of the original integer matrix
// after deleting each possible set of coordinates, without merging columns
// or constructing a parity matrix. Fraction-free row operations suffice for
// the small coefficients used here.
func brute(rows []vector, n int) map[string]vector {
	rank := func(exclude int) int {
		var m [6][12]int64
		for i, v := range rows {
			for k, x := range v {
				j, _ := strconv.Atoi(k)
				w, _ := strconv.Atoi(x)
				m[i][j] = int64(w)
			}
		}
		r := 0
		for j := 0; j < n; j++ {
			if exclude>>j&1 != 0 {
				continue
			}
			i := r
			for i < len(rows) && m[i][j] == 0 {
				i++
			}
			if i == len(rows) {
				continue
			}
			m[i], m[r] = m[r], m[i]
			for z := r + 1; z < len(rows); z++ {
				if m[z][j] == 0 {
					continue
				}
				for k := j + 1; k < n; k++ {
					m[z][k] = m[r][j]*m[z][k] - m[z][j]*m[r][k]
				}
			}
			r++
		}
		return r
	}
	full := rank(0)
	out := map[string]vector{}
	dep := map[int]bool{}
	for s := 1; s < 1<<n; s++ {
		if bits.OnesCount(uint(s)) > 4 {
			continue
		}
		if rank(s) == full {
			continue
		}
		dep[s] = true
		minimal := true
		v := vector{}
		for j := 0; j < n; j++ {
			if s>>j&1 != 0 {
				if dep[s^(1<<j)] {
					minimal = false
					break
				}
				v[strconv.Itoa(j)] = "1"
			}
		}
		if minimal {
			out[keys(v)] = v
		}
	}
	return out
}
func TestExactSupports(t *testing.T) {
	rng := rand.New(rand.NewSource(8612))
	for trial := range 500 {
		n := 1 + rng.Intn(12)
		var history []aggregate
		allow := map[string]bool{}
		for i := range n {
			if rng.Intn(4) == 0 {
				allow[strconv.Itoa(i)] = true
			}
		}
		for j := 0; j < 3; j++ {
			a := group(strconv.Itoa(j), vector{}, vector{})
			for i := range n {
				w := strconv.Itoa(1 + rng.Intn(2))
				switch rng.Intn(4) {
				case 0:
					a.Positive[strconv.Itoa(i)] = w
				case 1:
					a.Negative[strconv.Itoa(i)] = w
				}
			}
			history = append(history, a)
		}
		last := history[2]
		blocked := false
		for _, prev := range history[:2] {
			for k := range last.members() {
				if prev.members()[k] != "" && (delta(prev.Positive, last.Positive, allow) > 0 || delta(prev.members(), last.members(), allow) > 0) {
					blocked = true
				}
			}
		}
		for _, cells := range []bool{false, true} {
			var m []vector
			orig := map[string]bool{}
			var before map[string]vector
			for i, a := range history {
				if i == 2 {
					before = brute(m, n)
				}
				if cells {
					m = append(m, a.Positive, a.Negative)
					orig[keys(a.Positive)] = true
					orig[keys(a.Negative)] = true
				} else {
					m = append(m, a.members())
				}
			}
			after := brute(m, n)
			got, ok := supports(m)
			if !ok || !maps.EqualFunc(got, after, maps.Equal[vector, vector]) {
				t.Fatal(trial, cells, m, got, after)
			}
			for k, v := range after {
				if before[k] == nil && !orig[k] && !granted(v, allow) {
					blocked = true
				}
			}
		}
		if (decision(history[:2], last, allow) != "") != blocked {
			t.Fatal(trial, history, blocked)
		}
	}
}
func TestDisclosureScale(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		var items []aggregate
		for i := range 200 {
			start := i * 1000
			if overlap && i%2 == 1 {
				start -= 995
			}
			items = append(items, group(strconv.Itoa(i), span(start, 500), span(start+500, 500)))
		}
		// The limit is for the work. A busy machine may slow one attempt down.
		elapsed := time.Hour
		for try := 0; try < 3 && elapsed > 2*time.Second; try++ {
			start := time.Now()
			ix := newIndex(nil)
			for _, x := range items {
				if reason := ix.consider(x, nil); reason != "" {
					t.Fatal(reason)
				}
			}
			elapsed = min(elapsed, time.Since(start))
		}
		t.Logf("200 x 1000 overlap=%t %s", overlap, elapsed)
		if elapsed > 2*time.Second {
			t.Error("over two seconds")
		}
	}
	var rows []vector
	for i := range 41 {
		rows = append(rows, span(i, 1))
	}
	many := span(1, 41)
	for k := range many {
		many[k] = strings.TrimLeft(k, "c0")
	}
	if got := decision(nil, group("many", many, nil), nil); got != limitReason {
		t.Errorf("41 distinct weights: got %q", got)
	}
	if _, ok := supports(rows); ok {
		t.Error("accepted 41 small blocks")
	}
}
