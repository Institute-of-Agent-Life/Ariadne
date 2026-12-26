package causal

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// activity is a log in memory.
type activity struct {
	list []Event
	torn bool
}

func (a *activity) Events(refs.Study) ([]Event, bool, error) { return a.list, !a.torn, nil }

func (a *activity) add(kind string, run string) {
	e := Event{Seq: len(a.list) + 1, Kind: kind}
	if run != "" {
		e.Run = new(stocked.run[run])
	}
	a.list = append(a.list, e)
}

func speed(low, high string) Treatment {
	return Treatment{Node: "speed", Kind: "manipulated", Levels: []Level{{"slow", low, "speed"}, {"fast", high, "speed"}}}
}

func urgency() Treatment {
	return Treatment{Node: "urgency", Kind: "manipulated", Levels: []Level{{"low", "一个月后到职", "urgency"}, {"high", "次日到职", "urgency"}}}
}

func planned(id, element, failure string, weights map[string]int) Planned {
	return Planned{ID: id, Elements: []string{element}, Weights: weights, Failure: failure}
}

// factorial is the design with both factors manipulated.
func (l *lab) factorial(model refs.Ref, base int) ExperimentRequest {
	q := l.design(model)
	q.BaseVersion = base
	q.Factors = []Treatment{speed("隔日回信", "立刻回信"), urgency()}
	q.Contrasts = []Planned{
		planned("low", "speed-resp", "快速组不较高", map[string]int{"slow-low": -1, "fast-low": 1}),
		planned("high", "speed-resp", "快速组不较高", map[string]int{"slow-high": -1, "fast-high": 1}),
		planned("interaction", "w-urgency", "两个差相同", map[string]int{"slow-low": 1, "slow-high": -1, "fast-low": -1, "fast-high": 1}),
	}
	return q
}

func (l *lab) draft(t testing.TB) Draft {
	t.Helper()
	d, err := l.Draft(l.newest(t, "experiment", "draft"))
	must(t, err)
	return d
}

func (l *lab) save(t testing.TB, q ExperimentRequest) Draft {
	t.Helper()
	_, err := l.SaveExperiment(study, me, q)
	must(t, err)
	return l.draft(t)
}

func TestP10_T05_Factorial(t *testing.T) {
	l := fixture(t)
	model := l.full(t).Ref
	q := l.design(model)
	q.Factors = []Treatment{speed("隔日回信", "立刻回信"), {Node: "urgency", Kind: "measured"}}
	q.Contrasts = []Planned{planned("speed", "speed-resp", "快速组不较高", map[string]int{"slow": -1, "fast": 1})}
	d := l.save(t, q)
	equal(t, []any{d.Experiment.Groups, d.IncompleteFactorial, d.Incomplete}, []any{[]string{"slow", "fast"}, false, []Finding{}})

	d = l.save(t, l.factorial(model, 1))
	equal(t, []any{d.Experiment.Groups, d.MissingContrasts}, []any{[]string{"slow-low", "slow-high", "fast-low", "fast-high"}, []string{}})
	if d.Experiment.Sample.N != nil || d.Experiment.Sample.Decision != nil {
		t.Fatal("somebody filled in how many to recruit")
	}

	_, err := l.SetSample(study, me, SampleRequest{l.head("draft", 2), 0, "x"})
	is(t, err, refs.ErrInvalid)
	_, err = l.SetSample(study, bot, SampleRequest{l.head("draft", 2), 312, "x"})
	is(t, err, refs.ErrIdentity)
	for i, n := range []int{312, 400} {
		o, err := l.SetSample(study, me, SampleRequest{l.head("draft", 2+i), n, "按最小可检测效应"})
		must(t, err)
		if x := decode[Experiment](t, o).Sample; *x.N != n || x.Decision == nil {
			t.Fatalf("%+v", x)
		}
	}
	// A new design keeps the decision, and an earlier one is not mine to change.
	if d = l.save(t, l.factorial(model, 4)); *d.Experiment.Sample.N != 400 {
		t.Fatal(d.Experiment.Sample)
	}
	_, err = l.SetSample(study, me, SampleRequest{l.head("draft", 2), 1, "x"})
	if x := (*refs.Stale)(nil); !asStale(err, &x) {
		t.Fatal(err)
	}
}

