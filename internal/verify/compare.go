package verify

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Target names a version of a protocol, or of a revision.
type Target struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// Side is one protocol beside others, with its own phase and its own history of
// what was seen.
type Side struct {
	Target
	Phase        string        `json:"phase"`
	Independence string        `json:"independence"`
	Shown        []string      `json:"shown"` // arms whose results may be seen
	Views        []Affected    `json:"views"`
	Risks        []design.Note `json:"risks"`
}

// Dimension is one thing that protocols can differ in. Same says that they do
// not.
type Dimension struct {
	Name   string            `json:"name"`
	Values []json.RawMessage `json:"values"`
	Same   bool              `json:"same"`
}

type Comparison struct {
	Sides      []Side      `json:"sides"`
	Dimensions []Dimension `json:"dimensions"`
}

// Compare sets protocols side by side. What was seen of one counts for another
// only as far as their content overlaps.
func (s *Store) Compare(study refs.Study, list []Target) (Comparison, error) {
	if len(list) < 2 {
		return Comparison{}, invalid("ids")
	}
	return answer(s, study, func(o *op) (Comparison, error) {
		out := Comparison{Sides: []Side{}, Dimensions: []Dimension{}}
		rows := map[string][]json.RawMessage{}
		for _, t := range list {
			x, err := o.state(t.ID, t.Version)
			if err != nil {
				return Comparison{}, err
			}
			p, err := o.page(x)
			if err != nil {
				return Comparison{}, err
			}
			side := Side{Target: t, Phase: p.Phase, Independence: p.Eligibility.Independence, Shown: []string{}, Views: p.Eligibility.Affected, Risks: []design.Note{}}
			if x.phase == Revealed {
				for _, a := range x.arms {
					side.Shown = append(side.Shown, a.id)
				}
			}
			if slices.ContainsFunc(side.Views, func(a Affected) bool { return a.Exposure > 0 }) {
				side.Risks = append(side.Risks, note("shared_exposure"))
			}
			out.Sides = append(out.Sides, side)
			if err = o.dimensions(p, x.p, rows); err != nil {
				return Comparison{}, err
			}
		}
		for _, name := range dimensions {
			d := Dimension{name, rows[name], true}
			for _, v := range d.Values {
				d.Same = d.Same && string(v) == string(d.Values[0])
			}
			out.Dimensions = append(out.Dimensions, d)
		}
		return out, nil
	})
}

var dimensions = []string{"hypothesis", "data", "sample", "definitions", "model", "test"}

// dimensions adds what one protocol says about each of them, from what may be
// seen of it. Who was assigned to what may have been bound after the lock.
func (o *op) dimensions(page Page, p Protocol, rows map[string][]json.RawMessage) error {
	definitions, models, tests := []any{}, []any{}, []any{}
	for _, a := range p.Arms {
		if a.Analysis == nil {
			continue
		}
		x, err := o.analysis(*a.Analysis)
		if err != nil {
			return err
		}
		definitions = append(definitions, map[string]any{"measures": x.Measures, "exclusions": x.Exclusions, "missing": x.Missing})
		models = append(models, x.Decl)
		tests = append(tests, map[string]any{"primary": x.Primary, "comparisons": x.Comparisons})
	}
	shown := page.Protocol
	for i, v := range []any{shown.Hypothesis, shown.Data.Snapshot, map[string]any{"published_n": shown.Data.PublishedN, "launch": page.Launch}, definitions, models, tests} {
		b, err := refs.Canonical(v)
		if err != nil {
			return err
		}
		rows[dimensions[i]] = append(rows[dimensions[i]], b)
	}
	return nil
}

// Materials lists what each person and seat could look at.
type Materials interface {
	List(protocol refs.Ref) ([]Shared, error)
}

// Shared is one thing that a seat was given or kept. Topic is the same for all
// translations of a text. Memory says that a channel keeps it for later. Verified
// is false when nobody could check that this is all.
type Shared struct {
	Identity Identity `json:"identity"`
	Name     string   `json:"name"`
	File     string   `json:"file"`
	SHA256   string   `json:"sha256"`
	Topic    string   `json:"topic"`
	Memory   bool     `json:"memory"`
	Verified bool     `json:"verified"`
}

// Seat is one line of the list: what was visible, what was really seen, and with
// whom it shares something.
type Seat struct {
	Identity Identity     `json:"identity"`
	Visible  []Shared     `json:"visible"`
	Seen     []int        `json:"seen"`
	Shares   []Identity   `json:"shares"`
	Verified bool         `json:"verified"`
	Note     *design.Note `json:"note"`
}

// Isolation lists who could see what. A seat that nothing is known of is not
// taken for one that saw nothing.
func (s *Store) Isolation(study refs.Study, id string, version int) ([]Seat, error) {
	return answer(s, study, func(o *op) ([]Seat, error) {
		out := []Seat{}
		x, err := o.state(id, version)
		if err != nil {
			return nil, err
		}
		h, err := o.history()
		if err != nil {
			return nil, err
		}
		list, complete := []Shared{}, false
		if s.Materials != nil {
			if list, err = s.Materials.List(x.ref); err != nil {
				list = nil
			}
			complete = err == nil
		}
		who := []Identity{IdentityOf(refs.Researcher())}
		for _, r := range x.p.Reveal.Required {
			for _, seat := range r.Seats {
				who = append(who, SeatIdentity(seat))
			}
		}
		for _, m := range list {
			who = append(who, m.Identity)
		}
		for _, e := range h.exposures {
			who = append(who, e.Identity)
		}
		slices.SortFunc(who, byName)
		for _, name := range slices.Compact(who) {
			out = append(out, seat(name, list, h, complete && len(h.gaps) == 0))
		}
		return out, nil
	})
}

func byName(a, b Identity) int { return strings.Compare(a.name, b.name) }

func seat(name Identity, list []Shared, h *history, complete bool) Seat {
	out := Seat{Identity: name, Visible: []Shared{}, Seen: []int{}, Shares: []Identity{}, Verified: complete}
	for _, m := range list {
		if m.Identity != name {
			continue
		}
		out.Visible, out.Verified = append(out.Visible, m), out.Verified && m.Verified
		for _, other := range list {
			alike := m.SHA256 != "" && m.SHA256 == other.SHA256 || m.Topic != "" && m.Topic == other.Topic
			if other.Identity != name && alike && !slices.Contains(out.Shares, other.Identity) {
				out.Shares = append(out.Shares, other.Identity)
			}
		}
	}
	for _, e := range h.exposures {
		if e.Identity == name {
			_, sure := e.when()
			out.Seen, out.Verified = append(out.Seen, e.Seq), out.Verified && sure && !e.Content.Unknown
		}
	}
	out.Verified = out.Verified && len(out.Visible) > 0
	if !out.Verified {
		n := note("independence_unverified")
		out.Note = &n
	}
	slices.SortFunc(out.Shares, byName)
	return out
}
