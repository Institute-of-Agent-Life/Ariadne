package groupcheck

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

func (l *lab) draft() GroupDraft {
	l.t.Helper()
	var x struct {
		Fixed   []string
		Dynamic Dynamic
	}
	load(l.t, "group.json", &x)
	id := l.set.IDs["main"]
	return GroupDraft{ID: "g", Run: id, RunSHA256: app.SHA(l.t, l.Runs, id), Selected: x.Fixed, All: x.Dynamic.All}
}

func (l *lab) track(name string, version int) (*Tracking, error) {
	id := l.set.IDs[name]
	return l.Track(study, "g", version, id, app.SHA(l.t, l.Runs, id))
}

func TestTrack(t *testing.T) {
	t.Parallel()
	l := setup(t, "main", "batch2", "narrow", "python")
	g, ref, e := l.SaveGroup(study, me, "r1", l.draft())
	app.Must(t, e)
	if ref.Version != 1 || !slices.Equal(g.Fixed, g.Origin.Selected) || g.Dynamic.RuleVersion != 1 || g.CreatedAt.IsZero() || g.Origin.Name != "main" {
		t.Fatalf("%+v", g)
	}
	var want struct {
		Track struct {
			Fixed struct {
				Persistent, New []string
				Exited          map[string]string
			}
			Dynamic any
		}
	}
	load(t, "expected.json", &want)
	x, e := l.track("batch2", 0)
	app.Must(t, e)
	if w := want.Track.Fixed; !slices.Equal(x.Fixed.Persistent, w.Persistent) || len(x.Fixed.New) != 0 || len(x.Fixed.Exited) != len(w.Exited) || x.Fixed.Exited["a09"].Reason != w.Exited["a09"] {
		t.Errorf("%+v", x.Fixed)
	}
	equal(t, "dynamic", tree(t, x.Dynamic), want.Track.Dynamic)
	// The fixed list goes on showing a product that meets the conditions no more, and
	// one that left has only its old numbers.
	if p := x.Products["a01"]; p.Origin == nil || p.Now == nil || p.Now.Share == nil || p.Now.CleanSwap == nil {
		t.Error(p)
	}
	if p := x.Products["a09"]; p.Origin == nil || p.Now != nil {
		t.Error(p)
	}
	if x.Group != ref || x.Products["a03"].Now == nil {
		t.Error(x.Group, x.Products)
	}
	_, e = l.track("narrow", 0)
	refusal(t, "another definition", e, "not_comparable", "definition_sha256")
	_, e = l.track("python", 0)
	refusal(t, "another engine", e, "not_comparable", "settings_sha256")

	// An exclusion is stronger than an inclusion, and both are stronger than the
	// conditions. Neither brings back a product that has no data.
	d := l.draft()
	d.BaseVersion = 1
	d.Exceptions = []Exception{{"a07", Exclude, "合成"}, {"a07", Include, "合成"}, {"a12", Include, "合成"}, {"a01", Include, "合成"}, {"a09", Include, "合成"}, {"a03", Exclude, "合成"}}
	_, _, e = l.SaveGroup(study, me, "r2", d)
	app.Must(t, e)
	x, e = l.track("batch2", 0)
	app.Must(t, e)
	b := x.Dynamic
	if !slices.Equal(b.Persistent, []string{"a01", "a08"}) || !slices.Equal(b.New, []string{"a12"}) || len(b.Undetermined) != 0 || len(b.Exited) != 2 || b.Exited["a07"] != (Exit{Reason: Excepted}) || b.Exited["a09"] != (Exit{Reason: Absent}) {
		t.Errorf("%+v", b)
	}
	if old, e := l.track("batch2", 1); e != nil || len(old.Dynamic.Undetermined) != 1 {
		t.Error("the first version changed", old, e)
	}
	app.Quarantine(t, l.Workspace, l.set.IDs["main"])
	if _, e = l.track("batch2", 0); !errors.Is(e, trust.ErrUntrusted) {
		t.Error("the origin is in quarantine", e)
	}
}