func TestP10_R05_14_Experiment(t *testing.T) {
	l := fixture(t)
	model := l.full(t).Ref
	q := l.factorial(model, 0)
	q.Dropped = []string{"fast-high"}
	q.Measures = []refs.Ref{l.measure["warmth"], l.measure["ability"]}
	q.OrderConditions = [][]string{{"warmth", "ability"}, {"ability", "warmth"}}
	d := l.save(t, q)
	equal(t, []any{d.Experiment.Groups, d.MissingGroups, d.MissingContrasts, d.IncompleteFactorial, len(d.Notes)},
		[]any{[]string{"slow-low", "slow-high", "fast-low"}, []string{"fast-high"}, []string{"high", "interaction"}, true, 1})

	// The draft keeps the scale that it was planned with.
	old := l.measure["warmth"]
	l.gauge(t, "warmth", 1, MeasureRequest{Construct: l.construct["warmth"], Kind: "scale", Scale: &Scale{Name: "新量表", Items: []string{"新题项"}}})
	l.change(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-urgency"}))
	d = l.draft(t)
	if d.Experiment.Measures[0] != old || d.Experiment.Model != model {
		t.Fatal("the draft moved along")
	}

	// Four groups are not enough without how and what would count against it.
	q = l.factorial(model, 1)
	q.Factors[0].Levels[0].Operation = ""
	q.Factors[1].Levels[1].Element = ""
	q.Contrasts[2].Failure = " "
	d = l.save(t, q)
	equal(t, d.Incomplete, []Finding{{Element: "speed.slow", Code: "no_operation"}, {Element: "urgency.high", Code: "no_element"}, {Element: "interaction", Code: "no_failure"}})
	if len(d.Experiment.Groups) != 4 {
		t.Fatal(d.Experiment.Groups)
	}

	for name, edit := range map[string]func(*ExperimentRequest){
		"rule":     func(q *ExperimentRequest) { q.Rule.Text = " " },
		"edges":    func(q *ExperimentRequest) { q.Edges = nil },
		"edge":     func(q *ExperimentRequest) { q.Edges = []string{"nothing"} },
		"factor":   func(q *ExperimentRequest) { q.Factors[0].Node = "nobody" },
		"kind":     func(q *ExperimentRequest) { q.Factors[0].Kind = "measured" },
		"level":    func(q *ExperimentRequest) { q.Factors[0].Levels[1].ID, q.Contrasts = "slow", nil },
		"level id": func(q *ExperimentRequest) { q.Factors[0].Levels[1].ID, q.Contrasts = "../x", nil },
		"part":     func(q *ExperimentRequest) { q.Factors[0].Levels[1].Element = "nobody" },
		"group":    func(q *ExperimentRequest) { q.Dropped = []string{"never"} },
		"weight":   func(q *ExperimentRequest) { q.Contrasts[0].Weights["slow-low"] = 2 },
		"cell":     func(q *ExperimentRequest) { q.Contrasts[0].Weights["nowhere"] = 1 },
		"element":  func(q *ExperimentRequest) { q.Contrasts[0].Elements = []string{"speed"} },
		"contrast": func(q *ExperimentRequest) { q.Contrasts[1].ID = "low" },
		"page":     func(q *ExperimentRequest) { q.OrderConditions = [][]string{{"ability"}} },
	} {
		q := l.factorial(model, 2)
		edit(&q)
		if _, err := l.SaveExperiment(study, me, q); !errors.Is(err, refs.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := l.SaveExperiment(study, bot, l.factorial(model, 2))
	is(t, err, refs.ErrIdentity)
	// A request has no place for what the researcher decides elsewhere.
	for _, field := range []string{"sample", "groups", "origin"} {
		var q ExperimentRequest
		is(t, refs.Parse([]byte(`{"`+field+`":{}}`), &q), refs.ErrInvalid)
	}
}

func TestVerdicts(t *testing.T) {
	l := fixture(t)
	q := l.factorial(l.full(t).Ref, 0)
	q.Rule.Test = "两因子验证性因素分析"
	version := 1
	if d := l.save(t, q); d.Order != Undetermined || d.Experiment.Rule.OnMissing != Undetermined {
		t.Fatalf("%+v", d)
	}
	set := func(by refs.Actor, matter, state string, basis *refs.Ref) error {
		_, err := l.SetVerdict(study, by, VerdictRequest{l.head("draft", version), matter, state, basis, "核对"})
		if err == nil {
			version++
		}
		return err
	}
	var field *refs.FieldError
	if err := set(me, "discriminant", "pass", nil); !errors.As(err, &field) || field.Fields[0] != "basis" {
		t.Fatal(err)
	}
	is(t, set(bot, "discriminant", "pass", nil), refs.ErrIdentity)
	is(t, set(bot, "order_evidence", Sufficient, &l.passage), refs.ErrIdentity)
	is(t, set(me, "discriminant", Sufficient, &l.passage), refs.ErrInvalid)
	is(t, set(me, "significance", "pass", &l.passage), refs.ErrInvalid)

	run := stocked.run["full"]
	must(t, set(me, "order_evidence", Sufficient, &l.passage))
	if l.draft(t).Order != Undetermined {
		t.Fatal("nobody showed that the two are distinct")
	}
	must(t, set(me, "discriminant", "fail", &run))
	if l.draft(t).Order != Undetermined {
		t.Fatal("they are not distinct")
	}
	must(t, set(me, "discriminant", "pass", &run))
	if l.draft(t).Order != Supported {
		t.Fatalf("%+v", l.draft(t).Experiment.Rule)
	}
	l.withdraw(t)
	if l.draft(t).Order != Undetermined {
		t.Fatal("the passage was withdrawn")
	}
	is(t, set(me, "order_evidence", Sufficient, &l.claim), refs.ErrInvalid)
	// Another test has to be passed anew.
	q.BaseVersion, q.RequestID, q.Rule.Test = version, l.request(), "另一种检验"
	if d := l.save(t, q); d.Experiment.Rule.Discriminant.State != "untested" {
		t.Fatalf("%+v", d.Experiment.Rule)
	}
}

func TestRuleTiming(t *testing.T) {
	seen := func(l *lab, columns ...string) ExperimentRequest {
		q := l.factorial(l.full(t).Ref, 0)
		for _, id := range columns {
			q.Measures = append(q.Measures, l.measure[id])
		}
		return q
	}
	t.Run("after", func(t *testing.T) {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, "full")
		if d := l.save(t, seen(l, "speed")); d.Timing != "after" || d.Experiment.Rule.Seen.ToSeq != 2 || d.Experiment.Rule.SetAt == nil {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("before", func(t *testing.T) {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		q := seen(l, "speed")
		if d := l.save(t, q); d.Timing != "before" {
			t.Fatalf("%+v", d)
		}
		a.add(ResultShown, "full")
		if d := l.draft(t); d.Timing != "before" {
			t.Fatal("the snapshot changed")
		}
		// The same rule keeps its time, and another one is written now.
		q.BaseVersion, q.RequestID = 1, l.request()
		if d := l.save(t, q); d.Timing != "before" {
			t.Fatal(d.Timing)
		}
		q.BaseVersion, q.RequestID, q.Rule.Text = 2, l.request(), "改写后的规则"
		if d := l.save(t, q); d.Timing != "after" {
			t.Fatal(d.Timing)
		}
	})
	t.Run("link", func(t *testing.T) {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, "full")
		// The draft measures something that this run did not use.
		if d := l.save(t, seen(l, "inside")); d.Timing != "before" {
			t.Fatal(d.Timing)
		}
		_, err := l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: 2, Kind: "run", Elements: []string{"speed-resp"}, Ref: stocked.run["full"], Equation: "resp"})
		must(t, err)
		if d := l.draft(t); d.Timing != "after" {
			t.Fatal("a later link has to count", d.Timing)
		}
	})
	for name, c := range map[string]func(*activity){
		"no start":    func(a *activity) { a.list = a.list[1:] },
		"hole":        func(a *activity) { a.list[1].Seq++ },
		"torn":        func(a *activity) { a.torn = true },
		"older runs":  func(a *activity) { a.list[0].Older = true },
		"unknown run": func(a *activity) { a.add(ResultShown, "derived") },
	} {
		t.Run(name, func(t *testing.T) {
			l, a := fixture(t), &activity{}
			l.Activity = a
			a.add(CoverageStarted, "")
			a.add("other", "")
			c(a)
			if d := l.save(t, seen(l, "inside")); d.Timing != Unknown {
				t.Fatalf("%+v", d.Experiment.Rule.Seen)
			}
		})
	}
	t.Run("no log", func(t *testing.T) {
		l := fixture(t)
		if d := l.save(t, seen(l, "inside")); d.Timing != Unknown {
			t.Fatal(d.Timing)
		}
	})
}

func (l *lab) suggestions() *suggest.Store {
	s := suggest.New(l.Library, Models{l.Store}, Experiments{l.Store})
	s.Aliases = l.Aliases
	return s
}

func TestAdoptExperiment(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	q := l.factorial(l.full(t).Ref, 0)
	body := func(more object) json.RawMessage {
		var x object
		must(t, json.Unmarshal([]byte(text(t, ExperimentBody{q.Model, q.Design})), &x))
		// The core keeps this name for itself wherever an assistant writes it.
		delete(x, "timing")
		for k, v := range more {
			x[k] = v
		}
		return json.RawMessage(text(t, x))
	}
	submit := func(content json.RawMessage) (refs.Object, error) {
		return s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "experiment", Content: content})
	}
	_, err := submit(body(object{"sample": object{"n": 312}}))
	if field := (*refs.FieldError)(nil); !errors.As(err, &field) {
		t.Fatal("an assistant filled in the size of the sample", err)
	}
	o, err := submit(body(nil))
	must(t, err)
	c := suggest.Choice{ID: o.Ref.ID}
	p, err := s.Preview(study, c)
	must(t, err)
	done, err := s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256, PreviewSHA256: p.SHA256})
	must(t, err)
	x := decode[Experiment](t, done.Outputs[0])
	if x.Sample.N != nil || len(x.Groups) != 4 || *x.Origin.Origin != o.Ref || x.Rule.SetAt != nil {
		t.Fatalf("%+v", x)
	}
	d, err := l.Draft(done.Outputs[0].Ref)
	must(t, err)
	if d.Timing != Unknown {
		t.Fatal(d.Timing)
	}
}

