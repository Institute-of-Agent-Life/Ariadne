package coding

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// answers says yes to some of the questions and no to all others.
func answers(yes ...string) Answers {
	a := func(q string) Answer {
		if slices.Contains(yes, q) {
			return Answer{"yes", "原文"}
		}
		return Answer{"no", "原文"}
	}
	return Answers{a("duplicate_capture"), a("same_account"), a("same_event"), a("same_phenomenon"), a("original_speaker"), a("text_source")}
}

func (l *lab) pair(dataset refs.Ref, a Answers, items ...string) IdentityJudgmentRequest {
	q := IdentityJudgmentRequest{Head: l.head("", 0), identityJudgment: identityJudgment{Answers: a, DecisionReason: "逐字比较"}}
	for _, item := range items {
		x := l.item(dataset, item)
		q.Items = append(q.Items, rawdata.Quote{Record: l.record(dataset, item), Span: library.Span{0, len([]rune(x.Text))}, Quote: x.Text})
	}
	return q
}

func (l *lab) compared(dataset refs.Ref, a Answers, items ...string) refs.Ref {
	l.t.Helper()
	o, err := l.JudgeIdentity(study, me, l.pair(dataset, a, items...))
	must(l.t, err)
	return o.Ref
}

func (l *lab) merge(dataset refs.Ref, representative string, judgments []refs.Ref, items ...string) (refs.Ref, error) {
	l.t.Helper()
	o, err := l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), dataset, []IdentityGroup{{l.ids(items...), Merge, &l.ids(representative)[0], judgments}}})
	return o.Ref, err
}

type labelled struct {
	Records  map[string]string
	Versions []map[string]*string
	Group    struct {
		Members        []string
		Representative string
	}
}

type measured struct {
	Denominator []string
	Numerator   []string
	Gap         []string
	Excluded    map[string]string
	Share       *string
}

// The shares of the sample, for two versions of a definition and three ways to
// treat two comments that look like one.
func TestT02(t *testing.T) {
	t.Parallel()
	in := fixture[labelled](t, "labels.json")
	want := fixture[struct{ T02 map[string]json.RawMessage }](t, "expected.json").T02
	l := fresh(t)
	table := "id,text\n"
	for _, k := range []string{"r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8"} {
		table += k + "," + in.Records[k] + "\n"
	}
	dataset := l.data(table)
	m := Meaning{Labels: []Label{{ID: "positive", Role: Topic}, {ID: "negative", Role: Topic}}, Statement: "被迫补救"}
	definitions := []refs.Ref{l.define(m)}
	o, err := l.SaveDefinition(study, me, DefinitionRequest{Head: l.head(definitions[0].ID, 1), Meaning: m})
	must(t, err)
	definitions = append(definitions, o.Ref)
	for v, definition := range definitions {
		for item, label := range in.Versions[v] {
			if label != nil {
				l.judge(dataset, nil, definition, item, *label)
			}
		}
	}
	j := l.compared(dataset, answers("duplicate_capture"), in.Group.Members...)
	merged, err := l.merge(dataset, in.Group.Representative, []refs.Ref{j}, in.Group.Members...)
	must(t, err)
	other := func(decision string) *refs.Ref {
		o, err := l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), dataset, []IdentityGroup{{Members: l.ids(in.Group.Members...), Decision: decision}}})
		must(t, err)
		return &o.Ref
	}
	tally := func(identity *refs.Ref, definition refs.Ref) (out Tally, positive []string, units []Unit) {
		l.read(func(r *Reader) error {
			d, err := r.Definition(definition)
			must(t, err)
			units, err = r.Units(dataset, identity, definition)
			out = d.Tally(units)
			return err
		})
		for _, u := range units {
			if u.Status == Labelled && slices.Contains(u.Labels.IDs(), "positive") {
				positive = append(positive, u.Item)
			}
		}
		return out, positive, units
	}
	for name, identity := range map[string]*refs.Ref{"merge": &merged, "keep": other(Keep), "exclude": other(Exclude)} {
		for v, definition := range definitions {
			var w measured
			must(t, json.Unmarshal(want[name+string(rune('1'+v))], &w))
			got, positive, _ := tally(identity, definition)
			equal(t, got.Denominator, len(w.Denominator))
			equal(t, []string{l.short(positive), l.short(got.NotCovered)}, []string{strings.Join(w.Numerator, " "), strings.Join(w.Gap, " ")})
			equal(t, got.Counts[0].Items, len(w.Numerator))
			for _, u := range got.Excluded {
				equal(t, u.Reason, w.Excluded[l.short([]string{u.Item})])
			}
		}
	}
	// To say that one cannot tell is not to have said nothing.
	_, err = l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definitions[1], []Action{{Type: JudgedEvent, Item: l.ids("r2")[0], UndeterminedReason: "看不出"}}})
	must(t, err)
	got, _, _ := tally(nil, definitions[1])
	equal(t, []any{got.Counts[0].Items, got.Counts[1].Items, l.short(got.Undetermined), got.NotCovered}, []any{1, 6, "r2", []string{}})
}

