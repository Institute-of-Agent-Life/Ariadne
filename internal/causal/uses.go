package causal

import (
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Uses finds everything that rests on some passages or claims, directly or
// through a variable, a measure or a model. The library asks while it holds both
// locks of the study and has no view to pass on, so this reads the published
// files, whose places it has to know.
func (s *Store) Uses(study refs.Study, of []refs.Ref) ([]library.Use, error) {
	d := disk{s.Journal.Root, study}
	out := []library.Use{}
	use := func(user refs.Ref, element string, rests []refs.Ref) {
		for _, x := range of {
			if slices.ContainsFunc(rests, func(y refs.Ref) bool {
				return x == y || x.Kind == "claim" && y.Kind == x.Kind && y.ID == x.ID && y.Study == x.Study
			}) {
				u := library.Use{User: user, Element: element, Of: x}
				if !slices.Contains(out, u) {
					out = append(out, u)
				}
			}
		}
	}
	err := errors.Join(
		each(d, "construct", func(ref refs.Ref, x Construct) error { use(ref, "", x.rests()); return nil }),
		each(d, "measure", func(ref refs.Ref, x Measure) error {
			rests, err := d.measure(x)
			use(ref, "", rests)
			return err
		}),
		each(d, "model", func(ref refs.Ref, m Model) error {
			for id, list := range m.evidence() {
				use(ref, id, claimsOf(list))
			}
			for _, n := range m.Nodes {
				rests, err := d.node(n)
				if err != nil {
					return err
				}
				use(ref, n.ID, rests)
			}
			return nil
		}),
		each(d, "fork", func(ref refs.Ref, f Fork) error {
			for _, b := range f.Branches {
				rests := []refs.Ref{}
				if b.OrderEvidence != nil {
					rests = append(rests, b.OrderEvidence.Passage)
				}
				m, err := stored[Model](d, b.Model)
				if err != nil {
					return err
				}
				more, err := d.parts(m, f.Mediators)
				if err != nil {
					return err
				}
				use(ref, b.ID, append(rests, more...))
			}
			return nil
		}),
		each(d, "experiment", func(ref refs.Ref, x Experiment) error {
			rests := []refs.Ref{}
			for _, v := range []Verdict{x.Rule.Discriminant, x.Rule.OrderEvidence} {
				if v.Basis != nil {
					rests = append(rests, *v.Basis)
				}
			}
			for _, r := range x.Measures {
				m, err := stored[Measure](d, r)
				if err != nil {
					return err
				}
				more, err := d.measure(m)
				if err != nil {
					return err
				}
				rests = append(rests, more...)
			}
			m, err := stored[Model](d, x.Model)
			if err != nil {
				return err
			}
			more, err := d.parts(m, x.elements())
			use(ref, "", append(rests, more...))
			return err
		}))
	slices.SortFunc(out, func(a, b library.Use) int {
		return strings.Compare(refText(a.User)+a.Element+refText(a.Of), refText(b.User)+b.Element+refText(b.Of))
	})
	return out, err
}

func claimsOf(list []Evidence) (out []refs.Ref) {
	for _, e := range list {
		out = append(out, e.Claim)
	}
	return out
}

func (c Construct) rests() []refs.Ref {
	claims, passages := entry{Construct: c}.sources()
	return append(claims, passages...)
}

type disk struct {
	root  *os.Root
	study refs.Study
}

func (d disk) dir(kind string) string {
	switch kind {
	case "construct", "measure":
		return path.Join("dictionary", d.study.Dir(), kind+"s")
	}
	return path.Join(kind+"s", d.study.Dir())
}

func (d disk) read(ref refs.Ref, x any) (string, error) {
	b, err := d.root.ReadFile(path.Join(d.dir(ref.Kind), ref.ID, "v"+strconv.Itoa(ref.Version)+".json"))
	if err == nil && fs.Decode(b, x) != nil {
		err = refs.ErrDamaged
	}
	return fs.Hash(b), err
}

func stored[T any](d disk, ref refs.Ref) (x T, err error) {
	sha, err := d.read(ref, &x)
	if err == nil && sha != ref.SHA256 {
		err = refs.ErrDamaged
	}
	return x, err
}

// each reads the last version of every object of a kind.
func each[T any](d disk, kind string, fn func(refs.Ref, T) error) error {
	ids, err := d.names(d.dir(kind))
	if err != nil {
		return err
	}
	for _, id := range ids {
		files, err := d.names(path.Join(d.dir(kind), id))
		if err != nil {
			return err
		}
		ref := refs.Ref{Study: d.study, Kind: kind, ID: id}
		for _, f := range files {
			if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(f, "v"), ".json")); err == nil {
				ref.Version = max(ref.Version, n)
			}
		}
		if ref.Version == 0 {
			continue
		}
		var x T
		if ref.SHA256, err = d.read(ref, &x); err != nil {
			return err
		}
		if err = fn(ref, x); err != nil {
			return err
		}
	}
	return nil
}

func (d disk) names(dir string) ([]string, error) {
	out, err := fs.Names(d.root, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return slices.DeleteFunc(out, func(n string) bool { return strings.HasPrefix(n, ".") }), err
}

func (d disk) measure(m Measure) ([]refs.Ref, error) {
	c, err := stored[Construct](d, m.Construct)
	_, passages := entry{Measure: &m}.sources()
	return append(passages, c.rests()...), err
}

func (d disk) node(n Node) ([]refs.Ref, error) {
	if n.Measure == nil {
		c, err := stored[Construct](d, n.Construct)
		return c.rests(), err
	}
	m, err := stored[Measure](d, *n.Measure)
	if err != nil {
		return nil, err
	}
	return d.measure(m)
}

// parts lists what some elements of a model rest on, with their ends.
func (d disk) parts(m Model, elements []string) ([]refs.Ref, error) {
	out, all := []refs.Ref{}, m.evidence()
	nodes := []string{}
	for _, id := range elements {
		out = append(out, claimsOf(all[id])...)
		if e := m.edge(id); e != nil {
			nodes = append(nodes, e.From, e.To)
		}
		if w := m.moderation(id); w != nil {
			nodes = append(nodes, w.Moderator)
		}
		nodes = append(nodes, id)
	}
	for _, id := range nodes {
		if n := m.node(id); n != nil {
			rests, err := d.node(*n)
			if err != nil {
				return nil, err
			}
			out = append(out, rests...)
		}
	}
	return out, nil
}

var _ library.ImpactSource = (*Store)(nil)
