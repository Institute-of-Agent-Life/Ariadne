package decision

import (
	"errors"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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
	if _, e := notes.Read(f.work, notes.Key{Study: refs.Study(study), Branch: "base", Node: "rule"}, 0); e == nil {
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

// The process that adopts a passage is killed once the note is written, and then
// the intent is lost. Whoever takes the lock first, nobody takes the note for an
// ordinary one or goes on without the decision.
func TestLostPassage(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁", 0)
	f.save(t, "base", "idea", "一二三", 0)
	p := f.propose(t, f.base, "group", restore)
	r := f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0})
	r.PreviewSHA256 = f.examine(t, r).SHA256
	whole, key := f.work, notes.Key{Study: refs.Study(study), Branch: "base", Node: "idea"}
	for _, first := range []string{"a reader", "a writer", "the same request"} {
		for _, lost := range []bool{false, true} {
			f.work = t.TempDir()
			must(t, os.CopyFS(f.work, os.DirFS(whole)))
			f.open(t)
			cut := f.start(t, order{Op: "decide", Request: r, Kill: "decision-output"})
			if line := cut.says(t); line != "" {
				t.Fatal(line)
			}
			cut.Wait()
			if lost {
				must(t, os.Remove(f.work+"/decisions/intents/"+r.RequestID+".json"))
			}
			before := files(t, f.work+"/decisions", f.work+"/notes", f.work+"/http-requests")
			var e error
			switch first {
			case "a reader":
				_, e = notes.Read(f.work, key, 0)
			case "a writer":
				_, e = notes.Save(f.work, notes.Write{Key: key, BaseVersion: 2, Note: notes.Note{Text: "续写", RequestID: "edit"}})
			}
			if first != "the same request" && errors.Is(e, record.ErrDamaged) != lost {
				t.Error(first, lost, e)
			}
			if x, e := Decide(f.Dispatcher, r); errors.Is(e, record.ErrDamaged) != lost || (x == nil) != lost {
				t.Error(first, lost, "sent again", x, e)
			}
			if _, e = f.Preview(p.ID); errors.Is(e, jobs.ErrUnverified) != lost || !lost && e != nil {
				t.Error(first, lost, "new work", e)
			}
			if after := files(t, f.work+"/decisions", f.work+"/notes", f.work+"/http-requests"); lost && !maps.Equal(before, after) {
				t.Error(first, "the evidence was changed", len(before), len(after))
			}
		}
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
	note := record.Ref{Kind: "note", File: "notes/t01@synthetic/user/idea/v1.json", Version: 1}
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

// An adopted passage is found by where it was put, not by what it says.
func TestTextPlaces(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙丙丁", 0)
	f.save(t, "base", "idea", "一甲二", 0)
	check := func(text string, at [2]int, overlaps, review []string) {
		t.Helper()
		if got := f.note(t, "base", "idea", 0); got != text {
			t.Fatal(got)
		}
		op := "replace"
		if at[0] == at[1] {
			op = "insert"
		}
		latest, e := notes.Read(f.work, notes.Key{Study: refs.Study(study), Branch: "base", Node: "idea"}, 0)
		must(t, e)
		p := f.examine(t, f.passage(op, latest.Version, [2]int{3, 4}, at)).Passage
		if !slices.Equal(p.Overlaps, append([]string{}, overlaps...)) || !slices.Equal(p.Review, append([]string{}, review...)) {
			t.Errorf("%s %v: overlaps %v, review %v", text, at, p.Overlaps, p.Review)
		}
	}
	a := f.decide(t, f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0})).ID
	check("甲一甲二", [2]int{0, 1}, []string{a}, nil)
	check("甲一甲二", [2]int{2, 3}, nil, nil) // the same character, but not the adopted one
	check("甲一甲二", [2]int{1, 1}, nil, nil)
	b := f.decide(t, f.passage("insert", 2, [2]int{0, 1}, [2]int{4, 4})).ID
	check("甲一甲二甲", [2]int{0, 1}, []string{a}, nil)
	check("甲一甲二甲", [2]int{4, 5}, []string{b}, nil)
	f.save(t, "base", "idea", "〇〇甲一甲二甲", 3)
	check("〇〇甲一甲二甲", [2]int{0, 2}, nil, nil)
	check("〇〇甲一甲二甲", [2]int{2, 3}, []string{a}, nil)
	check("〇〇甲一甲二甲", [2]int{1, 7}, []string{a, b}, nil)
	c := f.decide(t, f.passage("insert", 4, [2]int{1, 4}, [2]int{0, 0})).ID
	check("乙丙丁〇〇甲一甲二甲", [2]int{1, 1}, []string{c}, nil)
	f.save(t, "base", "idea", "乙丙新丁〇〇甲一甲二甲", 5)
	check("乙丙新丁〇〇甲一甲二甲", [2]int{0, 1}, nil, []string{c})
	check("乙丙新丁〇〇甲一甲二甲", [2]int{6, 7}, []string{a}, []string{c})
	f.save(t, "base", "idea", "丁〇〇甲一甲二甲", 6)
	check("丁〇〇甲一甲二甲", [2]int{7, 8}, []string{b}, []string{c})
	// The passage is taken back, and the same words are written again by hand.
	f.decide(t, f.withdrawal(c, 4))
	check("〇〇甲一甲二甲", [2]int{2, 3}, []string{a}, nil)
	f.save(t, "base", "idea", "乙丙丁〇〇甲一甲二甲", 8)
	check("乙丙丁〇〇甲一甲二甲", [2]int{0, 3}, nil, nil)
	check("乙丙丁〇〇甲一甲二甲", [2]int{5, 6}, []string{a}, nil)
	// Nobody can tell which of two equal characters was the adopted one.
	f.save(t, "base", "idea", "乙丙丁〇〇甲甲一甲二甲", 9)
	check("乙丙丁〇〇甲甲一甲二甲", [2]int{0, 1}, nil, []string{a})
}

