package tree

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Reading the library completes what an interrupted writer left. That is not for
// the tree to do, so it waits for a writer that is still at work, and otherwise
// leaves the library to its next user.
const (
	writerPause = 10 * time.Millisecond
	writerTries = 20
)

// patiently gives a writer the time to finish.
func patiently(read func() error) (e error) {
	for try := range writerTries {
		if try > 0 {
			time.Sleep(writerPause)
		}
		if e = read(); e == nil {
			return nil
		}
	}
	return e
}

func (x *reading) libraryPart() Part {
	p := Part{Source: Library}
	all, e := x.Library.Journal.Studies("start")
	if e != nil {
		p.Unreadable = e.Error()
		return p
	}
	if !slices.Contains(all, x.study) {
		return p
	}
	if e = patiently(func() error {
		open, e := x.Library.Journal.Unpublished(x.study)
		if e == nil && len(open) == 0 {
			return nil
		}
		return errors.Join(errors.New("有一次写入还没有完成"), e)
	}); e != nil {
		p.Unreadable = e.Error()
		return p
	}
	if e = x.Library.Read(x.study, func(r *library.Reader) error { x.libraryParts(&p, r); return nil }); e != nil {
		p.Unreadable = e.Error()
	}
	return p
}

func (x *reading) libraryParts(p *Part, r *library.Reader) {
	root := Key{Start, refs.Sole}
	if o, s, e := latest[library.Start](r, Start, refs.Sole); e != nil {
		p.damaged("starts", &root, e)
		p.Facts = append(p.Facts, Fact{Key: root, Problem: e.Error()})
	} else {
		p.Facts = append(p.Facts, Fact{Key: root, Label: startLabel(s), Question: s.Original, Testing: s.Original, Standing: NoEvidence, Evidence: []refs.Ref{o.Ref}})
		p.Moments = append(p.Moments, written(root, o))
	}
	x.each(p, r, Direction, func(k Key, id string) error {
		o, d, e := latest[library.Direction](r, Direction, id)
		if e != nil {
			p.Facts = append(p.Facts, Fact{Key: k, Label: id, Problem: e.Error()})
			p.Edges = append(p.Edges, Edge{k, root, DirectionOf, "directions/" + id})
			return e
		}
		x.direction(p, r, k, o, d)
		return nil
	})
	x.each(p, r, "idea", func(_ Key, id string) error {
		_, i, e := latest[library.Idea](r, "idea", id)
		if e != nil {
			return e
		}
		at := root
		if i.Anchor.Kind == Direction {
			at = Key{Direction, i.Anchor.ID}
		}
		p.Texts = append(p.Texts, Text{Node: at, Field: InText, Value: i.Text})
		return nil
	})
}

func latest[T any](r *library.Reader, kind, id string) (refs.Object, T, error) {
	var x T
	o, e := r.Latest(kind, id)
	if e == nil {
		x, e = refs.Read[T](o)
	}
	return o, x, e
}

// each reads all objects of a kind. One that cannot be read is said to be so.
func (x *reading) each(p *Part, r *library.Reader, kind string, fn func(Key, string) error) {
	ids, e := r.IDs(kind)
	if e != nil {
		p.damaged(kind, nil, e)
	}
	slices.Sort(ids)
	for _, id := range ids {
		k := Key{kind, id}
		if e := fn(k, id); e != nil {
			p.damaged(kind+"/"+id, &k, e)
		}
	}
}

func startLabel(s library.Start) string {
	if s.Original == "" && len(s.Data) > 0 {
		return s.Data[0].Name
	}
	return s.Original
}

// written is a version of an object of the library, which has no time. Only the
// researcher writes these.
func written(k Key, o refs.Object) Moment {
	return Moment{Nodes: []Key{k}, Event: Edit, By: "researcher", Object: Key{k.Kind, k.ID + "@" + o.Ref.SHA256}}
}

func (x *reading) direction(p *Part, r *library.Reader, k Key, o refs.Object, d library.Direction) {
	explained := []string{}
	for _, e := range d.Explanations {
		explained = append(explained, e.Text)
		x.quotes(p, r, k, slices.Concat(e.Support, e.Against))
		p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: e.Mechanism})
	}
	for _, w := range d.Observations {
		p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: w.Text})
	}
	f := Fact{Key: k, Label: k.ID, Testing: strings.Join(explained, "\n"), Standing: NoEvidence, Evidence: []refs.Ref{o.Ref}}
	if len(explained) > 0 {
		f.Label = explained[0]
	}
	p.Facts = append(p.Facts, f)
	p.Edges = append(p.Edges, Edge{k, Key{Start, refs.Sole}, DirectionOf, "directions/" + k.ID})
	p.Moments = append(p.Moments, written(k, o))
	p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: d.NextTest.What})
}

// quotes adds the originals that a direction rests on, each with where it is
// from. A claim is in the researcher's own words, and cites originals in turn.
func (x *reading) quotes(p *Part, r *library.Reader, k Key, cites []library.Cite) {
	from := []refs.Ref{}
	for _, c := range cites {
		if c.Ref.Kind != "claim" {
			from = append(from, c.Ref)
			continue
		}
		claim, e := r.Claim(c.Ref)
		if e != nil {
			p.damaged("claim/"+c.Ref.ID, &k, e)
			continue
		}
		p.Texts = append(p.Texts, Text{Node: k, Field: InText, Value: claim.Text})
		for _, q := range claim.Passages {
			from = append(from, q.Ref)
		}
	}
	for _, ref := range from {
		if ref.Kind != "passage" {
			continue
		}
		q, e := r.Passage(ref)
		if e != nil {
			p.Problems = append(p.Problems, Problem{Source: Library, Record: "passage/" + ref.ID, Reason: e.Error(), Node: &k, Of: &ref})
			continue
		}
		p.Texts = append(p.Texts, Text{Node: k, Field: InSentence, Value: q.Quote, Of: &ref})
	}
}
