package bundle

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// standing is what is in force in a study, as its readers tell it. Each entry
// says in which files it lies.
type standing struct {
	withdrawn map[string]string // decision to the one that ended it, or nothing
	holds     []string
	adopted   map[string]bool // whether it is in force
	mainline  decision.Mainline
	chosen    []decision.Mainline
	notes     map[string][]notes.Version
	drafts    map[string][]session.Version
}

// stands reads a workspace the way that the desk does.
func stands(t *testing.T, runs, work string, s Study) (out standing) {
	t.Helper()
	own := decisions.Study(s)
	d := openDesk(t, runs, work, s)
	all, e := log(t, work)
	t04.Must(t, e)
	out.withdrawn, out.adopted, out.notes, out.drafts = map[string]string{}, map[string]bool{}, map[string][]notes.Version{}, map[string][]session.Version{}
	for _, x := range all.Of(own) {
		out.withdrawn[decisions.Path(x.ID)] = all.WithdrawnBy(x.ID)
	}
	for _, x := range all.Of(own).Holds() {
		out.holds = append(out.holds, x.ID)
	}
	adoptions, e := d.AdoptionHistory()
	t04.Must(t, e)
	for _, a := range adoptions {
		if a.Study == own.ID && a.Synthetic == own.Synthetic {
			out.adopted["adoptions/"+a.ID+".json"] = a.Effective()
		}
	}
	out.mainline, out.chosen, e = decision.Mainlines(d.Dispatcher, own)
	t04.Must(t, e)
	r, e := os.OpenRoot(work)
	t04.Must(t, e)
	defer r.Close()
	first, e := filepath.Glob(work + "/notes/" + refs.Study(s).Dir() + "/*/*/v1.json")
	t04.Must(t, e)
	for _, p := range first {
		p = strings.TrimPrefix(p, work+"/")
		at := strings.Split(p, "/")
		vs, e := notes.HistoryLocked(r, notes.Key{Study: refs.Study(s), Branch: at[2], Node: at[3]})
		t04.Must(t, e)
		out.notes[p] = vs
	}
	store := session.Store{Workspace: work, Study: refs.Study(s)}
	drafts, e := store.ListBreakpoints()
	t04.Must(t, e)
	_, e = store.ReadState()
	t04.Must(t, e)
	for _, last := range drafts {
		var vs []session.Version
		for n := range last.Version {
			v, e := store.ReadBreakpoint(last.BPID, n+1)
			t04.Must(t, e)
			vs = append(vs, *v)
		}
		out.drafts["sessions/"+refs.Study(s).Dir()+"/breakpoints/"+last.BPID+"/v1.json"] = vs
	}
	return out
}

// handed exports a study, opens the package and compares what both sides find in
// force. What the recipient lacks has to be listed as withheld for a reason. The
// original files are not where the package says while it is read.
func handed(t *testing.T, runs, work string, q Request, id string) (sent, got standing, a *archive) {
	t.Helper()
	file, a := emit(t, runs, work, q, id)
	target := t.TempDir() + "/received"
	_, e := Open(file, target)
	t04.Must(t, e)
	sent, got = stands(t, runs, work, q.Study), stands(t, target+"/runs", target+"/workspace", q.Study)
	kept := map[string]bool{}
	agree(t, a, kept, sent.withdrawn, got.withdrawn)
	agree(t, a, kept, sent.adopted, got.adopted)
	agree(t, a, kept, sent.notes, got.notes)
	agree(t, a, kept, sent.drafts, got.drafts)
	holds := slices.DeleteFunc(slices.Clone(sent.holds), func(id string) bool { return !kept[decisions.Path(id)] })
	if !slices.Equal(holds, got.holds) {
		t.Fatal("holds", got.holds, "not", holds)
	}
	if !reflect.DeepEqual(sent.chosen, got.chosen) {
		t.Fatalf("mainlines %+v, not %+v", got.chosen, sent.chosen)
	}
	here, there := sent.mainline, got.mainline
	here.Reason, there.Reason = "", ""
	if !reflect.DeepEqual(here, there) {
		t.Fatalf("mainline %+v, not %+v", there, here)
	}
	resolved(t, q.Study, there, got.notes)
	return sent, got, a
}

// resolved looks up every note that a mainline names.
func resolved(t *testing.T, s Study, m decision.Mainline, have map[string][]notes.Version) {
	t.Helper()
	for node, n := range m.Notes {
		if vs := have[decisions.NoteFile(decisions.Study(s), m.Branch, node, 1)]; len(vs) < n {
			t.Fatalf("the mainline names version %d of %s, and there are %d", n, node, len(vs))
		}
	}
}