func TestIdentity(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,昨天更新后一直闪退,p\nb,昨天更新后一直闪退了,q\nc,客服不理人,p\nd,NA,p\ne,更新后 闪退,s\n")
	ask := func(change func(*IdentityJudgmentRequest)) error {
		q := l.pair(dataset, answers("same_event"), "a", "b")
		change(&q)
		_, err := l.JudgeIdentity(study, me, q)
		return err
	}
	names(t, ask(func(q *IdentityJudgmentRequest) { q.Items = q.Items[:1] }), "items")
	names(t, ask(func(q *IdentityJudgmentRequest) { q.Items[1] = q.Items[0] }), "items")
	names(t, ask(func(q *IdentityJudgmentRequest) { q.Answers.TextSource.Value = "maybe" }), "answers")
	names(t, ask(func(q *IdentityJudgmentRequest) { q.Answers.SamePhenomenon.Basis = " " }), "answers")
	names(t, ask(func(q *IdentityJudgmentRequest) { q.DecisionReason = "" }), "decision_reason")
	refused(t, ask(func(q *IdentityJudgmentRequest) { q.Items[1].Quote = "昨天更新后从不闪退了" }), "quote_mismatch")
	refused(t, ask(func(q *IdentityJudgmentRequest) {
		q.Items[1] = rawdata.Quote{Record: l.record(dataset, "d"), Span: library.Span{0, 2}, Quote: "NA"}
	}), "text_missing")
	refused(t, ask(func(q *IdentityJudgmentRequest) {
		q.Items[1] = rawdata.Quote{Record: l.record(dataset, "e"), Span: library.Span{3, 4}, Quote: " "}
	}), "quote_mismatch")
	is(t, ask(func(q *IdentityJudgmentRequest) { q.Items[1].Record = dataset }), refs.ErrKind)
	// A quote can say from where somebody has the text. That has to be true.
	names(t, ask(func(q *IdentityJudgmentRequest) {
		q.Items[1].Dataset = &dataset
		q.Items[1].Capture = &l.item(dataset, "a").Capture
	}), "capture")
	must(t, ask(func(q *IdentityJudgmentRequest) {
		q.Items[1].Dataset = &dataset
		q.Items[1].Capture = &l.item(dataset, "b").Capture
	}))
	guess := l.pair(dataset, answers(), "a", "b")
	guess.Items[0].Quote = "昨天更新后没有闪退"
	_, err := l.JudgeIdentity(study, bot, guess) // and is not told that it is wrong
	is(t, err, refs.ErrIdentity)

	ab, bc := l.compared(dataset, answers("same_event"), "a", "b"), l.compared(dataset, answers("same_account"), "a", "c")
	_, err = l.merge(dataset, "a", []refs.Ref{bc}, "a", "c")
	refused(t, err, "shared_account_only")
	_, err = l.merge(dataset, "a", []refs.Ref{ab, bc}, "a", "b", "c")
	refused(t, err, "shared_account_only")
	_, err = l.merge(dataset, "a", []refs.Ref{ab}, "a", "b", "e")
	refused(t, err, "not_connected")
	_, err = l.merge(dataset, "a", []refs.Ref{l.compared(dataset, answers("same_phenomenon", "original_speaker", "text_source"), "a", "e")}, "a", "e")
	refused(t, err, "not_connected")
	_, err = l.merge(dataset, "a", []refs.Ref{ab}, "a", "b")
	must(t, err)

	// The answers were changed, so what rests on the first ones cannot be saved.
	q := l.pair(dataset, answers("same_phenomenon"), "a", "b")
	q.Head = l.head(ab.ID, 1)
	next, err := l.JudgeIdentity(study, me, q)
	must(t, err)
	j, err := refs.Read[IdentityJudgment](next)
	must(t, err)
	equal(t, j.Supersedes, 1)
	q.Head = l.head(ab.ID, 1)
	_, err = l.JudgeIdentity(study, me, q)
	outdated(t, err)
	_, err = l.merge(dataset, "a", []refs.Ref{ab}, "a", "b")
	refused(t, err, "judgment_outdated")

	save := func(groups ...IdentityGroup) error {
		_, err := l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), dataset, groups})
		return err
	}
	a := l.ids("a")[0]
	for field, list := range map[string][][]IdentityGroup{
		"groups.members":        {{{Decision: Keep}}, {{Members: []string{"nobody"}, Decision: Keep}}, {{Members: l.ids("a"), Decision: Merge, Representative: &a}}, {{Members: l.ids("a"), Decision: Keep}, {Members: l.ids("a", "b"), Decision: Exclude}}},
		"groups.decision":       {{{Members: l.ids("a", "b"), Decision: "join"}}},
		"groups.representative": {{{Members: l.ids("a", "b"), Decision: Merge}}, {{Members: l.ids("b", "c"), Decision: Merge, Representative: &a}}, {{Members: l.ids("a", "b"), Decision: Keep, Representative: &a}}},
	} {
		for _, groups := range list {
			names(t, save(groups...), field)
		}
	}
	_, err = l.SaveIdentity(study, bot, IdentityRequest{l.head("", 0), dataset, nil})
	is(t, err, refs.ErrIdentity)

	o, err := l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), dataset, nil})
	must(t, err)
	elsewhere := l.again(dataset)
	_, err = l.SaveIdentity(study, me, IdentityRequest{l.head(o.Ref.ID, 1), elsewhere, nil})
	names(t, err, "dataset")
	again := IdentityRequest{l.head(o.Ref.ID, 1), dataset, []IdentityGroup{{Members: l.ids("a", "b"), Decision: Exclude}}}
	for range 2 {
		o2, err := l.SaveIdentity(study, me, again)
		must(t, err)
		equal(t, o2.Ref.Version, 2)
	}
	definition := l.define(tone())
	is(t, l.Read(study, func(r *Reader) error {
		_, err := r.Units(elsewhere, &o.Ref, definition)
		names(t, err, "identity")
		return nil
	}), nil)
}

