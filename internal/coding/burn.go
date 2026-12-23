package coding

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Loss is what a check set lost when something was made from a record. With
// Time that record is from the time of the set, which is not isolated any more.
type Loss struct {
	Cause refs.Ref `json:"cause"`
	Items []string `json:"items"`
	Time  bool     `json:"time"`
}

// burning is the body of an event that takes cases out of check sets. Which set
// lost what, and why, is sealed like the cases themselves, and the event is in
// the log of each dataset that has a check set. So no single request names a
// case. Who asks for one record after another can still find out, and nothing
// here prevents that.
type burning struct {
	SealedSHA256 string `json:"sealed_sha256"`
}

type burnt struct {
	Salt string          `json:"salt"`
	Lost map[string]Loss `json:"lost"` // by the digest of the draw
}

// Burn makes sure that no check set loses its independence unnoticed when
// something is made from records, such as a rule. Without a confirmation it
// refuses, and does not say which set or record it is about. The origins of the
// rules must not have these records on account of the same change.
func (r *Reader) Burn(tx *refs.Tx, from []refs.Ref, cause refs.Ref, accept bool) error {
	if !tx.By().IsResearcher() {
		return refs.ErrIdentity
	}
	u, err := r.used("")
	if err != nil {
		return err
	}
	fresh := &used{}
	if err = r.pointed(from, fresh); err != nil {
		return err
	}
	return r.burn(tx, u, fresh.origins, cause, accept)
}

