package design

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// layout compares groups, cost and lost effects with the sample.
func layout(t testing.TB, p Page, want cost) {
	t.Helper()
	got := cost{Groups: len(p.Layout.Kept()), Cost: *p.Layout.CostMicros, Complete: p.Layout.Complete, Planned: p.Design.PlannedN, Lost: []string{}}
	for _, e := range p.Layout.Lost {
		name := e[0]
		if len(e) > 1 {
			name = "interaction"
		}
		got.Lost = append(got.Lost, name)
	}
	equal(t, got, want)
}

func TestP12_T05_speed_urgency_measured_Measured(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	layout(t, l.page(p), expected(t).Design.Measured)
	// A trait that is only measured needs a time and a method, not a group.
	if !slices.Contains(l.page(p).Design.Gaps, Gap{"urgency", "occasion_or_method"}) {
		t.Fatal("the open part of a measured trait is not listed")
	}
	p.Factors[1].Occasion, p.Factors[1].Method = "before", "interaction term"
	if slices.Contains(l.page(p).Design.Gaps, Gap{"urgency", "occasion_or_method"}) {
		t.Fatal("still open")
	}
}

func TestP12_T05_urgency_manipulated_Crossed(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	x := l.page(manipulated(t, p))
	layout(t, x, expected(t).Design.Cross)
	equal(t, x.Layout.ids(), []string{"slow-low", "slow-high", "fast-low", "fast-high"})
	equal(t, x.Design.Interventions, []string{"speed", "urgency"})
}

func TestP12_T05_missing_cell_MissingCell(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p = manipulated(t, p)
	p.Cells = []Cell{{Levels: sample[struct{ Delete map[string]string }](t, "variants.json").Delete, Removed: true}}
	x := l.page(p)
	layout(t, x, expected(t).Design.Deleted)
	// The removed group stays in sight until the researcher confirms.
	if len(x.Layout.Groups) != 4 || !x.Layout.Groups[3].Removed {
		t.Fatal("the removed group is gone", x.Layout.Groups)
	}
	equal(t, x.Layout.Remaining, []Simple{{"urgency", [2]string{"slow-low", "slow-high"}}, {"speed", [2]string{"slow-low", "fast-low"}}})
}

func TestP12_R12_03_Cells(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p = manipulated(t, p)
	other := l.refs["material"]
	p.Cells = []Cell{
		{Levels: map[string]string{"speed": "fast", "urgency": "low"}, N: ptr(20), PriceMicros: ptr(int64(7)), Material: &other, Exclude: ptr("not read"), Replace: ptr("same day")},
		{Levels: map[string]string{"speed": "slow", "urgency": "high"}, Removed: true},
	}
	x := l.page(p).Layout
	// 100 fixed, 20 people at 7, and two groups of 10 people at 10.
	if *x.CostMicros != 100+140+200 || *x.Groups[2].CostMicros != 140 || x.Groups[2].Exclude != "not read" || x.Groups[2].Replace != "same day" || x.Groups[0].Exclude != "none" {
		t.Fatal(*x.CostMicros, x.Groups[2])
	}
	p.Groups.N = nil
	if x := l.page(p).Layout; x.CostMicros != nil || x.Groups[0].N != nil {
		t.Fatal("a cost without the size of every group", *x.CostMicros)
	}
	for name, cells := range map[string][]Cell{
		"unknown":  {{Levels: map[string]string{"speed": "medium", "urgency": "low"}}},
		"partial":  {{Levels: map[string]string{"speed": "fast"}}},
		"twice":    {p.Cells[0], p.Cells[0]},
		"negative": {{Levels: p.Cells[0].Levels, N: ptr(0)}},
		"none": {{Levels: map[string]string{"speed": "slow", "urgency": "low"}, Removed: true}, {Levels: map[string]string{"speed": "slow", "urgency": "high"}, Removed: true},
			{Levels: map[string]string{"speed": "fast", "urgency": "low"}, Removed: true}, {Levels: map[string]string{"speed": "fast", "urgency": "high"}, Removed: true}},
	} {
		p.Cells = cells
		if _, err := l.Preview(study, Head{}, p); !errors.Is(err, refs.ErrInvalid) {
			t.Fatal(name, err)
		}
	}
	p.Cells = []Cell{{Levels: map[string]string{"speed": "fast", "urgency": "low"}, PriceMicros: ptr(int64(1) << 62), N: ptr(4)}}
	_, err := l.Preview(study, Head{}, p)
	field(t, err, "price_micros")
}

func TestP12_R12_04_Moderator(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	l.save(p)
	x, err := l.Page(l.save(manipulated(t, p)), nil)
	must(t, err)
	want := expected(t).Design.Split
	equal(t, x.Split, want)
	// The order in which the factors are listed changes nothing.
	slices.Reverse(p.Factors)
	back := l.page(manipulated(t, p)).Layout
	if got := Split(l.page(p).Layout, back); !maps.EqualFunc(got, want, func(a, b []string) bool {
		return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
	}) {
		t.Fatal(got)
	}
}

func TestP12_T05_planned_n_blank_BlankN(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	ref := l.save(p)
	x, err := l.Page(ref, nil)
	must(t, err)
	if x.Design.PlannedN != nil || x.Design.Decision != nil || len(x.Mentioned) != 1 || x.Mentioned[0].N != 240 {
		t.Fatal("the size in the graph is shown and never taken over", x.Design.PlannedN, x.Mentioned)
	}
	q := SampleRequest{Head: l.head("design", 1), N: 24, Reason: "按预算"}
	_, err = l.SetSample(study, bot, q)
	is(t, err, refs.ErrIdentity)
	o, err := l.SetSample(study, me, q)
	must(t, err)
	d := decode[Design](t, o)
	if *d.PlannedN != 24 || d.Decision == nil {
		t.Fatal(d.PlannedN)
	}
	must(t, l.Read(study, func(r *Reader) error {
		o, err := r.Resolve(*d.Decision)
		must(t, err)
		x, err := refs.Read[refs.Decision](o)
		if x.Kind != "sample_n" || x.Target != ref || string(x.Value) != "24" || !x.By.IsResearcher() {
			t.Error(x)
		}
		return err
	}))
	// It stays while the groups are the same and goes when they change.
	l.refs["design"] = o.Ref
	p.Primary = "slow"
	kept, err := l.Page(l.save(p), nil)
	must(t, err)
	changed, err := l.Page(l.save(manipulated(t, p)), nil)
	must(t, err)
	if kept.Design.PlannedN == nil || changed.Design.PlannedN != nil {
		t.Fatal("size", kept.Design.PlannedN, changed.Design.PlannedN)
	}
	for _, q := range []SampleRequest{{N: 0, Reason: "x"}, {N: 5, Reason: " "}} {
		q.Head = l.head("design", 4)
		_, err = l.SetSample(study, me, q)
		is(t, err, refs.ErrInvalid)
	}
	// A plan has no place for a size, so a request that carries one is refused.
	var plan DesignRequest
	is(t, refs.Parse([]byte(`{"request_id":"r","id":"design","base_version":4,"planned_n":240}`), &plan), refs.ErrInvalid)
}

