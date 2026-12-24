package ruleset

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// sandbox stands in for the jobs. Its script is a Go function, and it keeps what a
// job got and what it left.
type sandbox struct {
	run  func(line inputLine) coding.Labels
	jobs map[string]Receipt
	sent []ScriptJob
}

func (s *sandbox) Dispatch(q ScriptJob) (string, error) {
	for _, old := range s.sent {
		if old.RequestID == q.RequestID {
			return "job-" + q.RequestID, nil
		}
	}
	s.sent = append(s.sent, q)
	out := ""
	for _, line := range strings.Split(strings.TrimSpace(string(q.Input)), "\n") {
		var x inputLine
		if err := fs.Decode([]byte(line), &x); err != nil {
			return "", err
		}
		b, err := json.Marshal(map[string]any{"item": x.Item, "labels": s.run(x)})
		if err != nil {
			return "", err
		}
		out += string(b) + "\n"
	}
	s.jobs["job-"+q.RequestID] = Receipt{"job-" + q.RequestID, q.Grant, q.InputSHA256, fs.Hash([]byte(out)), 0, []byte(out)}
	return "job-" + q.RequestID, nil
}

func (s *sandbox) Receipt(job string) (Receipt, error) {
	x, ok := s.jobs[job]
	if !ok {
		return x, refs.ErrNotFound
	}
	return x, nil
}

// boxed gives a lab a sandbox with a script that labels by the text.
func (l *lab) boxed(run func(inputLine) coding.Labels) *sandbox {
	s := &sandbox{run, map[string]Receipt{}, nil}
	l.Scripts = s
	return s
}

// scripted is a step with a rule that leaves the decision to a script.
func (l *lab) scripted(definition refs.Ref, run func(inputLine) coding.Labels, assign ...Assign) (*sandbox, Step) {
	l.t.Helper()
	box := l.boxed(run)
	sha, err := l.KeepScript(l.study, me, []byte("one"))
	must(l.t, err)
	w := wording(definition, words("慢"))
	w.Assign = assign
	o, err := l.SaveRule(l.study, me, RuleRequest{Head: l.head("", 0), Wording: w, Authority: &Authority{sha}})
	must(l.t, err)
	return box, labelling(o.Ref)
}

func claims(x inputLine, labels ...string) coding.Labels {
	out := coding.Labels{}
	for _, label := range labels {
		out = append(out, coding.LabelClaim{Label: label, Count: 1, Spans: []coding.Evidence{{Span: [2]int{0, len([]rune(*x.Text))}, Quote: *x.Text}}})
	}
	return out
}

func (l *lab) tries(ruleset, dataset refs.Ref) []string {
	l.t.Helper()
	jobs, err := l.Try(l.study, me, TrialRequest{l.next(), ruleset, dataset})
	must(l.t, err)
	return jobs
}

