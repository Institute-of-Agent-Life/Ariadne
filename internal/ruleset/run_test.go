package ruleset

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// The synthetic example of a ruleset that has an item for each destination.
type example struct {
	Rows []struct {
		Item, Language, Text, Group string
		Score                       *int
	}
	Language          string
	Drop              string
	Labels, Exclusive []string
	Exceptions        []struct{ Item string }
	Swap              []struct {
		Item, G, H string
		Rank       int
	}
	Steps    []string
	Comments map[string]string
	Locked   struct{ Item, Label, Reason string }
	Script   struct {
		MinScore int `json:"min_score"`
	}
	Corrections map[string]string
}

type expected struct {
	Rules struct {
		Destinations map[string][]string
		Accepted     []struct{ Item string }
		NextBatch    []string `json:"next_batch"`
		Conflicts    []struct{ Item, Label, By, Reason string }
		Order        struct {
			Original, Swapped, Changed []string
			First                      int
			Same                       bool
		}
		Script struct {
			Changed, Authoritative []string
			Same                   bool
		}
		Corrected []string
		Branch    struct {
			Parent, Version int
			Items           []struct{ Item string }
		}
	}
}

// review builds the ruleset of the example on its table.
func (l *lab) review(x example) (ruleset, dataset, definition refs.Ref) {
	l.t.Helper()
	table := "id,language,text,group,score\n"
	for _, r := range x.Rows {
		score := ""
		if r.Score != nil {
			score = strconv.Itoa(*r.Score)
		}
		table += strings.Join([]string{r.Item, r.Language, r.Text, r.Group, score}, ",") + "\n"
	}
	dataset, definition = l.data(table), l.define(tone())
	steps := []Step{drops(words(x.Drop)), merges("score", "desc", "group")}
	for i, word := range x.Labels {
		// A condition about the score can only be told where there is one.
		w := wording(definition, Expr{All: []Expr{words(word), not(field("score", "none"))}}, x.Exclusive[i])
		if i == 0 {
			for _, e := range x.Exceptions {
				w.Exceptions = append(w.Exceptions, Exception{Dataset: dataset, Item: l.items(dataset, e.Item)[0], Keep: coding.Undetermined, Reason: "原文有歧义"})
			}
		}
		steps = append(steps, labelling(l.rule(w)))
	}
	return l.scoped(definition, Scope{Languages: []string{x.Language}}, steps...), dataset, definition
}

func TestP11_R07_12_Queues(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x, want := fixture[example](t, "rules.json"), fixture[expected](t, "expected.json").Rules
	ruleset, dataset, definition := l.review(x)
	got := map[string][]string{}
	places := l.places(asks(ruleset, dataset))
	for name, p := range places {
		got[p.Destination] = append(got[p.Destination], name)
	}
	equal(t, got, want.Destinations)
	equal(t, places["drop"].Reasons, []string{"不算数"})
	equal(t, places["dup"].Representative, l.items(dataset, "ok")[0])
	equal(t, places["maybe"].Missing, []string{"field:score"})
	equal(t, places["both"].Reasons, []string{"exclusive:negative,positive"})
	equal(t, places["both"].Labels.IDs(), []string{"negative", "positive"})
	equal(t, places["out"].Reasons, []string{"language"})
	equal(t, places["except"].With, "rule")

	// The queues of a run say the same, and only one of them gets a label.
	l.approves(asks(ruleset, dataset))
	b := l.ran(ruleset, dataset)
	equal(t, b.Denominators, Denominators{8, 6})
	for _, d := range destinations {
		list, err := l.Queue(jia, me, ruleset, dataset, d)
		must(t, err)
		equal(t, []any{len(list), b.Counts[d], l.short(dataset, list[0].Item)}, []any{1, 1, want.Destinations[d][0]})
	}
	for _, r := range x.Rows {
		if s := l.state(dataset, definition, r.Item); (s.Seq > 0) != (r.Item == want.Destinations[Applied][0]) {
			t.Fatalf("%s: %+v", r.Item, s)
		}
	}
	_, err := l.Queue(jia, me, ruleset, dataset, "elsewhere")
	names(t, err, "destination")
}

