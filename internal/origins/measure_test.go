package origins

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

// measures wires the store that makes the measurements of the lab.
func (l *lab) measures() {
	j := l.Raw.Journal
	c := &coding.Store{Journal: j, Raw: l.Raw}
	l.m = &measure.Store{Journal: j, Raw: l.Raw, Coding: c, Rules: &ruleset.Store{Journal: j, Coding: c}}
	c.Rules, l.m.Rules.Affected = l.m.Rules, l.m
	j.External = refs.Registry{"capture": l.Raw, "record": l.Raw, "deletion": l.Raw, "judgment_event": c}
	l.Measures = l.m
}

// items are the ids of a dataset, in its order, with the text of the first.
func (l *lab) items(dataset refs.Ref) (ids []string, first string) {
	l.t.Helper()
	must(l.t, l.m.Read(dataset.Study, func(r *measure.Reader) error {
		f, err := r.Frame(dataset)
		if err != nil {
			return err
		}
		ids, first = nil, f.Items[0].Text
		for _, x := range f.Items {
			ids = append(ids, x.ID)
		}
		return nil
	}))
	return ids, first
}

// exported judges the first text of a dataset, measures how many have the label and
// makes the files that a run reads.
func (l *lab) exported(dataset refs.Ref) *measure.Exported {
	l.t.Helper()
	m, study := l.m, dataset.Study
	head := func() library.Head { return library.Head{RequestID: l.id()} }
	definition, err := m.Coding.SaveDefinition(study, me, coding.DefinitionRequest{Head: head(), Meaning: coding.Meaning{Statement: "合成的说法", Labels: []coding.Label{{ID: "yes", Role: coding.Topic}}}})
	must(l.t, err)
	ids, text := l.items(dataset)
	says := coding.Labels{{Label: "yes", Count: 1, Spans: []coding.Evidence{{Span: library.Span{0, len([]rune(text))}, Quote: text}}}}
	_, err = m.Coding.Judge(study, me, coding.JudgeRequest{RequestID: l.id(), Dataset: dataset, Definition: definition.Ref,
		Actions: []coding.Action{{Type: coding.JudgedEvent, Item: ids[0], Labels: says, Reason: "合成"}}})
	must(l.t, err)
	labels, err := m.SaveCoding(study, me, measure.CodingRequest{Head: head(), Dataset: dataset, LastSeq: 1,
		Layers: []measure.LayerRequest{{Definition: definition.Ref, Sources: []measure.Source{{Kind: measure.Judged}}}}})
	must(l.t, err)
	counted, err := m.SaveDenominator(study, me, measure.DenominatorRequest{Head: head(), Counting: measure.Counting{Unit: measure.PerRecord, Per: measure.Whole}})
	must(l.t, err)
	policy, err := m.SavePolicy(study, me, measure.PolicyRequest{Head: head(), Handling: measure.Handling{Kind: measure.Without}})
	must(l.t, err)
	o, err := m.SaveMeasurement(study, me, measure.MeasurementRequest{Head: head(), Spec: measure.Spec{Dataset: dataset, Definition: definition.Ref, Coding: labels.Ref, Denominator: counted.Ref, Policy: policy.Ref,
		Score: measure.Score{Direction: "+", Weights: []measure.Weight{{Label: "yes", Weight: "1"}}, Aggregate: measure.Share, Missing: measure.Leave}}})
	must(l.t, err)
	x, err := m.Export(study, me, measure.ExportRequest{RequestID: l.id(), Measurement: o.Ref})
	must(l.t, err)
	return x
}

// checked looks for leaks in what one dataset tells about a unit, with another one to
// learn from, and gives the files before and after.
func (l *lab) checked(unit string, of, train refs.Ref) (before, after string) {
	l.t.Helper()
	ids, _ := l.items(of)
	used := []measure.Taken{{Unit: unit, Item: ids[0]}}
	q := measure.LeakRequest{RequestID: l.id()}
	q.Prediction.Dataset, q.Train = of, train
	q.Prediction.Units = []measure.Predicted{{Unit: unit, Item: ids[0]}}
	q.Target = measure.Target{Dataset: of, Field: "text", AtField: "id", Used: used}
	q.Features = []measure.Feature{{Name: "said", Dataset: of, Field: "text", Aggregate: measure.OnlyOne, Used: used}}
	o, err := l.m.CheckLeaks(of.Study, me, q)
	must(l.t, err)
	a, b, err := l.m.LeakTables(of.Study, o.Ref)
	must(l.t, err)
	if string(a) == string(b) {
		l.t.Fatal("nothing was taken out")
	}
	return string(a), string(b)
}

