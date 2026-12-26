package measure

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
)

func lastLine(s string) string {
	return s[:strings.LastIndex(strings.TrimSuffix(s, "\n"), "\n")+1]
}

// newest is the last version among the files of an object.
func (l *lab) newest(dir string) string {
	l.t.Helper()
	for n := 1; ; n++ {
		if _, err := os.Stat(filepath.Join(l.dir, dir, fmt.Sprintf("v%d.json", n+1))); err != nil {
			return fmt.Sprintf("%s/v%d.json", dir, n)
		}
	}
}

// What is lost has to show. A measurement, a use or an upgrade that is gone must not
// look like one that never was, nor may an earlier version take its place.
func TestLosses(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	_, err := l.Annotate(study, me, NoteRequest{l.next(), x.old, Purpose{x.run, "", "", "主回归"}})
	must(t, err)
	q := l.asked(x, x.one, x.two)
	done, err := l.Upgrade(study, me, q)
	must(t, err)
	leak, found := l.leaks(l.predicted(t))
	again := ExportRequest{"again", x.old}
	kept, err := l.Export(study, me, again)
	must(t, err)
	layer := latest[Coding](l, "coding", x.coding.ID).Layers[0]
	in := study.Dir() + "/"

	compute := func(m refs.Ref) func(*lab) error {
		return func(l *lab) error { _, err := l.Compute(study, me, m); return err }
	}
	save := func(id string, base int) func(*lab) error {
		return func(l *lab) error {
			_, err := l.SaveMeasurement(study, me, MeasurementRequest{l.head(id, base), x.spec})
			return err
		}
	}
	freeze := func(l *lab) error {
		_, err := l.SaveCoding(study, me, CodingRequest{Head: l.head(x.coding.ID, 1), Dataset: x.dataset, LastSeq: l.last(x.dataset), Layers: []LayerRequest{{Definition: x.definitions[0], Sources: judged}}})
		return err
	}
	get := func(m refs.Ref) func(*lab) error { return func(l *lab) error { _, err := l.Get(m); return err } }
	uses := func(l *lab) error { _, _, err := l.Uses(study, x.old); return err }
	export := func(l *lab) error { _, err := l.Export(study, me, ExportRequest{l.next(), x.next}); return err }
	replay := func(l *lab) error {
		x, err := l.Export(study, me, again)
		if err != nil && x != nil {
			t.Error("one of two files is given")
		}
		return err
	}
	note := func(l *lab) error {
		_, err := l.Annotate(study, me, NoteRequest{l.next(), x.old, Purpose{x.run, "", "", "另一次"}})
		return err
	}
	read := func(l *lab) error { _, err := l.ReadUpgrade(study, done.Ref); return err }
	resume := func(l *lab) error { _, err := l.ResumeUpgrade(study, me, done.Ref); return err }
	repeat := func(l *lab) error { _, err := l.Upgrade(study, me, q); return err }
	tables := func(l *lab) error {
		before, after, err := l.LeakTables(study, leak)
		if err != nil && (before != nil || after != nil) {
			t.Error("one of two tables is given")
		}
		return err
	}
	other := l.made.reads("run-other", strings.Repeat("e", 64))
	compare := func(l *lab) error { _, err := l.CompareLeaks(study, leak, x.run, other); return err }

	type checks []func(*lab) error
	for _, c := range []struct {
		file string
		gone checks // that must say so
		fine checks // that go on
	}{
		{"measures/" + in + "tone/v2.json", checks{compute(x.next), save("tone", 1), save("tone", 2), get(x.next)}, checks{compute(x.old), save("else", 0), get(x.old), uses}},
		{"codings/" + in + x.coding.ID + "/v1.json", checks{compute(x.old), freeze}, checks{get(x.old), uses, replay}},
		{"denominators/" + in + x.spec.Denominator.ID + "/v1.json", checks{compute(x.old)}, checks{uses, replay}},
		{"undetermined-policies/" + in + x.spec.Policy.ID + "/v1.json", checks{compute(x.old)}, checks{uses, replay}},
		{"datasets/" + in + x.dataset.ID + ".json", checks{compute(x.old)}, checks{get(x.old), uses, replay}},
		{"coding/" + in + "definitions/" + x.spec.Definition.ID + "/v1.json", checks{compute(x.old)}, checks{get(x.old), uses, replay}},
		{"library/" + in + "measures/" + layer.LabelsSHA256, checks{compute(x.old)}, checks{uses, replay}},
		{"library/" + in + "measures/" + kept.CSVSHA256, checks{replay}, checks{compute(x.old), uses}},
		{"library/" + in + "measures/" + kept.NoteSHA256, checks{replay}, checks{compute(x.old), uses}},
		{"measure-logs/" + in + "measures.jsonl", checks{save("else", 0), uses}, checks{compute(x.old), replay, get(x.old)}},
		{l.newest("measure-log-ends/" + in + "measure_log"), checks{save("else", 0), uses}, checks{compute(x.old), replay, get(x.old)}},
		{"measure-exports/" + in + "exports.jsonl", checks{export, uses, note, get(x.old)}, checks{compute(x.old), save("else", 0)}},
		{l.newest("measure-log-ends/" + in + "measure_export"), checks{export, uses, note, get(x.old)}, checks{compute(x.old), save("else", 0)}},
		{"uses/" + in + "uses.jsonl", checks{uses, note}, checks{compute(x.old), export}},
		{l.newest("measure-log-ends/" + in + "measure_use"), checks{uses, note}, checks{compute(x.old), export}},
		{"upgrades/" + in + "requests/" + done.Ref.ID + ".json", checks{read, resume, repeat}, checks{compute(x.old), uses}},
		{"upgrades/" + in + "steps/" + done.Ref.ID + "/steps.jsonl", checks{read, resume, repeat}, checks{compute(x.old), uses}},
		{l.newest("measure-log-ends/" + in + done.Ref.ID), checks{read, resume, repeat}, checks{compute(x.old), uses}},
		{"leakchecks/" + in + leak.ID + ".json", checks{tables, compare}, checks{compute(x.old), uses}},
		{"library/" + in + "measures/" + found.AfterSHA256, checks{tables}, checks{compute(x.old), uses}},
	} {
		for _, f := range slices.Concat(c.gone, c.fine) {
			if err := f(l.copied(t)); errors.Is(err, refs.ErrDamaged) || errors.Is(err, refs.ErrNotFound) {
				t.Fatal(c.file, "before anything is lost", err)
			}
		}
		ways := map[string]func(*lab){
			"the file":       func(l *lab) { must(t, os.Remove(filepath.Join(l.dir, c.file))) },
			"its folder":     func(l *lab) { must(t, os.RemoveAll(filepath.Dir(filepath.Join(l.dir, c.file)))) },
			"what is in it":  func(l *lab) { l.damage(c.file, func(string) string { return "" }) },
			"half of a line": func(l *lab) { l.damage(c.file, func(s string) string { return s[:len(s)-9] }) },
		}
		if strings.HasSuffix(c.file, ".jsonl") {
			ways["the last line"] = func(l *lab) { l.damage(c.file, lastLine) }
			ways["the first line"] = func(l *lab) { l.damage(c.file, func(s string) string { return s[strings.Index(s, "\n")+1:] }) }
		}
		for way, lose := range ways {
			t.Run(c.file[:strings.Index(c.file, "/")]+" "+way, func(t *testing.T) {
				for i, f := range c.gone {
					l := l.copied(t)
					lose(l)
					if err := f(l); !errors.Is(err, refs.ErrDamaged) && !errors.Is(err, refs.ErrDigest) {
						t.Errorf("check %d: %v", i, err)
					}
				}
				if way == "its folder" {
					return // others lay there too
				}
				l := l.copied(t)
				lose(l)
				for i, f := range c.fine {
					if err := f(l); err != nil {
						t.Errorf("check %d stopped as well: %v", i, err)
					}
				}
			})
		}
	}

	// Whatever has nothing of itself left says so to whoever knows its name.
	for _, top := range []string{"measures", "codings", "measure-logs", "measure-log-ends", "measure-exports", "uses", "upgrades"} {
		c := l.copied(t)
		must(t, os.RemoveAll(filepath.Join(c.dir, top)))
		if err := errors.Join(uses(c), read(c), compute(x.next)(c)); !errors.Is(err, refs.ErrDamaged) {
			t.Error(top, err)
		}
	}
	// Nor can a version be made as if the last had never been, if the list has lost its
	// line and the end that would tell.
	for name, lose := range map[string]func(*lab){
		"the last line": func(l *lab) {
			l.damage("measure-logs/"+in+"measures.jsonl", lastLine)
			must(t, os.Remove(filepath.Join(l.dir, l.newest("measure-log-ends/"+in+"measure_log"))))
		},
		"all": func(l *lab) {
			must(t, os.RemoveAll(filepath.Join(l.dir, "measure-logs")))
			must(t, os.RemoveAll(filepath.Join(l.dir, "measure-log-ends", in, "measure_log")))
		},
	} {
		c := l.copied(t)
		c.measure("tone", 2, x.spec)
		lose(c)
		if err := save("tone", 3)(c); !errors.Is(err, refs.ErrDamaged) {
			t.Error("with the end,", name, err)
		}
	}
	// An upgrade that cannot be read is named beside the uses.
	c := l.copied(t)
	must(t, os.Remove(filepath.Join(c.dir, "upgrades", in, "requests", done.Ref.ID+".json")))
	_, unread, err := c.Uses(study, x.old)
	must(t, err)
	equal(t, unread, []string{done.Ref.ID})
}

