package reasoning

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

func verdicts(e Evaluation) (out []string) {
	for _, r := range e.Results {
		out = append(out, r.Verdict)
	}
	return out
}

func (l *lab) wants(e Evaluation, timing, result string, list ...string) {
	l.t.Helper()
	if e.Timing != timing || e.Result != result || !slices.Equal(verdicts(e), list) {
		l.t.Fatalf("timing %s result %s %v, want %s %s %v", e.Timing, e.Result, verdicts(e), timing, result, list)
	}
}

func TestTiming(t *testing.T) {
	l := setup(t)
	positive := l.predict("minus", "positive")
	before := l.register(l.hypothesis(positive))
	if before.Timing != ExAnte || len(before.Prior) != 0 || !before.At.Equal(l.clock.at) {
		t.Fatalf("%+v", before)
	}
	l.wants(l.evaluate(before), ExAnte, NoEligibleRun)

	l.arrive("minus", "settings")
	after := l.register(l.hypothesis(positive))
	equal(t, after.Prior, []Prior{{l.id("minus"), l.run("minus").RunSHA256, "trusted"}})
	if after.Timing != PostHoc {
		t.Fatal(after.Timing)
	}
	l.wants(l.evaluate(after), PostHoc, Contradicts, Contradicts, Contradicts)
	l.wants(l.evaluate(before), ExAnte, Contradicts, Contradicts, Contradicts)

	// Another setting is another question, about which nothing was known.
	hc1 := positive
	hc1.Settings.Inference.SEType = "hc1"
	if h := l.register(l.hypothesis(hc1)); h.Timing != ExAnte {
		t.Fatal(h.Timing, h.Prior)
	}
}

// Whoever cannot show that a hypothesis came first does not get to say so.
func TestTimingUnknown(t *testing.T) {
	l := setup(t)
	q := l.predict("minus", "negative")
	l.clock.untrusted = true
	if h := l.register(l.hypothesis(q)); h.Timing != Unknown {
		t.Fatal("clock", h.Timing)
	}
	l.clock.untrusted = false
	l.clock.lost = true // so there is no time to write down
	_, bad := l.Hypothesize(study, me, l.hypothesis(q))
	refused(t, bad, ErrClock)
	l.clock.lost = false

	l.arrive("minus")
	app.Quarantine(t, l.Workspace, l.id("minus"))
	h := l.register(l.hypothesis(q))
	if h.Timing != Unknown {
		t.Fatal("untrusted", h.Timing)
	}
	equal(t, h.Prior, []Prior{{l.id("minus"), l.run("minus").RunSHA256, "untrusted"}})
	e := l.evaluate(h)
	l.wants(e, Unknown, NoEligibleRun)
	equal(t, e.Unproven, h.Prior)

	// All runs count for it, also those from before.
	l.arrive("again")
	l.clock.at = ended(t, l.set, "again").Add(time.Hour)
	h = l.register(l.hypothesis(q))
	if h.Timing != PostHoc || len(h.Prior) != 2 {
		t.Fatal(h.Timing, h.Prior)
	}

	l = setup(t, "minus")
	back := l.Runs + "/" + l.id("minus")
	app.Must(t, os.RemoveAll(back))
	h = l.register(l.hypothesis(q))
	if h.Timing != Unknown {
		t.Fatal("lost run", h.Timing)
	}
	equal(t, h.Prior, []Prior{{Run: l.id("minus"), Why: "unknown_run"}})
	l.arrive("again")
	l.clock.at = ended(t, l.set, "again").Add(time.Hour)
	l.wants(l.evaluate(h), Unknown, Consistent, Consistent)
}

// A run that had ended before the registration turns up later, for example from
// another machine.
func TestTimingLateRun(t *testing.T) {
	l := setup(t)
	l.clock.at = ended(t, l.set, "minus").Add(time.Hour)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	if h.Timing != ExAnte {
		t.Fatal(h.Timing)
	}
	l.arrive("settings")
	l.wants(l.evaluate(h), ExAnte, NoEligibleRun)
	l.arrive("minus")
	e := l.evaluate(h)
	if e.Timing != PostHoc || len(e.Prior) != 1 || len(e.Results) != 2 {
		t.Fatalf("%+v", e)
	}
}

