package measure

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Explanation is how the number of one unit came about, on one line, with the
// records behind it.
type Explanation struct {
	Formula string `json:"formula"`
	// Crossed are the records that took the unit below the threshold.
	Crossed []rawdata.Removed `json:"crossed"`
	Row     Row               `json:"row"`

	of *Result
}

// Explain writes out the arithmetic of one unit.
func (s *Store) Explain(study refs.Study, by refs.Actor, measurement refs.Ref, unit string) (*Explanation, error) {
	r, err := s.result(study, measurement)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(r.Rows, func(x Row) bool { return x.Unit == unit })
	if i < 0 {
		return nil, refs.ErrNotFound
	}
	out := &Explanation{Formula: r.formula(&r.Rows[i]), Crossed: []rawdata.Removed{}, Row: r.Rows[i], of: r}
	if t := out.Row.Threshold; t != nil {
		out.Crossed = t.Reasons
	}
	return show(s, study, by, out, nil)
}

var counted = map[string]string{PerRecord: "评论", PerAccount: "账号", PerIssue: "问题", PerRow: "连接行"}

func (r *Result) formula(row *Row) string {
	things, x := counted[r.parts.denominator.Unit], r.Score
	names, weights := []string{}, []string{}
	for _, w := range x.Weights {
		names, weights = append(names, w.Label), append(weights, w.Label+"×"+w.Weight.String())
	}
	out := []string{}
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	result, turned := "占比", "1 − 占比"
	switch x.Aggregate {
	case Share:
		add("带「%s」的%s %s ÷ 分母 %d", strings.Join(names, "」或「"), things, row.Numerator, row.Denominator)
	case Mean:
		result, turned = "均值", "−均值"
		add("权重之和 %s ÷ %s %d", row.Numerator, things, row.Denominator)
	case Sum:
		result, turned = "总和", "−总和"
		add("%s %d 的权重之和 %s", things, row.Denominator, row.Numerator)
	}
	if x.Direction == "-" {
		result = turned
	}
	score := "无"
	if row.Score != nil {
		score = *row.Score
	} else if b := row.Bounds; b != nil && b.Low != nil {
		score = *b.ScoreLow + " 到 " + *b.ScoreHigh
	}
	add("方向 %s，得分 = %s = %s", x.Direction, result, score)
	add("权重 %s", strings.Join(weights, "、"))
	add("未定 %d，%s", row.Undetermined, map[string]string{Keep: "留在分母，不算成否，也不给单一得分", Without: "分子分母都不计", Bound: "留在分母，只给界限"}[r.parts.policy.Kind])
	if b := row.Bounds; b != nil && b.Note != "" {
		add("%s", b.Note)
	}
	if t := r.parts.denominator.Threshold; t != nil && row.Threshold != nil {
		n, when, sign, edge := row.Threshold.Post, "筛选后", "≥", "也算够"
		if t.CountBasis == rawdata.PreFilter {
			n, when = row.Threshold.Pre, "筛选前"
		}
		if t.Op == ">" {
			sign, edge = ">", "不算够"
		}
		enough := "够"
		if !row.Threshold.Eligible {
			enough = "不够"
		}
		add("门槛 %s %d %s %d（等于 %d %s）：%s", when, n, sign, t.Value, t.Value, edge, enough)
		if row.Threshold.Dropped {
			lost := []string{}
			for _, c := range row.Threshold.Reasons {
				lost = append(lost, c.Item+"（"+c.Step+"）")
			}
			add("由 %d 减到 %d：%s", row.Threshold.Pre, row.Threshold.Post, strings.Join(lost, "、"))
		}
	}
	if row.Assumption {
		add("假设：缺 %d 天，只按已收集的日子计", len(row.Days))
	}
	if n := len(row.Gap); n > 0 {
		add("缺 %d 条判断，不给得分", n)
	}
	unclear := 0
	for _, e := range row.Entries {
		if e.Status == Unclear {
			unclear++
		}
	}
	if unclear > 0 {
		add("%d 条不知道该不该计入，不给得分", unclear)
	}
	if x.Missing == Zero {
		add("收集完整而没有%s时记 0", things)
	} else {
		add("没有%s时不给分", things)
	}
	return strings.Join(out, "；")
}

// Side is what an item is in one result.
type Side struct {
	Unit string `json:"unit"`
	ItemState
	Objects []string `json:"objects"` // in the denominator that it speaks for
}

// sides puts an item where the result has it. One in no row is in no unit.
func (r *Result) sides() map[string][]Side {
	out := map[string][]Side{}
	add := func(unit string, m Member, objects ...string) {
		i := slices.IndexFunc(out[m.Item], func(s Side) bool { return s.Unit == unit })
		if i < 0 {
			i, out[m.Item] = len(out[m.Item]), append(out[m.Item], Side{unit, m.ItemState, []string{}})
		}
		out[m.Item][i].Objects = append(out[m.Item][i].Objects, objects...)
	}
	for _, row := range r.Rows {
		for _, e := range row.Entries {
			for _, m := range e.Items {
				if e.Counts && m.Status != coding.Excluded {
					add(row.Unit, m, e.Object)
				} else {
					add(row.Unit, m)
				}
			}
		}
		for _, m := range row.NoObject {
			add(row.Unit, m)
		}
	}
	return out
}
