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
			if slices.Contains(reserved, paper) || !plainID.MatchString(paper) {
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
	d := &desk{Store: s, study: study, id: paper, heads: map[string]refs.Ref{}, notes: map[string]kept[Notes]{}, texts: map[refs.Ref]*text{}}
	top := path.Join("papers", study.Dir(), paper)
	return d, errors.Join(
		parts(d, "document", top+"/documents", func(ref refs.Ref, _ Document) { d.heads[strings.TrimPrefix(ref.ID, paper+"/")] = ref }),
		parts(d, "annotation", top+"/annotations", func(ref refs.Ref, x Notes) { d.notes[strings.TrimPrefix(ref.ID, paper+"/")] = kept[Notes]{ref, x} }),
		parts(d, "paper_claim", top+"/claims", func(ref refs.Ref, x Claim) { d.claims = append(d.claims, kept[Claim]{ref, x}) }),
		parts(d, "mention", top+"/mentions", func(ref refs.Ref, x Mention) { d.mentions = append(d.mentions, kept[Mention]{ref, x}) }))
}

func parts[T any](d *desk, kind, dir string, fn func(refs.Ref, T)) error {
	ids, err := d.disk().list(dir)
	if err != nil {
		return err
	}
	take := func(ref refs.Ref, x T) error { fn(ref, x); return nil }
	for _, id := range ids {
		if err = newest(d.disk(), d.study, kind, d.id+"/"+id, path.Join(dir, id), take); err != nil {
			return err
		}
		sent, err := d.disk().list(path.Join(dir, id, "incoming"))
		if err != nil {
			return err
		}
		for _, x := range sent {
			if err = newest(d.disk(), d.study, kind, d.id+"/"+id+"@"+x, path.Join(dir, id, "incoming", x), take); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *desk) uses(of []refs.Ref, out *[]library.Use) error {
	add := func(a Anchor, user refs.Ref, element string, rests ...refs.Ref) error {
		for _, r := range rests {
			all, err := d.closure(r)
			if err != nil {
				return err
			}
			for _, x := range of {
				if !slices.Contains(all, x) {
					continue
				}
				if places, err := d.now(a); err != nil {
					return err
				} else if len(places) > 0 {
					user = d.texts[d.head(a.Document)].ofSentence(places[0].Sentence)
				}
				if u := (library.Use{User: user, Element: element, Of: x}); !slices.Contains(*out, u) {
					*out = append(*out, u)
				}
			}
		}
		return nil
	}
	for _, c := range d.claims {
		if c.Is.Result != nil {
			if err := add(c.Is.Anchor, c.Ref, "", c.Is.Result.Ref); err != nil {
				return err
			}
		}
		for _, a := range c.Is.Assertions {
			for _, e := range a.Evidence {
				if err := add(c.Is.Anchor, c.Ref, a.ID, e.Ref); err != nil {
					return err
				}
			}
			if a.Hypothesis != nil {
				if err := add(c.Is.Anchor, c.Ref, a.ID, *a.Hypothesis); err != nil {
					return err
				}
			}
		}
	}
	for _, id := range sortedKeys(d.notes) {
		n := d.notes[id]
		for _, b := range n.Is.Numbers {
			if err := add(b.Anchor, n.Ref, b.ID, b.Value.refs()...); err != nil {
				return err
			}
		}
		for _, m := range n.Is.Margins {
			if m.Result != nil {
				if err := add(m.Anchor, n.Ref, m.ID, m.Result.Ref); err != nil {
					return err
				}
			}
		}
	}
	for _, m := range d.mentions {
		state, a, err := d.mention(m)
		if err != nil {
			return err
		}
		if state == Settled {
			if err = add(a, m.Ref, m.Is.Bound.Assertion, m.Is.Bound.Result.Ref); err != nil {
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
