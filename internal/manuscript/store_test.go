package manuscript

import (
	"encoding/json"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// crash ends a write at a point of the journal, with the locks released as if
// the process had died. look runs while the writer still holds them.
func (l *lab) crash(at string, look, write func()) {
	l.t.Helper()
	type died struct{}
	reached := false
	l.Journal.Fault = func(point string) {
		if point == at {
			reached = true
			look()
			panic(died{})
		}
	}
	func() {
		defer func() {
			l.Journal.Fault = nil
			if x := recover(); x != nil && x != (died{}) {
				panic(x)
			}
		}()
		write()
	}()
	if !reached {
		l.t.Fatal("never came to", at)
	}
}

// A reader without a lock sees a change as a whole or not at all, wherever the
// writer stopped.
func TestUsesSeeOnlyWholeChanges(t *testing.T) {
	for at, want := range map[string]int{"committed": 1, "first-output": 1, "outputs": 1, "published": 2} {
		l := newLab(t)
		line := "一句有文獻依據的話。"
		l.write(line + "\n")
		l.claim("c", line, says("0", line, line, l.of("a", nil)))
		sees := func(want int) {
			t.Helper()
			must(t, l.Journal.Read(home, []refs.Lock{refs.Library}, func(*refs.View) error {
				got, err := l.Uses(home, []refs.Ref{l.lit["a"]})
				must(t, err)
				equal(t, []int{len(got), got[0].User.Version}, []int{1, want})
				return nil
			}))
		}
		l.crash(at, func() { sees(want) }, func() { l.write("新加的一段放在前面。\n\n" + line + "\n") })
		sees(want)
		if want == 1 {
			next := refs.Ref{Study: home, Kind: "document", ID: "paper/body", Version: 2}
			_, err := l.disk().Resolve(next)
			is(t, err, refs.ErrNotFound)
		}
		equal(t, l.desked().heads["body"].Version, 2) // whoever takes the lock finishes the change
		sees(2)
		files, err := l.disk().versions(home, "document", "paper/body")
		must(t, err)
		equal(t, len(files), 2)
	}
}

// The folder of the figure cards stands beside the papers and is none of them.
func TestCardsNamedLikeAGroup(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	l.scan(q)
	show := func() string {
		uses, err := l.Uses(home, []refs.Ref{runRef("old")})
		must(t, err)
		return encoded(t, []any{l.assess(), l.report(), l.search(q), uses})
	}
	first := show()
	for _, id := range []string{"documents", "claims", "annotations", "mentions"} {
		_, err := l.NewCard(home, me, CardRequest{Head: l.head(id, 0), Title: "只有图的研究", Media: "image/png", Data: []byte(id)})
		must(t, err)
	}
	equal(t, json.RawMessage(show()), json.RawMessage(first))
	must(t, l.Journal.Read(home, []refs.Lock{refs.Papers}, func(v *refs.View) error {
		for kind, want := range map[string][]string{"document": {"paper/body"}, "paper": {"paper"}, "figure_card": {"annotations", "claims", "documents", "mentions"}} {
			got, err := v.IDs(kind)
			must(t, err)
			equal(t, got, want)
		}
		return nil
	}))
}
