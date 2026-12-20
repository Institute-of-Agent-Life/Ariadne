package lineage

import (
	"slices"
	"strings"
)

type Tree struct {
	Studies    []StudyEntry `json:"studies"`
	Unassigned []Unassigned `json:"unassigned"`
}
type Unassigned struct {
	RunID       string      `json:"run_id"`
	Eligibility Eligibility `json:"eligibility"`
}
type FieldConflict struct {
	Field string   `json:"field"`
	Runs  []string `json:"runs"`
}
type StudyEntry struct {
	Study
	Synthetic bool            `json:"synthetic"`
	Conflicts []FieldConflict `json:"conflicts"`
	Branches  []BranchEntry   `json:"branches"`
}
type BranchEntry struct {
	Branch
	Conflicts []FieldConflict `json:"conflicts"`
	Runs      []RunEntry      `json:"runs"`
}
type RunEntry struct {
	RunID          string              `json:"run_id"`
	Eligibility    Eligibility         `json:"eligibility"`
	Coefficient    *CoefficientSummary `json:"coefficient"`
	ComparableRuns []string            `json:"comparable_runs"`
}
type CoefficientSummary struct {
	Term     string  `json:"term"`
	Label    string  `json:"label"`
	Estimate *string `json:"estimate"`
	SE       *string `json:"se"`
	N        *int    `json:"n"`
}

// BuildTree keeps the newest description for display, listing every run
// involved in a disagreement. The original declaration remains on each Run.
func BuildTree(runs []*Run) Tree {
	ordered := slices.Clone(runs)
	slices.SortFunc(ordered, func(a, b *Run) int { return -strings.Compare(a.ID, b.ID) })
	tree := Tree{Studies: []StudyEntry{}, Unassigned: []Unassigned{}}
	type identity struct {
		id        string
		synthetic bool
	}
	byStudy := map[identity][]*Run{}
	var studies []identity
	for _, r := range ordered {
		d := r.Declaration
		if d == nil {
			tree.Unassigned = append(tree.Unassigned, Unassigned{r.ID, r.Eligibility})
			continue
		}
		k := identity{d.Study.ID, d.Synthetic}
		if byStudy[k] == nil {
			studies = append(studies, k)
		}
		byStudy[k] = append(byStudy[k], r)
	}
	for _, k := range studies {
		list := byStudy[k]
		s := StudyEntry{Study: list[0].Declaration.Study, Synthetic: k.synthetic, Conflicts: []FieldConflict{}}
		byBranch := map[string][]*Run{}
		var branches []string
		var ids []string
		terms := map[string][]string{}
		different := false
		for _, r := range list {
			d := r.Declaration
			id := d.Branch.ID
			ids = append(ids, r.ID)
			if d.Study.Question != s.Question {
				different = true
			}
			if byBranch[id] == nil {
				branches = append(branches, id)
			}
			byBranch[id] = append(byBranch[id], r)
			if r.Eligibility.OK() {
				terms[d.Coefficient.Term] = append(terms[d.Coefficient.Term], r.ID)
			}
		}
		if different {
			s.Conflicts = append(s.Conflicts, FieldConflict{"question", ids})
		}
		for _, id := range branches {
			group := byBranch[id]
			b := BranchEntry{Branch: group[0].Declaration.Branch, Conflicts: []FieldConflict{}}
			var runIDs []string
			diff := map[string]bool{}
			for _, r := range group {
				d := r.Declaration
				runIDs = append(runIDs, r.ID)
				p, q := b.Parent, d.Branch.Parent
				if (p == nil) != (q == nil) || p != nil && q != nil && *p != *q {
					diff["parent"] = true
				}
				if b.Label != d.Branch.Label {
					diff["label"] = true
				}
				if b.Purpose != d.Branch.Purpose {
					diff["purpose"] = true
				}
				item := RunEntry{RunID: r.ID, Eligibility: r.Eligibility, ComparableRuns: []string{}}
				if r.Eligibility.OK() {
					c := r.coefficient
					item.Coefficient = &CoefficientSummary{c.Term, c.Label, &c.Estimate, &c.SE, &c.N}
					for _, other := range terms[c.Term] {
						if other != r.ID {
							item.ComparableRuns = append(item.ComparableRuns, other)
						}
					}
				}
				b.Runs = append(b.Runs, item)
			}
			for _, field := range []string{"parent", "label", "purpose"} {
				if diff[field] {
					b.Conflicts = append(b.Conflicts, FieldConflict{field, runIDs})
				}
			}
			s.Branches = append(s.Branches, b)
		}
		tree.Studies = append(tree.Studies, s)
	}
	return tree
}

type Maps struct {
	Theory Theory          `json:"theory"`
	Flow   FlowMap         `json:"flow"`
	Binds  []Bind          `json:"binds"`
	Rules  map[string]Rule `json:"rules"`
}
type FlowMap struct {
	Nodes []FlowView `json:"nodes"`
	Edges []FlowEdge `json:"edges"`
}
type FlowView struct {
	FlowNode
	Available bool  `json:"available"`
	Stop      *Stop `json:"stop"`
	Before    *int  `json:"before"`
	After     *int  `json:"after"`
}

func (r *Run) Maps() (*Maps, error) {
	if !r.Eligibility.OK() {
		return nil, ErrIneligible
	}
	d := r.Declaration
	result := &Maps{d.Theory, FlowMap{[]FlowView{}, d.Flow.Edges}, d.Binds, d.Rules}
	levels := map[string]*table{"unit": r.units, "record": r.records, "membership": r.members, "sample": r.sample}
	for _, n := range d.Flow.Nodes {
		view := FlowView{FlowNode: n, Available: true}
		table := levels[n.Level]
		level := n.Level
		if n.Kind == "input" {
			table = r.inputs[n.ID]
			level = "input"
		}
		if table != nil && table.issue != nil {
			view.Available = false
			view.Stop = stop(At{"flow_node", n.ID}, level, table.issue, Versions{})
		}
		switch n.Kind {
		case "cleaning":
			if r.members.issue == nil {
				kept := 0
				for _, m := range r.members.rows {
					if m["kept"] == "1" {
						kept++
					}
				}
				view.Before = ptr(len(r.members.rows))
				view.After = &kept
			}
		case "aggregate":
			if r.members.issue == nil {
				view.Before = ptr(len(r.members.rows))
			}
			if r.units.issue == nil {
				view.After = ptr(len(r.units.rows))
			}
		case "sample":
			if r.units.issue == nil {
				view.Before = ptr(len(r.units.rows))
			}
			view.After = ptr(len(r.sample.rows))
		}
		result.Flow.Nodes = append(result.Flow.Nodes, view)
	}
	return result, nil
}
