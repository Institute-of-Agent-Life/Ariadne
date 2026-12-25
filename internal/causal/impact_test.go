package causal

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

func (l *lab) preview(t testing.TB, id string, base int, x Op) Preview {
	t.Helper()
	p, err := l.Preview(study, id, PreviewRequest{base, x})
	must(t, err)
	return p
}

func (l *lab) confirm(id string, p Preview, options ...string) (refs.Result, error) {
	return l.Change(study, me, id, ChangeRequest{RequestID: l.request(), BaseVersion: p.Base.Version, Op: p.Op, SHA256: p.SHA256, Rerun: options})
}

// change previews an operation and confirms it.
func (l *lab) change(t testing.TB, id string, base int, x Op) []refs.Object {
	t.Helper()
	done, err := l.confirm(id, l.preview(t, id, base, x))
	must(t, err)
	return done.Outputs
}

// full stores the graph with both moderators as the second version.
func (l *lab) full(t testing.TB) refs.Object {
	t.Helper()
	l.base(t)
	ops := []Op{}
	for _, id := range []string{"urgency", "trust"} {
		ops = append(ops, op(t, "add_moderation", object{"node": l.node(id), "edge": "speed-resp"}))
	}
	return l.change(t, "story", 1, op(t, "batch", object{"ops": ops}))[0]
}

func (l *lab) design(model refs.Ref) ExperimentRequest {
	q := ExperimentRequest{Head: l.head("draft", 0), Model: model}
	q.Edges, q.Rule.Text = []string{"speed-resp"}, "先查区分效度与时序"
	return q
}

func (l *lab) withdraw(t testing.TB) {
	t.Helper()
	_, err := l.Library.SetStatus(study, me, library.StatusRequest{RequestID: l.request(), ID: "article", Target: new(l.newest(t, "source", "article")), Status: "retracted", Reason: "撤回", Affected: library.Affected{All: true}})
	must(t, err)
}

func stale(t testing.TB, err error) Preview {
	t.Helper()
	var p *PreviewStale
	if !errors.As(err, &p) || !errors.Is(err, refs.ErrConflict) {
		t.Fatalf("got %v, want a stale preview", err)
	}
	return p.Now
}

func TestP10_R05_11_Preview(t *testing.T) {
	l := fixture(t)
	two := l.full(t)
	support := Evidence{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}
	three := l.change(t, "story", 2, op(t, "redefine", object{"element": "speed-resp", "fields": object{"evidence": []Evidence{support}}}))[0]
	if two.Ref.Version != 2 || three.Ref.Version != 3 || decode[Model](t, three).Parent.Ref != two.Ref {
		t.Fatal(three.Ref)
	}

	drop := op(t, "remove_moderation", object{"moderation": "w-trust"})
	p := l.preview(t, "story", 3, drop)
	equal(t, p.After[0].Terms, []TermChange{{"resp", []string{}, []string{"speed:trust", "trust"}}})
	if len(p.Basis) < 4 || p.SHA256 == "" {
		t.Fatalf("%+v", p.Basis)
	}

	// Each of these happens between the preview and the confirmation.
	q := l.design(three.Ref)
	draft, err := l.SaveExperiment(study, me, q)
	must(t, err)
	_, err = l.confirm("story", p)
	p = stale(t, err)
	equal(t, p.Affected.Experiments, []refs.Ref{draft.Ref})

	_, err = l.AddLink(study, me, LinkRequest{RequestID: l.request(), Model: "story", BaseVersion: 3, Kind: "run", Elements: []string{"w-trust"}, Ref: stocked.run["full"], Equation: "resp"})
	must(t, err)
	_, err = l.confirm("story", p)
	p = stale(t, err)
	equal(t, p.Affected.Runs, []refs.Ref{stocked.run["full"]})
	if len(p.Affected.Scripts) != 1 || p.Affected.Scripts[0].ID != stocked.run["full"].ID+"/estimate.py" {
		t.Fatal(p.Affected.Scripts)
	}

	l.withdraw(t)
	_, err = l.confirm("story", p)
	p = stale(t, err)
	if !slices.ContainsFunc(p.After[0].Checks, func(f Finding) bool { return f.Element == "speed-resp" && f.Code == "evidence_lost" }) {
		t.Fatalf("%+v", p.After[0].Checks)
	}
	must(t, l.read(study, func(r *reader) error {
		o, err := r.Latest("model", "story")
		if o.Ref != three.Ref {
			t.Fatal("a stale preview was written")
		}
		return err
	}))

	// What was seen last can be confirmed, once.
	c := ChangeRequest{RequestID: l.request(), BaseVersion: 3, Op: p.Op, SHA256: p.SHA256}
	first, err := l.Change(study, me, "story", c)
	must(t, err)
	again, err := l.Change(study, me, "story", c)
	must(t, err)
	equal(t, again, first)
	_, err = l.Change(study, bot, "story", c)
	is(t, err, refs.ErrIdentity)
	c.RequestID = l.request()
	_, err = l.Change(study, me, "story", c)
	if x := (*refs.Stale)(nil); !asStale(err, &x) {
		t.Fatal(err)
	}
	// The draft keeps the version that it was made for.
	links, err := l.Links(study, "story")
	must(t, err)
	if !links[0].Outdated {
		t.Fatal("the run still looks current")
	}
	d, err := l.Draft(l.newest(t, "experiment", "draft"))
	must(t, err)
	equal(t, d.Experiment.Model, three.Ref)
	// Evidence that was withdrawn cannot be used anew.
	_, err = l.Preview(study, "story", PreviewRequest{4, op(t, "redefine", object{"element": "resp-intent", "fields": object{"evidence": []Evidence{support}}})})
	var no *library.Refused
	if !errors.As(err, &no) {
		t.Fatal(err)
	}
}

func TestPinnedDefinition(t *testing.T) {
	l := fixture(t)
	old := l.construct["speed"]
	m := l.base(t)
	l.define(t, "speed", 1, Meaning{Name: "speed", Definition: &Definition{Text: "另一种定义"}})
	x, err := l.Read(study, m.Ref)
	must(t, err)
	equal(t, x.Model.node("speed").Construct, old)
	next := l.change(t, "story", 1, op(t, "redefine", object{"element": "speed", "fields": object{"construct": l.construct["speed"]}}))[0]
	n := decode[Model](t, next)
	equal(t, []any{n.node("speed").Construct, n.Contrasts}, []any{l.construct["speed"], []Contrast{{m.Ref, "redefine"}}})
}

