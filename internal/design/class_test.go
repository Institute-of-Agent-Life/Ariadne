package design

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// checker runs a script on the calculations of the sample, which were written
// apart from this package.
func checker(t testing.TB, script string, out any) {
	t.Helper()
	dir, err := filepath.Abs(examples)
	must(t, err)
	c := exec.Command("/usr/bin/python3", "-I", "-c", "import json,sys,itertools\nsys.path.insert(0,sys.argv[1]); sys.dont_write_bytecode = True\nimport design,simulate\n"+script, dir)
	c.Stderr = os.Stderr
	b, err := c.Output()
	must(t, err)
	must(t, json.Unmarshal(b, out))
}

// Two and three mechanisms, every expectation of two observations and every
// result. Bit k of a number says that result k names the mechanism.
func TestJudgeAgreesWithChecker(t *testing.T) {
	t.Parallel()
	var want map[string][]int
	checker(t, `
design.proof = lambda data: dict(distinguishable=True)
symbols = ["+","-","0","unspecified"]
value = {"+":3,"-":-3,"0":0,"?":.5}
results = list(itertools.product("+-0?",repeat=2))
out = {}
for models in ("ab","abc"):
    out[models] = []
    for flat in itertools.product(symbols,repeat=2*len(models)):
        rows = [dict(observation=o,item=o,expected=dict(zip(models,flat[i::2])),alpha=.05,equivalence=[-1,1],direction="two_sided") for i,o in enumerate("xy")]
        keys = [r["observation"] for r in design.evidence(rows)[0]]
        for m in models:
            right = 0
            if keys:
                reports = [[value[s[ord(k)-ord("x")]] for k in keys]+[1<<i] for i,s in enumerate(results)]
                right = simulate.distinguish(dict(terms=keys,reports=reports,mechanism=m,se=.4),dict(design=dict(predictions=rows)),.05,.5)["right"]
            out[models].append(right)
print(json.dumps(out))`, &want)
	symbols, results := []string{"+", "-", "0", Unspecified}, []string{"+", "-", "0", "?"}
	for models, masks := range want {
		names, at := strings.Split(models, ""), 0
		for code := range 1 << (4 * len(names)) {
			r := Reading{Distinguishable: true}
			for i, o := range []string{"x", "y"} {
				e := map[string]string{}
				for k, m := range names {
					e[m] = symbols[code>>(2*(2*len(names)-1-2*k-i))&3]
				}
				kind, meaning := classify(e)
				r.Observations = append(r.Observations, Observation{Members: []string{o}, Kind: kind, Expected: e, Results: meaning})
			}
			got := map[string]int{}
			for k := range 16 {
				got[r.Judge(map[string]string{"x": results[k/4], "y": results[k%4]})] += 1 << k
			}
			for _, m := range names {
				if got[m] != masks[at] {
					t.Fatalf("%s named by %016b, the checker says %016b: %v", m, got[m], masks[at], r.Observations)
				}
				at++
			}
		}
		if at != len(masks) {
			t.Fatal(at, len(masks))
		}
	}
}

// A rule can give a sign or it cannot, whatever is expected of it.
func TestRuleGivesTheSign(t *testing.T) {
	t.Parallel()
	var want map[string]string
	checker(t, `
out = {}
for d in ("two_sided","positive","negative","zero"):
    for limits in (None,[-1,1]):
        out[d+str(limits is not None)] = "".join(sorted({simulate.classify(v/4,.4,.05,limits,direction=d) for v in range(-20,21)}))
print(json.dumps(out))`, &want)
	if len(want) != 8 {
		t.Fatal(want)
	}
	for _, direction := range []string{"two_sided", "positive", "negative", "zero"} {
		for _, limits := range []*[2]json.Number{nil, {"-1", "1"}} {
			rule := SignRule{"x", direction, limits, ptr(json.Number("0.05"))}
			gives := want[direction+map[bool]string{true: "True", false: "False"}[limits != nil]]
			for _, sign := range Signs {
				if got := rule.sorts(map[string]string{"warm": sign, "skill": Unspecified}); got != strings.Contains(gives, sign) {
					t.Errorf("%s %v %s: %v, the checker gives %q", direction, limits, sign, got, gives)
				}
			}
		}
	}

	l, p := speed(t)
	bounds := &[2]json.Number{"-1", "1"}
	for name, c := range map[string]struct {
		direction   string
		limits      *[2]json.Number
		warm, skill string
		ok          bool
	}{
		"minus of a positive test":  {"positive", nil, "+", "-", false},
		"plus of a negative test":   {"negative", nil, "+", "-", false},
		"plus or zero, positive":    {"positive", bounds, "+", "0", true},
		"minus or zero, negative":   {"negative", bounds, "0", "-", true},
		"minus or zero, positive":   {"positive", bounds, "0", "-", false},
		"both sides, two-sided":     {"two_sided", nil, "+", "-", true},
		"zero without any bounds":   {"positive", nil, "+", "0", false},
		"both sides, around a zero": {"zero", bounds, "+", "-", true},
	} {
		q := p
		q.Predictions = slices.Clone(p.Predictions)
		x := &q.Predictions[0]
		x.Direction, x.Equivalence, x.Expected = c.direction, c.limits, map[string]string{"warm": c.warm, "skill": c.skill}
		got := l.page(q).Predictions
		if fits := got.Judge(map[string]string{"unique": c.warm, "second": "-"}) == "warm"; got.Distinguishable != c.ok || fits != c.ok {
			t.Errorf("%s: distinguishable %v, judged %v, %v", name, got.Distinguishable, fits, codes(got.Missing))
		}
	}
}