func (l *lab) on(files ...part) string { return l.run(append(slices.Clone(usual), files...)...) }

func (l *lab) over(batch refs.Ref) *access.Store {
	l.t.Helper()
	a := l.permits()
	_, err := a.RevokeLocked(batch.Study, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "batch", Ref: &batch}})
	must(l.t, err)
	return a
}

// bare is a table without the last column, which says of which version it is.
func bare(csv []byte) string {
	out := ""
	for line := range strings.Lines(string(csv)) {
		out += line[:strings.LastIndex(line, ",")] + "\n"
	}
	return out
}

// What the package of the measurements gave out is known by its content and followed
// back to the batches, with a note or without one and whatever the files are called.
func TestS01_R18_08_Tables(t *testing.T) {
	t.Parallel()
	l := open(t)
	may, later := l.enter(t01, "2025-05-03", mayA), l.enter(t01, "2025-06-03", "id,text\nc1,合成五\nc2,合成六\nc3,合成七\n")
	first, second := l.dataset(t01, nil, may), l.dataset(t01, nil, later)
	runs := map[string]string{} // those that must not run any more, and those that may
	add := func(what, made, other string) { runs[what], runs["of another batch: "+what] = made, other }
	x, y := l.exported(first), l.exported(second)
	each := func(what string, files func(x *measure.Exported) []part) {
		add(what, l.on(files(x)...), l.on(files(y)...))
	}
	each("with its note", func(x *measure.Exported) []part {
		return []part{{"data/t.csv", "input", string(x.CSV)}, {"data/measurement.json", "input", string(x.Note)}}
	})
	each("without a note", func(x *measure.Exported) []part { return []part{{"data/t.csv", "input", string(x.CSV)}} })
	each("with a note by another name", func(x *measure.Exported) []part {
		return []part{{"data/a.txt", "input", string(x.CSV)}, {"data/b.txt", "input", string(x.Note)}}
	})
	each("the note alone", func(x *measure.Exported) []part { return []part{{"b.txt", "support", string(x.Note)}} })
	each("without the version", func(x *measure.Exported) []part { return []part{{"t.csv", "input", bare(x.CSV)}} })
	rest := l.dataset(t01, nil, l.enter(t01, "2025-07-03", "id,text\nd1,合成八\n"))
	before, after := l.checked("u1", first, rest)
	kept, masked := l.checked("u2", second, rest)
	add("before the leaks were taken out", l.on(part{"l.csv", "input", before}), l.on(part{"l.csv", "input", kept}))
	add("after the leaks were taken out", l.on(part{"l.csv", "input", after}), l.on(part{"l.csv", "input", masked}))
	learnt, _ := l.checked("u3", second, first)
	runs["compared with it"] = l.on(part{"l.csv", "input", learnt})
	mixed := l.exported(l.dataset(t01, nil, may, later))
	runs["made from both"] = l.on(part{"t.csv", "input", string(mixed.CSV)})

	a := l.permits()
	for what, id := range runs {
		is(t, "before, "+what, a.Check(&t01, access.Derived, access.Target{Run: id}), nil)
	}
	a = l.over(may.batch)
	for what, id := range runs {
		var want error
		if !strings.HasPrefix(what, "of another batch") {
			want = access.ErrRevoked
		}
		is(t, what, a.Check(&t01, access.Derived, access.Target{Run: id}), want)
	}
}

// A table in which one character was changed is not that table any more. Like every
// file without an origin it is compared by its content only.
func TestS01_R18_08_TableChanged(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(t01, "2025-05-03", mayA)
	x := l.exported(l.dataset(t01, nil, may))
	other := strings.Replace(string(x.CSV), ",2,", ",3,", 1)
	if other == string(x.CSV) {
		t.Fatal(other)
	}
	id := l.on(part{"t.csv", "input", other})
	run := l.of(id)
	same(t, "its origin", input(run, "t.csv").Of, nil)
	same(t, "its study", run.Measured, nil)
	is(t, "a run on it", l.over(may.batch).Check(&t01, access.Derived, access.Target{Run: id}), nil)
}

