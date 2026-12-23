package manuscript

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func votes(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "")
}

// Every state has an input that gives it and one that only just does not.
func TestStatesInTheirOrder(t *testing.T) {
	for _, x := range []struct {
		votes         string
		mixed, beyond bool
		want          string
	}{
		{"PC", true, true, MixedRuns}, {"PC", false, true, Conflict},
		{"QC", false, false, Conflict}, {"SC", false, false, Conflict}, {"UC", false, false, Refuted},
		{"C", false, true, Refuted}, {"", false, true, Missing},
		{"PS", false, true, OutOfScope}, {"PS", false, false, Supported}, {"QS", false, true, Partial},
		{"PQSU", false, false, Supported}, {"QSU", false, false, Partial},
		{"SU", false, false, Pending}, {"S", false, false, Pending}, {"U", false, false, Pending},
		{"", false, false, Missing},
	} {
		if got := decide(votes(x.votes), x.mixed, x.beyond); got != x.want {
			t.Error(x, got)
		}
	}
	for _, x := range []struct {
		e    Support
		want string
	}{
		{Support{Relation: Supports, Reviewed: true, Primary: true}, "P"},
		{Support{Relation: PartlySupports, Reviewed: true, Primary: true}, "Q"},
		{Support{Relation: Supports, Reviewed: true}, "S"},
		{Support{Relation: PartlySupports, Reviewed: true}, "S"},
		{Support{Relation: Contradicts, Reviewed: true}, "C"},
		{Support{Relation: Contradicts, Primary: true}, "U"},
		{Support{Relation: Supports, Primary: true}, "U"},
		{Support{Relation: DoesNotAddress, Reviewed: true, Primary: true}, ""},
		{Support{Relation: DoesNotAddress}, ""},
	} {
		if got := x.e.vote(); got != x.want {
			t.Error(x, got)
		}
	}
}

// cases gives one sentence the evidence of a script, and compares its state.
func cases(t *testing.T, names ...string) {
	t.Helper()
	s := script(t)
	for _, name := range names {
		l := newLab(t)
		l.write("快覆提升溫暖。\n")
		e := []Support{}
		for _, k := range s.Evidence.Cases[name] {
			x := s.Evidence.Sources[k]
			x.Ref.ID = k
			e = append(e, l.support(x))
		}
		l.claim("c", "快覆提升溫暖。", says("0", "快覆提升溫暖。", "快覆提升溫暖", e...))
		got := l.assess().Claims[0].Assertions[0]
		want := s.Expected.States[name]
		equal(t, []any{got.State, len(got.Frozen) > 0, list(got.Flags)}, want)
	}
}

func TestStatesAsExpected(t *testing.T) {
	for name := range script(t).Expected.States {
		cases(t, name)
	}
}

// one gives a sentence some evidence and returns what became of it.
func (l *lab) judge(e ...Support) Judged {
	l.t.Helper()
	l.claim("c", "快覆提升溫暖。", says("0", "快覆提升溫暖。", "快覆提升溫暖", e...))
	return l.assess().Claims[0].Assertions[0]
}

func (l *lab) of(key string, change func(*Support)) Support {
	l.t.Helper()
	x := script(l.t).Evidence.Sources[key]
	x.Ref.ID = key
	e := l.support(x)
	if change != nil {
		change(&e)
	}
	return e
}

func TestP13_C15_secondhand_plus_partial_firsthand(t *testing.T) {
	cases(t, "secondary_partial")
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	equal(t, l.judge(l.of("f", nil)).State, Pending)
}

func TestP13_C15_all_unchecked_unrelated(t *testing.T) {
	cases(t, "irrelevant")
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	equal(t, l.judge(l.of("e", func(e *Support) { e.Relation = Supports })).State, Pending)
}

func TestP13_Q7878(t *testing.T) {
	cases(t, "only_secondary")
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	got := l.judge(l.of("f", func(e *Support) { e.Primary = true }))
	equal(t, []any{got.State, len(got.Flags), got.Frozen}, []any{Supported, 0, nil})
}

