package ruleset

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// damage changes one stored file for as long as a check takes.
func (l *lab) damage(pattern string, change func(string) string, check func() error) error {
	l.t.Helper()
	files, err := filepath.Glob(filepath.Join(l.dir, pattern))
	must(l.t, err)
	if len(files) != 1 {
		l.t.Fatal(pattern, files)
	}
	info, err := os.Stat(files[0])
	must(l.t, err)
	b, err := os.ReadFile(files[0])
	must(l.t, err)
	must(l.t, os.Chmod(files[0], 0600))
	must(l.t, os.WriteFile(files[0], []byte(change(string(b))), 0600))
	defer func() {
		must(l.t, os.WriteFile(files[0], b, 0600))
		must(l.t, os.Chmod(files[0], info.Mode().Perm()))
	}()
	return check()
}

// repeating adds the first line of a log once more as its last one, with some words changed.
func repeating(from, to string) func(string) string {
	return func(s string) string {
		lines := strings.SplitAfter(s, "\n")
		n := len(lines) // of the new line, since there is nothing after the last end
		line := strings.Replace(lines[0], `"seq":1`, `"seq":`+strconv.Itoa(n), 1)
		return s + strings.Replace(line, from, to, 1)
	}
}

// adding puts one more line after the last one, by the same person.
func adding(said string) func(string) string {
	return func(s string) string {
		last := s[strings.LastIndex(strings.TrimSuffix(s, "\n"), "\n")+1:]
		by := `"by":"researcher",`
		return s + last[:strings.Index(last, by)] + by + said + `"seq":` + strconv.Itoa(strings.Count(s, "\n")+1) + "}\n"
	}
}