func TestDeviations(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	l.arrive("settings", "level", "common")
	e := l.evaluate(h)
	got := map[string][]string{}
	for _, r := range e.Results {
		if r.Verdict != Contradicts || r.Counts {
			t.Fatalf("%+v", r)
		}
		got[r.Run] = r.Deviations
	}
	equal(t, got, map[string][]string{l.id("settings"): {"settings", "sample"}, l.id("level"): {"settings", "level"}, l.id("common"): {"settings", "sample"}})
	if e.Result != NoEligibleRun {
		t.Fatal(e.Result)
	}
	l.arrive("minus")
	l.wants(l.evaluate(h), ExAnte, Contradicts, Contradicts, Contradicts, Contradicts, Contradicts)

	// The level alone is enough, and so is the sample.
	for _, edit := range []func(*Prediction){func(p *Prediction) { p.Level = .9 }, func(p *Prediction) { p.Sample.SHA256 = strings.Repeat("0", 64) }} {
		l := setup(t)
		q := l.predict("minus", "positive")
		edit(&q)
		h := l.register(l.hypothesis(q))
		l.arrive("minus")
		if e := l.evaluate(h); e.Result != NoEligibleRun || len(e.Results) != 1 || len(e.Results[0].Deviations) != 1 {
			t.Fatalf("%+v", e)
		}
	}
}

func TestObserved(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	e := l.evaluate(h)
	m := l.model("minus")
	i := m.Report.Inference
	equal(t, e.Results, []Judged{{Result: Result{l.id("minus"), m.RunSHA256, m.ModelSHA256, ended(t, l.set, "minus"), Observed{i.Estimate, i.CI, i.Level, m.Report.N}, Consistent, []string{}}, Counts: true}})
}

// Later runs that agree do not make a contradiction go away, wherever its run is.
func TestContradictionStays(t *testing.T) {
	l := setup(t)
	bad := l.id("minus")
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	l.arrive("minus")
	l.wants(l.evaluate(h), ExAnte, Contradicts, Contradicts)
	l.arrive("plus")
	e := l.evaluate(h)
	if e.Result != Contradicts || len(e.Results) != 2 || len(e.Unproven) != 0 {
		t.Fatalf("%+v", e)
	}
	_, err := l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "后来成立了"})
	refused(t, err, ErrContradicted)

	check := func(why string) {
		t.Helper()
		e := l.evaluate(h)
		if e.Result != Contradicts || len(e.Results) != 2 {
			t.Fatalf("%+v", e)
		}
		for _, r := range e.Results {
			if r.Run == bad && (r.Doubt != why || !r.Counts || r.Verdict != Contradicts) || r.Run != bad && r.Doubt != "" {
				t.Fatalf("%+v", r)
			}
		}
	}
	app.Quarantine(t, l.Workspace, bad)
	check("untrusted")
	app.Must(t, os.RemoveAll(l.Runs+"/"+bad))
	check("unknown_run")
}

// A result that agreed does not count once its run cannot be trusted.
func TestSupportLapses(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	_, err := l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "还没有运行"})
	refused(t, err, ErrUnsupported)
	l.arrive("minus")
	v, err := l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	app.Must(t, err)
	if v.State != Supported {
		t.Fatal(v.State)
	}
	if e := l.evaluate(h); e.Result != Consistent || e.State != Supported || e.Lapsed {
		t.Fatalf("%+v", e)
	}
	app.Quarantine(t, l.Workspace, l.id("minus"))
	e := l.evaluate(h)
	l.wants(e, ExAnte, NoEligibleRun, Consistent)
	if r := e.Results[0]; r.Doubt != "untrusted" || r.Counts || e.State != Active || !e.Lapsed {
		t.Fatalf("%+v", e)
	}

	// The other way to lose it: a run against the prediction.
	l = setup(t)
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	_, err = l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	app.Must(t, err)
	l.arrive("plus")
	if e = l.evaluate(h); e.Result != Contradicts || !e.Lapsed {
		t.Fatalf("%+v", e)
	}
	if v, err = l.Hypothesis(study, h.ID, 1); err != nil || v.State != Active || !v.Contradicted {
		t.Fatal(v.State, err)
	}
}

