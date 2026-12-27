package manuscript

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

const simple = "快覆提升溫暖。"

func TestMeasurementWithoutACell(t *testing.T) {
	l := newLab(t)
	l.write(simple + "\n")
	l.cells["sun/score"] = "0.2"
	e := measured(measuredAt("sun"), Supports)
	equal(t, l.judge(e).State, Supported)
	e.Locator = nil
	_, err := l.SaveClaim(home, me, l.asks("d", simple, says("0", simple, simple, e)))
	is(t, err, refs.ErrInvalid)
	// One that was stored before counts for nothing.
	d := l.desked()
	list, err := d.weigh([]Support{e})
	must(t, err)
	equal(t, list[0].fallen, []string{"no_locator"})
}

func TestWholeFileThatIsGone(t *testing.T) {
	l := newLab(t)
	l.write(simple + "\n")
	data := []byte("group,rate\nfast,0.21\n")
	l.outputs["o.csv"] = data
	file := ResultLoc{runRef("new"), Locator{Output: &OutputAt{Path: "o.csv", SHA256: fs.Hash(data)}}}
	equal(t, l.judge(measured(file, Supports)).State, Supported)
	l.outputs["o.csv"] = []byte("other")
	a := l.assess()
	got := a.Claims[0].Assertions[0]
	equal(t, []any{got.State, got.Fallen}, []any{Missing, []Fallen{{file.Ref, []string{"result_unusable"}}}})
	equal(t, []any{len(a.Narrow), a.Narrow[0].Reason}, []any{1, Missing})
}

// One run of a comparison that is not trusted any more takes every number of the
// table with it, wherever that is read.
func TestComparisonStandsOnAllItsRuns(t *testing.T) {
	l := newLab(t)
	ref := l.compared("comparison-0.0001.json")
	line := "系数为 0.215。"
	loc := cell(ref, "cells", "A", "estimate")
	equal(t, l.number(line, "0.215", Binding{Value: Formula{Loc: &loc}}).State, Agrees)
	l.claim("c", line, says("0", line, line, measured(loc, Supports)))
	differ := func() error {
		_, err := l.Differences(loc, cell(ref, "cells", "B", "estimate"))
		return err
	}
	must(t, differ())
	equal(t, l.assess().states(0)[0], Supported)
	for _, run := range []string{"A1", "A3"} {
		l.untrusted[run] = true
		c := l.report().Numbers[0]
		equal(t, []string{c.State, c.Note, c.Expected}, []string{NoValue, "result_unusable", ""})
		equal(t, l.assess().states(0)[0], Missing)
		is(t, differ(), refs.ErrNotFound)
		delete(l.untrusted, run)
	}
	equal(t, l.report().Numbers[0].State, Agrees)
}

func TestReasonOfACellWithoutAnEstimate(t *testing.T) {
	l := newLab(t)
	ref := l.compared("comparison-0.0001.json")
	c := l.number("系数为 0.215。", "0.215", Binding{Value: Formula{Loc: new(cell(ref, "cells", "D", "estimate"))}})
	equal(t, []any{c.State, c.Note, c.Detail, c.Missing}, []any{NoValue, "not_estimable", "missing lag", []string{"lag"}})
	c = l.number("系数为 0.215。", "0.215", Binding{Value: Formula{Loc: new(cell(ref, "cells", "A", "estimate"))}})
	equal(t, c.Lack == nil, true)
}

func TestRunsOfAComparisonRequest(t *testing.T) {
	good := ComparisonRequest{OriginalOld: runRef("old"), CommonOld: runRef("old"), CommonNew: runRef("new")}
	table := map[string]any{"schema": specdiff.SequenceSchema, "cells": []any{map[string]any{"cell": "C", "run": "new", "run_sha256": runRef("new").SHA256, "status": "ok", "estimate": 1}}}
	for _, x := range []struct {
		kind, cell string
		want       error
		called     bool
	}{{"run", "C", nil, true}, {"", "C", refs.ErrInvalid, false}, {"run", "A", refs.ErrDigest, true}, {"run", "J", refs.ErrDigest, true}} {
		l := newLab(t)
		called, q, joint := false, good, runRef("new")
		joint.Kind = x.kind
		q.JointSpec = &joint
		table["cells"].([]any)[0].(map[string]any)["cell"] = x.cell
		l.Compare = func(specdiff.SequenceRequest) (any, error) { called = true; return table, nil }
		_, err := l.SaveComparison(home, me, SaveComparisonRequest{RequestID: "x", Paper: l.paper, ComparisonRequest: q})
		is(t, err, x.want)
		equal(t, called, x.called)
	}
}

func TestFilesOfADocument(t *testing.T) {
	l := newLab(t)
	x, y := l.write("第一稿的内容。\n"), l.write("第二稿的内容。\n")
	b, err := l.Bytes(x.ref, x.Source)
	must(t, err)
	equal(t, string(b), "第一稿的内容。\n")
	_, err = l.Bytes(x.ref, y.Source)
	is(t, err, refs.ErrNotFound)
	other := x.ref
	other.SHA256 = y.ref.SHA256
	_, err = l.Bytes(other, x.Source)
	is(t, err, refs.ErrDigest)
	_, err = (&Store{Journal: l.Journal}).Bytes(x.ref, x.Source)
	is(t, err, ErrNotWired)
	l.Access = only{l.shelf, Copy}
	_, err = l.Bytes(x.ref, x.Source)
	refused(t, err, Revoked)
	l.Access = l.shelf
	l.blinded[x.ref] = true
	_, err = l.Bytes(x.ref, x.Source)
	refused(t, err, Protected)
}