func TestP10_R05_09_Readmit(t *testing.T) {
	l := fixture(t)
	two := l.full(t)
	resp := func(p Preview) SampleChange {
		i := slices.IndexFunc(p.After[0].Sample, func(x SampleChange) bool { return x.Outcome == "resp" })
		return p.After[0].Sample[i]
	}
	control := func(id string) Op {
		return op(t, "add_control", object{"node": l.node(id), "outcomes": []string{"resp"}, "reason": "事前特征"})
	}
	out := resp(l.preview(t, "story", two.Ref.Version, control("outside")))
	equal(t, []any{out.Before, out.After, out.Excluded}, []any{34, 34, []Exit{}})
	in := resp(l.preview(t, "story", two.Ref.Version, control("inside")))
	equal(t, []any{in.Before, in.After, in.Excluded}, []any{34, 33, []Exit{{"p04-01", []string{"inside"}}}})
	l.change(t, "story", 2, control("inside"))
	p := l.preview(t, "story", 3, op(t, "remove_control", object{"control": "ctl-inside"}))
	back := resp(p)
	equal(t, []any{back.Before, back.After, back.Readmitted}, []any{33, 34, []string{"p04-01"}})

	// Without the audited list nobody knows who could come back.
	run := *stocked.kept.open[stocked.run["full"]]
	run.rules = nil
	must(t, l.read(study, func(r *reader) error {
		b, err := r.book(p.Before.Model)
		must(t, err)
		a, err := r.book(p.After[0].Model)
		must(t, err)
		x, err := run.change(find(equations(p.Before.Model, b), "resp"), find(equations(p.After[0].Model, a), "resp"))
		must(t, err)
		if x.State != "known" || x.Readmitted != nil || x.Reason != "readmitted_unknown" {
			t.Fatalf("%+v", x)
		}
		return nil
	}))
}

func TestEstimand(t *testing.T) {
	l := fixture(t)
	l.full(t)
	check := func(base int, x Op) Estimand {
		t.Helper()
		p := l.preview(t, "story", base, x)
		return p.After[0].Estimand[0]
	}
	control := func(id, outcome string) Op {
		return op(t, "add_control", object{"node": id, "outcomes": []string{outcome}, "reason": "x"})
	}
	// The run reports the product of speed and urgency, so speed is in focus.
	add := op(t, "add_control", object{"node": l.node("inside"), "outcomes": []string{"resp"}, "reason": "x"})
	if got := check(2, add); got.State != "clear" || *got.Focal != "speed" {
		t.Fatalf("%+v", got)
	}
	// Nobody named a treatment for the last outcome.
	if got := check(2, control("urgency", "intent")); got.State != "no_focal" {
		t.Fatalf("%+v", got)
	}
	l.change(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "add_edge", object{"edge": Edge{ID: "speed-intent", From: "speed", To: "intent"}}),
		op(t, "set_focal", object{"outcome": "intent", "node": "speed"}),
		op(t, "add_node", object{"node": l.node("warmth")}),
	}}))
	got := check(3, control("resp", "intent"))
	equal(t, []any{got.State, got.Paths}, []any{"changes", [][]string{{"speed", "resp", "intent"}}})
	if got = check(3, control("warmth", "intent")); got.State != "changes" {
		t.Fatalf("measured after the treatment: %+v", got)
	}
	must(t, l.read(study, func(r *reader) error {
		all, err := r.Decisions("model", "story")
		if len(all) != 1 || all[0].Kind != "focal" {
			t.Fatalf("%+v", all)
		}
		return err
	}))
	if got = check(3, op(t, "batch", object{"ops": []Op{op(t, "set_time", object{"node": "urgency", "time": nil}), control("urgency", "intent")}})); got.State != "time_missing" {
		t.Fatalf("%+v", got)
	}
}

// forked stores the three orders of two mediators and names the fork.
func (l *lab) forked(t testing.TB, second string) Fork {
	t.Helper()
	l.base(t)
	other := l.node("ability")
	other.Measure = new(l.measure[second])
	out := l.change(t, "story", 1, op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), other}, "keep_direct": false}))
	if len(out) != 4 || out[3].Ref.Kind != "fork" {
		t.Fatal(len(out))
	}
	return decode[Fork](t, out[3])
}

func (f Fork) name() string {
	id := f.Branches[0].Model.ID
	return strings.TrimSuffix(id[strings.Index(id, "-")+1:], "-p")
}

func (l *lab) judged(t testing.TB) (string, []Judgment) {
	t.Helper()
	id := ""
	must(t, l.read(study, func(r *reader) error {
		all, err := r.IDs("fork")
		id = all[0]
		return err
	}))
	out, err := l.JudgeFork(l.newest(t, "fork", id))
	must(t, err)
	return id, out
}

func TestP10_V267_Order(t *testing.T) {
	l := fixture(t)
	f := l.forked(t, "ability")
	equal(t, []any{f.From, f.To, f.Mediators}, []any{"resp", "intent", []string{"warmth", "ability"}})
	id, all := l.judged(t)
	if len(all) != 3 || !strings.HasPrefix(id, f.name()) {
		t.Fatal(id, len(all))
	}
	order := []string{}
	for _, j := range all {
		order = append(order, j.Branch)
	}
	equal(t, order, []string{"parallel", "m1_first", "m2_first"})
	// Changing one branch leaves the others alone.
	l.change(t, f.Branches[1].Model.ID, 1, op(t, "reverse_edge", object{"edge": "warmth-ability"}))
	_, again := l.judged(t)
	equal(t, again, all)
	must(t, l.read(study, func(r *reader) error {
		ids, err := r.IDs("model")
		if len(ids) != 4 {
			t.Fatal(ids)
		}
		return err
	}))
}