// What was compared is what the comment said then. Of its new words nobody has
// said anything.
func TestIdentityVersion(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	may, first := l.enter("store", "2025-05-01", "id,text\na,昨天更新后一直闪退\nb,昨天更新后一直闪退了\n", nil)
	old := l.pick([]refs.Ref{may}, []refs.Ref{first})
	j := l.compared(old, answers("same_event"), "a", "b")
	_, err := l.merge(old, "a", []refs.Ref{j}, "a", "b")
	must(t, err)
	june, second := l.enter("store", "2025-06-01", "id,text\na,现在已经修好了\nb,昨天更新后一直闪退了\n", &may)
	now := l.pick([]refs.Ref{may, june}, []refs.Ref{first, second})
	equal(t, []int{l.item(now, "a").Version, l.item(now, "b").Version}, []int{2, 1})
	_, err = l.merge(now, "a", []refs.Ref{j}, "a", "b")
	refused(t, err, "judgment_outside_group")
	_, err = l.merge(now, "a", []refs.Ref{l.compared(now, answers("same_event"), "a", "b")}, "a", "b")
	must(t, err)
}

// The original stands for its translation and never the other way round. A
// representative that a definition is not made for leaves its group visible.
func TestRepresentative(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,language,translation_of\na,更新后一直闪退,zh,\nb,crashes since the update,en,a\nc,客服不理人,zh,\n")
	j := l.compared(dataset, answers("duplicate_capture"), "a", "b")
	_, err := l.merge(dataset, "b", []refs.Ref{j}, "a", "b")
	refused(t, err, "translation")
	same, err := l.merge(dataset, "a", []refs.Ref{j}, "a", "b")
	must(t, err)
	m := tone()
	for _, c := range []struct {
		language string
		want     map[string][]any
	}{
		{"zh", map[string][]any{"a": {NotCovered, "", 0}, "b": {Excluded, Merge, 0}, "c": {NotCovered, "", -1}}},
		{"en", map[string][]any{"a": {Excluded, "out_of_validity:language", 0}, "b": {Excluded, Merge, 0}, "c": {Excluded, "out_of_validity:language", -1}}},
	} {
		m.Valid.Languages = []string{c.language}
		definition := l.define(m)
		l.read(func(r *Reader) error {
			units, err := r.Units(dataset, &same, definition)
			for _, u := range units {
				equal(t, []any{u.Status, u.Reason, u.Group}, c.want[l.short([]string{u.Item})])
			}
			return err
		})
	}
}

