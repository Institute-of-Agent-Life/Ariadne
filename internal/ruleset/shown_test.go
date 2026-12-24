package ruleset

import (
	"errors"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A package that shows labels of rules notes it here. It gets nothing for it but
// whether that went well.
func TestShownElsewhere(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	first, dataset, definition := l.data("id,text\nz,别的\n"), l.data("id,text\na,很慢\nb,还行\nc,广告很慢\nd,真慢\n"), l.define(tone())
	one := l.set(definition, drops(words("广告")), l.gives(definition, words("慢"), "slow"))
	two := l.set(definition, l.gives(definition, words("还行"), "slow"))
	for _, set := range []refs.Ref{one, two} {
		l.approves(asks(set, first))
		l.ran(set, dataset)
	}
	items := l.items(dataset, "a", "b", "c")
	show := func(by refs.Actor, list ...Sighting) error { return l.Shown(jia, by, list...) }
	lines := func() map[int]int { // events by the number of their line
		out := map[int]int{}
		for _, e := range l.events(dataset, coding.SeenEvent) {
			out[e.Seq]++
		}
		return out
	}
	was := tree(t, l.dir)
	is(t, show(bot, Sighting{one, dataset, items}), refs.ErrIdentity)
	is(t, show(bot), refs.ErrIdentity)
	is(t, show(refs.Actor{}, Sighting{one, dataset, items}), refs.ErrIdentity)
	must(t, show(me))
	must(t, show(me, Sighting{one, dataset, nil}))
	is(t, show(me, Sighting{one, first, l.items(first, "z")}), refs.ErrNotFound) // it never ran there
	equal(t, tree(t, l.dir), was)

	// One write for all of it. That the first took c out says something about c too.
	must(t, show(me, Sighting{one, dataset, items[:1]}, Sighting{two, dataset, items}, Sighting{one, dataset, items}))
	list := l.events(dataset, coding.SeenEvent)
	equal(t, []any{len(lines()), len(list), l.noted(dataset)}, []any{1, 6, "a b c"})
	was = tree(t, l.dir)
	must(t, show(me, Sighting{one, dataset, items}))
	equal(t, tree(t, l.dir), was)
}

// Where something cannot be read there can be uses that nobody has listed. So a
// preview says that, and it counts in what is confirmed.
func TestUnreadUses(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,很慢\n"), l.define(tone())
	q := asks(l.set(definition, l.gives(definition, words("慢"), "slow")), dataset)
	p := l.preview(q)
	equal(t, p.Affected, Affected{[]Use{}, []Use{}, []Use{}, []Use{}, []Use{}, ""})
	lost := []Use{{"run", jia, "r2", 0}}
	l.made.unread = lost
	var old *Outdated
	if _, err := l.Approve(jia, me, ApproveRequest{l.next(), q, p.SHA256, ""}); !errors.As(err, &old) {
		t.Fatal(err)
	}
	equal(t, old.Preview.Affected, Affected{[]Use{}, []Use{}, []Use{}, []Use{}, lost, "有内容读不出来，可能还有用途没有列出"})
	_, err := l.Approve(jia, me, ApproveRequest{l.next(), q, old.Preview.SHA256, ""})
	must(t, err)

	// If the source as a whole cannot be read, there is no list at all.
	l.made.err = refs.ErrDamaged
	none, err := l.Preview(jia, me, q)
	if is(t, err, refs.ErrDamaged); none != nil {
		t.Fatal("shown", none)
	}
	_, err = l.Consequences(me, q.Ruleset)
	is(t, err, refs.ErrDamaged)
	l.Affected = nil
	if p = l.preview(q); p.Affected != nil {
		t.Fatal("nobody knows what was measured", p.Affected)
	}
}
