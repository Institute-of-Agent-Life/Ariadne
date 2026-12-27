package tree

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// An interrupted write is not for the tree to finish. It waits for a writer that
// is still at work, and otherwise leaves the library to its next user.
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

const unfinished = "有一次写入还没有完成，起点与方向暂时读不到，内容没有丢失。重新打开软件时会自动收尾，然后就能看到"

func (x *reading) libraryPart() Part {
	var p Part
	var e error
	busy := patiently(func() error {
		p = Part{Source: Library}
		e = x.Library.Journal.Observe(x.study, func(v *refs.View) error { x.libraryParts(&p, v, x.Library.At(v)); return nil })
		if errors.Is(e, refs.ErrBusy) {
			return e
		}
		return nil
	})
	if busy != nil {
		return Part{Source: Library, Unreadable: unfinished}
	} else if e != nil {
		return Part{Source: Library, Unreadable: e.Error()}
	}
	return p
}

// folders are where the kinds lie that the tree lists. A version that is missing
// makes an object unreadable, and the others are listed all the same.
var folders = map[string]string{Direction: "directions", "idea": "ideas"}

func (x *reading) libraryParts(p *Part, v *refs.View, r *library.Reader) {
	root := Key{Start, refs.Sole}
	kept := &stored{last: map[string]map[string]refs.Ref{}}
	for _, kind := range []string{Start, Direction, "idea"} {
		known, e := v.Stored(kind)
		kept.last[kind] = known
		kept.unsure = kept.unsure || e != nil
	}
	o, s, bad := latest[library.Start](r, Start, refs.Sole, kept)
	if bad == nil {
		p.Facts = append(p.Facts, Fact{Key: root, Label: startLabel(s), Question: s.Original, Testing: s.Original, Standing: NoEvidence, Evidence: []refs.Ref{o.Ref}})
		p.Moments = append(p.Moments, written(root, o))
	}
	begun := !errors.Is(bad, refs.ErrNotFound) || kept.unsure // of what was written
	x.each(p, Direction, kept, func(k Key, id string) error {
		begun = true
		o, d, e := latest[library.Direction](r, Direction, id, kept)
		if e != nil {
			p.Facts = append(p.Facts, Fact{Key: k, Label: id, Problem: e.Error()})
			p.Edges = append(p.Edges, Edge{k, root, DirectionOf, "directions/" + id})
			return e
		}
		x.direction(p, r, k, o, d)
		return nil
	})
	x.each(p, "idea", kept, func(_ Key, id string) error {
		_, i, e := latest[library.Idea](r, "idea", id, kept)
		if e != nil {
			return e
		}
		begun = begun || i.Anchor.Kind == Start
		at := root
		if i.Anchor.Kind == Direction {
			at = Key{Direction, i.Anchor.ID}
			if !slices.ContainsFunc(p.Facts, func(f Fact) bool { return f.Key == at }) {
				p.damaged("direction/"+at.ID, &at, ErrNotFound)
				p.Facts = append(p.Facts, Fact{Key: at, Label: at.ID, Problem: ErrNotFound.Error()})
			}
		}
		p.Texts = append(p.Texts, Text{Node: at, Field: InText, Value: i.Text})
		return nil
	})
	// A study that nobody began has no start, and that is no damage.
	if bad != nil && begun {
		p.damaged("starts", &root, bad)
		p.Facts = append(p.Facts, Fact{Key: root, Problem: bad.Error()})
	}
	if kept.unsure && begun {
		p.damaged("intents", nil, errors.New("写入记录缺失或损坏，无法核对起点、方向与想法是否齐全"))
	}
}

// stored is the last version of each object that the library says it wrote. It is
// unsure when that is not said of all there is.
type stored struct {
	last   map[string]map[string]refs.Ref
	unsure bool
}

// latest reads the newest version. If a newer one was stored and is lost, the one
// before it does not take its place.
func latest[T any](r *library.Reader, kind, id string, kept *stored) (refs.Object, T, error) {
	var x T
	o, e := r.View.Latest(kind, id) // which says of a lost version what it was
	want := kept.last[kind][id]
	switch n := want.Version; {
	case n > 0 && (errors.Is(e, refs.ErrNotFound) || e == nil && o.Ref.Version < n):
		return o, x, fmt.Errorf("%w：第 %d 版不见了", refs.ErrDamaged, n)
	case e == nil && o.Ref.Version == n && o.Ref != want:
		return o, x, fmt.Errorf("%w：第 %d 版与写入时的内容不符", refs.ErrDamaged, n)
	case e == nil && o.Ref.Version > n:
		kept.unsure = true
	}
	if e == nil {
		x, e = refs.Read[T](o)
	}
	return o, x, e
}

// each reads all objects of a kind. One that cannot be read is said to be so.
func (x *reading) each(p *Part, kind string, kept *stored, fn func(Key, string) error) {
	ids, e := x.names(folders[kind] + "/" + x.study.Dir())
	if e != nil {
		p.damaged(kind, nil, e)
	}
	for _, id := range union(ids, slices.Collect(maps.Keys(kept.last[kind]))) {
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
