package decision

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// order is what a second real process does with the workspace of a test.
type order struct {
	Op, Work, Runs string
	Stage, Kill    string // wait at a stage, or die there
	Request        Request
	Run            branch.Request
	Task           string
	Agent          *branch.Agent
}

// TestChild is the body of that process.
func TestChild(t *testing.T) {
	raw := os.Getenv("DECISION_ORDER")
	if raw == "" {
		return
	}
	var o order
	must(t, json.Unmarshal([]byte(raw), &o))
	d, e := branch.Open(o.Runs, o.Work)
	must(t, e)
	defer d.Close()
	wait := func() error {
		os.Stdout.WriteString("ready\n")
		_, e := io.ReadFull(os.Stdin, make([]byte, 1))
		return e
	}
	d.Configure = func(s *jobs.Store) {
		s.Fault = func(at string) error {
			switch at {
			case o.Kill:
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
				time.Sleep(10 * time.Second)
			case o.Stage:
				return wait()
			}
			return nil
		}
	}
	report := func(e error) {
		if e != nil {
			os.Stdout.WriteString("refused " + strings.ReplaceAll(e.Error(), "\n", " ") + "\n")
		} else {
			os.Stdout.WriteString("done\n")
		}
	}
	switch o.Op {
	case "decide":
		if o.Stage == "" && o.Kill == "" {
			must(t, wait())
		}
		_, e = Decide(d, o.Request)
	case "preview":
		if o.Agent != nil {
			_, e = d.AgentPreview(*o.Agent, o.Run.RequestID, o.Run.Proposal)
		} else {
			_, e = d.PreviewRequest(o.Run.RequestID, o.Run.Proposal)
		}
	case "run":
		_, e = d.Run(o.Run)
	case "call": // a request to a channel whose reply takes its time
		s := calls(d)
		_, e = s.ExecuteExternal(turn(t, s, o.Run.RequestID, o.Task), func(j *jobs.Job) error {
			if e := s.Accept(j.ID, "provider"); e != nil {
				return e
			}
			if e := wait(); e != nil {
				return e
			}
			return errors.Join(s.FinishExternal(j.ID, jobs.Receipt{Outcome: "succeeded"}), s.Settle(j.ID, "provider", 7))
		})
	}
	report(e)
}

type process struct {
	*exec.Cmd
	in  io.WriteCloser
	out chan string
}

// start runs an order and waits until the process says that it is ready.
func (f *fixture) start(t *testing.T, o order) *process {
	t.Helper()
	o.Work, o.Runs = f.work, f.runs
	c := exec.Command(os.Args[0], "-test.run=^TestChild$")
	c.Env = append(os.Environ(), "DECISION_ORDER="+string(encode(o)))
	c.Stderr = os.Stderr
	in, e := c.StdinPipe()
	must(t, e)
	out, e := c.StdoutPipe()
	must(t, e)
	must(t, c.Start())
	p := &process{c, in, make(chan string, 100)}
	go func() {
		raw := []byte{}
		b := make([]byte, 1)
		for {
			if _, e := out.Read(b); e != nil {
				close(p.out)
				return
			}
			if b[0] != '\n' {
				raw = append(raw, b[0])
				continue
			}
			p.out <- string(raw)
			raw = raw[:0]
		}
	}()
	t.Cleanup(func() {
		in.Close()
		if c.ProcessState == nil {
			c.Process.Kill()
			c.Wait()
		}
	})
	return p
}

// says returns the next word of the process that a test cares about.
func (p *process) says(t *testing.T) string {
	t.Helper()
	timeout := time.After(90 * time.Second)
	for {
		select {
		case line, ok := <-p.out:
			if !ok {
				return ""
			}
			if word, _, _ := strings.Cut(line, " "); word == "ready" || word == "done" || word == "refused" {
				return line
			}
		case <-timeout:
			t.Fatal("the process says nothing")
		}
	}
}
func (p *process) ready(t *testing.T) {
	t.Helper()
	if line := p.says(t); line != "ready" {
		t.Fatal(line)
	}
}
func (p *process) proceed(t *testing.T) { t.Helper(); _, e := p.in.Write([]byte("x")); must(t, e) }

