package coding

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var aRuleset = refs.Ref{Study: study, Kind: "ruleset", ID: "rs", Version: 1, SHA256: strings.Repeat("1", 64)}

// within runs a plan of another package in its own write.
func (l *lab) within(by refs.Actor, plan func(*Reader, *refs.Tx) error) error {
	id := l.next()
	return l.Retry(func() error {
		_, err := l.Journal.Write(refs.Request{Study: study, ID: id, Op: "test", By: by, Locks: locks}, func(tx *refs.Tx) error { return plan(l.At(&tx.View, id), tx) })
		return err
	})
}

func (l *lab) applies(dataset, definition, ruleset refs.Ref, label string, items ...string) error {
	l.t.Helper()
	list := []Outcome{}
	for _, i := range items {
		list = append(list, Outcome{l.ids(i)[0], l.state(dataset, definition, i).Seq, l.says(dataset, i, label)})
	}
	return l.within(me, func(r *Reader, tx *refs.Tx) error { return r.Apply(tx, dataset, definition, ruleset, list) })
}

// A judgment that another package writes is one like any other: with the same
// checks, and with what was seen before.
func TestJudgeForOthers(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	judge := func(by refs.Actor, list ...Action) error {
		return l.within(by, func(r *Reader, tx *refs.Tx) error {
			return r.Judge(tx, JudgeRequest{Dataset: dataset, Definition: definition, Actions: list})
		})
	}
	is(t, judge(bot, l.action(dataset, definition, "a", "good")), refs.ErrIdentity)
	names(t, judge(me), "actions")
	refused(t, judge(me, l.action(dataset, definition, "a", "good", "bad")), "exclusive:good,bad")
	must(t, judge(me, l.action(dataset, definition, "a", "good")))
	late := l.action(dataset, definition, "a", "bad")
	late.Prev = 0
	is(t, judge(me, late), refs.ErrConflict)
	equal(t, l.state(dataset, definition, "a").Labels.IDs(), []string{"good"})
}

// Whoever was shown what a rule says about an item does not judge it on their own
// any more. It is noted once, and only about that item.
func TestShownByRules(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(6, "", nothing))
	definition := l.define(tone())
	set := l.rare(dataset, anyTime, "i01", "i02", "i03")
	saw := func(items ...string) (fresh bool) {
		err := l.within(me, func(r *Reader, tx *refs.Tx) (err error) {
			if fresh, err = r.Saw(tx, dataset, nil, definition, aRuleset, l.ids(items...)); err == nil && !fresh {
				err = errSeen
			}
			return err
		})
		if fresh {
			must(t, err)
		} else {
			is(t, err, errSeen)
		}
		return fresh
	}
	equal(t, []bool{saw("i01", "i05"), saw("i01"), saw()}, []bool{true, false, false})
	set = l.opened(set)
	e := l.judge(dataset, &set, definition, "i01", "good")
	var j Judgment
	must(t, json.Unmarshal(e.Body, &j))
	equal(t, j.Seen, []refs.Ref{aRuleset})
	l.judge(dataset, &set, definition, "i02", "good")
	equal(t, saw("i02"), true) // too late to change the judgment
	equal(t, l.standings(set, definition), map[string]string{"i01": SeenBefore, "i02": Independent, "i03": Independent})
}

// What several rulesets say is noted as one event, each thing once. The line is
// written as it always was, and older ones count the same.
func TestShownTogether(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data(twelve), l.define(tone())
	other := aRuleset
	other.Version = 2
	id := l.ids("a", "b", "c")
	lines := func() (out []string) {
		must(t, l.Read(study, func(r *Reader) error {
			all, err := r.Lines("coding_log", dataset.ID)
			for _, x := range all {
				out = append(out, string(x))
			}
			return err
		}))
		return out
	}
	record := func(item string) (out string) {
		must(t, l.Read(study, func(r *Reader) error {
			f, err := r.Frame(dataset)
			if err == nil {
				out = f.at[item].Record
			}
			return err
		}))
		return out
	}
	was, first := len(lines()), body(Seen{aRuleset, definition, record(id[0])})
	must(t, l.within(me, func(r *Reader, tx *refs.Tx) error {
		return r.append(tx, dataset, nil, Act{Item: id[0], Type: SeenEvent, Body: first})
	}))
	saw := func(list ...Sight) error {
		return l.within(me, func(r *Reader, tx *refs.Tx) error {
			if fresh, err := r.SawAll(tx, dataset, nil, list...); err != nil || fresh {
				return err
			}
			return errSeen
		})
	}
	is(t, saw(Sight{aRuleset, definition, id[:1]}), errSeen)
	must(t, saw(Sight{aRuleset, definition, id[1:2]}))
	// The two lines say the same of two items, member for member.
	shape := func(line, item string) map[string]any {
		var x map[string]any
		must(t, json.Unmarshal([]byte(strings.NewReplacer(item, "item", record(item), "record").Replace(line)), &x))
		for _, own := range []string{"seq", "at", "request_id"} {
			if x[own] == nil {
				t.Fatal("no", own, line)
			}
			delete(x, own)
		}
		return x
	}
	now := lines()[was:]
	equal(t, shape(now[1], id[1]), shape(now[0], id[0]))

	must(t, saw(Sight{aRuleset, definition, id}, Sight{other, definition, []string{id[0], id[2], id[2]}}, Sight{other, definition, id[:1]}))
	equal(t, len(lines()), was+3)
	seen := []string{}
	must(t, l.Read(study, func(r *Reader) error {
		g, err := r.Log(dataset)
		for _, e := range g.Events {
			var x Seen
			if e.Seq == g.Last {
				must(t, json.Unmarshal(e.Body, &x))
				seen = append(seen, fmt.Sprint(x.Suggestion.Version, " ", slices.Index(id, e.Item)))
			}
		}
		return err
	}))
	equal(t, seen, []string{fmt.Sprint(aRuleset.Version, " ", 2), "2 0", "2 2"})
	is(t, saw(Sight{aRuleset, definition, id}, Sight{other, definition, []string{id[0], id[2]}}), errSeen)
	is(t, saw(Sight{aRuleset, definition, []string{"nobody"}}), refs.ErrNotFound)
	equal(t, len(lines()), was+3)
}

