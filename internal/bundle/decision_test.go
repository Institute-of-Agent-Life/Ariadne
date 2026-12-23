package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// desk decides about one study as the researcher does.
type desk struct {
	*branch.Dispatcher
	study decisions.Study
	n     int
}

func openDesk(t *testing.T, runs, work string, s Study) *desk {
	t.Helper()
	d, e := branch.Open(runs, work)
	t04.Must(t, e)
	t.Cleanup(func() { d.Close() })
	return &desk{Dispatcher: d, study: decisions.Study(s)}
}

// ask previews a decision and returns the request that confirms it.
func (d *desk) ask(t *testing.T, kind string, edit func(*decision.Request)) decision.Request {
	t.Helper()
	d.n++
	r := decision.Request{RequestID: fmt.Sprintf("decide-%s-%d", Study(d.study).Key(), d.n), Study: d.study, Kind: kind, By: "tester", Reason: "合成理由"}
	edit(&r)
	p, e := decision.Examine(d.Dispatcher, r)
	t04.Must(t, e)
	r.PreviewSHA256 = p.SHA256
	return r
}

func (d *desk) decide(t *testing.T, kind string, edit func(*decision.Request)) *decisions.Decision {
	t.Helper()
	x, e := decision.Decide(d.Dispatcher, d.ask(t, kind, edit))
	t04.Must(t, e)
	return x
}

func choice(run string, base int, evidence ...decisions.Ref) func(*decision.Request) {
	return func(r *decision.Request) {
		r.Mainline, r.Evidence = &decisions.Choice{Run: run, Scope: "all", BaseVersion: base}, evidence
	}
}

func deferral(proposal string, evidence ...decisions.Ref) func(*decision.Request) {
	return func(r *decision.Request) {
		r.Hold, r.Evidence = &decision.Hold{Proposal: proposal, ReopenCondition: "有新的合成證據", Impact: decisions.Impact{Scope: "proposal", ID: proposal}}, evidence
	}
}

func withdrawal(x *decisions.Decision, point ...int) func(*decision.Request) {
	return func(r *decision.Request) {
		r.Withdraw = &decision.Withdraw{TargetDecision: x.ID}
		if point != nil {
			r.Withdraw.FromPoint = &point[0]
		}
	}
}

// log reads the decisions of a workspace.
func log(t *testing.T, work string) (decisions.Log, error) {
	t.Helper()
	r, e := os.OpenRoot(work)
	t04.Must(t, e)
	defer r.Close()
	return decisions.All(r)
}

// decided opens a handoff and returns the decisions in it, which must be whole.
func decided(t *testing.T, file string) (out []string) {
	t.Helper()
	target := t.TempDir() + "/received"
	_, e := Open(file, target)
	t04.Must(t, e)
	all, e := log(t, target+"/workspace")
	t04.Must(t, e)
	for _, x := range all {
		out = append(out, x.ID)
	}
	return out
}

// visit leaves the records of one session: what was opened, a draft that was not
// finished, and how far the log of the workspace had come.
func (d *desk) visit(t *testing.T, work, run string, seq int64) {
	t.Helper()
	x, e := d.Facts(run)
	t04.Must(t, e)
	at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256}}
	at.Context = lineage.Context{Study: d.study.ID, Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}
	view := session.Viewport{Map: "tree", Zoom: 1}
	s := session.Store{Workspace: work, Study: d.study.ID}
	_, e = s.Append(session.Event{Actor: "researcher", Type: "view", RequestID: "view", Pos: &session.Position{Place: at, Viewport: view, Filters: map[string]json.RawMessage{}}})
	t04.Must(t, e)
	draft := session.Editor{Surface: "note", Target: json.RawMessage("{}"), Fields: map[string]json.RawMessage{"text": json.RawMessage(`"草稿"`)}, Focus: session.Focus{Field: "text", Direction: "none"}}
	_, _, e = s.WriteBreakpoint(session.Write{BPID: "draft", RequestID: "draft", Breakpoint: session.Breakpoint{Kind: "edit", Place: at, Viewport: view, Editor: draft, Anchors: []session.Anchor{}, EventsSeq: seq}})
	t04.Must(t, e)
	_, e = s.Append(session.Event{Actor: "researcher", Type: "leave", RequestID: "leave", EventsSeq: &seq})
	t04.Must(t, e)
}