// Text that differs only in space or case is the same text, and blank text is
// none. Neither proves that two things differ.
func TestSpellingProvesNothing(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	fits := map[string]string{"unique": "+", "second": "-"}
	told := func(name string, p Plan, want bool, reason string) {
		t.Helper()
		x := l.page(p)
		if got := x.Predictions; got.Distinguishable != want || (got.Judge(fits) == "warm") != want || !want && !slices.Contains(codes(got.Missing), reason) {
			t.Errorf("%s: %v %v", name, got.Distinguishable, codes(got.Missing))
		}
		if reason == "single_correlation" && p.Factors[0].Kind == Manipulated && len(x.Layout.Remaining) > 0 {
			t.Errorf("%s: the page still offers %v", name, x.Layout.Remaining)
		}
	}
	timed := func(a, b string) Plan {
		q := p
		q.Factors, q.Predictions = slices.Clone(p.Factors), slices.Clone(p.Predictions)
		q.Factors[0].Kind = Measured
		q.Predictions[0].Occasion, q.Predictions[1].Occasion = a, b
		return q
	}
	told("two days", timed("day 1", "day 2"), true, "")
	told("an accent", timed("de", "dé"), true, "")
	told("a combining accent", timed("de", "de\u0301"), true, "")
	for _, x := range [][2]string{{"day 1", "day 1 "}, {"day 1", "Day  1"}, {"day 1", " "}, {"\t", "day 1"}, {" ", "\t"}, {"day 1", "\u200b"}, {"day 1", "day\u00a01"}, {"day 1", "day 1\u034f"}, {"day 1", "day\ufe0f 1"}, {"day 1", "\U000e0100"}, {"day 1", "\u3164day 1"}} {
		told(fmt.Sprintf("%q", x), timed(x[0], x[1]), false, "single_correlation")
	}

	operated := func(a, b string, change ...func(*Plan)) Plan {
		q := p
		q.Factors = slices.Clone(p.Factors)
		q.Factors[0].Levels = slices.Clone(p.Factors[0].Levels)
		q.Factors[0].Levels[0].Operation, q.Factors[0].Levels[1].Operation = a, b
		for _, f := range change {
			f(&q)
		}
		return q
	}
	bare := func(p *Plan) { p.Material = nil }
	told("two operations", operated("5 days", "1 day", bare), true, "")
	for _, x := range [][2]string{{"", ""}, {" ", ""}, {"5 days", ""}, {"5 days", " 5  Days"}, {"5 days", "5 days\ufe0f"}, {"5 days", "\u034f"}} {
		told(fmt.Sprintf("operations %q", x), operated(x[0], x[1], bare), false, "single_correlation")
		told(fmt.Sprintf("operations %q and one material", x), operated(x[0], x[1]), false, "single_correlation")
	}
	// Groups that read different texts do receive different things.
	write := func(id string, change func(*MaterialRequest)) *refs.Ref {
		q := wording(t)
		q.Head = l.head(id, 0)
		change(&q)
		o, err := l.SaveMaterial(study, me, q)
		must(t, err)
		return &o.Ref
	}
	given := func(m *refs.Ref) func(*Plan) {
		return func(p *Plan) { p.Cells = []Cell{{Levels: map[string]string{"speed": "fast"}, Material: m}} }
	}
	told("another material", operated("", "", given(write("other", func(q *MaterialRequest) { q.Versions[0].Text += "謝謝。" }))), true, "")
	told("the same texts elsewhere", operated("", "", given(write("copy", func(q *MaterialRequest) {
		q.Versions[0].ID, q.Versions[0].Text, q.Tones = "renamed", q.Versions[0].Text+" ", nil
		slices.Reverse(q.Versions)
	}))), false, "single_correlation")

	// Copies of a text add nothing to what a group reads.
	copies := func(id string, texts ...string) *refs.Ref {
		return write(id, func(q *MaterialRequest) {
			q.Versions, q.Tones = nil, nil
			for i, text := range texts {
				q.Versions = append(q.Versions, Version{ID: fmt.Sprint(id, i), Text: text})
			}
		})
	}
	reads := func(slow, fast *refs.Ref) Plan {
		return operated("read it", "read it", func(p *Plan) { p.Material = slow }, given(fast))
	}
	two, three := copies("two", "請閱讀。", "請閱讀。"), copies("three", "請閱讀。", "請閱讀。", " 請閱讀\u034f。")
	told("two copies and three", reads(two, three), false, "single_correlation")
	told("one version again", reads(copies("pair", "甲。", "乙。"), copies("again", "乙。", "甲。", "乙。")), false, "single_correlation")
	told("one more text", reads(two, copies("more", "請閱讀。", "請快點閱讀。")), true, "")
	// Without the material of one group, nobody knows whether it reads the same.
	lone := reads(nil, three)
	told("one material missing", lone, false, "single_correlation")
	told("one material missing, named", lone, false, "material_unknown")
	equal(t, l.page(lone).Layout.Unknown, []Simple{{"speed", [2]string{"slow", "fast"}}})
	told("one material missing, two operations", operated("5 days", "1 day", bare, given(three)), true, "")
	for name, p := range map[string]Plan{"both missing": operated("", "", bare), "none missing": reads(two, three)} {
		if x := l.page(p); len(x.Layout.Unknown) > 0 || slices.Contains(codes(x.Predictions.Missing), "material_unknown") {
			t.Error(name, x.Layout.Unknown)
		}
	}

	// One construct under two spellings is one mediator, which its measure finds.
	warm := l.graph.models["warm"]
	l.graph.models["warm"] = Model{Mediator: " Warmth", Edges: warm.Edges}
	told("a mediator in capitals", p, true, "")
	l.graph.models["warm"] = warm
	l.graph.models["skill"] = Model{Mediator: "Warmth ", Edges: []Edge{{"a", "speed", "Warmth "}}}
	l.graph.measures["again"] = Measure{"Warmth ", []string{"ability"}, ""}
	again, draft := l.keep("measure", "again"), l.graph.drafts["draft"]
	draft.Discriminant.Measures = append(draft.Discriminant.Measures, l.graph.measures["again"])
	l.graph.drafts["draft"] = draft
	q := p
	q.Predictions = slices.Clone(p.Predictions)
	q.Predictions[1].Measure = &again
	told("one mediator twice", q, false, "mediators_share_items")
	// And what the evidence does not cover is found under any spelling.
	seen := []observed{{construct: "warmth ", asks: []string{"item:new"}}}
	if (Discriminant{"pass", []Measure{{"warmth", []string{"old"}, ""}}}).covers([]Model{{Mediator: "warmth"}}, seen) {
		t.Error("evidence about another question")
	}
}

