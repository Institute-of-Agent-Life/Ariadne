package ruleset

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// The researcher sees what a rule would change, miss, leave out and touch, and
// then takes over two items only.
func TestP11_R07_09_Preview(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,更新后很慢\nb,更新后真慢\nc,很慢\nd,更新后很好\ne,慢慢来就好\nf,更新后又慢\n")
	definition := l.define(tone())
	l.judge(dataset, definition, "f", "positive")
	w := wording(definition, Expr{All: []Expr{words("更新"), words("慢")}}, "negative")
	w.Exceptions = []Exception{{Dataset: dataset, Item: l.items(dataset, "b")[0], Keep: coding.Undetermined, Reason: "说的是别的应用", Recheck: "下一版发布后"}}
	ruleset := l.set(definition, drops(words("慢慢来")), labelling(l.rule(w)))
	l.made.list = []Use{{"measure", jia, "m1", 2, ""}, {"study", yi, "yi", 0, ""}, {"experiment", jia, "d", 3, ""}, {"experiment", jia, "c", 1, ""}, {"measure", jia, "m1", 2, ""}, {"run", jia, "r1", 0, ""}, {"model", jia, "x", 1, ""}}
	l.made.unread = []Use{{"study", yi, "yi", 0, "读不出来"}, {"run", jia, "r2", 0, "数值相同"}}

	q := asks(ruleset, dataset)
	p := l.preview(q)
	equal(t, l.made.from, []refs.Ref{ruleset, dataset, definition})
	equal(t, p.Affected, Affected{[]Use{{"measure", jia, "m1", 2, ""}}, []Use{{"model", jia, "x", 1, ""}}, []Use{{"experiment", jia, "c", 1, ""}, {"experiment", jia, "d", 3, ""}}, []Use{{"run", jia, "r1", 0, ""}}, []Use{{"study", yi, "yi", 0, ""}},
		[]Use{{"run", jia, "r2", 0, "数值相同"}, {"study", yi, "yi", 0, "读不出来"}}, usesUnread})
	equal(t, p.Denominators, Denominators{6, 5})
	equal(t, p.Destinations, map[string]int{Applied: 1, Conflict: 1, Excepted: 1, Filtered: 1, NoMatch: 2, Merged: 0, Ambiguous: 0, OutOfScope: 0})
	equal(t, []any{l.short(dataset, p.Hits[0].Item), p.Hits[0].Old, p.Hits[0].New.IDs(), p.Hits[0].New[0].Spans[0].Quote}, []any{"a", nil, []string{"negative"}, "更新"})
	equal(t, []any{l.short(dataset, p.Conflicts[0].Item), p.Conflicts[0].Old.Labels.IDs(), p.Conflicts[0].New.IDs()}, []any{"f", []string{"positive"}, []string{"negative"}})
	equal(t, []any{l.short(dataset, p.Exceptions[0].Item), p.Exceptions[0].Reason, p.Exceptions[0].Recheck}, []any{"b", "说的是别的应用", "下一版发布后"})
	equal(t, []any{l.short(dataset, p.Out[0].Item), p.Out[0].Reasons}, []any{"e", []string{"不算数"}})
	near := map[string][]string{}
	for _, n := range p.NearMisses.Candidates {
		near[l.short(dataset, n.Item)] = n.Rules[0].Failed.ContainsAny
	}
	equal(t, near, map[string][]string{"c": {"更新"}, "d": {"慢"}})

	// Just some of the hits, and nothing else changes.
	more := l.data("id,text\na,更新后很慢\n")
	q.Accept = Accept{Items: l.items(dataset, "a")}
	d, err := l.confirm(q)
	must(t, err)
	equal(t, d, Decision{nil, l.items(dataset, "a")})
	s := l.state(dataset, definition, "a")
	equal(t, []any{s.Status, s.Rule, s.Labels.IDs()}, []any{coding.Labelled, nil, []string{"negative"}})
	for _, name := range []string{"b", "c", "d", "e"} {
		equal(t, l.state(dataset, definition, name).Seq, 0)
	}
	_, err = l.runs(ruleset, more)
	refusedFor(t, err, "not_approved")

	l.Affected = nil
	if p = l.preview(asks(ruleset, dataset)); p.Affected != nil {
		t.Fatal("nobody knows what was measured", p.Affected)
	}
}