// A script that somebody wrote by hand decides. Editing the condition in the
// interface makes a new version and does not replace the script, and what the two
// come to is shown side by side.
func TestP11_R07_14_Script(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x, want := fixture[example](t, "rules.json"), fixture[expected](t, "expected.json").Rules.Script
	table := "id,text,score\n"
	for _, r := range x.Rows {
		if r.Item == "ok" || r.Item == "none" {
			table += fmt.Sprintf("%s,%s,%d\n", r.Item, r.Text, *r.Score)
		}
	}
	dataset, definition := l.data(table), l.define(tone())
	box := l.boxed(func(x inputLine) coding.Labels { // all with a score of one or more
		if *x.Values["score"] >= "1" {
			return claims(x, "negative")
		}
		return coding.Labels{}
	})
	w := wording(definition, words(x.Labels[0]), "negative")
	o, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("by-hand", 0), Wording: w})
	must(t, err)
	source := []byte("print the items with a score of one or more\n")
	sha, err := l.KeepScript(jia, me, source)
	must(t, err)
	both := w
	both.Expr = words("别的")
	_, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("by-hand", 1), Wording: both, Authority: &Authority{sha}})
	refusedFor(t, err, "authority_with_condition")
	_, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("by-hand", 1), Wording: w, Authority: &Authority{strings.Repeat("0", 64)}})
	refusedFor(t, err, "script_unknown")
	o, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("by-hand", 1), Wording: w, Authority: &Authority{sha}})
	must(t, err)

	// Somebody drags a word into the condition.
	w.Expr = words(x.Labels[0], "没有的词")
	o, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("by-hand", o.Ref.Version), Wording: w})
	must(t, err)
	rule, err := refs.Read[Rule](o)
	must(t, err)
	equal(t, rule.Authority, Authority{sha})

	ruleset := l.set(definition, labelling(o.Ref))
	q := asks(ruleset, dataset)
	_, err = l.Preview(jia, me, q)
	refusedFor(t, err, "script_receipt_missing:by-hand")
	q.Jobs = l.tries(ruleset, dataset)
	equal(t, []any{box.sent[0].Grant, string(box.sent[0].Script)}, []any{Grant{jia, nil, dataset, ruleset, sha}, string(source)})
	p := l.preview(q)
	hits, changed := []string{}, []string{}
	for _, h := range p.Hits {
		hits = append(hits, h.Item)
	}
	for _, d := range p.Differences {
		changed = append(changed, d.Item)
	}
	equal(t, []string{l.short(dataset, hits...), l.short(dataset, changed...)}, []string{strings.Join(want.Authoritative, " "), strings.Join(want.Changed, " ")})
	equal(t, []any{p.Differences[0].Condition.Destination, p.Differences[0].Script.Labels.IDs(), p.Authority, p.Scripts[0].OutputSHA256 != ""},
		[]any{NoMatch, []string{"negative"}, []Authority{{sha}}, true})

	l.approves(q)
	_, err = l.runs(ruleset, dataset)
	refusedFor(t, err, "script_receipt_missing:by-hand")
	_, err = l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Jobs: q.Jobs})
	must(t, err)
	equal(t, l.state(dataset, definition, "none").Rule, ruleset)
	l.read(func(r *Reader) error { // the run names the version that ran
		_, b, err := r.batch(ruleset, dataset)
		equal(t, []any{b.Scripts[0].ScriptSHA256, b.Scripts[0].Job}, []any{sha, q.Jobs[0]})
		return err
	})

	// Back to the condition is a decision of its own.
	o, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("by-hand", 3), Wording: w, Authority: &Authority{}})
	must(t, err)
	rule, err = refs.Read[Rule](o)
	must(t, err)
	equal(t, rule.Authority, Authority{})
}

