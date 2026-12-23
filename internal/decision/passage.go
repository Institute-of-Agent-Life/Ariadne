package decision

import (
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
)

// passage shows what a passage replaces, and what becomes of the text that
// earlier decisions put into the same note.
func (t *draft) passage(versions []notes.Version, before, after string) error {
	c := t.x.Text
	p := &Passage{Start: c.TargetStart, Before: before, After: after, SourceLatest: c.SourceVersion, Overlaps: []string{}, Review: []string{}}
	source, e := notes.HistoryLocked(t.Workspace(), t.key(c.SourceNote))
	if e != nil {
		return e
	}
	p.SourceLatest = len(source)
	for _, d := range t.log.Effective() {
		if d.Text == nil || d.Text.TargetNote != c.TargetNote {
			continue
		}
		written := d.Output("note").Version
		if written > len(versions) {
			return record.ErrDamaged
		}
		at := place{start: d.Text.TargetStart, end: d.Text.TargetStart + d.Text.SourceEnd - d.Text.SourceStart}
		for i := written; i < len(versions); i++ {
			at = at.follow(versions[i-1].Text, versions[i].Text)
		}
		switch {
		case at.edited:
			p.Review = append(p.Review, d.ID)
		case at.cut(c.TargetStart, c.TargetEnd):
			p.Overlaps = append(p.Overlaps, d.ID)
		}
	}
	t.p.Passage = p
	return nil
}

// place is where an adopted passage lies in one version of a note. Once an edit
// went through the passage, or may have, its place is not known any more.
type place struct {
	start, end int
	edited     bool
}

// follow returns the place in the next version.
func (p place) follow(before, after string) place {
	edit := difference(before, after)
	removed, added := len([]rune(edit.Removed)), len([]rune(edit.Added))
	if p.edited || removed == 0 && added == 0 {
		return p
	}
	next := p.shift(edit.Start, removed, added)
	if removed != 0 && added != 0 {
		return next
	}
	// In a text that repeats itself the same insertion or deletion can as well
	// have been made earlier. It only counts if this makes no difference.
	longer, size := []rune(after), added
	if removed != 0 {
		longer, size = []rune(before), removed
	}
	for at := edit.Start; at > 0 && longer[at-1] == longer[at-1+size]; at-- {
		if p.shift(at-1, removed, added) != next {
			return place{edited: true}
		}
	}
	return next
}

func (p place) shift(at, removed, added int) place {
	switch {
	case at+removed <= p.start:
		return place{start: p.start + added - removed, end: p.end + added - removed}
	case at >= p.end:
		return p
	}
	return place{edited: true}
}

// cut reports whether a change of [start, end) goes through the passage. An
// insertion at either end does not.
func (p place) cut(start, end int) bool {
	return start < p.end && end > p.start && (start != end || start > p.start)
}

// difference returns the passage in which two texts differ.
func difference(a, b string) *record.Edit {
	x, y := []rune(a), []rune(b)
	start := 0
	for start < len(x) && start < len(y) && x[start] == y[start] {
		start++
	}
	end := 0
	for end < len(x)-start && end < len(y)-start && x[len(x)-1-end] == y[len(y)-1-end] {
		end++
	}
	return &record.Edit{Start: start, Removed: string(x[start : len(x)-end]), Added: string(y[start : len(y)-end])}
}