// What is there under a digest is not written again, so nothing new may name it before
// it is read.
func TestDamagedFiles(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	q := l.predicted(t)
	_, found := l.leaks(q)
	layer := latest[Coding](l, "coding", x.coding.ID).Layers[0]
	freeze := func(id string, base int, definition refs.Ref) func(*lab) (any, error) {
		return func(l *lab) (any, error) {
			o, err := l.SaveCoding(study, me, CodingRequest{Head: l.head(id, base), Dataset: x.dataset, LastSeq: l.last(x.dataset), Layers: []LayerRequest{{Definition: definition, Sources: judged}}})
			return o.Content, err
		}
	}
	export := func(l *lab) (any, error) { return nothing(l.Export(study, me, ExportRequest{l.next(), x.old})) }
	for name, c := range map[string]struct {
		sha string
		ask func(*lab) (any, error)
	}{
		"the same labels":      {layer.LabelsSHA256, freeze("", 0, x.definitions[0])},
		"labels that are kept": {layer.LabelsSHA256, freeze(x.coding.ID, 1, x.definitions[1])},
		"a table":              {x.exported.CSVSHA256, export},
		"its note":             {x.exported.NoteSHA256, export},
		"a table with leaks": {found.BeforeSHA256, func(l *lab) (any, error) {
			q.RequestID = l.next()
			o, err := l.CheckLeaks(study, me, q)
			return o.Content, err
		}},
		"a table without a leak": {found.AfterSHA256, func(l *lab) (any, error) {
			q.RequestID = l.next()
			o, err := l.CheckLeaks(study, me, q)
			return o.Content, err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			l := l.copied(t)
			_, err := c.ask(l)
			must(t, err)
			l.damage("library/"+study.Dir()+"/measures/"+c.sha, func(s string) string { return s[:len(s)-9] })
			before := tree(t, l.dir)
			got, err := c.ask(l)
			if is(t, err, refs.ErrDamaged); len(text(t, got)) > len("null") {
				t.Fatal("given", text(t, got))
			}
			equal(t, tree(t, l.dir), before)
			l.computed(x.next)
		})
	}
}

