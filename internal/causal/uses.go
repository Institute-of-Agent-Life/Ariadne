package causal

import (
	"encoding/json"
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

// Uses finds everything that rests on some passages, claims or measurements,
// directly or through a variable, a measure or a model. The library names every
// affected version of a claim, so another version is not one of them. It asks
// while it holds both locks of the study and has no view to pass on, so this
// reads the published files, whose places it has to know.
func (s *Store) Uses(study refs.Study, of []refs.Ref) ([]library.Use, error) {
	d := disk{s.Journal.Root, study}
	verdicts := func(x Experiment) (out []refs.Ref) {
		for _, v := range []Verdict{x.Rule.Discriminant, x.Rule.OrderEvidence} {
			if v.Basis != nil {
				out = append(out, *v.Basis)
			}
		}
		return out
	}
	out := []library.Use{}
	use := func(user refs.Ref, element string, rests []refs.Ref) {
		for _, x := range of {
			u := library.Use{User: user, Element: element, Of: x}
			if slices.Contains(rests, x) && !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	err := errors.Join(
		each(d, "construct", func(ref refs.Ref, x Construct) error { use(ref, "", x.rests()); return nil }),
		each(d, "measure", func(ref refs.Ref, x Measure) error {
			rests, err := x.rests(d)
			use(ref, "", rests)
			return err
		}),
		each(d, "model", func(ref refs.Ref, m Model) error {
			all, err := m.rests(d)
			for id, rests := range all {
				use(ref, id, rests)
			}
			return err
		}),
		each(d, "fork", func(ref refs.Ref, f Fork) error {
			for _, b := range f.Branches {
				rests := []refs.Ref{}
				if b.OrderEvidence != nil {
					rests = append(rests, b.OrderEvidence.Passage)
				}
				more, err := parts(d, b.Model, f.Mediators)
				if err != nil {
					return err
				}
				use(ref, b.ID, append(rests, more...))
			}
			return nil
		}),
		each(d, "experiment", func(ref refs.Ref, x Experiment) error {
			rests := verdicts(x)
			for _, r := range x.Measures {
				m, err := load[Measure](d, "measure", r)
				if err != nil {
					return err
				}
				more, err := m.rests(d)
				if err != nil {
					return err
				}
				rests = append(rests, more...)
			}
			more, err := parts(d, x.Model, x.elements())
			use(ref, "", append(rests, more...))
			return err
		}),
		d.coded(use))
	slices.SortFunc(out, func(a, b library.Use) int {
		return strings.Compare(refText(a.User)+a.Element+refText(a.Of), refText(b.User)+b.Element+refText(b.Of))
	})
	return out, err
}

// What an object rests on is written here once. The search above and the preview
// of a change go by the same lists.
func (c Construct) rests() (out []refs.Ref) {
	if c.Definition != nil && c.Definition.Passage != nil {
		out = append(out, *c.Definition.Passage)
	}
	return append(out, claimsOf(c.Evidence)...)
}

func (m Measure) rests(r refs.Resolver) ([]refs.Ref, error) {
	c, err := load[Construct](r, "construct", m.Construct)
	out := c.rests()
	if m.Scale != nil && m.Scale.Passage != nil {
		out = append(out, *m.Scale.Passage)
	}
	return out, err
}

// rests follows a variable to its construct, and to the version of the construct
// that its measure was made for, which can be another one.
func (n Node) rests(r refs.Resolver) ([]refs.Ref, error) {
	c, err := load[Construct](r, "construct", n.Construct)
	if err != nil || n.Measure == nil {
		return c.rests(), err
	}
	m, err := load[Measure](r, "measure", *n.Measure)
	if err != nil {
		return nil, err
	}
	more, err := m.rests(r)
	return append(c.rests(), more...), err
}

// rests lists the literature by element.
func (m Model) rests(r refs.Resolver) (map[string][]refs.Ref, error) {
	out := map[string][]refs.Ref{}
	for id, list := range m.evidence() {
		out[id] = claimsOf(list)
	}
	for _, n := range m.Nodes {
		rests, err := n.rests(r)
		if err != nil {
			return nil, err
		}
		out[n.ID] = rests
	}
	return out, nil
}

func claimsOf(list []Evidence) (out []refs.Ref) {
	for _, e := range list {
		out = append(out, e.Claim)
	}
	return out
}

// parts lists what some elements of a model rest on.
func parts(r refs.Resolver, model refs.Ref, elements []string) (out []refs.Ref, err error) {
	m, err := load[Model](r, "model", model)
	if err != nil {
		return nil, err
	}
	all, err := m.rests(r)
	for _, id := range m.needs(elements...) {
		out = append(out, all[id]...)
	}
	return out, err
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

func (d disk) read(ref refs.Ref) (refs.Object, error) {
	b, err := d.root.ReadFile(path.Join(d.dir(ref.Kind), ref.ID, "v"+strconv.Itoa(ref.Version)+".json"))
	ref.SHA256 = fs.Hash(b)
	return refs.Object{Ref: ref, Content: b}, err
}

func (d disk) Resolve(ref refs.Ref) (refs.Object, error) {
	o, err := d.read(ref)
	if err == nil && o.Ref != ref {
		err = refs.ErrDamaged
	}
	return o, err
}

// schemas are what the content of each kind says that it is.
var schemas = map[string]string{"construct": "ariadne.construct/v1", "measure": "ariadne.measure/v1", "model": "ariadne.model/v1",
	"fork": "ariadne.fork/v1", "experiment": "ariadne.experiment-draft/v1"}

// each reads the last version of every object of a kind. One that cannot be read keeps
// nobody from seeing the others, and its error comes with those of all. No write leaves a
// folder without a version, so one like that has lost what it had.
func each[T any](d disk, kind string, fn func(refs.Ref, T) error) error {
	ids, err := d.names(d.dir(kind))
	if err != nil {
		return err
	}
	last := func(id string) error {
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
			return refs.ErrDamaged
		}
		o, err := d.read(ref)
		if err != nil {
			return err
		}
		x, err := refs.Read[T](o)
		if err != nil {
			return errors.Join(refs.ErrDamaged, err)
		}
		var is struct {
			Schema string `json:"schema"`
		}
		if err = json.Unmarshal(o.Content, &is); err != nil || is.Schema != schemas[kind] {
			return errors.Join(refs.ErrDamaged, err)
		}
		return fn(o.Ref, x)
	}
	all := []error{}
	for _, id := range ids {
		all = append(all, last(id))
	}
	return errors.Join(all...)
}

func (d disk) names(dir string) ([]string, error) {
	out, err := fs.Names(d.root, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return slices.DeleteFunc(out, func(n string) bool { return strings.HasPrefix(n, ".") }), err
}

var _ library.ImpactSource = (*Store)(nil)