func agree[T any](t *testing.T, a *archive, kept map[string]bool, sent, got map[string]T) {
	t.Helper()
	for p, want := range sent {
		if x, there := got[p]; there {
			kept[p] = true
			if !reflect.DeepEqual(x, want) {
				t.Fatalf("%s is %+v, not %+v", p, x, want)
			}
		} else if !slices.ContainsFunc(a.m.Items, func(it Item) bool { return it.Path == "workspace/"+p && it.Decision == Withhold && it.Reason != "" }) {
			t.Fatal(p, "is gone without a word")
		}
	}
	for p := range got {
		if _, there := sent[p]; !there {
			t.Fatal(p, "is new")
		}
	}
}

func withheldPaths(a *archive) (out []string) {
	for _, it := range a.m.Items {
		if it.Decision == Withhold {
			out = append(out, it.Path)
		}
	}
	return out
}

func parts(x *decisions.Decision) []string {
	return []string{"workspace/" + decisions.Path(x.ID), "workspace/decisions/intents/" + x.RequestID + ".json", "workspace/" + decisions.IndexFile("decision", x.RequestID)}
}

// chainedTest keeps back one part of what belongs together. The rest goes with it,
// so that nothing is in force for the recipient that is not for the sender.
func chainedTest(t *testing.T, f *study.Fixture, q Request) {
	q.Settings.ExcludeShared = true
	twin := decisions.Ref{Kind: "run", ID: f.IDs["twin"]}
	cite := func(edit func(*decision.Request), evidence ...decisions.Ref) func(*decision.Request) {
		return func(r *decision.Request) { edit(r); r.Evidence = evidence }
	}
	exception := func(r *decision.Request) { r.Exception = &decisions.Exception{Proposal: f.Proposal, Run: f.Derived} }
	for name, evidence := range map[string][]decisions.Ref{"own": nil, "shared": {twin}} {
		t.Run("withdrawal-"+name, func(t *testing.T) {
			t.Parallel()
			w := copyWork(t, f)
			d := openDesk(t, f.Runs, w, q.Study)
			first := d.decide(t, decisions.Defer, deferral(f.Proposal))
			undone := d.decide(t, decisions.Withdraw, cite(withdrawal(first), evidence...))
			last := d.decide(t, decisions.Reject, deferral(f.Proposal))
			_, got, a := handed(t, f.Runs, w, q, "handed")
			if want := []string{last.ID}; !slices.Equal(got.holds, want) {
				t.Fatal(got.holds)
			}
			gone := withheldPaths(a)
			for _, p := range slices.Concat(parts(first), parts(undone)) {
				if slices.Contains(gone, p) != (evidence != nil) {
					t.Error(p, gone)
				}
			}
			// The share says when something was decided, so it leaves out both too.
			share := sharing(0)
			share.Study, share.Settings.ExcludeShared = q.Study, true
			_, a = emit(t, f.Runs, w, share, "share")
			var doc struct{ Decisions []struct{ Kind string } }
			t04.Must(t, json.Unmarshal(a.members["workspace/study.json"], &doc))
			if want := 3 - 2*len(evidence); len(doc.Decisions) != want {
				t.Error(doc.Decisions)
			}
		})
		t.Run("adoption-"+name, func(t *testing.T) {
			t.Parallel()
			w := copyWork(t, f)
			d := openDesk(t, f.Runs, w, q.Study)
			x := d.decide(t, decisions.AdoptException, cite(exception, evidence...))
			sent, got, a := handed(t, f.Runs, w, q, "handed")
			if len(sent.adopted) != 1 || len(got.adopted) != 1-len(evidence) {
				t.Fatal(sent.adopted, got.adopted)
			}
			if out := "workspace/adoptions/" + x.Output("adoption").ID + ".json"; slices.Contains(withheldPaths(a), out) != (evidence != nil) {
				t.Fatal(out)
			}
		})
		t.Run("text-"+name, func(t *testing.T) {
			t.Parallel()
			w := copyWork(t, f)
			d := openDesk(t, f.Runs, w, q.Study)
			now, _, e := decision.Mainlines(d.Dispatcher, d.study)
			t04.Must(t, e)
			d.note(t, w, "node", "合成笔记")
			_, e = notes.Save(w, notes.Write{Key: notes.Key{Study: refs.Study(q.Study), Branch: "aside", Node: "node"}, Note: notes.Note{Text: "另一条笔记", RequestID: "aside"}})
			t04.Must(t, e)
			d.decide(t, decisions.AdoptText, cite(func(r *decision.Request) {
				r.Text = &decisions.Text{SourceNote: decisions.NoteKey{Branch: "aside", Node: "node"}, SourceVersion: 1, SourceStart: 0, SourceEnd: 2, TargetNote: decisions.NoteKey{Branch: now.Branch, Node: "node"}, TargetBaseVersion: 1, Op: "insert"}
			}, evidence...))
			if evidence == nil {
				if sent, got, _ := handed(t, f.Runs, w, q, "handed"); len(sent.notes) != 2 || len(got.notes) != 2 {
					t.Fatal(sent.notes, got.notes)
				}
				return
			}
			// The passage would be there without the decision that took it over. The
			// note stays behind with it, and what applies cannot be read without it.
			_, e = Preview(f.Runs, w, q)
			want := []string{"workspace/" + decisions.NoteFile(d.study, now.Branch, "node", 2)}
			if why := refused(t, e, Interrupted, want[0]); !slices.Equal(why.Paths, want) {
				t.Error(why.Paths)
			}
			_, e = Export(f.Runs, w, ExportRequest{q, "handed", strings.Repeat("0", 64)})
			refused(t, e, Interrupted, want[0])
			share := sharing(0)
			share.Study, share.Settings.ExcludeShared = q.Study, true
			emit(t, f.Runs, w, share, "share")
		})
	}
}