// Merged comments that are not labelled alike count as undetermined, until the
// researcher says what they are. That holds for just these labels.
func TestConflict(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,昨天更新后一直闪退\nb,昨天更新后一直闪退了\nc,客服不理人\n")
	definition := l.define(tone())
	j := l.compared(dataset, answers("duplicate_capture"), "a", "b")
	identity, err := l.merge(dataset, "a", []refs.Ref{j}, "a", "b")
	must(t, err)
	unit := func() (u Unit) {
		l.read(func(r *Reader) error {
			list, err := r.Units(dataset, &identity, definition)
			u = list[0]
			equal(t, []string{list[1].Status, list[1].Reason}, []string{Excluded, Merge})
			return err
		})
		return u
	}
	status := func() []any { u := unit(); return []any{u.Status, u.Labels.IDs(), u.Conflict} }
	equal(t, status(), []any{NotCovered, []string{}, false})
	l.judge(dataset, nil, definition, "b", "bad")
	equal(t, status(), []any{Undetermined, []string{}, true})
	l.judge(dataset, nil, definition, "a", "bad")
	equal(t, status(), []any{Labelled, []string{"bad"}, false})
	resolve := func(change func(*ResolveRequest)) error {
		q := ResolveRequest{l.next(), 0, Resolution{identity, 0, definition, unit().StateSHA256, l.says(dataset, "a", "slow"), "以第一条为准"}}
		change(&q)
		return l.ResolveGroup(study, me, q)
	}
	same := func(*ResolveRequest) {}
	refused(t, resolve(same), "no_conflict")
	l.judge(dataset, nil, definition, "b", "good")
	old := unit()
	equal(t, status(), []any{Undetermined, []string{}, true})
	refused(t, resolve(func(q *ResolveRequest) { q.Reason = "" }), "reason_missing")
	refused(t, resolve(func(q *ResolveRequest) { q.Claims = l.says(dataset, "a", "fast") }), "unknown_label:fast")
	names(t, resolve(func(q *ResolveRequest) { q.Group = 1 }), "group")
	names(t, resolve(func(q *ResolveRequest) { q.Group = -1 }), "group")
	kept, err := l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), dataset, []IdentityGroup{{Members: l.ids("a", "b"), Decision: Keep}}})
	must(t, err)
	names(t, resolve(func(q *ResolveRequest) { q.Identity = kept.Ref }), "group")
	err = resolve(func(q *ResolveRequest) { q.StateSHA256 = strings.Repeat("0", 64) })
	var stale *Stale
	if !errors.As(err, &stale) || len(stale.Latest) != 2 {
		t.Fatal(err)
	}
	is(t, l.ResolveGroup(study, bot, ResolveRequest{RequestID: l.next()}), refs.ErrIdentity)
	must(t, resolve(same))
	equal(t, status(), []any{Labelled, []string{"slow"}, false})
	equal(t, unit().StateSHA256, old.StateSHA256)

	again, err := l.merge(dataset, "a", []refs.Ref{j}, "a", "b")
	must(t, err)
	first := identity
	identity = again // it was said about another identity
	equal(t, status(), []any{Undetermined, []string{}, true})
	identity = first
	l.judge(dataset, nil, definition, "b", "slow")
	equal(t, status(), []any{Undetermined, []string{}, true})
	must(t, resolve(func(q *ResolveRequest) { q.Claims = nil }))
	equal(t, status(), []any{Undetermined, []string{}, false})

	// To say that none applies, that one cannot tell and to take back what one
	// said are not the same.
	act := func(item, kind string, labels Labels, undetermined string) {
		_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{{Type: kind, Item: l.ids(item)[0], Prev: l.state(dataset, definition, item).Seq, Labels: labels, UndeterminedReason: undetermined, Reason: "再看"}}})
		must(t, err)
	}
	act("a", JudgedEvent, Labels{}, "")
	act("b", JudgedEvent, nil, "看不出")
	equal(t, status(), []any{Undetermined, []string{}, true})
	act("a", JudgedEvent, nil, "看不出")
	equal(t, status(), []any{Undetermined, []string{}, false})
	act("a", ReturnedEvent, nil, "")
	equal(t, status(), []any{Undetermined, []string{}, false})

	is(t, l.Read(study, func(r *Reader) error { _, err := r.Units(l.fake(), nil, definition); return err }), refs.ErrNotFound)
}