// Two items of this month are taken over. The rule stays a draft, and the comments
// of the next month are not touched. What is contested says why.
func TestP11_V179_Draft(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	rows, want := fixture[example](t, "rules.json"), fixture[expected](t, "expected.json").Rules
	table := "id,text\n"
	for _, id := range slices.Sorted(keys(rows.Comments)) {
		table += id + "," + rows.Comments[id] + "\n"
	}
	dataset, next, definition := l.data(table), l.data("id,text\nn1,更新后很慢\nn2,慢\n"), l.define(tone())
	l.judge(dataset, definition, rows.Locked.Item, rows.Locked.Label)
	l.act(dataset, definition, coding.LockedEvent, rows.Locked.Item, rows.Locked.Reason)
	ruleset := l.set(definition, l.gives(definition, Expr{Length: &Length{"gt", 0}}, "negative"))

	q := asks(ruleset, dataset)
	accepted := []string{}
	for _, x := range want.Accepted {
		accepted = append(accepted, x.Item)
	}
	q.Accept = Accept{Items: l.items(dataset, accepted...)}
	p := l.preview(q)
	equal(t, []int{len(p.Conflicts), len(want.Conflicts), len(want.NextBatch)}, []int{1, 1, 0})
	c, w := p.Conflicts[0], want.Conflicts[0]
	equal(t, []any{l.short(dataset, c.Item), c.With, c.Old.Labels.IDs(), c.Old.LockedBy.Reason, c.Old.LockedBy.By, c.Old.Reason},
		[]any{w.Item, "locked", []string{w.Label}, w.Reason, w.By, "因为 " + w.Item})
	d, err := l.confirm(q)
	must(t, err)
	equal(t, l.short(dataset, d.Items...), strings.Join(accepted, " "))

	// The rule is still a draft: no run, in this batch or the next.
	for _, at := range []refs.Ref{dataset, next} {
		was := tree(t, l.dir)
		_, err = l.runs(ruleset, at)
		refusedFor(t, err, "not_approved")
		equal(t, tree(t, l.dir), was)
	}
	for _, name := range []string{"n1", "n2"} {
		equal(t, l.state(next, definition, name).Seq, 0)
	}

	// Nothing that is not a hit goes in with the others.
	q.Accept.Items = append(l.items(dataset, "new"), c.Item)
	_, err = l.confirm(q)
	refusedFor(t, err, "locked:"+c.Item)
	equal(t, l.state(dataset, definition, "new").Seq, 0)
}

func keys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// Of what somebody takes over item by item, not one may be contested, excepted,
// ambiguous or no hit at all, and then none is taken.
func TestAcceptItems(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,score\nok,慢,1\nlocked,慢,1\njudged,慢,1\nagreed,慢,1\nreturned,慢,1\nexcept,慢,1\nmaybe,慢,\nboth,慢但是好,1\nnone,别的,1\ndrop,慢广告,1\nok2,真慢,1\n")
	definition := l.define(tone())
	l.judge(dataset, definition, "locked", "positive")
	l.act(dataset, definition, coding.LockedEvent, "locked", "核对过")
	l.judge(dataset, definition, "judged", "positive")
	l.judge(dataset, definition, "agreed", "negative")
	l.judge(dataset, definition, "returned", "negative")
	l.act(dataset, definition, coding.ReturnedEvent, "returned", "再想")
	w := wording(definition, Expr{All: []Expr{words("慢"), field("score", "1")}}, "negative")
	w.Exceptions = []Exception{{Dataset: dataset, Item: l.items(dataset, "except")[0], Keep: "slow", Reason: "单独看"}}
	ruleset := l.set(definition, drops(words("广告")), labelling(l.rule(w)), l.gives(definition, words("好"), "positive"))
	ask := func(names ...string) (Decision, error) {
		q := asks(ruleset, dataset)
		q.Accept = Accept{Items: l.items(dataset, names...)}
		return l.confirm(q)
	}
	for name, why := range map[string]string{"locked": "locked", "judged": "judged", "agreed": "judged", "returned": "returned", "except": "exception",
		"maybe": "ambiguous", "both": "conflict", "none": "no_match", "drop": "filtered"} {
		_, err := ask("ok", name)
		refusedFor(t, err, why+":"+l.items(dataset, name)[0])
	}
	equal(t, l.state(dataset, definition, "ok").Seq, 0)
	d, err := ask("ok", "ok2")
	must(t, err)
	equal(t, l.short(dataset, d.Items...), "ok ok2")
	for _, a := range []Accept{{}, {Items: []string{}}, {Rule: true, Items: []string{"x"}}, {Records: []string{"x"}}, {Items: []string{"x"}, AllCaptures: true}, {Items: []string{"x", "x"}}} {
		q := asks(ruleset, dataset)
		q.Accept = a
		_, err = l.Preview(jia, me, q)
		names(t, err, "accept")
	}
	q := asks(ruleset, dataset)
	q.Accept = Accept{Items: []string{"nowhere"}}
	_, err = l.confirm(q)
	refusedFor(t, err, "no_match:nowhere")
}

