package coding

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// An assistant can propose what a first set is made of. Where the cases came
// from and that they were picked on purpose stays with the set.
func TestP11_R07_05_First(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	q := SuggestionRequest{RequestID: l.next(), Tool: SuggestSample, Dataset: dataset, Definition: definition}
	for item, kind := range map[string]string{"a": "positive", "b": "negative", "c": "boundary", "d": "some"} {
		q.Proposals = append(q.Proposals, Proposal{Item: l.ids(item)[0], Kind: kind, Reason: "机密理由" + item, Quote: l.item(dataset, item).Text})
	}
	o, err := l.Submit(study, bot, l.grant(dataset, nil, "a", "b", "c", "d"), q)
	must(t, err)
	x, err := refs.Read[Suggestion](o)
	must(t, err)
	equal(t, []string{l.short(x.Items), l.short(x.Void)}, []string{"a b c", "d"})
	if strings.Contains(string(o.Content), "机密") || strings.Contains(string(o.Content), "boundary") {
		t.Fatal(string(o.Content))
	}

	accept := func(change func(*SampleRequest)) (refs.Object, error) {
		q := SampleRequest{Head: l.head("", 0), Suggestion: o.Ref, Items: l.ids("a", "c"), Reason: "先看两头"}
		change(&q)
		return l.AcceptSample(study, me, q)
	}
	_, err = accept(func(q *SampleRequest) { q.Reason = " " })
	refused(t, err, "reason_missing")
	_, err = accept(func(q *SampleRequest) { q.Items = l.ids("d") })
	names(t, err, "items")
	_, err = accept(func(q *SampleRequest) { q.Items = []string{} })
	names(t, err, "items")
	label := l.proposes(dataset, nil, definition, "0.5", "bad", "a")
	_, err = accept(func(q *SampleRequest) { q.Suggestion = label })
	names(t, err, "suggestion")
	_, err = l.AcceptSample(study, bot, SampleRequest{Head: l.head("", 0), Suggestion: o.Ref, Reason: "我自己要"})
	is(t, err, refs.ErrIdentity)

	drafted, err := accept(func(*SampleRequest) {})
	must(t, err)
	v := l.view(drafted.Ref.ID)
	equal(t, []any{v.Role, v.State, v.Origin}, []any{Dev, Drafted, o.Ref})
	items := []string{}
	for _, c := range v.Details.Items {
		equal(t, []string{c.Via, c.Prob}, []string{Purposive, ""})
		items = append(items, c.Item)
	}
	equal(t, l.short(items), "a c")
	refused(t, l.Reject(study, me, RejectRequest{l.next(), o.Ref, "不要了"}), "already_adopted")
	refused(t, l.Reject(study, me, RejectRequest{l.next(), label, ""}), "reason_missing")
	must(t, l.Reject(study, me, RejectRequest{l.next(), label, "太泛"}))
	is(t, l.Reject(study, bot, RejectRequest{l.next(), label, "太泛"}), refs.ErrIdentity)
	l.read(func(r *Reader) error {
		d, err := r.Standing("suggestion_adopt", o.Ref, nil)
		must(t, err)
		equal(t, []any{d.Kind, d.Reason}, []any{"suggestion_adopt", "先看两头"})
		d, err = r.Standing("suggestion_reject", label, nil)
		equal(t, d.Reason, "太泛")
		return err
	})
	// Neither tells anything about an item before it is judged.
	_, err = l.Open(study, me, OpenRequest{l.next(), nil, o.Ref, l.ids("a")[0]})
	is(t, err, refs.ErrConflict)
	all, err := accept(func(q *SampleRequest) { q.Items = nil })
	must(t, err)
	equal(t, l.cases(all.Ref), "a b c")
}