func (l *lab) candidate(t testing.TB, ops ...Op) json.RawMessage {
	t.Helper()
	claim := object{"text": "信任改变速度的作用", "relation": "causal", "constructs": []string{}, "measure": nil, "measurable": "pending", "scope": object{"population": "", "setting": "", "time": "", "design": "experiment", "n": nil}, "boundary": "",
		"strength": "unclear", "refutes": nil, "inference_scope": "", "passages": []object{{"passage": l.passage, "role": "support"}}, "statistics": []object{}}
	return json.RawMessage(text(t, object{
		"passages": []object{}, "claims": []object{claim, claim},
		"recommendation": suggest.Recommendation{Role: "moderator", Theory: "理论推演", Claims: []suggest.Pointer{{Index: 0}}, Node: "trust", Edge: "speed-resp",
			Indicator: "trust", Time: "回信之前", Competitor: "招聘时间压力", Test: "固定紧迫性后比较", Expected: "+", Opposite: "信任较高时减弱"},
		"constructs": []object{{"name": "信赖", "definition": object{"text": "愿意依靠对方", "passage": l.passage}, "theories": []string{}, "aliases": []string{}, "evidence": []object{{"claim": 0, "use": "support", "parts": object{"passages": []int{0}, "statistics": []int{}}}}}, {"name": "没有用到"}},
		"measures":   []object{{"construct": 0, "kind": "scale", "scale": object{"name": "信赖量表", "items": []string{"我信得过他"}, "passage": nil}}},
		"ops":        ops,
	}))
}

func TestAdoptModel(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	two := l.full(t)
	evidence := func(claim int) []object {
		return []object{{"claim": claim, "use": "support", "parts": object{"passages": []int{0}, "statistics": []int{}}}}
	}
	reliance := object{"id": "reliance", "construct": 0, "measure": 0, "time": 0}
	ops := []Op{
		op(t, "add_moderation", object{"node": reliance, "edge": "resp-intent"}),
		op(t, "redefine", object{"element": "w-reliance", "fields": object{"evidence": append(evidence(0), evidence(1)...)}}),
		op(t, "remove_moderation", object{"moderation": "w-trust"}),
	}
	o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model", Content: l.candidate(t, ops...)})
	must(t, err)
	c := suggest.Choice{ID: o.Ref.ID, Target: &two.Ref, Selection: suggest.Selection{Claims: []int{0}, Ops: []int{0, 1}}}
	p, err := s.Preview(study, c)
	must(t, err)
	kinds := []string{}
	for _, x := range p.Outputs {
		kinds = append(kinds, x.Kind)
	}
	equal(t, kinds, []string{"claim", "construct", "measure", "model"})
	left := []string{}
	for _, x := range p.Omitted {
		left = append(left, x.Item)
	}
	equal(t, sorted(left), []string{"claims[1]", "constructs[1]", "ops[1].evidence", "ops[2]"})

	// Something new rests on the arrow after the preview.
	adopt := func() (refs.Result, error) {
		return s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256, PreviewSHA256: p.SHA256})
	}
	q := l.design(two.Ref)
	q.Edges = []string{"resp-intent"}
	_, err = l.SaveExperiment(study, me, q)
	must(t, err)
	_, err = adopt()
	var now *suggest.Changed
	if !errors.As(err, &now) {
		t.Fatal(err)
	}
	p = now.Now
	done, err := adopt()
	must(t, err)
	m := decode[Model](t, done.Outputs[3])
	w := m.moderation("w-reliance")
	if done.Outputs[3].Ref.Version != 3 || w == nil || len(w.Evidence) != 1 || w.Evidence[0].Claim != done.Outputs[0].Ref || m.moderation("w-trust") == nil || *m.Origin.Origin != o.Ref {
		t.Fatalf("%+v", m)
	}
	// The next change by hand is the researcher's own.
	next := decode[Model](t, l.change(t, "story", 3, op(t, "remove_moderation", object{"moderation": "w-trust"}))[0])
	if next.Origin.Origin != nil {
		t.Fatal(next.Origin)
	}

	for _, bad := range []suggest.Selection{{}, {Ops: []int{9}}, {Ops: []int{1, 0}}, {Ops: []int{0, 0}}} {
		c.Selection, c.Target = bad, nil
		_, err := s.Preview(study, c)
		is(t, err, refs.ErrInvalid)
	}
}

// The rest of a suggestion can follow later, with the variables of the first part.
func TestAdoptRest(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	at := l.full(t).Ref
	add := func(id string) Op {
		return op(t, "add_node", object{"node": object{"id": id, "construct": 0, "measure": 0, "time": 0}})
	}
	submit := func() refs.Object {
		o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model", Content: l.candidate(t, add("reliance"), add("again"))})
		must(t, err)
		return o
	}
	o := submit()
	nodes := []Node{}
	for i, claims := range [][]int{{0}, {}} {
		c := suggest.Choice{ID: o.Ref.ID, Target: &at, Selection: suggest.Selection{Claims: claims, Ops: []int{i}}}
		p, err := s.Preview(study, c)
		must(t, err)
		done, err := s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256, PreviewSHA256: p.SHA256})
		must(t, err)
		last := done.Outputs[len(done.Outputs)-1]
		m := decode[Model](t, last)
		at = last.Ref
		nodes = append(nodes, *m.node([]string{"reliance", "again"}[i]))
	}
	if nodes[0].Construct != nodes[1].Construct || *nodes[0].Measure != *nodes[1].Measure {
		t.Fatalf("%+v", nodes)
	}

	// Something else of that name does not pass for what the assistant proposed.
	o = submit()
	l.define(t, "construct-"+strings.TrimPrefix(o.Ref.ID, "s-")+"-0", 0, Meaning{Name: "别的东西"})
	_, err := s.Preview(study, suggest.Choice{ID: o.Ref.ID, Target: &at, Selection: suggest.Selection{Ops: []int{0}}})
	if x := (*refs.Stale)(nil); !asStale(err, &x) {
		t.Fatal(err)
	}
}

// Nor does an adoption bring in evidence that may not be used.
func TestAdoptLostEvidence(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	at := l.full(t).Ref
	support := []Evidence{{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}}
	o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model",
		Content: l.candidate(t, op(t, "redefine", object{"element": "resp-intent", "fields": object{"evidence": support}}))})
	must(t, err)
	c := suggest.Choice{ID: o.Ref.ID, Target: &at, Selection: suggest.Selection{Ops: []int{0}}}
	p, err := s.Preview(study, c)
	must(t, err)
	l.withdraw(t)
	var no *library.Refused
	if _, err = s.Preview(study, c); !errors.As(err, &no) {
		t.Fatal(err)
	}
	if _, err = s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256, PreviewSHA256: p.SHA256}); !errors.As(err, &no) {
		t.Fatal(err)
	}
	if l.stored(t, "story") != at {
		t.Fatal("something was written")
	}
}

func TestAdoptFork(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	ops := []Op{}
	for _, id := range []string{"resp", "intent"} {
		ops = append(ops, op(t, "add_node", object{"node": l.node(id)}))
	}
	ops = append(ops, op(t, "add_edge", object{"edge": Edge{ID: "resp-intent", From: "resp", To: "intent", Expected: "+", Evidence: []Evidence{}}}),
		op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}))
	o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model", Content: l.candidate(t, ops...)})
	must(t, err)
	c := suggest.Choice{ID: o.Ref.ID, Selection: suggest.Selection{Ops: []int{0, 1, 2, 3}}}
	p, err := s.Preview(study, c)
	must(t, err)
	done, err := s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256, PreviewSHA256: p.SHA256})
	must(t, err)
	kinds := []string{}
	for _, x := range done.Outputs {
		kinds = append(kinds, x.Ref.Kind)
	}
	equal(t, kinds, []string{"model", "model", "model", "fork"})
	if f := decode[Fork](t, done.Outputs[3]); f.Base != nil || *f.Origin.Origin != o.Ref {
		t.Fatalf("%+v", f)
	}
}

