package trial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

type fields = map[string]any

// bench completes trial sessions around real runs, proposals, previews,
// receipts, events, decisions and views.
type bench struct {
	Store
	ids                    map[string]string // the runs that nobody derived
	run, derived, proposal string
	now                    time.Time
	before, after          string // when the last session begun starts and ends
	refs                   map[string]map[Kind]*Ref
	made                   map[string]*record.Decision // what a session cites
	other                  map[Kind]func() *Target     // cited instead of the usual record
	n                      int
}

func newBench(t *testing.T, f *study.Fixture) *bench {
	t.Helper()
	b := &bench{Store: testStore(t), ids: f.IDs, run: f.IDs["A"], derived: f.Derived, proposal: f.Proposal, refs: map[string]map[Kind]*Ref{}, made: map[string]*record.Decision{}}
	// Decisions are made now. Where it is noon, midnight is far from all of them.
	now := time.Now().UTC()
	b.now = now.In(time.FixedZone("", (12-now.Hour())*3600-now.Minute()*60))
	b.Runs = f.Runs
	t04.Copy(t, b.Workspace, f.Work)
	b.during(Retell)
	first(t, b.Store)
	return b
}

// during moves the clock to a session of the given task. The next day comes
// after the decision that the session is about.
func (b *bench) during(task Task) {
	at := b.now
	if task == NextDay {
		at = at.AddDate(0, 0, 1)
	}
	b.Clock = fixed(stamp(at))
	b.before, b.after = stamp(at.Add(-2*time.Hour)), stamp(at.Add(2*time.Hour))
}

// decide previews a decision and confirms it, as the researcher does.
func (b *bench) decide(t *testing.T, kind string, edit func(*decision.Request)) *record.Decision {
	t.Helper()
	d, e := branch.Open(b.Runs, b.Workspace)
	t04.Must(t, e)
	defer d.Close()
	b.n++
	r := decision.Request{RequestID: fmt.Sprintf("decide-%d", b.n), Study: record.Study(b.Study), Kind: kind, By: "observer", Reason: "synthetic"}
	edit(&r)
	p, e := decision.Examine(d, r)
	t04.Must(t, e)
	r.PreviewSHA256 = p.SHA256
	x, e := decision.Decide(d, r)
	t04.Must(t, e)
	return x
}

func (b *bench) hold(t *testing.T, kind string) *record.Decision {
	t.Helper()
	return b.decide(t, kind, func(r *decision.Request) {
		r.Hold = &decision.Hold{Proposal: b.proposal, ReopenCondition: "new evidence", Impact: record.Impact{Scope: "proposal", ID: b.proposal}}
	})
}

func (b *bench) adopt(t *testing.T) *record.Decision {
	t.Helper()
	return b.decide(t, record.AdoptException, func(r *decision.Request) { r.Exception = &record.Exception{Proposal: b.proposal, Run: b.derived} })
}

// choose makes a run the mainline.
func (b *bench) choose(t *testing.T, run string, base int) *record.Decision {
	t.Helper()
	return b.chooseFor(t, run, "all", base)
}

func (b *bench) chooseFor(t *testing.T, run, scope string, base int) *record.Decision {
	t.Helper()
	return b.decide(t, record.Mainline, func(r *decision.Request) { r.Mainline = &record.Choice{Run: run, Scope: scope, BaseVersion: base} })
}

// note writes a new note on the branch of a run.
func (b *bench) note(t *testing.T, run string) {
	t.Helper()
	b.n++
	name := fmt.Sprintf("note-%d", b.n)
	_, e := notes.Save(b.Workspace, notes.Write{Key: notes.Key{Study: refs.Study(b.Study), Branch: lineage.Open(b.Runs + "/" + run).Declaration.Branch.ID, Node: name}, Note: notes.Note{Text: "synthetic", RequestID: name}})
	t04.Must(t, e)
}

// quote takes a note of another branch into the mainline.
func (b *bench) quote(t *testing.T) *record.Decision {
	t.Helper()
	d, e := branch.Open(b.Runs, b.Workspace)
	t04.Must(t, e)
	defer d.Close()
	now, _, e := decision.Mainlines(d, record.Study(b.Study))
	t04.Must(t, e)
	from, to := record.NoteKey{Branch: "aside", Node: "idea"}, record.NoteKey{Branch: now.Branch, Node: "idea"}
	_, e = notes.Save(b.Workspace, notes.Write{Key: notes.Key{Study: refs.Study(b.Study), Branch: from.Branch, Node: from.Node}, Note: notes.Note{Text: "synthetic", RequestID: "aside"}})
	t04.Must(t, e)
	return b.decide(t, record.AdoptText, func(r *decision.Request) {
		r.Text = &record.Text{SourceNote: from, SourceVersion: 1, SourceEnd: 9, TargetNote: to, Op: "insert"}
	})
}

