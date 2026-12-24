package ruleset

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// instead changes stored files for as long as a check takes. One without a new text is
// gone.
func (l *lab) instead(files map[string]*string, check func()) {
	l.t.Helper()
	was := tree(l.t, l.dir)
	put := func(name string, text *string) {
		file := filepath.Join(l.dir, name)
		if err := os.Remove(file); !errors.Is(err, os.ErrNotExist) {
			must(l.t, err)
		}
		if text != nil {
			must(l.t, os.WriteFile(file, []byte(*text), 0600))
		}
	}
	for name, text := range files {
		put(name, text)
	}
	defer func() {
		for name := range files {
			old, ok := was[name]
			put(name, map[bool]*string{true: &old}[ok])
		}
	}()
	check()
}

// stock is a study with everything in it that this package stores, most of it twice.
type stock struct {
	*lab
	first, second, definition refs.Ref
	ruleset, other, scripted  refs.Ref
	proposal                  refs.Ref
	copy                      string
	policy                    Policy
}

func stocked(t *testing.T) *stock {
	x := &stock{lab: fresh(t), policy: ordinary()}
	x.policy.Rate, x.policy.HighRisk = "1", HighRisk{1, 1}
	x.ruleset, x.first, x.definition = x.policed(x.policy, "id,text\na,慢\nb,又慢\n")
	x.second = x.data("id,text\nc,很慢\nd,太慢\n")
	x.ran(x.ruleset, x.first)
	x.ran(x.ruleset, x.second)
	x.policy.MinN = 1
	_, err := x.SavePolicy(jia, me, PolicyRequest{x.next(), 1, x.ruleset, x.policy})
	must(t, err)

	x.draws(x.ruleset, x.first)
	a := x.items(x.first, "a")[0]
	must(t, x.looks(x.ruleset, x.first, a, Wrong))
	x.copy, err = x.OpenRecheck(jia, me, RecheckRequest{x.next(), x.ruleset, x.first, a, SameRule, "x"})
	must(t, err)
	must(t, x.Rejudge(jia, me, RejudgeRequest{x.next(), x.copy, Rejudged{1, 0, coding.Labels{}, "", "x"}}))

	c := x.items(x.second, "c")
	o, err := x.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: x.second, Items: c, Fields: []string{"text"}},
		ProposalRequest{RequestID: x.next(), Tool: FlagRisky, Dataset: x.second, Definition: x.definition, Ruleset: &x.ruleset, Risks: []Risk{{c[0], "x", "慢"}}})
	must(t, err)
	x.proposal = o.Ref
	must(t, x.Review(jia, me, ReviewRequest{x.next(), x.proposal, nil, "不值得"}))
	must(t, x.Review(jia, me, ReviewRequest{x.next(), x.proposal, c, "还是看看"}))

	w := wording(x.definition, words("快"), "positive")
	rule := x.rule(w)
	x.other = x.set(x.definition, labelling(rule))
	w.Text = "第二版"
	_, err = x.Correct(jia, me, CorrectionRequest{rule, "x", nil, RuleRequest{Head: x.head(rule.ID, 1), Wording: w}})
	must(t, err)
	o, err = x.SaveRuleset(jia, me, RulesetRequest{Head: x.head(x.other.ID, 1), Plan: Plan{x.definition, Scope{}, []Step{labelling(rule), drops(words("没有"))}}})
	must(t, err)
	x.other = o.Ref
	x.approves(asks(x.other, x.first))
	x.ran(x.other, x.first)
	x.withdraws(x.other)
	must(t, x.chooses(x.other, KeepOriginal))

	for i := range 2 {
		_, err = x.Curate(jia, me, CurateRequest{x.next(), i, x.first, a, []Added{{Item: x.items(x.first, "b")[0], Category: Phenomenon, Reason: "都慢 " + x.next()}}, nil})
		must(t, err)
	}
	_, step := x.lab.scripted(x.definition, func(line inputLine) coding.Labels { return claims(line, "slow") }, Assign{Label: "slow"})
	x.scripted = x.set(x.definition, step)
	return x
}