// Two processes choose from the same mainline at the same time.
func TestMainlineRace(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "base", "idea", "初稿", 0)
	f.save(t, "user", "idea", "另一稿", 0)
	var ps []*process
	runs := []string{f.user, f.base}
	for _, run := range runs {
		r := f.choice(run, 0)
		r.PreviewSHA256 = f.examine(t, r).SHA256
		ps = append(ps, f.start(t, order{Op: "decide", Request: r}))
	}
	for _, p := range ps {
		p.ready(t)
	}
	for _, p := range ps {
		p.proceed(t)
	}
	won := -1
	for i, p := range ps {
		line := p.says(t)
		if line == "done" && won < 0 {
			won = i
		} else if !strings.HasPrefix(line, "refused "+branch.ErrConflict.Error()) && !strings.HasPrefix(line, "refused "+(&Moved{}).Error()) {
			t.Error(i, line)
		}
	}
	if won < 0 {
		t.Fatal("nobody chose")
	}
	now, all, e := Mainlines(f.Dispatcher, study)
	must(t, e)
	if len(all) != 2 || now.Version != 2 || now.Run != runs[won] || all[0].Run != f.base || all[0].Notes["idea"] != 1 || len(f.log(t)) != 1 {
		t.Fatalf("%+v", all)
	}
	r := f.choice(runs[1-won], 0)
	r.PreviewSHA256 = strings.Repeat("0", 64)
	var moved *Moved
	if _, e = Decide(f.Dispatcher, r); !errors.Is(e, branch.ErrConflict) || !errors.As(e, &moved) || moved.Latest.Version != 2 {
		t.Fatal(e)
	}
}

// Every mainline that was ever chosen can be read as it was, and chosen again.
func TestMainlineHistory(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "base", "idea", "基准初稿", 0)
	f.save(t, "user", "idea", "支线初稿", 0)
	now, all, e := Mainlines(f.Dispatcher, study)
	if e != nil || len(all) != 0 || now.Version != 0 || now.Branch != "base" || now.Run != f.base || now.Notes["idea"] != 1 {
		t.Fatal(now, all, e)
	}
	if _, e = os.Stat(f.work + "/mainline"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("reading wrote a mainline", e)
	}
	switched := f.choice(f.user, 0)
	switched.Evidence = []record.Ref{{Kind: "run", ID: f.user}, {Kind: "note", File: "notes/t01@synthetic/user/idea/v1.json", Version: 1}}
	v := f.examine(t, switched)
	if len(v.Notes) != 1 || v.Notes[0] != (NoteVersion{"idea", 1, 1}) || v.Versions.Run != f.base {
		t.Fatalf("%+v", v)
	}
	second := f.decide(t, switched)
	if len(second.Outputs) != 2 || second.Output("mainline").Version != 2 || second.Evidence[0].SHA256 == "" {
		t.Fatalf("%+v", second)
	}
	// Both branches go on.
	f.save(t, "base", "idea", "基准续写", 1)
	f.save(t, "user", "idea", "支线续写", 1)
	bad := f.choice(f.base, 2)
	bad.Mainline.Scope = " "
	if _, e = Examine(f.Dispatcher, bad); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal("a mainline without a scope", e)
	}
	third := f.decide(t, f.choice(f.user, 2))
	before := files(t, f.work+"/mainline", f.work+"/notes", f.work+"/decisions")
	r := f.withdrawal(second.ID, 1)
	v = f.examine(t, r)
	if w := v.Content.Withdraw; w.FromPoint.Version != 1 || len(w.Carried) != 1 || len(w.NotCarried) != 2 || len(v.Later) != 1 || v.Later[0].Decision != third.ID || v.Later[0].Fate != "replaced" {
		t.Fatalf("%+v %+v", v.Content.Withdraw, v.Later)
	}
	if _, e = Examine(f.Dispatcher, f.withdrawal(second.ID, 2)); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal("went back to what is withdrawn", e)
	}
	f.decide(t, r)
	kept(t, before, files(t, f.work+"/mainline", f.work+"/notes", f.work+"/decisions"))
	now, all, e = Mainlines(f.Dispatcher, study)
	must(t, e)
	if len(all) != 4 || now.Version != 4 || now.FromVersion != 1 || now.Branch != "base" || now.Run != f.base || !maps.Equal(now.Notes, map[string]int{"idea": 1}) {
		t.Fatalf("%+v", now)
	}
	texts := []string{}
	for _, m := range all {
		texts = append(texts, f.note(t, m.Branch, "idea", m.Notes["idea"]))
	}
	if !slices.Equal(texts, []string{"基准初稿", "支线初稿", "支线续写", "基准初稿"}) {
		t.Fatal(texts)
	}
	if len(all[1].Evidence) != 2 || all[1].Reason != switched.Reason || all[1].Scope != "整支" {
		t.Fatalf("%+v", all[1])
	}
	if got := f.note(t, "base", "idea", 0) + f.note(t, "user", "idea", 0); got != "基准续写支线续写" {
		t.Fatal(got)
	}
	// Another version may start from any point, not only from the latest.
	f.decide(t, f.withdrawal(third.ID, 2))
	if now, all, e = Mainlines(f.Dispatcher, study); e != nil || len(all) != 5 || now.FromVersion != 2 || now.Run != f.user || now.Notes["idea"] != 1 {
		t.Fatal(now, e)
	}
}