func TestP10_Q992_Earlier(t *testing.T) {
	l := fixture(t)
	l.forked(t, "ability")
	id, all := l.judged(t)
	if all[1].Order != Undetermined {
		t.Fatal(all[1].Order)
	}
	version := 1
	save := func(basis, verdict string, passage *refs.Ref) error {
		_, err := l.SaveOrder(study, me, OrderRequest{Head: l.head(id, version), Branch: "m1_first", OrderBasis: basis, Passage: passage, Judgment: verdict, Reason: "读原文"})
		if err == nil {
			version++
		}
		return err
	}
	now := func() string { _, all := l.judged(t); return all[1].Order }
	if err := save("timed_measurement", Sufficient, nil); !errors.Is(err, refs.ErrInvalid) {
		t.Fatal("a verdict without its passage", err)
	}
	is(t, save("guess", "", nil), refs.ErrInvalid)
	_, err := l.SaveOrder(study, me, OrderRequest{Head: l.head(id, 1), Branch: "third", OrderBasis: Undetermined})
	is(t, err, refs.ErrInvalid)
	is(t, save("timed_measurement", "maybe", &l.passage), refs.ErrInvalid)
	for _, x := range []struct{ basis, verdict, want string }{
		{"timed_measurement", "unreviewed", Undetermined},
		{"timed_measurement", "insufficient", Undetermined},
		{"theory_only", Sufficient, Undetermined},
		{"timed_measurement", Sufficient, Supported},
	} {
		must(t, save(x.basis, x.verdict, &l.passage))
		if got := now(); got != x.want {
			t.Fatal(x, got)
		}
	}
	_, all = l.judged(t)
	if all[0].Order != Undetermined || all[2].Order != Undetermined {
		t.Fatal("the other branches were not judged")
	}
	l.withdraw(t)
	if now() != Undetermined {
		t.Fatal("the passage was withdrawn")
	}
	_, err = l.SaveOrder(study, bot, OrderRequest{Head: l.head(id, version), Branch: "m1_first", OrderBasis: Undetermined})
	is(t, err, refs.ErrIdentity)
}

// What the researcher found is taken back by another decision, which stands in
// the place of the first.
func TestOrderTakenBack(t *testing.T) {
	l := fixture(t)
	l.forked(t, "ability")
	id, _ := l.judged(t)
	version := 1
	save := func(branch, basis, verdict string, passage *refs.Ref) error {
		_, err := l.SaveOrder(study, me, OrderRequest{Head: l.head(id, version), Branch: branch, OrderBasis: basis, Passage: passage, Judgment: verdict, Predictions: []string{"x"}, Reason: "读原文"})
		if err == nil {
			version++
		}
		return err
	}
	decided := func(branch string) (standing *refs.Decided, n int) {
		must(t, l.read(study, func(r *reader) error {
			o, err := r.Latest("fork", id)
			must(t, err)
			mine := func(raw json.RawMessage) bool { return member(raw, "branch") == branch }
			all, err := r.Decisions("fork", id)
			must(t, err)
			for _, d := range all {
				if mine(d.Value) {
					n++
				}
			}
			standing, err = r.Standing("order_evidence", o.Ref, mine)
			return err
		}))
		return standing, n
	}
	// Only a passage can show an order, and a theory has to be read somewhere too.
	for _, basis := range []string{"timed_measurement", "response_time", "theory_only"} {
		var field *refs.FieldError
		if err := save("m1_first", basis, "", nil); !errors.As(err, &field) || !slices.Equal(field.Fields, []string{"passage"}) {
			t.Errorf("%s without a passage: %v", basis, err)
		}
	}
	must(t, save("m1_first", Undetermined, "", nil))
	if _, n := decided("m1_first"); n != 0 {
		t.Fatal("nothing was decided")
	}
	must(t, save("m1_first", "theory_only", "insufficient", &l.passage))
	must(t, save("m1_first", "timed_measurement", Sufficient, &l.passage))
	must(t, save("m2_first", "timed_measurement", Sufficient, &l.passage))
	first, n := decided("m1_first")
	if n != 2 || member(first.Value, "verdict") != Sufficient {
		t.Fatalf("%d %+v", n, first)
	}
	other, _ := decided("m2_first")
	must(t, save("m1_first", Undetermined, "", nil))
	last, n := decided("m1_first")
	if n != 3 || last.Supersedes == nil || *last.Supersedes != first.Ref.ID || member(last.Value, "verdict") == Sufficient || len(last.Basis) != 0 || last.Target.Version != version-1 {
		t.Fatalf("%d %+v", n, last)
	}
	if again, _ := decided("m2_first"); again.Ref != other.Ref {
		t.Fatal("another branch")
	}
	_, all := l.judged(t)
	equal(t, []string{all[0].Order, all[1].Order, all[2].Order}, []string{Undetermined, Undetermined, Supported})
	// Taking it back once is enough.
	must(t, save("m1_first", Undetermined, "", nil))
	if again, _ := decided("m1_first"); again.Ref != last.Ref {
		t.Fatal("decided again")
	}
}

// So it is with a treatment whose arrow goes.
func TestFocalTakenBack(t *testing.T) {
	l := fixture(t)
	l.full(t)
	standing := func() (d *refs.Decided) {
		at := l.stored(t, "story")
		must(t, l.read(study, func(r *reader) (err error) {
			d, err = r.Standing("focal", at, func(raw json.RawMessage) bool { return member(raw, "outcome") == "resp" })
			return err
		}))
		return d
	}
	l.change(t, "story", 2, op(t, "set_focal", object{"outcome": "resp", "node": "speed"}))
	first := standing()
	l.change(t, "story", 3, op(t, "redefine", object{"element": "resp-intent", "fields": object{"rationale": "x"}}))
	if standing().Ref != first.Ref {
		t.Fatal("the treatment is the same")
	}
	l.change(t, "story", 4, op(t, "reverse_edge", object{"edge": "speed-resp"}))
	if d := standing(); d.Supersedes == nil || *d.Supersedes != first.Ref.ID || member(d.Value, "node") != "" {
		t.Fatalf("%+v", d)
	}
}

func TestP10_Q5772_Retime(t *testing.T) {
	l := fixture(t)
	f := l.forked(t, "ability")
	equal(t, [][]string{f.Branches[0].Retime, f.Branches[1].Retime, f.Branches[2].Retime}, [][]string{{}, {"ability"}, {"warmth"}})
	x, err := l.Read(study, f.Branches[1].Model)
	must(t, err)
	if !slices.ContainsFunc(x.Checks, func(c Finding) bool { return c.Element == "warmth-ability" && c.Code == "same_time" }) {
		t.Fatalf("%+v", x.Checks)
	}
	p := l.preview(t, f.Branches[1].Model.ID, 1, op(t, "set_time", object{"node": "ability", "time": 4}))
	equal(t, p.After[0].Retime, []string{})
}

