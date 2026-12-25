package measure

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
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
	equal(t, []any{p.Diff.Verdict, p.Diff.Component, consumers(p.consumers()), consumers(p.Kept), p.Runs},
		[]any{OneChanged, "definition", []refs.Ref{x.one, x.two}, []refs.Ref{x.draft, x.three}, []Stalled{{x.run, "依据旧版本测量，升级后将会待重跑"}}})
	// It shows what the change does to each, down to the version that comes in the place
	// of the old one, although that is not there yet.
	for i, id := range []string{"one", "two"} {
		c := p.Chosen[i]
		if c.Draft != nil || c.Model == nil || c.Model.SHA256 != c.SHA256 || c.Model.Base != c.Ref || c.Ref.ID != id {
			t.Fatal(text(t, c))
		}
		equal(t, []any{c.Reason, c.Swaps[0].Element, c.Swaps[0].Measure, c.Swaps[0].Next.Version}, []any{"", "effect", x.gauge, 2})
	}
	equal(t, l.latest("measure", "anger").Ref, x.gauge)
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
	equal(t, []any{done.Consumers, done.Kept, done.Runs, done.Files}, []any{p.consumers(), p.Kept, []Stalled{{x.run, "依据旧版本测量，待重跑"}}, l.exported(x.next).Files}) // just what was shown
	// Both models have a next version that names the new measurement through one
	// next version of the dictionary.
	for i, id := range []string{"one", "two"} {
		equal(t, []any{done.Steps[i].State, done.Steps[i].Output}, []any{Done, l.latest("model", id).Ref})
		m := latest[causal.Model](l, "model", id)
		equal(t, []any{l.latest("model", id).Ref.Version, *m.Nodes[1].Measure}, []any{2, l.latest("measure", "anger").Ref})
	}
	equal(t, l.latest("measure", "anger").Ref, *p.Chosen[0].Swaps[0].Next)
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
	p, err = l.PreviewUpgrade(study, me, x.old, x.next, []refs.Ref{x.draft})
	must(t, err)
	if d := p.Chosen[0].Draft; p.Chosen[0].Model != nil || d == nil || !d.Rewritten || len(d.Lapsed) != 0 || d.Experiment.Measures[0] != l.latest("measure", "anger").Ref {
		t.Fatal(text(t, p.Chosen))
	}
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
	equal(t, []any{stale.Now.Unread, stale.Now.Text}, []any{l.made.unread, "有运行、升级或模型读不出来，可能还有用途没有列出"})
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
	equal(t, done.Steps, []Step{{1, x.one, Failed, nil, "newer_version"}, {2, x.two, Done, &two, ""}, {3, x.draft, Failed, nil, "newer_version"}})
	equal(t, done.Runs, []Stalled{{x.run, "依据旧版本测量，待重跑"}}) // one step is enough
	again, err := l.Upgrade(study, me, q)
	must(t, err)
	equal(t, again, done)

	// The entry of the dictionary has the values of the second version by now, so
	// nobody can move it from the first to the third.
	later := x
	later.next = l.measure("tone", 2, x.cell(coding.Merge, 3))
	p, err := l.PreviewUpgrade(study, me, later.old, later.next, []refs.Ref{x.three})
	must(t, err)
	equal(t, []any{p.Chosen[0].Reason, p.Chosen[0].Swaps[0].Next, p.Chosen[0].Model}, []any{"newer_measure", nil, nil})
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

// cut stores an upgrade, and stops when it is about to write for the nth time.
func (l *lab) cut(q UpgradeRequest, n int) (id string) {
	l.t.Helper()
	if l.whole(q, "prepared", n) {
		l.t.Fatal("not cut short")
	}
	l.read(func(r *Reader) error {
		all, err := readLines[Listed](r, "measure_log", refs.Sole)
		for _, x := range all {
			if x.Ref.Kind == "upgrade" {
				id = x.Ref.ID
			}
		}
		return err
	})
	return id
}

// linked lets a hypothesis refer to a model.
func (l *lab) linked(model refs.Ref) {
	l.t.Helper()
	_, err := l.Journal.Write(refs.Request{Study: study, ID: l.next(), Op: "link", By: me, Locks: []refs.Lock{refs.Library, refs.Models}}, func(tx *refs.Tx) error {
		_, err := tx.Append("link", model.ID, func(seq int) any {
			h := refs.Ref{Study: study, Kind: "hypothesis", ID: "h", Version: 1, SHA256: strings.Repeat("a", 64)}
			return causal.Link{Seq: seq, Kind: "hypothesis", Model: model, Elements: []string{"effect"}, Ref: h, By: me, At: tx.At()}
		})
		return err
	})
	must(l.t, err)
}