// One capture of a record is one item. All of them together have to be asked for
// and are listed.
func TestAcceptCaptures(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,很慢\na,真慢\na,又慢\nb,慢\nb,好\n")
	definition := l.define(tone())
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"))
	q := asks(ruleset, dataset)
	q.Accept = Accept{Items: l.items(dataset, "a2")}
	_, err := l.confirm(q)
	must(t, err)
	equal(t, []int{l.state(dataset, definition, "a").Seq, l.state(dataset, definition, "a3").Seq}, []int{0, 0})
	l.act(dataset, definition, coding.ReturnedEvent, "a2", "再看")

	record := l.item(dataset, "b").Record
	q.Accept = Accept{Records: []string{record}, AllCaptures: true}
	p := l.preview(q)
	equal(t, []any{p.Captures[0].Record, l.short(dataset, p.Captures[0].Items...)}, []any{record, "b b2"})
	_, err = l.confirm(q)
	refusedFor(t, err, "no_match:"+l.items(dataset, "b2")[0])

	other := l.data("id,text\nc,慢\nc,真慢\n")
	q = asks(ruleset, other)
	q.Accept = Accept{Records: []string{l.item(other, "c").Record}, AllCaptures: true}
	d, err := l.confirm(q)
	must(t, err)
	equal(t, l.short(other, d.Items...), "c c2")
	q.Accept.Records = []string{"nowhere"}
	_, err = l.Preview(jia, me, q)
	is(t, err, refs.ErrNotFound)
}

// Each thing that a preview says is part of what is confirmed. When any of them
// has changed, nobody confirms it, and the answer is the new preview.
func TestOutdated(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,language,account\na,更新很慢,zh,x\nb,更新后慢,zh,x\nc,更新,zh,y\nd,慢,en,z\n")
	definition := l.define(tone())
	w := wording(definition, Expr{All: []Expr{words("更新"), words("慢")}}, "negative")
	rule := l.rule(w)
	ruleset := l.set(definition, labelling(rule))
	search := l.templates(dataset)
	base := asks(ruleset, dataset)
	base.Accept = Accept{Items: l.items(dataset, "a")}
	was := l.preview(base).SHA256
	confirm := func(q Question) error {
		_, err := l.Approve(jia, me, ApproveRequest{l.next(), q, was, ""})
		return err
	}
	outdated := func(err error) {
		t.Helper()
		var old *Outdated
		if is(t, err, refs.ErrConflict); !errors.As(err, &old) || old.Preview.SHA256 == was {
			t.Fatal(err)
		}
	}
	// What is asked.
	zh := base
	zh.Scope = Scope{Languages: []string{"zh"}}
	other := base
	other.Accept = Accept{Items: l.items(dataset, "b")}
	all := base
	all.Accept = Accept{Rule: true}
	templates := base
	templates.Templates = &search
	twin := base
	twin.Dataset = l.data("id,text,language,account\na,更新很慢,zh,x\n")
	twin.Accept = Accept{Items: l.items(twin.Dataset, "a")}
	swapped := base
	swapped.Ruleset = l.set(definition, labelling(rule), drops(words("没有")))
	reworded := base
	w.Text = "同样的条件，换一种说法"
	reworded.Ruleset = l.set(definition, labelling(l.rule(w)))
	for _, q := range []Question{zh, other, all, templates, twin, swapped, reworded} {
		outdated(confirm(q))
	}
	// What it depends on.
	l.made.list = []Use{{"measure", jia, "m", 1, ""}}
	outdated(confirm(base))
	l.made.list = nil
	must(t, confirm(base))
	l.act(dataset, definition, coding.ReturnedEvent, "a", "从头来")

	base.Accept.Items = l.items(dataset, "b")
	was = l.preview(base).SHA256
	l.judge(dataset, definition, "d", "slow") // says nothing here
	was = l.preview(base).SHA256
	l.judge(dataset, definition, "a", "positive") // a new conflict
	outdated(confirm(base))
	was = l.preview(base).SHA256
	l.act(dataset, definition, coding.LockedEvent, "a", "核对过")
	outdated(confirm(base))
	was = l.preview(base).SHA256
	l.judge(dataset, definition, "b", "slow") // the item itself
	outdated(confirm(base))
}

