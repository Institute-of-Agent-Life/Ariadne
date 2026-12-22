package decision

import (
	"errors"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
)

// passage asks to put characters of the note on the user branch into the same
// note of the mainline.
func (f *fixture) passage(op string, base int, source, target [2]int) Request {
	r := f.request(record.AdoptText)
	r.Text = &record.Text{SourceNote: record.NoteKey{Branch: "user", Node: "idea"}, SourceVersion: 1, SourceStart: source[0], SourceEnd: source[1],
		TargetNote: record.NoteKey{Branch: "base", Node: "idea"}, TargetBaseVersion: base, TargetStart: target[0], TargetEnd: target[1], Op: op}
	return r
}

func TestAdoptText(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁戊己", 0)
	f.save(t, "user", "rule", "支线的规则", 0)
	f.save(t, "base", "idea", "一二三四五", 0)
	insert := f.passage("insert", 1, [2]int{2, 4}, [2]int{3, 3})
	v := f.examine(t, insert)
	if v.Passage.Start != 3 || v.Passage.Before != "" || v.Passage.After != "丙丁" || len(v.Passage.Overlaps) != 0 {
		t.Fatalf("%+v", v.Passage)
	}
	first := f.decide(t, insert)
	if got := f.note(t, "base", "idea", 0); got != "一二三丙丁四五" {
		t.Fatal(got)
	}
	replace := f.passage("replace", 2, [2]int{0, 1}, [2]int{4, 6})
	v = f.examine(t, replace)
	if v.Passage.Before != "丁四" || v.Passage.After != "甲" || !slices.Equal(v.Passage.Overlaps, []string{first.ID}) {
		t.Fatalf("a cut through adopted text is not shown: %+v", v.Passage)
	}
	f.decide(t, replace)
	if got := f.note(t, "base", "idea", 0); got != "一二三丙甲五" {
		t.Fatal(got)
	}
	if _, e := notes.Read(f.work, notes.Key{Study: "t01", Branch: "base", Node: "rule"}, 0); e == nil {
		t.Fatal("another note of the branch came along")
	}
	if got := f.note(t, "user", "idea", 0); got != "甲乙丙丁戊己" {
		t.Fatal(got)
	}
	// A passage of its own branch, of another node or of no length is refused.
	for name, change := range map[string]func(*record.Text){
		"node":         func(x *record.Text) { x.TargetNote.Node = "rule" },
		"empty":        func(x *record.Text) { x.SourceEnd = x.SourceStart },
		"beyond":       func(x *record.Text) { x.SourceEnd = 7 },
		"target":       func(x *record.Text) { x.TargetStart, x.TargetEnd = 9, 9 },
		"insert range": func(x *record.Text) { x.TargetEnd++ },
		"replace none": func(x *record.Text) { x.Op = "replace" },
		"operation":    func(x *record.Text) { x.Op = "append" },
	} {
		r := f.passage("insert", 3, [2]int{0, 1}, [2]int{0, 0})
		change(r.Text)
		if _, e := Examine(f.Dispatcher, r); !errors.Is(e, branch.ErrInvalid) {
			t.Error(name, e)
		}
	}
	side := f.passage("insert", 0, [2]int{0, 1}, [2]int{0, 0})
	side.Text.TargetNote.Branch = "elsewhere"
	var moved *Moved
	if _, e := Examine(f.Dispatcher, side); !errors.As(e, &moved) || moved.Latest.Branch != "base" {
		t.Fatal(e)
	}
}