// restedTest keeps a note back that another decision rests on. That one stays
// behind too, and the chosen mainline, which names neither, goes along.
func restedTest(t *testing.T, f *study.Fixture, q Request) {
	q.Settings.ExcludeShared = true
	w := copyWork(t, f)
	d := openDesk(t, f.Runs, w, q.Study)
	d.note(t, w, "node", "合成笔记")
	line := d.decide(t, decisions.Mainline, choice(f.Derived, 0))
	now, _, e := decision.Mainlines(d.Dispatcher, d.study)
	t04.Must(t, e)
	into := decisions.NoteKey{Branch: now.Branch, Node: "node"}
	taken := d.decide(t, decisions.AdoptText, func(r *decision.Request) {
		r.Evidence = []decisions.Ref{{Kind: "run", ID: f.IDs["twin"]}}
		r.Text = &decisions.Text{SourceNote: decisions.NoteKey{Branch: "base", Node: "node"}, SourceVersion: 1, SourceEnd: 2, TargetNote: into, Op: "insert"}
	})
	note := decisions.Ref{Kind: "note", File: decisions.NoteFile(d.study, into.Branch, into.Node, 1), Version: 1}
	rests := d.decide(t, decisions.Defer, deferral(f.Proposal, note))
	last := d.decide(t, decisions.Reject, deferral(f.Proposal))
	_, got, a := handed(t, f.Runs, w, q, "handed")
	gone := withheldPaths(a)
	for _, p := range slices.Concat(parts(taken), parts(rests), []string{"workspace/" + note.File}) {
		if !slices.Contains(gone, p) {
			t.Error("not kept back", p)
		}
	}
	for _, p := range slices.Concat(parts(line), parts(last)) {
		if slices.Contains(gone, p) {
			t.Error("kept back", p)
		}
	}
	if !slices.Equal(got.holds, []string{last.ID}) || got.mainline.Version != 2 {
		t.Error(got.holds, got.mainline)
	}
}

