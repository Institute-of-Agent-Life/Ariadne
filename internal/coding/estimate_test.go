package coding

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestEstimate(t *testing.T) {
	t.Parallel()
	known := map[string]string{}
	d := &drawn{Draw: Draw{RandomN: 1, Eligible: 9, Excluded: []Exclusion{{}},
		Strata: []Sized{{Stratum{ID: "x", N: 1}, 4}, {Stratum{ID: other}, 5}},
		Items:  []Chosen{{Item: "a", Stratum: "x", Prob: "1/3"}, {Item: "b", Stratum: "x", Prob: "1/3"}, {Item: "c", Stratum: other, Prob: "1/9"}}}}
	say := func(list string) func(string) string {
		return func(item string) string {
			return map[byte]string{'y': Yes, 'n': No, '?': Undetermined, 'o': Outside, '-': ""}[list[item[0]-'a']]
		}
	}
	text := func(e Estimate) string {
		out := []string{}
		for _, x := range []*string{e.Value, e.Low, e.High} {
			if x == nil {
				out = append(out, "-")
			} else {
				out = append(out, *x)
			}
		}
		return strings.Join(append(append(out, e.Reasons...), e.Missing...), " ")
	}
	for outcome, want := range map[string]string{
		"yyy": "1 1 1", "nnn": "0 0 0", "ynn": "1/5 1/5 1/5", "nny": "3/5 3/5 3/5", "y?n": "- 1/5 2/5", "y-n": "- - - not_judged",
	} {
		equal(t, text(d.estimate(say(outcome), known, false)), want)
	}
	equal(t, text(d.estimate(say("oyn"), known, false)), "1/4 1/4 1/4") // of those that it applies to
	equal(t, text(d.estimate(say("ooy"), known, false)), "1 1 1")
	known["a"] = Burned
	equal(t, text(d.estimate(say("yoy"), known, false)), "- - - strata_missing x") // the only one that it applied to
	equal(t, text(d.estimate(say("ooy"), known, false)), "1 1 1")
	equal(t, text(d.estimate(say("yny"), known, false)), "3/4 3/4 3/4")
	known["b"] = Development
	equal(t, text(d.estimate(say("yyy"), known, false)), "- - - strata_missing x")
	equal(t, text(d.estimate(say("yyy"), known, true)), "- - - other_set_closed")

	// The only item of a cell was set aside, so nothing stands for it.
	clear(known)
	d.Cells = []Cell{{Strata: []string{"x"}, Size: 2}, {Strata: []string{"x"}, Size: 2}, {Strata: []string{other}, Size: 5}}
	equal(t, text(d.estimate(say("yyy"), known, false)), "1 1 1")
	d.Cells = []Cell{{Strata: []string{"x"}, Size: 3}, {Strata: []string{other, "x"}, Size: 1}, {Strata: []string{other}, Size: 4}}
	equal(t, text(d.estimate(say("yyy"), known, false)), "- - - strata_missing x other")

	// A stratum without items lacks nothing.
	d.Cells, d.RandomN, d.Items = nil, 0, d.Items[:2]
	d.Strata = []Sized{d.Strata[0], {Stratum{ID: "none"}, 0}}
	equal(t, text(d.estimate(say("yy"), known, false)), "1 1 1")
}