// evidenceTest follows every record that a decision names, and every decision
// that another one names.
func evidenceTest(t *testing.T, f *study.Fixture, q Request) {
	start := copyWork(t, f)
	other := openDesk(t, f.Runs, start, Study{"t01", true}).decide(t, decisions.Reject, deferral(f.Other))
	own := openDesk(t, f.Runs, start, q.Study).decide(t, decisions.Reject, deferral(f.Proposal, decisions.Ref{Kind: "run", ID: f.Derived}))
	_, e := Preview(f.Runs, start, q)
	t04.Must(t, e)
	paths := func(list ...*decisions.Decision) (out []string) {
		for _, x := range list {
			out = append(out, "workspace/"+decisions.Path(x.ID), "workspace/decisions/intents/"+x.RequestID+".json", "workspace/"+decisions.IndexFile("decision", x.RequestID))
		}
		return out
	}
	for name, ref := range map[string]decisions.Ref{
		"run": {Kind: "run", ID: f.IDs["t01"]}, "twin": {Kind: "run", ID: f.IDs["twin"]}, "proposal": {Kind: "proposal", ID: f.Other}, "preview": {Kind: "preview", ID: f.Twin, Version: 1},
		"selection": {Kind: "selection", ID: selectionOf(t, start, f.Other)}, "job": {Kind: "job", ID: jobs.ID("exec-" + f.Other)}, "decision": {Kind: "decision", ID: other.ID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := t.TempDir()
			t04.Copy(t, w, start)
			d := openDesk(t, f.Runs, w, q.Study)
			d.n = 1
			x := d.decide(t, decisions.Defer, deferral(f.Proposal, ref))
			undone := d.decide(t, decisions.Withdraw, withdrawal(x))
			_, e := Preview(f.Runs, w, q)
			for _, p := range paths(x, undone) {
				refused(t, e, Shared, p)
			}
			q := q
			q.Settings.ExcludeShared = true
			file, a := emit(t, f.Runs, w, q, "own")
			for p, data := range a.members {
				for _, mark := range []string{ref.ID, x.ID, undone.ID} {
					if strings.Contains(p, mark) || bytes.Contains(data, []byte(mark)) {
						t.Fatal(mark, "in", p)
					}
				}
			}
			if got := decided(t, file); !slices.Equal(got, []string{own.ID}) {
				t.Fatal(got)
			}
		})
	}
	t.Run("lost", func(t *testing.T) {
		t.Parallel()
		w := t.TempDir()
		t04.Copy(t, w, start)
		t04.Write(t, w+"/comparisons/draft.json", f.Sequence)
		d := openDesk(t, f.Runs, w, q.Study)
		d.n = 1
		x := d.decide(t, decisions.Defer, deferral(f.Proposal, decisions.Ref{Kind: "comparison", ID: "draft"}))
		_, e := Preview(f.Runs, w, q)
		t04.Must(t, e)
		t04.Must(t, os.Remove(w+"/comparisons/draft.json"))
		_, e = Preview(f.Runs, w, q)
		for _, p := range paths(x) {
			refused(t, e, Unclassified, p)
		}
	})
}

// sessionsTest takes the records of a session along as they are.
func sessionsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	seq := int64(bytes.Count(t04.Read(t, w+"/events.jsonl"), []byte("\n")))
	openDesk(t, f.Runs, w, q.Study).visit(t, w, f.Derived, seq)
	dir := "sessions/" + q.Study.ID + "/"
	_, a := emit(t, f.Runs, w, q, "sessions")
	for _, name := range []string{"activity.jsonl", "breakpoints/draft/v1.json"} {
		p := "workspace/" + dir + name
		if a.members[p] == nil || !bytes.Equal(a.members[p], t04.Read(t, w+"/"+dir+name)) || !slices.ContainsFunc(a.m.Items, func(it Item) bool { return it.Path == p && it.Class == Session }) {
			t.Fatal("changed", p)
		}
	}
	var idx EventIndex
	t04.Must(t, json.Unmarshal(a.members[journalIndex], &idx))
	if idx.Cursor(seq) != seq || len(idx.After(seq)) != 0 {
		t.Fatal("the session points elsewhere", seq, idx)
	}
	log := w + "/" + dir + "activity.jsonl"
	whole := t04.Read(t, log)
	view, leave, _ := bytes.Cut(whole, []byte("\n"))
	for _, tc := range []struct {
		text []byte
		ok   bool
	}{
		{whole, true}, {slices.Concat(view, []byte("\n\n"), leave), true}, {view[:len(view)-1], false},
		{bytes.Replace(whole, []byte(`,"at"`), []byte(",\n\"at\""), 1), false}, {slices.Concat(view, []byte(" "), leave), false},
	} {
		t04.Write(t, log, tc.text)
		if _, e := Preview(f.Runs, w, q); tc.ok {
			t04.Must(t, e)
		} else {
			refused(t, e, Unclassified, "workspace/"+dir+"activity.jsonl")
		}
	}
}