func TestP11_R07_11_Swap(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x, want := fixture[example](t, "rules.json"), fixture[expected](t, "expected.json").Rules.Order
	table := "id,text,g,h,rank\n"
	for _, r := range x.Swap {
		table += strings.Join([]string{strings.ToLower(r.Item), "慢", r.G, r.H, strconv.Itoa(r.Rank)}, ",") + "\n"
	}
	dataset, definition := l.data(table), l.define(tone())
	steps := []Step{}
	for _, s := range x.Steps {
		op, arg, _ := strings.Cut(s, ":")
		if op == "dedupe" {
			steps = append(steps, merges("rank", "asc", arg))
		} else {
			steps = append(steps, drops(field("id", strings.ToLower(arg))))
		}
	}
	ruleset := l.set(definition, append(steps, l.gives(definition, words("慢"), "slow"))...)
	upper := func(items []string) []string { return strings.Fields(strings.ToUpper(l.short(dataset, items...))) }
	ask := func(i, j int) (*Swapped, error) {
		return l.Swap(jia, me, SwapRequest{asks(ruleset, dataset), i, j})
	}
	got, err := ask(1, 2)
	must(t, err)
	changed := []string{}
	for _, c := range got.Changed {
		changed = append(changed, c.Item)
	}
	last := len(steps) - 1
	equal(t, []any{upper(got.Original[last].Out), upper(got.Swapped[last].Out), got.First, got.Same}, []any{want.Original, want.Swapped, want.First, want.Same})
	equal(t, upper(changed), want.Changed)
	equal(t, upper(got.At), []string{"A", "B"})
	equal(t, []int{len(got.Original[last].Out), len(got.Swapped[last].Out)}, []int{1, 1}) // the numbers alone hide it
	for _, c := range got.Changed {
		if c.Original.Destination == c.Swapped.Destination {
			t.Fatalf("%+v", c)
		}
	}
	again, err := ask(1, 2)
	must(t, err)
	equal(t, again, got)
	for _, at := range [][2]int{{0, 1}, {1, 5}, {2, 2}, {-1, 1}} {
		_, err = ask(at[0], at[1])
		names(t, err, "steps")
	}

	// Steps that do not depend on one another can change places.
	same, err := l.Swap(jia, me, SwapRequest{asks(l.set(definition, drops(field("id", "a")), drops(field("id", "b"))), dataset), 1, 2})
	must(t, err)
	equal(t, []any{same.Same, len(same.Changed), same.First}, []any{true, 0, 1})
}

func TestSteps(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,score,group\na,很慢,1,x\nb,慢,,x\nc,快,10,x\nd,慢,9,\ne,NA,2,y\n")
	definition := l.define(tone())
	slow := l.gives(definition, words("慢"), "slow")
	keeps := drops(words("慢"))
	keeps.OnTrue = "keep"
	for _, c := range []struct {
		want  string
		steps []Step
	}{
		{"a:applied b:applied c:no_match d:applied e:ambiguous", []Step{slow}},
		{"a:filtered b:filtered c:no_match d:filtered e:ambiguous", []Step{drops(words("慢")), slow}},
		{"a:applied b:applied c:filtered d:applied e:ambiguous", []Step{keeps, slow}},
		// Numbers go by their size, and who has none comes last.
		{"a:applied b:merged c:merged d:ambiguous e:ambiguous", []Step{merges("score", "asc", "group"), slow}},
		{"a:merged b:merged c:no_match d:ambiguous e:ambiguous", []Step{merges("score", "desc", "group"), slow}},
		// What an earlier step took out cannot stand for others.
		{"a:applied b:merged c:filtered d:ambiguous e:ambiguous", []Step{drops(words("快")), merges("score", "desc", "group"), slow}},
		{"a:applied b:filtered c:no_match d:applied e:ambiguous", []Step{drops(field("id", "b")), slow}},
	} {
		l.ends(asks(l.set(definition, c.steps...), dataset), c.want)
	}
	// Of equals the item with the smaller id stands for the others.
	got := l.ends(asks(l.set(definition, merges("text", "asc", "text"), slow), dataset), "a:applied b:applied c:no_match d:merged e:ambiguous")
	equal(t, got["d"].Representative, l.items(dataset, "b")[0])
}