// What a definition is not made for is no part of what its share is about.
func TestShare(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(6, ",language", func(i int) string { return "," + []string{"zh", "en"}[i/4] }))
	m := tone()
	m.Valid.Languages = []string{"zh"}
	definition := l.define(m)
	set, err := l.check(dataset, 6, anyTime)
	must(t, err)
	set = l.opened(l.sealed(set))
	share := func() (e Estimate) {
		l.read(func(r *Reader) (err error) { e, err = r.Share(set, definition, "bad"); return err })
		return e
	}
	for i, labels := range [][]string{{"bad"}, {"good"}, {}} {
		l.judge(dataset, &set, definition, fmt.Sprintf("i%02d", i), labels...)
	}
	equal(t, share().Reasons, []string{"not_judged"})
	_, err = l.Judge(study, me, JudgeRequest{l.next(), dataset, &set, definition, []Action{{Type: JudgedEvent, Item: l.ids("i03")[0], UndeterminedReason: "看不出"}}})
	must(t, err)
	e := share()
	equal(t, []any{e.Cases, *e.Low, *e.High, e.Value, len(e.Aside), e.Aside[0].Reason}, []any{4, "1/4", "1/2", nil, 2, Outside})

	// Of a stratum that lost its last case that the definition is made for,
	// nothing is known.
	for _, lost := range []bool{false, true} {
		l := fresh(t)
		dataset := l.data(spread(3, ",language", func(i int) string { return "," + []string{"zh", "en", "zh"}[i] }))
		definition := l.define(m)
		o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Check, Dataset: dataset, Selection: Selection{Time: anyTime, Strata: []Stratum{{"s", "rare", Rule{Items: l.ids("i00", "i01")}, 2}, {"t", "rare", Rule{Items: l.ids("i02")}, 1}}}})
		must(t, err)
		set := l.opened(l.sealed(o.Ref))
		for _, item := range []string{"i00", "i02"} {
			l.judge(dataset, &set, definition, item, "bad")
		}
		if lost {
			_, err = l.uses("example", dataset, "i00", true)
			must(t, err)
		}
		l.read(func(r *Reader) error {
			e, err := r.Share(set, definition, "bad")
			if lost {
				equal(t, []any{e.Missing, e.Value, e.Low, e.High}, []any{[]string{"s"}, nil, nil, nil})
			} else {
				equal(t, []any{e.Missing, *e.Value}, []any{[]string{}, "1"})
			}
			return err
		})
	}
}

// The first judgment after a set was opened is what others are measured by. How
// much it is worth depends on what was known before.
func TestReferences(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(8, "", nothing))
	elsewhere := l.again(dataset)
	in := map[string]string{} // one record is an item of both
	for i := range 8 {
		name := fmt.Sprintf("i%02d", i)
		in[name] = l.id[name]
	}
	first, second := l.define(tone()), l.define(tone())
	set, err := l.check(dataset, 8, anyTime)
	must(t, err)
	set = l.sealed(set)
	l.judge(dataset, nil, first, "i01", "bad")
	l.judge(elsewhere, nil, first, "i02", "bad")
	set = l.opened(set)
	x := l.proposes(dataset, &set, first, "0.9", "bad", "i03", "i04")
	open := func(item string) {
		_, err := l.Open(study, me, OpenRequest{l.next(), &set, x, l.ids(item)[0]})
		must(t, err)
	}
	must(t, l.SetMode(study, me, ModeRequest{l.next(), set, l.progress(set, first).LastSeq, Mode{SuggestionFirst, 10, PerGroup}}))
	open("i03")
	want := map[string]Reference{}
	for i, label := range []string{"good", "good", "good", "good", "good", "bad"} {
		name := fmt.Sprintf("i%02d", i)
		e := l.judge(dataset, &set, first, name, label)
		l.read(func(r *Reader) error {
			ref, err := r.Event(e.ID)
			want[in[name]] = Reference{in[name], Independent, &ref, Labelled, l.says(dataset, name, label)}
			return err
		})
	}
	open("i04") // after the judgment
	_, err = l.Judge(study, me, JudgeRequest{l.next(), dataset, &set, first, []Action{{Type: JudgedEvent, Item: in["i06"], UndeterminedReason: "看不出"}}})
	must(t, err)
	l.judge(dataset, &set, second, "i07", "bad")
	l.judge(dataset, &set, first, "i04", "bad") // which comes too late
	for item, standing := range map[string]string{"i01": Development, "i02": Development, "i03": SeenBefore} {
		x := want[in[item]]
		x.Standing = standing
		want[in[item]] = x
	}
	l.read(func(r *Reader) error {
		list, err := r.References(set, first)
		must(t, err)
		equal(t, len(list), 8)
		for _, x := range list {
			switch x.Item {
			case in["i06"]:
				equal(t, []any{x.Status, x.Standing, x.Event != nil}, []any{Undetermined, Independent, true})
			case in["i07"]:
				equal(t, []any{x.Status, x.Standing, x.Event}, []any{NotCovered, Independent, nil})
			default:
				equal(t, x, want[x.Item])
			}
		}
		return nil
	})
}