func TestP13_Q7880(t *testing.T) {
	cases(t, "supplement")
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	equal(t, l.judge(l.of("a", nil)).State, Supported)
}

const four = "「快覆提升溫暖，溫暖促實際錄用率，中介成立，急迫時更強。」"

func TestP13_V288(t *testing.T) {
	s := script(t)
	line := quotesLine(t)
	l := newLab(t)
	l.write(line + "\n")
	l.claim("c", line, l.scripted(s.Evidence.Four)...)
	a := l.assess()
	equal(t, a.states(0), s.Expected.V288.States)
	beyond := a.Claims[0].Assertions[1].Beyond
	equal(t, beyond, []Word{{"outcome_type", s.Expected.V288.Words, "實際錄用率"}})
	for _, i := range []int{0, 2, 3} {
		equal(t, len(a.Claims[0].Assertions[i].Beyond), 0)
	}
	// With evidence about behaviour only the second assertion changes.
	list := l.scripted(s.Evidence.Four)
	list[1].Evidence[0].Shows.OutcomeType = "behaviour"
	l.claim("c", line, list...)
	equal(t, l.assess().states(0), []string{Supported, Supported, Missing, Missing})
}

// quotesLine is a sentence in which the scripted quotes stand at their places.
func quotesLine(t testing.TB) string {
	t.Helper()
	line := []rune(four)
	for _, p := range script(t).Evidence.Four {
		if string(line[p.Span[0]:p.Span[1]]) != p.Text {
			t.Fatal(p.Text)
		}
	}
	return four
}

func TestP13_R16_04(t *testing.T) {
	s := script(t)
	line := quotesLine(t)
	l := newLab(t)
	l.write(line + "\n")
	l.claim("c", line, l.scripted(s.Evidence.Three)...)
	equal(t, l.assess().states(0), s.Expected.V288.Three)
	list := l.scripted(s.Evidence.Three)
	list[2].Evidence = nil
	l.claim("c", line, list...)
	equal(t, l.assess().states(0), []string{Supported, OutOfScope, Missing})
}

func TestP13_Q1202(t *testing.T) {
	line := quotesLine(t)
	l := newLab(t)
	l.write(line + "\n")
	list := l.scripted(script(t).Evidence.Four)
	list[0].Evidence = nil
	l.claim("c", line, list...)
	equal(t, l.assess().states(0), []string{Missing, OutOfScope, Missing, Missing})
}

func TestP13_Q7872(t *testing.T) {
	line := quotesLine(t)
	l := newLab(t)
	l.write(line + "\n")
	list := l.scripted(script(t).Evidence.Four)
	list[2].Evidence = []Support{l.of("a", nil)}
	l.claim("c", line, list...)
	equal(t, l.assess().states(0), []string{Supported, OutOfScope, Supported, Missing})
}

func TestP13_Q7874(t *testing.T) {
	// The same evidence, and two drafts of which only the first says behaviour.
	l := newLab(t)
	e := l.of("b", nil)
	got := []bool{}
	for _, outcome := range []string{"behaviour", "intention"} {
		l.write("溫暖促實際錄用率。\n")
		a := says("0", "溫暖促實際錄用率。", "溫暖促實際錄用率", e)
		a.Wording.OutcomeType = outcome
		l.claim("c", "溫暖促實際錄用率。", a)
		got = append(got, l.assess().states(0)[0] == OutOfScope)
	}
	equal(t, got, script(t).Expected.Q7874)
}

func TestP13_Q7877(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	a := says("0", "快覆提升溫暖。", "快覆提升溫暖", l.of("a", func(e *Support) { e.Shows.Level = "team" }))
	a.Wording.Level = "individual"
	l.claim("c", "快覆提升溫暖。", a)
	got := l.assess().Claims[0].Assertions[0]
	equal(t, got.State, script(t).Expected.Literature.Level)
	equal(t, got.Beyond, []Word{{"level", a.Span, a.Text}})
	a.Wording.Level = "team"
	l.claim("c", "快覆提升溫暖。", a)
	equal(t, l.assess().states(0)[0], Supported)
}

