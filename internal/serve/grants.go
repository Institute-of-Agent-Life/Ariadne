package serve

import (
	"encoding/json"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// Every process that can use a grant is this program, whichever command it runs.
func init() { policy.Covers = covers }

// covers reports whether a grant without a run allows what is needed.
func covers(action string, granted, needed json.RawMessage) bool {
	a, e := suggest.ParseObject(action, granted)
	if e != nil {
		return false
	}
	b, e := suggest.ParseObject(action, needed)
	if e != nil {
		return false
	}
	switch a := a.(type) {
	case suggest.ModelCall:
		b, ok := b.(suggest.ModelCall)
		return ok && a.Study == b.Study && within(a.Starts, b.Starts) && within(a.Models, b.Models) && readable(a.Sources, b.Sources)
	case suggest.Propose:
		b, ok := b.(suggest.Propose)
		return ok && a.Study == b.Study && within(a.Models, b.Models) && within(a.Tools, b.Tools)
	case suggest.ReadSource:
		b, ok := b.(suggest.ReadSource)
		return ok && a.Study == b.Study && readable(a.Sources, b.Sources)
	case suggest.SearchLibrary:
		b, ok := b.(suggest.SearchLibrary)
		return ok && a.Study == b.Study && !slices.ContainsFunc(b.Libraries, func(x suggest.Scope) bool {
			return !slices.ContainsFunc(a.Libraries, func(y suggest.Scope) bool { return y.ID == x.ID && within(y.Disciplines, x.Disciplines) })
		})
	}
	return false
}

func within[T comparable](allowed, needed []T) bool {
	return !slices.ContainsFunc(needed, func(x T) bool { return !slices.Contains(allowed, x) })
}

// readable compares each source with one line of the grant. A grant of the
// whole text includes its passages, but one of the passages names each of them.
func readable(allowed, needed []library.Allowed) bool {
	levels := []string{"metadata", "passages", "full"}
	return !slices.ContainsFunc(needed, func(x library.Allowed) bool {
		return !slices.ContainsFunc(allowed, func(y library.Allowed) bool {
			listed := y.Level == "full" || within[refs.Ref](y.Passages, x.Passages)
			return y.Source == x.Source && slices.Index(levels, y.Level) >= slices.Index(levels, x.Level) && listed
		})
	})
}
