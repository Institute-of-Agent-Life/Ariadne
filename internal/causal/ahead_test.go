package causal

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// What is shown of an entry that nobody has stored yet is what comes of it.
func TestAhead(t *testing.T) {
	l := fixture(t)
	one, two, export := measurement(1), measurement(2), strings.Repeat("b", 64)
	l.Coding = measurements{one: {export}, two: {export}}
	old := l.gauge(t, "coded", 0, MeasureRequest{Construct: l.construct["speed"], Kind: "coding", Coding: &Coded{one, export}, Column: column("data/panel.csv", "speed")}).Ref
	l.full(t)
	model := l.change(t, "story", 2, op(t, "redefine", object{"element": "speed", "fields": object{"measure": old}}))[0].Ref
	q := l.factorial(model, 0)
	q.Measures, q.Rule.Test = append(q.Measures, old), "两因子验证性因素分析"
	l.save(t, q)
	run := stocked.run["full"]
	_, err := l.SetVerdict(study, me, VerdictRequest{l.head("draft", 1), "discriminant", "pass", &run, "核对"})
	must(t, err)
	decided := l.draft(t).Experiment

	next := []MeasureRequest{{Head: l.head("coded", 1), Construct: l.construct["speed"], Kind: "coding", Coding: &Coded{two, export}}}
	taken := refs.Ref{}
	swap := func(measures []refs.Ref) (Op, error) {
		taken = measures[0]
		return op(t, "redefine", object{"element": "speed", "fields": object{"measure": taken}}), nil
	}
	redraft := func(measures []refs.Ref) ExperimentRequest {
		q := l.factorial(model, 2)
		q.Measures, q.Rule.Test = append(q.Measures, measures...), "两因子验证性因素分析"
		return q
	}
	p, err := l.PreviewAhead(study, "story", 3, next, swap)
	must(t, err)
	d, err := l.DraftAhead(study, next, redraft)
	must(t, err)
	equal(t, l.newest(t, "measure", "coded"), old)

	// Somebody else can store another next version, for one with the column of the run
	// that read the old values.
	other := next[0]
	other.RequestID, other.Column = l.request(), column("data/panel.csv", "speed")
	c := *l
	c.dir = t.TempDir()
	must(t, os.CopyFS(c.dir, os.DirFS(l.dir)))
	c.Store = open(t, c.dir)
	c.Coding = l.Coding
	_, err = c.SaveMeasure(study, me, other)
	must(t, err)
	var stale *refs.Stale
	if _, err = c.PreviewAhead(study, "story", 3, next, swap); !asStale(err, &stale) {
		t.Fatal(err)
	}
	if _, err = c.DraftAhead(study, next, redraft); !asStale(err, &stale) {
		t.Fatal(err)
	}

	// What could not be made is refused already here.
	c.withdraw(t)
	_, err = c.PreviewAhead(study, "story", 3, nil, func([]refs.Ref) (Op, error) {
		support := Evidence{Claim: l.claim, Use: "support", Parts: library.Parts{Passages: []int{0}, Statistics: []int{}}}
		return op(t, "redefine", object{"element": "speed-resp", "fields": object{"evidence": []Evidence{support}}}), nil
	})
	if no := (*library.Refused)(nil); !errors.As(err, &no) {
		t.Fatal(err)
	}

	o, err := l.SaveMeasure(study, me, next[0])
	must(t, err)
	equal(t, o.Ref, taken)
	change, _ := swap([]refs.Ref{o.Ref})
	equal(t, l.preview(t, "story", 3, change).SHA256, p.SHA256)
	again, err := l.PreviewAhead(study, "story", 3, next, swap)
	must(t, err)
	equal(t, again, p)

	// A change or a draft that was asked for can be looked up by its request alone.
	made := ChangeRequest{RequestID: l.request(), BaseVersion: 3, Op: change, SHA256: p.SHA256}
	if _, ok, err := l.Changed(study, me, "story", made); ok || err != nil {
		t.Fatal(ok, err)
	}
	done, err := l.Change(study, me, "story", made)
	must(t, err)
	found, ok, err := l.Changed(study, me, "story", made)
	must(t, err)
	equal(t, []any{ok, found.Outputs}, []any{true, done.Outputs})
	made.Reason = "另一个理由"
	_, _, err = l.Changed(study, me, "story", made)
	is(t, err, refs.ErrConflict)

	drafted := redraft([]refs.Ref{o.Ref})
	if _, ok, err := l.Drafted(study, me, drafted); ok || err != nil {
		t.Fatal(ok, err)
	}
	_, err = l.SaveExperiment(study, me, drafted)
	must(t, err)
	found, ok, err = l.Drafted(study, me, drafted)
	must(t, err)
	now := decode[Experiment](t, found.Outputs[0])
	equal(t, []any{ok, d.Rewritten, now.Rule.SetAt.Equal(*decided.Rule.SetAt)}, []any{true, true, false})
	equal(t, d.Lapsed, []refs.Ref{*decided.Rule.Discriminant.Decision})
	equal(t, []any{now.Measures, now.Groups, now.Contrasts, now.Rule.Discriminant}, []any{d.Experiment.Measures, d.Experiment.Groups, d.Experiment.Contrasts, d.Experiment.Rule.Discriminant})

	// An answer without the object is not one to this.
	other.RequestID = "empty"
	_, err = l.Journal.Write(refs.Request{Study: study, ID: other.RequestID, Op: "measure", Body: other, By: me, Locks: locks, Empty: true}, func(*refs.Tx) error { return nil })
	must(t, err)
	_, err = l.SaveMeasure(study, me, other)
	is(t, err, refs.ErrConflict)
}