// A line that is well written and says nothing is damage too, even if the end of its
// log fits.
func TestEmptyLines(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	_, err := l.Annotate(study, me, NoteRequest{l.next(), x.old, Purpose{x.run, "", "", "主回归"}})
	must(t, err)
	done, err := l.Upgrade(study, me, l.asked(x, x.one))
	must(t, err)
	uses := func(l *lab) error { _, _, err := l.Uses(study, x.old); return err }
	for kind, c := range map[string]struct {
		file, end string
		read      func(*lab) error
	}{
		"list":    {"measure-logs/%s/measures.jsonl", "measure_log", uses},
		"exports": {"measure-exports/%s/exports.jsonl", "measure_export", uses},
		"get":     {"measure-exports/%s/exports.jsonl", "measure_export", func(l *lab) error { _, err := l.Get(x.old); return err }},
		"uses":    {"uses/%s/uses.jsonl", "measure_use", uses},
		"steps":   {"upgrades/%s/steps/" + done.Ref.ID + "/steps.jsonl", done.Ref.ID, func(l *lab) error { _, err := l.ReadUpgrade(study, done.Ref); return err }},
	} {
		t.Run(kind, func(t *testing.T) {
			file := fmt.Sprintf(c.file, study.Dir())
			b, err := os.ReadFile(filepath.Join(l.dir, file))
			must(t, err)
			all := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
			var line map[string]json.RawMessage
			must(t, json.Unmarshal([]byte(all[len(all)-1]), &line))
			for member := range line {
				for how, change := range map[string]func(map[string]json.RawMessage){
					"null":    func(m map[string]json.RawMessage) { m[member] = json.RawMessage("null") },
					"missing": func(m map[string]json.RawMessage) { delete(m, member) },
				} {
					m := map[string]json.RawMessage{}
					must(t, json.Unmarshal([]byte(all[len(all)-1]), &m))
					if string(m[member]) == "null" && how == "null" {
						continue
					}
					change(m)
					bad, err := refs.Canonical(m)
					must(t, err)
					l := l.copied(t)
					lines := append(slices.Clone(all[:len(all)-1]), string(bad))
					l.damage(file, func(string) string { return strings.Join(lines, "\n") + "\n" })
					raw := []json.RawMessage{}
					for _, x := range lines {
						raw = append(raw, json.RawMessage(x))
					}
					l.damage(l.newest("measure-log-ends/"+study.Dir()+"/"+c.end), func(string) string { return text(t, endOf(raw)) })
					is(t, c.read(l), refs.ErrDamaged)
				}
			}
		})
	}
}

