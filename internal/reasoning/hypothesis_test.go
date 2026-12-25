package reasoning

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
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
	for _, edit := range []func(*Prediction){func(p *Prediction) { p.Level = "0.9" }, func(p *Prediction) { p.Sample.SHA256 = strings.Repeat("0", 64) }} {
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
	bounds := func(low, high Number) HypothesisView {
		q.Equivalence = &Bounds{low, high}
		return l.register(l.hypothesis(q))
	}
	narrow, wide, far := bounds("-0.01", "0.01"), bounds("-1e6", "1e6"), bounds("1e6", "2e6")
	l.arrive("wide")
	l.wants(l.evaluate(narrow), ExAnte, Inconclusive, Inconclusive)
	l.wants(l.evaluate(wide), ExAnte, Consistent, Consistent)
	l.wants(l.evaluate(far), ExAnte, Contradicts, Contradicts)
}

func TestVerdict(t *testing.T) {
	bounds := &Bounds{"-1", "1"}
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
	low, high := Number("0.1"), Number("-0.1")
	for name, edit := range map[string]func(*HypothesisRequest){
		"statement":   func(q *HypothesisRequest) { q.Statement = "" },
		"outcome":     func(q *HypothesisRequest) { q.Prediction.Estimand.Outcome = "" },
		"other term":  func(q *HypothesisRequest) { q.Prediction.Estimand.Term = "z" },
		"direction":   func(q *HypothesisRequest) { q.Prediction.Direction = "up" },
		"level":       func(q *HypothesisRequest) { q.Prediction.Level = "0" },
		"sample":      func(q *HypothesisRequest) { q.Prediction.Sample.SHA256 = "" },
		"sample kind": func(q *HypothesisRequest) { q.Prediction.Sample.Kind = "rows" },
		"settings":    func(q *HypothesisRequest) { q.Prediction.Settings.Engine = "" },
		"no change":   func(q *HypothesisRequest) { q.WouldChangeMind = nil },
		"blank":       func(q *HypothesisRequest) { q.WouldChangeMind = []Change{{"alt", " ", "run"}} },
		"bounds": func(q *HypothesisRequest) {
			q.Prediction.Direction, q.Prediction.Equivalence = "zero", &Bounds{low, high}
		},
		"half bounds": func(q *HypothesisRequest) {
			q.Prediction.Direction, q.Prediction.Equivalence = "zero", &Bounds{High: low}
		},
		"idle bounds": func(q *HypothesisRequest) { q.Prediction.Equivalence = &Bounds{high, low} },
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

// Two versions are there before the run that contradicts them. Making a third one
// puts a result on record for each.
func TestNarrowLate(t *testing.T) {
	made := func(l *lab, id string) {
		t.Helper()
		for n, want := range map[int]bool{1: true, 2: true, 3: false} {
			if v, e := l.Hypothesis(study, id, n); e != nil || v.Contradicted != want || v.Respecified != (n == 3) {
				t.Errorf("%d: %v %+v", n, e, v)
			}
		}
	}
	narrower := func(l *lab, id string, base int) HypothesisRequest {
		q := l.hypothesis(l.predict("minus", "positive"))
		q.ID, q.BaseVersion, q.Reason = id, base, "收窄"
		return q
	}
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	l.register(narrower(l, h.ID, 1))
	l.arrive("minus")
	_, e := l.Hypothesize(study, me, narrower(l, h.ID, 2))
	app.Must(t, e)
	made(l, h.ID)

	l = setup(t)
	h, _, r, _ := l.rejected()
	l.register(narrower(l, h.ID, 1))
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	l.arrive("minus")
	_, e = l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	made(l, h.ID)
}

// The archive is an older one than the record, which still has what a run said.
func TestPriorOnRecord(t *testing.T) {
	recorded := func(l *lab, name string, list ...HypothesisView) {
		t.Helper()
		l.arrive(name)
		l.clock.at = ended(t, l.set, name).Add(time.Hour)
		for _, h := range list {
			if e := l.evaluate(h); len(e.Results) != 1 {
				t.Fatal(e.Results)
			}
		}
		if v := l.register(l.hypothesis(l.predict(name, "negative"))); v.Timing != PostHoc || len(v.Prior) != 1 || v.Prior[0].Why != "trusted" {
			t.Error("while the archive has it:", v.Timing, v.Prior)
		}
		l.Runs = t.TempDir()
		l.open()
	}
	lost := func(l *lab, id string, version int, name string) {
		t.Helper()
		e, err := l.Evaluate(study, id, version)
		app.Must(t, err)
		v, err := l.Hypothesis(study, id, version)
		app.Must(t, err)
		x := l.run(name)
		if want := []Prior{{x.Run, x.RunSHA256, "unknown_run"}}; e.Timing != Unknown || v.Timing != Unknown || !slices.Equal(v.Prior, want) {
			t.Errorf("%s %s %v", e.Timing, v.Timing, v.Prior)
		}
	}
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "positive")))
	recorded(l, "minus", h, l.register(l.hypothesis(l.predict("minus", "negative"))))
	q := l.hypothesis(l.predict("minus", "positive"))
	q.ID, q.BaseVersion, q.Reason = h.ID, 1, "收窄"
	_, e := l.Hypothesize(study, me, q)
	app.Must(t, e)
	lost(l, h.ID, 2, "minus")
	if v, e := l.Hypothesis(study, h.ID, 1); e != nil || !v.Contradicted {
		t.Error("the result left the record", e)
	}
	lost(l, l.register(l.hypothesis(l.predict("minus", "negative"))).ID, 1, "minus")
	if v := l.register(l.hypothesis(l.predict("settings", "negative"))); v.Timing != ExAnte {
		t.Error("another specification:", v.Timing, v.Prior)
	}
	// Nobody knows what else a damaged hypothesis had on record.
	back := l.spoil("reasoning/"+study.Dir()+"/hypotheses/"+h.ID+"/events.jsonl", removed)
	if v := l.register(l.hypothesis(l.predict("settings", "negative"))); v.Timing != Unknown {
		t.Error("beside a damaged one:", v.Timing)
	}
	back()

	l = setup(t)
	h, _, r, _ := l.rejected()
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	recorded(l, "minus", h)
	_, e = l.confirm(x.ID, []string{"short"})
	app.Must(t, e)
	lost(l, h.ID, 2, "minus")

	// This one had other settings than registered, and the record does not say which.
	l = setup(t)
	recorded(l, "settings", l.register(l.hypothesis(l.predict("minus", "negative"))))
	lost(l, l.register(l.hypothesis(l.predict("settings", "negative"))).ID, 1, "settings")
	if v := l.register(l.hypothesis(l.predict("minus", "negative"))); v.Timing != ExAnte {
		t.Error("not the same settings:", v.Timing, v.Prior)
	}

	// Another term of the same model is another question.
	l = setup(t)
	p := l.predict("wide", "positive")
	recorded(l, "wide", l.register(l.hypothesis(p)))
	i := slices.IndexFunc(p.Settings.Terms, func(term string) bool { return term != p.Estimand.Term })
	p.Estimand.Term = p.Settings.Terms[i]
	if v := l.register(l.hypothesis(p)); v.Timing != ExAnte {
		t.Error("another term:", v.Timing, v.Prior)
	}

	// The run came after the archive was read. It is there, and not lost.
	l = setup(t)
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	s := l.behind(nil, func() {
		l.arrive("minus")
		l.evaluate(h)
	})
	if v, e := s.Hypothesize(study, me, l.hypothesis(l.predict("minus", "positive"))); e != nil || v.Timing != PostHoc {
		t.Error("recorded meanwhile:", v.Timing, e)
	}
}