// A mainline pins the notes of its time. What was written on both branches since
// is shown too, and a preview that does not have the latest of it is stale.
func TestMainlineEdits(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "base", "idea", "基准初稿", 0)
	f.save(t, "user", "idea", "支线初稿", 0)
	x := f.decide(t, f.choice(f.user, 0))
	at := map[string]int{"base": 1, "user": 1, "side": 0}
	for _, r := range []Request{f.withdrawal(x.ID, 1), f.choice(f.base, 2)} {
		for _, name := range []string{"base", "user"} {
			r.PreviewSHA256 = f.examine(t, r).SHA256
			f.save(t, name, "idea", name+"预览之后的编辑", at[name])
			at[name]++
			var stale *Stale
			if _, e := Decide(f.Dispatcher, r); !errors.As(e, &stale) {
				t.Fatal(r.Kind, name, "an edit was not shown", e)
			}
			if latest := stale.Preview.Versions.Latest; latest["base"]["idea"] != at["base"] || latest["user"]["idea"] != at["user"] || len(latest) != 2 {
				t.Fatal(r.Kind, name, latest)
			}
			if _, all, e := Mainlines(f.Dispatcher, study); e != nil || len(all) != 2 {
				t.Fatal(len(all), e)
			}
		}
	}
	r := f.withdrawal(x.ID, 1)
	r.PreviewSHA256 = f.examine(t, r).SHA256
	f.save(t, "side", "idea", "第三支的编辑", 0) // neither of the two
	_, e := Decide(f.Dispatcher, r)
	must(t, e)
	now, all, e := Mainlines(f.Dispatcher, study)
	if e != nil || len(all) != 3 || now.Notes["idea"] != 1 || f.note(t, "base", "idea", now.Notes["idea"]) != "基准初稿" || f.note(t, "base", "idea", 0) != "base预览之后的编辑" || f.note(t, "user", "idea", 0) != "user预览之后的编辑" {
		t.Fatal(now, len(all), e)
	}
}