func TestP12_R12_01_SourcePath(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	l.graph.models["warm"] = Model{Mediator: "warmth", Edges: []Edge{{"e1", "speed", "warmth"}, {"e2", "warmth", "intention"}}, Moderations: []Moderation{{"m1", "urgency"}}, Controls: []string{"age"}}
	l.graph.models["skill"] = Model{Mediator: "ability", Edges: []Edge{{"e3", "speed", "ability"}, {"e4", "ability", "intention"}}}
	p.Controls = []string{"age"}
	warm, skill := l.refs["warm"], l.refs["skill"]
	x := l.page(p).Design
	equal(t, x.Origins["speed"], []Origin{{warm, "edge", "e1"}, {skill, "edge", "e3"}})
	equal(t, x.Origins["urgency"], []Origin{{warm, "moderation", "m1"}})
	equal(t, x.Origins["warmth"], []Origin{{warm, "edge", "e1"}, {warm, "edge", "e2"}})
	equal(t, x.Origins["age"], []Origin{{warm, "control", "age"}})
	// A missing manipulation, measure or origin is listed and not filled in.
	p.Factors[0].Levels[1].Operation = " "
	p.Predictions = p.Predictions[1:]
	x = l.page(p).Design
	for _, g := range []Gap{{"speed/fast", "operation"}, {"warmth", "measure"}, {"response", "measure"}, {"trust", "origin"}} {
		if !slices.Contains(x.Gaps, g) {
			t.Error("not listed", g, x.Gaps)
		}
	}
	if x.Factors[0].Levels[1].Operation != " " {
		t.Error("filled in")
	}

	// A plan starts from a draft. What the draft leaves open stays open.
	measure := l.keep("measure", "kindness")
	l.graph.drafts["draft"] = Draft{Path: []string{"speed", "warmth", "intention"}, Primary: "fast", Factors: sample[Design](t, "design.json").Factors, Measures: []refs.Ref{measure}}
	started, err := l.Propose(study, l.refs["draft"], []refs.Ref{warm, skill})
	must(t, err)
	if started.Target != "intention" || started.Groups.N != nil || started.Predictions[0].Expected["warm"] != Unspecified {
		t.Fatal(started)
	}
	l.graph.measures["kindness"] = Measure{Construct: "warmth", Items: []string{"友善吗"}}
	l.save(started)

	l.Causal = nil
	_, err = l.Preview(study, Head{}, p)
	is(t, err, ErrNotWired)
}

func (r Reading) of(name string) Observation {
	i := slices.IndexFunc(r.Observations, func(o Observation) bool { return slices.Contains(o.Members, name) })
	return r.Observations[i]
}

func TestP12_R12_02_Predictions(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p, want := manipulated(t, p), expected(t).Design
	got := l.page(p).Predictions
	for name, w := range map[string]observation{"unique": want.Unique, "second": want.Second, "shared": want.Shared, "unknown": want.Unknown} {
		o := got.of(name)
		equal(t, []any{o.Kind, o.Results}, []any{w.Kind, w.Results})
	}
	if !got.Distinguishable || len(got.Missing) > 0 {
		t.Fatal(got.Missing)
	}
	// Both observations that differ have to fit one mechanism.
	for _, c := range []struct{ unique, second, mechanism string }{{"+", "-", "warm"}, {"-", "+", "skill"}, {"+", "+", ""}, {"+", "", ""}, {"0", "0", ""}} {
		if m := got.Judge(map[string]string{"unique": c.unique, "second": c.second, "shared": "+"}); m != c.mechanism {
			t.Error(c, m)
		}
	}
	// Each condition is needed, and the ones that fail are named.
	for reason, change := range map[string]func(*Plan){
		"no_differing_observation": func(p *Plan) {
			p.Predictions[0].Expected = map[string]string{"warm": "+", "skill": "+"}
			p.Predictions[1].Expected = map[string]string{"warm": "-", "skill": Unspecified}
		},
		"mediators_share_items":   func(p *Plan) { p.Predictions[1].Item = "trust in agent" },
		"discriminant_not_passed": func(p *Plan) { p.Draft = nil },
		"single_correlation":      func(p *Plan) { p.Factors[0].Kind, p.Factors[1].Kind = Measured, Measured },
	} {
		_, q := speed(t)
		q = manipulated(t, q)
		q.Draft, q.Mechanisms, q.Material = p.Draft, p.Mechanisms, p.Material
		change(&q)
		got := l.page(q).Predictions
		if equal(t, codes(got.Missing), []string{reason}); got.Distinguishable {
			t.Error(reason)
		}
	}
	// An observation without any measure of its own proves nothing.
	bare := manipulated(t, p)
	bare.Predictions = append([]Prediction{}, p.Predictions...)
	bare.Predictions[0].Expected = map[string]string{"warm": "+", "skill": "+"}
	bare.Predictions[1].Expected = map[string]string{"warm": "+", "skill": "+"}
	bare.Predictions = append(bare.Predictions, Prediction{Observation: "idea", ReportTerm: "idea", Direction: "two_sided", Alpha: ptr(json.Number("0.05")), Expected: map[string]string{"warm": "+", "skill": "-"}})
	equal(t, codes(l.page(bare).Predictions.Missing), []string{"no_own_measure"})
	// Separate times stand in for a manipulation.
	p.Factors[0].Kind, p.Factors[1].Kind = Measured, Measured
	p.Predictions[0].Occasion, p.Predictions[1].Occasion = "day 1", "day 14"
	if x := l.page(p).Predictions; !x.Distinguishable {
		t.Error(x.Missing)
	}
	p.Predictions[1].Occasion = "day 1"
	equal(t, codes(l.page(p).Predictions.Missing), []string{"single_correlation"})
	for name, change := range map[string]func(*Prediction){
		"sign":        func(x *Prediction) { x.Expected = map[string]string{"warm": "up", "skill": "-"} },
		"model":       func(x *Prediction) { x.Expected = map[string]string{"warm": "+", "other": "-"} },
		"alpha":       func(x *Prediction) { x.Alpha = ptr(json.Number("1")) },
		"equivalence": func(x *Prediction) { x.Equivalence = &[2]json.Number{"0.2", "-0.2"} },
		"zero":        func(x *Prediction) { x.Direction = "zero" },
		"term":        func(x *Prediction) { x.ReportTerm = "second" },
	} {
		q := p
		q.Predictions = slices.Clone(p.Predictions)
		change(&q.Predictions[0])
		if _, err := l.Preview(study, Head{}, q); !errors.Is(err, refs.ErrInvalid) {
			t.Error(name, err)
		}
	}
}