func TestRepresentative(t *testing.T) {
	t.Parallel()
	list := []*coding.Item{}
	for i, v := range []string{"b", "10", "", "9.5", "a", "-3", "9.50", " "} {
		list = append(list, &coding.Item{ID: strconv.Itoa(i), Values: map[string]rawdata.Value{"v": {Raw: v}}})
	}
	for order, want := range map[string]string{"asc": "5 3 6 1 4 0 2 7", "desc": "0 4 1 3 6 5 2 7"} {
		r := Representative{"v", order}
		sorted := slices.Clone(list)
		slices.SortFunc(sorted, r.compare)
		got := []string{}
		for _, x := range sorted {
			got = append(got, x.ID)
		}
		equal(t, strings.Join(got, " "), want)
		for _, a := range list { // it is an order
			for _, b := range list {
				if r.compare(a, b)*r.compare(b, a) >= 0 && a != b {
					t.Fatal(a.ID, b.ID)
				}
			}
		}
	}

	// Times go by when they are. Their texts have fractions of any length, and those
	// of a column are in the notation of its source.
	list = nil
	for i, s := range []string{"2025-01-01T00:00:00.11Z", "2025-01-01T00:00:00Z", "2025-01-01T00:00:00.1Z", "2024-12-31T23:00:00-02:00", ""} {
		x := &coding.Item{ID: strconv.Itoa(i), Values: map[string]rawdata.Value{"day": {Raw: "(NA)"}}}
		if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
			x.EventAt, x.CapturedAt = &at, at
			x.Values["day"] = rawdata.Value{Raw: []string{"3/1/2025", "4/1/2025", "2/1/2025", "1/1/2025"}[i], At: &at}
		}
		list = append(list, x)
	}
	for _, field := range []string{eventAt, capturedAt, "day"} {
		for order, want := range map[string]string{"asc": "1 2 0 3", "desc": "3 0 2 1"} {
			r := Representative{field, order}
			sorted, got := slices.Clone(list), []string{}
			if field == capturedAt {
				sorted = sorted[:4] // everything was captured at some time
			} else if want += " 4"; field == "day" && order == "desc" {
				want = "4 " + strings.TrimSuffix(want, " 4") // a word is after all times, whatever it begins with
			}
			slices.SortFunc(sorted, r.compare)
			for _, x := range sorted {
				got = append(got, x.ID)
			}
			equal(t, []string{field, order, strings.Join(got, " ")}, []string{field, order, want})
		}
	}
}