func TestP10_Q5778_Early(t *testing.T) {
	l := fixture(t)
	f := l.forked(t, "ability")
	id := f.Branches[1].Model.ID
	early := l.preview(t, id, 1, op(t, "set_time", object{"node": "ability", "time": -1}))
	e := early.After[0]
	if !slices.ContainsFunc(e.Checks, func(c Finding) bool { return c.Element == "warmth-ability" && c.Code == "hypothesis_only" }) {
		t.Fatalf("%+v", e.Checks)
	}
	if e.Reruns[0].State != NotExecutable || e.Order.Advice == "" {
		t.Fatalf("%+v", e.Reruns[0])
	}
	// It can be kept as a sketch, and nothing can be planned on it.
	done, err := l.confirm(id, early)
	must(t, err)
	_, err = l.SaveExperiment(study, me, l.design(done.Outputs[0].Ref))
	refused(t, err, NotExecutable)
	_, err = l.Match(study, done.Outputs[0].Ref, "resp", stocked.run["full"])
	refused(t, err, NotExecutable)
}

func TestP10_Q5781_Indirect(t *testing.T) {
	l := fixture(t)
	l.forked(t, "ability")
	_, all := l.judged(t)
	c := all[0].Conclusion
	if c.State != "association" || c.N != 34 || !strings.Contains(c.Text, "整体间接关联") || !strings.Contains(c.Text, "未知") {
		t.Fatalf("%+v", all[0])
	}
	for _, id := range []string{"copy", "linear", "shuffled"} {
		l := fixture(t)
		l.forked(t, id)
		_, all := l.judged(t)
		for _, j := range all {
			if j.Conclusion.State != "none" || !slices.Contains(j.Conclusion.Missing, "independent_measures") {
				t.Errorf("%s: %+v", id, j.Conclusion)
			}
		}
	}
}

func TestSharedSample(t *testing.T) {
	keys := func(of ...string) *Estimable { return &Estimable{State: Yes, Run: &refs.Ref{ID: "a"}, keys: of} }
	m := Model{Nodes: []Node{{ID: "x", Time: new(0)}, {ID: "a", Time: new(1)}, {ID: "b", Time: new(1)}}}
	f := Fork{From: "x", Mediators: []string{"a", "b"}}
	j := Judgment{Independent: Independence{State: Yes}, Equations: []Equation{{Estimable: keys("1", "2")}, {Estimable: keys("3")}}}
	must(t, conclude(f, m, book{}, nil, &j))
	equal(t, []any{j.Conclusion.State, j.Conclusion.Missing}, []any{"none", []string{"common_sample"}})
	j.Equations[1].Estimable = keys("1", "2")
	j.Equations[1].Estimable.Run = &refs.Ref{ID: "b"}
	must(t, conclude(f, m, book{}, nil, &j))
	equal(t, j.Conclusion.Missing, []string{"common_run"})
	j.Equations[1].Estimable = keys("1", "2")
	must(t, conclude(f, m, book{}, nil, &j))
	equal(t, []any{j.Conclusion.State, j.Conclusion.N}, []any{"association", 2})
	m.Nodes[1].Time = new(0)
	must(t, conclude(f, m, book{}, nil, &j))
	equal(t, j.Conclusion.Missing, []string{"source_before_mediators"})
}

func TestPathsAndCells(t *testing.T) {
	l := fixture(t)
	l.full(t)
	p := l.preview(t, "story", 2, op(t, "add_joint", object{"moderations": []string{"w-urgency", "w-trust"}}))
	after := p.After[0]
	equal(t, after.Paths, []Path{{Nodes: []string{"speed", "resp", "intent"}, Edges: []string{"speed-resp", "resp-intent"}, Conditional: true,
		Product: "(β[speed→resp] + β[speed:urgency→resp]·urgency + β[speed:trust→resp]·trust + β[speed:trust:urgency→resp]·trust·urgency) × β[resp→intent]"}})
	if len(p.Before.Cells) != 0 || len(after.Cells) != 1 || after.Cells[0].Joint != "joint" {
		t.Fatalf("%+v", after.Cells)
	}
	// Two values of speed, two of urgency and nine of trust. Some cells are empty.
	equal(t, []any{after.Cells[0].Cells, after.Cells[0].Smallest}, []any{36, 0})
}

// A declaration that does not give back the units of the run says nothing about
// who was left out.
func TestUntrustedRules(t *testing.T) {
	fixture(t)
	run, err := stocked.kept.Open(stocked.run["full"])
	must(t, err)
	again := *run
	must(t, again.readRules())
	if again.rules == nil {
		t.Fatal("the declaration gives back the sample")
	}
	again.Keys = again.Keys[1:]
	must(t, again.readRules())
	if again.rules != nil {
		t.Fatal("trusted another sample")
	}
}

// A run speaks for the treatment of the equation that it estimated, and for no
// other. A treatment that the researcher named goes with its arrow.
func TestFocal(t *testing.T) {
	l := fixture(t)
	l.full(t)
	l.change(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "add_edge", object{"edge": Edge{ID: "speed-intent", From: "speed", To: "intent"}}),
		op(t, "add_moderation", object{"node": "urgency", "edge": "speed-intent"}),
		op(t, "add_node", object{"node": l.node("warmth")}),
	}}))
	control := op(t, "add_control", object{"node": "warmth", "outcomes": []string{"intent"}, "reason": "x"})
	if got := l.preview(t, "story", 3, control).After[0].Estimand[0]; got.State != "no_focal" || got.Focal != nil {
		t.Fatalf("%+v", got)
	}
	l.change(t, "story", 3, op(t, "set_focal", object{"outcome": "intent", "node": "speed"}))
	if got := l.preview(t, "story", 4, control).After[0].Estimand[0]; got.State != "changes" {
		t.Fatalf("%+v", got)
	}
	p := l.preview(t, "story", 4, op(t, "batch", object{"ops": []Op{op(t, "remove_edge", object{"edge": "speed-intent"}), control}}))
	if !slices.Contains(p.After[0].Changes, Change{Removed, Element{"focal", "intent"}}) {
		t.Fatalf("%+v", p.After[0].Changes)
	}
	if got := p.After[0].Estimand[0]; got.State != "no_focal" {
		t.Fatalf("%+v", got)
	}
}