// A proposal that breaks a rule is void, and nobody hears which rule it was.
func TestSubmit(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve + "m,NA\nn,慢慢慢\n")
	definition := l.define(tone())
	full := l.grant(dataset, nil, "a", "b", "n", "m")
	submit := func(tool string, change func(*Proposal)) (refs.Object, error) {
		p := Proposal{Item: l.ids("a")[0], Labels: l.says(dataset, "a", "bad"), Confidence: "0.9", Reason: "慢", Quote: "很慢"}
		switch tool {
		case SuggestSimilar:
			p.Labels, p.Confidence, p.Similar = nil, "", []Similar{{l.ids("n")[0], "similar", "也说慢", "慢慢", "semantic", "程度不同"}}
		case SuggestSample:
			p.Labels, p.Confidence, p.Kind = nil, "", "rare"
		}
		change(&p)
		return l.Submit(study, bot, full, SuggestionRequest{RequestID: l.next(), Tool: tool, Dataset: dataset, Definition: definition, Proposals: []Proposal{p}})
	}
	void := func(tool string, change func(*Proposal)) bool {
		t.Helper()
		o, err := submit(tool, change)
		must(t, err)
		x, err := refs.Read[Suggestion](o)
		must(t, err)
		return len(x.Items) == 0 && len(x.Void) == 1
	}
	for _, tool := range []string{SuggestLabel, SuggestSimilar, SuggestSample} {
		if void(tool, func(*Proposal) {}) {
			t.Fatal(tool, "is void")
		}
		for i, change := range []func(*Proposal){
			func(p *Proposal) { p.Quote = "不慢" },
			func(p *Proposal) { p.Quote = "" },
			func(p *Proposal) { p.Reason = "" },
			func(p *Proposal) { p.Reason = "\xff" },
			func(p *Proposal) { p.Item, p.Quote = l.ids("m")[0], "NA" },
		} {
			if !void(tool, change) {
				t.Error(tool, i)
			}
		}
	}
	for i, change := range []func(*Proposal){
		func(p *Proposal) { p.Labels = nil }, func(p *Proposal) { p.Confidence = "" }, func(p *Proposal) { p.Confidence = "1.1" }, func(p *Proposal) { p.Confidence = "9e-1" },
		func(p *Proposal) { p.Labels[0].Label = "fast" }, func(p *Proposal) { p.Labels[0].Spans[0].Quote = "不慢" }, func(p *Proposal) { p.Kind = "rare" },
		func(p *Proposal) { p.Similar = []Similar{} },
	} {
		if !void(SuggestLabel, change) {
			t.Error("label", i)
		}
	}
	for i, change := range []func(*Proposal){
		func(p *Proposal) { p.Similar = []Similar{} }, func(p *Proposal) { p.Similar[0].Relation = "same" }, func(p *Proposal) { p.Similar[0].Category = "literal" }, func(p *Proposal) { p.Similar[0].Reason = "" },
		func(p *Proposal) { p.Similar[0].Quote = "快" }, func(p *Proposal) { p.Similar[0].Item = p.Item }, func(p *Proposal) { p.Confidence = "1" }, func(p *Proposal) { p.Kind = "rare" },
	} {
		if !void(SuggestSimilar, change) {
			t.Error("similar", i)
		}
	}
	for i, change := range []func(*Proposal){
		func(p *Proposal) { p.Kind = "" }, func(p *Proposal) { p.Confidence = "1" }, func(p *Proposal) { p.Similar = []Similar{} },
	} {
		if !void(SuggestSample, change) {
			t.Error("sample", i)
		}
	}

	// It may leave out where a quote is, if there is only one such place.
	if void(SuggestLabel, func(p *Proposal) { p.Labels[0].Spans[0] = Evidence{Quote: "慢"} }) {
		t.Error("not found")
	}
	if !void(SuggestLabel, func(p *Proposal) {
		p.Item, p.Quote, p.Labels = l.ids("n")[0], "慢慢慢", []LabelClaim{{Label: "bad", Count: 1, Spans: []Evidence{{Quote: "慢"}}}}
	}) {
		t.Error("one of three places")
	}
	for from, fine := range map[int]bool{-1: false, 0: true, 1: true, 2: false} { // of two that overlap
		at := library.Span{from, from + 2}
		if from < 0 {
			at = library.Span{}
		}
		o, err := submit(SuggestLabel, func(p *Proposal) {
			p.Item, p.Quote, p.Labels = l.ids("n")[0], "慢慢慢", []LabelClaim{{Label: "bad", Count: 1, Spans: []Evidence{{at, "慢慢"}}}}
		})
		must(t, err)
		x, err := refs.Read[Suggestion](o)
		must(t, err)
		equal(t, len(x.Items) == 1, fine)
		if fine {
			l.read(func(r *Reader) error {
				all, err := reveal[proposals](r, x.SealedSHA256)
				equal(t, all.List[0].Labels[0].Spans[0].Span, at)
				return err
			})
		}
	}

	labels := l.says(dataset, "a", "bad")
	labels[0].Spans[0].Span = Evidence{}.Span
	again := SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Definition: definition,
		Proposals: []Proposal{{Item: l.ids("a")[0], Labels: labels, Confidence: "0.5", Reason: "慢", Quote: "慢"}}}
	first, err := l.Submit(study, bot, l.grant(dataset, nil, "a"), again)
	must(t, err)
	second, err := l.Submit(study, bot, l.grant(dataset, nil, "a"), again)
	must(t, err)
	equal(t, second.Ref, first.Ref)

	// Nothing about items that were not granted, and nothing by the researcher.
	_, err = submit(SuggestLabel, func(p *Proposal) { p.Item = l.ids("c")[0] })
	refused(t, err, "not_granted")
	_, err = submit(SuggestSimilar, func(p *Proposal) { p.Similar[0].Item = l.ids("c")[0] })
	refused(t, err, "not_granted")
	_, err = submit("suggest_rule", func(*Proposal) {})
	names(t, err, "tool")
	set := l.dev(dataset, "a")
	q := SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Set: &set, Definition: definition, Proposals: []Proposal{{Item: l.ids("a")[0]}}}
	_, err = l.Submit(study, bot, full, q)
	refused(t, err, "not_granted")
	_, err = l.Submit(study, bot, l.grant(l.again(dataset), &set, "a"), q)
	refused(t, err, "not_granted")
	g := l.grant(dataset, &set, "a")
	g.Study.ID = "p12"
	_, err = l.Submit(study, bot, g, q)
	refused(t, err, "not_granted")
	_, err = l.Submit(study, me, l.grant(dataset, &set, "a"), q)
	is(t, err, refs.ErrIdentity)
	q.Proposals = append(q.Proposals, q.Proposals[0])
	_, err = l.Submit(study, bot, l.grant(dataset, &set, "a"), q)
	names(t, err, "proposals")
	q.Proposals = nil
	_, err = l.Submit(study, bot, l.grant(dataset, &set, "a"), q)
	names(t, err, "proposals")
}