func TestUses(t *testing.T) {
	l := fixture(t)
	l.Library.Impact = l.Store
	support := []Evidence{{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}}
	l.define(t, "inside", 1, Meaning{Name: "inside", Definition: &Definition{Text: "x"}, Evidence: support})
	l.define(t, "speed", 1, Meaning{Name: "speed", Definition: &Definition{Text: "x", Passage: &l.passage}})
	l.gauge(t, "speed", 1, MeasureRequest{Construct: l.construct["speed"], Kind: "column", Column: column("data/panel.csv", "speed")})
	model := l.full(t).Ref
	_, err := l.SaveExperiment(study, me, l.factorial(model, 0))
	must(t, err)

	// The library asks with the locks of the study in its hands.
	line, err := l.Library.SetStatus(study, me, library.StatusRequest{RequestID: l.request(), ID: "article", Target: new(l.newest(t, "source", "article")), Status: "retracted", Reason: "撤回", Affected: library.Affected{All: true}})
	must(t, err)
	names := func(list []library.Use) []string {
		out := []string{}
		for _, u := range list {
			out = append(out, u.User.Kind+":"+u.User.ID+":"+u.Element)
		}
		return slices.Compact(sorted(out))
	}
	equal(t, names(line.Impact.Direct), []string{"construct:speed:", "experiment:draft:", "measure:speed:", "model:story:speed"})
	equal(t, names(line.Impact.Indirect), []string{"construct:inside:"})

	// Only the version that something rests on counts.
	other := l.claim
	other.Version++
	list, err := l.Uses(study, []refs.Ref{l.claim, other})
	must(t, err)
	if len(list) != 1 || list[0].Of != l.claim {
		t.Fatalf("%+v", list)
	}
	list, err = l.Uses(study, []refs.Ref{other})
	must(t, err)
	equal(t, len(list), 0)
}

// What a draft tests about a moderation rests on the moderator too.
func TestUsesOfModerator(t *testing.T) {
	l := fixture(t)
	l.define(t, "trust", 1, Meaning{Name: "trust", Definition: &Definition{Text: "x", Passage: &l.passage}})
	q := l.design(l.full(t).Ref)
	q.Edges, q.Contrasts = []string{"resp-intent"}, []Planned{planned("c", "w-trust", "x", nil)}
	_, err := l.SaveExperiment(study, me, q)
	must(t, err)
	all, err := l.Uses(study, []refs.Ref{l.passage})
	must(t, err)
	if !slices.ContainsFunc(all, func(u library.Use) bool { return u.User.Kind == "experiment" && u.User.ID == "draft" }) {
		t.Fatalf("%+v", all)
	}
}

// And on the arrow that is moderated, with both of its ends.
func TestUsesOfModeratedArrow(t *testing.T) {
	support := []Evidence{{Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}}
	for _, lost := range []string{"speed", "resp", "arrow", "warmth"} {
		l := fixture(t)
		l.define(t, "warmth", 1, Meaning{Name: "warmth", Definition: &Definition{Text: "x", Passage: &l.passage}})
		if lost == "speed" || lost == "resp" {
			l.define(t, lost, 1, Meaning{Name: lost, Definition: &Definition{Text: "x", Passage: &l.passage}})
		}
		q := l.design(l.full(t).Ref)
		if lost == "arrow" {
			support[0].Claim = l.claim
			q.Model = l.change(t, "story", 2, op(t, "redefine", object{"element": "speed-resp", "fields": object{"evidence": support}}))[0].Ref
		}
		q.Edges, q.Contrasts = []string{"resp-intent"}, []Planned{planned("c", "w-trust", "x", nil)}
		if lost == "resp" {
			q.Edges = []string{"speed-resp"}
		}
		_, err := l.SaveExperiment(study, me, q)
		must(t, err)
		all, err := l.Uses(study, []refs.Ref{l.passage, l.claim})
		must(t, err)
		if hit := slices.ContainsFunc(all, func(u library.Use) bool { return u.User.Kind == "experiment" }); hit != (lost != "warmth") {
			t.Errorf("%s: %+v", lost, all)
		}
	}
}

// What has lost its content or all of its versions rests on nobody knows what. It is not
// something that rests on nothing.
func TestUsesOfDamaged(t *testing.T) {
	l := fixture(t)
	for _, id := range []string{"alone", "beside"} {
		l.define(t, id, 0, Meaning{Name: id, Definition: &Definition{Text: "x", Passage: &l.passage}})
	}
	l.gauge(t, "alone", 0, MeasureRequest{Construct: l.construct["alone"], Kind: "coding"})
	_, err := l.SaveExperiment(study, me, l.design(l.full(t).Ref))
	must(t, err)
	made := l.change(t, "story", 2, op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}))
	of := []refs.Ref{l.passage, l.claim}
	whole, err := l.Uses(study, of)
	must(t, err)
	folder := func(place, id string) string { return filepath.Join(l.dir, place, study.Dir(), id) }
	for name, dir := range map[string]string{
		"construct":  folder("dictionary", "constructs/alone"),
		"measure":    folder("dictionary", "measures/alone"),
		"model":      folder("models", made[1].Ref.ID),
		"fork":       folder("forks", made[len(made)-1].Ref.ID),
		"experiment": folder("experiments", "draft"),
	} {
		file := filepath.Join(dir, "v1.json")
		was, err := os.ReadFile(file)
		must(t, err)
		for how, content := range map[string]string{"empty": "{}", "of another kind": strings.Replace(string(was), `"ariadne.`, `"other.`, 1), "gone": ""} {
			t.Run(name+" "+how, func(t *testing.T) {
				if content == "" {
					must(t, os.Remove(file)) // and the folder stays
				} else {
					must(t, os.WriteFile(file, []byte(content), 0o600))
				}
				defer func() { must(t, os.WriteFile(file, was, 0o600)) }()
				rest, err := l.Uses(study, of)
				is(t, err, refs.ErrDamaged)
				if !slices.ContainsFunc(rest, func(u library.Use) bool { return u.User.ID == "beside" }) {
					t.Fatal("nothing else either")
				}
			})
		}
	}
	again, err := l.Uses(study, of)
	must(t, err)
	equal(t, again, whole)
}

// So no write may leave a folder without a version. One that was refused makes none, and
// one that was cut short is finished before anything else is.
func TestFoldersOfWrites(t *testing.T) {
	for _, at := range []string{"prepared", "marked", "committed", "first-output", "outputs", "published"} {
		t.Run(at, func(t *testing.T) {
			l := fixture(t)
			func() {
				defer func() {
					if x := recover(); x != at {
						t.Fatal("not cut short", x)
					}
				}()
				l.Journal.Fault = func(x string) {
					if x == at {
						panic(x)
					}
				}
				l.define(t, "new", 0, Meaning{Name: "new"})
			}()
			l.Journal.Fault = nil
			if at == "committed" { // a moment later there are a folder and a part of a file
				dir := filepath.Join(l.dir, "dictionary", study.Dir(), "constructs", "new")
				must(t, os.Mkdir(dir, 0o700))
				must(t, os.WriteFile(filepath.Join(dir, ".tmp-v1.json"), []byte("{"), 0o600))
			}
			if _, err := l.SaveConstruct(study, me, ConstructRequest{l.head("other", 3), Meaning{Name: "other"}}); err == nil {
				t.Fatal("a version after one that there is not")
			}
			_, err := l.Uses(study, []refs.Ref{l.passage})
			must(t, err)
			must(t, filepath.WalkDir(filepath.Join(l.dir, "dictionary"), func(p string, d os.DirEntry, err error) error {
				if err == nil && d.IsDir() {
					if names, _ := filepath.Glob(filepath.Join(p, "*")); len(names) == 0 {
						t.Error("an empty folder", filepath.Base(p))
					}
				}
				return err
			}))
		})
	}
}