// Names that only space keeps apart are refused, since each would count.
func TestNamesApart(t *testing.T) {
	t.Parallel()
	l, q, _ := launched(t)
	var d Design
	must(t, l.Read(study, func(r *Reader) (err error) { d, err = r.Design(q.Design); return err }))
	for name, change := range map[string]func(*Plan){
		"predictions":   func(p *Plan) { p.Predictions[1].ReportTerm = p.Predictions[0].ReportTerm + " " },
		"allocation":    func(p *Plan) { p.Allocation = &Allocation{"person ", "Person", nil, nil, true} },
		"factors.speed": func(p *Plan) { p.Factors[0].Levels[1].ID = p.Factors[0].Levels[0].ID + " " },
		"factors": func(p *Plan) {
			p.Factors[1].Node = "speed "
			p.Factors[1].Levels[0].Element, p.Factors[1].Levels[1].Element = "speed ", "speed "
		},
		"predictions#1": func(p *Plan) { p.Predictions[1].Observation = "\u00a0" + p.Predictions[0].Observation },
		"predictions#2": func(p *Plan) { p.Predictions[1].ReportTerm = p.Predictions[0].ReportTerm + "\u034f" },
		"predictions#3": func(p *Plan) { p.Predictions[1].ReportTerm = p.Predictions[0].ReportTerm + "\ufe0f" },
		"controls":      func(p *Plan) { p.Controls = []string{"age", "age\u200b"} },
	} {
		p := d.Plan
		p.Factors, p.Predictions = slices.Clone(p.Factors), slices.Clone(p.Predictions)
		for i := range p.Factors {
			p.Factors[i].Levels = slices.Clone(p.Factors[i].Levels)
		}
		change(&p)
		_, err := l.Preview(study, Head{}, p)
		want, _, _ := strings.Cut(name, "#")
		field(t, err, want)
	}
	for name, change := range map[string]func([]Unit){
		"a team twice":   func(u []Unit) { u[0].Assign += " " },
		"a person twice": func(u []Unit) { u[1].Observe = u[0].Observe + " " },
		"a joiner":       func(u []Unit) { u[1].Observe = u[0].Observe + "\u034f" },
		"a variation":    func(u []Unit) { u[1].Observe = u[0].Observe + "\ufe0f" },
		"a supplement":   func(u []Unit) { u[1].Observe = u[0].Observe + "\U000e01ef" },
		"a blank person": func(u []Unit) { u[1].Observe = "\u034f\ufe00" },
	} {
		x := q
		x.Head, x.Units = l.head("launch", 1), slices.Clone(q.Units)
		change(x.Units)
		if _, err := l.SaveLaunch(study, me, x); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
	// What can be seen keeps two people apart, and is stored as it was written.
	x := q
	x.Head, x.Units = l.head("launch", 1), slices.Clone(q.Units)
	x.Units[1].Observe, x.Units[2].Observe, x.Units[3].Observe = "e\ufe0f", "E", "e\u0301"
	o, err := l.SaveLaunch(study, me, x)
	must(t, err)
	a, _, err := l.assignment(study, decode[Launch](t, o))
	must(t, err)
	if a[1].Observe != "e\ufe0f" {
		t.Errorf("%q", a[1].Observe)
	}
	s := samples(t)
	pilot := s.pilot("pilot", "P1\u034f", "é")
	for _, normalize := range []string{"exact", "trim", "casefold"} {
		d := s.domain(normalize, true, s.formal, pilot)
		if x := s.state(d, "P1"); !x.Blocked {
			t.Error(normalize, "a person with an invisible mark", x)
		}
		if x := s.state(d, "e", "P\u0301"); x.State != "new" {
			t.Error(normalize, "other people", x)
		}
	}
	// Two findings about the same people do contradict each other.
	f := Finding{Population: "teams", Operation: "speed", Measure: "trust", Time: "day 1", Estimand: "mean", OutcomeKind: "behaviour", Supports: "x", Direction: "+"}
	g := f
	g.Population, g.Time, g.Direction = " Teams", "day  1", "-"
	if x := (AlignmentMap{Findings: []Finding{f, g}}).Pairs()[0]; !x.Contradiction || len(x.Differences) > 0 {
		t.Error(x)
	}
}

// A small world: two domains, a pilot with two versions, a log, and up to two
// reports about one source in every order. The plain rules below say what has to come out.
func TestNewAgainstPlainRules(t *testing.T) {
	t.Parallel()
	type fact struct {
		source   refs.Ref
		domain   *refs.Ref
		person   bool
		complete bool
	}
	for _, seen := range []bool{true, false} {
		l := samples(t)
		log, first := l.keep("measure", "log"), "x"
		if seen {
			first = "a"
		}
		one := l.pilot("pilot", first)
		o, err := l.SavePilot(study, me, PilotRequest{l.head("pilot", 1), Trial{Material: l.refs["material"], Checks: Checks{passed, passed, passed}, Batch: "two", Keys: []string{first, "y"}}})
		must(t, err)
		two, foreign := o.Ref, l.domain("casefold", true, l.formal, log, one, o.Ref)
		for set := range 8 {
			sources := []refs.Ref{l.formal}
			for i, s := range []refs.Ref{log, one, two} {
				if set>>i&1 == 1 {
					sources = append(sources, s)
				}
			}
			domain := l.domain("exact", true, sources...)
			reports := []fact{}
			for _, source := range []refs.Ref{log, one} {
				for _, d := range []*refs.Ref{nil, &domain, &foreign} {
					reports = append(reports, fact{source, d, true, true}, fact{source, d, false, true}, fact{source, d, false, false})
				}
			}
			lists := [][]fact{{}}
			for _, a := range reports {
				lists = append(lists, []fact{a})
				for _, b := range reports {
					if a.source == b.source { // two sources do not meet
						lists = append(lists, []fact{a, b})
					}
				}
			}
			for _, list := range lists {
				v, facts := views{}, slices.Clone(list)
				for _, f := range list {
					keys := []string{"x"}
					if f.person {
						keys = []string{"a"}
					}
					v = append(v, Batch{Domain: f.domain, Source: f.source, Keys: keys, Complete: f.complete, Use: "explore"})
				}
				// The latest pilot always counts, an earlier one if the domain knows it.
				facts = append(facts, fact{two, nil, seen, true})
				if slices.Contains(sources, one) {
					facts = append(facts, fact{one, nil, seen, true})
				}
				state, blocked := "new", false
				for _, f := range facts {
					if f.domain == nil && !slices.Contains(sources, f.source) || f.domain == &foreign {
						state = "unverified"
						continue
					}
					blocked = blocked || f.person
					if !f.complete {
						state = "unverified"
					}
				}
				if blocked && state == "new" {
					state = "overlap"
				}
				l.Seen = v
				if x := l.state(domain, "a"); x.State != state || x.Blocked != blocked {
					t.Fatalf("sources %b, pilot met the person %v, reports %v: got %s %v, want %s %v", set, seen, v, x.State, x.Blocked, state, blocked)
				}
			}
		}
	}
}

// Nothing that is saved later hides an overlap that was already known.
func TestKnownOverlapStays(t *testing.T) {
	t.Parallel()
	l := samples(t)
	one := l.pilot("pilot", "a")
	domain := l.domain("exact", true, l.formal, one)
	if x := l.state(domain, "a"); !x.Blocked {
		t.Fatal(x)
	}
	o, err := l.SavePilot(study, me, PilotRequest{l.head("pilot", 1), Trial{Material: l.refs["material"], Checks: Checks{passed, passed, passed}, Batch: "pilot", Keys: []string{"a"}}})
	must(t, err)
	x := l.state(domain, "a")
	if !x.Blocked || x.State != "unverified" || len(x.Batches) != 2 {
		t.Fatal("a new version of the pilot", x)
	}
	accept := func(source, domain refs.Ref) {
		t.Helper()
		_, err := l.AcceptOverlap(study, me, AcceptRequest{RequestID: l.head("", 0).RequestID, Source: source, Domain: domain, Reason: "已知重叠"})
		must(t, err)
	}
	accept(o.Ref, domain)
	if x := l.state(domain, "a"); !x.Blocked {
		t.Error("a decision about the other version", x)
	}
	// A new version of the domain that leaves the pilot out.
	normalize := "exact"
	next := func(base refs.Ref, confirm bool, sources ...refs.Ref) refs.Ref {
		t.Helper()
		q := DomainRequest{Head: l.head(domain.ID, base.Version), Unit: "person", Normalize: normalize, Confirm: confirm, Reason: "逐项核对"}
		must(t, l.Read(study, func(r *Reader) error {
			d, err := r.Standing("unit_domain_confirmed", base, nil)
			if err == nil && d != nil {
				q.Supersedes = &d.Ref.ID
			}
			return err
		}))
		for _, s := range sources {
			q.Sources = append(q.Sources, DomainSource{s, []string{"observe_unit"}})
		}
		o, err := l.SaveDomain(study, me, q)
		must(t, err)
		return o.Ref
	}
	later := next(domain, true, l.formal)
	for name, d := range map[string]refs.Ref{"the later domain": later, "the domain that it replaced": domain} {
		if x := l.state(d, "a"); !x.Blocked || x.State != "unverified" {
			t.Error(name, x)
		}
	}
	accept(one, domain)
	if x := l.state(later, "a"); x.Blocked || x.State != "unverified" {
		t.Error("decided about that very overlap", x)
	}
	// Once both versions are listed, each of them needs a decision here.
	full := next(later, true, l.formal, one, o.Ref)
	if x := l.state(full, "a"); !x.Blocked || x.State != "overlap" {
		t.Error("both versions", x)
	}
	accept(one, full)
	if x := l.state(full, "a"); !x.Blocked {
		t.Error("the second version", x)
	}
	accept(o.Ref, full)
	if x := l.state(full, "a"); x.Blocked || x.State != "overlap" {
		t.Error("both decided", x)
	}
	// A version that nobody confirmed hides nothing either.
	l = samples(t)
	one = l.pilot("pilot", "a")
	domain = l.domain("exact", true, l.formal, one)
	if x := l.state(next(domain, false, l.formal, one), "a"); !x.Blocked || x.State != "unverified" {
		t.Error("an unconfirmed later domain", x)
	}
	// What was never confirmed for this sample proves no overlap.
	l = samples(t)
	one = l.pilot("pilot", "a")
	domain = l.domain("exact", false, l.formal, one)
	l.Seen = views{{Domain: &domain, Source: one, Keys: []string{"a"}, Complete: true, Use: "pilot"}}
	if x := l.state(domain, "a"); x.Blocked || x.State != "unverified" {
		t.Error("a report in an unconfirmed domain", x)
	}
	if x := l.state(next(domain, true, l.formal), "a"); x.Blocked || x.State != "unverified" {
		t.Error("an unconfirmed domain", x)
	}
	l.Seen = views(nil)
	domain = l.domain("exact", true, one)
	if x := l.state(next(domain, true, l.formal), "a"); x.Blocked || x.State != "unverified" {
		t.Error("a domain without the sample", x)
	}
	// The researcher may correct how keys are compared, and then that counts.
	domain = l.domain("casefold", true, l.formal, one)
	l.Seen = views{{Domain: &domain, Source: one, Keys: []string{"b"}, Complete: true, Use: "pilot"}}
	if x := l.state(domain, "A"); !x.Blocked || len(x.Batches) != 1 {
		t.Error("one source in one domain", x)
	}
	l.Seen = views(nil)
	corrected := next(domain, true, l.formal, one)
	if x := l.state(corrected, "A"); x.State != "new" {
		t.Error("a corrected domain", x)
	}
	// Once the source is left out, its last correction still holds.
	if x := l.state(next(corrected, true, l.formal), "A"); x.Blocked || x.State != "unverified" {
		t.Error("a correction before the source was left out", x)
	}
	// A report goes by the present version of its domain, whichever it names.
	for _, c := range []struct {
		before, after, seen, key, state string
		blocked                         bool
	}{
		{"exact", "casefold", "a", "A", "overlap", true},
		{"exact", "casefold", "a", "b", "new", false},
		{"casefold", "exact", "a", "A", "new", false},
		{"casefold", "exact", "a", "a", "overlap", true},
	} {
		l = samples(t)
		log := l.keep("measure", "log")
		domain = l.domain(c.before, true, l.formal, log)
		l.Seen = views{{Domain: &domain, Source: log, Keys: []string{c.seen}, Complete: true, Use: "explore"}, {Source: log, Keys: []string{"z"}, Complete: true, Use: "explore"}}
		accept(log, domain)
		normalize = c.after
		later := next(domain, true, l.formal, log)
		x := l.state(later, c.key)
		if x.State != c.state || x.Blocked != c.blocked || len(x.Batches) != 1 || x.Batches[0].Domain != later {
			t.Errorf("%s to %s, %s and %s: %v", c.before, c.after, c.seen, c.key, x)
		}
		if c.blocked {
			if accept(log, later); l.state(later, c.key).Blocked {
				t.Error("decided in the present version")
			}
		}
		normalize = "exact"
		foreign := l.domain("exact", true, l.formal, log)
		l.Seen = views{{Domain: &foreign, Source: log, Keys: []string{c.key}, Complete: true, Use: "explore"}}
		if x := l.state(later, c.key); x.Blocked || x.State != "unverified" {
			t.Error("a report in another domain", x)
		}
	}
}

// The plan, the list of units and the launch page give every group the same
// number.
func TestOneAllocation(t *testing.T) {
	t.Parallel()
	l, q, _ := launched(t)
	names := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("u%04d", i))
		}
		return out
	}
	assigned := func(groups []string, ratio []int, n int) []int {
		t.Helper()
		rows, err := Assign(names(n), groups, ratio, [2]uint64{1, 2})
		must(t, err)
		out := make([]int, len(groups))
		for _, row := range rows {
			out[slices.Index(groups, row[1])]++
		}
		return out
	}
	plan := func(r []int, approximate bool, least int, loss json.Number) Point {
		t.Helper()
		a := scenarios(t)["ratio"]
		a.R, a.Approximate, a.MinUnits, a.TeamLoss, a.Delta, a.MaxUnits, a.Budget = r, approximate, least, loss, "1000", 5000, nil
		a.Contrast = make([]int, len(r))
		a.Contrast[0], a.Contrast[1] = 1, -1
		x, err := a.Estimate()
		must(t, err)
		if !x.Forward.Feasible {
			t.Fatal(r, x.Forward)
		}
		return x.Forward
	}
	sum := func(list []int) (n int) {
		for _, x := range list {
			n += x
		}
		return n
	}
	if x := plan([]int{1, 2}, true, 10, "0"); !slices.Equal(x.Units, []int{10, 19}) || !slices.Equal(assigned([]string{"a", "b"}, []int{1, 2}, 29), x.Units) {
		t.Error(x.Units, assigned([]string{"a", "b"}, []int{1, 2}, 29))
	}
	for _, groups := range [][]string{{"a", "b", "c"}, {"c", "a", "b"}, {"b", "c", "a"}} {
		for _, r := range [][]int{{1, 1}, {1, 2}, {2, 1}, {3, 7}, {1, 9}, {1, 1, 1}, {1, 2, 2}, {5, 2, 3}, {3, 3, 1}, {7, 1, 5}} {
			groups := groups[:len(r)]
			for least := 10; least < 32; least++ {
				for _, loss := range []json.Number{"0", "0.1", "0.37"} {
					x := plan(r, true, least, loss)
					if got := assigned(groups, x.Recruit, sum(x.Recruit)); !slices.Equal(got, x.Recruit) {
						t.Fatalf("%v %v: planned %v, assigned %v", groups, r, x.Recruit, got)
					}
					if got := assigned(groups, r, sum(x.Units)); !slices.Equal(got, x.Units) {
						t.Fatalf("%v %v: planned %v, assigned %v", groups, r, x.Units, got)
					}
					for i, n := range x.Recruit {
						if left := float64(n) * (1 - map[json.Number]float64{"0": 0, "0.1": .1, "0.37": .37}[loss]); left < float64(x.Units[i])-1e-9 || x.Units[i] < least {
							t.Fatalf("%v: %v of %v are left", r, left, x)
						}
					}
					// The sizes of an exact ratio are a ratio themselves, which loss may bend.
					x = plan(r, false, least, loss)
					if got := assigned(groups, x.Recruit, sum(x.Recruit)); !slices.Equal(got, x.Recruit) {
						t.Fatalf("%v %v: planned %v, assigned %v", groups, r, x.Recruit, got)
					}
				}
			}
		}
	}
	// The same through the stored list. The design lists slow before fast.
	x := plan([]int{1, 2}, true, 10, "0")
	q.Head, q.Ratio, q.Units = l.head("launch", 1), []int{1, 2}, nil
	for _, u := range names(29) {
		q.Units = append(q.Units, Unit{u + "-1", u})
	}
	o, err := l.SaveLaunch(study, me, q)
	must(t, err)
	page, err := l.LaunchPage(o.Ref)
	must(t, err)
	equal(t, page.Groups, map[string]int{"slow": x.Units[0], "fast": x.Units[1]})

	// Each group recruits for its own loss and for nothing more.
	a := scenarios(t)["ratio"]
	a.R, a.Approximate, a.TeamLoss, a.Delta, a.MaxUnits = []int{1, 2}, true, "0.1", "1", 34
	for _, c := range []struct {
		budget  int64
		reverse bool
	}{{730, true}, {729, false}} {
		a.Budget = &c.budget
		got, err := a.Estimate()
		must(t, err)
		x = got.Forward
		if !x.Feasible {
			t.Fatal("34 units are enough", x)
		}
		equal(t, []any{x.Units, x.Recruit, *x.Cost, *got.Minimum.Cost}, []any{[]int{10, 19}, []int{12, 22}, 730, 730})
		if got.Reverse.Feasible != c.reverse || c.reverse && !slices.Equal(got.Reverse.Recruit, x.Recruit) || !c.reverse && *got.Reverse.MinimumCost != 730 {
			t.Error(c.budget, got.Reverse)
		}
	}
	a.MaxUnits = 33
	if got, err := a.Estimate(); err != nil || got.Forward.Feasible {
		t.Error("33 units are too few", got.Forward, err)
	}
	q.Head, q.Ratio, q.Units = l.head("launch", 2), x.Recruit, nil
	for _, u := range names(34) {
		q.Units = append(q.Units, Unit{u + "-1", u})
	}
	o, err = l.SaveLaunch(study, me, q)
	must(t, err)
	page, err = l.LaunchPage(o.Ref)
	must(t, err)
	equal(t, page.Groups, map[string]int{"slow": 12, "fast": 22})
}