// The output of a script counts only with a receipt for just this script, ruleset
// and dataset, and only if it says something valid about every item.
func TestReceipts(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,快\nc,别的\n"), l.define(tone())
	box := l.boxed(func(x inputLine) coding.Labels {
		switch *x.Text {
		case "慢":
			return claims(x, "negative", "slow")
		case "快":
			return nil // it cannot tell
		}
		return coding.Labels{}
	})
	sha, err := l.KeepScript(jia, me, []byte("one"))
	must(t, err)
	save := func(authority *Authority) refs.Ref {
		o, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: wording(definition, words("慢"), "slow"), Authority: authority})
		must(t, err)
		return o.Ref
	}
	ruleset := l.set(definition, labelling(save(&Authority{sha})))
	jobs := l.tries(ruleset, dataset)
	q := asks(ruleset, dataset)
	q.Jobs = jobs
	p := l.preview(q)
	equal(t, p.Destinations, map[string]int{Applied: 1, Ambiguous: 1, NoMatch: 1, Conflict: 0, Excepted: 0, Filtered: 0, Merged: 0, OutOfScope: 0})
	equal(t, []any{p.Hits[0].New.IDs(), p.Out[0].Reasons}, []any{[]string{"negative", "slow"}, []string{"script_undetermined"}})

	good := box.jobs[jobs[0]]
	try := func(change func(*Receipt)) error {
		x := good
		change(&x)
		box.jobs[jobs[0]] = x
		defer func() { box.jobs[jobs[0]] = good }()
		_, err := l.Preview(jia, me, q)
		return err
	}
	output := func(f func(string) string) func(*Receipt) {
		return func(x *Receipt) { x.Output = []byte(f(string(x.Output))); x.OutputSHA256 = fs.Hash(x.Output) }
	}
	other := l.data("id,text\na,慢\n")
	for name, change := range map[string]func(*Receipt){
		"study":        func(x *Receipt) { x.Study = yi },
		"run":          func(x *Receipt) { x.Run = &dataset },
		"dataset":      func(x *Receipt) { x.Dataset = other },
		"ruleset":      func(x *Receipt) { x.Ruleset.Version++ },
		"script":       func(x *Receipt) { x.ScriptSHA256 = strings.Repeat("0", 64) },
		"input":        func(x *Receipt) { x.InputSHA256 = strings.Repeat("0", 64) },
		"output":       func(x *Receipt) { x.Output = append([]byte("\n"), x.Output...) },
		"output named": func(x *Receipt) { x.OutputSHA256 = strings.Repeat("0", 64) },
	} {
		t.Log(name)
		refusedFor(t, try(change), "script_receipt_mismatch")
	}
	refusedFor(t, try(func(x *Receipt) { x.Exit = 1 }), "script_failed")
	is(t, try(func(x *Receipt) { x.Job = "job-other" }), refs.ErrDamaged)
	first := strings.SplitAfter(string(good.Output), "\n")[0]
	for name, f := range map[string]func(string) string{
		"left out": func(s string) string { return strings.TrimPrefix(s, first) },
		"twice":    func(s string) string { return s + first },
		"unknown":  func(s string) string { return strings.TrimPrefix(s, first) + `{"item":"nowhere","labels":[]}` + "\n" },
		"half":     func(s string) string { return s[:len(s)-4] },
		"no labels": func(s string) string {
			return strings.TrimPrefix(s, first) + `{"item":"` + l.items(dataset, "a")[0] + `"}` + "\n"
		},
		"more": func(s string) string { return strings.Replace(s, `{"item"`, `{"note":1,"item"`, 1) },
	} {
		t.Log(name)
		refusedFor(t, try(output(f)), "script_output")
	}
	// Its labels are checked like those of anybody, for each item by itself.
	output(func(s string) string { return strings.Replace(s, `"slow"`, `"fast"`, 1) })(&good)
	box.jobs[jobs[0]] = good
	p = l.preview(q)
	equal(t, []int{len(p.Hits), p.Destinations[Ambiguous]}, []int{0, 2})
	equal(t, p.Out[slices.IndexFunc(p.Out, func(x Place) bool { return x.Item == l.items(dataset, "a")[0] })].Reasons, []string{"unknown_label:fast"})

	_, err = l.Try(jia, me, TrialRequest{l.next(), l.set(definition, labelling(save(nil))), dataset})
	refusedFor(t, err, "no_script")
	for _, x := range []refs.Ref{ruleset, l.set(definition, labelling(save(nil)))} {
		_, err = l.Try(jia, bot, TrialRequest{l.next(), x, dataset}) // which does not say whether there is a script
		is(t, err, refs.ErrIdentity)
	}
	_, err = l.KeepScript(jia, bot, []byte("two"))
	is(t, err, refs.ErrIdentity)
	_, err = l.KeepScript(jia, me, []byte(" \n"))
	names(t, err, "script")
	l.Scripts = nil
	_, err = l.Preview(jia, me, q)
	refusedFor(t, err, "scripts_unavailable")
	_, err = l.Try(jia, me, TrialRequest{l.next(), ruleset, dataset})
	refusedFor(t, err, "scripts_unavailable")
}

