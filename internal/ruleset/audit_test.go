package ruleset

import (
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// batchExample is one batch of the synthetic example of sampling.
type batchExample struct {
	Applied, English int
	Candidates       []struct {
		Item       int
		By, Reason string
		Review     *struct{ Decision string }
	}
	Seed      uint64
	Judgments []struct {
		Position int
		Outcome  string
	}
}

type auditExample struct {
	Policy   Policy
	Baseline struct{ Total, English int }
	Large    []batchExample
	Small    []batchExample
	Pending  []batchExample
	Empty    []batchExample
}

type auditResult struct {
	Random   []int
	HighRisk []struct {
		Item     int
		By       string
		Reason   string
		Judgment *string
	} `json:"high_risk"`
	N, Effective  int
	State, Action string
	To, Drift     string
	Upper         *float64
}

func languages(english, total int) Shares {
	return Shares{Hits: total, Strata: []Stratum{{"language", "en", english}, {"language", "zh", total - english}}}
}

// replay draws and rules about a series of batches just as the store does.
func replay(t *testing.T, x auditExample, series []batchExample, want []auditResult) {
	t.Helper()
	must(t, x.Policy.check())
	policy, list := refs.Ref{Kind: "audit_policy", ID: "p", Version: 1}, []*audit{}
	order := map[string]int{"near": 1, "low_confidence": 2, "rare": 3}
	for i, b := range series {
		w := want[i]
		rate, high := standard(&x.Policy, policy, list)
		hits := []string{}
		for k := range b.Applied {
			hits = append(hits, strconv.Itoa(k+1))
		}
		a := &audit{Drawn: Drawn{Policy: policy, Number: i + 1, Rate: rate, HighRisk: high, Hits: b.Applied, Random: sample(b.Seed, hits, x.Policy.size(rate, b.Applied))}, looked: map[string]auditLine{}}
		pool := []Picked{}
		for rank := range 4 { // those of the assistant that were accepted go first
			for _, c := range b.Candidates {
				if c.By == "assistant" && rank == 0 && c.Review != nil && c.Review.Decision == "accept" || c.By == "core" && order[c.Reason] == rank {
					pool = append(pool, Picked{Item: strconv.Itoa(c.Item), By: c.By, Reason: c.Reason})
				}
			}
		}
		a.High = pick(pool, high)
		for _, j := range b.Judgments {
			outcome := strings.Replace(j.Outcome, "unknown", coding.Undetermined, 1)
			a.looked[a.Random[j.Position-1]] = auditLine{Seq: j.Position, Looked: &Looked{Outcome: outcome}}
		}
		random := []int{}
		for _, item := range a.Random {
			k, _ := strconv.Atoi(item)
			random = append(random, k)
		}
		equal(t, random, w.Random)
		equal(t, len(a.High), len(w.HighRisk))
		for k, h := range a.High {
			v := w.HighRisk[k]
			equal(t, []any{h.Item, h.By, h.Reason, a.outcome(h.Item) != ""}, []any{strconv.Itoa(v.Item), v.By, v.Reason, v.Judgment != nil})
		}
		list = append(list, a)
		got := a.count(&x.Policy)
		equal(t, []any{got.State, got.N, got.Effective}, []any{w.State, w.N, w.Effective})
		if got.State == Pending {
			equal(t, []string{w.Action, w.To}, []string{Hold, "1/5"}) // there is no ruling yet
			continue
		}
		r := a.rule(&x.Policy, drift(languages(x.Baseline.English, x.Baseline.Total), languages(b.English, b.Applied)), list)
		a.ruling = &r
		if equal(t, []any{r.Rule, r.Drift.Value}, []any{w.Action, w.Drift}); share(r.To).Cmp(share(w.To)) != 0 {
			t.Fatal(i, r.To, w.To)
		}
		if w.Upper != nil {
			f, _ := share(*r.Upper).Float64()
			if d := f - *w.Upper; d > 1e-11 || d < -1e-11 {
				t.Fatal(*r.Upper, *w.Upper)
			}
		} else if r.Upper != nil {
			t.Fatal(i, *r.Upper)
		}
	}
}

// Three clean batches together lower the rate, a drift raises it, and three small
// ones that are as clean do not lower it. The two lists are counted apart.
func TestP11_R07_13_Wilson(t *testing.T) {
	t.Parallel()
	x := fixture[auditExample](t, "audit.json")
	want := fixture[struct {
		Audit struct {
			Large, Small   []auditResult
			Pending, Empty auditResult
		}
	}](t, "expected.json").Audit
	replay(t, x, x.Large, want.Large)
	replay(t, x, x.Small, want.Small)
	replay(t, x, x.Pending, []auditResult{want.Pending})
	replay(t, x, x.Empty, []auditResult{want.Empty})
}

// The comparison needs no root, so it is right where the bound just meets the
// limit.
func TestBelow(t *testing.T) {
	t.Parallel()
	rat := big.NewRat
	zz := new(big.Rat).Mul(quantile, quantile)
	for _, n := range []int{1, 10, 120, 100000} {
		size := rat(int64(n), 1)
		limit := new(big.Rat).Quo(zz, new(big.Rat).Add(size, zz)) // the bound without any error
		less := new(big.Rat).Sub(limit, rat(1, 1_000_000_000_000))
		if !below(0, n, limit) || below(0, n, less) {
			t.Fatal(n)
		}
		if got := share(wilson(0, n)); new(big.Rat).Abs(got.Sub(got, limit)).Cmp(rat(1, 1_000_000_000_000)) > 0 {
			t.Fatal(n, got)
		}
	}
	for _, c := range [][2]int{{1, 10}, {5, 10}, {9, 10}, {10, 10}, {3, 200}, {50, 1000}} {
		bound := share(wilson(c[0], c[1]))
		step := rat(1, 1_000_000)
		for _, limit := range []*big.Rat{new(big.Rat).Sub(bound, step), new(big.Rat).Add(bound, step)} {
			if limit.Cmp(whole) < 0 && below(c[0], c[1], limit) != (limit.Cmp(bound) > 0) {
				t.Fatal(c, limit.FloatString(8))
			}
		}
		if below(c[0], c[1], rat(int64(c[0]), int64(c[1]))) || below(c[0], c[1], rat(1, 1000)) {
			t.Fatal("below the rate itself", c)
		}
	}
}

func TestDrift(t *testing.T) {
	t.Parallel()
	base := Shares{Hits: 10, Strata: []Stratum{{"app_version", "1", 10}, {"language", "", 1}, {"language", "zh", 9}, {"template", "t", 5}}, Templates: true}
	equal(t, drift(base, base), Drift{Value: "0", NotCompared: []string{}})
	now := Shares{Hits: 20, Strata: []Stratum{{"app_version", "1", 10}, {"app_version", "2", 10}, {"language", "zh", 20}, {"template", "", 20}}}
	equal(t, drift(base, now), Drift{"1/2", "app_version", "1", []string{"template"}})
	now.Templates = true
	equal(t, drift(base, now), Drift{"1", "template", "", []string{}})
	equal(t, drift(Shares{}, Shares{Hits: 3, Strata: []Stratum{{"source", "s", 3}}}).Value, "1") // it had no hits then
	equal(t, drift(base, Shares{Templates: true}).Value, "0")                                    // nothing came from anywhere
}

func ordinary() Policy {
	return Policy{Rate: "0.5", MinRate: "0.1", MaxRate: "1", MinN: 2, CleanBatches: 2, MaxError: "0.25", MaxUndetermined: "0.5", MaxDrift: "0.5", LowerTo: "0.2", RaiseTo: "0.75", HighRisk: HighRisk{1, 2}}
}

// What is just at a limit is within it.
func TestLimits(t *testing.T) {
	t.Parallel()
	p := ordinary()
	policy := refs.Ref{ID: "p"}
	at := func(correct, wrong, open int, moved string) Ruling {
		a := &audit{Drawn: Drawn{Policy: policy, Number: 1}, looked: map[string]auditLine{}}
		for outcome, n := range map[string]int{Correct: correct, Wrong: wrong, coding.Undetermined: open} {
			for i := range n {
				item := outcome + strconv.Itoa(i)
				a.Random, a.looked[item] = append(a.Random, item), auditLine{Looked: &Looked{Outcome: outcome}}
			}
		}
		return a.rule(&p, Drift{Value: moved}, []*audit{a})
	}
	for _, c := range []struct {
		correct, wrong, open int
		moved                string
		want                 []any // state, rule, to, value, threshold
	}{
		{3, 1, 0, "0", []any{Complete, Hold, "0.5", "1/4", "0.25"}},
		{2, 1, 0, "0", []any{Complete, Raise, "0.75", "1/3", "0.25"}},
		{4, 0, 0, "1/2", []any{Complete, Hold, "0.5", "0", "0.25"}},
		{4, 0, 0, "51/100", []any{Complete, Raise, "0.75", "51/100", "0.5"}},
		{2, 0, 2, "0", []any{Complete, Hold, "0.5", "0", "0.25"}},
		{1, 0, 2, "1", []any{Unclean, Hold, "0.5", nil, nil}},
		{0, 1, 2, "1", []any{Unclean, Hold, "0.5", nil, nil}},
		{0, 0, 3, "1", []any{NoEvidence, Hold, "0.5", nil, nil}},
		{0, 0, 0, "1", []any{Empty, Hold, "0.5", nil, nil}},
	} {
		r := at(c.correct, c.wrong, c.open, c.moved)
		equal(t, []any{r.State, r.Rule, r.To, r.Value, r.Threshold}, c.want)
		equal(t, r.HighTo, map[bool]int{true: 2, false: 1}[r.Rule == Raise])
	}
	for n, want := range map[int]int{0: 0, 1: 1, 2: 2, 3: 2, 5: 3, 6: 3, 201: 101} {
		equal(t, p.size("0.5", n), want)
	}
	equal(t, []int{p.size("0.2", 15), p.size("0.2", 16), p.size("0", 9)}, []int{3, 4, 2})
}

// Which batches count together: clean ones without a break under one policy.
func TestCleanBatches(t *testing.T) {
	t.Parallel()
	p := ordinary()
	p.MaxError = "0.5" // so that a few correct ones are enough
	one, two := refs.Ref{ID: "p", Version: 1}, refs.Ref{ID: "p", Version: 2}
	make := func(n int, policy refs.Ref, kind string) *audit {
		a := &audit{Drawn: Drawn{Policy: policy, Number: n}, looked: map[string]auditLine{}}
		outcomes := map[string][]string{"clean": {Correct, Correct, Correct, Correct, Correct, Correct}, "error": {Wrong, Wrong}, "open": {coding.Undetermined},
			"half": {Correct, coding.Undetermined, coding.Undetermined, coding.Undetermined}, "waiting": {""}, "none": {}}[kind]
		for i, o := range outcomes {
			item := strconv.Itoa(i)
			if a.Random = append(a.Random, item); o != "" {
				a.looked[item] = auditLine{Looked: &Looked{Outcome: o}}
			}
		}
		return a
	}
	play := func(kinds string) []string {
		list, out := []*audit{}, []string{}
		for i, k := range strings.Fields(kinds) {
			policy := one
			if k, _ = strings.CutPrefix(k, "one:"); strings.HasPrefix(k, "two:") {
				k, policy = k[4:], two
			}
			a := make(i+1, policy, k)
			if list = append(list, a); k == "waiting" {
				out = append(out, "wait")
				continue
			}
			r := a.rule(&p, Drift{Value: "0"}, list)
			a.ruling, out = &r, append(out, r.Rule+" "+r.To)
		}
		return out
	}
	for kinds, want := range map[string]string{
		"clean clean":                 "hold 0.5,lower 0.2",
		"clean none open clean":       "hold 0.5,hold 0.5,hold 0.5,lower 0.2", // without evidence it neither counts nor breaks
		"clean half clean clean":      "hold 0.5,hold 0.5,hold 0.5,lower 0.2",
		"clean waiting clean clean":   "hold 0.5,wait,lower 0.2,hold 0.2", // nobody knows yet what that one says
		"clean error clean clean":     "hold 0.5,raise 0.75,hold 0.75,lower 0.2",
		"clean waiting error":         "hold 0.5,wait,raise 0.75",
		"clean clean clean clean":     "hold 0.5,lower 0.2,hold 0.2,hold 0.2",
		"clean two:clean two:clean":   "hold 0.5,hold 0.5,lower 0.2",
		"error two:clean error":       "raise 0.75,hold 0.5,raise 0.75",
		"clean clean error two:error": "hold 0.5,lower 0.2,raise 0.75,raise 0.75",
	} {
		if got := strings.Join(play(kinds), ","); got != want {
			t.Fatalf("%s:\n%s\n%s", kinds, got, want)
		}
	}
	// What counts is the order in which they were ruled about, and not that in which
	// they were drawn: "2" is ruled about first here, then "1", then "3".
	for _, c := range []struct {
		kinds string
		order []int
		want  string
	}{
		{"clean clean error", []int{1, 3, 2}, "hold 0.5,raise 0.75,hold 0.75"},
		{"error clean clean", []int{2, 1, 3}, "hold 0.5,raise 0.75,hold 0.75"},
		{"half clean clean", []int{2, 1, 3}, "hold 0.5,hold 0.5,hold 0.5"},
		{"clean clean none", []int{1, 3, 2}, "hold 0.5,hold 0.5,lower 0.2"},
		{"clean clean open", []int{1, 3, 2}, "hold 0.5,hold 0.5,lower 0.2"},
		{"clean clean clean", []int{3, 1, 2}, "hold 0.5,lower 0.2,hold 0.2"},
		{"clean clean clean clean", []int{4, 3, 2, 1}, "hold 0.5,lower 0.2,hold 0.2,hold 0.2"},
	} {
		list, got := []*audit{}, []string{}
		for i, k := range strings.Fields(c.kinds) {
			list = append(list, make(i+1, one, k))
		}
		for i, n := range c.order {
			r := list[n-1].rule(&p, Drift{Value: "0"}, list)
			equal(t, r.Number, i+1)
			list[n-1].ruling, got = &r, append(got, r.Rule+" "+r.To)
		}
		equal(t, []any{c.kinds, c.order, strings.Join(got, ",")}, []any{c.kinds, c.order, c.want})
	}
}

// The same once more with everything stored, and with a request that is sent twice.
func TestRulingOrder(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate, p.MaxError = "0.5", "0.5"
	table := func() string {
		out := "id,text\n"
		for i := range 12 {
			out += "i" + strconv.Itoa(i) + ",第" + strconv.Itoa(i) + "次很慢" + strconv.Itoa(*l.calls) + "\n"
		}
		return out
	}
	ruleset, first, _ := l.policed(p, table())
	source := l.item(first, "i0").Source
	list := []refs.Ref{first, l.from(source, table()), l.from(source, table())}
	random := map[string][]string{}
	for _, d := range list {
		l.ran(ruleset, d)
		random[d.ID] = l.draws(ruleset, d).Random
	}
	rule := func(d refs.Ref, outcome string) *Ruling {
		for _, item := range random[d.ID] {
			q := LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: d, Looked: Looked{Item: item, Outcome: outcome, Reason: "看过"}}
			must(t, l.Look(jia, me, q))
			was := tree(t, l.dir)
			must(t, l.Look(jia, me, q)) // sent again
			equal(t, tree(t, l.dir), was)
		}
		a, err := l.Audit(jia, me, ruleset, d)
		must(t, err)
		return a.Ruling
	}
	b, a, c := rule(list[1], Correct), rule(list[0], Wrong), rule(list[2], Correct)
	equal(t, []any{b.Number, b.Rule, b.To}, []any{1, Hold, "0.5"})
	equal(t, []any{a.Number, a.Rule, a.To}, []any{2, Raise, "0.75"})
	equal(t, []any{c.Number, c.Rule, c.To, c.Batches}, []any{3, Hold, "0.75", []int{3}})
}