// The model of a run changed in the archive before the run ended. It estimated
// something all the same, and nobody can say what.
func TestChangedModel(t *testing.T) {
	l := setup(t)
	l.clock.at = time.Now().Add(time.Hour)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	id, e := app.Archive(root, l.Runs, app.Case{Manifest: "s002", Failed: true,
		Files: then(`import glob; [open(p,"a").write(" ") for p in glob.glob("` + l.Runs + `/.tmp-*/evidence/files/model.json")]`)})
	app.Must(t, e)
	v, e := baseline.OpenVerified(l.Runs + "/" + id)
	app.Must(t, e)
	if len(v.Record.EvidenceChanged) != 1 || v.Estimate.Reason != "" {
		t.Fatal(v.Record.EvidenceChanged, v.Estimate)
	}
	v.Close()
	refused(t, trust.Run(l.Runs, l.Workspace, study, id, app.SHA(t, l.Runs, id)), trust.ErrUntrusted)
	// A run without a model never said what it estimated.
	_, e = app.Archive(root, l.Runs, app.Case{Manifest: "s003", Failed: true, Edit: func(m map[string]any) {
		m["files"] = slices.DeleteFunc(m["files"].([]any), func(f any) bool { return f.(map[string]any)["path"] == "model.json" })
		delete(m["reference"].(map[string]any)["file_sha256"].(map[string]any), "model.json")
	}})
	app.Must(t, e)
	if h.Timing != ExAnte {
		t.Fatal(h.Timing)
	}
	want := []Prior{{Run: id, Why: "unknown_run"}}
	if e := l.evaluate(h); e.Timing != Unknown || !slices.Equal(e.Prior, want) || !slices.Equal(e.Unproven, want) || len(e.Results) != 0 {
		t.Errorf("%+v", e)
	}
	for _, v := range append(l.both(h.ID), l.register(l.hypothesis(l.predict("minus", "negative")))) {
		if v.Timing != Unknown || !slices.Equal(v.Prior, want) {
			t.Error(v.Timing, v.Prior)
		}
	}
}