func TestP12_T05_duplicated_item_CopiedItem(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p = manipulated(t, p)
	twin := sample[struct {
		Duplicate struct{ Item, Column, Source string }
	}](t, "variants.json").Duplicate
	copied := func() []Prediction { return slices.Clone(p.Predictions) }
	check := func(name string, list []Prediction, members ...string) {
		t.Helper()
		q := p
		q.Predictions = list
		got := l.page(q).Predictions
		if got.Distinguishable != expected(t).Design.Copy.Distinguishable || !slices.Equal(got.of(members[0]).Members, members) || len(got.Copies) != 1 {
			t.Fatal(name, got)
		}
	}
	list := copied()
	list[0].Item, list[0].Column, list[0].Source = twin.Item, twin.Column, twin.Source
	check("sample", list, "shared", "unique")
	if o := l.page(p).Predictions; !o.Distinguishable {
		t.Fatal("the original", o.Missing)
	}
	// Another wording of the column, or another order of the list, is no way out.
	list = copied()
	list[0].Item = twin.Item
	check("item", list, "shared", "unique")
	list = copied()
	list[0].Source = "Shared"
	check("source", list, "shared", "unique")
	slices.Reverse(list)
	check("order", list, "shared", "unique")
	// A copy whose data are the same is found by comparing the data.
	l.graph.drafts["draft"] = Draft{Discriminant: Discriminant{"pass", []Measure{{"warmth", []string{"w"}, ""}, {"ability", []string{"a"}, ""}}}}
	for i, id := range []string{"w", "a", "i"} {
		ref := l.keep("measure", id)
		l.graph.measures[id] = Measure{Construct: []string{"warmth", "ability", "intention"}[i], Items: []string{id}}
		list = copied()
		p.Predictions[i].Measure = &ref
	}
	if o := l.page(p).Predictions; !o.Distinguishable {
		t.Fatal("three measures", o.Missing)
	}
	l.graph.related[[2]string{"w", "i"}] = "unknown"
	if o := l.page(p).Predictions; !o.Distinguishable || !slices.Equal(o.Unverified, [][2]string{{"unique", "shared"}}) {
		t.Fatal("unknown", o.Unverified)
	}
	l.graph.related[[2]string{"w", "i"}] = "no"
	check("data", copied(), "shared", "unique")
	if x := l.page(manipulated(t, p)).Predictions; x.of("unique").Kind != "undetermined" {
		t.Fatal("one of two expectations was picked", x.of("unique"))
	}
}

func TestP12_R12_05_Tone(t *testing.T) {
	t.Parallel()
	l, _ := speed(t)
	var m Material
	must(t, l.Read(study, func(r *Reader) (err error) { m, err = r.Material(l.refs["material"]); return err }))
	want := expected(t).Design
	for to, w := range map[string]struct {
		Unintended bool
		Diff       [][2]string
		Counts     [5]int
	}{"fast": want.Speed, "pushy": want.Tone} {
		d, err := m.Compare("slow", to)
		must(t, err)
		edits := [][2]string{}
		for _, e := range d.Edits {
			edits = append(edits, [2]string{e.From, e.To})
		}
		c := d.Counts
		equal(t, []any{d.Unintended.Any, edits, [5]int{c.Characters, c.Sentences, c.Numbers, c.Addresses, c.Entries}}, []any{w.Unintended, w.Diff, w.Counts})
	}
	d, err := m.Compare("slow", "pushy")
	must(t, err)
	equal(t, d.Unintended.Edits, []Edit{{"您好。", "快點！"}})
	if len(d.Unintended.Tones) != 1 || d.Unintended.Tones[0].Quote != "快點！" || !d.Unintended.Tones[0].By.IsResearcher() {
		t.Fatal("the marked sentence", d.Unintended.Tones)
	}
	// Words of the manipulation may be longer. The same words elsewhere may not.
	q := wording(t)
	q.Head, q.Tones = l.head("", 0), nil
	q.Versions[1].Text, q.Versions[1].Carries = "您好。回覆需 一個工作日。", []string{"一個工作日"}
	q.Versions[2] = Version{"pushy", q.Versions[0].Text, q.Versions[0].Carries, []string{"time", "notice"}}
	o, err := l.SaveMaterial(study, me, q)
	must(t, err)
	m = decode[Material](t, o)
	if d, err = m.Compare("slow", "fast"); err != nil || d.Unintended.Any || d.Counts == (Counts{}) {
		t.Fatal(d, err)
	}
	if d, err = m.Compare("slow", "pushy"); err != nil || !d.Unintended.Order || !d.Unintended.Any || len(d.Edits) > 0 {
		t.Fatal("the order shown differs", d, err)
	}
	_, err = m.Compare("slow", "none")
	is(t, err, refs.ErrNotFound)
	q = wording(t)
	q.Head, q.Tones[0].Quote = l.head("", 0), "快"
	_, err = l.SaveMaterial(study, me, q)
	refused(t, err, "quote_not_a_sentence")
	q = wording(t)
	q.Head, q.Versions[0].Carries = l.head("", 0), []string{"6 天"}
	_, err = l.SaveMaterial(study, me, q)
	field(t, err, "versions.slow.carries")
}