// Whoever agreed to a preview agreed to what the script said there. The same words
// from another job are as good, other words are not, and data that was in no preview
// runs with what the script says about it.
func TestReceiptsApproved(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, other, definition := l.data("id,text\na,慢\nb,快\n"), l.data("id,text\nc,慢\n"), l.define(tone())
	says := "慢"
	_, step := l.scripted(definition, func(x inputLine) coding.Labels {
		if *x.Text == says {
			return claims(x, "slow")
		}
		return coding.Labels{}
	}, Assign{Label: "slow"})
	ruleset := l.set(definition, step)
	q := asks(ruleset, dataset)
	q.Jobs = l.tries(ruleset, dataset)
	again := l.tries(ruleset, dataset)
	says = "快"
	changed, elsewhere := l.tries(ruleset, dataset), l.tries(ruleset, other)
	l.approves(q)
	run := func(on refs.Ref, jobs []string) (Batch, error) {
		return l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: on, Jobs: jobs})
	}
	was := tree(t, l.dir)
	_, err := run(dataset, changed)
	refusedFor(t, err, "script_output_not_previewed")
	equal(t, tree(t, l.dir), was)
	b, err := run(other, elsewhere)
	must(t, err)
	equal(t, b.Denominators, Denominators{1, 1})

	// The last preview that they agreed to counts.
	q.Jobs = changed
	l.approves(q)
	_, err = run(dataset, again)
	refusedFor(t, err, "script_output_not_previewed")
	q.Jobs = again
	l.approves(q)
	_, err = run(dataset, l.tries(ruleset, dataset))
	refusedFor(t, err, "script_output_not_previewed")
	says = "慢"
	_, err = run(dataset, l.tries(ruleset, dataset))
	must(t, err)
	equal(t, []any{l.state(dataset, definition, "a").Rule, l.state(dataset, definition, "b").Rule}, []any{ruleset, nil})
}

// What a script says about an item is checked before anything rests on it. Neither a
// filter nor another rule with the same label can hide that it was wrong.
func TestScriptClaims(t *testing.T) {
	t.Parallel()
	one := func(change func(*coding.LabelClaim)) func(inputLine) coding.Labels {
		return func(x inputLine) coding.Labels {
			out := claims(x, "slow")
			change(&out[0])
			return out
		}
	}
	says := func(labels ...string) func(inputLine) coding.Labels {
		return func(x inputLine) coding.Labels { return claims(x, labels...) }
	}
	nothing := func(*coding.Meaning) {}
	for name, c := range map[string]struct {
		run  func(inputLine) coding.Labels
		mean func(*coding.Meaning) // changes the definition of the rule
		why  string
	}{
		"twice":                       {says("slow", "slow"), nothing, "label_twice:slow"},
		"no count":                    {one(func(c *coding.LabelClaim) { c.Count = 0 }), nothing, "count:slow"},
		"no evidence":                 {one(func(c *coding.LabelClaim) { c.Spans = nil }), nothing, "evidence_missing:slow"},
		"another quote":               {one(func(c *coding.LabelClaim) { c.Spans[0].Quote = "快" }), nothing, "quote_mismatch:slow"},
		"an extra label":              {says("slow", "fast"), nothing, "unknown_label:fast"},
		"two that exclude each other": {says("slow", "negative", "positive"), nothing, "exclusive:negative,positive"},
		"without what it implies": {says("slow"), func(m *coding.Meaning) {
			m.Constraints = append(m.Constraints, coding.Constraint{Kind: "implies", Labels: []string{"slow", "crash"}})
		}, "implies:slow,crash"},
	} {
		for _, after := range []string{"nothing", "filter", "rule"} {
			t.Run(name+", then "+after, func(t *testing.T) {
				t.Parallel()
				l := fresh(t)
				m := tone()
				c.mean(&m)
				dataset, definition := l.data("id,text\na,慢\n"), l.define(m)
				_, step := l.scripted(definition, c.run, Assign{Label: "slow"})
				steps := []Step{step}
				switch after {
				case "filter":
					steps = append(steps, drops(Expr{Label: "slow"}))
				case "rule":
					steps = append(steps, l.gives(definition, words("慢"), "slow"))
				}
				ruleset := l.set(definition, steps...)
				q := asks(ruleset, dataset)
				q.Jobs = l.tries(ruleset, dataset)
				p := l.preview(q)
				equal(t, []any{len(p.Hits), len(p.Out), p.Denominators}, []any{0, 1, Denominators{1, 1}})
				equal(t, []any{p.Out[0].Destination, p.Out[0].Left, p.Out[0].Reasons}, []any{Ambiguous, 1, []string{c.why}})
				l.approves(q)
				b, err := l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Jobs: q.Jobs})
				must(t, err)
				equal(t, []any{b.Counts[Ambiguous], b.Denominators, l.state(dataset, definition, "a").Seq}, []any{1, Denominators{1, 1}, 0})
			})
		}
	}
	// The labels of a condition are nothing else: no one can quote a text that is
	// not there.
	l := fresh(t)
	dataset, definition := l.data("id,text,score\na,NA,1\n"), l.define(tone())
	got := l.ends(asks(l.set(definition, l.gives(definition, field("score", "1"), "slow"), drops(Expr{Label: "slow"})), dataset), "a:ambiguous")
	equal(t, []any{got["a"].Left, got["a"].Reasons, len(got["a"].Findings), got["a"].Findings[0].Labels == nil}, []any{1, []string{"text_missing"}, 1, true})
}