// A damaged audit is said to be one, whichever other one somebody works on, and
// nothing is decided without it.
func TestDamagedAudit(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	ruleset, first, _ := l.policed(p, "id,text\na,很慢\n")
	sets := map[string]refs.Ref{}
	for _, d := range []refs.Ref{first, l.data("id,text\nb,真慢\n"), l.data("id,text\nc,太慢\n")} {
		l.ran(ruleset, d)
		id, err := batchID(ruleset, d)
		must(t, err)
		sets[id] = d
	}
	order := slices.Sorted(keys(sets)) // in which they are read
	item := l.draws(ruleset, sets[order[0]]).Random[0]
	l.draws(ruleset, sets[order[1]])
	must(t, l.damage("coding/jia@synthetic/audits/"+order[1]+"/events.jsonl", func(s string) string { return strings.Replace(s, `"drawn"`, `"taken"`, 1) }, func() error {
		was := tree(t, l.dir)
		is(t, l.Look(jia, me, LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: sets[order[0]], Looked: Looked{Item: item, Outcome: Correct}}), refs.ErrDamaged)
		is(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, sets[order[2]]}), refs.ErrDamaged)
		equal(t, tree(t, l.dir), was)
		return nil
	}))
	l.draws(ruleset, sets[order[2]])
}