// reads is a check that changes nothing.
func (x *stock) reads(fn func(*Reader) error) func() error {
	return func() error { return x.Read(jia, nil, fn) }
}

// Whatever happened to a stored file is told by whoever needs it: if it is gone, if one
// value in it is another one, or if it is one that was there earlier. As it was, it can
// be used again.
func TestEveryFile(t *testing.T) {
	t.Parallel()
	x := stocked(t)
	const at, kept = "coding/jia@synthetic/", "library/jia@synthetic/"
	effects := x.reads(func(r *Reader) error { _, err := r.force(jia, x.ruleset); return err })
	audit := func() error { _, err := x.Audit(jia, me, x.ruleset, x.first); return err }
	copied := func() error { _, err := x.Rechecked(jia, me, x.copy); return err }
	drawn := x.reads(func(r *Reader) error { _, err := r.flagged(x.ruleset, x.second); return err })
	type needs struct {
		file  string
		check func() error
	}
	var checks []needs
	everything := func() error {
		for _, c := range checks {
			if err := c.check(); err != nil {
				return err
			}
		}
		return nil
	}
	checks = []needs{
		{at + "rules/", func() error { _, err := x.used(); return err }},
		{at + "rulesets/", x.reads(func(r *Reader) error {
			for _, ref := range []refs.Ref{x.ruleset, x.scripted, x.other, {Study: jia, Kind: "ruleset", ID: x.other.ID, Version: 1}} {
				if _, err := r.Version("ruleset", ref.ID, ref.Version); err != nil {
					return err
				}
				if _, err := r.Latest("ruleset", ref.ID); err != nil {
					return err
				}
			}
			return nil
		})},
		{at + "rule-runs/", x.reads(func(r *Reader) error { return r.runs(whichever, nil, func(refs.Ref, *Run) error { return nil }) })},
		{at + "rule-adoptions/", x.reads(func(r *Reader) error {
			for _, set := range []refs.Ref{x.ruleset, x.other} {
				id, err := key("adoption", set)
				must(t, err)
				if _, err = r.Version("rule_adoption", id, 1); err != nil {
					return err
				}
				if _, _, err = r.adoption(set); err != nil {
					return err
				}
			}
			return nil
		})},
		{at + "rule-corrections/", x.reads(func(r *Reader) error {
			all, err := r.every("rule_correction")
			for _, c := range all {
				_, err = r.Latest("rule_correction", c.Ref.ID)
			}
			return err
		})},
		{at + "rule-suggestions/", func() error { _, err := x.Suggested(jia, me, x.proposal); return err }},
		{at + "similar/", x.reads(func(r *Reader) error {
			id := similarID(x.first, x.items(x.first, "a")[0])
			if _, err := r.Version("similar", id, 1); err != nil {
				return err
			}
			_, err := r.similar(SimilarQuestion{Dataset: x.first, Item: x.items(x.first, "a")[0]})
			return err
		})},
		{at + "audit-policies/", x.reads(func(r *Reader) error {
			id, err := key("policy", x.ruleset)
			must(t, err)
			if _, err = r.Version("audit_policy", id, 1); err != nil {
				return err
			}
			_, _, err = r.policy(x.ruleset)
			return err
		})},
		{at + "rule-effects.jsonl", effects},
		{at + "rule-log-ends/rule_effect/", effects},
		{at + "audits/", audit},
		{at + "rule-log-ends/run-", audit},
		{at + "rechecks/", copied},
		{at + "rule-log-ends/recheck-", copied},
		{"research-decisions/jia@synthetic/", drawn},
		{kept + "rule-proposals/", drawn},
		{kept + "rule-scripts/", func() error { _, err := x.Try(jia, me, TrialRequest{x.next(), x.scripted, x.first}); return err }},
	}
	must(t, everything()) // what they show is noted now, and only once
	all := append(slices.Clone(checks), needs{at + "rule-list.jsonl", everything}, needs{at + "rule-log-ends/rule_list/", everything})

	was := tree(t, x.dir)
	covered := map[string]int{}
	version := regexp.MustCompile(`/v(\d+)\.json$`)
	for _, name := range slices.Sorted(maps.Keys(was)) {
		i := slices.IndexFunc(all, func(c needs) bool { return strings.HasPrefix(name, c.file) })
		if i < 0 {
			if strings.HasPrefix(name, at+"rule") || strings.HasPrefix(name, at+"audit") || strings.HasPrefix(name, kept+"rule") {
				t.Error("nobody looks at", name)
			}
			continue
		}
		last := version.FindStringSubmatch(name)
		if older := strings.Contains(name, "/rule-log-ends/") && last != nil && was[strings.TrimSuffix(name, last[0])+"/v"+plus(last[1], 1)+".json"] != ""; older {
			continue // only the last end says anything
		}
		check := all[i].check
		covered[all[i].file]++
		text := was[name]
		ways := map[string]map[string]*string{"gone": {name: nil}, "empty": {name: new("")}, "another value": {name: new(altered(text))}}
		if lines := strings.SplitAfter(text, "\n"); strings.HasSuffix(name, ".jsonl") && len(lines) > 2 {
			short := strings.Join(lines[:len(lines)-2], "")
			ways["without its last line"] = map[string]*string{name: &short}
			// Both are what they were before the last change.
			end := map[string]string{"rule-effects.jsonl": "rule_effect", "rule-list.jsonl": "rule_list", "events.jsonl": filepath.Base(filepath.Dir(name))}[filepath.Base(name)]
			ends := at + "rule-log-ends/" + end + "/v"
			n := 1
			for was[ends+strconv.Itoa(n+1)+".json"] != "" {
				n++
			}
			for k := n - 1; k > 0; k-- {
				for m := 1; m < len(lines); m++ {
					earlier := strings.Join(lines[:m], "")
					if strings.Contains(was[ends+strconv.Itoa(k)+".json"], `"seq":`+strconv.Itoa(m)+",") {
						files := map[string]*string{name: &earlier}
						for j := k + 1; j <= n; j++ {
							files[ends+strconv.Itoa(j)+".json"] = nil
						}
						ways["as it was after change "+strconv.Itoa(k)] = files
					}
				}
			}
		}
		if last != nil && last[1] != "1" {
			ways["the version before"] = map[string]*string{name: new(was[strings.TrimSuffix(name, last[0])+"/v"+plus(last[1], -1)+".json"])}
		}
		for way, files := range ways {
			x.instead(files, func() {
				if err := check(); !errors.Is(err, refs.ErrDamaged) {
					t.Errorf("%s, %s: %v", name, way, err)
				}
			})
		}
		if err := check(); err != nil {
			t.Fatal(name, "as it was", err)
		}
	}
	for _, c := range all {
		if covered[c.file] == 0 {
			t.Error("there is no", c.file)
		}
		none := map[string]*string{}
		for name := range was {
			if strings.HasPrefix(name, c.file) {
				none[name] = nil
			}
		}
		x.instead(none, func() {
			if err := c.check(); !errors.Is(err, refs.ErrDamaged) {
				t.Error("nothing left of", c.file, err)
			}
		})
	}
}