func (r *Reader) burn(tx *refs.Tx, u *used, fresh []origin, cause refs.Ref, accept bool) error {
	checks := slices.DeleteFunc(slices.Clone(u.sets), func(d *drawn) bool { return d.set.Role != Check })
	if len(fresh) == 0 || len(checks) == 0 {
		return nil
	}
	g, err := r.groups(append(slices.Clone(u.origins), fresh...), nil)
	if err != nil {
		return err
	}
	recent := map[*drawn]moments{}
	for _, d := range checks {
		if d.Time.Rule == "disjoint" {
			recent[d] = u.anew(fresh, d)
		}
	}
	// What a set loses because of its time is development too from now on, and what
	// is related to it goes along. Of a closed set only that set may learn this.
	taught := g.having(fresh)
	moved, own := maps.Clone(taught), map[*drawn]map[int]bool{}
	for _, d := range checks {
		own[d] = g.having(d.from(d.loss(g, taught, recent[d], cause).Items))
		if d.opened > 0 {
			maps.Copy(moved, own[d])
		}
	}
	lost := map[*drawn]Loss{}
	for _, d := range checks {
		maps.Copy(own[d], moved)
		if x := d.loss(g, own[d], recent[d], cause); x.Time || len(x.Items) > 0 {
			lost[d] = x
		}
	}
	if len(lost) == 0 {
		return nil
	}
	if !accept {
		reasons := []string{"check_set_independence"}
		if slices.ContainsFunc(checks, func(d *drawn) bool { return recent[d].unknown }) {
			reasons = append(reasons, timeMissing) // which counts as too close to everything
		}
		return refuse(reasons...)
	}
	if err = r.take(tx, checks, lost); err != nil {
		return err
	}
	for _, d := range checks {
		if x := lost[d]; d.opened > 0 && len(x.Items) > 0 {
			if err = r.handOver(tx, d, x.Items, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// from names cases of a set as what something is made from.
func (d *drawn) from(items []string) []origin {
	out := &used{}
	for _, item := range items {
		out.add(d.frame, d.frame.at[item], origin{reason: inOtherSet, by: d})
	}
	return out.origins
}

// loss finds the cases that are in a group which taught somebody something,
// without those that were lost before, and those that are too close to recent
// times.
func (d *drawn) loss(g *groups, taught map[int]bool, recent moments, cause refs.Ref) Loss {
	out := Loss{Cause: cause, Items: []string{}, Time: d.isolated && recent.touch(d.span(), d.Time.GapDays)}
	for _, c := range d.Items {
		x := d.frame.at[c.Item]
		if !d.burned[c.Item] && (taught[g.of(x.Record)] || recent.touch(spanOf(x.EventAt), d.Time.GapDays)) {
			out.Items = append(out.Items, c.Item)
		}
	}
	return out
}

func (r *Reader) take(tx *refs.Tx, from []*drawn, lost map[*drawn]Loss) error {
	all := burnt{r.store.salt(), map[string]Loss{}}
	for d, x := range lost {
		all.Lost[d.set.DrawSHA256] = x
	}
	sha, err := r.store.hide(r.Study, all)
	if err != nil {
		return err
	}
	told := map[string]bool{}
	for _, d := range from {
		if dataset := d.set.Dataset; !told[dataset.ID] {
			told[dataset.ID] = true
			if err = r.append(tx, dataset, nil, Act{Type: BurnedEvent, Body: body(burning{sha})}); err != nil {
				return err
			}
		}
	}
	return nil
}

// handOver makes the cases that an opened check set lost a set for development,
// those that it only has in common with another one apart.
func (r *Reader) handOver(tx *refs.Tx, from *drawn, burned, overlap []string) error {
	x := &Draw{Datasets: []string{}, Time: TimeRule{Rule: "none"}, Strata: []Sized{}, Excluded: []Exclusion{}, Items: []Chosen{}, Against: []string{}, Beside: []Making{}, Cells: []Cell{},
		Seed: r.store.random(), OrderSeed: r.store.random()}
	for via, items := range map[string][]string{Burned: burned, Overlap: overlap} {
		for _, item := range items {
			x.Items = append(x.Items, Chosen{Item: item, Matched: []string{}, Via: via})
		}
	}
	slices.SortFunc(x.Items, func(a, b Chosen) int { return strings.Compare(a.Item, b.Item) })
	l, err := r.log(from.set.Dataset)
	if err != nil {
		return err
	}
	id := "burned-" + fs.Hash([]byte(from.id + "#" + strconv.Itoa(l.Last)))[:16]
	o, err := r.putSet(tx, id, 0, Set{Role: Dev, Dataset: from.set.Dataset, State: Sealed, Origin: &from.ref}, x)
	if err != nil {
		return err
	}
	return r.disclose(tx, from.set.Dataset, o.Ref, o.Ref.SHA256)
}

// recheck compares a check set with development once more before it is opened,
// since records that came later can connect the two. Then it hands over what the
// set has lost until now, in earlier draws too, and an opened check set loses at
// once what is related to that. Nobody has learned anything yet from a check set
// that is still closed, and a loss would tell what it has. So nothing of it
// counts until it is opened itself. Of two check sets that turn out to be
// related the one that is opened later loses the cases, and the other one stays
// as it is.
func (r *Reader) recheck(tx *refs.Tx, d *drawn) error {
	u, err := r.used(d.id)
	if err != nil {
		return err
	}
	others := slices.DeleteFunc(u.origins, func(o origin) bool {
		return o.by != nil && o.by != d && o.by.set.Role == Check && o.by.opened == 0
	})
	g, err := r.groups(others, d.frame)
	if err != nil {
		return err
	}
	lost, from := map[*drawn]Loss{}, []*drawn{d}
	x := d.loss(g, g.having(others), moments{}, d.ref)
	if len(x.Items) > 0 {
		lost[d] = x
	}
	taught := g.having(slices.DeleteFunc(others, func(o origin) bool {
		return o.overlap || o.by != nil && o.by != d && o.by.set.Role == Check
	}))
	burned, overlap := slices.Collect(maps.Keys(d.burned)), []string{}
	for _, x := range d.given {
		burned = append(burned, x.ID)
	}
	for _, item := range x.Items {
		if taught[g.of(d.frame.at[item].Record)] {
			burned = append(burned, item)
		} else {
			overlap = append(overlap, item)
		}
	}
	moved := g.having(d.from(burned))
	for _, e := range u.sets {
		if e.set.Role != Check || e.opened == 0 {
			continue
		}
		if x := e.loss(g, moved, moments{}, d.ref); len(x.Items) > 0 {
			from, lost[e] = append(from, e), x
		}
	}
	if len(lost) > 0 {
		if err = r.take(tx, from, lost); err != nil {
			return err
		}
	}
	if len(burned)+len(overlap) > 0 {
		if err = r.handOver(tx, d, burned, overlap); err != nil {
			return err
		}
	}
	for _, e := range from[1:] {
		if err = r.handOver(tx, e, lost[e].Items, nil); err != nil {
			return err
		}
	}
	return nil
}