// A similar case tells something about both items, so both have to be judged.
func TestSimilar(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	similar := func(item, relation string) Similar {
		return Similar{Item: l.ids(item)[0], Relation: relation, Reason: "机密理由" + item, Quote: l.item(dataset, item).Text}
	}
	o, err := l.Submit(study, bot, l.grant(dataset, nil, "a", "b", "c"), SuggestionRequest{RequestID: l.next(), Tool: SuggestSimilar, Dataset: dataset, Definition: definition,
		Proposals: []Proposal{{Item: l.ids("a")[0], Reason: "都说性能", Quote: "慢", Similar: []Similar{similar("c", "similar"), similar("b", "counter")}}}})
	must(t, err)
	look := func() Card {
		t.Helper()
		c, err := l.Open(study, me, OpenRequest{l.next(), nil, o.Ref, l.ids("a")[0]})
		must(t, err)
		return c
	}
	hidden := func(by refs.Actor) (list []string) {
		l.read(func(r *Reader) (err error) { list, err = r.Hidden(by, o.Ref, l.ids("a")[0]); return err })
		return list
	}
	l.judge(dataset, nil, definition, "a", "bad")
	c := look()
	equal(t, []any{len(c.Proposal.Similar), c.Later}, []any{0, []Card{{Suggestion: o.Ref, Item: l.ids("b")[0], Withheld: true}, {Suggestion: o.Ref, Item: l.ids("c")[0], Withheld: true}}})
	equal(t, []any{c.Proposal.Reason, hidden(me)}, []any{"", []string{"similar", "reason"}})
	l.judge(dataset, nil, definition, "c", "bad")
	c = look()
	equal(t, []any{c.Proposal.Similar, len(c.Later)}, []any{[]Similar{similar("c", "similar")}, 1})
	l.judge(dataset, nil, definition, "b", "good")
	c = look()
	equal(t, []any{c.Proposal.Reason, len(c.Later)}, []any{"都说性能", 0})
	equal(t, hidden(me), []string{})
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		must(t, err)
		seen := []string{}
		for _, e := range g.Events {
			if e.Type == SeenEvent {
				seen = append(seen, e.Item)
			}
		}
		equal(t, l.short(seen), "a b c")
		return nil
	})

	// The number of a request that showed less cannot be used to see more.
	e := l.judge(dataset, nil, definition, "a", "bad")
	x, err := l.Submit(study, bot, l.grant(dataset, nil, "a", "d"), SuggestionRequest{RequestID: l.next(), Tool: SuggestSimilar, Dataset: dataset, Definition: definition,
		Proposals: []Proposal{{Item: e.Item, Reason: "都说性能", Quote: "慢", Similar: []Similar{similar("d", "counter")}}}})
	must(t, err)
	q := OpenRequest{l.next(), nil, x.Ref, e.Item}
	_, err = l.Open(study, me, q)
	must(t, err)
	l.judge(dataset, nil, definition, "d", "good")
	c, err = l.Open(study, me, q)
	must(t, err)
	equal(t, []any{c.Proposal.Reason, len(c.Later)}, []any{"", 1})
}

// Who may see which part of a proposal, wherever a copy of it is.
func TestHidden(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	x := l.proposes(dataset, nil, definition, "0.9", "bad", "a", "b")
	stranger := refs.Assistant("job-2", "seat-1")
	check := func(by refs.Actor, ref refs.Ref, item string, want []string) {
		t.Helper()
		l.read(func(r *Reader) error {
			got, err := r.Hidden(by, ref, item)
			equal(t, got, want)
			return err
		})
	}
	job := func(by refs.Actor, job string, want bool) {
		t.Helper()
		l.read(func(r *Reader) error {
			got, err := r.HiddenJob(by, job)
			equal(t, got, want)
			return err
		})
	}
	a, b := l.ids("a")[0], l.ids("b")[0]
	check(me, x, a, secret)
	check(bot, x, a, []string{})
	check(stranger, x, a, secret)
	unknown := x
	unknown.ID = "suggestion-unknown"
	check(me, unknown, a, secret)
	check(me, x, l.ids("c")[0], secret)
	_, err := l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids("c")[0]})
	is(t, err, refs.ErrNotFound)
	job(me, "job-1", true)
	for _, item := range []string{"a", "b"} {
		l.judge(dataset, nil, definition, item, "good")
		job(me, "job-1", true)
		_, err := l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids(item)[0]})
		must(t, err)
	}
	check(me, x, a, []string{})
	check(me, x, b, []string{})
	check(stranger, x, a, secret) // that the researcher saw it tells no other job
	job(me, "job-1", false)
	job(me, "job-9", true) // which may still write something
	job(bot, "job-1", false)
	job(stranger, "job-1", true)

	// What was void cannot be opened, so the words of the job stay closed.
	p := Proposal{Item: a, Labels: l.says(dataset, "a", "bad"), Confidence: "0.9", Reason: "慢", Quote: "不在原文"}
	_, err = l.Submit(study, bot, l.grant(dataset, nil, "a"), SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Definition: definition, Proposals: []Proposal{p}})
	must(t, err)
	job(me, "job-1", true)
	l.read(func(r *Reader) error {
		cards, err := r.Cards(dataset)
		equal(t, []any{len(cards), cards[0].Proposal.Reason}, []any{2, "机密理由a"})
		return err
	})
}