// altered changes the last digit of a text.
func altered(text string) string {
	i := strings.LastIndexAny(text, "0123456789")
	if i < 0 {
		return text + "x"
	}
	return text[:i] + plus(text[i:i+1], 1)[:1] + text[i+1:]
}

// plus counts on from a number that is written out.
func plus(n string, by int) string {
	i, err := strconv.Atoi(n)
	if err != nil {
		panic(err)
	}
	return strconv.Itoa(i + by)
}

// A batch that is damaged or gone stops what needs it: nothing runs a second time, no
// ruling rests on it and no correction is accepted while its labels are there. All
// other batches can be used as before.
func TestDamagedBatch(t *testing.T) {
	t.Parallel()
	x := stocked(t)
	id, err := batchID(x.ruleset, x.second)
	must(t, err)
	file := "coding/jia@synthetic/rule-runs/" + id + ".json"
	text := tree(t, x.dir)[file]
	fewer := strings.Replace(text, `"shares":{"hits":2`, `"shares":{"hits":0`, 1)
	relabelled := strings.Replace(text, `"label":"slow"`, `"label":"crash"`, 1)
	if fewer == text || relabelled == text {
		t.Fatal(text)
	}
	x.draws(x.ruleset, x.second)
	c, d := x.items(x.second, "c")[0], x.items(x.second, "d")[0]
	must(t, x.looks(x.ruleset, x.second, c, Correct))
	run := RunRequest{RequestID: "again", Ruleset: x.ruleset, Dataset: x.second}
	_, err = x.Run(jia, me, run)
	must(t, err)
	third := x.data("id,text\ne,慢\n")
	x.ran(x.ruleset, third)
	rule := *x.rules(x.ruleset)[0]
	fix := func() CorrectionRequest {
		return CorrectionRequest{rule, "x", nil, RuleRequest{Head: x.head(rule.ID, 1), Wording: wording(x.definition, words("慢"), "slow")}}
	}

	n := 0 // of the times that others went on meanwhile
	for name, now := range map[string]*string{"fewer hits": &fewer, "another label": &relabelled, "gone": nil} {
		x.instead(map[string]*string{file: now}, func() {
			was := tree(t, x.dir)
			for op, err := range map[string]error{
				"run":      func() error { _, err := x.runs(x.ruleset, x.second); return err }(),
				"the same": func() error { _, err := x.Run(jia, me, run); return err }(),
				"queue":    func() error { _, err := x.Queue(jia, me, x.ruleset, x.second, Applied); return err }(),
				"look":     x.Look(jia, me, LookRequest{RequestID: x.next(), Ruleset: x.ruleset, Dataset: x.second, Looked: Looked{Item: d, Outcome: Correct}}),
				"audit":    func() error { _, err := x.Audit(jia, me, x.ruleset, x.second); return err }(),
				"recheck": func() error {
					_, err := x.OpenRecheck(jia, me, RecheckRequest{x.next(), x.ruleset, x.first, x.items(x.first, "a")[0], SameRule, "x"})
					return err
				}(),
				"correct":     func() error { _, err := x.Correct(jia, me, fix()); return err }(),
				"denominator": x.Read(jia, nil, func(r *Reader) error { _, err := r.Denominators(x.ruleset, x.second); return err }),
				"basis":       x.Read(jia, nil, func(r *Reader) error { _, err := r.Basis(x.ruleset, x.second); return err }),
				"shown":       x.Shown(jia, me, Sighting{x.ruleset, x.second, []string{c}}),
			} {
				if !errors.Is(err, refs.ErrDamaged) {
					t.Error(name, op, err)
				}
			}
			equal(t, tree(t, x.dir), was)

			// The others are there, and whoever shows all of them says which is not.
			e, err := x.Explain(jia, me, x.second, c)
			must(t, err)
			equal(t, []any{len(e.Runs), len(e.Unread), e.Unread[0].ID}, []any{n, 1, id})
			e, err = x.Explain(jia, me, x.first, x.items(x.first, "a")[0])
			must(t, err)
			equal(t, []int{len(e.Runs), len(e.Unread)}, []int{2, 0})
			list, err := x.Consequences(me, x.ruleset)
			must(t, err)
			equal(t, []any{len(list), len(list[0].Labelled), len(list[0].Unread), list[0].Unread[0].ID}, []any{1, 2 + n, 1, id})
			_, err = x.Audit(jia, me, x.ruleset, x.first)
			must(t, err)
			x.ran(x.ruleset, x.data("id,text\nf,慢\n"))
			own := x.set(x.definition, x.gives(x.definition, words("慢"), "slow"))
			x.approves(asks(own, x.first))
			x.ran(own, x.second)
			x.withdraws(own)
			must(t, x.chooses(own, KeepOriginal))
			other := *x.rules(own)[0] // that is in no ruleset of this batch
			_, err = x.Correct(jia, me, CorrectionRequest{other, "x", nil, RuleRequest{Head: x.head(other.ID, 1), Wording: wording(x.definition, words("很慢"), "slow")}})
			must(t, err)
			n++
		})
	}

	// A ruleset can be stopped whatever has become of its batches. The labels stay, and
	// so does the question, until the batch is back.
	x.withdraws(x.ruleset)
	for _, decision := range []string{AcceptCorrection, KeepOriginal} {
		for name, now := range map[string]*string{"another label": &relabelled, "gone": nil} {
			x.instead(map[string]*string{file: now}, func() {
				was := tree(t, x.dir)
				if err := x.chooses(x.ruleset, decision); !errors.Is(err, refs.ErrDamaged) {
					t.Error(name, decision, err)
				}
				equal(t, tree(t, x.dir), was)
			})
		}
	}
	must(t, x.chooses(x.ruleset, AcceptCorrection))
}