// A mainline that is cut off while it is written keeps its first point.
func TestInterruptedMainline(t *testing.T) {
	t.Parallel()
	f := setup(t)
	for i, stage := range []string{"decision-intent", "decision-output", "decision-recorded", "decision-indexed"} {
		r := f.choice([]string{f.user, f.base}[i%2], max(i+1, 2*min(i, 1)))
		if i == 0 {
			r.Mainline.BaseVersion = 0
		}
		r.PreviewSHA256 = f.examine(t, r).SHA256
		p := f.start(t, order{Op: "decide", Request: r, Kill: stage})
		if line := p.says(t); line != "" {
			t.Fatal(stage, line)
		}
		p.Wait()
		// An ordinary edit of a note holds the lock next.
		f.save(t, "user", "idea", "稿", i)
		x, e := Decide(f.Dispatcher, r)
		must(t, e)
		now, all, e := Mainlines(f.Dispatcher, study)
		must(t, e)
		if len(all) != i+2 || now.Run != r.Mainline.Run || now.DecisionRequestID != r.RequestID || len(f.log(t)) != i+1 || x.Output("mainline").Version != i+2 || now.Notes["idea"] != map[bool]int{true: i}[now.Branch == "user"] {
			t.Fatal(stage, len(all), now)
		}
	}
}

// An ordinary edit and an adoption of text aim at the same version of a note.
func TestNoteRace(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.save(t, "user", "idea", "甲乙", 0)
	f.save(t, "base", "idea", "一二", 0)
	r := f.passage("insert", 1, [2]int{0, 1}, [2]int{0, 0})
	r.PreviewSHA256 = f.examine(t, r).SHA256
	p := f.start(t, order{Op: "decide", Request: r})
	p.ready(t)
	p.proceed(t)
	_, edit := notes.Save(f.work, notes.Write{Key: notes.Key{Study: refs.Study(study), Branch: "base", Node: "idea"}, BaseVersion: 1, Note: notes.Note{Text: "一二三", RequestID: "edit"}})
	line := p.says(t)
	var at *notes.Conflict
	switch got := f.note(t, "base", "idea", 2); {
	case got == "一二三" && edit == nil && strings.HasPrefix(line, "refused "+branch.ErrConflict.Error()) && len(f.log(t)) == 0:
	case got == "甲一二" && errors.As(edit, &at) && at.Latest.Version == 2 && line == "done" && len(f.log(t)) == 1:
	default:
		t.Fatal(got, edit, line)
	}
	if v, e := notes.Read(f.work, notes.Key{Study: refs.Study(study), Branch: "base", Node: "idea"}, 3); e == nil {
		t.Fatal("both were written", v)
	}
}

// A study whose baseline is gone can still be decided on. Its first choice is
// the first version.
func TestNoBaseline(t *testing.T) {
	t.Parallel()
	f := setup(t)
	must(t, os.RemoveAll(f.runs+"/"+f.base))
	f.save(t, "user", "idea", "甲乙", 0)
	if _, e := Examine(f.Dispatcher, f.passage("insert", 0, [2]int{0, 1}, [2]int{0, 0})); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal(e)
	}
	f.decide(t, f.deferral(f.propose(t, f.user, "batch", elsewhere)))
	f.decide(t, f.choice(f.user, 0))
	if now, all, e := Mainlines(f.Dispatcher, study); e != nil || len(all) != 1 || now.Version != 1 || now.Run != f.user {
		t.Fatal(now, e)
	}
}