// broken gives every way to leave out one member of a JSON text or to put
// something of another type in its place.
func broken(t testing.TB, raw []byte) map[string]json.RawMessage {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var root any
	must(t, d.Decode(&root))
	out := map[string]json.RawMessage{}
	keep := func(name string) {
		b, err := json.Marshal(root)
		must(t, err)
		if !bytes.Equal(b, raw) {
			out[name] = b
		}
	}
	others := []any{nil, 7, []any{nil}}
	var walk func(at string, x any, set func(any))
	walk = func(at string, x any, set func(any)) {
		for i, v := range others {
			set(v)
			keep(fmt.Sprint(at, "=", i))
		}
		set(x)
		switch x := x.(type) {
		case map[string]any:
			for k, v := range x {
				delete(x, k)
				keep(at + "." + k + " left out")
				x[k] = v
				walk(at+"."+k, v, func(v any) { x[k] = v })
			}
		case []any:
			for i, v := range x {
				walk(fmt.Sprint(at, ".", i), v, func(v any) { x[i] = v })
			}
		}
	}
	walk("$", root, func(v any) { root = v })
	return out
}

// Whatever is broken in a manifest or a declaration, the answer is an error and
// nothing is stored. What is accepted can be completed and is stored.
func TestBrokenAnalyses(t *testing.T) {
	t.Parallel()
	l, _ := speed(t)
	whole := analysis(t)
	versions := func() (n int) {
		must(t, l.Read(study, func(r *Reader) error { list, err := r.IDs("analysis"); n = len(list); return err }))
		return n
	}
	try := func(name string, a Analysis) (err error) {
		defer func() {
			if x := recover(); x != nil {
				t.Errorf("%s: panic: %v", name, x)
				err = refs.ErrInvalid
			}
		}()
		if err = a.check(); err == nil {
			inputs := []Input{}
			for _, name := range []string{"input.csv", "assignment.csv", "units.csv"} {
				inputs = append(inputs, Input{name, strings.Repeat("a", 64)})
			}
			if _, bad := Manifest(a, inputs); bad != nil && !errors.Is(bad, refs.ErrInvalid) {
				t.Errorf("%s: %v", name, bad)
			}
		}
		return err
	}
	count := versions()
	for name, change := range map[string]func(*Analysis, json.RawMessage){
		"manifest": func(a *Analysis, x json.RawMessage) { a.Manifest = x },
		"decl":     func(a *Analysis, x json.RawMessage) { a.Decl = x },
	} {
		good := whole.Manifest
		if name == "decl" {
			good = edit(t, whole.Decl, map[string]any{"--spec": map[string]any{"base": map[string]any{"terms": []string{"fast"}}}}, "flags")
			b := whole
			b.Decl = good
			must(t, try("whole", b))
		}
		tried := 0
		for at, x := range broken(t, good) {
			a := whole
			change(&a, x)
			err := try(name+at, a)
			// Writing is slow, so only a part of them goes through the journal.
			if tried++; tried%15 == 0 {
				_, saved := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
				if (saved == nil) != (err == nil) {
					t.Errorf("%s%s: checked %v, saved %v", name, at, err, saved)
				}
				if saved == nil {
					count++
				}
			}
		}
		if tried < 150 || versions() != count {
			t.Error(name, tried, versions(), count)
		}
	}
	for name, change := range map[string]func(*Analysis){
		"null file":  func(a *Analysis) { a.Manifest = edit(t, a.Manifest, nil, "files", 3) },
		"null input": func(a *Analysis) { a.Manifest = edit(t, a.Manifest, nil, "files", 0) },
		"null path":  func(a *Analysis) { a.Manifest = edit(t, a.Manifest, nil, "files", 0, "path") },
		"no path": func(a *Analysis) {
			a.Manifest = edit(t, a.Manifest, map[string]any{"role": "input", "sha256": nil}, "files", 0)
		},
		"null files": func(a *Analysis) { a.Manifest = edit(t, a.Manifest, nil, "files") },
		"null":       func(a *Analysis) { a.Manifest = json.RawMessage("null") },
		"nothing":    func(a *Analysis) { a.Manifest = nil },
		"null decl":  func(a *Analysis) { a.Decl = json.RawMessage("null") },
		"null stage": func(a *Analysis) { a.Decl = edit(t, a.Decl, nil, "stage") },
		"null step":  func(a *Analysis) { a.Decl = edit(t, a.Decl, nil, "stage", "step") },
	} {
		a := whole
		change(&a)
		if err := try(name, a); !errors.Is(err, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), whole})
	must(t, err)
	if versions() != count+1 {
		t.Error("the whole one was not stored")
	}
}