func TestSaveGroup(t *testing.T) {
	t.Parallel()
	l := setup(t, "main")
	first, ref, e := l.SaveGroup(study, me, "r1", l.draft())
	app.Must(t, e)
	next := l.draft()
	next.BaseVersion = 1
	_, _, e = l.SaveGroup(study, me, "left", next)
	app.Must(t, e)
	var stale *refs.Stale
	if _, _, e = l.SaveGroup(study, me, "right", next); !errors.As(e, &stale) || stale.Latest.Ref.Version != 2 {
		t.Error("two windows saved from one version", e)
	}
	other := l.draft()
	other.Selected = other.Selected[1:]
	if _, _, e = l.SaveGroup(study, me, "r1", other); !errors.Is(e, refs.ErrConflict) {
		t.Error("one request with two contents", e)
	}
	if _, _, e = l.SaveGroup(study, refs.Assistant("job", "a"), "r3", next); !errors.Is(e, refs.ErrIdentity) {
		t.Error("an assistant saved a group", e)
	}
	for name, change := range map[string]func(*GroupDraft){
		"nothing picked":        func(d *GroupDraft) { d.Selected = nil },
		"picked twice":          func(d *GroupDraft) { d.Selected = []string{"a01", "a01"} },
		"picked outside":        func(d *GroupDraft) { d.Selected = []string{"a99"} },
		"no condition":          func(d *GroupDraft) { d.All = nil },
		"unknown field":         func(d *GroupDraft) { d.All = []Condition{{"joint.diff", "<", 1.0}} },
		"unknown column":        func(d *GroupDraft) { d.All = []Condition{{"products.size", "<", 1.0}} },
		"unknown operator":      func(d *GroupDraft) { d.All = []Condition{{"products.score", "~", 1.0}} },
		"text in an order":      func(d *GroupDraft) { d.All = []Condition{{"products.developer", "<", "dev3"}} },
		"text for a difference": func(d *GroupDraft) { d.All = []Condition{{looDiff, "=", "x"}} },
		"neither of the two":    func(d *GroupDraft) { d.All = []Condition{{"products.score", "=", nil}} },
		"exception for nobody":  func(d *GroupDraft) { d.Exceptions = []Exception{{"a99", Exclude, "合成"}} },
		"exception unexplained": func(d *GroupDraft) { d.Exceptions = []Exception{{"a01", Exclude, " "}} },
		"exception unknown":     func(d *GroupDraft) { d.Exceptions = []Exception{{"a01", "keep", "合成"}} },
		"exception twice": func(d *GroupDraft) {
			d.Exceptions = []Exception{{"a01", Exclude, "合成"}, {"a01", Exclude, "合成"}}
		},
	} {
		d := next
		d.BaseVersion = 2
		change(&d)
		if _, _, e = l.SaveGroup(study, me, "bad", d); !errors.Is(e, refs.ErrInvalid) {
			t.Error(name, e)
		}
	}
	// The answer to a request stays the same, whatever became of the run since.
	app.Quarantine(t, l.Workspace, l.set.IDs["main"])
	again, same, e := l.SaveGroup(study, me, "r1", l.draft())
	if e != nil || same != ref || !again.CreatedAt.Equal(first.CreatedAt) {
		t.Error("sent again", again, e)
	}
	if _, _, e = l.SaveGroup(study, me, "r9", next); !errors.Is(e, trust.ErrUntrusted) {
		t.Error("from a run in quarantine", e)
	}
	app.Must(t, os.Remove(l.Workspace+"/quarantine/"+l.set.IDs["main"]+".json"))
	// A version that is lost at the end is damage, and not the version before.
	app.Must(t, l.Journal.Root.Remove("groups/"+study.Dir()+"/g/v2.json"))
	if g, _, e := l.Group(study, "g", 0); !errors.Is(e, refs.ErrDamaged) {
		t.Error("the lost version was not missed", g, e)
	}
	d := l.draft()
	d.BaseVersion = 1
	if _, _, e := l.SaveGroup(study, me, "r10", d); !errors.Is(e, refs.ErrDamaged) {
		t.Error("another one took the place of the lost version", e)
	}
	if _, _, e := l.Group(study, "g", 1); e != nil {
		t.Error("the version before", e)
	}
}

func TestConditions(t *testing.T) {
	t.Parallel()
	low := -1.0
	c := &Check{products: map[string]map[string]string{"p": {"score": "80", "kind": "game", "none": " ", "word": "x"}}}
	c.Report.LeaveOneOut = map[string]Refit{"p": {Diff: &low}}
	for _, x := range []struct {
		Condition
		holds, known bool
	}{
		{Condition{"products.score", "<", 80.0}, false, true}, {Condition{"products.score", "<=", 80.0}, true, true},
		{Condition{"products.score", ">", 79.0}, true, true}, {Condition{"products.score", ">=", 80.5}, false, true},
		{Condition{"products.score", "=", 80.0}, true, true}, {Condition{"products.score", "!=", 80.0}, false, true},
		{Condition{"products.kind", "=", "game"}, true, true}, {Condition{"products.kind", "!=", "game"}, false, true},
		{Condition{"products.none", "!=", "game"}, false, false}, {Condition{"products.word", "!=", 1.0}, false, false},
		{Condition{looDiff, "<", 0.0}, true, true}, {Condition{share, "<", 1.0}, false, false}, {Condition{cleanDiff, "!=", 0.0}, false, false},
	} {
		if _, holds, known := x.Condition.holds(c, "p"); holds != x.holds || known != x.known {
			t.Error(x.Condition, holds, known)
		}
	}
	// One condition that fails is enough, whatever nobody knows about another.
	unknown, fails := Condition{share, "<", 1.0}, Condition{looDiff, ">", 0.0}
	for _, all := range [][]Condition{{unknown, fails}, {fails, unknown}} {
		if exit, missing := (Group{Dynamic: Dynamic{All: all}}).decide(c, "p"); missing != "" || exit == nil || exit.Field != looDiff {
			t.Error(all, exit, missing)
		}
	}
	if exit, missing := (Group{Dynamic: Dynamic{All: []Condition{unknown}}}).decide(c, "p"); exit != nil || missing != share {
		t.Error(exit, missing)
	}
}