// The script decides, so everything that it says otherwise is shown beside what the
// condition says: how often, where, and who speaks about what.
func TestDifferences(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	m := coding.Meaning{Labels: []coding.Label{{ID: "slow", Role: coding.Topic}}, Statement: "抱怨", Roles: true}
	definition := l.define(m)
	full := Assign{Label: "slow", Stance: coding.Negative, Speaker: coding.Author, Reporter: "作者", Target: "更新", Behaviour: "评价"}
	span := func(from, to int, quote string) coding.Evidence {
		return coding.Evidence{Span: library.Span{from, to}, Quote: quote}
	}
	for name, change := range map[string]func(*coding.LabelClaim){
		"nothing":   func(*coding.LabelClaim) {},
		"order":     func(c *coding.LabelClaim) { slices.Reverse(c.Spans) },
		"count":     func(c *coding.LabelClaim) { c.Count = 3 },
		"spans":     func(c *coding.LabelClaim) { c.Spans = []coding.Evidence{span(0, 2, "慢慢")} },
		"speaker":   func(c *coding.LabelClaim) { c.Roles.Speaker = coding.Quoted },
		"stance":    func(c *coding.LabelClaim) { c.Roles.Stance = coding.Positive },
		"reporter":  func(c *coding.LabelClaim) { c.Roles.Reporter = "朋友" },
		"target":    func(c *coding.LabelClaim) { c.Roles.Target = "客服" },
		"behaviour": func(c *coding.LabelClaim) { c.Roles.Behaviour = "投诉" },
	} {
		same := name == "nothing" || name == "order"
		dataset := l.data("id,text\na,慢慢\n")
		said := coding.LabelClaim{Label: "slow", Count: 2, Spans: []coding.Evidence{span(0, 1, "慢"), span(1, 2, "慢")}, Roles: full.roles()}
		change(&said)
		_, step := l.scripted(definition, func(inputLine) coding.Labels { return coding.Labels{said} }, full)
		ruleset := l.set(definition, step)
		q := asks(ruleset, dataset)
		q.Jobs = l.tries(ruleset, dataset)
		p := l.preview(q)
		if len(p.Hits) != 1 || len(p.Differences) != map[bool]int{true: 0, false: 1}[same] {
			t.Fatal(name, len(p.Hits), p.Differences)
		}
		if !same {
			d := p.Differences[0]
			equal(t, []any{d.Condition.Labels[0].Count, d.Condition.Labels[0].Roles, d.Script.Labels}, []any{2, full.roles(), coding.Labels{said}})
		}

		// The word of the researcher is the same as that of the rule if it means the
		// same. Where they read it is shown, and is no reason to disagree.
		_, err := l.Coding.Judge(jia, me, coding.JudgeRequest{RequestID: l.next(), Dataset: dataset, Definition: definition,
			Actions: []coding.Action{{Type: coding.JudgedEvent, Item: l.items(dataset, "a")[0], Prev: l.state(dataset, definition, "a").Seq, Labels: coding.Labels{said}, Reason: "看过"}}})
		must(t, err)
		w := wording(definition, words("慢"))
		w.Assign = []Assign{full}
		p = l.preview(asks(l.set(definition, labelling(l.rule(w))), dataset))
		if same || name == "spans" {
			equal(t, []any{name, len(p.Agreed), len(p.Conflicts), p.Agreed[0].OtherEvidence}, []any{name, 1, 0, name == "spans"})
		} else {
			equal(t, []any{name, len(p.Agreed), len(p.Conflicts)}, []any{name, 0, 1})
		}
	}
}