// What an evaluation found out about the time holds for every reader, also when
// the run is gone.
func TestTimingKept(t *testing.T) {
	l := setup(t)
	l.clock.at = ended(t, l.set, "minus").Add(time.Hour)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	first := l.evaluate(h)
	check := func() {
		t.Helper()
		v, e := l.Hypothesis(study, h.ID, 1)
		app.Must(t, e)
		list, _, e := l.Hypotheses(study)
		if e != nil || len(list) != 1 {
			t.Fatal(e)
		}
		for name, x := range map[string]struct {
			timing string
			prior  []Prior
		}{"one": {v.Timing, v.Prior}, "list": {list[0].Timing, list[0].Prior}, "evaluation": {l.evaluate(h).Timing, l.evaluate(h).Prior}} {
			if x.timing != PostHoc || !slices.Equal(x.prior, first.Prior) || len(x.prior) != 1 {
				t.Errorf("%s: %s %v", name, x.timing, x.prior)
			}
		}
	}
	check()
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("minus")))
	check()
	// What was known at the registration stays beside it, once.
	for _, gone := range []bool{false, true} {
		l = setup(t, "again")
		app.Quarantine(t, l.Workspace, l.id("again"))
		l.clock.at = ended(t, l.set, "again").Add(time.Hour)
		h = l.register(l.hypothesis(l.predict("minus", "negative")))
		l.arrive("minus")
		if gone {
			app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("again")))
		}
		if e := l.evaluate(h); h.Timing != Unknown || e.Timing != PostHoc || len(e.Prior) != 2 {
			t.Error(h.Timing, e.Timing, e.Prior)
		}
	}
	// Without a clock to go by, nothing can be said about what came before.
	l = setup(t)
	l.clock.at, l.clock.untrusted = ended(t, l.set, "minus").Add(time.Hour), true
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	if e := l.evaluate(h); e.Timing != Unknown {
		t.Error(e.Timing)
	}
	// The same for one that nobody can judge any more.
	l = setup(t)
	l.clock.at = ended(t, l.set, "minus").Add(time.Hour)
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	app.Quarantine(t, l.Workspace, l.id("minus"))
	if e := l.evaluate(h); e.Timing != Unknown {
		t.Fatal(e.Timing)
	}
	if v, e := l.Hypothesis(study, h.ID, 1); e != nil || v.Timing != Unknown || len(v.Prior) != 1 {
		t.Error(v.Timing, v.Prior, e)
	}
}

