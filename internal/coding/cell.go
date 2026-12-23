package coding

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
)

// Making is one draw of a set. A draft that was drawn anew has had several.
type Making struct {
	Set        string `json:"set"`
	DrawSHA256 string `json:"draw_sha256"`
}

// Cell is a part of what could be drawn. Items are in one cell if they stand
// alike in this draw and in the draw of every set that was closed then: they
// belong to the same strata, or the dataset of that set lacks both. How they
// stood in that draw depends on the sets that were closed at that time, so
// these count as well.
type Cell struct {
	Stratum string     `json:"stratum"`
	Beside  [][]string `json:"beside"` // the strata of their records in each draw beside this one
	Size    int        `json:"size"`
	Kept    string     `json:"kept"` // the item that was set aside
}

// keep sets one item of each cell aside before anything is drawn. A closed case
// could change places with the item that was kept of its cell, and everything
// that anybody can see would be the same. So no result tells that the case is a
// closed one, not even to somebody who knows the strata of all sets. A cell of
// which closed cases left nothing has no such item, and the draw is refused.
// Cases that were certain to be drawn do not count as lacking: the names and
// numbers of the strata and the dataset told as much when their set was sealed.
//
// There are three limits. A refusal tells that a closed set has to do with it.
// Nobody adds up what several draws tell together. And who knows besides which
// items are of one account, alike or close in time can conclude more.
func (d *Draw) keep(free, lacking []*Item, home func(*Item) string, beside []func(*Item) []string) (map[string]*Cell, error) {
	cells, in := map[string]*Cell{}, map[string][]*Item{}
	key := func(x *Item) string {
		c := Cell{Stratum: home(x), Beside: [][]string{}}
		for _, strata := range beside {
			c.Beside = append(c.Beside, strata(x))
		}
		k := string(body(c))
		if cells[k] == nil {
			cells[k] = &c
		}
		return k
	}
	for _, x := range free {
		k := key(x)
		in[k] = append(in[k], x)
	}
	for _, x := range lacking {
		if len(in[key(x)]) == 0 {
			return nil, refuse(tooFew)
		}
	}
	of := map[string]*Cell{}
	for n, k := range slices.Sorted(maps.Keys(cells)) {
		c := cells[k]
		c.Size = len(in[k])
		c.Kept = in[k][permutation(d.Seed, -1-n, c.Size)[0]].ID
		d.Cells = append(d.Cells, *c)
		for _, x := range in[k] {
			of[x.ID] = c
		}
	}
	return of, nil
}

// beside lists the draws that closed sets come from, and those that were beside
// these.
func (r *Reader) beside(u *used) ([]Making, error) {
	out := []Making{}
	for _, d := range u.sets {
		if !d.dark() {
			continue
		}
		for _, sha := range d.made {
			x, err := reveal[Draw](r, sha)
			if err != nil {
				return nil, err
			}
			out = append(append(out, Making{d.id, sha}), x.Beside...)
		}
	}
	slices.SortFunc(out, func(a, b Making) int {
		return cmp.Or(strings.Compare(a.Set, b.Set), strings.Compare(a.DrawSHA256, b.DrawSHA256))
	})
	return slices.Compact(out), nil
}

// standing says to which strata of a draw the items of a record belonged. It
// names none if the draw could never have had them.
func (r *Reader) standing(m Making) (func(*Item) []string, error) {
	d, err := r.drawn(m.Set)
	if err != nil {
		return nil, err
	}
	x, err := reveal[Draw](r, m.DrawSHA256)
	if err != nil {
		return nil, err
	}
	strata := []Stratum{}
	for _, s := range x.Strata {
		strata = append(strata, s.Stratum)
	}
	home := homes(strata)
	return func(i *Item) []string {
		out := []string{}
		for _, y := range d.frame.of[i.Record] {
			if y.judgeable() == "" {
				id, _ := home(y)
				out = append(out, id)
			}
		}
		slices.Sort(out)
		return out
	}, nil
}

// homes returns the stratum that an item belongs to, which is the first one that
// it fits, and the later ones that it fits too.
func homes(strata []Stratum) func(*Item) (string, []string) {
	items, words := make([]map[string]bool, len(strata)), make([][]string, len(strata))
	for h, s := range strata {
		items[h] = map[string]bool{}
		for _, item := range s.Rule.Items {
			items[h][item] = true
		}
		for _, w := range s.Rule.ContainsAny {
			words[h] = append(words[h], rawdata.Norm(w))
		}
	}
	return func(x *Item) (string, []string) {
		home, also, text := other, []string{}, ""
		if slices.ContainsFunc(words, func(list []string) bool { return len(list) > 0 }) {
			text = rawdata.Norm(x.Text)
		}
		for h, s := range strata {
			fits := len(items[h]) == 0 || items[h][x.ID]
			fits = fits && (len(words[h]) == 0 || slices.ContainsFunc(words[h], func(w string) bool { return strings.Contains(text, w) }))
			for column, values := range s.Rule.Fields {
				fits = fits && slices.Contains(values, x.column(column))
			}
			if fits && home == other {
				home = s.ID
			} else if fits {
				also = append(also, s.ID)
			}
		}
		return home, also
	}
}