// What the researcher said about an item stands, whichever way they said it. Where
// a rule comes to the same there is nothing to decide.
func TestResearcherStands(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,慢\nb,慢\nc,慢\nd,慢\ne,慢\nf,慢\ng,慢\nh,快\n")
	definition := l.define(tone())
	l.judge(dataset, definition, "a", "negative")
	l.judge(dataset, definition, "b", "positive")
	l.judge(dataset, definition, "c", "negative")
	l.act(dataset, definition, coding.LockedEvent, "c", "核对过")
	l.judge(dataset, definition, "d", "slow")
	l.act(dataset, definition, coding.LockedEvent, "d", "引用他人")
	l.judge(dataset, definition, "e", "negative")
	l.act(dataset, definition, coding.ReturnedEvent, "e", "再看")
	_, err := l.Coding.Judge(jia, me, coding.JudgeRequest{RequestID: l.next(), Dataset: dataset, Definition: definition,
		Actions: []coding.Action{{Type: coding.JudgedEvent, Item: l.items(dataset, "f")[0], UndeterminedReason: "看不出"}}})
	must(t, err)
	l.judge(dataset, definition, "h", "negative")
	ruleset := l.set(definition, l.gives(definition, words("慢"), "negative"))
	got := l.ends(asks(ruleset, dataset), "a:exception b:conflict c:exception d:conflict e:conflict f:conflict g:applied h:no_match")
	with := map[string]string{}
	for name, p := range got {
		with[name] = p.With
	}
	equal(t, with, map[string]string{"a": "judged", "b": "judged", "c": "locked", "d": "locked", "e": "returned", "f": "judged", "g": "", "h": ""})

	p := l.preview(asks(ruleset, dataset))
	equal(t, []int{len(p.Hits), len(p.Conflicts), len(p.Agreed), len(p.Exceptions)}, []int{1, 4, 2, 0})
	for _, c := range p.Conflicts {
		if c.Old == nil || c.Item == l.items(dataset, "d")[0] && c.Old.LockedBy == nil {
			t.Fatalf("it does not say what stood there: %+v", c)
		}
		if c.Item == l.items(dataset, "d")[0] {
			equal(t, []any{c.Old.Reason, c.Old.LockedBy.Reason, c.Old.LockedBy.By, c.Old.Labels.IDs(), c.New.IDs()}, []any{"因为 d", "引用他人", me, []string{"slow"}, []string{"negative"}})
		}
	}
	was := map[string]coding.State{}
	for _, name := range strings.Fields("a b c d e f h") {
		was[name] = l.state(dataset, definition, name)
	}
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	for name, s := range was {
		equal(t, l.state(dataset, definition, name), s)
	}
	equal(t, l.state(dataset, definition, "g").Rule, &ruleset)

	// Whatever the researcher says later, the run keeps what stood there then: the
	// labels, the reason, who said it when, and the lock.
	said := map[string]time.Time{}
	for _, e := range l.events(dataset, coding.JudgedEvent) {
		said[l.short(dataset, e.Item)] = e.At
	}
	for name, d := range map[string]string{"a": Excepted, "b": Conflict, "c": Excepted, "d": Conflict} {
		old, reason := was[name], "因为 "+name
		if old.Locked != nil {
			l.act(dataset, definition, coding.UnlockedEvent, name, "可以改")
		}
		l.act(dataset, definition, coding.JudgedEvent, name, "新的理由", "crash")
		l.act(dataset, definition, coding.LockedEvent, name, "新的锁定")
		list, err := l.Queue(jia, me, ruleset, dataset, d)
		must(t, err)
		item := l.items(dataset, name)[0]
		queued := list[slices.IndexFunc(list, func(q Queued) bool { return q.Item == item })]
		x, err := l.Explain(jia, me, dataset, item)
		must(t, err)
		equal(t, x.Runs[0].Place, queued.Place)
		equal(t, x.Runs[0].Now, queued.Now)
		equal(t, queued.Before, Old{old.Seq, coding.Labelled, old.Labels, nil, reason, "", nil, me, said[name], old.Locked})
		equal(t, []any{queued.Now.Reason, queued.Now.Labels.IDs(), queued.Now.LockedBy.Reason, queued.Now.By}, []any{"新的理由", []string{"crash"}, "新的锁定", me})
	}
	for name, status := range map[string]string{"e": coding.Returned, "f": coding.Undetermined} {
		x, err := l.Explain(jia, me, dataset, l.items(dataset, name)[0])
		must(t, err)
		old := x.Runs[0].Place.Before
		equal(t, []any{old.Status, old.Seq, len(old.Labels)}, []any{status, was[name].Seq, 0})
	}
	x, err := l.Explain(jia, me, dataset, l.items(dataset, "g")[0])
	must(t, err)
	if x.Runs[0].Place.Before != nil {
		t.Fatal("there was nothing before", x.Runs[0].Place.Before)
	}
}

// What the researcher said was there first. An item that a rule contradicts leaves
// at that step, so no later one can take it for something else.
func TestResearcherFirst(t *testing.T) {
	t.Parallel()
	for name, last := range map[string]Step{"drop": drops(Expr{Label: "negative"}), "dedupe": merges("text", "asc", "group")} {
		for _, with := range []string{withLocked, withJudged, withReturned} {
			t.Run(name+" "+with, func(t *testing.T) {
				t.Parallel()
				l := fresh(t)
				dataset, definition := l.data("id,text,group\na,慢,g\nb,又慢,g\n"), l.define(tone())
				was := map[string]coding.State{}
				for _, x := range []string{"a", "b"} {
					switch l.judge(dataset, definition, x, "positive"); with {
					case withLocked:
						l.act(dataset, definition, coding.LockedEvent, x, "核对过")
					case withReturned:
						l.act(dataset, definition, coding.ReturnedEvent, x, "再看")
					}
					was[x] = l.state(dataset, definition, x)
				}
				ruleset := l.set(definition, l.gives(definition, words("没有"), "crash"), l.gives(definition, words("慢"), "negative"), last)
				got := l.ends(asks(ruleset, dataset), "a:conflict b:conflict")
				equal(t, []any{got["a"].Left, got["a"].With, got["a"].Labels.IDs(), len(got["a"].Rules)}, []any{2, with, []string{"negative"}, 1})
				l.approves(asks(ruleset, dataset))
				equal(t, l.ran(ruleset, dataset).Denominators, Denominators{2, 2})
				for x, s := range was {
					equal(t, l.state(dataset, definition, x), s)
				}
			})
		}
	}

	// As long as later steps can still say the rest, nothing is against it.
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢还闪退\nb,慢\n"), l.define(tone())
	l.judge(dataset, definition, "a", "slow", "crash")
	l.judge(dataset, definition, "b", "slow", "crash")
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"), l.gives(definition, words("闪退"), "crash"))
	got := l.ends(asks(ruleset, dataset), "a:exception b:conflict")
	equal(t, []any{got["a"].Left, got["a"].OtherEvidence, got["b"].Left, got["b"].With}, []any{3, true, 3, withJudged})
}