func TestP12_R12_06_Timing(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	equal(t, codes(l.page(p).Timing), []string{"recall", "recall", "prompt"})
	if n := l.page(p).Timing[0]; n.Item != "trust" {
		t.Fatal(n)
	}
	p.Order = []string{"assign", "trust", "mediator", "present", "outcome", "check"}
	equal(t, l.page(p).Timing, []Note{})
	for _, order := range [][]string{{"present", "assign", "outcome"}, {"assign", "outcome", "present"}, {"assign", "present"}, {"assign", "present", "outcome", "present"}} {
		p.Order = order
		_, err := l.Preview(study, Head{}, p)
		field(t, err, "order")
	}
	p.Order = nil
	if !slices.Contains(l.page(p).Design.Gaps, Gap{"order", "order"}) {
		t.Fatal("an open order is a gap")
	}
}

func TestP12_Q342_AssignmentUnit(t *testing.T) {
	t.Parallel()
	a := scenarios(t)["ratio"]
	var v float64
	must(t, json.Unmarshal(expected(t).Power["variance"], &v))
	p, err := a.check()
	must(t, err)
	near(t, p.spread/10, v)
	// More people in the same teams help less than more teams.
	people, teams := a, a
	people.M, people.Budget, teams.Budget = 10, ptr(int64(1)<<40), ptr(int64(1)<<40)
	people.MaxUnits, teams.MaxUnits = 30, 60
	x, err := people.Estimate()
	must(t, err)
	y, err := teams.Estimate()
	must(t, err)
	if *x.Reverse.Detectable <= *y.Reverse.Detectable {
		t.Fatal("people were counted as independent units")
	}
	l, plan := speed(t)
	plan.Allocation = &Allocation{"team", "person", ptr(8), ptr(24), true}
	if got := l.page(plan).Design.Allocation; *got.NAssign != 8 || *got.NObserve != 24 {
		t.Fatal(got)
	}
	for _, a := range []Allocation{{"team", "person", nil, nil, false}, {"person", "person", nil, nil, true}, {"team", "person", ptr(24), ptr(8), true},
		{"person", "person", ptr(8), ptr(24), false}, {"", "person", nil, nil, true}} {
		plan.Allocation = &a
		_, err := l.Preview(study, Head{}, plan)
		field(t, err, "allocation")
	}
}

func TestP12_R12_10_Pilot(t *testing.T) {
	t.Parallel()
	l, _ := speed(t)
	keys := []string{}
	for _, row := range lines(t, "formal.csv") {
		keys = append(keys, row[0])
	}
	seen := sample[struct{ Keys []string }](t, "pilot.json").Keys
	try := func(id string, keys ...string) refs.Ref {
		o, err := l.SavePilot(study, me, PilotRequest{l.head(id, 0), Trial{Material: l.refs["material"], Checks: Checks{passed, passed, passed}, Batch: id, Keys: keys}})
		must(t, err)
		return o.Ref
	}
	pilot, formal := try("pilot", seen...), l.keep("measure", "formal")
	domain := func(confirm bool, sources ...refs.Ref) refs.Ref {
		q := DomainRequest{Head: l.head("", 0), Unit: "person", Normalize: "casefold", Confirm: confirm, Reason: "逐项核对"}
		for _, s := range sources {
			q.Sources = append(q.Sources, DomainSource{s, []string{"observe_unit"}})
		}
		o, err := l.SaveDomain(study, me, q)
		must(t, err)
		return o.Ref
	}
	l.Seen = views(nil)
	d := domain(true, formal, pilot)
	x, err := l.Independence(study, d, formal, keys)
	must(t, err)
	// The pilot wrote the key in lower case. It is the same person.
	if x.State != "overlap" || !x.Blocked || x.Batches[0].State != "overlap_undecided" || !slices.Equal(x.Batches[0].Keys, []string{"T02-2"}) || x.Batches[0].Text == "" {
		t.Fatal(x)
	}
	// An informed decision opens the way, and the sample still overlaps.
	q := AcceptRequest{RequestID: l.head("", 0).RequestID, Source: pilot, Domain: d, Reason: "已知重叠"}
	_, err = l.AcceptOverlap(study, bot, q)
	is(t, err, refs.ErrIdentity)
	_, err = l.AcceptOverlap(study, me, q)
	must(t, err)
	if x, err = l.Independence(study, d, formal, keys); err != nil || x.Blocked || x.State != "overlap" || x.Batches[0].Decision == nil {
		t.Fatal(x, err)
	}
	// It does not cover another domain, nor a second batch with the same person.
	if x, err = l.Independence(study, domain(true, formal, pilot), formal, keys); err != nil || !x.Blocked {
		t.Fatal("another domain", x, err)
	}
	second := try("second", "T02-2", "x-1")
	both := domain(true, formal, pilot, second)
	if x, err = l.Independence(study, both, formal, keys); err != nil || len(x.Batches) != 2 || !x.Blocked || x.Batches[0].Count != 1 || x.Batches[1].Count != 1 {
		t.Fatal("two batches", x, err)
	}
	// What was seen elsewhere counts too.
	l.Seen = views{{Domain: &both, Source: l.keep("measure", "log"), Keys: sample[struct{ Explore []string }](t, "experiment.json").Explore, Complete: true, Use: "explore"}}
	if x, err = l.Independence(study, both, formal, keys); err != nil || x.State != "overlap" || x.Batches[2].Use != "explore" || x.Batches[2].Count != 1 || !x.Blocked {
		t.Fatal("reported views", x, err)
	}
	_, err = l.AcceptOverlap(study, me, AcceptRequest{RequestID: l.head("", 0).RequestID, Source: l.refs["log"], Domain: both, Reason: "已知重叠"})
	must(t, err)
	if x, err = l.Independence(study, both, formal, keys); err != nil || x.Batches[2].Decision == nil || x.Batches[0].Decision != nil || !x.Blocked {
		t.Fatal("a decision about one batch covers only that batch", x, err)
	}
	fine := []string{"new-1"}
	if x, err = l.Independence(study, both, formal, fine); err != nil || x.State != "new" || x.Blocked {
		t.Fatal("a new sample", x, err)
	}
	l.Seen = views{{Domain: &both, Source: l.refs["log"], Keys: nil, Complete: false, Use: "explore"}}
	unverified := func(name string, d refs.Ref) {
		t.Helper()
		if x, err := l.Independence(study, d, formal, fine); err != nil || x.State != "unverified" {
			t.Fatal(name, x, err)
		}
	}
	unverified("incomplete log", both)
	l.Seen = views(nil)
	unverified("unconfirmed domain", domain(false, formal, pilot, second))
	unverified("batch outside the domain", domain(true, formal, pilot))
	unverified("sample outside the domain", domain(true, pilot, second))
	l.Seen = nil
	unverified("nobody records views", both)

	// Nobody who was seen can be taken off the list.
	_, err = l.SavePilot(study, me, PilotRequest{l.head("pilot", 1), Trial{Material: l.refs["material"], Checks: Checks{passed, passed, passed}, Batch: "pilot", Keys: []string{"other"}}})
	refused(t, err, "seen_keys_dropped")
}