// In another study the labels of a script go through the mapping, and one that it
// leaves out is not taken for what has the same name there.
func TestScriptElsewhere(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	x.a.boxed(func(line inputLine) coding.Labels {
		if *line.Text == "又慢" {
			return claims(line, "slow", "crash")
		}
		return claims(line, "slow")
	})
	sha, err := x.a.KeepScript(jia, me, []byte("one"))
	must(t, err)
	o, err := x.a.SaveRule(jia, me, RuleRequest{Head: x.a.head("", 0), Wording: wording(x.toneA, words("慢"), "slow"), Authority: &Authority{sha}})
	must(t, err)
	ruleset := x.a.set(x.toneA, labelling(o.Ref))
	q := asks(ruleset, x.dataA)
	q.Jobs = x.a.tries(ruleset, x.dataA)
	x.a.approves(q)
	q = asks(ruleset, x.dataB)
	q.Jobs = x.b.tries(ruleset, x.dataB)
	q.Mapping = &Mapping{x.toneA, x.toneB, renamed("slow", "negative"), "这里慢就是不满"}
	p := x.b.preview(q)
	equal(t, []any{x.b.short(x.dataB, p.Hits[0].Item), p.Hits[0].New.IDs()}, []any{"d", []string{"negative"}})
	equal(t, []any{x.b.short(x.dataB, p.Out[0].Item), p.Out[0].Destination, p.Out[0].Reasons}, []any{"e", Ambiguous, []string{"mapping_missing:crash"}})
	x.b.approves(q)
	b, err := x.b.Run(yi, me, RunRequest{RequestID: x.b.next(), Ruleset: ruleset, Dataset: x.dataB, Jobs: q.Jobs})
	must(t, err)
	equal(t, []int{b.Counts[Applied], b.Counts[Ambiguous]}, []int{1, 1})
}

// What a script may not say under the definition of its rule is wrong in every study,
// also where the labels have names that go together.
func TestScriptUnderItsDefinition(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		says []string
		mean func(*coding.Meaning)
		why  string
	}{
		"two that exclude each other": {[]string{"negative", "positive"}, func(*coding.Meaning) {}, "exclusive:negative,positive"},
		"without what it implies": {[]string{"negative"}, func(m *coding.Meaning) {
			m.Constraints = []coding.Constraint{{Kind: "implies", Labels: []string{"negative", "positive"}}}
		}, "implies:negative,positive"},
		"of another language":                    {[]string{"negative"}, func(m *coding.Meaning) { m.Valid = coding.Valid{Languages: []string{"zh"}} }, "language"},
		"of another language, without any label": {nil, func(m *coding.Meaning) { m.Valid = coding.Valid{Languages: []string{"zh"}} }, "language"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := fresh(t)
			b := a.at(yi)
			m := tone()
			c.mean(&m)
			from, to := a.define(m), b.define(tone())
			dataA, dataB := a.data("id,text,language\na,慢,zh\n"), b.data("id,text,language\nd,慢,en\n")
			_, step := a.scripted(from, func(x inputLine) coding.Labels { return claims(x, c.says...) }, Assign{Label: "slow"})
			ruleset := a.set(from, step, drops(words("慢"))) // which no item gets to that the script fails for
			q := asks(ruleset, dataA)
			q.Jobs = a.tries(ruleset, dataA)
			a.approves(q)
			q = asks(ruleset, dataB)
			q.Jobs = b.tries(ruleset, dataB)
			q.Mapping = &Mapping{from, to, renamed("negative", "slow", "positive", "crash", "slow", "slow"), "x"}
			p := b.preview(q)
			equal(t, []any{len(p.Hits), len(p.Out), p.Denominators}, []any{0, 1, Denominators{1, 1}})
			if x := p.Out[0]; x.Destination != Ambiguous || !strings.Contains(strings.Join(x.Reasons, " "), c.why) {
				t.Fatalf("%+v", x)
			}
			b.approves(q)
			batch, err := b.Run(yi, me, RunRequest{RequestID: b.next(), Ruleset: ruleset, Dataset: dataB, Jobs: q.Jobs})
			must(t, err)
			equal(t, []any{batch.Counts[Ambiguous], batch.Counts[Filtered], batch.Denominators, b.state(dataB, to, "d").Seq}, []any{1, 0, Denominators{1, 1}, 0})
		})
	}
}

