package verify

import (
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Seals is asked about what other packages keep closed: judgments whose round is
// not opened, and sets that nobody may see yet. Code is sealed_round or
// sealed_set, and empty for what is open.
type Seals interface {
	Sealed(v *refs.View, who Identity, object refs.Ref) (code string, err error)
}

// Origins lists everything that an object was made from, down to the first.
type Origins interface {
	Of(v *refs.View, object refs.Ref) ([]refs.Ref, error)
}

const (
	Full    = "full"
	Neutral = "neutral"
	Sealed  = "sealed"
)

// Scope is how much of an object somebody may see. By says who decided that, and
// Confirm how the researcher can see it all the same.
type Scope struct {
	Mode    string   `json:"mode"`
	By      []string `json:"by"`
	Confirm *string  `json:"confirm"`
}

// Visibility decides by the object and never by the page that asks for it.
func (s *Store) Visibility(study refs.Study, by refs.Actor, object refs.Ref) (Scope, error) {
	out := Scope{Mode: Full, By: []string{}}
	if s.Seals == nil || s.Origins == nil {
		return Scope{Mode: Sealed, By: []string{"not_wired"}}, design.ErrNotWired
	}
	if object.Study != study {
		return Scope{Mode: Sealed, By: []string{}}, refs.ErrStudy
	}
	err := s.read(study, func(o *op) error {
		code, err := s.Seals.Sealed(o.View, IdentityOf(by), object)
		if err != nil {
			return err
		}
		if code != "" {
			out = Scope{Mode: Sealed, By: []string{code}}
			return nil
		}
		if out.By, err = o.closed(IdentityOf(by), object); err != nil || len(out.By) == 0 {
			return err
		}
		out.Mode = Sealed
		if by.IsResearcher() {
			peek := "peek"
			out.Mode, out.Confirm = Neutral, &peek
		}
		return nil
	})
	if err != nil {
		return Scope{Mode: Sealed, By: []string{}}, err
	}
	return out, nil
}

func object(r refs.Ref) refs.Ref { r.SHA256 = ""; return r }

// lineage is an object with all that it was made from. A digest may be missing or
// stand in for another, so it does not count.
func (o *op) lineage(r refs.Ref) ([]refs.Ref, error) {
	list, err := o.store.Origins.Of(o.View, r)
	if err != nil {
		return nil, err
	}
	out := []refs.Ref{object(r)}
	for _, x := range list {
		out = append(out, object(x))
	}
	return out, nil
}

func meet(a, b []refs.Ref) bool {
	return slices.ContainsFunc(a, func(r refs.Ref) bool { return slices.Contains(b, r) })
}

// closed names what keeps an object from one person: protocols that are not
// revealed, and snapshots that no protocol has opened.
func (o *op) closed(who Identity, r refs.Ref) ([]string, error) {
	mine, err := o.lineage(r)
	if err != nil {
		return nil, err
	}
	shown, unknown, err := o.runs(mine)
	if err != nil {
		return nil, err
	}
	h, err := o.history()
	if err != nil {
		return nil, err
	}
	// Only what the core showed to somebody opens anything for them.
	looked := func(is func(Exposure) bool) bool {
		return slices.ContainsFunc(h.exposures, func(e Exposure) bool { return e.Shown != nil && e.Identity == who && is(e) })
	}
	out, opened, held := []string{}, map[string]bool{}, map[string]bool{}
	err = o.each(func(x *state) error {
		if x.p.Data.Snapshot == nil {
			return nil
		}
		snapshot := x.p.Data.Snapshot.ID
		opened[snapshot] = opened[snapshot] || x.reveal != nil
		held[snapshot] = held[snapshot] || x.secret()
		if !x.secret() {
			return nil
		}
		for _, a := range x.arms {
			for _, u := range a.uses {
				made := []refs.Ref{{Study: o.Study, Kind: "job", ID: u.Job}}
				if slices.Contains(shown, u.Run) {
					made = append(made, refs.Ref{Study: o.Study, Kind: "run", ID: u.Run})
				}
				seen := looked(func(e Exposure) bool {
					return u.Run != "" && e.Shown.ReportSHA256 != "" && slices.Contains(e.Content.Runs, u.Run)
				})
				if meet(mine, made) && !seen {
					out = append(out, "protocol."+x.id)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	all, err := o.snapshots()
	if err != nil {
		return nil, err
	}
	for _, ref := range all {
		id := ref.ID
		if opened[id] && !held[id] {
			continue
		}
		x, err := o.snapshot(ref)
		if err != nil {
			return nil, gone(err)
		}
		theirs, err := o.lineage(x.Source)
		if err != nil {
			return nil, err
		}
		seen := looked(func(e Exposure) bool {
			return e.Content.Everything && e.Content.Snapshot != nil && e.Content.Snapshot.ID == id
		})
		if meet(mine, append(theirs, object(ref))) && !seen {
			out = append(out, "snapshot."+id)
		}
	}
	// One answer for every such run, or it would say that it is one of a protocol.
	if unknown && (r.Kind == "run" && len(out) > 0 || !slices.ContainsFunc(mine[1:], func(x refs.Ref) bool { return x.Kind != "run" })) {
		return []string{"run"}, nil
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// runs lists those runs of protocols that the core has shown to somebody. Unknown
// says that there are others too: what they are of is known only from their origins,
// and without any they may be of a run that nobody was told about.
func (o *op) runs(list []refs.Ref) (shown []string, unknown bool, err error) {
	for _, r := range list {
		if r.Kind != "run" {
			continue
		}
		u, err := o.told(r.ID)
		if err != nil {
			return nil, false, err
		}
		if u != nil {
			shown = append(shown, r.ID)
		}
		unknown = unknown || u == nil
	}
	return shown, unknown, nil
}
