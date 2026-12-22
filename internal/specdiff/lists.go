package specdiff

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
)

func grouped(x *input, by string) map[string][]string {
	groups := map[string][]string{}
	for _, key := range x.model.Keys {
		p, m := x.audit.Labels(key)
		if by == "time" {
			p = m
		}
		groups[p] = append(groups[p], key)
	}
	return groups
}

func groupChanges(from *input, by string, items []audit.Exclusion) Groups {
	all := grouped(from, by)
	out := Groups{Whole: []Group{}, Partial: []Group{}}
	lost := map[string][]string{}
	for _, item := range items {
		k := item.Product
		if by == "time" {
			k = item.Month
		}
		lost[k] = append(lost[k], item.Key)
	}
	for _, k := range slices.Sorted(maps.Keys(lost)) {
		g := Group{k, len(lost[k]), lost[k]}
		if g.Count == len(all[k]) {
			out.Whole = append(out.Whole, g)
		} else {
			out.Partial = append(out.Partial, g)
		}
	}
	return out
}

func exits(a, b *input) Exits {
	items := []audit.Exclusion{}
	for _, x := range b.audit.Excluded {
		if _, found := slices.BinarySearch(a.model.Keys, x.Key); found {
			items = append(items, x)
		}
	}
	return Exits{items, groupChanges(a, "time", items), groupChanges(a, "product", items)}
}

func Lists(runs, workspace string, q ListsRequest) (*ListsTable, error) {
	if q.By != "product" && q.By != "time" {
		return nil, fail("precondition", "request.by")
	}
	xs, e := load(runs, workspace, []string{q.A, q.B}, ListsSchema)
	if e != nil {
		return nil, e
	}
	h, e := header(ListsSchema, q, q.Tolerance, xs)
	if e != nil {
		return nil, e
	}
	a, b := xs[0], xs[1]
	if d := prerequisites(a, b, false); len(d) > 0 {
		return nil, fail("precondition", d...)
	}
	flag := "--products"
	if slices.Contains(changed(a, b), "--sample") {
		flag = "--sample"
	}
	if d := switches(a, b, flag); len(d) > 0 {
		return nil, fail("precondition", d...)
	}
	if e := sampleMismatch(xs); e != nil {
		return nil, e
	}
	if a.Status != OK || b.Status != OK {
		return &ListsTable{Header: h, Status: Invalid}, nil
	}
	left, right := grouped(a, q.By), grouped(b, q.By)
	var common, exited, entered []string
	union := names(left, right)
	for _, name := range union {
		switch {
		case left[name] == nil:
			entered = append(entered, name)
		case right[name] == nil:
			exited = append(exited, name)
		default:
			common = append(common, name)
		}
	}
	list := func(keys []string) GroupList { return GroupList{Count: len(keys), Names: append([]string{}, keys...)} }
	change := func(keys []string, from, to *input) GroupList {
		group := list(keys)
		x := exits(from, to)
		g := x.Products
		if q.By == "time" {
			g = x.Months
		}
		group.Whole, group.Partial, group.Items = g.Whole, g.Partial, x.Items
		return group
	}
	return &ListsTable{Header: h, Status: OK, ListResults: &ListResults{AList: list(slices.Sorted(maps.Keys(left))), BList: list(slices.Sorted(maps.Keys(right))), Common: list(common), Union: list(union), Exited: change(exited, a, b), Entered: change(entered, b, a), Estimates: []json.Number{a.model.Report.Inference.Estimate, b.model.Report.Inference.Estimate}}}, nil
}