// Support that lapsed looks the same to every reader and does not come back by
// itself.
func TestLapsedEverywhere(t *testing.T) {
	support := func(l *lab) HypothesisView {
		t.Helper()
		h := l.register(l.hypothesis(l.predict("minus", "negative")))
		l.arrive("minus")
		_, e := l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
		app.Must(t, e)
		return h
	}
	check := func(name string, l *lab, h HypothesisView) {
		t.Helper()
		v, e := l.Hypothesis(study, h.ID, 1)
		app.Must(t, e)
		list, _, e := l.Hypotheses(study)
		app.Must(t, e)
		if x := l.evaluate(h); v.State != Active || list[0].State != Active || x.State != Active || !x.Lapsed {
			t.Errorf("%s: one %s, list %s, evaluation %s %v", name, v.State, list[0].State, x.State, x.Lapsed)
		}
	}
	l := setup(t)
	h := support(l)
	app.Quarantine(t, l.Workspace, l.id("minus"))
	check("nobody evaluated", l, h)
	check("evaluated", l, h)
	app.Must(t, os.Remove(l.Workspace+"/quarantine/"+l.id("minus")+".json"))
	check("released", l, h) // it is for the researcher to say so again
	_, e := l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	app.Must(t, e)
	if v, e := l.Hypothesis(study, h.ID, 1); e != nil || v.State != Supported || v.Lapsed {
		t.Errorf("supported again: %s %v %v", v.State, v.Lapsed, e)
	}
	app.Quarantine(t, l.Workspace, l.id("minus"))
	l.evaluate(h)
	app.Must(t, os.Remove(l.Workspace+"/quarantine/"+l.id("minus")+".json"))
	check("lapsed a second time", l, h)

	l = setup(t)
	h = support(l)
	l.arrive("plus")
	l.evaluate(h)
	check("contradicted", l, h)
	check("contradicted, again", l, h)

	// A run got lost that nobody had evaluated, and only an evaluation finds out.
	l = setup(t)
	h = support(l)
	l.arrive("plus")
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("plus")))
	l.evaluate(h)
	check("lost run", l, h)
}

// A run ends after the archive was read and before the hypothesis is stored. The
// prediction was made by then, so the run is a test of it.
func TestRunMeanwhile(t *testing.T) {
	l := setup(t)
	calls, last := 0, 0
	l.clock.call = func() { calls++ }
	l.register(l.hypothesis(l.predict("settings", "negative")))
	calls, last = 0, calls // of which the last one is just before the storing
	l.clock.call = func() {
		if calls++; calls == last {
			l.arrive("minus")
			l.clock.at = ended(t, l.set, "minus").Add(time.Minute)
		}
	}
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.clock.call = nil
	if h.Timing != ExAnte || !h.Wall.Before(ended(t, l.set, "minus")) {
		t.Error("registered as of a time that was not checked", h.Timing, h.Wall)
	}
	l.wants(l.evaluate(h), ExAnte, Consistent, Consistent)
}

// amended writes a request with another text in one place and reads it back.
func (l *lab) amended(q HypothesisRequest, old, next string) (HypothesisRequest, error) {
	l.t.Helper()
	b, e := json.Marshal(q)
	app.Must(l.t, e)
	if strings.Count(string(b), old) != 1 {
		l.t.Fatalf("no %s in %s", old, b)
	}
	var out HypothesisRequest
	return out, refs.Parse([]byte(strings.Replace(string(b), old, next, 1)), &out)
}