// twinsTest decides in a real study and in a synthetic one of the same id. Each
// takes its own mainline along, and nothing of the other.
func twinsTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	real := Study{q.Study.ID, false}
	both := []Study{q.Study, real}
	runs, desks := map[Study]string{q.Study: f.Derived, real: f.TwinDerived}, map[Study]*desk{}
	made := map[Study][]*decisions.Decision{}
	for _, s := range both {
		desks[s] = openDesk(t, f.Runs, w, s)
	}
	for _, s := range both {
		made[s] = append(made[s], desks[s].decide(t, decisions.Mainline, choice(runs[s], 0)))
	}
	for _, s := range both {
		made[s] = append(made[s], desks[s].decide(t, decisions.Withdraw, withdrawal(made[s][0], 1)))
	}
	for i, s := range both {
		other := both[1-i]
		marks := []string{path.Dir(decisions.MainlineFile(decisions.Study(other), 1)), runs[other], made[other][0].ID, made[other][1].ID, made[other][0].RequestID, made[other][1].RequestID}
		apart := func(a *archive) {
			t.Helper()
			for p, data := range a.members {
				for _, mark := range marks {
					if strings.Contains(p, mark) || bytes.Contains(data, []byte(mark)) {
						t.Fatal(s.Key(), "takes", mark, "along in", p)
					}
				}
			}
			for _, it := range a.m.Items {
				if strings.Contains(it.Path, marks[0]) {
					t.Fatal(s.Key(), "lists", it.Path)
				}
			}
		}
		q := q
		q.Study = s
		file, a := emit(t, f.Runs, w, q, "handoff-"+s.Key())
		apart(a)
		if got := decided(t, file); !slices.Equal(got, []string{made[s][0].ID, made[s][1].ID}) {
			t.Fatal(s.Key(), got)
		}
		for n := range 3 {
			p := "workspace/" + decisions.MainlineFile(decisions.Study(s), n+1)
			if a.members[p] == nil {
				t.Fatal("missing", p)
			}
		}
		q = sharing(0)
		q.Study = s
		_, a = emit(t, f.Runs, w, q, "share-"+s.Key())
		apart(a)
		var doc struct{ Decisions []struct{ Kind, At string } }
		t04.Must(t, json.Unmarshal(a.members["workspace/study.json"], &doc))
		var told []string
		for _, x := range doc.Decisions {
			told = append(told, x.Kind+x.At)
		}
		want := []string{decisions.Mainline + made[s][0].At, decisions.Withdraw + made[s][1].At}
		slices.Sort(want)
		if slices.Sort(told); !slices.Equal(told, want) {
			t.Fatal(s.Key(), told)
		}
	}
	// The mainline of the other study is a record like any other.
	line := decisions.Ref{Kind: "mainline", File: decisions.MainlineFile(decisions.Study(real), 1), Version: 1}
	x := desks[q.Study].decide(t, decisions.Mainline, choice(runs[q.Study], 3, line))
	_, e := Preview(f.Runs, w, q)
	refused(t, e, Shared, "workspace/"+decisions.Path(x.ID))
	// Neither is a file taken along, nor left out in silence, whose path does not
	// tell which of the two it belongs to.
	w = copyWork(t, f)
	openDesk(t, f.Runs, w, q.Study).decide(t, decisions.Mainline, choice(f.Derived, 0))
	old := "mainline/" + q.Study.ID + "/v1.json"
	t04.Copy(t, w+"/"+path.Dir(old), w+"/"+path.Dir(decisions.MainlineFile(decisions.Study(q.Study), 1)))
	_, e = Preview(f.Runs, w, q)
	refused(t, e, Unclassified, "workspace/"+old)
}

// restrictedTest looks for words that only a decision holds.
func restrictedTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	d := openDesk(t, f.Runs, w, q.Study)
	now, _, e := decision.Mainlines(d.Dispatcher, d.study)
	t04.Must(t, e)
	const mine, taken, condition = "甲乙丙丁戊己", "子丑寅卯辰巳", "只在重開條件裡的句子"
	source, target := decisions.NoteKey{Branch: "aside", Node: "idea"}, decisions.NoteKey{Branch: now.Branch, Node: "idea"}
	save := func(k decisions.NoteKey, base int, text string) {
		t.Helper()
		_, e := notes.Save(w, notes.Write{Key: notes.Key{Study: q.Study.ID, Branch: k.Branch, Node: k.Node}, BaseVersion: base, Note: notes.Note{Text: text, RequestID: fmt.Sprint("note-", k.Branch, base)}})
		t04.Must(t, e)
	}
	save(target, 0, mine)
	save(source, 0, taken)
	x := d.decide(t, decisions.AdoptText, func(r *decision.Request) {
		r.Text = &decisions.Text{SourceNote: source, SourceVersion: 1, SourceEnd: 6, TargetNote: target, TargetBaseVersion: 1, Op: "insert"}
	})
	save(target, 2, taken) // the researcher takes the old text out
	x = d.decide(t, decisions.Withdraw, withdrawal(x, 1))
	if n := x.Withdraw.NotCarried; len(n) != 2 || n[0].Edit.Added != taken || n[1].Edit.Removed != mine {
		t.Fatalf("%+v", n)
	}
	d.decide(t, decisions.Defer, func(r *decision.Request) { deferral(f.Proposal)(r); r.Hold.ReopenCondition = condition })
	for _, word := range []string{"合法 0 1", mine, taken, condition} {
		q := sharing(0)
		q.Question = "關於" + word
		_, e := Preview(f.Runs, w, q)
		if word == "合法 0 1" {
			t04.Must(t, e)
		} else {
			refused(t, e, Restricted, "text")
		}
	}
}