// A run that disappears before anybody evaluated it may have been the one that
// speaks against the prediction.
func TestLostRun(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus", "plus")
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("plus")))
	e := l.evaluate(h)
	l.wants(e, ExAnte, Inconclusive, Consistent)
	equal(t, e.Unproven, []Prior{{Run: l.id("plus"), Why: "unknown_run"}})
}

func TestZero(t *testing.T) {
	l := setup(t)
	q := l.predict("wide", "zero")
	_, e := l.Hypothesize(study, me, l.hypothesis(q))
	refused(t, e, ErrEquivalence)
	bounds := func(low, high float64) HypothesisView {
		q.Equivalence = &Bounds{&low, &high}
		return l.register(l.hypothesis(q))
	}
	narrow, wide, far := bounds(-.01, .01), bounds(-1e6, 1e6), bounds(1e6, 2e6)
	l.arrive("wide")
	l.wants(l.evaluate(narrow), ExAnte, Inconclusive, Inconclusive)
	l.wants(l.evaluate(wide), ExAnte, Consistent, Consistent)
	l.wants(l.evaluate(far), ExAnte, Contradicts, Contradicts)
}

func TestVerdict(t *testing.T) {
	low, high := -1.0, 1.0
	bounds := &Bounds{&low, &high}
	for _, x := range []struct{ direction, low, high, want string }{
		{"positive", "0.1", "2", Consistent}, {"positive", "-2", "-0.1", Contradicts}, {"positive", "-1", "1", Inconclusive}, {"positive", "0", "1", Inconclusive}, {"positive", "-1", "0", Inconclusive},
		{"negative", "0.1", "2", Contradicts}, {"negative", "-2", "-0.1", Consistent}, {"negative", "-1", "0", Inconclusive},
		{"zero", "-1", "1", Consistent}, {"zero", "-0.5", "2", Inconclusive}, {"zero", "1.1", "2", Contradicts}, {"zero", "-3", "-1.1", Contradicts}, {"zero", "1", "2", Inconclusive}, {"zero", "-3", "3", Inconclusive},
	} {
		p := Prediction{Direction: x.direction}
		if x.direction == "zero" {
			p.Equivalence = bounds
		}
		if got, e := p.verdict([]json.Number{json.Number(x.low), json.Number(x.high)}); e != nil || got != x.want {
			t.Errorf("%+v: %s %v", x, got, e)
		}
	}
	if _, e := (Prediction{Direction: "positive"}).verdict([]json.Number{"1"}); !errors.Is(e, refs.ErrDamaged) {
		t.Fatal(e)
	}
}

func TestNarrow(t *testing.T) {
	l := setup(t)
	first := l.register(l.hypothesis(l.predict("minus", "positive")))
	l.arrive("minus")
	e1 := l.evaluate(first)
	narrow := l.hypothesis(l.predict("settings", "positive"))
	narrow.ID, narrow.BaseVersion, narrow.Reason = first.ID, 1, "只看另一设定"
	bad := narrow
	bad.Reason = ""
	_, e := l.Hypothesize(study, me, bad)
	refused(t, e, refs.ErrInvalid)
	_, e = l.Hypothesize(study, other, narrow)
	refused(t, e, refs.ErrIdentity)

	l.clock.at = ended(t, l.set, "minus").Add(time.Minute)
	second := l.register(narrow)
	if second.Version != 2 || !second.Respecified || !second.At.Equal(l.clock.at) || second.Timing != ExAnte {
		t.Fatalf("%+v", second)
	}
	old, e := l.Hypothesis(study, first.ID, 1)
	app.Must(t, e)
	if old.State != Narrowed || !old.Contradicted {
		t.Fatalf("%+v", old)
	}
	equal(t, old.Hypothesis, first.Hypothesis)
	equal(t, l.evaluate(old).Results, e1.Results)

	// The new version cannot come out of the shadow by another one.
	third := narrow
	third.RequestID, third.BaseVersion = l.next("hyp"), 2
	if v := l.register(third); !v.Respecified {
		t.Fatal("forgot the contradiction")
	}
	var stale *refs.Stale
	third.RequestID = l.next("hyp")
	if _, e = l.Hypothesize(study, me, third); !errors.As(e, &stale) {
		t.Fatal(e)
	}
}