func TestRulesTogether(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	m := tone()
	m.Constraints = append(m.Constraints, coding.Constraint{Kind: "implies", Labels: []string{"crash", "negative"}})
	dataset, definition := l.data("id,text\na,又慢又闪退\nb,闪退\nc,慢\nd,慢是好事\n"), l.define(m)
	crash, bad, good := l.gives(definition, words("闪退"), "crash"), l.gives(definition, words("慢"), "negative", "slow"), l.gives(definition, words("好事"), "positive")

	// A label that asks for another one can get it from a later rule.
	got := l.ends(asks(l.set(definition, crash, bad, good), dataset), "a:applied b:conflict c:applied d:conflict")
	equal(t, got["a"].Labels.IDs(), []string{"crash", "negative", "slow"})
	equal(t, []any{got["b"].Reasons, got["b"].With, got["d"].Reasons}, []any{[]string{"implies:crash,negative"}, "rule", []string{"exclusive:negative,positive"}})
	equal(t, got["d"].Rules, []refs.Ref{*bad.Rule, *good.Rule})

	// An item that is contested goes no further, and priority does not settle it.
	first := wording(definition, words("好事"), "positive")
	first.Priority = 9
	l.ends(asks(l.set(definition, bad, labelling(l.rule(first)), drops(words("好事"))), dataset), "a:applied b:no_match c:applied d:conflict")

	// Two rules can give one label. The places of both are kept.
	got = l.ends(asks(l.set(definition, bad, l.gives(definition, words("又慢"), "slow")), dataset), "a:applied b:no_match c:applied d:applied")
	for _, c := range got["a"].Labels {
		if c.Label == "slow" {
			equal(t, []any{c.Count, []string{c.Spans[0].Quote, c.Spans[1].Quote}}, []any{2, []string{"又慢", "慢"}})
		}
	}

	// A later rule can ask for what an earlier one gave.
	after := l.gives(definition, Expr{Label: "slow"}, "crash")
	got = l.ends(asks(l.set(definition, bad, after), dataset), "a:applied b:ambiguous c:applied d:applied")
	equal(t, []any{got["a"].Labels.IDs(), got["b"].Missing}, []any{[]string{"crash", "negative", "slow"}, []string{"label"}})
}