// All members of a preview are part of its digest, and it is the same each time.
func TestPreviewDigest(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := fixture[example](t, "rules.json")
	ruleset, dataset, _ := l.review(x)
	p := l.preview(asks(ruleset, dataset))
	equal(t, l.preview(asks(ruleset, dataset)), p)
	b, err := json.Marshal(p)
	must(t, err)
	var members map[string]json.RawMessage
	must(t, json.Unmarshal(b, &members))
	for name := range members {
		if name == "preview_sha256" {
			continue
		}
		changed := map[string]any{}
		for k, v := range members {
			changed[k] = v
		}
		changed["preview_sha256"] = ""
		if digest(changed) != p.SHA256 {
			t.Fatal("something is not in the digest")
		}
		changed[name] = "changed"
		if digest(changed) == p.SHA256 {
			t.Fatal(name)
		}
	}
	want := strings.Fields("schema ruleset rules dataset definition scope in_force templates mapping authority scripts accept steps destinations hits near_misses conflicts exceptions agreed out denominators affected differences captures shares preview_sha256")
	got := slices.Sorted(keys(members))
	slices.Sort(want)
	equal(t, got, want)
}

// Whoever saw what a rule makes of an item does not judge it on their own any more.
// That holds for a sealed set as for all others, and the preview says nothing about
// the set.
func TestPreviewIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text,score\n"
	for i := range 12 {
		table += "i" + strconv.Itoa(i+10) + "," + map[bool]string{true: "很慢", false: "别的话"}[i%2 == 0] + ",\n"
	}
	dataset, definition := l.data(table+"maybe,NA,\n"), l.define(tone())
	set := l.sealed(dataset, "i10", "i12", "i11", "i13")
	ruleset := l.set(definition, l.gives(definition, Expr{All: []Expr{words("慢"), {Length: &Length{"gt", 0}}}}, "negative"))
	was := l.preview(asks(ruleset, dataset))
	equal(t, []int{len(was.Hits), was.Destinations[NoMatch], was.NearMisses.Total}, []int{6, 6, 6})

	// Without a set the same is shown.
	twin := fresh(t)
	same := twin.data(table + "maybe,NA,\n")
	d2 := twin.define(tone())
	p := twin.preview(asks(twin.set(d2, twin.gives(d2, Expr{All: []Expr{words("慢"), {Length: &Length{"gt", 0}}}}, "negative")), same))
	equal(t, []any{p.Destinations, p.Steps[0].Out, len(p.Hits), p.NearMisses.Total}, []any{was.Destinations, was.Steps[0].Out, len(was.Hits), was.NearMisses.Total})

	// Nothing about an item of the set can be told from a refusal either.
	q := asks(ruleset, dataset)
	q.Accept = Accept{Items: l.items(dataset, "i11", "i15")}
	_, err := l.confirm(q)
	refusedFor(t, err, "no_match:"+l.items(dataset, "i11")[0], "no_match:"+l.items(dataset, "i15")[0])

	set = l.opened(set)
	l.judge(dataset, definition, "i10", "negative")
	l.judge(dataset, definition, "i11")
	l.read(func(r *Reader) error {
		got := map[string]string{}
		list, err := r.References(set, definition)
		for _, x := range list {
			got[l.short(dataset, x.Item)] = x.Standing
		}
		equal(t, []string{got["i10"], got["i11"]}, []string{coding.SeenBefore, coding.SeenBefore}) // a hit and a near miss
		return err
	})
}