type views []Batch

func (v views) Seen(refs.Study) ([]Batch, error) { return v, nil }

func TestP12_R12_14_Comprehension(t *testing.T) {
	t.Parallel()
	l, _ := speed(t)
	x := sample[struct {
		Issue, Change, Batch string
		NextVersion          int `json:"next_version"`
		Keys                 []string
	}](t, "pilot.json")
	material, measure := l.refs["material"], l.keep("measure", "kindness")
	trial := func(c Checks, list ...Failure) (Pilot, error) {
		o, err := l.SavePilot(study, me, PilotRequest{l.head("", 0), Trial{Material: material, Checks: c, Failures: list, Batch: x.Batch, Keys: x.Keys}})
		if err != nil {
			return Pilot{}, err
		}
		return decode[Pilot](t, o), nil
	}
	misread := Failure{x.Issue, &material, x.Change, x.NextVersion}
	p, err := trial(Checks{failed, untested, passed}, misread)
	must(t, err)
	// Only the material goes back. The failed version is kept.
	next := p.Next()
	if len(next) != 1 || next[0].Redo != "material" || *next[0].About != material || next[0].Change != x.Change || next[0].Text == "" {
		t.Fatal(next)
	}
	equal(t, p.Missing, []string{"comprehension", "manipulation", "retest"})
	for issue, c := range map[string]struct {
		checks Checks
		about  *refs.Ref
		redo   string
	}{
		"manipulation": {Checks{passed, failed, passed}, &material, "material"},
		"presentation": {Checks{passed, passed, failed}, &material, "material"},
		"scale":        {Checks{passed, passed, failed}, &measure, "measure"},
		"sample":       {Checks{passed, passed, passed}, nil, "sample"},
	} {
		p, err := trial(c.checks, Failure{issue, c.about, "改", 2})
		must(t, err)
		if n := p.Next(); n[0].Redo != c.redo || n[0].Text == "" {
			t.Error(issue, n)
		}
	}
	for _, issue := range []string{"hypothesis", "core_hypothesis_failed", ""} {
		_, err = trial(Checks{failed, passed, passed}, Failure{issue, &material, "放弃假设", 2})
		refused(t, err, "hypothesis_not_tested")
	}
	_, err = trial(Checks{failed, passed, passed})
	field(t, err, "checks.comprehension")
	_, err = trial(Checks{passed, passed, passed}, misread)
	field(t, err, "checks.comprehension")
	for _, f := range []Failure{{x.Issue, &measure, "改", 2}, {x.Issue, nil, "改", 2}, {x.Issue, &material, "改", 1}, {"scale", &material, "改", 2}} {
		_, err = trial(Checks{failed, passed, passed}, f)
		field(t, err, "failures.about")
	}
}

// launched stores the sample experiment up to what each team received.
func launched(t testing.TB) (*lab, LaunchRequest, refs.Ref) {
	t.Helper()
	l, p := speed(t)
	p.Allocation = &Allocation{"team", "person", ptr(8), ptr(24), true}
	x := sample[struct {
		Assignment struct {
			Seed [2]uint64
			Unit string
		}
		Handling string
	}](t, "launch.json")
	q := LaunchRequest{Head: l.head("launch", 0), Design: l.save(p), Materials: []refs.Ref{l.refs["material"]}, Seed: x.Assignment.Seed, Unit: x.Assignment.Unit,
		Handling: x.Handling, Review: Ethics{State: "not_needed"}}
	for _, row := range lines(t, "units.csv") {
		q.Units = append(q.Units, Unit{row[0], row[1]})
	}
	o, err := l.SaveLaunch(study, me, q)
	must(t, err)
	return l, q, o.Ref
}