// A run is about the variable that it read, and not about its name.
func TestFocalOfSameName(t *testing.T) {
	l := fixture(t)
	l.full(t)
	l.gauge(t, "elsewhere", 0, MeasureRequest{Construct: l.construct["speed"], Kind: "column", Column: column("outputs/out/frame.csv", "speed")})
	control := op(t, "add_control", object{"node": l.node("inside"), "outcomes": []string{"resp"}, "reason": "x"})
	other := op(t, "redefine", object{"element": "speed", "fields": object{"measure": l.measure["elsewhere"]}})
	p := l.preview(t, "story", 2, control).After[0]
	if got := p.Estimand[0]; got.Focal == nil || *got.Focal != "speed" {
		t.Fatalf("%+v", got)
	}
	p = l.preview(t, "story", 2, op(t, "batch", object{"ops": []Op{other, control}})).After[0]
	if got := p.Estimand[0]; got.State != "no_focal" || got.Focal != nil {
		t.Fatalf("%+v", got)
	}
	// Nor does the run report a coefficient of this equation.
	if x := p.Reruns[slices.IndexFunc(p.Reruns, func(x Rerun) bool { return x.Run == stocked.run["full"] })]; x.State != TargetRemoved {
		t.Fatalf("%+v", x)
	}
	// Nobody can check what a script makes of the column.
	made := *column("data/panel.csv", "speed")
	must(t, json.Unmarshal([]byte(`{"name":"speed","rule":"center"}`), &made.Derived))
	l.gauge(t, "centred", 0, MeasureRequest{Construct: l.construct["speed"], Kind: "column", Column: &made})
	centred := op(t, "redefine", object{"element": "speed", "fields": object{"measure": l.measure["centred"]}})
	if got := l.preview(t, "story", 2, op(t, "batch", object{"ops": []Op{centred, control}})).After[0].Estimand[0]; got.State != "no_focal" {
		t.Fatalf("%+v", got)
	}
	// What the researcher named comes first.
	named := op(t, "set_focal", object{"outcome": "resp", "node": "speed"})
	p = l.preview(t, "story", 2, op(t, "batch", object{"ops": []Op{other, named, control}})).After[0]
	if got := p.Estimand[0]; got.Focal == nil || *got.Focal != "speed" {
		t.Fatalf("%+v", got)
	}
	// Where each of the two moderates the other, the product names no treatment.
	p = l.preview(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "add_edge", object{"edge": Edge{ID: "urgency-resp", From: "urgency", To: "resp"}}),
		op(t, "add_moderation", object{"node": "speed", "edge": "urgency-resp"}), control,
	}})).After[0]
	if got := p.Estimand[0]; got.State != "no_focal" {
		t.Fatalf("%+v", got)
	}
}

// article stores an article of one sentence and a passage from it.
func (l *lab) article(t testing.TB, id, quote string) refs.Ref {
	t.Helper()
	sha, err := l.Library.AddFile(study, me, []byte(quote+"\n"))
	must(t, err)
	src, err := l.Library.AddSource(study, me, library.SourceRequest{Head: l.head(id, 0), Article: library.Article{Title: id, Edition: "published", File: library.File{SHA256: sha, Kind: "text"}}})
	must(t, err)
	p, err := l.Library.AddPassage(study, me, library.PassageRequest{Head: l.head(id+"-passage", 0), Excerpt: library.Excerpt{Source: src.Ref, Loc: library.Loc{Page: 1, Paragraph: 1}, Quote: quote, Span: library.Span{0, len([]rune(quote))}}})
	must(t, err)
	return p.Ref
}

func (l *lab) retract(t testing.TB, id string) library.StatusLine {
	t.Helper()
	line, err := l.Library.SetStatus(study, me, library.StatusRequest{RequestID: l.request(), ID: id, Target: new(l.newest(t, "source", id)), Status: "retracted", Reason: "撤回", Affected: library.Affected{All: true}})
	must(t, err)
	return line
}

// A variable can mean one version of a construct while its measure was made for
// another. It rests on what both quote.
func TestBothDefinitions(t *testing.T) {
	for _, lost := range []string{"first", "second"} {
		t.Run(lost, func(t *testing.T) {
			l := fixture(t)
			l.Library.Impact = l.Store
			one, two := l.article(t, "first", "速度指回信之前的时间。"), l.article(t, "second", "速度指每天回信的次数。")
			l.define(t, "speed", 1, Meaning{Name: "speed", Definition: &Definition{Text: "时间", Passage: &one}})
			l.gauge(t, "speed", 1, MeasureRequest{Construct: l.construct["speed"], Kind: "column", Column: column("data/panel.csv", "speed")})
			l.define(t, "speed", 2, Meaning{Name: "speed", Definition: &Definition{Text: "次数", Passage: &two}})
			model := l.full(t).Ref
			if n := l.node("speed"); n.Construct.Version != 3 || n.Measure.Version != 2 {
				t.Fatalf("%+v", n)
			}
			_, err := l.SaveExperiment(study, me, l.factorial(model, 0))
			must(t, err)
			p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
			for _, x := range []refs.Ref{one, two} {
				if !slices.ContainsFunc(p.Basis, func(b Basis) bool { return b.Ref == x }) {
					t.Errorf("%s is not in the basis", x.ID)
				}
			}
			users := []string{}
			for _, u := range l.retract(t, lost).Impact.Direct {
				users = append(users, u.User.Kind+":"+u.User.ID+":"+u.Element)
			}
			for _, x := range []string{"model:story:speed", "experiment:draft:"} {
				if !slices.Contains(users, x) {
					t.Errorf("%s is not in %v", x, users)
				}
			}
			_, err = l.confirm("story", p)
			stale(t, err)
		})
	}
}

