package coding

import (
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// moment is when something was. Of some things nobody knows.
type moment struct {
	at    time.Time
	known bool
}

func momentOf(at *time.Time) moment {
	if at == nil {
		return moment{}
	}
	return moment{at.UTC(), true}
}

// moments are the times of several things, in order.
type moments struct {
	list    []time.Time
	unknown bool // when some of them were
}

func inOrder(found map[moment]bool) moments {
	out := moments{unknown: found[moment{}]}
	for m := range found {
		if m.known {
			out.list = append(out.list, m.at)
		}
	}
	slices.SortFunc(out.list, time.Time.Compare)
	return out
}

// touch says whether one of them is not isolated from a span.
func (m moments) touch(s span, days int) bool {
	if m.unknown || len(m.list) == 0 || !s.known {
		return m.unknown || len(m.list) > 0
	}
	i, _ := slices.BinarySearchFunc(m.list, s.from.Add(-gap(days)), time.Time.Compare)
	return i < len(m.list) && s.touches(&m.list[i], days)
}

// edition is one version of a record: the same words, whenever they were
// captured.
type edition struct {
	record  string
	version int
}

// showing is which datasets show something, and the times that they tell, each
// once.
type showing struct {
	frames []*Frame
	when   []moment
	has    map[moment]bool
}

func (s *showing) add(f *Frame, at *time.Time) {
	if n := len(s.frames); n == 0 || s.frames[n-1] != f {
		s.frames = append(s.frames, f)
	}
	if m := momentOf(at); m.known && !s.has[m] {
		if s.has == nil {
			s.has = map[moment]bool{}
		}
		s.when, s.has[m] = append(s.when, m), true
	}
}

// view is what some datasets show of an edition, and of each capture of it.
type view struct {
	showing
	captures map[refs.Ref]*showing
}

func look(frames []*Frame, e edition) *view {
	v := &view{captures: map[refs.Ref]*showing{}}
	for _, f := range frames {
		for _, x := range f.of[e.record] {
			if x.Version != e.version {
				continue
			}
			if v.captures[x.Capture] == nil {
				v.captures[x.Capture] = &showing{}
			}
			v.captures[x.Capture].add(f, x.EventAt)
			v.add(f, x.EventAt)
		}
	}
	return v
}

// of returns the datasets that show a capture, or any one if none is named, and
// when it was. If they do not say when, other captures of the edition may, and
// say nothing else. All such captures have the same list of times then.
func (v *view) of(capture refs.Ref) ([]*Frame, []moment) {
	s := &v.showing
	if capture != (refs.Ref{}) {
		if s = v.captures[capture]; s == nil {
			s = &showing{}
		}
	}
	switch {
	case len(s.when) > 0:
		return s.frames, s.when
	case len(v.when) > 0:
		return s.frames, v.when
	}
	return s.frames, []moment{{}}
}

// tells says whether a moment is one of those that of returns.
func (v *view) tells(capture refs.Ref, m moment) bool {
	if s := v.captures[capture]; s != nil && len(s.when) > 0 {
		return s.has[m]
	}
	return v.has[m] || !m.known && len(v.when) == 0
}

// before is what had been used of an edition when a check set was drawn.
type before struct {
	exact map[use]bool      // items of datasets
	named map[refs.Ref]bool // captures by rules, or no capture for all of them
	then  *view             // as the datasets of that time showed it
}

type use struct {
	capture refs.Ref
	moment
}

// covers says whether a rule had used a capture.
func (b *before) covers(capture refs.Ref) bool {
	return b.named[capture] || b.named[refs.Ref{}] && b.then.captures[capture] != nil
}

// anew finds when the origins were that a check set did not reckon with. It was
// drawn away from all that had been used by then, and may have cases on both
// sides of it. What a rule names had been used as far as the datasets of that
// time showed it. A capture or a time that came later is new, except that the
// same rule once more is new only by its times.
func (u *used) anew(fresh []origin, d *drawn) moments {
	prior := map[edition]*before{}
	for _, o := range fresh {
		prior[o.edition] = &before{map[use]bool{}, map[refs.Ref]bool{}, nil}
	}
	frames := slices.DeleteFunc(slices.Clone(u.frames), func(f *Frame) bool { return !slices.Contains(d.Datasets, f.Dataset.ID) })
	for _, list := range [][]origin{u.origins, u.own} {
		for _, o := range list {
			b := prior[o.edition]
			if b == nil || o.by != nil && o.by.set.Role == Check {
				continue
			}
			if o.shown == nil {
				b.exact[use{o.capture, o.when[0]}] = true
				continue
			}
			if b.named[o.capture] = true; b.then == nil {
				b.then = look(frames, o.edition)
			}
		}
	}
	type once struct {
		list           *moment
		covered, again bool
	}
	found, done := map[moment]bool{}, map[once]bool{}
	try := func(o origin, capture refs.Ref, when []moment) {
		b := prior[o.edition]
		k := once{&when[0], b.covers(capture), o.shown != nil && b.named[o.capture]}
		if done[k] {
			return // as for another capture without a time of its own
		}
		done[k] = true
		for _, m := range when {
			if !b.exact[use{capture, m}] && !(k.covered && b.then.tells(capture, m)) && !(k.again && b.then.tells(o.capture, m)) {
				found[m] = true
			}
		}
	}
	for _, o := range fresh {
		if o.shown == nil || o.capture != (refs.Ref{}) || len(o.shown.captures) == 0 {
			try(o, o.capture, o.when)
			continue
		}
		for capture := range o.shown.captures {
			_, when := o.shown.of(capture)
			try(o, capture, when)
		}
	}
	return inOrder(found)
}