// A hit is told as well where a later step takes the item out, so it is no blind
// case of the check set any more.
func TestFilteredIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,好\nc,真慢\n"), l.define(tone())
	set := l.sealed(dataset, "a", "b")
	p := l.preview(asks(l.set(definition, l.gives(definition, words("慢"), "slow"), drops(Expr{Label: "slow"})), dataset))
	equal(t, []int{len(p.Hits), len(p.Out)}, []int{0, 3}) // of b nobody can tell whether it has the label
	set = l.opened(set)
	l.judge(dataset, definition, "a", "slow")
	l.judge(dataset, definition, "b")
	l.read(func(r *Reader) error {
		list, err := r.References(set, definition)
		for _, x := range list {
			equal(t, []string{l.short(dataset, x.Item), x.Standing}, []string{l.short(dataset, x.Item), coding.SeenBefore})
		}
		equal(t, len(list), 2)
		return err
	})
}

// Whoever is told where an item ended, or hears its name in any answer about a
// ruleset, knows something of what the rules make of it. That is noted first, and
// without the note nothing is shown.
func TestShownIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text,language,score,group\nout,慢,en,2,o\nlost,没有话说,zh,2,l\nkept,慢,zh,2,k\ndrop,太慢,zh,2,d\ntwin,慢极了,zh,2,h\nhit,慢,zh,2,h\nodd,慢吗,zh,,q\nnone,好,zh,2,n\n"
	first, second, definition := l.data("id,text,language,score,group\nx,好,zh,2,x\n"), l.data(table), l.define(tone())
	w := wording(definition, words("慢"), "slow")
	w.Exceptions = []Exception{{Dataset: second, Item: l.items(second, "kept")[0], Keep: coding.Undetermined, Reason: "看过"}}
	rule := l.rule(w)
	ruleset := l.set(definition, drops(words("没有")), labelling(rule), drops(Expr{All: []Expr{{Label: "slow"}, words("太")}}),
		merges("text", "asc", "group"), l.gives(definition, field("score", "1"), "negative"))
	q := asks(ruleset, first)
	q.Scope = Scope{Languages: []string{"zh"}}
	l.approves(q)
	l.ran(ruleset, second)
	equal(t, l.noted(second), "")
	want := []string{}
	for _, c := range [][2]string{{OutOfScope, "out"}, {Excepted, "kept"}, {Filtered, "drop lost"}, {Merged, "hit twin"}, {Ambiguous, "odd"}, {Applied, "hit"}, {NoMatch, "none"}} {
		list, err := l.Queue(jia, me, ruleset, second, c[0])
		must(t, err)
		want = append(want, strings.Fields(c[1])...)
		slices.Sort(want)
		want = slices.Compact(want)
		equal(t, []string{c[0], l.mentioned(second, list), l.noted(second)}, []string{c[0], c[1], strings.Join(want, " ")})
	}

	// So does everything else that names items, and it notes those and no others.
	on := func(d refs.Ref, items ...string) Question {
		x := q
		if x.Dataset = d; len(items) > 0 {
			x.Accept = Accept{Items: l.items(d, items...)}
		}
		return x
	}
	for name, c := range map[string]struct {
		run  bool
		show func(refs.Ref) (any, error)
		want string
	}{
		"preview":     {false, func(d refs.Ref) (any, error) { return l.Preview(jia, me, on(d)) }, "drop hit kept lost odd out twin"},
		"swap":        {false, func(d refs.Ref) (any, error) { return l.Swap(jia, me, SwapRequest{on(d), 2, 3}) }, "drop hit kept lost none odd twin"},
		"explanation": {true, func(d refs.Ref) (any, error) { return l.Explain(jia, me, d, l.items(d, "none")[0]) }, "none"},
		"queue":       {true, func(d refs.Ref) (any, error) { return l.Queue(jia, me, ruleset, d, Filtered) }, "drop lost"},
		"outdated": {false, func(d refs.Ref) (any, error) {
			return l.Approve(jia, me, ApproveRequest{l.next(), on(d), "another", ""})
		}, "drop hit kept lost odd out twin"},
		"a refusal": {false, func(d refs.Ref) (any, error) {
			return l.Approve(jia, me, ApproveRequest{l.next(), on(d, "hit", "none", "lost"), l.computed(on(d, "hit", "none", "lost")), ""})
		}, "lost none"},
		"taken over": {false, func(d refs.Ref) (any, error) {
			return l.Approve(jia, me, ApproveRequest{l.next(), on(d, "hit"), l.computed(on(d, "hit")), ""})
		}, "hit"},
		"a judgment that comes too late": {true, func(d refs.Ref) (any, error) {
			return l.Coding.Judge(jia, me, coding.JudgeRequest{RequestID: l.next(), Dataset: d, Definition: definition, Actions: []coding.Action{
				{Type: coding.JudgedEvent, Item: l.items(d, "hit")[0], Labels: l.says(d, "hit", "slow")}, {Type: coding.JudgedEvent, Item: l.items(d, "none")[0], Labels: coding.Labels{}}}})
		}, "hit"},
		"totals": {true, func(d refs.Ref) (any, error) {
			return l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: d})
		}, ""},
		"consequences": {true, func(refs.Ref) (any, error) { return l.Consequences(me, ruleset) }, "hit kept"},
		"correction": {true, func(refs.Ref) (any, error) {
			o, err := l.Correct(jia, me, CorrectionRequest{rule, "x", nil, RuleRequest{Head: l.head(rule.ID, 1), Wording: w}})
			return string(o.Content), err
		}, "hit kept"},
	} {
		d := l.data(table)
		if name == "correction" {
			w.Text = "第二版"
		}
		if c.run {
			l.ran(ruleset, d)
		}
		equal(t, []string{name, l.noted(d)}, []string{name, ""})
		out, err := c.show(d)
		equal(t, []string{name, l.mentioned(d, out, err), l.noted(d)}, []string{name, c.want, c.want})
	}
	last := l.data(table)
	l.ran(ruleset, last)
	l.withdraws(ruleset)
	o, err := l.Choose(jia, me, ChooseRequest{l.next(), ruleset, 1, AcceptCorrection, "看过"})
	must(t, err)
	equal(t, []string{l.mentioned(last, string(o.Content)), l.noted(last)}, []string{"hit kept", "hit kept"})

	again := l.data(table)
	next := l.set(definition, labelling(rule))
	l.approves(asks(next, first))
	l.ran(next, again)
	missed := ApproveRequest{l.next(), asks(next, again), "", ""}
	missed.Accept = Accept{Items: l.items(again, "none")}
	missed.PreviewSHA256 = l.computed(missed.Question)
	open := filepath.Join(l.dir, "intents/jia@synthetic")
	must(t, os.Chmod(open, 0500))
	list, err := l.Queue(jia, me, next, again, Applied)
	x, err2 := l.Explain(jia, me, again, l.items(again, "hit")[0])
	_, err3 := l.Approve(jia, me, missed)
	_, err4 := l.Coding.Judge(jia, me, coding.JudgeRequest{RequestID: l.next(), Dataset: again, Definition: definition,
		Actions: []coding.Action{{Type: coding.JudgedEvent, Item: l.items(again, "hit")[0], Labels: l.says(again, "hit", "slow")}}})
	must(t, os.Chmod(open, 0700))
	if err == nil || list != nil || err2 == nil || x != nil || err3 == nil || err4 == nil || l.mentioned(again, err, err2, err3, err4) != "" {
		t.Fatal("shown without a note", err, list, err2, x, err3, err4)
	}
}