// Between the preview and the change something else came to refer to a model. The change
// now does more than anybody has confirmed, so that one waits and the others go on.
func TestUpgradeAgain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	q := l.asked(x, x.one, x.two)
	l.linked(x.one)
	var stale *UpgradeStale
	if _, err := l.Upgrade(study, me, q); !errors.As(err, &stale) || stale.Now.Chosen[0].Model.Links != 1 {
		t.Fatal(err)
	}

	q = l.asked(x, x.one, x.two)
	l.cut(q, 3)
	l.linked(x.one)
	done, err := l.Upgrade(study, me, q)
	must(t, err)
	two := l.latest("model", "two").Ref
	equal(t, done.Steps, []Step{{1, x.one, Failed, nil, "需重新确认"}, {2, x.two, Done, &two, ""}})
	equal(t, []any{l.latest("model", "one").Ref, two.Version}, []any{x.one, 2})
	// Whoever has seen it can confirm it.
	done, err = l.Upgrade(study, me, l.asked(x, x.one))
	must(t, err)
	equal(t, []any{done.Steps[0].State, *done.Steps[0].Output, l.latest("measure", "anger").Ref.Version}, []any{Done, l.latest("model", "one").Ref, 2})
}

// A consumer that stays where it is leaves the dictionary where it is, and the runs are
// not out of date for that.
func TestUpgradeOfNone(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	// waits is an upgrade of which nothing is done.
	waits := func(l *lab, id string, c refs.Ref) {
		t.Helper()
		now, err := l.ReadUpgrade(study, l.latest("upgrade", id).Ref)
		must(t, err)
		equal(t, []any{now.Steps, now.Runs}, []any{[]Step{{Consumer: c, State: Pending}}, []Stalled{{x.run, "依据旧版本测量，升级后将会待重跑"}}})
	}
	stays := func(l *lab, done *Progress, err error, reason string) {
		t.Helper()
		must(t, err)
		equal(t, []any{done.Steps[0].State, done.Steps[0].Output, done.Steps[0].Reason, l.latest("measure", "anger").Ref.Version}, []any{Failed, nil, reason, 1})
		uses, _, err := l.Uses(study, x.old)
		must(t, err)
		equal(t, uses[slices.IndexFunc(uses, func(u Use) bool { return u.Consumer == x.run })].Text, "")
		equal(t, done.Runs, []Stalled{{x.run, "依据旧版本测量，升级后将会待重跑"}})
	}
	q := l.asked(x, x.one)
	c := l.copied(t)
	c.cut(q, 2)
	op, err := json.Marshal(map[string]any{"kind": "redefine", "element": "line", "fields": map[string]any{"expected": "-"}})
	must(t, err)
	p, err := c.Causal.Preview(study, "one", causal.PreviewRequest{BaseVersion: 1, Op: op})
	must(t, err)
	_, err = c.Causal.Change(study, me, "one", causal.ChangeRequest{RequestID: c.next(), BaseVersion: 1, Op: op, SHA256: p.SHA256, Reason: "改符号"})
	must(t, err)
	done, err := c.Upgrade(study, me, q)
	stays(c, done, err, "newer_version")
	c = l.copied(t)
	c.cut(q, 2)
	c.linked(x.one)
	done, err = c.Upgrade(study, me, q)
	stays(c, done, err, "需重新确认")

	// The ids of what an upgrade asks for follow from its own. One that was used for
	// something else, or brought nothing, is no answer.
	seen, err := l.PreviewUpgrade(study, me, x.old, x.next, []refs.Ref{x.one})
	must(t, err)
	change := func(l *lab, id string) (string, any) {
		op, err := seen.Chosen[0].op()
		must(t, err)
		return "change", struct {
			Model string `json:"model"`
			causal.ChangeRequest
		}{"one", causal.ChangeRequest{RequestID: id, BaseVersion: 1, Op: op, SHA256: seen.Chosen[0].SHA256, Reason: "测量升级到 tone@2"}}
	}
	entry := func(l *lab, id string) (string, any) {
		m, err := l.recoded(x.gauge, causal.Coded{Measurement: x.next, ExportSHA256: seen.CSVSHA256})
		must(t, err)
		m.RequestID = id
		return "measure", m
	}
	other := func(*lab, string) (string, any) { return "construct", "something else" }
	for name, c := range map[string]struct {
		parts []string
		ask   func(*lab, string) (string, any)
	}{
		"another change":  {[]string{"move", "model", "one"}, other},
		"no new model":    {[]string{"move", "model", "one"}, change},
		"another measure": {[]string{"measure", "anger"}, other},
		"no new measure":  {[]string{"measure", "anger"}, entry},
	} {
		t.Run(name, func(t *testing.T) {
			l := l.copied(t)
			id := "upgrade-" + fs.Digest(append([]string{l.cut(q, 2)}, c.parts...))[:40]
			op, body := c.ask(l, id)
			_, err := l.Journal.Write(refs.Request{Study: study, ID: id, Op: op, Body: body, By: me, Locks: []refs.Lock{refs.Library, refs.Models}, Empty: true}, func(*refs.Tx) error { return nil })
			must(t, err)
			done, err := l.Upgrade(study, me, q)
			stays(l, done, err, "request_conflict")
		})
	}

	// The consumer was changed and the step was not written yet. If its request brought
	// nothing, or the new version is lost by now or that of the entry that it names, the
	// step is not done, and it says so.
	for _, moved := range []struct {
		of     refs.Ref
		folder string
	}{{x.one, "models/" + study.Dir() + "/one/"}, {x.draft, "experiments/" + study.Dir() + "/draft/"}} {
		q, entry := l.asked(x, moved.of), "dictionary/"+study.Dir()+"/measures/anger/"
		lost := func(folder string) func(*lab, string) {
			return func(l *lab, _ string) { must(t, os.Remove(filepath.Join(l.dir, folder+"v2.json"))) }
		}
		damaged := func(folder string) func(*lab, string) {
			return func(l *lab, _ string) { l.damage(folder+"v2.json", func(string) string { return "{" }) }
		}
		for name, lose := range map[string]func(l *lab, id string){
			"no step": func(l *lab, id string) {
				ref := l.latest(moved.of.Kind, moved.of.ID).Ref
				q := refs.Request{Study: study, ID: "upgrade-" + fs.Digest([]string{id, "step", ref.Kind, ref.ID})[:40], Op: "upgrade_step", By: me, Locks: locks, Empty: true}
				q.Body = Step{Consumer: moved.of, State: Done, Output: &ref}
				_, err := l.Journal.Write(q, func(*refs.Tx) error { return nil })
				must(t, err)
			},
			"no new version":    lost(moved.folder),
			"a damaged version": damaged(moved.folder),
			"no new entry":      lost(entry),
			"a damaged entry":   damaged(entry),
		} {
			t.Run(moved.of.Kind+" "+name, func(t *testing.T) {
				l := l.copied(t)
				id := l.cut(q, 5)
				equal(t, []int{l.latest(moved.of.Kind, moved.of.ID).Ref.Version, l.latest("measure", "anger").Ref.Version}, []int{2, 2})
				waits(l, id, moved.of)
				lose(l, id)
				for range 2 {
					done, err := l.Upgrade(study, me, q)
					if is(t, err, refs.ErrDamaged); done != nil {
						t.Fatal(text(t, done))
					}
					waits(l, id, moved.of)
				}
			})
		}
	}
	c = l.copied(t)
	id := c.cut(q, 5)
	waits(c, id, x.one)
	done, err = c.Upgrade(study, me, q)
	must(t, err)
	equal(t, []any{done.Steps[0].State, done.Runs}, []any{Done, []Stalled{{x.run, "依据旧版本测量，待重跑"}}})

	// The next version of the entry is there, but it is not the one that was confirmed.
	c = l.copied(t)
	c.cut(q, 3)
	minutes := "分"
	_, err = c.Causal.SaveMeasure(study, me, causal.MeasureRequest{Head: c.head("anger", 1), Construct: x.construct, Kind: "coding", Unit: &minutes, Coding: &causal.Coded{Measurement: x.next, ExportSHA256: c.latestExport().CSVSHA256}})
	must(t, err)
	done, err = c.Upgrade(study, me, q)
	must(t, err)
	equal(t, []any{done.Steps[0].State, done.Steps[0].Reason, c.latest("model", "one").Ref}, []any{Failed, "newer_measure", x.one})
}

