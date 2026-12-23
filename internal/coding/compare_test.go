package coding

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Whether a case was ever an example of the definition decides on its side of
// the comparison.
func TestCompare(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	first := l.define(tone(), l.shows(dataset, "a"))
	revise := func(base int, cases ...Case) refs.Ref {
		o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(first.ID, base), Meaning: tone(), Examples: cases})
		must(t, err)
		return o.Ref
	}
	second := revise(1)
	revise(2, l.shows(dataset, "b"))
	set := l.dev(dataset, "a", "b", "c")
	x := l.proposes(dataset, nil, second, "0.9", "bad", "a", "b", "c", "d")
	y := l.proposes(dataset, nil, second, "0.8", "good", "c", "d")
	for _, item := range []string{"a", "b", "c", "d"} {
		l.judge(dataset, nil, second, item, "bad")
	}
	open := func(x refs.Ref, items ...string) {
		for _, item := range items {
			_, err := l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids(item)[0]})
			must(t, err)
		}
	}
	compare := func(set *refs.Ref, threshold string) (c Comparison) {
		l.read(func(r *Reader) (err error) { c, err = r.Compare(dataset, set, second, threshold); return err })
		return c
	}
	open(x, "a", "b")
	equal(t, []int{len(compare(nil, "0.5").Withheld), len(compare(&set, "0.5").Withheld)}, []int{4, 2})
	open(x, "d")
	open(y, "c", "d")
	open(x, "c")
	c := compare(&set, "0.5")
	equal(t, []any{c.Used, c.Unused, len(c.Conflicts)}, []any{Rate{1, 1}, Rate{2, 2}, 0}) // the last one that was opened
	equal(t, compare(nil, "0.5").Unused, Rate{3, 2})
	l.judge(dataset, nil, second, "b", "good")
	equal(t, []int{len(compare(nil, "0.9").Conflicts), len(compare(nil, "0.91").Conflicts)}, []int{1, 0})
	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, second, []Action{{Type: JudgedEvent, Item: l.ids("b")[0], Prev: l.state(dataset, second, "b").Seq, UndeterminedReason: "看不出", Reason: "再看"},
		{Type: ReturnedEvent, Item: l.ids("d")[0], Prev: l.state(dataset, second, "d").Seq, Reason: "再看"}}})
	must(t, err)
	c = compare(nil, "0.9")
	equal(t, []any{c.Undetermined, c.NotCovered, c.Unused}, []any{l.ids("b"), l.ids("d"), Rate{1, 1}})
}

// Before the researcher has judged an item nobody shows what an assistant thinks
// of it. What was seen stays seen, whatever happens then.
func TestP11_R07_06_Seen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	set := l.dev(dataset, "a", "b", "c", "d")
	x := l.proposes(dataset, &set, definition, "0.9", "bad", "a", "b", "c", "d")
	ask := func(l *lab, set *refs.Ref, item string) (Card, error) {
		return l.Open(study, me, OpenRequest{l.next(), set, x, l.ids(item)[0]})
	}
	early := func(c Card, err error) {
		t.Helper()
		var e *Early
		if !errors.As(err, &e) || e.Code() != "judge_first" || c.Proposal != nil {
			t.Fatal(c, err)
		}
		is(t, err, refs.ErrConflict)
	}
	last := func() int { return l.progress(set, definition).LastSeq }
	mode := func(m string) {
		t.Helper()
		must(t, l.SetMode(study, me, ModeRequest{l.next(), set, last(), Mode{m, 10, PerGroup}}))
	}

	before := last()
	early(ask(l, &set, "a"))
	elsewhere := func(set *refs.Ref, item string) {
		t.Helper()
		c, err := ask(l, set, item)
		names(t, err, "set")
		equal(t, c, Card{})
	}
	elsewhere(nil, "a")
	equal(t, last(), before) // and it leaves no trace of having been seen

	e := l.judge(dataset, &set, definition, "a", "good")
	c, err := ask(l, &set, "a")
	must(t, err)
	equal(t, []string{c.Proposal.Confidence, c.Proposal.Reason}, []string{"0.9", "机密理由a"})
	again, err := ask(l, &set, "a")
	must(t, err)
	equal(t, again, c)
	equal(t, last(), e.Seq+1) // one event, however often somebody looks

	mode(SuggestionFirst)
	_, err = ask(l, &set, "b")
	must(t, err)
	elsewhere(nil, "c") // the mode belongs to the set
	beside := l.dev(dataset, "c", "e")
	elsewhere(&beside, "c")
	equal(t, l.progress(beside, definition).Mode, usual)
	mode(ResearcherFirst)
	early(ask(l, &set, "c"))
	_, err = ask(l, &set, "b")
	must(t, err) // was seen before

	// Another process, and another window that knows nothing of the first.
	l2 := open(t, l.dir)
	l2.calls = 1000
	l2.learn(dataset)
	early(ask(l2, &set, "c"))
	_, err = ask(l2, &set, "b")
	must(t, err)
	seen := func(e Event) []refs.Ref {
		var j Judgment
		must(t, json.Unmarshal(e.Body, &j))
		return j.Seen
	}
	equal(t, seen(e), []refs.Ref{})
	equal(t, seen(l2.judge(dataset, &set, definition, "b", "good")), []refs.Ref{x})
	equal(t, seen(l2.judge(dataset, &set, definition, "c", "good")), []refs.Ref{})
	equal(t, seen(l2.judge(dataset, &set, definition, "a", "bad")), []refs.Ref{x})

	// What was given back is not judged, and what was not opened stays closed.
	_, err = l.Judge(study, me, JudgeRequest{l2.next(), dataset, &set, definition, []Action{{Type: ReturnedEvent, Item: l.ids("c")[0], Prev: l.state(dataset, definition, "c").Seq, Reason: "再想想"}}})
	must(t, err)
	early(ask(l2, &set, "c"))

	l.read(func(r *Reader) error {
		list, err := r.References(set, definition)
		must(t, err)
		for _, x := range list {
			equal(t, x.Standing, Development) // of a set that was made for it
		}
		return nil
	})
	_, err = l.Open(study, bot, OpenRequest{l.next(), &set, x, l.ids("a")[0]})
	is(t, err, refs.ErrIdentity)
	_, err = ask(l, &set, "e")
	is(t, err, refs.ErrNotFound)
}

