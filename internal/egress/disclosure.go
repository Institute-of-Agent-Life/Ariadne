package egress

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// Weights are canonical rational strings. A count has only a positive vector.
type vector map[string]string
type aggregate struct {
	Table    string `json:"table"`
	Unit     string `json:"unit"`
	Count    bool   `json:"count,omitempty"`
	Positive vector `json:"positive"`
	Negative vector `json:"negative,omitempty"`
}

func (a aggregate) members() vector {
	d := maps.Clone(a.Positive)
	if d == nil {
		d = vector{}
	}
	maps.Copy(d, a.Negative)
	return d
}

func keys(v vector) string {
	b, _ := json.Marshal(slices.Sorted(maps.Keys(v)))
	return string(b)
}
func granted(v vector, allow map[string]bool) bool {
	for k := range v {
		if !allow[k] {
			return false
		}
	}
	return true
}

func delta(a, b vector, allow map[string]bool) int {
	diff := vector{}
	for k, x := range a {
		if b[k] != x {
			diff[k] = x
			if len(diff) >= 5 {
				return 0
			}
		}
	}
	for k, x := range b {
		if a[k] != x {
			diff[k] = x
			if len(diff) >= 5 {
				return 0
			}
		}
	}
	if !granted(diff, allow) {
		return len(diff)
	}
	return 0
}

const limitReason = "無法在限額內核實"
const countReason = "抑制：少於 5 條記錄"

// The batch index avoids scanning unrelated tables for each candidate.
// It stores only accepted aggregates. decision still checks which of the
// indexed neighbours actually share contributors in each system.
type index struct {
	items    []aggregate
	byRecord map[string][]int
	byUnit   map[string][]int
}

func newIndex() *index {
	return &index{byRecord: map[string][]int{}, byUnit: map[string][]int{}}
}
func (ix *index) add(x aggregate) {
	id := len(ix.items)
	ix.items = append(ix.items, x)
	if !x.Count {
		ix.byUnit[x.Unit] = append(ix.byUnit[x.Unit], id)
	}
	for _, v := range []vector{x.Positive, x.Negative} {
		for k := range v {
			ix.byRecord[k] = append(ix.byRecord[k], id)
		}
	}
}

// near lists all that may count for an aggregate, in the order in which it came.
func (ix *index) near(x aggregate) (adjacent []int) {
	seen := map[int]bool{}
	include := func(ids []int) {
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				adjacent = append(adjacent, id)
			}
		}
	}
	if !x.Count {
		include(ix.byUnit[x.Unit])
	}
	for i := -1; i < len(adjacent); i++ {
		item := x
		if i >= 0 {
			item = ix.items[adjacent[i]]
		}
		for _, v := range []vector{item.Positive, item.Negative} {
			for k := range v {
				include(ix.byRecord[k])
			}
		}
	}
	slices.Sort(adjacent)
	return adjacent
}

// key is the same for two aggregates that decision cannot tell apart.
func (a aggregate) key() string {
	a.Table = ""
	b, _ := json.Marshal(a)
	return string(b)
}

func decision(history []aggregate, next aggregate, allow map[string]bool) string {
	members := next.members()
	suppress := func(n int) string {
		if next.Count {
			return countReason
		}
		return fmt.Sprintf("抑制：會辨識 %d 條記錄", n)
	}
	if next.Count && len(members) < 5 && !granted(members, allow) {
		return countReason
	}
	if len(members) == 0 {
		return ""
	}
	// Restrict elimination to the connected component of the new rows.
	// An independent component cannot participate in a minimal support.
	connected := maps.Clone(members)
	var prior []aggregate
	pending := slices.Clone(history)
	for {
		left := pending[:0]
		for _, a := range pending {
			shared := func(v vector) bool {
				for k := range v {
					if connected[k] != "" {
						return true
					}
				}
				return false
			}
			if !shared(a.Positive) && !shared(a.Negative) {
				left = append(left, a)
				continue
			}
			prior = append(prior, a)
			maps.Copy(connected, a.Positive)
			maps.Copy(connected, a.Negative)
		}
		if len(left) == len(pending) {
			break
		}
		pending = left
	}
	smallest := 5
	for _, a := range history {
		if a.Count || next.Count {
			continue
		}
		if a.Unit != next.Unit {
			overlap := false
			for k := range members {
				if a.Positive[k] != "" || a.Negative[k] != "" {
					overlap = true
					break
				}
			}
			if !overlap {
				continue
			}
		}
		for _, n := range []int{delta(a.Positive, next.Positive, allow), delta(a.members(), members, allow)} {
			if n > 0 {
				smallest = min(smallest, n) // whatever the order of the history
			}
		}
	}
	if smallest < 5 {
		return suppress(smallest)
	}
	for _, cells := range []bool{false, true} {
		var rows []vector
		originals := map[string]bool{}
		add := func(a aggregate) {
			if !cells || a.Count {
				rows = append(rows, a.members())
				return
			}
			for _, v := range []vector{a.Positive, a.Negative} {
				if len(v) == 0 {
					continue
				}
				rows = append(rows, v)
				if len(v) < 5 {
					originals[keys(v)] = true
				}
			}
		}
		for _, a := range prior {
			add(a)
		}
		old, ok := supports(rows)
		if !ok {
			return limitReason
		}
		add(next)
		current, ok := supports(rows)
		if !ok {
			return limitReason
		}
		for key, v := range current {
			if old[key] == nil && !originals[key] && !granted(v, allow) {
				smallest = min(smallest, len(v))
			}
		}
	}
	if smallest < 5 {
		return suppress(smallest)
	}
	return ""
}