// only refuses one use of everything.
type only struct {
	*shelf
	use string
}

func (o only) Check(ref refs.Ref, use string) error {
	if use == o.use {
		return ErrRevoked
	}
	return o.shelf.Check(ref, use)
}

// A version that is hidden takes the whole time axis with it.
func TestHiddenVersionOfAHypothesis(t *testing.T) {
	l := newLab(t)
	l.write(simple + "\n")
	l.past["h"] = past(t, func(p *Past) { p.Versions[1].Text = "secret" })
	first, second := l.past["h"].Versions[0].Ref, l.past["h"].Versions[1].Ref
	all, err := l.Timeline(first)
	must(t, err)
	equal(t, len(all), 4)
	a := says("0", simple, simple, l.of("a", nil))
	a.Hypothesis, a.Role = &first, Confirmatory
	l.claim("c", simple, a)
	equal(t, l.assess().states(0)[0], Supported)
	l.blinded[second] = true
	_, err = l.Timeline(first)
	refused(t, err, Protected)
	equal(t, l.assess().Claims[0].Assertions[0].Restricted, protectedText)
	// For an exploratory one the others say nothing.
	l.blinded = map[refs.Ref]bool{}
	a.Role = Exploratory
	l.claim("c", simple, a)
	l.blinded[second] = true
	equal(t, l.assess().states(0)[0], Supported)
}

// The words of a sentence need another permission than what was made from it.
func TestWordsOfASentenceAsEvidence(t *testing.T) {
	l := newLab(t)
	first, second := "甲句在这里说明。", "唯一反證在這裡。"
	x := l.write(first + second + "\n")
	here := x.ofSentence(x.Structure.idOf(t, first))
	l.claim("c", first, says("0", first, first, Support{Ref: x.ofSentence(x.Structure.idOf(t, second)), Aspect: "inference", Relation: Contradicts, Reviewed: true}))
	l.write(first + "\n")
	show := func() string {
		links, err := l.Chain(home, here, "sample")
		must(t, err)
		return encoded(t, []any{l.assess(), links})
	}
	equal(t, l.assess().Tombstones[0].Text, second)
	l.Access = only{l.shelf, Fragment}
	got := show()
	equal(t, []bool{strings.Contains(got, second), strings.Contains(got, fs.Hash([]byte(second))), strings.Contains(got, revokedText)}, []bool{false, false, true})
	links, err := l.Chain(home, here, "sample")
	must(t, err)
	equal(t, links, []Link{{Kind: "sentence", Hidden: revokedText}})
	l.Access = l.shelf
	links, err = l.Chain(home, here, "sample")
	must(t, err)
	equal(t, links, []Link{})
}

// The order in which sources are written says nothing about which are hidden.
func TestProtectedGoesBeforeRevoked(t *testing.T) {
	l := newLab(t)
	l.revoked[runRef("old")], l.blinded[runRef("new")] = true, true
	broken := refs.Ref{Study: home, Kind: "claim", ID: "none", Version: 1}
	for _, x := range []struct {
		list []refs.Ref
		want string
	}{
		{[]refs.Ref{runRef("old"), runRef("new")}, Protected}, {[]refs.Ref{runRef("new"), runRef("old")}, Protected},
		{[]refs.Ref{broken, runRef("new")}, Protected}, {[]refs.Ref{broken, runRef("old")}, Revoked}, {[]refs.Ref{runRef("old")}, Revoked},
		{[]refs.Ref{runRef("other")}, open},
	} {
		got, err := l.gate(Derived, x.list...)
		must(t, err)
		equal(t, got, x.want)
	}
	_, err := l.gate(Derived, broken)
	is(t, err, refs.ErrNotFound)
	// What stands behind a source whose permission ended is asked too.
	source, _, claim := l.source("a", "published")
	l.revoked[claim], l.blinded[source] = true, true
	got, err := l.gate(Derived, claim)
	must(t, err)
	equal(t, got, Protected)
}

func TestHiddenResultOfAClaim(t *testing.T) {
	l := newLab(t)
	l.write(simple + "\n")
	q := l.asks("c", simple, says("0", simple, simple, l.of("a", nil)))
	q.Result = new(at("new", "speed", "estimate"))
	_, err := l.SaveClaim(home, me, q)
	must(t, err)
	equal(t, l.assess().states(0)[0], Supported)
	equal(t, l.holds(simple), []string{})
	for state, on := range map[string]map[refs.Ref]bool{protectedText: l.blinded, revokedText: l.revoked} {
		on[runRef("new")] = true
		a := l.assess().Claims[0]
		equal(t, []string{a.Assertions[0].State, a.Assertions[0].Restricted, a.Claim.SHA256}, []string{"", state, ""})
		equal(t, l.holds(simple), []string{Restricted})
		delete(on, runRef("new"))
	}
}