// Whatever a change has stored is on the list for the rest of the same change.
func TestReadWithinChange(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text\na,慢\n")
	_, err := l.submit(jia, me, l.next(), "test", nil, nil, func(r *Reader, tx *refs.Tx) error {
		for _, id := range []string{"one", "two"} {
			o, err := r.put(tx, "similar", id, 0, Curated{Dataset: dataset})
			must(t, err)
			last, err := r.Latest("similar", id)
			must(t, err)
			equal(t, last.Ref, o.Ref)
		}
		return nil
	})
	must(t, err)
}

// What an audit was drawn from is one batch as it was then. A log that names another
// one is not that of this batch.
func TestAuditOfAnotherRun(t *testing.T) {
	t.Parallel()
	x := stocked(t)
	id, err := batchID(x.ruleset, x.first)
	must(t, err)
	b, err := x.runs(x.ruleset, x.first)
	must(t, err)
	must(t, x.damage("coding/jia@synthetic/audits/*/events.jsonl", func(s string) string {
		return strings.Replace(s, b.Ref.SHA256, strings.Repeat("0", 64), 1)
	}, func() error {
		x.seals("audit", id)
		_, err := x.Audit(jia, me, x.ruleset, x.first)
		is(t, err, refs.ErrDamaged)
		return nil
	}))
}