func TestP12_R12_11_materials_RecruitPayIndependent(t *testing.T) {
	t.Parallel()
	l, q, ref := launched(t)
	// The core draws the same groups from the seed as the sample did.
	hashes := sample[struct{ Hashes map[string]string }](t, "launch.json").Hashes
	x, err := l.LaunchPage(ref)
	must(t, err)
	equal(t, x.Launch.Hashes, hashes)
	want := expected(t).Population
	if x.NAssign != want.NAssign || x.NObserve != want.NObserve || x.Groups["fast"] != 4 || !strings.Contains(x.Notice.Text, "不会执行") {
		t.Fatal(x)
	}
	equal(t, x.Launch.Missing, []string{"design", "planned_n", "analysis"})

	// Complete the list step by step. Each part that is taken away is named.
	l.graph.models["warm"] = Model{Mediator: "warmth", Edges: []Edge{{"a", "speed", "warmth"}, {"b", "warmth", "intention"}}, Moderations: []Moderation{{"c", "urgency"}, {"d", "trust"}}}
	l.graph.models["skill"] = Model{Mediator: "ability", Edges: []Edge{{"a", "speed", "ability"}, {"b", "ability", "intention"}}}
	var d Design
	must(t, l.Read(study, func(r *Reader) (err error) { d, err = r.Design(q.Design); return err }))
	d.Path = []string{"speed", "warmth", "intention"}
	d.Factors[1].Occasion, d.Factors[1].Method = "before", "covariate"
	l.save(d.Plan)
	o, err := l.SetSample(study, me, SampleRequest{Head: l.head("design", 2), N: 24, Reason: "按预算"})
	must(t, err)
	l.refs["design"] = o.Ref
	q.Design, q.Analysis = o.Ref, ptr(l.analyse(o.Ref))
	base := 1
	list := func(change func(*LaunchRequest), missing ...string) refs.Ref {
		t.Helper()
		q := q
		q.Head = l.head("launch", base)
		change(&q)
		o, err := l.SaveLaunch(study, me, q)
		must(t, err)
		base++
		if got := decode[Launch](t, o).Missing; !slices.Equal(got, missing) {
			t.Fatal(got, missing)
		}
		return o.Ref
	}
	list(func(q *LaunchRequest) { q.Materials = nil }, "materials")
	list(func(q *LaunchRequest) { q.Units = q.Units[1:] }, "planned_n", "allocation")
	list(func(q *LaunchRequest) { q.Units = append(slices.Clone(q.Units), Unit{"T01-9", "T01"}) }, "planned_n", "allocation")
	list(func(q *LaunchRequest) {
		q.Units = slices.Clone(q.Units)
		for i := range q.Units {
			if q.Units[i].Assign == "T08" {
				q.Units[i].Assign = "T07"
			}
		}
	}, "allocation")
	list(func(q *LaunchRequest) { q.Handling = " " }, "handling")
	list(func(q *LaunchRequest) { q.Review.State = "pending" }, "review")
	list(func(q *LaunchRequest) { q.Review.State = "approved" }, "review")
	list(func(q *LaunchRequest) { q.Analysis = nil }, "analysis")
	ref = list(func(q *LaunchRequest) { q.Review = Ethics{"approved", ptr(strings.Repeat("a", 64))} })

	// A complete and approved list decides nothing.
	decided := func(ref refs.Ref) []string {
		t.Helper()
		x, err := l.LaunchPage(ref)
		must(t, err)
		out := []string{}
		for _, d := range x.Decisions {
			if d.Current {
				out = append(out, d.Kind)
			}
		}
		return out
	}
	if x, err = l.LaunchPage(ref); err != nil || !x.Complete || len(x.Decisions) > 0 {
		t.Fatal(x, err)
	}
	act := func(name string) ActionRequest {
		x := sample[struct {
			Action
			Reason string
		}](t, name+".json")
		return ActionRequest{RequestID: l.head("", 0).RequestID, Launch: ref, Action: x.Action, Reason: x.Reason}
	}
	for _, name := range []string{Recruit, Pay} {
		_, err = l.Decide(study, bot, act(name))
		is(t, err, refs.ErrIdentity)
	}
	equal(t, decided(ref), []string{})
	recruit := act(Recruit)
	_, err = l.Decide(study, me, recruit)
	must(t, err)
	equal(t, decided(ref), []string{Recruit})
	_, err = l.Decide(study, me, act(Pay))
	must(t, err)
	equal(t, decided(ref), []string{Recruit, Pay})
	for _, change := range []func(*ActionRequest){func(q *ActionRequest) { q.AmountMicros = -1 },
		func(q *ActionRequest) { q.Reason = "" }, func(q *ActionRequest) { q.Scope = "" }} {
		q := act(Pay)
		change(&q)
		_, err = l.Decide(study, me, q)
		is(t, err, refs.ErrInvalid)
	}
	other := act(Pay)
	other.Action.Action = "publish"
	_, err = l.Decide(study, me, other)
	field(t, err, "action")
	// A changed list needs new decisions.
	old := ref
	ref = list(func(q *LaunchRequest) {})
	equal(t, decided(ref), []string{})
	again := act(Recruit)
	again.Launch = old
	var stale *refs.Stale
	if _, err = l.Decide(study, me, again); !errors.As(err, &stale) {
		t.Fatal(err)
	}
	// The analysis has to belong to the design.
	q.Head, q.Design = l.head("launch", base), l.save(d.Plan)
	_, err = l.SaveLaunch(study, me, q)
	refused(t, err, "analysis_of_another_design")
	// The ratio follows the design, which lists slow before fast.
	q.Head, q.Design, q.Ratio = l.head("launch", base), l.refs["design"], []int{1, 3}
	q.Analysis = nil
	o, err = l.SaveLaunch(study, me, q)
	must(t, err)
	if x, err = l.LaunchPage(o.Ref); err != nil || x.Groups["slow"] != 2 || x.Groups["fast"] != 6 {
		t.Fatal(x.Groups, err)
	}
	for _, ratio := range [][]int{{1}, {3, -1}, {100, 1}} {
		q.Head, q.Ratio = l.head("launch", base+1), ratio
		_, err = l.SaveLaunch(study, me, q)
		is(t, err, refs.ErrInvalid)
	}
	q.Unit = "class"
	_, err = l.SaveLaunch(study, me, q)
	refused(t, err, "assigned_unit_differs")
	// The tables are bound: a changed one is noticed.
	must(t, os.WriteFile(l.Journal.Root.Name()+"/library/speed@synthetic/files/"+hashes["assignment.csv"], []byte("assign_unit,group\n"), 0600))
	_, err = l.LaunchPage(ref)
	is(t, err, refs.ErrDigest)
}