// Two comments of one account do not have to say the same.
func TestConstrain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,昨天很慢,p\nb,今天很慢,p\nc,客服不理人,q\nd,NA,q\n")
	definition := l.define(tone())
	bond := func(change func(*BondRequest)) error {
		q := BondRequest{l.next(), dataset, Bond{Kind: Equal, Definition: definition, Label: "slow", Items: l.ids("a", "b"), Prev: []int{0, 0}, Reason: "说同一次",
			Evidence: []BondEvidence{{l.ids("a")[0], l.shows(dataset, "a").Evidence}, {l.ids("b")[0], l.shows(dataset, "b").Evidence}}}}
		change(&q)
		return l.Constrain(study, me, q)
	}
	half := func(q *BondRequest) { q.Evidence = q.Evidence[:1] }
	refused(t, bond(half), "evidence_missing")
	l.compared(dataset, answers("same_account"), "a", "b")
	refused(t, bond(half), "shared_account_only")
	l.compared(dataset, answers("same_event"), "a", "b")
	refused(t, bond(half), "evidence_missing")
	refused(t, bond(func(q *BondRequest) { q.Reason = "" }), "reason_missing")
	refused(t, bond(func(q *BondRequest) { q.Evidence[1].Quote = "今天很快" }), "quote_mismatch")
	refused(t, bond(func(q *BondRequest) { q.Items[1] = l.ids("d")[0] }), "text_missing")
	is(t, bond(func(q *BondRequest) { q.Prev[0] = 7 }), refs.ErrConflict)
	names(t, bond(func(q *BondRequest) { q.Label = "fast" }), "label")
	names(t, bond(func(q *BondRequest) { q.Evidence[1].Item = l.ids("c")[0] }), "evidence")
	for _, change := range []func(*BondRequest){
		func(q *BondRequest) { q.Kind = "same" }, func(q *BondRequest) { q.Items = q.Items[:1] }, func(q *BondRequest) { q.Items[1] = q.Items[0] }, func(q *BondRequest) { q.Prev = nil },
		func(q *BondRequest) { q.Value = new(true) }, func(q *BondRequest) { q.Kind, q.Items, q.Prev = Fixed, q.Items[:1], q.Prev[:1] },
	} {
		names(t, bond(change), "items")
	}
	is(t, l.Constrain(study, bot, BondRequest{RequestID: l.next()}), refs.ErrIdentity)
	must(t, bond(func(*BondRequest) {}))
	must(t, bond(func(q *BondRequest) { q.Kind = Exclusive }))
	must(t, bond(func(q *BondRequest) {
		q.Kind, q.Items, q.Prev, q.Evidence, q.Value = Fixed, q.Items[:1], q.Prev[:1], q.Evidence[:1], new(true)
	}))
	l.read(func(r *Reader) error {
		g, err := r.Log(dataset)
		equal(t, []any{len(g.Events), g.Events[2].Type}, []any{3, ConstraintEvent})
		return err
	})
}

