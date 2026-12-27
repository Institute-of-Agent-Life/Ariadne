package groupcheck

import (
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
)

// What a product and month can be. All that hold are listed.
const (
	Treated      = "treated"
	Pre          = "pre"
	Post         = "post"
	CrossExposed = "cross_exposed" // in the windows of two events of its own
	Ambiguous    = "ambiguous"     // it has an event at its end, or the month before has
	Missing      = "missing"
)

// How far an event can be compared.
const (
	Supported = "supported"
	NoSupport = "no_support"
)

// Event is all that happened to a product in one month.
type Event struct {
	Count        int      `json:"count"`
	Observations int      `json:"observations"` // of the product inside the window
	Controls     []string `json:"controls"`
	Status       string   `json:"status"`
}

// Assignment is the picture under one way of giving an event its month. Keys are
// <product>-<YYYY-MM>.
type Assignment struct {
	Cells  map[string][]string `json:"cells"`
	Events map[string]Event    `json:"events"`
}

type Window struct {
	Pre  int `json:"pre"`
	Post int `json:"post"`
}

type Timing struct {
	Run          string `json:"run"`
	RunSHA256    string `json:"run_sha256"`
	Window       Window `json:"window"`
	MonthEndDays int    `json:"month_end_days"`
	// OutsideRange counts the units that the run observed in months that the study does
	// not declare. They have no cell, and nothing is compared with them.
	OutsideRange int `json:"units_outside_range"`
	// Current gives an event to the month that it happened in. Next gives those of the
	// last days to the month after.
	Current Assignment `json:"current"`
	Next    Assignment `json:"next"`
	Differs struct {
		Cells  []string `json:"cells"`
		Events []string `json:"events"`
	} `json:"differs"`
}

type timingDecl struct {
	Events struct {
		Path    string `json:"path"`
		ID      string `json:"id"`
		Product string `json:"product"`
		Date    string `json:"date"`
	} `json:"events"`
	Window struct {
		Pre  *int `json:"pre"`
		Post *int `json:"post"`
	} `json:"window"`
	MonthEndDays *int `json:"month_end_days"`
}

// cell is a product in a month, counted from the year zero.
type cell struct {
	product string
	month   int
}

func (c cell) String() string { return c.product + "-" + monthText(c.month) }