func TestAliases(t *testing.T) {
	l := fixture(t)
	l.define(t, "trust", 1, Meaning{Name: "信任", Aliases: []string{"信赖", "共用"}})
	l.define(t, "speed", 1, Meaning{Name: "速度", Aliases: []string{"共用"}})
	must(t, l.read(study, func(r *reader) error {
		got, err := l.Aliases(r.View)
		must(t, err)
		if _, ok := got["共用"]; ok || got["信赖"] != "trust" || got["速度"] != "speed" {
			t.Fatal(got)
		}
		return nil
	}))
}

// A verdict holds for the model, the measures and the parts that it was made
// for, and as long as its basis does.
func TestVerdictBelongs(t *testing.T) {
	l := fixture(t)
	first := l.article(t, "first", "两个量表的题项互不重叠。")
	model := l.full(t).Ref
	q := l.factorial(model, 0)
	q.Rule.Test = "两因子验证性因素分析"
	q.Measures = []refs.Ref{l.measure["warmth"], l.measure["ability"]}
	version := 0
	save := func(edit func(*ExperimentRequest)) Draft {
		t.Helper()
		next := l.factorial(model, version)
		next.Rule, next.Measures = q.Rule, slices.Clone(q.Measures)
		edit(&next)
		version++
		return l.save(t, next)
	}
	set := func(matter, state string, basis refs.Ref) error {
		_, err := l.SetVerdict(study, me, VerdictRequest{l.head("draft", version), matter, state, &basis, "核对"})
		if err == nil {
			version++
		}
		return err
	}
	settled := func() {
		t.Helper()
		save(func(*ExperimentRequest) {})
		must(t, set("discriminant", "pass", first))
		must(t, set("order_evidence", Sufficient, l.passage))
		if d := l.draft(t); d.Order != Supported {
			t.Fatalf("%+v", d.Experiment.Rule)
		}
	}
	settled()
	// The same draft in another order is the same draft.
	if d := save(func(x *ExperimentRequest) { slices.Reverse(x.Measures); slices.Reverse(x.Contrasts) }); d.Order != Supported {
		t.Fatalf("%+v", d.Experiment.Rule)
	}
	l.gauge(t, "ability", 1, MeasureRequest{Construct: l.construct["ability"], Kind: "column", Column: column("data/panel.csv", "copy")})
	later := l.change(t, "story", 2, op(t, "redefine", object{"element": "speed-resp", "fields": object{"expected": "-"}}))[0].Ref
	for name, edit := range map[string]func(*ExperimentRequest){
		"measure":  func(x *ExperimentRequest) { x.Measures[1] = l.measure["ability"] },
		"model":    func(x *ExperimentRequest) { x.Model = later },
		"edge":     func(x *ExperimentRequest) { x.Edges = []string{"resp-intent"} },
		"contrast": func(x *ExperimentRequest) { x.Contrasts[0].Elements = []string{"resp-intent"} },
	} {
		settled()
		d := save(edit)
		if r := d.Experiment.Rule; d.Order != Undetermined || r.Discriminant.State != "untested" || r.OrderEvidence.State != "unreviewed" || r.Discriminant.Decision != nil {
			t.Errorf("%s: %+v", name, r)
		}
		// Going back does not bring the verdicts back.
		if d = save(func(*ExperimentRequest) {}); d.Order != Undetermined {
			t.Errorf("%s: %+v", name, d.Experiment.Rule)
		}
	}

	// Which contrast tests which arrow counts, and not only that somebody does.
	both := func(first, second string) func(*ExperimentRequest) {
		return func(x *ExperimentRequest) {
			x.Edges = []string{"speed-resp", "resp-intent"}
			x.Contrasts[0].Elements, x.Contrasts[1].Elements = []string{first}, []string{second}
		}
	}
	save(both("speed-resp", "resp-intent"))
	must(t, set("discriminant", "pass", first))
	must(t, set("order_evidence", Sufficient, l.passage))
	if d := save(func(x *ExperimentRequest) {
		both("speed-resp", "resp-intent")(x)
		slices.Reverse(x.Edges)
		slices.Reverse(x.Contrasts)
	}); d.Order != Supported {
		t.Fatalf("%+v", d.Experiment.Rule)
	}
	standing := func() string {
		value := ""
		must(t, l.read(study, func(r *reader) error {
			o, err := r.Latest("experiment", "draft")
			must(t, err)
			d, err := r.Standing("discriminant", o.Ref, nil)
			value = string(d.Value)
			return err
		}))
		return value
	}
	equal(t, standing(), `"pass"`)
	if d := save(both("resp-intent", "speed-resp")); d.Order != Undetermined || d.Experiment.Rule.Discriminant.State != "untested" {
		t.Fatalf("%+v", d.Experiment.Rule)
	}
	equal(t, standing(), `"untested"`)
	// The researcher can take one back as well, and needs no basis for that.
	must(t, set("discriminant", "pass", first))
	_, err := l.SetVerdict(study, me, VerdictRequest{l.head("draft", version), "discriminant", "untested", nil, "重新检验"})
	must(t, err)
	version++
	equal(t, standing(), `"untested"`)
	_, err = l.SetVerdict(study, me, VerdictRequest{l.head("draft", version), "discriminant", "fail", nil, "x"})
	is(t, err, refs.ErrInvalid)

	// Each verdict stands on its own article.
	settled()
	l.retract(t, "first")
	if d := l.draft(t); d.Order != Undetermined || d.Experiment.Rule.Discriminant.State != "pass" {
		t.Fatalf("%+v", d.Experiment.Rule)
	}
	refused(t, set("discriminant", "pass", first), "passage_affected")
	must(t, l.read(study, func(r *reader) error {
		src, err := r.Latest("source", "first")
		must(t, err)
		refused(t, r.usable(src.Ref), "source_retracted")
		return r.usable(l.claim)
	}))
	run := stocked.run["reduced"]
	must(t, set("discriminant", "pass", run))
	if l.draft(t).Order != Supported {
		t.Fatal("the run holds")
	}
	l.Runs = edited{l.Runs, map[refs.Ref]*Run{run: nil}}
	if l.draft(t).Order != Undetermined {
		t.Fatal("the run is in quarantine")
	}
	l.Runs = l.Runs.(edited).Runs
	must(t, set("discriminant", "pass", l.claim))
	if l.draft(t).Order != Supported {
		t.Fatal("the claim holds")
	}
	l.withdraw(t)
	must(t, l.read(study, func(r *reader) error {
		var no *library.Refused
		if err := r.usable(l.claim); !errors.As(err, &no) {
			t.Fatal(err)
		}
		return nil
	}))
}

