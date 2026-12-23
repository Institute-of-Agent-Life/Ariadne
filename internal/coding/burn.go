package coding

import (
	"slices"
	"strconv"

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
	Lost map[string]Loss `json:"lost"` // by the id of the set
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
	// A set was drawn with what development had used before in mind, and may have
	// cases on both sides of it.
	before := map[string]bool{}
	for _, o := range u.origins {
		if o.by == nil || o.by.set.Role != Check {
			before[o.record] = true
		}
	}
	recent := slices.DeleteFunc(slices.Clone(fresh), func(o origin) bool { return before[o.record] })
	lost := map[string]Loss{}
	for _, d := range checks {
		if x := d.loss(g, fresh, recent, cause); x.Time || len(x.Items) > 0 {
			lost[d.id] = x
		}
	}
	if len(lost) == 0 {
		return nil
	}
	if !accept {
		reasons := []string{"check_set_independence"}
		if slices.ContainsFunc(checks, func(d *drawn) bool { return d.Time.Rule == "disjoint" }) &&
			slices.ContainsFunc(recent, func(o origin) bool { return o.item == nil || o.item.EventAt == nil }) {
			reasons = append(reasons, timeMissing) // which counts as too close to everything
		}
		return refuse(reasons...)
	}
	if err = r.take(tx, checks, lost); err != nil {
		return err
	}
	for _, d := range checks {
		if x := lost[d.id]; d.opened > 0 && len(x.Items) > 0 {
			if err = r.handOver(tx, d, x.Items); err != nil {
				return err
			}
		}
	}
	return nil
}

// loss finds the cases that are not independent of some records any more,
// without those that were lost before. Of the recent records the time counts
// too.
func (d *drawn) loss(g *groups, from, recent []origin, cause refs.Ref) Loss {
	out, taught := Loss{Cause: cause, Items: []string{}}, map[int]bool{}
	for _, o := range from {
		taught[g.of(o.record)] = true
	}
	if d.Time.Rule != "disjoint" {
		recent = nil
	}
	whole := d.span()
	for _, o := range recent {
		out.Time = out.Time || d.isolated && whole.touches(o.item, d.Time.GapDays)
	}
	for _, c := range d.Items {
		x := d.frame.at[c.Item]
		close := func(o origin) bool { return spanOf([]*Item{o.item}).touches(x, d.Time.GapDays) }
		if !d.burned[c.Item] && (taught[g.of(x.Record)] || slices.ContainsFunc(recent, close)) {
			out.Items = append(out.Items, c.Item)
		}
	}
	return out
}

func (r *Reader) take(tx *refs.Tx, from []*drawn, lost map[string]Loss) error {
	sha, err := r.store.hide(r.Study, burnt{r.store.salt(), lost})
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

// handOver makes the cases that an opened check set lost a set for development.
func (r *Reader) handOver(tx *refs.Tx, from *drawn, items []string) error {
	x := &Draw{Time: TimeRule{Rule: "none"}, Strata: []Sized{}, Excluded: []Exclusion{}, Items: []Chosen{}, Against: []string{},
		Seed: r.store.random(), OrderSeed: r.store.random()}
	for _, item := range items {
		x.Items = append(x.Items, Chosen{Item: item, Matched: []string{}, Via: Burned})
	}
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
// set has lost until now. A check set that is still closed is left out: nobody
// has learned from it yet, and a loss would tell which case it has. It loses
// what the two have in common when it is opened itself.
func (r *Reader) recheck(tx *refs.Tx, d *drawn) error {
	u, err := r.used(d.id)
	if err != nil {
		return err
	}
	others := slices.DeleteFunc(u.origins, func(o origin) bool { return o.by != nil && o.by.set.Role == Check && o.by.opened == 0 })
	g, err := r.groups(others, d.frame)
	if err != nil {
		return err
	}
	lost := d.loss(g, others, nil, d.ref)
	if len(lost.Items) > 0 {
		if err = r.take(tx, []*drawn{d}, map[string]Loss{d.id: lost}); err != nil {
			return err
		}
	}
	items := lost.Items
	for _, c := range d.Items {
		if d.burned[c.Item] {
			items = append(items, c.Item)
		}
	}
	if len(items) == 0 {
		return nil
	}
	slices.Sort(items)
	return r.handOver(tx, d, items)
}
