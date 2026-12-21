package specdiff

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

func subset(a, b []string) bool {
	members := map[string]bool{}
	for _, k := range b {
		members[k] = true
	}
	for _, k := range a {
		if !members[k] {
			return false
		}
	}
	return true
}
func cell(name string, x *input) Cell {
	c := Cell{Cell: name, Run: x.Run, RunSHA256: x.RunSHA256, Status: x.Status}
	if x.audit != nil {
		c.Excluded = x.audit.Excluded
	}
	if x.Status != OK {
		c.Fields = x.Fields
		c.Audit = x.audit
		c.Reason = "audit_failed"
		if x.modelFailed {
			c.Reason = "model_mismatch"
		}
		return c
	}
	i := x.model.Report.Inference
	c.CellEstimate = &CellEstimate{}
	c.Estimate, c.SE, c.CI, c.Level, c.N = i.Estimate, i.SE, i.CI, i.Level, x.model.Report.N
	c.Groups, c.SEType, c.Cluster = i.Groups, i.SEType, i.Cluster
	return c
}

func missingOn(keys []string, excluded []audit.Exclusion) []Missing {
	groups := map[string]*Missing{}
	for _, x := range excluded {
		if _, ok := slices.BinarySearch(keys, x.Key); !ok {
			continue
		}
		if groups[x.Month] == nil {
			groups[x.Month] = &Missing{Month: x.Month}
		}
		entry := groups[x.Month]
		entry.Count++
		for _, v := range x.Missing {
			if !slices.Contains(entry.Variables, v) {
				entry.Variables = append(entry.Variables, v)
			}
		}
	}
	var out []Missing
	for _, m := range slices.Sorted(maps.Keys(groups)) {
		out = append(out, *groups[m])
	}
	return out
}

// decideD is the only place that assigns D's status. A fixes its target
// population even when the estimator silently drops incomplete rows.
func decideD(a, c, d *input, pre []string) Cell {
	if d == nil {
		if a.Status != OK || c.Status != OK || a.audit == nil || c.audit == nil || !a.audit.OK() || !c.audit.OK() {
			return Cell{Cell: "D", Status: Invalid, Reason: "precondition"}
		}
		target := c.model.Expected
		target.Sample = a.model.Expected.Sample
		_, excluded, e := a.audit.Rebuild(target)
		if e != nil {
			return Cell{Cell: "D", Status: Invalid, Reason: "audit_failed"}
		}
		missing := missingOn(a.model.Keys, excluded)
		if len(missing) > 0 {
			return Cell{Cell: "D", Status: NotEstimable, Missing: missing}
		}
		return Cell{Cell: "D", Status: Absent}
	}
	invalid := func(reason string, fields []string) Cell {
		return Cell{Cell: "D", Run: d.Run, RunSHA256: d.RunSHA256, Status: Invalid, Reason: reason, Fields: fields, Audit: d.Audit}
	}
	if len(pre) > 0 {
		return invalid("precondition", pre)
	}
	if d.modelFailed || d.audit == nil {
		return invalid("model_mismatch", d.Fields)
	}
	for _, check := range d.audit.Checks {
		for _, item := range check.Items {
			if item.Reason == "zero_filled" {
				return invalid("zero_filled", nil)
			}
		}
	}
	if !d.audit.OK() {
		return invalid("audit_failed", nil)
	}
	if !slices.Equal(a.model.Keys, d.model.Keys) {
		return invalid("sample_not_original", []string{"sample.keys"})
	}
	return cell("D", d)
}
func step(from, to string, a, b *input, kind string, j *input, tol Tolerance) Step {
	fromValue, _ := a.model.Report.Inference.Estimate.Float64()
	toValue, _ := b.model.Report.Inference.Estimate.Float64()
	x := Step{From: from, To: to, Kind: kind, Delta: toValue - fromValue, Exits: exits(a, b)}
	x.Interval = interval(kind, a, b, j, tol)
	if kind == "sample" {
		p, m := x.Exits.Products, x.Exits.Months
		x.Mixed = fmt.Sprintf("產品整個退出 %d、部分退出 %d，月份整月退出 %d、部分退出 %d。", len(p.Whole), len(p.Partial), len(m.Whole), len(m.Partial))
		var changes []string
		for _, name := range a.model.Expected.FixedEffects {
			before, after := a.audit.FixedGroups[name], b.audit.FixedGroups[name]
			if maps.Equal(before, after) {
				continue
			}
			lost := 0
			for k := range before {
				if after[k] == 0 {
					lost++
				}
			}
			changes = append(changes, fmt.Sprintf("%s 退出 %d 組", name, lost))
		}
		if len(changes) > 0 && !slices.Equal(a.model.Keys, b.model.Keys) {
			x.Mixed += "樣本變化同時改變了固定效應的組成（" + strings.Join(changes, "、") + "）。"
		}
	}
	return x
}
func Sequence(runs, workspace string, q SequenceRequest) (*SequenceTable, error) {
	ids := []string{q.OriginalOld, q.CommonOld, q.CommonNew}
	for _, id := range []string{q.OriginalNew, q.JointSample, q.JointSpec} {
		if id != "" {
			ids = append(ids, id)
		}
	}
	xs, e := load(runs, workspace, ids, SequenceSchema)
	if e != nil {
		return nil, e
	}
	h, e := header(SequenceSchema, q, q.Tolerance, xs)
	if e != nil {
		return nil, e
	}
	a, b, c := xs[0], xs[1], xs[2]
	optional := func(id string) *input {
		for _, x := range xs[3:] {
			if x.Run == id {
				return x
			}
		}
		return nil
	}
	d := optional(q.OriginalNew)
	pre := append(prerequisites(a, b, false), prerequisites(b, c, false)...)
	if a.model.Flags != nil && b.model.Flags != nil && c.model.Flags != nil {
		pre = append(pre, switches(a, b, "--sample")...)
		pre = append(pre, switches(b, c, "--spec")...)
		old, newTerms := b.model.Expected.Terms, c.model.Expected.Terms
		if !subset(old, newTerms) || subset(newTerms, old) {
			pre = append(pre, "expected.terms")
		}
	}
	if len(pre) > 0 {
		return nil, fail("precondition", pre...)
	}
	var dp []string
	if d != nil {
		dp = prerequisites(a, d, false)
		if d.model.Flags != nil && a.model.Flags != nil && c.model.Flags != nil {
			dp = append(dp, switches(a, d, "--spec")...)
			dp = append(dp, switches(c, d, "--sample")...)
		}
	}
	t := &SequenceTable{Header: h, Cells: []Cell{cell("A", a), cell("B", b), cell("C", c), decideD(a, c, d, dp)}, Route: Route{Steps: []Step{}}}
	if a.Status != OK || b.Status != OK || c.Status != OK {
		return t, nil
	}
	if !subset(b.model.Keys, a.model.Keys) || !slices.Equal(b.model.Keys, c.model.Keys) || !slices.Equal(b.audit.Keys, c.model.Keys) {
		return nil, fail("precondition", "sample.keys")
	}
	t.Order = "A→B→C"
	t.Steps = []Step{step("A", "B", a, b, "sample", optional(q.JointSample), h.Tolerance), step("B", "C", b, c, "spec", optional(q.JointSpec), h.Tolerance)}
	total := t.Steps[0].Delta + t.Steps[1].Delta
	t.Total = &total
	if t.Cells[3].Status == OK {
		t.Alternative = &Route{"A→D→C", []Step{step("A", "D", a, d, "spec", nil, h.Tolerance), step("D", "C", d, c, "sample", nil, h.Tolerance)}}
	} else {
		t.Mixed = "只有一種比較順序可算，換樣本與換設定的交互作用無法分開"
	}
	return t, nil
}

