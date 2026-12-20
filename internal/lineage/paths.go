package lineage

import (
	"fmt"
	"strings"
)

func versions(m, x row) Versions {
	return Versions{optional(m["rule_version"]), optional(m["label_version"]), optional(x["source"])}
}
func stop(at At, level string, p *problem, v Versions) *Stop {
	keys := p.keys
	if len(keys) == 0 {
		keys = []string{at.ID}
	}
	return &Stop{at, level, p.reason, keys, v, p.detail}
}
func (u *unitState) conflictStop(at At, v Versions) *Stop {
	c := u.conflicts[0]
	level := "unit"
	if at.Level == "unit" {
		switch c.Check {
		case "in_sample":
			level = "sample"
		case "value", "status":
			level = "unit"
		default:
			level = "membership"
		}
	}
	return stop(at, level, &problem{"conflict", c.Detail, c.Keys}, v)
}
func (r *Run) Coefficient() (*Coefficient, error) {
	if !r.Eligibility.OK() {
		return nil, ErrIneligible
	}
	c := r.coefficient
	c.Units = []UnitSummary{}
	for _, id := range r.sample.keys {
		u, _ := r.Unit(id)
		s := UnitSummary{Unit: id, Product: u.Product, Time: u.Time, InSample: u.InSample, Status: u.Status, Stop: u.Stop}
		if u.Counts != nil {
			s.Members = ptr(u.Counts.Members)
			if u.Status != "conflict" {
				s.Kept = ptr(len(u.Denominator.Members))
			}
		}
		if s.Status == "partial" {
			s.Status = "stopped"
		}
		c.Units = append(c.Units, s)
	}
	return &c, nil
}

func common(rows map[string]row, keys []string, field string) *string {
	if len(keys) == 0 {
		return nil
	}
	value := rows[keys[0]][field]
	for _, k := range keys {
		if rows[k][field] != value {
			return nil
		}
	}
	return optional(value)
}

func (r *Run) Unit(id string) (*Unit, error) {
	if !r.Eligibility.OK() {
		return nil, ErrIneligible
	}
	state := r.states[id]
	if state == nil {
		return nil, ErrNotFound
	}
	u := &Unit{Unit: id, Status: "stopped", Members: []Member{}, Groups: []Group{}, Excluded: []Exclusion{}, Conflicts: state.conflicts, MissingKeys: []string{}}
	if p := r.units.issue; p != nil {
		if !state.sampled {
			return nil, ErrNotFound
		}
		u.Stop = stop(At{"sample", id}, "unit", p, Versions{})
		return u, nil
	}
	x := state.data
	if x != nil {
		u.Product = optional(x["product"])
		u.Time = optional(x["time"])
		u.InSample = ptr(x["in_sample"] == "1")
	}
	if r.members.issue == nil {
		u.Counts = &state.counts
		u.Groups = append(u.Groups, state.groups...)
		u.MissingTotal = len(state.missing)
		u.MissingKeys = append(u.MissingKeys, state.missing[:min(50, len(state.missing))]...)
		u.RuleVersion = common(r.members.rows, state.keys, "rule_version")
		u.LabelVersion = common(r.members.rows, state.keys, "label_version")
		if code := common(r.members.rows, state.keys, "rule"); code != nil {
			u.Rule = &AppliedRule{*code, r.Declaration.Rules[*code]}
		}
	}
	at := At{"unit", id}
	if len(state.conflicts) > 0 {
		u.Status = "conflict"
		if x == nil && state.sampled {
			at.Level = "sample"
		}
		u.Stop = state.conflictStop(at, Versions{RuleVersion: u.RuleVersion, LabelVersion: u.LabelVersion})
		return u, nil
	}
	if x == nil {
		return nil, ErrNotFound
	}
	u.Value = optional(x["value"])
	u.Computable = ptr(x["status"] == "computable")
	u.Numerator = &Component{Value: x["numerator"], Members: []string{}}
	u.Denominator = &Component{Value: x["denominator"], Members: []string{}}
	if p := r.members.issue; p != nil {
		u.Stop = stop(at, "membership", p, Versions{})
		return u, nil
	}
	u.Status = "verified"
	if !state.counts.Complete {
		u.Status = "partial"
	}
	u.Weights = map[string]string{}
	for _, id := range state.keys {
		m := r.members.rows[id]
		u.Weights[id] = m["weight"]
		kept := m["kept"] == "1"
		if kept {
			u.Denominator.Members = append(u.Denominator.Members, id)
			if m["in_numerator"] == "1" {
				u.Numerator.Members = append(u.Numerator.Members, id)
			}
		} else {
			u.Excluded = append(u.Excluded, Exclusion{id, m["reason_code"], m["reason"]})
		}
		v, _ := r.Record(id)
		member := Member{id, kept, v.Participates, "verified", v.Stop}
		if v.Stop != nil {
			member.Status = "stopped"
		}
		u.Members = append(u.Members, member)
	}
	return u, nil
}