// The note may change between the preview and the confirmation, by an ordinary
// edit or by another decision.
func TestAdoptTextConflict(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁", 0)
	f.save(t, "base", "idea", "一二三", 0)
	r := f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0})
	r.PreviewSHA256 = f.examine(t, r).SHA256
	f.save(t, "base", "idea", "一二三四", 1)
	_, e := Decide(f.Dispatcher, r)
	var at *notes.Conflict
	if !errors.Is(e, branch.ErrConflict) || !errors.As(e, &at) || at.Latest.Version != 2 || at.Latest.Text != "一二三四" {
		t.Fatal(e)
	}
	if got := f.note(t, "base", "idea", 0); got != "一二三四" || len(f.log(t)) != 0 {
		t.Fatal(got, f.log(t))
	}
	// The refused request is free to be confirmed against the new version.
	r.Text.TargetBaseVersion = 2
	f.decide(t, r)
	if got := f.note(t, "base", "idea", 0); got != "甲一二三四" {
		t.Fatal(got)
	}
	// A note that does not exist yet begins with the passage.
	f.save(t, "user", "fresh", "新的段落", 0)
	n := f.passage("insert", 0, [2]int{0, 2}, [2]int{0, 0})
	n.Text.SourceNote.Node, n.Text.TargetNote.Node = "fresh", "fresh"
	f.decide(t, n)
	if got := f.note(t, "base", "fresh", 1); got != "新的" {
		t.Fatal(got)
	}
}

// What was written after an adoption is listed when it is withdrawn, and stays.
func TestWithdrawText(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁", 0)
	f.save(t, "base", "idea", "一二三", 0)
	x := f.decide(t, f.passage("insert", 1, [2]int{0, 2}, [2]int{3, 3}))
	f.save(t, "base", "idea", "一二三甲乙。后来的话", 2)
	for _, point := range []int{-1, 2, 3, 9} {
		if _, e := Examine(f.Dispatcher, f.withdrawal(x.ID, point)); !errors.Is(e, branch.ErrInvalid) {
			t.Fatal("went back to", point, e)
		}
	}
	if _, e := Examine(f.Dispatcher, f.withdrawal(x.ID)); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal("no point to go back to", e)
	}
	r := f.withdrawal(x.ID, 1)
	v := f.examine(t, r)
	if g := v.Groups; len(g) != 1 || g[0].Cause != (Cause{Kind: "text", Key: "idea", Old: "甲乙。后来的话", Leaves: true}) || !slices.Equal(names(g[0].Candidates, "note"), []string{"user/idea"}) {
		t.Fatalf("%+v", g)
	}
	w := v.Content.Withdraw
	if w.FromPoint.Version != 1 || len(w.Carried) != 1 || w.Carried[0].Version != 1 || len(w.NotCarried) != 2 || w.NotCarried[0].Version != 2 || w.NotCarried[0].Edit.Added != "甲乙" ||
		w.NotCarried[1].Version != 3 || w.NotCarried[1].Edit.Added != "。后来的话" || w.NotCarried[1].Edit.Start != 5 {
		t.Fatalf("%+v", w)
	}
	r.PreviewSHA256 = f.examine(t, r).SHA256
	f.save(t, "base", "idea", "一二三甲乙。后来的话！", 3)
	var stale *Stale
	if _, e := Decide(f.Dispatcher, r); !errors.As(e, &stale) || len(stale.Preview.Content.Withdraw.NotCarried) != 3 {
		t.Fatal("an edit after the preview", e)
	}
	end := f.decide(t, r)
	for version, want := range []string{"一二三", "一二三", "一二三甲乙", "一二三甲乙。后来的话", "一二三甲乙。后来的话！", "一二三"} {
		if got := f.note(t, "base", "idea", version); got != want {
			t.Error(version, got)
		}
	}
	if len(end.Withdraw.NotCarried) != 3 || end.Output("note").Version != 5 {
		t.Fatalf("%+v", end)
	}
	// The researcher takes the later words in again.
	f.save(t, "base", "idea", "一二三。后来的话！", 5)
	if again := f.decide(t, f.passage("insert", 6, [2]int{0, 2}, [2]int{3, 3})); f.note(t, "base", "idea", again.Output("note").Version) != "一二三甲乙。后来的话！" {
		t.Fatal(f.note(t, "base", "idea", 0))
	}
	// Back to before the first version of a note.
	f.save(t, "user", "fresh", "新的段落", 0)
	q := f.passage("insert", 0, [2]int{0, 2}, [2]int{0, 0})
	q.Text.SourceNote.Node, q.Text.TargetNote.Node = "fresh", "fresh"
	f.decide(t, f.withdrawal(f.decide(t, q).ID, 0))
	if f.note(t, "base", "fresh", 0) != "" || f.note(t, "base", "fresh", 1) != "新的" {
		t.Fatal("an empty beginning")
	}
}