// A sentence that serves as evidence is no way around what is hidden behind it.
func TestHiddenBasisOfASentence(t *testing.T) {
	l := newLab(t)
	first, second := "引言的一句話。", "交互作用的一句話 0.20。"
	x := l.write(first + "\n\n" + second + "\n")
	l.claim("a", first, says("0", first, first, Support{Ref: x.ofSentence(x.Structure.idOf(t, second)), Aspect: "inference", Relation: Supports, Reviewed: true}))
	state := func() Judged { return l.assess().Claims[0].Assertions[0] }
	equal(t, state().State, Pending)
	l.blinded[runRef("old")] = true
	equal(t, state().State, Pending)
	l.blinded = map[refs.Ref]bool{}
	l.claim("b", second, says("0", second, second, measured(at("old", "speed", "estimate"), Supports)))
	l.blinded[runRef("old")] = true
	equal(t, state().Restricted, protectedText)
	l.blinded = map[refs.Ref]bool{}
	l.claim("b", second, says("0", second, second))
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(second, "0.20"), Value: Formula{Loc: new(at("old", "speed", "estimate"))}}}})
	equal(t, state().State, Pending)
	l.blinded[runRef("old")] = true
	equal(t, state().Restricted, protectedText)
}

// The same page comes out, whatever a hidden part of the library says.
func TestHiddenSourcesChangeNoCount(t *testing.T) {
	l := newLab(t)
	l.write(simple + "\n")
	one, _, _ := l.source("one", "published")
	two, _, _ := l.source("two", "published")
	e := []Support{}
	for _, id := range []string{"one", "two"} {
		e = append(e, l.support(item{Ref: struct{ ID string }{id}, Relation: Supports, Primary: true, Reviewed: true}))
	}
	l.claim("c", simple, says("0", simple, simple, e...))
	first := l.assess()
	third, _, _ := l.source("three", "published", library.Relation{Kind: "shares_data", Source: one}, library.Relation{Kind: "shares_data", Source: two})
	// A newer version of a source that is cited says that it is a preprint.
	old, err := load[library.Source](l.disk(), "source", one)
	must(t, err)
	old.Edition, old.Relations = "preprint", []library.Relation{{Kind: "preprint_of", Source: two}}
	o, err := l.Library.AddSource(home, me, library.SourceRequest{Head: l.head(one.ID, 1), Article: old.Article})
	must(t, err)
	l.blinded[third], l.blinded[o.Ref] = true, true
	equal(t, l.assess(), first)
	l.blinded = map[refs.Ref]bool{}
	was, now := first.Claims[0].Assertions[0], l.assess().Claims[0].Assertions[0]
	equal(t, []any{was.Independent, was.Flags, now.Independent, now.Flags}, []any{2, []string{}, 1, []string{"preprint"}})
	l.blinded[o.Ref] = true
	now = l.assess().Claims[0].Assertions[0]
	equal(t, []any{now.Independent, now.Flags}, []any{1, []string{}})
}

// A source that was changed after it was saved could join two works, or part them.
func TestWorksRestOnSavedSources(t *testing.T) {
	l := newLab(t)
	l.write(simple + "\n")
	one, _, _ := l.source("one", "published")
	l.source("two", "published")
	e := []Support{}
	for _, id := range []string{"one", "two"} {
		e = append(e, l.support(item{Ref: struct{ ID string }{id}, Relation: Supports, Primary: true, Reviewed: true}))
	}
	l.claim("c", simple, says("0", simple, simple, e...))
	equal(t, l.assess().Claims[0].Assertions[0].Independent, 2)
	// Nobody cites the third one, and still it joins the other two.
	third, _, _ := l.source("three", "published")
	name := "library/" + home.Dir() + "/sources/" + third.ID + "/v1.json"
	raw, err := l.Journal.Root.ReadFile(name)
	must(t, err)
	var x map[string]any
	must(t, json.Unmarshal(raw, &x))
	x["relations"] = []library.Relation{{Kind: "shares_data", Source: one}}
	changed, err := json.Marshal(x)
	must(t, err)
	must(t, l.Journal.Root.WriteFile(name, changed, 0o600))
	if _, err := l.Assess(home, l.paper); !errors.Is(err, refs.ErrDamaged) {
		t.Fatal(err)
	}
	must(t, l.Journal.Root.WriteFile(name, raw, 0o600))
	equal(t, l.assess().Claims[0].Assertions[0].Independent, 2)
}

func TestHiddenConstruct(t *testing.T) {
	l := newLab(t)
	l.write("回覆越快意願越高\n")
	words := &causal.Store{Journal: l.Journal, Library: l.Library}
	name := func(base int, aliases ...string) refs.Ref {
		o, err := words.SaveConstruct(home, me, causal.ConstructRequest{Head: l.head("length", base), Meaning: causal.Meaning{Name: "長度", Aliases: aliases}})
		must(t, err)
		return o.Ref
	}
	speed := l.construct(home, "speed", "速度", "回覆")
	q := Query{Results: []ResultLoc{at("old", "speed", "estimate")}, Constructs: []refs.Ref{speed}, Direction: up}
	first := l.search(q)
	equal(t, len(first.Conflicts), 0)
	one := name(0, "回覆")
	tells := func(ref refs.Ref) bool {
		return slices.ContainsFunc(l.search(q).Conflicts, func(a Alias) bool { return a.Construct == ref })
	}
	equal(t, tells(one), true)
	l.blinded[one] = true
	equal(t, l.search(q), first)
	// What it said before may be shown, and what it says now not.
	l.blinded = map[refs.Ref]bool{name(1, "字數"): true}
	equal(t, tells(one), true)
	l.blinded[speed] = true
	_, err := l.Mentions(home, l.paper, q)
	refused(t, err, Protected)
	_, err = l.Scan(home, me, ScanRequest{RequestID: "s", Paper: l.paper, Query: q})
	refused(t, err, Protected)
}