func (l *lab) latestExport() Export {
	l.t.Helper()
	all, err := logged[Export](disk{l.Journal.Root, study}, "measure_export")
	must(l.t, err)
	return all[len(all)-1]
}

// One model that nobody can read hides none of the others.
func TestDamagedModel(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	listed := func(l *lab) (found, unread []string) {
		uses, unread, err := l.Uses(study, x.old)
		must(t, err)
		for _, u := range uses {
			found = append(found, u.Consumer.Kind+" "+u.Consumer.ID)
		}
		slices.Sort(found)
		return found, unread
	}
	broken := func(l *lab) (out []string) {
		_, unread, err := l.Affected(study, []refs.Ref{x.dataset, x.definitions[0]})
		must(t, err)
		for _, u := range unread {
			out = append(out, u.Kind+" "+u.ID+" "+u.Text)
		}
		return out
	}
	whole := []string{"experiment draft", "measure anger", "model one", "model three", "model two", "run run-old"}
	models, runs := "study "+study.ID+" 有模型、字典或草稿读不出来", "study "+study.ID+" 运行读不出来"
	for name, lose := range map[string]func(file string) error{
		"unreadable": func(file string) error { return os.WriteFile(file, []byte("{"), 0600) },
		"empty":      func(file string) error { return os.WriteFile(file, []byte("{}"), 0600) },
		"gone":       os.Remove, // and its folder is left
	} {
		for _, id := range []string{"one", "two", "three"} { // whichever comes first
			t.Run(id+" "+name, func(t *testing.T) {
				c := l.copied(t)
				must(t, lose(filepath.Join(c.dir, "models", study.Dir(), id, "v1.json")))
				found, unread := listed(c)
				rest := slices.DeleteFunc(slices.Clone(whole), func(x string) bool { return x == "model "+id })
				equal(t, []any{found, unread, broken(c)}, []any{rest, []string{"models"}, []string{models}})
				p, err := c.PreviewUpgrade(study, me, x.old, x.next, nil)
				must(t, err)
				equal(t, []any{p.Unread, p.Text, len(p.Kept), len(p.Runs)}, []any{unread, usesUnread, 3, 1})
			})
		}
	}
	// That nobody can tell which runs there are is another thing.
	t.Run("runs", func(t *testing.T) {
		c := l.copied(t)
		c.made.lost = errors.New("no archive")
		found, unread := listed(c)
		equal(t, []any{found, unread, broken(c)}, []any{whole[:5], []string{"runs"}, []string{runs}})
		c.damage("models/"+study.Dir()+"/two/v1.json", func(string) string { return "{" })
		found, unread = listed(c)
		equal(t, []any{found, unread, broken(c)}, []any{whole[:4], []string{"models", "runs"}, []string{models, runs}})
		c.made.lost = nil
		equal(t, broken(c), []string{models})
	})

	l.damage("models/"+study.Dir()+"/two/v1.json", func(string) string { return "{" })
	_, unread := listed(l)
	p, err := l.PreviewUpgrade(study, me, x.old, x.next, nil)
	must(t, err)
	equal(t, []any{p.Unread, p.Text, len(p.Kept)}, []any{unread, usesUnread, 3})
	_, err = l.Annotate(study, me, NoteRequest{l.next(), x.old, Purpose{x.two, "", "", "主回归"}})
	is(t, err, refs.ErrDamaged) // it could be one
	// An empty list alone would say that there is no use.
	l.made.runs = nil
	l.damage("dictionary/"+study.Dir()+"/measures/anger/v1.json", func(string) string { return "{" })
	uses, _, err := l.Uses(study, x.old)
	if is(t, err, refs.ErrDamaged); len(uses) > 0 {
		t.Fatal(uses)
	}
}