func interval(kind string, a, b, j *input, tol Tolerance) Interval {
	if j == nil {
		return Interval{Status: NotEstimated, Reason: "兩格共用觀測，不能把兩格的區間當獨立樣本相減"}
	}
	fields := prerequisites(a, j, false)
	fields = append(fields, switches(a, j, "--joint")...)
	check := func(ok bool, path string) {
		if !ok {
			fields = append(fields, path)
		}
	}
	check(j.model.Flags["--joint"] == kind, "argv.--joint")
	if j.Status != OK {
		fields = append(fields, j.Fields...)
		check(j.audit == nil || j.audit.OK(), "audit")
		return Interval{Status: Inconsistent, Fields: fields}
	}
	check(slices.Equal(a.model.Keys, j.model.Keys), "sample.keys")
	x := j.model.Report.Joint
	if x == nil || len(x.Cells) != 2 {
		return Interval{Status: Inconsistent, Fields: append(fields, "joint.cells")}
	}
	check(x.Kind == kind, "joint.kind")
	for i, ref := range []*input{a, b} {
		v := x.Cells[i]
		p := ref.model.Report
		path := fmt.Sprintf("joint.cells[%d].", i)
		check(reflect.DeepEqual(v.Settings, ref.model.Expected), path+"settings")
		check(within(v.Estimate, p.Inference.Estimate, tol.EstimateAbs), path+"estimate")
		check(within(v.SE, p.Inference.SE, tol.SEAbs), path+"se")
		check(v.N == p.N, path+"n")
		check(within(x.Level, p.Inference.Level, "0"), "joint.level")
	}
	// Per-cell tolerances can accumulate in opposite directions. Check
	// both the joint fit and the independently reported reference step.
	joint := difference(x.Cells[0].Estimate, x.Cells[1].Estimate)
	reference := difference(a.model.Report.Inference.Estimate, b.model.Report.Inference.Estimate)
	check(within(x.Delta, joint, tol.EstimateAbs) && within(x.Delta, reference, tol.EstimateAbs), "joint.delta")
	check(estmodel.Contains(x.CI, x.Delta) && estmodel.Contains(x.CI, reference), "joint.ci")
	check(x.Method.Type == "cluster_bootstrap", "joint.method.type")
	check(x.Method.Cluster == j.audit.Entity, "joint.method.cluster")
	check(x.Method.Seed != nil, "joint.method.seed")
	check(x.Method.Reps > 0, "joint.method.reps")
	if len(fields) > 0 {
		return Interval{Status: Inconsistent, Fields: fields}
	}
	return Interval{Status: Estimated, CI: x.CI, Level: x.Level, Method: &x.Method}
}

// Subtract the original finite decimal literals before applying P01 tolerance.
func difference(from, to json.Number) json.Number {
	left, _ := new(big.Rat).SetString(from.String())
	right, _ := new(big.Rat).SetString(to.String())
	if left == nil || right == nil {
		return ""
	}
	delta := right.Sub(right, left)
	digits, _ := delta.FloatPrec()
	return json.Number(delta.FloatString(digits))
}