// secret says whether anything tells of a run that is hidden.
func secret(t *testing.T, run string, x any) bool {
	t.Helper()
	s := encoded(t, x)
	if o, ok := x.(refs.Object); ok {
		s += string(o.Content)
	}
	return strings.Contains(s, runRef(run).SHA256) || strings.Contains(s, `"speed"`)
}

func TestReceiptsOfAMention(t *testing.T) {
	l := newLab(t)
	id := l.scan(l.mentions())[0].Ref.ID[len("paper/"):]
	ask := func(base int, state string) AnswerRequest {
		return AnswerRequest{Head: l.head(id, base), Paper: l.paper, State: state, Reason: "x"}
	}
	first := ask(1, Dismissed)
	o, err := l.Answer(home, me, first)
	must(t, err)
	equal(t, []bool{secret(t, "old", o), o.Ref.SHA256 == ""}, []bool{true, false})
	was := o.Ref.SHA256
	l.blinded[runRef("old")] = true
	for _, q := range []AnswerRequest{first, ask(2, Unresolved), ask(3, Dismissed)} {
		o, err = l.Answer(home, me, q)
		must(t, err)
		equal(t, []any{secret(t, "old", o), o.Ref.SHA256}, []any{false, ""})
		equal(t, string(o.Content), `{"schema":"ariadne.mention/v1","restricted":"`+protectedText+`"}`)
	}
	_, err = l.Answer(home, me, ask(1, Unresolved))
	var stale *refs.Stale
	if !errors.As(err, &stale) || secret(t, "old", stale.Latest) || stale.Latest.Ref.Version != 4 {
		t.Fatal(err, stale)
	}
	list := func(state string) []Asked {
		out, err := l.Open(home, l.paper, state)
		must(t, err)
		return out
	}
	for state, want := range map[string]int{"": 1, Restricted: 1, Dismissed: 0, Unresolved: 0, Settled: 0} {
		got := list(state)
		equal(t, len(got), want)
		equal(t, []bool{secret(t, "old", got), strings.Contains(encoded(t, got), Dismissed), strings.Contains(encoded(t, got), was)}, []bool{false, false, false})
	}
	text := script(t).Evidence.Mentions[0].Text
	equal(t, l.holds(text), []string{Restricted}) // whatever was answered
	delete(l.blinded, runRef("old"))
	equal(t, []int{len(list(Dismissed)), len(list(Restricted))}, []int{1, 0})
	equal(t, l.holds(text), []string{})
}