// Evidence that was fine in the preview and is withdrawn before the confirmation
// is a change like any other, and nothing is written.
func TestNewEvidenceLost(t *testing.T) {
	l := fixture(t)
	d := l.dispatch(t)
	l.full(t)
	support := []Evidence{{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}}
	p := l.preview(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "redefine", object{"element": "resp-intent", "fields": object{"evidence": support}}),
		op(t, "remove_moderation", object{"moderation": "w-trust"}),
	}}))
	option := p.After[0].Reruns[0].Options[0].ID
	split := l.preview(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "redefine", object{"element": "speed-resp", "fields": object{"evidence": support}}),
		op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": true}),
	}}))
	l.withdraw(t)
	_, err := l.confirm("story", split)
	if all := stale(t, err).Refused; len(all) == 0 || len(slices.Compact(sorted(all))) != len(all) {
		t.Fatal(all)
	}
	_, err = l.confirm("story", p, option)
	now := stale(t, err)
	if !slices.Contains(now.Refused, "passage_affected") || !slices.ContainsFunc(now.After[0].Checks, func(f Finding) bool {
		return f.Element == "resp-intent" && f.Code == "evidence_lost" && strings.Contains(f.Detail, "passage_affected")
	}) {
		t.Fatalf("%v %+v", now.Refused, now.After[0].Checks)
	}
	// Seeing it does not make it possible.
	_, err = l.confirm("story", now, option)
	refused(t, err, now.Refused...)
	must(t, l.read(study, func(r *reader) error {
		o, err := r.Latest("model", "story")
		if o.Ref.Version != 2 || len(d.made(t)) != 0 {
			t.Fatal("something was written")
		}
		return err
	}))
}

// Evidence stays with the arrow that it was put behind. Behind another one it is
// new, whatever the name.
func TestEvidenceOfAnotherArrow(t *testing.T) {
	l := fixture(t)
	d := l.dispatch(t)
	l.full(t)
	support := []Evidence{{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}}
	behind := func(element string) Op {
		return op(t, "redefine", object{"element": element, "fields": object{"evidence": support}})
	}
	many := func(ops ...Op) Op { return op(t, "batch", object{"ops": ops}) }
	draw := func(id, from, to string) Op {
		return op(t, "add_edge", object{"edge": Edge{ID: id, From: from, To: to, Evidence: support}})
	}
	cut := func(id string) Op { return op(t, "remove_edge", object{"edge": id}) }
	off := func(id string) Op { return op(t, "remove_moderation", object{"moderation": id}) }
	l.change(t, "story", 2, many(op(t, "add_joint", object{"moderations": []string{"w-urgency", "w-trust"}}), behind("speed-resp"), behind("w-trust"), behind("joint")))
	l.withdraw(t)
	base := l.stored(t, "story")
	swap := op(t, "redefine", object{"element": "speed", "fields": object{"construct": l.construct["inside"], "measure": l.measure["inside"]}})
	bad := map[string]Op{
		"other end":     many(cut("speed-resp"), draw("speed-resp", "speed", "intent")),
		"turned":        many(cut("speed-resp"), draw("speed-resp", "resp", "speed")),
		"other kind":    many(off("w-trust"), draw("w-trust", "speed", "intent")),
		"other arrow":   op(t, "retarget", object{"moderation": "w-trust", "edge": "resp-intent"}),
		"back on":       many(cut("speed-resp"), op(t, "add_edge", object{"edge": Edge{ID: "speed-resp", From: "speed", To: "resp"}}), op(t, "retarget", object{"moderation": "w-trust", "edge": "speed-resp"}), op(t, "retarget", object{"moderation": "w-trust", "edge": "resp-intent"})),
		"moved":         many(draw("new", "speed", "intent"), cut("speed-resp")),
		"other meaning": swap,
		"other joint": many(op(t, "retarget", object{"moderation": "w-trust", "edge": "resp-intent"}), op(t, "retarget", object{"moderation": "w-urgency", "edge": "resp-intent"}),
			op(t, "redefine", object{"element": "w-trust", "fields": object{"evidence": []Evidence{}}}), op(t, "add_joint", object{"moderations": []string{"w-urgency", "w-trust"}}), behind("joint-2")),
	}
	for name, x := range bad {
		p, err := l.Preview(study, "story", PreviewRequest{3, x})
		var no *library.Refused
		if !errors.As(err, &no) || !slices.Contains(no.Reasons, "passage_affected") {
			t.Errorf("%s: %v", name, err)
			continue
		}
		// Neither does the digest of today help.
		if _, err = l.confirm("story", p); !errors.As(err, &no) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := l.suggestions()
	o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model", Content: l.candidate(t, bad["other arrow"])})
	must(t, err)
	_, err = s.Preview(study, suggest.Choice{ID: o.Ref.ID, Target: &base, Selection: suggest.Selection{Ops: []int{0}}})
	if no := (*library.Refused)(nil); !errors.As(err, &no) {
		t.Errorf("a suggestion: %v", err)
	}
	if l.stored(t, "story") != base || len(d.made(t)) != 0 {
		t.Fatal("something was written")
	}

	// What stays where it was keeps its mark, and hinders nothing.
	for name, x := range map[string]Op{
		"elsewhere":  behindNothing(t),
		"same ends":  many(cut("speed-resp"), draw("renamed", "speed", "resp")),
		"let go":     cut("speed-resp"),
		"joint gone": off("w-urgency"),
		"no arrow":   op(t, "remove_node", object{"node": "speed"}),
		"later":      op(t, "set_time", object{"node": "intent", "time": 9}),
		"fork":       op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}),
	} {
		p, err := l.Preview(study, "story", PreviewRequest{3, x})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !slices.ContainsFunc(p.After[0].Checks, func(f Finding) bool { return f.Element == "w-trust" && f.Code == "evidence_lost" }) {
			t.Errorf("%s: %+v", name, p.After[0].Checks)
		}
	}
}

func behindNothing(t testing.TB) Op {
	return op(t, "redefine", object{"element": "resp-intent", "fields": object{"rationale": "x"}})
}