// A refusal says what the items are now, and that can be what a rule made of them. It
// is noted before anybody hears of it, once, and nothing else is.
func TestRefusalIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,昨天更新后一直闪退\nb,昨天更新后一直闪退了\nc,今天更新后一直闪退\nd,好慢\n"), l.define(tone())
	identity, err := l.merge(dataset, "a", []refs.Ref{l.compared(dataset, answers("same_event"), "a", "b")}, "a", "b")
	must(t, err)
	l.judge(dataset, nil, definition, "b", "good")
	must(t, l.applies(dataset, definition, aRuleset, "bad", "a", "c", "d"))
	seen := func() string {
		items := []string{}
		l.read(func(r *Reader) error {
			g, err := r.Log(dataset)
			for _, e := range g.Events {
				var x Seen
				if e.Type == SeenEvent {
					must(t, json.Unmarshal(e.Body, &x))
					equal(t, []refs.Ref{x.Suggestion, x.Definition}, []refs.Ref{aRuleset, definition})
					items = append(items, e.Item)
				}
			}
			return err
		})
		return l.short(items)
	}
	late := func() error {
		list := []Action{l.action(dataset, definition, "b", "slow"), l.action(dataset, definition, "c", "slow")}
		list[0].Prev, list[1].Prev = 0, 0
		_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, list})
		return err
	}
	resolve := func() error {
		return l.ResolveGroup(study, me, ResolveRequest{l.next(), 0, Resolution{identity, 0, definition, strings.Repeat("0", 64), l.says(dataset, "a", "good"), "以此为准"}})
	}
	yes := true
	bind := func() error {
		return l.Constrain(study, me, BondRequest{l.next(), dataset, Bond{Fixed, definition, "slow", l.ids("d"), []int{0}, &yes, "看过", nil}})
	}
	var stale *Stale

	open := filepath.Join(l.dir, "intents", study.Dir())
	must(t, os.Chmod(open, 0500))
	list := []error{late(), resolve(), bind()}
	must(t, os.Chmod(open, 0700))
	for _, err := range list {
		if err == nil || errors.As(err, &stale) {
			t.Fatal("told without a note", list)
		}
	}
	equal(t, seen(), "")
	for _, c := range []struct {
		refuse func() error
		items  int
		want   string
	}{{late, 2, "c"}, {resolve, 2, "a c"}, {bind, 1, "a c d"}} {
		err := c.refuse()
		is(t, err, refs.ErrConflict)
		if !errors.As(err, &stale) || len(stale.Latest) != c.items {
			t.Fatal(err)
		}
		equal(t, seen(), c.want)
		last := func() (n int) {
			l.read(func(r *Reader) error { g, err := r.Log(dataset); n = g.Last; return err })
			return n
		}
		was := last()
		is(t, c.refuse(), refs.ErrConflict)
		equal(t, last(), was)
	}
}

// Who judged and when is known of a state and is no part of its text. A group was
// resolved for the digest of what its members were.
func TestStateText(t *testing.T) {
	t.Parallel()
	x, members := State{Seq: 3, Status: Labelled, By: me, At: day("2025-12-01")}, map[string]any{}
	must(t, json.Unmarshal(body(x), &members))
	equal(t, slices.Sorted(maps.Keys(members)), strings.Fields("definition event item labels locked reason reason_code rule seq status"))
	l := fresh(t)
	dataset, definition := l.data(twelve), l.define(tone())
	e := l.judge(dataset, nil, definition, "a", "good")
	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{{Type: LockedEvent, Item: l.ids("a")[0], Prev: e.Seq, Reason: "核对过"}}})
	must(t, err)
	x = l.state(dataset, definition, "a")
	equal(t, []any{x.Locked.Reason, x.By, x.At}, []any{"核对过", me, e.At})
}