func TestWordingNeedsOneThatCoversAll(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	a := says("0", "快覆提升溫暖。", "快覆提升溫暖",
		l.of("a", func(e *Support) { e.Shows = Wording{OutcomeType: "behaviour", Level: "team"} }),
		l.of("b", func(e *Support) { e.Shows = Wording{OutcomeType: "intention", Level: "individual"} }))
	a.Wording = Wording{OutcomeType: "behaviour", Level: "individual"}
	l.claim("c", "快覆提升溫暖。", a)
	equal(t, l.assess().states(0)[0], OutOfScope)
	a.Evidence[1].Shows.OutcomeType = "behaviour"
	l.claim("c", "快覆提升溫暖。", a)
	equal(t, l.assess().states(0)[0], Supported)
	// The claim in the library reports an association, whatever is said about it.
	a.Evidence[1].Shows.Strength, a.Wording.Strength = "causal", "causal"
	l.claim("c", "快覆提升溫暖。", a)
	got := l.assess().Claims[0].Assertions[0]
	equal(t, []string{got.State, got.Beyond[0].Kind}, []string{OutOfScope, "strength"})
}

func (l *lab) scriptedSentence() {
	l.t.Helper()
	s := script(l.t).Evidence
	l.write(s.Sentence + "\n")
	l.claim("c", s.Sentence, l.scripted(s.Assertions)...)
}

func (l *lab) names(list []refs.Ref) []string {
	out := []string{}
	for _, r := range list {
		out = append(out, r.ID)
	}
	slices.Sort(out)
	return out
}

func TestP13_R16_08(t *testing.T) {
	s := script(t)
	l := newLab(t)
	l.scriptedSentence()
	for lost, want := range s.Expected.Narrow {
		a := l.assess(l.lit[lost])
		if len(a.Narrow) != len(want) {
			t.Fatal(lost, a.Narrow)
		}
		for i, w := range want {
			n := a.Narrow[i]
			equal(t, []any{n.Assertion, n.Span, l.names(n.Remaining), n.Reason}, []any{fmt.Sprint(w.Assertion), w.Span, w.Remaining, w.Reason})
			equal(t, n.Text, s.Evidence.Assertions[w.Assertion].Text)
			equal(t, n.Sentence, l.open(l.doc).ofSentence("s2"))
		}
		for i, w := range s.Expected.Remaining[lost] {
			j := a.Claims[0].Assertions[i]
			equal(t, []any{j.Before, j.State, l.names(j.Remaining)}, []any{w.Before, w.After, w.Remaining})
		}
	}
	equal(t, l.assess().Narrow, []Narrowed{})
}

// The source of one piece of evidence is withdrawn in the library, and nobody
// has to tell the paper.
func TestRetractedSourceNarrows(t *testing.T) {
	l := newLab(t)
	source, passage, claim := l.source("b", "published")
	l.scriptedSentence()
	l.retract(source)
	a := l.assess()
	equal(t, a.states(0), []string{Supported, Missing, Partial, Supported})
	equal(t, a.Claims[0].Assertions[1].Fallen, []Fallen{{claim, []string{"review_open", "passage_affected"}}})
	equal(t, len(a.Narrow), 2)
	// Losing the source or the passage is losing the claim.
	m := newLab(t)
	source, passage, _ = m.source("b", "published")
	m.scriptedSentence()
	for _, lost := range []refs.Ref{source, passage} {
		equal(t, m.assess(lost).states(0), []string{Supported, Missing, Partial, Supported})
	}
}