// Labels that also say who speaks and how need all of it, or no rule can give them.
func TestRoles(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	m := coding.Meaning{Labels: []coding.Label{{ID: "bad", Role: coding.Complaint, StanceRequired: coding.Negative}, {ID: "slow", Role: coding.Topic}}, Statement: "抱怨", Roles: true}
	dataset, definition := l.data("id,text\na,慢\nb,他说慢\n"), l.define(m)
	full := Assign{Label: "slow", Stance: coding.Negative, Speaker: coding.Author, Reporter: "作者", Target: "更新", Behaviour: "评价"}
	save := func(change func(*Assign)) error {
		a := full
		change(&a)
		w := wording(definition, words("慢"))
		w.Assign = []Assign{a}
		_, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: w})
		return err
	}
	for _, change := range []func(*Assign){
		func(a *Assign) { a.Reporter = "" }, func(a *Assign) { a.Target = "" }, func(a *Assign) { a.Behaviour = " " },
		func(a *Assign) { a.Stance = "" }, func(a *Assign) { a.Speaker = "somebody" },
	} {
		refusedFor(t, save(change), "roles:slow")
	}
	refusedFor(t, save(func(a *Assign) { a.Label = "bad"; a.Stance = coding.Positive }), "stance:bad")
	refusedFor(t, save(func(a *Assign) { a.Label = "bad"; a.Speaker = coding.Quoted }), "not_the_author:bad")
	must(t, save(func(*Assign) {}))
	plain := wording(l.define(tone()), words("慢"))
	plain.Assign = []Assign{full}
	_, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: plain})
	refusedFor(t, err, "roles:slow") // that definition does not ask who speaks

	// Two rules that say different things about one label contradict each other.
	rule := func(e Expr, stance string) Step {
		a := full
		a.Stance = stance
		w := wording(definition, e)
		w.Assign = []Assign{a}
		return labelling(l.rule(w))
	}
	got := l.ends(asks(l.set(definition, rule(words("慢"), coding.Negative), rule(words("他说"), coding.Neutral)), dataset), "a:applied b:conflict")
	equal(t, []any{got["a"].Labels[0].Roles.Target, got["b"].Reasons}, []any{"更新", []string{"roles:slow"}})
}

func TestScope(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,language,app,date\na,慢,zh-tw,1.0,2025-03-01\nb,慢,en,1.0,2025-03-01\nc,慢,,1.0,2025-03-01\nd,慢,zh,2.0,2025-03-01\ne,慢,zh,1.0,2025-04-01\nf,慢,zh,,2025-03-31\n")
	definition := l.define(tone())
	step := l.gives(definition, words("慢"), "slow")
	from, to := day("2025-03-01"), day("2025-04-01")
	source := l.item(dataset, "a").Source
	for _, c := range []struct {
		scope Scope
		want  string
	}{
		{Scope{}, "a:applied b:applied c:applied d:applied e:applied f:applied"},
		{Scope{Languages: []string{"zh"}}, "a:applied b:out_of_scope c:ambiguous d:applied e:applied f:applied"},
		{Scope{Languages: []string{"zh"}, AppVersions: []string{"1.0"}}, "a:applied b:out_of_scope c:ambiguous d:out_of_scope e:applied f:ambiguous"},
		{Scope{From: &from, To: &to}, "a:applied b:applied c:applied d:applied e:out_of_scope f:applied"},
		{Scope{Sources: []string{"elsewhere"}}, "a:out_of_scope b:out_of_scope c:out_of_scope d:out_of_scope e:out_of_scope f:out_of_scope"},
		{Scope{Sources: []string{source}}, "a:applied b:applied c:applied d:applied e:applied f:applied"},
	} {
		// It makes no difference whether the ruleset or the approval sets the limit.
		l.ends(asks(l.scoped(definition, c.scope, step), dataset), c.want)
		q := asks(l.set(definition, step), dataset)
		q.Scope = c.scope
		l.ends(q, c.want)
	}
	q := asks(l.scoped(definition, Scope{Languages: []string{"zh"}}, step), dataset)
	q.Scope = Scope{AppVersions: []string{"1.0"}}
	got := l.ends(q, "a:applied b:out_of_scope c:ambiguous d:out_of_scope e:applied f:ambiguous")
	equal(t, []any{got["c"].Missing, got["f"].Missing}, []any{[]string{"language"}, []string{"app_version"}})

	// Two approvals reach as far as both together.
	l.read(func(r *Reader) error {
		m, err := r.machine(q.Ruleset, dataset, setup{Scopes: []Scope{{AppVersions: []string{"2.0"}}, {From: &to}}})
		must(t, err)
		on := []string{}
		for _, p := range m.run(m.set.Steps).Items {
			if p.Destination == Applied {
				on = append(on, p.Item)
			}
		}
		equal(t, l.short(dataset, on...), "d e")
		return nil
	})

	// A definition has limits of its own, and nobody judges a translation.
	narrow := tone()
	narrow.Valid.AppVersions = []string{"1.0"}
	definition = l.define(narrow)
	got = l.ends(asks(l.set(definition, l.gives(definition, words("慢"), "slow")), dataset), "a:applied b:applied c:applied d:out_of_scope e:applied f:applied")
	equal(t, got["d"].Reasons, []string{"out_of_validity:app_version"})
	other := l.data("id,text,translation_of\na,慢,\nb,slow,a\n")
	definition = l.define(tone())
	got = l.ends(asks(l.set(definition, l.gives(definition, Expr{Length: &Length{"gt", 0}}, "slow")), other), "a:applied b:out_of_scope")
	equal(t, got["b"].Reasons, []string{"translation"})
}