// Numbers are compared as they are written.
func TestExact(t *testing.T) {
	l := setup(t)
	good := l.hypothesis(l.predict("minus", "negative"))
	views := map[string]HypothesisView{}
	for _, level := range []string{"0.95", "0.9500", "95e-2", "0.95000000000000001"} {
		good.RequestID = l.next("hyp")
		q, e := l.amended(good, `"level":0.95`, `"level":`+level)
		app.Must(t, e)
		views[level] = l.register(q)
	}
	l.arrive("minus")
	for level, h := range views {
		want := []string{}
		if level == "0.95000000000000001" {
			want = []string{"level"}
		}
		if r := l.evaluate(h).Results; len(r) != 1 || !slices.Equal(r[0].Deviations, want) {
			t.Errorf("%s: %+v", level, r)
		}
	}
	for _, level := range []string{`"0.95"`, "1", "0", "-0.5", "1e-999999999", "1e999999999", "1.0000000000000000001", "null"} {
		q, e := l.amended(good, `"level":0.95`, `"level":`+level)
		if q.RequestID = l.next("bad"); e == nil {
			_, e = l.Hypothesize(study, me, q)
		}
		if !errors.Is(e, refs.ErrInvalid) {
			t.Errorf("%s: %v", level, e)
		}
	}
	zero := func(low, high string) (HypothesisRequest, error) {
		q := l.hypothesis(l.predict("minus", "zero"))
		return l.amended(q, `"equivalence":null`, `"equivalence":{"low":`+low+`,"high":`+high+`}`)
	}
	for _, x := range []struct{ low, high, from, to, want string }{
		{"-0.1", "0.1", "0.09", "0.100000000000000001", Inconclusive},
		{"-0.1", "0.1", "0.09", "0.10", Consistent},
		{"-0.1", "0.1", "-0.1", "0.1", Consistent},
		{"-0.1", "0.1", "0.1", "0.2", Inconclusive},
		{"-0.1", "0.1", "0.100000000000000001", "0.2", Contradicts},
	} {
		q, e := zero(x.low, x.high)
		app.Must(t, e)
		if got, e := q.Prediction.verdict([]json.Number{json.Number(x.from), json.Number(x.to)}); e != nil || got != x.want {
			t.Errorf("%+v: %s %v", x, got, e)
		}
	}
	for _, x := range [][2]string{{"0.1", "0.10"}, {`"-0.1"`, "0.1"}, {"-1e999999999", "0.1"}} {
		q, e := zero(x[0], x[1])
		if e == nil {
			_, e = l.Hypothesize(study, me, q)
		}
		if !errors.Is(e, refs.ErrInvalid) {
			t.Error(x, e)
		}
	}
	for _, x := range []string{"1e-999999999", "1e-1001", "NaN", "0x1p3", "1/3", ""} {
		if got, e := (Prediction{Direction: "positive"}).verdict([]json.Number{json.Number(x), "2"}); e == nil {
			t.Error(x, got)
		}
	}
}

// The frame is what was estimated on, and the script may say otherwise elsewhere.
func TestFrameKeys(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("wide", "positive")))
	l.arrive("less")
	r := l.evaluate(h)
	if len(r.Results) != 1 || !slices.Equal(r.Results[0].Deviations, []string{"sample"}) || r.Result != NoEligibleRun {
		t.Fatalf("%+v", r)
	}
	l.arrive("moved")
	r = l.evaluate(h)
	if len(r.Results) != 2 || !slices.ContainsFunc(r.Results, func(x Judged) bool { return x.Run == l.id("moved") && x.Counts }) {
		t.Fatalf("%+v", r)
	}
}

// both reads a hypothesis alone and from the list.
func (l *lab) both(id string) []HypothesisView {
	l.t.Helper()
	v, e := l.Hypothesis(study, id, 1)
	app.Must(l.t, e)
	list, _, e := l.Hypotheses(study)
	app.Must(l.t, e)
	i := slices.IndexFunc(list, func(x HypothesisView) bool { return x.ID == id })
	return []HypothesisView{v, list[i]}
}

func (l *lab) support(h HypothesisView) error {
	_, e := l.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	return e
}