func TestPolicy(t *testing.T) {
	t.Parallel()
	for field, list := range map[string][]func(*Policy){
		"rate":             {func(p *Policy) { p.Rate = "0.05" }, func(p *Policy) { p.Rate = "" }, func(p *Policy) { p.Rate = "1/2" }, func(p *Policy) { p.Rate = "2" }, func(p *Policy) { p.Rate = "-0.5" }},
		"lower_to":         {func(p *Policy) { p.LowerTo = "0.09" }},
		"raise_to":         {func(p *Policy) { p.MaxRate, p.RaiseTo = "0.7", "0.8" }},
		"min_n":            {func(p *Policy) { p.MinN = 0 }},
		"clean_batches":    {func(p *Policy) { p.CleanBatches = 0 }},
		"max_error":        {func(p *Policy) { p.MaxError = "0" }, func(p *Policy) { p.MaxError = "1" }},
		"max_undetermined": {func(p *Policy) { p.MaxUndetermined = "x" }},
		"max_drift":        {func(p *Policy) { p.MaxDrift = "1e-3" }},
		"high_risk":        {func(p *Policy) { p.HighRisk = HighRisk{-1, 2} }, func(p *Policy) { p.HighRisk = HighRisk{3, 2} }},
	} {
		for _, change := range list {
			p := ordinary()
			change(&p)
			names(t, p.check(), field)
		}
	}
	good := ordinary()
	must(t, good.check())
}