// Whoever asks for nothing in particular gets a refusal, and nothing is stored.
func TestEmptyRequests(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	before := tree(t, l.dir)
	head := library.Head{RequestID: "empty"}
	none := refs.Ref{}
	for name, ask := range map[string]func() (any, error){
		"coding": func() (any, error) { return l.SaveCoding(study, me, CodingRequest{Head: head}) },
		"no layer": func() (any, error) {
			return l.SaveCoding(study, me, CodingRequest{Head: head, Dataset: x.dataset, LastSeq: l.last(x.dataset)})
		},
		"empty layer": func() (any, error) {
			return l.SaveCoding(study, me, CodingRequest{Head: head, Dataset: x.dataset, LastSeq: l.last(x.dataset), Layers: []LayerRequest{{}}})
		},
		"empty source": func() (any, error) {
			return l.SaveCoding(study, me, CodingRequest{Head: head, Dataset: x.dataset, LastSeq: l.last(x.dataset), Layers: []LayerRequest{{Definition: x.definitions[0], Sources: []Source{{}}}}})
		},
		"empty mapping": func() (any, error) {
			return l.SaveCoding(study, me, CodingRequest{Head: head, Dataset: x.dataset, LastSeq: l.last(x.dataset), Layers: []LayerRequest{{x.definitions[0], judged, &Mapping{}}}})
		},
		"denominator": func() (any, error) { return l.SaveDenominator(study, me, DenominatorRequest{Head: head}) },
		"policy":      func() (any, error) { return l.SavePolicy(study, me, PolicyRequest{Head: head}) },
		"measurement": func() (any, error) { return l.SaveMeasurement(study, me, MeasurementRequest{Head: head}) },
		"score": func() (any, error) {
			s := x.spec
			s.Score = Score{}
			return l.SaveMeasurement(study, me, MeasurementRequest{head, s})
		},
		"compute": func() (any, error) { return l.Compute(study, me, none) },
		"explain": func() (any, error) { return l.Explain(study, me, x.old, "") },
		"diff":    func() (any, error) { return l.Diff(study, me, x.old, none) },
		"cross":   func() (any, error) { return l.Cross(study, me, CrossRequest{}) },
		"axes":    func() (any, error) { return l.Cross(study, me, CrossRequest{Base: x.old}) },
		"axis": func() (any, error) {
			return l.Cross(study, me, CrossRequest{x.old, Axis{Component: "definition"}, Axis{Component: "identity"}})
		},
		"difference":      func() (any, error) { return l.Difference(study, me, x.old, "", "") },
		"errors":          func() (any, error) { return l.Errors(study, me, ErrorRequest{}) },
		"export":          func() (any, error) { return l.Export(study, me, ExportRequest{RequestID: "empty"}) },
		"note":            func() (any, error) { return l.Annotate(study, me, NoteRequest{RequestID: "empty"}) },
		"uses":            func() (any, error) { a, _, err := l.Uses(study, none); return a, err },
		"upgrade":         func() (any, error) { return l.Upgrade(study, me, UpgradeRequest{RequestID: "empty"}) },
		"upgrade preview": func() (any, error) { return l.PreviewUpgrade(study, me, none, none, nil) },
		"read upgrade":    func() (any, error) { return l.ReadUpgrade(study, none) },
		"resume upgrade":  func() (any, error) { return l.ResumeUpgrade(study, me, none) },
		"leaks":           func() (any, error) { return l.CheckLeaks(study, me, LeakRequest{RequestID: "empty"}) },
		"leak tables":     func() (any, error) { a, _, err := l.LeakTables(study, none); return a, err },
		"compare leaks":   func() (any, error) { return l.CompareLeaks(study, none, none, none) },
		"get":             func() (any, error) { return l.Get(none) },
	} {
		if _, err := ask(); err == nil {
			t.Error(name, "was accepted")
		}
	}
	equal(t, tree(t, l.dir), before)
}