func items(list []Card) (out []string) {
	for _, c := range list {
		out = append(out, c.Item)
	}
	return out
}

// Two judgments that agree for different reasons are not the same finding, and
// to settle one kind of case settles no other case.
func TestP11_R07_08_Disagreements(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	set := l.dev(dataset, "a", "b", "c", "d", "e", "f")
	x := l.proposes(dataset, &set, definition, "0.9", "bad", "a", "b", "c", "d", "e")
	y := l.proposes(dataset, &set, definition, "0.9", "bad", "f")
	code := func(c, text string) error {
		return l.AddReasonCode(study, me, CodeRequest{l.next(), set, l.progress(set, definition).LastSeq, Code{c, text}})
	}
	must(t, code("speed", "说的是速度"))
	must(t, code("look", "说的是外观"))
	refused(t, code("speed", "又一次"), "reason_code_exists")
	names(t, code("", "没有名字"), "code")
	names(t, code("x", " "), "code")
	beside := l.dev(dataset, "a")
	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, &beside, definition, []Action{{Type: JudgedEvent, Item: l.ids("a")[0], Labels: Labels{}, ReasonCode: "speed"}}})
	refused(t, err, "reason_code_unknown") // each set has its own

	judge := func(item, code string, labels Labels) error {
		a := Action{Type: JudgedEvent, Item: l.ids(item)[0], Prev: l.state(dataset, definition, item).Seq, Labels: labels, Reason: "理由" + item, ReasonCode: code}
		if labels == nil {
			a.UndeterminedReason = "看不出"
		}
		_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, &set, definition, []Action{a}})
		return err
	}
	refused(t, judge("a", "colour", l.says(dataset, "a", "bad")), "reason_code_unknown")
	must(t, judge("a", "speed", l.says(dataset, "a", "bad")))
	must(t, judge("b", "look", l.says(dataset, "b", "bad")))
	must(t, judge("c", "speed", l.says(dataset, "c", "good")))
	must(t, judge("d", "", nil))
	must(t, judge("e", "speed", l.says(dataset, "e", "bad")))
	for _, item := range []string{"a", "b", "c", "d"} {
		_, err := l.Open(study, me, OpenRequest{l.next(), &set, x, l.ids(item)[0]})
		must(t, err)
	}
	table := func() (out Disagreements) {
		l.read(func(r *Reader) (err error) { out, err = r.Disagreements(set, definition); return err })
		return out
	}
	// The group is not finished, and what nobody opened says nothing at all.
	now := table()
	equal(t, []any{len(now.Classes), len(now.Waiting)}, []any{0, 4})
	equal(t, len(now.Withheld), 2)
	equal(t, slices.Contains(items(now.Withheld), l.ids("e")[0]), true)
	must(t, l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, definition).LastSeq, Mode{ResearcherFirst, 10, OneByOne}}))
	equal(t, len(table().Classes), 4)
	must(t, l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, definition).LastSeq, Mode{ResearcherFirst, 1, AfterAll}}))
	equal(t, len(table().Classes), 0)
	must(t, judge("f", "", Labels{}))
	_, err = l.Open(study, me, OpenRequest{l.next(), &set, x, l.ids("e")[0]})
	must(t, err)
	_, err = l.Open(study, me, OpenRequest{l.next(), &set, y, l.ids("f")[0]})
	must(t, err)

	now = table()
	classes := map[string]string{}
	for _, c := range now.Classes {
		key := strings.Join(c.Researcher, "+")
		if c.Researcher == nil {
			key = Undetermined
		}
		key += "/" + strings.Join(c.Assistant, "+") + "/" + c.ReasonCode
		cases := []string{}
		for _, x := range c.Cases {
			cases = append(cases, x.Item)
			equal(t, []string{x.Assistant, x.Researcher}, []string{"机密理由" + l.short([]string{x.Item}), map[bool]string{true: "看不出", false: "理由" + l.short([]string{x.Item})}[c.Researcher == nil]})
		}
		classes[key] = l.short(cases)
		equal(t, c.Agree, strings.HasPrefix(key, "bad/bad"))
	}
	equal(t, classes, map[string]string{"bad/bad/speed": "a e", "bad/bad/look": "b", "good/bad/speed": "c", "undetermined/bad/": "d", "/bad/": "f"})
	equal(t, []any{now.Waiting, now.Withheld}, []any{[]string{}, []Card{}})

	// The researcher settles c, and d stays as undetermined as it was.
	d := l.state(dataset, definition, "d")
	must(t, judge("c", "speed", l.says(dataset, "c", "bad")))
	equal(t, l.state(dataset, definition, "d"), d)
	equal(t, d.Status, Undetermined)
}