// An answer about one ruleset can show what another one gave an item before, or gives
// it now. That is noted of the other one as well.
func TestSeenOfAnother(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		show func(l *lab, a, b, dataset, definition refs.Ref) (any, error)
		want string
	}{
		"preview": {func(l *lab, _, b, d, _ refs.Ref) (any, error) { return l.Preview(jia, me, asks(b, d)) }, "A:x B:x"},
		"queue": {func(l *lab, _, b, d, _ refs.Ref) (any, error) {
			l.ran(b, d)
			return l.Queue(jia, me, b, d, Filtered)
		}, "A:x B:x"},
		"queue, labelled since": {func(l *lab, a, _, d, definition refs.Ref) (any, error) {
			c := l.set(definition, l.gives(definition, words("好"), "crash"))
			l.approves(asks(c, l.data("id,text\nz,别的\n")))
			l.ran(c, d) // after a, which found nothing there
			list, err := l.Queue(jia, me, a, d, NoMatch)
			equal(l.t, l.seenOf(d, a, c), "A:m A:n B:m B:n")
			return list, err
		}, ""},
		"explanation": {func(l *lab, a, b, d, _ refs.Ref) (any, error) {
			l.ran(b, d)
			return l.Explain(jia, me, d, l.items(d, "x")[0])
		}, "A:x B:x"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, a, b, dataset, definition := twoRulesets(t)
			_, err := c.show(l, a, b, dataset, definition)
			if must(t, err); c.want != "" {
				equal(t, l.seenOf(dataset, a, b), c.want)
			}
		})
	}
}