// A run of which something is lost, down to the last file, is one that nobody can check.
// It is never one that was not there.
func TestArchiveLosses(t *testing.T) {
	t.Parallel()
	runs := t.TempDir()
	said, exit, err := baseline.Run(examples+"before/manifest.json", runs)
	if err != nil || exit != 0 {
		t.Fatal(exit, err)
	}
	id := strings.Fields(said)[1]
	list := func(dir string) ([]Run, []string) {
		all, unread, err := Archive{refs.Archive{Runs: dir, Trust: func(refs.Study, string, string) error { return nil }}}.List(study)
		must(t, err)
		return all, unread
	}
	all, unread := list(runs)
	equal(t, []any{len(all), all[0].Ref.ID, slices.Collect(maps.Keys(all[0].Inputs)), unread}, []any{1, id, []string{"features.csv"}, []string{}}) // a script is no data
	files := []string{""}
	must(t, filepath.WalkDir(filepath.Join(runs, id), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, err := filepath.Rel(filepath.Join(runs, id), p)
			must(t, err)
			files = append(files, rel)
		}
		return err
	}))
	if len(files) < 6 {
		t.Fatal(files)
	}
	for _, file := range files {
		dir := t.TempDir()
		must(t, os.CopyFS(dir, os.DirFS(runs)))
		must(t, os.RemoveAll(filepath.Join(dir, id, file)))
		if all, unread = list(dir); len(all) > 0 || !slices.Equal(unread, []string{id}) {
			t.Errorf("without %q: %v %v", file, len(all), unread)
		}
	}
	dir := t.TempDir()
	must(t, os.CopyFS(dir, os.DirFS(runs)))
	must(t, os.Remove(filepath.Join(dir, "RECEIPTS.jsonl")))
	if all, unread = list(dir); len(all) > 0 || !slices.Equal(unread, []string{id}) {
		t.Fatal("without the register", len(all), unread)
	}
	// What is in no register either, nobody can know. That is a limit.
	must(t, os.RemoveAll(filepath.Join(dir, id)))
	all, unread = list(dir)
	equal(t, []int{len(all), len(unread)}, []int{0, 0})
}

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