// A vector supported on S exists exactly when deleting S drops column
// rank. Equal columns must disappear together. In the reduced row basis,
// a dependency of the corresponding parity columns is the same test,
// but only requires eliminating up to four columns at a time.
func supports(rows []vector) (map[string]vector, bool) {
	profiles := map[string][]string{}
	for i, row := range rows {
		for k, w := range row {
			if profiles[k] == nil {
				profiles[k] = make([]string, len(rows))
			}
			profiles[k][i] = w
		}
	}
	blocks := map[string]vector{}
	for k, p := range profiles {
		key := strings.Join(p, ",")
		if blocks[key] == nil {
			blocks[key] = vector{}
		}
		blocks[key][k] = "1"
	}
	var small []vector
	matrix := make([][]big.Rat, len(rows))
	// Small blocks come first, so their indices fit in a uint64 mask.
	for _, eligible := range []bool{true, false} {
		for profile, ids := range blocks {
			if (len(ids) <= 4) != eligible {
				continue
			}
			if eligible {
				small = append(small, ids)
				if len(small) > 40 {
					return nil, false
				}
			}
			for i, w := range strings.Split(profile, ",") {
				var x big.Rat
				if w != "" {
					if _, ok := x.SetString(w); !ok {
						return nil, false
					}
				}
				matrix[i] = append(matrix[i], x)
			}
		}
	}
	pivots := reduce(matrix, len(blocks))
	var parity [][]big.Rat
	for i := range len(blocks) {
		if _, ok := pivots[i]; ok {
			continue
		}
		line := make([]big.Rat, len(small))
		for j := range small {
			if r, ok := pivots[j]; ok {
				line[j].Neg(&matrix[r][i])
			} else if j == i {
				line[j].SetInt64(1)
			}
		}
		parity = append(parity, line)
	}
	out := map[string]vector{}
	var found []uint64
	var visit func([]int, uint64, int, int)
	visit = func(cols []int, mask uint64, start, remaining int) {
		if remaining > 0 {
			for i := start; i < len(small); i++ {
				if len(small[i]) <= remaining {
					visit(append(cols, i), mask|1<<i, i+1, remaining-len(small[i]))
				}
			}
			return
		}
		for _, m := range found {
			if mask&m == m {
				return
			}
		}
		sub := make([][]big.Rat, len(parity))
		for i, row := range parity {
			sub[i] = make([]big.Rat, len(cols))
			for j, c := range cols {
				sub[i][j].Set(&row[c])
			}
		}
		if len(reduce(sub, len(cols))) == len(cols) {
			return
		}
		ids := vector{}
		for _, c := range cols {
			maps.Copy(ids, small[c])
		}
		found = append(found, mask)
		out[keys(ids)] = ids
	}
	for n := 1; n <= 4; n++ {
		visit(nil, 0, 0, n)
	}
	return out, true
}

func reduce(m [][]big.Rat, width int) map[int]int {
	pivots := map[int]int{}
	for col := 0; col < width; col++ {
		r := len(pivots)
		i := r
		for i < len(m) && m[i][col].Sign() == 0 {
			i++
		}
		if i == len(m) {
			continue
		}
		m[i], m[r] = m[r], m[i]
		pivots[col] = r
		var factor, tmp big.Rat
		factor.Set(&m[r][col])
		for j := col; j < width; j++ {
			m[r][j].Quo(&m[r][j], &factor)
		}
		for k, row := range m {
			if k == r || row[col].Sign() == 0 {
				continue
			}
			factor.Set(&row[col])
			for j := col; j < width; j++ {
				row[j].Sub(&row[j], tmp.Mul(&factor, &m[r][j]))
			}
		}
	}
	return pivots
}