func TestParseExcerpts(t *testing.T) {
	t.Parallel()
	set := refs.Ref{Study: study, Kind: "coding_set", ID: "s", Version: 1, SHA256: strings.Repeat("0", 64)}
	dataset := refs.Ref{Study: study, Kind: "dataset", ID: "d", SHA256: strings.Repeat("0", 64)}
	fine := Excerpts{study, nil, dataset, &set, []string{"a"}, []string{"text"}}
	text := func(change func(map[string]any)) []byte {
		b, err := json.Marshal(fine)
		must(t, err)
		m := map[string]any{}
		must(t, json.Unmarshal(b, &m))
		change(m)
		b, err = json.Marshal(m)
		must(t, err)
		return b
	}
	x, err := ParseExcerpts(text(func(map[string]any) {}))
	must(t, err)
	equal(t, x, fine)
	x, err = ParseExcerpts(text(func(m map[string]any) { m["set"] = nil }))
	must(t, err)
	if x.Set != nil {
		t.Fatal(x)
	}
	elsewhere := set
	elsewhere.Study.ID = "p12"
	nowhere, second := dataset, dataset
	nowhere.Study, second.Version = refs.Study{}, -1
	unborn := set
	unborn.Version = 0
	for i, change := range []func(map[string]any){
		func(m map[string]any) { m["more"] = 1 }, func(m map[string]any) { delete(m, "set") }, func(m map[string]any) { delete(m, "run") },
		func(m map[string]any) { m["run"] = set }, func(m map[string]any) { m["dataset"] = set }, func(m map[string]any) { m["set"] = dataset }, func(m map[string]any) { m["set"] = elsewhere },
		func(m map[string]any) { m["dataset"] = second }, func(m map[string]any) { m["set"] = unborn },
		func(m map[string]any) { m["items"] = []string{} }, func(m map[string]any) { m["items"] = []string{"a", "a"} },
		func(m map[string]any) { m["fields"] = []string{} }, func(m map[string]any) { m["fields"] = []string{"account"} }, func(m map[string]any) { m["fields"] = []string{"text", "text"} },
		func(m map[string]any) { m["study"] = refs.Study{} }, func(m map[string]any) { m["study"], m["dataset"], m["set"] = refs.Study{}, nowhere, nil },
	} {
		if _, err := ParseExcerpts(text(change)); err == nil {
			t.Error("accepted", i)
		}
	}
}

// Only the granted fields of the granted items go out, and no word of others.
// The object of a grant is looked at in the same way wherever one is used, and
// nothing comes of one that is wrong.
func TestGrantsThatAreNone(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,很慢,张三\nb,不错,李四\n")
	definition := l.define(tone())
	set := l.dev(dataset, "a")
	files := tree(t, l.dir)
	for name, c := range map[string]struct {
		change func(*Excerpts)
		want   error
	}{
		"study": {func(g *Excerpts) { g.Study.ID = "p12" }, refs.ErrStudy}, "set of another study": {func(g *Excerpts) { x := set; x.Study.ID = "p12"; g.Set = &x }, refs.ErrStudy},
		"set": {func(g *Excerpts) { g.Set = &dataset }, refs.ErrKind}, "dataset": {func(g *Excerpts) { g.Dataset = set }, refs.ErrKind},
		"version": {func(g *Excerpts) { g.Dataset.Version = -1 }, refs.ErrNotFound}, "version of the set": {func(g *Excerpts) { x := set; x.Version = 0; g.Set = &x }, refs.ErrNotFound},
		"run": {func(g *Excerpts) { g.Run = &set }, refs.ErrInvalid}, "field": {func(g *Excerpts) { g.Fields = []string{"text", "account"} }, refs.ErrInvalid},
		"no field": {func(g *Excerpts) { g.Fields = nil }, refs.ErrInvalid}, "field twice": {func(g *Excerpts) { g.Fields = []string{"text", "text"} }, refs.ErrInvalid},
		"item twice": {func(g *Excerpts) { g.Items = append(g.Items, g.Items[0]) }, refs.ErrInvalid}, "no item": {func(g *Excerpts) { g.Items = nil }, refs.ErrInvalid},
		"nothing wrong": {func(*Excerpts) {}, nil},
	} {
		g := l.grant(dataset, nil, "a")
		c.change(&g)
		var x Released
		err := l.Read(study, func(r *Reader) (err error) { x, err = r.Release(g, definition, "full"); return err })
		if !errors.Is(err, c.want) || err != nil && len(x.Items) > 0 {
			t.Error(name, "release", err, x)
		}
		_, err = ParseExcerpts(body(g))
		if (err == nil) != (c.want == nil) {
			t.Error(name, "parse", err)
		}
		if c.want == nil {
			continue
		}
		q := SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: g.Dataset, Set: g.Set, Definition: definition,
			Proposals: []Proposal{{Item: l.ids("a")[0], Labels: l.says(dataset, "a", "bad"), Confidence: "0.9", Reason: "慢", Quote: "很慢"}}}
		if _, err = l.Submit(study, bot, g, q); err == nil || name != "study" && !errors.Is(err, c.want) {
			t.Error(name, "submit", err)
		}
	}
	equal(t, tree(t, l.dir), files)
}