// A line of the list that does not say all it has to, and a file that is on no line,
// are damage too, even if the list was written like that.
func TestListLines(t *testing.T) {
	t.Parallel()
	const file = "coding/jia@synthetic/rule-list.jsonl"
	x := stocked(t)
	runs := x.reads(func(r *Reader) error { _, err := r.every("rule_run"); return err })
	must(t, runs())
	lines := strings.SplitAfter(tree(t, x.dir)[file], "\n")
	ends := ""
	for n := 1; ; n++ {
		name := "coding/jia@synthetic/rule-log-ends/rule_list/v" + strconv.Itoa(n) + ".json"
		if tree(t, x.dir)[name] == "" {
			break
		}
		ends = name
	}
	of := func(kind string) int {
		return slices.IndexFunc(lines, func(s string) bool {
			return strings.Contains(s, `"ref":{"`) && strings.Contains(s, `"kind":"`+kind+`"`) && !strings.Contains(s, `"kind":"rule_log_end"`)
		})
	}
	member := func(name, now string) func(string) string {
		return func(s string) string {
			return regexp.MustCompile(`"`+name+`":(\{[^}]*\{[^}]*\}[^}]*\}|null)`).ReplaceAllString(s, now)
		}
	}
	for name, c := range map[string]struct {
		kind   string
		change func(string) string
	}{
		"a run of no dataset":      {"rule_run", member("dataset", `"dataset":null`)},
		"a run of no ruleset":      {"rule_run", member("ruleset", `"ruleset":null`)},
		"a run without a dataset":  {"rule_run", member("dataset", `"data":null`)},
		"a proposal of no dataset": {"rule_suggestion", member("dataset", `"dataset":null`)},
		"a word about no dataset":  {decisionKind, member("dataset", `"dataset":null`)},
		"no line":                  {"rule_run", func(string) string { return "" }},
	} {
		i := of(c.kind)
		if i < 0 {
			t.Fatal(name, c.kind)
		}
		now := slices.Clone(lines)
		if now[i] = c.change(lines[i]); now[i] == lines[i] {
			t.Fatal(name, lines[i])
		}
		if now[i] == "" { // and the others count on
			for k := i + 1; k < len(now); k++ {
				now[k] = strings.Replace(now[k], `"seq":`+strconv.Itoa(k+1)+"}", `"seq":`+strconv.Itoa(k)+"}", 1)
			}
		}
		text, raw := strings.Join(now, ""), []json.RawMessage{}
		for line := range strings.Lines(text) {
			raw = append(raw, json.RawMessage(strings.TrimSuffix(line, "\n")))
		}
		end, err := refs.Canonical(endOf(raw))
		must(t, err)
		x.instead(map[string]*string{file: &text, ends: new(string(end))}, func() {
			if err := runs(); !errors.Is(err, refs.ErrDamaged) {
				t.Error(name, err)
			}
		})
		must(t, runs())
	}

	id, err := batchID(x.ruleset, x.first)
	must(t, err)
	batch := tree(t, x.dir)["coding/jia@synthetic/rule-runs/"+id+".json"]
	x.instead(map[string]*string{"coding/jia@synthetic/rule-runs/run-another.json": &batch}, func() { is(t, runs(), refs.ErrDamaged) })

	// One after the last on the list, as if only the list were from earlier.
	folder := ""
	x.read(func(r *Reader) error {
		set, err := load[Ruleset](r, "ruleset", x.ruleset)
		folder = "coding/jia@synthetic/rules/" + set.Steps[0].Rule.ID + "/"
		return err
	})
	rule := tree(t, x.dir)[folder+"v1.json"]
	x.instead(map[string]*string{folder + "v2.json": &rule}, func() {
		_, err := x.used()
		is(t, err, refs.ErrDamaged)
	})
}