// twoRulesets both have an approval. The first ran on a dataset where the second
// takes out one of its hits before it looks for anything.
func twoRulesets(t *testing.T) (l *lab, a, b, dataset, definition refs.Ref) {
	l = fresh(t)
	first := l.data("id,text\nz,别的\n")
	dataset, definition = l.data("id,text\nx,慢广告\ny,慢\nn,好\nm,还好\n"), l.define(tone())
	a = l.set(definition, l.gives(definition, words("慢"), "slow"))
	b = l.set(definition, drops(words("广告")), l.gives(definition, words("没有"), "crash"))
	l.approves(asks(a, first))
	l.approves(asks(b, first))
	l.ran(a, dataset)
	return l, a, b, dataset, definition
}

// So a case of a closed set that any answer names is no blind one, and one that none
// has named still is.
func TestNamedCaseIsSeen(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		show func(l *lab, a, b, dataset refs.Ref) (any, error)
		want string
	}{
		"nothing": {func(l *lab, _, b, d refs.Ref) (any, error) { return l.ran(b, d), nil }, ""},
		"preview": {func(l *lab, _, b, d refs.Ref) (any, error) { return l.Preview(jia, me, asks(b, d)) }, "x"},
		"queue": {func(l *lab, _, b, d refs.Ref) (any, error) {
			l.ran(b, d)
			return l.Queue(jia, me, b, d, Filtered)
		}, "x"},
		"refusal": {func(l *lab, _, b, d refs.Ref) (any, error) {
			q := asks(b, d)
			q.Accept = Accept{Items: l.items(d, "n")}
			_, err := l.Approve(jia, me, ApproveRequest{l.next(), q, l.computed(q), ""})
			refusedFor(l.t, err, "no_match:"+l.items(d, "n")[0])
			return err, nil
		}, "n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, a, b, dataset, definition := twoRulesets(t)
			set := l.sealed(dataset, "x", "n", "m")
			out, err := c.show(l, a, b, dataset)
			must(t, err)
			equal(t, l.mentioned(dataset, out), c.want)
			set = l.opened(set)
			for _, name := range []string{"x", "n", "m"} {
				l.judge(dataset, definition, name)
			}
			l.read(func(r *Reader) error {
				list, err := r.References(set, definition)
				equal(t, len(list), 3)
				for _, x := range list {
					name := l.short(dataset, x.Item)
					equal(t, []string{name, x.Standing}, []string{name, map[bool]string{true: coding.SeenBefore, false: coding.Independent}[name == c.want]})
				}
				return err
			})
		})
	}
}

// That a rule hits an item is told as well where the item cannot have a label. Of
// an item that no rule hits nothing is told but how many there are.
func TestAmbiguousIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text,score\na,NA,1\nb,NA,2\n"), l.define(tone())
	p := l.preview(asks(l.set(definition, l.gives(definition, field("score", "1"), "slow")), dataset))
	equal(t, []any{len(p.Out), l.short(dataset, p.Out[0].Item), p.Out[0].Reasons}, []any{1, "a", []string{"text_missing"}})
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		if err == nil {
			equal(t, []any{len(g.Events), g.Events[0].Type, l.short(dataset, g.Events[0].Item)}, []any{1, coding.SeenEvent, "a"})
		}
		return err
	})
}

// A preview writes nothing but that it was seen, and that only once.
func TestPreviewWritesNothing(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,慢\nb,快\n")
	definition := l.define(tone())
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"))
	l.preview(asks(ruleset, dataset))
	was := tree(t, l.dir)
	log := ""
	for name, b := range was {
		if strings.HasSuffix(name, "events.jsonl") {
			log += b
		}
	}
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, `"seen"`) || strings.Contains(log, `"slow"`) {
		t.Fatal(log)
	}
	l.preview(asks(ruleset, dataset))
	equal(t, tree(t, l.dir), was)
	_, err := l.Preview(jia, bot, asks(ruleset, dataset))
	is(t, err, refs.ErrIdentity)
}