// citedTest changes or removes a note that a decision was made from.
func citedTest(t *testing.T, f *study.Fixture, q Request) {
	start := copyWork(t, f)
	d := openDesk(t, f.Runs, start, q.Study)
	d.note(t, start, "node", "合成笔记")
	d.note(t, start, "free", "没有人引用")
	file := func(node string, n int) string { return decisions.NoteFile(d.study, "base", node, n) }
	x := d.decide(t, decisions.Defer, deferral(f.Proposal, decisions.Ref{Kind: "note", File: file("node", 1), Version: 1}))
	d.decide(t, decisions.Withdraw, withdrawal(x))
	handed(t, f.Runs, start, q, "whole")
	other := func(raw []byte) []byte {
		return []byte(strings.Replace(string(raw), "合成笔记", "别的笔记", 1))
	}
	for name, tc := range map[string]struct {
		change func(w string)
		want   []string
	}{
		"lost":     {func(w string) { t04.Must(t, os.Remove(w+"/"+file("node", 1))) }, parts(x)},
		"replaced": {func(w string) { p := w + "/" + file("node", 1); t04.Write(t, p, other(t04.Read(t, p))) }, parts(x)},
		"rewritten": {func(w string) {
			t04.Must(t, os.RemoveAll(w+"/notes/"+refs.Study(d.study).Dir()+"/base/node"))
			openDesk(t, f.Runs, w, q.Study).note(t, w, "node", "别的笔记")
		}, parts(x)},
		"hole": {func(w string) {
			t04.Write(t, w+"/"+file("free", 2), t04.Read(t, w+"/"+file("free", 1)))
			t04.Must(t, os.Remove(w+"/"+file("free", 1)))
		}, []string{"workspace/" + file("free", 1)}},
		"damaged": {func(w string) { t04.Write(t, w+"/"+file("free", 2), t04.Read(t, w+"/"+file("free", 1))) },
			[]string{"workspace/" + file("free", 1), "workspace/" + file("free", 2)}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := t.TempDir()
			t04.Copy(t, w, start)
			tc.change(w)
			_, e := Preview(f.Runs, w, q)
			why := refused(t, e, Unclassified, tc.want[0])
			slices.Sort(tc.want)
			if !slices.Equal(why.Paths, tc.want) {
				t.Fatal(why.Paths, tc.want)
			}
			_, e = Export(f.Runs, w, ExportRequest{q, "cited", strings.Repeat("0", 64)})
			refused(t, e, Unclassified, tc.want[0])
		})
	}
}

// draftsTest keeps a version of a draft back that marks passages of another study.
func draftsTest(t *testing.T, f *study.Fixture, q Request) {
	q.Settings.ExcludeShared = true
	for name, foreign := range map[string]bool{"own": false, "shared": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := copyWork(t, f)
			d := openDesk(t, f.Runs, w, q.Study)
			x, e := d.Facts(f.Derived)
			t04.Must(t, e)
			s := session.Store{Workspace: w, Study: refs.Study(q.Study)}
			at := session.Place{Branch: x.Branch, Run: f.Derived, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: f.Derived, Version: x.RunSHA256}}
			at.Context = lineage.Context{Study: q.Study.ID, Branch: x.Branch, Run: f.Derived, Map: "tree", Object: lineage.Object{Kind: "run", ID: f.Derived}, Sample: []string{}}
			view := session.Viewport{Map: "tree", Zoom: 1}
			// With an event, the log of the session says when a version was saved.
			write := func(id string, base int, text string, marked *session.Selection, event bool) {
				t.Helper()
				raw, _ := json.Marshal(text)
				x := session.Write{BPID: id, RequestID: id + text, BaseVersion: base, Breakpoint: session.Breakpoint{Kind: "edit", Place: at, Viewport: view, Selection: marked,
					Editor: session.Editor{Surface: "note", Target: json.RawMessage("{}"), Fields: map[string]json.RawMessage{"text": raw}, Focus: session.Focus{Field: "text", Direction: "none"}}, Anchors: []session.Anchor{}}}
				if event {
					x.Event = &session.Event{Actor: "researcher", Type: "edit", Surface: "note", RequestID: x.RequestID, Pos: &session.Position{Place: at, Viewport: view, Filters: map[string]json.RawMessage{}, Breakpoint: &id, Version: base + 1}}
				}
				_, _, e := s.WriteBreakpoint(x)
				t04.Must(t, e)
			}
			run := map[bool]string{false: f.Derived, true: f.IDs["twin"]}[foreign]
			marked := &session.Selection{Pieces: []session.Piece{{Run: run, Record: "n0007", Start: 0, End: 1}}}
			dir := "workspace/sessions/" + refs.Study(d.study).Dir() + "/"
			write("mixed", 0, "a", marked, false)
			write("mixed", 1, "b", nil, false)
			write("plain", 0, "c", nil, false)
			write("logged", 0, "d", nil, true)
			gone := func(id string, drafts int, more ...string) {
				t.Helper()
				sent, got, a := handed(t, f.Runs, w, q, id)
				lost := slices.DeleteFunc(withheldPaths(a), func(p string) bool { return !strings.HasPrefix(p, dir) || strings.HasSuffix(p, ".lock") })
				if !foreign {
					more, drafts = nil, len(sent.drafts)
				}
				for i := range more {
					more[i] = dir + more[i]
				}
				if !slices.Equal(lost, more) || len(got.drafts) != drafts {
					t.Fatal(lost, more, len(got.drafts), len(sent.drafts))
				}
			}
			gone("silent", 2, "breakpoints/mixed/v1.json", "breakpoints/mixed/v2.json")
			// The log tells of one that is kept back, and vouches for another.
			write("told", 0, "e", marked, true)
			gone("told", 1, "activity.jsonl", "breakpoints/logged/v1.json", "breakpoints/mixed/v1.json", "breakpoints/mixed/v2.json", "breakpoints/told/v1.json")
		})
	}
	t.Run("hole", func(t *testing.T) {
		t.Parallel()
		w := copyWork(t, f)
		d := openDesk(t, f.Runs, w, q.Study)
		d.visit(t, w, f.Derived, 0)
		dir := "/sessions/" + refs.Study(d.study).Dir() + "/breakpoints/draft/"
		t04.Write(t, w+dir+"v3.json", t04.Read(t, w+dir+"v1.json"))
		_, e := Preview(f.Runs, w, q)
		if why := refused(t, e, Unclassified, "workspace"+dir+"v2.json"); len(why.Paths) != 1 {
			t.Fatal(why.Paths)
		}
	})
}