// A request that was answered is answered from what is stored, whatever has become
// of all that it needed the first time.
func TestSentAgain(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	x := l.used(t)
	leaks := l.predicted(t)
	upgrade := l.asked(x, x.one)
	export := ExportRequest{l.next(), x.next}
	ask := func(l *lab) (out []any) {
		a, err := l.Export(study, me, export)
		must(t, err)
		b, err := l.CheckLeaks(study, me, leaks)
		must(t, err)
		c, err := l.Upgrade(study, me, upgrade)
		must(t, err)
		return []any{a, a.CSV, a.Note, b, c}
	}
	first := ask(l)
	stored := tree(t, l.dir)
	for _, m := range []string{"raw", "coding", "codings"} {
		must(t, os.RemoveAll(filepath.Join(l.dir, m)))
	}
	l.Runs = nil
	equal(t, ask(l), first)
	now := tree(t, l.dir)
	for name := range now {
		if _, ok := stored[name]; !ok {
			t.Fatal("new", name)
		}
	}
	// The same id for something else is no repetition.
	export.Measurement = x.old
	_, err := l.Export(study, me, export)
	is(t, err, refs.ErrConflict)
	leaks.Target.Patterns = append(leaks.Target.Patterns, "别的")
	_, err = l.CheckLeaks(study, me, leaks)
	is(t, err, refs.ErrConflict)
	upgrade.Consumers = []refs.Ref{x.two}
	_, err = l.Upgrade(study, me, upgrade)
	is(t, err, refs.ErrConflict)
}