// A record that nobody can read is not the same as no record.
func TestDamagedRecords(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	ruleset, dataset, definition := l.policed(p, "id,text\na,很慢\nb,真慢\n")
	l.ran(ruleset, dataset)
	l.draws(ruleset, dataset)
	wrong := l.items(dataset, "a")[0]
	must(t, l.looks(ruleset, dataset, wrong, Wrong))
	id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), ruleset, dataset, wrong, SameRule, "x"})
	must(t, err)
	must(t, l.Rejudge(jia, me, RejudgeRequest{l.next(), id, Rejudged{1, 0, coding.Labels{}, "", "x"}}))
	risky, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: []string{wrong}, Fields: []string{"text"}},
		ProposalRequest{RequestID: l.next(), Tool: FlagRisky, Dataset: dataset, Definition: definition, Ruleset: &ruleset, Risks: []Risk{{wrong, "x", "慢"}}})
	must(t, err)
	l.boxed(func(x inputLine) coding.Labels { return claims(x, "slow") })
	sha, err := l.KeepScript(jia, me, []byte("one"))
	must(t, err)
	o, err := l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: wording(definition, words("慢"), "slow"), Authority: &Authority{sha}})
	must(t, err)
	scripted := l.set(definition, labelling(o.Ref))

	run, err := batchID(ruleset, dataset)
	must(t, err)
	ruling, err := refs.Canonical(Ruling{Batches: []int{}, Drift: Drift{NotCompared: []string{}}})
	must(t, err)

	look := func() error { _, err := l.Audit(jia, me, ruleset, dataset); return err }
	copied := func() error { _, err := l.Rechecked(jia, me, id); return err }
	proposed := func() error { _, err := l.Suggested(jia, me, risky.Ref); return err }
	tried := func() error { _, err := l.Try(jia, me, TrialRequest{l.next(), scripted, dataset}); return err }
	const at = "coding/jia@synthetic/"
	for _, c := range []struct {
		name, file string
		change     func(string) string
		check      func() error
	}{
		{"drawn twice", at + "audits/*/events.jsonl", repeating("", ""), look},
		{"a line that says nothing", at + "audits/*/events.jsonl", adding(""), look},
		{"an unknown outcome", at + "audits/*/events.jsonl", func(s string) string { return strings.Replace(s, `"outcome":"error"`, `"outcome":"fine"`, 1) }, look},
		{"ruled twice", at + "audits/*/events.jsonl", func(s string) string {
			line := adding(`"ruling":` + string(ruling) + `,`)
			return line(line(s))
		}, look},
		{"a ruling that says nothing", at + "audits/*/events.jsonl", adding(`"ruling":{},`), look},
		{"an unknown line", at + "audits/*/events.jsonl", repeating(`"drawn"`, `"taken"`), look},
		{"copied twice", at + "rechecks/*/events.jsonl", repeating("", ""), copied},
		{"a line that says nothing of a copy", at + "rechecks/*/events.jsonl", adding(""), copied},
		{"an item that is not there", at + "rechecks/*/events.jsonl", func(s string) string { return strings.Replace(s, `"place":1`, `"place":3`, 1) }, copied},
		{"an unknown line in a copy", at + "rechecks/*/events.jsonl", repeating(`"copy"`, `"twin"`), copied},
		{"other words of a proposal", "library/jia@synthetic/rule-proposals/*", func(s string) string { return strings.Replace(s, "慢", "快", 1) }, proposed},
		{"another script", "library/jia@synthetic/rule-scripts/*", func(string) string { return "two" }, tried},
		{"a run of another ruleset", at + "rule-runs/*", func(s string) string {
			return strings.Replace(s, ruleset.ID, strings.Repeat("0", len(ruleset.ID)), 1)
		}, look},
	} {
		if err := l.damage(c.file, c.change, c.check); !errors.Is(err, refs.ErrDamaged) {
			t.Error(c.name, err)
		}
		// A log can also have been written like that, with an end that fits.
		if log, ok := map[string][2]string{at + "audits/*/events.jsonl": {"audit", run}, at + "rechecks/*/events.jsonl": {"recheck", id}}[c.file]; ok {
			if err := l.damage(c.file, c.change, func() error { l.seals(log[0], log[1]); return c.check() }); !errors.Is(err, refs.ErrDamaged) {
				t.Error(c.name, "with its end", err)
			}
			l.seals(log[0], log[1])
		}
		must(t, look())
		must(t, copied())
		must(t, proposed())
		must(t, tried())
	}

	// The end of a log is missing, or all of it is.
	for file, check := range map[string]func() error{at + "audits/*/events.jsonl": look, at + "rechecks/*/events.jsonl": copied} {
		for name, change := range map[string]func(string) string{
			"the last line": func(s string) string { return s[:strings.LastIndex(strings.TrimSuffix(s, "\n"), "\n")+1] },
			"everything":    func(string) string { return "" },
		} {
			if err := l.damage(file, change, check); !errors.Is(err, refs.ErrDamaged) {
				t.Error(file, name, err)
			}
		}
	}

	must(t, os.RemoveAll(filepath.Join(l.dir, "library/jia@synthetic/rule-proposals")))
	is(t, proposed(), refs.ErrDamaged)
	must(t, os.RemoveAll(filepath.Join(l.dir, at, "rule-adoptions")))
	is(t, l.Read(jia, nil, func(r *Reader) error { _, err := r.Denominators(ruleset, dataset); return err }), refs.ErrDamaged)
}

// The approval that a run rests on is needed to say what its audit means.
func TestLostApproval(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	ruleset, _, _ := l.policed(p, "id,text\na,很慢\n")
	next := l.data("id,text\nb,真慢\n")
	l.approves(asks(ruleset, next))
	l.ran(ruleset, next)
	l.draws(ruleset, next)
	look := func() error { return l.looks(ruleset, next, l.items(next, "b")[0], Correct) }
	is(t, l.damage("coding/jia@synthetic/rule-effects.jsonl", func(s string) string { return strings.SplitAfter(s, "\n")[0] }, func() error {
		l.seals("rule_effect", refs.Sole) // so that nobody can tell that a line is missing
		return look()
	}), refs.ErrDamaged)
	l.seals("rule_effect", refs.Sole)
	must(t, look())
}

