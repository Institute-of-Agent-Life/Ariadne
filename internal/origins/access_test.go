package origins

import (
	"os"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// permits is the access to the things of the lab, and lets it know what was erased.
func (l *lab) permits() *access.Store {
	l.t.Helper()
	runs, err := os.OpenRoot(l.Runs)
	must(l.t, err)
	l.t.Cleanup(func() { runs.Close() })
	a := &access.Store{Work: l.Raw.Journal.Root, Runs: runs, Origins: l.Store, Hold: func(fn func() error) error { return fn() }}
	l.Erased = a.Erased
	return a
}

// Once a batch is withdrawn, everything that was made from it is refused, however many
// steps lie between, and nothing else is.
func TestS01_R18_08_Withdrawn(t *testing.T) {
	t.Parallel()
	l := open(t)
	may, later := l.enter(t01, "2025-05-03", mayA), l.enter(t01, "2025-06-03", june)
	both, one := l.dataset(t01, nil, may, later), l.dataset(t01, nil, later)
	shown, changed, rows := l.texts(may.batch)["合成一"], l.texts(may.batch)["合成二"], l.rows(later.batch)
	kept, dropped := l.article("s1", 0, "合成原文甲。"), l.article("s2", 0, "合成原文乙。")
	mine, theirs := l.quote(kept, "合成原文甲"), l.quote(dropped, "合成原文乙")

	table, ref := "unit,value\nu1,1\n", measurement(t01)
	l.Measures = told{l.m, func(refs.Ref) ([]refs.Ref, error) { return []refs.Ref{both}, nil }, map[refs.Ref]string{ref: table}}
	with := func(more ...part) string { return l.run(append(slices.Clone(usual), more...)...) }
	measured := with(part{"t.csv", "input", table}, part{"measurement.json", "input", beside(ref, table)})
	base := with(part{"in.csv", "input", "id\n"})
	replaced := with(part{"in.csv", "input", "made\n"})
	change := branch.Replace{Path: "in.csv", Role: "input", Old: sum("id\n"), SHA256: sum("made\n"),
		Source: branch.Source{Output: &branch.Archived{Run: refs.Ref{Study: t01, Kind: "run", ID: measured, SHA256: l.of(measured).SHA256}, Path: "made.txt"}}}
	l.derive(replaced, derivation(l.propose(base, "one", change)))
	copied := with(part{"copy.csv", "input", mayA})

	a := l.permits()
	for i, r := range []refs.Ref{may.batch, dropped} {
		_, err := a.RevokeLocked(t01, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: r.Kind, Ref: &r}})
		if err != nil {
			t.Fatal(i, err)
		}
	}
	row := rows["合成一"]
	for name, tc := range map[string]struct {
		access.Target
		want error
	}{
		"a dataset with its rows":         {access.Target{Dataset: &both}, access.ErrRevoked},
		"another dataset":                 {access.Target{Dataset: &one}, nil},
		"a row of another batch":          {access.Target{Dataset: &both, Item: &row}, nil},
		"a passage of its source":         {access.Target{Source: &dropped, Passage: &theirs}, access.ErrRevoked},
		"another passage":                 {access.Target{Source: &kept, Passage: &mine}, nil},
		"a run on a table made from it":   {access.Target{Run: measured}, access.ErrRevoked},
		"a run on the output of that run": {access.Target{Run: replaced}, access.ErrRevoked},
		"a run on a copy of its file":     {access.Target{Run: copied}, access.ErrRevoked},
		"another run":                     {access.Target{Run: base}, nil},
	} {
		is(t, name, a.Check(&t01, access.Derived, tc.Target), tc.want)
	}
	got, err := a.CheckVersion(&t01, access.Derived, shown)
	must(t, err)
	same(t, "a text that another batch shows", []refs.Ref{got}, []refs.Ref{row})
	_, err = a.CheckVersion(&t01, access.Derived, changed)
	is(t, "a text that only it shows", err, access.ErrRevoked)
}

// A real study and a synthetic one can have the same id. What is over in one of them
// goes on in the other, although both have the same file.
func TestS01_R18_08_SameID(t *testing.T) {
	t.Parallel()
	actual := refs.Study{ID: t01.ID}
	for _, over := range []refs.Study{t01, actual} {
		l := open(t)
		a, sets, shown := l.permits(), map[refs.Study]refs.Ref{}, map[refs.Study]refs.Ref{}
		for _, study := range []refs.Study{t01, actual} {
			x := l.enter(study, "2025-05-03", mayA)
			sets[study], shown[study] = l.dataset(study, nil, x), l.texts(x.batch)["合成一"]
			if study == over {
				_, err := a.RevokeLocked(study, me, access.RevokeRequest{RequestID: l.id(), Subject: access.Subject{Kind: "batch", Ref: &x.batch}})
				must(t, err)
			}
		}
		for study, set := range sets {
			var want error
			if study == over {
				want = access.ErrRevoked
			}
			is(t, study.Dir()+", a dataset", a.Check(&study, access.Original, access.Target{Dataset: &set}), want)
			_, err := a.CheckVersion(&study, access.Original, shown[study])
			is(t, study.Dir()+", a text", err, want)
			copied := access.Run{Study: &study, Inputs: []access.Input{{Path: "a.csv", SHA256: sum(mayA)}}}
			is(t, study.Dir()+", a copy", a.CheckRun(&study, access.Original, copied), want)
		}
	}
}