// A variable that means, or is measured as, something else changes the arrows
// that it is an end of, and what is on them, also where no equation shows it.
func TestAffectedThroughVariables(t *testing.T) {
	for _, element := range []string{"speed-resp", "w-trust"} {
		l := fixture(t)
		two := l.full(t).Ref
		l.define(t, "speed", 1, Meaning{Name: "speed", Definition: &Definition{Text: "另一种说法"}})
		draft := func(id string, elements ...string) {
			q := l.design(two)
			q.ID, q.Edges, q.Contrasts = id, []string{"resp-intent"}, []Planned{{ID: "c", Elements: elements, Weights: map[string]int{}}}
			_, err := l.SaveExperiment(study, me, q)
			must(t, err)
		}
		s := l.suggestions()
		for i, x := range []Op{
			op(t, "set_time", object{"node": "speed", "time": 2}),
			op(t, "redefine", object{"element": "speed", "fields": object{"construct": l.construct["speed"]}}),
		} {
			p := l.preview(t, "story", 2, x)
			o, err := s.Submit(study, bot, suggest.Submission{RequestID: l.request(), Tool: "suggest_model", Kind: "model", Content: l.candidate(t, x)})
			must(t, err)
			c := suggest.Choice{ID: o.Ref.ID, Target: &two, Selection: suggest.Selection{Ops: []int{0}}}
			shown, err := s.Preview(study, c)
			must(t, err)
			// The next arrow does not start or end there.
			draft("far-"+whole(i), "resp-intent")
			equal(t, l.preview(t, "story", 2, x).SHA256, p.SHA256)
			draft("near-"+whole(i), element)
			_, err = l.confirm("story", p)
			if now := stale(t, err); !slices.ContainsFunc(now.Affected.Experiments, func(r refs.Ref) bool { return r.ID == "near-"+whole(i) }) {
				t.Fatalf("%+v", now.Affected)
			}
			var changed *suggest.Changed
			if _, err = s.Adopt(study, me, suggest.AdoptRequest{RequestID: l.request(), Choice: c, SuggestionSHA256: o.Ref.SHA256, PreviewSHA256: shown.SHA256}); !errors.As(err, &changed) {
				t.Fatal(err)
			}
		}
	}
	// A link is out of date for the same reason.
	l := fixture(t)
	l.full(t)
	l.change(t, "story", 2, op(t, "add_control", object{"node": l.node("inside"), "outcomes": []string{"intent"}, "reason": "x"}))
	l.link(t, "story", 3, "full", "resp", "w-trust")
	l.link(t, "story", 3, "full", "resp", "resp-intent")
	l.link(t, "story", 3, "full", "resp", controlEdge("ctl-inside", "intent"))
	outdated := func() (out []bool) {
		all, err := l.Links(study, "story")
		must(t, err)
		for _, x := range all {
			out = append(out, x.Outdated)
		}
		return out
	}
	l.change(t, "story", 3, op(t, "add_node", object{"node": l.node("warmth")}))
	equal(t, outdated(), []bool{false, false, false})
	l.change(t, "story", 4, op(t, "set_time", object{"node": "inside", "time": 1}))
	equal(t, outdated(), []bool{false, false, true})
	l.change(t, "story", 5, op(t, "set_time", object{"node": "urgency", "time": 1}))
	equal(t, outdated(), []bool{true, true, true}) // the equation of all three has this variable
}

// Every kind of part changes with what it stands on, and with nothing else.
func TestAffectedParts(t *testing.T) {
	l := fixture(t)
	l.full(t)
	l.change(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "add_joint", object{"moderations": []string{"w-urgency", "w-trust"}}),
		op(t, "add_control", object{"node": l.node("inside"), "outcomes": []string{"intent"}, "reason": "x"}),
	}}))
	base := l.stored(t, "story")
	parts := []string{"speed", "resp", "intent", "speed-resp", "resp-intent", "w-trust", "w-urgency", "joint", "ctl-inside", controlEdge("ctl-inside", "intent")}
	for name, c := range map[string]struct {
		op   Op
		want []string
	}{
		"moderator": {op(t, "set_time", object{"node": "trust", "time": 1}), []string{"joint", "w-trust"}},
		"source":    {op(t, "set_time", object{"node": "speed", "time": 1}), []string{"joint", "speed", "speed-resp", "w-trust", "w-urgency"}},
		"control":   {op(t, "set_time", object{"node": "inside", "time": 1}), []string{"ctl-ctl-inside-intent", "ctl-inside"}},
		"reason":    {op(t, "redefine", object{"element": "ctl-inside", "fields": object{"reason": "y"}}), []string{"ctl-ctl-inside-intent", "ctl-inside"}},
		"arrow":     {op(t, "redefine", object{"element": "speed-resp", "fields": object{"expected": "-"}}), []string{"joint", "speed-resp", "w-trust", "w-urgency"}},
		"treatment": {op(t, "set_focal", object{"outcome": "intent", "node": "resp"}), []string{"intent"}},
	} {
		must(t, l.read(study, func(r *reader) error {
			old, err := load[Model](r, "model", base)
			must(t, err)
			out, _, err := Apply(at(old), c.op)
			must(t, err)
			hit, err := r.affected(old, out[0])
			must(t, err)
			got := slices.DeleteFunc(slices.Clone(parts), func(id string) bool { return !hit([]string{id}, "") })
			if !slices.Equal(sorted(got), c.want) {
				t.Errorf("%s: %v", name, got)
			}
			return nil
		}))
	}
}

// A branch takes the treatments of its base over, and has no decision to take
// back when one goes.
func TestForkFocal(t *testing.T) {
	l := fixture(t)
	l.base(t)
	l.change(t, "story", 1, op(t, "set_focal", object{"outcome": "intent", "node": "resp"}))
	p := l.preview(t, "story", 2, op(t, "fork_order", object{"edge": "resp-intent", "mediators": []any{l.node("warmth"), l.node("ability")}, "keep_direct": false}))
	done, err := l.confirm("story", p)
	must(t, err)
	if x := decode[Model](t, done.Outputs[0]).Focal["intent"]; x != nil || len(done.Decisions) != 0 {
		t.Fatalf("%v %+v", x, done.Decisions)
	}
}