// Refusals that no other test comes across.
func TestSmallRefusals(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text,account\na,很慢,p\nb,真慢,q\n"), l.define(tone())
	other, second := l.data("id,text,account\nz,很慢,p\n"), l.define(tone())
	a := l.items(dataset, "a")[0]
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"))
	refusedFor(t, l.Withdraw(jia, me, WithdrawRequest{l.next(), ruleset, "x"}), "not_approved")
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	refusedFor(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, dataset}), "no_audit_policy")
	_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, ruleset, Policy{}})
	is(t, err, refs.ErrInvalid)
	p := ordinary()
	p.Rate = "1"
	_, err = l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, ruleset, p})
	must(t, err)
	l.draws(ruleset, dataset)
	see := LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Looked: Looked{Item: a, Outcome: Wrong, Reason: "x"}}
	must(t, l.Look(jia, me, see))
	see.RequestID, see.Outcome = l.next(), Correct
	is(t, l.Look(jia, me, see), refs.ErrConflict) // it was looked at meanwhile

	id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), ruleset, dataset, a, SameRule, "x"})
	must(t, err)
	refusedFor(t, l.Rejudge(jia, me, RejudgeRequest{l.next(), id, Rejudged{1, 0, coding.Labels{}, "", " "}}), "reason_missing")

	// What an assistant hands in is about the dataset, the definition and the run
	// that it was given, and of one kind.
	w := wording(definition, words("慢"), "slow")
	w.Readings, w.Discriminating = &Readings{"a", "b"}, []Discriminating{{dataset, a, "slow", None}}
	hand := func(change func(*ProposalRequest)) error {
		x := w
		q := ProposalRequest{RequestID: l.next(), Tool: SuggestRule, Dataset: dataset, Definition: definition, Rule: &x}
		change(&q)
		_, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: []string{a}, Fields: []string{"text"}}, q)
		return err
	}
	z := l.items(other, "z")[0]
	risks := func(q *ProposalRequest) {
		q.Tool, q.Rule, q.Ruleset, q.Risks = FlagRisky, nil, &ruleset, []Risk{{a, "x", "慢"}}
	}
	names(t, hand(func(q *ProposalRequest) { q.Ruleset = &ruleset }), "rule")
	names(t, hand(func(q *ProposalRequest) { q.Rule.Definition = second }), "rule")
	names(t, hand(func(q *ProposalRequest) { risks(q); q.Ruleset = nil }), "risks")
	names(t, hand(func(q *ProposalRequest) { risks(q); q.Risks = append(q.Risks, q.Risks[0]) }), "risks")
	names(t, hand(func(q *ProposalRequest) { risks(q); q.Definition = second }), "definition")
	refusedFor(t, hand(func(q *ProposalRequest) { risks(q); q.Dataset = other }), "not_granted")
	refusedFor(t, hand(func(q *ProposalRequest) { q.Rule.Discriminating = []Discriminating{{other, z, "slow", None}} }), "not_granted")
	refusedFor(t, hand(func(q *ProposalRequest) { q.Rule.Discriminating = []Discriminating{{other, a, "slow", None}} }), "not_granted")
	refusedFor(t, hand(func(q *ProposalRequest) { q.Rule.Exceptions = []Exception{{other, a, "slow", "x", ""}} }), "not_granted")
	flag, err := func() (refs.Object, error) {
		q := ProposalRequest{RequestID: l.next(), Dataset: dataset, Definition: definition}
		risks(&q)
		return l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: []string{a}, Fields: []string{"text"}}, q)
	}()
	must(t, err)
	_, err = l.SaveRule(jia, me, RuleRequest{Head: l.head("", 0), Wording: wording(definition, words("慢"), "slow"), Suggestion: &flag.Ref})
	names(t, err, "suggestion") // risky items are no rule

	search := l.templates(other)
	_, err = l.Similar(jia, SimilarQuestion{Dataset: dataset, Item: a, Templates: &search})
	names(t, err, "templates")
	l.boxed(nil)
	q := asks(ruleset, dataset)
	q.Jobs = []string{"job-1", "job-1"}
	_, err = l.Preview(jia, me, q)
	names(t, err, "jobs")
	_, err = l.Try(jia, me, TrialRequest{"", ruleset, dataset})
	names(t, err, "request_id")

	step := l.gives(definition, words("慢"), "slow")
	_, err = l.at(yi).Correct(yi, me, CorrectionRequest{*step.Rule, "x", nil, RuleRequest{Head: l.head(step.Rule.ID, 1), Wording: w}})
	is(t, err, refs.ErrStudy)
	l.withdraws(ruleset)
	_, err = l.Choose(jia, me, ChooseRequest{l.next(), ruleset, 1, KeepOriginal, " "})
	refusedFor(t, err, "reason_missing")
}