func TestRelease(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account,app,product,language\na,很慢,张三,2.0,软件,zh\nb,不错,李四,1.0,软件,zh\nc,卡顿,王五,1.0,软件,zh\nd,NA,赵六,1.0,软件,zh\ne,同一人的另一句话,张三,1.0,软件,zh\n")
	definition := l.define(tone(), l.shows(dataset, "a"), l.shows(dataset, "b"))
	release := func(g Excerpts, level string) (x Released, err error) {
		err = l.Read(study, func(r *Reader) (err error) { x, err = r.Release(g, definition, level); return err })
		return x, err
	}
	x, err := release(l.grant(dataset, nil, "a", "d"), "excerpt")
	must(t, err)
	b, err := json.Marshal(x)
	must(t, err)
	for _, foreign := range []string{"不错", "卡顿", "张三", "李四", "2.0", "软件", "同一人"} {
		if strings.Contains(string(b), foreign) {
			t.Error("sent", foreign, string(b))
		}
	}
	equal(t, []any{len(x.Examples), *x.Items[0].Text, x.Items[1].Text, x.Items[1].Missing}, []any{1, "很慢", nil, "not_collected"})
	g := l.grant(dataset, nil, "b")
	g.Fields = []string{"app_version", "product", "language", "source"}
	x, err = release(g, "full")
	must(t, err)
	equal(t, []any{x.Items, len(x.Examples)}, []any{[]ReleasedItems{{Item: l.ids("b")[0], AppVersion: "1.0", Language: "zh", Product: "软件", Source: "store"}}, 0})

	for _, level := range []string{"summary", "none", ""} {
		_, err = release(l.grant(dataset, nil, "a"), level)
		refused(t, err, "channel_level")
	}
	g = l.grant(dataset, nil, "a")
	g.Dataset.Version = -1
	_, err = release(g, "excerpt")
	is(t, err, refs.ErrNotFound)
	g = l.grant(dataset, nil, "a")
	g.Items = append(g.Items, "nobody")
	_, err = release(g, "excerpt")
	refused(t, err, "items_not_allowed")

	set := l.dev(dataset, "a", "b")
	_, err = release(l.grant(dataset, &set, "a", "b"), "excerpt")
	must(t, err)
	_, err = release(l.grant(dataset, &set, "a", "c"), "excerpt")
	refused(t, err, "items_not_allowed")

	// Without a set, neither the cases of a closed one nor their relatives.
	l = fresh(t)
	dataset = l.data("id,text,account\na,很慢,张三\nb,不错,李四\ne,同一人的另一句话,张三\n")
	definition = l.define(tone())
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Strata: []Stratum{{"s", "rare", Rule{Items: l.ids("a")}, 1}}}})
	must(t, err)
	for _, item := range []string{"a", "e"} {
		_, err = release(l.grant(dataset, nil, item), "excerpt")
		refused(t, err, "items_not_allowed")
		_, err = l.Submit(study, bot, l.grant(dataset, nil, item), SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Definition: definition, Proposals: []Proposal{{Item: l.ids(item)[0]}}})
		refused(t, err, "items_not_allowed")
	}
	_, err = release(l.grant(dataset, nil, "b"), "excerpt")
	must(t, err)
	l.opened(l.sealed(o.Ref))
	_, err = release(l.grant(dataset, nil, "a", "e"), "excerpt")
	must(t, err)
}