func (l *lab) looks(ruleset, dataset refs.Ref, item, outcome string) error {
	l.t.Helper()
	a, err := l.Audit(l.study, me, ruleset, dataset)
	must(l.t, err)
	q := LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Looked: Looked{Item: item, Outcome: outcome, Reason: "看过原文"}}
	for _, x := range a.Items {
		if x.Item == item {
			q.Prev = x.Seq
		}
	}
	return l.Look(l.study, me, q)
}

// policed is a ruleset in force with a policy.
func (l *lab) policed(p Policy, table string) (ruleset, dataset, definition refs.Ref) {
	l.t.Helper()
	dataset, definition = l.data(table), l.define(tone())
	ruleset = l.set(definition, l.gives(definition, words("慢"), "slow"), l.gives(definition, Expr{All: []Expr{words("慢"), words("闪退")}}, "crash"))
	l.approves(asks(ruleset, dataset))
	_, err := l.SavePolicy(l.study, me, PolicyRequest{l.next(), 0, ruleset, p})
	must(l.t, err)
	return ruleset, dataset, definition
}

func (l *lab) draws(ruleset, dataset refs.Ref) *Audit {
	l.t.Helper()
	must(l.t, l.Draw(l.study, me, DrawRequest{l.next(), ruleset, dataset}))
	a, err := l.Audit(l.study, me, ruleset, dataset)
	must(l.t, err)
	return a
}

// A run is sampled once. Of the items that both lists have there is one judgment,
// and no label changes by any of it.
func TestAudit(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	l.seed = func() uint64 { return 1 }
	table := "id,text\n"
	for i := range 7 {
		table += "i" + strconv.Itoa(i) + ",第" + strconv.Itoa(i) + "次很慢\n"
	}
	table += "rare,很慢还闪退\nmiss,闪退\n"
	p := ordinary()
	p.HighRisk = HighRisk{3, 4}
	ruleset, dataset, definition := l.policed(p, table)
	is(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, dataset}), refs.ErrNotFound) // there is no run
	l.ran(ruleset, dataset)
	_, err := l.Audit(jia, me, ruleset, dataset)
	refusedFor(t, err, "not_drawn")
	refusedFor(t, l.Look(jia, me, LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Looked: Looked{Item: "x", Outcome: Correct}}), "not_drawn")

	// An assistant names two items, and the researcher accepts one of them.
	ids := l.items(dataset, "i0", "i3", "miss")
	g := coding.Excerpts{Study: jia, Dataset: dataset, Items: ids, Fields: []string{"text"}}
	flag := func(risks ...Risk) (refs.Object, error) {
		return l.Propose(jia, bot, g, ProposalRequest{RequestID: l.next(), Tool: FlagRisky, Dataset: dataset, Definition: definition, Ruleset: &ruleset, Risks: risks})
	}
	_, err = flag(Risk{ids[2], "只说闪退", "闪退"})
	refusedFor(t, err, "not_applied:"+ids[2])
	_, err = flag(Risk{ids[0], "语气不明", "没有这句"})
	names(t, err, "risks")
	_, err = flag(Risk{l.items(dataset, "i1")[0], "语气不明", "慢"})
	refusedFor(t, err, "not_granted")
	o, err := flag(Risk{ids[0], "语气不明", "很慢"}, Risk{ids[1], "可能是反话", "第3次"})
	must(t, err)
	must(t, l.Review(jia, me, ReviewRequest{l.next(), o.Ref, ids[1:2], "值得看"}))

	labels := tree(t, l.dir)["coding/jia@synthetic/datasets/"+dataset.ID+"/events.jsonl"]
	a := l.draws(ruleset, dataset)
	equal(t, []any{a.Number, a.Hits, len(a.Random), a.Rate, a.Seed, a.State}, []any{1, 8, 4, "0.5", "1", Pending})
	equal(t, []any{a.High[0].By, a.High[0].Item, a.High[0].Reason, a.High[0].Suggestion}, []any{"assistant", ids[1], "可能是反话", o.Ref})
	equal(t, []any{a.High[1].By, l.short(dataset, a.High[1].Item), a.High[1].Reason, a.High[2].By, a.High[2].Reason}, []any{"core", "rare", "rare:crash", "core", "rare:slow"})
	refusedFor(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, dataset}), "already_drawn")

	both := slices.IndexFunc(a.High, func(x Picked) bool { return slices.Contains(a.Random, x.Item) })
	if both < 0 || len(a.Items) >= len(a.Random)+len(a.High) {
		t.Fatal("this seed has no item in both lists", a.Random, a.High)
	}
	outside := ""
	for _, name := range strings.Fields("i0 i1 i2 i3 i4 i5 i6") {
		if item := l.items(dataset, name)[0]; !slices.ContainsFunc(a.Items, func(s Sampled) bool { return s.Item == item }) {
			outside = item
		}
	}
	refusedFor(t, l.looks(ruleset, dataset, outside, Correct), "not_in_sample")
	item := a.High[both].Item
	names(t, l.looks(ruleset, dataset, item, "fine"), "outcome")
	refusedFor(t, l.Look(jia, me, LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Looked: Looked{Item: item, Outcome: Wrong}}), "reason_missing")
	must(t, l.looks(ruleset, dataset, item, Wrong))
	is(t, l.Look(jia, me, LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: dataset, Looked: Looked{Item: item, Outcome: Correct}}), refs.ErrConflict)
	must(t, l.looks(ruleset, dataset, item, Correct)) // somebody looks again, before it counts
	a, err = l.Audit(jia, me, ruleset, dataset)
	must(t, err)
	equal(t, []any{a.Tally, a.Risky}, []any{Tally{4, 1, 0, 0, 3}, Tally{3, 1, 0, 0, 2}})

	for _, i := range a.Random {
		if i != item {
			must(t, l.looks(ruleset, dataset, i, Correct))
		}
	}
	a, err = l.Audit(jia, me, ruleset, dataset)
	must(t, err)
	equal(t, []any{a.State, a.Ruling.Rule, a.Ruling.From, a.Ruling.To, a.Ruling.Reason, *a.Ruling.Value, a.Ruling.Number, a.Risky.Waiting > 0}, []any{Complete, Hold, "0.5", "0.5", "few_clean_batches", "0", 1, true})
	refusedFor(t, l.looks(ruleset, dataset, a.Random[0], Wrong), "already_ruled")
	for _, h := range a.High { // a risky one can wait, and changes no rate
		if !slices.Contains(a.Random, h.Item) {
			must(t, l.looks(ruleset, dataset, h.Item, Wrong))
		}
	}
	a, err = l.Audit(jia, me, ruleset, dataset)
	must(t, err)
	equal(t, []any{a.Ruling.Number, a.Tally.Errors, a.Risky.Waiting}, []any{1, 0, 0})

	now := tree(t, l.dir)["coding/jia@synthetic/datasets/"+dataset.ID+"/events.jsonl"]
	if rest := strings.TrimPrefix(now, labels); strings.Contains(rest, `"judged"`) || strings.Contains(rest, `"rule_applied"`) {
		t.Fatal(rest)
	}
}