// Withdrawing an earlier decision shows what the later ones become.
func TestWithdrawEarlier(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁", 0)
	f.save(t, "base", "idea", "一二三", 0)
	first := f.decide(t, f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0}))
	second := f.decide(t, f.passage("insert", 2, [2]int{1, 2}, [2]int{1, 1}))
	hold := f.decide(t, f.deferral(f.propose(t, f.base, "group", restore)))
	v := f.examine(t, f.withdrawal(first.ID, 1))
	fates := map[string]string{}
	for _, l := range v.Later {
		fates[l.Decision] = l.Fate
	}
	if len(fates) != 2 || fates[second.ID] != "replaced" || fates[hold.ID] != "kept" {
		t.Fatal(v.Later)
	}
}

// A preview confirms exactly what it showed.
func TestPreviewBinding(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁", 0)
	f.save(t, "user", "idea", "甲乙丙丁", 1)
	f.save(t, "base", "idea", "一二三一二三", 0)
	note := record.Ref{Kind: "note", File: "notes/t01/user/idea/v1.json", Version: 1}
	text := f.passage("replace", 1, [2]int{0, 1}, [2]int{0, 1})
	line := f.choice(f.user, 0)
	check := func(name string, base Request, change func(*Request)) {
		t.Helper()
		r := base
		if r.Text != nil {
			r.Text = new(*r.Text)
		}
		if r.Mainline != nil {
			r.Mainline = new(*r.Mainline)
		}
		if r.Withdraw != nil {
			r.Withdraw = new(*r.Withdraw)
		}
		r.PreviewSHA256 = f.examine(t, base).SHA256
		change(&r)
		before := len(f.log(t))
		_, e := Decide(f.Dispatcher, r)
		if !errors.Is(e, branch.ErrConflict) || len(f.log(t)) != before {
			t.Errorf("%s: %v", name, e)
		}
		var stale *Stale
		if errors.As(e, &stale) && (stale.Preview == nil || stale.Preview.SHA256 == r.PreviewSHA256) {
			t.Errorf("%s: no new preview", name)
		} else if stale == nil && !errors.Is(e, branch.ErrInvalid) {
			t.Errorf("%s: %v", name, e)
		}
	}
	for name, change := range map[string]func(*Request){
		"source start":   func(r *Request) { r.Text.SourceStart, r.Text.SourceEnd = 1, 2 },
		"source end":     func(r *Request) { r.Text.SourceEnd = 2 },
		"source version": func(r *Request) { r.Text.SourceVersion = 2 },
		"target start":   func(r *Request) { r.Text.TargetStart, r.Text.TargetEnd = 3, 4 },
		"target end":     func(r *Request) { r.Text.TargetEnd = 2 },
		"operation":      func(r *Request) { r.Text.Op = "insert" },
		"reason":         func(r *Request) { r.Reason += "。" },
		"evidence":       func(r *Request) { r.Evidence = []record.Ref{note} },
		"decider":        func(r *Request) { r.By = "somebody" },
	} {
		check(name, text, change)
	}
	insert := f.passage("insert", 1, [2]int{0, 1}, [2]int{1, 1})
	check("insert to replace", insert, func(r *Request) { r.Text.Op = "replace" })
	check("scope", line, func(r *Request) { r.Mainline.Scope = "只用估计" })
	check("run", line, func(r *Request) { r.Mainline.Run = f.base })
	first := f.decide(t, line)
	check("point", f.withdrawal(f.decide(t, f.choice(f.base, 2)).ID, 1), func(r *Request) { r.Withdraw.FromPoint = new(2) })
	check("target decision", f.withdrawal(first.ID, 1), func(r *Request) { r.Withdraw.TargetDecision = f.log(t)[1].ID })
	// Any other decision in force changes what is confirmed.
	r := f.withdrawal(first.ID, 1)
	r.PreviewSHA256 = f.examine(t, r).SHA256
	f.decide(t, f.deferral(f.propose(t, f.base, "group", restore)))
	var stale *Stale
	if _, e := Decide(f.Dispatcher, r); !errors.As(e, &stale) || len(stale.Preview.Versions.Decisions) != 3 {
		t.Fatal(e)
	}
}