func TestP12_R12_12_Assigned(t *testing.T) {
	t.Parallel()
	l, _, launch := launched(t)
	q := ReceivedRequest{RequestID: "received", Launch: launch, ProtocolVersion: 1}
	for _, r := range lines(t, "received.csv") {
		q.Received = append(q.Received, Receipt{r[0], r[1], r[2], r[3]})
	}
	lost := []string{}
	for _, r := range lines(t, "attrition.csv") {
		q.Attrition = append(q.Attrition, Loss{r[0], r[1], r[2]})
	}
	for _, r := range lines(t, "formal.csv") {
		if r[1] == "" {
			lost = append(lost, r[0])
		}
	}
	// Every key of the assignment appears exactly once.
	for name, change := range map[string]func(*ReceivedRequest){
		"missing team": func(q *ReceivedRequest) { q.Received = q.Received[1:] },
		"extra team": func(q *ReceivedRequest) {
			q.Received = append(q.Received, Receipt{"T99", "fast", q.Received[0].At, ""})
		},
		"another team":     func(q *ReceivedRequest) { q.Received[0] = Receipt{"T99", "fast", q.Received[0].At, "delay"} },
		"team twice":       func(q *ReceivedRequest) { q.Received[1] = q.Received[0] },
		"unexplained":      func(q *ReceivedRequest) { q.Received[2].Reason = "" },
		"needless reason":  func(q *ReceivedRequest) { q.Received[0].Reason = "delay" },
		"unknown group":    func(q *ReceivedRequest) { q.Received[2].Received = "medium" },
		"no time":          func(q *ReceivedRequest) { q.Received[0].At = "noon" },
		"missing person":   func(q *ReceivedRequest) { q.Attrition = q.Attrition[1:] },
		"person twice":     func(q *ReceivedRequest) { q.Attrition[1] = q.Attrition[0] },
		"extra person":     func(q *ReceivedRequest) { q.Attrition = append(q.Attrition, Loss{"T99-1", "none", ""}) },
		"person again":     func(q *ReceivedRequest) { q.Attrition = append(q.Attrition, q.Attrition[0]) },
		"unexplained loss": func(q *ReceivedRequest) { q.Attrition[4].Reason = "" },
		"no protocol":      func(q *ReceivedRequest) { q.ProtocolVersion = 0 },
	} {
		bad := q
		bad.Received, bad.Attrition = slices.Clone(q.Received), slices.Clone(q.Attrition)
		change(&bad)
		if _, err := l.SaveReceived(study, me, bad); !errors.Is(err, refs.ErrInvalid) {
			t.Fatal(name, err)
		}
	}
	o, err := l.SaveReceived(study, me, q)
	must(t, err)
	equal(t, decode[Received](t, o).Hashes, sample[struct{ Hashes map[string]string }](t, "received.json").Hashes)
	a, err := l.Assigned(o.Ref)
	must(t, err)

	want := expected(t).Population
	claimed := []string{sample[struct {
		Exclusion string `json:"submitted_exclusion"`
	}](t, "experiment.json").Exclusion}
	p, err := a.Population(Rule{Missing: Impute, OutcomeMissing: lost, Claimed: claimed})
	must(t, err)
	deviations, ignored := []string{}, []string{}
	for _, d := range p.Deviations {
		deviations = append(deviations, d.Assign)
	}
	for _, n := range p.Ignored {
		ignored = append(ignored, n.Item)
	}
	equal(t, []any{p.ITT, p.PerProtocol, p.Complete, p.Imputed, deviations, ignored}, []any{want.ITT, want.PerProtocol, want.Complete, want.Imputed, want.Deviations, want.Ignored})
	if len(p.Lost) != 1 || p.Lost[0].Stage != "after_treatment" || p.Deviations[0].Reason != "delay" || p.Deviations[0].Assigned != "fast" {
		t.Fatal(p.Lost, p.Deviations)
	}

	reports := sample[map[string]struct {
		Population  map[string]map[string]string
		Imputations []struct {
			Observe string `json:"observe_unit"`
			Draw    json.Number
			Value   json.Number
		}
		Config *Imputation
	}](t, "submissions.json")
	columns := strings.Split("observe_unit,group,included,excluded_by,outcome_missing,imputed", ",")
	submit := func(mode string, change func(rows, draws [][]string) ([][]string, [][]string)) Submission {
		x, rows, draws := reports[mode], [][]string{}, [][]string{}
		for _, k := range slices.Sorted(maps.Keys(x.Population)) {
			row := []string{}
			for _, c := range columns {
				row = append(row, x.Population[k][c])
			}
			rows = append(rows, row)
		}
		for _, d := range x.Imputations {
			draws = append(draws, []string{d.Observe, d.Draw.String(), d.Value.String()})
		}
		if change != nil {
			rows, draws = change(rows, draws)
		}
		out := Submission{Config: x.Config}
		out.Population, err = table(strings.Join(columns, ","), rows)
		must(t, err)
		if x.Config != nil {
			out.Imputations, err = table("observe_unit,draw,value", draws)
			must(t, err)
		}
		return out
	}
	complete, err := a.Population(Rule{Missing: CompleteCase, OutcomeMissing: lost})
	must(t, err)
	must(t, complete.Check(submit(CompleteCase, nil)))
	must(t, p.Check(submit(Impute, nil)))
	differs := func(name string, p Population, s Submission, units ...string) {
		t.Helper()
		var e *NotAsAssigned
		if err := p.Check(s); !errors.As(err, &e) || !slices.Equal(e.Units, units) {
			t.Fatal(name, err)
		}
	}
	regroup := func(groups map[string]string) func(rows, draws [][]string) ([][]string, [][]string) {
		return func(rows, draws [][]string) ([][]string, [][]string) {
			for _, r := range rows {
				if g := groups[r[0][:3]]; g != "" {
					r[1] = g
				}
			}
			return rows, draws
		}
	}
	differs("grouped by what was received", complete, submit(CompleteCase, regroup(map[string]string{"T03": "slow"})), "T03-1", "T03-2", "T03-3")
	differs("two teams swapped", complete, submit(CompleteCase, regroup(map[string]string{"T03": "slow", "T07": "fast"})), "T03-1", "T03-2", "T03-3", "T07-1", "T07-2", "T07-3")
	differs("left out for not complying", complete, submit(CompleteCase, func(rows, _ [][]string) ([][]string, [][]string) {
		return slices.DeleteFunc(rows, func(r []string) bool { return r[0][:3] == "T03" }), nil
	}), "T03-1", "T03-2", "T03-3")
	differs("a person too many", complete, submit(CompleteCase, func(rows, _ [][]string) ([][]string, [][]string) {
		return append(rows, []string{"X", "fast", "1", "", "0", "0"}), nil
	}), "X")
	differs("complete cases for imputed ones", p, submit(CompleteCase, nil), "T02-2", "imputations.csv")
	differs("a draw short", p, submit(Impute, func(r, d [][]string) ([][]string, [][]string) { return r, d[1:] }), "T02-2")
	differs("a draw for somebody else", p, submit(Impute, func(r, d [][]string) ([][]string, [][]string) { return r, append(d, []string{"T01-1", "1", "7"}) }), "T01-1")
	differs("no number", p, submit(Impute, func(r, d [][]string) ([][]string, [][]string) { d[0][2] = "NaN"; return r, d }), "T02-2")

	// Rules fixed beforehand do exclude people.
	x, err := a.Population(Rule{Missing: CompleteCase, Excluded: []string{"T01-1"}, OutcomeMissing: lost})
	must(t, err)
	if x.Rows[0].Included || x.Rows[0].ExcludedBy != "rule" || slices.Contains(x.ITT, "T01-1") {
		t.Fatal(x.Rows[0])
	}
	_, err = a.Population(Rule{Missing: CompleteCase, Excluded: []string{"T03"}})
	field(t, err, "observe_unit.T03")
	s := a.AsReceived(p)
	if s.Rows[6].Observe != "T03-1" || s.Rows[6].Group != "slow" || p.Rows[6].Group != "fast" || s.Label.Text != "非随机分配" {
		t.Fatal(s.Rows[6], s.Label)
	}
}