func TestP13_Q7876(t *testing.T) {
	want := script(t).Expected.Literature.Subgroup
	for _, scope := range []string{want, "west"} {
		l := newLab(t)
		l.write("快覆提升溫暖。\n")
		c, d := l.of("c", func(e *Support) { e.Shows.Population = scope }), l.of("d", nil)
		got := l.judge(c, d)
		equal(t, []any{got.State, got.Groups}, []any{Conflict, []string{scope}})
		got = l.judge(c)
		equal(t, []any{got.State, got.Groups}, []any{Partial, []string{scope}})
	}
}

func TestP13_Q7873(t *testing.T) {
	want := script(t).Expected.Literature.Independent
	for _, joined := range []bool{true, false} {
		l := newLab(t)
		l.write("快覆提升溫暖。\n")
		journal, _, _ := l.source("journal", "published")
		relations := []library.Relation{}
		if joined {
			relations = append(relations, library.Relation{Kind: "shares_data", Source: journal})
		}
		l.source("replication", "published", relations...)
		l.source("preprint", "preprint", library.Relation{Kind: "published_as", Source: journal})
		e := []Support{}
		for _, id := range []string{"journal", "replication", "preprint"} {
			e = append(e, l.support(item{Ref: struct{ ID string }{id}, Relation: Supports, Primary: true, Reviewed: true}))
		}
		got := l.judge(e...)
		if joined {
			equal(t, got.Independent, want)
			// What speaks against the words is not one of the sources for them.
			equal(t, l.judge(append(e, l.of("d", nil))...).Independent, want)
		} else {
			equal(t, got.Independent, 2)
		}
	}
}

func TestP13_Q7875(t *testing.T) {
	want := script(t).Expected.Literature.Preprint_Uses
	for _, related := range []bool{true, false} {
		l := newLab(t)
		x := l.write("快覆提升溫暖。結論沿用前者。另一句。\n")
		relations := []library.Relation{}
		if related {
			journal, _, _ := l.source("journal", "published")
			relations = append(relations, library.Relation{Kind: "published_as", Source: journal})
		}
		source, _, _ := l.source("preprint", "preprint", relations...)
		e := l.support(item{Ref: struct{ ID string }{"preprint"}, Relation: Supports, Primary: true, Reviewed: true})
		l.claim("c", "快覆提升溫暖。", says("0", "快覆提升溫暖。", "快覆提升溫暖", e))
		l.claim("d", "結論沿用前者。", says("0", "結論沿用前者。", "結論", e))
		a := l.assess()
		if !related {
			equal(t, a.Preprints, []Early{})
			equal(t, len(a.Claims[0].Assertions[0].Flags), 0)
			continue
		}
		equal(t, a.Preprints, []Early{{source, []refs.Ref{x.ofSentence("s2"), x.ofSentence("s3")}}})
		equal(t, len(a.Preprints[0].Sentences), want)
		equal(t, a.Claims[0].Assertions[0].Flags, []string{"preprint"})
	}
}

func TestP13_Q7879(t *testing.T) {
	want := script(t).Expected.Literature
	l := newLab(t)
	l.write("快覆提升溫暖 0.215（N = 3）。\n")
	line := "快覆提升溫暖 0.215（N = 3）。"
	l.claim("c", line, says("0", line, "快覆提升溫暖 0.215（N = 3）", measured(at("new", "speed", "estimate"), Supports), measured(at("old", "speed", "n"), Supports)))
	got := l.assess().Claims[0].Assertions[0]
	equal(t, got.State, want.Mixed)
	equal(t, got.Frozen, []string{want.Mixed})
	l.claim("c", line, says("0", line, "快覆提升溫暖 0.215（N = 3）", measured(at("new", "speed", "estimate"), Supports), measured(at("new", "speed", "n"), Supports)))
	got = l.assess().Claims[0].Assertions[0]
	equal(t, []any{got.State, got.Frozen}, []any{Supported, nil})
	// A number of the sentence that is bound to the other run mixes them again.
	l.mark(Marks{Numbers: []Binding{{ID: "n", Anchor: l.words(line, "3"), Value: Formula{Loc: new(at("old", "speed", "n"))}}}})
	equal(t, l.assess().states(0)[0], MixedRuns)
	// It is found where both stand now, and only inside the words of the assertion.
	l.write("新加的一段放在前面。\n\n" + line + "\n")
	equal(t, l.assess().states(0)[0], MixedRuns)
	l.claim("c", line, says("0", line, "快覆提升溫暖 0.215", measured(at("new", "speed", "estimate"), Supports)))
	equal(t, l.assess().states(0)[0], Supported)
}