func TestReceiptsOfClaimsAndMarks(t *testing.T) {
	l := newLab(t)
	line := "回覆越快意願越高 0.215。"
	l.write(line + "\n")
	good := at("new", "speed", "estimate")
	claim := l.asks("c", line, says("0", line, line, measured(good, Supports)))
	marks := NotesRequest{Head: l.head("body", 0), Paper: l.paper, Marks: Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.215"), Value: Formula{Loc: &good}}}}}
	send := func() []refs.Object {
		a, err := l.SaveClaim(home, me, claim)
		must(t, err)
		b, err := l.Annotate(home, me, marks)
		must(t, err)
		return []refs.Object{a, b}
	}
	for _, o := range send() {
		equal(t, secret(t, "new", o), true)
	}
	l.revoked[good.Ref] = true
	for _, o := range send() {
		equal(t, []any{secret(t, "new", o), o.Ref.SHA256, o.Ref.Version}, []any{false, "", 1})
	}
	claim.Head = l.head("c", 0)
	_, err := l.SaveClaim(home, me, claim)
	var stale *refs.Stale
	if !errors.As(err, &stale) || secret(t, "new", stale.Latest) {
		t.Fatal(err)
	}
}

// Evidence that may not be used now stays where it was, and goes nowhere else.
func TestOldEvidenceStaysAtItsPlace(t *testing.T) {
	line, other := "快覆提升溫暖 0.215。", "快覆提升溫暖 0.215，下文再談。"
	e, c := measured(at("new", "speed", "estimate"), Supports), (*Support)(nil)
	for name, x := range map[string]struct {
		change func(*lab, *ClaimRequest)
		ok     bool
	}{
		"same":          {func(l *lab, q *ClaimRequest) {}, true},
		"more evidence": {func(l *lab, q *ClaimRequest) { q.Assertions[0].Evidence = append(q.Assertions[0].Evidence, *c) }, true},
		"other id":      {func(l *lab, q *ClaimRequest) { q.Assertions[0].ID = "1" }, false},
		"other words":   {func(l *lab, q *ClaimRequest) { q.Assertions[0] = says("0", line, "快覆", e) }, false},
		"one more":      {func(l *lab, q *ClaimRequest) { q.Assertions = append(q.Assertions, says("1", line, "快覆", e)) }, false},
		"other relation": {func(l *lab, q *ClaimRequest) {
			f := e
			f.Relation = Contradicts
			q.Assertions[0].Evidence = []Support{f}
		}, false},
		"other sentence": {func(l *lab, q *ClaimRequest) {
			q.Anchor, q.Assertions[0] = l.words(other, other), says("0", other, "快覆提升溫暖", e)
			q.Result = nil
		}, false},
		"other result": {func(l *lab, q *ClaimRequest) { q.Result = new(at("new", "speed", "se")) }, false},
	} {
		l := newLab(t)
		c = new(l.of("c", nil))
		l.write(line + "\n\n" + other + "\n")
		q := l.asks("c", line, says("0", line, "快覆提升溫暖", e))
		q.Result = new(at("new", "speed", "estimate"))
		_, err := l.SaveClaim(home, me, q)
		must(t, err)
		l.write("新加的一段放在前面。\n\n" + line + "\n\n" + other + "\n")
		l.revoked[runRef("new")] = true
		q = l.asks("c", line, says("0", line, "快覆提升溫暖", e))
		q.Result = new(at("new", "speed", "estimate"))
		x.change(l, &q)
		if _, err = l.SaveClaim(home, me, q); (err == nil) != x.ok {
			t.Error(name, err)
		}
	}
}

func TestOldMarksStayAtTheirPlace(t *testing.T) {
	line := "回覆 0.215，後來 0.216。"
	good := at("new", "speed", "estimate")
	for name, x := range map[string]struct {
		change func(*lab, *Marks)
		ok     bool
	}{
		"digits":         {func(l *lab, m *Marks) { m.Numbers[0].Digits = new(3) }, true},
		"other number":   {func(l *lab, m *Marks) { m.Numbers[0].Anchor = l.words(line, "0.216") }, false},
		"one more":       {func(l *lab, m *Marks) { b := m.Numbers[0]; b.ID = "o"; m.Numbers = append(m.Numbers, b) }, false},
		"from a margin":  {func(l *lab, m *Marks) { m.Margins[0].Result = nil; m.Margins[0].ID = "n2" }, true},
		"other margin":   {func(l *lab, m *Marks) { m.Margins[0].Anchor = l.words(line, "後來") }, false},
		"words of notes": {func(l *lab, m *Marks) { m.Margins[0].Text = "再看" }, true},
	} {
		l := newLab(t)
		l.write(line + "\n")
		m := Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "0.215"), Value: Formula{Loc: &good}}}, Margins: []Margin{{ID: "m", Anchor: l.words(line, "回覆"), Result: &good}}}
		l.mark(m)
		l.revoked[good.Ref] = true
		m.Numbers, m.Margins = slices.Clone(m.Numbers), slices.Clone(m.Margins)
		x.change(l, &m)
		_, err := l.Annotate(home, me, NotesRequest{Head: l.head("body", 1), Paper: l.paper, Marks: m})
		if (err == nil) != x.ok {
			t.Error(name, err)
		}
	}
}

// A request that comes again gets its first answer, whatever happened since.
func TestRepeatedRequests(t *testing.T) {
	l := newLab(t)
	q := l.mentions()
	first := script(t).Evidence.Mentions[0].Text
	scan := ScanRequest{RequestID: "scan", Paper: l.paper, Query: q}
	found, err := l.Scan(home, me, scan)
	must(t, err)
	answer := AnswerRequest{Head: l.head(found[0].Ref.ID[len("paper/"):], 1), Paper: l.paper, State: Dismissed, Reason: "x"}
	claim := l.asks("d", first, says("0", first, first, measured(at("new", "speed", "estimate"), Supports)))
	send := func() string {
		a, err := l.Answer(home, me, answer)
		must(t, err)
		b, err := l.SaveClaim(home, me, claim)
		must(t, err)
		c, err := l.Scan(home, me, scan)
		must(t, err)
		return encoded(t, []refs.Ref{a.Ref, b.Ref, c[0].Ref})
	}
	want := send()
	l.untrusted["new"] = true
	l.write("别的一句话。\n")
	equal(t, json.RawMessage(send()), json.RawMessage(want))
	answer.Head = l.head(answer.ID, 2)
	_, err = l.Answer(home, me, answer)
	refused(t, err, "sentence_deleted")
}