// What a check set loses to development is counted apart and never comes back.
func TestBurned(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(12, ",account", func(i int) string { return ",p" + fmt.Sprint(i/2) }))
	first := l.define(tone())
	set, err := l.check(dataset, 12, anyTime)
	must(t, err)
	set = l.sealed(set)
	q := DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(dataset, "i02")}}
	was := tree(t, l.dir)
	_, err = l.SaveDefinition(study, me, q)
	refused(t, err, "check_set_independence")
	equal(t, tree(t, l.dir), was)
	q.AcceptBurn = true
	_, err = l.SaveDefinition(study, me, q)
	must(t, err)
	l.read(func(r *Reader) error { // the event does not say which
		g, err := r.Log(dataset)
		must(t, err)
		equal(t, []any{len(g.Events), g.Events[0].Type}, []any{1, BurnedEvent})
		if strings.Contains(string(g.Events[0].Body), l.ids("i02")[0]) {
			t.Fatal("names the case")
		}
		return nil
	})
	if v := l.view(set.ID); v.Details != nil {
		t.Fatal("open")
	}

	set = l.opened(set)
	v := l.view(set.ID)
	equal(t, len(v.Details.Burned), 1)
	equal(t, l.short(v.Details.Burned[0].Items), "i02 i03") // with the other one of that account
	copied := func() (out []string) {
		l.read(func(r *Reader) error {
			list, err := r.Sets()
			must(t, err)
			for _, x := range list {
				if x.Ref.ID != set.ID {
					equal(t, []any{x.Role, x.Origin}, []any{Dev, set})
					items := []string{}
					for _, c := range x.Details.Items {
						equal(t, c.Via, Burned)
						items = append(items, c.Item)
					}
					out = append(out, l.short(items))
				}
			}
			return nil
		})
		slices.Sort(out)
		return out
	}
	equal(t, copied(), []string{"i02 i03"})

	// Later losses of the opened set are handed over at once, the first ones not
	// again.
	for i := range 12 {
		l.judge(dataset, &set, first, fmt.Sprintf("i%02d", i), []string{"good", "bad"}[i%2])
	}
	_, err = l.SaveDefinition(study, me, DefinitionRequest{Head: l.head("", 0), Meaning: tone(), Examples: []Case{l.shows(dataset, "i03"), l.shows(dataset, "i05")}, AcceptBurn: true})
	must(t, err)
	equal(t, copied(), []string{"i02 i03", "i04 i05"})
	l.read(func(r *Reader) error {
		list, err := r.References(set, first)
		must(t, err)
		standing := map[string][]string{}
		for _, x := range list {
			standing[x.Standing] = append(standing[x.Standing], x.Item)
		}
		equal(t, l.short(standing[Development]), "i02 i03 i04 i05")
		equal(t, len(standing[Independent]), 8)
		e, err := r.Share(set, first, "bad")
		must(t, err)
		equal(t, []any{e.Cases, *e.Value, len(e.Aside), e.Aside[0].Reason}, []any{8, "1/2", 4, Burned})
		_, err = r.Share(set, first, "fast")
		names(t, err, "label")
		return nil
	})
}