// A real study and a synthetic one can have the same id, and the same numbers.
func TestSameNames(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	real := l.at(refs.Study{ID: study.ID})
	made := map[bool]refs.Ref{}
	exports := map[bool]*Exported{}
	for _, l := range []*lab{l, real} {
		dataset, d := l.data("id,text\na,很慢\nb,还行\n"), l.define("tone", 0, tone("slow"))
		l.labelled(dataset, d, "a:slow b:?")
		m := l.measure("m", 0, Spec{Dataset: dataset, Definition: d, Coding: l.snapped("c", 0, dataset, d), Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow")})
		made[l.study.Synthetic], exports[l.study.Synthetic] = m, l.exported(m)
	}
	equal(t, exports[true].CSVSHA256, exports[false].CSVSHA256)
	if exports[true].NoteSHA256 == exports[false].NoteSHA256 {
		t.Fatal("nobody can tell of which study the numbers are")
	}
	for name, err := range map[string]error{
		"compute": func() error { _, err := real.Compute(real.study, me, made[true]); return err }(),
		"export": func() error {
			_, err := real.Export(real.study, me, ExportRequest{real.next(), made[true]})
			return err
		}(),
		"uses": func() error { _, _, err := real.Uses(real.study, made[true]); return err }(),
	} {
		if !errors.Is(err, refs.ErrStudy) {
			t.Error(name, err)
		}
	}
	// A run that read the synthetic numbers does not use the real ones.
	l.made.uses("run", exports[true])
	uses, _, err := l.Uses(study, made[true])
	must(t, err)
	equal(t, []any{len(uses), uses[0].Confirmed}, []any{1, true})
	uses, _, err = real.Uses(real.study, made[false])
	must(t, err)
	equal(t, []any{len(uses), uses[0].Confirmed}, []any{1, false})
	// Each of the two is another study to the other.
	x := l.computed(made[true])
	list, unread, err := l.Affected(study, []refs.Ref{x.Dataset, x.Definition})
	must(t, err)
	equal(t, []any{list, unread}, []any{[]ruleset.Use{{Kind: "measure", Study: study, ID: "m", Version: 1}, {Kind: "run", Study: study, ID: "run"}}, nil})
	list, _, err = l.Affected(real.study, []refs.Ref{x.Dataset, x.Definition})
	must(t, err)
	equal(t, list, []ruleset.Use{{Kind: "study", Study: study, ID: study.ID}})
}

// One thing that is damaged keeps nobody from seeing the others.
func TestAffectedByLoss(t *testing.T) {
	t.Parallel()
	x := rulesOf(t)
	var set refs.Ref
	for ref, name := range x.names {
		if name == "X" {
			set = ref
		}
	}
	yi := x.at(refs.Study{ID: "yi", Synthetic: true})
	theirs, d := yi.data("id,text\na,很慢\n"), yi.define("", 0, tone("slow"))
	yi.labelled(theirs, d, "a:slow")
	yi.measure("theirs", 0, Spec{Dataset: theirs, Definition: d, Coding: yi.snap(theirs, d), Denominator: yi.counting(Counting{}), Policy: yi.policy(Handling{Kind: Keep}), Score: share("slow")})
	in := study.Dir() + "/"
	const all = "measure slowness 1, measure slowness 2, model story 1"
	list, end := "measure-logs/yi@synthetic/measures.jsonl", yi.newest("measure-log-ends/yi@synthetic/measure_log")
	for name, c := range map[string]struct {
		file         string
		change       func(string) string // nil takes the file away
		uses, unread string
	}{
		"nothing":              {"", nil, all, ""},
		"a version":            {"measures/" + in + "slowness/v2.json", nil, "measure slowness 1, model story 1", "measure slowness 2"},
		"the last of the list": {"measure-logs/" + in + "measures.jsonl", lastLine, "measure slowness 1, model story 1", "study p11 0"},
		"the end of the list":  {x.newest("measure-log-ends/" + in + "measure_log"), nil, all, "study p11 0"},
		"the exports":          {"measure-exports/" + in + "exports.jsonl", nil, all, "study p11 0"},
		"another study":        {list, lastLine, all, "study yi 0"},
		"the end of another":   {end, nil, all, "study yi 0"},
		"another version":      {"measures/yi@synthetic/theirs/v1.json", nil, all, "study yi 0"},
	} {
		t.Run(name, func(t *testing.T) {
			l := x.copied(t)
			if c.change != nil {
				l.damage(c.file, c.change)
			} else if c.file != "" {
				must(t, os.Remove(filepath.Join(l.dir, c.file)))
			}
			// This asks while the study is locked, with the real parts on both sides.
			list, err := l.Rules.Consequences(me, set)
			must(t, err)
			a := list[0].Affected
			equal(t, []string{briefly(slices.Concat(a.Measures, a.Models, a.Runs, a.Studies)), briefly(a.Unread)}, []string{c.uses, c.unread})
		})
	}
	l := x.copied(t)
	l.made.unread = []string{"broken"}
	told, err := l.Rules.Consequences(me, set)
	must(t, err)
	equal(t, briefly(told[0].Affected.Unread), "run broken 0")
	equal(t, told[0].Affected.Unread[0].Text, "读不出来")
	// Of a study that has measured something and has no list left nobody knows.
	l = x.copied(t)
	must(t, os.Remove(filepath.Join(l.dir, list)))
	must(t, os.RemoveAll(filepath.Join(l.dir, filepath.Dir(end))))
	told, err = l.Rules.Consequences(me, set)
	must(t, err)
	equal(t, []string{briefly(told[0].Affected.Studies), briefly(told[0].Affected.Unread)}, []string{"", "study yi 0"})

	// Nothing is known any more, which is no empty list.
	for _, way := range []func(string) string{nil, func(string) string { return "" }, func(string) string { return "{}\n" }} {
		l = x.copied(t)
		if file := "measure-logs/" + in + "measures.jsonl"; way == nil {
			must(t, os.Remove(filepath.Join(l.dir, file)))
		} else {
			l.damage(file, way)
		}
		uses, unread, err := l.Affected(study, []refs.Ref{set})
		if is(t, err, refs.ErrDamaged); uses != nil || unread != nil {
			t.Fatal("listed", uses, unread)
		}
		_, err = l.Rules.Consequences(me, set)
		is(t, err, refs.ErrDamaged)
	}
}

func briefly(list []ruleset.Use) string {
	out := []string{}
	for _, u := range list {
		out = append(out, fmt.Sprint(u.Kind, " ", u.ID, " ", u.Version))
	}
	return strings.Join(out, ", ")
}

// A measurement stays what it was when a rule is withdrawn. As long as the study has
// not decided the labels are there, and once they are given back they are undetermined
// in the next one instead of a no.
func TestAfterWithdrawal(t *testing.T) {
	t.Parallel()
	x := rulesOf(t)
	was := x.computed(x.m)
	equal(t, brief(was.row(t, "2")), "3 4 0 - - not_covered")
	c := latest[Coding](x.lab, "coding", x.spec.Coding.ID)
	next := func(id string) []string {
		o, err := x.SaveCoding(study, me, CodingRequest{Head: x.head("", 0), Dataset: x.dataset, LastSeq: x.last(x.dataset), Layers: []LayerRequest{{Definition: x.spec.Definition, Sources: c.Layers[0].Sources}}})
		must(t, err)
		spec := x.spec
		spec.Coding = o.Ref
		row := x.computed(x.measure(id, 0, spec)).row(t, "2")
		return []string{brief(row), x.short(x.dataset, row.Gap...)}
	}
	var wrong refs.Ref
	for set, name := range x.names {
		if name == "X" {
			wrong = set
		}
	}
	must(t, x.Rules.Withdraw(study, me, ruleset.WithdrawRequest{RequestID: x.lab.next(), Ruleset: wrong, Reason: "说法不对"}))
	equal(t, x.computed(x.m), was)
	equal(t, next("undecided"), []string{"3 4 0 - - not_covered", "f"})
	_, err := x.Rules.Choose(study, me, ruleset.ChooseRequest{RequestID: x.lab.next(), Ruleset: wrong, BaseVersion: 1, Decision: ruleset.AcceptCorrection, Reason: "退回"})
	must(t, err)
	equal(t, x.computed(x.m), was)
	equal(t, next("later"), []string{"2 4 1 - - not_covered undetermined", "f"})
}

// The same moment is the same whatever clock it was read from.
func TestOtherClocks(t *testing.T) {
	t.Parallel()
	l := fresh(t)
	east, west := time.FixedZone("", 9*3600), time.FixedZone("", -7*3600)
	q := l.predicted(t)
	_, want := l.leaks(q)
	for _, zone := range []*time.Location{east, west} {
		q.RequestID, q.Prediction.Units = l.next(), slices.Clone(q.Prediction.Units)
		for i := range q.Prediction.Units {
			q.Prediction.Units[i].At = new(q.Prediction.Units[i].At.In(zone))
		}
		_, got := l.leaks(q)
		equal(t, []any{got.Hits, got.Cleared, got.Removed, got.AfterSHA256}, []any{want.Hits, want.Cleared, want.Removed, want.AfterSHA256})
	}
}

// As long as a check set is closed, nothing here depends on which comments it has.
func TestClosedSets(t *testing.T) {
	t.Parallel()
	base := fresh(t)
	d := base.define("", 0, tone("slow", "fine"))
	dataset := base.data(base.comments())
	base.labelled(dataset, d, "b1:slow b2:fine b3:slow")
	leaks := base.predicted(t)
	said := map[string]string{}
	for _, name := range []string{"b5", "b6"} {
		l := base.copied(t)
		o, err := l.Coding.SaveSet(study, me, coding.SetRequest{Head: l.head("cases", 0), Role: coding.Check, Dataset: dataset,
			Selection: coding.Selection{Time: coding.TimeRule{Rule: "none", Reason: "同期"}, Purposive: l.items(dataset, name)}})
		must(t, err)
		o, err = l.Coding.SealSet(study, me, coding.Named{RequestID: l.next(), Set: o.Ref.ID, SetSHA256: o.Ref.SHA256})
		must(t, err)
		snapshot, err := l.SaveCoding(study, me, CodingRequest{Head: l.head("c", 0), Dataset: dataset, LastSeq: l.last(dataset), Layers: []LayerRequest{{Definition: d, Sources: judged}}})
		must(t, err)
		m := l.measure("m", 0, Spec{Dataset: dataset, Definition: d, Coding: snapshot.Ref, Denominator: l.counting(Counting{}), Policy: l.policy(Handling{Kind: Keep}), Score: share("slow")})
		var q ErrorRequest
		q.Prediction.Coding, q.Prediction.Definition, q.Reference.Set, q.Reference.UptoSeq = snapshot.Ref, d, o.Ref, l.last(dataset)
		l.read(func(r *Reader) (err error) {
			q.Reference.PrefixSHA256, err = r.prefix(dataset, q.Reference.UptoSeq)
			return err
		})
		_, wrong := l.Errors(study, me, q)
		refused(t, wrong, "set_not_opened")
		train := leaks
		train.Train = o.Ref
		_, leaking := l.CheckLeaks(study, me, train)
		refused(t, leaking, "train_is_check_set")
		said[name] = text(t, []any{snapshot, l.computed(m), l.exported(m).Files, wrong.Error(), leaking.Error()})
	}
	equal(t, said["b5"], said["b6"])
}