// The labels of a withdrawn ruleset can be returned together. Another one may
// label the items again, but not what the researcher locked, judged or returned.
func TestRetire(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	next := aRuleset
	next.Version = 2
	must(t, l.applies(dataset, definition, aRuleset, "bad", "a", "b", "c", "d"))
	must(t, l.applies(dataset, definition, next, "bad", "e"))
	act := func(kind, item string) {
		t.Helper()
		_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{{Type: kind, Item: l.ids(item)[0], Prev: l.state(dataset, definition, item).Seq, Reason: "核对"}}})
		must(t, err)
	}
	act(LockedEvent, "b")
	act(ReturnedEvent, "c")
	l.judge(dataset, nil, definition, "d", "good")

	var items []string
	retire := func(by refs.Actor, reason string) error {
		return l.within(by, func(r *Reader, tx *refs.Tx) (err error) {
			items, err = r.Retire(tx, dataset, definition, aRuleset, reason)
			if err == nil && len(items) == 0 {
				err = errSeen
			}
			return err
		})
	}
	is(t, retire(bot, "撤回"), refs.ErrIdentity)
	refused(t, retire(me, " "), "reason_missing")
	must(t, retire(me, "撤回"))
	equal(t, l.short(items), "a")
	is(t, retire(me, "撤回"), errSeen)
	got := map[string]string{}
	for _, i := range []string{"a", "b", "c", "d", "e"} {
		got[i] = l.state(dataset, definition, i).Status
	}
	equal(t, got, map[string]string{"a": Returned, "b": Labelled, "c": Returned, "d": Labelled, "e": Labelled})

	must(t, l.applies(dataset, definition, next, "good", "a"))
	for _, i := range []string{"b", "c", "d"} {
		refused(t, l.applies(dataset, definition, next, "good", i), "judged_by_researcher")
	}

	// What says that it was returned for a ruleset, and was not, is damage.
	x := l.state(dataset, definition, "d")
	l.line(dataset, nil, Act{l.ids("d")[0], UnlockedEvent, x.Seq, body(Change{definition, "撤回", nil})})
	x = l.state(dataset, definition, "d")
	err := l.within(me, func(r *Reader, tx *refs.Tx) error {
		return r.append(tx, dataset, nil, Act{l.ids("d")[0], ReturnedEvent, x.Seq, body(Change{definition, "撤回", &aRuleset})})
	})
	is(t, err, refs.ErrDamaged)
}

// The search for templates tells of each capture which ones it has. What somebody
// only retells is theirs.
func TestRepeated(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,今天更新后一直闪退。我很急。,p\nb,今天更新后一直闪退。,q\nc,今天更新后一直闪退。,r\nd,今天更新后一直闪退。,s\ne,没有问题。,t\n")
	at := func(item string) refs.Ref { return l.item(dataset, item).Capture }
	o, err := l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset})
	must(t, err)
	told := rawdata.Relabel{Reason: "亲历"}
	must(t, l.Raw.Read(study, func(r *rawdata.Reader) error {
		return r.Uses(o.Ref, func(x rawdata.Use) error {
			if x.Capture == at("d") {
				told.Capture, told.Span = x.Capture, x.Span
			}
			return nil
		})
	}))
	o, err = l.Raw.SaveTemplates(study, me, rawdata.TemplatesRequest{Head: l.head("", 0), Dataset: dataset, Retells: []rawdata.Relabel{told}})
	must(t, err)
	l.read(func(r *Reader) error {
		x, err := r.Repeated(o.Ref)
		if err != nil {
			return err
		}
		equal(t, []any{x.Dataset, len(x.Records), len(x.Captures)}, []any{dataset, 1, 3})
		for id := range x.Records {
			for _, i := range []string{"a", "b", "c"} {
				equal(t, x.Captures[at(i).ID], []string{id})
			}
		}
		equal(t, slices.Contains([]int{len(x.Captures[at("d").ID]), len(x.Captures[at("e").ID])}, 1), false)
		return nil
	})
}

func TestItemColumns(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,app\na,很慢,2.0\nb,不错,\n")
	x, y := l.item(dataset, "a"), l.item(dataset, "b")
	equal(t, []string{x.Column("app"), y.Column("app"), x.Column("none"), x.Column("source")}, []string{"2.0", "", "", "store"})
	equal(t, x.CapturedAt, day("2025-12-01"))
}