// firstTest hands over a study whose researcher never chose a mainline.
func firstTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	openDesk(t, f.Runs, w, q.Study).note(t, w, "node", "合成笔记")
	const mark = "（依寄件端记录，原件未附）"
	for name, raw := range map[string]bool{"raw": true, "lean": false} {
		q := q
		q.Settings.IncludeRaw = raw
		sent, got, a := handed(t, f.Runs, w, q, name)
		if m := sent.mainline; m.Run == "" || m.RunSHA256 == "" || m.Branch != "base" || !maps.Equal(m.Notes, map[string]int{"node": 1}) || m.Version != 0 || a.m.Mainline == nil {
			t.Fatalf("%+v", m)
		}
		if want := sent.mainline.Reason + map[bool]string{false: mark}[raw]; got.mainline.Reason != want {
			t.Error(name, got.mainline.Reason)
		}
		// Whoever opens it can tell the next one the same.
		target := t.TempDir() + "/again"
		_, e := Open(w+"/bundles/"+name+".zip", target)
		t04.Must(t, e)
		next, e := Preview(target+"/runs", target+"/workspace", q)
		t04.Must(t, e)
		if !reflect.DeepEqual(next.Mainline, a.m.Mainline) {
			t.Errorf("%+v", next.Mainline)
		}
		// A package that lost the note tells the next one nothing whole.
		note := decisions.NoteFile(decisions.Study(q.Study), "base", "node", 1)
		if !slices.ContainsFunc(next.Items, func(it Item) bool { return it.Path == "workspace/"+note && it.Decision != Withhold }) {
			t.Error("the note is not in", name)
		}
		held := t04.Read(t, target+"/workspace/"+note)
		t04.Must(t, os.Remove(target+"/workspace/"+note))
		_, e = Preview(target+"/runs", target+"/workspace", q)
		refused(t, e, Interrupted, "workspace/"+note)
		t04.Write(t, target+"/workspace/"+note, held)
		// Nobody says what applied there if the list is changed or lost.
		list := target + "/bundle.json"
		whole := t04.Read(t, list)
		for _, change := range []func(){
			func() { edit(t, list, func(v object) { v["mainline"].(object)["run"] = f.Derived }) },
			func() { edit(t, list, func(v object) { delete(v, "mainline") }) },
			func() { t04.Must(t, os.Remove(list)) },
		} {
			change()
			d := openDesk(t, target+"/runs", target+"/workspace", q.Study)
			if _, _, e := decision.Mainlines(d.Dispatcher, d.study); !errors.Is(e, decisions.ErrDamaged) {
				t.Error(name, e)
			}
			if _, gone := os.Stat(list); gone == nil { // without it, it is no package
				_, e := Preview(target+"/runs", target+"/workspace", q)
				refused(t, e, Unavailable, journal)
			}
			t04.Write(t, list, whole)
		}
		// Of another study it says nothing.
		d := openDesk(t, target+"/runs", target+"/workspace", Study{q.Study.ID, !q.Study.Synthetic})
		if m, _, e := decision.Mainlines(d.Dispatcher, d.study); e != nil || m.Run != "" {
			t.Errorf("%+v %v", m, e)
		}
	}
	// A note that nobody can read may be one of those that apply.
	dir := "/notes/" + refs.Study(q.Study).Dir()
	t04.Write(t, w+dir+"/base/node/stray", nil)
	_, e := Preview(f.Runs, w, q)
	refused(t, e, Unclassified, "workspace"+dir)
	t04.Must(t, os.Remove(w+dir+"/base/node/stray"))
	// A share does not tell it, and once there is a choice that one counts.
	share := sharing(0)
	share.Study = q.Study
	if p, e := Preview(f.Runs, w, share); e != nil || p.Mainline != nil {
		t.Fatal(p, e)
	}
	openDesk(t, f.Runs, w, q.Study).decide(t, decisions.Mainline, choice(f.Derived, 0))
	q.Settings.IncludeRaw = false
	if _, got, a := handed(t, f.Runs, w, q, "chosen"); a.m.Mainline != nil || got.mainline.Version != 2 {
		t.Fatalf("%+v", got.mainline)
	}
}