// A plan with anything missing or of another type is refused or shown, too.
func TestBrokenPlans(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p.Allocation = &Allocation{"team", "person", ptr(8), ptr(24), true}
	p.Cells = []Cell{{Levels: map[string]string{"speed": "slow"}, N: ptr(3)}}
	raw, err := json.Marshal(p)
	must(t, err)
	read := 0
	for at, x := range broken(t, raw) {
		var q Plan
		if fs.Decode(x, &q) != nil {
			continue
		}
		read++
		func() {
			defer func() {
				if x := recover(); x != nil {
					t.Errorf("%s: panic: %v", at, x)
				}
			}()
			if x, err := l.Preview(study, Head{}, q); err == nil {
				x.Predictions.Judge(nil)
			}
		}()
	}
	if read < 100 {
		t.Error(read)
	}
}

// The package that reads a finished run refuses some declarations. Each of them
// is refused here before anything runs, and nothing that it takes is refused
// for the declaration's sake.
func TestDeclarationAgreesWithArchive(t *testing.T) {
	t.Parallel()
	l, _ := speed(t)
	type object = map[string]any
	python := []string{"/usr/bin/python3", "-I", "analyze.py"}
	flags := func(flag string, options any) func(*Analysis) {
		return func(a *Analysis) { a.Decl = edit(t, a.Decl, object{flag: options}, "flags") }
	}
	decl := func(value any, path ...any) func(*Analysis) {
		return func(a *Analysis) { a.Decl = edit(t, a.Decl, value, path...) }
	}
	command := func(argv ...string) func(*Analysis) {
		return func(a *Analysis) {
			line := [][]string{append(slices.Clone(python), argv...)}
			a.Manifest = edit(t, a.Manifest, line, "steps", 0, "pipeline")
			a.Manifest = edit(t, a.Manifest, line, "reference", "commands", "estimate", "pipeline")
		}
	}
	// A command in front of the model, which is then the second of the pipeline.
	before := func(argv ...string) func(*Analysis) {
		return func(a *Analysis) {
			line := [][]string{append([]string{"/bin/echo"}, argv...), python}
			a.Manifest = edit(t, a.Manifest, line, "steps", 0, "pipeline")
			a.Manifest = edit(t, a.Manifest, line, "reference", "commands", "estimate", "pipeline")
			a.Decl = edit(t, a.Decl, 1, "stage", "stage")
		}
	}
	all := func(list ...func(*Analysis)) func(*Analysis) {
		return func(a *Analysis) {
			for _, f := range list {
				f(a)
			}
		}
	}
	sample := flags("--sample", object{"all": object{"sample": "complete_case"}})
	spec := flags("--spec", object{"alt": object{"terms": []string{"slow"}}, "wide": object{"terms": []string{"fast", "slow"}}})
	terms := func(list ...any) func(*Analysis) { return flags("--spec", object{"x": object{"terms": list}}) }
	robust := object{"se_type": "robust", "cluster": nil}
	check := object{"loo": "all", "clean": nil, "joint": []any{}, "joint_limit": 0}
	checks := func(a *Analysis) { a.Decl = edit(t, a.Decl, object{"main": check}, "groupchecks") }
	nameless := func(a *Analysis) { a.Decl = edit(t, a.Decl, object{"main": check, "": check}, "groupchecks") }
	cases := map[string]struct {
		change func(*Analysis)
		taken  bool // by the archive
		field  string
	}{
		"as it is":                              {func(*Analysis) {}, true, ""},
		"flags unused":                          {all(sample), true, ""},
		"unused null":                           {flags("--sample", object{"all": object{"sample": nil}}), false, "decl.flags.--sample"},
		"unused number":                         {flags("--sample", object{"all": object{"sample": 123}}), false, "decl.flags.--sample"},
		"unused list":                           {flags("--engine", object{"r": object{"engine": []string{"r"}}}), false, "decl.flags.--engine"},
		"unused products":                       {flags("--products", object{"new": object{"products": true}}), false, "decl.flags.--products"},
		"terms not a list":                      {flags("--spec", object{"alt": object{"terms": "fast"}}), false, "decl.flags.--spec"},
		"terms with a number":                   {flags("--spec", object{"alt": object{"terms": []any{"fast", 1}}}), false, "decl.flags.--spec"},
		"inference not an object":               {flags("--vcov", object{"hc": object{"inference": "robust"}}), false, "decl.flags.--vcov"},
		"inference with more":                   {flags("--vcov", object{"hc": object{"inference": object{"se_type": "robust", "level": 1}}}), false, "decl.flags.--vcov"},
		"inference named otherwise":             {flags("--vcov", object{"hc": object{"inference": object{"SE_TYPE": "robust", "cluster": nil}}}), false, "decl.flags.--vcov"},
		"inference named twice":                 {flags("--vcov", object{"hc": object{"inference": object{"se_type": "robust", "SE_TYPE": "iid", "cluster": nil}}}), false, "decl.flags.--vcov"},
		"inference":                             {flags("--vcov", object{"hc": object{"inference": robust}}), true, ""},
		"joint value differs":                   {flags("--joint", object{"sample": object{"joint": "spec"}}), false, "decl.flags.--joint"},
		"joint value unknown":                   {flags("--joint", object{"other": object{"joint": "other"}}), false, "decl.flags.--joint"},
		"joint null":                            {flags("--joint", object{"sample": object{"joint": nil}}), false, "decl.flags.--joint"},
		"joint":                                 {flags("--joint", object{"sample": object{"joint": "sample"}, "spec": object{"joint": "spec"}}), true, ""},
		"group check value differs":             {all(flags("--groupcheck", object{"main": object{"groupcheck": "other"}}), checks), false, "decl.flags.--groupcheck"},
		"group check":                           {all(flags("--groupcheck", object{"main": object{"groupcheck": "main"}}), checks), true, ""},
		"group check used":                      {all(flags("--groupcheck", object{"main": object{"groupcheck": "main"}}), checks, command("--groupcheck", "main")), true, ""},
		"group check without a name":            {all(flags("--groupcheck", object{"main": object{"groupcheck": "main"}}), nameless), false, "decl.groupchecks"},
		"group check without a definition":      {flags("--groupcheck", object{"main": object{"groupcheck": "main"}}), false, "decl.groupchecks"},
		"patch null":                            {flags("--sample", object{"all": nil}), false, "decl.flags.--sample"},
		"patch empty":                           {flags("--sample", object{"all": object{}}), false, "decl.flags.--sample"},
		"patch of two fields":                   {flags("--sample", object{"all": object{"sample": "x", "engine": "python"}}), false, "decl.flags.--sample"},
		"patch of another field":                {flags("--sample", object{"all": object{"engine": "python"}}), false, "decl.flags.--sample"},
		"options null":                          {flags("--sample", nil), false, "decl.flags.--sample"},
		"options empty":                         {flags("--sample", object{}), false, "decl.flags.--sample"},
		"option without a name":                 {flags("--sample", object{"": object{"sample": "x"}}), false, "decl.flags.--sample"},
		"unknown flag":                          {flags("--color", object{"red": object{"color": "red"}}), false, "decl.flags.--color"},
		"flags null":                            {decl(nil, "flags"), true, ""},
		"used":                                  {all(spec, command("--spec", "wide")), true, ""},
		"used, joined":                          {all(spec, command("--spec=wide")), true, ""},
		"used empties a field":                  {all(flags("--sample", object{"all": object{"sample": ""}}), command("--sample=all")), false, "decl.base"},
		"unused empties a field":                {flags("--sample", object{"all": object{"sample": ""}}), true, ""},
		"used empties the terms":                {all(flags("--spec", object{"none": object{"terms": []string{}}}), command("--spec=none")), false, "decl.base"},
		"used empties the inference":            {all(flags("--vcov", object{"hc": object{"inference": object{"cluster": "team"}}}), command("--vcov=hc")), false, "decl.base"},
		"used fills a field":                    {all(decl("", "base", "sample"), sample, command("--sample", "all")), true, ""},
		"used fills the terms":                  {all(decl([]string{}, "base", "terms"), spec, command("--spec", "wide")), true, ""},
		"used twice":                            {all(sample, command("--sample", "all", "--sample=all")), false, "decl.command.--sample"},
		"used without a value":                  {all(sample, command("--sample")), false, "decl.command.--sample"},
		"used with another flag's value":        {all(sample, command("--sample", "--spec")), false, "decl.command.--sample"},
		"used, unknown option":                  {all(sample, command("--sample=none")), false, "decl.command.--sample"},
		"not declared":                          {all(sample, command("--fast")), false, "decl.command.--fast"},
		"abbreviated":                           {all(sample, command("--sam=all")), false, "decl.command.--sam"},
		"plain arguments":                       {all(sample, command("-v", "x", "--sample", "all", "y")), true, ""},
		"flag of the model in another command":  {all(sample, before("--sample", "all")), false, "decl.command.--sample"},
		"abbreviated in another command":        {all(sample, before("--sa=all")), false, "decl.command.--sa"},
		"another flag in another command":       {all(sample, before("--quiet", "x")), true, ""},
		"flag after another in another command": {all(sample, before("--quiet", "--sample", "all")), false, "decl.command.--sample"},
		"engine without a name": {all(func(a *Analysis) {
			var d struct{ Engines object }
			must(t, json.Unmarshal(a.Decl, &d))
			a.Decl = edit(t, a.Decl, object{"": d.Engines["python"]}, "engines")
		}, flags("--engine", object{"empty": object{"engine": ""}}), command("--engine=empty")), false, "decl.base.engine"},
		"terms in two cases":        {all(terms("fast", "Fast"), command("--spec=x")), true, ""},
		"terms with a mark, unused": {terms("fast", "fast\u200b"), true, ""},
		"schema":                    {decl("ariadne.model-decl/v2", "schema"), false, "decl.schema"},
		"no outcome":                {decl("", "base", "outcome"), false, "decl.base"},
		"weights empty":             {decl("", "base", "weights"), false, "decl.base.weights"},
		"weights a number":          {decl(3, "base", "weights"), false, "decl.base.weights"},
		"weights unknown":           {decl("w", "base", "weights"), false, "decl.base.weights"},
		"weights known":             {decl("y", "base", "weights"), true, ""},
		"weights left out":          {func(a *Analysis) { a.Decl = []byte(strings.Replace(string(a.Decl), `"weights": null,`, "", 1)) }, false, "decl.base.weights"},
		"stage null":                {decl(nil, "stage"), false, "decl.stage"},
		"step null":                 {decl(nil, "stage", "step"), false, "decl.stage"},
		"stage beyond":              {decl(1, "stage", "stage"), false, "decl.stage"},
		"engines alike":             {decl(object{"probe": "python_version", "argv": []string{"x"}, "version": "(.)", "files": []string{}}, "engines", "twin"), false, "decl.engines.twin"},
	}
	// Every row was compared with the archive when it was written. A run takes long
	// to store, so only one of each kind is compared again.
	again := []string{"unused null", "inference named twice", "inference with more", "joint value unknown", "used", "used empties a field", "used fills a field",
		"used twice", "abbreviated", "abbreviated in another command", "engine without a name", "terms in two cases", "another flag in another command", "flag after another in another command", "step null", "engines alike",
		"group check value differs", "group check used", "group check without a definition"}
	for name, c := range cases {
		a := analysis(t)
		c.change(&a)
		err := a.check()
		if c.taken && err != nil {
			t.Errorf("%s: %v", name, err)
		} else if !c.taken && (!errors.Is(err, refs.ErrInvalid) || !strings.HasSuffix(err.Error(), "："+c.field)) {
			t.Errorf("%s: got %v, want %s", name, err, c.field)
		}
		if !slices.Contains(again, name) {
			continue
		}
		again = slices.DeleteFunc(again, func(x string) bool { return x == name })
		if err := archived(t, t.TempDir(), a); (err == nil) != c.taken {
			t.Errorf("%s: the archive says %v", name, err)
		}
	}
	if len(again) > 0 {
		t.Error("not compared", again)
	}
	// Terms that nobody can tell apart are refused here, whether the declaration or
	// a flag gives them. The archive has no such rule.
	stored := func() (n int) {
		must(t, l.Read(study, func(r *Reader) error { list, err := r.IDs("analysis"); n = len(list); return err }))
		return n
	}
	count, compared := stored(), false
	for name, list := range map[string][]any{"space": {"fast", "fast "}, "no width": {"fast", "fast\u200b"}, "joiner": {"fast", "fast\u034f"}, "null": {"fast", nil}, "blank": {"fast", " "}, "twice": {"fast", "fast"}} {
		for _, change := range []func(*Analysis){all(terms(list...), command("--spec=x")), decl(list, "base", "terms")} {
			a := analysis(t)
			change(&a)
			_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
			field(t, err, "decl.base.terms")
			if name == "no width" && !compared {
				compared = true
				must(t, archived(t, t.TempDir(), a))
			}
		}
	}
	if stored() != count {
		t.Error("a refused analysis was stored")
	}
	// The flag may repair what the declaration has.
	mended := analysis(t)
	all(decl([]string{"fast", "fast "}, "base", "terms"), spec, command("--spec=wide"))(&mended)
	must(t, mended.check())
	// The archive takes a run without the main comparison. The analysis does not.
	for name, change := range map[string]func(*Analysis){
		"the command drops the main term":  all(spec, command("--spec=alt")),
		"the command drops another term":   all(spec, command("--spec=wide"), func(a *Analysis) { a.Comparisons = []Extra{{"x", a.Primary}}; a.Comparisons[0].Contrast.Term = "none" }),
		"the command names nothing":        all(flags("--spec", object{"null": object{"terms": []any{nil}}}), command("--spec=null")),
		"the command names another engine": all(flags("--engine", object{"r": object{"engine": "r"}}), command("--engine=r")),
	} {
		a := analysis(t)
		change(&a)
		if _, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a}); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
	for _, change := range []func(*Analysis){
		all(spec, command("--spec=wide"), func(a *Analysis) { a.Comparisons = []Extra{{"x", a.Primary}}; a.Comparisons[0].Contrast.Term = "slow" }),
		// The levers of an archive can explain a flag that the declaration does not.
		all(sample, command("--drop", "x"), func(a *Analysis) {
			var m struct{ Files []object }
			must(t, json.Unmarshal(a.Manifest, &m))
			a.Manifest = edit(t, a.Manifest, append(m.Files, object{"path": "levers.json", "role": "support", "sha256": strings.Repeat("a", 64)}), "files")
		}),
	} {
		a := analysis(t)
		change(&a)
		_, err := l.SaveAnalysis(study, me, AnalysisRequest{l.head("", 0), a})
		must(t, err)
	}
}