func (b *bench) withdraw(t *testing.T, x *record.Decision, point ...int) *record.Decision {
	t.Helper()
	return b.decide(t, record.Withdraw, func(r *decision.Request) {
		r.Withdraw = &decision.Withdraw{TargetDecision: x.ID}
		if point != nil {
			r.Withdraw.FromPoint = &point[0]
		}
	})
}

func (b *bench) cite(t *testing.T, x *record.Decision) *Target {
	t.Helper()
	return target(t, b.Store, "workspace/"+record.Path(x.ID), 1)
}

// files are the copies of a decision: its own record, the intent and the index.
func (b *bench) files(x *record.Decision) []string {
	return []string{b.Workspace + "/" + record.Path(x.ID), b.Workspace + "/decisions/intents/" + x.RequestID + ".json", b.Workspace + "/" + record.IndexFile("decision", x.RequestID)}
}

// rewrite changes all copies of a decision alike, runs the check and restores
// them.
func (b *bench) rewrite(t *testing.T, x *record.Decision, edit func([]byte) []byte, check func()) {
	t.Helper()
	files := b.files(x)
	old := t04.Read(t, files[0])
	next := edit(old)
	for _, name := range files {
		whole := t04.Read(t, name)
		changed := bytes.ReplaceAll(whole, old, next)
		changed = bytes.ReplaceAll(changed, []byte(t04.SHA(old)), []byte(t04.SHA(next)))
		if bytes.Equal(changed, whole) {
			t.Fatal("copy missed")
		}
		t04.Write(t, name, changed)
		defer t04.Write(t, name, whole)
	}
	check()
}

// look opens a run or something in it, which the log dates now. The line is moved
// into the session.
func (b *bench) look(t *testing.T, run string, on ...func(*session.Event)) *Target {
	t.Helper()
	return b.edit(t, b.view(t, run), func(ev *session.Event) {
		ev.At = stamp(b.Clock().Add(time.Minute))
		for _, on := range on {
			if on != nil {
				on(ev)
			}
		}
	})
}

// at makes a view one of another object, and with a name one on another branch. The
// run around it stays.
func (b *bench) at(kind, id, branch string) func(*session.Event) {
	return func(ev *session.Event) {
		at := &ev.Pos.Place
		at.Object.Kind, at.Object.ID = kind, id
		if kind == "run" && id != at.Run {
			raw, _ := os.ReadFile(b.Runs + "/" + id + "/run.json")
			at.Object.Version = t04.SHA(raw)
		}
		at.Context.Object = lineage.Object{Kind: kind, ID: id}
		if branch != "" {
			at.Branch, at.Context.Branch = branch, branch
		}
	}
}

// selected is the file of the selection that was made in a run.
func (b *bench) selected(t *testing.T, run string) string {
	t.Helper()
	names, e := filepath.Glob(b.Workspace + "/selections/*/selection.json")
	t04.Must(t, e)
	for _, name := range names {
		if bytes.Contains(t04.Read(t, name), []byte(`"run":"`+run+`"`)) {
			return name
		}
	}
	t.Fatal("no selection in", run)
	return ""
}

func (b *bench) view(t *testing.T, run string) session.Event {
	t.Helper()
	d, e := branch.Open(b.Runs, b.Workspace)
	t04.Must(t, e)
	defer d.Close()
	x, e := d.Facts(run)
	t04.Must(t, e)
	b.n++
	at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256}}
	at.Context = lineage.Context{Study: b.Study.ID, Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}
	log := session.Store{Workspace: b.Workspace, Study: refs.Study(b.Study)}
	ev, e := log.Append(session.Event{Actor: "researcher", Type: "view", RequestID: fmt.Sprintf("view-%d", b.n), Pos: &session.Position{Place: at, Viewport: session.Viewport{Map: "tree", Zoom: 1}, Filters: map[string]json.RawMessage{}}})
	t04.Must(t, e)
	return ev
}

// edit changes a line of the session log and points to it.
func (b *bench) edit(t *testing.T, ev session.Event, change func(*session.Event)) *Target {
	t.Helper()
	name := "sessions/" + refs.Study(b.Study).Dir() + "/activity.jsonl"
	log, old := t04.Read(t, b.Workspace+"/"+name), t04.JSON(t, ev)
	change(&ev)
	line := t04.JSON(t, ev)
	if bytes.Count(log, old) != 1 {
		t.Fatal("line missed")
	}
	t04.Write(t, b.Workspace+"/"+name, bytes.Replace(log, old, line, 1))
	return &Target{"workspace/" + name, t04.SHA(line), 1}
}