// sealedTest opens the handoff of a study that never chose a mainline, and loses a
// note there. What applied for the sender names it, so that is told before the
// decision that wrote it counts as damaged.
func sealedTest(t *testing.T, f *study.Fixture, q Request) {
	w := copyWork(t, f)
	d := openDesk(t, f.Runs, w, q.Study)
	now, _, e := decision.Mainlines(d.Dispatcher, d.study)
	t04.Must(t, e)
	d.note(t, w, "node", "合成笔记")
	_, e = notes.Save(w, notes.Write{Key: notes.Key{Study: refs.Study(q.Study), Branch: "aside", Node: "node"}, Note: notes.Note{Text: "另一條筆記", RequestID: "aside"}})
	t04.Must(t, e)
	d.decide(t, decisions.AdoptText, func(r *decision.Request) {
		r.Text = &decisions.Text{SourceNote: decisions.NoteKey{Branch: "aside", Node: "node"}, SourceVersion: 1, SourceEnd: 2, TargetNote: decisions.NoteKey{Branch: now.Branch, Node: "node"}, TargetBaseVersion: 1, Op: "insert"}
	})
	other := d.decide(t, decisions.Defer, deferral(f.Proposal))
	_, _, a := handed(t, f.Runs, w, q, "handed")
	note := decisions.NoteFile(d.study, now.Branch, "node", 2)
	if a.m.Mainline == nil || a.m.Mainline.Notes["node"] != 2 {
		t.Fatalf("%+v", a.m.Mainline)
	}
	target := t.TempDir() + "/received"
	_, e = Open(w+"/bundles/handed.zip", target)
	t04.Must(t, e)
	check := func(why Reason, at string) {
		t.Helper()
		_, e := Preview(target+"/runs", target+"/workspace", q)
		if x := refused(t, e, why, at); len(x.Paths) != 1 {
			t.Error(x.Paths)
		}
	}
	held := t04.Read(t, target+"/workspace/"+note)
	t04.Must(t, os.Remove(target+"/workspace/"+note))
	check(Interrupted, "workspace/"+note)
	t04.Write(t, target+"/workspace/"+note, held)
	_, e = Preview(target+"/runs", target+"/workspace", q)
	t04.Must(t, e)
	// Damage that has nothing to do with the mainline is told as such.
	file := target + "/workspace/" + decisions.Path(other.ID)
	t04.Write(t, file, append(t04.Read(t, file), ' '))
	check(Unclassified, "workspace/decisions")
}

// looseTest keeps only the versions of the mainline and loses all that says who
// decided it. A share still knows the words in them.
func looseTest(t *testing.T, f *study.Fixture, q Request) {
	const reason, scope, back = "只在主線理由裡的句子", "只在主線範圍裡的句子", "只在撤回理由裡的句子"
	w := copyWork(t, f)
	d := openDesk(t, f.Runs, w, q.Study)
	x := d.decide(t, decisions.Mainline, func(r *decision.Request) { choice(f.Derived, 0)(r); r.Reason, r.Mainline.Scope = reason, scope })
	undone := d.decide(t, decisions.Withdraw, func(r *decision.Request) { withdrawal(x, 1)(r); r.Reason = back })
	ask := func(question string, ok bool) {
		t.Helper()
		share := sharing(0)
		share.Study, share.Question, share.Settings.ExcludeShared = q.Study, question, true
		if ok {
			emit(t, f.Runs, w, share, "share")
			return
		}
		_, e := Preview(f.Runs, w, share)
		refused(t, e, Restricted, "question")
		_, e = Export(f.Runs, w, ExportRequest{share, "loose-" + t04.SHA([]byte(question))[:8], strings.Repeat("0", 64)})
		refused(t, e, Restricted, "question")
	}
	for _, p := range slices.Concat(parts(x), parts(undone)) {
		t04.Must(t, os.Remove(w+strings.TrimPrefix(p, "workspace")))
	}
	for _, words := range []string{reason, scope, back} {
		ask("關於"+words, false)
	}
	ask("合法 0 1", true)
}