// The rate goes down after clean batches and up when the hits come from elsewhere,
// each time with the numbers that it rests on.
func TestAuditSeries(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.MaxError, p.MinN = "0.4", 1
	table := func(language string, n int) string {
		out := "id,text,language\n"
		for i := range n {
			out += "i" + strconv.Itoa(i) + ",很慢" + strconv.Itoa(*l.calls) + "," + language + "\n"
		}
		return out
	}
	ruleset, first, _ := l.policed(p, table("zh", 8))
	source := l.item(first, "i0").Source
	step := func(dataset refs.Ref, outcome string) *Ruling {
		l.ran(ruleset, dataset)
		for _, item := range l.draws(ruleset, dataset).Random {
			must(t, l.looks(ruleset, dataset, item, outcome))
		}
		a, err := l.Audit(jia, me, ruleset, dataset)
		must(t, err)
		return a.Ruling
	}
	more := func(language string, n int) refs.Ref { return l.from(source, table(language, n)) }
	r := step(first, Correct)
	equal(t, []any{r.Rule, r.N, r.Drift.Value}, []any{Hold, 4, "0"})
	r = step(more("zh", 8), Correct)
	equal(t, []any{r.Rule, r.From, r.To, r.Reason, r.Batches, r.Threshold, share(*r.Upper).Cmp(share("0.4")) < 0}, []any{Lower, "0.5", "0.2", "upper_bound", []int{1, 2}, "0.4", true})
	r = step(more("en", 5), Correct)
	equal(t, []any{r.Rule, r.N, r.From, r.To, r.HighTo, r.Reason, r.Value, r.Threshold, r.Drift.By}, []any{Raise, 1, "0.2", "0.75", 2, "drift", "1", "0.5", "language"})
	r = step(more("zh", 4), Wrong)
	equal(t, []any{r.Rule, r.N, r.From, r.To, r.Reason, r.Value, r.Threshold}, []any{Raise, 3, "0.75", "0.75", "error_rate", "1", "0.4"})

	// Nothing was labelled, so there is nothing to look at and nothing changes.
	empty := l.from(source, "id,text,language\na,好,zh\n")
	l.ran(ruleset, empty)
	a := l.draws(ruleset, empty)
	equal(t, []any{a.State, a.Ruling.Rule, a.Ruling.To, a.Hits, a.Ruling.HighTo}, []any{Empty, Hold, "0.75", 0, 2})
	_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 1, ruleset, p})
	must(t, err)
	last := more("zh", 4)
	l.ran(ruleset, last)
	equal(t, l.draws(ruleset, last).Rate, "0.5") // another policy begins with its own rate
}

