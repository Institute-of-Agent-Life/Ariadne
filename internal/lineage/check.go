package lineage

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
)

// Build both directions exclusively from the declared keys. CSV order is
// retained for display only; even the first text is decided by record.order.
type unitState struct {
	id        string
	sampled   bool
	data      row
	keys      []string
	conflicts []Conflict
	groups    []Group
	counts    Counts
	missing   []string
	blocked   map[string][]string
}

func (r *Run) index() {
	r.states = map[string]*unitState{}
	get := func(id string) *unitState {
		if r.states[id] == nil {
			r.states[id] = &unitState{id: id, sampled: r.sample.rows[id] != nil, data: r.units.rows[id], blocked: map[string][]string{}, conflicts: []Conflict{}}
		}
		return r.states[id]
	}
	for _, id := range r.sample.keys {
		get(id)
	}
	for _, id := range r.units.keys {
		get(id)
	}
	for _, key := range r.members.keys {
		u := get(r.members.rows[key]["unit"])
		u.keys = append(u.keys, key)
	}
	if r.units.issue != nil {
		return
	}
	for _, u := range r.states {
		if u.sampled != (u.data["in_sample"] == "1") {
			u.conflict("in_sample", "入样名单与单位层不一致", u.id)
		}
		if u.data != nil {
			u.checkRatio()
		}
	}
	if r.members.issue != nil {
		return
	}
	r.exceptions = map[string]Exception{}
	for _, e := range r.Declaration.Exceptions {
		r.exceptions[e.Key] = e
		if r.members.rows[e.Key] == nil {
			if x := r.records.rows[e.Key]; x != nil {
				get(x["unit"]).conflict("exception", "例外缺少成员", e.Key)
			} else {
				r.Eligibility.Lineage = fail("invalid: $.exceptions 无法解析 " + e.Key)
			}
		}
	}
	for _, id := range r.records.keys {
		x := r.records.rows[id]
		m := r.members.rows[id]
		if m == nil || x["unit"] != m["unit"] {
			get(x["unit"]).conflict("extra_record", "原始记录没有同单位的成员", id)
		}
	}
	for _, u := range r.states {
		if u.data == nil && len(u.keys) > 0 {
			u.conflict("unit", "成员所属单位不存在", u.id)
		}
		r.verifyUnit(u)
	}
}

func (u *unitState) conflict(name, detail string, keys ...string) {
	u.conflicts = append(u.conflicts, Conflict{name, detail, keys})
}
func closeEnough(a, b *big.Rat) bool {
	if a == nil || b == nil {
		return false
	}
	d := new(big.Rat).Sub(a, b)
	return d.Abs(d).Cmp(big.NewRat(1, 1000000000)) <= 0
}
func (r *Run) count(keys []string) Counts {
	accounts, texts := map[string]bool{}, map[string]bool{}
	c := Counts{Members: len(keys), IndependentEvents: "unknown"}
	for _, key := range keys {
		if x := r.records.rows[key]; x != nil {
			c.SourcesVerified++
			accounts[x["account"]] = true
			texts[x["text"]] = true
		}
	}
	c.AccountsVerified = len(accounts)
	c.TextsVerified = len(texts)
	c.Complete = c.SourcesVerified == c.Members
	if c.Complete {
		c.Accounts = ptr(len(accounts))
		c.Texts = ptr(len(texts))
	}
	return c
}
func (r *Run) verifyUnit(u *unitState) {
	u.counts = r.count(u.keys)
	groups := map[string][]string{}
	var order []string
	accounts := map[string]int{}
	num, den := new(big.Rat), new(big.Rat)
	for _, id := range u.keys {
		m := r.members.rows[id]
		x := r.records.rows[id]
		g := m["group"]
		if groups[g] == nil {
			order = append(order, g)
		}
		groups[g] = append(groups[g], id)
		if x == nil {
			u.missing = append(u.missing, id)
		} else if x["unit"] != u.id {
			u.conflict("record_unit", "记录和成员的单位不同", id)
		}
		if m["rule"] != r.members.rows[u.keys[0]]["rule"] {
			u.conflict("rule", "同一单位有多种规则", u.keys[0], id)
		}
		w := number(m["weight"])
		if m["kept"] == "1" {
			if w.Sign() <= 0 {
				u.conflict("weight", "保留成员的权重必须为正", id)
			}
			den.Add(den, w)
			if m["in_numerator"] == "1" {
				num.Add(num, w)
			}
			if x != nil {
				accounts[x["account"]]++
			}
		} else if !closeEnough(w, new(big.Rat)) {
			u.conflict("weight", "排除成员的权重应为零", id)
		}
	}
	for _, g := range order {
		keys := groups[g]
		group := Group{Group: g, Status: "verified", Counts: r.count(keys)}
		r.checkGroup(u, &group, keys, accounts)
		u.groups = append(u.groups, group)
	}
	if u.data == nil {
		return
	}
	x := u.data
	n, d := number(x["numerator"]), number(x["denominator"])
	if !closeEnough(n, num) {
		u.conflict("numerator", "分子与保留且计入分子的权重和不同", u.id)
	}
	if !closeEnough(d, den) {
		u.conflict("denominator", "分母与保留成员权重和不同", u.id)
	}
}