// undecidedTest removes both copies of a decision and leaves its index and what it
// wrote. These say whose it was. That study is refused and the other one is not. If
// they do not say it, both are.
func undecidedTest(t *testing.T, f *study.Fixture, q Request) {
	both := []Study{q.Study, {q.Study.ID, !q.Study.Synthetic}}
	runs := map[Study]string{both[0]: f.Derived, both[1]: f.TwinDerived}
	if !both[0].Synthetic {
		t.Fatal("the fixture is of the synthetic study")
	}
	start := copyWork(t, f)
	made := map[Study]*decisions.Decision{}
	for _, s := range both {
		made[s] = openDesk(t, f.Runs, start, s).decide(t, decisions.Mainline, choice(runs[s], 0))
	}
	twin := openDesk(t, f.Runs, start, both[1])
	twin.n = 10
	held := twin.decide(t, decisions.Defer, deferral(f.Twin))
	twin.note(t, start, "node", "合成笔记")
	now, _, e := decision.Mainlines(twin.Dispatcher, twin.study)
	t04.Must(t, e)
	from := decisions.NoteKey{Branch: "base", Node: "node"}
	into := decisions.NoteKey{Branch: now.Branch, Node: "node"}
	merged := twin.decide(t, decisions.AdoptText, func(r *decision.Request) {
		r.Text = &decisions.Text{SourceNote: from, SourceVersion: 1, SourceEnd: 2, TargetNote: into, Op: "insert"}
	})
	ask := func(s Study) Request { q := q; q.Study, q.Settings.ExcludeShared = s, true; return q }
	copied := func(t *testing.T, gone ...string) string {
		w := t.TempDir()
		t04.Copy(t, w, start)
		for _, p := range gone {
			t04.Must(t, os.Remove(w+strings.TrimPrefix(p, "workspace")))
		}
		return w
	}
	for i, s := range both {
		t.Run(s.Key(), func(t *testing.T) {
			t.Parallel()
			other, gone := both[1-i], parts(made[s])[:2]
			w := copied(t, gone...)
			want := slices.Sorted(slices.Values(gone))
			_, e := Preview(f.Runs, w, ask(s))
			if why := refused(t, e, Interrupted, want[0]); !slices.Equal(why.Paths, want) {
				t.Error(why.Paths, want)
			}
			handed(t, f.Runs, copied(t), ask(other), "whole")
			file, _ := emit(t, f.Runs, w, ask(other), "handed")
			if got := decided(t, file); !slices.Contains(got, made[other].ID) || slices.Contains(got, made[s].ID) {
				t.Error(got)
			}
			share := sharing(0)
			share.Settings.ExcludeShared = true
			share.Study = other
			emit(t, f.Runs, w, share, "share")
			share.Study = s
			_, e = Preview(f.Runs, w, share)
			refused(t, e, Unclassified, "workspace/decisions")
		})
	}
	// The files of the twin tell less and less.
	of := made[both[1]]
	index := "workspace/" + decisions.IndexFile("decision", of.RequestID)
	line := func(n int) string { return "workspace/" + decisions.MainlineFile(of.Study, n) }
	for name, tc := range map[string]struct {
		gone []string
		edit func(object)
	}{
		"no-version":    {append(parts(of)[:2:2], line(1), line(2)), nil},
		"last-version":  {append(parts(of)[:2:2], line(2)), nil},
		"open":          {parts(of)[:2], func(v object) { v["complete"] = false }},
		"other-request": {parts(of)[:2], func(v object) { v["request_id"], v["id"] = "another", decisions.ID("another") }},
		"other-id":      {parts(of)[:2], func(v object) { v["id"] = decisions.ID("another") }},
		"unknown-file":  {parts(of)[:2], func(v object) { v["planned"] = append(v["planned"].([]any), "strange/file.json") }},
		"without-files": {parts(held)[:2], nil},
		"note":          {parts(merged)[:2], nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := copied(t, tc.gone...)
			if tc.edit != nil {
				edit(t, w+strings.TrimPrefix(index, "workspace"), tc.edit)
			}
			for _, s := range both {
				var why *Error
				if _, e := Preview(f.Runs, w, ask(s)); !errors.As(e, &why) || why.Code != Unclassified && why.Code != Interrupted || len(why.Paths) == 0 {
					t.Errorf("%s: %+v", s.Key(), e)
				}
			}
		})
	}
}