func monthOf(t time.Time) int { return t.Year()*12 + int(t.Month()) - 1 }
func monthText(m int) string {
	return time.Date(m/12, time.Month(m%12+1), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
}

// ReadTiming shows which months around the events of a run can be compared. It reads
// only what the run took in and shows no estimate.
func ReadTiming(runs, workspace string, study refs.Study, run, sha256 string) (*Timing, error) {
	v, err := trust.Open(runs, workspace, study, run, sha256)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	raw, err := estmodel.File(v, "support", "timing.json")
	if err != nil {
		return nil, err
	}
	var d timingDecl
	const most = 120 // months, more than any window needs
	number := func(n *int, most int) bool { return n != nil && 0 <= *n && *n <= most }
	if fs.Decode(raw, &d) != nil || !number(d.Window.Pre, most) || !number(d.Window.Post, most) || !number(d.MonthEndDays, 31) {
		return nil, unclear("timing.json")
	}
	p, err := observed(v)
	if err != nil {
		return nil, err
	}
	if err = p.declared(v); err != nil {
		return nil, err
	}
	const months = 1200 // or a slip of the pen would list cells without end
	if p.to-p.from+1 > months {
		return nil, unclear(p.source)
	}
	days, err := d.dates(v)
	if err != nil {
		return nil, err
	}
	t := &Timing{Run: run, RunSHA256: sha256, Window: Window{*d.Window.Pre, *d.Window.Post}, MonthEndDays: *d.MonthEndDays, OutsideRange: p.outside}
	t.Current, t.Next = p.assign(t, days, 0), p.assign(t, days, 1)
	t.Differs.Cells, t.Differs.Events = []string{}, []string{}
	for _, k := range sorted(t.Current.Cells) {
		if !slices.Equal(t.Current.Cells[k], t.Next.Cells[k]) {
			t.Differs.Cells = append(t.Differs.Cells, k)
		}
	}
	either := map[string]bool{}
	for _, a := range []Assignment{t.Current, t.Next} {
		for k := range a.Events {
			either[k] = true
		}
	}
	for _, k := range sorted(either) {
		x, one := t.Current.Events[k]
		y, other := t.Next.Events[k]
		if one != other || x.Count != y.Count || x.Observations != y.Observations || !slices.Equal(x.Controls, y.Controls) {
			t.Differs.Events = append(t.Differs.Events, k)
		}
	}
	return t, nil
}

func unclear(field string) error {
	return &Refusal{"timing_invalid", []string{field}, "无法读取事件时间"}
}

// dated is one event of the table.
type dated struct {
	cell
	late bool // in the last days of its month
}

func (d timingDecl) dates(v *baseline.VerifiedRun) ([]dated, error) {
	rows, err := table(v, d.Events.Path, d.Events.ID)
	if err != nil {
		return nil, err
	}
	out := []dated{}
	for _, id := range sorted(rows) {
		product := rows[id][d.Events.Product]
		day, err := time.Parse("2006-01-02", rows[id][d.Events.Date])
		if err != nil || blank(product) {
			return nil, unclear(d.Events.Path + "." + id)
		}
		last := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		out = append(out, dated{cell{product, monthOf(day)}, last-day.Day() < *d.MonthEndDays})
	}
	return out, nil
}

// panel is what the run observed, and in products and months also what it should have.
// Without any month, to is before from.
type panel struct {
	units    map[cell]int
	products map[string]bool
	from, to int
	source   string // the field that the months are from
	outside  int
}

func observed(v *baseline.VerifiedRun) (*panel, error) {
	d, err := lineage.OpenData(v)
	if err != nil {
		return nil, err
	}
	ids, err := d.Units()
	if err != nil {
		return nil, err
	}
	p := &panel{units: map[cell]int{}, products: map[string]bool{}, to: -1, source: "unit.time"}
	for _, id := range ids {
		u, err := d.Unit(id)
		if err != nil {
			return nil, err
		}
		if u.Product == nil || u.Time == nil {
			return nil, unclear(id)
		}
		at, err := time.Parse("2006-01", *u.Time)
		if err != nil {
			return nil, unclear(id)
		}
		m := monthOf(at)
		if len(p.units) == 0 {
			p.from, p.to = m, m
		}
		p.from, p.to = min(p.from, m), max(p.to, m)
		p.units[cell{*u.Product, m}]++
		p.products[*u.Product] = true
	}
	return p, nil
}

// declared adds the products and the months that the study says it is about. One that
// nobody observed is missing and does not drop out of sight, and a month that is not
// declared has no part in any comparison. A run that says nothing of them has no
// more than what it observed.
func (p *panel) declared(v *baseline.VerifiedRun) error {
	read := func(name string) ([]byte, error) {
		if !slices.ContainsFunc(v.Manifest.Files, func(f baseline.Source) bool { return f.Role == "support" && f.Path == name }) {
			return nil, nil
		}
		return estmodel.File(v, "support", name)
	}
	raw, err := read("model.json")
	if err != nil {
		return err
	}
	if raw != nil {
		d, err := studydecl.Model(raw)
		if err != nil {
			return unclear("model.json")
		}
		rows, err := table(v, d.Products.Table, d.Products.Key)
		if err != nil {
			return err
		}
		for name := range rows {
			p.products[name] = true
		}
	}
	if raw, err = read("audit.json"); err != nil || raw == nil {
		return err
	}
	d, err := studydecl.Audit(raw)
	if err != nil {
		return unclear("audit.json")
	}
	if d.Time.Format != "YYYY-MM" || len(d.Time.Range) != 2 {
		return nil
	}
	from, err := time.Parse("2006-01", d.Time.Range[0])
	to, bad := time.Parse("2006-01", d.Time.Range[1])
	p.source = "audit.json.time.range"
	if err != nil || bad != nil || to.Before(from) {
		return unclear(p.source)
	}
	p.from, p.to = monthOf(from), monthOf(to)
	for at, n := range p.units {
		if at.month < p.from || at.month > p.to {
			p.outside += n
			delete(p.units, at)
		}
	}
	return nil
}

func (p *panel) assign(t *Timing, days []dated, late int) Assignment {
	count, ambiguous := map[cell]int{}, map[cell]bool{}
	products := map[string]bool{}
	for name := range p.products {
		products[name] = true
	}
	for _, d := range days {
		products[d.product] = true
		at := d.cell
		if d.late {
			// Whichever month the event is given to, both stay unclear.
			ambiguous[d.cell], ambiguous[cell{d.product, d.month + 1}] = true, true
			at.month += late
		}
		count[at]++
	}
	a := Assignment{map[string][]string{}, map[string]Event{}}
	clean := map[cell]bool{} // observed, and touched by no event of its own
	for _, name := range sorted(products) {
		for m := p.from; m <= p.to; m++ {
			at := cell{name, m}
			own := 0
			var treated, pre, post bool
			for e := m - t.Window.Post; e <= m+t.Window.Pre; e++ {
				if count[cell{name, e}] > 0 {
					own++
					treated, pre, post = treated || e == m, pre || m < e, post || m > e
				}
			}
			flags := []string{}
			for _, x := range []struct {
				name string
				is   bool
			}{{Treated, treated}, {Pre, pre}, {Post, post}, {CrossExposed, own > 1}, {Ambiguous, ambiguous[at]}, {Missing, p.units[at] == 0}} {
				if x.is {
					flags = append(flags, x.name)
				}
			}
			a.Cells[at.String()], clean[at] = flags, len(flags) == 0
		}
	}
	for at, n := range count {
		e := Event{Count: n, Controls: []string{}, Status: NoSupport}
		from, to := at.month-t.Window.Pre, at.month+t.Window.Post
		for m := from; m <= to; m++ {
			if p.units[cell{at.product, m}] > 0 {
				e.Observations++
			}
		}
		for _, name := range sorted(products) {
			usable := name != at.product
			for m := from; usable && m <= to; m++ {
				usable = clean[cell{name, m}]
			}
			if usable {
				e.Controls, e.Status = append(e.Controls, name), Supported
			}
		}
		a.Events[at.String()] = e
	}
	return a
}
