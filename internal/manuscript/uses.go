package manuscript

import (
	"cmp"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Uses finds the sentences that rest on some objects, in every paper that may
// cite the study. User is the sentence in its newest version, and Element the
// assertion or the number in it. It may be called with any lock held, so it takes
// none and reads what is published.
func (s *Store) Uses(study refs.Study, of []refs.Ref) ([]library.Use, error) {
	out := []library.Use{}
	homes, err := s.disk().list("papers")
	if err != nil {
		return nil, err
	}
	for _, dir := range homes {
		id, kind, ok := strings.Cut(dir, "@")
		home := refs.Study{ID: id, Synthetic: kind == "synthetic"}
		if !ok || home.Dir() != dir || home.Synthetic != study.Synthetic {
			continue
		}
		papers, err := s.disk().list(path.Join("papers", dir))
		if err != nil {
			return nil, err
		}
		for _, paper := range papers {
			if slices.Contains(reserved, paper) {
				continue
			}
			d, err := s.published(home, paper)
			if err != nil {
				return nil, err
			}
			if err = d.uses(of, &out); err != nil {
				return nil, err
			}
		}
	}
	slices.SortFunc(out, func(a, b library.Use) int {
		return cmp.Or(strings.Compare(refText(a.User), refText(b.User)), strings.Compare(a.Element, b.Element), strings.Compare(refText(a.Of), refText(b.Of)))
	})
	return out, nil
}

func refText(r refs.Ref) string { b, _ := json.Marshal(r); return string(b) }

// published is the desk of a paper without its lock.
func (s *Store) published(study refs.Study, paper string) (*desk, error) {
	d, files := s.empty(study, paper), s.disk()
	all, err := files.latest(study, func() ([]refs.Ref, error) {
		out := []refs.Ref{}
		add := func(kind, id string) error {
			list, err := files.versions(study, kind, id)
			out = append(out, list...)
			return err
		}
		if err := add("paper", paper); err != nil {
			return nil, err
		}
		for _, kind := range members {
			top := path.Dir(files.dir(study, kind, paper+"/x"))
			ids, err := files.list(top)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				sent, err := files.list(path.Join(top, id, "incoming"))
				if err = errors.Join(err, add(kind, paper+"/"+id)); err != nil {
					return nil, err
				}
				for _, x := range sent {
					if err = add(kind, paper+"/"+id+"@"+x); err != nil {
						return nil, err
					}
				}
			}
		}
		return out, nil
	})
	for _, o := range all {
		err = errors.Join(err, d.lay(o))
	}
	return d, err
}

func (d *desk) uses(of []refs.Ref, out *[]library.Use) error {
	// Rests holds everything that stands behind the use as well.
	add := func(a Anchor, user refs.Ref, element string, rests []refs.Ref, err error) error {
		if err != nil {
			return err
		}
		for _, x := range of {
			if !slices.Contains(rests, x) {
				continue
			}
			places, err := d.now(a)
			if err != nil {
				return err
			}
			users := []refs.Ref{}
			for _, p := range places {
				if p.Figure == "" {
					users = append(users, d.texts[d.head(a.Document)].ofSentence(p.Sentence))
				}
			}
			if len(users) == 0 {
				users = append(users, user) // it stands in no sentence now
			}
			for _, by := range users {
				if u := (library.Use{User: by, Element: element, Of: x}); !slices.Contains(*out, u) {
					*out = append(*out, u)
				}
			}
		}
		return nil
	}
	result := func(a Anchor, user refs.Ref, element string, of ...refs.Ref) error {
		rests, err := d.closure(of...)
		return add(a, user, element, rests, err)
	}
	for _, c := range d.claims {
		if c.Is.Result != nil {
			if err := result(c.Is.Anchor, c.Ref, "", c.Is.Result.Ref); err != nil {
				return err
			}
		}
		for _, a := range c.Is.Assertions {
			for _, e := range a.Evidence {
				rests, err := d.rests(e)
				if err = add(c.Is.at(a), c.Ref, a.ID, rests, err); err != nil {
					return err
				}
			}
			if a.Hypothesis != nil {
				if err := result(c.Is.at(a), c.Ref, a.ID, *a.Hypothesis); err != nil {
					return err
				}
			}
		}
	}
	for _, id := range sortedKeys(d.notes) {
		n := d.notes[id]
		for _, b := range n.Is.Numbers {
			if err := result(b.Anchor, n.Ref, b.ID, b.Value.refs()...); err != nil {
				return err
			}
		}
		for _, m := range n.Is.Margins {
			if m.Result != nil {
				if err := result(m.Anchor, n.Ref, m.ID, m.Result.Ref); err != nil {
					return err
				}
			}
			if m.Claim == nil {
				continue
			}
			c, err := load[Claim](d.disk(), "paper_claim", *m.Claim)
			if err != nil {
				return err
			}
			if c.Result != nil {
				if err := result(m.Anchor, n.Ref, m.ID, c.Result.Ref); err != nil {
					return err
				}
			}
			for _, a := range c.Assertions {
				for _, e := range a.Evidence {
					rests, err := d.rests(e)
					if err = add(m.Anchor, n.Ref, m.ID, rests, err); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, m := range d.mentions {
		state, a, _, err := d.mention(m)
		if err != nil {
			return err
		}
		if state == Settled {
			if err = result(a, m.Ref, m.Is.Bound.Assertion, m.Is.Bound.Result.Ref); err != nil {
				return err
			}
		}
	}
	return nil
}

var (
	_ library.ImpactSource = (*Store)(nil)
	_ refs.Resolver        = (*Store)(nil)
)