func TestRuleBelongs(t *testing.T) {
	start := func(t *testing.T) (*lab, *activity) {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		return l, a
	}
	link := func(l *lab, t *testing.T, model string, base int, elements ...string) {
		t.Helper()
		l.link(t, model, base, "full", "resp", elements...)
	}
	// What a contrast tests counts like the arrows of the draft.
	for _, element := range []string{"speed-resp", "w-urgency"} {
		l, a := start(t)
		a.add(ResultShown, "full")
		q := l.design(l.full(t).Ref)
		q.Edges, q.Contrasts = []string{"resp-intent"}, []Planned{planned("c", element, "x", nil)}
		if d := l.save(t, q); d.Timing != "before" || *d.Experiment.Rule.SetSeq != 2 {
			t.Fatalf("%+v", d)
		}
		link(l, t, "story", 2, "w-trust")
		if d := l.draft(t); d.Timing != "before" {
			t.Fatal("the draft does not test this part")
		}
		link(l, t, "story", 2, element)
		if d := l.draft(t); d.Timing != "after" {
			t.Fatal(element, d.Timing)
		}
	}
	// A result that nobody can name may have been this one.
	l, a := start(t)
	a.add(ResultShown, "")
	if d := l.save(t, l.design(l.full(t).Ref)); d.Timing != Unknown || d.Experiment.Rule.Seen.State != "gap" {
		t.Fatalf("%+v", d.Experiment.Rule.Seen)
	}

	// The same words for another variable are a rule that is written now.
	for name, edit := range map[string]func(*lab, *ExperimentRequest){
		"measure":  func(l *lab, q *ExperimentRequest) { q.Measures = []refs.Ref{l.measure["speed"]} },
		"contrast": func(l *lab, q *ExperimentRequest) { q.Contrasts[0].Weights = map[string]int{"slow-low": 1} },
	} {
		l, a := start(t)
		q := l.factorial(l.full(t).Ref, 0)
		if name == "contrast" {
			q.Measures = []refs.Ref{l.measure["speed"]}
		}
		if d := l.save(t, q); d.Timing != "before" {
			t.Fatal(d.Timing)
		}
		a.add(ResultShown, "full")
		q.BaseVersion, q.RequestID = 1, l.request()
		edit(l, &q)
		if d := l.save(t, q); d.Timing != "after" || *d.Experiment.Rule.SetSeq != 2 {
			t.Errorf("%s: %+v", name, d)
		}
	}

	// So is one for groups that are made in another way.
	pages := func(l *lab, q *ExperimentRequest) {
		q.Measures = []refs.Ref{l.measure["speed"], l.measure["warmth"], l.measure["ability"]}
		q.OrderConditions = [][]string{{"warmth", "ability"}, {"ability", "warmth"}}
		q.Timing = []Step{{"warmth", "回信之后"}, {"ability", "一周之后"}}
		q.Edges = []string{"speed-resp", "resp-intent"}
	}
	for name, c := range map[string]struct {
		edit func(*ExperimentRequest)
		same bool
	}{
		"operation": {func(q *ExperimentRequest) {
			x := q.Factors[0].Levels
			x[0].Operation, x[1].Operation = x[1].Operation, x[0].Operation
		}, false},
		"element":  {func(q *ExperimentRequest) { q.Factors[0].Levels[0].Element = "urgency" }, false},
		"dropped":  {func(q *ExperimentRequest) { q.Dropped = []string{"slow-low"} }, false},
		"when":     {func(q *ExperimentRequest) { q.Timing[0].When = "回信之前" }, false},
		"pages":    {func(q *ExperimentRequest) { q.OrderConditions = q.OrderConditions[:1] }, false},
		"question": {func(q *ExperimentRequest) { q.OrderConditions[1] = []string{"warmth", "ability"} }, false},
		"failure":  {func(q *ExperimentRequest) { q.Contrasts[0].Failure = "别的结果" }, false},
		"tested":   {func(q *ExperimentRequest) { q.Contrasts[0].Elements = []string{"resp-intent"} }, false},
		"factor":   {func(q *ExperimentRequest) { q.Factors = append(q.Factors, Treatment{Node: "trust", Kind: "measured"}) }, false},
		"lists": {func(q *ExperimentRequest) {
			slices.Reverse(q.Measures)
			slices.Reverse(q.OrderConditions)
			slices.Reverse(q.Timing)
			slices.Reverse(q.Edges)
			slices.Reverse(q.Contrasts)
			slices.Reverse(q.Factors[0].Levels)
			q.Contrasts[0].Weights["fast-high"] += 0
		}, true},
		// The names of the groups follow the factors.
		"factors": {func(q *ExperimentRequest) {
			slices.Reverse(q.Factors)
			for i, c := range q.Contrasts {
				now := map[string]int{}
				for group, w := range c.Weights {
					a, b, _ := strings.Cut(group, "-")
					now[b+"-"+a] = w
				}
				q.Contrasts[i].Weights = now
			}
		}, true},
		"no weight": {func(q *ExperimentRequest) { q.Contrasts[0].Weights["fast-high"] = 0 }, true},
	} {
		l, a := start(t)
		q := l.factorial(l.full(t).Ref, 0)
		pages(l, &q)
		if d := l.save(t, q); d.Timing != "before" {
			t.Fatal(d.Timing)
		}
		a.add(ResultShown, "full")
		q.BaseVersion, q.RequestID = 1, l.request()
		c.edit(&q)
		want := map[bool][]any{false: {"after", 2}, true: {"before", 1}}[c.same]
		if d := l.save(t, q); d.Timing != want[0] || *d.Experiment.Rule.SetSeq != want[1] {
			t.Errorf("%s: %s %d", name, d.Timing, *d.Experiment.Rule.SetSeq)
		}
	}

	// An arrow that is drawn anew under another name is still the one that was
	// seen.
	l, a = start(t)
	a.add(ResultShown, "full")
	l.full(t)
	link(l, t, "story", 2, "speed-resp")
	anew := l.change(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "remove_edge", object{"edge": "speed-resp"}),
		op(t, "add_edge", object{"edge": Edge{ID: "anew", From: "speed", To: "resp"}}),
		op(t, "add_edge", object{"edge": Edge{ID: "speed-intent", From: "speed", To: "intent"}}),
	}}))[0].Ref
	for element, want := range map[string]string{"speed-intent": "before", "anew": "after"} {
		q := l.design(anew)
		q.ID, q.Edges = element, []string{element}
		o, err := l.SaveExperiment(study, me, q)
		must(t, err)
		d, err := l.Draft(o.Ref)
		must(t, err)
		equal(t, d.Timing, want)
	}

	// A branch comes from its base, with what was seen there.
	l, a = start(t)
	a.add(ResultShown, "full")
	l.full(t)
	link(l, t, "story", 2, "speed-resp")
	out := l.change(t, "story", 2, op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}))
	l.change(t, out[0].Ref.ID, 1, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	must(t, l.read(study, func(r *reader) error {
		o, err := r.Latest("model", out[0].Ref.ID)
		out[0] = o
		return err
	}))
	if d := l.save(t, l.design(out[0].Ref)); d.Timing != "after" {
		t.Fatal(d.Timing)
	}
}

// Two groups never share a name, and each one can be left out by itself.
func TestGroupNames(t *testing.T) {
	l := fixture(t)
	model := l.full(t).Ref
	q := l.design(model)
	q.Factors = []Treatment{speed("x", "y"), urgency()}
	q.Factors[0].Levels[0].ID, q.Factors[0].Levels[1].ID = "a", "a-b"
	q.Factors[1].Levels[0].ID, q.Factors[1].Levels[1].ID = "b-c", "c"
	_, err := l.SaveExperiment(study, me, q)
	refused(t, err, "group_names_clash")
	for i, group := range []string{"slow-low", "slow-high", "fast-low", "fast-high"} {
		q := l.factorial(model, i)
		q.Dropped = []string{group}
		d := l.save(t, q)
		want := []string{}
		for _, c := range q.Contrasts {
			if c.Weights[group] != 0 {
				want = append(want, c.ID)
			}
		}
		equal(t, []any{d.MissingGroups, d.MissingContrasts, len(want)}, []any{[]string{group}, want, 2})
	}
}