// A claim of the library shows at most what it says itself.
func TestStrengthOfALibraryClaim(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	for strength, want := range map[string]string{"association": Supported, "causal": OutOfScope} {
		a := says("0", "快覆提升溫暖。", "快覆提升溫暖", l.of("a", func(e *Support) { e.Shows = Wording{} }))
		a.Wording = Wording{Strength: strength}
		l.claim("c", "快覆提升溫暖。", a)
		equal(t, l.assess().states(0)[0], want)
	}
}

func TestUnfreeze(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	got := l.judge(l.of("a", nil), l.of("d", nil))
	ask := func(sha, reason string) error {
		d, err := l.desk(home, l.paper)
		must(t, err)
		_, err = l.Unfreeze(home, me, ThawRequest{Head: l.head("c", d.claims[0].Ref.Version), Paper: l.paper, Thaw: Thaw{"0", sha, reason}})
		return err
	}
	is(t, ask(got.StateSHA256, " "), refs.ErrInvalid)
	refused(t, ask("other", "已看过两边"), "state_changed")
	d, err := l.desk(home, l.paper)
	must(t, err)
	q := ThawRequest{Head: l.head("c", d.claims[0].Ref.Version), Paper: l.paper, Thaw: Thaw{"0", got.StateSHA256, "已看过两边"}}
	first, err := l.Unfreeze(home, me, q)
	must(t, err)
	again, err := l.Unfreeze(home, me, q)
	must(t, err)
	equal(t, again.Ref, first.Ref)
	_, err = l.Unfreeze(home, bot, q)
	is(t, err, refs.ErrIdentity)
	q.Head, q.Assertion = l.head("c", first.Ref.Version), "9"
	_, err = l.Unfreeze(home, me, q)
	is(t, err, refs.ErrNotFound)
	now := l.assess().Claims[0].Assertions[0]
	equal(t, []any{now.State, now.Frozen}, []any{Conflict, nil})
	refused(t, ask(got.StateSHA256, "再来一次"), "not_frozen")
	// Another state freezes it again, although the reason is still there.
	now = l.judge(l.of("a", nil), l.of("d", nil), l.of("g", nil))
	equal(t, now.Frozen, []string{Conflict})
}

func TestP13_Q7780(t *testing.T) {
	want := script(t).Expected.V287
	l := newLab(t)
	x := l.write(want.Order[1] + want.Order[2] + want.Order[0] + "\n\n" + want.Tombstone + "\n")
	counter := x.ofSentence(x.Structure.idOf(t, want.Tombstone))
	against := Support{Ref: counter, Aspect: "inference", Relation: Contradicts, Reviewed: true}
	l.claim("c", want.Order[1], says("0", want.Order[1], "速度和意願相關", against))
	got := l.assess()
	equal(t, []any{got.states(0)[0], got.Claims[0].Assertions[0].Frozen, len(got.Tombstones)}, []any{Refuted, nil, 0})
	l.write(strings.Join(want.Order, "\n\n"))
	got = l.assess()
	equal(t, got.Tombstones, []Tombstone{{counter, want.Tombstone, got.Claims[0].Claim, "0"}})
	equal(t, got.Claims[0].Assertions[0].Frozen, []string{CounterRemoved})
	held, err := l.Holds(home, l.open(l.doc).ofSentence(got.Claims[0].Places[0].Sentence))
	must(t, err)
	equal(t, held, []string{CounterRemoved})
	// Putting the sentence back is one way out.
	l.write(strings.Join(want.Order, "\n\n") + "\n\n" + want.Tombstone)
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, nil)
	// A reason is another, and so is another finding against the words.
	l.write(strings.Join(want.Order, "\n\n"))
	l.mark(Marks{Deletions: []Deletion{{counter, "访谈对象不属于本研究"}}})
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, nil)
	l.mark(Marks{})
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, []string{CounterRemoved})
	l.claim("c", want.Order[1], says("0", want.Order[1], "速度和意願相關", against, l.of("d", nil)))
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, nil)
}