// To refuse a state is not to forget why. What spoke against it is on record then,
// and the state is not.
func TestRefusedSupport(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	app.Must(t, l.support(h))
	l.arrive("plus")
	refused(t, l.support(h), ErrContradicted)
	app.Quarantine(t, l.Workspace, l.id("plus"))
	l.open()
	for _, v := range l.both(h.ID) {
		if v.State != Active || !v.Lapsed || !v.Contradicted {
			t.Errorf("after the contradiction: %s %v %v", v.State, v.Lapsed, v.Contradicted)
		}
	}
	if e := l.evaluate(h); e.Result != Contradicts {
		t.Error(e.Result)
	}
	log := string(readFile(t, l.Workspace+"/reasoning/"+study.Dir()+"/hypotheses/"+h.ID+"/events.jsonl"))
	if n := strings.Count(log, `"state":"supported"`); n != 1 {
		t.Error("the refused state was written", n)
	}

	l = setup(t)
	l.clock.at = ended(t, l.set, "minus").Add(time.Hour)
	h = l.register(l.hypothesis(l.predict("minus", "positive")))
	l.arrive("minus")
	refused(t, l.support(h), ErrContradicted)
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("minus")))
	for _, v := range l.both(h.ID) {
		if v.Timing != PostHoc || len(v.Prior) != 1 {
			t.Errorf("a run from before the registration: %s %v", v.Timing, v.Prior)
		}
	}

	l = setup(t)
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	app.Must(t, l.support(h))
	app.Quarantine(t, l.Workspace, l.id("minus"))
	refused(t, l.support(h), ErrUnsupported)
	app.Must(t, os.Remove(l.Workspace+"/quarantine/"+l.id("minus")+".json"))
	for _, v := range l.both(h.ID) {
		if v.State != Active || !v.Lapsed {
			t.Errorf("after the quarantine: %s %v", v.State, v.Lapsed)
		}
	}
}

// Of a run that got lost, its receipt still says when it ended. One from before the
// registration may have shown its result by then.
func TestTimingLostRun(t *testing.T) {
	receipts := func(l *lab, edit func(string) string) {
		t.Helper()
		name := l.Runs + "/RECEIPTS.jsonl"
		app.Must(t, os.WriteFile(name, []byte(edit(string(readFile(t, name)))), 0600))
	}
	said := regexp.MustCompile(`"ended_at":"[^"]*"`)
	for name, x := range map[string]struct {
		after time.Duration // of the registration, seen from the end of the run
		edit  func(string) string
		want  string
	}{
		"before":       {0, nil, Unknown},
		"long before":  {time.Hour, nil, Unknown},
		"later":        {-time.Hour, nil, ExAnte},
		"no time":      {-time.Hour, func(s string) string { return said.ReplaceAllString(s, `"ended_at":""`) }, Unknown},
		"no text":      {-time.Hour, func(s string) string { return said.ReplaceAllString(s, `"ended_at":0`) }, Unknown},
		"too large":    {-time.Hour, func(s string) string { return said.ReplaceAllString(s, `"ended_at":1e1000`) }, Unknown},
		"two receipts": {-time.Hour, func(s string) string { return s + said.ReplaceAllString(s, `"ended_at":"2100-01-01T00:00:00Z"`) }, Unknown},
	} {
		l := setup(t)
		l.clock.at = ended(t, l.set, "minus").Add(x.after)
		h := l.register(l.hypothesis(l.predict("minus", "positive")))
		if h.Timing != ExAnte {
			t.Fatal(name, h.Timing)
		}
		l.arrive("minus")
		if x.edit != nil {
			receipts(l, x.edit)
		}
		app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("minus")))
		lost := []Prior{{Run: l.id("minus"), Why: "unknown_run"}}
		for range 2 {
			e := l.evaluate(h)
			if e.Timing != x.want || (x.want == Unknown) != (len(e.Prior) == 1) || !slices.Equal(e.Unproven, lost) {
				t.Errorf("%s: %s %v %v", name, e.Timing, e.Prior, e.Unproven)
			}
			l.open()
		}
		for _, v := range l.both(h.ID) {
			if v.Timing != x.want {
				t.Errorf("%s: read as %s", name, v.Timing)
			}
		}
	}

	// It stays lost when it is on record as a run from before.
	l := setup(t)
	first, second, direction := "minus", "plus", "positive"
	if ended(t, l.set, second).Before(ended(t, l.set, first)) {
		first, second, direction = second, first, "negative"
	}
	l.clock.at = ended(t, l.set, first)
	h := l.register(l.hypothesis(l.predict("minus", direction)))
	l.arrive(first, second)
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id(first)))
	for range 2 {
		l.wants(l.evaluate(h), Unknown, Inconclusive, Consistent)
		refused(t, l.support(h), ErrUnsupported)
	}
}