// Items that the researcher called one are merged, and those that do not count for
// now are left out. A search for templates is about one dataset.
func TestSameByIdentityAndTemplate(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,account\na,更新后一直闪退。,p\nb,更新后一直闪退。,q\nc,更新后一直闪退。,r\nd,闪退了。,s\ne,没有问题。,t\n")
	other := l.data("id,text,account\na,闪退,p\n")
	definition := l.define(tone())
	crash := l.gives(definition, words("闪退"), "crash")
	quote := func(name string) (q rawdata.Quote) {
		x := l.item(dataset, name)
		must(t, l.Coding.Raw.Read(jia, func(r *rawdata.Reader) error {
			c, err := r.Capture(x.Capture)
			if err != nil {
				return err
			}
			q.Record, _, err = r.Text(c)
			q.Span, q.Quote = library.Span{0, len([]rune(x.Text))}, x.Text
			return err
		}))
		return q
	}
	yes, no := coding.Answer{Value: "yes", Basis: "原文相同"}, coding.Answer{Value: "no", Basis: "无关"}
	q := coding.IdentityJudgmentRequest{Head: l.head("", 0)}
	q.Items, q.DecisionReason = []rawdata.Quote{quote("a"), quote("b")}, "同一条"
	q.Answers = coding.Answers{DuplicateCapture: yes, SameAccount: no, SameEvent: no, SamePhenomenon: no, OriginalSpeaker: no, TextSource: no}
	j, err := l.Coding.JudgeIdentity(jia, me, q)
	must(t, err)
	pair := l.items(dataset, "a", "b")
	slices.Sort(pair)
	id, err := l.Coding.SaveIdentity(jia, me, coding.IdentityRequest{Head: l.head("", 0), Dataset: dataset, Groups: []coding.IdentityGroup{
		{Members: pair, Decision: coding.Merge, Representative: &pair[0], Judgments: []refs.Ref{j.Ref}}}})
	must(t, err)
	same := Step{ID: "same", Op: Dedupe, Same: &Same{Identity: &id.Ref}, Representative: &Representative{"account", "desc"}}
	ruleset := l.set(definition, same, crash)
	got := l.ends(asks(ruleset, dataset), "a:merged b:applied c:applied d:applied e:no_match")
	equal(t, got["a"].Representative, l.items(dataset, "b")[0])
	_, err = l.Preview(jia, me, asks(ruleset, other))
	refusedFor(t, err, "identity_of_other_dataset")

	search := l.templates(dataset)
	template := ""
	must(t, l.Coding.Raw.Read(jia, func(r *rawdata.Reader) error {
		return r.Repeated(search, func(x rawdata.Repeated) error { template = x.ID; return nil })
	}))
	ruleset = l.set(definition, Step{ID: "same", Op: Dedupe, Same: &Same{Template: true}, Representative: &Representative{"account", "asc"}}, crash)
	_, err = l.Preview(jia, me, asks(ruleset, dataset))
	refusedFor(t, err, "templates_missing")
	ask := asks(ruleset, dataset)
	ask.Templates = &search
	l.ends(ask, "a:applied b:merged c:merged d:applied e:no_match")

	// Whoever agreed to a preview with one search did not agree to another one. Data
	// that was not in it runs with its own.
	four, three := l.searched(dataset, 4), l.searched(dataset, 3)
	run := func(on refs.Ref, search *refs.Ref) (Batch, error) {
		return l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: on, Templates: search})
	}
	ask.Templates = &four
	equal(t, l.preview(ask).Denominators, Denominators{5, 5})
	l.approves(ask)
	was := tree(t, l.dir)
	for _, x := range []*refs.Ref{&three, &search} {
		_, err = run(dataset, x)
		refusedFor(t, err, "templates_not_previewed")
	}
	equal(t, tree(t, l.dir), was)
	elsewhere := l.templates(other)
	_, err = run(other, &elsewhere)
	must(t, err)
	ask.Templates = &three
	equal(t, l.preview(ask).Denominators, Denominators{5, 3})
	l.approves(ask)
	_, err = run(dataset, &four)
	refusedFor(t, err, "templates_not_previewed") // it was, and something else after it
	b, err := run(dataset, &three)
	must(t, err)
	equal(t, b.Denominators, Denominators{5, 3})
	ask.Templates = &search

	ask.Dataset = other
	_, err = l.Preview(jia, me, ask)
	names(t, err, "templates")

	copied := l.set(definition, l.gives(definition, Expr{Template: template}, "crash"))
	got = l.ends(asks(copied, dataset), "a:ambiguous b:ambiguous c:ambiguous d:ambiguous e:ambiguous")
	equal(t, got["a"].Missing, []string{"template"})
	ask = asks(copied, dataset)
	ask.Templates = &search
	l.ends(ask, "a:applied b:applied c:applied d:no_match e:no_match")
}