// The items most like a hit come first, and there are fifty at most.
func TestNearMisses(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text,score\nhit,更新之后每次打开都要等很久很久,1\nnear1,更新之后每次打开都要等很久,\nnear2,更新之后每次打开都要等很久很久,2\n"
	for i := range 60 {
		table += "z" + strconv.Itoa(i+10) + ",更新了第" + strconv.Itoa(i) + "次,2\n"
	}
	dataset, definition := l.data(table+"two,别的,2\nhalf,别的,\n"), l.define(tone())
	ruleset := l.set(definition, l.gives(definition, Expr{All: []Expr{words("更新"), field("score", "1")}}, "slow"))
	n := l.preview(asks(ruleset, dataset)).NearMisses
	equal(t, []any{n.Total, len(n.Candidates), n.NotRanked, l.short(dataset, n.Candidates[0].Item), n.Candidates[0].Sim, n.Candidates[0].Rules[0].Place}, []any{61, mostNear, false, "near2", 1, 1})
	for i := range n.Candidates[1:] {
		a, b := n.Candidates[i], n.Candidates[i+1]
		if a.Sim < b.Sim || a.Sim == b.Sim && a.Item >= b.Item {
			t.Fatal(a, b)
		}
	}
	// One that lacks the column is ambiguous and no near miss, nor is one for which
	// another condition fails as well.
	if slices.ContainsFunc(n.Candidates, func(x Near) bool { return x.Item == l.items(dataset, "near1")[0] }) {
		t.Fatal("not known is not a miss")
	}

	// They are items: however many rules miss one, it counts once and takes no place
	// of another one.
	dataset = l.data("id,text,score\nhit,更新后很慢,1\nx,更新后很慢,2\ny,更新前也慢,2\nz,别的,2\n")
	steps := []Step{}
	for i := range 50 {
		steps = append(steps, l.gives(definition, Expr{All: []Expr{words("更新", "x"+strconv.Itoa(i)), field("score", "1")}}, "slow"))
	}
	n = l.preview(asks(l.set(definition, steps...), dataset)).NearMisses
	equal(t, []any{n.Total, len(n.Candidates), l.short(dataset, n.Candidates[0].Item), l.short(dataset, n.Candidates[1].Item)}, []any{2, 2, "x", "y"})
	for _, c := range n.Candidates {
		equal(t, []any{len(c.Rules), c.Rules[0], c.Rules[49].Rule}, []any{50, Missed{*steps[0].Rule, field("score", "1"), 1}, *steps[49].Rule})
	}
	other := l.gives(definition, Expr{All: []Expr{words("没有"), field("score", "2")}}, "slow")
	n = l.preview(asks(l.set(definition, steps[0], other), dataset)).NearMisses
	equal(t, []int{n.Total, len(n.Candidates[0].Rules)}, []int{3, 2})
	equal(t, []int{n.Candidates[0].Rules[0].Place, n.Candidates[0].Rules[1].Place}, []int{1, 0})
}

func TestNotRanked(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text,score\n"
	for i := range 60 {
		table += "h" + strconv.Itoa(i) + "," + strings.Repeat("甲", 3000+i) + ",1\nn" + strconv.Itoa(i) + "," + strings.Repeat("甲", 3500+i) + ",2\n"
	}
	dataset, definition := l.data(table), l.define(tone())
	rule := l.gives(definition, Expr{All: []Expr{words("甲"), field("score", "1")}}, "slow")
	twice := l.gives(definition, Expr{All: []Expr{words("甲", "乙"), field("score", "1")}}, "slow")
	n := l.preview(asks(l.set(definition, rule, twice), dataset))
	equal(t, []any{n.NearMisses, len(n.Hits)}, []any{NearMisses{60, true, []Near{}}, 60})
}

func TestAcceptShape(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]Accept{`"rule"`: {Rule: true}, `{"items":["a"]}`: {Items: []string{"a"}}, `{"records":["a"],"all_captures":true}`: {Records: []string{"a"}, AllCaptures: true}} {
		var a Accept
		must(t, fs.Decode([]byte(text), &a))
		b, err := json.Marshal(a)
		must(t, err)
		if string(b) != text || a.Rule != want.Rule || !slices.Equal(a.Items, want.Items) || !slices.Equal(a.Records, want.Records) {
			t.Fatal(text, a, string(b))
		}
		must(t, a.check())
	}
	for _, text := range []string{`"all"`, `{"rules":[]}`, `1`} {
		var a Accept
		if fs.Decode([]byte(text), &a) == nil {
			t.Fatal(text)
		}
	}
}