// behind is a store that reads an older state of the archive, in which only the
// named runs are. Before its first reading somebody else does something, and before
// the next one it has all runs.
func (l *lab) behind(names []string, meanwhile func()) *Store {
	l.t.Helper()
	s, old, n := *l.Store, l.t.TempDir(), 0
	l.set.Arrive(l.t, old, names...)
	s.Runs = old
	s.Clock = &fakeClock{at: l.clock.at, call: func() {
		if n++; n == 1 {
			meanwhile()
		} else {
			s.Runs = l.Runs
		}
	}}
	return &s
}

// What was read before somebody else wrote says nothing about the runs that came
// since. They are not lost.
func TestOlderReading(t *testing.T) {
	for name, act := range map[string]func(*lab, *Store, HypothesisView) error{
		"evaluate": func(_ *lab, s *Store, h HypothesisView) error {
			e, err := s.Evaluate(study, h.ID, 1)
			if err == nil && (e.State != Supported || e.Lapsed || e.Result != Consistent) {
				return errors.New(e.State + " " + e.Result)
			}
			return err
		},
		"support": func(l *lab, s *Store, h HypothesisView) error {
			_, e := s.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
			return e
		},
		"narrow": func(l *lab, s *Store, h HypothesisView) error {
			q := l.hypothesis(l.predict("settings", "negative"))
			q.ID, q.BaseVersion, q.Reason = h.ID, 1, "收窄"
			_, e := s.Hypothesize(study, me, q)
			return e
		},
	} {
		l := setup(t)
		h := l.register(l.hypothesis(l.predict("minus", "negative")))
		s := l.behind(nil, func() {
			l.arrive("minus")
			app.Must(t, l.support(h))
		})
		if e := act(l, s, h); e != nil {
			t.Error(name, e)
		}
		l.open()
		for _, v := range l.both(h.ID) {
			if want := map[bool]string{false: Supported, true: Narrowed}[name == "narrow"]; v.Lapsed || v.Latest == 1 && v.State != want {
				t.Errorf("%s: %s %v", name, v.State, v.Lapsed)
			}
		}
	}

	l := setup(t)
	h, _, r, _ := l.rejected()
	x := l.reopen(r, answer("short", l.material("data", "study-C", "dataset").ID))
	s := l.behind(nil, func() {
		l.arrive("plus")
		app.Must(t, l.support(h))
	})
	_, e := s.Confirm(study, me, x.ID, ConfirmRequest{RequestID: l.next("yes"), Confirmed: []string{"short"}})
	app.Must(t, e)
	if v, e := l.Hypothesis(study, h.ID, 1); e != nil || v.Latest != 2 || v.Lapsed {
		t.Error("confirm:", e, v.Latest, v.Lapsed)
	}

	// The older reading has the run that it was supported on, and lacks another one.
	l = setup(t)
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus", "settings")
	l.evaluate(h)
	s = l.behind([]string{"minus", "settings"}, func() { app.Must(t, l.support(h)) })
	app.Must(t, os.RemoveAll(s.Runs+"/"+l.id("settings")))
	got, e := s.Evaluate(study, h.ID, 1)
	app.Must(t, e)
	if v := l.both(h.ID)[0]; got.State != Supported || v.State != Supported || v.Lapsed {
		t.Error("another run:", got.State, v.State, v.Lapsed)
	}

	// Somebody else found out that an earlier run is lost, which took the support away.
	// The older reading knows nothing of that run.
	l = setup(t)
	first, second, direction := "minus", "plus", "positive"
	if ended(t, l.set, second).Before(ended(t, l.set, first)) {
		first, second, direction = second, first, "negative"
	}
	l.clock.at = ended(t, l.set, first)
	h = l.register(l.hypothesis(l.predict("minus", direction)))
	l.arrive(second)
	app.Must(t, l.support(h))
	s = l.behind([]string{second}, func() {
		l.arrive(first)
		app.Must(t, os.RemoveAll(l.Runs+"/"+l.id(first)))
		l.wants(l.evaluate(h), Unknown, Inconclusive, Consistent)
	})
	_, e = s.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
	refused(t, e, ErrUnsupported)
	l.open()
	for _, v := range l.both(h.ID) {
		if v.State != Active || !v.Lapsed {
			t.Error("lapsed meanwhile:", v.State, v.Lapsed)
		}
	}
	if n := strings.Count(string(readFile(t, l.Workspace+"/reasoning/"+study.Dir()+"/hypotheses/"+h.ID+"/events.jsonl")), `"state":"supported"`); n != 1 {
		t.Error("supported again", n)
	}

	// What this very operation wrote is no reason to read the archive again.
	l = setup(t)
	h = l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	calls := 0
	l.clock.call = func() { calls++ }
	if e := l.support(h); e != nil || calls != 3 {
		t.Error("one reading and two writes ask for the time once each:", calls, e)
	}

	// A run that is gone for good, or in quarantine, still takes the support away.
	l = setup(t, "minus")
	h = l.register(l.hypothesis(l.predict("settings", "negative")))
	l.arrive("settings")
	app.Must(t, l.support(h))
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("settings")))
	if e := l.evaluate(h); !e.Lapsed || e.State != Active {
		t.Errorf("lost run: %s %v", e.State, e.Lapsed)
	}
}