func TestWhatMixesRuns(t *testing.T) {
	line := "快覆提升溫暖 0.215（N = 3）。"
	l := newLab(t)
	l.write(line + "\n")
	ref := l.compared("comparison-0.0001.json")
	far := at("new", "speed", "n")
	far.Ref.Study = south
	new_ := at("new", "speed", "estimate")
	step := cell(ref, "steps", "A>B:sample", "delta")
	size := func(cells ...string) (out []Support) {
		for _, c := range cells {
			out = append(out, measured(cell(ref, "cells", c, "n"), Supports))
		}
		return out
	}
	for name, x := range map[string]struct {
		e    []Support
		want string
	}{
		"one run":                {[]Support{measured(new_, Supports), measured(at("new", "speed", "n"), Supports)}, Supported},
		"two runs":               {[]Support{measured(new_, Supports), measured(at("old", "speed", "n"), Supports)}, MixedRuns},
		"an error of another":    {[]Support{measured(at("old", "speed", "se"), Supports), measured(at("new", "speed", "n"), Supports)}, Supported},
		"an interval of another": {[]Support{measured(at("old", "speed", "ci.lo"), Supports), measured(at("new", "speed", "n"), Supports)}, Supported},
		"same name elsewhere":    {[]Support{measured(new_, Supports), measured(far, Supports)}, MixedRuns},
		"both ends of a step":    {append(size("A", "B"), measured(step, Supports)), Supported},
		"another step":           {append(size("A", "C"), measured(step, Supports)), MixedRuns},
		"ends of the total":      {append(size("A", "C"), measured(cell(ref, "total", "", "delta"), Supports)), Supported},
		"middle of the total":    {append(size("A", "B"), measured(cell(ref, "total", "", "delta"), Supports)), MixedRuns},
	} {
		l.runs["new"], l.digests["new"] = report("speed", "0.215", "0.04", 4), far.Ref.SHA256
		l.claim("c", line, says("0", line, line, x.e...))
		if got := l.assess().states(0)[0]; got != x.want {
			t.Error(name, got)
		}
	}
	// A number whose run is not trusted any more mixes nothing.
	l.claim("c", line, says("0", line, line, measured(new_, Supports)))
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "3"), Value: Formula{Loc: new(at("old", "speed", "n"))}}}})
	equal(t, l.assess().states(0)[0], MixedRuns)
	l.untrusted["old"] = true
	equal(t, l.assess().states(0)[0], Supported)
}

func TestTwoResultsForOneNumber(t *testing.T) {
	line := "系数为 0.215。"
	ask := func(second Binding, hide bool, order ...int) Checked {
		l := newLab(t)
		l.write(line + "\n")
		two := []Binding{{Value: Formula{Loc: new(at("new", "speed", "estimate"))}}, second}
		out := []Binding{}
		for i, n := range order {
			b := two[n]
			b.ID, b.Anchor = string(rune('a'+i)), l.words(line, "0.215")
			out = append(out, b)
		}
		l.mark(Marks{Numbers: out})
		l.blinded[runRef("old")] = hide
		return l.report().Numbers[0]
	}
	other := Binding{Value: Formula{Loc: new(at("old", "speed", "estimate"))}}
	for _, order := range [][]int{{0, 1}, {1, 0}} {
		c := ask(other, false, order...)
		equal(t, []string{c.State, c.Note, c.Expected, c.Binding}, []string{Conflict, conflictText, "", ""})
		c = ask(other, true, order...)
		equal(t, []any{c.State, c.Note, c.Results}, []any{Restricted, protectedText, nil})
		equal(t, ask(Binding{Value: Formula{Loc: new(at("new", "speed", "estimate"))}}, false, order...).State, Agrees)
		equal(t, ask(Binding{Value: Formula{Loc: new(at("new", "speed", "estimate"))}, Unit: Percent}, false, order...).State, Conflict)
	}
}

// A run knows what it used a file for.
func TestPartsOfACardByTheirRole(t *testing.T) {
	for _, x := range []struct{ part, file, want string }{{"code", "code", Verified}, {"code", "data", Provided}, {"data", "data", Verified}, {"data", "code", Provided}, {"sample", "data", Provided}} {
		l := newLab(t)
		o, err := l.NewCard(home, me, CardRequest{Head: l.head("card", 0), Title: "a", Media: "image/png", Data: []byte("x"), Numbers: []string{"0.2"}})
		must(t, err)
		o, err = l.Supply(home, me, SupplyRequest{Head: l.head("card", 1), Part: x.part, Source: "作者来信", SHA256: fs.Hash([]byte(x.file))})
		must(t, err)
		next, err := l.Verify(home, me, VerifyRequest{Head: l.head("card", 2), Part: x.part, Run: new(runRef("new"))})
		if x.want == Verified {
			must(t, err)
			o = next
		} else {
			refused(t, err, "not_in_run")
		}
		c, err := refs.Read[Card](o)
		must(t, err)
		equal(t, []any{c.Supplied[x.part].State, c.Numbers}, []any{x.want, []CardNumber{{"0.2", unsourcedText}}})
	}
}