// A text can have several labels and mention each of them several times. It is
// still one text.
func TestP11_R08_05_Labels(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,很慢很慢很慢\nb,很慢\nc,不错\nd,无\ne,无\n")
	m := tone()
	m.Constraints = append(m.Constraints, Constraint{"implies", []string{"slow", "bad"}})
	definition := l.define(m)
	x := l.item(dataset, "a")
	at := func(i int) Evidence { return Evidence{library.Span{2 * i, 2*i + 2}, "很慢"} }
	claims := []LabelClaim{{Label: "slow", Count: 3, Spans: []Evidence{at(0), at(1), at(2)}}, {Label: "bad", Count: 1, Spans: []Evidence{at(0)}}}
	l.read(func(r *Reader) error {
		d, err := r.Definition(definition)
		must(t, err)
		must(t, ValidateLabels(&d, x, claims))
		must(t, ValidateLabels(&d, x, nil))
		refused(t, ValidateLabels(&d, x, claims[:1]), "implies:slow,bad")
		refused(t, ValidateLabels(&d, x, append(claims[1:2:2], claims[1])), "label_twice:bad")
		refused(t, ValidateLabels(&d, x, append(l.says(dataset, "a", "good"), claims[1])), "exclusive:good,bad")
		refused(t, ValidateLabels(&d, x, l.says(dataset, "a", "fast")), "unknown_label:fast")
		for why, change := range map[string]func(*LabelClaim){
			"count":            func(c *LabelClaim) { c.Count = 0 },
			"evidence_missing": func(c *LabelClaim) { c.Spans = nil },
			"quote_mismatch":   func(c *LabelClaim) { c.Spans = []Evidence{at(0), {library.Span{0, 2}, "不慢"}} },
			"roles":            func(c *LabelClaim) { c.Roles = &Roles{} },
		} {
			c := claims[1]
			change(&c)
			refused(t, ValidateLabels(&d, x, []LabelClaim{c}), why+":bad")
		}
		return nil
	})

	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{
		{Type: JudgedEvent, Item: x.ID, Labels: claims},
		{Type: JudgedEvent, Item: l.ids("b")[0], Labels: l.says(dataset, "b", "slow", "bad")},
		{Type: JudgedEvent, Item: l.ids("c")[0], Labels: l.says(dataset, "c", "good")},
		{Type: JudgedEvent, Item: l.ids("d")[0], Labels: Labels{}},
		{Type: JudgedEvent, Item: l.ids("e")[0], UndeterminedReason: "看不出"},
	}})
	must(t, err)
	l.read(func(r *Reader) error {
		d, err := r.Definition(definition)
		must(t, err)
		units, err := r.Units(dataset, nil, definition)
		must(t, err)
		got := d.Tally(units)
		equal(t, got.Counts, []Count{{"good", 1, 1}, {"bad", 2, 2}, {"slow", 2, 4}})
		equal(t, []any{got.Denominator, got.None, got.Undetermined, got.NotCovered}, []any{5, 1, l.ids("e"), []string{}})
		return nil
	})
}