// Somebody writes during every reading. That ends, and leaves nothing behind.
func TestAlwaysOlder(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	app.Must(t, l.support(h))
	log := l.Workspace + "/reasoning/" + study.Dir() + "/hypotheses/" + h.ID + "/events.jsonl"
	for name, act := range map[string]func(*Store) error{
		"evaluate": func(s *Store) error { _, e := s.Evaluate(study, h.ID, 1); return e },
		"support": func(s *Store) error {
			_, e := s.SetState(study, me, h.ID, StateRequest{l.next("state"), 1, Supported, "合成理由"})
			return e
		},
	} {
		calls, before := 0, strings.Count(string(readFile(t, log)), "\n")
		s := l.behind(nil, func() {})
		old := s.Runs
		s.Clock = &fakeClock{at: l.clock.at, call: func() {
			s.Runs = old
			calls++
			app.Must(t, l.support(h))
		}}
		refused(t, act(s), ErrAgain)
		if n := strings.Count(string(readFile(t, log)), "\n"); calls < 2 || n != before+calls {
			t.Errorf("%s: %d calls and %d new lines", name, calls, n-before)
		}
	}
	for _, v := range l.both(h.ID) {
		if v.State != Supported || v.Lapsed {
			t.Error(v.State, v.Lapsed)
		}
	}
}

// What a run said is on record, and with it when it ended.
func TestLostResult(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	l.arrive("minus")
	l.wants(l.evaluate(h), ExAnte, Consistent, Consistent)
	name := l.Runs + "/RECEIPTS.jsonl"
	app.Must(t, os.WriteFile(name, regexp.MustCompile(`"ended_at":"[^"]*"`).ReplaceAll(readFile(t, name), []byte(`"ended_at":""`)), 0600))
	app.Must(t, os.RemoveAll(l.Runs+"/"+l.id("minus")))
	l.wants(l.evaluate(h), ExAnte, NoEligibleRun, Consistent)
}

// Somebody else has only evaluated the run that an older reading does not have.
func TestOlderResult(t *testing.T) {
	l := setup(t)
	h := l.register(l.hypothesis(l.predict("minus", "negative")))
	s := l.behind(nil, func() {
		l.arrive("minus")
		l.evaluate(h)
	})
	e, err := s.Evaluate(study, h.ID, 1)
	app.Must(t, err)
	l.wants(e, ExAnte, Consistent, Consistent)
}