func (b *bench) target(t *testing.T, id string, k Kind) *Target {
	t.Helper()
	if other := b.other[k]; other != nil {
		return other()
	}
	switch k {
	case Run:
		return target(t, b.Store, "runs/"+b.derived+"/run.json", 1)
	case Preview:
		return target(t, b.Store, "workspace/proposals/"+b.proposal+"/previews/1/preview.json", 1)
	case SessionKind:
		return target(t, b.Store, "workspace/"+b.dir()+"/sessions/"+id+"/start.json", 1)
	case DecisionKind:
		b.made[id] = b.hold(t, record.Reject)
		return b.cite(t, b.made[id])
	case Withdraw:
		b.made[id] = b.withdraw(t, b.adopt(t))
		return b.cite(t, b.made[id])
	case View:
		return b.look(t, b.derived)
	case Changes:
		return nil
	}
	t.Fatal("no real record for", k)
	return nil
}

// begin starts a session of the given task.
func (b *bench) begin(t *testing.T, id string, task Task, edit func(*Start)) *Start {
	t.Helper()
	var x Start
	study.Load(t, "sessions/old40/start", &x)
	b.during(task)
	x.Task, x.StartedAt = task, b.before
	if task == Rescue {
		x.Assignment = &Assignment{b.run, "n0008"}
	}
	if edit != nil {
		edit(&x)
	}
	v, e := b.Start("start-"+id, id, x)
	t04.Must(t, e)
	return v
}

// complete returns an end whose required checks all cite real bindings.
func (b *bench) complete(t *testing.T, id string, task Task) End {
	t.Helper()
	var x End
	study.Load(t, "sessions/next-ok/end", &x)
	x.GoalSetAt, x.AdoptedAt, x.EndedAt = b.before, b.after, b.after
	x.Answers, x.Checks = nil, map[Code]Check{}
	yes := true
	b.refs[id] = map[Kind]*Ref{}
	for code, kinds := range required[task] {
		ch := Check{Passed: &yes, ConfirmedBy: "observer"}
		for _, k := range kinds {
			if b.refs[id][k] == nil {
				b.refs[id][k] = bind(t, b.Store, id, id+"-"+string(k), k, b.target(t, id, k))
			}
			ch.Evidence = append(ch.Evidence, *b.refs[id][k])
		}
		x.Checks[code] = ch
	}
	return x
}

func (b *bench) end(t *testing.T, id string, x End) SessionRef {
	t.Helper()
	v, e := b.End("end-"+id, id, x)
	t04.Must(t, e)
	return SessionRef{ID: id, EndSHA256: t04.SHA(t04.JSON(t, v))}
}

func (b *bench) session(t *testing.T, id string, task Task, start func(*Start), end func(*End)) SessionRef {
	t.Helper()
	b.begin(t, id, task, start)
	x := b.complete(t, id, task)
	if end != nil {
		end(&x)
	}
	return b.end(t, id, x)
}

func (b *bench) metrics(t *testing.T, id string) Metrics {
	t.Helper()
	v, e := b.Summary()
	t04.Must(t, e)
	return v.Sessions[id]
}

func (b *bench) passed(t *testing.T, id string) {
	t.Helper()
	if m := b.metrics(t, id); m.Status != Passed {
		t.Fatal("control did not pass", id, m)
	}
}

func (b *bench) failed(t *testing.T, id string, code Code, reason Reason) {
	t.Helper()
	if m := b.metrics(t, id); m.Status == Passed || m.Failed[code] != reason {
		t.Fatalf("%s: want %s at %s, got %+v", id, reason, code, m)
	}
}

// file resolves a path below the trial directory of this study.
func file(s Store, p string) string { return s.Workspace + "/" + s.dir() + "/" + p }

// disturb rewrites one file, runs the check, and restores the original bytes.
func disturb(t *testing.T, name string, edit func([]byte) []byte, check func()) {
	t.Helper()
	old := t04.Read(t, name)
	changed := edit(old)
	if string(changed) == string(old) {
		t.Fatal("edit missed", strings.TrimPrefix(name, os.TempDir()))
	}
	t04.Write(t, name, changed)
	check()
	t04.Write(t, name, old)
}

func swap(old, next string) func([]byte) []byte {
	return func(b []byte) []byte { return []byte(strings.Replace(string(b), old, next, 1)) }
}

// set changes one field of a JSON record. A nil value removes it.
func set(t *testing.T, key string, value any) func([]byte) []byte {
	return func(b []byte) []byte {
		var v map[string]json.RawMessage
		t04.Must(t, json.Unmarshal(b, &v))
		if v[key] = t04.JSON(t, value); value == nil {
			delete(v, key)
		}
		return t04.JSON(t, v)
	}
}
