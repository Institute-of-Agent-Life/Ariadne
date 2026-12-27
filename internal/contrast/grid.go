package contrast

import (
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

type Grid struct {
	Runs        []string `json:"runs"`
	Interaction *string  `json:"interaction"`
	Reason      string   `json:"reason"`
}

func grid(base *observation, rows map[string]*observation, ids []string) (*Grid, error) {
	if len(ids) != 3 {
		return nil, fmt.Errorf("四格需指定 a,b,ab")
	}
	cells := []*observation{base}
	for _, id := range ids {
		r := rows[id]
		if r == nil || r.proposal == nil || r.proposal.Generated {
			return nil, fmt.Errorf("四格運行 %s 不可比", id)
		}
		if reasons := incompatible(base, base, r); len(reasons) != 0 {
			return nil, fmt.Errorf("四格運行 %s 不可比：%s", id, strings.Join(reasons, "；"))
		}
		cells = append(cells, r)
	}
	a, b, ab := cells[1].proposal, cells[2].proposal, cells[3].proposal
	if a.Scope == "cell" || b.Scope == "cell" || len(a.Changes) != 1 || len(b.Changes) != 1 || a.Changes[0].Lever == b.Changes[0].Lever {
		return nil, fmt.Errorf("四格 a、b 必須各改一項不同槓桿")
	}
	if ab.Scope != "cell" || len(ab.Changes) != 2 || len(ab.Parents) != 2 {
		return nil, fmt.Errorf("四格 ab 必須為兩項組合")
	}
	for _, p := range []*branch.Proposal{a, b} {
		if !slices.Contains(ab.Parents, p.ID) || !slices.ContainsFunc(ab.Changes, func(x branch.Change) bool { return reflect.DeepEqual(x, p.Changes[0]) }) {
			return nil, fmt.Errorf("四格 ab 與 %s 的改動不符", p.ID)
		}
	}
	g := &Grid{Runs: append([]string{base.Run}, ids...)}
	for _, r := range cells {
		if r.Gap != "" {
			g.Reason = "缺依據"
			return g, nil
		}
		if r.x == nil || len(r.Reasons) > 0 {
			g.Reason = "失敗"
		} else if g.Reason == "" && !slices.Equal(base.SampleKeys, r.SampleKeys) {
			g.Reason = "樣本不同"
		}
	}
	if g.Reason == "" {
		v := new(big.Rat).Add(cells[3].x, base.x)
		v.Sub(v, cells[1].x)
		v.Sub(v, cells[2].x)
		s := v.FloatString(12)
		g.Interaction = &s
	}
	return g, nil
}

type TraceStep struct {
	Node   string `json:"node"`
	Status string `json:"status"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func traceValues(r *observation, key string) (values, states [5]string) {
	if r.x == nil {
		for i := range states {
			states[i] = "not_rerun"
		}
		return
	}
	values[4] = *r.Estimate
	rec, e := r.paths.Record(key)
	if e != nil || rec.Text == nil || rec.Membership == nil {
		for i := 0; i < 4; i++ {
			states[i] = "blocked"
		}
		return
	}
	m := rec.Membership
	label := m.LabelState
	if label == "" {
		label = "determined"
	}
	values[0] = fmt.Sprintf("%s %t", label, m.InNumerator)
	values[1] = fmt.Sprintf("%t %s %s", m.Kept, m.ReasonCode, m.Weight)
	if rec.Unit == nil {
		states[2] = "not_applicable"
		states[3] = "not_applicable"
		return
	}
	u, e := r.paths.Unit(*rec.Unit)
	if e != nil || ratio(u) == nil || u.InSample == nil {
		states[2] = "blocked"
		states[3] = "blocked"
		return
	}
	values[2] = u.Numerator.Value + "/" + u.Denominator.Value
	values[3] = fmt.Sprint(*u.InSample)
	return
}
func traceRecord(ref, r *observation, key string, blocked bool) []TraceStep {
	a, sa := traceValues(ref, key)
	b, sb := traceValues(r, key)
	steps := []TraceStep{}
	for i, node := range []string{"label", "membership", "unit", "sample", "coefficient"} {
		status := "same_value"
		switch {
		case blocked:
			status = "blocked"
		case sb[i] != "":
			status = sb[i]
		case sa[i] != "":
			status = sa[i]
		case a[i] != b[i]:
			status = "changed"
		}
		steps = append(steps, TraceStep{node, status, a[i], b[i]})
	}
	return steps
}