// Only the researcher names the treatment of an equation, with a decision.
func TestFocalIsNotAdopted(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	two := l.full(t).Ref
	focal := op(t, "set_focal", object{"outcome": "resp", "node": "speed"})
	o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model",
		Content: l.candidate(t, op(t, "remove_moderation", object{"moderation": "w-trust"}), focal)})
	must(t, err)
	if x := decode[suggest.Suggestion](t, o); !slices.Contains(x.Checks, suggest.Check{Item: "ops[1]", Code: "focal_by_researcher_only"}) {
		t.Fatalf("%+v", x.Checks)
	}
	c := suggest.Choice{ID: o.Ref.ID, Target: &two, Selection: suggest.Selection{Ops: []int{0, 1}}}
	_, err = s.Preview(study, c)
	refused(t, err, "focal_by_researcher_only")
	_, err = s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256})
	refused(t, err, "focal_by_researcher_only")
	if l.stored(t, "story") != two {
		t.Fatal("a version without its decision")
	}
	c.Selection.Ops = []int{0}
	_, err = s.Preview(study, c)
	must(t, err)

	done, err := l.confirm("story", l.preview(t, "story", 2, focal))
	must(t, err)
	if len(done.Outputs) != 1 || len(done.Decisions) != 1 {
		t.Fatalf("%+v", done)
	}
	if d := decode[refs.Decision](t, done.Decisions[0]); d.Kind != "focal" || d.Target != done.Outputs[0].Ref || *decode[Model](t, done.Outputs[0]).Focal["resp"] != "speed" {
		t.Fatalf("%+v", d)
	}
}

// Suggestions are grouped by the graph that they draw. What they say about it
// brings no two together.
func TestStructure(t *testing.T) {
	l := fixture(t)
	s := l.suggestions()
	l.define(t, "trust", 1, Meaning{Name: "信任", Aliases: []string{"信赖"}})
	l.define(t, "warmth", 1, Meaning{Name: "共用"})
	l.define(t, "ability", 1, Meaning{Name: "能力", Aliases: []string{"共用"}})
	l.base(t)
	two := l.stored(t, "story")
	named := func(name string, content json.RawMessage) json.RawMessage {
		return json.RawMessage(strings.Replace(string(content), `"name":"信赖"`, `"name":"`+name+`"`, 1))
	}
	structure := func(target *refs.Ref, content json.RawMessage) (out string, err error) {
		t.Helper()
		o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model", Content: content})
		must(t, err)
		must(t, l.read(study, func(r *reader) error {
			out, err = Models{l.Store}.Structure(r.View, suggest.Content{Body: decode[suggest.Suggestion](t, o).Content, Origin: library.Origin{Origin: &o.Ref}}, target)
			return nil
		}))
		return out, err
	}
	is := func(content json.RawMessage) string {
		t.Helper()
		x, err := structure(&two, content)
		must(t, err)
		return x
	}
	moderate := func(node any, edge string) Op {
		return op(t, "add_moderation", object{"node": node, "edge": edge})
	}
	reliance := object{"id": "reliance", "construct": 0, "measure": 0, "time": 0}
	first := is(l.candidate(t, moderate(reliance, "speed-resp")))
	if first != is(l.candidate(t, moderate(reliance, "speed-resp"))) {
		t.Fatal("the same suggestion twice")
	}
	// The words are the same, and the arrow is another one.
	if first == is(l.candidate(t, moderate(reliance, "resp-intent"))) {
		t.Fatal("another place")
	}
	// The stored construct has the name of the suggested one among its own.
	if first != is(l.candidate(t, moderate(l.node("trust"), "speed-resp"))) || first != is(named("信任", l.candidate(t, moderate(reliance, "speed-resp")))) {
		t.Fatal("another name for the same construct")
	}
	if first == is(named("疲劳", l.candidate(t, moderate(reliance, "speed-resp")))) {
		t.Fatal("another construct")
	}
	later := maps.Clone(reliance)
	later["time"] = 5
	if first == is(l.candidate(t, moderate(later, "speed-resp"))) {
		t.Fatal("measured at another time")
	}
	arrow := func(expected string) Op {
		return op(t, "add_edge", object{"edge": Edge{ID: "speed-intent", From: "speed", To: "intent", Expected: expected, Evidence: []Evidence{}}})
	}
	if is(l.candidate(t, arrow("+"))) == is(l.candidate(t, arrow("-"))) {
		t.Fatal("the arrows have opposite signs")
	}
	opposite := json.RawMessage(strings.Replace(string(l.candidate(t, moderate(reliance, "speed-resp"))), `"expected":"+"`, `"expected":"-"`, 1))
	if first == is(opposite) {
		t.Fatal("the assistants expect opposite signs")
	}
	// By another way to the same graph.
	if first != is(l.candidate(t, moderate(reliance, "resp-intent"), op(t, "retarget", object{"moderation": "w-reliance", "edge": "speed-resp"}))) {
		t.Fatal("the graph counts, and not the steps")
	}
	// Without the model, or with a name of two constructs, nobody can say.
	if _, err := structure(nil, l.candidate(t, moderate(reliance, "speed-resp"))); err == nil {
		t.Fatal("there is no such arrow")
	}
	if _, err := structure(&two, named("共用", l.candidate(t, moderate(reliance, "speed-resp")))); err == nil {
		t.Fatal("two constructs have this name")
	}
	if _, err := structure(&two, l.candidate(t, op(t, "add_node", object{"node": reliance}), op(t, "add_node", object{"node": l.node("trust")}))); err == nil {
		t.Fatal("one variable twice")
	}

	// New constructs that give each other's names are one.
	fresh := func(content json.RawMessage, name string, aliases ...string) json.RawMessage {
		return json.RawMessage(strings.Replace(string(named(name, content)), `"aliases":[]`, `"aliases":`+text(t, aliases), 1))
	}
	place := func(edge string) json.RawMessage { return l.candidate(t, moderate(reliance, edge)) }
	tired := is(fresh(place("speed-resp"), "疲劳", "倦怠"))
	if tired != is(fresh(place("speed-resp"), "倦怠", "疲劳")) {
		t.Fatal("one names the other")
	}
	if tired == is(fresh(place("resp-intent"), "倦怠", "疲劳")) {
		t.Fatal("another place")
	}
	if tired == is(fresh(place("speed-resp"), "倦怠")) {
		t.Fatal("nobody says that these are one")
	}
	if first != is(fresh(place("speed-resp"), "依靠", "信赖")) {
		t.Fatal("a stored construct has this alias")
	}
	twins := strings.Replace(string(fresh(l.candidate(t, op(t, "add_node", object{"node": reliance}), op(t, "add_node", object{"node": object{"id": "other", "construct": 1, "measure": nil, "time": 0}})), "疲劳", "倦怠")), `"name":"没有用到"`, `"name":"倦怠"`, 1)
	if _, err := structure(&two, json.RawMessage(twins)); err == nil {
		t.Fatal("two new constructs share a name")
	}

	// A stored one is what it is, whatever it is called today.
	old := l.node("trust")
	l.define(t, "trust", 2, Meaning{Name: "依赖"})
	if is(l.candidate(t, moderate(old, "speed-resp"))) != is(l.candidate(t, moderate(l.node("trust"), "speed-resp"))) {
		t.Fatal("a new name made it another construct")
	}
	l.define(t, "inside", 1, Meaning{Name: "信任"})
	if is(l.candidate(t, moderate(old, "speed-resp"))) == is(l.candidate(t, moderate(l.node("inside"), "speed-resp"))) {
		t.Fatal("another construct took the name over")
	}
}

