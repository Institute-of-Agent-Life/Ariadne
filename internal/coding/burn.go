package coding

import (
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// burning is the body of an event that takes cases out of a check set. Which
// ones is sealed like the cases themselves.
type burning struct {
	Cause        refs.Ref `json:"cause"`
	SealedSHA256 string   `json:"sealed_sha256"`
}

type burnt struct {
	Salt  string   `json:"salt"`
	Items []string `json:"items"`
}

func (r *Reader) burnt(e Event) ([]string, error) {
	var x burning
	if err := fs.Decode(e.Body, &x); err != nil {
		return nil, err
	}
	var list burnt
	err := r.reveal(x.SealedSHA256, &list)
	return list.Items, err
}

// Burn makes sure that no check set loses its independence unnoticed when
// something is made from records, such as a rule. Without a confirmation it
// refuses, and does not say which set or record it is about.
func (r *Reader) Burn(tx *refs.Tx, from []refs.Ref, cause refs.Ref, accept bool) error {
	u := &used{}
	if err := r.pointed(from, u); err != nil {
		return err
	}
	return r.burn(tx, u.origins, cause, accept)
}

func (r *Reader) burn(tx *refs.Tx, fresh []origin, cause refs.Ref, accept bool) error {
	if len(fresh) == 0 {
		return nil
	}
	u, err := r.used("")
	if err != nil {
		return err
	}
	lost, err := r.lost(u, fresh, true)
	if err != nil || len(lost) == 0 {
		return err
	}
	if !accept {
		reasons := []string{"check_set_independence"}
		if slices.ContainsFunc(u.sets, func(d *drawn) bool { return d.set.Role == Check && d.Time.Rule == "disjoint" }) &&
			slices.ContainsFunc(fresh, func(o origin) bool { return o.item == nil || o.item.EventAt == nil }) {
			reasons = append(reasons, timeMissing) // which counts as too close to everything
		}
		return refuse(reasons...)
	}
	for _, d := range u.sets {
		if items := lost[d.id]; len(items) > 0 {
			if err = r.take(tx, d, items, cause); err != nil {
				return err
			}
			if d.opened > 0 {
				if err = r.handOver(tx, d, items); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// lost finds the cases of each check set that are not independent of some
// records any more, without those that it has lost before.
func (r *Reader) lost(u *used, fresh []origin, timed bool) (map[string][]string, error) {
	out := map[string][]string{}
	if !slices.ContainsFunc(u.sets, func(d *drawn) bool { return d.set.Role == Check }) {
		return out, nil
	}
	g, err := r.groups(append(slices.Clone(u.origins), fresh...), nil)
	if err != nil {
		return nil, err
	}
	groups := map[int]bool{}
	for _, o := range fresh {
		groups[g.of(o.record)] = true
	}
	for _, d := range u.sets {
		if d.set.Role != Check {
			continue
		}
		for _, c := range d.Items {
			x := d.frame.at[c.Item]
			close := timed && d.Time.Rule == "disjoint" &&
				slices.ContainsFunc(fresh, func(o origin) bool { return spanOf([]*Item{o.item}).touches(x, d.Time.GapDays) })
			if !d.burned[c.Item] && (close || groups[g.of(x.Record)]) {
				out[d.id] = append(out[d.id], c.Item)
			}
		}
	}
	return out, nil
}

func (r *Reader) take(tx *refs.Tx, d *drawn, items []string, cause refs.Ref) error {
	sha, err := r.store.hide(r.Study, burnt{r.store.salt(), items})
	if err != nil {
		return err
	}
	return r.append(tx, d.set.Dataset, &d.ref, Act{Type: BurnedEvent, Body: body(burning{cause, sha})})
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
	return r.append(tx, from.set.Dataset, &o.Ref, Act{Type: OpenedEvent, Body: body(opening{o.Ref.SHA256})})
}

// recheck compares a check set with development once more before it is opened,
// since records that came later can connect the two. Then it hands over what the
// set has lost until now.
func (r *Reader) recheck(tx *refs.Tx, d *drawn) error {
	u, err := r.used("")
	if err != nil {
		return err
	}
	mine := slices.DeleteFunc(slices.Clone(u.origins), func(o origin) bool {
		return o.set != "" && slices.ContainsFunc(u.sets, func(x *drawn) bool { return x.id == o.set && x.set.Role == Check })
	})
	lost, err := r.lost(u, mine, false)
	if err != nil {
		return err
	}
	items := lost[d.id]
	if len(items) > 0 {
		if err = r.take(tx, d, items, d.ref); err != nil {
			return err
		}
	}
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