// Until a check set is opened, nothing that anybody can read depends on which
// cases it has.
func TestP11_R08_06_Seal(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data(spread(30, "", nothing))
	definition := l.define(tone(), l.shows(dataset, "i00"))
	draft, err := l.check(dataset, 6, anyTime)
	must(t, err)
	closed := func(ref refs.Ref) {
		t.Helper()
		v := l.view(ref.ID)
		if v.Details != nil {
			t.Fatal("details of a closed set")
		}
		b, err := json.Marshal(v)
		must(t, err)
		for _, id := range l.id {
			if strings.Contains(string(b), id) {
				t.Fatal("a case is named", string(b))
			}
		}
		for item := range l.id {
			_, err := l.Judge(study, me, JudgeRequest{l.next(), dataset, &ref, definition, []Action{l.action(dataset, definition, item, "bad")}})
			refused(t, err, "set_not_opened") // the same for all, whether they are in it or not
		}
		_, err = l.Judge(study, me, JudgeRequest{l.next(), dataset, &ref, definition, []Action{{Type: JudgedEvent, Item: "nobody"}}})
		refused(t, err, "set_not_opened")
		refused(t, l.SetMode(study, me, ModeRequest{l.next(), ref, 99, usual}), "set_not_opened")
		refused(t, l.AddReasonCode(study, me, CodeRequest{l.next(), ref, 99, Code{"a", "b"}}), "set_not_opened")
		_, err = l.Submit(study, bot, l.grant(dataset, &ref, "i01"), SuggestionRequest{RequestID: l.next(), Tool: SuggestLabel, Dataset: dataset, Set: &ref, Definition: definition, Proposals: []Proposal{{}}})
		refused(t, err, "set_not_opened")
		must(t, l.Read(study, func(r *Reader) error {
			_, err := r.Progress(ref, definition)
			refused(t, err, "set_not_opened")
			_, err = r.Disagreements(ref, definition)
			refused(t, err, "set_not_opened")
			_, err = r.References(ref, definition)
			refused(t, err, "set_not_opened")
			_, err = r.Estimate(ref, func(string) string { return Yes })
			refused(t, err, "set_not_opened")
			_, err = r.Share(ref, definition, "bad")
			refused(t, err, "set_not_opened")
			_, err = r.Compare(dataset, &ref, definition, "0.9")
			refused(t, err, "set_not_opened")
			_, err = r.Release(l.grant(dataset, &ref, "i01"), definition, "full")
			refused(t, err, "set_not_opened")
			return nil
		}))
	}
	closed(draft)
	_, err = l.OpenSet(study, me, Named{l.next(), draft.ID, draft.SHA256})
	refused(t, err, "not_sealed")
	sealed := l.sealed(draft)
	closed(sealed)
	_, err = l.SealSet(study, me, Named{l.next(), sealed.ID, sealed.SHA256})
	refused(t, err, "already_sealed")
	again := SetRequest{Head: l.head(sealed.ID, sealed.Version), Role: Check, Dataset: dataset, Selection: Selection{RandomN: 7, Time: anyTime}}
	_, err = l.SaveSet(study, me, again)
	refused(t, err, "already_sealed")
	_, err = l.OpenSet(study, me, Named{l.next(), draft.ID, draft.SHA256})
	outdated(t, err) // that is the draft, which is not the last version
	_, err = l.OpenSet(study, bot, Named{l.next(), sealed.ID, sealed.SHA256})
	is(t, err, refs.ErrIdentity)

	// Nothing on the disk names a case, beside the sealed files and the data.
	secret := strings.Fields(l.cases(sealed))
	for name, content := range tree(t, l.dir) {
		if strings.HasPrefix(name, "coding/") && !strings.Contains(name, "/sealed/") || strings.HasPrefix(name, "intents") && strings.Contains(content, `"kind":"coding`) {
			for _, item := range secret {
				if strings.Contains(content, l.ids(item)[0]) {
					t.Fatal(name, "names", item)
				}
			}
		}
	}

	// Another set does not tell what was kept out of it.
	dev, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Dev, Dataset: dataset, Selection: Selection{RandomN: 3, Strata: []Stratum{{"s", "rare", Rule{Items: l.ids("i00")}, 0}}}})
	must(t, err)
	open := l.opened(dev.Ref)
	d := l.view(open.ID).Details
	equal(t, []any{d.Withheld, d.Eligible, d.Seed, d.Strata[0].Size, len(d.Strata), d.Items[0].Prob}, []any{true, nil, nil, nil, 1, ""})
	equal(t, d.Excluded, []Exclusion{{Item: l.ids("i00")[0], Reason: usedInDefinition}})
	l.read(func(r *Reader) error {
		e, err := r.Estimate(open, func(string) string { return Yes })
		must(t, err)
		equal(t, []any{e.Reasons, e.Missing, e.Scope, e.Value}, []any{[]string{"other_set_closed"}, []string{}, "只代表抽样框", nil})
		return nil
	})

	v, err := l.OpenSet(study, me, Named{l.next(), sealed.ID, sealed.SHA256})
	must(t, err)
	items := []string{}
	for _, c := range v.Details.Items {
		items = append(items, c.Item)
	}
	slices.Sort(items)
	equal(t, Seal(v.Details.Salt, items), l.view(draft.ID).ItemsSeal) // which was known all the time
	equal(t, l.short(items), strings.Join(secret, " "))
	equal(t, v.State, Opened)
	if d = l.view(open.ID).Details; d.Withheld || d.Seed == nil || *d.Eligible != 23 || len(d.Excluded) != 7 {
		t.Fatal(d)
	}
	_, err = l.OpenSet(study, me, Named{l.next(), sealed.ID, sealed.SHA256})
	refused(t, err, "already_opened")
}