// Two studies can have the same id, and a table that is the same in both. Each run goes
// by its own study, and one on a table that only the other has rests on that one.
func TestS01_R18_08_TableOfSameID(t *testing.T) {
	t.Parallel()
	l, actual := open(t), refs.Study{ID: t01.ID}
	var csv, only string
	batches := map[refs.Study]refs.Ref{}
	was := l.calls
	for _, study := range []refs.Study{t01, actual} {
		l.calls = was // so that the ids are the same, too
		x := l.enter(study, "2025-05-03", mayA)
		made := string(l.exported(l.dataset(study, nil, x)).CSV)
		if batches[study] = x.batch; study == actual && made != csv {
			t.Fatal(made, csv)
		}
		csv = made
	}
	later := june + "a3,合成三\n"
	extra := l.enter(actual, "2025-06-03", later)
	second := extra.batch
	only = string(l.exported(l.dataset(actual, nil, extra)).CSV)
	run, mixed := l.on(part{"t.csv", "input", csv}), l.on(part{"t.csv", "input", only})
	same(t, "where it is from", input(l.of(run), "t.csv").Of, append(held(t01, mayA, csv), batches[t01]))
	numbers := l.of(l.on(part{"t.csv", "input", bare([]byte(only))}))
	same(t, "numbers that only the other has", numbers.Measured, nil)
	same(t, "and where they are from", input(numbers, "t.csv").Of, nil)
	same(t, "a table that only the other has", input(l.of(mixed), "t.csv").Of, append(held(actual, later, only), second))
	is(t, "on it", l.over(second).Check(&t01, access.Derived, access.Target{Run: mixed}), access.ErrRevoked)
	l.over(batches[actual])
	is(t, "over in the other", l.permits().Check(&t01, access.Derived, access.Target{Run: run}), nil)
	is(t, "over in its own", l.over(batches[t01]).Check(&t01, access.Derived, access.Target{Run: run}), access.ErrRevoked)
}

// A run that names no study can have its tables from any. It is of no study for that, so
// the rest of it is compared with what is over in all of them.
func TestS01_R18_08_TableOfNoStudy(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(t01, "2025-05-03", mayA)
	x := l.exported(l.dataset(t01, nil, may))
	id, numbers := l.run(usual[0], part{"t.csv", "input", string(x.CSV)}), l.run(usual[0], part{"t.csv", "input", bare(x.CSV)})
	for _, id := range []string{id, numbers} {
		if run := l.of(id); len(run.Measured) > 0 || len(input(run, "t.csv").Of) != 3 {
			t.Error(run)
		}
	}
	also := l.run(usual[0], part{"t.csv", "input", string(x.CSV)}, part{"b.csv", "input", june})
	must(t, l.permits().Check(nil, access.Derived, access.Target{Run: also}))
	b := l.over(l.enter(other, "2025-06-03", june).batch)
	is(t, "another input is over in another study", b.Check(nil, access.Derived, access.Target{Run: also}), access.ErrRevoked)
	is(t, "whatever the caller says", b.Check(&t01, access.Derived, access.Target{Run: also}), access.ErrRevoked)
	must(t, b.Check(&t01, access.Derived, access.Target{Run: id}))
	a := l.over(may.batch)
	is(t, "a table", a.Check(nil, access.Derived, access.Target{Run: id}), access.ErrRevoked)
	is(t, "its numbers", a.Check(nil, access.Derived, access.Target{Run: numbers}), access.ErrRevoked)
}

// counting counts how often the records of a study are read.
type counting struct {
	Measures
	n map[refs.Study]int
}

func (c counting) Tables(study refs.Study) ([]measure.Table, error) {
	c.n[study]++
	return c.Measures.Tables(study)
}

