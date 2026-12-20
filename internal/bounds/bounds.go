// Package bounds enumerates feasible binary labels. Counts are not probabilities.
package bounds

import (
	"encoding/json"
	"fmt"
	"math/big"
	"math/bits"
)

type Spec struct {
	Schema    string  `json:"schema"`
	Synthetic bool    `json:"synthetic"`
	Groups    []Group `json:"groups"`
	Cases     []Case  `json:"cases"`
}
type Group struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Positive    int      `json:"positive"`
	Denominator int      `json:"denominator"`
	Unknown     []string `json:"unknown"`
}
type Case struct {
	ID          string          `json:"id"`
	Constraints []Constraint    `json:"constraints"`
	Expected    json.RawMessage `json:"expected,omitempty"` // Fixture metadata only.
}
type Constraint struct {
	Kind  string `json:"kind"`
	Item  string `json:"item"`
	Other string `json:"other,omitempty"`
	Value *int   `json:"value,omitempty"`
}
type Result struct {
	Schema    string    `json:"schema"`
	Synthetic bool      `json:"synthetic"`
	Cases     []Outcome `json:"cases"`
	Notice    string    `json:"notice"`
}
type Outcome struct {
	ID            string         `json:"id"`
	Legal         int            `json:"legal"`
	AMore         int            `json:"a_more"`
	Tie           int            `json:"tie"`
	BMore         int            `json:"b_more"`
	MinPP         *float64       `json:"min_pp"`
	MaxPP         *float64       `json:"max_pp"`
	MinAssignment map[string]int `json:"min_assignment"`
	MaxAssignment map[string]int `json:"max_assignment"`
}

func Calculate(s Spec) (*Result, error) {
	if s.Schema != "ariadne.bounds/v1" || len(s.Groups) != 2 || len(s.Cases) == 0 || s.Groups[0].ID == s.Groups[1].ID {
		return nil, fmt.Errorf("需要两组不同的组别及至少一个约束情境")
	}
	masks := map[string]uint{}
	var groups [2]uint
	for i, g := range s.Groups {
		if len(g.Unknown) > 20-len(masks) {
			return nil, fmt.Errorf("未定项超过 20 个，拒绝穷举")
		}
		if g.ID == "" || g.Denominator <= 0 || g.Positive < 0 || g.Positive > g.Denominator-len(g.Unknown) {
			return nil, fmt.Errorf("组 %q 的计数无效", g.ID)
		}
		for _, k := range g.Unknown {
			if k == "" || masks[k] != 0 {
				return nil, fmt.Errorf("未定项为空或重复 %q", k)
			}
			masks[k] = 1 << len(masks)
			groups[i] |= masks[k]
		}
	}
	// Compare exact fractions. Only the final displayed endpoints need rounding.
	rate := func(i, n int) *big.Rat {
		g := s.Groups[i]
		return big.NewRat(int64(g.Positive+n), int64(g.Denominator))
	}
	var gaps [21][21]*big.Rat
	for i := 0; i <= len(s.Groups[0].Unknown); i++ {
		for j := 0; j <= len(s.Groups[1].Unknown); j++ {
			gaps[i][j] = new(big.Rat).Sub(rate(0, i), rate(1, j))
		}
	}
	r := &Result{Schema: s.Schema, Synthetic: s.Synthetic, Notice: "賦值數不是各情況的機率；共享賬號本身不是同標的依據"}
	seen := map[string]bool{}
	for _, c := range s.Cases {
		if c.ID == "" || seen[c.ID] {
			return nil, fmt.Errorf("情境 id 为空或重复 %q", c.ID)
		}
		seen[c.ID] = true
		for _, x := range c.Constraints {
			fixed := x.Kind == "fixed" && x.Other == "" && x.Value != nil && (*x.Value == 0 || *x.Value == 1)
			pair := (x.Kind == "equal" || x.Kind == "exclusive") && masks[x.Other] != 0 && x.Value == nil
			if masks[x.Item] == 0 || !fixed && !pair {
				return nil, fmt.Errorf("情境 %s 的 %s 约束无效", c.ID, x.Kind)
			}
		}
		o := Outcome{ID: c.ID}
		var lo, hi *big.Rat
		var left, right uint
	assignments:
		for v := uint(0); v < 1<<len(masks); v++ {
			for _, x := range c.Constraints {
				a, b := v&masks[x.Item] != 0, v&masks[x.Other] != 0
				if x.Kind == "fixed" && a != (*x.Value == 1) || x.Kind == "equal" && a != b || x.Kind == "exclusive" && a && b {
					continue assignments
				}
			}
			diff := gaps[bits.OnesCount(v&groups[0])][bits.OnesCount(v&groups[1])]
			o.Legal++
			switch diff.Sign() {
			case 1:
				o.AMore++
			case -1:
				o.BMore++
			default:
				o.Tie++
			}
			if lo == nil || diff.Cmp(lo) < 0 {
				lo, left = diff, v
			}
			if hi == nil || diff.Cmp(hi) > 0 {
				hi, right = diff, v
			}
		}
		endpoint := func(d *big.Rat, v uint) (*float64, map[string]int) {
			pp, _ := new(big.Rat).Mul(d, big.NewRat(100, 1)).Float64()
			labels := map[string]int{}
			for k, m := range masks {
				labels[k] = bits.OnesCount(v & m)
			}
			return &pp, labels
		}
		if lo != nil {
			o.MinPP, o.MinAssignment = endpoint(lo, left)
			o.MaxPP, o.MaxAssignment = endpoint(hi, right)
		}
		r.Cases = append(r.Cases, o)
	}
	return r, nil
}