// A run that new work may not start from cannot be the mainline, and a mainline
// that was changed on disk is not read.
func TestMainlineRefusals(t *testing.T) {
	t.Parallel()
	f := setup(t)
	foreign := f.choice(f.user, 0)
	foreign.Study.Synthetic = false
	if _, e := Examine(f.Dispatcher, foreign); !errors.Is(e, branch.ErrInvalid) {
		t.Fatal(e)
	}
	first := f.decide(t, f.choice(f.user, 0))
	second := f.decide(t, f.choice(f.base, 2))
	back := f.withdrawal(first.ID, 1)
	f.examine(t, back)
	facts, e := f.Facts(f.base)
	must(t, e)
	file := f.runs + "/" + f.base + "/run.json"
	raw := read(t, file)
	must(t, os.WriteFile(file, append(slices.Clone(raw), '\n'), 0600))
	if _, e = Examine(f.Dispatcher, back); e == nil {
		t.Fatal("went back to a run that is not the same any more")
	}
	must(t, os.WriteFile(file, raw, 0600))
	must(t, os.MkdirAll(f.work+"/quarantine", 0700))
	must(t, os.WriteFile(f.work+"/quarantine/"+f.base+".json", encode(map[string]any{"run": f.base, "run_sha256": facts.RunSHA256, "reason": "preview_mismatch", "keys": []string{"c00001"}}), 0600))
	for _, r := range []Request{f.choice(f.base, 3), back} {
		if _, e = Examine(f.Dispatcher, r); !errors.Is(e, branch.ErrQuarantine) {
			t.Fatal(r.Kind, e)
		}
	}
	name := f.work + "/mainline/t01@synthetic/v3.json"
	raw = read(t, name)
	must(t, os.WriteFile(name, []byte(strings.Replace(string(raw), "合成理由", "另一理由", 1)), 0600))
	if _, _, e = Mainlines(f.Dispatcher, study); !errors.Is(e, record.ErrDamaged) {
		t.Fatal(e)
	}
	if _, e = Examine(f.Dispatcher, f.choice(f.user, 3)); !errors.Is(e, record.ErrDamaged) {
		t.Fatal(e)
	}
	must(t, os.WriteFile(name, raw, 0600))
	_, _, e = Mainlines(f.Dispatcher, study)
	must(t, e)
	// A version that no decision made, and one whose decision is gone.
	var m Mainline
	must(t, json.Unmarshal(raw, &m))
	m.Version = 4
	extra := f.work + "/mainline/t01@synthetic/v4.json"
	must(t, os.WriteFile(extra, encode(m), 0600))
	if _, _, e = Mainlines(f.Dispatcher, study); !errors.Is(e, record.ErrDamaged) {
		t.Fatal(e)
	}
	must(t, os.Remove(extra))
	for _, lost := range []string{record.Path(second.ID), "decisions/intents/" + second.RequestID + ".json"} {
		must(t, os.Remove(f.work+"/"+lost))
	}
	if _, _, e = Mainlines(f.Dispatcher, study); !errors.Is(e, record.ErrDamaged) {
		t.Fatal(e)
	}
}

// A real study and a synthetic one can have the same id. Each has a mainline of
// its own, and neither finds the other's.
func TestMainlineTwins(t *testing.T) {
	t.Parallel()
	f := setup(t)
	real := record.Study{ID: study.ID}
	runs := map[record.Study][2]string{study: {f.user, f.base}}
	var twins [2]string
	for i, name := range []string{"user", "base"} {
		id, e := archive(f.runs, name, "", false)
		must(t, e)
		twins[i] = id
	}
	runs[real] = twins
	both := []record.Study{study, real}
	made := map[record.Study][]string{}
	for step := range 2 {
		for _, s := range both {
			r := f.choice(runs[s][0], 0)
			if step == 1 {
				r = f.withdrawal(made[s][0], 1)
			}
			r.Study = s
			made[s] = append(made[s], f.decide(t, r).ID)
		}
	}
	for _, s := range both {
		now, all, e := Mainlines(f.Dispatcher, s)
		must(t, e)
		if len(all) != 3 || now.Version != 3 || now.FromVersion != 1 || all[1].Run != runs[s][0] || now.Run != runs[s][1] {
			t.Fatalf("%v %+v", s, all)
		}
		for i, m := range all {
			var kept Mainline
			must(t, json.Unmarshal(read(t, f.work+"/"+record.MainlineFile(s, i+1)), &kept))
			if m.Study != s || kept.SHA256 != m.SHA256 {
				t.Fatalf("%v %+v", s, m)
			}
		}
		h, e := History(f.Dispatcher, "mainline:"+path.Base(path.Dir(record.MainlineFile(s, 1))))
		must(t, e)
		var ids []string
		for _, x := range h {
			ids = append(ids, x.Object.ID)
		}
		if !slices.Equal(ids, made[s]) {
			t.Fatal(s, ids, made)
		}
	}
	// A directory that does not tell which of the two it belongs to hides nothing.
	old := f.work + "/mainline/" + study.ID
	must(t, os.Mkdir(old, 0700))
	for _, s := range both {
		if _, _, e := Mainlines(f.Dispatcher, s); !errors.Is(e, record.ErrDamaged) || !strings.Contains(e.Error(), study.ID) {
			t.Fatal(e)
		}
		r := f.choice(runs[s][0], 3)
		r.Study = s
		if _, e := Examine(f.Dispatcher, r); !errors.Is(e, record.ErrDamaged) {
			t.Fatal(e)
		}
	}
	// What the file system adds is no study.
	must(t, os.Rename(old, f.work+"/mainline/.hidden"))
	_, _, e := Mainlines(f.Dispatcher, study)
	must(t, e)
}