// One question reads the records once, whatever number of inputs and of runs it is about.
func TestS01_R18_08_TablesOnce(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(t01, "2025-05-03", mayA)
	table := string(l.exported(l.dataset(t01, nil, may)).CSV)
	l.exported(l.dataset(other, nil, l.enter(other, "2025-05-03", mayA)))
	base := l.on(part{"t.csv", "input", table}, part{"u.csv", "input", "id\n"})
	next := l.on(part{"t.csv", "input", table}, part{"u.csv", "input", "id\n"}, part{"v.csv", "input", "x\n"})
	l.derive(next, derivation(l.propose(base, "one")))
	a, c := l.over(may.batch), counting{l.m, map[refs.Study]int{}}
	l.Measures = c
	is(t, "both runs", a.Check(&t01, access.Derived, access.Target{Run: next}), access.ErrRevoked)
	if len(c.n) != 2 || c.n[t01] != 1 || c.n[other] != 1 {
		t.Error(c.n)
	}
	is(t, "again", a.Check(&t01, access.Derived, access.Target{Run: next}), access.ErrRevoked)
	if c.n[t01] != 2 {
		t.Error("nobody looked again", c.n)
	}
}

// If the records of the tables cannot be read nobody knows what an input is, and the
// refusal names the line. Another study goes on.
func TestS01_R18_08_TablesUnread(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.exported(l.dataset(t01, nil, l.enter(t01, "2025-05-03", mayA)))
	l.exported(l.dataset(other, nil, l.enter(other, "2025-05-03", mayA)))
	id, a := l.on(part{"t.csv", "input", string(x.CSV)}), l.over(l.enter(t01, "2025-06-03", june).batch)
	broken := func(study refs.Study) {
		name := l.work("measure-exports/" + study.Dir() + "/exports.jsonl")
		text, err := os.ReadFile(name)
		must(t, err)
		must(t, os.WriteFile(name, []byte(strings.Replace(string(text), `"seq":1`, `"seq":7`, 1)), 0600))
	}
	broken(other)
	is(t, "of another study", a.Check(&t01, access.Derived, access.Target{Run: id}), nil)
	broken(t01)
	err := a.Check(&t01, access.Derived, access.Target{Run: id})
	is(t, "of its own", err, access.ErrUnknown)
	var at *measure.Unread
	if !errors.As(err, &at) || at.Study != t01 || at.Line != 1 {
		t.Error(err)
	}
}

// A note can only speak for a table that its measurement gave out. Otherwise any file
// would count as one of another batch.
func TestS01_R18_08_NoteOfAnotherTable(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(t01, "2025-05-03", mayA)
	x := l.exported(l.dataset(t01, nil, l.enter(t01, "2025-06-03", june)))
	note := func(table string) part {
		return part{"data/measurement.json", "input", beside(x.Measurement, table)}
	}
	a := l.over(may.batch)
	must(t, a.Check(&t01, access.Derived, access.Target{Run: l.on(note(string(x.CSV)), part{"t.csv", "input", string(x.CSV)})}))
	id := l.on(note(mayA), part{"in.csv", "input", mayA})
	is(t, "a use", a.Check(&t01, access.Derived, access.Target{Run: id}), access.ErrUnknown)
	_, err := l.Run(id)
	if is(t, "the run", err, refs.ErrDamaged); err == nil || !strings.Contains(err.Error(), "data/measurement.json") {
		t.Error(err)
	}
	for name, text := range map[string]string{"the note itself": string(x.Note), "the numbers alone": bare(x.CSV)} {
		id = l.on(note(text))
		is(t, name, a.Check(&t01, access.Derived, access.Target{Run: id}), access.ErrUnknown)
		_, err = l.Run(id)
		is(t, name, err, refs.ErrDamaged)
	}
	sound := l.on(note(string(x.CSV)))
	must(t, os.WriteFile(l.work("measure-exports/"+t01.Dir()+"/exports.jsonl"), []byte("{}\n"), 0600))
	if _, err = l.Run(sound); err == nil || !strings.Contains(err.Error(), "data/measurement.json") {
		t.Error("nobody knows what it gave out:", err)
	}
}