// Two orders can come to the same labels and rest them on different words.
func TestSwapLabels(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢死了还卡\n"), l.define(tone())
	late := Expr{Any: []Expr{{All: []Expr{{Label: "slow"}, words("死")}}, words("卡")}}
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"), l.gives(definition, late, "slow"))
	x, err := l.Swap(jia, me, SwapRequest{asks(ruleset, dataset), 1, 2})
	must(t, err)
	equal(t, []any{x.Same, x.First, len(x.Changed)}, []any{false, 0, 1})
	equal(t, []any{x.Changed[0].Original.Labels[0].Count, x.Changed[0].Swapped.Labels[0].Count, l.noted(dataset)}, []any{3, 2, "a"})
}

// The first judgment about an item can have a code of its set for a reason. That
// is what stands against a rule as much as words are.
func TestReasonCodeStands(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,好\n"), l.define(tone())
	item := l.items(dataset, "a")[0]
	o, err := l.Coding.SaveSet(jia, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Dev, Dataset: dataset, Selection: coding.Selection{Purposive: l.items(dataset, "a", "b")}})
	must(t, err)
	set := l.opened(o.Ref)
	last := 0
	l.read(func(r *Reader) error { g, err := r.Log(dataset); last = g.Last; return err })
	must(t, l.Coding.AddReasonCode(jia, me, coding.CodeRequest{RequestID: l.next(), Set: set, LastSeq: last, Code: coding.Code{Code: "speed", Text: "速度"}}))
	_, err = l.Coding.Judge(jia, me, coding.JudgeRequest{RequestID: l.next(), Dataset: dataset, Set: &set, Definition: definition,
		Actions: []coding.Action{{Type: coding.JudgedEvent, Item: item, Labels: l.says(dataset, "a", "slow"), ReasonCode: "speed"},
			{Type: coding.JudgedEvent, Item: l.items(dataset, "b")[0], Labels: l.says(dataset, "b", "crash"), Reason: "新的理由"}}})
	must(t, err)
	l.act(dataset, definition, coding.LockedEvent, "a", "核对过")

	coded := func(old *Old) {
		t.Helper()
		equal(t, []any{old.ReasonCode, old.CodeSet, old.Reason, old.LockedBy.Reason}, []any{"speed", set, "", "核对过"})
	}
	ruleset := l.set(definition, l.gives(definition, words("慢"), "negative"))
	p := l.preview(asks(ruleset, dataset))
	coded(p.Conflicts[0].Old)
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	l.act(dataset, definition, coding.UnlockedEvent, "a", "可以改")
	l.act(dataset, definition, coding.JudgedEvent, "a", "新的理由", "crash")
	list, err := l.Queue(jia, me, ruleset, dataset, Conflict)
	must(t, err)
	x, err := l.Explain(jia, me, dataset, item)
	must(t, err)
	plain, err := l.Explain(jia, me, dataset, l.items(dataset, "b")[0])
	must(t, err)
	coded(list[0].Before)
	coded(x.Runs[0].Place.Before)
	for _, now := range []*Old{list[0].Now, x.Runs[0].Now, plain.Runs[0].Now} {
		equal(t, []any{now.Reason, now.ReasonCode, now.CodeSet}, []any{"新的理由", "", nil})
	}
}