func TestFollow(t *testing.T) {
	edited := place{edited: true}
	for name, c := range map[string]struct {
		before, after string
		from, to      place
	}{
		"nothing":            {"一甲二", "一甲二", place{1, 2, false}, place{1, 2, false}},
		"before":             {"一甲二", "零一甲二", place{1, 2, false}, place{2, 3, false}},
		"right before":       {"一甲二", "一新甲二", place{1, 2, false}, place{2, 3, false}},
		"right after":        {"一甲二", "一甲新二", place{1, 2, false}, place{1, 2, false}},
		"after":              {"一甲二", "一甲二三", place{1, 2, false}, place{1, 2, false}},
		"inside":             {"一甲乙二", "一甲新乙二", place{1, 3, false}, edited},
		"partly gone":        {"一甲乙二", "一甲二", place{1, 3, false}, edited},
		"gone":               {"一甲乙二", "一二", place{1, 3, false}, edited},
		"gone before":        {"零一甲二", "一甲二", place{2, 3, false}, place{1, 2, false}},
		"replaced before":    {"一甲二", "三四五甲二", place{1, 2, false}, place{3, 4, false}},
		"replaced across":    {"一甲二", "三四二", place{1, 2, false}, edited},
		"on both sides":      {"一甲二", "零甲三", place{1, 2, false}, edited},
		"either of two":      {"甲乙", "甲甲乙", place{0, 1, false}, edited},
		"one of two is gone": {"甲甲乙", "甲乙", place{0, 1, false}, edited},
		"repeated before":    {"一一甲", "一一一甲", place{2, 3, false}, place{3, 4, false}},
		"repeated after":     {"甲一一", "甲一一一", place{0, 1, false}, place{0, 1, false}},
		"was edited":         {"一甲二", "一甲二三", edited, edited},
	} {
		if got := c.from.follow(c.before, c.after); got != c.to {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// What a preview was computed from is part of it, also if nothing that it shows
// would be different.
func TestUnseenChange(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.channel(t)
	s := calls(f.Dispatcher)
	for _, id := range []string{"task", "ended", "busy"} {
		must(t, s.Locked(func() error {
			return s.Task(jobs.Task{ID: id, Study: "t01", Synthetic: jobs.Synthetic, Branch: "elsewhere", Channel: "synthetic"})
		}))
	}
	f.save(t, "base", "idea", "初稿", 0)
	call := f.start(t, order{Op: "call", Task: "task", Run: branch.Request{RequestID: "evidence"}})
	call.ready(t)
	busy := f.start(t, order{Op: "call", Task: "busy", Run: branch.Request{RequestID: "busy-before"}})
	busy.ready(t)
	left, next := f.result(t, f.base, "group", restore) // from the branch that is the mainline
	var queued *process
	p := f.propose(t, f.base, "batch", global)
	_, e := f.Preview(p.ID)
	must(t, e)
	cite := func(ref record.Ref) Request {
		r := f.choice(f.user, 0)
		r.Evidence = []record.Ref{ref}
		return r
	}
	n := 1
	for name, c := range map[string]struct {
		r      Request
		change func()
	}{
		// The mainline of now and the one to come are the same run.
		"a note of the mainline": {f.choice(f.base, 0), func() { f.save(t, "base", "idea", "续写", n); n++ }},
		"a newer preview":        {f.deferral(p), func() { _, e := f.Preview(p.ID); must(t, e) }},
		"a job": {cite(record.Ref{Kind: "job", ID: jobs.ID("evidence"), State: "forged"}), func() {
			call.proceed(t)
			if line := call.says(t); line != "done" {
				t.Fatal(line)
			}
		}},
		"a task": {cite(record.Ref{Kind: "task", ID: "ended"}), func() {
			must(t, s.Locked(func() error { return s.CreateLocked("tasks/ended/stopped.json", map[string]string{"at": "now"}) }))
		}},
		"other work of a task that goes on": {cite(record.Ref{Kind: "task", ID: "busy"}), func() {
			busy.proceed(t)
			if line := busy.says(t); line != "done" {
				t.Fatal(line)
			}
			busy = f.start(t, order{Op: "call", Task: "busy", Run: branch.Request{RequestID: "busy-after"}})
			busy.ready(t)
		}},
		"work on the branch that is left": {f.choice(f.user, 0), func() {
			queued = f.start(t, order{Op: "preview", Stage: "before-lock", Run: branch.Request{RequestID: "queued", Proposal: left.ID}})
			queued.ready(t)
		}},
	} {
		v := f.examine(t, c.r)
		if again := f.examine(t, c.r); again.SHA256 != v.SHA256 {
			t.Fatal(name, "is not stable")
		}
		if len(c.r.Evidence) > 0 && (v.Content.Evidence[0].State == "" || v.Content.Evidence[0].State == "forged" || v.Content.Evidence[0].SHA256 != "") {
			t.Fatalf("%s %+v", name, v.Content.Evidence)
		}
		c.change()
		c.r.PreviewSHA256 = v.SHA256
		var stale *Stale
		if _, e := Decide(f.Dispatcher, c.r); !errors.As(e, &stale) || stale.Preview.SHA256 == v.SHA256 {
			t.Error(name, e)
		}
	}
	if _, e = os.Stat(f.work + "/mainline"); !errors.Is(e, os.ErrNotExist) || len(f.log(t)) != 0 {
		t.Fatal("something was decided", e)
	}
	seen := f.examine(t, cite(record.Ref{Kind: "task", ID: "busy"}))
	if w := seen.Versions.Working; len(w) != 1 || w[0] != (record.Ref{Kind: "job", ID: jobs.ID("busy-after"), State: "started"}) || seen.Content.Evidence[0].State != "running" {
		t.Fatalf("%+v", w)
	}
	if len(seen.Work) != 1 || seen.Work[0].Job != jobs.ID("queued") || seen.Work[0].Effect != "continue" {
		t.Fatalf("%+v", seen.Work)
	}
	// Work from the one branch that leads to the other is listed once.
	if both := f.examine(t, f.choice(next, 0)); len(both.Work) != 1 || both.Work[0].Job != jobs.ID("queued") {
		t.Fatalf("%+v", both.Work)
	}
	for _, child := range []*process{busy, queued} {
		child.proceed(t)
		if line := child.says(t); line != "done" {
			t.Fatal(line)
		}
	}
	if seen = f.examine(t, f.choice(f.user, 0)); len(seen.Work) != 0 || seen.Versions.Working != nil {
		t.Fatalf("%+v", seen)
	}
	v := seen.Versions
	if v.Notes["idea"] != n || v.Next.Run != f.user || len(v.Next.Notes) != 0 || len(v.Next.RunSHA256) != 64 {
		t.Fatalf("%+v", v)
	}
	if v = f.examine(t, f.deferral(p)).Versions; len(v.Previews) != 1 || v.Previews[0].Version != 2 || len(v.Previews[0].SHA256) != 64 || v.Next != nil {
		t.Fatalf("%+v", v)
	}
}
