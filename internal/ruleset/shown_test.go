package ruleset

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Where nobody can tell there can be uses that are not listed. So a preview says that
// and why, and it counts in what is confirmed.
func TestUnreadUses(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,很慢\n"), l.define(tone())
	q := asks(l.set(definition, l.gives(definition, words("慢"), "slow")), dataset)
	p := l.preview(q)
	equal(t, p.Affected, Affected{[]Use{}, []Use{}, []Use{}, []Use{}, []Use{}, []Use{}, ""})
	lost := []Use{{"run", jia, "r2", 0, "数值相同"}}
	l.made.unread = lost
	var old *Outdated
	if _, err := l.Approve(jia, me, ApproveRequest{l.next(), q, p.SHA256, ""}); !errors.As(err, &old) {
		t.Fatal(err)
	}
	equal(t, old.Preview.Affected, Affected{[]Use{}, []Use{}, []Use{}, []Use{}, []Use{}, lost, "有内容读不出来或无法确定，可能还有用途没有列出"})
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

// flags is a proposal of an assistant about one item that a ruleset labelled.
func (l *lab) flags(ruleset, dataset, definition refs.Ref, name string) refs.Ref {
	l.t.Helper()
	items := l.items(dataset, name)
	o, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: items, Fields: []string{"text"}},
		ProposalRequest{RequestID: l.next(), Tool: FlagRisky, Dataset: dataset, Definition: definition, Ruleset: &ruleset, Risks: []Risk{{items[0], "x", "慢"}}})
	must(l.t, err)
	return o.Ref
}

// Whether an item can be sampled on account of a proposal tells what the assistant
// named, and that the ruleset labelled it.
func TestSentIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	ruleset, _, definition := l.policed(ordinary(), "id,text\nz,别的\n")
	dataset := l.data("id,text\na,慢\nb,又慢\nc,好\n")
	l.ran(ruleset, dataset)
	proposal := l.flags(ruleset, dataset, definition, "a")
	review := func(reason string, names ...string) error {
		return l.Review(jia, me, ReviewRequest{l.next(), proposal, l.items(dataset, names...), reason})
	}
	must(t, review("x")) // which says nothing about any item
	refusedFor(t, review("", "b"), "reason_missing")
	equal(t, l.seenOf(dataset, ruleset, proposal), "")
	open := filepath.Join(l.dir, "intents", jia.Dir())
	must(t, os.Chmod(open, 0500))
	err := review("x", "c")
	must(t, os.Chmod(open, 0700))
	if err == nil || errors.Is(err, refs.ErrInvalid) {
		t.Fatal("told without a note", err)
	}
	equal(t, l.seenOf(dataset, ruleset, proposal), "")
	names(t, review("x", "b"), "accept")
	equal(t, l.seenOf(dataset, ruleset, proposal), "A:b B:b")
	must(t, review("x", "a"))
	equal(t, l.seenOf(dataset, ruleset, proposal), "A:a A:b B:a B:b")
	n := len(l.events(dataset, coding.SeenEvent))
	names(t, review("x", "a", "b"), "accept")
	equal(t, len(l.events(dataset, coding.SeenEvent)), n)
	l.judge(dataset, definition, "a", "negative")
	for _, e := range l.events(dataset, coding.JudgedEvent) {
		var x coding.Judgment
		must(t, json.Unmarshal(e.Body, &x))
		if !slices.Contains(x.Seen, ruleset) || !slices.Contains(x.Seen, proposal) {
			t.Fatal("it counts as independent", x.Seen)
		}
	}
}

// The sample has the words of the assistant, however the item got there.
func TestSampledWordsAreSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	ruleset, dataset, definition := l.policed(ordinary(), "id,text\na,慢\nb,又慢\n")
	l.ran(ruleset, dataset)
	proposal, a := l.flags(ruleset, dataset, definition, "a"), l.items(dataset, "a")
	_, err := l.write(jia, me, l.next(), "test", nil, nil, func(r *Reader, tx *refs.Tx) error { return r.decide(tx, "suggestion_adopt", proposal, a, "x") })
	must(t, err)
	l.draws(ruleset, dataset)
	if seen := l.seenOf(dataset, ruleset, proposal); !strings.Contains(seen, "B:a") || strings.Contains(seen, "B:b") {
		t.Fatal(seen)
	}
}

// A rule keeps from which cases it was made, also those that the researcher left out.
func TestRuleOfProposalIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nc,好\n"), l.define(tone())
	c := l.items(dataset, "c")
	w := wording(definition, words("慢"), "negative")
	mine := w
	w.Discriminating, w.Readings = []Discriminating{{dataset, c[0], "negative", None}}, &Readings{A: "慢就算", B: "抱怨才算"}
	o, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: c, Fields: []string{"text"}},
		ProposalRequest{RequestID: l.next(), Tool: SuggestRule, Dataset: dataset, Definition: definition, Rule: &w})
	must(t, err)
	names(t, l.Review(jia, me, ReviewRequest{l.next(), o.Ref, c, "x"}), "accept") // of any item, so that says nothing
	equal(t, l.seenOf(dataset, o.Ref), "")
	_, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: mine, Suggestion: &o.Ref})
	must(t, err)
	equal(t, l.seenOf(dataset, o.Ref), "A:c")
}