// Files that do not belong together are damage and not an answer.
func TestDamaged(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	x := l.proposes(dataset, nil, definition, "0.9", "bad", "a")
	l.judge(dataset, nil, definition, "a", "good")
	put := func(kind string, content any) refs.Ref {
		res, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: bot, Locks: locks}, func(tx *refs.Tx) error {
			_, err := tx.Put(kind, "x"+fmt.Sprint(l.calls), 0, content)
			return err
		})
		must(t, err)
		return res.Outputs[0].Ref
	}
	look := func(x refs.Ref) error {
		_, err := l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids("a")[0]})
		return err
	}
	sha, err := l.hide(study, proposals{List: []Proposal{}})
	must(t, err)
	is(t, look(put("coding_suggestion", Suggestion{Tool: SuggestLabel, Dataset: dataset, Definition: definition, ProposedBy: bot, Items: l.ids("a"), Void: []string{}, SealedSHA256: sha})), refs.ErrDamaged)

	files, err := filepath.Glob(l.dir + "/coding/*/sealed/*")
	must(t, err)
	for _, name := range files {
		b, err := os.ReadFile(name)
		must(t, err)
		must(t, os.WriteFile(name, append(b, ' '), 0600))
	}
	is(t, look(x), refs.ErrDamaged)
	for _, name := range files {
		must(t, os.Remove(name))
	}
	is(t, look(x), refs.ErrDamaged)

	var d rawdata.Dataset
	must(t, l.Raw.Read(study, func(r *rawdata.Reader) (err error) { d, err = r.Dataset(dataset); return err }))
	d.Schemas = []refs.Ref{}
	odd := put("dataset", d)
	is(t, l.Read(study, func(r *Reader) error { _, err := r.Frame(odd); return err }), refs.ErrDamaged)
}

func (l *lab) grant(dataset refs.Ref, set *refs.Ref, items ...string) Excerpts {
	return Excerpts{Study: study, Dataset: dataset, Set: set, Items: l.ids(items...), Fields: []string{"text"}}
}

// proposes is what the assistant thinks the labels of some items are.
func (l *lab) proposes(dataset refs.Ref, set *refs.Ref, definition refs.Ref, confidence string, label string, items ...string) refs.Ref {
	l.t.Helper()
	q := SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Set: set, Definition: definition}
	for _, i := range items {
		q.Proposals = append(q.Proposals, Proposal{Item: l.ids(i)[0], Labels: l.says(dataset, i, label), Confidence: confidence, Reason: "机密理由" + i, Quote: l.item(dataset, i).Text})
	}
	o, err := l.Submit(study, bot, l.grant(dataset, set, items...), q)
	must(l.t, err)
	return o.Ref
}

// The same record in another dataset is still the record that was seen.
func TestSeenElsewhere(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	first := l.data(twelve)
	definition := l.define(tone())
	l.judge(first, nil, definition, "a", "bad")
	x := l.proposes(first, nil, definition, "0.9", "bad", "a")
	_, err := l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids("a")[0]})
	must(t, err)
	second := l.again(first)
	e := l.judge(second, nil, definition, "a", "bad")
	var j Judgment
	must(t, json.Unmarshal(e.Body, &j))
	equal(t, j.Seen, []refs.Ref{x})
	e = l.judge(second, nil, definition, "b", "bad")
	must(t, json.Unmarshal(e.Body, &j))
	equal(t, j.Seen, []refs.Ref{})
}

// Rules fill in what the researcher left open and never replace a word of theirs.
func TestApply(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	ruleset := refs.Ref{Study: study, Kind: "ruleset", ID: "rs", Version: 1, SHA256: strings.Repeat("1", 64)}
	apply := func(prev int, item, label string) error {
		_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: me, Locks: locks}, func(tx *refs.Tx) error {
			return l.At(&tx.View, "run").Apply(tx, dataset, definition, ruleset, []Outcome{{l.ids(item)[0], prev, l.says(dataset, item, label)}})
		})
		return err
	}
	for _, list := range [][]Outcome{nil, {{Item: l.ids("a")[0]}, {Item: l.ids("a")[0]}}} {
		_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "test", By: me, Locks: locks}, func(tx *refs.Tx) error {
			return l.At(&tx.View, "run").Apply(tx, dataset, definition, ruleset, list)
		})
		names(t, err, "outcomes")
	}
	must(t, apply(0, "a", "bad"))
	s := l.state(dataset, definition, "a")
	equal(t, []any{s.Status, s.Rule, s.Labels.IDs()}, []any{Labelled, ruleset, []string{"bad"}})
	is(t, apply(0, "a", "bad"), refs.ErrConflict)
	must(t, apply(s.Seq, "a", "good")) // a rule replaces what a rule said
	e := l.judge(dataset, nil, definition, "a", "bad")
	refused(t, apply(e.Seq, "a", "good"), "judged_by_researcher")
	refused(t, apply(0, "b", "fast"), "unknown_label:fast")
	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{{Type: ReturnedEvent, Item: l.ids("a")[0], Prev: e.Seq, Reason: "再想"}}})
	must(t, err)
	refused(t, apply(e.Seq+1, "a", "good"), "judged_by_researcher")
	must(t, apply(0, "b", "good"))
	_, err = l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{{Type: LockedEvent, Item: l.ids("b")[0], Prev: l.state(dataset, definition, "b").Seq, Reason: "核对过"}}})
	must(t, err)
	refused(t, apply(l.state(dataset, definition, "b").Seq, "b", "bad"), "judged_by_researcher")

	// A result of a rule is not a judgment, so it opens no suggestion.
	must(t, apply(0, "c", "good"))
	x := l.proposes(dataset, nil, definition, "0.9", "bad", "c")
	_, err = l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids("c")[0]})
	var early *Early
	if !errors.As(err, &early) {
		t.Fatal(err)
	}
}