func (r *Run) Record(id string) (*Record, error) {
	if !r.Eligibility.OK() {
		return nil, ErrIneligible
	}
	x, m := r.records.rows[id], r.members.rows[id]
	if x == nil && m == nil {
		return nil, ErrNotFound
	}
	v := &Record{Key: id, Status: "stopped", PathUp: []Step{}}
	ver := versions(m, x)
	if x != nil {
		v.Text = ptr(x["text"])
		v.Account = optional(x["account"])
		v.Source = ver.Source
		v.Unit = optional(x["unit"])
		v.PathUp = append(v.PathUp, Step{"record", id, "原始记录"})
	}
	if m == nil {
		p := r.members.issue
		if p == nil {
			p = &problem{"conflict", "原始记录没有对应成员", []string{id}}
			v.Participates = ptr(false)
			v.Status = "conflict"
		}
		v.Stop = stop(At{"record", id}, "membership", p, ver)
		return v, nil
	}
	kept := m["kept"] == "1"
	v.Membership = &Membership{m["label_state"], kept, m["reason_code"], m["reason"], m["weight"], m["in_numerator"] == "1", m["group"], m["representative"], m["rule"], ver.RuleVersion, ver.LabelVersion}
	unit := m["unit"]
	u := r.states[unit]
	if v.Unit == nil {
		v.Unit = ptr(unit)
	}
	at := At{"membership", id}
	label := "清洗成员"
	if m["label_state"] == "undetermined" {
		label += "（标签未定）"
	}
	v.PathUp = append(v.PathUp, Step{"membership", id, label})
	if !kept || !u.sampled {
		v.Participates = ptr(false)
	}
	// A missing source cannot undo a contradiction proved by the other layers.
	if len(u.conflicts) > 0 {
		v.Participates = ptr(false)
		v.Status = "conflict"
		v.Stop = u.conflictStop(at, ver)
		return v, nil
	}
	if x == nil {
		p := r.records.issue
		if p == nil {
			p = &problem{"unresolved_key", "找不到同键原始记录", []string{id}}
		}
		v.Stop = stop(at, "record", p, ver)
		return v, nil
	}
	if p := r.units.issue; p != nil {
		v.Stop = stop(at, "unit", p, ver)
		return v, nil
	}
	if missing := u.blocked[id]; len(missing) > 0 {
		p := &problem{"unresolved_key", "来源不完整，无法核对首次出现或账号权重", missing}
		v.Stop = stop(at, "record", p, ver)
		return v, nil
	}
	v.PathUp = append(v.PathUp, Step{"unit", unit, "单位"})
	if !u.sampled {
		v.Status = "not_in_sample"
		return v, nil
	}
	v.PathUp = append(v.PathUp, Step{"coefficient", r.coefficient.Term, r.coefficient.Label})
	v.Participates = ptr(kept)
	v.Status = "verified"
	if !kept {
		v.Status = "excluded"
		for i := range v.PathUp {
			v.PathUp[i].Label += "（未参与估计）"
		}
	}
	return v, nil
}