func TestP13_C15_only_counterevidence_deleted(t *testing.T) {
	want := script(t).Expected.V287
	l := newLab(t)
	x := l.write(want.Order[1] + "\n\n" + want.Tombstone + "\n")
	against := Support{Ref: x.ofSentence("s4"), Aspect: "inference", Relation: Contradicts, Reviewed: true}
	l.claim("c", want.Order[1], says("0", want.Order[1], "相關", l.of("a", nil), against))
	y := l.write(want.Order[1] + "\n")
	equal(t, y.Alignment.Deleted, []string{"s4"})
	got := l.assess()
	// The finding still counts. The text is not better supported without it.
	equal(t, []any{got.states(0)[0], got.Claims[0].Assertions[0].Frozen}, []any{Conflict, []string{Conflict, CounterRemoved}})
	equal(t, got.Tombstones[0].Text, want.Tombstone)
}

// A finding that was only reworded is still in the paper.
func TestCounterevidenceThatWasReworded(t *testing.T) {
	l := newLab(t)
	first, second := "快覆提升溫暖。", "唯一反證是另一組的反向訪談。"
	x := l.write(first + "\n\n" + second + "\n")
	counter := x.ofSentence(x.Structure.idOf(t, second))
	l.claim("c", first, says("0", first, first, Support{Ref: counter, Aspect: "inference", Relation: Contradicts, Reviewed: true}))
	l.write(first+"\n\n另一組的訪談方向相反。\n", Tie{x.Structure.idOf(t, second), "另一組的訪談方向相反。"})
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, nil)
	l.write(first + "\n")
	equal(t, l.assess().Claims[0].Assertions[0].Frozen, []string{CounterRemoved})
	d := l.desked()
	for _, ref := range []refs.Ref{{Study: south, Kind: "sentence", ID: counter.ID, Version: 1}, {Study: home, Kind: "sentence", ID: "other/body#s2", Version: 1}} {
		gone, err := d.deleted(ref)
		must(t, err)
		equal(t, gone, false)
	}
}

// What has to be narrowed is named where it stands now, and waits to be confirmed
// once the sentence was rewritten.
func TestNarrowedSentenceIsTheNewest(t *testing.T) {
	l := newLab(t)
	first := "快覆提升溫暖，兩組都是如此。"
	l.write(first + "\n")
	l.claim("c", first, says("0", first, "快覆提升溫暖", l.of("a", nil)))
	y := l.write("新加的一段放在前面。\n\n" + first + "\n")
	n := l.assess(l.lit["a"]).Narrow[0]
	equal(t, []any{n.Sentence, n.State}, []any{y.ofSentence(y.Structure.idOf(t, first)), Confirmed})
	second := "只有一組說快覆提升溫暖。"
	z := l.write(second+"\n", Tie{y.Structure.idOf(t, first), second})
	n = l.assess(l.lit["a"]).Narrow[0]
	equal(t, []any{n.Sentence, n.Span, n.Text, n.State}, []any{z.ofSentence(z.Structure.idOf(t, second)), Span{5, 11}, "快覆提升溫暖", Pending})
	l.write("新加的一段放在前面。\n")
	equal(t, l.assess(l.lit["a"]).Narrow, []Narrowed{})
}