// Nobody goes on from the version before one that is lost. The next one would take its
// place, and nobody would hear of it.
func TestLostVersion(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset, definition := l.data("id,text\na,慢\nb,又慢\n"), l.define(tone())
	_, step := l.scripted(definition, func(x inputLine) coding.Labels { return claims(x, "slow") }, Assign{Label: "slow"})
	scripted := *step.Rule
	w := wording(definition, words("慢"), "slow")
	rule := l.rule(w)
	ruleset := l.set(definition, labelling(rule))
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	p, a := ordinary(), l.items(dataset, "a", "b")
	saves := map[string]func(base int) error{
		"rules/" + rule.ID: func(base int) error {
			w.Text = "写法 " + l.next()
			_, err := l.SaveRule(jia, me, RuleRequest{Head: l.head(rule.ID, base), Wording: w})
			return err
		},
		"rulesets/" + ruleset.ID: func(base int) error {
			_, err := l.SaveRuleset(jia, me, RulesetRequest{l.head(ruleset.ID, base), Plan{definition, Scope{}, []Step{labelling(rule), drops(words(l.next()))}}})
			return err
		},
		"audit-policies/*": func(base int) error {
			p.MinN++
			_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), base, ruleset, p})
			return err
		},
		"similar/*": func(base int) error {
			_, err := l.Curate(jia, me, CurateRequest{l.next(), base, dataset, a[0], []Added{{Item: a[1], Category: Phenomenon, Reason: l.next()}}, nil})
			return err
		},
	}
	for folder, save := range saves {
		for base := range 3 {
			if err := save(base); err != nil && base > 0 || err == nil && base == 0 && !strings.Contains(folder, "*") {
				t.Fatal(folder, base, err)
			}
		}
		must(t, save(3))
		files, err := filepath.Glob(filepath.Join(l.dir, "coding/jia@synthetic", folder, "v4.json"))
		must(t, err)
		if len(files) != 1 {
			t.Fatal(folder, files)
		}
		name, err := filepath.Rel(l.dir, files[0])
		must(t, err)
		l.instead(map[string]*string{name: nil}, func() {
			was := tree(t, l.dir)
			is(t, save(3), refs.ErrDamaged)
			equal(t, tree(t, l.dir), was)
		})
		must(t, save(4))
	}

	// A ruleset that is gone hides no batch that it left.
	files := map[string]*string{}
	for name := range tree(t, l.dir) {
		if strings.Contains(name, "/rulesets/"+ruleset.ID) {
			files[name] = nil
		}
	}
	l.instead(files, func() {
		o, err := l.Correct(jia, me, CorrectionRequest{rule, "x", nil, RuleRequest{Head: l.head(rule.ID, 5), Wording: wording(definition, words("慢"), "slow")}})
		must(t, err)
		x, err := refs.Read[Correction](o)
		must(t, err)
		got := []string{}
		for _, a := range x.Affected.Items {
			got = append(got, a.Items...)
		}
		equal(t, l.short(dataset, got...), "a b")
	})

	// A script that a rule has had is not unknown. It is lost.
	sha := ""
	l.read(func(r *Reader) error { x, err := load[Rule](r, "rule", scripted); sha = x.Authority.Script; return err })
	w.Assign = []Assign{{Label: "slow"}}
	edit := RuleRequest{Head: l.head(scripted.ID, 1), Wording: w}
	l.instead(map[string]*string{"library/jia@synthetic/" + scriptFile(sha): nil}, func() {
		_, err := l.SaveRule(jia, me, edit)
		is(t, err, refs.ErrDamaged)
	})
	_, err := l.SaveRule(jia, me, edit)
	must(t, err)
}