func TestRechecks(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate, p.RaiseTo = "1", "1"
	dataset, definition := l.data("id,text\na,慢工出细活\nb,慢死了\nc,卡住了\nd,又慢又卡\n"), l.define(tone())
	next := l.data("id,text\ne,慢工\nf,卡\n")
	rule := l.rule(wording(definition, words("慢", "卡"), "slow"))
	ruleset := l.set(definition, labelling(rule))
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	l.ran(ruleset, next)
	_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, ruleset, p})
	must(t, err)
	wrong := l.items(dataset, "a")[0]
	open := func(same string) (*Rechecked, error) {
		id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), ruleset, dataset, wrong, same, "成语"})
		if err != nil {
			return nil, err
		}
		return l.Rechecked(jia, me, id)
	}
	_, err = open(SameRule)
	refusedFor(t, err, "no_error_found")
	l.draws(ruleset, dataset)
	must(t, l.looks(ruleset, dataset, l.items(dataset, "b")[0], Correct))
	_, err = open(SameRule)
	refusedFor(t, err, "no_error_found")
	must(t, l.looks(ruleset, dataset, wrong, Wrong))
	_, err = open("text")
	names(t, err, "same")
	_, err = open(SameTemplate)
	refusedFor(t, err, "no_template") // nobody looked for any

	list := func(x *Rechecked) string {
		out := []string{}
		for _, c := range x.Items {
			out = append(out, l.short(c.Dataset, c.Item))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	was := tree(t, l.dir)
	x, err := open(SameRule)
	must(t, err)
	equal(t, list(x), "a b c d e f")
	x, err = open(SameClause) // only those with the word that was wrong
	must(t, err)
	equal(t, []any{list(x), x.Left, x.Applied}, []any{"a b d e", 4, false})

	judge := func(place, prev int, labels coding.Labels, why string) error {
		return l.Rejudge(jia, me, RejudgeRequest{l.next(), x.ID, Rejudged{place, prev, labels, why, "重新看过"}})
	}
	back := func(sha string) error { return l.WriteBack(jia, me, WriteBackRequest{l.next(), x.ID, sha}) }
	refusedFor(t, back(x.CopySHA256), "not_all_judged")
	for i, c := range x.Items {
		if name := l.short(c.Dataset, c.Item); name == "a" || name == "e" {
			must(t, judge(i+1, 0, coding.Labels{}, ""))
		} else {
			must(t, judge(i+1, 0, c.Labels, ""))
		}
	}
	names(t, judge(9, 0, coding.Labels{}, ""), "place")
	names(t, judge(1, x.Seqs[0]+2, coding.Labels{}, "也写了理由"), "labels")
	refusedFor(t, judge(1, 2, coding.Labels{{Label: "fast", Count: 1}}, ""), "unknown_label:fast")
	is(t, judge(1, 0, coding.Labels{}, ""), refs.ErrConflict)
	// All of this happened in the copy.
	for name, b := range tree(t, l.dir) {
		if strings.HasSuffix(name, "events.jsonl") && strings.Contains(name, "/datasets/") && b != was[name] {
			if rest := strings.TrimPrefix(b, was[name]); strings.Contains(rest, `"judged"`) {
				t.Fatal(rest)
			}
		}
	}
	old := x.CopySHA256
	x, err = l.Rechecked(jia, me, x.ID)
	must(t, err)
	is(t, back(old), refs.ErrConflict) // that was before the judgments

	// One of them has changed meanwhile, and one was locked: neither goes, nor any
	// of the others.
	l.act(dataset, definition, coding.LockedEvent, "b", "核对过")
	l.judge(next, definition, "e", "negative")
	err = back(x.CopySHA256)
	var stale *coding.Stale
	if !errors.As(err, &stale) || len(stale.Latest) != 2 {
		t.Fatal(err)
	}
	equal(t, l.state(dataset, definition, "a").Rule, ruleset)

	x, err = open(SameClause)
	must(t, err)
	equal(t, list(x), "a b d e")
	for i, c := range x.Items {
		must(t, judge(i+1, 0, c.Labels, ""))
	}
	x, err = l.Rechecked(jia, me, x.ID)
	must(t, err)
	if err = back(x.CopySHA256); !errors.As(err, &stale) || len(stale.Latest) != 1 { // still locked
		t.Fatal(err)
	}
	l.act(dataset, definition, coding.UnlockedEvent, "b", "可以改")
	x, err = open(SameClause)
	must(t, err)
	for i, c := range x.Items {
		if l.short(c.Dataset, c.Item) == "a" {
			must(t, judge(i+1, 0, nil, "看不出"))
		} else {
			must(t, judge(i+1, 0, c.Labels, ""))
		}
	}
	x, err = l.Rechecked(jia, me, x.ID)
	must(t, err)
	must(t, back(x.CopySHA256))
	s := l.state(dataset, definition, "a")
	equal(t, []any{s.Status, s.Rule, l.state(dataset, definition, "d").Rule, l.state(next, definition, "e").Labels.IDs()}, []any{coding.Undetermined, nil, nil, []string{"negative"}})
	equal(t, l.state(next, definition, "f").Rule, ruleset)
	refusedFor(t, back(x.CopySHA256), "already_applied")
	refusedFor(t, judge(1, x.Seqs[0], coding.Labels{}, ""), "already_applied")
}

// What a step gave and which part of its condition held is what the run wrote down.
// Neither can be told from the item later, since other steps gave it labels too.
func TestSameClause(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	dataset, definition := l.data("id,text\na,慢\nb,又慢\nc,快\n"), l.define(tone())
	ruleset := l.set(definition, l.gives(definition, words("慢"), "slow"), l.gives(definition, Expr{Any: []Expr{{Label: "slow"}, words("快")}}, "negative"))
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, ruleset, p})
	must(t, err)
	l.draws(ruleset, dataset)
	wrong := l.items(dataset, "a")[0]
	must(t, l.looks(ruleset, dataset, wrong, Wrong))
	open := func() *Rechecked {
		id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), ruleset, dataset, wrong, SameClause, "x"})
		must(t, err)
		x, err := l.Rechecked(jia, me, id)
		must(t, err)
		return x
	}
	x := open()
	equal(t, l.short(dataset, x.Items[0].Item, x.Items[1].Item), "a b")
	equal(t, len(x.Items), 2)

	// Whatever becomes of an item, the queue has what the run gave it, and what it is
	// now beside that.
	l.act(dataset, definition, coding.ReturnedEvent, "b", "再看")
	list, err := l.Queue(jia, me, ruleset, dataset, Applied)
	must(t, err)
	b := list[slices.IndexFunc(list, func(q Queued) bool { return l.short(dataset, q.Item) == "b" })]
	equal(t, []any{b.Labels.IDs(), b.Rules, b.Now.Status, b.Now.Labels, b.Now.Reason}, []any{[]string{"negative", "slow"}, []refs.Ref{*l.rules(ruleset)[0], *l.rules(ruleset)[1]}, coding.Returned, coding.Labels(nil), "再看"})
	a, err := l.Audit(jia, me, ruleset, dataset)
	must(t, err)
	for _, s := range a.Items {
		equal(t, len(s.Labels) > 0, true)
	}
	equal(t, len(open().Items), 2) // and it is still one that the mistake reached
}

// Items share a part of a condition if it made the whole one hold for both of them.
func TestPartsThatHeld(t *testing.T) {
	t.Parallel()
	one, slow, fast := field("score", "1"), words("慢"), words("快")
	branch := Expr{Any: []Expr{{All: []Expr{words("慢", "卡"), one}}, fast}}
	for _, c := range []struct {
		text, score string
		expr        Expr
		want        string
	}{
		{"慢", "1", slow, "/"},
		{"快", "1", slow, ""},
		{"慢", "1", Expr{All: []Expr{slow, one}}, "/all0 /all1"},
		{"慢", "2", Expr{All: []Expr{slow, one}}, ""},
		{"慢又卡", "1", words("慢", "卡", "快"), "/any0 /any1"},
		{"慢", "1", branch, "/any0/all0/any0 /any0/all1"},
		{"慢但快", "2", branch, "/any1"}, // what is in the branch that failed did nothing
		{"慢但快", "", branch, "/any1"},  // nor in one that nobody can tell
		{"慢但快", "1", branch, "/any0/all0/any0 /any0/all1 /any1"},
		{"慢", "1", not(Expr{Any: []Expr{fast, words("卡")}}), "/"}, // it holds as a whole, as nothing inside does
		{"慢", "1", Expr{All: []Expr{slow, not(fast)}}, "/all0 /all1"},
		{"慢", "1", Expr{Any: []Expr{not(slow), one}}, "/any1"},
		{"慢", "1", Expr{All: []Expr{{Any: []Expr{slow, fast}}, one}}, "/all0/any0 /all1"},
	} {
		p, err := c.expr.probe()
		must(t, err)
		var out Finding
		x := subject{Item: &coding.Item{Text: c.text, Values: map[string]rawdata.Value{"score": {Raw: c.score}}}}
		p.find(x, &out)
		equal(t, []string{c.text, c.score, jsonOf(c.expr), strings.Join(out.Parts, " ")}, []string{c.text, c.score, jsonOf(c.expr), c.want})
	}

	// So the copy has what a mistake in that part reached, and nothing else.
	for name, c := range map[string]struct {
		expr               Expr
		table, wrong, want string
	}{
		"all of them":            {Expr{All: []Expr{slow, one}}, "id,text,score\na,慢,1\nb,又慢,1\nc,慢,2\n", "a", "a b"},
		"the branch that held":   {branch, "id,text,score\nboth,慢但快,2\nfast,快,2\nslow,慢,1\n", "both", "both fast"},
		"the other one":          {branch, "id,text,score\nboth,慢但快,2\nfast,快,2\nslow,慢,1\nstuck,卡,1\n", "slow", "slow stuck"},
		"none that nobody tells": {branch, "id,text,score\nboth,慢但快,\nfast,快,2\nslow,慢,1\n", "both", "both fast"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := fresh(t)
			p := ordinary()
			p.Rate = "1"
			dataset, definition := l.data(c.table), l.define(tone())
			ruleset := l.set(definition, l.gives(definition, c.expr, "slow"))
			l.approves(asks(ruleset, dataset))
			l.ran(ruleset, dataset)
			_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, ruleset, p})
			must(t, err)
			l.draws(ruleset, dataset)
			item := l.items(dataset, c.wrong)[0]
			must(t, l.looks(ruleset, dataset, item, Wrong))
			id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), ruleset, dataset, item, SameClause, "x"})
			must(t, err)
			x, err := l.Rechecked(jia, me, id)
			must(t, err)
			got := []string{}
			for _, i := range x.Items {
				got = append(got, i.Item)
			}
			equal(t, l.short(dataset, got...), c.want)
		})
	}
}