// The records of another study can be damaged. That stops whatever they still name, and
// says where, but nothing else.
func TestS01_R18_08_TablesUnreadElsewhere(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(other, "2025-05-03", mayA)
	set := l.dataset(other, nil, may)
	x, y := l.exported(set), l.exported(l.dataset(other, nil, l.enter(other, "2025-06-03", june)))
	before, _ := l.checked("u1", set, l.dataset(other, nil, l.enter(other, "2025-07-03", "id,text\nd1,合成八\n")))
	first, last := l.on(part{"t.csv", "input", string(x.CSV)}), l.on(part{"data/t.csv", "input", string(y.CSV)})
	numbers, leaks, rest := l.on(part{"t.csv", "input", bare(y.CSV)}), l.on(part{"l.csv", "input", before}), l.on(part{"t.csv", "input", "id\nx\n"})
	a := l.over(may.batch)
	ask := func(id string) error { return a.Check(&t01, access.Derived, access.Target{Run: id}) }
	is(t, "sound, the first", ask(first), access.ErrRevoked)
	is(t, "sound, the last", ask(last), nil)
	is(t, "sound, the leaks", ask(leaks), access.ErrRevoked)

	exports, listed := l.work("measure-exports/"+other.Dir()+"/exports.jsonl"), l.work("measure-logs/"+other.Dir()+"/measures.jsonl")
	text, err := os.ReadFile(exports)
	must(t, err)
	must(t, os.WriteFile(exports, text[:len(text)-1], 0600))
	err = ask(last)
	is(t, "the end of its line is lost", err, access.ErrUnknown)
	_, err = l.Run(last)
	var at *measure.Unread
	if !errors.As(err, &at) || at.Study != other || at.Line != 2 || !strings.Contains(err.Error(), "data/t.csv") {
		t.Error(err)
	}
	is(t, "the line before it, which nothing proves any more", ask(first), access.ErrUnknown)
	is(t, "a check, which stands by itself", ask(leaks), access.ErrRevoked)
	is(t, "the same numbers", ask(numbers), nil)
	is(t, "what is not named there", ask(rest), nil)
	is(t, "one to start", a.CheckRun(&t01, access.Derived, start(l.on(part{"data/t.csv", "input", string(y.CSV)}), l)), access.ErrUnknown)
	must(t, os.WriteFile(exports, []byte(strings.Replace(string(text), `"rows":`, `"rows":1`, 1)), 0600))
	for _, id := range []string{first, last} {
		is(t, "another number in a line", ask(id), access.ErrUnknown)
		is(t, "another number in a line, to start", a.CheckRun(&t01, access.Derived, start(id, l)), access.ErrUnknown)
	}
	is(t, "the numbers of a line", ask(numbers), nil)
	must(t, os.WriteFile(exports, []byte(strings.Replace(string(text), `"bare_sha256":`, `"bare_sha256": `, -1)), 0600))
	is(t, "the numbers after a space", ask(numbers), nil)
	must(t, os.WriteFile(exports, text, 0600))
	must(t, os.WriteFile(listed, nil, 0600))
	is(t, "a check that is not listed any more", ask(leaks), access.ErrUnknown)
	is(t, "what is not named there", ask(rest), nil)
}

// Two checks can give the same file from different batches. Of one that is damaged nobody
// knows what else the file rests on, whatever the other one says.
func TestS01_R18_08_TwoChecksOfOneFile(t *testing.T) {
	t.Parallel()
	l := open(t)
	set := l.dataset(other, nil, l.enter(other, "2025-05-03", mayA))
	train := l.enter(other, "2025-07-03", "id,text\nd1,合成八\n")
	one, _ := l.checked("u1", set, l.dataset(other, nil, l.enter(other, "2025-06-03", june)))
	dir := l.work("leakchecks/" + other.Dir())
	had, err := os.ReadDir(dir)
	must(t, err)
	two, _ := l.checked("u1", set, l.dataset(other, nil, train))
	now, err := os.ReadDir(dir)
	must(t, err)
	if one != two || len(had) != 1 || len(now) != 2 {
		t.Fatal(one, two, had, now)
	}
	apart, _ := l.checked("u2", set, set)
	id, sound := l.on(part{"data/l.csv", "input", one}), l.on(part{"l.csv", "input", apart})
	a := l.over(train.batch)
	is(t, "both can be read", a.Check(&t01, access.Derived, access.Target{Run: id}), access.ErrRevoked)
	second := now[slices.IndexFunc(now, func(e os.DirEntry) bool { return e.Name() != had[0].Name() })].Name()
	text, err := os.ReadFile(dir + "/" + second)
	must(t, err)
	must(t, os.WriteFile(dir+"/"+second, append(text, ' '), 0600))
	for when, err := range map[string]error{"archived": a.Check(&t01, access.Derived, access.Target{Run: id}), "to start": a.CheckRun(&t01, access.Derived, start(id, l))} {
		is(t, when, err, access.ErrUnknown)
	}
	_, archived := l.Run(id)
	_, next := l.Trace(start(id, l))
	for when, err := range map[string]error{"archived": archived, "to start": next} {
		var at *measure.Unread
		if !errors.As(err, &at) || at.Study != other || !strings.Contains(at.What, strings.TrimSuffix(second, ".json")) || !strings.Contains(err.Error(), "data/l.csv") {
			t.Error(when, err)
		}
	}
	is(t, "another check of that study", a.Check(&t01, access.Derived, access.Target{Run: sound}), nil)
}