// archived runs an analysis on the synthetic data, with its declaration beside
// it, and lets the package that reads finished runs judge the declaration.
func archived(t testing.TB, dir string, a Analysis) error {
	t.Helper()
	var m struct{ Files []map[string]any }
	must(t, json.Unmarshal(a.Manifest, &m))
	write := func(name string, b []byte) { must(t, os.WriteFile(filepath.Join(dir, name), b, 0o600)) }
	for _, f := range m.Files {
		name := f["path"].(string)
		b, err := os.ReadFile(examples + strings.Replace(name, "input.csv", "formal.csv", 1))
		must(t, err)
		write(name, b)
		f["sha256"] = fs.Hash(b)
	}
	m.Files = append(m.Files, map[string]any{"path": "model.json", "role": "support", "sha256": fs.Hash(a.Decl)})
	write("model.json", a.Decl)
	write("reference.txt", nil)
	write("reference.csv", []byte("observe_unit\n"))
	full, file := edit(t, a.Manifest, m.Files, "files"), filepath.Join(dir, "manifest.json")
	write("manifest.json", full)
	digest, err := baseline.Digest(file)
	must(t, err)
	write("manifest.json", edit(t, full, map[string]string{"by": "synthetic", "digest": digest}, "confirmation"))
	runs := filepath.Join(t.TempDir(), "runs")
	line, _, err := baseline.Run(file, runs)
	must(t, err)
	v, err := baseline.OpenVerified(filepath.Join(runs, strings.Fields(line)[1]))
	must(t, err)
	defer v.Close()
	_, err = estmodel.Expected(v)
	return err
}