// Nobody has asked for the evaluation when the next version is made.
func TestRespecifiedUnasked(t *testing.T) {
	l := setup(t)
	first := l.register(l.hypothesis(l.predict("minus", "positive")))
	l.arrive("minus")
	next := l.hypothesis(l.predict("settings", "positive"))
	next.ID, next.BaseVersion, next.Reason = first.ID, 1, "收窄"
	if v := l.register(next); !v.Respecified {
		t.Fatal("not marked")
	}
	// The result is on record by now.
	if v, e := l.Hypothesis(study, first.ID, 1); e != nil || !v.Contradicted {
		t.Fatal(v, e)
	}
}

func TestHypothesisFields(t *testing.T) {
	l := setup(t)
	good := l.hypothesis(l.predict("minus", "positive"))
	low, high := .1, -.1
	for name, edit := range map[string]func(*HypothesisRequest){
		"statement":   func(q *HypothesisRequest) { q.Statement = "" },
		"outcome":     func(q *HypothesisRequest) { q.Prediction.Estimand.Outcome = "" },
		"other term":  func(q *HypothesisRequest) { q.Prediction.Estimand.Term = "z" },
		"direction":   func(q *HypothesisRequest) { q.Prediction.Direction = "up" },
		"level":       func(q *HypothesisRequest) { q.Prediction.Level = 0 },
		"sample":      func(q *HypothesisRequest) { q.Prediction.Sample.SHA256 = "" },
		"sample kind": func(q *HypothesisRequest) { q.Prediction.Sample.Kind = "rows" },
		"settings":    func(q *HypothesisRequest) { q.Prediction.Settings.Engine = "" },
		"no change":   func(q *HypothesisRequest) { q.WouldChangeMind = nil },
		"blank":       func(q *HypothesisRequest) { q.WouldChangeMind = []Change{{"alt", " ", "run"}} },
		"bounds": func(q *HypothesisRequest) {
			q.Prediction.Direction, q.Prediction.Equivalence = "zero", &Bounds{&low, &high}
		},
		"half bounds": func(q *HypothesisRequest) {
			q.Prediction.Direction, q.Prediction.Equivalence = "zero", &Bounds{High: &low}
		},
		"idle bounds": func(q *HypothesisRequest) { q.Prediction.Equivalence = &Bounds{&high, &low} },
		"base":        func(q *HypothesisRequest) { q.BaseVersion = 1 },
	} {
		q := good
		q.RequestID = l.next("bad")
		edit(&q)
		if _, e := l.Hypothesize(study, me, q); !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	if list, _, e := l.Hypotheses(study); e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}

	// A request that leaves a setting out is not read as one that sets it to null.
	raw, e := json.Marshal(good)
	app.Must(t, e)
	var back HypothesisRequest
	app.Must(t, refs.Parse(raw, &back))
	equal(t, back, good)
	for _, cut := range []string{`"weights":null,`, `,"cluster":null`, `"engine":"python",`, `"fixed_effects":["app","month"],`} {
		if strings.Count(string(raw), cut) != 1 {
			t.Fatal("no " + cut)
		}
		if e = refs.Parse([]byte(strings.Replace(string(raw), cut, "", 1)), &back); e == nil {
			t.Error("accepted without " + cut)
		}
	}

	first := l.register(good)
	again, e := l.Hypothesize(study, me, good)
	app.Must(t, e)
	equal(t, again, first)
	good.Statement = "换了内容"
	_, e = l.Hypothesize(study, me, good)
	refused(t, e, refs.ErrConflict)
}