// What is left of the records of a study still counts if all the others are lost.
func TestS01_R18_08_OnlyExportsLeft(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.exported(l.dataset(other, nil, l.enter(other, "2025-05-03", mayA)))
	id, a := l.on(part{"t.csv", "input", string(x.CSV)}), l.over(l.enter(t01, "2025-06-03", june).batch)
	must(t, a.Check(&t01, access.Derived, access.Target{Run: id}))
	for _, dir := range []string{"measures", "measure-logs", "measure-log-ends"} {
		must(t, os.RemoveAll(l.work(dir)))
	}
	is(t, "archived", a.Check(&t01, access.Derived, access.Target{Run: id}), access.ErrUnknown)
	is(t, "to start", a.CheckRun(&t01, access.Derived, start(id, l)), access.ErrUnknown)
}

// A run that says nothing of its study is of that of its base, also over several steps.
// Then the numbers of another study say nothing, and neither does its damage.
func TestS01_R18_08_TableOfABase(t *testing.T) {
	t.Parallel()
	l, actual := open(t), refs.Study{ID: t01.ID}
	l.exported(l.dataset(t01, nil, l.enter(t01, "2025-05-03", mayA)))
	extra := l.enter(actual, "2025-06-03", june+"a3,合成三\n")
	x := l.exported(l.dataset(actual, nil, extra))
	child := func(base, text string) string {
		id := l.run(usual[0], part{"t.csv", "input", text})
		l.derive(id, &baseline.Derivation{Proposal: "p1", BaseRun: base, BaseRunSHA256: l.sealed(base)})
		return id
	}
	base := l.on()
	numbers := child(base, bare(x.CSV))
	next, whole := child(numbers, bare(x.CSV)), child(numbers, string(x.CSV))
	alone := child(l.run(usual[0]), bare(x.CSV))
	a := l.over(extra.batch)
	agree := func(what, id string, want error) {
		t.Helper()
		is(t, what+", archived", a.Check(&t01, access.Derived, access.Target{Run: id}), want)
		is(t, what+", to start", a.CheckRun(&t01, access.Derived, start(id, l)), want)
	}
	agree("the same numbers", numbers, nil)
	agree("a step further", next, nil)
	agree("a table that only the other has", whole, access.ErrRevoked)
	agree("no base says it", alone, access.ErrRevoked)
	name := l.work("measure-exports/" + actual.Dir() + "/exports.jsonl")
	text, err := os.ReadFile(name)
	must(t, err)
	must(t, os.WriteFile(name, text[:len(text)-1], 0600))
	agree("the other is damaged", next, nil)
	agree("and names the table", whole, access.ErrUnknown)
	must(t, os.WriteFile(name, text, 0600))
	circle := start(next, l)
	circle.ID = numbers
	is(t, "a circle", a.CheckRun(&t01, access.Derived, circle), access.ErrUnknown)
	l.Erased = func(run string) (access.Finding, error) { // only there nothing pins the base
		next := map[string]string{"r1": "r2", "r2": "r1"}[run]
		return access.Finding{State: access.Gap, Erasure: &access.Erasure{Made: access.Run{ID: run, Base: next}}}, nil
	}
	_, err = l.Trace(access.Run{ID: "next", Base: "r1", Inputs: circle.Inputs})
	is(t, "a circle of erased runs", err, refs.ErrDamaged)
}