// What somebody judged while a check set was closed belongs to development, in
// every answer about the set and whatever the clock says.
func TestJudgedWhileClosed(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"here", "elsewhere", "after", "rule"} {
		l := fresh(t)
		dataset := l.data(spread(1, "", nothing))
		elsewhere := l.again(dataset)
		l.learn(dataset)
		definition := l.define(tone())
		set, err := l.check(dataset, 1, anyTime)
		must(t, err)
		set = l.sealed(set)
		if way == "rule" { // which reads a case without anybody looking
			ruleset := refs.Ref{Study: study, Kind: "ruleset", ID: "rs", Version: 1, SHA256: strings.Repeat("1", 64)}
			l.line(dataset, nil, Act{Item: l.ids("i00")[0], Type: AppliedEvent, Body: body(Applied{definition, ruleset, l.says(dataset, "i00", "bad")})})
			set = l.opened(set)
			l.judge(dataset, &set, definition, "i00", "bad")
			l.read(func(r *Reader) error {
				list, err := r.References(set, definition)
				equal(t, list[0].Standing, Independent)
				return err
			})
			continue
		}
		from := map[string]refs.Ref{"here": dataset, "elsewhere": elsewhere, "after": elsewhere}[way]
		if way == "after" {
			set = l.opened(set)
		}
		l.learn(from)
		e := l.judge(from, nil, definition, "i00", "bad")
		l.learn(dataset)
		if way != "here" { // the clock is set back, or was wrong before
			b, err := os.ReadFile(l.file(from))
			must(t, err)
			was, err := e.At.MarshalJSON()
			must(t, err)
			at := map[string]string{"elsewhere": `"2099-01-01T00:00:00Z"`, "after": `"2001-01-01T00:00:00Z"`}[way]
			must(t, os.WriteFile(l.file(from), []byte(strings.Replace(string(b), string(was), at, 1)), 0600))
		}
		if way != "after" {
			set = l.opened(set)
		}
		look := func() (out []any) {
			l.read(func(r *Reader) error {
				share, err := r.Share(set, definition, "bad")
				must(t, err)
				same, err := r.Estimate(set, func(string) string { return Yes })
				must(t, err)
				p, err := r.Progress(set, definition)
				must(t, err)
				v, err := r.Set(set.ID)
				must(t, err)
				list, err := r.References(set, definition)
				out = []any{share.Value != nil, share.Cases, share.Aside, same.Value != nil, p.Judged, p.Remaining, v.State, list[0].Standing, list[0].Status}
				return err
			})
			return out
		}
		aside := []Exclusion{{Item: l.ids("i00")[0], Reason: Development}}
		if way == "after" {
			equal(t, look(), []any{false, 1, []Exclusion{}, true, 0, 1, Opened, Independent, NotCovered})
			l.judge(dataset, &set, definition, "i00", "bad")
			equal(t, look(), []any{true, 1, []Exclusion{}, true, 1, 0, Completed, Independent, Labelled})
			continue
		}
		equal(t, look(), []any{false, 0, aside, false, 0, 1, Opened, Development, NotCovered})
		l.judge(dataset, &set, definition, "i00", "bad") // anew, which makes it no more independent
		equal(t, look(), []any{false, 0, aside, false, 1, 0, Completed, Development, Labelled})
	}

	// In a set for development there is nothing that could not be told.
	l := fresh(t)
	dataset := l.data(spread(1, "", nothing))
	definition := l.define(tone())
	l.judge(dataset, nil, definition, "i00", "bad")
	equal(t, l.view(l.dev(dataset, "i00").ID).State, Completed)
	o, err := l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Train, Dataset: dataset, Selection: Selection{RandomN: 1}})
	refused(t, err, "not_enough_items") // the first set has it
	l = fresh(t)
	dataset = l.data(spread(1, "", nothing))
	definition = l.define(tone())
	l.judge(dataset, nil, definition, "i00", "bad")
	o, err = l.SaveSet(study, me, SetRequest{Head: l.head("", 0), Role: Train, Dataset: dataset, Selection: Selection{RandomN: 1}})
	must(t, err)
	set := l.opened(o.Ref)
	l.read(func(r *Reader) error {
		e, err := r.Share(set, definition, "bad")
		must(t, err)
		equal(t, []any{*e.Value, e.Aside}, []any{"1", []Exclusion{}})
		list, err := r.References(set, definition)
		equal(t, list[0].Standing, Development)
		return err
	})
}