// One variable is one factor. Two of them would make groups that nobody can tell
// apart, with one place for two weights.
func TestOneFactorPerVariable(t *testing.T) {
	l := fixture(t)
	model := l.full(t).Ref
	again := speed("一周后回信", "当天回信")
	for name, second := range map[string]Treatment{
		"manipulated twice": again,
		"other levels":      {Node: "speed", Kind: "manipulated", Levels: []Level{{"never", "不回信", "speed"}}},
		"also measured":     {Node: "speed", Kind: "measured"},
	} {
		q := l.factorial(model, 0)
		q.Factors = []Treatment{speed("隔日回信", "立刻回信"), second}
		q.Contrasts = nil
		if name == "manipulated twice" {
			q.Contrasts = []Planned{planned("c", "speed-resp", "x", map[string]int{"slow-fast": 1, "fast-slow": -1})}
		}
		_, err := l.SaveExperiment(study, me, q)
		refused(t, err, "duplicate_factor")
	}
	// Another variable may have the same levels, and each group keeps its weight.
	a := &activity{}
	l.Activity = a
	a.add(CoverageStarted, "")
	again.Node = "urgency"
	q := l.design(model)
	q.Measures = []refs.Ref{l.measure["speed"]}
	q.Factors = []Treatment{speed("隔日回信", "立刻回信"), again}
	q.Contrasts = []Planned{planned("c", "speed-resp", "x", map[string]int{"slow-fast": 1, "fast-slow": -1})}
	if d := l.save(t, q); d.Timing != "before" || len(d.Experiment.Groups) != 4 {
		t.Fatalf("%+v", d)
	}
	a.add(ResultShown, "full")
	q.BaseVersion, q.RequestID = 1, l.request()
	slices.Reverse(q.Factors[0].Levels)
	if d := l.save(t, q); d.Timing != "before" {
		t.Fatal("the same rule in another order")
	}
	q.BaseVersion, q.RequestID = 2, l.request()
	q.Contrasts[0].Weights = map[string]int{"slow-fast": -1, "fast-slow": 1}
	if d := l.save(t, q); d.Timing != "after" || *d.Experiment.Rule.SetSeq != 2 {
		t.Fatal("the weights changed places")
	}
}

// A run belongs to the arrow that it was linked to, and not to whatever has that
// name later. Only what is on no arrow has nothing but its name.
func TestLinkedPlace(t *testing.T) {
	many := func(ops ...Op) Op { return op(t, "batch", object{"ops": ops}) }
	cut := func(id string) Op { return op(t, "remove_edge", object{"edge": id}) }
	draw := func(id, from, to string) Op {
		return op(t, "add_edge", object{"edge": Edge{ID: id, From: from, To: to}})
	}
	off := op(t, "remove_moderation", object{"moderation": "w-trust"})
	move := func(to string) Op { return op(t, "retarget", object{"moderation": "w-trust", "edge": to}) }
	idle := many(op(t, "add_moderation", object{"node": "trust", "edge": "resp-intent"}), cut("resp-intent"))
	still := op(t, "set_time", object{"node": "intent", "time": 9})
	for name, c := range map[string]struct {
		early        Op // before the run is linked
		linked       string
		late         Op
		tested, want string
	}{
		"same arrow":               {nil, "speed-resp", still, "speed-resp", "after"},
		"other ends":               {nil, "speed-resp", many(cut("speed-resp"), draw("speed-resp", "speed", "intent")), "speed-resp", "before"},
		"other name":               {nil, "speed-resp", many(cut("speed-resp"), draw("new", "speed", "resp")), "new", "after"},
		"same moderation":          {nil, "w-trust", still, "w-trust", "after"},
		"moved":                    {nil, "w-trust", move("resp-intent"), "w-trust", "before"},
		"moderation, now an arrow": {nil, "w-trust", many(off, draw("w-trust", "speed", "intent")), "w-trust", "before"},
		"let go":                   {nil, "w-trust", cut("speed-resp"), "w-trust", "after"},
		"let go, another":          {nil, "w-urgency", cut("speed-resp"), "w-trust", "before"},
		"off, now an arrow":        {idle, "w-trust-2", many(op(t, "remove_moderation", object{"moderation": "w-trust-2"}), draw("w-trust-2", "speed", "intent")), "w-trust-2", "before"},
		"off, now on one":          {idle, "w-trust-2", many(draw("later", "speed", "intent"), op(t, "retarget", object{"moderation": "w-trust-2", "edge": "later"})), "w-trust-2", "after"},
		"arrow, now off":           {draw("w-speed", "urgency", "intent"), "w-speed", many(cut("w-speed"), op(t, "add_moderation", object{"node": "speed", "edge": "resp-intent"}), cut("resp-intent")), "w-speed", "before"},
		"variable, now an arrow":   {nil, "trust", many(op(t, "remove_node", object{"node": "trust"}), draw("trust", "speed", "intent")), "trust", "before"},
	} {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, "full")
		l.full(t)
		base := 2
		if c.early != nil {
			l.change(t, "story", base, c.early)
			base++
		}
		l.link(t, "story", base, "full", "resp", c.linked)
		o := l.change(t, "story", base, c.late)[0]
		q := l.design(o.Ref)
		if m := decode[Model](t, o); m.edge(c.tested) != nil {
			q.Edges = []string{c.tested}
		} else {
			q.Edges, q.Contrasts = []string{m.Edges[0].ID}, []Planned{planned("c", c.tested, "x", nil)}
		}
		if d := l.save(t, q); d.Timing != c.want {
			t.Errorf("%s: %s", name, d.Timing)
		}
	}
	// Neither does a variable that was made anew for the same construct hide what
	// was seen. One for another construct is something else.
	for construct, want := range map[string]string{"speed": "after", "warmth": "before"} {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, "full")
		l.full(t)
		l.link(t, "story", 2, "full", "resp", "speed-resp")
		again := l.node(construct)
		again.ID, again.Time = "again", l.node("speed").Time
		q := l.design(l.change(t, "story", 2, many(op(t, "remove_node", object{"node": "speed"}), op(t, "add_node", object{"node": again}), draw("speed-resp", "again", "resp")))[0].Ref)
		if q.Edges, q.Factors, q.Contrasts = []string{"speed-resp"}, nil, nil; l.save(t, q).Timing != want {
			t.Errorf("made anew for %s: not %s", construct, want)
		}
	}
	// A factor of the draft is a variable, and counts as one.
	for node, want := range map[string]string{"speed": "after", "trust": "before"} {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, "full")
		q := l.design(l.full(t).Ref)
		q.Edges, q.Factors = []string{"resp-intent"}, []Treatment{speed("隔日回信", "立刻回信")}
		l.link(t, "story", 2, "full", "resp", node)
		if d := l.save(t, q); d.Timing != want {
			t.Errorf("%s: %s", node, d.Timing)
		}
	}
}

// What a script makes of a column that the seen run has may be what it used.
func TestTimingOfDerived(t *testing.T) {
	for run, want := range map[string]string{"full": Unknown, "app": "before"} {
		l, a := fixture(t), &activity{}
		l.Activity = a
		a.add(CoverageStarted, "")
		a.add(ResultShown, run)
		c := column("data/panel.csv", "warmth")
		must(t, json.Unmarshal([]byte(`{"name":"centred","rule":"center"}`), &c.Derived))
		l.gauge(t, "centred", 0, MeasureRequest{Construct: l.construct["warmth"], Kind: "column", Column: c})
		q := l.design(l.full(t).Ref)
		q.Measures = []refs.Ref{l.measure["centred"]}
		if d := l.save(t, q); d.Timing != want {
			t.Errorf("%s: %s", run, d.Timing)
		}
	}
}