func node(level, id, label, status string, participates *bool, point *Stop) *Node {
	return &Node{level, id, label, status, participates, point, []*Node{}}
}

func (r *Run) unitNode(u *Unit) *Node {
	status := u.Status
	if status == "partial" {
		status = "verified"
	}
	if status == "verified" && u.InSample != nil && !*u.InSample {
		status = "not_in_sample"
	}
	return node("unit", u.Unit, u.Unit, status, nil, u.Stop)
}
func (r *Run) coefficientNode() *Node {
	return node("coefficient", r.coefficient.Term, r.coefficient.Label, "verified", nil, nil)
}
func (r *Run) down(u *Unit) *Node {
	root := r.unitNode(u)
	for _, m := range u.Members {
		if r.records.rows[m.Key] == nil {
			root.Children = append(root.Children, node("membership", m.Key, m.Key, "stopped", m.Participates, m.Stop))
			continue
		}
		// A missing sibling can block participation on the way up without
		// invalidating this member's exact link to its source on the way down.
		status := "verified"
		if !m.Kept {
			status = "excluded"
		} else if !*u.InSample {
			status = "not_in_sample"
		}
		label := m.Key
		if r.members.rows[m.Key]["label_state"] == "undetermined" {
			label += "（标签未定）"
		}
		n := node("membership", m.Key, label, status, m.Participates, nil)
		n.Children = append(n.Children, node("record", m.Key, "原始记录", status, m.Participates, nil))
		root.Children = append(root.Children, n)
	}
	return root
}

func (r *Run) Trace(from, direction string) (*Trace, error) {
	if !r.Eligibility.OK() {
		return nil, ErrIneligible
	}
	if !one(direction, "up", "down") {
		return nil, ErrBadRequest
	}
	trace := &Trace{MissingKeys: []string{}}
	addMissing := func(keys []string) {
		trace.MissingTotal += len(keys)
		trace.MissingKeys = append(trace.MissingKeys, keys[:min(len(keys), 50-len(trace.MissingKeys))]...)
	}
	kind, id, has := strings.Cut(from, ":")
	switch {
	case from == "coefficient":
		trace.Root = r.coefficientNode()
		if direction == "down" {
			for _, key := range r.sample.keys {
				u, _ := r.Unit(key)
				trace.Root.Children = append(trace.Root.Children, r.down(u))
				missing := r.states[key].missing
				if u.Stop != nil {
					addMissing([]string{key})
				} else {
					addMissing(missing)
				}
			}
		}
	case has && id != "" && kind == "unit":
		u, err := r.Unit(id)
		if err != nil {
			return nil, err
		}
		// A downward stop at membership does not invalidate the unit's
		// independently verified link to the sample in an upward trace.
		if direction == "up" && u.Status == "stopped" && u.Stop.Level == "membership" {
			u.Status = "verified"
			u.Stop = nil
		}
		trace.Root = r.unitNode(u)
		if u.Stop != nil {
			addMissing([]string{id})
		} else if direction == "down" {
			trace.Root = r.down(u)
			addMissing(r.states[id].missing)
		} else if *u.InSample {
			trace.Root.Children = append(trace.Root.Children, r.coefficientNode())
		}
	case has && id != "" && kind == "record":
		v, err := r.Record(id)
		if err != nil {
			return nil, err
		}
		if v.Stop != nil {
			addMissing(v.Stop.Keys)
		}
		if direction == "down" || v.Text == nil {
			trace.Root = node("record", id, "原始记录", v.Status, v.Participates, v.Stop)
		} else {
			var prev *Node
			for i, p := range v.PathUp {
				n := node(p.Level, p.ID, p.Label, v.Status, v.Participates, nil)
				if i == len(v.PathUp)-1 {
					n.Stop = v.Stop
				} else if v.Stop != nil {
					n.Status = "verified"
				}
				if prev == nil {
					trace.Root = n
				} else {
					prev.Children = append(prev.Children, n)
				}
				prev = n
			}
		}
	default:
		return nil, fmt.Errorf("%w: %s", ErrBadRequest, from)
	}
	return trace, nil
}