// A definition holds for the original words, and for the time, the versions and
// the languages that it was made for.
func TestP11_R08_09_Language(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,date,language,app,translation_of\n" +
		"a,很慢,2025-05-01,zh,2.0,\nb,很慢啊,2025-04-30,zh,2.0,\nc,很慢呀,2025-06-01,zh,2.0,\nd,slow,2025-05-02,en,2.0,\ne,好慢,2025-05-02,zh-TW,2.0,\n" +
		"f,很慢呢,2025-05-02,zh,1.0,\ng,很慢呐,,,,\nh,very slow,2025-05-02,en,2.0,a\n")
	m := tone()
	m.Valid = Valid{From: new(day("2025-05-01")), To: new(day("2025-06-01")), Languages: []string{"zh"}, AppVersions: []string{"2.0"}}
	definition := l.define(m)
	l.read(func(r *Reader) error {
		d, err := r.Definition(definition)
		must(t, err)
		for item, why := range map[string][]string{"a": nil, "b": {"out_of_validity:time"}, "c": {"out_of_validity:time"}, "d": {"out_of_validity:language"},
			"e": nil, "f": {"out_of_validity:app_version"}, "g": nil, "h": {"translation"}} {
			x := l.item(dataset, item)
			if err := ValidateLabels(&d, x, l.says(dataset, item, "bad")); len(why) == 0 {
				must(t, err)
			} else {
				refused(t, err, why...)
			}
		}
		equal(t, d.Validity(l.item(dataset, "g")), Validity{[]string{}, []string{"time", "app_version", "language"}})
		return nil
	})
	_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, nil, definition, []Action{l.action(dataset, definition, "h", "bad")}})
	refused(t, err, "translation") // the original is what somebody said
	_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: m, Examples: []Case{l.shows(dataset, "h")}})
	refused(t, err, "translation")

	// Nobody has to judge what the definition is not made for.
	set := l.dev(dataset, "a", "b", "d")
	p := l.progress(set, definition)
	slices.Sort(p.Outside)
	equal(t, []any{p.Remaining, p.Judged, p.Outside, p.Next}, []any{1, 0, l.ids("b", "d"), l.ids("a")[0]})
	l.judge(dataset, &set, definition, "a", "bad")
	equal(t, l.progress(set, definition).Remaining, 0)
	equal(t, l.view(set.ID).State, Completed)
	l.read(func(r *Reader) error {
		units, err := r.Units(dataset, nil, definition)
		must(t, err)
		for _, u := range units {
			if u.Item == l.ids("b")[0] {
				equal(t, []string{u.Status, u.Reason}, []string{Excluded, "out_of_validity:time"})
			}
		}
		return nil
	})
}

// What makes items one is said about just these items, as they are in the
// dataset.
func TestMergeWithinGroup(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	table := "id,text\na,昨天更新后一直闪退\nb,更新以后总是崩溃\nc,一打开就退出去了\nd,刚打开就没了\n"
	may, first := l.enter("store", "2025-05-01", table, nil)
	june, second := l.enter("store", "2025-06-01", table, &may)
	batches, schemas := []refs.Ref{may, june}, []refs.Ref{first, second}
	dataset := l.pick(batches, schemas)
	ac, cb := l.compared(dataset, answers("same_event"), "a", "c"), l.compared(dataset, answers("same_event"), "c", "b")
	_, err := l.merge(dataset, "a", []refs.Ref{ac, cb}, "a", "b")
	refused(t, err, "judgment_outside_group")
	_, err = l.merge(dataset, "a", []refs.Ref{ac, cb}, "a", "b", "c")
	must(t, err)
	_, err = l.merge(dataset, "a", []refs.Ref{ac, l.compared(dataset, answers("same_event"), "b", "d")}, "a", "b", "c", "d")
	refused(t, err, "not_connected")
	_, err = l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), dataset, []IdentityGroup{{Members: l.ids("a", "b"), Decision: Keep, Judgments: []refs.Ref{ac}}}})
	refused(t, err, "judgment_outside_group")

	// Another version of a judgment is about the same comments.
	q := l.pair(dataset, answers("same_event"), "a", "b")
	q.Head = l.head(ac.ID, 1)
	_, err = l.JudgeIdentity(study, me, q)
	names(t, err, "items")
	q = l.pair(dataset, answers("same_event"), "c", "a")
	q.Head = l.head(ac.ID, 1)
	_, err = l.JudgeIdentity(study, me, q)
	must(t, err)

	// One comment that was collected twice is two items until somebody says so.
	o, err := l.Raw.CreateDataset(study, me, rawdata.DatasetRequest{RequestID: l.next(), Selection: rawdata.Selection{
		Batches: batches, Schemas: schemas, AsOf: time.Now().Add(time.Hour), CountBasis: rawdata.PerCapture, Deleted: "exclude"}})
	must(t, err)
	twice, other := []string{}, ""
	l.read(func(r *Reader) error {
		f, err := r.Frame(o.Ref)
		if err != nil {
			return err
		}
		for _, x := range f.Items {
			if strings.HasSuffix(x.Record, ":a") {
				twice = append(twice, x.ID)
			} else if strings.HasSuffix(x.Record, ":c") {
				other = x.ID
			}
		}
		return err
	})
	equal(t, len(twice), 2)
	save := func(judgments []refs.Ref, members ...string) error {
		_, err := l.SaveIdentity(study, me, IdentityRequest{l.head("", 0), o.Ref, []IdentityGroup{{Members: members, Decision: Merge, Representative: &twice[0], Judgments: judgments}}})
		return err
	}
	refused(t, save(nil, twice...), "not_connected")
	again := l.compared(dataset, answers("same_event"), "a", "c")
	must(t, save([]refs.Ref{again}, append(twice, other)...))
}