// What is damaged in one study is no matter of another one, and is told beside it.
func TestDamagedElsewhere(t *testing.T) {
	t.Parallel()
	x := adopted(t)
	a, b := x.a, x.b
	a.approves(x.questionA)
	b.approves(x.askB)
	a.ran(x.ruleset, x.dataA)
	b.ran(x.ruleset, x.dataB)
	list := func() []Consequence {
		list, err := a.Consequences(me, x.ruleset)
		must(t, err)
		if len(list) != 2 || list[0].Study != jia || list[1].Study != yi {
			t.Fatal(list)
		}
		return list
	}
	labelled := func(c Consequence, l *lab, d refs.Ref) []any {
		if len(c.Labelled) == 0 {
			return []any{c.Note, len(c.Unread)}
		}
		return []any{c.Note, len(c.Unread), l.short(d, c.Labelled[0].Items...)}
	}
	was := list()
	equal(t, labelled(was[0], a, x.dataA), []any{"", 0, "a b"})
	id, err := key("adoption", x.ruleset)
	must(t, err)
	for _, file := range []string{"rule-list.jsonl", "rule-adoptions/" + id + "/v1.json"} {
		a.instead(map[string]*string{"coding/yi@synthetic/" + file: nil}, func() {
			now := list()
			equal(t, now[0], was[0])
			equal(t, labelled(now[1], b, x.dataB), []any{unreadable, 0})
		})
	}
	batch, err := batchID(x.ruleset, x.dataB)
	must(t, err)
	own := b.rule(wording(x.toneB, words("慢"), "crash"))
	a.instead(map[string]*string{"coding/yi@synthetic/rule-runs/" + batch + ".json": nil}, func() {
		now := list()
		equal(t, now[0], was[0])
		equal(t, labelled(now[1], b, x.dataB), []any{"", 1})
		// A rule of its own was in none of the rulesets of the other study.
		_, err := b.Correct(yi, me, CorrectionRequest{own, "x", nil, RuleRequest{Head: b.head(own.ID, 1), Wording: wording(x.toneB, words("很慢"), "crash")}})
		must(t, err)
	})
	equal(t, list(), was)
}