// Wherever the two results of a sentence are written down, they are the same two.
func TestRunsNamedInThreePlaces(t *testing.T) {
	line := "快覆提升溫暖 0.215（N = 3）。"
	for _, places := range [][2]string{{"result", "evidence"}, {"evidence", "result"}, {"result", "number"}, {"number", "result"}, {"evidence", "number"}, {"number", "evidence"}, {"evidence", "evidence"}, {"number", "number"}} {
		l := newLab(t)
		l.write(line + "\n")
		q, m := l.asks("c", line, says("0", line, line, l.of("a", nil))), Marks{}
		for i, r := range []ResultLoc{at("new", "speed", "estimate"), at("old", "speed", "n")} {
			switch places[i] {
			case "result":
				q.Result = &r
			case "evidence":
				q.Assertions[0].Evidence = append(q.Assertions[0].Evidence, measured(r, Supports))
			case "number":
				m.Numbers = append(m.Numbers, Binding{ID: r.Ref.ID, Anchor: l.words(line, []string{"0.215", "3"}[i]), Value: Formula{Loc: &r}})
			}
		}
		_, err := l.SaveClaim(home, me, q)
		must(t, err)
		l.mark(m)
		if got := l.assess().Claims[0].Assertions[0]; got.State != MixedRuns || !slices.Contains(got.Frozen, MixedRuns) {
			t.Error(places, got.State)
		}
		// What is left without a run is the same before and after it fell away.
		seen := l.assess(runRef("old"))
		l.untrusted["old"] = true
		if a, b := encoded(t, seen), encoded(t, l.assess()); a != b {
			t.Errorf("%v\n%s\n%s", places, a, b)
		}
		equal(t, seen.states(0)[0], Supported)
	}
	// The result of a claim belongs to the assertion that rests on it.
	l := newLab(t)
	l.write(line + "\n")
	q := l.asks("c", line, says("0", line, "快覆提升溫暖 0.215", measured(at("new", "speed", "estimate"), Supports)), says("1", line, "N = 3", measured(at("old", "speed", "n"), Supports)))
	q.Result = new(at("new", "speed", "estimate"))
	_, err := l.SaveClaim(home, me, q)
	must(t, err)
	equal(t, l.assess().states(0), []string{Supported, Supported})
}

// What a sentence rests on is also what the next one rests on.
func TestBasisBehindASentence(t *testing.T) {
	a, b, c := "甲句說明結果。", "乙句相反。", "丙句引用乙句。"
	l := newLab(t)
	x := l.write(a + "\n\n" + b + "\n\n" + c + "\n")
	cites := func(text, relation string) Support {
		return Support{Ref: x.ofSentence(x.Structure.idOf(t, text)), Aspect: "inference", Relation: relation, Reviewed: true}
	}
	first := measured(at("new", "speed", "estimate"), Supports)
	l.claim("a", a, says("0", a, a, first))
	l.claim("b", b, says("0", b, b, cites(a, Contradicts)))
	l.claim("c", c, says("0", c, c, cites(b, Supports)))
	state := func(lost ...refs.Ref) []string {
		out := l.assess(lost...)
		return []string{out.states(0)[0], out.states(1)[0], out.states(2)[0]}
	}
	equal(t, state(), []string{Supported, Refuted, Pending})
	equal(t, state(runRef("new")), []string{Missing, Missing, Missing})
	l.untrusted["new"] = true
	equal(t, state(), []string{Missing, Missing, Missing})
	delete(l.untrusted, "new")
	users := func(ref refs.Ref) (out []string) {
		uses, err := l.Uses(home, []refs.Ref{ref})
		must(t, err)
		for _, u := range uses {
			out = append(out, x.said(u.User.ID[len("paper/body#"):]))
		}
		slices.Sort(out)
		return out
	}
	all := []string{a, b, c}
	slices.Sort(all)
	equal(t, users(runRef("new")), all)
	// With another reason to believe the first one, the others stay as they are.
	l.claim("a", a, says("0", a, a, first, l.of("a", nil)))
	equal(t, state(runRef("new")), []string{Supported, Refuted, Pending})
	equal(t, state(runRef("new"), l.behindClaim("a")), []string{Missing, Missing, Missing})
	// Sentences that only lean on each other have no ground.
	l.claim("a", a, says("0", a, a, first, cites(c, Supports)))
	equal(t, state(), []string{Supported, Refuted, Pending})
	equal(t, state(runRef("new")), []string{Missing, Missing, Missing})
	equal(t, users(runRef("new")), all)
}

// inferred is evidence from another sentence of the same version.
func (x *text_) inferred(t testing.TB, sentence, relation string) Support {
	return Support{Ref: x.ofSentence(x.Structure.idOf(t, sentence)), Aspect: "inference", Relation: relation, Reviewed: true}
}

func TestCircleWithoutGround(t *testing.T) {
	a, b, c := "甲句說明結果。", "乙句相反。", "丙句引用乙句。"
	l := newLab(t)
	x := l.write(a + "\n\n" + b + "\n\n" + c + "\n")
	state := func(lost ...refs.Ref) (out []string) {
		all := l.assess(lost...)
		for i := range all.Claims {
			out = append(out, all.states(i)[0])
		}
		return out
	}
	l.claim("a", a, says("0", a, a, x.inferred(t, b, Contradicts)))
	l.claim("b", b, says("0", b, b, x.inferred(t, a, Contradicts)))
	equal(t, state(), []string{Missing, Missing})
	first := measured(at("new", "speed", "estimate"), Supports)
	l.claim("a", a, says("0", a, a, x.inferred(t, b, Contradicts), first))
	equal(t, state(), []string{Conflict, Refuted})
	equal(t, state(runRef("new")), []string{Missing, Missing})
	l.claim("a", a, says("0", a, a, x.inferred(t, b, Supports)))
	l.claim("b", b, says("0", b, b, x.inferred(t, c, Supports)))
	l.claim("c", c, says("0", c, c, x.inferred(t, a, Supports)))
	equal(t, state(), []string{Missing, Missing, Missing})
	l.claim("c", c, says("0", c, c, x.inferred(t, a, Supports), first))
	equal(t, state(), []string{Pending, Pending, Supported})
	equal(t, state(runRef("new")), []string{Missing, Missing, Missing})
}