// A set can only show first what it has itself, and only what was proposed for
// it or for no set. What an assistant says about two items at once waits for
// both.
func TestSimilarAcrossSets(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	wide, narrow := l.dev(dataset, "a", "b"), l.dev(dataset, "a")
	mode := func(set refs.Ref, m string) {
		t.Helper()
		must(t, l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, definition).LastSeq, Mode{m, 10, PerGroup}}))
	}
	mode(narrow, SuggestionFirst)
	propose := func(set *refs.Ref) refs.Ref {
		o, err := l.Submit(study, bot, l.grant(dataset, set, "a", "b"), SuggestionRequest{RequestID: l.next(), Tool: SuggestSimilar, Dataset: dataset, Set: set, Definition: definition,
			Proposals: []Proposal{{Item: l.ids("a")[0], Reason: "两条都是好评", Quote: "慢", Similar: []Similar{{Item: l.ids("b")[0], Relation: "similar", Reason: "乙是好评", Quote: "不错"}}}}})
		must(t, err)
		return o.Ref
	}
	x := propose(&wide)
	_, err := l.Open(study, me, OpenRequest{l.next(), &narrow, x, l.ids("a")[0]})
	names(t, err, "set")
	_, err = l.Open(study, me, OpenRequest{l.next(), nil, x, l.ids("a")[0]})
	names(t, err, "set")
	var early *Early
	if _, err = l.Open(study, me, OpenRequest{l.next(), &wide, x, l.ids("a")[0]}); !errors.As(err, &early) {
		t.Fatal(err)
	}

	free := propose(nil)
	about := free
	shows := func(c Card, whole bool) {
		t.Helper()
		equal(t, []any{strings.Contains(string(body(c)), "好评"), len(c.Later), c.Withheld}, []any{whole, map[bool]int{false: 1}[whole], false})
		l.read(func(r *Reader) error {
			list, err := r.Hidden(me, about, l.ids("a")[0])
			must(t, err)
			equal(t, list, map[bool][]string{true: {}, false: {"similar", "reason"}}[whole])
			cards, err := r.Cards(dataset)
			for _, x := range cards {
				if x.Suggestion == about {
					equal(t, x, c)
				}
			}
			return err
		})
	}
	first := OpenRequest{l.next(), &narrow, free, l.ids("a")[0]}
	c, err := l.Open(study, me, first)
	must(t, err)
	shows(c, false)
	mode(narrow, ResearcherFirst)
	mode(wide, SuggestionFirst) // b is one of its cases, and nobody asks in it
	c, err = l.Open(study, me, OpenRequest{l.next(), &narrow, free, l.ids("a")[0]})
	must(t, err)
	shows(c, false)
	c, err = l.Open(study, me, OpenRequest{l.next(), &wide, free, l.ids("a")[0]})
	must(t, err)
	shows(c, true)
	c, err = l.Open(study, me, first) // since it was seen by now
	must(t, err)
	shows(c, true)
	c, err = l.Open(study, me, OpenRequest{l.next(), &wide, x, l.ids("a")[0]})
	must(t, err)
	equal(t, len(c.Later), 0)

	// The narrow set does not have b. What may be shown of it is, and noted once.
	seen := func() string {
		items := []string{}
		l.read(func(r *Reader) error {
			g, err := r.Log(dataset)
			for _, e := range g.Events {
				var x Seen
				if e.Type == SeenEvent {
					must(t, json.Unmarshal(e.Body, &x))
				}
				if x.Suggestion == about {
					items = append(items, e.Item)
				}
			}
			return err
		})
		return l.short(items)
	}
	again := func() Card {
		t.Helper()
		c, err := l.Open(study, me, OpenRequest{l.next(), &narrow, about, l.ids("a")[0]})
		must(t, err)
		return c
	}
	equal(t, seen(), "a b")
	shows(again(), true)
	equal(t, seen(), "a b")
	about = propose(nil)
	l.judge(dataset, &narrow, definition, "a", "good")
	shows(again(), false)
	equal(t, seen(), "a")
	l.judge(dataset, nil, definition, "b", "good")
	shows(again(), true)
	equal(t, seen(), "a b")
	about = propose(nil)
	shows(again(), true)
	equal(t, seen(), "a b")
}