// A template can have reached items by any ruleset, not only by that of the mistake.
func TestSameTemplate(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	table := "id,text,account,half\n"
	for i := range 6 {
		table += "t" + strconv.Itoa(i) + ",更新之后每次打开都要等很久才能用。,p" + strconv.Itoa(i) + "," + strconv.Itoa(i%2) + "\n"
	}
	dataset, definition := l.data(table+"other,别的话,q,0\n"), l.define(tone())
	search := l.searched(dataset, 3)
	one, two := l.set(definition, l.gives(definition, field("half", "1"), "slow")), l.set(definition, l.gives(definition, field("half", "0"), "positive"))
	for _, set := range []refs.Ref{one, two} {
		q := asks(set, dataset)
		q.Templates = &search
		l.approves(q)
		_, err := l.Run(jia, me, RunRequest{RequestID: l.next(), Ruleset: set, Dataset: dataset, Templates: &search})
		must(t, err)
	}
	_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, one, p})
	must(t, err)
	l.draws(one, dataset)
	wrong := l.items(dataset, "t1")[0]
	must(t, l.looks(one, dataset, wrong, Wrong))
	id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), one, dataset, wrong, SameTemplate, "x"})
	must(t, err)
	x, err := l.Rechecked(jia, me, id)
	must(t, err)
	got := []string{}
	for _, c := range x.Items {
		got = append(got, c.Item)
	}
	equal(t, l.short(dataset, got...), "t0 t1 t2 t3 t4 t5")
}

// What the researcher decided about a proposal is on the list, and nothing else counts:
// an earlier word that turns up again under a new name would stand beside the last.
func TestUnlistedDecision(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	ruleset, dataset, definition := l.policed(ordinary(), "id,text\na,慢\nb,又慢\n")
	other := l.data("id,text\nc,很慢\n")
	l.ran(ruleset, dataset)
	l.ran(ruleset, other)
	a := l.items(dataset, "a")
	o, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: a, Fields: []string{"text"}},
		ProposalRequest{RequestID: l.next(), Tool: FlagRisky, Dataset: dataset, Definition: definition, Ruleset: &ruleset, Risks: []Risk{{a[0], "x", "慢"}}})
	must(t, err)
	review := func(items []string) error { return l.Review(jia, me, ReviewRequest{l.next(), o.Ref, items, "x"}) }
	was := tree(t, l.dir)
	must(t, review(a))
	const at = "research-decisions/jia@synthetic/"
	adopted, more := "", ""
	for name, text := range tree(t, l.dir) {
		if _, ok := was[name]; !ok && strings.HasPrefix(name, at) {
			adopted, more = text, at+"a"+strings.TrimPrefix(name, at)
		}
	}
	must(t, review(nil))
	flagged := func() (out []Picked, err error) {
		err = l.Read(jia, nil, func(r *Reader) (err error) { out, err = r.flagged(ruleset, dataset); return err })
		return out, err
	}
	was = tree(t, l.dir)
	l.instead(map[string]*string{more: &adopted}, func() {
		_, err := flagged()
		is(t, err, refs.ErrDamaged)
		is(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, dataset}), refs.ErrDamaged)
		is(t, review(a), refs.ErrDamaged)
		is(t, review(nil), refs.ErrDamaged)
	})
	equal(t, tree(t, l.dir), was)
	list, err := flagged()
	must(t, err)
	equal(t, len(list), 0)
	l.instead(map[string]*string{more: &adopted}, func() { must(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, other})) })
	for _, x := range l.draws(ruleset, dataset).High {
		equal(t, x.By, "core")
	}
}