// The unit's own values can contradict each other even without a member table.
func (u *unitState) checkRatio() {
	x := u.data
	n, d := number(x["numerator"]), number(x["denominator"])
	if x["status"] == "not_computable" {
		if d.Sign() != 0 || x["value"] != "" {
			u.conflict("status", "不可计算时分母应为零且比例应为空", u.id)
		}
	} else if d.Sign() <= 0 {
		u.conflict("status", "可计算时分母必须为正", u.id)
	} else if !closeEnough(number(x["value"]), new(big.Rat).Quo(new(big.Rat).Mul(big.NewRat(100, 1), n), d)) {
		u.conflict("value", "比例与分子、分母不符", u.id)
	}
}

func (r *Run) checkGroup(u *unitState, g *Group, keys []string, accounts map[string]int) {
	conflict := func(check, detail string, ids ...string) {
		g.Status = "conflict"
		u.conflict(check, fmt.Sprintf("组 %s：%s", g.Group, detail), ids...)
	}
	// Only a unanimous, in-group key can identify the representative.
	rep := common(r.members.rows, keys, "representative")
	if rep != nil && slices.Contains(keys, *rep) {
		g.Representative = rep
	} else {
		ids := slices.Clone(keys)
		for _, id := range keys {
			ids = append(ids, r.members.rows[id]["representative"])
		}
		slices.Sort(ids)
		conflict("representative", "代表不一致或不在本组", slices.Compact(ids)...)
		g.Complete = false
		g.Accounts, g.Texts = nil, nil
	}
	if g.TextsVerified > 1 {
		conflict("text", "同组记录原文不同", keys...)
	}
	var missing []string
	for _, id := range keys {
		if r.records.rows[id] == nil {
			missing = append(missing, id)
		}
	}
	for _, id := range keys {
		m := r.members.rows[id]
		x := r.records.rows[id]
		kept := m["kept"] == "1"
		w := number(m["weight"])
		want := true
		reason := ""
		weight := big.NewRat(1, 1)
		switch m["rule"] {
		case "text":
			if g.Representative == nil {
				continue
			}
			rep := *g.Representative
			want = id == rep
			reason = "duplicate_text"
			if kept && !g.Complete {
				u.blocked[id] = missing
			}
			// An earlier resolved record disproves precedence even if others are missing.
			if representative := r.records.rows[rep]; representative != nil && x != nil && id != rep {
				a, _ := strconv.ParseUint(representative["order"], 10, 64)
				b, _ := strconv.ParseUint(x["order"], 10, 64)
				if a >= b {
					conflict("order", "代表不是最早的记录", rep, id)
				}
			}
		case "exclude":
			want = len(keys) == 1
			reason = "repeated_text_excluded"
		case "all":
		case "user":
			if !u.counts.Complete {
				if kept {
					u.blocked[id] = u.missing
				}
				weight = nil
			} else if kept {
				account := x["account"]
				weight = big.NewRat(1, int64(accounts[account]))
				if !closeEnough(w, weight) {
					conflict("account_weight", "账号 "+account+" 的权重不符", id)
				}
				weight = nil
			}
		}
		if m["label_state"] == "undetermined" && (kept || m["in_numerator"] != "0") {
			conflict("label_state", "未定标签不能计入", id)
		}
		if e, ok := r.exceptions[id]; ok {
			if m["reason_code"] != e.ReasonCode || m["rule"] != e.Rule || !kept {
				conflict("exception", "成员与恢复例外不符", id)
			} else {
				want = true
			}
		} else if m["reason_code"] == "exception_restore" {
			conflict("exception", "未声明的恢复例外", id)
		}
		if kept != want {
			conflict("kept", "保留标志与规则不符", id)
		}
		if !want && reason != "" && m["reason_code"] != reason {
			conflict("reason_code", "排除原因与规则不符", id)
		}
		if want && weight != nil && !closeEnough(w, weight) {
			conflict("weight", "成员权重与规则不符", id)
		}
	}
}