// What a run was compared with does not say which study it is of, whatever it is called.
func TestS01_R18_08_NoteToCompare(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.exported(l.dataset(t01, nil, l.enter(t01, "2025-05-03", mayA)))
	gone := l.enter(other, "2025-06-03", june)
	a := l.permits()
	for name, text := range map[string]string{"a note": string(x.Note), "no note": "合成的旧结果\n"} {
		l.old = part{path: "measurement.json", text: text}
		with, without := l.run(usual[0], part{"b.csv", "input", june}), l.run(usual[0], part{"c.csv", "input", "id\n"})
		if run := start(with, l); !slices.ContainsFunc(run.Inputs, func(in access.Input) bool { return in.Path == "evidence/reference/measurement.json" }) {
			t.Fatal(run.Inputs)
		}
		line, err := a.RevokeLocked(other, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "batch", Ref: &gone.batch}})
		must(t, err)
		for id, want := range map[string]error{with: access.ErrRevoked, without: nil} {
			is(t, name+", archived", a.Check(nil, access.Derived, access.Target{Run: id}), want)
			is(t, name+", to start", a.CheckRun(nil, access.Derived, start(id, l)), want)
		}
		_, err = a.RestoreLocked(other, me, access.RestoreRequest{RequestID: l.id(), Settles: line.Seq})
		must(t, err)
	}
}

// Where no record names a study, a table of one can also be a source of another.
func TestS01_R18_08_TableAsSource(t *testing.T) {
	t.Parallel()
	l := open(t)
	x := l.exported(l.dataset(t01, nil, l.enter(t01, "2025-05-03", mayA)))
	source := l.source(other, "s1", 0, string(x.CSV))
	id, known := l.run(usual[0], part{"t.csv", "input", string(x.CSV)}), l.on(part{"t.csv", "input", string(x.CSV)})
	a := l.permits()
	_, err := a.RevokeLocked(other, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "source", Ref: &source}})
	must(t, err)
	for _, study := range []*refs.Study{nil, &t01} {
		is(t, "archived", a.Check(study, access.Derived, access.Target{Run: id}), access.ErrRevoked)
		is(t, "to start", a.CheckRun(study, access.Derived, start(id, l)), access.ErrRevoked)
	}
	is(t, "one of a study", a.Check(&t01, access.Derived, access.Target{Run: known}), nil)
}

// start is an archived run as it was before: nobody has said where its files are from.
func start(id string, l *lab) access.Run {
	l.t.Helper()
	x, r, err := l.archived(id)
	must(l.t, err)
	defer r.Close()
	if x.Study, err = declared(r); err != nil {
		l.t.Fatal(err)
	}
	if d := r.Record.Derivation; d != nil {
		x.Base = d.BaseRun
	}
	x.ID, x.SHA256, x.Outputs = "next", "", nil
	return x
}