// A deletion is settled by the researcher, or by the finding itself, and never by
// what becomes of its basis.
func TestLostBasisSettlesNoDeletion(t *testing.T) {
	against := "唯一反證是另一組的反向訪談。"
	l := newLab(t)
	x := l.write(plainLine + "\n\n" + against + "\n")
	l.claim("a", against, says("0", against, against, measured(at("new", "speed", "estimate"), Supports)))
	l.claim("c", plainLine, says("0", plainLine, plainLine, l.of("a", nil), x.inferred(t, against, Contradicts)))
	l.write(plainLine + "\n")
	of := func(lost ...refs.Ref) []any {
		all := l.assess(lost...)
		return []any{all.Claims[1].Assertions[0].Frozen, len(all.Tombstones)}
	}
	held := func() bool { return slices.Contains(l.holds(plainLine), CounterRemoved) }
	frozen := of()
	equal(t, []any{slices.Contains(frozen[0].([]string), CounterRemoved), frozen[1], held()}, []any{true, 1, true})
	equal(t, of(runRef("new")), []any{[]string{CounterRemoved}, 1})
	l.untrusted["new"] = true
	equal(t, append(of(), held()), []any{[]string{CounterRemoved}, 1, true})
	// It is put back.
	l.write(plainLine + "\n\n" + against + "\n")
	equal(t, append(of(), held()), []any{nil, 0, false})
	l.write(plainLine + "\n")
	equal(t, held(), true)
	// Another finding against the words stands beside it.
	l.claim("c", plainLine, says("0", plainLine, plainLine, l.of("a", nil), x.inferred(t, against, Contradicts), l.of("d", nil)))
	equal(t, of(), []any{[]string{Conflict}, 0})
	l.claim("c", plainLine, says("0", plainLine, plainLine, l.of("a", nil), x.inferred(t, against, Contradicts)))
	equal(t, of(), []any{[]string{CounterRemoved}, 1})
	// The researcher decides.
	a := l.assess().Claims[1].Assertions[0]
	_, err := l.Unfreeze(home, me, ThawRequest{Head: l.head("c", 3), Paper: l.paper, Thaw: Thaw{"0", a.StateSHA256, "合成"}})
	must(t, err)
	equal(t, held(), false)
}

func TestThawEndsWithWhatIsBehind(t *testing.T) {
	first, second, third := "甲句說明結果 0.215。", "乙句引用甲句。", "丙句引用乙句。"
	for name, turn := range map[string]func(*lab){
		"source": func(l *lab) {
			src := l.behindClaim("e")
			l.retract(src)
			equal(t, l.first().State, Supported)
			_, err := l.Library.SetStatus(home, me, library.StatusRequest{RequestID: l.head("", 0).RequestID, ID: src.ID, Target: &src, Status: library.Active, Reason: "合成", Affected: library.Affected{All: true}})
			must(t, err)
			_, err = l.Library.Settle(home, me, library.ReviewRequest{RequestID: l.head("", 0).RequestID, Target: l.lit["e"], BaseSeq: 1, Settles: []int{1}, State: library.Kept, Keep: library.Parts{Passages: []int{0}}, Reason: "重读原文"})
			must(t, err)
		},
		"number": func(l *lab) {
			for _, run := range []string{"old", "new"} {
				l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(first, "0.215"), Value: Formula{Loc: new(at(run, "speed", "estimate"))}}}})
			}
		},
		"evidence": func(l *lab) {
			l.claim("a", first, says("0", first, first, l.of("a", nil)))
			l.claim("a", first, says("0", first, first, l.support(item{Ref: struct{ ID string }{"e"}, Relation: Supports, Primary: true, Reviewed: true})))
		},
		"nothing": func(l *lab) {
			l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(first, "0.215"), Value: Formula{Loc: new(at("new", "speed", "estimate"))}}}, CausalWords: []string{"帶來"}})
		},
	} {
		l := newLab(t)
		x := l.write(plainLine + "\n\n" + first + "\n\n" + second + "\n\n" + third + "\n")
		l.claim("a", first, says("0", first, first, l.support(item{Ref: struct{ ID string }{"e"}, Relation: Supports, Primary: true, Reviewed: true})))
		l.claim("b", second, says("0", second, second, x.inferred(t, first, Supports)))
		l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(first, "0.215"), Value: Formula{Loc: new(at("new", "speed", "estimate"))}}}})
		l.claim("0", plainLine, says("0", plainLine, plainLine, l.of("a", nil), x.inferred(t, second, Contradicts)))
		equal(t, l.first().Frozen, []string{Conflict})
		was := l.first().StateSHA256
		_, err := l.Unfreeze(home, me, ThawRequest{Head: l.head("0", 1), Paper: l.paper, Thaw: Thaw{"0", was, "合成"}})
		must(t, err)
		equal(t, l.first().Frozen, nil)
		turn(l)
		if got := l.first(); got.State != Conflict || (len(got.Frozen) > 0) != (name != "nothing") {
			t.Error(name, got.State, got.Frozen)
		}
		_, err = l.Unfreeze(home, me, ThawRequest{Head: l.head("0", 2), Paper: l.paper, Thaw: Thaw{"0", was, "合成"}})
		refused(t, err, map[bool]string{true: "not_frozen", false: "state_changed"}[name == "nothing"])
	}
}