func TestClaimRefusals(t *testing.T) {
	line := "快覆提升溫暖 −0.21。"
	l := newLab(t)
	x := l.write(line + "\n")
	good := func() ClaimRequest {
		return l.asks("c", line, says("0", line, "快覆提升溫暖", l.of("a", nil)))
	}
	type change func(*ClaimRequest)
	for name, c := range map[string]struct {
		change change
		reason string // of a refusal, or empty for an invalid request
		is     error
	}{
		"no assertion":       {func(q *ClaimRequest) { q.Assertions = nil }, "", refs.ErrInvalid},
		"same id":            {func(q *ClaimRequest) { q.Assertions = append(q.Assertions, q.Assertions[0]) }, "", refs.ErrInvalid},
		"kind":               {func(q *ClaimRequest) { q.Assertions[0].Kind = "other" }, "", refs.ErrInvalid},
		"other words":        {func(q *ClaimRequest) { q.Assertions[0].Text = "快覆提升冷淡" }, library.QuoteMismatch, nil},
		"cut number":         {func(q *ClaimRequest) { q.Assertions[0] = says("0", line, "溫暖 −0") }, "span_cuts_number", nil},
		"outside the anchor": {func(q *ClaimRequest) { q.Anchor = l.words(line, "溫暖") }, "", refs.ErrInvalid},
		"wrong sentence":     {func(q *ClaimRequest) { q.Anchor.Sentence = "s9" }, "", refs.ErrInvalid},
		"anchor words":       {func(q *ClaimRequest) { q.Anchor.Text = "快" }, library.QuoteMismatch, nil},
		"anchor digest":      {func(q *ClaimRequest) { q.Anchor.Document.SHA256 = strings.Repeat("0", 64) }, "", refs.ErrDigest},
		"other paper":        {func(q *ClaimRequest) { q.Anchor.Document.ID = "other/body" }, "", refs.ErrInvalid},
		"strength":           {func(q *ClaimRequest) { q.Assertions[0].Wording.Strength = "proven" }, "", refs.ErrInvalid},
		"mark without words": {func(q *ClaimRequest) { q.Assertions[0].Marks = map[string]Span{"level": {0, 2}} }, "", refs.ErrInvalid},
		"mark outside": {func(q *ClaimRequest) {
			q.Assertions[0].Wording.Level, q.Assertions[0].Marks = "team", map[string]Span{"level": {5, 12}}
		}, "", refs.ErrInvalid},
		"relation":     {func(q *ClaimRequest) { q.Assertions[0].Evidence[0].Relation = "proves" }, "", refs.ErrInvalid},
		"no part":      {func(q *ClaimRequest) { q.Assertions[0].Evidence[0].Parts = library.Parts{} }, "", refs.ErrInvalid},
		"part too far": {func(q *ClaimRequest) { q.Assertions[0].Evidence[0].Parts.Passages = []int{1} }, "", refs.ErrInvalid},
		"same evidence": {func(q *ClaimRequest) {
			q.Assertions[0].Evidence = append(q.Assertions[0].Evidence, q.Assertions[0].Evidence[0])
		}, "", refs.ErrInvalid},
		"unknown kind":    {func(q *ClaimRequest) { q.Assertions[0].Evidence[0].Ref.Kind = "proposal" }, "", refs.ErrInvalid},
		"evidence digest": {func(q *ClaimRequest) { q.Assertions[0].Evidence[0].Ref.SHA256 = strings.Repeat("0", 64) }, "", refs.ErrDigest},
		"real study":      {func(q *ClaimRequest) { q.Assertions[0].Evidence[0].Ref.Study.Synthetic = false }, "synthetic_mixed", nil},
		"unknown run": {func(q *ClaimRequest) {
			q.Assertions[0].Evidence = []Support{measured(at("lost", "speed", "estimate"), Supports)}
		}, "", refs.ErrNotFound},
		"two locators": {func(q *ClaimRequest) {
			e := measured(at("new", "speed", "estimate"), Supports)
			e.Locator.Output = &OutputAt{Path: "a.csv", SHA256: strings.Repeat("0", 64)}
			q.Assertions[0].Evidence = []Support{e}
		}, "", refs.ErrInvalid},
		"sentence as first hand": {func(q *ClaimRequest) {
			q.Assertions[0].Evidence = []Support{{Ref: x.ofSentence("s2"), Aspect: "inference", Relation: Supports, Primary: true}}
		}, "", refs.ErrInvalid},
		"model as first hand": {func(q *ClaimRequest) {
			q.Assertions[0].Evidence = []Support{{Ref: refs.Ref{Study: home, Kind: "model", ID: "m", Version: 1}, Aspect: "inference", Relation: Supports, Primary: true}}
		}, "", refs.ErrInvalid},
		"role without hypothesis": {func(q *ClaimRequest) { q.Assertions[0].Role = Exploratory }, "", refs.ErrInvalid},
	} {
		q := good()
		c.change(&q)
		_, err := l.SaveClaim(home, me, q)
		if c.reason != "" {
			var r *library.Refused
			if !errors.As(err, &r) || r.Reasons[0] != c.reason {
				t.Errorf("%s: %v", name, err)
			}
		} else if !errors.Is(err, c.is) {
			t.Errorf("%s: %v", name, err)
		}
	}
	equal(t, len(l.assess().Claims), 0)
	_, err := l.SaveClaim(home, bot, good())
	is(t, err, refs.ErrIdentity)
	must(t, func() error { _, err := l.SaveClaim(home, me, good()); return err }())
	raw, err := json.Marshal(l.assess())
	must(t, err)
	if strings.Contains(string(raw), "null") {
		t.Fatal("a list is missing", string(raw))
	}
}