// Only what a ruleset has labelled is in a sample, in a copy to judge anew, or named
// as risky. So whoever hears that an item is there knows it, and also whoever hears
// that it is not.
func TestSampledIsSeen(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	ruleset, first, definition := l.policed(p, "id,text\nz,别的\n")
	other := l.set(definition, l.gives(definition, words("慢"), "negative"))
	l.approves(asks(other, first))
	look := func(d refs.Ref, name, outcome string) error {
		return l.Look(jia, me, LookRequest{RequestID: l.next(), Ruleset: ruleset, Dataset: d, Looked: Looked{Item: l.items(d, name)[0], Outcome: outcome, Reason: "x"}})
	}
	copied := func(d refs.Ref) (id, sha string) {
		must(t, look(d, "a", Wrong))
		id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), ruleset, d, l.items(d, "a")[0], SameRule, "x"})
		must(t, err)
		n := 0 // nobody is shown the copy
		l.read(func(r *Reader) error { x, err := r.recheck(id); n = len(x.Items); return err })
		for i := range n {
			must(t, l.Rejudge(jia, me, RejudgeRequest{l.next(), id, Rejudged{i + 1, 0, coding.Labels{}, "", "x"}}))
		}
		l.read(func(r *Reader) error { x, err := r.recheck(id); sha = x.CopySHA256; return err })
		return id, sha
	}
	given := func(out any, err error) any { must(t, err); return out }
	var proposal refs.Ref
	for name, c := range map[string]struct {
		show       func(refs.Ref) any
		names, all string
	}{
		"sample":            {func(d refs.Ref) any { return given(l.Audit(jia, me, ruleset, d)) }, "a b", "A:a A:b"},
		"one of the sample": {func(d refs.Ref) any { must(t, look(d, "a", Correct)); return nil }, "", "A:a"},
		"one that is not": {func(d refs.Ref) any {
			err := look(d, "c", Correct)
			refusedFor(t, err, "not_in_sample")
			return err
		}, "", "A:c"},
		"one again": {func(d refs.Ref) any {
			must(t, look(d, "a", Correct))
			err := look(d, "b", Correct)
			must(t, err)
			refusedFor(t, look(d, "a", Correct), "already_ruled")
			return nil
		}, "", "A:a A:b"},
		"a copy": {func(d refs.Ref) any {
			l.ran(other, d)
			id, _ := copied(d)
			return given(l.Rechecked(jia, me, id))
		}, "a b", "A:a A:b B:a B:b"},
		"an outdated copy": {func(d refs.Ref) any {
			id, sha := copied(d)
			l.ran(other, d)
			err := l.WriteBack(jia, me, WriteBackRequest{l.next(), id, sha})
			is(t, err, refs.ErrConflict)
			return err
		}, "a b", "A:a B:a B:b"},
		"risky items": {func(d refs.Ref) any {
			a := l.items(d, "a")
			o, err := l.Propose(jia, bot, coding.Excerpts{Study: jia, Dataset: d, Items: a, Fields: []string{"text"}},
				ProposalRequest{RequestID: l.next(), Tool: FlagRisky, Dataset: d, Definition: definition, Ruleset: &ruleset, Risks: []Risk{{a[0], "x", "慢"}}})
			must(t, err)
			proposal = o.Ref
			return given(l.Suggested(jia, me, o.Ref))
		}, "a", "A:a C:a"},
	} {
		d := l.data("id,text\na,慢\nb,又慢\nc,好\n")
		l.ran(ruleset, d)
		must(t, l.Draw(jia, me, DrawRequest{l.next(), ruleset, d}))
		equal(t, []string{name, l.noted(d)}, []string{name, ""})
		out := c.show(d)
		equal(t, []string{name, l.mentioned(d, out), l.seenOf(d, ruleset, other, proposal)}, []string{name, c.names, c.all})
	}
}