func TestStates(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	set := func(by refs.Actor, version int, state, reason string) (HypothesisView, error) {
		return l.SetState(study, by, h.ID, StateRequest{l.next("state"), version, state, reason})
	}
	_, e := set(other, 1, Deferred, "合成")
	refused(t, e, refs.ErrIdentity)
	for _, x := range []struct {
		state, reason string
	}{{"success", "合成"}, {Narrowed, "合成"}, {Deferred, ""}} {
		_, e = set(me, 1, x.state, x.reason)
		refused(t, e, refs.ErrInvalid)
	}
	_, e = set(me, 2, Deferred, "合成")
	refused(t, e, refs.ErrNotFound)
	for _, state := range []string{Deferred, Active, Ended, Failed} {
		if v, e := set(me, 1, state, "合成 "+state); e != nil || v.State != state || v.StateReason != "合成 "+state {
			t.Fatal(v.State, e)
		}
	}
	m := l.material("measure", "study-A", "published")
	q := CheckRequest{l.next("check"), 1, Check{"measurement", "量表有误差", []string{m.ID}}}
	_, e = l.AddCheck(study, other, h.ID, q)
	refused(t, e, refs.ErrIdentity)
	v, e := l.AddCheck(study, me, h.ID, q)
	app.Must(t, e)
	equal(t, v.Checks, []Check{q.Check})
	equal(t, l.evaluate(h).Checks, []Check{q.Check})
	q.RequestID, q.Check.Evidence = l.next("check"), []string{"e-nobody"}
	_, e = l.AddCheck(study, me, h.ID, q)
	refused(t, e, refs.ErrNotFound)
}

// Nobody sees a result that is not on record.
func TestEvaluateRecords(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	l.arrive("minus")
	log := "reasoning/" + study.Dir() + "/hypotheses/" + h.ID + "/events.jsonl"
	l.crash("committed", func() error { _, e := l.Evaluate(study, h.ID, 1); return e })
	first := l.evaluate(h)
	lines := strings.Count(string(readFile(t, l.Workspace+"/"+log)), "\n")
	if lines != 1 {
		t.Fatal(lines)
	}
	equal(t, l.evaluate(h), first)
	if n := strings.Count(string(readFile(t, l.Workspace+"/"+log)), "\n"); n != 1 {
		t.Fatal("recorded twice", n)
	}

	l.arrive("plus")
	app.Must(t, os.Chmod(l.Workspace+"/intents/"+study.Dir(), 0500))
	e, err := l.Evaluate(study, h.ID, 1)
	app.Must(t, os.Chmod(l.Workspace+"/intents/"+study.Dir(), 0700))
	if err == nil || len(e.Results) != 0 || e.Result != "" {
		t.Fatalf("%+v %v", e, err)
	}
}

// Reads the hypotheses of the sample. Its runs use the other engine, which only
// changes who computes: here the settings name the engine of the runs in the lab.
func TestHypothesisSample(t *testing.T) {
	type item struct {
		HypothesisRequest
		ID           string `json:"id"`
		Spec, Timing string
		RegisteredAt time.Time `json:"registered_at"`
	}
	var list []item
	var want struct{ Hypotheses map[string][3]any }
	readJSON(t, root+"/examples/p07-app/hypotheses.json", &list)
	readJSON(t, root+"/examples/p07-app/expected.json", &want)
	runs := map[string]string{"s001": "minus", "s003": "settings", "s019": "level", "s017": "wide"}
	if len(list) != 6 || len(want.Hypotheses) != 6 {
		t.Fatal("the sample has other cases now")
	}
	for _, x := range list {
		t.Run(x.ID, func(t *testing.T) {
			l := setup(t)
			w := want.Hypotheses[x.ID]
			at := ended(t, l.set, runs[x.Spec])
			if x.Timing == PostHoc {
				l.arrive(runs[x.Spec])
				l.clock.at = at.Add(time.Hour)
			}
			q := l.hypothesis(x.Prediction)
			q.Statement, q.WouldChangeMind = x.Statement, x.WouldChangeMind
			q.Prediction.Settings.Engine = "python"
			h, e := l.Hypothesize(study, me, q)
			if w[1] == "invalid" {
				refused(t, e, ErrEquivalence)
				return
			}
			app.Must(t, e)
			if x.Timing != PostHoc {
				l.arrive(runs[x.Spec])
			}
			r := l.evaluate(h)
			if len(r.Results) != 1 || r.Timing != w[0] || r.Results[0].Verdict != w[1] {
				t.Fatalf("%+v, want %v", r, w)
			}
			equal[any](t, r.Results[0].Deviations, w[2])
		})
	}
}