// Two windows show the same conflict, and the word of one does not vanish behind
// that of the other.
func TestTwoResolutions(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,昨天更新后一直闪退\nb,昨天更新后一直闪退了\n")
	definition := l.define(tone())
	identity, err := l.merge(dataset, "a", []refs.Ref{l.compared(dataset, answers("same_event"), "a", "b")}, "a", "b")
	must(t, err)
	l.judge(dataset, nil, definition, "a", "good")
	l.judge(dataset, nil, definition, "b", "bad")
	unit := func() (u Unit) {
		l.read(func(r *Reader) error { list, err := r.Units(dataset, &identity, definition); u = list[0]; return err })
		return u
	}
	ask := func(id string, prev int, label string) ResolveRequest {
		return ResolveRequest{id, prev, Resolution{identity, 0, definition, unit().StateSHA256, l.says(dataset, "a", label), "以此为准"}}
	}
	first, second := ask("one", unit().Resolved, "good"), ask("two", unit().Resolved, "bad")
	must(t, l.ResolveGroup(study, me, first))
	err = l.ResolveGroup(study, me, second)
	is(t, err, refs.ErrConflict)
	var latest *Resolved
	if !errors.As(err, &latest) {
		t.Fatal(err)
	}
	equal(t, []any{latest.Seq, latest.Latest}, []any{unit().Resolved, first.Resolution})
	must(t, l.ResolveGroup(study, me, first)) // which is not carried out again
	equal(t, []any{unit().Labels.IDs(), unit().Resolved}, []any{[]string{"good"}, latest.Seq})
	is(t, l.ResolveGroup(study, me, ask("three", latest.Seq+1, "bad")), refs.ErrConflict)
	must(t, l.ResolveGroup(study, me, ask("four", latest.Seq, "bad")))
	equal(t, []any{unit().Labels.IDs(), unit().Resolved}, []any{[]string{"bad"}, latest.Seq + 1})

	// When the labels change, nothing is resolved any more.
	l.judge(dataset, nil, definition, "b", "slow")
	equal(t, []any{unit().Conflict, unit().Resolved}, []any{true, 0})
	is(t, l.ResolveGroup(study, me, ask("five", latest.Seq+1, "bad")), refs.ErrConflict)
	must(t, l.ResolveGroup(study, me, ask("six", 0, "slow")))
}

// However often a text is said to mention something, the numbers stay numbers.
func TestMentions(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(twelve)
	d := Definition{Meaning: tone()}
	claims := func(item string, n int) Labels {
		out := l.says(dataset, item, "bad")
		out[0].Count = n
		return out
	}
	must(t, ValidateLabels(&d, l.item(dataset, "a"), claims("a", 1_000_000)))
	refused(t, ValidateLabels(&d, l.item(dataset, "a"), claims("a", 1_000_001)), "count:bad")
	got := d.Tally([]Unit{{Status: Labelled, Labels: claims("a", math.MaxInt)}, {Status: Labelled, Labels: claims("b", 1)}})
	equal(t, got.Counts[1], Count{"bad", 2, 1_000_001})
}