// A result that lost its number, or its file, is no evidence for one.
func TestResultsThatLostTheirNumber(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	l.cells["sun/score"] = "0.2"
	data := []byte("group,rate\nfast,0.21\n")
	l.outputs["out/rate.csv"] = data
	file := ResultLoc{runRef("new"), Locator{Output: &OutputAt{Path: "out/rate.csv", SHA256: fs.Hash(data)}}}
	inside := file
	inside.Locator.Output = &OutputAt{"out/rate.csv", fs.Hash(data), map[string]string{"group": "fast"}, "rate"}
	got := l.judge(measured(measuredAt("sun"), Supports), measured(file, Supports), measured(inside, Supports))
	equal(t, []any{got.State, len(got.Fallen)}, []any{Supported, 0})
	delete(l.cells, "sun/score")
	delete(l.outputs, "out/rate.csv")
	reasons := []string{}
	for _, f := range l.assess().Claims[0].Assertions[0].Fallen {
		reasons = append(reasons, f.Reasons...)
	}
	equal(t, reasons, []string{"no_value:undetermined", "result_unusable", "result_unusable"})
	l.judge(l.of("a", nil))
	bare := *l.Store
	bare.Library = nil
	_, err := bare.Assess(home, l.paper)
	is(t, err, ErrNotWired)
	// Without a reader of runs nobody can say that a run fell away.
	for _, loc := range []ResultLoc{at("new", "speed", "estimate"), measuredAt("sun")} {
		l.cells["sun/score"] = "0.2"
		l.judge(measured(loc, Supports))
		bare = *l.Store
		bare.Runs, bare.Measurements = nil, nil
		_, err = bare.Assess(home, l.paper)
		is(t, err, ErrNotWired)
	}
}

// What fell away since does not stop the researcher from changing the claim.
func TestOldEvidenceMayStay(t *testing.T) {
	l := newLab(t)
	l.write("快覆提升溫暖。\n")
	e := measured(at("new", "speed", "estimate"), Supports)
	equal(t, l.judge(e).State, Supported)
	l.untrusted["new"] = true
	got := l.judge(e, l.of("c", nil))
	equal(t, []any{got.State, got.Before, got.Fallen}, []any{Partial, Supported, []Fallen{{e.Ref, []string{"run_unusable"}}}})
}