// A set that is sealed is closed, whatever it is for: nobody hands its cases or
// their relatives to an assistant.
func TestSealedSets(t *testing.T) {
	t.Parallel()
	for _, role := range []string{Dev, Train, Check} {
		l := fresh(t)
		dataset := l.data("id,text,account\na,很慢,张三\nb,不错,李四\ne,同一人的另一句话,张三\nf,卡顿,王五\ng,耗电,赵六\n")
		definition := l.define(tone())
		q := SetRequest{Head: l.head("", 0), Role: role, Dataset: dataset, Selection: Selection{Strata: []Stratum{{"s", "rare", Rule{Items: l.ids("a")}, 1}}}}
		if role == Check {
			q.Time = anyTime
		}
		o, err := l.SaveSet(study, me, q)
		must(t, err)
		may := func(want bool, items ...string) {
			t.Helper()
			for _, item := range items {
				release := l.Read(study, func(r *Reader) error {
					_, err := r.Release(l.grant(dataset, nil, item), definition, "full")
					return err
				})
				_, submit := l.Submit(study, bot, l.grant(dataset, nil, item), SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Definition: definition, Proposals: []Proposal{{Item: l.ids(item)[0]}}})
				for _, err := range []error{release, submit} {
					if want {
						must(t, err)
					} else {
						refused(t, err, "items_not_allowed")
					}
				}
			}
		}
		draw := func() string {
			o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 1}})
			must(t, err)
			return o.Ref.ID
		}
		shown := func(id string) bool {
			l.read(func(r *Reader) error {
				list, err := r.Sets()
				for _, x := range list {
					equal(t, x, l.find(r, x.Ref.ID))
				}
				return err
			})
			return l.view(id).Details != nil
		}
		drafted := role != Check
		may(drafted, "a", "e")
		equal(t, shown(o.Ref.ID), drafted)
		beside := draw() // while it was a draft
		set := l.sealed(o.Ref)
		may(false, "a", "e")
		may(true, "b")
		equal(t, shown(set.ID), false)
		d := l.view(beside).Details
		equal(t, []any{d.Withheld, d.Eligible, strings.Contains(string(body(d.Excluded)), l.ids("a")[0])}, []any{true, nil, false})
		equal(t, l.left(refs.Ref{ID: draw()})[reserved], "a e")
		l.opened(set)
		may(true, "a", "e")
		equal(t, shown(set.ID), true)
		equal(t, l.view(beside).Details.Withheld, false)
	}
}

// Two requests are the same only if nothing in them differs, and one that shows
// nothing new leaves nothing behind.
func TestOpenTwice(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	definition := l.define(tone())
	q := SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Definition: definition, Proposals: []Proposal{{Item: l.ids("a")[0], Confidence: "0.5", Reason: "无", Quote: "慢"}}}
	_, err := l.Submit(study, bot, l.grant(dataset, nil, "a"), q)
	must(t, err)
	q.Proposals = []Proposal{q.Proposals[0]}
	q.Proposals[0].Labels = []LabelClaim{}
	_, err = l.Submit(study, bot, l.grant(dataset, nil, "a"), q)
	is(t, err, refs.ErrConflict)
	q.RequestID = l.next()
	none, err := l.Submit(study, bot, l.grant(dataset, nil, "a"), q)
	must(t, err)

	x := l.proposes(dataset, nil, definition, "0.9", "bad", "a", "b", "c")
	for _, item := range []string{"a", "b", "c"} {
		l.judge(dataset, nil, definition, item, "good")
	}
	c, err := l.Open(study, me, OpenRequest{l.next(), nil, none.Ref, l.ids("a")[0]})
	must(t, err)
	equal(t, c.Proposal.Labels, []LabelClaim{})
	look := func(id, item string) error {
		_, err := l.Open(study, me, OpenRequest{id, nil, x, l.ids(item)[0]})
		return err
	}
	last := func() (n int) {
		l.read(func(r *Reader) error { g, err := r.Log(dataset); n = g.Last; return err })
		return n
	}
	must(t, look("one", "a"))
	must(t, look("two", "b"))
	must(t, look("one", "a"))
	is(t, look("one", "b"), refs.ErrConflict)
	is(t, look("two", "a"), refs.ErrConflict)
	was, files := last(), tree(t, l.dir)
	must(t, look("three", "a"))
	equal(t, tree(t, l.dir), files)

	// A suggestion has one version, and no other number leads to it.
	for _, version := range []int{-1, 1, math.MinInt} {
		y := x
		y.Version = version
		_, err = l.Open(study, me, OpenRequest{l.next(), nil, y, l.ids("c")[0]})
		is(t, err, refs.ErrNotFound)
		is(t, l.Reject(study, me, RejectRequest{l.next(), y, "不需要"}), refs.ErrNotFound)
		_, err = l.AcceptSample(study, me, SampleRequest{Head: l.head("", 0), Suggestion: y, Reason: "合适"})
		is(t, err, refs.ErrNotFound)
		l.read(func(r *Reader) error {
			list, err := r.Hidden(me, y, l.ids("a")[0])
			equal(t, list, secret)
			return err
		})
	}
	equal(t, tree(t, l.dir), files)

	// Two windows ask for the same at once.
	l2 := open(t, l.dir)
	l2.learn(dataset)
	done := make(chan error)
	for i, s := range []*Store{l.Store, l2.Store, l.Store, l2.Store} {
		go func() {
			_, err := s.Open(study, me, OpenRequest{fmt.Sprint("window-", i), nil, x, l2.id["c"]})
			done <- err
		}()
	}
	for range 4 {
		must(t, <-done)
	}
	equal(t, last(), was+1)
}