// The second outcome of a control moves the control, however it was listed.
func TestAffectedControl(t *testing.T) {
	l := fixture(t)
	l.full(t)
	l.change(t, "story", 2, op(t, "batch", object{"ops": []Op{
		op(t, "add_node", object{"node": l.node("warmth")}),
		op(t, "add_control", object{"node": l.node("inside"), "outcomes": []string{"intent", "warmth"}, "reason": "x"}),
	}}))
	base := l.stored(t, "story")
	first, second := controlEdge("ctl-inside", "intent"), controlEdge("ctl-inside", "warmth")
	sets := map[string][]string{"first": {first, "ctl-inside"}, "last": {"ctl-inside", first}, "whole": {"ctl-inside"}, "one": {first}, "other": {second}}
	for _, elements := range sets {
		l.link(t, "story", 3, "full", "resp", elements...)
	}
	later := op(t, "set_time", object{"node": "warmth", "time": 9})
	must(t, l.read(study, func(r *reader) error {
		old, err := load[Model](r, "model", base)
		must(t, err)
		out, _, err := Apply(at(old), later)
		must(t, err)
		hit, err := r.affected(old, out[0])
		must(t, err)
		for id, elements := range sets {
			if hit(elements, "") != (id != "one") {
				t.Errorf("%s: %v", id, hit(elements, ""))
			}
		}
		return nil
	}))
	l.change(t, "story", 3, later)
	all, err := l.Links(study, "story")
	must(t, err)
	for _, x := range all {
		if one := slices.Equal(x.Elements, sets["one"]); x.Outdated == one {
			t.Errorf("%v: %v", x.Elements, x.Outdated)
		}
	}
	if len(all) != len(sets) {
		t.Fatal(len(all))
	}
}

// Evidence that lost its standing stays with the element that had it, also when
// that one is on no arrow any more. Another one that is on none does not get it.
func TestEvidenceOffItsArrow(t *testing.T) {
	support := []Evidence{{Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}}
	behind := func(element string) Op {
		return op(t, "redefine", object{"element": element, "fields": object{"evidence": support}})
	}
	many := func(ops ...Op) Op { return op(t, "batch", object{"ops": ops}) }
	cut := func(id string) Op { return op(t, "remove_edge", object{"edge": id}) }
	off := func(kind, id string) Op { return op(t, "remove_"+kind, object{kind: id}) }
	on := func(node, edge string) Op { return op(t, "add_moderation", object{"node": node, "edge": edge}) }
	joint := func(ids ...string) Op { return op(t, "add_joint", object{"moderations": ids}) }
	// Both variables moderate both arrows, together each time. Only what is on the
	// first arrow has evidence, and it does not hold any more.
	start := func(t *testing.T) *lab {
		l := fixture(t)
		support[0].Claim = l.claim
		l.full(t)
		l.change(t, "story", 2, many(on("urgency", "resp-intent"), on("trust", "resp-intent"), joint("w-urgency", "w-trust"), joint("w-urgency-2", "w-trust-2"), behind("w-urgency"), behind("joint")))
		l.withdraw(t)
		return l
	}
	again := []Op{cut("speed-resp"), op(t, "add_edge", object{"edge": Edge{ID: "speed-resp", From: "speed", To: "resp"}})}
	back := func(id string) Op { return op(t, "retarget", object{"moderation": id, "edge": "speed-resp"}) }
	l, loose := start(t), start(t)
	loose.change(t, "story", 3, many(cut("speed-resp"), cut("resp-intent")))
	swap := op(t, "redefine", object{"element": "urgency", "fields": object{"construct": l.construct["inside"], "measure": l.measure["inside"]}})
	for name, c := range map[string]struct {
		l    *lab
		ops  []Op
		kept bool
	}{
		"let go":                 {l, []Op{cut("speed-resp")}, true},
		"both let go":            {l, []Op{cut("speed-resp"), cut("resp-intent")}, true},
		"said again":             {l, []Op{cut("speed-resp"), behind("w-urgency"), behind("joint")}, true},
		"to another":             {l, []Op{cut("resp-intent"), behind("w-urgency-2")}, false},
		"to another joint":       {l, []Op{cut("resp-intent"), behind("joint-2")}, false},
		"name taken":             {l, []Op{off("moderation", "w-urgency"), off("moderation", "w-urgency-2"), on("urgency", "resp-intent"), behind("w-urgency"), cut("resp-intent")}, false},
		"name of joint":          {l, []Op{off("joint", "joint"), off("joint", "joint-2"), joint("w-urgency-2", "w-trust-2"), behind("joint"), cut("resp-intent")}, false},
		"same arrow, new":        {l, append(slices.Clone(again), on("urgency", "speed-resp"), behind("w-urgency-3"), cut("speed-resp")), false},
		"same pair, new":         {l, append(slices.Clone(again), back("w-urgency"), back("w-trust"), joint("w-urgency", "w-trust"), behind("joint-3"), cut("speed-resp")), false},
		"same pair, no evidence": {l, append(slices.Clone(again), back("w-urgency"), back("w-trust"), joint("w-urgency", "w-trust"), cut("speed-resp")), true},
		"stays off":              {loose, []Op{op(t, "set_time", object{"node": "intent", "time": 9})}, true},
		"later, to another":      {loose, []Op{behind("w-urgency-2")}, false},
		"later, its joint":       {loose, []Op{behind("joint-2")}, false},
		"another meaning":        {loose, []Op{swap}, false},
		"back on its arrow":      {loose, []Op{op(t, "add_edge", object{"edge": Edge{ID: "speed-resp", From: "speed", To: "resp"}}), op(t, "retarget", object{"moderation": "w-urgency", "edge": "speed-resp"})}, false},
	} {
		base := c.l.stored(t, "story")
		p, err := c.l.Preview(study, "story", PreviewRequest{base.Version, many(c.ops...)})
		s := c.l.suggestions()
		o, e := s.Submit(study, bot, suggest.Submission{RequestID: c.l.request(), Tool: "suggest_model", Kind: "model", Content: c.l.candidate(t, c.ops...)})
		must(t, e)
		all := suggest.Selection{}
		for i := range c.ops {
			all.Ops = append(all.Ops, i)
		}
		_, shown := s.Preview(study, suggest.Choice{ID: o.Ref.ID, Target: &base, Selection: all})
		if c.kept {
			if err != nil || shown != nil {
				t.Errorf("%s: %v %v", name, err, shown)
			}
			continue
		}
		_, sent := c.l.confirm("story", p)
		for _, err := range []error{err, shown, sent} {
			var no *library.Refused
			if !errors.As(err, &no) || !slices.Contains(no.Reasons, "passage_affected") {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	if now := decode[Model](t, l.change(t, "story", 3, cut("speed-resp"))[0]); len(now.moderation("w-urgency").Evidence) != 1 {
		t.Fatalf("%+v", now.Moderations)
	}
}