// The decision about the size is about what the groups read, too.
func TestSizeBelongsToTheMaterial(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	write := func(base int, change func([]Version)) refs.Ref {
		t.Helper()
		q := wording(t)
		q.Head = l.head("material", base)
		if base == 0 {
			q.Head = l.head("", 0)
		}
		change(q.Versions)
		o, err := l.SaveMaterial(study, me, q)
		must(t, err)
		return o.Ref
	}
	thanks := func(v []Version) { v[0].Text += "謝謝。" }
	second := write(1, thanks)
	carries := write(2, func(v []Version) { v[0].Carries = []string{"需 5 天"} })
	shown := write(3, func(v []Version) { slices.Reverse(v[0].Order) })
	copied := write(0, func(v []Version) { v[0].ID = "renamed" })
	cell := func(m *refs.Ref) []Cell { return []Cell{{Levels: map[string]string{"speed": "slow"}, Material: m}} }
	own := p
	own.Cells = cell(&second)
	for name, c := range map[string]struct {
		from   Plan
		change func(*Plan)
		kept   bool
	}{
		"new text for all":       {p, func(p *Plan) { p.Material = &second }, false},
		"other words carry it":   {p, func(p *Plan) { p.Material = &carries }, false},
		"shown in another order": {p, func(p *Plan) { p.Material = &shown }, false},
		"no material":            {p, func(p *Plan) { p.Material = nil }, false},
		"new text for one group": {p, func(p *Plan) { p.Cells = cell(&second) }, false},
		"one group back to all":  {own, func(p *Plan) { p.Cells = nil }, false},
		"the default of nobody": {own, func(p *Plan) {
			p.Cells = append(cell(&second), Cell{Levels: map[string]string{"speed": "fast"}, Material: p.Material})
			p.Material = &carries
		}, true},
		"the same text elsewhere": {p, func(p *Plan) { p.Material = &copied }, true},
		"nothing":                 {p, func(p *Plan) {}, true},
	} {
		x, err := l.Page(l.save(c.from), nil)
		must(t, err)
		size := func(supersedes *string) {
			t.Helper()
			o, err := l.SetSample(study, me, SampleRequest{Head: l.head("design", l.refs["design"].Version), N: 24, Reason: "按预算", Supersedes: supersedes})
			must(t, err)
			l.refs["design"] = o.Ref
		}
		size(x.SampleDecision)
		q := c.from
		c.change(&q)
		x, err = l.Page(l.save(q), nil)
		must(t, err)
		if kept := x.Design.PlannedN != nil; kept != c.kept || kept != (x.Design.Decision != nil) {
			t.Errorf("%s: kept %v", name, kept)
		}
		lacks := func() bool {
			t.Helper()
			r := LaunchRequest{Head: l.head("", 0), Design: l.refs["design"], Unit: "person", Review: Ethics{State: "not_needed"}}
			for i := range 24 {
				r.Units = append(r.Units, Unit{fmt.Sprint("p", i), fmt.Sprint("p", i)})
			}
			o, err := l.SaveLaunch(study, me, r)
			must(t, err)
			return slices.Contains(decode[Launch](t, o).Missing, "planned_n")
		}
		if lacks() == c.kept {
			t.Errorf("%s: the launch list lacks a size: %v", name, !c.kept)
		}
		if !c.kept {
			if size(x.SampleDecision); lacks() {
				t.Errorf("%s: decided again", name)
			}
		}
	}
}