// Labels that no single rule can give together are still put together by several. Only
// the last of them has to bring what the first one implies.
func TestImpliedLater(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	m := tone()
	m.Constraints = append(m.Constraints, coding.Constraint{Kind: "implies", Labels: []string{"slow", "crash"}})
	dataset, definition := l.data("id,text\na,慢\n"), l.define(m)
	slow, crash := l.gives(definition, words("慢"), "slow"), l.gives(definition, words("慢"), "crash")
	got := l.ends(asks(l.set(definition, slow, crash), dataset), "a:applied")
	equal(t, got["a"].Labels.IDs(), []string{"crash", "slow"})
	got = l.ends(asks(l.set(definition, slow), dataset), "a:conflict")
	equal(t, []any{got["a"].With, got["a"].Reasons}, []any{"rule", []string{"implies:slow,crash"}})
}

// The same request starts one job, and the input is the same each time.
func TestTryAgain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text,score\na,慢,\nb,NA,2\n"), l.define(tone())
	box := l.boxed(func(x inputLine) coding.Labels { return coding.Labels{} })
	sha, err := l.KeepScript(jia, me, []byte("one"))
	must(t, err)
	o, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: wording(definition, words("慢"), "slow"), Authority: &Authority{sha}})
	must(t, err)
	q := TrialRequest{"once", l.set(definition, labelling(o.Ref)), dataset}
	first, err := l.Try(jia, me, q)
	must(t, err)
	second, err := l.Try(jia, me, q)
	must(t, err)
	equal(t, []any{first, len(box.sent)}, []any{second, 1})
	other := q
	other.Dataset = l.data("id,text,score\nz,慢,\n")
	_, err = l.Try(jia, me, other) // nor does it start one about something else
	is(t, err, refs.ErrConflict)
	equal(t, len(box.sent), 1)
	q.RequestID = "twice"
	_, err = l.Try(jia, me, q)
	must(t, err)
	equal(t, []any{len(box.sent), string(box.sent[0].Input)}, []any{2, string(box.sent[1].Input)})
	lines := map[string]inputLine{}
	for _, line := range strings.Split(strings.TrimSpace(string(box.sent[0].Input)), "\n") {
		var x inputLine
		must(t, json.Unmarshal([]byte(line), &x))
		lines[l.short(dataset, x.Item)] = x
	}
	equal(t, []any{lines["a"].Text, lines["a"].Values["score"], lines["b"].Text, lines["b"].Missing, lines["b"].Values["score"]}, []any{"慢", nil, nil, "not_collected", "2"})
}

// Two studies can use one script and send the same id. Each gets a job about its own
// data.
func TestTryInTwoStudies(t *testing.T) {
	t.Parallel()
	a := fresh(t)
	b := a.at(yi)
	from, to := a.define(tone()), b.define(tone())
	dataA, dataB := a.data("id,text\na,慢\n"), b.data("id,text\nd,很慢\ne,好\n")
	box, step := a.scripted(from, func(x inputLine) coding.Labels { return claims(x, "slow") }, Assign{Label: "slow"})
	ruleset := a.set(from, step)
	try := func(l *lab, dataset refs.Ref) []string {
		jobs, err := l.Try(l.study, me, TrialRequest{"once", ruleset, dataset})
		must(t, err)
		return jobs
	}
	q := asks(ruleset, dataA)
	q.Jobs = try(a, dataA)
	a.approves(q)
	other := asks(ruleset, dataB)
	other.Jobs = try(b, dataB)
	other.Mapping = &Mapping{from, to, renamed("negative", "negative", "positive", "positive", "slow", "slow", "crash", "crash"), "x"}
	equal(t, []int{len(box.sent), len(a.preview(q).Agreed) + len(a.preview(q).Hits), len(b.preview(other).Hits)}, []int{2, 1, 2})
	equal(t, [][]string{try(a, dataA), try(b, dataB)}, [][]string{q.Jobs, other.Jobs})
	equal(t, len(box.sent), 2)
}