// WriteBack is one event for each dataset, also where an item was labelled under
// two definitions.
func TestWriteBack(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	p := ordinary()
	p.Rate = "1"
	dataset, definition := l.data("id,text\na,慢\nb,又慢\n"), l.define(tone())
	next, more := l.define(tone()), l.data("id,text\nc,很慢\n")
	rule := l.rule(wording(definition, words("慢"), "slow"))
	one, two := l.set(definition, labelling(rule)), l.set(definition, labelling(rule), drops(words("没有")))
	q := asks(two, dataset)
	q.Mapping = here(definition, next)
	l.approves(asks(one, dataset))
	l.approves(q)
	l.ran(one, dataset)
	l.ran(one, more)
	l.ran(two, dataset)
	_, err := l.SavePolicy(jia, me, PolicyRequest{l.next(), 0, one, p})
	must(t, err)
	l.draws(one, dataset)
	wrong := l.items(dataset, "a")[0]
	must(t, l.looks(one, dataset, wrong, Wrong))
	open := func() *Rechecked {
		id, err := l.OpenRecheck(jia, me, RecheckRequest{l.next(), one, dataset, wrong, SameRule, "x"})
		must(t, err)
		x, err := l.Rechecked(jia, me, id)
		must(t, err)
		for _, p := range x.Datasets {
			equal(t, []int{p.Left, p.Seq}, []int{p.Items, 0})
		}
		for i := range x.Items {
			must(t, l.Rejudge(jia, me, RejudgeRequest{l.next(), id, Rejudged{i + 1, 0, coding.Labels{}, "", "x"}}))
		}
		x, err = l.Rechecked(jia, me, id)
		must(t, err)
		return x
	}
	ends := func() []int {
		out := []int{}
		l.read(func(r *Reader) error {
			for _, d := range []refs.Ref{dataset, more} {
				g, err := r.Log(d)
				must(t, err)
				out = append(out, g.Last)
			}
			return nil
		})
		return out
	}
	portions := func(x *Rechecked) map[string][]int {
		out := map[string][]int{}
		for _, p := range x.Datasets {
			out[p.Dataset.ID] = []int{p.Items, p.Left, p.Seq}
		}
		return out
	}

	// One item that is locked under one of the definitions keeps everything back, in
	// the other dataset as well.
	x := open()
	equal(t, []any{len(x.Items), portions(x)}, []any{5, map[string][]int{dataset.ID: {4, 0, 0}, more.ID: {1, 0, 0}}})
	l.act(dataset, next, coding.LockedEvent, "b", "核对过")
	was := ends()
	err = l.WriteBack(jia, me, WriteBackRequest{l.next(), x.ID, x.CopySHA256})
	var stale *coding.Stale
	if !errors.As(err, &stale) || len(stale.Latest) != 1 || stale.Latest[0].Definition != next {
		t.Fatal(err)
	}
	equal(t, ends(), was)
	l.act(dataset, next, coding.UnlockedEvent, "b", "可以改")

	x = open()
	was = ends()
	must(t, l.WriteBack(jia, me, WriteBackRequest{l.next(), x.ID, x.CopySHA256}))
	now := ends()
	equal(t, now, []int{was[0] + 1, was[1] + 1})
	x, err = l.Rechecked(jia, me, x.ID)
	must(t, err)
	equal(t, []any{x.Applied, portions(x)}, []any{true, map[string][]int{dataset.ID: {4, 0, now[0]}, more.ID: {1, 0, now[1]}}})
	for _, d := range []refs.Ref{definition, next} {
		for _, name := range []string{"a", "b"} {
			s := l.state(dataset, d, name)
			equal(t, []any{s.Seq, s.Rule, len(s.Labels)}, []any{now[0], nil, 0})
		}
	}
}

// rules lists those of a ruleset in the order of its steps.
func (l *lab) rules(ruleset refs.Ref) (out []*refs.Ref) {
	l.t.Helper()
	l.read(func(r *Reader) error {
		set, err := load[Ruleset](r, "ruleset", ruleset)
		for _, s := range set.Steps {
			if s.Rule != nil {
				out = append(out, s.Rule)
			}
		}
		return err
	})
	return out
}

// Risky items are picked in a fixed order. A suggestion that nobody opened is not
// used: that an item is picked would tell about it.
func TestRiskyOrder(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	dataset := l.data("id,text,score\nnear,很慢,1\nnear,很慢,2\nlow,真慢,1\nlower,又慢,1\nhidden,更慢,1\nrare,慢到闪退,1\nplain,还是慢,1\n")
	definition := l.define(tone())
	suggest := func(name, confidence string) refs.Ref {
		items := l.items(dataset, name)
		o, err := l.Coding.Submit(jia, bot, coding.Excerpts{Study: jia, Dataset: dataset, Items: items, Fields: []string{"text"}},
			coding.SuggestionRequest{RequestID: l.next(), Tool: coding.SuggestLabel, Dataset: dataset, Definition: definition,
				Proposals: []coding.Proposal{{Item: items[0], Labels: l.says(dataset, name, "slow"), Confidence: confidence, Reason: "说慢", Quote: "慢"}}})
		must(t, err)
		return o.Ref
	}
	for name, confidence := range map[string]string{"low": "0.6", "lower": "0.35"} {
		x := suggest(name, confidence)
		set := l.first(dataset, definition, name)
		_, err := l.Coding.Open(jia, me, coding.OpenRequest{RequestID: l.next(), Set: &set, Suggestion: x, Item: l.items(dataset, name)[0]})
		must(t, err)
	}
	suggest("hidden", "0.1")
	ruleset := l.set(definition, l.gives(definition, Expr{All: []Expr{words("慢"), field("score", "1")}}, "slow"), l.gives(definition, words("闪退"), "crash"))
	l.approves(asks(ruleset, dataset))
	l.ran(ruleset, dataset)
	l.read(func(r *Reader) error {
		_, b, err := r.batch(ruleset, dataset)
		must(t, err)
		list, err := r.risky(b, 5)
		got := []string{}
		for _, x := range list {
			got = append(got, l.short(dataset, x.Item)+" "+x.Reason)
		}
		equal(t, got[:4], []string{"near near", "lower low_confidence:0.35", "low low_confidence:0.6", "rare rare:crash"})
		if len(got) != 5 || slices.ContainsFunc(list, func(x Picked) bool { return x.By != "core" }) || strings.Contains(strings.Join(got, " "), "0.1") {
			t.Fatal(got)
		}
		return err
	})
}

// first makes a set that shows the suggestions before the judgment.
func (l *lab) first(dataset, definition refs.Ref, name string) refs.Ref {
	l.t.Helper()
	o, err := l.Coding.SaveSet(l.study, me, coding.SetRequest{Head: l.head("", 0), Role: coding.Dev, Dataset: dataset, Selection: coding.Selection{Purposive: l.items(dataset, name)}})
	must(l.t, err)
	set, last := l.opened(o.Ref), 0
	l.read(func(r *Reader) error {
		p, err := r.Progress(set, definition)
		if err == nil {
			last = p.LastSeq
		}
		return err
	})
	must(l.t, l.Coding.SetMode(l.study, me, coding.ModeRequest{RequestID: l.next(), Set: set, LastSeq: last, Mode: coding.Mode{Mode: coding.SuggestionFirst, GroupSize: 10, Review: coding.PerGroup}}))
	return set
}