// brokenLineTest removes parts of the mainline. The study is refused with the one
// reason for it, and the other study of the same id is not.
func brokenLineTest(t *testing.T, f *study.Fixture, q Request) {
	start := copyWork(t, f)
	real := Study{q.Study.ID, false}
	own, other := openDesk(t, f.Runs, start, q.Study), openDesk(t, f.Runs, start, real)
	q.Settings.ExcludeShared = true
	// The other one's mainline rests on a run of this study.
	apart := other.decide(t, decisions.Mainline, choice(f.TwinDerived, 0, decisions.Ref{Kind: "run", ID: f.Derived}))
	own.note(t, start, "node", "合成笔记")
	first := own.decide(t, decisions.Mainline, choice(f.Derived, 0))
	second := own.decide(t, decisions.Mainline, choice(f.IDs["A"], 2))
	back := own.decide(t, decisions.Withdraw, withdrawal(second, 2))
	handed(t, f.Runs, start, q, "whole")
	line := func(n int) string { return "workspace/" + decisions.MainlineFile(own.study, n) }
	for name, gone := range map[string][]string{
		"first version": {line(1)}, "middle version": {line(3)}, "last version": {line(4)}, "all versions": {line(1), line(2), line(3), line(4)},
		"decision": parts(second)[:1], "intent": parts(second)[1:2], "index": parts(second)[2:], "withdrawal": parts(back)[:1],
		"copies": parts(first)[:2], "last decision": append(parts(back)[:2:2], line(4)), "note": {"workspace/" + decisions.NoteFile(own.study, "base", "node", 1)},
	} {
		t.Run(strings.ReplaceAll(name, " ", "-"), func(t *testing.T) {
			t.Parallel()
			w := t.TempDir()
			t04.Copy(t, w, start)
			for _, p := range gone {
				t04.Must(t, os.Remove(w+strings.TrimPrefix(p, "workspace")))
			}
			want := slices.Sorted(slices.Values(gone))
			_, e := Preview(f.Runs, w, q)
			if why := refused(t, e, Interrupted, want[0]); !slices.Equal(why.Paths, want) {
				t.Error(why.Paths, want)
			}
			_, e = Export(f.Runs, w, ExportRequest{q, "line", strings.Repeat("0", 64)})
			refused(t, e, Interrupted, want[0])
			// A share does not tell what the mainline is, so its versions do not matter.
			if strings.Contains(name, "version") {
				share := sharing(0)
				share.Study, share.Settings.ExcludeShared = q.Study, true
				_, e = Preview(f.Runs, w, share)
				t04.Must(t, e)
			}
		})
	}
	t.Run("changed", func(t *testing.T) {
		t.Parallel()
		w := t.TempDir()
		t04.Copy(t, w, start)
		p := w + strings.TrimPrefix(line(3), "workspace")
		t04.Write(t, p, append(t04.Read(t, p), ' '))
		_, e := Preview(f.Runs, w, q)
		refused(t, e, Unclassified, "workspace/decisions")
	})
	t.Run("other", func(t *testing.T) {
		t.Parallel()
		// What the other study lacks is not looked at.
		w := t.TempDir()
		t04.Copy(t, w, start)
		t04.Must(t, os.Remove(w+"/"+decisions.MainlineFile(other.study, 2)))
		emit(t, f.Runs, w, q, "other")
		theirs := q
		theirs.Study = real
		_, e := Preview(f.Runs, w, theirs)
		refused(t, e, Interrupted, "workspace/"+decisions.MainlineFile(other.study, 2))
		// Without the decision its versions still say whose it is, and that it rests
		// on a run of this study.
		w = t.TempDir()
		t04.Copy(t, w, start)
		gone := parts(apart)[:2]
		for _, p := range gone {
			t04.Must(t, os.Remove(w+strings.TrimPrefix(p, "workspace")))
		}
		file, _ := emit(t, f.Runs, w, q, "undecided")
		if got := decided(t, file); !slices.Contains(got, back.ID) || slices.Contains(got, apart.ID) {
			t.Error(got)
		}
		mixed := q
		mixed.Settings.ExcludeShared = false
		_, e = Preview(f.Runs, w, mixed)
		refused(t, e, Shared, parts(apart)[2])
		_, e = Preview(f.Runs, w, theirs)
		slices.Sort(gone)
		if why := refused(t, e, Interrupted, gone[0]); !slices.Equal(why.Paths, gone) {
			t.Error(why.Paths, gone)
		}
	})
}
