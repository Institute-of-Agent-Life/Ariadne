package measure

import (
	"encoding/csv"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

func (l *lab) exported(m refs.Ref) *Exported {
	l.t.Helper()
	x, err := l.Export(l.study, me, ExportRequest{l.next(), m})
	must(l.t, err)
	return x
}

func (l *lab) construct(id string) refs.Ref {
	l.t.Helper()
	o, err := l.Causal.SaveConstruct(l.study, me, causal.ConstructRequest{Head: l.head(id, 0), Meaning: causal.Meaning{Name: id, Definition: &causal.Definition{Text: id + " 的定义"}}})
	must(l.t, err)
	return o.Ref
}

// gauge is an entry of the dictionary with its values from a measurement.
func (l *lab) gauge(id string, base int, construct refs.Ref, x *Exported) refs.Ref {
	l.t.Helper()
	o, err := l.Causal.SaveMeasure(l.study, me, causal.MeasureRequest{Head: l.head(id, base), Construct: construct, Kind: "coding", Coding: &causal.Coded{Measurement: x.Measurement, ExportSHA256: x.CSVSHA256}})
	must(l.t, err)
	return o.Ref
}

func (l *lab) model(id string, cause, effect refs.Ref, measure refs.Ref) refs.Ref {
	l.t.Helper()
	first, second := 1, 2
	o, err := l.Causal.CreateModel(l.study, me, causal.ModelRequest{RequestID: l.next(), ID: id,
		Nodes: []causal.Node{{ID: "cause", Construct: cause, Time: &first}, {ID: "effect", Construct: effect, Measure: &measure, Time: &second}},
		Edges: []causal.Edge{{ID: "line", From: "cause", To: "effect", Expected: "+"}}})
	must(l.t, err)
	return o.Ref
}

func (l *lab) latest(kind, id string) (out refs.Object) {
	l.t.Helper()
	must(l.t, l.Journal.Read(l.study, []refs.Lock{refs.Library, refs.Models}, func(v *refs.View) (err error) { out, err = v.Latest(kind, id); return err }))
	return out
}

func latest[T any](l *lab, kind, id string) T {
	l.t.Helper()
	x, err := refs.Read[T](l.latest(kind, id))
	must(l.t, err)
	return x
}

// used is a measurement with five users: three models, a draft and a run. Next is
// its next version, under another version of the definition.
type used struct {
	t02
	old, next              refs.Ref
	gauge                  refs.Ref
	construct              refs.Ref
	one, two, three, draft refs.Ref
	run                    refs.Ref
	exported               *Exported
}

func (l *lab) used(t testing.TB) used {
	t.Helper()
	x := used{t02: l.eight(t)}
	x.old = l.measure("tone", 0, x.spec)
	x.exported = l.exported(x.old)
	cause := l.construct("speed")
	x.construct = l.construct("anger")
	x.gauge = l.gauge("anger", 0, x.construct, x.exported)
	x.one, x.two, x.three = l.model("one", cause, x.construct, x.gauge), l.model("two", cause, x.construct, x.gauge), l.model("three", cause, x.construct, x.gauge)
	q := causal.ExperimentRequest{Head: l.head("draft", 0), Model: x.three}
	q.Edges, q.Measures, q.Rule.Text = []string{"line"}, []refs.Ref{x.gauge}, "先查时序"
	o, err := l.Causal.SaveExperiment(study, me, q)
	must(t, err)
	x.draft = o.Ref
	x.run = l.made.uses("run-old", x.exported)
	x.next = l.measure("tone", 1, x.cell(coding.Merge, 2))
	return x
}

func (l *lab) asked(x used, consumers ...refs.Ref) UpgradeRequest {
	l.t.Helper()
	p, err := l.PreviewUpgrade(study, me, x.old, x.next, consumers)
	must(l.t, err)
	return UpgradeRequest{l.next(), x.old, x.next, consumers, p.SHA256}
}

func consumers(list []Consumer) []refs.Ref {
	out := []refs.Ref{}
	for _, c := range list {
		out = append(out, c.Ref)
	}
	return out
}

func TestP11_R08_13_Upgrade(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	uses, unread, err := l.Uses(study, x.old)
	must(t, err)
	found := map[string]Use{}
	for _, u := range uses {
		found[u.Consumer.Kind+" "+u.Consumer.ID] = u
	}
	equal(t, slices.Sorted(maps.Keys(found)), []string{"experiment draft", "measure anger", "model one", "model three", "model two", "run run-old"})
	equal(t, []any{found["model one"].Elements, found["run run-old"].Outputs, found["run run-old"].Text, unread}, []any{[]string{"effect"}, []string{"out/table.txt"}, "", []string{}})

	l.made.reads("run-alone", x.exported.CSVSHA256) // without the note it is no use
	p, err := l.PreviewUpgrade(study, me, x.old, x.next, []refs.Ref{x.one, x.two})
	must(t, err)
	equal(t, []any{p.Diff.Verdict, p.Diff.Component, consumers(p.Chosen), consumers(p.Kept), p.Runs},
		[]any{OneChanged, "definition", []refs.Ref{x.one, x.two}, []refs.Ref{x.draft, x.three}, []Stalled{{x.run, "依据旧版本测量，待重跑"}}})
	q := UpgradeRequest{l.next(), x.old, x.next, []refs.Ref{x.one, x.two}, p.SHA256}
	before := tree(t, l.dir)
	_, err = l.Upgrade(study, bot, q)
	is(t, err, refs.ErrIdentity)
	equal(t, tree(t, l.dir), before)
	unseen := q
	unseen.SHA256 = strings.Repeat("0", 64)
	var stale *UpgradeStale
	if _, err = l.Upgrade(study, me, unseen); !errors.As(err, &stale) || stale.Now.SHA256 != p.SHA256 {
		t.Fatal(err)
	}
	equal(t, tree(t, l.dir), before)

	done, err := l.Upgrade(study, me, q)
	must(t, err)
	equal(t, []any{done.Consumers, done.Kept, done.Runs, done.Files}, []any{p.Chosen, p.Kept, p.Runs, l.exported(x.next).Files}) // just what was shown
	// Both models have a next version that names the new measurement through one
	// next version of the dictionary.
	for i, id := range []string{"one", "two"} {
		equal(t, []any{done.Steps[i].State, done.Steps[i].Output}, []any{Done, l.latest("model", id).Ref})
		m := latest[causal.Model](l, "model", id)
		equal(t, []any{l.latest("model", id).Ref.Version, *m.Nodes[1].Measure}, []any{2, l.latest("measure", "anger").Ref})
	}
	gauge := latest[causal.Measure](l, "measure", "anger")
	equal(t, []any{l.latest("measure", "anger").Ref.Version, gauge.Coding}, []any{2, causal.Coded{Measurement: x.next, ExportSHA256: done.CSVSHA256}})
	b, err := l.kept(study, done.CSVSHA256)
	must(t, err)
	if !strings.Contains(string(b), "tone@2") {
		t.Fatal(string(b))
	}
	// Everything else is what it was, byte for byte.
	after := tree(t, l.dir)
	unchanged(t, before, after)
	for name := range after {
		if _, ok := before[name]; !ok && (strings.Contains(name, "three") || strings.Contains(name, "draft") || strings.Contains(name, "run-old")) {
			t.Fatal("new", name)
		}
	}
	equal(t, []refs.Ref{l.latest("model", "three").Ref, l.latest("experiment", "draft").Ref}, []refs.Ref{x.three, x.draft})
	uses, _, err = l.Uses(study, x.old)
	must(t, err)
	i := slices.IndexFunc(uses, func(u Use) bool { return u.Consumer == x.run })
	equal(t, uses[i].Text, "依据旧版本测量，待重跑")
	uses, _, err = l.Uses(study, x.next)
	must(t, err)
	equal(t, len(uses), 3) // two models and the entry of the dictionary

	// The same request does nothing twice.
	again, err := l.Upgrade(study, me, q)
	must(t, err)
	equal(t, again, done)
	equal(t, tree(t, l.dir), after)

	// The draft can follow later. It takes the entry that is there already.
	done, err = l.Upgrade(study, me, l.asked(x, x.draft))
	must(t, err)
	draft := latest[causal.Experiment](l, "experiment", "draft")
	equal(t, []any{done.Steps[0].State, draft.Measures, draft.Model, draft.Rule.Text, l.latest("measure", "anger").Ref.Version},
		[]any{Done, []refs.Ref{l.latest("measure", "anger").Ref}, x.three, "先查时序", 2})
	equal(t, l.latest("model", "three").Ref, x.three)
}

// What cannot be moved says why, and the rest goes on.
func TestUpgradeFails(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	preview := func(from, to refs.Ref, consumers ...refs.Ref) error {
		_, err := l.PreviewUpgrade(study, me, from, to, consumers)
		return err
	}
	refused(t, preview(x.old, x.next, x.one, x.run), "run_is_history")
	other := x.one
	other.ID = "nobody"
	refused(t, preview(x.old, x.next, other), "no_such_use")
	refused(t, preview(x.old, x.next, x.gauge), "no_such_use") // it goes with those who use it
	names(t, preview(x.old, x.old, x.one), "to")
	names(t, preview(x.old, l.measure("else", 0, x.spec), x.one), "to")
	_, err := l.Upgrade(study, me, l.asked(x))
	names(t, err, "consumers")

	// Somebody else has another model with it since the preview.
	q := l.asked(x, x.one)
	l.model("four", l.construct("trust"), x.construct, x.gauge)
	var stale *UpgradeStale
	if _, err = l.Upgrade(study, me, q); !errors.As(err, &stale) || len(stale.Now.Kept) != 4 {
		t.Fatal(err)
	}

	// A run that nobody can read any more could be one that has to run again.
	q = l.asked(x, x.one)
	l.made.unread = []string{"run-broken"}
	if _, err = l.Upgrade(study, me, q); !errors.As(err, &stale) {
		t.Fatal(err)
	}
	equal(t, []any{stale.Now.Unread, stale.Now.Text}, []any{l.made.unread, "有运行或升级读不出来，可能还有用途没有列出"})
	l.made.unread = nil

	// While an upgrade lay there cut short, another one changed a model and a draft
	// that are in it.
	q = l.asked(x, x.one, x.two, x.draft)
	if l.whole(q, "prepared", 2) {
		t.Fatal("not cut short")
	}
	_, err = l.Upgrade(study, me, l.asked(x, x.one, x.draft))
	must(t, err)
	one, draft := l.latest("model", "one").Ref, l.latest("experiment", "draft").Ref
	done, err := l.Upgrade(study, me, q)
	must(t, err)
	equal(t, []any{l.latest("experiment", "draft").Ref, l.latest("model", "one").Ref}, []any{draft, one})
	two := l.latest("model", "two").Ref
	equal(t, two.Version, 2)
	equal(t, done.Steps, []Step{{1, x.draft, Failed, nil, "newer_version"}, {2, x.one, Failed, nil, "newer_version"}, {3, x.two, Done, &two, ""}})
	again, err := l.Upgrade(study, me, q)
	must(t, err)
	equal(t, again, done)

	// The entry of the dictionary has the values of the second version by now, so
	// nobody can move it from the first to the third.
	later := x
	later.next = l.measure("tone", 2, x.cell(coding.Merge, 3))
	done, err = l.Upgrade(study, me, l.asked(later, x.three))
	must(t, err)
	equal(t, []any{done.Steps[0].State, done.Steps[0].Reason, l.latest("model", "three").Ref}, []any{Failed, "newer_measure", x.three})
}

// whole says whether an upgrade came to its end, or was cut short when it got to
// a point for the nth time.
func (l *lab) whole(q UpgradeRequest, point string, n int) (whole bool) {
	l.t.Helper()
	l.Journal.Fault = func(at string) {
		if at == point {
			if n--; n == 0 {
				panic(errCut)
			}
		}
	}
	defer func() {
		l.Journal.Fault = nil
		if x := recover(); x != nil && x != errCut {
			panic(x)
		}
	}()
	_, err := l.Upgrade(study, me, q)
	must(l.t, err)
	return true
}

var errCut = errors.New("cut")

// Wherever the process ends, the same request brings the upgrade to its end, and
// nothing is there twice.
func TestUpgradeCutShort(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	q := l.asked(x, x.one, x.two)
	for _, point := range []string{"prepared", "committed"} {
		for n := 1; ; n++ {
			dir := t.TempDir()
			must(t, os.CopyFS(dir, os.DirFS(l.dir)))
			c := open(t, dir)
			c.made.runs = l.made.runs
			if c.whole(q, point, n) {
				if n < 8 {
					t.Fatal("only", n-1, "writes were cut short")
				}
				break
			}
			c = open(t, dir)
			c.made.runs = l.made.runs
			done, err := c.Upgrade(study, me, q)
			must(t, err)
			for i, id := range []string{"one", "two"} {
				equal(t, []any{done.Steps[i].State, done.Steps[i].Output}, []any{Done, c.latest("model", id).Ref})
				equal(t, c.latest("model", id).Ref.Version, 2)
			}
			equal(t, []any{len(done.Steps), c.latest("measure", "anger").Ref.Version, c.latest("model", "three").Ref}, []any{2, 2, x.three})
			all, err := logged[Export](disk{c.Journal.Root, study}, "measure_export")
			must(t, err)
			equal(t, len(all), 2)
			unchanged(t, tree(t, l.dir), tree(t, dir))
		}
	}
}

func TestExport(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	one, again := x.exported, l.exported(x.old)
	equal(t, []any{again.CSVSHA256, again.NoteSHA256, again.Seq}, []any{one.CSVSHA256, one.NoteSHA256, 2})
	b, err := l.kept(study, one.CSVSHA256)
	must(t, err)
	equal(t, []string{hash(b), string(b)}, []string{one.CSVSHA256, string(one.CSV)})
	rows, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	must(t, err)
	equal(t, rows, [][]string{header, {"*", "", "2", "7", "0", l.or(x.old), "", "", "", "tone@1"}})
	if !strings.Contains(string(one.Note), x.old.SHA256) || !strings.Contains(string(one.Note), one.CSVSHA256) {
		t.Fatal(string(one.Note))
	}
	before := tree(t, l.dir)
	_, err = l.Export(study, bot, ExportRequest{l.next(), x.next})
	is(t, err, refs.ErrIdentity)
	equal(t, tree(t, l.dir), before) // not even the file is there

	// Another version with the same numbers has another file.
	same := l.exported(l.measure("tone", 2, x.spec))
	equal(t, []bool{same.CSVSHA256 == one.CSVSHA256, same.BareSHA256 == one.BareSHA256}, []bool{false, true})

	// A run that read the same numbers without the version may have them from
	// anywhere, and so may one that read the table without its note.
	doubt := l.made.reads("run-doubt", one.BareSHA256)
	l.made.reads("run-alone", one.CSVSHA256)
	l.made.reads("run-note", one.NoteSHA256)
	l.made.reads("run-other", strings.Repeat("e", 64))
	l.made.unread = []string{"run-broken"}
	uses, unread, err := l.Uses(study, x.old)
	must(t, err)
	equal(t, unread, []string{"run-broken"})
	runs := map[string]Use{}
	for _, u := range uses {
		if u.Consumer.Kind == "run" {
			runs[u.Consumer.ID] = u
		}
	}
	equal(t, []any{len(runs), runs["run-old"].Confirmed, runs["run-doubt"].Confirmed, runs["run-doubt"].Text, runs["run-alone"].Confirmed, runs["run-alone"].Text},
		[]any{3, true, false, unconfirmed, false, unconfirmed})

	// The researcher can say what a use is for, but not that there is one.
	note := func(by refs.Actor, consumer refs.Ref, purpose string) (UseRecord, error) {
		return l.Annotate(study, by, NoteRequest{l.next(), x.old, Purpose{consumer, "对数", "", purpose}})
	}
	n, err := note(me, x.run, "主回归")
	must(t, err)
	equal(t, []any{n.Seq, n.Consumer, n.By}, []any{1, x.run, me})
	_, err = note(me, doubt, "主回归")
	refused(t, err, "no_such_use")
	_, err = note(me, refs.Ref{Study: study, Kind: "model", ID: "nobody", Version: 1}, "主回归")
	refused(t, err, "no_such_use")
	_, err = note(me, refs.Ref{Study: study, Kind: "run", ID: "run-broken"}, "主回归")
	is(t, err, refs.ErrDamaged) // it could be one
	_, err = note(me, x.run, " ")
	names(t, err, "purpose")
	_, err = note(bot, x.run, "主回归")
	is(t, err, refs.ErrIdentity)
	uses, _, err = l.Uses(study, x.old)
	must(t, err)
	i := slices.IndexFunc(uses, func(u Use) bool { return u.Consumer == x.run })
	equal(t, uses[i].Notes, []UseRecord{n})
	_, _, err = l.Uses(study, refs.Ref{Study: study, Kind: "measurement", ID: "nobody", Version: 1})
	is(t, err, refs.ErrNotFound)
}

// or is the score of the only unit.
func (l *lab) or(m refs.Ref) string { return or(l.computed(m).Rows[0].Score) }

// A rule shows what was measured with its labels, whoever asks while the study is
// locked.
func TestAffected(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	yi := l.at(refs.Study{ID: "yi", Synthetic: true})
	dataset, d := l.data("id,text\na,很慢\nb,还行\n"), l.define("", 0, tone("slow"))
	set := l.approved(dataset, d, l.rule(d, ruleset.Expr{ContainsAny: []string{"慢"}}, "slow"))
	coded := l.byRule(dataset, d, l.ran(set, dataset))
	x := Spec{Dataset: dataset, Definition: d, Coding: coded, Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow")}
	m := l.measure("slowness", 0, x)
	equal(t, l.computed(m).row(t, Whole).Reasons, []string{NoLabels}) // of what no rule was about nobody knows
	csv := l.exported(m)
	anger := l.construct("anger")
	model := l.model("story", l.construct("speed"), anger, l.gauge("anger", 0, anger, csv))
	run := l.made.uses("run-a", csv)
	l.made.reads("run-b", csv.BareSHA256)
	q0 := causal.ExperimentRequest{Head: l.head("draft", 0), Model: model}
	q0.Edges, q0.Measures, q0.Rule.Text = []string{"line"}, []refs.Ref{l.latest("measure", "anger").Ref}, "先查时序"
	_, err := l.Causal.SaveExperiment(study, me, q0)
	must(t, err)

	// The other study has its own data and definition, and the rule from here.
	theirs, dy := yi.data("id,text\nd,很慢\n"), yi.define("", 0, tone("slow"))
	q := l.asks(set, theirs)
	q.Mapping = &ruleset.Mapping{From: d, To: dy, Map: renamed("slow", "slow"), Reason: "同一套说法"}
	p, err := yi.Rules.Preview(yi.study, me, q)
	must(t, err)
	_, err = yi.Rules.Approve(yi.study, me, ruleset.ApproveRequest{RequestID: yi.next(), Question: q, PreviewSHA256: p.SHA256})
	must(t, err)
	y := Spec{Dataset: theirs, Definition: dy, Coding: yi.byRule(theirs, dy, yi.ran(set, theirs)), Denominator: yi.counting(Counting{}), Policy: yi.policy(Handling{Kind: Keep}), Score: share("slow")}
	yi.measure("theirs", 0, y)

	want := func(list ...ruleset.Use) *ruleset.Affected {
		out := &ruleset.Affected{Measures: []ruleset.Use{}, Models: []ruleset.Use{}, Experiments: []ruleset.Use{}, Runs: []ruleset.Use{}, Studies: []ruleset.Use{}, Unread: []ruleset.Use{}}
		of := map[string]*[]ruleset.Use{"measure": &out.Measures, "model": &out.Models, "experiment": &out.Experiments, "run": &out.Runs, "study": &out.Studies}
		for _, u := range list {
			if u.Text != "" {
				out.Unread, out.Text = append(out.Unread, u), "有内容读不出来或无法确定，可能还有用途没有列出"
				continue
			}
			*of[u.Kind] = append(*of[u.Kind], u)
		}
		return out
	}
	// Nobody can tell whether the run with the bare numbers has them from here.
	doubt := ruleset.Use{Kind: "run", Study: study, ID: "run-b", Text: unconfirmed}
	mine := []ruleset.Use{{Kind: "measure", Study: study, ID: "slowness", Version: 1}, {Kind: "model", Study: study, ID: "story", Version: model.Version}, {Kind: "experiment", Study: study, ID: "draft", Version: 1}, {Kind: "run", Study: study, ID: run.ID}, doubt}
	all, err := l.Rules.Consequences(me, set)
	must(t, err)
	equal(t, len(all), 2)
	for _, c := range all {
		if c.Study == study {
			equal(t, c.Affected, want(append(mine, ruleset.Use{Kind: "study", Study: yi.study, ID: "yi"})...))
		} else {
			equal(t, c.Affected, want(ruleset.Use{Kind: "measure", Study: yi.study, ID: "theirs", Version: 1}, ruleset.Use{Kind: "study", Study: study, ID: study.ID}))
		}
	}
	// Another rule on the same comments touches the same numbers.
	fine := l.rule(d, ruleset.Expr{ContainsAny: []string{"还行"}}, "slow")
	o, err := l.Rules.SaveRuleset(study, me, ruleset.RulesetRequest{Head: l.head("", 0), Plan: ruleset.Plan{Definition: d, Steps: []ruleset.Step{fine}}})
	must(t, err)
	p, err = l.Rules.Preview(study, me, l.asks(o.Ref, dataset))
	must(t, err)
	equal(t, p.Affected, want(mine...))
	shown := p.SHA256
	// One on other comments touches nothing.
	p, err = l.Rules.Preview(study, me, l.asks(o.Ref, l.data("id,text\nz,还行\n")))
	must(t, err)
	equal(t, p.Affected, want())

	// Another such run counts in what is confirmed.
	l.made.reads("run-c", csv.BareSHA256)
	p, err = l.Rules.Preview(study, me, l.asks(o.Ref, dataset))
	must(t, err)
	further := doubt
	further.ID = "run-c"
	equal(t, []any{p.Affected, p.SHA256 == shown}, []any{want(append(mine, further)...), false})
	// One that used one version for sure is no doubt because of the same numbers in
	// another.
	l.made.runs = nil
	next := l.exported(l.measure("slowness", 1, x))
	equal(t, next.BareSHA256, csv.BareSHA256)
	l.made.reads("run-a", csv.CSVSHA256, csv.NoteSHA256, csv.BareSHA256)
	uses, unread, err := l.Affected(study, []refs.Ref{set})
	must(t, err)
	equal(t, []string{briefly(uses), briefly(unread)}, []string{"measure slowness 1, experiment draft 1, model story 1, run run-a 0, measure slowness 2, study yi 0", ""})
}

// Get is what an entry of the dictionary is checked against.
func TestGet(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	got, err := l.Get(x.old)
	must(t, err)
	equal(t, got.Exports, []string{x.exported.CSVSHA256})
	got, err = l.Get(x.next)
	must(t, err)
	equal(t, len(got.Exports), 0)
	wrong := x.old
	wrong.SHA256 = strings.Repeat("0", 64)
	_, err = l.Get(wrong)
	is(t, err, refs.ErrDigest)
	wrong = x.old
	wrong.Version = 9
	_, err = l.Get(wrong)
	is(t, err, refs.ErrNotFound)
	_, err = l.Get(x.coding)
	is(t, err, refs.ErrKind)
	_, err = l.Causal.SaveMeasure(study, me, causal.MeasureRequest{Head: l.head("", 0), Construct: x.construct, Kind: "coding", Coding: &causal.Coded{Measurement: x.next, ExportSHA256: x.exported.CSVSHA256}})
	names(t, err, "coding.export_sha256")
}