// Two studies with the same id each have notes and a session. The mainline of
// one pins its own notes, and its decisions say what was opened in it.
func TestTwinsApart(t *testing.T) {
	t.Parallel()
	f := setup(t)
	real := record.Study{ID: study.ID}
	run, e := archive(f.runs, "user", "", false)
	must(t, e)
	write := func(s record.Study, node, text string, base int) {
		_, e := notes.Save(f.work, notes.Write{Key: notes.Key{Study: refs.Study(s), Branch: "user", Node: node}, BaseVersion: base, Note: notes.Note{Text: text, RequestID: f.id("note")}})
		must(t, e)
	}
	write(study, "idea", "一", 0)
	write(study, "idea", "二", 1)
	write(real, "idea", "三", 0)
	write(real, "rule", "四", 0)
	look := func(s record.Study, run string) {
		x, e := f.Facts(run)
		must(t, e)
		at := session.Place{Branch: x.Branch, Run: run, RunSHA256: x.RunSHA256, Map: "tree", Object: session.Object{Kind: "run", ID: run, Version: x.RunSHA256}}
		at.Context = lineage.Context{Study: s.ID, Branch: x.Branch, Run: run, Map: "tree", Object: lineage.Object{Kind: "run", ID: run}, Sample: []string{}}
		_, e = (&session.Store{Workspace: f.work, Study: refs.Study(s)}).Append(session.Event{Actor: "researcher", Type: "view", RequestID: f.id("view"), Pos: &session.Position{Place: at, Viewport: session.Viewport{Map: "tree", Zoom: 1}, Filters: map[string]json.RawMessage{}}})
		must(t, e)
	}
	look(study, f.user)
	look(study, f.base)
	look(real, run)
	for _, x := range []struct {
		study record.Study
		run   string
		notes map[string]int
		seen  []string
	}{{study, f.user, map[string]int{"idea": 2}, []string{f.user, f.base}}, {real, run, map[string]int{"idea": 1, "rule": 1}, []string{run}}} {
		r := f.choice(x.run, 0)
		r.Study = x.study
		shown := map[string]int{}
		for _, n := range f.examine(t, r).Notes {
			shown[n.Node] = n.To
		}
		d := f.decide(t, r)
		now, _, e := Mainlines(f.Dispatcher, x.study)
		must(t, e)
		if !maps.Equal(now.Notes, x.notes) || !maps.Equal(shown, x.notes) {
			t.Fatalf("%v pins %v and shows %v", x.study, now.Notes, shown)
		}
		var seen []string
		for _, o := range d.Seen.Objects {
			seen = append(seen, o.Run)
		}
		if !slices.Equal(seen, x.seen) || d.Seen.Events != int64(len(x.seen)) {
			t.Fatalf("%v saw %v", x.study, d.Seen)
		}
	}
}