// What an assistant wrote shows up in no file that an event, a result or a
// reference leads to, and in no answer before it was opened.
func TestNothingLeaks(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	set := l.dev(dataset, "a", "b", "c")
	x := l.proposes(dataset, &set, definition, "0.987654321", "bad", "a", "b")
	request := fmt.Sprintf("r-%d", l.calls)
	clean := func(what string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		must(t, err)
		if s, ok := v.(string); ok {
			b = []byte(s)
		}
		for _, secret := range []string{"机密理由", "0.987654321", `"bad"`} {
			if strings.Contains(string(b), secret) {
				t.Fatal(what, "has", secret, string(b))
			}
		}
	}
	l.judge(dataset, &set, definition, "c", "good")
	for name, content := range tree(t, l.dir) {
		if !strings.Contains(name, "/sealed/") && !strings.Contains(content, `"schema":"ariadne.definition/v1"`) {
			clean(name, content)
		}
	}
	status, err := l.Journal.Status(study, request)
	must(t, err)
	clean("status", status)
	l.read(func(r *Reader) error {
		cards, err := r.Cards(dataset)
		must(t, err)
		clean("cards", cards)
		equal(t, cards, []Card{{Suggestion: x, Item: l.ids("a")[0], Withheld: true}, {Suggestion: x, Item: l.ids("b")[0], Withheld: true}})
		d, err := r.Disagreements(set, definition)
		must(t, err)
		clean("disagreements", d)
		c, err := r.Compare(dataset, &set, definition, "0.9")
		must(t, err)
		clean("comparison", c)
		equal(t, len(c.Withheld), 2)
		g, err := r.Log(dataset)
		clean("log", g)
		return err
	})
}

// An item that lacks the judgment or the proposal under this version is listed
// and counts for neither side.
func TestMissingHalves(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	first := l.define(tone())
	o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(first.ID, 1), Meaning: tone()})
	must(t, err)
	now, other := o.Ref, l.define(tone())
	set := l.dev(dataset, "a", "b", "c", "f", "g")
	x := l.proposes(dataset, nil, now, "0.9", "bad", "a", "c", "d")
	for _, item := range []string{"a", "b", "c"} {
		l.judge(dataset, nil, now, item, "bad")
	}
	l.judge(dataset, nil, first, "e", "bad")
	l.proposes(dataset, nil, first, "0.9", "bad", "f")
	l.judge(dataset, nil, other, "g", "bad")
	l.proposes(dataset, nil, other, "0.9", "bad", "h")
	e := l.judge(dataset, nil, now, "i", "bad")
	_, err = l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, now, []Action{{Type: ReturnedEvent, Item: e.Item, Prev: e.Seq, Reason: "再看"}}})
	must(t, err)
	_, err = l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids("a")[0]})
	must(t, err)
	l.read(func(r *Reader) error {
		c, err := r.Compare(dataset, nil, now, "0.5")
		must(t, err)
		equal(t, []any{l.short(c.NotCovered), c.Unused, l.short(items(c.Withheld))}, []any{"b d e f", Rate{1, 1}, "c d"})
		c, err = r.Compare(dataset, &set, now, "0.5")
		equal(t, []any{l.short(c.NotCovered), c.Unused, l.short(items(c.Withheld))}, []any{"b f", Rate{1, 1}, "c"})
		return err
	})

	// What was seen and not judged is no disagreement yet.
	must(t, l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, now).LastSeq, Mode{SuggestionFirst, 10, OneByOne}}))
	_, err = l.Open(study, me, OpenRequest{l.next(), &set, l.proposes(dataset, nil, now, "0.9", "bad", "f"), l.ids("f")[0]})
	must(t, err)
	l.read(func(r *Reader) error {
		d, err := r.Disagreements(set, now)
		must(t, err)
		equal(t, []any{len(d.Classes), l.short([]string{d.Classes[0].Cases[0].Item}), len(d.Classes[0].Cases), d.Waiting}, []any{1, "a", 1, []string{}})
		return err
	})
}