// The answer is the same before a run is archived and after, for the tables of its own
// study and of another one, whether the batch was withdrawn or the table itself.
func TestS01_R18_08_BeforeAndAfter(t *testing.T) {
	t.Parallel()
	type asked struct {
		what, id string
		study    *refs.Study
		text     string // of the file from the other package
		batch    error  // the answer once its batch is over
		file     error  // and once only the file is
	}
	l, no := open(t), access.ErrRevoked
	a := l.permits()
	for _, from := range []refs.Study{t01, other} {
		text := "id,text\na1," + from.ID + "一\na2," + from.ID + "二\n"
		may := l.enter(from, "2025-05-03", text)
		set := l.dataset(from, nil, may)
		x := l.exported(set)
		before, after := l.checked("u1", set, l.dataset(from, nil, l.enter(from, "2025-07-03", "id,text\nd1,合成八\n")))
		list := []asked{}
		for name, f := range map[string]part{
			"table":            {"t.csv", "input", string(x.CSV)},
			"note":             {"measurement.json", "input", string(x.Note)},
			"note by any name": {"n.txt", "input", string(x.Note)},
			"numbers":          {"t.csv", "input", bare(x.CSV)},
			"before":           {"l.csv", "input", before},
			"after":            {"l.csv", "input", after},
			"original":         {"o.csv", "input", text},
		} {
			q := asked{what: from.ID + ", " + name, id: l.on(f), study: &t01, text: f.text, batch: no, file: no}
			if from == other && (name == "numbers" || name == "original") { // they are known by content only
				q.batch, q.file = nil, nil
			}
			if from == other && name == "note" {
				q.batch, q.file = access.ErrStudy, access.ErrStudy
			}
			list = append(list, q, asked{q.what + ", of no study", l.run(usual[0], f), nil, f.text, no, no})
		}
		agree := func(when string, q asked, want error) {
			t.Helper()
			is(t, q.what+", archived, "+when, a.Check(q.study, access.Derived, access.Target{Run: q.id}), want)
			is(t, q.what+", to start, "+when, a.CheckRun(q.study, access.Derived, start(q.id, l)), want)
		}
		during := func(of access.Subject, fn func()) {
			line, err := a.RevokeLocked(from, me, access.RevokeRequest{RequestID: l.id(), Subject: of})
			must(t, err)
			fn()
			_, err = a.RestoreLocked(from, me, access.RestoreRequest{RequestID: l.id(), Settles: line.Seq})
			must(t, err)
		}
		during(access.Subject{Kind: "batch", Ref: &may.batch}, func() {
			for _, q := range list {
				agree("its batch is over", q, q.batch)
			}
		})
		for _, q := range list {
			during(access.Subject{Kind: "file", SHA256: sum(q.text)}, func() { agree("the file is over", q, q.file) })
			if q.file != access.ErrStudy {
				agree("it was given back", q, nil)
			}
		}
	}
}

// A note that was changed cannot be read before the run is archived, so nobody knows what
// it is of unless the caller says so.
func TestS01_R18_08_NoteToStart(t *testing.T) {
	t.Parallel()
	l := open(t)
	may := l.enter(t01, "2025-05-03", mayA)
	x := l.exported(l.dataset(t01, nil, may))
	next := access.Run{ID: "next", Study: &t01, Inputs: []access.Input{{Path: "data/Measurement.json", SHA256: sum(" " + string(x.Note))}}}
	_, err := l.Trace(next)
	if is(t, "changed", err, refs.ErrDamaged); err == nil || !strings.Contains(err.Error(), "data/Measurement.json") {
		t.Error(err)
	}
	next.Inputs[0].Of = []refs.Ref{may.batch}
	name := l.work("measure-exports/" + t01.Dir() + "/exports.jsonl")
	text, err := os.ReadFile(name)
	must(t, err)
	lost := access.Run{ID: "next", Inputs: []access.Input{{Path: "data/Measurement.json", SHA256: sum(string(x.Note))}}}
	for _, left := range [][]byte{bytes.TrimSuffix(text, []byte("}\n")), append(append([]byte("[]\n"), text...), "[]\n"...)} {
		must(t, os.WriteFile(name, left, 0600))
		_, err = l.Trace(lost)
		var at *measure.Unread
		if is(t, "in a damaged line", err, refs.ErrDamaged); !errors.As(err, &at) || at.Study != t01 || at.Line != bytes.Count(left[:bytes.Index(left, []byte(lost.Inputs[0].SHA256))], []byte("\n"))+1 || !strings.Contains(err.Error(), "data/Measurement.json") {
			t.Error(err)
		}
	}
	must(t, os.WriteFile(name, text, 0600))
	got, err := l.Trace(next)
	must(t, err)
	same(t, "what the caller says", got.Inputs[0].Of, []refs.Ref{may.batch})
	next.Inputs[0] = access.Input{Path: "data/Measurement.json", SHA256: sum(string(x.Note))}
	got, err = l.Trace(next)
	must(t, err)
	same(t, "as it was given out", got.Inputs[0].Of, append(held(t01, mayA, string(x.Note)), may.batch))
	same(t, "and its study", got.Measured, []refs.Study{t01})
	l.Measures = nil
	_, err = l.Trace(next)
	is(t, "nobody can tell", err, refs.ErrKind)
	next.Inputs[0].Script = true
	_, err = l.Trace(next)
	must(t, err)
}