func TestP12_R12_13_Alignment(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	b, err := os.ReadFile(examples + "alignment.json")
	must(t, err)
	var m AlignmentMap
	must(t, fs.Decode(b, &m))
	m.Explanations, m.NextTest = []string{"意愿没有变成行为", "点击另有原因"}, "同一批人先问意愿再看点击"
	o, err := l.SaveAlignment(study, me, AlignmentRequest{l.head("a", 0), m})
	must(t, err)
	want, pair := expected(t).Population, decode[AlignmentMap](t, o).Pairs()[0]
	equal(t, []any{pair.Contradiction, pair.Comparable, pair.Differences}, []any{want.Contradiction, want.Comparable, want.Differences})
	if pair.Notice == nil || pair.Notice.Text != "一项是行为，一项是意愿，不构成直接矛盾" {
		t.Fatal(pair.Notice)
	}
	if got := decode[AlignmentMap](t, o); len(got.Explanations) != 2 || got.NextTest == "" {
		t.Fatal("the open explanations", got)
	}
	// Only findings that agree on every dimension can contradict each other.
	m.Findings[1] = m.Findings[0]
	m.Findings[1].Direction = "+"
	if p := m.Pairs()[0]; !p.Contradiction || p.Notice != nil {
		t.Fatal(p)
	}
	m.Findings[1].Population = ""
	if p := m.Pairs()[0]; p.Contradiction || p.Comparable || !slices.Equal(p.Unknown, []string{"population"}) {
		t.Fatal(p)
	}
	q := ConclusionRequest{RequestID: "c", Alignment: o.Ref, Conclusion: "两种解释都保留", Reason: "测量不同"}
	_, err = l.Conclude(study, bot, q)
	is(t, err, refs.ErrIdentity)
	_, err = l.Conclude(study, me, q)
	must(t, err)
	for _, change := range []func(*Finding){func(f *Finding) { f.OutcomeKind = "attitude" }, func(f *Finding) { f.Supports = "" }, func(f *Finding) { f.Direction = "up" }} {
		bad := AlignmentMap{Findings: slices.Clone(m.Findings)}
		change(&bad.Findings[0])
		_, err = l.SaveAlignment(study, me, AlignmentRequest{l.head("", 0), bad})
		field(t, err, "findings")
	}
}

type simulated map[string]SimSummary

func (s simulated) Get(r refs.Ref) (SimSummary, error) {
	x, ok := s[r.ID]
	if !ok {
		return x, ErrNoSimulation
	}
	return x, nil
}

func (s simulated) At(_ *Reader, r refs.Ref) (SimSummary, error) { return s.Get(r) }

// Results of a simulation stand beside the design they belong to.
func TestSimulation(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	p.Allocation = &Allocation{"team", "person", nil, nil, true}
	design := l.save(p)
	x := sample[SimSummary](t, "simulation_result.json")
	x.Analysis = l.analyse(design)
	result := refs.Ref{Study: study, Kind: "simulation_result", ID: "simulation_result"}
	_, err := l.Page(design, &result)
	is(t, err, ErrNotWired)
	l.Simulated = simulated{result.ID: x}
	page, err := l.Page(design, &result)
	must(t, err)
	equal(t, page.Conditions, []Condition{{"base", "above", ""}, {"noise", "below", "已无法区分两种机制"}, {"boundary", "undecided", "未定"}})
	power, err := l.Power(design, []Assumptions{scenarios(t)["ratio"]}, &result)
	must(t, err)
	if len(power.Simulation.Scenarios) != len(x.Scenarios) || len(power.Estimates) != 1 {
		t.Fatal(power)
	}
	_, err = l.Page(l.save(p), &result)
	refused(t, err, "simulation_of_another_design")
	_, err = l.Page(design, &refs.Ref{Study: study, ID: "none"})
	is(t, err, ErrNoSimulation)
}

// Every write is made by the researcher, once, and on the latest version.
func TestWrites(t *testing.T) {
	t.Parallel()
	l, p := speed(t)
	q := DesignRequest{Head{RequestID: "same", ID: "design"}, p, l.page(p, "design").Digest}
	_, err := l.SaveDesign(study, bot, q)
	is(t, err, refs.ErrIdentity)
	one, err := l.SaveDesign(study, me, q)
	must(t, err)
	again, err := l.SaveDesign(study, me, q)
	must(t, err)
	if one.Ref != again.Ref {
		t.Fatal("a repeated request wrote twice")
	}
	q.Primary = "slow"
	_, err = l.SaveDesign(study, me, q)
	is(t, err, refs.ErrConflict)
	q.RequestID = "late"
	var stale *refs.Stale
	if _, err = l.SaveDesign(study, me, q); !errors.As(err, &stale) || stale.Latest.Ref != one.Ref {
		t.Fatal(err)
	}
	for name, write := range map[string]func() error{
		"material": func() error { _, err := l.SaveMaterial(study, bot, wording(t)); return err },
		"analysis": func() error { _, err := l.SaveAnalysis(study, bot, AnalysisRequest{Analysis: analysis(t)}); return err },
		"pilot":    func() error { _, err := l.SavePilot(study, bot, PilotRequest{}); return err },
		"domain": func() error {
			_, err := l.SaveDomain(study, bot, DomainRequest{Confirm: true, Reason: "x"})
			return err
		},
		"launch":    func() error { _, err := l.SaveLaunch(study, bot, LaunchRequest{}); return err },
		"received":  func() error { _, err := l.SaveReceived(study, bot, ReceivedRequest{}); return err },
		"alignment": func() error { _, err := l.SaveAlignment(study, bot, AlignmentRequest{}); return err },
	} {
		if err := write(); !errors.Is(err, refs.ErrIdentity) {
			t.Error(name, err)
		}
	}
	for name, change := range map[string]func(*Plan){
		"target":                 func(p *Plan) { p.Target = "" },
		"path":                   func(p *Plan) { p.Path = []string{"intention", "speed"} },
		"mechanisms":             func(p *Plan) { p.Mechanisms = nil },
		"factors.speed":          func(p *Plan) { p.Factors[0].Levels = p.Factors[0].Levels[:1] },
		"factors.levels.element": func(p *Plan) { p.Factors[0].Levels[0].Element = "urgency" },
		"groups.n":               func(p *Plan) { p.Groups.N = ptr(0) },
	} {
		_, q := speed(t)
		q.Draft, q.Mechanisms, q.Material = p.Draft, p.Mechanisms, p.Material
		change(&q)
		_, err := l.Preview(study, Head{}, q)
		field(t, err, name)
	}
}
